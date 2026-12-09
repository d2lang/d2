package hierarchy

import (
	"context"
	"math"
	"math/bits"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// MaxGroupedHandoffItems bounds the two-panel geometry and label comparisons.
const MaxGroupedHandoffItems = 64

// Clustered two-layer drawing orders the leaves of two containment trees on
// facing lines. Each subtree occupies a consecutive interval on its line.
// Two independent edges cross exactly when their endpoint orders disagree.
// Ports on a common leaf follow the opposite endpoints' order.
func PlaceGroupedHandoffs(ctx context.Context, g *layoutgraph.Graph, declaration map[layoutgraph.EntityID]int) (bool, error) {
	roots := g.Containers[nil]
	if len(roots) != 2 || len(g.Edges) == 0 || len(g.Nodes) > MaxGroupedHandoffItems || len(g.Edges) > MaxGroupedHandoffItems || g.Direction(nil) != geo.NONE && !g.Direction(nil).IsHorizontal() {
		return false, nil
	}
	rootOf := func(n *layoutgraph.Node) *layoutgraph.Node {
		for n.Container != nil {
			n = n.Container
		}
		return n
	}
	src, dst, ok := g.Edges[0].DirectedEndpoints()
	if !ok {
		return false, nil
	}
	panels := [2]*layoutgraph.Node{rootOf(src), rootOf(dst)}
	if panels[0] == panels[1] {
		return false, nil
	}
	var leaves [2][]*layoutgraph.Node
	index := map[*layoutgraph.Node]int{}
	for n := range panels {
		for _, leaf := range g.AllDescendantNodes(panels[n], false) {
			if leaf.IsContainer() {
				continue
			}
			if len(leaf.Edges) == 0 || leaf.IsInvisible || leaf.Height < 2 ||
				leaf.Label != nil && (leaf.Label.Position.IsOutside() || leaf.Label.Height > leaf.Height || leaf.Label.Width > leaf.Width) {
				return false, nil
			}
			leaves[n] = append(leaves[n], leaf)
		}
		if len(leaves[n]) == 0 {
			return false, nil
		}
		xsort.Func(leaves[n], func(a, b *layoutgraph.Node) int { return declaration[a.ID] - declaration[b.ID] })
		for i, leaf := range leaves[n] {
			index[leaf] = i
		}
	}
	var links [][2]int
	seen := map[[2]int]bool{}
	for _, e := range g.Edges {
		a, b, directed := e.DirectedEndpoints()
		if !directed || a.IsContainer() || b.IsContainer() || rootOf(a) != panels[0] || rootOf(b) != panels[1] ||
			e.IsCurve || e.IsInvisible || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return false, nil
		}
		pair := [2]int{index[a], index[b]}
		if seen[pair] {
			return false, nil
		}
		seen[pair] = true
		links = append(links, pair)
	}
	rank, err := orderGroupedHandoffLeaves(ctx, leaves, links)
	if err != nil || rank == nil {
		return false, err
	}
	// Allocate only the extra face length needed for distinct arrowheads.
	// An authored height or a body with a fixed aspect keeps its measured shape.
	for _, side := range leaves {
		for _, n := range side {
			needed := float64(len(n.Edges)) * layoutgraph.MinArrowheadClearance
			if len(n.Edges) > 1 && n.Height < needed {
				if n.DesiredHeight != nil || n.Shape.AspectRatio1() || needed > n.Height+max(min(n.Width, n.Height), layoutgraph.MinFaceGrowthBudget) {
					return false, nil
				}
				n.Height = needed
			}
		}
	}
	// Align the leaf faces even when nesting depths or measured widths differ.
	for i, panel := range panels {
		packHandoffPanel(g, panel, rank, i == 0, 0)
	}
	return drawGroupedHandoffs(g, panels, leaves, rank), ctx.Err()
}

func orderGroupedHandoffLeaves(ctx context.Context, leaves [2][]*layoutgraph.Node, links [][2]int) (map[*layoutgraph.Node]int, error) {
	// The number of group-preserving orders is the product of the child
	// factorials at every internal node. Estimate that search before
	// enumerating anything, including on 32-bit builds.
	limit := 2_000_000 / len(links) / len(links)
	a := panelOrderCount(leaves[0], limit)
	if a > limit {
		return sweepGroupedHandoffLeaves(ctx, leaves, links)
	}
	b := panelOrderCount(leaves[1], limit/a)
	if b > limit/a {
		return sweepGroupedHandoffLeaves(ctx, leaves, links)
	}
	// Every prefix can finish. There are at most N prefixes per complete
	// order, each climbing at most the panel depth to find its next block.
	work := int64(a) * int64(b) * int64(len(links)*len(links))
	for side, count := range [2]int{a, b} {
		depth := 0
		for _, leaf := range leaves[side] {
			d := 0
			for n := leaf; n != nil; n = n.Container {
				d++
			}
			depth = max(depth, d)
		}
		work += int64(count) * int64(len(leaves[side])*(depth+2))
	}
	if work > 2_000_000 {
		return sweepGroupedHandoffLeaves(ctx, leaves, links)
	}
	var orders [2][][]int
	for side, group := range leaves {
		var err error
		orders[side], err = panelOrders(ctx, group)
		if err != nil {
			return nil, err
		}
	}
	best := [2]int{math.MaxInt, math.MaxInt}
	var chosen [2][]int
	for _, a := range orders[0] {
		for _, b := range orders[1] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			cost := groupedOrderCost(a, b, links)
			if slices.Compare(cost[:], best[:]) < 0 {
				best = cost
				chosen = [2][]int{a, b}
			}
		}
	}
	return groupedRank(leaves, chosen), nil
}

func drawGroupedHandoffs(g *layoutgraph.Graph, panels [2]*layoutgraph.Node, leaves [2][]*layoutgraph.Node, rank map[*layoutgraph.Node]int) bool {
	var ports [2]map[*layoutgraph.Edge]float64
	for side, nodes := range leaves {
		ports[side] = map[*layoutgraph.Edge]float64{}
		for _, n := range nodes {
			edges := slices.Clone(n.Edges)
			xsort.Func(edges, func(a, b *layoutgraph.Edge) int { return rank[n.Adjacent(a)] - rank[n.Adjacent(b)] })
			for k, e := range edges {
				ports[side][e] = n.Center().Y + float64(2*k+1-len(edges))*layoutgraph.MinArrowheadClearance/2
			}
		}
	}
	// A translation of the shorter panel leaves all groups compact. The median
	// minimizes total absolute transverse displacement with these fixed orders.
	offsets := make([]float64, 0, len(g.Edges))
	for _, e := range g.Edges {
		offsets = append(offsets, ports[0][e]-ports[1][e])
	}
	xsort.Ordered(offsets)
	h := panels[0].Height - panels[1].Height
	median := (offsets[len(offsets)/2] + offsets[(len(offsets)-1)/2]) / 2
	shift := math.Round(max(min(0, h), min(max(0, h), median)))
	dy := [2]float64{max(0, -shift), max(0, shift)}
	between := float64(layoutgraph.ConnectedNodeGap)
	for _, e := range g.Edges {
		if e.Label != nil {
			between = max(between, e.Label.Width+2*handoffCaptionInset)
		}
	}
	gap := panels[0].TopLeft.X + panels[0].Width - panels[1].TopLeft.X + between
	for _, e := range g.Edges { // Keep the same maximum slope as the shallow handoff drawing.
		gap = max(gap, math.Ceil(math.Abs(ports[0][e]-ports[1][e]-shift)/maxHandoffSlope))
	}
	dx := [2]float64{-panels[0].TopLeft.X, -panels[0].TopLeft.X + gap}
	width := dx[1] + panels[1].TopLeft.X + panels[1].Width
	if width > limits.MaxGraphSize || max(panels[0].Height, panels[1].Height) > limits.MaxGraphSize {
		return false
	}
	for side, panel := range panels {
		panel.MoveWithChildren(dx[side], dy[side])
	}
	flip := g.Direction(nil) == geo.Left
	if flip {
		for _, n := range g.Nodes {
			n.TopLeft.X = width - n.TopLeft.X - n.Width
		}
	}
	for _, e := range g.Edges {
		p, q := geo.NewPoint(dx[0], ports[0][e]+dy[0]), geo.NewPoint(dx[1], ports[1][e]+dy[1])
		if flip {
			p.X, q.X = width-p.X, width-q.X
		}
		if a, _, _ := e.DirectedEndpoints(); e.From != a {
			p, q = q, p
		}
		e.Points = []*geo.Point{p, q}
	}
	// Distinct ports on two parallel lines rule out T junctions and shared
	// shafts. Keep the visible crossing points apart too, since three wires
	// crossing in one spot would read as an unintended junction.
	var crossings []*geo.Point
	for i, edge := range g.Edges {
		for _, other := range g.Edges[:i] {
			p := geo.IntersectionPoint(edge.Points[0], edge.Points[1], other.Points[0], other.Points[1])
			if p == nil {
				continue
			}
			for _, prior := range crossings {
				if math.Hypot(p.X-prior.X, p.Y-prior.Y) < layoutgraph.MinPortClearance/2 {
					return false
				}
			}
			crossings = append(crossings, p)
		}
	}
	return placeHandoffCaptions(g, panels)
}

func panelOrderCount(leaves []*layoutgraph.Node, limit int) int {
	seen := map[*layoutgraph.Node]bool{}
	children := map[*layoutgraph.Node]int{}
	count := 1
	for _, leaf := range leaves {
		for n := leaf; n.Container != nil && !seen[n]; n = n.Container {
			seen[n] = true
			children[n.Container]++
			degree := children[n.Container]
			if count > limit/degree {
				return limit + 1
			}
			count *= degree
		}
	}
	return count
}

// Every prefix finishes its innermost open group before leaving it. This
// enumerates only legal prefixes, including in deeply nested binary panels.
func panelOrders(ctx context.Context, leaves []*layoutgraph.Node) ([][]int, error) {
	groups := map[*layoutgraph.Node]uint64{}
	for i, leaf := range leaves {
		for n := leaf.Container; n != nil; n = n.Container {
			groups[n] |= 1 << i
		}
	}
	all := (uint64(1) << len(leaves)) - 1
	order := make([]int, len(leaves))
	var result [][]int
	var visit func(uint64, *layoutgraph.Node) error
	visit = func(used uint64, previous *layoutgraph.Node) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if used == all {
			result = append(result, slices.Clone(order))
			return nil
		}
		remaining := all &^ used
		for n := previous; n != nil; n = n.Container {
			if next := remaining & groups[n]; next != 0 {
				remaining = next
				break
			}
		}
		for remaining != 0 {
			i := bits.TrailingZeros64(remaining)
			bit := uint64(1) << i
			remaining &^= bit
			order[i] = bits.OnesCount64(used)
			if err := visit(used|bit, leaves[i].Container); err != nil {
				return err
			}
		}
		return nil
	}
	err := visit(0, nil)
	return result, err
}

func packHandoffPanel(g *layoutgraph.Graph, n *layoutgraph.Node, rank map[*layoutgraph.Node]int, source bool, y float64) {
	const inset = layoutgraph.NodeGap
	children := slices.Clone(g.Containers[n])
	if len(children) == 0 {
		x := 0.
		if source {
			x = -n.Width
		}
		n.TopLeft = geo.NewPoint(x, y)
		return
	}
	xsort.Func(children, func(a, b *layoutgraph.Node) int { return rank[a] - rank[b] })
	cursor := y + inset
	var bottom float64
	if n.Label != nil {
		if n.Label.PositionFixed() && n.Label.Position == label.InsideBottomCenter {
			bottom = n.Label.Height
		} else {
			n.Label.Position = label.InsideTopCenter
			cursor += n.Label.Height
		}
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, child := range children {
		packHandoffPanel(g, child, rank, source, cursor)
		lo = min(lo, child.TopLeft.X)
		hi = max(hi, child.TopLeft.X+child.Width)
		cursor += child.Height + inset
	}
	n.Height = cursor + bottom - y
	n.Width = hi - lo + 2*inset
	if n.Label != nil {
		n.Width = max(n.Width, n.Label.Width+2*inset)
	}
	x := lo - inset
	if source {
		x = hi + inset - n.Width
	}
	n.TopLeft = geo.NewPoint(x, y)
}
