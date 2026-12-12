package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

const maxHarmonizedSubgraphs = 256

// harmonizePeerSubgraphs aligns the flow axis of disconnected peer components
// at the same container level when independent annealing left them with
// contradictory horizontal and vertical orientations (or horizontal chains with
// multiple/3D borders that horizontal arrows cross).
func harmonizePeerSubgraphs(
	ctx context.Context,
	g *layoutgraph.Graph,
	root *layoutgraph.Node,
	subgraphs []*layoutgraph.Graph,
	ancestorObstacles []geo.Box,
) error {
	if len(subgraphs) < 2 || len(subgraphs) > maxHarmonizedSubgraphs || g.Direction(root) != geo.NONE || len(ancestorObstacles) > 0 {
		return ctx.Err()
	}
	guard, err := limits.NewWorkGuard(ctx, "HarmonizePeerSubgraphs", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}

	var horizIndices []int
	var vertIndices []int
	var bentChainIndices []int
	horizHasMultipleOr3D := false

	for i, sg := range subgraphs {
		if err := guard.Step(); err != nil {
			return err
		}
		if !isRotatablePeerFlow(g, sg) {
			continue
		}
		horiz, vert := subgraphFlowAxisCounts(sg)
		if horiz > 0 && vert > 0 {
			if isSmallDirectedChain(sg) {
				bentChainIndices = append(bentChainIndices, i)
			}
			continue
		}
		if horiz == vert {
			continue
		}
		if horiz > vert {
			horizIndices = append(horizIndices, i)
			if !horizHasMultipleOr3D {
				for _, n := range sg.Nodes {
					if n.IsMultiple || n.Is3D {
						horizHasMultipleOr3D = true
						break
					}
				}
			}
		} else {
			vertIndices = append(vertIndices, i)
		}
	}

	// Harmonize when disconnected peer flows disagree on axis, when bent small
	// peer chains sit beside straight vertical peer flows, or when multiple
	// peer flows with 3D/multiple borders ended up horizontal.
	shouldHarmonizeToVertical := (len(horizIndices) > 0 && len(vertIndices) > 0) ||
		(len(bentChainIndices) > 0 && len(vertIndices) >= 2) ||
		(len(horizIndices) >= 2 && horizHasMultipleOr3D)
	if !shouldHarmonizeToVertical {
		return guard.Finish()
	}

	// Snapshot all target subgraphs so any mid-loop cancellation restores
	// every subgraph atomically.
	type savedSubgraph struct {
		nodes []*layoutgraph.Node
		pos   []geo.Point
	}
	targets := make([]int, 0, len(horizIndices)+len(bentChainIndices))
	targets = append(targets, horizIndices...)
	targets = append(targets, bentChainIndices...)
	savedAll := make([]savedSubgraph, len(targets))
	for i, idx := range targets {
		nodes := subgraphs[idx].Nodes
		pos := make([]geo.Point, len(nodes))
		for j, n := range nodes {
			pos[j] = *n.TopLeft
		}
		savedAll[i] = savedSubgraph{nodes: nodes, pos: pos}
	}
	complete := false
	defer func() {
		if !complete {
			for _, s := range savedAll {
				for j, n := range s.nodes {
					*n.TopLeft = s.pos[j]
				}
			}
		}
	}()

	for _, idx := range horizIndices {
		if err := guard.Step(); err != nil {
			return err
		}
		if err := transposeSubgraphToVertical(ctx, subgraphs[idx], root, guard); err != nil {
			return err
		}
	}
	for _, idx := range bentChainIndices {
		if err := guard.Step(); err != nil {
			return err
		}
		if err := straightenChainVertically(subgraphs[idx], guard); err != nil {
			return err
		}
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

// isSmallDirectedChain reports whether sg is a simple directed path
// n0 -> n1 -> ... -> nk (3..6 nodes, no branches or cycles).
func isSmallDirectedChain(sg *layoutgraph.Graph) bool {
	if len(sg.Nodes) < 3 || len(sg.Nodes) > 6 || len(sg.Edges) != len(sg.Nodes)-1 {
		return false
	}
	member := make(map[*layoutgraph.Node]struct{}, len(sg.Nodes))
	for _, n := range sg.Nodes {
		member[n] = struct{}{}
	}
	inDeg := make(map[*layoutgraph.Node]int, len(sg.Nodes))
	outDeg := make(map[*layoutgraph.Node]int, len(sg.Nodes))
	next := make(map[*layoutgraph.Node]*layoutgraph.Node, len(sg.Nodes))
	for _, e := range sg.Edges {
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to {
			return false
		}
		if _, ok := member[from]; !ok {
			return false
		}
		if _, ok := member[to]; !ok {
			return false
		}
		outDeg[from]++
		inDeg[to]++
		if outDeg[from] > 1 || inDeg[to] > 1 {
			return false
		}
		next[from] = to
	}
	var head *layoutgraph.Node
	for _, n := range sg.Nodes {
		if inDeg[n] == 0 {
			if head != nil {
				return false
			}
			head = n
		}
	}
	if head == nil {
		return false
	}
	count := 0
	for cur := head; cur != nil; cur = next[cur] {
		count++
		if count > len(sg.Nodes) {
			return false
		}
	}
	return count == len(sg.Nodes)
}

func straightenChainVertically(sg *layoutgraph.Graph, guard *limits.WorkGuard) error {
	member := make(map[*layoutgraph.Node]struct{}, len(sg.Nodes))
	for _, n := range sg.Nodes {
		member[n] = struct{}{}
	}
	inDeg := make(map[*layoutgraph.Node]int, len(sg.Nodes))
	next := make(map[*layoutgraph.Node]*layoutgraph.Node, len(sg.Nodes))
	for _, e := range sg.Edges {
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to {
			return nil
		}
		if _, ok := member[from]; !ok {
			return nil
		}
		if _, ok := member[to]; !ok {
			return nil
		}
		inDeg[to]++
		next[from] = to
	}
	var head *layoutgraph.Node
	for _, n := range sg.Nodes {
		if inDeg[n] == 0 {
			head = n
			break
		}
	}
	if head == nil {
		return nil
	}
	ordered := make([]*layoutgraph.Node, 0, len(sg.Nodes))
	for cur := head; cur != nil; cur = next[cur] {
		ordered = append(ordered, cur)
		if len(ordered) > len(sg.Nodes) {
			return nil
		}
	}
	if len(ordered) != len(sg.Nodes) {
		return nil
	}

	saved := make([]geo.Point, len(ordered))
	maxW := 0.0
	for i, n := range ordered {
		saved[i] = *n.TopLeft
		if n.Width > maxW {
			maxW = n.Width
		}
	}
	restore := func() {
		for i, n := range ordered {
			*n.TopLeft = saved[i]
		}
	}

	baseGap := float64(layoutgraph.NodeGap)
	y := 0.0
	for i, n := range ordered {
		if err := guard.Step(); err != nil {
			restore()
			return err
		}
		x := math.Round((maxW - n.Width) / 2)
		if i > 0 {
			prev := ordered[i-1]
			// DeltaTo evaluates the receiver (n) placed at the candidate point
			// relative to the already-placed prev node.
			d, units, err := n.DeltaToCounted(prev, geo.NewPoint(x, math.Ceil(y)))
			if err != nil {
				restore()
				return err
			}
			if err := guard.Add(units + 1); err != nil {
				restore()
				return err
			}
			if float64(d) > baseGap {
				y = prev.TopLeft.Y + prev.Height + float64(d)
			}
		}
		placedY := math.Ceil(y)
		*n.TopLeft = geo.Point{X: x, Y: placedY}
		y = placedY + n.Height + baseGap
	}

	tl, br := sg.BoundingBox()
	if tl == nil || br == nil || br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize {
		restore()
		return nil
	}
	for i := 0; i < len(ordered); i++ {
		for j := i + 1; j < len(ordered); j++ {
			if ordered[i].DoesOverlap(ordered[j]) {
				restore()
				return nil
			}
		}
	}
	return nil
}

func isRotatablePeerFlow(master, sg *layoutgraph.Graph) bool {
	if sg == nil || len(sg.Nodes) < 2 || len(sg.Nodes) > 12 || len(sg.Edges) == 0 || sg.HasFixedNode() {
		return false
	}
	for _, n := range sg.Nodes {
		if n == nil || n.TopLeft == nil ||
			n.IsContainer() || n.IsTable() || n.IsClass() ||
			n.Hierarchy != nil || n.Cluster != nil || n.Sequence != nil ||
			n.IsInvisible || n.FixedTopLeft != nil || len(n.Nears) > 0 ||
			len(master.Trees[n]) > 0 || master.IsTreeSentinel(n) ||
			n.IsClusterVessel() || master.Clusters[n] != nil ||
			master.IsSequenceVessel(n) || n.HerdAssignment != nil {
			return false
		}
		for _, offset := range n.LoopOffsets {
			if offset > 0 {
				return false
			}
		}
	}
	return true
}

func subgraphFlowAxisCounts(sg *layoutgraph.Graph) (horiz, vert int) {
	var directedCounts directionCounts
	var undirectedCounts directionCounts
	for _, e := range sg.Edges {
		dc := edgeDirectionCounts(e)
		directedCounts.add(dc)
		if dc == (directionCounts{}) {
			undirectedCounts.add(authoredEdgeDirectionCounts(e))
		}
	}
	counts := directedCounts
	if counts == (directionCounts{}) {
		counts = undirectedCounts
	}
	return counts.left + counts.right, counts.top + counts.bottom
}

func transposeSubgraphToVertical(ctx context.Context, sg *layoutgraph.Graph, root *layoutgraph.Node, guard *limits.WorkGuard) error {
	ok, err := transposeSubgraph(ctx, sg, root, guard, func() bool {
		horiz, vert := subgraphFlowAxisCounts(sg)
		return vert > horiz
	})
	if err != nil {
		return err
	}
	_ = ok
	return nil
}

// orientSubgraphsAroundObstacles checks whether any unpinned rotatable subgraph
// inside a fixed container overlaps projected ancestor/sibling obstacles in its
// normalized (0,0) frame, and transposes it 90 degrees when doing so strictly
// reduces obstacle overlaps.
func orientSubgraphsAroundObstacles(
	ctx context.Context,
	g *layoutgraph.Graph,
	root *layoutgraph.Node,
	subgraphs []*layoutgraph.Graph,
	localObstacles []geo.Box,
) error {
	if root == nil || root.FixedTopLeft == nil || root.DesiredWidth != nil || root.DesiredHeight != nil || len(localObstacles) == 0 || g.Direction(root) != geo.NONE {
		return ctx.Err()
	}
	guard, err := limits.NewWorkGuard(ctx, "OrientSubgraphsAroundObstacles", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	countOverlaps := func(sg *layoutgraph.Graph) int {
		tl, br := sg.BoundingBox()
		if tl == nil || br == nil {
			return 0
		}
		box := geo.Box{
			TopLeft: geo.NewPoint(0, 0),
			Width:   br.X - tl.X,
			Height:  br.Y - tl.Y,
		}
		overlaps := 0
		for _, o := range localObstacles {
			if o.TopLeft != nil && o.Width > 0 && o.Height > 0 && box.Overlaps(o) {
				overlaps++
			}
		}
		return overlaps
	}
	for _, sg := range subgraphs {
		if err := guard.Step(); err != nil {
			return err
		}
		if len(sg.Nodes) < 3 || !isRotatablePeerFlow(g, sg) {
			continue
		}
		before := countOverlaps(sg)
		if before == 0 {
			continue
		}
		if _, err := transposeSubgraph(ctx, sg, root, guard, func() bool {
			return countOverlaps(sg) < before
		}); err != nil {
			return err
		}
	}
	return guard.Finish()
}

func transposeSubgraph(ctx context.Context, sg *layoutgraph.Graph, root *layoutgraph.Node, guard *limits.WorkGuard, accept func() bool) (bool, error) {
	saved := make([]geo.Point, len(sg.Nodes))
	for i, n := range sg.Nodes {
		saved[i] = *n.TopLeft
	}
	restore := func() {
		for i, n := range sg.Nodes {
			*n.TopLeft = saved[i]
		}
	}

	// Reflect node centers across the main diagonal (cx, cy) -> (cy, cx).
	for _, n := range sg.Nodes {
		cx := n.TopLeft.X + n.Width/2
		cy := n.TopLeft.Y + n.Height/2
		*n.TopLeft = geo.Point{
			X: math.Round(cy - n.Width/2),
			Y: math.Round(cx - n.Height/2),
		}
	}

	oldCell := sg.CellSize
	sg.CellSize = 1
	defer func() {
		sg.CellSize = oldCell
	}()
	// First inflate with transition=true to clear any overlaps from the
	// aspect-ratio flip, then compact with transition=false so excessive
	// gaps collapse cleanly down to normal node spacing.
	for _, transition := range []bool{true, false} {
		for _, axis := range []layoutAxis{horizontalAxis, verticalAxis} {
			if err := guard.Step(); err != nil {
				restore()
				return false, err
			}
			if err := compaction(ctx, sg, compactionOptions{
				axis:         axis,
				includeSizes: true,
				factor:       1,
				transition:   transition,
			}); err != nil {
				restore()
				return false, err
			}
		}
	}

	// Validate no overlaps and sane extent.
	tl, br := sg.BoundingBox()
	if tl == nil || br == nil || br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize {
		restore()
		return false, nil
	}
	for i := 0; i < len(sg.Nodes); i++ {
		for j := i + 1; j < len(sg.Nodes); j++ {
			if sg.Nodes[i].DoesOverlap(sg.Nodes[j]) {
				restore()
				return false, nil
			}
		}
	}

	if err := direct(ctx, sg, sg.Nodes, root, directOptions{}); err != nil {
		restore()
		return false, err
	}
	if !accept() {
		restore()
		return false, nil
	}
	return true, nil
}
