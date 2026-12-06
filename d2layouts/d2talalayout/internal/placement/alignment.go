package placement

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/internal/xsort"

	"github.com/d2lang/d2/lib/geo"
)

// alignAxes tries to align connected nodes that currently differ on both axes.
// Below, a and b can be lined up. If b has more connections, consider its subgraph.
// .
// . ┌──────┐
// . │      │
// . │ a    │
// . │      │
// . └───┬──┘
// .     │
// .     │           ┌─────┐       ┌─────┐
// .     │           │     │       │     │
// .     └───────────►  b  ├───────►     │
// .                 └─────┘       └─────┘
func alignAxes(ctx context.Context, g *layoutgraph.Graph, txn *layoutgraph.Transaction) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	changed := false

	fixedNodes := g.FixedNodes()

	// Note: the edge from rootSentinel to tree root is not excluded here since if the root moves,
	// all connected nodes are moved so it should move the whole tree with it which would be okay
	isTreeEdge := g.TreeEdgeMap()
	g.AddIsolatedTreeEdges(isTreeEdge)
	// Tree nodes may be connected nodes when they are containers, so exclude them from the connected-node search.
	excluded := make([]*layoutgraph.Node, 0, len(g.NodeToTree)+len(fixedNodes)+1)
	for _, n := range g.Nodes {
		if _, has := g.NodeToTree[n]; has {
			excluded = append(excluded, n)
		}
	}
	excluded = append(excluded, fixedNodes...)
	excluded = append(excluded, nil) // last node is replaced with e.To/e.From below

	var edgeAbductions []*layoutgraph.EdgeAbduction
	for _, seq := range g.Sequences {
		edgeAbductions = append(edgeAbductions, seq.EdgeAbductions...)
	}

	// need to compute it here because as we align a single edge, it may end up aligning other edges
	// and it would affect the actual count on the fly
	hasTableColumns := false
	initialLength, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
	if err != nil {
		return false, err
	}
	nInitialAlignedTableColumns := 0
	for _, e := range g.Edges {
		if e.HasTableColumn() {
			hasTableColumns = true
			if e.IsAxisAligned() {
				nInitialAlignedTableColumns++
			}
		}
	}

	for _, e := range g.Edges {
		if _, is := isTreeEdge[e]; is {
			continue
		}
		if e.IsAxisAligned() {
			continue
		}
		if e.From.Hierarchy != nil || e.To.Hierarchy != nil {
			continue
		}
		txn.Clear()
		if err := txn.UpdateState(); err != nil {
			return false, err
		}

		xDiff, yDiff := alignmentDeltas(e, g)

		var dxBest, dyBest float64
		var bestNodes []*layoutgraph.Node
		bestEdgeLength, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			return false, err
		}
		containerAlignment, err := placementcost.ContainerAlignmentCost(ctx, g)
		if err != nil {
			return false, err
		}
		bestEdgeLength += containerAlignment
		// Try to move e.From
		var fromConnected, toConnected []*layoutgraph.Node
		{
			excluded[len(excluded)-1] = e.To
			fromConnected = e.From.ConnectedNodeSet(excluded, g)
			edgeLength, dx, dy, err := tryMove(ctx, txn, g, e, fromConnected, edgeAbductions, xDiff, yDiff)
			if err != nil {
				return false, err
			}
			if geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) < 0 {
				bestEdgeLength = edgeLength
				dxBest, dyBest = dx, dy
				bestNodes = fromConnected
			} else if e.HasTableColumn() && geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) == 0 {
				// aligning ports in tables might be a sort of micromovement that doesn't change that much and it results in
				// the new length being equal to the old one at our precision level, but still, the aligned ports look better
				bestEdgeLength = edgeLength
				dxBest, dyBest = dx, dy
				bestNodes = fromConnected
			}
		}

		// Try to move e.To
		{
			excluded[len(excluded)-1] = e.From
			toConnected = e.To.ConnectedNodeSet(excluded, g)
			edgeLength, dx, dy, err := tryMove(ctx, txn, g, e, toConnected, edgeAbductions, -xDiff, -yDiff)
			if err != nil {
				return false, err
			}
			if geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) < 0 {
				dxBest, dyBest = dx, dy
				bestNodes = toConnected
			} else if e.HasTableColumn() && geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) == 0 {
				dxBest, dyBest = dx, dy
				bestNodes = toConnected
			}
		}

		// When a cross-container facing edge overlaps by less than a straight
		// routing tunnel's minimum width (40px), placementcost treats it as
		// cardinal (zero turn cost) even though routing must bend it. If a
		// cycle pulled extra nodes into ConnectedNodeSet and prevented aligning
		// the containers, try shifting just the endpoint's enclosing sibling
		// unit and credit the unmodeled turn savings.
		if len(bestNodes) == 0 && !e.HasTableColumn() && e.From.Container != e.To.Container && hasUnroutableSliverOverlap(e) {
			fromAnc, toAnc := siblingAncestors(e.From, e.To)
			sliverCredit := 2 * g.TurnCost()
			for _, candidate := range []struct {
				root      *layoutgraph.Node
				connected []*layoutgraph.Node
				dx, dy    float64
			}{
				{fromAnc, fromConnected, xDiff, yDiff},
				{toAnc, toConnected, -xDiff, -yDiff},
			} {
				unit := alignableUnit(g, candidate.root)
				if len(unit) == 0 || len(unit) >= len(candidate.connected) {
					continue
				}
				edgeLength, dx, dy, err := tryMove(ctx, txn, g, e, unit, edgeAbductions, candidate.dx, candidate.dy)
				if err != nil {
					return false, err
				}
				if geo.PrecisionCompare(edgeLength, bestEdgeLength+sliverCredit, geo.PRECISION) < 0 {
					bestEdgeLength = edgeLength - sliverCredit
					dxBest, dyBest = dx, dy
					bestNodes = unit
				}
			}
		}

		if len(bestNodes) > 0 {
			txn.AddOp(func() error {
				changed = true
				for _, n := range bestNodes {
					n.Translate(dxBest, dyBest)
				}
				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				return false, err
			}
		}
	}

	if hasTableColumns && changed {
		// column alignment can cause small changes in edge length that that "stay the same"
		// at our precision comparison. To handle it properly, we also count the number of
		// aligned edges
		nAlignedTableColumns := 0
		for _, e := range g.Edges {
			if e.HasTableColumn() && e.IsAxisAligned() {
				nAlignedTableColumns++
			}
		}
		// Without more aligned columns, accept only a strict edge-length improvement.
		if nAlignedTableColumns <= nInitialAlignedTableColumns {
			edgeLength, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
			if err != nil {
				return false, err
			}
			containerAlignment, err := placementcost.ContainerAlignmentCost(ctx, g)
			if err != nil {
				return false, err
			}
			edgeLength += containerAlignment
			changed = geo.PrecisionCompare(edgeLength, initialLength, geo.PRECISION) == -1
		}
	}

	return changed, nil
}

// alignmentDeltas computes the X and Y deltas required to center-align the connected nodes.
// Exceptions:
// - for edges between table columns, return the delta to align the columns
// - for sequences, return the delta to align with the sequence step
func alignmentDeltas(e *layoutgraph.Edge, g *layoutgraph.Graph) (float64, float64) {
	if e.HasTableColumn() {
		fromPort, toPort, hasFromPort, hasToPort, _ := e.FacingTablePortValues(nil, nil)
		if hasFromPort && hasToPort {
			return 0, toPort.Y - fromPort.Y
		} else if hasFromPort {
			return 0, (e.To.TopLeft.Y + e.To.Height/2) - fromPort.Y
		} else if hasToPort {
			return 0, toPort.Y - (e.From.TopLeft.Y + e.From.Height/2)
		} else {
			// Align tables to the left to avoid issues like the one below
			// that can happen if we center align the tables
			//              ┌───────────────────────┐
			//              │                       │
			//              │                       ├─────┐
			//              └───────────────────────┘     │
			//                                  ┌─────────┘
			// ┌────────┐          ┌────────┐   │      ┌────────┐
			// │        ├──────────┤        ├───┘      │        │
			// │        │          │        ├──────────┤        │
			// └────────┘          └────────┘          └────────┘
			return e.To.TopLeft.X - e.From.TopLeft.X, 0
		}
	}
	from := e.From
	if seq, is := g.Sequences[from]; is {
		from = seq.AbductedNodeByEdge(e)
	}
	to := e.To
	if seq, is := g.Sequences[to]; is {
		to = seq.AbductedNodeByEdge(e)
	}

	yDiff := math.Round((to.TopLeft.Y + to.Height/2) - (from.TopLeft.Y + from.Height/2))
	xDiff := math.Round((to.TopLeft.X + to.Width/2) - (from.TopLeft.X + from.Width/2))

	if e.From.Orientation(e.To).IsHorizontal() {
		xDiff = 0
	} else if e.From.Orientation(e.To).IsVertical() {
		yDiff = 0
	} else {
		xDiff2, yDiff2 := e.From.OrthogonalDistanceTo(e.To)
		if fromAnc, toAnc := siblingAncestors(e.From, e.To); fromAnc != nil && toAnc != nil &&
			(fromAnc != e.From || toAnc != e.To) && fromAnc.TopLeft != nil && toAnc.TopLeft != nil {
			ax, ay := fromAnc.OrthogonalDistanceTo(toAnc)
			xDiff2 = math.Min(xDiff2, ax)
			yDiff2 = math.Min(yDiff2, ay)
		}
		if xDiff2 < layoutgraph.ConnectedNodeGap {
			yDiff = 0
		}
		if yDiff2 < layoutgraph.ConnectedNodeGap {
			xDiff = 0
		}
	}
	return xDiff, yDiff
}

// siblingAncestors returns the distinct direct children of the lowest common
// owning container enclosing a and b (or a, b themselves when they share one).
func siblingAncestors(a, b *layoutgraph.Node) (*layoutgraph.Node, *layoutgraph.Node) {
	if a == nil || b == nil || a == b {
		return nil, nil
	}
	if a.OwningContainer() == b.OwningContainer() {
		return a, b
	}
	lca := a.NearestSharedAncestor(b)
	curA := a
	for depth := 0; curA != nil && curA.OwningContainer() != lca && depth < layoutgraph.MaxTopologyDepth; depth++ {
		curA = curA.OwningContainer()
	}
	curB := b
	for depth := 0; curB != nil && curB.OwningContainer() != lca && depth < layoutgraph.MaxTopologyDepth; depth++ {
		curB = curB.OwningContainer()
	}
	if curA == nil || curB == nil || curA == curB || curA.OwningContainer() != lca || curB.OwningContainer() != lca {
		return nil, nil
	}
	return curA, curB
}

// straightTunnelMinOverlap matches routing's segmentSpacingBuffer (40px).
const straightTunnelMinOverlap = 2 * layoutgraph.MinArrowheadClearance

// hasUnroutableSliverOverlap reports whether e's endpoints face each other
// cardinally with non-negative shared span smaller than a straight routing
// tunnel (so placementcost charges zero turn cost while routing must bend e),
// even though both endpoints are wide/tall enough to host a straight tunnel
// once aligned.
func hasUnroutableSliverOverlap(e *layoutgraph.Edge) bool {
	if e == nil || e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil {
		return false
	}
	a, b := e.From, e.To
	if a.IsDescendantOf(b) || b.IsDescendantOf(a) {
		return false
	}
	// Vertically separated: check shared horizontal span.
	if a.TopLeft.Y+a.Height <= b.TopLeft.Y || b.TopLeft.Y+b.Height <= a.TopLeft.Y {
		if a.Width < straightTunnelMinOverlap || b.Width < straightTunnelMinOverlap {
			return false
		}
		overlap := math.Min(a.TopLeft.X+a.Width, b.TopLeft.X+b.Width) - math.Max(a.TopLeft.X, b.TopLeft.X)
		return overlap >= 0 && overlap < straightTunnelMinOverlap
	}
	// Horizontally separated: check shared vertical span.
	if a.TopLeft.X+a.Width <= b.TopLeft.X || b.TopLeft.X+b.Width <= a.TopLeft.X {
		if a.Height < straightTunnelMinOverlap || b.Height < straightTunnelMinOverlap {
			return false
		}
		overlap := math.Min(a.TopLeft.Y+a.Height, b.TopLeft.Y+b.Height) - math.Max(a.TopLeft.Y, b.TopLeft.Y)
		return overlap >= 0 && overlap < straightTunnelMinOverlap
	}
	return false
}

func alignableUnit(g *layoutgraph.Graph, root *layoutgraph.Node) []*layoutgraph.Node {
	if root == nil || root.FixedTopLeft != nil || root.Hierarchy != nil || root.Cluster != nil || root.Sequence != nil {
		return nil
	}
	if _, inTree := g.NodeToTree[root]; inTree {
		return nil
	}
	unit := []*layoutgraph.Node{root}
	if root.IsContainer() {
		for _, desc := range g.AllDescendantNodes(root, false) {
			if desc.FixedTopLeft != nil || desc.Hierarchy != nil || desc.Cluster != nil || desc.Sequence != nil {
				return nil
			}
			if _, inTree := g.NodeToTree[desc]; inTree {
				return nil
			}
			unit = append(unit, desc)
		}
	}
	return unit
}

func tryMove(ctx context.Context, txn *layoutgraph.Transaction, g *layoutgraph.Graph, e *layoutgraph.Edge, connectedNodes []*layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction, xDiff, yDiff float64) (bestLen, dx, dy float64, err error) {
	bestEdgeLength := math.Inf(1)
	var bestAttempt geo.Point
	attempts := make([]*geo.Point, 0, 2)

	if geo.PrecisionCompare(yDiff, 0.0, geo.PRECISION) != 0 {
		// e.From tries to slide up or down to e.To
		attempts = append(attempts, geo.NewPoint(0, yDiff))
	}

	if geo.PrecisionCompare(xDiff, 0.0, geo.PRECISION) != 0 {
		// e.From tries to slide left or right to e.To
		attempts = append(attempts, geo.NewPoint(xDiff, 0))
	}

	for _, attempt := range attempts {
		if e != nil && !e.HasTableColumn() && attemptBreaksFanSymmetry(g, e, attempt.X != 0) {
			continue
		}
		txn.AddOp(func() error {
			if !attemptShift(g, e, connectedNodes, attempt.X, attempt.Y) {
				return layoutgraph.ErrInvalidCandidate
			}
			return nil
		})

		if err := txn.Commit(ctx); err == nil {
			edgeLength, scoreErr := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
			if scoreErr != nil {
				txn.Rollback()
				txn.Clear()
				return 0, 0, 0, scoreErr
			}
			containerAlignment, scoreErr := placementcost.ContainerAlignmentCost(ctx, g)
			if scoreErr != nil {
				txn.Rollback()
				txn.Clear()
				return 0, 0, 0, scoreErr
			}
			edgeLength += containerAlignment
			if geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) < 1 {
				bestEdgeLength = edgeLength
				bestAttempt = *attempt
			}
		} else if !layoutgraph.IsCandidateRejection(err) {
			return 0, 0, 0, err
		}
		txn.Clear()
		txn.Rollback()
	}

	return bestEdgeLength, bestAttempt.X, bestAttempt.Y, nil
}

// Returns true if no obvious problems with the shift
func attemptShift(g *layoutgraph.Graph, aligningEdge *layoutgraph.Edge, nodes []*layoutgraph.Node, x, y float64) bool {
	for _, n := range nodes {
		n.Translate(x, y)
	}

	if !withinMaxSize(g) {
		return false
	}

	// Shifting is only good if it results in a direct line. It'd be undesirable if, after shifting, there are nodes in between obscuring the alignment
	// e.g. if there was a tiny box to the left of (b), moving (a) down would be not as good as moving (a) right, or (b) up
	// This includes any connected nodes
	// Note that this function already excludes ancestor containers by default
	if intersectsOtherNode(g, aligningEdge.From, aligningEdge.To) {
		return false
	}

	return true
}

// attemptBreaksFanSymmetry reports whether center-aligning e along the given
// shift axis would pull a single non-median spoke of a symmetric multi-neighbor
// fan onto its hub's centerline. It uses the same geometric fan criteria as
// BalanceSymmetry and alignClusterSides (no sideways neighbors, same container,
// aligned row/column, comparable neighbor areas) so AlignAxes only defers when
// the subsequent symmetry stages will actually center the fan.
func attemptBreaksFanSymmetry(g *layoutgraph.Graph, e *layoutgraph.Edge, shiftHorizontal bool) bool {
	return isNonMedianAlignedFanPeer(g, e.From, e.To, shiftHorizontal) ||
		isNonMedianAlignedFanPeer(g, e.To, e.From, shiftHorizontal)
}

func isNonMedianAlignedFanPeer(g *layoutgraph.Graph, hub, peer *layoutgraph.Node, shiftHorizontal bool) bool {
	if hub == nil || peer == nil || hub.TopLeft == nil || peer.TopLeft == nil {
		return false
	}
	if !(isSimple(g, hub) || hub.IsClusterVessel()) {
		return false
	}
	if hub.Container != peer.Container {
		return false
	}
	side := strictSideAlongFlow(hub, peer, shiftHorizontal)
	if side == 0 {
		return false
	}
	peers := []*layoutgraph.Node{peer}
	peerSet := map[*layoutgraph.Node]struct{}{peer: {}}
	for _, edge := range hub.Edges {
		if edge.HasTableColumn() {
			continue
		}
		other := hub.Adjacent(edge)
		if other == nil || other == hub || other.TopLeft == nil {
			continue
		}
		if hub.IsDescendantOf(other) || other.IsDescendantOf(hub) {
			continue
		}
		otherSide := strictSideAlongFlow(hub, other, shiftHorizontal)
		if otherSide == 0 {
			// Sideways neighbor along the shift axis: hub is not a pure single-axis fan.
			return false
		}
		if other == peer || otherSide != side {
			continue
		}
		if other.Container != peer.Container {
			return false
		}
		if _, exists := peerSet[other]; !exists {
			peerSet[other] = struct{}{}
			peers = append(peers, other)
		}
	}
	if len(peers) < 2 {
		return false
	}
	peerNodes := layoutgraph.Nodes(peers)
	if placementcost.AxisScore(peerNodes) != 1 && !shareCenterAxis(peerNodes) {
		return false
	}
	if hasUnevenAreas(peerNodes) {
		return false
	}
	// If peers are directly connected to one another (e.g. a K3 triangle
	// hub-p1-p2), axis-aligning one leg produces a clean right-angle triangle
	// with fewer bends rather than breaking a symmetric open fan.
	if anyPeersShareEdge(peers, peerSet) {
		return false
	}
	if len(peers)%2 == 0 {
		return true
	}
	xsort.Func(peers, func(a, b *layoutgraph.Node) int {
		var ca, cb float64
		if shiftHorizontal {
			ca, cb = a.Center().X, b.Center().X
		} else {
			ca, cb = a.Center().Y, b.Center().Y
		}
		if order := cmp.Compare(ca, cb); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return peer != peers[len(peers)/2]
}

// strictSideAlongFlow returns -1 if other is strictly on the negative flow side
// of hub (Top when shiftHorizontal, Left otherwise), +1 if strictly on the
// positive flow side (Bottom when shiftHorizontal, Right otherwise), and 0 if
// their projections overlap along the flow axis.
func strictSideAlongFlow(hub, other *layoutgraph.Node, shiftHorizontal bool) int {
	if shiftHorizontal {
		if other.TopLeft.Y+other.Height < hub.TopLeft.Y {
			return -1
		}
		if other.TopLeft.Y > hub.TopLeft.Y+hub.Height {
			return 1
		}
		return 0
	}
	if other.TopLeft.X+other.Width < hub.TopLeft.X {
		return -1
	}
	if other.TopLeft.X > hub.TopLeft.X+hub.Width {
		return 1
	}
	return 0
}

func withinAlignedRowBand(a, b *layoutgraph.Node, shiftHorizontal bool) bool {
	if shiftHorizontal {
		return math.Abs(a.Center().Y-b.Center().Y) <= 0.5*math.Min(a.Height, b.Height)
	}
	return math.Abs(a.Center().X-b.Center().X) <= 0.5*math.Min(a.Width, b.Width)
}

func anyPeersShareEdge(peers []*layoutgraph.Node, peerSet map[*layoutgraph.Node]struct{}) bool {
	for _, p := range peers {
		for _, edge := range p.Edges {
			other := p.Adjacent(edge)
			if other == nil || other == p {
				continue
			}
			if _, ok := peerSet[other]; ok {
				return true
			}
		}
	}
	return false
}
