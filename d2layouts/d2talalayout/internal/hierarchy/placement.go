package hierarchy

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"math/rand"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	crossingSpacing     = 50.0
	parentSpacing       = 300.0
	siblingDummySpacing = 50.0
	siblingSpacing      = 60.0
)

type placementNode struct {
	graphNode *layoutgraph.Node
	level     int
	// this is the level index considering the order left to right as if it was a flatten array, no container depth considered
	rank      int
	aboves    map[*placementNode]struct{}
	belows    map[*placementNode]struct{}
	container *placementNode
	children  []*placementNode
	// flags whether or not we should recurse to optimize the children's position
	// currently only for SQL Tables as we need to consider their columns as `children`
	// but we don't want to change their position
	// also, tables are simple nodes and we create children as dummy nodes so that we can optimize
	// the tables position based on the columns (as routing from column to column can change crossings)
	optimizeChildrenCrossings bool

	// a flag for intermediate nodes used to break long connections
	// a connection from level 1 to 3 is broken with a dummy node at level 2
	// (so that all `aboves`/`belows` are 1 level apart)
	// this flags marks the node at level 2 as being part of the chain
	isChainningConnection bool

	// isContainer quickly checks if a node is a container or not
	// Table nodes have children, but aren't containers
	isContainer bool

	isDummy bool
}

func newPlacementNode(level int, node *layoutgraph.Node) *placementNode {
	return &placementNode{
		graphNode:                 node,
		level:                     level,
		rank:                      0,
		aboves:                    make(map[*placementNode]struct{}),
		belows:                    make(map[*placementNode]struct{}),
		container:                 nil,
		children:                  nil,
		optimizeChildrenCrossings: true,
		isChainningConnection:     false,
		isContainer:               false,
		isDummy:                   false,
	}
}

func (pn *placementNode) degree() int {
	if pn.isDummy {
		// dummy nodes have only 2 edges
		return 2
	}
	return countHierarchyStructuralEdges(pn.graphNode)
}

func (pn *placementNode) findNonDummyNode(above bool) *placementNode {
	firstNeighbor := func(n *placementNode, isAbove bool) *placementNode {
		nodes := n.aboves
		if !isAbove {
			nodes = n.belows
		}
		for connected := range nodes {
			return connected
		}
		return nil
	}
	n := pn
	for n != nil && n.isDummy && n.isChainningConnection {
		n = firstNeighbor(n, above)
	}
	return n
}

func (below *placementNode) connect(above *placementNode) {
	if above.level == below.level {
		return
	}
	if above.level > below.level {
		below, above = above, below
	}
	below.aboves[above] = struct{}{}
	above.belows[below] = struct{}{}
}

// Placement configures coordinate assignment for one hierarchy attempt.
// CompactSpacing reduces the outer margin and the gap along a single unlabeled
// connection. CompactChannels uses the local routing demand to narrow sibling
// and rank gaps. DirectedMode opts explicitly directed layered scopes into
// multi-start crossing minimization, exact variable-width Brandes-Kopf
// compaction, and directed fan/label rank spacing.
type Placement struct {
	Random          *rand.Rand
	CompactSpacing  bool
	CompactChannels bool
	ReorderLayers   bool
	SweepFromBottom bool
	ClearLoopRanks  bool
	DirectedMode    bool
	ExtraSiblingGap float64

	// compactFree is set while placing the root scope of a diagram ranked
	// by shape: hierarchy (see freeInterior).
	compactFree bool
}

func Place(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, random *rand.Rand) error {
	return (Placement{Random: random}).Place(ctx, g, root)
}

func (p Placement) Place(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node) (err error) {
	if err := layoutgraph.Validate(ctx, "PlaceHierarchies", g); err != nil {
		return err
	}
	if len(g.Containers[root]) == 0 {
		return nil
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "PlaceHierarchiesTransactions")
	if err != nil {
		return err
	}
	state := layoutgraph.NewGraphStateSnapshot(layoutgraph.GraphStateSnapshotOptions{
		CaptureTopology:   true,
		CaptureEdgeRoutes: true,
	})
	if err := state.UpdateWithWorkGuard(g, guard); err != nil {
		return err
	}
	rollback := &layoutgraph.Transaction{Graph: g, PriorGraphState: state}
	complete := false
	defer func() {
		if !complete {
			rollback.Rollback()
		}
	}()

	// The hierarchy stage places each ranked component independently. Keep
	// cross-component proximity hints for packing the completed components.
	restoreNears, err := layoutgraph.Nodes(g.Nodes).DetachPlacementNears(ctx)
	if err != nil {
		return err
	}
	defer restoreNears()

	if err := p.place(ctx, g, root); err != nil {
		return err
	}
	// A ranked run of steps was placed as one block. Lay its steps along it.
	for _, vessel := range g.SequenceOrder() {
		if vessel.Hierarchy != nil {
			g.Sequences[vessel].ArrangeSteps()
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("PlaceHierarchies: %w", err)
	}
	complete = true
	return nil
}

func (p Placement) place(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node) error {

	hGraph := layoutgraph.NewGraph()
	hGraph.CopyEntitiesFrom(g)
	for _, child := range g.Containers[root] {
		hGraph.AddNodeUnchecked(child)
	}

	edgeAbductions := g.AbductEdges(root, hGraph)
	edgesRestored := false
	var splitOwnership layoutgraph.NodeGraphOwnershipJournal
	defer func() {
		if !edgesRestored {
			g.RestoreEdgeAbductions(edgeAbductions)
		}
		// The split follows Nears outside hGraph.Nodes and temporarily redirects
		// their owners too. Restore every exact pre-split owner before retaining the
		// hierarchy stage's existing successful owner state for nodes in g.
		splitOwnership.Restore()
		layoutgraph.Nodes(g.Nodes).SetGraphReference(g)
	}()

	for _, child := range g.Containers[root] {
		if child.Hierarchy == nil && child.IsContainer() {
			if err := p.place(ctx, g, child); err != nil {
				return err
			}
		}
	}

	subgraphs, splitOwnership, err := hGraph.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{IncludeNears: true}, nil)
	if err != nil {
		return err
	}
	keyword := g.HasHierarchyKeyword(root)
	for _, subgraph := range subgraphs {
		if subgraph.Nodes[0].Hierarchy == nil {
			continue
		}
		subgraph.ComputeCellSize()
		layoutgraph.Nodes(g.Nodes).SetGraphReference(subgraph)
		edgeAbductions = subgraph.RestoreEdgeAbductions(edgeAbductions)
		if err := p.placeNodesInHierarchy(ctx, subgraph, keyword); err != nil {
			return err
		}
	}

	g.RestoreEdgeAbductions(edgeAbductions)
	edgesRestored = true
	return nil
}

// placeNodesInHierarchy orders and places one ranked component. keyword
// reports that the author wrote shape: hierarchy on the scope that holds it.
func (p Placement) placeNodesInHierarchy(ctx context.Context, g *layoutgraph.Graph, keyword bool) (err error) {
	// A hierarchy may already be attached by an earlier stage. Never let derived
	// state override an absolute constraint on a member, including a nested
	// container member.
	if hierarchy := g.Nodes[0].Hierarchy; hierarchy != nil {
		for node := range hierarchy.Levels() {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("PlaceHierarchies: %w", err)
			}
			if node.FixedTopLeft != nil {
				return nil
			}
		}
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "PlaceHierarchiesTransactions")
	if err != nil {
		return err
	}
	state := layoutgraph.NewGraphStateSnapshot(layoutgraph.GraphStateSnapshotOptions{
		CaptureEdgeRoutes: true,
	})
	if err := state.UpdateWithWorkGuard(g, guard); err != nil {
		return err
	}
	rollback := &layoutgraph.Transaction{Graph: g, PriorGraphState: state}
	complete := false
	defer func() {
		if !complete {
			rollback.Rollback()
		}
	}()

	placementNodes := createPlacementNodes(g, g.Nodes, p.Random)
	connectPlacementNodes(g, placementNodes)
	byLevel := groupPlacementNodesByLevel(placementNodes)
	initializeRanks(byLevel)
	breakLongConnections(placementNodes, byLevel)
	if p.DirectedMode {
		if err := optimizeDirectedCrossings(ctx, byLevel, false); err != nil {
			return err
		}
	} else if p.ReorderLayers && p.SweepFromBottom {
		if err := sweepBothWays(ctx, byLevel, false); err != nil {
			return err
		}
	} else if keyword && ordersKeywordScopes(ctx) {
		// On a tie keep the top-down order: it is the single sweep's unless
		// untangling removed a crossing, so the order changes only where this
		// step counts fewer crossings.
		if err := sweepBothWays(ctx, byLevel, true); err != nil {
			return err
		}
	} else {
		var verify func()
		var probe *KeywordOrderProbe
		var initialOrder hierarchyOrderSnapshot
		if keyword {
			verify = beginOrderCheck(ctx, byLevel)
			if probe = keywordOrderProbe(ctx); probe != nil {
				initialOrder = snapshotHierarchyOrder(byLevel)
			}
		}
		minimizeHierarchyCrossings(byLevel, p.SweepFromBottom)
		if err := globalSifting(byLevel); err != nil {
			return err
		}
		if p.ReorderLayers {
			if err := untangleAdjacentLevels(ctx, byLevel); err != nil {
				return err
			}
		}
		if probe != nil {
			fewer, err := bothSweepsFindFewer(ctx, byLevel, initialOrder)
			if err != nil {
				return err
			}
			probe.CanDiffer = fewer
		}
		if verify != nil {
			verify()
		}
	}
	if err := p.placeAndAlignLevels(ctx, g, byLevel); err != nil {
		return err
	}
	direction := g.Nodes[0].ContainerDirection()
	if direction == geo.Left || direction == geo.Top {
		mirrorRankBlocks(g, direction)
	}
	if p.ClearLoopRanks {
		if err := clearLoopRanks(g, byLevel, direction, guard); err != nil {
			return err
		}
	}
	complete = true
	return nil
}

// sweepBothWays orders byLevel twice, sweeping from the top and from the
// bottom, each followed by sifting and joint adjacent-level untangling, and
// keeps the order with fewer crossings so a worse bottom-up sweep never
// replaces a lower-crossing top-down solution. Both passes start from the same
// order, with recursively reorderable container children snapshotted, so
// neither leaks into the other. preferTopDown decides a tie.
func sweepBothWays(ctx context.Context, byLevel map[int][]*placementNode, preferTopDown bool) error {
	initialOrder := snapshotHierarchyOrder(byLevel)
	minimizeHierarchyCrossings(byLevel, false)
	if err := globalSifting(byLevel); err != nil {
		return err
	}
	if err := untangleAdjacentLevels(ctx, byLevel); err != nil {
		return err
	}
	var scratch crossingScratch
	tdCrossings, _ := totalHierarchyCrossings(byLevel, &scratch)
	tdOrder := snapshotHierarchyOrder(byLevel)

	restoreHierarchyOrder(byLevel, initialOrder)
	initializeRanks(byLevel)
	minimizeHierarchyCrossings(byLevel, true)
	if err := globalSifting(byLevel); err != nil {
		return err
	}
	if err := untangleAdjacentLevels(ctx, byLevel); err != nil {
		return err
	}
	buCrossings, _ := totalHierarchyCrossings(byLevel, &scratch)
	bestCrossings := buCrossings
	bestOrder := snapshotHierarchyOrder(byLevel)
	if tdCrossings < bestCrossings || preferTopDown && tdCrossings == bestCrossings {
		bestCrossings = tdCrossings
		bestOrder = tdOrder
	}
	if bestCrossings > 0 {
		restoreHierarchyOrder(byLevel, initialOrder)
		initializeRanks(byLevel)
		if err := optimizeDirectedCrossings(ctx, byLevel, preferTopDown); err != nil {
			return err
		}
		dirCrossings, _ := totalHierarchyCrossings(byLevel, &scratch)
		if dirCrossings < bestCrossings {
			return nil
		}
	}
	restoreHierarchyOrder(byLevel, bestOrder)
	initializeRanks(byLevel)
	return nil
}

func (p Placement) placeAndAlignLevels(ctx context.Context, g *layoutgraph.Graph, byLevel map[int][]*placementNode) error {
	// Only the root scope of a diagram whose source writes the keyword
	// compacts. A layout trial that ranks a root on its own must leave
	// diagrams without the keyword as they were. Nested placement lays the
	// scopes nested in the root out again and scores its candidates against
	// each other, and narrowing their contents can make a candidate win whose
	// connections run backward.
	p.compactFree = g.RootHierarchyKeyword && g.Nodes[0].Container == nil
	isHorizontal := IsHorizontal(g.Nodes)
	if isHorizontal {
		transpose(g)
	}
	p.placeNodesByLevel(g, byLevel, isHorizontal)
	for level := 0; level < len(byLevel); level++ {
		byLevel[level] = removeTableColumnNodes(byLevel[level])
		computeLevelRanks(byLevel[level])
	}
	pruneRemovedPlacementLinks(byLevel)
	if err := p.alignHierarchy(ctx, byLevel); err != nil {
		if isHorizontal {
			transpose(g)
		}
		return err
	}
	if isHorizontal {
		transpose(g)
		p.alignHorizontalHierarchyTableColumns(g, byLevel)
	}
	return nil
}

type hierarchyOrderSnapshot struct {
	levels   map[int][]*placementNode
	children map[*placementNode][]*placementNode
}

func snapshotHierarchyOrder(byLevel map[int][]*placementNode) hierarchyOrderSnapshot {
	snap := hierarchyOrderSnapshot{
		levels:   snapshotLevelOrder(byLevel),
		children: make(map[*placementNode][]*placementNode),
	}
	var saveChildren func(nodes []*placementNode)
	saveChildren = func(nodes []*placementNode) {
		for _, pn := range nodes {
			if len(pn.children) == 0 {
				continue
			}
			if pn.optimizeChildrenCrossings {
				cp := make([]*placementNode, len(pn.children))
				copy(cp, pn.children)
				snap.children[pn] = cp
			}
			saveChildren(pn.children)
		}
	}
	for level := 0; level < len(byLevel); level++ {
		saveChildren(byLevel[level])
	}
	return snap
}

func restoreHierarchyOrder(byLevel map[int][]*placementNode, snap hierarchyOrderSnapshot) {
	restoreLevelOrder(byLevel, snap.levels)
	for pn, saved := range snap.children {
		copy(pn.children, saved)
	}
}

// alignHorizontalHierarchyTableColumns shifts leaf SQL tables vertically within
// their level when doing so aligns their facing column-to-column port(s) cleanly
// with adjacent-level peer columns in the same hierarchy without violating level
// order, long-edge dummy lanes, sibling gaps, decoration overhangs, or loops.
func (p Placement) alignHorizontalHierarchyTableColumns(g *layoutgraph.Graph, byLevel map[int][]*placementNode) {
	if g == nil || len(byLevel) < 2 {
		return
	}
	inGraph := make(map[*layoutgraph.Node]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		if n != nil {
			inGraph[n] = true
		}
	}
	minGap := siblingSpacing + p.ExtraSiblingGap
	for level := 0; level < len(byLevel); level++ {
		row := byLevel[level]
		for idx, pn := range row {
			if pn.isDummy || pn.isContainer || pn.graphNode == nil {
				continue
			}
			node := pn.graphNode
			if !node.IsTable() || node.FixedTopLeft != nil || node.TopLeft == nil {
				continue
			}
			// Only align leaf tables whose cross-level structural connections are
			// same-hierarchy column-to-column edges with a single consistent
			// vertical port offset.
			var targetDY float64
			hasDY := false
			consistent := true
			for _, e := range node.Edges {
				if e == nil || e.IsInvisible || e.IsLoop() {
					continue
				}
				if !e.IsBetweenTableColumns() {
					consistent = false
					break
				}
				other := node.Adjacent(e)
				if other == nil || !inGraph[other] || !other.IsTable() || other.TopLeft == nil {
					consistent = false
					break
				}
				if *e.FromTableColumnIndex < 0 || *e.FromTableColumnIndex >= e.From.NumColumns() ||
					*e.ToTableColumnIndex < 0 || *e.ToTableColumnIndex >= e.To.NumColumns() {
					consistent = false
					break
				}
				fromPort, toPort, hasFrom, hasTo, _ := e.FacingTablePortValues(nil, nil)
				if !hasFrom || !hasTo {
					consistent = false
					break
				}
				dy := toPort.Y - fromPort.Y
				if e.To == node {
					dy = fromPort.Y - toPort.Y
				}
				if !hasDY {
					targetDY = dy
					hasDY = true
				} else if math.Abs(dy-targetDY) > 1.0 {
					consistent = false
					break
				}
			}
			if !consistent || !hasDY || math.Abs(targetDY) < 1.0 {
				continue
			}
			nodeTopOver, nodeBotOver := nodeVerticalDecorationOverhang(node)
			nodeTop := node.TopLeft.Y + targetDY - nodeTopOver - node.LoopOffsets[geo.Top]
			nodeBot := node.TopLeft.Y + targetDY + node.Height + nodeBotOver + node.LoopOffsets[geo.Bottom]
			fits := true
			for otherIdx, otherPN := range row {
				if otherIdx == idx || otherPN.graphNode == nil || otherPN.graphNode.TopLeft == nil {
					continue
				}
				o := otherPN.graphNode
				gap := minGap
				var oTop, oBot float64
				if otherPN.isDummy {
					// Synthetic chaining dummies are not in g.Nodes and are not
					// un-transposed by transpose(g), so their vertical lane in
					// horizontal hierarchies remains on the X axis.
					gap = siblingDummySpacing + p.ExtraSiblingGap
					oTop = o.TopLeft.X
					oBot = o.TopLeft.X + o.Width
				} else {
					oTopOver, oBotOver := nodeVerticalDecorationOverhang(o)
					oTop = o.TopLeft.Y - oTopOver - o.LoopOffsets[geo.Top]
					oBot = o.TopLeft.Y + o.Height + oBotOver + o.LoopOffsets[geo.Bottom]
				}
				if otherIdx < idx && oBot+gap > nodeTop {
					fits = false
					break
				}
				if otherIdx > idx && nodeBot+gap > oTop {
					fits = false
					break
				}
			}
			if fits {
				node.Translate(0, targetDY)
			}
		}
	}
}

func nodeVerticalDecorationOverhang(node *layoutgraph.Node) (top, bottom float64) {
	if node == nil {
		return 0, 0
	}
	hasLabel := node.Label != nil && (node.Label.Position.IsOutside() || node.Label.Position.IsBorder())
	hasIcon := node.Icon != nil && !node.IsImage() && node.Icon.Position.IsOutside()
	if !hasLabel && !hasIcon {
		return 0, 0
	}
	box := geo.NewBox(geo.NewPoint(0, 0), node.Width, node.Height)
	extend := func(pos label.Position, width, height float64) {
		p := pos.GetPointOnBox(box, label.PADDING, width, height)
		if p.Y < 0 {
			top = math.Max(top, math.Ceil(-p.Y))
		}
		if overBottom := p.Y + height - node.Height; overBottom > 0 {
			bottom = math.Max(bottom, math.Ceil(overBottom))
		}
	}
	if hasLabel {
		extend(node.Label.Position, node.Label.Width, node.Label.Height)
	}
	if hasIcon {
		size := node.OutsideIconReserve()
		extend(node.Icon.Position, size, size)
	}
	return top, bottom
}

// create placement nodes recursively and set the container whenever required
func createPlacementNodes(g *layoutgraph.Graph, nodes []*layoutgraph.Node, rand *rand.Rand) []*placementNode {
	placementNodes, _ := createPlacementNodesWithEdges(g, nodes, rand)
	return placementNodes
}

// createPlacementNodesWithEdges builds placement nodes bottom-up in O(N) time
// and tracks whether any node in the returned slice (or any descendant) carries
// at least one graph edge. When false, crossing minimization cannot reorder the
// slice, so preserving declaration order avoids arbitrary shuffling of
// unconnected container children.
func createPlacementNodesWithEdges(g *layoutgraph.Graph, nodes []*layoutgraph.Node, rand *rand.Rand) ([]*placementNode, bool) {
	var placementNodes []*placementNode
	hasEdges := false
	for _, node := range nodes {
		pn := newPlacementNode(node.HierarchyLevel(), node)
		placementNodes = append(placementNodes, pn)
		if len(node.Edges) > 0 {
			hasEdges = true
		}
		if node.IsTable() {
			pn.children = make([]*placementNode, node.NumColumns())
			pn.optimizeChildrenCrossings = false
			pn.isContainer = false
			for i := 0; i < node.NumColumns(); i++ {
				pn.children[i] = newPlacementNode(pn.level, nil)
				pn.children[i].container = pn
				pn.children[i].isDummy = true
			}
		} else {
			pn.optimizeChildrenCrossings = true
			pn.children = make([]*placementNode, 0, len(g.Containers[node]))
			children, childHasEdges := createPlacementNodesWithEdges(g, g.Containers[node], rand)
			if childHasEdges {
				hasEdges = true
			}
			for _, child := range children {
				if child.container == nil {
					child.container = pn
					pn.children = append(pn.children, child)
				}
			}
			pn.isContainer = len(pn.children) > 0
		}
	}
	if rand != nil && hasEdges {
		rand.Shuffle(len(placementNodes), func(i, j int) {
			placementNodes[i], placementNodes[j] = placementNodes[j], placementNodes[i]
		})
	}
	return placementNodes, hasEdges
}

func connectPlacementNodes(g *layoutgraph.Graph, nodes []*placementNode) {
	nodeToPlacementNode := map[*layoutgraph.Node]*placementNode{}
	queue := make([]*placementNode, 0, len(nodes))
	queue = append(queue, nodes...)
	for len(queue) > 0 {
		pn := queue[0]
		queue = queue[1:]
		nodeToPlacementNode[pn.graphNode] = pn
		queue = append(queue, pn.children...)
	}

	// Track which tables have >=2 distinct column indices referenced in this
	// hierarchy so single-sided column edges only attach to column dummies when
	// relative column ordering on that table actually distinguishes neighbors.
	tableCols := make(map[*layoutgraph.Node]map[int]struct{})
	recordCol := func(n *layoutgraph.Node, idx *int) {
		if n == nil || !n.IsTable() || idx == nil {
			return
		}
		cols := tableCols[n]
		if cols == nil {
			cols = make(map[int]struct{})
			tableCols[n] = cols
		}
		cols[*idx] = struct{}{}
	}
	for _, edge := range g.Edges {
		if edge.HasTableColumn() {
			recordCol(edge.From, edge.FromTableColumnIndex)
			recordCol(edge.To, edge.ToTableColumnIndex)
		}
	}

	for _, edge := range g.Edges {
		from := nodeToPlacementNode[edge.From]
		to := nodeToPlacementNode[edge.To]
		to.connect(from)

		if edge.IsBetweenTableColumns() {
			// connect the rows
			if edge.From.IsTable() && edge.To.IsTable() &&
				*edge.FromTableColumnIndex >= 0 && *edge.FromTableColumnIndex < len(from.children) &&
				*edge.ToTableColumnIndex >= 0 && *edge.ToTableColumnIndex < len(to.children) {
				from = from.children[*edge.FromTableColumnIndex]
				to = to.children[*edge.ToTableColumnIndex]
				to.connect(from)
			}
		} else if edge.HasTableColumn() {
			colFrom, colTo := from, to
			if edge.From.IsTable() && edge.FromTableColumnIndex != nil && len(tableCols[edge.From]) >= 2 &&
				*edge.FromTableColumnIndex >= 0 && *edge.FromTableColumnIndex < len(from.children) {
				colFrom = from.children[*edge.FromTableColumnIndex]
			}
			if edge.To.IsTable() && edge.ToTableColumnIndex != nil && len(tableCols[edge.To]) >= 2 &&
				*edge.ToTableColumnIndex >= 0 && *edge.ToTableColumnIndex < len(to.children) {
				colTo = to.children[*edge.ToTableColumnIndex]
			}
			if colFrom != from || colTo != to {
				colTo.connect(colFrom)
			}
		}
	}
}

// breakLongConnections creates chains of dummy nodes when two nodes are connected but their level distance is greater than 1
// . ┌──────────┐           ┌──────────┐
// . │          │           │          │
// . └────┬─────┘           └────┬─┬───┘
// .      │                      │ │
// . ┌────▼─────┐                │ │
// . │          │                │ │
// . │          ◄────────────────┘ │
// . │          │              #########
// . │          │              # dummy #
// . │          │              #########
// . └─────┬────┘                  │
// .       │                       │
// .  ┌────▼─────┐         ┌───────▼──┐
// .  │          │         │          │
// .  └──────────┘         └──────────┘
func breakLongConnections(nodes []*placementNode, byLevel map[int][]*placementNode) []*placementNode {
	var dummies []*placementNode
	for _, pn := range nodes {
		belows := make([]*placementNode, 0, len(pn.belows))
		for below := range pn.belows {
			if below.level-pn.level > 1 {
				belows = append(belows, below)
			}
		}
		xsort.StableFunc(belows, func(a, b *placementNode) int {
			if order := cmp.Compare(a.rank, b.rank); order != 0 {
				return order
			}
			return cmp.Compare(a.level, b.level)
		})
		for _, below := range belows {
			delete(pn.belows, below)
			delete(below.aboves, pn)

			above := pn
			for level := pn.level + 1; level < below.level; level++ {
				dummyID := -layoutgraph.EntityID(len(dummies) + 1)
				dummy := newPlacementNode(level, layoutgraph.NewNode(dummyID, 1, 1))
				dummy.isChainningConnection = true
				dummy.isDummy = true
				dummy.rank = len(byLevel[level])
				dummy.connect(above)
				dummies = append(dummies, dummy)
				byLevel[level] = append(byLevel[level], dummy)
				above = dummy
			}
			below.connect(above)
		}
		dummies = append(dummies, breakLongConnections(pn.children, byLevel)...)
	}
	return dummies
}

func groupPlacementNodesByLevel(nodes []*placementNode) map[int][]*placementNode {
	byLevel := map[int][]*placementNode{}
	for _, pn := range nodes {
		byLevel[pn.level] = append(byLevel[pn.level], pn)
	}
	return byLevel
}

// removeTableColumnNodes removes nodes where `graphNode == nil` and restores edge references
func removeTableColumnNodes(nodes []*placementNode) []*placementNode {
	newNodes := make([]*placementNode, 0, len(nodes))
	for _, node := range nodes {
		if node.isDummy {
			if node.graphNode == nil {
				// table column
				continue
			} else if node.isChainningConnection {
				above := node.findNonDummyNode(true)
				below := node.findNonDummyNode(false)
				if above == nil || below == nil || above.graphNode == nil || below.graphNode == nil {
					// dummy node chaining a long connection between two table columns
					continue
				}
			}
		}
		newNodes = append(newNodes, node)
		node.children = removeTableColumnNodes(node.children)
	}
	return newNodes
}

// pruneRemovedPlacementLinks removes any dangling aboves/belows references to
// table-column or chaining dummy nodes stripped by removeTableColumnNodes so
// Brandes-Kopf alignment never resolves an unmapped neighbor.
func pruneRemovedPlacementLinks(byLevel map[int][]*placementNode) {
	kept := make(map[*placementNode]struct{})
	for level := 0; level < len(byLevel); level++ {
		iterAllDescendants(byLevel[level], func(pn *placementNode) {
			kept[pn] = struct{}{}
		})
	}
	for pn := range kept {
		for above := range pn.aboves {
			if _, ok := kept[above]; !ok {
				delete(pn.aboves, above)
			}
		}
		for below := range pn.belows {
			if _, ok := kept[below]; !ok {
				delete(pn.belows, below)
			}
		}
	}
}

func (p Placement) placeNodesByLevel(g *layoutgraph.Graph, byLevel map[int][]*placementNode, isHorizontal bool) {
	siblingGap := siblingSpacing + p.ExtraSiblingGap
	yOffset := 0.0
	for i := 0; i < len(byLevel); i++ {
		var nodes []*layoutgraph.Node
		levelHeight := 0.0
		xOffset := 0.0
		for j, pn := range byLevel[i] {
			nodes = append(nodes, pn.graphNode)
			pn.graphNode.TopLeft = geo.NewPoint(xOffset, yOffset)
			if !pn.isDummy {
				placeDescendantsInRow(g, pn, p.compactFree, false)
				leftOver, rightOver := nodeLateralDecorationOverhang(pn.graphNode)
				if len(pn.graphNode.LoopOffsets) > 0 {
					leftOver = math.Max(leftOver, math.Ceil(pn.graphNode.LoopOffsets[geo.Left]))
					rightOver = math.Max(rightOver, math.Ceil(pn.graphNode.LoopOffsets[geo.Right]))
				}
				if j > 0 && leftOver > 0 {
					translatePlacementNode(pn, leftOver, 0)
					xOffset += leftOver
				}
				levelHeight = math.Max(levelHeight, pn.graphNode.Height)
				xOffset += math.Ceil(pn.graphNode.Width) + rightOver + siblingGap
			} else {
				xOffset += siblingGap
			}
		}
		distanceToNextLevel := p.minimumDistanceToNextLevel(byLevel[i], isHorizontal)
		yOffset += math.Ceil(levelHeight + distanceToNextLevel + 2*layoutgraph.MinPortClearance)

		// move to center
		center := layoutgraph.Nodes(nodes).Center()
		center.Y = math.Ceil(center.Y)
		for _, pn := range byLevel[i] {
			yDiff := math.Ceil(center.Y - pn.graphNode.Center().Y)
			translatePlacementNode(pn, 0, yDiff)
		}
	}
}

func translatePlacementNode(pn *placementNode, dx, dy float64) {
	if pn.graphNode != nil && pn.graphNode.TopLeft != nil {
		pn.graphNode.Translate(dx, dy)
	}
	for _, child := range pn.children {
		translatePlacementNode(child, dx, dy)
	}
}

// recursively place all descendants of a given container
func placeDescendants(g *layoutgraph.Graph, root *placementNode) {
	placeDescendantsInRow(g, root, false, false)
}

// placeDescendantsInRow places the descendants of root in rows. With
// packFree, the contents of the containers nested in a container whose
// interior has no connections sit NodeGap apart, as packing would place
// them: packing narrows the rows inside those containers but leaves the
// containers where they are, which would open gaps between them. The free
// container's own row keeps the spacing alignment keeps between the shapes
// of a container, so compaction takes out only the room alignment added.
func placeDescendantsInRow(g *layoutgraph.Graph, root *placementNode, packFree, packed bool) {
	if !root.isContainer {
		return
	}
	inner := packFree && placementInteriorFree(root)
	padding := g.ContainerPadding(root.graphNode, true)
	tl := root.graphNode.InsidePlacement(1, 1, padding)
	x := tl.X
	for i, child := range root.children {
		child.graphNode.TopLeft = geo.NewPoint(x, tl.Y)
		placeDescendantsInRow(g, child, packFree, inner)
		leftOver, rightOver := nodeLateralDecorationOverhang(child.graphNode)
		if len(child.graphNode.LoopOffsets) > 0 {
			leftOver = math.Max(leftOver, math.Ceil(child.graphNode.LoopOffsets[geo.Left]))
			rightOver = math.Max(rightOver, math.Ceil(child.graphNode.LoopOffsets[geo.Right]))
		}
		if i > 0 && leftOver > 0 {
			child.graphNode.MoveWithChildren(leftOver, 0)
			x += leftOver
		}
		gap := siblingSpacing
		if packed {
			gap = layoutgraph.NodeGap
		}
		x += math.Ceil(child.graphNode.Width) + rightOver + gap
	}
	childrenTL, childrenBR := layoutgraph.Nodes(g.Containers[root.graphNode]).BoundingBox()
	root.graphNode.FitToBoundingBox(childrenTL, childrenBR, padding)
}

// nodeLateralDecorationOverhang returns how far a node's outside/border label
// and outside icon extend past its left and right body edges in the current
// (possibly transposed) coordinate system.
func nodeLateralDecorationOverhang(node *layoutgraph.Node) (left, right float64) {
	if node == nil {
		return 0, 0
	}
	hasLabel := node.Label != nil && (node.Label.Position.IsOutside() || node.Label.Position.IsBorder())
	hasIcon := node.Icon != nil && !node.IsImage() && node.Icon.Position.IsOutside()
	if !hasLabel && !hasIcon {
		return 0, 0
	}
	box := geo.NewBox(geo.NewPoint(0, 0), node.Width, node.Height)
	extend := func(pos label.Position, width, height float64) {
		p := pos.GetPointOnBox(box, label.PADDING, width, height)
		if p.X < 0 {
			left = math.Max(left, math.Ceil(-p.X))
		}
		if overRight := p.X + width - node.Width; overRight > 0 {
			right = math.Max(right, math.Ceil(overRight))
		}
	}
	if hasLabel {
		extend(node.Label.Position, node.Label.Width, node.Label.Height)
	}
	if hasIcon {
		size := node.OutsideIconReserve()
		extend(node.Icon.Position, size, size)
	}
	return left, right
}

// minimumDistanceToNextLevel reserves room for crossings and labels between adjacent ranks.
func (p Placement) minimumDistanceToNextLevel(levelNodes []*placementNode, isHorizontal bool) float64 {
	var scratch crossingScratch
	segments := scratch.crossLevelSegments(levelNodes, false, true)
	crossings := scratch.countCrossings(segments)
	crossingsDistance := float64(crossings) * crossingSpacing

	nextLevelEdges := 0
	labeledEdges := 0
	maxLabelSize := 0.
	junctionGap := 0.
	maxFan := 0
	var outCounts, inCounts map[*layoutgraph.Node]int
	if p.DirectedMode {
		outCounts = make(map[*layoutgraph.Node]int)
		inCounts = make(map[*layoutgraph.Node]int)
	}
	iterAllDescendants(levelNodes, func(node *placementNode) {
		if node.isDummy {
			return
		}
		for _, edge := range node.graphNode.Edges {
			if edge.Label == nil && !p.CompactSpacing && !p.DirectedMode && edge.JunctionSpan == 0 {
				continue
			}
			adjacent := node.graphNode.Adjacent(edge)
			if adjacent.Hierarchy == nil {
				continue
			}
			// A return connection can skip ranks. Reserve its attachment
			// span once, crediting the clearance at each intervening gap.
			levels := adjacent.HierarchyLevel() - node.level
			if edge.JunctionSpan > 0 && levels > 0 {
				junctionGap = max(junctionGap, float64(edge.JunctionSpan)-2*float64(levels)*layoutgraph.MinPortClearance)
			}
			if levels != 1 {
				continue
			}
			if p.DirectedMode {
				outCounts[node.graphNode]++
				inCounts[adjacent]++
				if c := outCounts[node.graphNode]; c > maxFan {
					maxFan = c
				}
				if c := inCounts[adjacent]; c > maxFan {
					maxFan = c
				}
			}
			if edge.Label == nil && !p.CompactSpacing {
				continue
			}
			nextLevelEdges++
			if edge.Label == nil {
				continue
			}
			labeledEdges++
			size, span := edge.Label.Height, edge.MinHeight
			if isHorizontal {
				size, span = edge.Label.Width, edge.MinWidth
			}
			if edge.Label.StaticIcon.Position != label.Unset {
				// Fixed icons can sit at a quarter of the route. The adapter
				// reserves the full span, including the two port clearances.
				size = max(size, float64(span)-2*layoutgraph.MinPortClearance)
			} else {
				// Inline captions can center themselves between the markers.
				radii := edge.Label.StaticIcon.MarkerRadii
				size += 2 * max(0, max(radii[0], radii[1])-layoutgraph.MinPortClearance)
			}
			maxLabelSize = max(maxLabelSize, size)
		}
	})
	fanDistance := 0.0
	if p.DirectedMode && maxFan >= 4 {
		// Multi-branch fans exiting/entering a stretched forward face need
		// nested stepped channels between adjacent ranks.
		nestedTracks := (maxFan + 1) / 2
		fanDistance = math.Min(parentSpacing, float64(nestedTracks)*24.0)
	}
	fanDistance = max(fanDistance, junctionGap)
	// Parallel edges share a crossing segment, but still need separate routing lanes.
	if p.CompactSpacing && len(segments) == 1 && nextLevelEdges == 1 && maxLabelSize == 0 {
		return max(junctionGap, layoutgraph.ConnectedNodeGap-2*layoutgraph.MinPortClearance)
	}
	// In a planar, unlabeled strip, disjoint transverse runs can use the
	// same channel. Estimate the simultaneous demand on each boundary
	// between rank slots and leave clearance at both ends of the strip.
	// Final placement and routing validate this estimate at actual box sizes.
	if p.CompactChannels && crossings == 0 && nextLevelEdges <= len(segments) {
		if maxLabelSize == 0 {
			return math.Max(compactChannelSpace(segments), fanDistance)
		}
		if p.DirectedMode {
			// A planar labeled strip does not need crossingSpacing on top of
			// 2*MinPortClearance; reserve comfortable margin around the label.
			labelPad := 20.0
			if labeledEdges >= 2 {
				labelPad = 32.0
			}
			return math.Round(math.Max(math.Max(compactChannelSpace(segments), maxLabelSize+labelPad), fanDistance))
		}
	}
	labelSpace := maxLabelSize + crossingSpacing
	if p.DirectedMode && !p.CompactSpacing && labeledEdges >= 2 && maxLabelSize > 0 {
		// Multiple labels sharing a rank gap need extra separation so crossing
		// edge captions do not collide, without capping large single labels.
		labelSpace = math.Max(labelSpace, math.Min(2.2*maxLabelSize+crossingSpacing, parentSpacing))
	}
	// Routes can share space at crossings, but the label needs its full extent.
	return math.Round(math.Max(math.Max(math.Min(crossingsDistance, parentSpacing), labelSpace), fanDistance))
}

// compactChannelSpace counts the runs covering each interval between two
// neighboring slots. The caller separately reserves clearance at each port.
func compactChannelSpace(segments []layoutgraph.CrossingSegment) float64 {
	last := 0
	for _, s := range segments {
		last = max(last, int(s.Start.X), int(s.End.X))
	}
	changes := make([]int, last+1)
	for _, s := range segments {
		a, b := int(s.Start.X), int(s.End.X)
		changes[min(a, b)]++
		changes[max(a, b)]--
	}
	peak, active := 0, 0
	for _, change := range changes {
		active += change
		peak = max(peak, active)
	}
	return min(crossingSpacing, max(layoutgraph.ConnectedNodeGap-2*layoutgraph.MinPortClearance, float64(peak)*layoutgraph.MinPortClearance))
}

func isSource(n *layoutgraph.Node) bool {
	for _, e := range n.Edges {
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		if e.HasSourceArrow() == e.HasTargetArrow() || (e.HasSourceArrow() && e.From == n) || (e.HasTargetArrow() && e.To == n) {
			return false
		}
	}
	return true
}

func isSink(n *layoutgraph.Node) bool {
	for _, e := range n.Edges {
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		if e.HasSourceArrow() == e.HasTargetArrow() || (e.HasTargetArrow() && e.From == n) || (e.HasSourceArrow() && e.To == n) {
			return false
		}
	}
	return true
}

func iterContainersBFS(g *layoutgraph.Graph, apply func(n *layoutgraph.Node)) {
	queue := make([]*layoutgraph.Node, 0, len(g.Nodes))
	queue = append(queue, g.Nodes...)
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr.IsContainer() {
			queue = append(queue, g.Containers[curr]...)
		}
		apply(curr)
	}
}

func transpose(g *layoutgraph.Graph) {
	iterContainersBFS(g, func(n *layoutgraph.Node) {
		n.Transpose()
		// Container fitting runs in the transposed coordinate system too.
		n.DesiredWidth, n.DesiredHeight = n.DesiredHeight, n.DesiredWidth
		if n.Label != nil {
			n.Label.Width, n.Label.Height = n.Label.Height, n.Label.Width
			n.Label.Position = n.Label.Position.Transposed()
		}
		if n.Icon != nil {
			n.Icon.Position = n.Icon.Position.Transposed()
		}
	})
}

// Reversing rank order moves each block with its contents. Its labels and
// icons still occupy the same authored sides of the block after the move.
func mirrorRankBlocks(g *layoutgraph.Graph, direction geo.Orientation) {
	for _, block := range g.Nodes {
		before := *block.TopLeft
		block.Mirror(direction == geo.Left, direction == geo.Top)
		dx, dy := block.TopLeft.X-before.X, block.TopLeft.Y-before.Y
		for _, child := range g.Containers[block] {
			child.MoveWithChildren(dx, dy)
		}
	}
}

func (pn *placementNode) DebugID() string {
	return fmt.Sprintf("%s[%d, %d]", pn.graphNode.DebugID(), pn.level, pn.rank)
}
