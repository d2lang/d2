package placement

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/internal/xsort"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Alignment only moves boxes. Tree membership, fixed nodes and the
// endpoint excluded from each directed walk are the same on every pass.
// Keep both groups separately because the two walks can overlap.
type alignmentGroups [][2][]*layoutgraph.Node

func (groups *alignmentGroups) connected(g *layoutgraph.Graph, index, side int, start *layoutgraph.Node, excluded []*layoutgraph.Node) []*layoutgraph.Node {
	// Bound the retained groups on dense graphs.
	const maxEdges = 64
	if groups == nil || index >= maxEdges || len(g.Nodes) > 512 {
		return start.ConnectedNodeSet(excluded, g)
	}
	if *groups == nil {
		*groups = make(alignmentGroups, min(maxEdges, len(g.Edges)))
	}
	edge := &(*groups)[index]
	if edge[side] == nil {
		edge[side] = start.ConnectedNodeSet(excluded, g)
	}
	return edge[side]
}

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
func alignAxes(ctx context.Context, g *layoutgraph.Graph, txn *layoutgraph.Transaction, groups *alignmentGroups) (bool, error) {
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

	for i, e := range g.Edges {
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
		{
			excluded[len(excluded)-1] = e.To
			connectedNodes := groups.connected(g, i, 0, e.From, excluded)
			edgeLength, dx, dy, err := tryMove(ctx, txn, g, e, connectedNodes, edgeAbductions, xDiff, yDiff)
			if err != nil {
				return false, err
			}
			if geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) < 0 {
				bestEdgeLength = edgeLength
				dxBest, dyBest = dx, dy
				bestNodes = connectedNodes
			} else if e.HasTableColumn() && geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) == 0 {
				// aligning ports in tables might be a sort of micromovement that doesn't change that much and it results in
				// the new length being equal to the old one at our precision level, but still, the aligned ports look better
				bestEdgeLength = edgeLength
				dxBest, dyBest = dx, dy
				bestNodes = connectedNodes
			}
		}

		// Try to move e.To
		{
			excluded[len(excluded)-1] = e.From
			connectedNodes := groups.connected(g, i, 1, e.To, excluded)
			edgeLength, dx, dy, err := tryMove(ctx, txn, g, e, connectedNodes, edgeAbductions, -xDiff, -yDiff)
			if err != nil {
				return false, err
			}
			if geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) < 0 {
				dxBest, dyBest = dx, dy
				bestNodes = connectedNodes
			} else if e.HasTableColumn() && geo.PrecisionCompare(edgeLength, bestEdgeLength, geo.PRECISION) == 0 {
				dxBest, dyBest = dx, dy
				bestNodes = connectedNodes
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

// alignStackedPeerContainers center-aligns vertical columns of staggered,
// label-widened peer containers that share an owning scope with no side
// neighbors, preventing staircase drift when internal horizontal chains hand
// off across stacked wide containers.
func alignStackedPeerContainers(ctx context.Context, g *layoutgraph.Graph, txn *layoutgraph.Transaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if g == nil {
		return nil
	}

	ownerEligible := func(owner *layoutgraph.Node) bool {
		for anc, depth := owner, 0; anc != nil && depth < layoutgraph.MaxTopologyDepth; anc, depth = anc.OwningContainer(), depth+1 {
			if anc.Graph != g || anc.FixedTopLeft != nil || anc.Hierarchy != nil || anc.Cluster != nil ||
				anc.Sequence != nil || g.NodeToTree[anc] != nil || g.IsTreeSentinel(anc) || len(anc.Nears) > 0 {
				return false
			}
		}
		return true
	}

	containerEligible := func(c *layoutgraph.Node) bool {
		if c == nil || c.Graph != g || !c.IsContainer() || c.TopLeft == nil || c.IsInvisible {
			return false
		}
		if c.FixedTopLeft != nil || c.Hierarchy != nil || c.Cluster != nil || c.Sequence != nil ||
			g.NodeToTree[c] != nil || g.IsTreeSentinel(c) || len(c.Nears) > 0 {
			return false
		}
		// Safely walk descendants to ensure no nil/unpositioned nodes, fixed
		// anchors, tree/hierarchy/cluster/sequence hooks, or external nears.
		inSubtree := map[*layoutgraph.Node]struct{}{c: {}}
		queue := []*layoutgraph.Node{c}
		for i := 0; i < len(queue); i++ {
			cur := queue[i]
			for _, child := range g.Containers[cur] {
				if child == nil || child.Graph != g || child.TopLeft == nil {
					return false
				}
				if child.FixedTopLeft != nil || child.Hierarchy != nil || g.NodeToTree[child] != nil || g.IsTreeSentinel(child) {
					return false
				}
				if _, seen := inSubtree[child]; !seen {
					inSubtree[child] = struct{}{}
					queue = append(queue, child)
				}
			}
			if cl := g.Clusters[cur]; cl != nil {
				for _, m := range cl.Nodes {
					if m == nil || m.Graph != g || m.TopLeft == nil || m.FixedTopLeft != nil {
						return false
					}
					if _, seen := inSubtree[m]; !seen {
						inSubtree[m] = struct{}{}
						queue = append(queue, m)
					}
				}
			}
			if seq := g.Sequences[cur]; seq != nil {
				for _, m := range seq.Nodes {
					if m == nil || m.Graph != g || m.TopLeft == nil || m.FixedTopLeft != nil {
						return false
					}
					if _, seen := inSubtree[m]; !seen {
						inSubtree[m] = struct{}{}
						queue = append(queue, m)
					}
				}
			}
		}
		for _, member := range queue {
			for near := range member.Nears {
				if _, internal := inSubtree[near]; !internal {
					return false
				}
			}
		}
		return true
	}

	scopes := make(map[*layoutgraph.Node][]*layoutgraph.Node)
	var scopeOrder []*layoutgraph.Node
	for _, n := range g.Nodes {
		if !containerEligible(n) {
			continue
		}
		owner := n.OwningContainer()
		if !ownerEligible(owner) {
			continue
		}
		if _, seen := scopes[owner]; !seen {
			scopeOrder = append(scopeOrder, owner)
		}
		scopes[owner] = append(scopes[owner], n)
	}

	// Process nested scopes bottom-up so inner container refits settle before
	// aligning outer sibling stacks.
	scopeDepth := func(n *layoutgraph.Node) int {
		d := 0
		for cur := n; cur != nil && d < layoutgraph.MaxTopologyDepth; cur = cur.OwningContainer() {
			d++
		}
		return d
	}
	xsort.Func(scopeOrder, func(a, b *layoutgraph.Node) int {
		if c := cmp.Compare(scopeDepth(b), scopeDepth(a)); c != 0 {
			return c
		}
		switch {
		case a == b:
			return 0
		case a == nil:
			return 1
		case b == nil:
			return -1
		default:
			return cmp.Compare(a.ID, b.ID)
		}
	})

	isLabelWidened := func(c *layoutgraph.Node) bool {
		if c.Label == nil || c.Label.Position.IsOutside() || c.Label.Width <= 0 || c.Width <= 0 || c.Height <= 0 {
			return false
		}
		return c.Label.Width+label.PADDING*4 >= 0.75*c.Width && c.Width > 2*c.Height
	}

	for _, owner := range scopeOrder {
		if err := ctx.Err(); err != nil {
			return err
		}
		peers := scopes[owner]
		if len(peers) < 2 {
			continue
		}
		xsort.Func(peers, func(a, b *layoutgraph.Node) int {
			if c := cmp.Compare(a.TopLeft.Y, b.TopLeft.Y); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})

		siblings := g.Containers[owner]
		hasSideNeighbor := func(c *layoutgraph.Node) bool {
			cTop, cBot := c.TopLeft.Y, c.TopLeft.Y+c.Height
			for _, sib := range siblings {
				if sib == nil || sib == c || sib.TopLeft == nil || sib.IsInvisible {
					continue
				}
				if sib.TopLeft.Y < cBot && sib.TopLeft.Y+sib.Height > cTop {
					return true
				}
			}
			return false
		}

		// Partition into maximal single-column vertical stacks of comparable-width
		// label-widened containers with no side neighbors.
		for start := 0; start < len(peers); {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !isLabelWidened(peers[start]) || hasSideNeighbor(peers[start]) {
				start++
				continue
			}
			end := start + 1
			for end < len(peers) {
				prev := peers[end-1]
				cur := peers[end]
				if !isLabelWidened(cur) || hasSideNeighbor(cur) {
					break
				}
				if prev.TopLeft.Y+prev.Height >= cur.TopLeft.Y {
					break
				}
				minW := math.Min(prev.Width, cur.Width)
				maxW := math.Max(prev.Width, cur.Width)
				if minW < 0.75*maxW {
					break
				}
				overlapX := math.Min(prev.TopLeft.X+prev.Width, cur.TopLeft.X+cur.Width) - math.Max(prev.TopLeft.X, cur.TopLeft.X)
				if overlapX < 0.5*minW {
					break
				}
				end++
			}
			stack := peers[start:end]
			start = end
			if len(stack) < 2 {
				continue
			}

			// Skip stacks that are already consistently left-, right-, or center-aligned.
			// Centers within 1px are already optimal on an integer grid (e.g. mixed
			// even/odd widths), preventing half-pixel parity jitter across repeated passes.
			leftAligned, rightAligned := true, true
			refLeft := stack[0].TopLeft.X
			refRight := stack[0].TopLeft.X + stack[0].Width
			minCenter := stack[0].TopLeft.X + stack[0].Width/2
			maxCenter := minCenter
			for _, c := range stack[1:] {
				if geo.PrecisionCompare(c.TopLeft.X, refLeft, geo.PRECISION) != 0 {
					leftAligned = false
				}
				if geo.PrecisionCompare(c.TopLeft.X+c.Width, refRight, geo.PRECISION) != 0 {
					rightAligned = false
				}
				cx := c.TopLeft.X + c.Width/2
				minCenter = math.Min(minCenter, cx)
				maxCenter = math.Max(maxCenter, cx)
			}
			if leftAligned || rightAligned || maxCenter-minCenter < 1 {
				continue
			}

			centers := make([]float64, len(stack))
			for i, c := range stack {
				centers[i] = c.TopLeft.X + c.Width/2
			}
			xsort.Ordered(centers)
			targetCenter := centers[len(centers)/2]

			deltas := make([]float64, len(stack))
			anyMove := false
			for i, c := range stack {
				dx := math.Round(targetCenter - (c.TopLeft.X + c.Width/2))
				deltas[i] = dx
				if dx != 0 {
					anyMove = true
				}
			}
			if !anyMove {
				continue
			}

			beforeCrossings, err := placementcost.GraphEdgeCrossings(ctx, g)
			if err != nil {
				return err
			}
			txn.Clear()
			if err := txn.UpdateState(); err != nil {
				return err
			}
			txn.AddOp(func() error {
				for i, c := range stack {
					if deltas[i] != 0 {
						c.MoveWithChildren(deltas[i], 0)
					}
				}
				if !withinMaxSize(g) {
					return layoutgraph.ErrInvalidCandidate
				}
				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				txn.Clear()
				if !layoutgraph.IsCandidateRejection(err) {
					return err
				}
				continue
			}
			afterCrossings, err := placementcost.GraphEdgeCrossings(ctx, g)
			if err != nil {
				txn.Rollback()
				txn.Clear()
				return err
			}
			if afterCrossings > beforeCrossings {
				txn.Rollback()
				txn.Clear()
			}
		}
	}
	return nil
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

// unroutableSliverAxis reports whether e's endpoints face each other cardinally
// with a non-negative shared span smaller than a straight routing tunnel (40px),
// so placementcost charges zero turn cost while routing must bend e, even though
// both endpoints are large enough to host a straight tunnel once aligned.
// Returns (true, true) for a horizontal sliver (vertically separated endpoints
// needing an X shift) or (true, false) for a vertical sliver (horizontally
// separated endpoints needing a Y shift).
func unroutableSliverAxis(e *layoutgraph.Edge) (sliver bool, shiftX bool) {
	if e == nil || e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil {
		return false, false
	}
	a, b := e.From, e.To
	if a.IsDescendantOf(b) || b.IsDescendantOf(a) {
		return false, false
	}
	if a.TopLeft.Y+a.Height <= b.TopLeft.Y || b.TopLeft.Y+b.Height <= a.TopLeft.Y {
		if a.Width < straightTunnelMinOverlap || b.Width < straightTunnelMinOverlap {
			return false, false
		}
		overlap := math.Min(a.TopLeft.X+a.Width, b.TopLeft.X+b.Width) - math.Max(a.TopLeft.X, b.TopLeft.X)
		return overlap >= 0 && overlap < straightTunnelMinOverlap, true
	}
	if a.TopLeft.X+a.Width <= b.TopLeft.X || b.TopLeft.X+b.Width <= a.TopLeft.X {
		if a.Height < straightTunnelMinOverlap || b.Height < straightTunnelMinOverlap {
			return false, false
		}
		overlap := math.Min(a.TopLeft.Y+a.Height, b.TopLeft.Y+b.Height) - math.Max(a.TopLeft.Y, b.TopLeft.Y)
		return overlap >= 0 && overlap < straightTunnelMinOverlap, false
	}
	return false, false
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

// alignUnroutableSlivers runs a single bounded post-pass after alignAxes
// converges to fix cross-container facing edges stuck with a <40px sliver
// overlap because a cycle pulled too many nodes into ConnectedNodeSet.
func alignUnroutableSlivers(ctx context.Context, g *layoutgraph.Graph, txn *layoutgraph.Transaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fixedNodes := g.FixedNodes()
	isTreeEdge := g.TreeEdgeMap()
	g.AddIsolatedTreeEdges(isTreeEdge)
	excluded := make([]*layoutgraph.Node, 0, len(g.NodeToTree)+len(fixedNodes)+1)
	for _, n := range g.Nodes {
		if _, has := g.NodeToTree[n]; has {
			excluded = append(excluded, n)
		}
	}
	excluded = append(excluded, fixedNodes...)
	excluded = append(excluded, nil)

	var edgeAbductions []*layoutgraph.EdgeAbduction
	for _, seq := range g.Sequences {
		edgeAbductions = append(edgeAbductions, seq.EdgeAbductions...)
	}

	for _, e := range g.Edges {
		if _, is := isTreeEdge[e]; is || e.IsAxisAligned() || e.HasTableColumn() {
			continue
		}
		if e.From.Hierarchy != nil || e.To.Hierarchy != nil || e.From.Container == e.To.Container || e.From.IsContainer() || e.To.IsContainer() {
			continue
		}
		sliver, shiftX := unroutableSliverAxis(e)
		if !sliver {
			continue
		}
		txn.Clear()
		if err := txn.UpdateState(); err != nil {
			return err
		}
		xDiff, yDiff := alignmentDeltas(e, g)
		if shiftX {
			yDiff = 0
		} else {
			xDiff = 0
		}
		if geo.PrecisionCompare(xDiff, 0.0, geo.PRECISION) == 0 && geo.PrecisionCompare(yDiff, 0.0, geo.PRECISION) == 0 {
			continue
		}
		// Keep sliver nudges strictly local so large nested layouts never drift.
		if math.Abs(xDiff)+math.Abs(yDiff) > 2*straightTunnelMinOverlap {
			continue
		}

		bestEdgeLength, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			return err
		}
		containerAlignment, err := placementcost.ContainerAlignmentCost(ctx, g)
		if err != nil {
			return err
		}
		bestEdgeLength += containerAlignment

		excluded[len(excluded)-1] = e.To
		fromConnected := e.From.ConnectedNodeSet(excluded, g)
		excluded[len(excluded)-1] = e.From
		toConnected := e.To.ConnectedNodeSet(excluded, g)

		fromAnc, toAnc := siblingAncestors(e.From, e.To)
		sliverCredit := 2 * g.TurnCost()
		var bestNodes []*layoutgraph.Node
		var dxBest, dyBest float64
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
				return err
			}
			if geo.PrecisionCompare(edgeLength, bestEdgeLength+sliverCredit, geo.PRECISION) < 0 {
				bestEdgeLength = edgeLength - sliverCredit
				dxBest, dyBest = dx, dy
				bestNodes = unit
			}
		}
		if len(bestNodes) > 0 {
			txn.AddOp(func() error {
				for _, n := range bestNodes {
					n.Translate(dxBest, dyBest)
				}
				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				return err
			}
		}
	}
	return nil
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
			// Commit rolls back its own rejected candidates.
			txn.Rollback()
		} else if !layoutgraph.IsCandidateRejection(err) {
			return 0, 0, 0, err
		}
		txn.Clear()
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
