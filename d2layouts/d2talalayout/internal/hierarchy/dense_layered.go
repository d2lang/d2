package hierarchy

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// DenseRouteStyle selects how the layered engine routes inter-rank edges.
type DenseRouteStyle int

const (
	DenseRouteSpline DenseRouteStyle = iota
	DenseRouteOrtho
)

// DenseLayeredOptions configures the Sugiyama layered layout engine.
type DenseLayeredOptions struct {
	RouteStyle DenseRouteStyle
	NodeGap    float64
	RankGap    float64
}

// DenseLayoutStats summarizes quality diagnostics of a dense layered layout.
type DenseLayoutStats struct {
	Crossings int64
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

const denseDummyCrossSize = 16.0

// LayoutDenseDirected runs a deterministic, linear-memory Sugiyama layered
// pipeline for directed flat or compound graphs:
//  1. Cycle breaking + exact Network Simplex ranking
//  2. Multi-start weighted-median + full-convergence two-sided transpose crossing minimization
//  3. Exact Network Simplex horizontal coordinates (Gansner et al. 1993 §4) with mirror-symmetric averaging
//  4. Straight-when-unobstructed + obstacle-verified smooth C1 funnel spline routing (or 1D ortho channel fallback)
func LayoutDenseDirected(
	ctx context.Context,
	g *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	opts DenseLayeredOptions,
) (bool, error) {
	_, ok, err := LayoutDenseDirectedWithStats(ctx, g, declOrder, opts)
	return ok, err
}

// LayoutDenseDirectedWithStats runs LayoutDenseDirected and returns exact
// Sugiyama crossing diagnostics for post-layout quality comparisons.
func LayoutDenseDirectedWithStats(
	ctx context.Context,
	g *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	opts DenseLayeredOptions,
) (DenseLayoutStats, bool, error) {
	var stats DenseLayoutStats
	if ctx == nil || g == nil {
		return stats, false, nil
	}
	dir := g.Direction(nil)
	if dir == geo.NONE || len(g.Nodes) < 2 || len(g.Edges) == 0 {
		return stats, false, nil
	}
	if err := layoutgraph.Validate(ctx, "LayoutDenseDirected", g); err != nil {
		return stats, false, err
	}
	guard, err := limits.NewWorkGuard(ctx, "DenseLayered", limits.MaxEngineWorkUnits)
	if err != nil {
		return stats, false, err
	}

	if opts.NodeGap <= 0 {
		opts.NodeGap = 48.0
	}
	if opts.RankGap <= 0 {
		opts.RankGap = 68.0
	}

	if len(g.Containers[nil]) != len(g.Nodes) {
		return layoutDenseCompound(ctx, g, declOrder, opts, guard)
	}

	horizontal := dir.IsHorizontal()
	reversedFlow := dir == geo.Top || dir == geo.Left

	orderOf := func(id layoutgraph.EntityID) int {
		if idx, ok := declOrder[id]; ok {
			return idx
		}
		return math.MaxInt
	}

	for _, n := range g.Nodes {
		if n.TopLeft == nil {
			n.TopLeft = geo.NewPoint(0, 0)
		}
	}

	components, journal, err := g.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, guard)
	if err != nil {
		return stats, false, err
	}
	defer journal.Restore()

	compOrder := func(comp *layoutgraph.Graph) (int, layoutgraph.EntityID) {
		bestOrd := math.MaxInt
		var bestID layoutgraph.EntityID
		for _, n := range comp.Nodes {
			if o := orderOf(n.ID); o < bestOrd || (o == bestOrd && (bestID == 0 || n.ID < bestID)) {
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

	placer := directedScopePlacer{g: g, guard: guard, declOrder: declOrder}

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
			return stats, false, err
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
			return stats, false, err
		}
		if !ok || h == nil || h.LevelCount < 2 {
			return stats, false, nil
		}

		compCross, err := layoutDenseComponent(ctx, comp, h, horizontal, reversedFlow, g.RootHierarchyKeyword, opts, guard)
		if err != nil {
			return stats, false, err
		}
		stats.Crossings += compCross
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
		return stats, false, nil
	}

	// Pack disconnected components along the transverse axis.
	const compGap = float64(layoutgraph.NodeGap) * 2
	offset, maxW, maxH := 0.0, 0.0, 0.0
	for _, pc := range placed {
		var dx, dy float64
		if horizontal {
			dx, dy = -pc.tl.X, offset-pc.tl.Y
			offset += pc.h + compGap
			maxW, maxH = max(maxW, pc.w), offset-compGap
		} else {
			dx, dy = offset-pc.tl.X, -pc.tl.Y
			offset += pc.w + compGap
			maxW, maxH = offset-compGap, max(maxH, pc.h)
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
		return stats, false, nil
	}

	if err := guard.Finish(); err != nil {
		return stats, false, err
	}
	return stats, true, nil
}

// buildDenseChains populates levels, allNodes, realToDense, and multi-rank dummy
// chains for a single scope (used by both flat components and compound scopes).
func buildDenseChains(
	nodes []*layoutgraph.Node,
	rankOf func(*layoutgraph.Node) int,
	levelCount int,
	edges []*layoutgraph.Edge,
	resolveEndpoint func(*layoutgraph.Node) *layoutgraph.Node,
	horizontal bool,
) (levels [][]*denseNode, allNodes []*denseNode, realToDense map[*layoutgraph.Node]*denseNode, chains []*denseEdgeChain) {
	levels = make([][]*denseNode, levelCount)
	realToDense = make(map[*layoutgraph.Node]*denseNode, len(nodes))
	addNode := func(dn *denseNode) {
		dn.idx = len(allNodes)
		dn.order = len(levels[dn.level])
		allNodes = append(allNodes, dn)
		levels[dn.level] = append(levels[dn.level], dn)
	}
	for _, n := range nodes {
		cs, rs := n.Width, n.Height
		if horizontal {
			cs, rs = n.Height, n.Width
		}
		dn := &denseNode{real: n, level: rankOf(n), crossSize: cs, rankSize: rs}
		addNode(dn)
		realToDense[n] = dn
	}

	chains = make([]*denseEdgeChain, 0, len(edges))
	for _, e := range edges {
		if e == nil || e.IsLoop() {
			continue
		}
		u := realToDense[resolveEndpoint(e.From)]
		v := realToDense[resolveEndpoint(e.To)]
		if u == nil || v == nil || u == v {
			continue
		}
		if u.level == v.level {
			chains = append(chains, &denseEdgeChain{edge: e, nodes: []*denseNode{u, v}, flat: true})
			continue
		}
		top, bot, rev := u, v, false
		if u.level > v.level {
			top, bot, rev = v, u, true
		}
		chain := make([]*denseNode, 0, bot.level-top.level+1)
		chain = append(chain, top)
		prev := top
		for lvl := top.level + 1; lvl < bot.level; lvl++ {
			d := &denseNode{level: lvl, isDummy: true, crossSize: denseDummyCrossSize}
			addNode(d)
			prev.down = append(prev.down, d)
			d.up = append(d.up, prev)
			chain = append(chain, d)
			prev = d
		}
		prev.down = append(prev.down, bot)
		bot.up = append(bot.up, prev)
		chain = append(chain, bot)
		chains = append(chains, &denseEdgeChain{edge: e, nodes: chain, reversed: rev})
	}
	return levels, allNodes, realToDense, chains
}

// assignDenseRankPositions computes per-rank thicknesses, label/arch/congestion
// rank gaps, rank bands, and gap boundaries along the flow axis.
func assignDenseRankPositions(
	levels [][]*denseNode,
	allNodes []*denseNode,
	chains []*denseEdgeChain,
	baseRankGap float64,
	horizontal bool,
	reversedFlow bool,
	extraGapFn func(r, gapEdgeCount int, baseGap float64) float64,
) (rankBands, gapBounds [][2]float64, totalRankSpan float64) {
	levelCount := len(levels)
	rankThickness := make([]float64, levelCount)
	for r, row := range levels {
		for _, dn := range row {
			rankThickness[r] = max(rankThickness[r], dn.rankSize)
		}
	}

	gapCount := max(0, levelCount-1)
	gapEdges := make([]int, gapCount)
	gapLabelDemand := make([]float64, gapCount)
	gapLabelCount := make([]int, gapCount)
	gapHasFlatArch := make([]bool, gapCount)
	for r := 0; r < gapCount; r++ {
		for _, dn := range levels[r] {
			gapEdges[r] += len(dn.down)
		}
	}
	for _, ch := range chains {
		if ch.flat {
			if d := ch.nodes[0].order - ch.nodes[1].order; d > 1 || d < -1 {
				gIdx := min(ch.nodes[0].level, gapCount-1)
				if gIdx >= 0 {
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
		if midGap := ch.nodes[0].level + (len(ch.nodes)-1)/2; midGap < gapCount {
			gapLabelDemand[midGap] = max(gapLabelDemand[midGap], lRank+28)
			gapLabelCount[midGap]++
		}
	}

	rankGaps := make([]float64, gapCount)
	for r := range rankGaps {
		gap := max(baseRankGap, gapLabelDemand[r])
		if gapLabelCount[r] >= 4 {
			gap = max(gap, gapLabelDemand[r]*2.1+26.0)
		}
		if gapHasFlatArch[r] {
			gap = max(gap, 84.0)
		}
		if extraGapFn != nil {
			gap = max(gap, extraGapFn(r, gapEdges[r], gap))
		}
		rankGaps[r] = gap
	}

	rankBands = make([][2]float64, levelCount)
	cursor := 0.0
	for r := range levels {
		center := cursor + rankThickness[r]/2
		for _, dn := range levels[r] {
			dn.rankPos = center
		}
		rankBands[r] = [2]float64{cursor, cursor + rankThickness[r]}
		cursor += rankThickness[r]
		if r < gapCount {
			cursor += rankGaps[r]
		}
	}
	totalRankSpan = cursor

	if reversedFlow {
		for _, dn := range allNodes {
			dn.rankPos = totalRankSpan - dn.rankPos
		}
		for r := range rankBands {
			rankBands[r] = [2]float64{totalRankSpan - rankBands[r][0], totalRankSpan - rankBands[r][1]}
		}
	}

	gapBounds = make([][2]float64, gapCount)
	for r := range gapBounds {
		gapBounds[r] = [2]float64{rankBands[r][1], rankBands[r+1][0]}
	}
	return rankBands, gapBounds, totalRankSpan
}

func layoutDenseComponent(
	ctx context.Context,
	comp *layoutgraph.Graph,
	h *layoutgraph.Hierarchy,
	horizontal bool,
	reversedFlow bool,
	explicitHierarchy bool,
	opts DenseLayeredOptions,
	guard *limits.WorkGuard,
) (int64, error) {
	lvlsMap := h.Levels()
	levels, allNodes, _, chains := buildDenseChains(
		comp.Nodes,
		func(n *layoutgraph.Node) int { return lvlsMap[n] },
		h.LevelCount,
		comp.Edges,
		func(n *layoutgraph.Node) *layoutgraph.Node { return n },
		horizontal,
	)

	if err := optimizeDenseCrossings(ctx, levels, guard); err != nil {
		return 0, err
	}
	gapCrossings, totalCrossings, _ := countDenseCrossings(levels)

	labeledTotal := 0
	for _, ch := range chains {
		if ch.edge.Label != nil {
			labeledTotal++
		}
	}
	nodeGap := opts.NodeGap
	if labeledTotal >= 6 && labeledTotal*3 >= len(chains) {
		nodeGap = max(nodeGap, 66.0)
	}

	if err := assignDenseCrossCoords(ctx, levels, allNodes, nodeGap, guard); err != nil {
		return 0, err
	}

	portCross := assignDensePorts(chains, opts.RouteStyle == DenseRouteOrtho)
	var orthoTracks []orthoGapPlan
	if opts.RouteStyle == DenseRouteOrtho {
		orthoTracks = planDenseOrthoGaps(levels, chains, portCross)
	}

	rankBands, gapBounds, _ := assignDenseRankPositions(
		levels, allNodes, chains, opts.RankGap, horizontal, reversedFlow,
		func(r, gapEdgeCount int, baseGap float64) float64 {
			if opts.RouteStyle == DenseRouteSpline && gapEdgeCount > 0 && r < len(gapCrossings) && gapCrossings[r] > int64(gapEdgeCount)*3 {
				crossPerEdge := float64(gapCrossings[r]) / float64(gapEdgeCount)
				return opts.RankGap + min(180.0, (crossPerEdge-3.0)*12.0)
			}
			if opts.RouteStyle == DenseRouteOrtho && r < len(orthoTracks) && orthoTracks[r].numTracks > 0 {
				return float64(orthoTracks[r].numTracks+1)*12.0 + 24.0
			}
			return baseGap
		},
	)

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

	routeDenseEdges(levels, chains, portCross, rankBands, gapBounds, orthoTracks, horizontal, reversedFlow, opts.RouteStyle)
	// Only explicit curved hierarchies fit markers to the painted
	// outline at export. Automatic dense layouts keep straight chords.
	if explicitHierarchy && opts.RouteStyle == DenseRouteSpline {
		for _, ch := range chains {
			clearSplineMarkers(ch.edge, comp.Nodes)
		}
	}
	if labeledTotal > 0 {
		deconflictDenseEdgeLabels(comp.Nodes, chains, nil)
	}
	return totalCrossings, nil
}

// --- Crossing Minimization ---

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
			snap[r] = slices.Clone(row)
		}
		return snap
	}
	restore := func(snap [][]*denseNode) {
		for r, row := range snap {
			copy(levels[r], row)
		}
		refreshOrders()
	}

	refreshOrders()
	baseOrder := snapshot()
	revOrder := snapshot()
	for r := range revOrder {
		slices.Reverse(revOrder[r])
	}
	dfsOrder := buildTraversalInitialOrder(levels, true)
	bfsOrder := buildTraversalInitialOrder(levels, false)

	starts := []struct {
		order        [][]*denseNode
		reverseSweep bool
		useMedian    bool
	}{
		{dfsOrder, false, true},
		{baseOrder, false, true},
		{baseOrder, true, true},
		{bfsOrder, false, true},
		{revOrder, false, false},
		{dfsOrder, true, false},
	}

	_, bestCross, bestSpan := countDenseCrossings(levels)
	bestOrder := snapshot()

	for _, st := range starts {
		if err := ctx.Err(); err != nil {
			return err
		}
		restore(st.order)

		_, localBestCross, localBestSpan := countDenseCrossings(levels)
		localBestOrder := snapshot()
		stale := 0

		for pass := 0; pass < 24; pass++ {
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
			if err := transposeDenseRange(levels, 0, sweepDown, 16, guard); err != nil {
				return err
			}

			_, c, span := countDenseCrossings(levels)
			if c < localBestCross || (c == localBestCross && span < localBestSpan) {
				localBestCross, localBestSpan = c, span
				localBestOrder = snapshot()
				stale = 0
				if c == 0 {
					break
				}
			} else if stale++; stale >= 6 {
				break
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

// optimizeAnchoredCrossings preserves anchor-aligned rank 0 while sweeping and
// transposing ranks 1..R-1 so cross-container edges align with upstream columns.
func optimizeAnchoredCrossings(ctx context.Context, levels [][]*denseNode, guard *limits.WorkGuard) error {
	if len(levels) < 2 {
		return nil
	}
	for _, row := range levels {
		for i, dn := range row {
			dn.order = i
		}
	}
	for pass := 0; pass < 8; pass++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := guard.Step(); err != nil {
			return err
		}
		flipTies := pass%2 == 1
		for r := 1; r < len(levels); r++ {
			sortDenseRank(levels[r], true, true, flipTies)
		}
		if err := transposeDenseRange(levels, 1, true, 12, guard); err != nil {
			return err
		}
		for r := len(levels) - 2; r >= 1; r-- {
			sortDenseRank(levels[r], false, true, flipTies)
		}
	}
	for _, row := range levels {
		for i, dn := range row {
			dn.order = i
		}
	}
	return nil
}

func buildTraversalInitialOrder(levels [][]*denseNode, dfs bool) [][]*denseNode {
	out := make([][]*denseNode, len(levels))
	for r, row := range levels {
		out[r] = make([]*denseNode, 0, len(row))
	}
	visited := make(map[*denseNode]bool)
	var visitDFS func(*denseNode)
	visitDFS = func(u *denseNode) {
		if visited[u] {
			return
		}
		visited[u] = true
		out[u.level] = append(out[u.level], u)
		for _, nxt := range u.down {
			visitDFS(nxt)
		}
	}
	var queue []*denseNode
	for r := range levels {
		for _, u := range levels[r] {
			if visited[u] {
				continue
			}
			if dfs {
				visitDFS(u)
				continue
			}
			visited[u] = true
			queue = append(queue[:0], u)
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
	sort.Slice(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score < items[j].score
		}
		if flipTies {
			return items[i].orig > items[j].orig
		}
		return items[i].orig < items[j].orig
	})
	for i, slot := range slots {
		row[slot] = items[i].node
		row[slot].order = slot
	}
}

func transposeDenseRange(levels [][]*denseNode, minRank int, forward bool, maxSweeps int, guard *limits.WorkGuard) error {
	for sweep := 0; sweep < maxSweeps; sweep++ {
		if err := guard.Step(); err != nil {
			return err
		}
		improved := false
		span := len(levels) - minRank
		for step := 0; step < span; step++ {
			r := minRank + step
			if !forward {
				r = len(levels) - 1 - step
			}
			row := levels[r]
			for j := 0; j+1 < len(row); j++ {
				u, v := row[j], row[j+1]
				beforeC, afterC, beforeSpan, afterSpan := localSwapDelta(u, v)
				if afterC < beforeC || (afterC == beforeC && afterSpan < beforeSpan) {
					row[j], row[j+1] = v, u
					v.order, u.order = j, j+1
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

func localSwapDelta(u, v *denseNode) (beforeC, afterC, beforeSpan, afterSpan int) {
	posU, posV := u.order, v.order
	for _, a := range u.up {
		for _, b := range v.up {
			if a.order > b.order {
				beforeC++
			} else if a.order < b.order {
				afterC++
			}
		}
	}
	for _, a := range u.down {
		for _, b := range v.down {
			if a.order > b.order {
				beforeC++
			} else if a.order < b.order {
				afterC++
			}
		}
	}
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

// countDenseCrossings counts exact inter-rank crossings per gap, total crossings,
// and total order-index edge span via a Fenwick tree in O(E log V).
func countDenseCrossings(levels [][]*denseNode) (perGap []int64, totalC, totalSpan int64) {
	if len(levels) < 2 {
		return nil, 0, 0
	}
	perGap = make([]int64, len(levels)-1)
	for r := 0; r < len(levels)-1; r++ {
		row := levels[r]
		nextLen := len(levels[r+1])
		if len(row) == 0 || nextLen == 0 {
			continue
		}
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
				if d := u.order - v.order; d >= 0 {
					totalSpan += int64(d)
				} else {
					totalSpan -= int64(d)
				}
			}
			xsort.Ordered(downOrders)
			for _, pos := range downOrders {
				c := int64(seen - query(pos))
				perGap[r] += c
				totalC += c
			}
			for _, pos := range downOrders {
				add(pos)
				seen++
			}
		}
	}
	return perGap, totalC, totalSpan
}

// --- Network Simplex Cross-Axis Coordinate Assignment ---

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

	type segKey struct{ u, v int }
	segWeights := make(map[segKey]int64)
	var segOrder []segKey
	for _, u := range allNodes {
		for _, v := range u.down {
			k := segKey{u: u.idx, v: v.idx}
			w := int64(1)
			if u.isDummy && v.isDummy {
				w = 8
			} else if u.isDummy || v.isDummy {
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

	solveBalanceLP := func(reversed bool) ([]int64, error) {
		var edges []rankEdge
		nextID := layoutgraph.EntityID(1)
		initialX := make([]int64, totalN)
		for _, row := range levels {
			cur := int64(0)
			if !reversed {
				for i, dn := range row {
					if i > 0 {
						sep := sepBetween(row[i-1], dn)
						cur += sep
						edges = append(edges, rankEdge{from: row[i-1].idx, to: dn.idx, minSpan: sep, id: nextID})
						nextID++
					}
					initialX[dn.idx] = cur
				}
			} else {
				for i := len(row) - 1; i >= 0; i-- {
					dn := row[i]
					if i+1 < len(row) {
						sep := sepBetween(dn, row[i+1])
						cur += sep
						edges = append(edges, rankEdge{from: row[i+1].idx, to: dn.idx, minSpan: sep, id: nextID})
						nextID++
					}
					initialX[dn.idx] = cur
				}
			}
		}
		for i, k := range segOrder {
			aux := baseN + i
			w := segWeights[k]
			initialX[aux] = min(initialX[k.u], initialX[k.v])
			edges = append(edges,
				rankEdge{from: aux, to: k.u, weight: w, id: nextID},
				rankEdge{from: aux, to: k.v, weight: w, id: nextID + 1},
			)
			nextID += 2
		}
		sort.Slice(edges, func(i, j int) bool {
			if edges[i].from != edges[j].from {
				return edges[i].from < edges[j].from
			}
			return edges[i].id < edges[j].id
		})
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
			return nil, err
		}
		solved, _, _, err := problem.solve(initialX, optGuard, false)
		if err != nil {
			return nil, err
		}
		if err := optGuard.Finish(); err != nil {
			return nil, err
		}
		return solved, nil
	}

	solvedL, err := solveBalanceLP(false)
	if err != nil {
		return err
	}
	if len(allNodes) <= 400 {
		// Average left-biased and mirror right-biased exact L1 optima: feasible,
		// globally L1-optimal by convexity, and exact mirror-symmetric on trees.
		solvedR, err := solveBalanceLP(true)
		if err != nil {
			return err
		}
		maxR := int64(math.MinInt64)
		for _, dn := range allNodes {
			maxR = max(maxR, solvedR[dn.idx])
		}
		for _, dn := range allNodes {
			dn.crossPos = (float64(solvedL[dn.idx]) + float64(maxR-solvedR[dn.idx])) / 2.0
		}
	} else {
		for _, dn := range allNodes {
			dn.crossPos = float64(solvedL[dn.idx])
		}
	}

	// L1-optimal median-interval centering polish for symmetric even-degree nodes.
	type wpos struct{ pos, w float64 }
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
				if dn.isDummy {
					continue
				}
				neigh = neigh[:0]
				totalW := 0.0
				addNeigh := func(list []*denseNode) {
					for _, nb := range list {
						w := 1.0
						if nb.isDummy {
							w = 2.0
						}
						neigh = append(neigh, wpos{pos: nb.crossPos, w: w})
						totalW += w
					}
				}
				addNeigh(dn.up)
				addNeigh(dn.down)
				if len(neigh) == 0 {
					continue
				}
				sort.Slice(neigh, func(i, j int) bool { return neigh[i].pos < neigh[j].pos })
				half, acc := totalW/2, 0.0
				mLo, mHi := neigh[0].pos, neigh[len(neigh)-1].pos
				foundLo := false
				for _, wp := range neigh {
					acc += wp.w
					if !foundLo && acc >= half-1e-9 {
						mLo, foundLo = wp.pos, true
					}
					if acc > half+1e-9 {
						mHi = wp.pos
						break
					}
				}
				target := math.Round((mLo + mHi) / 2)
				if idx > 0 {
					target = max(target, row[idx-1].crossPos+float64(sepBetween(row[idx-1], dn)))
				}
				if idx+1 < len(row) {
					target = min(target, row[idx+1].crossPos-float64(sepBetween(dn, row[idx+1])))
				}
				dn.crossPos = target
			}
		}
	}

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

// --- Port Spreading & 1D Orthogonal Fallback ---

type edgePortPair struct {
	topCross float64
	botCross float64
}

func spreadFacePortFraction(i, n int, isTop, staggerOrtho bool) float64 {
	if n <= 1 {
		return 0.5
	}
	var margin float64
	if staggerOrtho {
		if isTop {
			margin = max(0.12, 0.5-0.24*float64(n-1))
		} else {
			margin = max(0.24, 0.5-0.11*float64(n-1))
		}
	} else {
		margin = max(0.14, 0.5-0.22*float64(n-1))
	}
	return margin + (1.0-2*margin)*float64(i)/float64(n-1)
}

func assignDensePorts(chains []*denseEdgeChain, staggerOrtho bool) map[*denseEdgeChain]edgePortPair {
	type stub struct {
		chain               *denseEdgeChain
		peerCross, farCross float64
		slot                int
		isTopEnd            bool
	}
	type faceKey struct {
		node *denseNode
		top  bool
	}
	byFace := make(map[faceKey][]stub)
	for i, ch := range chains {
		if ch.flat || ch.edge.HasTableColumn() {
			continue
		}
		top, bot := ch.nodes[0], ch.nodes[len(ch.nodes)-1]
		byFace[faceKey{top, true}] = append(byFace[faceKey{top, true}], stub{
			chain: ch, peerCross: ch.nodes[1].crossPos, farCross: bot.crossPos, slot: i, isTopEnd: true,
		})
		byFace[faceKey{bot, false}] = append(byFace[faceKey{bot, false}], stub{
			chain: ch, peerCross: ch.nodes[len(ch.nodes)-2].crossPos, farCross: top.crossPos, slot: i, isTopEnd: false,
		})
	}
	out := make(map[*denseEdgeChain]edgePortPair, len(chains))
	for key, stubs := range byFace {
		sort.Slice(stubs, func(i, j int) bool {
			if stubs[i].peerCross != stubs[j].peerCross {
				return stubs[i].peerCross < stubs[j].peerCross
			}
			if stubs[i].farCross != stubs[j].farCross {
				return stubs[i].farCross < stubs[j].farCross
			}
			// Parallel cubics bow out in chain order. Give their
			// ports that same order, including opposing arrows.
			if !staggerOrtho {
				return stubs[i].slot < stubs[j].slot
			}
			return stubs[i].chain.edge.ID < stubs[j].chain.edge.ID
		})
		span := key.node.crossSize
		for i, st := range stubs {
			pos := key.node.crossPos - span/2 + spreadFacePortFraction(i, len(stubs), key.top, staggerOrtho)*span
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

func planDenseOrthoGaps(levels [][]*denseNode, chains []*denseEdgeChain, portCross map[*denseEdgeChain]edgePortPair) []orthoGapPlan {
	gaps := make([]orthoGapPlan, max(0, len(levels)-1))
	type segItem struct {
		chain    *denseEdgeChain
		step     int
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
			byGap[u.level] = append(byGap[u.level], segItem{
				chain: ch, step: step, lo: min(x1, x2), hi: max(x1, x2), dirRight: x2 > x1,
			})
		}
	}

	const margin = 6.0
	for r, items := range byGap {
		plan := orthoGapPlan{segTrack: make(map[struct {
			chain *denseEdgeChain
			step  int
		}]int, len(items))}
		sort.Slice(items, func(i, j int) bool {
			if items[i].dirRight != items[j].dirRight {
				return items[i].dirRight
			}
			if items[i].lo != items[j].lo {
				return items[i].lo < items[j].lo
			}
			return items[i].hi < items[j].hi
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
			tracks[placed] = append(tracks[placed], interval{it.lo, it.hi})
			plan.segTrack[struct {
				chain *denseEdgeChain
				step  int
			}{it.chain, it.step}] = placed
		}
		plan.numTracks = len(tracks)
		gaps[r] = plan
	}
	return gaps
}

// --- Shared Obstacle, Funnel, and Smooth Natural-Boundary Spline Toolkit ---

type cuPt struct{ c, u float64 }

type cuPortal struct{ u, lo, hi float64 }

type obsBox struct {
	node        *layoutgraph.Node
	isContainer bool
	cLo, cHi    float64
	uLo, uHi    float64
}

func makeObsBox(n *layoutgraph.Node, horizontal bool, flowSign float64) obsBox {
	var cLo, cHi, rLo, rHi float64
	if horizontal {
		cLo, cHi = n.TopLeft.Y, n.TopLeft.Y+n.Height
		rLo, rHi = n.TopLeft.X, n.TopLeft.X+n.Width
	} else {
		cLo, cHi = n.TopLeft.X, n.TopLeft.X+n.Width
		rLo, rHi = n.TopLeft.Y, n.TopLeft.Y+n.Height
	}
	uLo, uHi := flowSign*rLo, flowSign*rHi
	if uLo > uHi {
		uLo, uHi = uHi, uLo
	}
	return obsBox{node: n, isContainer: n.IsContainer(), cLo: cLo, cHi: cHi, uLo: uLo, uHi: uHi}
}

// ClipToNodeShape moves a nominal port to the outline facing its
// neighboring route point. It also accounts for 3D and stacked shapes.
func ClipToNodeShape(n *layoutgraph.Node, borderPt, peer *geo.Point) *geo.Point {
	if n == nil || n.Shape == nil || borderPt == nil || peer == nil {
		return borderPt
	}
	front := clipToFace(n, borderPt, peer)
	dx, dy := n.ModifierElementAdjustments()
	if dx == 0 && dy == 0 {
		return front
	}
	// A 3D or stacked shape is painted again, up and to the right. On these
	// two sides the arrow ends where it meets the first of the outlines. The
	// dense layout rounds positions, so allow a pixel.
	tl := *n.TopLeft
	top := math.Abs(borderPt.Y-tl.Y) < 1 && borderPt.X > tl.X+dx
	if !top && (math.Abs(borderPt.X-tl.X-n.Width) >= 1 || borderPt.Y >= tl.Y+n.Height-dy) {
		return front
	}
	raised := *borderPt
	if top {
		raised.Y -= dy
	} else {
		raised.X += dx
	}
	n.TopLeft.X, n.TopLeft.Y = tl.X+dx, tl.Y-dy
	back := clipToFace(n, &raised, peer)
	*n.TopLeft = tl
	if top && back.Y < front.Y || !top && back.X > front.X {
		return back
	}
	return front
}

func clipToFace(n *layoutgraph.Node, borderPt, peer *geo.Point) *geo.Point {
	prev := peer
	if n.TopLeft != nil && n.Width > 0 && n.Height > 0 &&
		peer.X > n.TopLeft.X && peer.X < n.TopLeft.X+n.Width &&
		peer.Y > n.TopLeft.Y && peer.Y < n.TopLeft.Y+n.Height {
		// peer lies inside n's bounding box; reflect it across borderPt so
		// TraceToShapeBorder fires an inward ray from outside the box.
		dx, dy := borderPt.X-peer.X, borderPt.Y-peer.Y
		if math.Abs(dx) > 1e-6 || math.Abs(dy) > 1e-6 {
			prev = geo.NewPoint(borderPt.X+dx, borderPt.Y+dy)
		}
	}
	// The TALA policy wrapper hides D2's optimized outline tracer.
	// Ranked diagrams may test many ports on the same curved face.
	// Trace the actual painted shape without allocating its perimeter.
	var outline shape.Shape = n.Shape
	if n.Graph != nil && n.Graph.RootHierarchyKeyword {
		outline = n.Shape.Shape
	}
	if traced := shape.TraceToShapeBorder(outline, borderPt, prev); traced != nil {
		// The tracer rounds the outline hit to a pixel. Keep a ranked
		// shaft exactly horizontal or vertical so other wires can tap it.
		if n.Graph != nil && n.Graph.RootHierarchyKeyword && traced != borderPt {
			if borderPt.X == prev.X && math.Abs(traced.X-prev.X) <= .5 {
				traced.X = prev.X
			}
			if borderPt.Y == prev.Y && math.Abs(traced.Y-prev.Y) <= .5 {
				traced.Y = prev.Y
			}
		}
		return traced
	}
	return borderPt
}

func routeDenseTableColumnEdge(e *layoutgraph.Edge, slot int, style DenseRouteStyle) ([]*geo.Point, bool, bool) {
	if e == nil || !e.HasTableColumn() || e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil {
		return nil, false, false
	}
	src, dst := e.From, e.To
	srcLeft, srcRight := src.TopLeft.X, src.TopLeft.X+src.Width
	dstLeft, dstRight := dst.TopLeft.X, dst.TopLeft.X+dst.Width

	sameSide := false
	srcSide, dstSide := geo.Right, geo.Left
	if dstLeft >= srcRight-1 {
		srcSide, dstSide = geo.Right, geo.Left
	} else if srcLeft >= dstRight-1 {
		srcSide, dstSide = geo.Left, geo.Right
	} else {
		sameSide = true
		srcSide, dstSide = geo.Right, geo.Right
	}

	endpointPort := func(n *layoutgraph.Node, colIdx *int, side geo.Orientation) (*geo.Point, bool) {
		if colIdx != nil {
			if pt, ok := nodeshape.TableColumnPortValue(n.Shape, side, *colIdx); ok {
				return geo.NewPoint(pt.X, pt.Y), true
			}
			return nil, false
		}
		x := n.TopLeft.X
		if side == geo.Right {
			x = n.TopLeft.X + n.Width
		}
		cy := n.TopLeft.Y + n.Height/2
		return ClipToNodeShape(n, geo.NewPoint(x, cy), geo.NewPoint(n.TopLeft.X+n.Width/2, cy)), true
	}

	p0, ok := endpointPort(src, e.FromTableColumnIndex, srcSide)
	if !ok {
		return nil, false, false
	}
	p1, ok := endpointPort(dst, e.ToTableColumnIndex, dstSide)
	if !ok {
		return nil, false, false
	}

	if sameSide {
		outX := math.Round(max(srcRight, dstRight) + 32.0 + float64(slot)*14.0)
		if style == DenseRouteOrtho {
			return simplifyOrthoDensePoints([]*geo.Point{p0, geo.NewPoint(outX, p0.Y), geo.NewPoint(outX, p1.Y), p1}), false, true
		}
		y0, y1 := p0.Y, p1.Y
		if math.Abs(y0-y1) < 1.0 {
			y0 -= 6.0
			y1 += 6.0
		}
		return []*geo.Point{p0, geo.NewPoint(outX, y0), geo.NewPoint(outX, y1), p1}, true, true
	}

	if style == DenseRouteOrtho {
		midX := math.Round((p0.X + p1.X) / 2)
		return simplifyOrthoDensePoints([]*geo.Point{p0, geo.NewPoint(midX, p0.Y), geo.NewPoint(midX, p1.Y), p1}), false, true
	}
	gap := math.Abs(p1.X - p0.X)
	handle := max(18.0, gap*0.42)
	dir0 := 1.0
	if srcSide == geo.Left {
		dir0 = -1.0
	}
	dir1 := 1.0
	if dstSide == geo.Left {
		dir1 = -1.0
	}
	offY := float64(slot) * 10.0
	c1 := geo.NewPoint(math.Round((p0.X+dir0*handle)*10)/10, math.Round((p0.Y+offY)*10)/10)
	c2 := geo.NewPoint(math.Round((p1.X+dir1*handle)*10)/10, math.Round((p1.Y+offY)*10)/10)
	pts, isCurve := sanitizeDenseCubic([]*geo.Point{p0, c1, c2, p1})
	return pts, isCurve, true
}

func sanitizeDenseCubic(pts []*geo.Point) ([]*geo.Point, bool) {
	if len(pts) < 2 {
		return pts, false
	}
	hasZeroSeg := false
	for i := 0; i+1 < len(pts); i++ {
		if math.Hypot(pts[i+1].X-pts[i].X, pts[i+1].Y-pts[i].Y) < 1e-3 {
			hasZeroSeg = true
			break
		}
	}
	if !hasZeroSeg {
		return pts, (len(pts)-1)%3 == 0 && len(pts) >= 4
	}
	p0, pLast := pts[0], pts[len(pts)-1]
	if math.Hypot(pLast.X-p0.X, pLast.Y-p0.Y) >= 1e-3 {
		return []*geo.Point{
			p0,
			geo.NewPoint(p0.X+(pLast.X-p0.X)/3, p0.Y+(pLast.Y-p0.Y)/3),
			geo.NewPoint(p0.X+2*(pLast.X-p0.X)/3, p0.Y+2*(pLast.Y-p0.Y)/3),
			pLast,
		}, true
	}
	return []*geo.Point{p0, pLast}, false
}

func naturalBoundarySlope(m, neighborSlope float64) float64 {
	if math.Abs(m) < 1e-9 {
		return 0
	}
	s := (3.0*m - neighborSlope) / 2.0
	if m > 0 {
		return min(max(s, 0.0), 1.05*m)
	}
	return max(min(s, 0.0), 1.05*m)
}

func firstHitObs(
	a, b cuPt,
	boxes []obsBox,
	src, dst *layoutgraph.Node,
	isAnc func(anc, desc *layoutgraph.Node) bool,
	margin float64,
) (obsBox, bool) {
	loC, hiC := min(a.c, b.c), max(a.c, b.c)
	loU, hiU := min(a.u, b.u), max(a.u, b.u)
	found := false
	var best obsBox
	for _, ob := range boxes {
		if ob.node == src || ob.node == dst {
			continue
		}
		if ob.isContainer && isAnc != nil && (isAnc(ob.node, src) || isAnc(ob.node, dst)) {
			continue
		}
		if hiC < ob.cLo-margin || loC > ob.cHi+margin || hiU < ob.uLo-margin || loU > ob.uHi+margin {
			continue
		}
		if segHitsBoxCU(a, b, ob.cLo-margin, ob.cHi+margin, ob.uLo-margin, ob.uHi+margin) {
			if !found || ob.uLo < best.uLo {
				best, found = ob, true
			}
		}
	}
	return best, found
}

func cubicClearsObs(
	p0, c1, c2, p3 cuPt,
	boxes []obsBox,
	src, dst *layoutgraph.Node,
	isAnc func(anc, desc *layoutgraph.Node) bool,
	margin float64,
) bool {
	const steps = 14
	hCLo := min(min(p0.c, c1.c), min(c2.c, p3.c))
	hCHi := max(max(p0.c, c1.c), max(c2.c, p3.c))
	hULo := min(min(p0.u, c1.u), min(c2.u, p3.u))
	hUHi := max(max(p0.u, c1.u), max(c2.u, p3.u))

	var nearby []obsBox
	for _, ob := range boxes {
		if ob.node == src || ob.node == dst {
			continue
		}
		if ob.isContainer && isAnc != nil && (isAnc(ob.node, src) || isAnc(ob.node, dst)) {
			continue
		}
		if hCHi < ob.cLo-margin || hCLo > ob.cHi+margin || hUHi < ob.uLo-margin || hULo > ob.uHi+margin {
			continue
		}
		nearby = append(nearby, ob)
	}
	if len(nearby) == 0 {
		return true
	}
	prev := p0
	for s := 1; s <= steps; s++ {
		t := float64(s) / float64(steps)
		mt := 1.0 - t
		mt2, t2 := mt*mt, t*t
		cur := cuPt{
			c: mt2*mt*p0.c + 3*mt2*t*c1.c + 3*mt*t2*c2.c + t2*t*p3.c,
			u: mt2*mt*p0.u + 3*mt2*t*c1.u + 3*mt*t2*c2.u + t2*t*p3.u,
		}
		for _, ob := range nearby {
			if segHitsBoxCU(prev, cur, ob.cLo-margin, ob.cHi+margin, ob.uLo-margin, ob.uHi+margin) {
				return false
			}
		}
		prev = cur
	}
	return true
}

func rankBandClearancePortal(
	node *layoutgraph.Node,
	portCross, bandU float64,
	boxes []obsBox,
	isExit bool,
	startU, endU float64,
) (cuPortal, bool) {
	const obsPad = 12.0
	if isExit {
		if bandU <= startU+1.5 || bandU >= endU-1.5 {
			return cuPortal{}, false
		}
	} else {
		if bandU >= endU-1.5 || bandU <= startU+1.5 {
			return cuPortal{}, false
		}
	}
	pLo, pHi := -1e6, 1e6
	for _, ob := range boxes {
		if ob.node == node {
			continue
		}
		if isExit && ob.uHi <= startU+1.0 {
			continue
		}
		if !isExit && ob.uLo >= endU-1.0 {
			continue
		}
		if ob.cHi <= portCross {
			pLo = max(pLo, ob.cHi+obsPad)
		} else if ob.cLo >= portCross {
			pHi = min(pHi, ob.cLo-obsPad)
		}
	}
	if pLo <= -1e5 && pHi >= 1e5 {
		return cuPortal{}, false
	}
	return cuPortal{u: bandU, lo: min(pLo, portCross), hi: max(pHi, portCross)}, true
}

func normalizePortals(in []cuPortal, preferLater bool) []cuPortal {
	sort.Slice(in, func(i, j int) bool { return in[i].u < in[j].u })
	out := make([]cuPortal, 0, len(in))
	for _, pr := range in {
		if len(out) > 0 && pr.u <= out[len(out)-1].u+1.0 {
			prev := &out[len(out)-1]
			nLo, nHi := max(prev.lo, pr.lo), min(prev.hi, pr.hi)
			if nLo <= nHi {
				prev.lo, prev.hi = nLo, nHi
			} else if preferLater {
				prev.lo, prev.hi = pr.lo, pr.hi
			}
			continue
		}
		out = append(out, pr)
	}
	return out
}

type detourSideKey struct {
	node  *layoutgraph.Node
	right bool
}

// detourAroundObstacles iteratively inserts clearance portals around any box
// hit by a funnel segment so diagonal edges never slice across unrelated boxes.
func detourAroundObstacles(
	start, end cuPt,
	portals []cuPortal,
	boxes []obsBox,
	src, dst *layoutgraph.Node,
	isAnc func(anc, desc *layoutgraph.Node) bool,
	detourSideUsed map[detourSideKey]int,
) []cuPt {
	const obsPad = 12.0
	filtered := normalizePortals(portals, false)
	verts := funnelShortestPath(start, end, filtered)
	for iter := 0; iter < 4; iter++ {
		var hitObs obsBox
		var hitA, hitB cuPt
		foundHit := false
		for k := 0; k+1 < len(verts); k++ {
			if ob, hit := firstHitObs(verts[k], verts[k+1], boxes, src, dst, isAnc, 5.0); hit {
				hitObs, hitA, hitB, foundHit = ob, verts[k], verts[k+1], true
				break
			}
		}
		if !foundHit {
			break
		}
		leftC, rightC := hitObs.cLo-obsPad, hitObs.cHi+obsPad
		for expand := 0; expand < 4; expand++ {
			changed := false
			for _, other := range boxes {
				if other.node == src || other.node == dst {
					continue
				}
				if other.isContainer && isAnc != nil && (isAnc(other.node, src) || isAnc(other.node, dst)) {
					continue
				}
				if other.uHi < hitObs.uLo-5.0 || other.uLo > hitObs.uHi+5.0 {
					continue
				}
				if leftC >= other.cLo-obsPad+1.0 && leftC <= other.cHi+obsPad-1.0 {
					leftC, changed = other.cLo-obsPad, true
				}
				if rightC >= other.cLo-obsPad+1.0 && rightC <= other.cHi+obsPad-1.0 {
					rightC, changed = other.cHi+obsPad, true
				}
			}
			if !changed {
				break
			}
		}
		midU := (hitObs.uLo + hitObs.uHi) / 2.0
		segC := (hitA.c + hitB.c) / 2.0
		if duSeg := hitB.u - hitA.u; duSeg > 1e-6 {
			segC = hitA.c + min(max((midU-hitA.u)/duSeg, 0.0), 1.0)*(hitB.c-hitA.c)
		}
		goRight := math.Abs(rightC-segC) < math.Abs(leftC-segC)
		lane := 0.0
		if detourSideUsed != nil {
			dk := detourSideKey{node: hitObs.node, right: goRight}
			slot := detourSideUsed[dk]
			detourSideUsed[dk] = slot + 1
			lane = float64(slot) * 10.0
		}
		u0 := min(max(hitObs.uLo-2.0, start.u+2.0), end.u-2.0)
		u1 := min(max(hitObs.uHi+2.0, start.u+2.0), end.u-2.0)
		var pLo, pHi float64
		if goRight {
			pLo, pHi = rightC+lane, rightC+lane+140.0
		} else {
			pHi, pLo = leftC-lane, leftC-lane-140.0
		}
		kept := filtered[:0]
		for _, pr := range filtered {
			if pr.u >= u0-2.0 && pr.u <= u1+2.0 && pr.lo < hitObs.cHi+obsPad && pr.hi > hitObs.cLo-obsPad {
				continue
			}
			kept = append(kept, pr)
		}
		kept = append(kept, cuPortal{u: u0, lo: pLo, hi: pHi})
		if u1 > u0+2.0 {
			kept = append(kept, cuPortal{u: u1, lo: pLo, hi: pHi})
		}
		filtered = normalizePortals(kept, true)
		verts = funnelShortestPath(start, end, filtered)
	}
	return verts
}

// Keep arrowheads off the box without moving ports or adding bends.
// On a shared fan the unmarked ends have to turn as well, or the
// straight shafts can cut across neighboring arrows.
func clearSplineMarkers(e *layoutgraph.Edge, nodes []*layoutgraph.Node) {
	pts := e.Points
	src, dst := e.HasSourceArrow(), e.HasTargetArrow()
	if !e.IsCurve || len(pts) < 4 || !src && !dst {
		return
	}
	steer := func(n *layoutgraph.Node, head layoutgraph.Arrowhead, marked bool, i, step int) {
		if n == nil || n.Shape == nil || !n.Shape.IsRectangular() || n.TopLeft == nil {
			return
		}
		p, q := pts[i], pts[i+step]
		x, y := p.X-n.TopLeft.X, p.Y-n.TopLeft.Y
		if y < -1 || x > n.Width+1 {
			// The raised face of a 3D or stacked shape.
			dx, dy := n.ModifierElementAdjustments()
			x, y = x-dx, y+dy
		}
		vertical := min(math.Abs(x), math.Abs(x-n.Width))
		horizontal := min(math.Abs(y), math.Abs(y-n.Height))
		// Allow a pixel for ports rounded to the box face.
		if min(vertical, horizontal) > 1 {
			return
		}

		// In face coordinates the nearer wing lies run*|normal| -
		// rise*|tangent| outside the box (up to normalization).
		tangent, normal := q.X-p.X, q.Y-p.Y
		if vertical < horizontal {
			tangent, normal = normal, tangent
		}
		run, h := e.MarkerSize(head)
		rise := h / 2
		if normal == 0 || run == 0 || rise == 0 {
			return
		}
		// Only a large marker near a corner can reach the next
		// box on its rank. Skip the obstacle scan on normal arrows.
		margin := max(vertical, horizontal) + layoutgraph.NodeGap - 2
		limit, over := 0., false
		if marked && run*run+rise*rise > margin*margin {
			limit = splineMarkerRoom(nodes, n, p, vertical < horizontal, tangent, normal)
			over = run*math.Abs(tangent)+rise*math.Abs(normal) > limit*math.Hypot(tangent, normal)
		}
		if !over && math.Abs(tangent)*rise <= math.Abs(normal)*run {
			return
		}

		// Bound the handle by the marker and allow a pixel for rounding.
		// An untrimmed shaft can turn through 45 degrees in this space.
		rise++
		if !marked {
			run = rise
		}
		slope := run / rise
		if over {
			// run*slope + rise bounds the wing's projection along the face.
			slope = min(slope, max(0, (limit-rise)/run))
		}
		normal = math.Copysign(min(math.Abs(normal), rise), normal)
		tangent = math.Copysign(math.Abs(normal)*slope, tangent)
		if vertical < horizontal {
			tangent, normal = normal, tangent
		}
		q.X, q.Y = p.X+tangent, p.Y+normal

		// On a multi-span curve, shorten the opposite handle by a third
		// to keep the preceding bend from swinging across the fan. Retain
		// its tangent at the join. A single cubic has two independent ports.
		if len(pts) > 4 {
			a, b := pts[i+2*step], pts[i+3*step]
			a.X = b.X + (a.X-b.X)*(2.0/3)
			a.Y = b.Y + (a.Y-b.Y)*(2.0/3)
		}
	}
	from, to := e.SourceArrowhead, e.TargetArrowhead
	if !src {
		from = to
	}
	if !dst {
		to = from
	}
	steer(e.From, from, src, 0, 1)
	steer(e.To, to, dst, len(pts)-1, -1)
}

// Measure along the face in the direction of the terminal handle.
// Only siblings extending beyond the face can obstruct the approach.
func splineMarkerRoom(nodes []*layoutgraph.Node, node *layoutgraph.Node, port *geo.Point, vertical bool, tangent, normal float64) float64 {
	limit := math.Inf(1)
	for _, other := range nodes {
		if other == nil || other == node || other.Container != node.Container || other.TopLeft == nil || other.IsInvisible {
			continue
		}
		along, across := other.TopLeft.X-port.X, other.TopLeft.Y-port.Y
		w, h := other.Width, other.Height
		if vertical {
			along, across, w, h = across, along, h, w
		}
		if normal < 0 {
			across = -across - h
		}
		if tangent < 0 {
			along = -along - w
		}
		if along > 0 && across <= 0 && across+h > 0 {
			limit = min(limit, along-2) // allow for the neighboring stroke and rounding
		}
	}
	return limit
}

func straightCubicPoints(topPort, botPort *geo.Point, start, end cuPt, makePt func(cross, rank float64) *geo.Point, flowSign float64) []*geo.Point {
	du, dc := end.u-start.u, end.c-start.c
	return []*geo.Point{
		topPort,
		makePt(start.c+dc/3.0, flowSign*(start.u+du/3.0)),
		makePt(start.c+2.0*dc/3.0, flowSign*(start.u+2.0*du/3.0)),
		botPort,
	}
}

// fitFunnelSpline fits an obstacle-verified C1 spline through verts:
//   - single unobstructed edge => straight collinear cubic (zero spurious bends)
//   - parallel multi-edge => symmetric outward bow
//   - obstructed edge (nSeg >= 2) => Fritsch-Carlson interior slopes + natural boundary slopes
func fitFunnelSpline(
	verts []cuPt,
	topPort, botPort *geo.Point,
	pairSlot, pairTotal int,
	clears func(p0, c1, c2, p3 cuPt) bool,
	requireClear bool,
	makePt func(cross, rank float64) *geo.Point,
	flowSign float64,
) ([]*geo.Point, bool) {
	if len(verts) < 2 {
		return nil, false
	}
	nSeg := len(verts) - 1
	chords := make([]float64, nSeg)
	for k := 0; k < nSeg; k++ {
		du := verts[k+1].u - verts[k].u
		if du <= 1e-6 {
			return nil, false
		}
		chords[k] = (verts[k+1].c - verts[k].c) / du
	}

	if nSeg == 1 {
		p0, p3 := verts[0], verts[1]
		du, dc := p3.u-p0.u, p3.c-p0.c
		if pairTotal > 1 {
			bowMax := (float64(pairSlot) - float64(pairTotal-1)/2.0) * 18.0
			var bestC1, bestC2 cuPt
			for _, f := range [4]float64{1.0, 0.6, 0.3, 0.0} {
				bow := bowMax * f
				c1 := cuPt{c: p0.c + dc/3.0 + bow, u: p0.u + du/3.0}
				c2 := cuPt{c: p0.c + 2.0*dc/3.0 + bow, u: p0.u + 2.0*du/3.0}
				bestC1, bestC2 = c1, c2
				if clears(p0, c1, c2, p3) {
					return []*geo.Point{topPort, makePt(c1.c, flowSign*c1.u), makePt(c2.c, flowSign*c2.u), botPort}, true
				}
			}
			if requireClear {
				return nil, false
			}
			return []*geo.Point{topPort, makePt(bestC1.c, flowSign*bestC1.u), makePt(bestC2.c, flowSign*bestC2.u), botPort}, true
		}
		c1 := cuPt{c: p0.c + dc/3.0, u: p0.u + du/3.0}
		c2 := cuPt{c: p0.c + 2.0*dc/3.0, u: p0.u + 2.0*du/3.0}
		if requireClear && !clears(p0, c1, c2, p3) {
			return nil, false
		}
		return straightCubicPoints(topPort, botPort, p0, p3, makePt, flowSign), true
	}

	slopes := make([]float64, len(verts))
	for k := 1; k < nSeg; k++ {
		m0, m1 := chords[k-1], chords[k]
		if m0*m1 <= 0 {
			slopes[k] = 0
		} else {
			slopes[k] = (2 * m0 * m1) / (m0 + m1)
		}
	}
	slopes[0] = naturalBoundarySlope(chords[0], slopes[1])
	slopes[nSeg] = naturalBoundarySlope(chords[nSeg-1], slopes[nSeg-1])

	scales := [5]float64{1.0, 0.65, 0.35, 0.12, 0.0}
	pts := make([]*geo.Point, 0, 1+3*nSeg)
	pts = append(pts, topPort)
	for k := 0; k < nSeg; k++ {
		p0, p3 := verts[k], verts[k+1]
		du, m := p3.u-p0.u, chords[k]
		var chosenC1, chosenC2 cuPt
		ok := false
		for _, scFactor := range scales {
			s0 := m + (slopes[k]-m)*scFactor
			s1 := m + (slopes[k+1]-m)*scFactor
			c1 := cuPt{c: p0.c + s0*du/3.0, u: p0.u + du/3.0}
			c2 := cuPt{c: p3.c - s1*du/3.0, u: p3.u - du/3.0}
			chosenC1, chosenC2 = c1, c2
			if clears(p0, c1, c2, p3) {
				ok = true
				break
			}
		}
		if requireClear && !ok {
			return nil, false
		}
		pts = append(pts, makePt(chosenC1.c, flowSign*chosenC1.u), makePt(chosenC2.c, flowSign*chosenC2.u))
		if k == nSeg-1 {
			pts = append(pts, botPort)
		} else {
			pts = append(pts, makePt(p3.c, flowSign*p3.u))
		}
	}
	return pts, true
}

// --- Per-Scope Edge Routing ---

type denseSplineContext struct {
	rankBandsU   [][2]float64 // [entryU, exitU] with entryU <= exitU
	rankBoxes    [][]obsBox
	allBoxes     []obsBox
	dummyPortals map[*denseNode][2]float64
	horizontal   bool
	flowSign     float64
}

func buildDenseSplineContext(levels [][]*denseNode, rankBands [][2]float64, horizontal bool, flowSign float64) *denseSplineContext {
	const obsPad = 12.0
	const lanePitch = 10.0

	sc := &denseSplineContext{
		rankBandsU:   make([][2]float64, len(rankBands)),
		rankBoxes:    make([][]obsBox, len(levels)),
		dummyPortals: make(map[*denseNode][2]float64),
		horizontal:   horizontal,
		flowSign:     flowSign,
	}
	for r, rb := range rankBands {
		u0, u1 := flowSign*rb[0], flowSign*rb[1]
		if u0 > u1 {
			u0, u1 = u1, u0
		}
		sc.rankBandsU[r] = [2]float64{u0, u1}
	}

	for r, row := range levels {
		for _, dn := range row {
			if dn.isDummy || dn.real == nil {
				continue
			}
			ob := makeObsBox(dn.real, horizontal, flowSign)
			sc.rankBoxes[r] = append(sc.rankBoxes[r], ob)
			sc.allBoxes = append(sc.allBoxes, ob)
		}

		// Partition contiguous dummy runs into ordered non-overlapping portals.
		for i := 0; i < len(row); {
			if !row[i].isDummy {
				i++
				continue
			}
			j := i
			for j < len(row) && row[j].isDummy {
				j++
			}
			var leftReal, rightReal *denseNode
			if i > 0 {
				leftReal = row[i-1]
			}
			if j < len(row) {
				rightReal = row[j]
			}
			runLen := j - i
			for k := 0; k < runLen; k++ {
				dn := row[i+k]
				pLo := dn.crossPos - 140.0
				if leftReal != nil {
					pLo = leftReal.crossPos + leftReal.crossSize/2 + obsPad + float64(k)*lanePitch
				}
				pHi := dn.crossPos + 140.0
				if rightReal != nil {
					pHi = rightReal.crossPos - rightReal.crossSize/2 - obsPad - float64(runLen-1-k)*lanePitch
				}
				if pLo > pHi {
					pLo, pHi = dn.crossPos, dn.crossPos
				} else {
					pLo = min(pLo, dn.crossPos)
					pHi = max(pHi, dn.crossPos)
				}
				sc.dummyPortals[dn] = [2]float64{pLo, pHi}
			}
			i = j
		}
	}
	return sc
}

func (sc *denseSplineContext) toCU(pt *geo.Point) cuPt {
	if sc.horizontal {
		return cuPt{c: pt.Y, u: sc.flowSign * pt.X}
	}
	return cuPt{c: pt.X, u: sc.flowSign * pt.Y}
}

func (sc *denseSplineContext) routeSmoothSpline(
	ch *denseEdgeChain,
	topPort, botPort *geo.Point,
	pp edgePortPair,
	pairSlot, pairTotal int,
	makePt func(cross, rank float64) *geo.Point,
) ([]*geo.Point, bool) {
	start := sc.toCU(topPort)
	end := sc.toCU(botPort)
	if end.u <= start.u+1.0 {
		return nil, false
	}
	top, bot := ch.nodes[0], ch.nodes[len(ch.nodes)-1]

	// Collect boxes only from ranks spanned by this edge.
	var spanBoxes []obsBox
	for r := top.level; r <= bot.level; r++ {
		spanBoxes = append(spanBoxes, sc.rankBoxes[r]...)
	}

	// Fast path: unobstructed single edge stays razor-sharp straight.
	if pairTotal <= 1 {
		if _, hit := firstHitObs(start, end, spanBoxes, top.real, bot.real, nil, 8.0); !hit {
			return straightCubicPoints(topPort, botPort, start, end, makePt, sc.flowSign), true
		}
	}

	portals := make([]cuPortal, 0, 2*len(ch.nodes))
	if pr, ok := rankBandClearancePortal(top.real, pp.topCross, sc.rankBandsU[top.level][1], sc.rankBoxes[top.level], true, start.u, end.u); ok {
		portals = append(portals, pr)
	}
	for i := 1; i < len(ch.nodes)-1; i++ {
		d := ch.nodes[i]
		bounds := sc.dummyPortals[d]
		u0, u1 := sc.rankBandsU[d.level][0], sc.rankBandsU[d.level][1]
		if u0 > start.u+1.0 && u0 < end.u-1.0 {
			portals = append(portals, cuPortal{u: u0, lo: bounds[0], hi: bounds[1]})
		}
		if u1 > u0+1.0 && u1 > start.u+1.0 && u1 < end.u-1.0 {
			portals = append(portals, cuPortal{u: u1, lo: bounds[0], hi: bounds[1]})
		}
	}
	if pr, ok := rankBandClearancePortal(bot.real, pp.botCross, sc.rankBandsU[bot.level][0], sc.rankBoxes[bot.level], false, start.u, end.u); ok {
		portals = append(portals, pr)
	}

	verts := funnelShortestPath(start, end, portals)
	clears := func(p0, c1, c2, p3 cuPt) bool {
		return cubicClearsObs(p0, c1, c2, p3, spanBoxes, top.real, bot.real, nil, 3.5)
	}
	return fitFunnelSpline(verts, topPort, botPort, pairSlot, pairTotal, clears, true, makePt, sc.flowSign)
}

func routeDenseEdges(
	levels [][]*denseNode,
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
		sign := flowSign
		if !isOutgoingForward {
			sign = -flowSign
		}
		return dn.rankPos + sign*(dn.rankSize/2)
	}
	appendStraightCubic := func(pts []*geo.Point, a, b *geo.Point) []*geo.Point {
		return append(pts,
			geo.NewPoint(a.X+(b.X-a.X)/3, a.Y+(b.Y-a.Y)/3),
			geo.NewPoint(a.X+2*(b.X-a.X)/3, a.Y+2*(b.Y-a.Y)/3),
			b,
		)
	}
	appendGapCubic := func(pts []*geo.Point, a, b *geo.Point, startVert, endVert bool) []*geo.Point {
		t1, f1, t2, f2 := 0.20, 0.34, 0.80, 0.66
		if startVert {
			t1, f1 = 0.0, 0.45
		}
		if endVert {
			t2, f2 = 1.0, 0.55
		}
		dx, dy := b.X-a.X, b.Y-a.Y
		if horizontal {
			return append(pts, geo.NewPoint(a.X+dx*f1, a.Y+dy*t1), geo.NewPoint(a.X+dx*f2, a.Y+dy*t2), b)
		}
		return append(pts, geo.NewPoint(a.X+dx*t1, a.Y+dy*f1), geo.NewPoint(a.X+dx*t2, a.Y+dy*f2), b)
	}

	var splineCtx *denseSplineContext
	if style == DenseRouteSpline {
		splineCtx = buildDenseSplineContext(levels, rankBands, horizontal, flowSign)
	}

	type flatPairKey struct{ a, b int }
	type realPairKey struct{ a, b layoutgraph.EntityID }
	flatAdjTotal := make(map[flatPairKey]int)
	flatAdjSeen := make(map[flatPairKey]int)
	multiPairTotal := make(map[realPairKey]int)
	multiPairSeen := make(map[realPairKey]int)
	for _, ch := range chains {
		if ch.flat {
			u, v := ch.nodes[0], ch.nodes[1]
			if d := u.order - v.order; d >= -1 && d <= 1 {
				flatAdjTotal[flatPairKey{min(u.idx, v.idx), max(u.idx, v.idx)}]++
			}
		} else if top, bot := ch.nodes[0], ch.nodes[len(ch.nodes)-1]; top.real != nil && bot.real != nil {
			multiPairTotal[realPairKey{min(top.real.ID, bot.real.ID), max(top.real.ID, bot.real.ID)}]++
		}
	}

	flatArchIdx := make(map[int]int)
	tablePairSeen := make(map[realPairKey]int)
	for _, ch := range chains {
		e := ch.edge
		if e.HasTableColumn() {
			slot := 0
			if e.From != nil && e.To != nil {
				pk := realPairKey{min(e.From.ID, e.To.ID), max(e.From.ID, e.To.ID)}
				slot = tablePairSeen[pk]
				tablePairSeen[pk] = slot + 1
			}
			if pts, isCurve, ok := routeDenseTableColumnEdge(e, slot, style); ok {
				e.Points = pts
				e.IsCurve = isCurve
				if e.Label != nil {
					e.Label.Position = label.UnlockedMiddle
					e.LabelPercentage = 0.5
				}
				continue
			}
		}
		if ch.flat {
			u, v := ch.nodes[0], ch.nodes[1]
			if d := u.order - v.order; d >= -1 && d <= 1 {
				k := flatPairKey{min(u.idx, v.idx), max(u.idx, v.idx)}
				total, slot := flatAdjTotal[k], flatAdjSeen[k]
				flatAdjSeen[k] = slot + 1
				sign := 1.0
				if u.crossPos > v.crossPos {
					sign = -1.0
				}
				if total <= 1 {
					p0 := makePt(u.crossPos+sign*u.crossSize/2, u.rankPos)
					p1 := makePt(v.crossPos-sign*v.crossSize/2, v.rankPos)
					e.Points = []*geo.Point{ClipToNodeShape(u.real, p0, p1), ClipToNodeShape(v.real, p1, p0)}
					e.IsCurve = false
				} else {
					offset := (float64(slot) - float64(total-1)/2) * 14.0
					midCross := (u.crossPos + v.crossPos) / 2
					p0 := makePt(u.crossPos+sign*u.crossSize/2, u.rankPos+offset*0.45)
					p1 := makePt(v.crossPos-sign*v.crossSize/2, v.rankPos+offset*0.45)
					p0, p1 = ClipToNodeShape(u.real, p0, p1), ClipToNodeShape(v.real, p1, p0)
					c1 := makePt(midCross-(midCross-u.crossPos)*0.25, u.rankPos+offset*1.25)
					c2 := makePt(midCross+(v.crossPos-midCross)*0.25, v.rankPos+offset*1.25)
					e.Points = []*geo.Point{p0, c1, c2, p1}
					e.IsCurve = true
				}
			} else {
				r := u.level
				outForward := r < len(rankBands)-1
				bandEdge, archSign := rankBands[r][1], flowSign
				if !outForward {
					bandEdge, archSign = rankBands[r][0], -flowSign
				}
				slot := flatArchIdx[r]
				flatArchIdx[r] = slot + 1
				archRank := bandEdge + archSign*(22.0+float64(slot%4)*10.0)
				uFace, vFace := faceRank(u, outForward), faceRank(v, outForward)
				p0 := ClipToNodeShape(u.real, makePt(u.crossPos, uFace), makePt(u.crossPos, u.rankPos))
				pEnd := ClipToNodeShape(v.real, makePt(v.crossPos, vFace), makePt(v.crossPos, v.rankPos))
				uExit, vExit := makePt(u.crossPos, bandEdge), makePt(v.crossPos, bandEdge)
				pts := []*geo.Point{p0}
				if math.Abs(uFace-bandEdge) > 1.0 {
					pts = appendStraightCubic(pts, p0, uExit)
				}
				pts = append(pts, makePt(u.crossPos, archRank), makePt(v.crossPos, archRank), vExit)
				if math.Abs(vFace-bandEdge) > 1.0 {
					pts = appendStraightCubic(pts, vExit, pEnd)
				} else {
					pts[len(pts)-1] = pEnd
				}
				e.Points, e.IsCurve = sanitizeDenseCubic(pts)
			}
			if e.Label != nil {
				e.Label.Position = label.UnlockedMiddle
				e.LabelPercentage = 0.5
			}
			continue
		}

		pp := portCross[ch]
		top, bot := ch.nodes[0], ch.nodes[len(ch.nodes)-1]
		topFace, botFace := faceRank(top, true), faceRank(bot, false)
		topPort := ClipToNodeShape(top.real, makePt(pp.topCross, topFace), makePt(pp.topCross, top.rankPos))
		botPort := ClipToNodeShape(bot.real, makePt(pp.botCross, botFace), makePt(pp.botCross, bot.rankPos))

		var pts []*geo.Point
		isCurve := false

		switch style {
		case DenseRouteSpline:
			pairSlot, pairTotal := 0, 1
			if top.real != nil && bot.real != nil {
				pk := realPairKey{min(top.real.ID, bot.real.ID), max(top.real.ID, bot.real.ID)}
				pairTotal, pairSlot = multiPairTotal[pk], multiPairSeen[pk]
				multiPairSeen[pk] = pairSlot + 1
			}
			if smoothPts, ok := splineCtx.routeSmoothSpline(ch, topPort, botPort, pp, pairSlot, pairTotal, makePt); ok {
				pts = smoothPts
			} else {
				// Guaranteed-clear convex-hull rank-band fallback.
				topExit := makePt(pp.topCross, rankBands[top.level][1])
				botEnter := makePt(pp.botCross, rankBands[bot.level][0])
				needTopStub := math.Abs(topFace-rankBands[top.level][1]) > 1.0
				needBotStub := math.Abs(botFace-rankBands[bot.level][0]) > 1.0
				pts = []*geo.Point{topPort}
				cur := topPort
				if needTopStub {
					pts = appendStraightCubic(pts, cur, topExit)
					cur = topExit
				}
				for i := 1; i < len(ch.nodes)-1; i++ {
					d := ch.nodes[i]
					dEnter, dExit := makePt(d.crossPos, rankBands[d.level][0]), makePt(d.crossPos, rankBands[d.level][1])
					pts = appendGapCubic(pts, cur, dEnter, i > 1 || needTopStub, true)
					if math.Abs(rankBands[d.level][1]-rankBands[d.level][0]) > 1.0 {
						pts = appendStraightCubic(pts, dEnter, dExit)
						cur = dExit
					} else {
						cur = dEnter
					}
				}
				dst := botPort
				if needBotStub {
					dst = botEnter
				}
				pts = appendGapCubic(pts, cur, dst, len(ch.nodes) > 2 || needTopStub, needBotStub)
				if needBotStub {
					pts = appendStraightCubic(pts, dst, botPort)
				}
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
				if gapIdx := u.level; math.Abs(x1-x2) >= 1.0 && gapIdx < len(orthoTracks) && orthoTracks[gapIdx].numTracks > 0 {
					gp := orthoTracks[gapIdx]
					tIdx := gp.segTrack[struct {
						chain *denseEdgeChain
						step  int
					}{ch, step}]
					lo, hi := gapBounds[gapIdx][0], gapBounds[gapIdx][1]
					trackRank := lo + float64(tIdx+1)/float64(gp.numTracks+1)*(hi-lo)
					pts = append(pts, makePt(x1, trackRank), makePt(x2, trackRank))
				}
				if step < len(ch.nodes)-2 {
					pts = append(pts, makePt(v.crossPos, v.rankPos))
				}
			}
			pts = simplifyOrthoDensePoints(append(pts, botPort))
		}

		if ch.reversed {
			slices.Reverse(pts)
		}
		e.Points = pts
		e.IsCurve = isCurve
		if e.Label != nil {
			e.Label.Position = label.UnlockedMiddle
			e.LabelPercentage = 0.5
		}
	}
}

type densePairKey struct{ a, b layoutgraph.EntityID }

type denseNodeFaceKey struct {
	n   *layoutgraph.Node
	top bool
}

type denseCrossSpec struct {
	edge               *layoutgraph.Edge
	topN, botN         *layoutgraph.Node
	reversed, sameRank bool
	topCross, botCross float64
}

func denseNodeCenter(n *layoutgraph.Node, horizontal bool) (cross, rank, cSize, rSize float64) {
	if horizontal {
		return n.TopLeft.Y + n.Height/2, n.TopLeft.X + n.Width/2, n.Height, n.Width
	}
	return n.TopLeft.X + n.Width/2, n.TopLeft.Y + n.Height/2, n.Width, n.Height
}

// minTakenPortGap is half the room a gap needs, between two connection ends a
// port must leave room for or between one and a corner of the face, before a
// port goes in it.
const minTakenPortGap = 8.0

// spreadCrossFacePorts orders and spreads cross-edge departure/arrival ports across
// every shared node face and counts parallel multi-edges connecting the same pair.
// taken holds, per face, where connections that keep their own routes end; the
// ports on such a face go in the gaps between those ends.
func spreadCrossFacePorts(specs []denseCrossSpec, horizontal bool, taken map[denseNodeFaceKey][]float64) map[densePairKey]int {
	type stub struct {
		idx       int
		peerCross float64
		edgeID    layoutgraph.EntityID
		topEnd    bool
	}
	byFace := make(map[denseNodeFaceKey][]stub)
	pairTotal := make(map[densePairKey]int, len(specs))
	for i, sp := range specs {
		pairTotal[densePairKey{min(sp.topN.ID, sp.botN.ID), max(sp.topN.ID, sp.botN.ID)}]++
		if sp.sameRank || sp.edge.HasTableColumn() {
			continue
		}
		byFace[denseNodeFaceKey{sp.topN, true}] = append(byFace[denseNodeFaceKey{sp.topN, true}], stub{i, sp.botCross, sp.edge.ID, true})
		byFace[denseNodeFaceKey{sp.botN, false}] = append(byFace[denseNodeFaceKey{sp.botN, false}], stub{i, sp.topCross, sp.edge.ID, false})
	}
	for k, stubs := range byFace {
		sort.Slice(stubs, func(i, j int) bool {
			if stubs[i].peerCross != stubs[j].peerCross {
				return stubs[i].peerCross < stubs[j].peerCross
			}
			return stubs[i].edgeID < stubs[j].edgeID
		})
		cc, _, span, _ := denseNodeCenter(k.n, horizontal)
		for j, st := range stubs {
			pos := cc - span/2 + spreadFacePortFraction(j, len(stubs), k.top, false)*span
			if st.topEnd {
				specs[st.idx].topCross = pos
			} else {
				specs[st.idx].botCross = pos
			}
		}
	}
	if len(taken) == 0 {
		return pairTotal
	}
	// Each port takes the gap its connection's other end points to, as spread
	// above, so that it does not cross the connection it makes room for.
	others := make([][2]float64, len(specs))
	for i, sp := range specs {
		others[i] = [2]float64{sp.topCross, sp.botCross}
	}
	for k, stubs := range byFace {
		cc, _, span, _ := denseNodeCenter(k.n, horizontal)
		lo, hi := cc-span/2, cc+span/2
		bounds := []float64{lo}
		for _, at := range taken[k] {
			if at > lo && at < hi {
				bounds = append(bounds, at)
			}
		}
		if len(bounds) == 1 {
			continue
		}
		sort.Float64s(bounds[1:])
		bounds = append(bounds, hi)
		gaps := make([][]stub, len(bounds)-1)
		for _, st := range stubs {
			other := others[st.idx][1]
			if !st.topEnd {
				other = others[st.idx][0]
			}
			gi := pickTakenPortGap(bounds, other)
			gaps[gi] = append(gaps[gi], st)
		}
		for gi, in := range gaps {
			for j, st := range in {
				pos := bounds[gi] + (bounds[gi+1]-bounds[gi])*float64(j+1)/float64(len(in)+1)
				if st.topEnd {
					specs[st.idx].topCross = pos
				} else {
					specs[st.idx].botCross = pos
				}
			}
		}
	}
	return pairTotal
}

// pickTakenPortGap returns which gap between taken ends (bounds holds the face's
// two corners around them) a port aimed at at goes in: the one holding at, else
// the nearest one, among the gaps with room for a port; the widest if none has.
func pickTakenPortGap(bounds []float64, at float64) int {
	best, widest := -1, 0
	bestDist := math.Inf(1)
	for i := 0; i+1 < len(bounds); i++ {
		if bounds[i+1]-bounds[i] > bounds[widest+1]-bounds[widest] {
			widest = i
		}
		if bounds[i+1]-bounds[i] < 2*minTakenPortGap {
			continue
		}
		d := max(bounds[i]-at, at-bounds[i+1], 0)
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	if best < 0 {
		return widest
	}
	return best
}

// takenFacePorts finds where the visible connections other than routed ones
// end on the faces the routed ones use: the face toward the flow and the face
// away from it. An end belongs to the face on its side of its shape's center,
// so an end on a slanted outline counts too; an end on a side of a box sits
// at a corner of the face, which no gap counts.
func takenFacePorts(g *layoutgraph.Graph, routed map[*layoutgraph.Edge]bool, horizontal bool, flowSign float64) map[denseNodeFaceKey][]float64 {
	var taken map[denseNodeFaceKey][]float64
	for _, e := range g.Edges {
		if e == nil || routed[e] || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for i, n := range []*layoutgraph.Node{e.From, e.To} {
			if n == nil || n.TopLeft == nil {
				continue
			}
			p := e.Points[0]
			if i == 1 {
				p = e.Points[len(e.Points)-1]
			}
			pc, pr := p.X, p.Y
			if horizontal {
				pc, pr = p.Y, p.X
			}
			_, r, _, rs := denseNodeCenter(n, horizontal)
			down := math.Abs(pr - (r + flowSign*rs/2))
			up := math.Abs(pr - (r - flowSign*rs/2))
			if taken == nil {
				taken = make(map[denseNodeFaceKey][]float64)
			}
			k := denseNodeFaceKey{n, down <= up}
			taken[k] = append(taken[k], pc)
		}
	}
	return taken
}

// RouteNonOrthogonalSubgraphEdges curves the given connections of one scope, a
// container or the diagram, whose direction is dir, without moving any shape:
// straight where nothing is in the way, else around the obstacles. A curve
// that passes through more boxes than its connection's route, or through as
// many and crosses more connections than the route, or as many while meeting
// an end almost along its face, follows that route instead, with rounded
// corners. So does one whose ends overlap along dir.
func RouteNonOrthogonalSubgraphEdges(g *layoutgraph.Graph, edges []*layoutgraph.Edge, dir geo.Orientation) {
	if g == nil || len(edges) == 0 {
		return
	}
	if dir == geo.NONE {
		dir = geo.Bottom
	}
	horizontal := dir.IsHorizontal()
	flowSign := 1.0
	if dir == geo.Top || dir == geo.Left {
		flowSign = -1.0
	}
	makePt := func(cross, rank float64) *geo.Point {
		if horizontal {
			return geo.NewPoint(math.Round(rank*10)/10, math.Round(cross*10)/10)
		}
		return geo.NewPoint(math.Round(cross*10)/10, math.Round(rank*10)/10)
	}
	toCU := func(pt *geo.Point) cuPt {
		if horizontal {
			return cuPt{c: pt.Y, u: flowSign * pt.X}
		}
		return cuPt{c: pt.X, u: flowSign * pt.Y}
	}
	isAnc := func(anc, desc *layoutgraph.Node) bool {
		for cur := desc; cur != nil; cur = cur.Container {
			if cur == anc {
				return true
			}
		}
		return false
	}

	allObs := make([]obsBox, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n != nil && n.TopLeft != nil && n.Width > 0 && n.Height > 0 && !n.IsInvisible {
			allObs = append(allObs, makeObsBox(n, horizontal, flowSign))
		}
	}
	// A curve into a container passes over the container but goes around its
	// label, so the label is an obstacle of its own.
	for _, n := range g.Nodes {
		if n == nil || n.TopLeft == nil || n.IsInvisible || !n.IsContainer() || n.Label == nil {
			continue
		}
		if l := n.Label; l.Position != label.Unset && l.Width > 0 && l.Height > 0 {
			ob := makeObsBox(n, horizontal, flowSign)
			tl := n.LabelTopLeft(l.Position, l.Width, l.Height)
			c, r, cs, rs := tl.X, tl.Y, l.Width, l.Height
			if horizontal {
				c, r, cs, rs = tl.Y, tl.X, l.Height, l.Width
			}
			ob.isContainer = false
			ob.cLo, ob.cHi = c, c+cs
			ob.uLo, ob.uHi = min(flowSign*r, flowSign*(r+rs)), max(flowSign*r, flowSign*(r+rs))
			allObs = append(allObs, ob)
		}
	}

	// Every connection here comes with the route the layout gave it, which
	// goes around the shapes; a curve that is worse than that route follows it.
	routes := make(map[*layoutgraph.Edge][]*geo.Point, len(edges))
	for _, e := range edges {
		if e != nil && !e.IsCurve {
			routes[e] = e.Points
		}
	}
	// hits counts the boxes the cubic chain pts from src to dst passes through.
	hits := func(pts []*geo.Point, src, dst *layoutgraph.Node) int {
		n := 0
		for _, ob := range allObs {
			for i := 0; i+3 < len(pts); i += 3 {
				if !cubicClearsObs(toCU(pts[i]), toCU(pts[i+1]), toCU(pts[i+2]), toCU(pts[i+3]), []obsBox{ob}, src, dst, isAnc, 1) {
					n++
					break
				}
			}
		}
		return n
	}
	// rounded is e's route with a corner rounded where the curve that cuts it
	// meets nothing the corner itself does not meet.
	rounded := func(e *layoutgraph.Edge) []*geo.Point {
		return roundedRoute(routes[e], 48, func(a, c1, c2, b, p *geo.Point) bool {
			ca, cb, cp := toCU(a), toCU(b), toCU(p)
			for _, ob := range allObs {
				if !cubicClearsObs(ca, toCU(c1), toCU(c2), cb, []obsBox{ob}, e.From, e.To, isAnc, 1) &&
					!segHitsBoxCU(ca, cp, ob.cLo-1, ob.cHi+1, ob.uLo-1, ob.uHi+1) && !segHitsBoxCU(cp, cb, ob.cLo-1, ob.cHi+1, ob.uLo-1, ob.uHi+1) {
					return false
				}
			}
			return true
		})
	}
	// flat reports whether the curve pts from src to dst meets either shape at
	// under about 12 degrees to the side of its box the end lies on.
	flat := func(pts []*geo.Point, src, dst *layoutgraph.Node) bool {
		end := func(p, q *geo.Point, n *layoutgraph.Node) bool {
			x0, y0 := n.TopLeft.X, n.TopLeft.Y
			tx, ty := math.Abs(q.X-p.X), math.Abs(q.Y-p.Y)
			across := tx
			if min(math.Abs(p.Y-y0), math.Abs(p.Y-y0-n.Height)) <= min(math.Abs(p.X-x0), math.Abs(p.X-x0-n.Width)) {
				across = ty
			}
			return across < 0.2*math.Hypot(tx, ty)
		}
		k := len(pts)
		return end(pts[0], pts[1], src) || end(pts[k-1], pts[k-2], dst)
	}

	// curve routes todo and returns the connections it curved, and whether
	// every one of them kept its curve.
	curve := func(todo []*layoutgraph.Edge) (curved []*layoutgraph.Edge, all bool) {
		specs := make([]denseCrossSpec, 0, len(todo))
		for _, e := range todo {
			if e == nil || e.IsLoop() || e.IsInvisible || e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil {
				continue
			}
			if e.From != e.To && (isAnc(e.From, e.To) || isAnc(e.To, e.From)) {
				continue
			}
			topN, botN, rev := e.From, e.To, false
			cTop, rTop, _, rsTop := denseNodeCenter(topN, horizontal)
			cBot, rBot, _, rsBot := denseNodeCenter(botN, horizontal)
			if flowSign*rTop > flowSign*rBot {
				topN, botN, rev = botN, topN, true
				cTop, cBot, rTop, rBot, rsTop, rsBot = cBot, cTop, rBot, rTop, rsBot, rsTop
			}
			specs = append(specs, denseCrossSpec{
				edge: e, topN: topN, botN: botN, reversed: rev,
				sameRank: math.Abs(rBot-rTop) <= (rsTop+rsBot)*0.35,
				topCross: cTop, botCross: cBot,
			})
		}
		routed := make(map[*layoutgraph.Edge]bool, len(specs))
		for _, sp := range specs {
			routed[sp.edge] = true
		}
		pairTotal := spreadCrossFacePorts(specs, horizontal, takenFacePorts(g, routed, horizontal, flowSign))
		pairSeen := make(map[densePairKey]int, len(pairTotal))
		detourUsed := make(map[detourSideKey]int)
		all = true

		for _, sp := range specs {
			e, topN, botN := sp.edge, sp.topN, sp.botN
			pk := densePairKey{min(topN.ID, botN.ID), max(topN.ID, botN.ID)}
			total, slot := pairTotal[pk], pairSeen[pk]
			pairSeen[pk] = slot + 1
			if e.HasTableColumn() {
				if pts, isCurve, ok := routeDenseTableColumnEdge(e, slot, DenseRouteSpline); ok {
					e.Points = pts
					e.IsCurve = isCurve
					curved = append(curved, e)
					continue
				}
			}
			cTop, rTop, csTop, rsTop := denseNodeCenter(topN, horizontal)
			cBot, rBot, csBot, rsBot := denseNodeCenter(botN, horizontal)

			var pts []*geo.Point
			if sp.sameRank {
				sign := 1.0
				if cTop > cBot {
					sign = -1.0
				}
				p0 := ClipToNodeShape(topN, makePt(cTop+sign*csTop/2, rTop), makePt(cBot-sign*csBot/2, rBot))
				p1 := ClipToNodeShape(botN, makePt(cBot-sign*csBot/2, rBot), p0)
				if _, hit := firstHitObs(toCU(p0), toCU(p1), allObs, topN, botN, isAnc, 4.0); hit {
					// Arch smoothly around intermediate siblings on the same rank.
					faceRank := max(rTop+flowSign*rsTop/2, rBot+flowSign*rsBot/2)
					if flowSign < 0 {
						faceRank = min(rTop+flowSign*rsTop/2, rBot+flowSign*rsBot/2)
					}
					archRank := faceRank + flowSign*(28.0+float64(slot)*10.0)
					a0 := ClipToNodeShape(topN, makePt(cTop, rTop+flowSign*rsTop/2), makePt(cTop, rTop))
					a1 := ClipToNodeShape(botN, makePt(cBot, rBot+flowSign*rsBot/2), makePt(cBot, rBot))
					pts = []*geo.Point{a0, makePt(cTop, archRank), makePt(cBot, archRank), a1}
				} else if total <= 1 {
					pts = []*geo.Point{
						p0,
						geo.NewPoint(p0.X+(p1.X-p0.X)/3, p0.Y+(p1.Y-p0.Y)/3),
						geo.NewPoint(p0.X+2*(p1.X-p0.X)/3, p0.Y+2*(p1.Y-p0.Y)/3),
						p1,
					}
				} else {
					off := (float64(slot) - float64(total-1)/2) * 16.0
					midC := (cTop + cBot) / 2
					if math.Abs(cBot-cTop) < max(csTop, csBot) {
						// Halfway between the centers is inside the wider box.
						if alt := rounded(e); len(alt) >= 4 {
							e.Points, e.IsCurve, all = alt, true, false
							continue
						}
					}
					pts = []*geo.Point{p0, makePt(midC-(midC-cTop)*0.25, (rTop+rBot)/2+off), makePt(midC+(cBot-midC)*0.25, (rTop+rBot)/2+off), p1}
				}
			} else {
				topPort := ClipToNodeShape(topN, makePt(sp.topCross, rTop+flowSign*rsTop/2), makePt(sp.topCross, rTop))
				botPort := ClipToNodeShape(botN, makePt(sp.botCross, rBot-flowSign*rsBot/2), makePt(sp.botCross, rBot))
				start, end := toCU(topPort), toCU(botPort)
				if end.u > start.u+1.0 {
					if total <= 1 {
						if _, hit := firstHitObs(start, end, allObs, topN, botN, isAnc, 8.0); !hit {
							pts = straightCubicPoints(topPort, botPort, start, end, makePt, flowSign)
						}
					}
					if len(pts) < 4 {
						verts := detourAroundObstacles(start, end, nil, allObs, topN, botN, isAnc, detourUsed)
						clears := func(p0, c1, c2, p3 cuPt) bool {
							return cubicClearsObs(p0, c1, c2, p3, allObs, topN, botN, isAnc, 3.5)
						}
						if fitted, ok := fitFunnelSpline(verts, topPort, botPort, slot, total, clears, false, makePt, flowSign); ok {
							pts = fitted
						}
					}
				} else if alt := rounded(e); len(alt) >= 4 {
					// The boxes overlap along the ranks, so a curve between
					// these two faces would run back through both.
					e.Points, e.IsCurve, all = alt, true, false
					continue
				}
				if len(pts) < 4 {
					pts = straightCubicPoints(topPort, botPort, start, end, makePt, flowSign)
				}
			}
			if sp.reversed {
				slices.Reverse(pts)
			}
			if len(routes[e]) >= 2 {
				if n := hits(pts, topN, botN); n > 0 {
					if alt := rounded(e); len(alt) >= 4 && hits(alt, topN, botN) < n {
						e.Points, e.IsCurve, all = alt, true, false
						continue
					}
				}
			}
			e.Points, e.IsCurve = sanitizeDenseCubic(pts)
			curved = append(curved, e)
		}

		// A curve that crosses more connections than the route it replaces,
		// or as many and meets an end almost along its face, follows that
		// route too, if the route passes through no more boxes than the curve.
		flats := make([]flatRoute, len(g.Edges))
		index := make(map[*layoutgraph.Edge]int, len(g.Edges))
		for j, o := range g.Edges {
			if o != nil && !o.IsInvisible && !o.IsLoop() {
				flats[j], index[o] = flattenRoute(o.Points, o.IsCurve), j
			}
		}
		crossings := func(self int, a *flatRoute) int {
			n := 0
			for j := range flats {
				if j != self {
					n += a.crossings(&flats[j])
				}
			}
			return n
		}
		kept := curved[:0]
		for _, e := range curved {
			if j, ok := index[e]; ok && len(routes[e]) >= 2 && !e.HasTableColumn() {
				if alt := rounded(e); len(alt) >= 4 && hits(alt, e.From, e.To) <= hits(e.Points, e.From, e.To) {
					f := flattenRoute(alt, true)
					if ac, cc := crossings(j, &f), crossings(j, &flats[j]); ac < cc || ac == cc && (flat(e.Points, e.From, e.To) ||
						g.RootHierarchyKeyword && len(routes[e]) == 2 && e.Label != nil && e.Label.Position != label.UnlockedMiddle) {
						e.Points, flats[j], all = alt, f, false
						continue
					}
				}
			}
			kept = append(kept, e)
		}
		return kept, all
	}

	// Once some connections follow their routes, the others are curved again,
	// around the ends of those routes and against their crossings.
	curved, all := curve(edges)
	for pass := 0; !all && len(curved) > 0 && pass < 8; pass++ {
		curved, all = curve(curved)
	}
	if len(curved) == 0 {
		return
	}

	// The labels go along the curves, clear of the other connections' lines.
	mine := make(map[*layoutgraph.Edge]bool, len(curved))
	chains := make([]*denseEdgeChain, 0, len(g.Edges))
	for _, e := range curved {
		// Preserve the flatness test used to choose between a spline
		// and the rounded route. Only steer the retained splines.
		clearSplineMarkers(e, g.Nodes)
		if e.Label != nil {
			e.Label.Position = label.UnlockedMiddle
			e.LabelPercentage = 0.5
		}
		mine[e] = true
		chains = append(chains, &denseEdgeChain{edge: e})
	}
	for _, o := range g.Edges {
		if o != nil && !mine[o] && !o.IsInvisible && !o.IsLoop() {
			chains = append(chains, &denseEdgeChain{edge: &layoutgraph.Edge{Points: o.Points, IsCurve: o.IsCurve}})
		}
	}
	var containers []*layoutgraph.Node
	for _, n := range g.Nodes {
		if n != nil && n.TopLeft != nil && !n.IsInvisible && n.IsContainer() {
			containers = append(containers, n)
		}
	}
	deconflictDenseEdgeLabels(collectLabelAvoidBoxes(g), chains, containers)
}

// along is the point t of the way from a to b.
//
//go:noinline
func along(a, b *geo.Point, t float64) *geo.Point {
	return geo.NewPoint(a.X+(b.X-a.X)*t, a.Y+(b.Y-a.Y)*t)
}

// roundedRoute follows route with cubic curves, straight along its runs and
// round at its corners. A corner p is cut by a curve a c1 c2 b from up to
// maxRadius before p to as far after it, halved until clear accepts the curve,
// else the corner stays square. The control points c1 and c2 sit next to p, so
// a label placed along the control points stays where it is on the route.
func roundedRoute(route []*geo.Point, maxRadius float64, clear func(a, c1, c2, b, p *geo.Point) bool) []*geo.Point {
	pts := make([]*geo.Point, 0, len(route))
	for _, p := range route {
		n := len(pts)
		if n > 0 && math.Hypot(p.X-pts[n-1].X, p.Y-pts[n-1].Y) < 0.01 {
			continue
		}
		if n >= 2 {
			// A point along a straight run is no corner.
			ux, uy, vx, vy := pts[n-1].X-pts[n-2].X, pts[n-1].Y-pts[n-2].Y, p.X-pts[n-1].X, p.Y-pts[n-1].Y
			if math.Abs(ux*vy-uy*vx) <= 1e-6*math.Hypot(ux, uy)*math.Hypot(vx, vy) && ux*vx+uy*vy > 0 {
				pts[n-1] = p
				continue
			}
		}
		pts = append(pts, p)
	}
	if len(pts) < 2 {
		return nil
	}
	out := []*geo.Point{pts[0]}
	for i := 1; i < len(pts); i++ {
		p := pts[i]
		arc := []*geo.Point{p}
		if i+1 < len(pts) {
			prev, next := pts[i-1], pts[i+1]
			lin, lout := math.Hypot(p.X-prev.X, p.Y-prev.Y), math.Hypot(next.X-p.X, next.Y-p.Y)
			// A route that turns back on itself keeps that corner square.
			if (p.X-prev.X)*(next.X-p.X)+(p.Y-prev.Y)*(next.Y-p.Y) > -1e-6*lin*lout {
				for r := min(maxRadius, lin/2, lout/2); r >= 1; r /= 2 {
					a, b := along(p, prev, r/lin), along(p, next, r/lout)
					if c1, c2 := along(a, p, 0.95), along(b, p, 0.95); clear(a, c1, c2, b, p) {
						arc = []*geo.Point{a, c1, c2, b}
						break
					}
				}
			}
		}
		if s := out[len(out)-1]; math.Hypot(arc[0].X-s.X, arc[0].Y-s.Y) >= 0.03 {
			out = append(out, along(s, arc[0], 1.0/3), along(s, arc[0], 2.0/3), arc[0])
		}
		out = append(out, arc[1:]...)
	}
	return out
}

// --- Geometry Primitives & Label Deconfliction ---

func segHitsBoxCU(a, b cuPt, cLo, cHi, uLo, uHi float64) bool {
	if max(a.c, b.c) < cLo || min(a.c, b.c) > cHi || max(a.u, b.u) < uLo || min(a.u, b.u) > uHi {
		return false
	}
	dc, du := b.c-a.c, b.u-a.u
	t0, t1 := 0.0, 1.0
	p := [4]float64{-dc, dc, -du, du}
	q := [4]float64{a.c - cLo, cHi - a.c, a.u - uLo, uHi - a.u}
	for i := 0; i < 4; i++ {
		if math.Abs(p[i]) < 1e-9 {
			if q[i] < 0 {
				return false
			}
		} else {
			t := q[i] / p[i]
			if p[i] < 0 {
				if t > t1 {
					return false
				}
				t0 = max(t0, t)
			} else {
				if t < t0 {
					return false
				}
				t1 = min(t1, t)
			}
		}
	}
	return t1 >= t0
}

func funnelShortestPath(start, end cuPt, portals []cuPortal) []cuPt {
	if len(portals) == 0 {
		return []cuPt{start, end}
	}
	all := make([]cuPortal, 0, len(portals)+1)
	all = append(all, portals...)
	all = append(all, cuPortal{u: end.u, lo: end.c, hi: end.c})

	cross2D := func(o, a, b cuPt) float64 {
		return (a.c-o.c)*(b.u-o.u) - (a.u-o.u)*(b.c-o.c)
	}
	samePt := func(a, b cuPt) bool {
		return math.Abs(a.c-b.c) < 1e-6 && math.Abs(a.u-b.u) < 1e-6
	}

	out := []cuPt{start}
	apex, left, right := start, start, start
	apexIdx, leftIdx, rightIdx := -1, -1, -1

	for i := 0; i < len(all); i++ {
		pLeft := cuPt{c: all[i].lo, u: all[i].u}
		pRight := cuPt{c: all[i].hi, u: all[i].u}

		if cross2D(apex, right, pRight) >= 0 {
			if samePt(apex, right) || cross2D(apex, left, pRight) < 0 {
				right, rightIdx = pRight, i
			} else {
				if !samePt(out[len(out)-1], left) {
					out = append(out, left)
				}
				apex, apexIdx = left, leftIdx
				left, right, leftIdx, rightIdx = apex, apex, apexIdx, apexIdx
				i = apexIdx
				continue
			}
		}
		if cross2D(apex, left, pLeft) <= 0 {
			if samePt(apex, left) || cross2D(apex, right, pLeft) > 0 {
				left, leftIdx = pLeft, i
			} else {
				if !samePt(out[len(out)-1], right) {
					out = append(out, right)
				}
				apex, apexIdx = right, rightIdx
				left, right, leftIdx, rightIdx = apex, apex, apexIdx, apexIdx
				i = apexIdx
				continue
			}
		}
	}
	if !samePt(out[len(out)-1], end) {
		out = append(out, end)
	}
	if len(out) <= 2 {
		return out
	}
	pruned := make([]cuPt, 0, len(out))
	pruned = append(pruned, out[0])
	for i := 1; i < len(out)-1; i++ {
		a, b, c := pruned[len(pruned)-1], out[i], out[i+1]
		dc, du := c.c-a.c, c.u-a.u
		if segLen := math.Hypot(dc, du); segLen > 1e-6 && math.Abs((b.c-a.c)*du-(b.u-a.u)*dc)/segLen < 0.75 {
			continue
		}
		pruned = append(pruned, b)
	}
	return append(pruned, out[len(out)-1])
}

func collectLabelAvoidBoxes(g *layoutgraph.Graph) []*layoutgraph.Node {
	var avoid []*layoutgraph.Node
	for _, n := range g.Nodes {
		if n == nil || n.TopLeft == nil || n.IsInvisible {
			continue
		}
		if !n.IsContainer() {
			avoid = append(avoid, n)
		} else if n.Label != nil && !n.Label.Position.IsOutside() && n.Label.Width > 0 && n.Label.Height > 0 {
			lblTL := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height)
			avoid = append(avoid, &layoutgraph.Node{
				Box: *geo.NewBox(geo.NewPoint(lblTL.X-4, lblTL.Y-4), n.Label.Width+8, n.Label.Height+8),
			})
		}
	}
	return avoid
}

// deconflictDenseEdgeLabels places the labels of chains along their curves,
// clear of nodes and of each other, and off the edges of borders where the
// curve leaves room.
func deconflictDenseEdgeLabels(nodes []*layoutgraph.Node, chains []*denseEdgeChain, borders []*layoutgraph.Node) {
	type box2D struct{ x1, y1, x2, y2 float64 }
	overlaps := func(a, b box2D) bool {
		return a.x1 < b.x2 && a.x2 > b.x1 && a.y1 < b.y2 && a.y2 > b.y1
	}

	nodeBoxes := make([]box2D, 0, len(nodes))
	for _, n := range nodes {
		if n != nil && n.TopLeft != nil && n.Width > 0 && n.Height > 0 {
			nodeBoxes = append(nodeBoxes, box2D{n.TopLeft.X - 3, n.TopLeft.Y - 3, n.TopLeft.X + n.Width + 3, n.TopLeft.Y + n.Height + 3})
		}
	}
	var borderBoxes []box2D
	for _, n := range borders {
		if n != nil && n.TopLeft != nil && n.Width > 0 && n.Height > 0 {
			borderBoxes = append(borderBoxes, box2D{n.TopLeft.X, n.TopLeft.Y, n.TopLeft.X + n.Width, n.TopLeft.Y + n.Height})
		}
	}

	flatEdges := make([][]geo.Point, len(chains))
	cumLens := make([][]float64, len(chains))
	edgeBounds := make([]box2D, len(chains))
	var labeledIdx []int
	for i, ch := range chains {
		pts := sampleRoute(ch.edge.Points, ch.edge.IsCurve)
		flatEdges[i] = pts
		if len(pts) < 2 {
			continue
		}
		cum := make([]float64, len(pts))
		b := box2D{pts[0].X, pts[0].Y, pts[0].X, pts[0].Y}
		for k := 1; k < len(pts); k++ {
			cum[k] = cum[k-1] + math.Hypot(pts[k].X-pts[k-1].X, pts[k].Y-pts[k-1].Y)
			b.x1, b.y1 = min(b.x1, pts[k].X), min(b.y1, pts[k].Y)
			b.x2, b.y2 = max(b.x2, pts[k].X), max(b.y2, pts[k].Y)
		}
		cumLens[i], edgeBounds[i] = cum, b
		if ch.edge.Label != nil && ch.edge.Label.Width > 0 && ch.edge.Label.Height > 0 {
			labeledIdx = append(labeledIdx, i)
		}
	}
	if len(labeledIdx) == 0 {
		return
	}

	xsort.Func(labeledIdx, func(a, b int) int {
		la, lb := chains[a].edge.Label, chains[b].edge.Label
		if d := cmp.Compare(lb.Width*lb.Height, la.Width*la.Height); d != 0 {
			return d
		}
		return cmp.Compare(chains[a].edge.ID, chains[b].edge.ID)
	})

	candidates := [...]float64{0.50, 0.35, 0.65, 0.28, 0.72, 0.22, 0.78, 0.40, 0.60, 0.16, 0.84}
	placedLabels := make([]box2D, len(labeledIdx))
	chosenPcts := make([]float64, len(labeledIdx))
	placedCount := 0

	evalCandidate := func(posIdx int, pct float64, checkCount int, skipIdx int) (float64, box2D) {
		ei := labeledIdx[posIdx]
		e := chains[ei].edge
		pts, cum := flatEdges[ei], cumLens[ei]
		route := geo.Route(e.Points)
		routeLen := route.Length()
		hw, hh := e.Label.Width/2+3.0, e.Label.Height/2+2.0
		var pt geo.Point
		if len(route) >= 2 && routeLen > 1e-6 {
			if p, _ := route.GetPointAtDistance(pct * routeLen); p != nil {
				pt = *p
			} else {
				pt = pointAlongPolyline(pts, cum, pct)
			}
		} else {
			pt = pointAlongPolyline(pts, cum, pct)
		}
		lb := box2D{pt.X - hw, pt.Y - hh, pt.X + hw, pt.Y + hh}
		cost := math.Abs(pct-0.50) * 6.0
		for _, nb := range nodeBoxes {
			if overlaps(lb, nb) {
				cost += 2000.0
			}
		}
		for _, bb := range borderBoxes {
			if overlaps(lb, bb) && (lb.x1 < bb.x1 || lb.y1 < bb.y1 || lb.x2 > bb.x2 || lb.y2 > bb.y2) {
				cost += 2000.0
			}
		}
		for k := 0; k < checkCount; k++ {
			if k == skipIdx {
				continue
			}
			if overlaps(lb, placedLabels[k]) {
				cost += 800.0
			}
		}
		for j, fpts := range flatEdges {
			if j == ei || len(fpts) < 2 || !overlaps(lb, edgeBounds[j]) {
				continue
			}
			for k := 0; k+1 < len(fpts); k++ {
				if segHitsBoxCU(cuPt{fpts[k].X, fpts[k].Y}, cuPt{fpts[k+1].X, fpts[k+1].Y}, lb.x1, lb.x2, lb.y1, lb.y2) {
					cost += 18.0
					break
				}
			}
		}
		return cost, lb
	}

	for idx := range labeledIdx {
		bestPct, bestCost := 0.50, math.Inf(1)
		var bestBox box2D
		for _, pct := range candidates {
			cost, lb := evalCandidate(idx, pct, placedCount, -1)
			if cost < bestCost {
				bestCost, bestPct, bestBox = cost, pct, lb
			}
		}
		chosenPcts[idx] = bestPct
		placedLabels[idx] = bestBox
		placedCount++
	}

	// Relaxation pass: if two crossing labels still collide (e.g. first label
	// claimed 0.50 in a tight gap, leaving no room on either side), allow
	// colliding labels to slide symmetrically away from the center.
	for round := 0; round < 2; round++ {
		moved := false
		for i := range labeledIdx {
			collides := false
			for j := range labeledIdx {
				if i != j && overlaps(placedLabels[i], placedLabels[j]) {
					collides = true
					break
				}
			}
			if !collides {
				continue
			}
			bestPct, bestCost := chosenPcts[i], math.Inf(1)
			var bestBox box2D
			for _, pct := range candidates {
				cost, lb := evalCandidate(i, pct, len(labeledIdx), i)
				if cost < bestCost {
					bestCost, bestPct, bestBox = cost, pct, lb
				}
			}
			if bestPct != chosenPcts[i] {
				chosenPcts[i] = bestPct
				placedLabels[i] = bestBox
				moved = true
			}
		}
		if !moved {
			break
		}
	}

	// Pairwise symmetric-slide pass: when two crossing labels remain trapped at
	// a local minimum (e.g. both at 0.50 in a tight gap where moving only one
	// still overlaps the other or hits a node), jointly slide the pair apart.
	pairCandidates := [...]float64{0.32, 0.68, 0.28, 0.72, 0.24, 0.76, 0.20, 0.80, 0.36, 0.64}
	for i := 0; i < len(labeledIdx); i++ {
		for j := i + 1; j < len(labeledIdx); j++ {
			if !overlaps(placedLabels[i], placedLabels[j]) {
				continue
			}
			curCostI, _ := evalCandidate(i, chosenPcts[i], len(labeledIdx), i)
			curCostJ, _ := evalCandidate(j, chosenPcts[j], len(labeledIdx), j)
			// Subtract double-counted mutual overlap penalty (800 counted once each).
			bestPairCost := curCostI + curCostJ - 800.0
			bestPI, bestPJ := chosenPcts[i], chosenPcts[j]
			bestBoxI, bestBoxJ := placedLabels[i], placedLabels[j]

			// Pre-evaluate candidate positions ignoring the partner (i <-> j).
			type candEval struct {
				pct  float64
				cost float64
				box  box2D
			}
			evalWithoutPartner := func(idx, partner int) []candEval {
				out := make([]candEval, 0, len(pairCandidates))
				for _, pct := range pairCandidates {
					c, lb := evalCandidate(idx, pct, len(labeledIdx), idx)
					if overlaps(lb, placedLabels[partner]) {
						c -= 800.0
					}
					out = append(out, candEval{pct: pct, cost: c, box: lb})
				}
				return out
			}
			candsI := evalWithoutPartner(i, j)
			candsJ := evalWithoutPartner(j, i)
			for _, ci := range candsI {
				for _, cj := range candsJ {
					total := ci.cost + cj.cost
					if overlaps(ci.box, cj.box) {
						total += 800.0
					}
					if total < bestPairCost-1e-6 {
						bestPairCost = total
						bestPI, bestPJ = ci.pct, cj.pct
						bestBoxI, bestBoxJ = ci.box, cj.box
					}
				}
			}
			if bestPI != chosenPcts[i] || bestPJ != chosenPcts[j] {
				chosenPcts[i], chosenPcts[j] = bestPI, bestPJ
				placedLabels[i], placedLabels[j] = bestBoxI, bestBoxJ
			}
		}
	}

	for idx, ei := range labeledIdx {
		e := chains[ei].edge
		e.Label.Position = label.UnlockedMiddle
		e.LabelPercentage = chosenPcts[idx]
	}
}

// CountGeometricCrossings counts actual strict interior geometric intersections
// between visible non-loop edges in g, sampling cubic Bezier curves into
// polylines so Layer 3 fallback comparisons reflect true rendered crossings
// even across compound containers.
func CountGeometricCrossings(g *layoutgraph.Graph) int64 {
	if g == nil || len(g.Edges) < 2 {
		return 0
	}
	sampled := make([]flatRoute, 0, len(g.Edges))
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || len(e.Points) < 2 {
			continue
		}
		if f := flattenRoute(e.Points, e.IsCurve); len(f.pts) >= 2 {
			sampled = append(sampled, f)
		}
	}
	var total int64
	for i := range sampled {
		for j := i + 1; j < len(sampled); j++ {
			total += int64(sampled[i].crossings(&sampled[j]))
		}
	}
	return total
}

// flatRoute is a route as a polyline, its curves sampled, with its bounds.
type flatRoute struct {
	pts                    []geo.Point
	minX, minY, maxX, maxY float64
}

func flattenRoute(route []*geo.Point, isCurve bool) flatRoute {
	f := flatRoute{pts: sampleRoute(route, isCurve), minX: math.Inf(1), minY: math.Inf(1), maxX: math.Inf(-1), maxY: math.Inf(-1)}
	for _, p := range f.pts {
		f.minX, f.minY, f.maxX, f.maxY = min(f.minX, p.X), min(f.minY, p.Y), max(f.maxX, p.X), max(f.maxY, p.Y)
	}
	return f
}

// crossings counts the points where a and b cross.
func (a *flatRoute) crossings(b *flatRoute) int {
	if a.maxX < b.minX || b.maxX < a.minX || a.maxY < b.minY || b.maxY < a.minY {
		return 0
	}
	n := 0
	for i := 0; i+1 < len(a.pts); i++ {
		for k := 0; k+1 < len(b.pts); k++ {
			if strictlyCross(a.pts[i], a.pts[i+1], b.pts[k], b.pts[k+1]) {
				n++
			}
		}
	}
	return n
}

// strictlyCross reports whether segments a1-a2 and b1-b2 cross at a point
// inside both, not at an end they share.
func strictlyCross(a1, a2, b1, b2 geo.Point) bool {
	const eps = 1e-6
	cross2D := func(o, a, b geo.Point) float64 {
		return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X)
	}
	samePt := func(a, b geo.Point) bool {
		return math.Abs(a.X-b.X) < 1e-3 && math.Abs(a.Y-b.Y) < 1e-3
	}
	if max(a1.X, a2.X) < min(b1.X, b2.X) || max(b1.X, b2.X) < min(a1.X, a2.X) ||
		max(a1.Y, a2.Y) < min(b1.Y, b2.Y) || max(b1.Y, b2.Y) < min(a1.Y, a2.Y) {
		return false
	}
	if samePt(a1, b1) || samePt(a1, b2) || samePt(a2, b1) || samePt(a2, b2) {
		return false
	}
	d1 := cross2D(b1, b2, a1)
	d2 := cross2D(b1, b2, a2)
	if !((d1 > eps && d2 < -eps) || (d1 < -eps && d2 > eps)) {
		return false
	}
	d3 := cross2D(a1, a2, b1)
	d4 := cross2D(a1, a2, b2)
	return (d3 > eps && d4 < -eps) || (d3 < -eps && d4 > eps)
}

// sampleRoute returns route as a polyline, its cubic curves sampled if
// isCurve.
func sampleRoute(route []*geo.Point, isCurve bool) []geo.Point {
	if len(route) < 2 {
		return nil
	}
	if !isCurve || (len(route)-1)%3 != 0 {
		out := make([]geo.Point, len(route))
		for i, p := range route {
			out[i] = *p
		}
		return out
	}
	const steps = 8
	nSeg := (len(route) - 1) / 3
	out := make([]geo.Point, 0, 1+nSeg*steps)
	out = append(out, *route[0])
	for s := 0; s < nSeg; s++ {
		p0, c1, c2, p3 := route[3*s], route[3*s+1], route[3*s+2], route[3*s+3]
		for k := 1; k <= steps; k++ {
			t := float64(k) / float64(steps)
			mt := 1.0 - t
			mt2, t2 := mt*mt, t*t
			out = append(out, geo.Point{
				X: mt2*mt*p0.X + 3*mt2*t*c1.X + 3*mt*t2*c2.X + t2*t*p3.X,
				Y: mt2*mt*p0.Y + 3*mt2*t*c1.Y + 3*mt*t2*c2.Y + t2*t*p3.Y,
			})
		}
	}
	return out
}

func pointAlongPolyline(pts []geo.Point, cum []float64, pct float64) geo.Point {
	total := cum[len(cum)-1]
	if total <= 1e-6 {
		return pts[0]
	}
	target := pct * total
	for k := 1; k < len(pts); k++ {
		if cum[k] >= target {
			segLen := cum[k] - cum[k-1]
			if segLen <= 1e-6 {
				return pts[k]
			}
			f := (target - cum[k-1]) / segLen
			return geo.Point{X: pts[k-1].X + f*(pts[k].X-pts[k-1].X), Y: pts[k-1].Y + f*(pts[k].Y-pts[k-1].Y)}
		}
	}
	return pts[len(pts)-1]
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
		if (math.Abs(a.X-b.X) < eps && math.Abs(b.X-c.X) < eps) || (math.Abs(a.Y-b.Y) < eps && math.Abs(b.Y-c.Y) < eps) {
			continue
		}
		out = append(out, b)
	}
	return append(out, dedup[len(dedup)-1])
}
