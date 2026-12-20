package routing

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// Orthogonal Visibility Graph
type OVG struct {
	NodesInsideBoundingBox []*layoutgraph.Node
	Nodes                  []*OVGNode
	OccupiedPoints         map[geo.Point]*OVGNode
	Edges                  []*OVGEdge
	VerticalEdges          map[float64][]*OVGEdge
	HorizontalEdges        map[float64][]*OVGEdge
	Ports                  map[*layoutgraph.Node][]*OVGNode
	Centers                map[*layoutgraph.Node]*OVGNode
	directedUniformFaces   map[*layoutgraph.Node]portDirectionSet

	// Only populated after the parallel route searches have joined. Let
	// standalone routing check side entries against the final set of links.
	gridFallback  map[*layoutgraph.Edge][]*geo.Point
	gridShortcuts map[*layoutgraph.Edge][]*geo.Point

	fixedOverlapsMu    sync.Mutex
	fixedOverlapsCache []fixedOverlapsCacheEntry
	buildGuard         *ovgBuildGuard

	// Hierarchy lanes are merged into the final graph by pointer.
	// Allocate their nodes directly from the graph that will own them.
	nodeOwner *OVG

	// Chunks that Connect and the intersection sweep carve edges and nodes
	// from, instead of one allocation each.
	slabs                              []*ovgSlab
	nodeChunks, edgeChunks, listChunks int
	edgeSlab                           []OVGEdge
	nodeSlab                           []ovgNodeWithPoint
	// edgeListSlab holds the first four slots of nodes' edge lists.
	edgeListSlab []*OVGEdge
	// lineSlab backs the per-coordinate horizontal and vertical edge lists.
	lineSlab []*OVGEdge

	// immutable is set once buildOVGFromGraphWithGuardSteps completes and
	// node.Index has been finalized, allowing the CSR searchGraph to be built
	// lazily once and shared read-only across all edges and flavor workers.
	immutable       bool
	searchGraphOnce sync.Once
	searchGraph     *ovgSearchGraph
	obstaclesOnce   sync.Once
	obstacles       *flightObstacles

	// Build-time cache shared between addNodesIntersections and addEdgesNodes,
	// between which ovg.Ports and g do not change.
	buildPortGraph *layoutgraph.Graph
	buildPortIndex *ovgPortIndex
	buildPortView  *ovgPortView
	buildPortWork  uint64
}

type ovgNodeWithPoint struct {
	node  OVGNode
	point geo.Point
}

// Each interior intersection in a rectangular grid accounts for two
// edges and four adjacency slots. Allocate them together, but advance
// each cursor independently to accommodate irregular grids.
type ovgSlab struct {
	nodes [ovgSlabSize]ovgNodeWithPoint
	edges [2 * ovgSlabSize]OVGEdge
	lists [4 * ovgSlabSize]*OVGEdge
}

func (g *OVG) slab(index int) *ovgSlab {
	if index == len(g.slabs) {
		g.slabs = append(g.slabs, new(ovgSlab))
	}
	return g.slabs[index]
}

var ovgPool = typedpool.New(func() *OVG { return new(OVG) })

// recycle returns the OVG after all workers have joined and route points
// have been copied out. Keep only cleared storage. In particular, ports,
// caches, and the build guard must not keep the layout graph alive.
func (g *OVG) recycle() {
	g.resetStorage()
	ovgPool.Put(g)
}

func (g *OVG) resetStorage() {
	// Cap the retained slabs at roughly 3.5 MiB on native targets.
	// A large graph can still return its first slabs. Discard oversized
	// backing arrays and the remaining slabs, including their pointers.
	const limit = min(maxPooledRouteSearchNodes, 16384)
	if cap(g.Nodes) > limit || len(g.OccupiedPoints) > limit {
		g.Nodes, g.OccupiedPoints = nil, nil
	}
	if cap(g.Edges) > 2*limit {
		g.Edges = nil
	}
	if n := limit / ovgSlabSize; len(g.slabs) > n {
		clear(g.slabs[n:])
		g.slabs = g.slabs[:n]
	}
	used := max(g.nodeChunks, g.edgeChunks, g.listChunks)
	for _, s := range g.slabs[:min(len(g.slabs), used)] {
		*s = ovgSlab{}
	}
	clear(g.OccupiedPoints)
	clear(g.Nodes)
	clear(g.Edges)
	if cap(g.lineSlab) > 2*limit {
		g.lineSlab = nil
	}
	clear(g.lineSlab)
	*g = OVG{
		lineSlab:       g.lineSlab[:0],
		slabs:          g.slabs,
		Nodes:          g.Nodes[:0],
		Edges:          g.Edges[:0],
		OccupiedPoints: g.OccupiedPoints,
	}
}

// newSlabEdge is NewOVGEdge(from, to) carved from the OVG's edge chunk.
func (g *OVG) newSlabEdge(from, to *OVGNode) *OVGEdge {
	if len(g.edgeSlab) == 0 {
		g.edgeSlab = g.slab(g.edgeChunks).edges[:]
		g.edgeChunks++
	}
	edge := &g.edgeSlab[0]
	g.edgeSlab = g.edgeSlab[1:]
	edge.From, edge.To = from, to
	return edge
}

// newSlabNode is NewOVGNode(geo.NewPoint(x, y)) carved from the OVG's node
// chunk; the point lives next to the node.
func (g *OVG) newSlabNode(x, y float64) *OVGNode {
	if g.nodeOwner != nil {
		g = g.nodeOwner
	}
	if len(g.nodeSlab) == 0 {
		g.nodeSlab = g.slab(g.nodeChunks).nodes[:]
		g.nodeChunks++
	}
	slot := &g.nodeSlab[0]
	g.nodeSlab = g.nodeSlab[1:]
	slot.point = geo.Point{X: x, Y: y}
	slot.node.Point = &slot.point
	return &slot.node
}

// newEdgeList is the empty capacity-4 list addEdge starts a node's edges
// with, carved from a chunk. The full slice expression caps it at 4, so a
// node with more edges reallocates and never writes into its neighbour's
// slots.
func (g *OVG) newEdgeList() []*OVGEdge {
	if len(g.edgeListSlab) < 4 {
		g.edgeListSlab = g.slab(g.listChunks).lists[:]
		g.listChunks++
	}
	list := g.edgeListSlab[:0:4]
	g.edgeListSlab = g.edgeListSlab[4:]
	return list
}

type fixedOverlapsCacheEntry struct {
	graph    *layoutgraph.Graph
	nodes    layoutgraph.Nodes
	overlaps map[*layoutgraph.Node]struct{}
}

func (g *OVG) AddNodeUnchecked(node *OVGNode) {
	g.Nodes = append(g.Nodes, node)
	g.OccupiedPoints[*node.Point] = node
}

func (g *OVG) AddNode(node *OVGNode) *OVGNode {
	if occupant, exists := g.OccupiedPoints[*node.Point]; exists {
		return occupant
	} else {
		g.AddNodeUnchecked(node)
		return node
	}
}

func (g *OVG) Connect(nodeA, nodeB *OVGNode) *OVGEdge {
	if nodeA.IsNodeCenter && !nodeB.isPort() || nodeB.IsNodeCenter && !nodeA.isPort() {
		// only ports can connect to center
		return nil
	}

	edge := g.newSlabEdge(nodeA, nodeB)
	edge.index = int32(len(g.Edges))
	g.Edges = append(g.Edges, edge)
	if nodeA.Edges == nil {
		nodeA.Edges = g.newEdgeList()
	}
	nodeA.addEdge(edge)
	if nodeB.Edges == nil {
		nodeB.Edges = g.newEdgeList()
	}
	nodeB.addEdge(edge)
	if edge.isVertical() {
		g.VerticalEdges[nodeA.X] = append(g.VerticalEdges[nodeA.X], edge)
	} else if edge.isHorizontal() {
		g.HorizontalEdges[nodeA.Y] = append(g.HorizontalEdges[nodeA.Y], edge)
	}
	// this distance doesn't change as the OVG nodes don't move around
	// so it is safe to precompute it here and just use it later on during edge routing
	edge.Distance = geo.EuclideanDistance(
		nodeA.X,
		nodeA.Y,
		nodeB.X,
		nodeB.Y,
	)
	return edge
}

func (g *OVG) removeIsolatedNodes(guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	// Charge every node first (a failing step leaves the nodes untouched,
	// as before), then keep the connected nodes in order in place: the
	// OVG owns its node slice and nothing else holds it during the build.
	for range g.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
	}
	origLen := len(g.Nodes)
	kept := 0
	for _, n := range g.Nodes {
		if len(n.Edges) > 0 {
			g.Nodes[kept] = n
			kept++
		}
	}
	clear(g.Nodes[kept:])
	g.Nodes = g.Nodes[:kept]
	if kept < origLen {
		for _, n := range g.Nodes {
			if occ := g.OccupiedPoints[*n.Point]; occ != nil && occ != n && len(occ.Edges) == 0 {
				g.OccupiedPoints[*n.Point] = n
			}
		}
	}
	return guard.check()
}

func NewOVG(nodesInsideBoundingBox []*layoutgraph.Node) *OVG {
	return &OVG{
		NodesInsideBoundingBox: nodesInsideBoundingBox,
		Ports:                  map[*layoutgraph.Node][]*OVGNode{},
		Centers:                map[*layoutgraph.Node]*OVGNode{},
		OccupiedPoints:         map[geo.Point]*OVGNode{},
		VerticalEdges:          map[float64][]*OVGEdge{},
		HorizontalEdges:        map[float64][]*OVGEdge{},
	}
}

func newBuildOVG(nodesInsideBoundingBox []*layoutgraph.Node, guard *ovgBuildGuard) *OVG {
	return new(OVG).initBuild(nodesInsideBoundingBox, guard)
}

func (ovg *OVG) initBuild(nodesInsideBoundingBox []*layoutgraph.Node, guard *ovgBuildGuard) *OVG {
	n := len(nodesInsideBoundingBox)
	estNodes := max(32, n*8)
	estLines := max(16, n*2)
	if cap(ovg.Nodes) < estNodes {
		ovg.Nodes = make([]*OVGNode, 0, estNodes)
		ovg.OccupiedPoints = make(map[geo.Point]*OVGNode, estNodes)
	}
	if ovg.nodeOwner == nil && cap(ovg.Edges) < estNodes*2 {
		ovg.Edges = make([]*OVGEdge, 0, estNodes*2)
	}
	ovg.NodesInsideBoundingBox = nodesInsideBoundingBox
	ovg.Ports = make(map[*layoutgraph.Node][]*OVGNode, max(4, n))
	ovg.Centers = make(map[*layoutgraph.Node]*OVGNode, max(4, n))
	if ovg.nodeOwner == nil {
		ovg.VerticalEdges = make(map[float64][]*OVGEdge, estLines)
		ovg.HorizontalEdges = make(map[float64][]*OVGEdge, estLines)
	}
	ovg.buildGuard = guard
	return ovg
}

func (ovg *OVG) reindexOccupiedPoints() {
	// Merging lanes changes point order and ownership. Rebuild the
	// graph-private index in its existing allocation.
	clear(ovg.OccupiedPoints)
	if ovg.OccupiedPoints == nil {
		ovg.OccupiedPoints = make(map[geo.Point]*OVGNode, len(ovg.Nodes))
	}
	for _, node := range ovg.Nodes {
		ovg.OccupiedPoints[*node.Point] = node
	}
}

func buildOVGFromGraphWithLimits(ctx context.Context, g *layoutgraph.Graph, nearbyNodes []*layoutgraph.Node, limits ovgBuildLimits) (*OVG, error) {
	guard, err := newOVGBuildGuard(ctx, limits)
	if err != nil {
		return nil, err
	}
	return buildOVGFromGraphWithGuard(g, nearbyNodes, guard)
}

func buildOVGFromGraphWithGuard(g *layoutgraph.Graph, nearbyNodes []*layoutgraph.Node, guard *ovgBuildGuard) (*OVG, error) {
	ovg, err := buildOVGFromGraphWithGuardSteps(g, nearbyNodes, guard)
	if flushErr := guard.flushStage(); err == nil && flushErr != nil {
		return nil, flushErr
	}
	return ovg, err
}

func buildOVGFromGraphWithGuardSteps(g *layoutgraph.Graph, nearbyNodes []*layoutgraph.Node, guard *ovgBuildGuard) (*OVG, error) {
	if err := guard.check(); err != nil {
		return nil, err
	}
	orthogonalNodeCapacity, err := checkedOVGSliceCapacity(len(g.Nodes), len(nearbyNodes))
	if err != nil {
		return nil, err
	}
	orthogonalNodes := make([]*layoutgraph.Node, 0, orthogonalNodeCapacity)
	orthogonalNodes = append(orthogonalNodes, nearbyNodes...)

	hierarchies, err := routingHierarchies(g, guard)
	if err != nil {
		return nil, err
	}
	ovg := ovgPool.Get()
	var hierarchyOVGs []*OVG
	var laneNodes int
	seenHierarchies := make(map[*layoutgraph.Hierarchy]struct{})
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		group := hierarchies[n]
		if group == nil {
			orthogonalNodes = append(orthogonalNodes, n)
		} else if _, seen := seenHierarchies[group]; !seen {
			seenHierarchies[group] = struct{}{}
			lanes := &OVG{nodeOwner: ovg}
			hierarchyOVG, err := lanes.buildHierarchyLanes(g, group, guard)
			if err != nil {
				return nil, err
			}
			hierarchyOVGs = append(hierarchyOVGs, hierarchyOVG)
			laneNodes += len(hierarchyOVG.Nodes)
		}
	}

	ovg.initBuild(orthogonalNodes, guard)
	ovg.reserveNodes(laneNodes)
	if err := ovg.addPorts(g, guard); err != nil {
		return nil, err
	}
	for _, hOVG := range hierarchyOVGs {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if err := ovg.mergePorts(hOVG, guard); err != nil {
			return nil, err
		}
	}
	if err := ovg.addNodesIntersections(g, guard); err != nil {
		return nil, err
	}
	for _, hOVG := range hierarchyOVGs {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if err := ovg.mergeNonPorts(hOVG, guard); err != nil {
			return nil, err
		}
	}

	if err := ovg.addEdgesNodes(g, hierarchies, guard); err != nil {
		return nil, err
	}
	if err := ovg.addTreeNodes(g, guard); err != nil {
		return nil, err
	}
	tl, br, err := guard.tightBoundingBox(layoutgraph.Nodes(ovg.NodesInsideBoundingBox))
	if err != nil {
		return nil, err
	}
	if err := ovg.addNewBoundaryLayers(g, tl, br, guard); err != nil {
		return nil, err
	}
	if err := ovg.addPortConnectionNodesAtBoundaries(g, tl, br, guard); err != nil {
		return nil, err
	}
	if err := ovg.addCornerNodes(g, tl, br, guard); err != nil {
		return nil, err
	}
	if err := ovg.addTunnels(g, guard); err != nil {
		return nil, err
	}

	// TODO if any OVG nodes are too close to container edge, split them
	if err := ovg.connectNodes(g, guard); err != nil {
		return nil, err
	}
	if err := ovg.connectPortsToCenter(guard); err != nil {
		return nil, err
	}
	if err := ovg.removeIsolatedNodes(guard); err != nil {
		return nil, err
	}
	if err := ovg.mapNodesToContainer(g, guard); err != nil {
		return nil, err
	}
	if err := ovg.flagNodesNearPorts(guard); err != nil {
		return nil, err
	}
	for i, node := range ovg.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		node.Index = i
	}
	ovg.buildPortGraph = nil
	ovg.buildPortIndex = nil
	ovg.buildPortView = nil
	ovg.buildPortWork = 0
	ovg.immutable = true

	return ovg, nil
}

// For each tala.Node, get the ports and add them as OVG Nodes
func (ovg *OVG) addPorts(g *layoutgraph.Graph, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	// If all of a container's children have no connections, there's no need to consider them for pathing
	skipPathing := make(map[*layoutgraph.Node]struct{})
	for _, children := range g.Containers {
		if err := guard.step(); err != nil {
			return err
		}
		has := false
		for _, child := range children {
			if err := guard.step(); err != nil {
				return err
			}
			if len(child.Edges) > 0 {
				has = true
				break
			}
		}
		if !has {
			for _, child := range children {
				if err := guard.step(); err != nil {
					return err
				}
				skipPathing[child] = struct{}{}
			}
		}
	}

	// Add ports
	for _, node := range ovg.NodesInsideBoundingBox {
		if err := guard.step(); err != nil {
			return err
		}
		if _, ok := skipPathing[node]; ok {
			continue
		}
		if handled, err := ovg.addDirectedFacePorts(node, guard); err != nil {
			return err
		} else if handled {
			continue
		}
		kwTop, kwBot, kwHoriz := keywordFlowFacePortCounts(g, node, guard)
		// most shapes have 12 ports (3 on each side)
		ovg.Ports[node] = make([]*OVGNode, 0, 12+kwTop+kwBot)
		sideDirs := [4]geo.Orientation{geo.Top, geo.Left, geo.Bottom, geo.Right}
		for i, relativePoints := range node.Shape.SnapPointPercentages() {
			if err := guard.step(); err != nil {
				return err
			}
			direction := sideDirs[i]
			faceCount := 0
			if !kwHoriz {
				if direction == geo.Top {
					faceCount = kwTop
				} else if direction == geo.Bottom {
					faceCount = kwBot
				}
			} else {
				if direction == geo.Left {
					faceCount = kwTop
				} else if direction == geo.Right {
					faceCount = kwBot
				}
			}
			if faceCount >= 2 {
				if err := ovg.addUniformFlowFacePorts(node, direction, faceCount, guard); err != nil {
					return err
				}
				continue
			}
			sideLen := node.Width
			if direction == geo.Left || direction == geo.Right {
				sideLen = node.Height
			}
			// On wide mega-hubs (>= 5 flow-face ports), keep only the center
			// port on thin perpendicular side walls so bundles use the wide
			// flow faces instead of crowding the 44px side edge.
			thinHubSide := max(kwTop, kwBot) >= 5 &&
				((!kwHoriz && (direction == geo.Left || direction == geo.Right)) ||
					(kwHoriz && (direction == geo.Top || direction == geo.Bottom))) &&
				sideLen < 60.0
			mid := len(relativePoints) / 2
			for j, point := range relativePoints {
				if err := guard.step(); err != nil {
					return err
				}
				if thinHubSide && j != mid {
					continue
				}
				port, err := guard.addPoint(ovg, geo.NewPoint(node.TopLeft.X+math.Round(node.Width*point.XPercentage), node.TopLeft.Y+math.Round(node.Height*point.YPercentage)))
				if err != nil {
					return err
				}
				ovg.Ports[node] = append(ovg.Ports[node], port)
				port.addPortOwner(node, direction, (kwTop >= 2 || kwBot >= 2) && j == mid)
			}
		}

		ports := ovg.Ports[node]
		if kwTop < 2 && kwBot < 2 {
			for _, index := range node.Shape.CenterPortIndices() {
				if err := guard.step(); err != nil {
					return err
				}
				ports[index].setCenterPort(node)
			}
		}

		if err := ovg.addElasticMultiPorts(g, node, guard); err != nil {
			return err
		}
	}
	if guard.elasticMultiPorts {
		if err := ovg.addElasticAlignedPeerPorts(g, skipPathing, guard); err != nil {
			return err
		}
	}
	return guard.check()
}

func keywordFlowFacePortCounts(g *layoutgraph.Graph, node *layoutgraph.Node, guard *ovgBuildGuard) (upstream, downstream int, horizontal bool) {
	if !guard.keywordFacePorts || g == nil || node == nil || node.TopLeft == nil || !g.HasHierarchyKeyword(node.Container) ||
		node.IsContainer() || node.IsTable() || node.IsClass() || node.IsInvisible ||
		node.Is3D || node.IsMultiple || !node.Shape.IsRectangular() ||
		node.ShapeType() == shape.REAL_SQUARE_TYPE || len(node.Edges) < 2 {
		return 0, 0, false
	}
	dir := g.Direction(node.Container)
	horizontal = dir.IsHorizontal()
	faceLen := node.Width
	if horizontal {
		faceLen = node.Height
	}
	slots := int(math.Floor((faceLen-32.0)/24.0)) + 1
	if slots < 2 {
		return 0, 0, false
	}
	inDeg, outDeg, undirDeg := 0, 0, 0
	for _, e := range node.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() {
			continue
		}
		if f, t, directed := e.DirectedEndpoints(); directed {
			if f == node {
				outDeg++
			} else if t == node {
				inDeg++
			}
		} else {
			undirDeg++
		}
	}
	upNeed := inDeg + (undirDeg+1)/2
	downNeed := outDeg + undirDeg/2
	if dir == geo.Top || dir == geo.Left {
		upNeed, downNeed = downNeed, upNeed
	}
	capSlots := min(maxDynamicFacePorts, slots)
	if upNeed >= 2 {
		upstream = min(upNeed, capSlots)
	}
	if downNeed >= 2 {
		downstream = min(downNeed, capSlots)
	}
	return upstream, downstream, horizontal
}

func (ovg *OVG) addUniformFlowFacePorts(node *layoutgraph.Node, side geo.Orientation, count int, guard *ovgBuildGuard) error {
	faceLen := node.Width
	if side == geo.Left || side == geo.Right {
		faceLen = node.Height
	}
	usable := faceLen - 32.0
	for j := 0; j < count; j++ {
		if err := guard.step(); err != nil {
			return err
		}
		offset := math.Round(16.0 + usable*float64(j)/float64(count-1))
		pt := geo.NewPoint(node.TopLeft.X+offset, node.TopLeft.Y)
		switch side {
		case geo.Bottom:
			pt.Y = node.TopLeft.Y + node.Height
		case geo.Left:
			pt.X, pt.Y = node.TopLeft.X, node.TopLeft.Y+offset
		case geo.Right:
			pt.X, pt.Y = node.TopLeft.X+node.Width, node.TopLeft.Y+offset
		}
		port, err := guard.addPoint(ovg, pt)
		if err != nil {
			return err
		}
		ovg.Ports[node] = append(ovg.Ports[node], port)
		port.addPortOwner(node, side, true)
	}
	return nil
}

func isElasticMultiPortShape(node *layoutgraph.Node) bool {
	if node == nil || node.Shape == nil {
		return false
	}
	if node.Shape.IsRectangular() {
		return true
	}
	switch node.ShapeType() {
	case shape.PACKAGE_TYPE, shape.DOCUMENT_TYPE, shape.STORED_DATA_TYPE, shape.PAGE_TYPE, shape.STEP_TYPE:
		return true
	default:
		return false
	}
}

// elasticMultiPortFaceSpan returns the safe flat-outline span [lo, hi] along a
// node face where extra OVG ports sit cleanly on the shape boundary (avoiding
// package tabs, page dog-ears, document waves, stored-data curves, and step chevrons).
func elasticMultiPortFaceSpan(node *layoutgraph.Node, dir geo.Orientation) (lo, hi float64, ok bool) {
	const inset = 14.0
	w, h := node.Width, node.Height
	switch node.ShapeType() {
	case shape.PACKAGE_TYPE:
		switch dir {
		case geo.Top:
			return 0, 0, false
		case geo.Bottom:
			return inset, w - inset, true
		case geo.Left, geo.Right:
			topH := math.Min(55.0, 0.2*h)
			return topH + inset, h - inset, true
		}
	case shape.PAGE_TYPE:
		const corner = 28.0
		switch dir {
		case geo.Top:
			return inset, w - corner, true
		case geo.Right:
			return corner, h - inset, true
		case geo.Bottom:
			return inset, w - inset, true
		case geo.Left:
			return inset, h - inset, true
		}
	case shape.DOCUMENT_TYPE:
		switch dir {
		case geo.Top:
			return inset, w - inset, true
		case geo.Left, geo.Right:
			return inset, 0.80*h - inset, true
		case geo.Bottom:
			return 0, 0, false
		}
	case shape.STORED_DATA_TYPE:
		switch dir {
		case geo.Top, geo.Bottom:
			return 30.0, w - inset, true
		case geo.Left, geo.Right:
			return 0, 0, false
		}
	case shape.STEP_TYPE:
		switch dir {
		case geo.Top, geo.Bottom:
			return inset, w - 35.0 - inset, true
		case geo.Left, geo.Right:
			return 0, 0, false
		}
	default:
		if node.Shape.IsRectangular() {
			if dir == geo.Top || dir == geo.Bottom {
				return inset, w - inset, true
			}
			return inset, h - inset, true
		}
	}
	return 0, 0, false
}

// IsElasticMultiPortCandidate reports whether node is eligible to receive extra
// flat-face ports under WithElasticMultiPorts.
func IsElasticMultiPortCandidate(g *layoutgraph.Graph, node *layoutgraph.Node) bool {
	if node == nil || node.IsContainer() || len(node.Edges) < 3 ||
		node.IsInvisible || node.Is3D || node.IsMultiple ||
		node.IsTable() || node.IsClass() || node.Hierarchy != nil || node.ShapeType() == shape.REAL_SQUARE_TYPE ||
		!isElasticMultiPortShape(node) || (g != nil && ((g.NodeToTree != nil && g.NodeToTree[node] != nil) || g.IsTreeSentinel(node))) {
		return false
	}
	const minPitch = 24.0
	for _, dir := range []geo.Orientation{geo.Top, geo.Bottom, geo.Left, geo.Right} {
		lo, hi, ok := elasticMultiPortFaceSpan(node, dir)
		if ok && hi-lo >= 4*minPitch {
			return true
		}
	}
	return false
}

// addElasticMultiPorts supplements the fixed snap points on wide or tall flat
// faces of leaves carrying >= 3 incident edges when WithElasticMultiPorts is
// enabled on the routing context.
func (ovg *OVG) addElasticMultiPorts(g *layoutgraph.Graph, node *layoutgraph.Node, guard *ovgBuildGuard) error {
	if !guard.elasticMultiPorts || !IsElasticMultiPortCandidate(g, node) {
		return nil
	}
	const (
		minPitch    = 24.0
		minExisting = 18.0
	)
	existing := make(map[*OVGNode]struct{}, len(ovg.Ports[node])+16)
	for _, p := range ovg.Ports[node] {
		existing[p] = struct{}{}
	}
	addExtra := func(dir geo.Orientation, makePt func(offset float64) *geo.Point) error {
		lo, hi, ok := elasticMultiPortFaceSpan(node, dir)
		if !ok || hi <= lo {
			return nil
		}
		span := hi - lo
		maxSlots := int(math.Floor(span/minPitch)) + 1
		if maxSlots < 5 {
			return nil
		}
		if maxSlots > 9 {
			maxSlots = 9
		}
		capByDeg := len(node.Edges) + 1
		if capByDeg < 5 {
			capByDeg = 5
		}
		if maxSlots > capByDeg {
			maxSlots = capByDeg
		}
		if maxSlots < 5 {
			return nil
		}
		// Collect coordinates of ports already placed on this face so new ports
		// maintain >= minExisting pixel spacing and never crowd existing snap points.
		var faceCoords []float64
		for _, p := range ovg.Ports[node] {
			if p == nil || p.Point == nil {
				continue
			}
			switch dir {
			case geo.Top:
				if math.Abs(p.Point.Y-node.TopLeft.Y) <= 1.0 {
					faceCoords = append(faceCoords, p.Point.X-node.TopLeft.X)
				}
			case geo.Bottom:
				if math.Abs(p.Point.Y-(node.TopLeft.Y+node.Height)) <= 1.0 {
					faceCoords = append(faceCoords, p.Point.X-node.TopLeft.X)
				}
			case geo.Left:
				if math.Abs(p.Point.X-node.TopLeft.X) <= 1.0 {
					faceCoords = append(faceCoords, p.Point.Y-node.TopLeft.Y)
				}
			case geo.Right:
				if math.Abs(p.Point.X-(node.TopLeft.X+node.Width)) <= 1.0 {
					faceCoords = append(faceCoords, p.Point.Y-node.TopLeft.Y)
				}
			}
		}
		for s := 0; s < maxSlots; s++ {
			offset := math.Round(lo + float64(s)*span/float64(maxSlots-1))
			tooClose := false
			for _, c := range faceCoords {
				if math.Abs(offset-c) < minExisting {
					tooClose = true
					break
				}
			}
			if tooClose {
				continue
			}
			if err := guard.step(); err != nil {
				return err
			}
			port, err := guard.addPoint(ovg, makePt(offset))
			if err != nil {
				return err
			}
			if _, dup := existing[port]; dup {
				continue
			}
			existing[port] = struct{}{}
			faceCoords = append(faceCoords, offset)
			ovg.Ports[node] = append(ovg.Ports[node], port)
			port.addPortOwner(node, dir, false)
		}
		return nil
	}
	if err := addExtra(geo.Top, func(off float64) *geo.Point {
		return geo.NewPoint(node.TopLeft.X+off, node.TopLeft.Y)
	}); err != nil {
		return err
	}
	if err := addExtra(geo.Bottom, func(off float64) *geo.Point {
		return geo.NewPoint(node.TopLeft.X+off, node.TopLeft.Y+node.Height)
	}); err != nil {
		return err
	}
	if err := addExtra(geo.Left, func(off float64) *geo.Point {
		return geo.NewPoint(node.TopLeft.X, node.TopLeft.Y+off)
	}); err != nil {
		return err
	}
	return addExtra(geo.Right, func(off float64) *geo.Point {
		return geo.NewPoint(node.TopLeft.X+node.Width, node.TopLeft.Y+off)
	})
}

// addElasticAlignedPeerPorts projects facing peer ports onto flat faces of
// wide elastic multi-port candidates (such as bus bars) when a direct straight
// drop falls between uniform multi-port slots.
func (ovg *OVG) addElasticAlignedPeerPorts(g *layoutgraph.Graph, skipPathing map[*layoutgraph.Node]struct{}, guard *ovgBuildGuard) error {
	const (
		minAlignGap   = 4.0
		maxAddedFace  = 8
		faceTolerance = 1.0
	)
	for _, node := range ovg.NodesInsideBoundingBox {
		if err := guard.step(); err != nil {
			return err
		}
		if _, skip := skipPathing[node]; skip || !IsElasticMultiPortCandidate(g, node) || node.TopLeft == nil {
			continue
		}
		x0, y0 := node.TopLeft.X, node.TopLeft.Y
		x1, y1 := x0+node.Width, y0+node.Height

		existing := make(map[*OVGNode]struct{}, len(ovg.Ports[node])+16)
		var faceCoords [4][]float64
		for _, p := range ovg.Ports[node] {
			if p == nil || p.Point == nil {
				continue
			}
			existing[p] = struct{}{}
			if math.Abs(p.Point.Y-y0) <= faceTolerance {
				faceCoords[0] = append(faceCoords[0], p.Point.X-x0)
			}
			if math.Abs(p.Point.Y-y1) <= faceTolerance {
				faceCoords[1] = append(faceCoords[1], p.Point.X-x0)
			}
			if math.Abs(p.Point.X-x0) <= faceTolerance {
				faceCoords[2] = append(faceCoords[2], p.Point.Y-y0)
			}
			if math.Abs(p.Point.X-x1) <= faceTolerance {
				faceCoords[3] = append(faceCoords[3], p.Point.Y-y0)
			}
		}
		var addedFace [4]int

		for _, e := range node.Edges {
			if e == nil || e.IsInvisible || e.IsLoop() {
				continue
			}
			peer := node.Adjacent(e)
			if peer == nil || peer == node || peer.TopLeft == nil || peer.IsDescendantOf(node) || node.IsDescendantOf(peer) {
				continue
			}
			px0, py0 := peer.TopLeft.X, peer.TopLeft.Y
			px1, py1 := px0+peer.Width, py0+peer.Height
			var dir geo.Orientation
			var faceIdx int
			switch {
			case py1 <= y0+faceTolerance:
				dir, faceIdx = geo.Top, 0
			case py0 >= y1-faceTolerance:
				dir, faceIdx = geo.Bottom, 1
			case px1 <= x0+faceTolerance:
				dir, faceIdx = geo.Left, 2
			case px0 >= x1-faceTolerance:
				dir, faceIdx = geo.Right, 3
			default:
				continue
			}
			if addedFace[faceIdx] >= maxAddedFace {
				continue
			}
			lo, hi, ok := elasticMultiPortFaceSpan(node, dir)
			if !ok || hi <= lo {
				continue
			}
			for _, pp := range ovg.Ports[peer] {
				if addedFace[faceIdx] >= maxAddedFace {
					break
				}
				if pp == nil || pp.Point == nil {
					continue
				}
				var offset float64
				var pt *geo.Point
				switch dir {
				case geo.Top:
					if math.Abs(pp.Point.Y-py1) > faceTolerance {
						continue
					}
					offset = math.Round(pp.Point.X - x0)
					pt = geo.NewPoint(x0+offset, y0)
				case geo.Bottom:
					if math.Abs(pp.Point.Y-py0) > faceTolerance {
						continue
					}
					offset = math.Round(pp.Point.X - x0)
					pt = geo.NewPoint(x0+offset, y1)
				case geo.Left:
					if math.Abs(pp.Point.X-px1) > faceTolerance {
						continue
					}
					offset = math.Round(pp.Point.Y - y0)
					pt = geo.NewPoint(x0, y0+offset)
				case geo.Right:
					if math.Abs(pp.Point.X-px0) > faceTolerance {
						continue
					}
					offset = math.Round(pp.Point.Y - y0)
					pt = geo.NewPoint(x1, y0+offset)
				}
				if offset < lo || offset > hi {
					continue
				}
				tooClose := false
				for _, c := range faceCoords[faceIdx] {
					if math.Abs(offset-c) < minAlignGap {
						tooClose = true
						break
					}
				}
				if tooClose {
					continue
				}
				if err := guard.step(); err != nil {
					return err
				}
				port, err := guard.addPoint(ovg, pt)
				if err != nil {
					return err
				}
				if _, dup := existing[port]; dup {
					continue
				}
				existing[port] = struct{}{}
				faceCoords[faceIdx] = append(faceCoords[faceIdx], offset)
				ovg.Ports[node] = append(ovg.Ports[node], port)
				port.addPortOwner(node, dir, false)
				addedFace[faceIdx]++
			}
		}
	}
	return guard.check()
}

// For all OVG Nodes added from ports, take their x/y cartesian product to create a grid of OVG Nodes
func (ovg *OVG) addNodesIntersections(g *layoutgraph.Graph, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	xCandidates := make(map[float64]struct{})
	yCandidates := make(map[float64]struct{})

	for _, node := range ovg.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
		xCandidates[node.Point.X] = struct{}{}
		yCandidates[node.Point.Y] = struct{}{}
	}

	return ovg.addIntersections(g, xCandidates, yCandidates, guard)
}

func (ovg *OVG) addIntersections(g *layoutgraph.Graph, xs, ys map[float64]struct{}, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	candidateCount, err := checkedOVGIntersectionCount(len(xs), len(ys))
	if err != nil {
		return err
	}
	// Reserve the complete Cartesian product before allocating its orderings or
	// entering the loop. This makes a limit failure deterministic and cheap.
	if err := guard.reserveCandidates(candidateCount); err != nil {
		return err
	}
	if err := guard.reserveWork(candidateCount); err != nil {
		return err
	}

	xOrder := make([]float64, 0, len(xs))
	for x := range xs {
		if err := guard.check(); err != nil {
			return err
		}
		xOrder = append(xOrder, x)
	}
	if err := guard.reserveSortWork(len(xOrder)); err != nil {
		return err
	}
	xsort.Ordered(xOrder)

	yOrder := make([]float64, 0, len(ys))
	for y := range ys {
		if err := guard.check(); err != nil {
			return err
		}
		yOrder = append(yOrder, y)
	}
	if err := guard.reserveSortWork(len(yOrder)); err != nil {
		return err
	}
	xsort.Ordered(yOrder)

	graphNodes := layoutgraph.Nodes(g.Nodes)
	fixedOverlaps, err := ovg.fixedOverlapsForBuild(g, graphNodes, guard)
	if err != nil {
		return err
	}
	portIndex, _, err := ovg.portIndexAndView(g, fixedOverlaps, guard)
	if err != nil {
		return err
	}
	proximityIndex, err := newOVGPointProximityIndex(g, xOrder, guard)
	if err != nil {
		return err
	}
	return ovg.addIntersectionCandidates(xOrder, yOrder, portIndex, proximityIndex, guard)
}

func (ovg *OVG) portIndexAndView(g *layoutgraph.Graph, fixedOverlaps map[*layoutgraph.Node]struct{}, guard *ovgBuildGuard) (*ovgPortIndex, *ovgPortView, error) {
	if ovg.buildPortIndex != nil && ovg.buildPortGraph == g {
		if err := guard.stepN(ovg.buildPortWork); err != nil {
			return nil, nil, err
		}
		return ovg.buildPortIndex, ovg.buildPortView, nil
	}
	workBefore := guard.work
	portIndex, err := newOVGPortIndex(ovg.Ports, g, fixedOverlaps, guard)
	if err != nil {
		return nil, nil, err
	}
	view := newOVGPortView(ovg, portIndex)
	ovg.buildPortGraph = g
	ovg.buildPortIndex = portIndex
	ovg.buildPortView = view
	ovg.buildPortWork = guard.work - workBefore
	return portIndex, view, nil
}

// For each edge in tala.Edges, add nodes on the edge perimeter (bounding box) and half-way through the bounding box
func (ovg *OVG) addEdgesNodes(g *layoutgraph.Graph, hierarchies map[*layoutgraph.Node]*layoutgraph.Hierarchy, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	graphNodes := layoutgraph.Nodes(g.Nodes)
	fixedOverlaps, err := ovg.fixedOverlapsForBuild(g, graphNodes, guard)
	if err != nil {
		return err
	}
	portIndex, view, err := ovg.portIndexAndView(g, fixedOverlaps, guard)
	if err != nil {
		return err
	}
	near := newOVGNearScan(g.Nodes)
	if err := near.indexGrid(guard); err != nil {
		return err
	}
	if err := ovg.addEdgeFillPointsWithViews(g, hierarchies, portIndex, view, &near, guard); err != nil {
		return err
	}
	return ovg.addCorridorLanePoints(g, hierarchies, portIndex, view, &near, guard)
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

type corridorBandKey struct {
	horizontal bool
	lo, hi     float64
}

type corridorEdgeSpan struct {
	from, to *layoutgraph.Node
	minSpan  float64
	maxSpan  float64
}

type corridorBand struct {
	lo, hi float64
	edges  []corridorEdgeSpan
	coords map[float64]struct{}
}

// corridorDisjointOverlapDemand counts how many endpoint-disjoint edges in
// edges compete for overlapping transverse intervals (requiring separate
// parallel lanes rather than a shared fan-in/fan-out bus), bounded by
// maxDemand and charged to guard.
func corridorDisjointOverlapDemand(edges []corridorEdgeSpan, maxDemand int, guard *ovgBuildGuard) (int, error) {
	if len(edges) < 2 {
		return 0, guard.check()
	}
	demand := 0
	for i := range edges {
		if err := guard.step(); err != nil {
			return 0, err
		}
		a := edges[i]
		overlapping := 1
		for j := range edges {
			if err := guard.step(); err != nil {
				return 0, err
			}
			if i == j {
				continue
			}
			b := edges[j]
			if a.from == b.from || a.from == b.to || a.to == b.from || a.to == b.to {
				continue
			}
			if a.maxSpan+pathNodeProximityFloor >= b.minSpan && b.maxSpan+pathNodeProximityFloor >= a.minSpan {
				overlapping++
				if overlapping >= maxDemand {
					return maxDemand, nil
				}
			}
		}
		if overlapping > demand {
			demand = overlapping
		}
	}
	if demand < 2 {
		return 0, nil
	}
	return demand, nil
}

// disjointSeparatedContainers walks up from a and b while staying disjoint from
// the other node and returns the highest pair of disjoint ancestor containers
// whose bounds leave a clear finite positive gap along the requested axis
// (vertical=true checks Y separation, vertical=false checks X separation).
func disjointSeparatedContainers(a, b *layoutgraph.Node, vertical bool, guard *ovgBuildGuard) (lo, hi float64, ok bool, err error) {
	if a == nil || b == nil || a.TopLeft == nil || b.TopLeft == nil {
		return 0, 0, false, nil
	}
	gapOf := func(n1, n2 *layoutgraph.Node) (float64, float64, bool) {
		if n1 == nil || n2 == nil || !n1.IsContainer() || !n2.IsContainer() ||
			n1.TopLeft == nil || n2.TopLeft == nil ||
			n1.Width <= 0 || n1.Height <= 0 || n2.Width <= 0 || n2.Height <= 0 {
			return 0, 0, false
		}
		var lo1, hi1, lo2, hi2 float64
		if vertical {
			lo1, hi1 = n1.TopLeft.Y, n1.TopLeft.Y+n1.Height
			lo2, hi2 = n2.TopLeft.Y, n2.TopLeft.Y+n2.Height
		} else {
			lo1, hi1 = n1.TopLeft.X, n1.TopLeft.X+n1.Width
			lo2, hi2 = n2.TopLeft.X, n2.TopLeft.X+n2.Width
		}
		if !isFiniteFloat(lo1) || !isFiniteFloat(hi1) || !isFiniteFloat(lo2) || !isFiniteFloat(hi2) {
			return 0, 0, false
		}
		if hi1 < lo2 && isFiniteFloat(lo2-hi1) {
			return hi1, lo2, true
		}
		if hi2 < lo1 && isFiniteFloat(lo1-hi2) {
			return hi2, lo1, true
		}
		return 0, 0, false
	}

	// Collect full ancestor sets in O(depth) so disjointness is checked in O(1)
	// and every traversal step is charged to guard.
	ancASet := make(map[*layoutgraph.Node]struct{}, 4)
	for cur := a; cur != nil; cur = cur.OwningContainer() {
		if err := guard.step(); err != nil {
			return 0, 0, false, err
		}
		ancASet[cur] = struct{}{}
	}
	ancBSet := make(map[*layoutgraph.Node]struct{}, 4)
	for cur := b; cur != nil; cur = cur.OwningContainer() {
		if err := guard.step(); err != nil {
			return 0, 0, false, err
		}
		ancBSet[cur] = struct{}{}
	}

	var ancA []*layoutgraph.Node
	for cur := a; cur != nil; cur = cur.OwningContainer() {
		if err := guard.step(); err != nil {
			return 0, 0, false, err
		}
		if _, shared := ancBSet[cur]; shared {
			break
		}
		if cur.IsContainer() {
			ancA = append(ancA, cur)
		}
	}
	var ancB []*layoutgraph.Node
	for cur := b; cur != nil; cur = cur.OwningContainer() {
		if err := guard.step(); err != nil {
			return 0, 0, false, err
		}
		if _, shared := ancASet[cur]; shared {
			break
		}
		if cur.IsContainer() {
			ancB = append(ancB, cur)
		}
	}
	// Prefer the highest disjoint ancestor container pair (largest ia+ib, symmetric
	// under swapping a and b, breaking ties by smaller span then lower lo).
	bestRank := -1
	bestSpan := math.Inf(1)
	var bestLo, bestHi float64
	for ia, ca := range ancA {
		for ib, cb := range ancB {
			if err := guard.step(); err != nil {
				return 0, 0, false, err
			}
			cLo, cHi, sep := gapOf(ca, cb)
			if !sep {
				continue
			}
			rank := ia + ib
			span := cHi - cLo
			if rank > bestRank || (rank == bestRank && (span < bestSpan || (span == bestSpan && cLo < bestLo))) {
				bestRank = rank
				bestSpan = span
				bestLo, bestHi = cLo, cHi
			}
		}
	}
	if bestRank >= 0 {
		return bestLo, bestHi, true, nil
	}
	return 0, 0, false, nil
}

// hasMultipleCorridorTracks reports whether at least two well-separated
// (> 2*pathNodeProximityFloor apart) parallel OVG tracks already exist
// strictly inside (lo, hi) within the transverse span [spanLo, spanHi].
func (ovg *OVG) hasMultipleCorridorTracks(horizontal bool, lo, hi, spanLo, spanHi float64, guard *ovgBuildGuard) (bool, error) {
	innerLo := lo + pathNodeProximityFloor
	innerHi := hi - pathNodeProximityFloor
	if innerLo >= innerHi {
		return false, guard.check()
	}
	minTrack, maxTrack := math.Inf(1), math.Inf(-1)
	for _, n := range ovg.Nodes {
		if err := guard.step(); err != nil {
			return false, err
		}
		if n == nil || n.Point == nil {
			continue
		}
		var primary, secondary float64
		if horizontal {
			primary, secondary = n.Point.Y, n.Point.X
		} else {
			primary, secondary = n.Point.X, n.Point.Y
		}
		if primary <= innerLo || primary >= innerHi || secondary < spanLo || secondary > spanHi {
			continue
		}
		if primary < minTrack {
			minTrack = primary
		}
		if primary > maxTrack {
			maxTrack = primary
		}
		if maxTrack-minTrack > 2*pathNodeProximityFloor {
			return true, nil
		}
	}
	return false, nil
}

// addCorridorLanePoints populates multiple parallel orthogonal tracks inside
// spacious lane-starved inter-container gaps shared by >= 2 endpoint-disjoint
// edges with overlapping transverse spans when fewer than 2 well-separated
// tracks already exist inside the gap.
func (ovg *OVG) addCorridorLanePoints(g *layoutgraph.Graph, hierarchies map[*layoutgraph.Node]*layoutgraph.Hierarchy, portIndex *ovgPortIndex, view *ovgPortView, near *ovgNearScan, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	const minCorridorSpan = 2 * layoutgraph.MinRouteNodeClearance
	const maxCorridorLanes = 4

	bands := make(map[corridorBandKey]*corridorBand)
	addBand := func(horizontal bool, lo, hi float64, from, to *layoutgraph.Node) error {
		if !isFiniteFloat(lo) || !isFiniteFloat(hi) || !isFiniteFloat(hi-lo) || hi-lo < minCorridorSpan {
			return nil
		}
		key := corridorBandKey{horizontal: horizontal, lo: math.Round(lo), hi: math.Round(hi)}
		b := bands[key]
		if b == nil {
			b = &corridorBand{lo: lo, hi: hi, coords: make(map[float64]struct{})}
			bands[key] = b
		} else {
			b.lo = math.Max(b.lo, lo)
			b.hi = math.Min(b.hi, hi)
		}
		spanMin, spanMax := math.Inf(1), math.Inf(-1)
		for _, endpoint := range [2]*layoutgraph.Node{from, to} {
			for _, port := range ovg.Ports[endpoint] {
				if err := guard.step(); err != nil {
					return err
				}
				if port == nil || port.Point == nil {
					continue
				}
				var c float64
				if horizontal {
					c = port.Point.X
				} else {
					c = port.Point.Y
				}
				if !isFiniteFloat(c) {
					continue
				}
				b.coords[c] = struct{}{}
				if c < spanMin {
					spanMin = c
				}
				if c > spanMax {
					spanMax = c
				}
			}
		}
		if spanMin <= spanMax {
			b.edges = append(b.edges, corridorEdgeSpan{from: from, to: to, minSpan: spanMin, maxSpan: spanMax})
		}
		return nil
	}

	for _, edge := range g.Edges {
		if err := guard.step(); err != nil {
			return err
		}
		if edge == nil || edge.IsLoop() || edge.IsInvisible {
			continue
		}
		if group := hierarchies[edge.From]; group != nil && group == hierarchies[edge.To] {
			continue
		}
		lo, hi, ok, err := disjointSeparatedContainers(edge.From, edge.To, true, guard)
		if err != nil {
			return err
		}
		if ok {
			if err := addBand(true, lo, hi, edge.From, edge.To); err != nil {
				return err
			}
		}
		lo, hi, ok, err = disjointSeparatedContainers(edge.From, edge.To, false, guard)
		if err != nil {
			return err
		}
		if ok {
			if err := addBand(false, lo, hi, edge.From, edge.To); err != nil {
				return err
			}
		}
	}
	if len(bands) == 0 {
		return guard.check()
	}

	// Sort all band keys before guarded demand checks so budget consumption is
	// independent of Go map iteration order.
	if err := guard.reserveWork(uint64(len(bands))); err != nil {
		return err
	}
	keys := make([]corridorBandKey, 0, len(bands))
	for k := range bands {
		keys = append(keys, k)
	}
	if err := guard.reserveSortWork(len(keys)); err != nil {
		return err
	}
	xsort.SharedFunc(keys, func(a, b corridorBandKey) int {
		if a.horizontal != b.horizontal {
			if a.horizontal {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.lo, b.lo); c != 0 {
			return c
		}
		return cmp.Compare(a.hi, b.hi)
	})

	for _, k := range keys {
		if err := guard.step(); err != nil {
			return err
		}
		b := bands[k]
		span := b.hi - b.lo
		if !isFiniteFloat(b.lo) || !isFiniteFloat(b.hi) || !isFiniteFloat(span) || span < minCorridorSpan || len(b.coords) == 0 {
			continue
		}
		demand, err := corridorDisjointOverlapDemand(b.edges, maxCorridorLanes, guard)
		if err != nil {
			return err
		}
		if demand < 2 {
			continue
		}
		maxLanes := int(math.Floor(span/ovgPadding)) - 1
		if maxLanes < 2 {
			maxLanes = 2
		}
		lanes := min(demand, min(maxLanes, maxCorridorLanes))
		step := span / float64(lanes+1)
		if !isFiniteFloat(step) || step <= pathNodeProximityFloor+1 {
			continue
		}
		if err := guard.reserveWork(uint64(len(b.coords))); err != nil {
			return err
		}
		coords := make([]float64, 0, len(b.coords))
		for c := range b.coords {
			coords = append(coords, c)
		}
		if err := guard.reserveSortWork(len(coords)); err != nil {
			return err
		}
		xsort.Ordered(coords)

		hasMultiple, err := ovg.hasMultipleCorridorTracks(k.horizontal, b.lo, b.hi, coords[0], coords[len(coords)-1], guard)
		if err != nil {
			return err
		}
		if hasMultiple {
			continue
		}

		for lane := 1; lane <= lanes; lane++ {
			lanePos := b.lo + step*float64(lane)
			if !isFiniteFloat(lanePos) {
				continue
			}
			for _, c := range coords {
				var pt geo.Point
				if k.horizontal {
					pt = geo.Point{X: c, Y: lanePos}
				} else {
					pt = geo.Point{X: lanePos, Y: c}
				}
				nearNode, units := near.nearCounted(&pt)
				units++
				if nearNode {
					if err := guard.stepN(units); err != nil {
						return err
					}
					continue
				}
				unobstructed, more := view.unobstructedCounted(&pt, portIndex.ownersByX[pt.X], portIndex.ownersByY[pt.Y], 1)
				if err := guard.stepN(units + more); err != nil {
					return err
				}
				if unobstructed {
					if _, err := guard.addCoords(ovg, pt.X, pt.Y); err != nil {
						return err
					}
				}
			}
		}
	}
	return guard.check()
}

// addEdgeFillPoints is the edge loop of addEdgesNodes. Each fill point's
// proximity and port visibility are evaluated without the guard, and their
// steps charged with one stepN before the point is added.
func (ovg *OVG) addEdgeFillPoints(g *layoutgraph.Graph, hierarchies map[*layoutgraph.Node]*layoutgraph.Hierarchy, portIndex *ovgPortIndex, guard *ovgBuildGuard) error {
	near := newOVGNearScan(g.Nodes)
	return ovg.addEdgeFillPointsWithViews(g, hierarchies, portIndex, newOVGPortView(ovg, portIndex), &near, guard)
}

func (ovg *OVG) addEdgeFillPointsWithViews(g *layoutgraph.Graph, hierarchies map[*layoutgraph.Node]*layoutgraph.Hierarchy, portIndex *ovgPortIndex, view *ovgPortView, near *ovgNearScan, guard *ovgBuildGuard) error {
	fillPoints := make([]geo.Point, 0, 32)
	for _, edge := range g.Edges {
		if err := guard.step(); err != nil {
			return err
		}
		if edge.IsLoop() {
			continue
		}
		if group := hierarchies[edge.From]; group != nil && group == hierarchies[edge.To] {
			// The hierarchy already supplies lanes between these endpoints.
			continue
		}
		var err error
		fillPoints, err = ovg.appendPerimeterPoints(fillPoints[:0], edge.From, edge.To, guard)
		if err != nil {
			return err
		}
		fillPoints, err = ovg.appendHalfwayPoints(fillPoints, edge.From, edge.To, guard)
		if err != nil {
			return err
		}
		for i := range fillPoints {
			fillPoint := &fillPoints[i]
			// The stepped loop's two steps, pointNearGraphNode, then
			// hasUnobstructedLineToPorts(1).
			nearNode, units := near.nearCounted(fillPoint)
			units += 2
			if nearNode {
				if err := guard.stepN(units); err != nil {
					return err
				}
				continue
			}
			unobstructed, more := view.unobstructedCounted(fillPoint, portIndex.ownersByX[fillPoint.X], portIndex.ownersByY[fillPoint.Y], 1)
			if err := guard.stepN(units + more); err != nil {
				return err
			}
			if unobstructed {
				if _, err := guard.addCoords(ovg, fillPoint.X, fillPoint.Y); err != nil {
					return err
				}
			}
		}
	}
	return guard.check()
}

func (ovg *OVG) appendPerimeterPoints(dst []geo.Point, node, otherNode *layoutgraph.Node, guard *ovgBuildGuard) ([]geo.Point, error) {
	top := math.Min(node.TopLeft.Y, otherNode.TopLeft.Y) - overshootAmount
	bottom := math.Max(node.TopLeft.Y+node.Height, otherNode.TopLeft.Y+otherNode.Height) + overshootAmount
	left := math.Min(node.TopLeft.X, otherNode.TopLeft.X) - overshootAmount
	right := math.Max(node.TopLeft.X+node.Width, otherNode.TopLeft.X+otherNode.Width) + overshootAmount

	pair := [2]*layoutgraph.Node{node, otherNode}
	for _, graphNode := range pair {
		if err := guard.step(); err != nil {
			return nil, err
		}
		ownerPorts := ovg.Ports[graphNode]
		// Deduplicate ports once per orientation while preserving exact guard
		// charges and point emission order (Top, Bottom, Left, Right).
		var dedupBuf [32]*OVGNode
		var dedup []*OVGNode
		if len(ownerPorts) <= len(dedupBuf) {
			dedup = dedupBuf[:0]
			for _, port := range ownerPorts {
				dup := false
				for _, s := range dedup {
					if s == port {
						dup = true
						break
					}
				}
				if !dup {
					dedup = append(dedup, port)
				}
			}
		} else {
			seen := make(map[*OVGNode]struct{}, len(ownerPorts))
			dedup = make([]*OVGNode, 0, len(ownerPorts))
			for _, port := range ownerPorts {
				if _, ok := seen[port]; !ok {
					seen[port] = struct{}{}
					dedup = append(dedup, port)
				}
			}
		}
		portCount := uint64(len(ownerPorts))
		// Top
		if err := guard.stepN(portCount); err != nil {
			return nil, err
		}
		for _, portNode := range dedup {
			if portNode.hasPortDirection(graphNode, geo.Top) {
				if err := guard.step(); err != nil {
					return nil, err
				}
				dst = append(dst, geo.Point{X: portNode.Point.X, Y: top})
			}
		}
		// Bottom
		if err := guard.stepN(portCount); err != nil {
			return nil, err
		}
		for _, portNode := range dedup {
			if portNode.hasPortDirection(graphNode, geo.Bottom) {
				if err := guard.step(); err != nil {
					return nil, err
				}
				dst = append(dst, geo.Point{X: portNode.Point.X, Y: bottom})
			}
		}
		// Left
		if err := guard.stepN(portCount); err != nil {
			return nil, err
		}
		for _, portNode := range dedup {
			if portNode.hasPortDirection(graphNode, geo.Left) {
				if err := guard.step(); err != nil {
					return nil, err
				}
				dst = append(dst, geo.Point{X: left, Y: portNode.Point.Y})
			}
		}
		// Right
		if err := guard.stepN(portCount); err != nil {
			return nil, err
		}
		for _, portNode := range dedup {
			if portNode.hasPortDirection(graphNode, geo.Right) {
				if err := guard.step(); err != nil {
					return nil, err
				}
				dst = append(dst, geo.Point{X: right, Y: portNode.Point.Y})
			}
		}
	}

	dst = append(dst,
		geo.Point{X: left, Y: top},
		geo.Point{X: right, Y: top},
		geo.Point{X: left, Y: bottom},
		geo.Point{X: right, Y: bottom},
	)
	return dst, guard.check()
}

func (ovg *OVG) appendHalfwayPoints(dst []geo.Point, node, otherNode *layoutgraph.Node, guard *ovgBuildGuard) ([]geo.Point, error) {
	orientation := node.Orientation(otherNode)
	if orientation == geo.NONE {
		return dst, guard.check()
	}
	fillTop := false
	fillRight := false
	fillBottom := false
	fillLeft := false
	switch orientation {
	case geo.Top:
		fillBottom = true
	case geo.TopLeft:
		fillBottom = true
		fillRight = true
	case geo.TopRight:
		fillBottom = true
		fillLeft = true
	case geo.Bottom:
		fillTop = true
	case geo.BottomLeft:
		fillTop = true
		fillRight = true
	case geo.BottomRight:
		fillTop = true
		fillLeft = true
	case geo.Left:
		fillRight = true
	case geo.Right:
		fillLeft = true
	}

	nodeTLX, nodeTLY := node.TopLeft.X, node.TopLeft.Y
	nodeBRX, nodeBRY := math.Round(nodeTLX+node.Width), math.Round(nodeTLY+node.Height)
	otherTLX, otherTLY := otherNode.TopLeft.X, otherNode.TopLeft.Y
	otherBRX, otherBRY := math.Round(otherTLX+otherNode.Width), math.Round(otherTLY+otherNode.Height)

	if node.Cluster != nil {
		tl, br, err := guard.tightBoundingBox(layoutgraph.Nodes(node.Cluster.Nodes))
		if err != nil {
			return nil, err
		}
		nodeTLX, nodeTLY, nodeBRX, nodeBRY = tl.X, tl.Y, br.X, br.Y
	}
	if otherNode.Cluster != nil {
		tl, br, err := guard.tightBoundingBox(layoutgraph.Nodes(otherNode.Cluster.Nodes))
		if err != nil {
			return nil, err
		}
		otherTLX, otherTLY, otherBRX, otherBRY = tl.X, tl.Y, br.X, br.Y
	}

	nodePorts := ovg.Ports[node]
	otherNodePorts := ovg.Ports[otherNode]
	if node.Sequence != nil {
		tl, br, err := guard.tightBoundingBox(layoutgraph.Nodes(node.Sequence.Nodes))
		if err != nil {
			return nil, err
		}
		nodeTLX, nodeTLY, nodeBRX, nodeBRY = tl.X, tl.Y, br.X, br.Y
		var seqPorts []*OVGNode
		seqPorts = append(seqPorts, nodePorts...)
		for _, n := range node.Sequence.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if n != node {
				seqPorts = append(seqPorts, ovg.Ports[n]...)
			}
		}
		nodePorts = seqPorts
	}
	if otherNode.Sequence != nil {
		tl, br, err := guard.tightBoundingBox(layoutgraph.Nodes(otherNode.Sequence.Nodes))
		if err != nil {
			return nil, err
		}
		otherTLX, otherTLY, otherBRX, otherBRY = tl.X, tl.Y, br.X, br.Y
		var seqPorts []*OVGNode
		seqPorts = append(seqPorts, otherNodePorts...)
		for _, n := range otherNode.Sequence.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if n != otherNode {
				seqPorts = append(seqPorts, ovg.Ports[n]...)
			}
		}
		otherNodePorts = seqPorts
	}

	if fillTop {
		y := (nodeTLY + otherBRY) / 2
		if err := guard.stepN(uint64(len(nodePorts) + len(otherNodePorts))); err != nil {
			return nil, err
		}
		for _, portNode := range nodePorts {
			dst = append(dst, geo.Point{X: portNode.Point.X, Y: y})
		}
		for _, portNode := range otherNodePorts {
			dst = append(dst, geo.Point{X: portNode.Point.X, Y: y})
		}
	}
	if fillBottom {
		y := (otherTLY + nodeBRY) / 2
		if err := guard.stepN(uint64(len(nodePorts) + len(otherNodePorts))); err != nil {
			return nil, err
		}
		for _, portNode := range nodePorts {
			dst = append(dst, geo.Point{X: portNode.Point.X, Y: y})
		}
		for _, portNode := range otherNodePorts {
			dst = append(dst, geo.Point{X: portNode.Point.X, Y: y})
		}
	}
	if fillLeft {
		x := (nodeTLX + otherBRX) / 2
		if err := guard.stepN(uint64(len(nodePorts) + len(otherNodePorts))); err != nil {
			return nil, err
		}
		for _, portNode := range nodePorts {
			dst = append(dst, geo.Point{X: x, Y: portNode.Point.Y})
		}
		for _, portNode := range otherNodePorts {
			dst = append(dst, geo.Point{X: x, Y: portNode.Point.Y})
		}
	}
	if fillRight {
		x := (otherTLX + nodeBRX) / 2
		if err := guard.stepN(uint64(len(nodePorts) + len(otherNodePorts))); err != nil {
			return nil, err
		}
		for _, portNode := range nodePorts {
			dst = append(dst, geo.Point{X: x, Y: portNode.Point.Y})
		}
		for _, portNode := range otherNodePorts {
			dst = append(dst, geo.Point{X: x, Y: portNode.Point.Y})
		}
	}
	if fillRight && fillBottom {
		dst = append(dst, geo.Point{X: (otherTLX + nodeBRX) / 2, Y: (otherTLY + nodeBRY) / 2})
	}
	if fillRight && fillTop {
		dst = append(dst, geo.Point{X: (otherTLX + nodeBRX) / 2, Y: (nodeTLY + otherBRY) / 2})
	}
	if fillLeft && fillTop {
		dst = append(dst, geo.Point{X: (nodeTLX + otherBRX) / 2, Y: (nodeTLY + otherBRY) / 2})
	}
	if fillLeft && fillBottom {
		dst = append(dst, geo.Point{X: (nodeTLX + otherBRX) / 2, Y: (otherTLY + nodeBRY) / 2})
	}
	return dst, guard.check()
}

func (ovg *OVG) perimeterPoints(node, otherNode *layoutgraph.Node, guard *ovgBuildGuard) ([]*geo.Point, error) {
	fillPoints := make([]*geo.Point, 0)
	// Perimeter points
	top := math.Min(node.TopLeft.Y, otherNode.TopLeft.Y) - overshootAmount
	bottom := math.Max(node.TopLeft.Y+node.Height, otherNode.TopLeft.Y+otherNode.Height) + overshootAmount
	left := math.Min(node.TopLeft.X, otherNode.TopLeft.X) - overshootAmount
	right := math.Max(node.TopLeft.X+node.Width, otherNode.TopLeft.X+otherNode.Width) + overshootAmount

	for _, graphNode := range []*layoutgraph.Node{node, otherNode} {
		if err := guard.step(); err != nil {
			return nil, err
		}
		topPorts, err := guard.portsByOrientation(ovg, graphNode, geo.Top)
		if err != nil {
			return nil, err
		}
		for _, portNode := range topPorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(portNode.Point.X, top))
		}
		bottomPorts, err := guard.portsByOrientation(ovg, graphNode, geo.Bottom)
		if err != nil {
			return nil, err
		}
		for _, portNode := range bottomPorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(portNode.Point.X, bottom))
		}
		leftPorts, err := guard.portsByOrientation(ovg, graphNode, geo.Left)
		if err != nil {
			return nil, err
		}
		for _, portNode := range leftPorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(left, portNode.Point.Y))
		}
		rightPorts, err := guard.portsByOrientation(ovg, graphNode, geo.Right)
		if err != nil {
			return nil, err
		}
		for _, portNode := range rightPorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(right, portNode.Point.Y))
		}
	}

	fillPoints = append(fillPoints, geo.NewPoint(left, top))
	fillPoints = append(fillPoints, geo.NewPoint(right, top))
	fillPoints = append(fillPoints, geo.NewPoint(left, bottom))
	fillPoints = append(fillPoints, geo.NewPoint(right, bottom))
	return fillPoints, guard.check()
}

// add points halfway between node and otherNode
func (ovg *OVG) halfwayPoints(node, otherNode *layoutgraph.Node, guard *ovgBuildGuard) ([]*geo.Point, error) {
	fillPoints := make([]*geo.Point, 0)
	orientation := node.Orientation(otherNode)
	if orientation == geo.NONE {
		return fillPoints, guard.check()
	}
	// Halfway points
	// Fill from node to otherNode, which means if node is to the left of otherNode, we are filling rightwards, from node
	fillTop := false
	fillRight := false
	fillBottom := false
	fillLeft := false
	switch orientation {
	case geo.Top:
		fillBottom = true
	case geo.TopLeft:
		fillBottom = true
		fillRight = true
	case geo.TopRight:
		fillBottom = true
		fillLeft = true
	case geo.Bottom:
		fillTop = true
	case geo.BottomLeft:
		fillTop = true
		fillRight = true
	case geo.BottomRight:
		fillTop = true
		fillLeft = true
	case geo.Left:
		fillRight = true
	case geo.Right:
		fillLeft = true
	}

	nodeTL := node.TopLeft.Copy()
	nodeBR := geo.NewPoint(math.Round(nodeTL.X+node.Width), math.Round(nodeTL.Y+node.Height))

	otherNodeTL := otherNode.TopLeft.Copy()
	otherNodeBR := geo.NewPoint(math.Round(otherNodeTL.X+otherNode.Width), math.Round(otherNodeTL.Y+otherNode.Height))

	// all cluster nodes should use the same halfway points based on the whole cluster
	if node.Cluster != nil {
		var err error
		nodeTL, nodeBR, err = guard.tightBoundingBox(layoutgraph.Nodes(node.Cluster.Nodes))
		if err != nil {
			return nil, err
		}
	}
	if otherNode.Cluster != nil {
		var err error
		otherNodeTL, otherNodeBR, err = guard.tightBoundingBox(layoutgraph.Nodes(otherNode.Cluster.Nodes))
		if err != nil {
			return nil, err
		}
	}

	nodePorts := ovg.Ports[node]
	otherNodePorts := ovg.Ports[otherNode]
	if node.Sequence != nil {
		var err error
		nodeTL, nodeBR, err = guard.tightBoundingBox(layoutgraph.Nodes(node.Sequence.Nodes))
		if err != nil {
			return nil, err
		}
		for _, n := range node.Sequence.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if n != node {
				nodePorts = append(nodePorts, ovg.Ports[n]...)
			}
		}
	}
	if otherNode.Sequence != nil {
		var err error
		otherNodeTL, otherNodeBR, err = guard.tightBoundingBox(layoutgraph.Nodes(otherNode.Sequence.Nodes))
		if err != nil {
			return nil, err
		}
		for _, n := range otherNode.Sequence.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if n != otherNode {
				otherNodePorts = append(otherNodePorts, ovg.Ports[n]...)
			}
		}
	}

	if fillTop {
		y := (nodeTL.Y + otherNodeBR.Y) / 2
		for _, portNode := range nodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(portNode.Point.X, y))
		}
		for _, portNode := range otherNodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(portNode.Point.X, y))
		}
	}
	if fillBottom {
		y := (otherNodeTL.Y + nodeBR.Y) / 2
		for _, portNode := range nodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(portNode.Point.X, y))
		}
		for _, portNode := range otherNodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(portNode.Point.X, y))
		}
	}
	if fillLeft {
		x := (nodeTL.X + otherNodeBR.X) / 2
		for _, portNode := range nodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(x, portNode.Point.Y))
		}
		for _, portNode := range otherNodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(x, portNode.Point.Y))
		}
	}
	if fillRight {
		x := (otherNodeTL.X + nodeBR.X) / 2
		for _, portNode := range nodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(x, portNode.Point.Y))
		}
		for _, portNode := range otherNodePorts {
			if err := guard.step(); err != nil {
				return nil, err
			}
			fillPoints = append(fillPoints, geo.NewPoint(x, portNode.Point.Y))
		}
	}

	// These are the corner points for the halfway fill points
	if fillRight && fillBottom {
		x := (otherNodeTL.X + nodeBR.X) / 2
		y := (otherNodeTL.Y + nodeBR.Y) / 2
		fillPoints = append(fillPoints, geo.NewPoint(x, y))
	}

	if fillRight && fillTop {
		x := (otherNodeTL.X + nodeBR.X) / 2
		y := (nodeTL.Y + otherNodeBR.Y) / 2
		fillPoints = append(fillPoints, geo.NewPoint(x, y))
	}

	if fillLeft && fillTop {
		x := (nodeTL.X + otherNodeBR.X) / 2
		y := (nodeTL.Y + otherNodeBR.Y) / 2
		fillPoints = append(fillPoints, geo.NewPoint(x, y))
	}

	if fillLeft && fillBottom {
		x := (nodeTL.X + otherNodeBR.X) / 2
		y := (otherNodeTL.Y + nodeBR.Y) / 2
		fillPoints = append(fillPoints, geo.NewPoint(x, y))
	}
	return fillPoints, guard.check()
}

func (ovg *OVG) addTreeNodes(g *layoutgraph.Graph, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	plan := buildTreeFacePlan(g, ovg.Ports)
	portEdges := make(map[*OVGNode][]*layoutgraph.Edge)
	// If there are trees in this subgraph, we need to add ovg nodes for the specific tree edge routes
	for _, node := range g.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
		if tree, has := g.NodeToTree[node]; has {
			treePath, err := treeEdgePathForBuild(tree, ovg.Ports, portEdges, plan, guard)
			if err != nil {
				return err
			}

			if _, err := guard.addPoint(ovg, treePath.SourceMidpoint); err != nil {
				return err
			}
			if _, err := guard.addPoint(ovg, treePath.TargetMidpoint); err != nil {
				return err
			}
			// if the shape centers are misaligned, treePath may use a new parent-aligned port so we add it here
			if isSentinelEdgeSource(tree) {
				port, err := guard.addNode(ovg, treePath.SourcePortNode)
				if err != nil {
					return err
				}
				if !port.isPortOf(node) {
					ovg.Ports[node] = append(ovg.Ports[node], port)
					port.addPortOwner(node, treePath.SourceOrientationToTarget.GetOpposite(), false)
				}

				portEdges[treePath.TargetPortNode] = append(portEdges[treePath.TargetPortNode], tree.SentinelEdge)
			} else {
				port, err := guard.addNode(ovg, treePath.TargetPortNode)
				if err != nil {
					return err
				}
				if !port.isPortOf(node) {
					ovg.Ports[node] = append(ovg.Ports[node], port)
					port.addPortOwner(node, treePath.SourceOrientationToTarget, false)
				}

				portEdges[treePath.SourcePortNode] = append(portEdges[treePath.SourcePortNode], tree.SentinelEdge)
			}
		}
	}
	return guard.check()
}

// addNewBoundaryLayers adds new nodes at the graph boundaries
// For example, take the graph boundary below
// .	┌──*───────────────*──────┐
// .	│                         │
// .	│                         │
// .	│                         │
// .	*                         │
// .	│                         *
// .	│                         │
// .	│                         │
// .	│                         *
// .	│                         │
// .	*                         │
// .	│                         *
// .	│                         │
// .	└─────────────*───────────┘
// Results in (just the first layer, the routine will add some more)
// .	┌────*───────────────*────────┐
// .	│ ┌──*───────────────*──────┐ │
// .	│ │                         │ │
// .	│ │                         │ │
// .	│ │                         │ │
// .	* *                         │ │
// .	│ │                         * *
// .	│ │                         │ │
// .	│ │                         │ │
// .	│ │                         * *
// .	│ │                         │ │
// .	* *                         │ │
// .	│ │                         * *
// .	│ │                         │ │
// .	│ └─────────────*───────────┘ │
// .	└───────────────*─────────────┘
func (ovg *OVG) addNewBoundaryLayers(g *layoutgraph.Graph, tl, br *geo.Point, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	// Don't count containers for children obstruction
	// Pad boundaries with points to allow edges to reach around
	for i := 0.0; i < extraInterestingPointLayers; i++ {
		if err := guard.step(); err != nil {
			return err
		}
		for _, node := range ovg.Nodes {
			if err := guard.step(); err != nil {
				return err
			}
			var point *geo.Point
			if node.Point.Y == tl.Y {
				point = geo.NewPoint(node.Point.X, node.Point.Y-(ovgPadding*(i+1)))
			}
			if node.Point.Y == br.Y {
				point = geo.NewPoint(node.Point.X, node.Point.Y+(ovgPadding*(i+1)))
			}
			if node.Point.X == tl.X {
				point = geo.NewPoint(node.Point.X-(ovgPadding*(i+1)), node.Point.Y)
			}
			if node.Point.X == br.X {
				point = geo.NewPoint(node.Point.X+(ovgPadding*(i+1)), node.Point.Y)
			}

			if point != nil {
				nearNode, err := guard.pointNearGraphNode(g, point)
				if err != nil {
					return err
				}
				if !nearNode {
					if _, err := guard.addPoint(ovg, point); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func (ovg *OVG) addCornerNodes(g *layoutgraph.Graph, tl, br *geo.Point, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	// Fill in the corners of boundary points
	for i := 0.0; i < extraInterestingPointLayers; i++ {
		if err := guard.step(); err != nil {
			return err
		}
		points := []*geo.Point{
			{X: tl.X - (ovgPadding * (i + 1)), Y: tl.Y - (ovgPadding * (i + 1))},
			{X: br.X + (ovgPadding * (i + 1)), Y: tl.Y - (ovgPadding * (i + 1))},
			{X: br.X + (ovgPadding * (i + 1)), Y: br.Y + (ovgPadding * (i + 1))},
			{X: tl.X - (ovgPadding * (i + 1)), Y: br.Y + (ovgPadding * (i + 1))},
		}

		for _, point := range points {
			nearNode, err := guard.pointNearGraphNode(g, point)
			if err != nil {
				return err
			}
			if !nearNode {
				if _, err := guard.addPoint(ovg, point); err != nil {
					return err
				}
			}
		}
	}
	return guard.check()
}

func (ovg *OVG) entryOnDirectedUniformFace(entry *TunnelEntry) bool {
	if entry == nil || entry.Node == nil || entry.OVGNode == nil || entry.OVGNode.Point == nil {
		return false
	}
	faces := ovg.directedUniformFaces[entry.Node]
	if faces == 0 {
		return false
	}
	n := entry.Node
	pt := entry.OVGNode.Point
	const eps = 0.5
	if faces.has(geo.Top) && math.Abs(pt.Y-n.TopLeft.Y) <= eps {
		return true
	}
	if faces.has(geo.Bottom) && math.Abs(pt.Y-(n.TopLeft.Y+n.Height)) <= eps {
		return true
	}
	if faces.has(geo.Left) && math.Abs(pt.X-n.TopLeft.X) <= eps {
		return true
	}
	if faces.has(geo.Right) && math.Abs(pt.X-(n.TopLeft.X+n.Width)) <= eps {
		return true
	}
	return false
}

func (ovg *OVG) addTunnels(g *layoutgraph.Graph, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	obstacles := ovg.NodesInsideBoundingBox
	if len(obstacles) == 0 {
		obstacles = g.Nodes
	}
	tunnels, err := buildTunnelsWithObstacles(g, obstacles, guard)
	if err != nil {
		return err
	}
	for _, tunnel := range tunnels {
		if err := guard.step(); err != nil {
			return err
		}
		// Never inject stray tunnel endpoints onto a directed uniform multi-port
		// face whose ports are evenly spaced and reserved monotonically.
		if ovg.entryOnDirectedUniformFace(tunnel.EntryA) || ovg.entryOnDirectedUniformFace(tunnel.EntryB) {
			continue
		}
		involvesDiamond := isDiamondNode(tunnel.EntryA.Node) || isDiamondNode(tunnel.EntryB.Node)
		involvesTable := tunnel.EntryA.Node.IsTable() || tunnel.EntryB.Node.IsTable()
		preserveExistingPort := involvesDiamond || guard.directedFacePorts || guard.keywordFacePorts
		if preserveExistingPort {
			_, aExists := ovg.OccupiedPoints[*tunnel.EntryA.OVGNode.Point]
			_, bExists := ovg.OccupiedPoints[*tunnel.EntryB.OVGNode.Point]
			if aExists && bExists {
				continue
			}
		}
		for _, entry := range []*TunnelEntry{tunnel.EntryA, tunnel.EntryB} {
			if err := guard.step(); err != nil {
				return err
			}
			candidate := entry.OVGNode
			canonical, err := guard.addNode(ovg, candidate)
			if err != nil {
				return err
			}
			if canonical != candidate {
				var mergeErr error
				candidate.forEachPortOwner(func(owner *layoutgraph.Node, metadata ovgPortMetadata) bool {
					if err := guard.step(); err != nil {
						mergeErr = err
						return false
					}
					canonical.addPortMetadata(owner, metadata)
					return true
				})
				if mergeErr != nil {
					return mergeErr
				}
				entry.OVGNode = canonical
			}
			if (!preserveExistingPort && !involvesTable) || canonical == candidate {
				entry.OVGNode.IsTunnel = true
			}
			if !slices.Contains(ovg.Ports[entry.Node], entry.OVGNode) {
				ovg.Ports[entry.Node] = append(ovg.Ports[entry.Node], entry.OVGNode)
			}
		}

		if _, err := guard.connect(ovg, tunnel.EntryA.OVGNode, tunnel.EntryB.OVGNode); err != nil {
			return err
		}
	}
	return guard.check()
}

func (ovg *OVG) connectPortsToCenter(guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	for _, node := range ovg.NodesInsideBoundingBox {
		if err := guard.step(); err != nil {
			return err
		}
		centerNode, err := guard.newCandidateNode(node.Center())
		if err != nil {
			return err
		}
		ovg.Centers[node] = centerNode
		// We don't care that it's the center of an invisible node, since that's not special
		if !node.IsInvisible {
			centerNode.IsNodeCenter = true
		}
		if err := guard.addNodeUnchecked(ovg, centerNode); err != nil {
			return err
		}
		for _, portNode := range ovg.Ports[node] {
			if _, err := guard.connect(ovg, centerNode, portNode); err != nil {
				return err
			}
		}
	}
	return guard.check()
}

func (ovg *OVG) mapNodesToContainer(g *layoutgraph.Graph, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	dfsContainerOrder, err := guard.containerRDFSOrder(g, nil)
	if err != nil {
		return err
	}
	allContainers := dfsContainerOrder
	if len(ovg.NodesInsideBoundingBox) > 0 {
		inOrder := make(map[*layoutgraph.Node]struct{}, len(dfsContainerOrder))
		for _, c := range dfsContainerOrder {
			inOrder[c] = struct{}{}
		}
		var foreignContainers []*layoutgraph.Node
		for _, n := range ovg.NodesInsideBoundingBox {
			if n != nil && n.IsContainer() && n.TopLeft != nil {
				if _, ok := inOrder[n]; !ok {
					inOrder[n] = struct{}{}
					foreignContainers = append(foreignContainers, n)
				}
			}
		}
		if len(foreignContainers) > 0 {
			allContainers = make([]*layoutgraph.Node, 0, len(dfsContainerOrder)+len(foreignContainers))
			allContainers = append(allContainers, dfsContainerOrder...)
			allContainers = append(allContainers, foreignContainers...)
			containerDepth := func(c *layoutgraph.Node) int {
				d := 0
				for cur := c.Container; cur != nil && d < layoutgraph.MaxTopologyDepth; cur = cur.Container {
					d++
				}
				return d
			}
			xsort.StableFunc(allContainers, func(a, b *layoutgraph.Node) int {
				if da, db := containerDepth(a), containerDepth(b); da != db {
					return cmp.Compare(db, da)
				}
				return 0
			})
		}
	}
	for _, ovgNode := range ovg.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
		for _, container := range allContainers {
			if err := guard.step(); err != nil {
				return err
			}
			// An unpainted wrapper is not a boundary. The depth-first list
			// still includes its visible children and enclosing containers.
			if !container.IsInvisible && container.ContainsPointOnBox(ovgNode.Point) {
				ovgNode.Container = container
				break
			}
		}
	}
	return nil
}

// connectNodes connects all OVG nodes to the nearest node on the left, top, right and bottom if the edge
// doesn't go through any graph node.
//
// | This routine works as:
// | 1. Collects all nodes in each row (same Y coordinate) and column (same X coordinate)
// | 2. For each of these X/Y coordinates, sort the nodes from smallest to largest using the opposite coordinate
// | 	- Nodes on the same column (X coordinate) are sorted by the Y coordinate so they go from top to bottom
// | 3. Connect nodes in sequence (node[i] with node[i+1]) as these are the nearest ones in the orthogonal graph
// | 	- Only connect if the edge doesn't go through any other node in the Graph
//
// Based on Sweep Line Algorithm
// https://en.wikipedia.org/wiki/Sweep_line_algorithm
func (ovg *OVG) connectNodes(g *layoutgraph.Graph, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	if uint64(len(ovg.Edges)) > guard.edges {
		if err := guard.reserveEdges(uint64(len(ovg.Edges)) - guard.edges); err != nil {
			return err
		}
	}
	// Create edges
	scratch := ovgLineScratchPool.Get()
	defer scratch.release()
	if cap(scratch.eligible) < len(ovg.Nodes) {
		scratch.eligible = make([]*OVGNode, 0, len(ovg.Nodes))
	}
	eligible := scratch.eligible[:0]
	for _, node := range ovg.Nodes {
		if err := guard.step(); err != nil {
			scratch.eligible = eligible
			return err
		}
		// Tunnels can only connect to each other (and to their node centers)
		if node.IsTunnel {
			continue
		}

		// sequence steps should only connect from certain sides
		restricted, err := guard.isRestrictedSequencePort(node)
		if err != nil {
			scratch.eligible = eligible
			return err
		}
		if restricted {
			continue
		}

		eligible = append(eligible, node)
	}
	scratch.eligible = eligible
	eligibleNodeCount := uint64(len(eligible))
	horizontal, vertical := scratch.groupLines(eligible)

	// sortLines charges what ordering a line map's keys charged: one step
	// per key, then the sort reservation.
	sortLines := func(lines *ovgLineGroups) error {
		for range lines.positions {
			if err := guard.step(); err != nil {
				return err
			}
		}
		return guard.reserveSortWork(len(lines.positions))
	}

	// Each eligible node appears in one horizontal and one vertical sweep.
	// The two sweeps therefore add at most (n-h) + (n-v) edges.
	// *---*---*---*---*
	// |   |   |   |   |
	// *---*---*---*---*
	// |   |   |   |   |
	// *---*---*---*---*
	// |   |   |   |   |
	// *---*---*---*---*
	h := uint64(len(horizontal.positions))
	v := uint64(len(vertical.positions))
	edgeCapacity, err := checkedOVGEdgeCapacity(uint64(len(ovg.Edges)), eligibleNodeCount, h, v, guard.limits.edges, maxIntAsUint64())
	if err != nil {
		return err
	}
	// Keep any existing edges (e.g. tunnels) if the slice needs to grow.
	if cap(ovg.Edges) < edgeCapacity {
		edges := make([]*OVGEdge, len(ovg.Edges), edgeCapacity)
		copy(edges, ovg.Edges)
		ovg.Edges = edges
	}
	boundingNodes := layoutgraph.Nodes(ovg.NodesInsideBoundingBox)
	fixedOverlaps, err := ovg.fixedOverlapsForBuild(g, boundingNodes, guard)
	if err != nil {
		return err
	}
	// Pre-allocate flat backing slabs for HorizontalEdges and VerticalEdges so
	// OVG.Connect never grows per-line slices repeatedly. Lines with zero
	// connected edges are still omitted from the maps (exact key parity).
	if len(ovg.HorizontalEdges) == 0 && len(horizontal.positions) > 0 {
		ovg.HorizontalEdges = make(map[float64][]*OVGEdge, len(horizontal.positions))
	}
	if len(ovg.VerticalEdges) == 0 && len(vertical.positions) > 0 {
		ovg.VerticalEdges = make(map[float64][]*OVGEdge, len(vertical.positions))
	}
	maxH := len(horizontal.nodes) - len(horizontal.positions)
	maxV := len(vertical.nodes) - len(vertical.positions)
	// Any prior lists remain live until resetStorage. Reuse only an
	// empty slab or allocate a fresh one for a repeated connection pass.
	if len(ovg.lineSlab) > 0 || cap(ovg.lineSlab) < maxH+maxV {
		ovg.lineSlab = make([]*OVGEdge, maxH+maxV)
	} else {
		ovg.lineSlab = ovg.lineSlab[:maxH+maxV]
	}
	horizSlab, vertSlab := ovg.lineSlab[:maxH:maxH], ovg.lineSlab[maxH:]
	lineView := newOVGLineView(ovg, fixedOverlaps)
	if err := sortLines(horizontal); err != nil {
		return err
	}
	for i, y := range horizontal.positions {
		if err := guard.step(); err != nil {
			return err
		}
		if err := ovg.connectNodesOnSameLine(horizontal.line(i), y, true, lineView, &horizSlab, guard); err != nil {
			return err
		}
	}

	if err := sortLines(vertical); err != nil {
		return err
	}
	for i, x := range vertical.positions {
		if err := guard.step(); err != nil {
			return err
		}
		if err := ovg.connectNodesOnSameLine(vertical.line(i), x, false, lineView, &vertSlab, guard); err != nil {
			return err
		}
	}
	return nil
}

// createPortsConnectionsToBoundaries will create paths for isolated graph nodes.
// If the ports of a given node don't have a clear path to the graph boundaries we might not be able to trace a route to this node.
// This function tries to fix this case by adding a padded port node and nodes at the graph boundaries that they can connect to.
//
// Take the example below where `n` ports don't have a clear path to the boudaries (only 1 shown here).
// .	┌─────────────────────────────────────────┐
// .	│  ┌──────┐       ┌──────┐      ┌──────┐  │
// .	│  │      │       │      │      │      │  │
// .	│  │      │       │      │      │      │  │
// .	│  │      │       │      │      │      │  │
// .	│  └──────┘       └──────┘      └──────┘  │
// .	│                                         │
// .	│                                         │
// .	│  ┌──────┐       ┌─*──*─┐      ┌──────┐  │
// .	│  │      │       *      *      │      │  │
// .	│  │      │       │   n  │      │      │  │
// .	│  │      │       *      *      │      │  │
// .	│  └──────┘       └─*──*─┘      └──────┘  │
// .	│                                         │
// .	│                                         │
// .	│  ┌──────┐       ┌──────┐      ┌──────┐  │
// .	│  │      │       │      │      │      │  │
// .	│  │      │       │      │      │      │  │
// .	│  │      │       │      │      │      │  │
// .	│  └──────┘       └──────┘      └──────┘  │
// .	└─────────────────────────────────────────┘
//
// In this case, route search won't be able to trace a route to `n`.
// To relax it a bit, we pad `n` ports and create some nodes at the graph boundaries that might turn into an OVG edge later on
// if there no other graph nodes in between them.
// Here is the expected result (only one boundary layer shown)
// . 	┌──────────────*────────────*─────────────┐
// . 	│  ┌──────┐       ┌──────┐      ┌──────┐  │
// . 	│  │      │       │      │      │      │  │
// . 	│  │      │       │      │      │      │  │
// . 	│  │      │       │      │      │      │  │
// . 	│  └──────┘       └──────┘      └──────┘  │
// . 	│                                         │
// . 	*                   *  *                  *
// . 	│  ┌──────┐       ┌─*──*─┐      ┌──────┐  │
// . 	│  │      │    *  *      *  *   │      │  │
// . 	│  │      │       │   n  │      │      │  │
// . 	│  │      │    *  *      *  *   │      │  │
// . 	│  └──────┘       └─*──*─┘      └──────┘  │
// . 	*                   *  *                  *
// . 	│                                         │
// . 	│  ┌──────┐       ┌──────┐      ┌──────┐  │
// . 	│  │      │       │      │      │      │  │
// . 	│  │      │       │      │      │      │  │
// . 	│  │      │       │      │      │      │  │
// . 	│  └──────┘       └──────┘      └──────┘  │
// . 	└──────────────*────────────*─────────────┘
func (ovg *OVG) createPortsConnectionsToBoundaries(owner *layoutgraph.Node, ports []*OVGNode, tl, br *geo.Point, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	neighbors, err := ovg.escapeNeighbors(owner, ports, guard)
	if err != nil {
		return err
	}
	seenPorts := make(map[*OVGNode]struct{}, len(ports))
	for _, port := range ports {
		if err := guard.step(); err != nil {
			return err
		}
		if _, ok := seenPorts[port]; ok {
			continue
		}
		seenPorts[port] = struct{}{}
		portDirections, _ := port.portDirectionsFor(owner)
		var directionErr error
		portDirections.any(func(portDirection geo.Orientation) bool {
			if err := guard.step(); err != nil {
				directionErr = err
				return true
			}
			offset, err := portEscapeClearance(neighbors, owner, port, portDirection, guard)
			if err != nil {
				directionErr = err
				return true
			}
			if offset <= geo.PRECISION {
				return false
			}
			var newX, newY float64
			switch portDirection {
			case geo.Top:
				newX, newY = port.X, port.Y-offset
			case geo.Bottom:
				newX, newY = port.X, port.Y+offset
			case geo.Left:
				newX, newY = port.X-offset, port.Y
			case geo.Right:
				newX, newY = port.X+offset, port.Y
			default:
				return false
			}
			newNode, err := guard.addCoords(ovg, newX, newY)
			directionErr = err
			if directionErr != nil {
				return true
			}

			// add nodes at the OVG boundary to connect with this new node
			for i := 1; i < extraInterestingPointLayers+1; i++ {
				if err := guard.step(); err != nil {
					directionErr = err
					return true
				}
				switch portDirection {
				case geo.Top, geo.Bottom:
					// left boundary
					if _, err := guard.addCoords(ovg, tl.X-(ovgPadding*float64(i)), newNode.Y); err != nil {
						directionErr = err
						return true
					}
					// right boundary
					if _, err := guard.addCoords(ovg, br.X+(ovgPadding*float64(i)), newNode.Y); err != nil {
						directionErr = err
						return true
					}
				case geo.Left, geo.Right:
					// top boundary
					if _, err := guard.addCoords(ovg, newNode.X, tl.Y-(ovgPadding*float64(i))); err != nil {
						directionErr = err
						return true
					}
					// bottom boundary
					if _, err := guard.addCoords(ovg, newNode.X, br.Y+(ovgPadding*float64(i))); err != nil {
						directionErr = err
						return true
					}
				}
			}
			return false
		})
		if directionErr != nil {
			return directionErr
		}
	}
	return guard.check()
}

// A wall twice the normal clearance away cannot shorten an escape.
// Scan the diagram once per owner and keep all walls within reach of
// the owner's box or any of its ports, including ports outside the box.
func (ovg *OVG) escapeNeighbors(owner *layoutgraph.Node, ports []*OVGNode, guard *ovgBuildGuard) ([]*layoutgraph.Node, error) {
	nodes := ovg.NodesInsideBoundingBox
	if owner == nil || !owner.GridCell || len(nodes) < layoutgraph.MinIndexedGridNodes || owner.TopLeft == nil {
		return nodes, nil
	}
	x0, y0 := owner.TopLeft.X, owner.TopLeft.Y
	x1, y1 := x0+owner.Width, y0+owner.Height
	for _, p := range ports {
		if err := guard.step(); err != nil {
			return nil, err
		}
		x0, x1 = min(x0, p.X), max(x1, p.X)
		y0, y1 = min(y0, p.Y), max(y1, p.Y)
	}
	const reach = 2 * layoutgraph.MinPortClearance
	var neighbors []*layoutgraph.Node
	for _, o := range nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if o == nil || o.TopLeft == nil || o.IsInvisible || o == owner {
			continue
		}
		if o.TopLeft.X-x1 > reach || x0-(o.TopLeft.X+o.Width) > reach ||
			o.TopLeft.Y-y1 > reach || y0-(o.TopLeft.Y+o.Height) > reach {
			continue
		}
		neighbors = append(neighbors, o)
	}
	return neighbors, nil
}

// portEscapeClearance chooses the escape offset along dir out of port so the
// boundary-escape node sits clear of nearby facing shapes. In spacious gaps
// (>= 2*MinPortClearance) it uses MinPortClearance (20px); in tighter corridors
// (e.g. a 20px NodeGap) it bisects the gap (nearest/2) instead of landing on or
// inside the neighboring wall. If a non-ancestor obstacle sits flush against
// port (d == 0 within geo.PRECISION), it returns 0 so no inside-wall escape
// point is added.
func portEscapeClearance(nodes []*layoutgraph.Node, owner *layoutgraph.Node, port *OVGNode, dir geo.Orientation, guard *ovgBuildGuard) (float64, error) {
	if owner == nil || owner.TopLeft == nil || port == nil || port.Point == nil {
		return layoutgraph.MinPortClearance, nil
	}
	switch dir {
	case geo.Top, geo.Bottom, geo.Left, geo.Right:
	default:
		return layoutgraph.MinPortClearance, nil
	}
	nearest := math.Inf(1)
	spanMinX := math.Min(owner.TopLeft.X, port.X)
	spanMaxX := math.Max(owner.TopLeft.X+owner.Width, port.X)
	spanMinY := math.Min(owner.TopLeft.Y, port.Y)
	spanMaxY := math.Max(owner.TopLeft.Y+owner.Height, port.Y)
	for _, other := range nodes {
		if err := guard.step(); err != nil {
			return 0, err
		}
		if other == nil || other == owner || other.IsInvisible || other.TopLeft == nil {
			continue
		}
		var d float64
		var blocksPort bool
		switch dir {
		case geo.Top:
			if other.TopLeft.X+other.Width <= spanMinX || other.TopLeft.X >= spanMaxX {
				continue
			}
			d = port.Y - (other.TopLeft.Y + other.Height)
			blocksPort = other.Height > 0 && other.TopLeft.X < port.X && port.X < other.TopLeft.X+other.Width
		case geo.Bottom:
			if other.TopLeft.X+other.Width <= spanMinX || other.TopLeft.X >= spanMaxX {
				continue
			}
			d = other.TopLeft.Y - port.Y
			blocksPort = other.Height > 0 && other.TopLeft.X < port.X && port.X < other.TopLeft.X+other.Width
		case geo.Left:
			if other.TopLeft.Y+other.Height <= spanMinY || other.TopLeft.Y >= spanMaxY {
				continue
			}
			d = port.X - (other.TopLeft.X + other.Width)
			blocksPort = other.Width > 0 && other.TopLeft.Y < port.Y && port.Y < other.TopLeft.Y+other.Height
		case geo.Right:
			if other.TopLeft.Y+other.Height <= spanMinY || other.TopLeft.Y >= spanMaxY {
				continue
			}
			d = other.TopLeft.X - port.X
			blocksPort = other.Width > 0 && other.TopLeft.Y < port.Y && port.Y < other.TopLeft.Y+other.Height
		}
		flushBlocked := blocksPort && math.Abs(d) <= geo.PRECISION
		if !flushBlocked && (d <= 0 || d >= nearest) {
			continue
		}
		ownerInside, err := guard.isDescendantOf(owner, other)
		if err != nil {
			return 0, err
		}
		if ownerInside {
			continue
		}
		otherInside, err := guard.isDescendantOf(other, owner)
		if err != nil {
			return 0, err
		}
		if otherInside {
			continue
		}
		if flushBlocked {
			return 0, nil
		}
		nearest = d
	}
	if nearest < 2*layoutgraph.MinPortClearance {
		return nearest / 2, nil
	}
	return layoutgraph.MinPortClearance, nil
}

// flagNodesNearPorts finds OVG Nodes that are lined up and too close to ports as they should be penalized during edge routing
// The algorithm works as:
// - for each port
// -   for each lined up adjacent
// -      if adj is not too close: continue
// -      else: flag adj as too close and follow its edges as other nodes can be too close
func (ovg *OVG) flagNodesNearPorts(guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	seen := make(map[*OVGNode]struct{}, 16)
	queue := make([]*OVGNode, 0, 16)
	for owner, ports := range ovg.Ports {
		if err := guard.step(); err != nil {
			return err
		}
		for _, port := range ports {
			if err := guard.step(); err != nil {
				return err
			}
			clear(seen)
			seen[port] = struct{}{}
			queue = queue[:0]
			for _, e := range port.Edges {
				if err := guard.step(); err != nil {
					return err
				}
				adj := port.adjacent(e)
				if adj.X != port.X && adj.Y != port.Y {
					continue
				}
				queue = append(queue, adj)
			}
			for head := 0; head < len(queue); head++ {
				if err := guard.step(); err != nil {
					return err
				}
				curr := queue[head]
				if _, exists := seen[curr]; exists {
					continue
				}
				seen[curr] = struct{}{}

				// only check non-ports, or ports of other nodes
				// but, if adj is a port of the current graph node, also follow its adjacents
				if !curr.isPortOf(owner) {
					if math.Abs(curr.Y-port.Y) >= nodeProximityThreshold {
						// the current node is not too close to the port, so no need to investigate the adjacents
						continue
					}
					if math.Abs(curr.X-port.X) >= nodeProximityThreshold {
						// the current node is not too close to the port, so no need to investigate the adjacents
						continue
					}

					// `curr` is near the port
					curr.addNearPort(owner)
				}

				// follow other nodes, as they be near too
				for _, e := range curr.Edges {
					if err := guard.step(); err != nil {
						return err
					}
					adj := curr.adjacent(e)
					if adj.X != port.X && adj.Y != port.Y {
						continue
					}
					queue = append(queue, adj)
				}
			}
		}
	}
	return guard.check()
}

type serializedOVGNode struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type serializedOVGEdge struct {
	From serializedOVGNode `json:"from"`
	To   serializedOVGNode `json:"to"`
}

type serializedOVG struct {
	Nodes []serializedOVGNode `json:"nodes"`
	Edges []serializedOVGEdge `json:"edges"`
}

var _ json.Marshaler = &OVG{}
var _ json.Unmarshaler = &OVG{}

func (g *OVG) MarshalJSON() ([]byte, error) {
	serialized := serializedOVG{}

	nodeOrder := func(n1, n2 *OVGNode) bool {
		if n1.X == n2.X {
			return n1.Y < n2.Y
		}
		return n1.X < n2.X
	}

	sortedNodes := make([]*OVGNode, len(g.Nodes))
	copy(sortedNodes, g.Nodes)
	sort.Slice(sortedNodes, func(i, j int) bool {
		return nodeOrder(sortedNodes[i], sortedNodes[j])
	})
	for _, node := range sortedNodes {
		serialized.Nodes = append(serialized.Nodes, serializedOVGNode{
			X: node.X,
			Y: node.Y,
		})
	}

	sortedEdges := make([]*OVGEdge, len(g.Edges))
	copy(sortedEdges, g.Edges)
	sort.Slice(sortedEdges, func(i, j int) bool {
		if sortedEdges[i].From == sortedEdges[j].From {
			return nodeOrder(sortedEdges[i].To, sortedEdges[j].To)
		}
		return nodeOrder(sortedEdges[i].From, sortedEdges[j].From)
	})
	for _, edge := range sortedEdges {
		serialized.Edges = append(serialized.Edges, serializedOVGEdge{
			From: serializedOVGNode{
				X: edge.From.X,
				Y: edge.From.Y,
			},
			To: serializedOVGNode{
				X: edge.To.X,
				Y: edge.To.Y,
			},
		})
	}
	return json.Marshal(serialized)
}

func (ovg *OVG) UnmarshalJSON(content []byte) error {
	var serialized serializedOVG
	if err := json.Unmarshal(content, &serialized); err != nil {
		return err
	}

	*ovg = *NewOVG(nil)
	positionToNode := make(map[geo.Point]*OVGNode)
	for _, node := range serialized.Nodes {
		n := NewOVGNode(geo.NewPoint(node.X, node.Y))
		ovg.AddNodeUnchecked(n)
		positionToNode[*n.Point] = n
	}

	for _, edge := range serialized.Edges {
		from := *geo.NewPoint(edge.From.X, edge.From.Y)
		to := *geo.NewPoint(edge.To.X, edge.To.Y)

		fromNode := positionToNode[from]
		toNode := positionToNode[to]
		if fromNode == nil || toNode == nil {
			return fmt.Errorf("OVG edge references a missing endpoint: %v -> %v", from, to)
		}
		ovg.Connect(fromNode, toNode)
	}

	return nil
}

func (ovg *OVG) mergePorts(other *OVG, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	// In a deterministic order (see sortedPortOwners): each owner's charge is
	// not one unit, and the merged ports join ovg.Nodes in this order.
	for _, n := range sortedPortOwners(other.Ports) {
		ports := other.Ports[n]
		if err := guard.reserveWork(uint64(len(ports)) + 1); err != nil {
			return err
		}
		canonicalPorts := make([]*OVGNode, len(ports))
		for i, port := range ports {
			canonical, err := guard.addNode(ovg, port)
			if err != nil {
				return err
			}
			if canonical != port {
				var mergeErr error
				port.forEachPortOwner(func(owner *layoutgraph.Node, metadata ovgPortMetadata) bool {
					if err := guard.step(); err != nil {
						mergeErr = err
						return false
					}
					canonical.addPortMetadata(owner, metadata)
					return true
				})
				if mergeErr != nil {
					return mergeErr
				}
			}
			canonicalPorts[i] = canonical
		}
		ovg.Ports[n] = canonicalPorts
	}
	if len(other.directedUniformFaces) > 0 {
		if err := guard.reserveWork(uint64(len(other.directedUniformFaces))); err != nil {
			return err
		}
		if ovg.directedUniformFaces == nil {
			ovg.directedUniformFaces = make(map[*layoutgraph.Node]portDirectionSet, len(other.directedUniformFaces))
		}
		for node, faces := range other.directedUniformFaces {
			ovg.directedUniformFaces[node] |= faces
		}
	}
	if err := guard.reserveWork(uint64(len(other.NodesInsideBoundingBox))); err != nil {
		return err
	}
	ovg.NodesInsideBoundingBox = append(ovg.NodesInsideBoundingBox, other.NodesInsideBoundingBox...)
	return guard.check()
}

func (ovg *OVG) mergeNonPorts(other *OVG, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	for _, n := range other.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
		if !n.isPort() {
			if _, err := guard.addNode(ovg, n); err != nil {
				return err
			}
		}
	}
	return guard.check()
}
