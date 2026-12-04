package hierarchy

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// DenseRouteStyle selects how the dense layered fast path draws inter-rank edges.
type DenseRouteStyle int

const (
	DenseRouteSpline DenseRouteStyle = iota
	DenseRoutePolyline
	DenseRouteOrtho
)

// DenseLayeredOptions configures the dense directed Sugiyama fast path.
type DenseLayeredOptions struct {
	RouteStyle DenseRouteStyle
	NodeGap    float64
	RankGap    float64
}

type denseNode struct {
	idx       int
	real      *layoutgraph.Node
	level     int
	order     int
	isDummy   bool
	crossSize float64
	rankSize  float64
	crossPos  float64 // center coordinate along cross axis
	rankPos   float64 // center coordinate along flow axis

	up   []*denseNode // neighbors in level-1 (may repeat for parallel edges)
	down []*denseNode // neighbors in level+1 (may repeat for parallel edges)
}

type denseEdgeChain struct {
	edge     *layoutgraph.Edge
	nodes    []*denseNode // ordered strictly from top level to bottom level
	reversed bool         // true if edge.From is at bottom level and edge.To is at top level
	flat     bool         // true if edge.From and edge.To share the same level
}

// LayoutDenseDirected runs a deterministic, linear-memory Sugiyama layered
// pipeline for large/dense explicitly-directed flat graphs:
//  1. Cycle breaking + exact Network Simplex ranking
//  2. Multi-start weighted-median + full-convergence two-sided transpose crossing minimization
//  3. Exact Network Simplex horizontal coordinates (Gansner et al. 1993 §4) + median-interval centering
//  4. Direct per-rank routing (spline, polyline, or 1D left-edge orthogonal channel router)
//
// It completely bypasses global O(N^2) OVG construction and multi-seed annealing.
func LayoutDenseDirected(
	ctx context.Context,
	g *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	opts DenseLayeredOptions,
) (bool, error) {
	if ctx == nil || g == nil {
		return false, nil
	}
	dir := g.Direction(nil)
	if dir == geo.NONE || len(g.Nodes) < 2 || len(g.Edges) == 0 {
		return false, nil
	}
	if err := layoutgraph.Validate(ctx, "LayoutDenseDirected", g); err != nil {
		return false, err
	}
	guard, err := limits.NewWorkGuard(ctx, "DenseLayered", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, err
	}

	if opts.NodeGap <= 0 {
		opts.NodeGap = 48.0
	}
	if opts.RankGap <= 0 {
		opts.RankGap = 68.0
	}

	horizontal := dir.IsHorizontal()
	reversedFlow := dir == geo.Top || dir == geo.Left

	orderOf := func(id layoutgraph.EntityID) int {
		if idx, ok := declOrder[id]; ok {
			return idx
		}
		return math.MaxInt
	}

	// Route self-loops first so loop offsets are known before placing components.
	for _, n := range g.Nodes {
		if n.TopLeft == nil {
			n.TopLeft = geo.NewPoint(0, 0)
		}
	}

	components, journal, err := g.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, guard)
	if err != nil {
		return false, err
	}
	defer journal.Restore()

	compOrder := func(comp *layoutgraph.Graph) (int, layoutgraph.EntityID) {
		bestOrd := math.MaxInt
		var bestID layoutgraph.EntityID
		for _, n := range comp.Nodes {
			o := orderOf(n.ID)
			if o < bestOrd || (o == bestOrd && (bestID == 0 || n.ID < bestID)) {
				bestOrd, bestID = o, n.ID
			}
		}
		return bestOrd, bestID
	}
	xsort.Func(components, func(a, b *layoutgraph.Graph) int {
		oa, ia := compOrder(a)
		ob, ib := compOrder(b)
		if d := cmp.Compare(oa, ob); d != 0 {
			return d
		}
		return cmp.Compare(ia, ib)
	})

	placer := directedScopePlacer{
		g:         g,
		guard:     guard,
		declOrder: declOrder,
	}

	type placedComp struct {
		nodes []*layoutgraph.Node
		edges []*layoutgraph.Edge
		tl    geo.Point
		w, h  float64
	}
	var placed []placedComp
	var isolated []*layoutgraph.Node

	for _, comp := range components {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if len(comp.Nodes) == 1 {
			isolated = append(isolated, comp.Nodes[0])
			continue
		}
		xsort.Func(comp.Nodes, func(a, b *layoutgraph.Node) int {
			if d := cmp.Compare(orderOf(a.ID), orderOf(b.ID)); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})

		h, ok, err := placer.rankDirectedComponent(ctx, comp)
		if err != nil {
			return false, err
		}
		if !ok || h == nil || h.LevelCount < 2 {
			return false, nil
		}

		if err := layoutDenseComponent(ctx, comp, h, horizontal, reversedFlow, opts, guard); err != nil {
			return false, err
		}
		tl, br := layoutgraph.Nodes(comp.Nodes).BoundingBox()
		if tl == nil || br == nil {
			continue
		}
		placed = append(placed, placedComp{
			nodes: append([]*layoutgraph.Node(nil), comp.Nodes...),
			edges: append([]*layoutgraph.Edge(nil), comp.Edges...),
			tl:    *tl,
			w:     br.X - tl.X,
			h:     br.Y - tl.Y,
		})
	}

	if len(placed) == 0 {
		return false, nil
	}

	// Pack disconnected components along the transverse axis.
	const compGap = float64(layoutgraph.NodeGap) * 2
	offset := 0.0
	maxW, maxH := 0.0, 0.0
	for _, pc := range placed {
		var dx, dy float64
		if horizontal {
			dx = -pc.tl.X
			dy = offset - pc.tl.Y
			offset += pc.h + compGap
			maxW = max(maxW, pc.w)
			maxH = offset - compGap
		} else {
			dx = offset - pc.tl.X
			dy = -pc.tl.Y
			offset += pc.w + compGap
			maxW = offset - compGap
			maxH = max(maxH, pc.h)
		}
		if dx != 0 || dy != 0 {
			for _, n := range pc.nodes {
				n.Translate(dx, dy)
			}
			for _, e := range pc.edges {
				for _, pt := range e.Points {
					pt.X += dx
					pt.Y += dy
				}
			}
		}
	}

	// Pack isolated single nodes in a tidy strip beside the placed components.
	if len(isolated) > 0 {
		const isoGap = float64(layoutgraph.NodeGap)
		x, y := 0.0, 0.0
		if horizontal {
			y = maxH + compGap
		} else {
			x = maxW + compGap
		}
		for _, n := range isolated {
			n.TopLeft = geo.NewPoint(math.Round(x), math.Round(y))
			if horizontal {
				x += n.Width + isoGap
			} else {
				y += n.Height + isoGap
			}
		}
	}

	if tl, br := g.BoundingBox(); tl != nil && br != nil && (br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize) {
		return false, nil
	}

	if err := guard.Finish(); err != nil {
		return false, err
	}
	return true, nil
}

func layoutDenseComponent(
	ctx context.Context,
	comp *layoutgraph.Graph,
	h *layoutgraph.Hierarchy,
	horizontal bool,
	reversedFlow bool,
	opts DenseLayeredOptions,
	guard *limits.WorkGuard,
) error {
	const dummyCrossSize = 16.0

	levels := make([][]*denseNode, h.LevelCount)
	realToDense := make(map[*layoutgraph.Node]*denseNode, len(comp.Nodes))
	var allNodes []*denseNode

	addNode := func(dn *denseNode) {
		dn.idx = len(allNodes)
		dn.order = len(levels[dn.level])
		allNodes = append(allNodes, dn)
		levels[dn.level] = append(levels[dn.level], dn)
	}

	for _, n := range comp.Nodes {
		lvl := h.Levels()[n]
		cs, rs := n.Width, n.Height
		if horizontal {
			cs, rs = n.Height, n.Width
		}
		dn := &denseNode{
			real:      n,
			level:     lvl,
			crossSize: cs,
			rankSize:  rs,
		}
		addNode(dn)
		realToDense[n] = dn
	}

	// Build dummy chains for multi-rank edges and record all non-loop edges.
	chains := make([]*denseEdgeChain, 0, len(comp.Edges))
	for _, e := range comp.Edges {
		if e.IsLoop() {
			continue
		}
		u := realToDense[e.From]
		v := realToDense[e.To]
		if u == nil || v == nil {
			continue
		}
		if u.level == v.level {
			chains = append(chains, &denseEdgeChain{
				edge:  e,
				nodes: []*denseNode{u, v},
				flat:  true,
			})
			continue
		}
		top, bot := u, v
		rev := false
		if u.level > v.level {
			top, bot = v, u
			rev = true
		}
		chain := make([]*denseNode, 0, bot.level-top.level+1)
		chain = append(chain, top)
		prev := top
		for lvl := top.level + 1; lvl < bot.level; lvl++ {
			d := &denseNode{
				level:     lvl,
				isDummy:   true,
				crossSize: dummyCrossSize,
				rankSize:  0,
			}
			addNode(d)
			prev.down = append(prev.down, d)
			d.up = append(d.up, prev)
			chain = append(chain, d)
			prev = d
		}
		prev.down = append(prev.down, bot)
		bot.up = append(bot.up, prev)
		chain = append(chain, bot)
		chains = append(chains, &denseEdgeChain{
			edge:     e,
			nodes:    chain,
			reversed: rev,
		})
	}

	// 1. Thorough Graphviz-style crossing minimization.
	if err := optimizeDenseCrossings(ctx, levels, guard); err != nil {
		return err
	}

	// 2. Exact Network Simplex horizontal coordinates + median-interval centering polish.
	if err := assignDenseCrossCoords(ctx, levels, allNodes, opts.NodeGap, guard); err != nil {
		return err
	}

	// 3. Compute rank thicknesses and gaps (including orthogonal channel heights if needed).
	rankThickness := make([]float64, len(levels))
	for r, row := range levels {
		for _, dn := range row {
			rankThickness[r] = max(rankThickness[r], dn.rankSize)
		}
	}

	// Compute per-gap label demands and flat-edge arch clearance.
	gapLabelDemand := make([]float64, max(0, len(levels)-1))
	gapHasFlatArch := make([]bool, max(0, len(levels)-1))
	for _, ch := range chains {
		if ch.flat {
			u, v := ch.nodes[0], ch.nodes[1]
			if u.order-v.order > 1 || v.order-u.order > 1 {
				gIdx := u.level
				if gIdx >= len(gapHasFlatArch) && gIdx > 0 {
					gIdx--
				}
				if gIdx >= 0 && gIdx < len(gapHasFlatArch) {
					gapHasFlatArch[gIdx] = true
				}
			}
			continue
		}
		if ch.edge.Label == nil {
			continue
		}
		lRank := ch.edge.Label.Height
		if horizontal {
			lRank = ch.edge.Label.Width
		}
		midGap := ch.nodes[0].level + (len(ch.nodes)-1)/2
		if midGap < len(gapLabelDemand) {
			gapLabelDemand[midGap] = max(gapLabelDemand[midGap], lRank+28)
		}
	}

	// Precompute port cross-axis offsets for real nodes so ortho track packing
	// uses the exact departure/arrival coordinates.
	portCross := assignDensePorts(chains, horizontal, opts.RouteStyle == DenseRouteOrtho)

	// If orthogonal routing is requested, compute per-gap tracks first so rank gaps
	// fit all tracks cleanly without overlap.
	var orthoTracks []orthoGapPlan
	rankGaps := make([]float64, max(0, len(levels)-1))
	for r := range rankGaps {
		gap := max(opts.RankGap, gapLabelDemand[r])
		if gapHasFlatArch[r] {
			gap = max(gap, 84.0)
		}
		rankGaps[r] = gap
	}
	if opts.RouteStyle == DenseRouteOrtho {
		orthoTracks = planDenseOrthoGaps(levels, chains, portCross)
		const trackPitch = 12.0
		for r, gp := range orthoTracks {
			if gp.numTracks > 0 {
				needed := float64(gp.numTracks+1)*trackPitch + 24.0
				rankGaps[r] = max(rankGaps[r], needed)
			}
		}
	}

	// Assign rank centers along the flow axis.
	rankStart := make([]float64, len(levels))
	rankBands := make([][2]float64, len(levels)) // [entryBoundary, exitBoundary] in final flow coordinates
	cursor := 0.0
	for r := range levels {
		rankStart[r] = cursor
		center := cursor + rankThickness[r]/2
		for _, dn := range levels[r] {
			dn.rankPos = center
		}
		rankBands[r] = [2]float64{cursor, cursor + rankThickness[r]}
		cursor += rankThickness[r]
		if r < len(rankGaps) {
			cursor += rankGaps[r]
		}
	}
	totalRankSpan := cursor

	if reversedFlow {
		for _, dn := range allNodes {
			dn.rankPos = totalRankSpan - dn.rankPos
		}
		for r := range rankBands {
			rankBands[r] = [2]float64{totalRankSpan - rankBands[r][0], totalRankSpan - rankBands[r][1]}
		}
	}

	// Commit real node positions.
	for _, dn := range allNodes {
		if dn.isDummy || dn.real == nil {
			continue
		}
		cx, cy := dn.crossPos, dn.rankPos
		if horizontal {
			cx, cy = dn.rankPos, dn.crossPos
		}
		dn.real.TopLeft = geo.NewPoint(math.Round(cx-dn.real.Width/2), math.Round(cy-dn.real.Height/2))
	}

	// Compute gap boundaries in final flow coordinates.
	gapBounds := make([][2]float64, max(0, len(levels)-1))
	for r := range gapBounds {
		gapBounds[r] = [2]float64{rankBands[r][1], rankBands[r+1][0]}
	}

	// 4. Route all edges cleanly.
	routeDenseEdges(chains, portCross, rankBands, gapBounds, orthoTracks, horizontal, reversedFlow, opts.RouteStyle)
	return nil
}

// optimizeDenseCrossings runs Graphviz-style multi-start crossing minimization:
// weighted-median sweeps with alternating tie-reversal + full-convergence
// two-sided adjacent transpose.
func optimizeDenseCrossings(ctx context.Context, levels [][]*denseNode, guard *limits.WorkGuard) error {
	if len(levels) < 2 {
		return nil
	}
	refreshOrders := func() {
		for _, row := range levels {
			for i, dn := range row {
				dn.order = i
			}
		}
	}
	snapshot := func() [][]*denseNode {
		snap := make([][]*denseNode, len(levels))
		for r, row := range levels {
			cp := make([]*denseNode, len(row))
			copy(cp, row)
			snap[r] = cp
		}
		return snap
	}
	restore := func(snap [][]*denseNode) {
		for r, row := range snap {
			copy(levels[r], row)
		}
		refreshOrders()
	}

	// Build 4 diverse starting orders: authoring, reversed, DFS-from-sources, BFS-from-sources.
	refreshOrders()
	baseOrder := snapshot()
	revOrder := snapshot()
	for r := range revOrder {
		slices.Reverse(revOrder[r])
	}
	dfsOrder := buildDFSInitialOrder(levels)
	bfsOrder := buildBFSInitialOrder(levels)

	type startSpec struct {
		order        [][]*denseNode
		reverseSweep bool
		useMedian    bool
	}
	starts := []startSpec{
		{order: dfsOrder, reverseSweep: false, useMedian: true},
		{order: baseOrder, reverseSweep: false, useMedian: true},
		{order: baseOrder, reverseSweep: true, useMedian: true},
		{order: bfsOrder, reverseSweep: false, useMedian: true},
		{order: revOrder, reverseSweep: false, useMedian: false},
		{order: dfsOrder, reverseSweep: true, useMedian: false},
	}

	bestCross, bestSpan := countAllDenseCrossings(levels)
	bestOrder := snapshot()

	for _, st := range starts {
		if err := ctx.Err(); err != nil {
			return err
		}
		restore(st.order)

		localBestCross, localBestSpan := countAllDenseCrossings(levels)
		localBestOrder := snapshot()
		stale := 0

		const maxPasses = 24
		for pass := 0; pass < maxPasses; pass++ {
			if err := guard.Step(); err != nil {
				return err
			}
			sweepDown := (pass%2 == 0) != st.reverseSweep
			flipTies := pass%2 == 1

			if sweepDown {
				for r := 1; r < len(levels); r++ {
					sortDenseRank(levels[r], true, st.useMedian, flipTies)
				}
			} else {
				for r := len(levels) - 2; r >= 0; r-- {
					sortDenseRank(levels[r], false, st.useMedian, flipTies)
				}
			}

			if err := transposeDenseAll(levels, sweepDown, guard); err != nil {
				return err
			}

			c, span := countAllDenseCrossings(levels)
			if c < localBestCross || (c == localBestCross && span < localBestSpan) {
				localBestCross, localBestSpan = c, span
				localBestOrder = snapshot()
				stale = 0
				if c == 0 {
					break
				}
			} else {
				stale++
				if stale >= 6 {
					break
				}
			}
		}

		if localBestCross < bestCross || (localBestCross == bestCross && localBestSpan < bestSpan) {
			bestCross, bestSpan = localBestCross, localBestSpan
			bestOrder = localBestOrder
			if bestCross == 0 {
				break
			}
		}
	}

	restore(bestOrder)
	return nil
}

func buildDFSInitialOrder(levels [][]*denseNode) [][]*denseNode {
	out := make([][]*denseNode, len(levels))
	for r, row := range levels {
		out[r] = make([]*denseNode, 0, len(row))
	}
	visited := make(map[*denseNode]bool)
	var dfs func(u *denseNode)
	dfs = func(u *denseNode) {
		if visited[u] {
			return
		}
		visited[u] = true
		out[u.level] = append(out[u.level], u)
		for _, nxt := range u.down {
			dfs(nxt)
		}
	}
	for r := range levels {
		for _, u := range levels[r] {
			if !visited[u] {
				dfs(u)
			}
		}
	}
	return out
}

func buildBFSInitialOrder(levels [][]*denseNode) [][]*denseNode {
	out := make([][]*denseNode, len(levels))
	for r, row := range levels {
		out[r] = make([]*denseNode, 0, len(row))
	}
	visited := make(map[*denseNode]bool)
	var queue []*denseNode
	for r := range levels {
		for _, u := range levels[r] {
			if visited[u] {
				continue
			}
			visited[u] = true
			queue = append(queue, u)
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				out[cur.level] = append(out[cur.level], cur)
				for _, nxt := range cur.down {
					if !visited[nxt] {
						visited[nxt] = true
						queue = append(queue, nxt)
					}
				}
			}
		}
	}
	return out
}

func sortDenseRank(row []*denseNode, fromAbove, useMedian, flipTies bool) {
	if len(row) <= 1 {
		return
	}
	type scored struct {
		node  *denseNode
		score float64
		orig  int
	}
	items := make([]scored, 0, len(row))
	slots := make([]int, 0, len(row))
	var adj []int
	for i, dn := range row {
		neighbors := dn.up
		if !fromAbove {
			neighbors = dn.down
		}
		if len(neighbors) == 0 {
			continue
		}
		adj = adj[:0]
		for _, nb := range neighbors {
			adj = append(adj, nb.order)
		}
		var sc float64
		if useMedian {
			xsort.Ordered(adj)
			sc = weightedMedianRank(adj)
		} else {
			sum := 0
			for _, v := range adj {
				sum += v
			}
			sc = float64(sum) / float64(len(adj))
		}
		items = append(items, scored{node: dn, score: sc, orig: i})
		slots = append(slots, i)
	}
	xsort.Func(items, func(a, b scored) int {
		if a.score < b.score {
			return -1
		}
		if a.score > b.score {
			return 1
		}
		if flipTies {
			return cmp.Compare(b.orig, a.orig)
		}
		return cmp.Compare(a.orig, b.orig)
	})
	for i, slot := range slots {
		row[slot] = items[i].node
		row[slot].order = slot
	}
}

// transposeDenseAll runs two-sided adjacent swaps across all ranks until no
// swap reduces crossings (or ties crossings while strictly shortening edge span).
func transposeDenseAll(levels [][]*denseNode, forward bool, guard *limits.WorkGuard) error {
	const maxSweeps = 16
	for sweep := 0; sweep < maxSweeps; sweep++ {
		if err := guard.Step(); err != nil {
			return err
		}
		improved := false
		for step := 0; step < len(levels); step++ {
			r := step
			if !forward {
				r = len(levels) - 1 - step
			}
			row := levels[r]
			if len(row) < 2 {
				continue
			}
			for j := 0; j < len(row)-1; j++ {
				u, v := row[j], row[j+1]
				beforeC, afterC, beforeSpan, afterSpan := localSwapDelta(u, v)
				if afterC < beforeC || (afterC == beforeC && afterSpan < beforeSpan) {
					row[j], row[j+1] = v, u
					v.order = j
					u.order = j + 1
					improved = true
				}
			}
		}
		if !improved {
			break
		}
	}
	return nil
}

// localSwapDelta computes exact two-sided crossings and horizontal-order span
// before and after swapping adjacent siblings u (at j) and v (at j+1).
func localSwapDelta(u, v *denseNode) (beforeC, afterC, beforeSpan, afterSpan int) {
	posU, posV := u.order, v.order
	// Crossings with upper rank.
	for _, a := range u.up {
		for _, b := range v.up {
			if a.order > b.order {
				beforeC++
			} else if a.order < b.order {
				afterC++
			}
		}
	}
	// Crossings with lower rank.
	for _, a := range u.down {
		for _, b := range v.down {
			if a.order > b.order {
				beforeC++
			} else if a.order < b.order {
				afterC++
			}
		}
	}
	// Tie-breaker: total order-index span along incident edges.
	absDiff := func(x, y int) int {
		if x >= y {
			return x - y
		}
		return y - x
	}
	for _, a := range u.up {
		beforeSpan += absDiff(posU, a.order)
		afterSpan += absDiff(posV, a.order)
	}
	for _, a := range u.down {
		beforeSpan += absDiff(posU, a.order)
		afterSpan += absDiff(posV, a.order)
	}
	for _, b := range v.up {
		beforeSpan += absDiff(posV, b.order)
		afterSpan += absDiff(posU, b.order)
	}
	for _, b := range v.down {
		beforeSpan += absDiff(posV, b.order)
		afterSpan += absDiff(posU, b.order)
	}
	return beforeC, afterC, beforeSpan, afterSpan
}

func countAllDenseCrossings(levels [][]*denseNode) (int64, int64) {
	var totalC, totalSpan int64
	for r := 0; r < len(levels)-1; r++ {
		row := levels[r]
		nextLen := len(levels[r+1])
		if len(row) == 0 || nextLen == 0 {
			continue
		}
		// Fenwick tree over next-level positions (1-indexed).
		bit := make([]int, nextLen+2)
		add := func(idx int) {
			for i := idx + 1; i < len(bit); i += i & -i {
				bit[i]++
			}
		}
		query := func(idx int) int {
			s := 0
			for i := idx + 1; i > 0; i -= i & -i {
				s += bit[i]
			}
			return s
		}
		seen := 0
		var downOrders []int
		for _, u := range row {
			if len(u.down) == 0 {
				continue
			}
			downOrders = downOrders[:0]
			for _, v := range u.down {
				downOrders = append(downOrders, v.order)
				d := u.order - v.order
				if d < 0 {
					d = -d
				}
				totalSpan += int64(d)
			}
			xsort.Ordered(downOrders)
			// Query crossings against previously inserted nodes before inserting this node's edges
			// (edges sharing the same upper node do not cross each other).
			for _, pos := range downOrders {
				totalC += int64(seen - query(pos))
			}
			for _, pos := range downOrders {
				add(pos)
				seen++
			}
		}
	}
	return totalC, totalSpan
}

// assignDenseCrossCoords implements Gansner et al. (1993) Section 4: builds the
// auxiliary balance graph and solves it to certified optimality with TALA's
// Network Simplex solver, followed by an L1-optimal median-interval centering polish.
func assignDenseCrossCoords(
	ctx context.Context,
	levels [][]*denseNode,
	allNodes []*denseNode,
	nodeGap float64,
	guard *limits.WorkGuard,
) error {
	const dummyGap = 24.0
	sepBetween := func(a, b *denseNode) int64 {
		gap := nodeGap
		if a.isDummy || b.isDummy {
			gap = dummyGap
		}
		return int64(math.Ceil(a.crossSize/2 + gap + b.crossSize/2))
	}

	// Count unique (u, v) segments across adjacent ranks and aggregate their weights.
	type segKey struct{ u, v int }
	segWeights := make(map[segKey]int64)
	var segOrder []segKey
	for _, u := range allNodes {
		for _, v := range u.down {
			k := segKey{u: u.idx, v: v.idx}
			w := int64(1)
			switch {
			case u.isDummy && v.isDummy:
				w = 8
			case u.isDummy || v.isDummy:
				w = 2
			}
			if _, exists := segWeights[k]; !exists {
				segOrder = append(segOrder, k)
			}
			segWeights[k] += w
		}
	}

	baseN := len(allNodes)
	totalN := baseN + len(segOrder)
	var edges []rankEdge
	nextID := layoutgraph.EntityID(1)

	// 1. Within-rank separation constraints: w_i -> w_{i+1} with weight=0, minSpan=sep.
	initialX := make([]int64, totalN)
	for _, row := range levels {
		cur := int64(0)
		for i, dn := range row {
			if i > 0 {
				sep := sepBetween(row[i-1], dn)
				cur += sep
				edges = append(edges, rankEdge{
					from:    row[i-1].idx,
					to:      dn.idx,
					weight:  0,
					minSpan: sep,
					id:      nextID,
				})
				nextID++
			}
			initialX[dn.idx] = cur
		}
	}

	// 2. Auxiliary edge nodes for |x(u) - x(v)| objective.
	for i, k := range segOrder {
		aux := baseN + i
		w := segWeights[k]
		initialX[aux] = min(initialX[k.u], initialX[k.v])
		edges = append(edges,
			rankEdge{from: aux, to: k.u, weight: w, minSpan: 0, id: nextID},
			rankEdge{from: aux, to: k.v, weight: w, minSpan: 0, id: nextID + 1},
		)
		nextID += 2
	}

	// Build CSR outgoingStart and canonical pivotOrder for rankProblem.
	outDeg := make([]int, totalN)
	for _, e := range edges {
		outDeg[e.from]++
	}
	outgoingStart := make([]int, totalN+1)
	for i := 0; i < totalN; i++ {
		outgoingStart[i+1] = outgoingStart[i] + outDeg[i]
	}
	pivotOrder := make([]int, len(edges))
	for i := range pivotOrder {
		pivotOrder[i] = i
	}

	problem := &rankProblem{
		nodeCount:     totalN,
		edges:         edges,
		outgoingStart: outgoingStart,
		pivotOrder:    pivotOrder,
	}

	optGuard, err := limits.NewOptimizationWorkGuard(ctx, "DenseCrossSimplex", limits.MaxOptimizationWorkUnits)
	if err != nil {
		return err
	}
	solvedX, _, err := problem.solve(initialX, optGuard, false)
	if err != nil {
		return err
	}
	if err := optGuard.Finish(); err != nil {
		return err
	}

	for _, dn := range allNodes {
		dn.crossPos = float64(solvedX[dn.idx])
	}

	// 3. L1-optimal median-interval centering polish:
	// Moving any node within its weighted-median interval [mLo, mHi] preserves
	// the exact global L1 optimum while centering symmetric nodes cleanly.
	type wpos struct {
		pos float64
		w   float64
	}
	var neigh []wpos
	for pass := 0; pass < 6; pass++ {
		if err := guard.Step(); err != nil {
			return err
		}
		forward := pass%2 == 0
		for step := 0; step < len(levels); step++ {
			r := step
			if !forward {
				r = len(levels) - 1 - step
			}
			row := levels[r]
			for i := 0; i < len(row); i++ {
				idx := i
				if !forward {
					idx = len(row) - 1 - i
				}
				dn := row[idx]
				neigh = neigh[:0]
				totalW := 0.0
				for _, nb := range dn.up {
					w := 1.0
					if dn.isDummy && nb.isDummy {
						w = 8.0
					} else if dn.isDummy || nb.isDummy {
						w = 2.0
					}
					neigh = append(neigh, wpos{pos: nb.crossPos, w: w})
					totalW += w
				}
				for _, nb := range dn.down {
					w := 1.0
					if dn.isDummy && nb.isDummy {
						w = 8.0
					} else if dn.isDummy || nb.isDummy {
						w = 2.0
					}
					neigh = append(neigh, wpos{pos: nb.crossPos, w: w})
					totalW += w
				}
				if len(neigh) == 0 {
					continue
				}
				xsort.Func(neigh, func(a, b wpos) int { return cmp.Compare(a.pos, b.pos) })
				half := totalW / 2
				acc := 0.0
				mLo, mHi := neigh[0].pos, neigh[len(neigh)-1].pos
				foundLo := false
				for _, wp := range neigh {
					acc += wp.w
					if !foundLo && acc >= half-1e-9 {
						mLo = wp.pos
						foundLo = true
					}
					if acc > half+1e-9 {
						mHi = wp.pos
						break
					}
				}
				target := math.Round((mLo + mHi) / 2)
				if idx > 0 {
					minAllowed := row[idx-1].crossPos + float64(sepBetween(row[idx-1], dn))
					target = max(target, minAllowed)
				}
				if idx+1 < len(row) {
					maxAllowed := row[idx+1].crossPos - float64(sepBetween(dn, row[idx+1]))
					target = min(target, maxAllowed)
				}
				dn.crossPos = target
			}
		}
	}

	// Shift so left edge starts at 0.
	minEdge := math.Inf(1)
	for _, dn := range allNodes {
		minEdge = min(minEdge, dn.crossPos-dn.crossSize/2)
	}
	if !math.IsInf(minEdge, 1) {
		for _, dn := range allNodes {
			dn.crossPos -= minEdge
		}
	}
	return nil
}

type edgePortPair struct {
	topCross float64
	botCross float64
}

// assignDensePorts spreads multiple incident edges cleanly across each node's
// forward and backward faces, ordered by the cross-coordinate of their immediate
// next waypoint so ports never cross right at the node border.
func assignDensePorts(chains []*denseEdgeChain, horizontal, staggerOrtho bool) map[*denseEdgeChain]edgePortPair {
	type stub struct {
		chain     *denseEdgeChain
		peerCross float64
		farCross  float64
		edgeID    layoutgraph.EntityID
		isTopEnd  bool
	}
	byFace := make(map[struct {
		node *denseNode
		top  bool // true = outgoing downward face of top endpoint; false = incoming upward face of bottom endpoint
	}][]stub)

	for _, ch := range chains {
		if ch.flat {
			continue
		}
		top := ch.nodes[0]
		bot := ch.nodes[len(ch.nodes)-1]
		topNext := ch.nodes[1]
		botPrev := ch.nodes[len(ch.nodes)-2]

		kTop := struct {
			node *denseNode
			top  bool
		}{node: top, top: true}
		byFace[kTop] = append(byFace[kTop], stub{
			chain:     ch,
			peerCross: topNext.crossPos,
			farCross:  bot.crossPos,
			edgeID:    ch.edge.ID,
			isTopEnd:  true,
		})

		kBot := struct {
			node *denseNode
			top  bool
		}{node: bot, top: false}
		byFace[kBot] = append(byFace[kBot], stub{
			chain:     ch,
			peerCross: botPrev.crossPos,
			farCross:  top.crossPos,
			edgeID:    ch.edge.ID,
			isTopEnd:  false,
		})
	}

	out := make(map[*denseEdgeChain]edgePortPair, len(chains))
	for key, stubs := range byFace {
		xsort.Func(stubs, func(a, b stub) int {
			if c := cmp.Compare(a.peerCross, b.peerCross); c != 0 {
				return c
			}
			if c := cmp.Compare(a.farCross, b.farCross); c != 0 {
				return c
			}
			return cmp.Compare(a.edgeID, b.edgeID)
		})
		n := len(stubs)
		span := key.node.crossSize
		for i, st := range stubs {
			frac := 0.5
			if n > 1 {
				var margin float64
				if staggerOrtho {
					// Stagger outgoing (top-of-gap) vs incoming (bottom-of-gap) face
					// ports so vertically aligned columns never overlap vertical stems
					// between adjacent horizontal tracks.
					if key.top {
						margin = max(0.12, 0.5-0.24*float64(n-1))
					} else {
						margin = max(0.24, 0.5-0.11*float64(n-1))
					}
				} else {
					margin = max(0.14, 0.5-0.14*float64(n-1))
				}
				frac = margin + (1.0-2*margin)*float64(i)/float64(n-1)
			}
			pos := key.node.crossPos - span/2 + frac*span
			pp := out[st.chain]
			if st.isTopEnd {
				pp.topCross = pos
			} else {
				pp.botCross = pos
			}
			out[st.chain] = pp
		}
	}
	return out
}

type orthoGapPlan struct {
	numTracks int
	segTrack  map[struct {
		chain *denseEdgeChain
		step  int
	}]int
}

// planDenseOrthoGaps assigns non-overlapping 1D tracks per rank gap using
// crossing-aware left-edge interval packing in O(E_r log E_r).
func planDenseOrthoGaps(levels [][]*denseNode, chains []*denseEdgeChain, portCross map[*denseEdgeChain]edgePortPair) []orthoGapPlan {
	gaps := make([]orthoGapPlan, max(0, len(levels)-1))
	type segItem struct {
		chain    *denseEdgeChain
		step     int
		x1, x2   float64
		lo, hi   float64
		dirRight bool
	}
	byGap := make([][]segItem, len(gaps))
	for _, ch := range chains {
		if ch.flat {
			continue
		}
		pp := portCross[ch]
		for step := 0; step < len(ch.nodes)-1; step++ {
			u, v := ch.nodes[step], ch.nodes[step+1]
			x1, x2 := u.crossPos, v.crossPos
			if step == 0 {
				x1 = pp.topCross
			}
			if step == len(ch.nodes)-2 {
				x2 = pp.botCross
			}
			if math.Abs(x1-x2) < 1.0 {
				continue
			}
			lo, hi := min(x1, x2), max(x1, x2)
			byGap[u.level] = append(byGap[u.level], segItem{
				chain:    ch,
				step:     step,
				x1:       x1,
				x2:       x2,
				lo:       lo,
				hi:       hi,
				dirRight: x2 > x1,
			})
		}
	}

	const margin = 6.0
	for r, items := range byGap {
		plan := orthoGapPlan{
			segTrack: make(map[struct {
				chain *denseEdgeChain
				step  int
			}]int, len(items)),
		}
		// Order right-going segments before left-going segments, sorted by left endpoint,
		// so segments flowing in the same direction pack tightly into shared tracks.
		xsort.Func(items, func(a, b segItem) int {
			if a.dirRight != b.dirRight {
				if a.dirRight {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(a.lo, b.lo); c != 0 {
				return c
			}
			return cmp.Compare(a.hi, b.hi)
		})
		type interval struct{ lo, hi float64 }
		var tracks [][]interval
		for _, it := range items {
			placed := -1
			for t, ivs := range tracks {
				ok := true
				for _, iv := range ivs {
					if it.lo <= iv.hi+margin && iv.lo <= it.hi+margin {
						ok = false
						break
					}
				}
				if ok {
					placed = t
					break
				}
			}
			if placed < 0 {
				placed = len(tracks)
				tracks = append(tracks, nil)
			}
			tracks[placed] = append(tracks[placed], interval{lo: it.lo, hi: it.hi})
			plan.segTrack[struct {
				chain *denseEdgeChain
				step  int
			}{chain: it.chain, step: it.step}] = placed
		}
		plan.numTracks = len(tracks)
		gaps[r] = plan
	}
	return gaps
}

func routeDenseEdges(
	chains []*denseEdgeChain,
	portCross map[*denseEdgeChain]edgePortPair,
	rankBands [][2]float64,
	gapBounds [][2]float64,
	orthoTracks []orthoGapPlan,
	horizontal bool,
	reversedFlow bool,
	style DenseRouteStyle,
) {
	makePt := func(cross, rank float64) *geo.Point {
		if horizontal {
			return geo.NewPoint(math.Round(rank*10)/10, math.Round(cross*10)/10)
		}
		return geo.NewPoint(math.Round(cross*10)/10, math.Round(rank*10)/10)
	}
	flowSign := 1.0
	if reversedFlow {
		flowSign = -1.0
	}
	faceRank := func(dn *denseNode, isOutgoingForward bool) float64 {
		// isOutgoingForward: leaving the bottom face (down) / top face (up) / right face (right) / left face (left).
		sign := flowSign
		if !isOutgoingForward {
			sign = -flowSign
		}
		return dn.rankPos + sign*(dn.rankSize/2)
	}
	clipToShape := func(n *layoutgraph.Node, borderPt, interiorPeer *geo.Point) *geo.Point {
		if n == nil || n.Shape == nil {
			return borderPt
		}
		if traced := shape.TraceToShapeBorder(n.Shape, borderPt, interiorPeer); traced != nil {
			return traced
		}
		return borderPt
	}
	// appendStraightCubic appends a straight-line cubic Bezier segment from a to b.
	appendStraightCubic := func(pts []*geo.Point, a, b *geo.Point) []*geo.Point {
		c1 := geo.NewPoint(a.X+(b.X-a.X)/3, a.Y+(b.Y-a.Y)/3)
		c2 := geo.NewPoint(a.X+2*(b.X-a.X)/3, a.Y+2*(b.Y-a.Y)/3)
		return append(pts, c1, c2, b)
	}
	// appendGapCubic appends a smooth cubic Bezier strictly inside the empty
	// inter-rank strip between a (at rank r exit) and b (at rank r+1 entry).
	// Because all 4 control points lie in the obstacle-free strip, the curve
	// stays strictly inside the gap by the Bezier convex-hull property.
	appendGapCubic := func(pts []*geo.Point, a, b *geo.Point, startVertical, endVertical bool) []*geo.Point {
		t1 := 0.18
		f1 := 0.35
		if startVertical {
			t1 = 0.0
			f1 = 0.48
		}
		t2 := 0.82
		f2 := 0.65
		if endVertical {
			t2 = 1.0
			f2 = 0.52
		}
		dx := b.X - a.X
		dy := b.Y - a.Y
		var c1, c2 *geo.Point
		if horizontal {
			c1 = geo.NewPoint(a.X+dx*f1, a.Y+dy*t1)
			c2 = geo.NewPoint(a.X+dx*f2, a.Y+dy*t2)
		} else {
			c1 = geo.NewPoint(a.X+dx*t1, a.Y+dy*f1)
			c2 = geo.NewPoint(a.X+dx*t2, a.Y+dy*f2)
		}
		return append(pts, c1, c2, b)
	}

	flatArchIdx := make(map[int]int)
	for _, ch := range chains {
		e := ch.edge
		if ch.flat {
			u, v := ch.nodes[0], ch.nodes[1]
			orderDiff := u.order - v.order
			if orderDiff < 0 {
				orderDiff = -orderDiff
			}
			if orderDiff <= 1 {
				// Adjacent siblings on the same rank: direct horizontal/vertical line.
				var p0, p1 *geo.Point
				if u.crossPos <= v.crossPos {
					p0 = makePt(u.crossPos+u.crossSize/2, u.rankPos)
					p1 = makePt(v.crossPos-v.crossSize/2, v.rankPos)
				} else {
					p0 = makePt(u.crossPos-u.crossSize/2, u.rankPos)
					p1 = makePt(v.crossPos+v.crossSize/2, v.rankPos)
				}
				p0 = clipToShape(u.real, p0, p1)
				p1 = clipToShape(v.real, p1, p0)
				e.Points = []*geo.Point{p0, p1}
				e.IsCurve = false
			} else {
				// Non-adjacent nodes on the same rank: arch cleanly through the
				// adjacent empty inter-rank strip so intermediate boxes are untouched.
				r := u.level
				outForward := r < len(rankBands)-1
				bandEdge := rankBands[r][1]
				archSign := flowSign
				if !outForward {
					bandEdge = rankBands[r][0]
					archSign = -flowSign
				}
				slot := flatArchIdx[r]
				flatArchIdx[r] = slot + 1
				archDepth := 22.0 + float64(slot%4)*10.0
				archRank := bandEdge + archSign*archDepth

				uFace := faceRank(u, outForward)
				vFace := faceRank(v, outForward)
				p0 := clipToShape(u.real, makePt(u.crossPos, uFace), makePt(u.crossPos, u.rankPos))
				pEnd := clipToShape(v.real, makePt(v.crossPos, vFace), makePt(v.crossPos, v.rankPos))
				uExit := makePt(u.crossPos, bandEdge)
				vExit := makePt(v.crossPos, bandEdge)
				c1 := makePt(u.crossPos, archRank)
				c2 := makePt(v.crossPos, archRank)

				pts := []*geo.Point{p0}
				if math.Abs(uFace-bandEdge) > 1.0 {
					pts = appendStraightCubic(pts, p0, uExit)
				}
				pts = append(pts, c1, c2, vExit)
				if math.Abs(vFace-bandEdge) > 1.0 {
					pts = appendStraightCubic(pts, vExit, pEnd)
				} else {
					pts[len(pts)-1] = pEnd
				}
				e.Points = pts
				e.IsCurve = true
			}
			if e.Label != nil {
				e.Label.Position = label.InsideMiddleCenter
				e.LabelPercentage = 0.5
			}
			continue
		}

		pp := portCross[ch]
		top := ch.nodes[0]
		bot := ch.nodes[len(ch.nodes)-1]
		topFace := faceRank(top, true)
		botFace := faceRank(bot, false)
		topPort := clipToShape(top.real, makePt(pp.topCross, topFace), makePt(pp.topCross, top.rankPos))
		botPort := clipToShape(bot.real, makePt(pp.botCross, botFace), makePt(pp.botCross, bot.rankPos))

		var pts []*geo.Point
		isCurve := false

		switch style {
		case DenseRoutePolyline:
			pts = make([]*geo.Point, 0, len(ch.nodes))
			pts = append(pts, topPort)
			for i := 1; i < len(ch.nodes)-1; i++ {
				pts = append(pts, makePt(ch.nodes[i].crossPos, ch.nodes[i].rankPos))
			}
			pts = append(pts, botPort)

		case DenseRouteSpline:
			// Every rank band [bandLo, bandHi] is crossed strictly along the flow
			// axis (at the endpoint's own port or a dummy node's clear alley), while
			// all cross-axis curvature stays strictly inside the obstacle-free
			// inter-rank strip [bandHi[r], bandLo[r+1]]. By the cubic Bezier
			// convex-hull property this guarantees zero edge-box collisions even on
			// heterogeneous box heights, cylinders, queues, and multi-rank skips.
			topExit := makePt(pp.topCross, rankBands[top.level][1])
			botEnter := makePt(pp.botCross, rankBands[bot.level][0])
			needTopStub := math.Abs(topFace-rankBands[top.level][1]) > 1.0
			needBotStub := math.Abs(botFace-rankBands[bot.level][0]) > 1.0

			pts = make([]*geo.Point, 0, 3*(len(ch.nodes)+2)+1)
			pts = append(pts, topPort)
			cur := topPort
			if needTopStub {
				pts = appendStraightCubic(pts, cur, topExit)
				cur = topExit
			}

			if len(ch.nodes) == 2 {
				dst := botEnter
				if !needBotStub {
					dst = botPort
				}
				pts = appendGapCubic(pts, cur, dst, needTopStub, needBotStub)
				cur = dst
			} else {
				for i := 1; i < len(ch.nodes)-1; i++ {
					d := ch.nodes[i]
					dEnter := makePt(d.crossPos, rankBands[d.level][0])
					dExit := makePt(d.crossPos, rankBands[d.level][1])
					startVert := i > 1 || needTopStub
					pts = appendGapCubic(pts, cur, dEnter, startVert, true)
					if math.Abs(rankBands[d.level][1]-rankBands[d.level][0]) > 1.0 {
						pts = appendStraightCubic(pts, dEnter, dExit)
						cur = dExit
					} else {
						cur = dEnter
					}
				}
				dst := botEnter
				if !needBotStub {
					dst = botPort
				}
				pts = appendGapCubic(pts, cur, dst, true, needBotStub)
				cur = dst
			}

			if needBotStub {
				pts = appendStraightCubic(pts, cur, botPort)
			}
			isCurve = true

		case DenseRouteOrtho:
			pts = append(pts, topPort)
			for step := 0; step < len(ch.nodes)-1; step++ {
				u, v := ch.nodes[step], ch.nodes[step+1]
				x1, x2 := u.crossPos, v.crossPos
				if step == 0 {
					x1 = pp.topCross
				}
				if step == len(ch.nodes)-2 {
					x2 = pp.botCross
				}
				gapIdx := u.level
				if math.Abs(x1-x2) >= 1.0 && gapIdx < len(orthoTracks) && orthoTracks[gapIdx].numTracks > 0 {
					gp := orthoTracks[gapIdx]
					tIdx := gp.segTrack[struct {
						chain *denseEdgeChain
						step  int
					}{chain: ch, step: step}]
					lo, hi := gapBounds[gapIdx][0], gapBounds[gapIdx][1]
					frac := float64(tIdx+1) / float64(gp.numTracks+1)
					trackRank := lo + frac*(hi-lo)
					pts = append(pts, makePt(x1, trackRank), makePt(x2, trackRank))
				}
				if step < len(ch.nodes)-2 {
					pts = append(pts, makePt(v.crossPos, v.rankPos))
				}
			}
			pts = append(pts, botPort)
			pts = simplifyOrthoDensePoints(pts)
		}

		if ch.reversed {
			slices.Reverse(pts)
		}
		e.Points = pts
		e.IsCurve = isCurve
		if e.Label != nil {
			e.Label.Position = label.InsideMiddleCenter
			e.LabelPercentage = 0.5
		}
	}
}

func simplifyOrthoDensePoints(pts []*geo.Point) []*geo.Point {
	const eps = 1e-3
	if len(pts) <= 2 {
		return pts
	}
	dedup := make([]*geo.Point, 0, len(pts))
	for _, p := range pts {
		if len(dedup) == 0 || math.Abs(p.X-dedup[len(dedup)-1].X) > eps || math.Abs(p.Y-dedup[len(dedup)-1].Y) > eps {
			dedup = append(dedup, p)
		}
	}
	if len(dedup) <= 2 {
		return dedup
	}
	out := []*geo.Point{dedup[0]}
	for i := 1; i < len(dedup)-1; i++ {
		a, b, c := out[len(out)-1], dedup[i], dedup[i+1]
		if (math.Abs(a.X-b.X) < eps && math.Abs(b.X-c.X) < eps) ||
			(math.Abs(a.Y-b.Y) < eps && math.Abs(b.Y-c.Y) < eps) {
			continue
		}
		out = append(out, b)
	}
	out = append(out, dedup[len(dedup)-1])
	return out
}
