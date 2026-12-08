package placement

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

const (
	minCylinderTableStarNodes = 3
	maxCylinderTableStarNodes = 8
	maxOrientInteriorNodes    = 64
)

// compactCylinderTableStar lays out an acyclic SQL-table star inside an
// unconstrained cylinder container as a compact, column-monotonic two-column
// composition (hub in one column, leaves stacked vertically in ascending hub
// column order in the adjacent column).
//
// Because SQL table columns only attach on left and right faces, three-column
// or T-shaped star placements stretch database cylinders into wide, flattened
// silhouettes and trap leaves above or below the hub into U-turns. Stacking
// leaves in monotonic hub-column order eliminates both internal crossings and
// U-turns while keeping the cylinder's aspect ratio balanced.
func compactCylinderTableStar(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, obstacles []geo.Box) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if root == nil || root.Graph == nil || root.ShapeType() != shape.CYLINDER_TYPE || len(obstacles) != 0 ||
		root.FixedTopLeft != nil || root.Cluster != nil || root.Sequence != nil || root.ForceHierarchy ||
		root.Graph.Direction(root) != geo.NONE {
		return nil
	}
	if len(g.Nodes) < minCylinderTableStarNodes || len(g.Nodes) > maxCylinderTableStarNodes {
		return nil
	}

	guard, err := limits.NewWorkGuard(ctx, "CompactCylinderTableStar", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}

	local := make(map[*layoutgraph.Node]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if n == nil || n.TopLeft == nil || !n.IsTable() || n.IsContainer() ||
			n.FixedTopLeft != nil || n.Hierarchy != nil || n.Cluster != nil || n.Sequence != nil ||
			g.IsTreeSentinel(n) || g.IsSequenceVessel(n) || g.NodeToTree[n] != nil || len(g.Trees[n]) > 0 ||
			n.HerdAssignment != nil || len(n.Nears) > 0 {
			return nil
		}
		for _, offset := range n.LoopOffsets {
			if offset > 0 {
				return nil
			}
		}
		local[n] = true
	}

	neighbors := make(map[*layoutgraph.Node]map[*layoutgraph.Node]struct{}, len(g.Nodes))
	for _, n := range g.Nodes {
		neighbors[n] = make(map[*layoutgraph.Node]struct{})
	}
	internalEdges := make([]*layoutgraph.Edge, 0, len(g.Edges))
	seenEdges := make(map[*layoutgraph.Edge]struct{}, len(g.Edges))
	for _, n := range g.Nodes {
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return err
			}
			if e == nil || e.From == nil || e.To == nil {
				continue
			}
			if !local[e.From] || !local[e.To] {
				continue
			}
			if e.From == e.To {
				return nil
			}
			if _, seen := seenEdges[e]; seen {
				continue
			}
			seenEdges[e] = struct{}{}
			internalEdges = append(internalEdges, e)
			neighbors[e.From][e.To] = struct{}{}
			neighbors[e.To][e.From] = struct{}{}
		}
	}

	var hub *layoutgraph.Node
	for _, n := range g.Nodes {
		deg := len(neighbors[n])
		if deg == len(g.Nodes)-1 {
			if hub != nil {
				return nil
			}
			hub = n
		} else if deg != 1 {
			return nil
		}
	}
	if hub == nil {
		return nil
	}

	minHubCol := make(map[*layoutgraph.Node]int, len(g.Nodes)-1)
	hubOut, hubIn := 0, 0
	for _, e := range internalEdges {
		if err := guard.Step(); err != nil {
			return err
		}
		var leaf *layoutgraph.Node
		var hubCol *int
		switch {
		case e.From == hub && e.To != hub:
			leaf = e.To
			hubCol = e.FromTableColumnIndex
		case e.To == hub && e.From != hub:
			leaf = e.From
			hubCol = e.ToTableColumnIndex
		default:
			return nil
		}
		if hubCol == nil {
			return nil
		}
		if prev, exists := minHubCol[leaf]; !exists || *hubCol < prev {
			minHubCol[leaf] = *hubCol
		}
		if from, to, directed := e.DirectedEndpoints(); directed {
			if from == hub && to == leaf {
				hubOut++
			} else if from == leaf && to == hub {
				hubIn++
			}
		}
	}
	if len(minHubCol) != len(g.Nodes)-1 {
		return nil
	}

	leaves := make([]*layoutgraph.Node, 0, len(g.Nodes)-1)
	for _, n := range g.Nodes {
		if n != hub {
			leaves = append(leaves, n)
		}
	}
	xsort.Func(leaves, func(a, b *layoutgraph.Node) int {
		if order := cmp.Compare(minHubCol[a], minHubCol[b]); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})

	hubOnLeft := hubIn <= hubOut

	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{IgnoreContainerEscape: true})
	if err != nil {
		return err
	}
	txn.AddOp(func() error {
		maxLeafW := 0.0
		for _, leaf := range leaves {
			if leaf.Width > maxLeafW {
				maxLeafW = leaf.Width
			}
		}

		// First place the leaf stack vertically at provisional X = 0 to compute
		// exact pairwise vertical clearances including margins and edge labels.
		baseVGap := float64(layoutgraph.ConnectedNodeGap)
		y := 0.0
		for i, leaf := range leaves {
			if err := guard.Step(); err != nil {
				return err
			}
			if i > 0 {
				prev := leaves[i-1]
				candY := math.Ceil(y)
				d1, u1, err := leaf.DeltaToCounted(prev, geo.NewPoint(0, candY))
				if err != nil {
					return err
				}
				if err := guard.Add(u1 + 1); err != nil {
					return err
				}
				if float64(d1) > baseVGap {
					candY = math.Ceil(prev.TopLeft.Y + prev.Height + float64(d1))
				}
				y = candY
			}
			leaf.TopLeft = geo.NewPoint(0, math.Ceil(y))
			y = leaf.TopLeft.Y + leaf.Height + baseVGap
		}
		lastLeaf := leaves[len(leaves)-1]
		totalLeafH := lastLeaf.TopLeft.Y + lastLeaf.Height
		hubY := math.Round((totalLeafH - hub.Height) / 2)

		// Place hub and leaves at initial TableNodeGap, then expand the horizontal
		// channel if any leaf-hub pair requires more room (e.g. edge labels).
		hGap := float64(layoutgraph.TableNodeGap)
		positionColumns := func(gap float64) {
			if hubOnLeft {
				hub.TopLeft = geo.NewPoint(0, hubY)
				leafColX := math.Ceil(hub.Width + gap)
				for _, leaf := range leaves {
					leaf.TopLeft.X = leafColX
				}
			} else {
				for _, leaf := range leaves {
					leaf.TopLeft.X = math.Floor(maxLeafW - leaf.Width)
				}
				hub.TopLeft = geo.NewPoint(math.Ceil(maxLeafW+gap), hubY)
			}
		}
		positionColumns(hGap)

		requiredGap := hGap
		for _, leaf := range leaves {
			d1, u1, err := leaf.DeltaToCounted(hub, leaf.TopLeft)
			if err != nil {
				return err
			}
			if err := guard.Add(u1 + 1); err != nil {
				return err
			}
			d2, u2, err := hub.DeltaToCounted(leaf, hub.TopLeft)
			if err != nil {
				return err
			}
			if err := guard.Add(u2 + 1); err != nil {
				return err
			}
			requiredGap = max(requiredGap, float64(d1), float64(d2))
		}
		if requiredGap > hGap {
			positionColumns(requiredGap)
		}

		if hubY < 0 {
			shiftY := -hubY
			for _, n := range g.Nodes {
				n.TopLeft.Y += shiftY
			}
		}

		g.SyncNestedGeometry()
		tl, br := g.BoundingBox()
		if tl == nil || br == nil || br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize {
			return layoutgraph.ErrInvalidCandidate
		}
		if !orientationFitsContainer(g, root) {
			return layoutgraph.ErrInvalidCandidate
		}
		return guard.Finish()
	})
	if err := txn.Commit(ctx); err != nil {
		if layoutgraph.IsCandidateRejection(err) {
			return nil
		}
		return err
	}
	return nil
}

// orientContainerInteriorsHorizontally mirrors the interior of unconstrained
// containers that have zero net directed horizontal internal flow when doing so
// strictly shortens horizontal distance on cross-container edges to already
// placed siblings (for example, facing externally-linked SQL tables across two
// database cylinders).
func orientContainerInteriorsHorizontally(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	children := g.Containers[root]
	if len(children) < 2 {
		return nil
	}
	guard, err := limits.NewWorkGuard(ctx, "OrientContainerInteriorsHorizontally", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}

	type containerRollback struct {
		desc  []*layoutgraph.Node
		saved []geo.Point
	}
	var rollbacks []containerRollback
	complete := false
	defer func() {
		if complete {
			return
		}
		for i := len(rollbacks) - 1; i >= 0; i-- {
			rb := rollbacks[i]
			for j, d := range rb.desc {
				*d.TopLeft = rb.saved[j]
			}
		}
	}()

	for _, c := range children {
		if err := guard.Step(); err != nil {
			return err
		}
		desc, saved, mirrored, err := tryMirrorContainerInteriorX(g, root, c, guard)
		if err != nil {
			return err
		}
		if mirrored {
			rollbacks = append(rollbacks, containerRollback{desc: desc, saved: saved})
		}
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

func tryMirrorContainerInteriorX(g *layoutgraph.Graph, root, c *layoutgraph.Node, guard *limits.WorkGuard) ([]*layoutgraph.Node, []geo.Point, bool, error) {
	if c == nil || !c.IsContainer() || c.TopLeft == nil ||
		c.Sequence != nil || c.Cluster != nil || c.ForceHierarchy ||
		c.IsClusterVessel() || g.IsSequenceVessel(c) || hasFixedDescendant(c) {
		return nil, nil, false, nil
	}
	if ownDir, ok := g.Directions[c]; ok && ownDir.IsHorizontal() {
		return nil, nil, false, nil
	}

	desc := g.AllDescendantNodes(c, true)
	if len(desc) < 2 || len(desc) > maxOrientInteriorNodes {
		return nil, nil, false, nil
	}

	inSet := make(map[*layoutgraph.Node]bool, len(desc)+1)
	inSet[c] = true
	var descContainers []*layoutgraph.Node
	for _, d := range desc {
		if err := guard.Step(); err != nil {
			return nil, nil, false, err
		}
		if d == nil || d.TopLeft == nil || d.FixedTopLeft != nil ||
			d.Hierarchy != nil || d.Cluster != nil || d.Sequence != nil ||
			d.IsClusterVessel() || g.IsSequenceVessel(d) || g.IsTreeSentinel(d) ||
			g.NodeToTree[d] != nil || len(g.Trees[d]) > 0 || d.HerdAssignment != nil {
			return nil, nil, false, nil
		}
		if (d.Label != nil && (d.Label.Position.IsOutside() || d.Label.Position.IsBorder())) ||
			(d.Icon != nil && !d.IsImage() && d.Icon.Position.IsOutside()) {
			return nil, nil, false, nil
		}
		for _, offset := range d.LoopOffsets {
			if offset > 0 {
				return nil, nil, false, nil
			}
		}
		if d.IsContainer() {
			if ownDir, ok := g.Directions[d]; ok && ownDir.IsHorizontal() {
				return nil, nil, false, nil
			}
			descContainers = append(descContainers, d)
		}
		inSet[d] = true
	}

	inSameScope := func(out *layoutgraph.Node) bool {
		if out == nil || out.TopLeft == nil {
			return false
		}
		if root == nil {
			return true
		}
		return out != root && out.IsDescendantOf(root)
	}

	type extPair struct {
		inNode  *layoutgraph.Node
		outNode *layoutgraph.Node
	}
	seenEdges := make(map[*layoutgraph.Edge]struct{})
	var extPairs []extPair
	hasTableExt := false
	dirLeft, dirRight := 0, 0
	for _, d := range desc {
		for near := range d.Nears {
			if !inSet[near] {
				return nil, nil, false, nil
			}
		}
		for _, e := range d.Edges {
			if err := guard.Step(); err != nil {
				return nil, nil, false, err
			}
			if e == nil || e.From == nil || e.To == nil || e.From == e.To {
				continue
			}
			if _, seen := seenEdges[e]; seen {
				continue
			}
			seenEdges[e] = struct{}{}
			fromIn := inSet[e.From]
			toIn := inSet[e.To]
			if fromIn && toIn {
				dc := edgeDirectionCounts(e)
				dirLeft += dc.left
				dirRight += dc.right
				continue
			}
			if fromIn && e.From != c && inSameScope(e.To) {
				extPairs = append(extPairs, extPair{inNode: e.From, outNode: e.To})
				if e.From.IsTable() {
					hasTableExt = true
				}
			} else if toIn && e.To != c && inSameScope(e.From) {
				extPairs = append(extPairs, extPair{inNode: e.To, outNode: e.From})
				if e.To.IsTable() {
					hasTableExt = true
				}
			}
		}
	}
	// Restrict horizontal interior mirroring to containers with externally-linked
	// SQL tables (whose column ports only attach on left/right faces) and zero
	// net directed internal horizontal flow.
	if len(extPairs) == 0 || !hasTableExt || dirLeft != dirRight {
		return nil, nil, false, nil
	}

	cMidX := c.TopLeft.X + c.Width/2
	beforeEst, afterEst := 0.0, 0.0
	for _, p := range extPairs {
		inX := p.inNode.TopLeft.X + p.inNode.Width/2
		outX := p.outNode.TopLeft.X + p.outNode.Width/2
		beforeEst += math.Abs(inX - outX)
		afterEst += math.Abs((2*cMidX - inX) - outX)
	}
	if afterEst+1.0 >= beforeEst {
		return nil, nil, false, nil
	}

	saved := make([]geo.Point, len(desc))
	for i, d := range desc {
		saved[i] = *d.TopLeft
	}
	complete := false
	defer func() {
		if !complete {
			for i, d := range desc {
				*d.TopLeft = saved[i]
			}
		}
	}()

	// Re-anchor descendant containers bottom-up (deepest first), then c itself,
	// so c's outer bounding box stays invariant while internal padding is exact.
	depths := make(map[*layoutgraph.Node]int, len(descContainers))
	for _, dc := range descContainers {
		depth := 0
		for cur := dc; cur != nil && cur != c && depth < layoutgraph.MaxTopologyDepth; cur = cur.EffectiveContainer() {
			depth++
		}
		depths[dc] = depth
	}
	xsort.Func(descContainers, func(a, b *layoutgraph.Node) int {
		if order := cmp.Compare(depths[b], depths[a]); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})

	for _, d := range desc {
		if err := guard.Step(); err != nil {
			return nil, nil, false, err
		}
		d.Mirror(true, false)
	}
	for _, dc := range descContainers {
		if err := guard.Step(); err != nil {
			return nil, nil, false, err
		}
		dc.PositionContainerChildren(true)
	}
	c.PositionContainerChildren(true)

	// Verify exact post-mirror horizontal distance improvement and sibling spacing
	// + padded container containment.
	afterActual := 0.0
	for _, p := range extPairs {
		inX := p.inNode.TopLeft.X + p.inNode.Width/2
		outX := p.outNode.TopLeft.X + p.outNode.Width/2
		afterActual += math.Abs(inX - outX)
	}
	if afterActual+1.0 >= beforeEst {
		return nil, nil, false, nil
	}

	containersToCheck := append(descContainers, c)
	const eps = 1e-6
	for _, cont := range containersToCheck {
		sibs := g.Containers[cont]
		pad := g.ContainerPadding(cont, false)
		for i, a := range sibs {
			if err := guard.Step(); err != nil {
				return nil, nil, false, err
			}
			if a.TopLeft.X < cont.TopLeft.X+pad.Left()-eps ||
				a.TopLeft.X+a.Width > cont.TopLeft.X+cont.Width-pad.Right()+eps ||
				a.TopLeft.Y < cont.TopLeft.Y+pad.Top()-eps ||
				a.TopLeft.Y+a.Height > cont.TopLeft.Y+cont.Height-pad.Bottom()+eps {
				return nil, nil, false, nil
			}
			for j := i + 1; j < len(sibs); j++ {
				if err := guard.Step(); err != nil {
					return nil, nil, false, err
				}
				if a.DoesOverlap(sibs[j]) || sibs[j].DoesOverlap(a) {
					return nil, nil, false, nil
				}
			}
		}
	}

	complete = true
	return desc, saved, true, nil
}

// isCompactCylinderTableStarNode reports whether node is a SQL table (hub or
// leaf) inside an unconstrained cylinder container that is already arranged as
// a compact two-column SQL-table star (hub in one column, all leaves in the
// opposite column). Transpose skips such nodes so it does not rotate a leaf
// across the hub and flatten the cylinder back into a three-column strip.
func isCompactCylinderTableStarNode(g *layoutgraph.Graph, node *layoutgraph.Node) bool {
	if g == nil || node == nil || !node.IsTable() || node.IsContainer() {
		return false
	}
	root := node.Container
	if root == nil || root.ShapeType() != shape.CYLINDER_TYPE ||
		root.FixedTopLeft != nil || root.Cluster != nil || root.Sequence != nil || root.ForceHierarchy ||
		g.Direction(root) != geo.NONE {
		return false
	}
	sibs := g.Containers[root]
	if len(sibs) < minCylinderTableStarNodes || len(sibs) > maxCylinderTableStarNodes {
		return false
	}
	local := make(map[*layoutgraph.Node]bool, len(sibs))
	neighbors := make(map[*layoutgraph.Node]map[*layoutgraph.Node]struct{}, len(sibs))
	for _, n := range sibs {
		if n == nil || n.TopLeft == nil || !n.IsTable() || n.IsContainer() {
			return false
		}
		local[n] = true
		neighbors[n] = make(map[*layoutgraph.Node]struct{})
	}
	for _, n := range sibs {
		for _, e := range n.Edges {
			if e == nil || e.From == nil || e.To == nil || !local[e.From] || !local[e.To] {
				continue
			}
			if e.From == e.To {
				return false
			}
			neighbors[e.From][e.To] = struct{}{}
			neighbors[e.To][e.From] = struct{}{}
		}
	}
	var hub *layoutgraph.Node
	for _, n := range sibs {
		deg := len(neighbors[n])
		if deg == len(sibs)-1 {
			if hub != nil {
				return false
			}
			hub = n
		} else if deg != 1 {
			return false
		}
	}
	if hub == nil {
		return false
	}
	// Confirm every leaf currently sits strictly on the same horizontal side of hub.
	side := geo.NONE
	for _, n := range sibs {
		if n == hub {
			continue
		}
		cur := geo.NONE
		switch {
		case n.TopLeft.X+n.Width <= hub.TopLeft.X:
			cur = geo.Left
		case n.TopLeft.X >= hub.TopLeft.X+hub.Width:
			cur = geo.Right
		default:
			return false
		}
		if side == geo.NONE {
			side = cur
		} else if side != cur {
			return false
		}
	}
	return side != geo.NONE
}
