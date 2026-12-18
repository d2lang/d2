package routing

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

const maxDynamicFacePorts = 24

func isDirectedMultiPortRect(node *layoutgraph.Node) bool {
	if node == nil || node.Hierarchy == nil || node.IsContainer() || node.IsTable() || node.IsInvisible || node.TopLeft == nil {
		return false
	}
	st := node.ShapeType()
	return st == "" || st == shape.SQUARE_TYPE || st == shape.REAL_SQUARE_TYPE
}

func directedScopeFlowDir(node *layoutgraph.Node) geo.Orientation {
	if node == nil {
		return geo.NONE
	}
	return node.ContainerDirection()
}

func directedFacePortInset(faceLen float64, count int) float64 {
	minInset := math.Ceil(faceCornerMargin(faceLen, fanMarkerPitch))
	return math.Min(math.Max(22.0, minInset), math.Max(minInset, (faceLen-float64(count-1)*28.0)/2.0))
}

func directedEdgeSemanticEndpoints(e *layoutgraph.Edge) (from, to *layoutgraph.Node) {
	if e == nil {
		return nil, nil
	}
	if f, t, ok := e.DirectedEndpoints(); ok {
		return f, t
	}
	return e.From, e.To
}

// directedScopePeerBlock returns the sibling block of node in node.Container
// that owns adj (adj itself for direct siblings, or adj's enclosing container
// in node.Container for cross-container edges into sibling containers).
func directedScopePeerBlock(node, adj *layoutgraph.Node) *layoutgraph.Node {
	if node == nil || adj == nil || node.Hierarchy == nil {
		return nil
	}
	cur := adj
	for depth := 0; cur != nil && cur.Container != node.Container && depth < layoutgraph.MaxTopologyDepth; depth++ {
		cur = cur.Container
	}
	if cur == nil || cur == node || cur.Container != node.Container || cur.Hierarchy != node.Hierarchy {
		return nil
	}
	return cur
}

func directedScopePeerBlockGuarded(node, adj *layoutgraph.Node, step func() error) (*layoutgraph.Node, error) {
	if node == nil || adj == nil || node.Hierarchy == nil {
		return nil, nil
	}
	cur := adj
	for depth := 0; cur != nil && cur.Container != node.Container && depth < layoutgraph.MaxTopologyDepth; depth++ {
		if err := step(); err != nil {
			return nil, err
		}
		cur = cur.Container
	}
	if cur == nil || cur == node || cur.Container != node.Container || cur.Hierarchy != node.Hierarchy {
		return nil, nil
	}
	return cur, nil
}

func countDirectedForwardLoads(node *layoutgraph.Node) (inFwd, outFwd int, upCenters, downCenters []float64) {
	if node == nil || node.Hierarchy == nil {
		return 0, 0, nil, nil
	}
	dir := directedScopeFlowDir(node)
	if dir == geo.NONE {
		return 0, 0, nil, nil
	}
	horizontal := dir.IsHorizontal()
	lvl := node.HierarchyLevel()
	for _, e := range node.Edges {
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		adj := node.Adjacent(e)
		adjBlock := directedScopePeerBlock(node, adj)
		if adjBlock == nil {
			continue
		}
		adjLvl := adjBlock.HierarchyLevel()
		// Match forward-flow routing eligibility: only edges whose semantic
		// source sits strictly upstream of its semantic target use forward-face
		// monotonic slots.
		semFrom, semTo := directedEdgeSemanticEndpoints(e)
		fromLvl, toLvl := lvl, adjLvl
		if semTo == node {
			fromLvl, toLvl = adjLvl, lvl
		} else if semFrom != node {
			continue
		}
		if fromLvl >= toLvl {
			continue
		}
		if adjLvl < lvl {
			inFwd++
			if adjLvl == lvl-1 && adj.TopLeft != nil {
				c := adj.Center()
				if horizontal {
					upCenters = append(upCenters, c.Y)
				} else {
					upCenters = append(upCenters, c.X)
				}
			}
		} else if adjLvl > lvl {
			outFwd++
			if adjLvl == lvl+1 && adj.TopLeft != nil {
				c := adj.Center()
				if horizontal {
					downCenters = append(downCenters, c.Y)
				} else {
					downCenters = append(downCenters, c.X)
				}
			}
		}
	}
	return inFwd, outFwd, upCenters, downCenters
}

func allCentersFitFace(centers []float64, lo, hi float64) bool {
	if len(centers) < 2 || lo >= hi {
		return false
	}
	for _, c := range centers {
		if c < lo-0.5 || c > hi+0.5 {
			return false
		}
	}
	return true
}

// addDirectedFacePorts builds custom ports for stretched rectangular hierarchy
// leaves when their forward faces carry more than 3 edges (or align directly
// with adjacent-rank peer centers). Returns handled=false to fall back to the
// standard shape snap points.
func (ovg *OVG) addDirectedFacePorts(node *layoutgraph.Node, guard *ovgBuildGuard) (bool, error) {
	if !guard.directedFacePorts || !isDirectedMultiPortRect(node) {
		return false, nil
	}
	dir := directedScopeFlowDir(node)
	if dir == geo.NONE {
		return false, nil
	}
	horizontal := dir.IsHorizontal()
	exitFace := dir
	entryFace := dir.GetOpposite()

	inFwd, outFwd, upCenters, downCenters := countDirectedForwardLoads(node)
	faceLen := node.Width
	faceLo := node.TopLeft.X
	if horizontal {
		faceLen = node.Height
		faceLo = node.TopLeft.Y
	}
	faceHi := faceLo + faceLen

	entryCount := min(inFwd, maxDynamicFacePorts)
	exitCount := min(outFwd, maxDynamicFacePorts)
	entryMulti := entryCount > 3 && faceLen >= float64(entryCount-1)*fanMarkerPitch+2*fanMarkerPitch
	exitMulti := exitCount > 3 && faceLen >= float64(exitCount-1)*fanMarkerPitch+2*fanMarkerPitch
	faceInset := faceCornerMargin(faceLen, fanMarkerPitch)
	entryAligned := !entryMulti && inFwd >= 2 && inFwd <= 3 && allCentersFitFace(upCenters, faceLo+faceInset, faceHi-faceInset)
	exitAligned := !exitMulti && outFwd >= 2 && outFwd <= 3 && allCentersFitFace(downCenters, faceLo+faceInset, faceHi-faceInset)
	if !entryMulti && !exitMulti && !entryAligned && !exitAligned {
		return false, nil
	}

	sideDirs := [4]geo.Orientation{geo.Top, geo.Left, geo.Bottom, geo.Right}
	snapPoints := node.Shape.SnapPointPercentages()
	ovg.Ports[node] = make([]*OVGNode, 0, 12+entryCount+exitCount)

	addUniformFace := func(side geo.Orientation, count int) error {
		if ovg.directedUniformFaces == nil {
			ovg.directedUniformFaces = make(map[*layoutgraph.Node]portDirectionSet)
		}
		ovg.directedUniformFaces[node] |= newPortDirectionSet(side)
		inset := directedFacePortInset(faceLen, count)
		usable := faceLen - 2*inset
		if usable < 0 {
			inset = faceLen / 2
			usable = 0
		}
		for j := 0; j < count; j++ {
			if err := guard.step(); err != nil {
				return err
			}
			var coord float64
			if count == 1 {
				coord = math.Round(faceLo + faceLen/2)
			} else {
				coord = math.Round(faceLo + inset + usable*float64(j)/float64(count-1))
			}
			var pt *geo.Point
			switch side {
			case geo.Top:
				pt = geo.NewPoint(coord, node.TopLeft.Y)
			case geo.Bottom:
				pt = geo.NewPoint(coord, node.TopLeft.Y+node.Height)
			case geo.Left:
				pt = geo.NewPoint(node.TopLeft.X, coord)
			default:
				pt = geo.NewPoint(node.TopLeft.X+node.Width, coord)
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

	addStandardFace := func(sideIdx int, side geo.Orientation, extraCenters []float64) error {
		rel := snapPoints[sideIdx]
		mid := len(rel) / 2
		type existingPort struct {
			coord float64
			node  *OVGNode
		}
		existing := make([]existingPort, 0, len(rel)+len(extraCenters))
		for j, point := range rel {
			if err := guard.step(); err != nil {
				return err
			}
			px := node.TopLeft.X + math.Round(node.Width*point.XPercentage)
			py := node.TopLeft.Y + math.Round(node.Height*point.YPercentage)
			port, err := guard.addPoint(ovg, geo.NewPoint(px, py))
			if err != nil {
				return err
			}
			ovg.Ports[node] = append(ovg.Ports[node], port)
			port.addPortOwner(node, side, j == mid)
			coord := px
			if horizontal {
				coord = py
			}
			existing = append(existing, existingPort{coord: coord, node: port})
		}
		if len(extraCenters) == 0 {
			return nil
		}
		xsort.Ordered(extraCenters)
		for _, c := range extraCenters {
			if err := guard.step(); err != nil {
				return err
			}
			coord := math.Round(c)
			if coord < faceLo+faceInset-0.5 || coord > faceHi-faceInset+0.5 {
				continue
			}
			dup := false
			for _, ex := range existing {
				if math.Abs(ex.coord-coord) < 2 {
					ex.node.addPortOwner(node, side, true)
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			var pt *geo.Point
			switch side {
			case geo.Top:
				pt = geo.NewPoint(coord, node.TopLeft.Y)
			case geo.Bottom:
				pt = geo.NewPoint(coord, node.TopLeft.Y+node.Height)
			case geo.Left:
				pt = geo.NewPoint(node.TopLeft.X, coord)
			default:
				pt = geo.NewPoint(node.TopLeft.X+node.Width, coord)
			}
			port, err := guard.addPoint(ovg, pt)
			if err != nil {
				return err
			}
			ovg.Ports[node] = append(ovg.Ports[node], port)
			port.addPortOwner(node, side, true)
			existing = append(existing, existingPort{coord: coord, node: port})
		}
		return nil
	}

	for i, side := range sideDirs {
		if err := guard.step(); err != nil {
			return false, err
		}
		switch {
		case side == entryFace && entryMulti:
			if err := addUniformFace(side, entryCount); err != nil {
				return false, err
			}
		case side == exitFace && exitMulti:
			if err := addUniformFace(side, exitCount); err != nil {
				return false, err
			}
		case side == entryFace && entryAligned:
			if err := addStandardFace(i, side, upCenters); err != nil {
				return false, err
			}
		case side == exitFace && exitAligned:
			if err := addStandardFace(i, side, downCenters); err != nil {
				return false, err
			}
		default:
			if err := addStandardFace(i, side, nil); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

type directedEdgePeer struct {
	edge      *layoutgraph.Edge
	peer      *layoutgraph.Node
	peerCross float64
	peerLevel int
}

type directedNestedTurn struct {
	active bool
	isX    bool
	target float64
	span   float64
}

func (t directedNestedTurn) turnMultiplier(corner *geo.Point) float64 {
	if !t.active || corner == nil {
		return 1.0
	}
	return t.turnMultiplierCoords(corner.X, corner.Y)
}

func (t directedNestedTurn) turnMultiplierCoords(x, y float64) float64 {
	if !t.active {
		return 1.0
	}
	coord := y
	if t.isX {
		coord = x
	}
	ratio := math.Min(1.0, math.Abs(coord-t.target)/math.Max(t.span, 100.0))
	return 0.75 + 0.25*ratio
}

func (router *ovgEdgeRouter) directedHubPeersAndPorts(
	node *layoutgraph.Node,
	gEdge *layoutgraph.Edge,
	face geo.Orientation,
	outgoing bool,
) ([]directedEdgePeer, []geo.Point, int, bool, error) {
	if !isDirectedMultiPortRect(node) {
		return nil, nil, -1, false, nil
	}
	lvl := node.HierarchyLevel()
	horizontal := face.IsHorizontal()

	var peers []directedEdgePeer
	for _, e := range node.Edges {
		if err := router.work.step(); err != nil {
			return nil, nil, -1, false, err
		}
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		adj := node.Adjacent(e)
		adjBlock, err := directedScopePeerBlockGuarded(node, adj, router.work.step)
		if err != nil {
			return nil, nil, -1, false, err
		}
		if adjBlock == nil || adj.TopLeft == nil {
			continue
		}
		adjLvl := adjBlock.HierarchyLevel()
		semFrom, semTo := directedEdgeSemanticEndpoints(e)
		fromLvl, toLvl := lvl, adjLvl
		if semTo == node {
			fromLvl, toLvl = adjLvl, lvl
		} else if semFrom != node {
			continue
		}
		if fromLvl >= toLvl {
			continue
		}
		if outgoing && adjLvl <= lvl || !outgoing && adjLvl >= lvl {
			continue
		}
		c := adj.Center()
		cross := c.X
		if horizontal {
			cross = c.Y
		}
		peers = append(peers, directedEdgePeer{edge: e, peer: adj, peerCross: cross, peerLevel: adjLvl})
	}
	if len(peers) < 4 {
		return nil, nil, -1, false, nil
	}

	var pts []geo.Point
	seen := make(map[geo.Point]bool)
	for _, port := range router.ovg.Ports[node] {
		if err := router.work.step(); err != nil {
			return nil, nil, -1, false, err
		}
		if port.hasPortDirection(node, face) && !seen[*port.Point] {
			seen[*port.Point] = true
			pts = append(pts, *port.Point)
		}
	}
	if len(pts) < len(peers) {
		return nil, nil, -1, false, nil
	}

	xsort.Func(pts, func(a, b geo.Point) int {
		if horizontal {
			return cmp.Compare(a.Y, b.Y)
		}
		return cmp.Compare(a.X, b.X)
	})
	// This sort is confined to the peers that fit on one stretched
	// face. Share the sorter instead of specializing it for this record.
	xsort.SharedFunc(peers, func(a, b directedEdgePeer) int {
		if d := cmp.Compare(a.peerCross, b.peerCross); d != 0 {
			return d
		}
		if d := cmp.Compare(a.peerLevel, b.peerLevel); d != 0 {
			return d
		}
		return cmp.Compare(a.edge.ID, b.edge.ID)
	})

	idx := -1
	for i, ep := range peers {
		if ep.edge == gEdge {
			idx = i
			break
		}
	}
	if idx < 0 || idx >= len(pts) {
		return nil, nil, -1, false, nil
	}
	return peers, pts, idx, true, nil
}

// directedMonotonicFacePort returns the dedicated monotonic port on node's
// stretched multi-port forward face (load >= 4) corresponding to gEdge in
// peer-coordinate order, preventing earlier-routed edges from claiming slots
// needed by peers on one side and causing avoidable crossings.
func (router *ovgEdgeRouter) directedMonotonicFacePort(
	node *layoutgraph.Node,
	gEdge *layoutgraph.Edge,
	face geo.Orientation,
	outgoing bool,
) (geo.Point, bool, error) {
	_, pts, idx, ok, err := router.directedHubPeersAndPorts(node, gEdge, face, outgoing)
	if !ok || err != nil {
		return geo.Point{}, false, err
	}
	return pts[idx], true, nil
}

// computeDirectedNestedTurn derives a crossing-free nested turn coordinate along
// the flow axis for an edge incident on a stretched multi-port hub: outermost
// branches turn closest to the hub face, while inner branches turn progressively
// further away.
func computeDirectedNestedTurn(
	hub *layoutgraph.Node,
	face geo.Orientation,
	peers []directedEdgePeer,
	pts []geo.Point,
	idx int,
) directedNestedTurn {
	horizontal := face.IsHorizontal()
	portCross := func(p geo.Point) float64 {
		if horizontal {
			return p.Y
		}
		return p.X
	}
	faceGap := func(peer *layoutgraph.Node) (hubFace, dirFromHub, gap float64) {
		if blk := directedScopePeerBlock(hub, peer); blk != nil && blk.TopLeft != nil {
			peer = blk
		}
		switch face {
		case geo.Left:
			hf := hub.TopLeft.X
			return hf, -1, hf - (peer.TopLeft.X + peer.Width)
		case geo.Right:
			hf := hub.TopLeft.X + hub.Width
			return hf, 1, peer.TopLeft.X - hf
		case geo.Top:
			hf := hub.TopLeft.Y
			return hf, -1, hf - (peer.TopLeft.Y + peer.Height)
		default: // geo.Bottom
			hf := hub.TopLeft.Y + hub.Height
			return hf, 1, peer.TopLeft.Y - hf
		}
	}

	diff := peers[idx].peerCross - portCross(pts[idx])
	if math.Abs(diff) <= 1.0 {
		return directedNestedTurn{}
	}
	lowSide := diff < 0
	hubLvl := hub.HierarchyLevel()
	var sideIdxs []int
	minGap := math.Inf(1)
	minAllRank := math.MaxInt
	minSideRank := math.MaxInt
	for i, ep := range peers {
		_, _, g := faceGap(ep.peer)
		rd := ep.peerLevel - hubLvl
		if rd < 0 {
			rd = -rd
		}
		if rd < minAllRank {
			minAllRank = rd
		}
		d := ep.peerCross - portCross(pts[i])
		if (lowSide && d < -1.0) || (!lowSide && d > 1.0) {
			sideIdxs = append(sideIdxs, i)
			if g < minGap {
				minGap = g
			}
			if rd < minSideRank {
				minSideRank = rd
			}
		}
	}
	if len(sideIdxs) < 2 {
		return directedNestedTurn{}
	}
	// If every branch on this side skips past closer intermediate-rank peers,
	// intermediate nodes occupy the corridor, so let Dijkstra route freely.
	if minSideRank > minAllRank {
		return directedNestedTurn{}
	}
	// Bound the shared turn corridor by the tightest peer on the nearest rank
	// (including taller siblings on the opposite side), since the OVG corridor
	// tracks terminate before the closest adjacent-rank face.
	corridorGap := minGap
	for _, ep := range peers {
		rd := ep.peerLevel - hubLvl
		if rd < 0 {
			rd = -rd
		}
		if rd == minAllRank {
			if _, _, g := faceGap(ep.peer); g > 0 && g < corridorGap {
				corridorGap = g
			}
		}
	}

	hubFace, dirFromHub, edgeGap := faceGap(peers[idx].peer)
	if edgeGap <= 2*turnEndpointClearance || corridorGap <= 0 {
		return directedNestedTurn{}
	}

	// Outermost branch on each side gets sideRank 0 (turns closest to hub).
	sideRank := -1
	if lowSide {
		for r, i := range sideIdxs {
			if i == idx {
				sideRank = r
				break
			}
		}
	} else {
		for r := range sideIdxs {
			if sideIdxs[len(sideIdxs)-1-r] == idx {
				sideRank = r
				break
			}
		}
	}
	if sideRank < 0 {
		return directedNestedTurn{}
	}

	margin := corridorGap * 0.35
	if corridorGap > 2*(turnEndpointClearance+2.0) {
		margin = math.Max(turnEndpointClearance+2.0, math.Min(turnEndpointClearance+4.0, corridorGap*0.35))
	}
	usable := math.Max(0, corridorGap-2*margin)
	step := ovgPadding
	if len(sideIdxs) > 1 {
		step = math.Max(4.0, math.Min(56.0, usable/float64(len(sideIdxs)-1)))
	}
	offset := math.Min(edgeGap-margin, margin+float64(sideRank)*step)
	return directedNestedTurn{
		active: true,
		isX:    horizontal,
		target: hubFace + dirFromHub*offset,
		span:   math.Max(edgeGap, 100.0),
	}
}

// skipSlingshotForDirectedFace reports whether a forward hierarchy edge
// incident on a stretched multi-port hub (load >= 4) should bypass the 1-bend
// side-wall slingshot shortcut so the OVG router uses the hub's dedicated
// forward-face port instead.
func (router *ovgEdgeRouter) skipSlingshotForDirectedFace(ctx context.Context, gEdge *layoutgraph.Edge) (bool, error) {
	if !useDirectedFacePorts(ctx) || gEdge == nil || gEdge.IsLoop() || gEdge.HasTableColumn() {
		return false, nil
	}
	upNode, downNode := directedEdgeSemanticEndpoints(gEdge)
	if upNode == nil || downNode == nil {
		return false, nil
	}
	if downBlock, err := directedScopePeerBlockGuarded(upNode, downNode, router.work.step); err != nil {
		return false, err
	} else if downBlock != nil && upNode.HierarchyLevel() < downBlock.HierarchyLevel() {
		if dir := directedScopeFlowDir(upNode); dir != geo.NONE {
			if _, ok, err := router.directedMonotonicFacePort(upNode, gEdge, dir, true); err != nil || ok {
				return ok, err
			}
		}
	}
	if upBlock, err := directedScopePeerBlockGuarded(downNode, upNode, router.work.step); err != nil {
		return false, err
	} else if upBlock != nil && upBlock.HierarchyLevel() < downNode.HierarchyLevel() {
		if dir := directedScopeFlowDir(downNode); dir != geo.NONE {
			if _, ok, err := router.directedMonotonicFacePort(downNode, gEdge, dir.GetOpposite(), false); err != nil || ok {
				return ok, err
			}
		}
	}
	return false, nil
}

// populateDirectedForwardFacingPorts assigns dedicated monotonic ports on
// stretched multi-port forward faces (load >= 4) and biases the opposite
// endpoint toward its facing forward face when that endpoint is connected to
// a stretched hub. It also returns a crossing-free nested turn preference along
// the flow axis for tie-breaking equal-length orthogonal Z-routes.
func (router *ovgEdgeRouter) populateDirectedForwardFacingPorts(
	ctx context.Context,
	gEdge *layoutgraph.Edge,
	gSource, gTarget *layoutgraph.Node,
	fromFacingPorts, toFacingPorts map[geo.Point]bool,
) (preferFrom, preferTo, dedicated bool, nestedTurn directedNestedTurn, err error) {
	if !useDirectedFacePorts(ctx) || gEdge.IsLoop() || gEdge.HasTableColumn() {
		return false, false, false, directedNestedTurn{}, nil
	}
	upNode, downNode := directedEdgeSemanticEndpoints(gEdge)
	if upNode == nil || downNode == nil {
		return false, false, false, directedNestedTurn{}, nil
	}
	reversed := upNode == gTarget && downNode == gSource
	if !reversed && !(upNode == gSource && downNode == gTarget) {
		return false, false, false, directedNestedTurn{}, nil
	}

	var upPeers, downPeers []directedEdgePeer
	var upPts, downPts []geo.Point
	var upIdx, downIdx int
	var upDedicated, downDedicated bool
	upFace, downFace := geo.NONE, geo.NONE

	downBlock, err := directedScopePeerBlockGuarded(upNode, downNode, router.work.step)
	if err != nil {
		return false, false, false, directedNestedTurn{}, err
	}
	if downBlock != nil && upNode.HierarchyLevel() < downBlock.HierarchyLevel() {
		if dir := directedScopeFlowDir(upNode); dir != geo.NONE {
			upFace = dir
			downFace = dir.GetOpposite()
			upPeers, upPts, upIdx, upDedicated, err = router.directedHubPeersAndPorts(upNode, gEdge, upFace, true)
			if err != nil {
				return false, false, false, directedNestedTurn{}, err
			}
		}
	}
	upBlock, err := directedScopePeerBlockGuarded(downNode, upNode, router.work.step)
	if err != nil {
		return false, false, false, directedNestedTurn{}, err
	}
	if upBlock != nil && upBlock.HierarchyLevel() < downNode.HierarchyLevel() {
		if dir := directedScopeFlowDir(downNode); dir != geo.NONE {
			if upFace == geo.NONE {
				upFace = dir
			}
			downFace = dir.GetOpposite()
			downPeers, downPts, downIdx, downDedicated, err = router.directedHubPeersAndPorts(downNode, gEdge, downFace, false)
			if err != nil {
				return false, false, false, directedNestedTurn{}, err
			}
		}
	}
	if !upDedicated && !downDedicated {
		return false, false, false, directedNestedTurn{}, nil
	}

	upFacing, downFacing := fromFacingPorts, toFacingPorts
	if reversed {
		upFacing, downFacing = toFacingPorts, fromFacingPorts
	}
	preferUp, preferDown := false, false
	if upDedicated {
		upFacing[upPts[upIdx]] = true
		preferUp = true
	} else {
		for _, port := range router.ovg.Ports[upNode] {
			if err := router.work.step(); err != nil {
				return false, false, false, directedNestedTurn{}, err
			}
			if port.hasPortDirection(upNode, upFace) {
				upFacing[*port.Point] = true
				preferUp = true
			}
		}
	}

	if downDedicated {
		downFacing[downPts[downIdx]] = true
		preferDown = true
	} else {
		for _, port := range router.ovg.Ports[downNode] {
			if err := router.work.step(); err != nil {
				return false, false, false, directedNestedTurn{}, err
			}
			if port.hasPortDirection(downNode, downFace) {
				downFacing[*port.Point] = true
				preferDown = true
			}
		}
	}

	if reversed {
		preferFrom, preferTo = preferDown, preferUp
	} else {
		preferFrom, preferTo = preferUp, preferDown
	}
	if downDedicated && (!upDedicated || len(downPeers) >= len(upPeers)) {
		nestedTurn = computeDirectedNestedTurn(downNode, downFace, downPeers, downPts, downIdx)
	} else if upDedicated {
		nestedTurn = computeDirectedNestedTurn(upNode, upFace, upPeers, upPts, upIdx)
	}
	return preferFrom, preferTo, true, nestedTurn, nil
}
