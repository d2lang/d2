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
)

type leafBankStage struct {
	frame    *layoutgraph.Node   // top-level root frame
	wrappers []*layoutgraph.Node // chain from frame down to bank (inclusive)
	bank     *layoutgraph.Node   // innermost container directly holding leaves
	leaves   []*layoutgraph.Node
	rank     int
}

type leafBankPipeline struct {
	stages  []*leafBankStage
	stageOf map[*layoutgraph.Node]int
}

// HasLeafBankPipeline reports whether g is a connected, acyclic linear pipeline
// of 2+ top-level stage frames where each frame (optionally through single-child
// wrapper containers of any shape such as cylinder or square) holds independent
// leaf nodes with no internal edges.
func HasLeafBankPipeline(g *layoutgraph.Graph) bool {
	_, ok := detectLeafBankPipeline(g)
	return ok
}

func detectLeafBankPipeline(g *layoutgraph.Graph) (*leafBankPipeline, bool) {
	if g == nil {
		return nil, false
	}
	frames := g.Containers[nil]
	if len(frames) < 2 || len(frames) > 12 || len(g.Nodes) > 128 || len(g.Edges) == 0 || len(g.Edges) > 256 {
		return nil, false
	}

	stages := make([]*leafBankStage, 0, len(frames))
	stageOf := make(map[*layoutgraph.Node]int, len(g.Nodes))
	seen := make(map[*layoutgraph.Node]bool, len(g.Nodes))
	hasMultiLeafStage := false

	checkNodeEligible := func(n *layoutgraph.Node) bool {
		if n == nil || n.TopLeft == nil || n.FixedTopLeft != nil ||
			n.Sequence != nil || g.IsSequenceVessel(n) || n.IsClusterVessel() ||
			n.IsInvisible || n.IsTable() || n.IsClass() || g.Direction(n) != geo.NONE {
			return false
		}
		return true
	}

	for idx, f := range frames {
		if !f.IsContainer() || !checkNodeEligible(f) || f.DesiredWidth != nil || f.DesiredHeight != nil || seen[f] {
			return nil, false
		}
		seen[f] = true
		wrappers := []*layoutgraph.Node{f}
		cur := f
		for {
			kids := g.Containers[cur]
			if len(kids) == 0 {
				return nil, false
			}
			if len(kids) == 1 && kids[0].IsContainer() {
				next := kids[0]
				if seen[next] || !checkNodeEligible(next) || next.DesiredWidth != nil || next.DesiredHeight != nil {
					return nil, false
				}
				seen[next] = true
				wrappers = append(wrappers, next)
				cur = next
				continue
			}
			break
		}
		leaves := g.Containers[cur]
		if len(leaves) == 0 {
			return nil, false
		}
		for _, leaf := range leaves {
			if seen[leaf] || leaf.IsContainer() || !checkNodeEligible(leaf) {
				return nil, false
			}
			if leaf.Is3D || leaf.IsMultiple || leaf.Icon != nil ||
				(leaf.Label != nil && leaf.Label.Position.IsOutside()) {
				return nil, false
			}
			seen[leaf] = true
			stageOf[leaf] = idx
		}
		if len(leaves) >= 2 {
			hasMultiLeafStage = true
		}
		stages = append(stages, &leafBankStage{
			frame:    f,
			wrappers: wrappers,
			bank:     cur,
			leaves:   append([]*layoutgraph.Node(nil), leaves...),
		})
	}
	if !hasMultiLeafStage || len(seen) != len(g.Nodes) {
		return nil, false
	}

	// Verify all visible edges connect leaves across distinct stages and build
	// the directed stage DAG.
	nStages := len(stages)
	adj := make([][]int, nStages)
	undir := make([][]int, nStages)
	inDeg := make([]int, nStages)
	seenPair := make(map[[2]int]bool)
	edgeCount := 0

	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || e.IsCurve || e.HasTableColumn() ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return nil, false
		}
		a, b, directed := e.DirectedEndpoints()
		if !directed || a == b {
			return nil, false
		}
		sa, okA := stageOf[a]
		sb, okB := stageOf[b]
		if !okA || !okB || sa == sb {
			return nil, false
		}
		edgeCount++
		pair := [2]int{sa, sb}
		if !seenPair[pair] {
			seenPair[pair] = true
			adj[sa] = append(adj[sa], sb)
			inDeg[sb]++
			undir[sa] = append(undir[sa], sb)
			undir[sb] = append(undir[sb], sa)
		}
	}
	if edgeCount == 0 {
		return nil, false
	}

	// Verify weak connectivity across all stages.
	visitedUndir := make([]bool, nStages)
	q := []int{0}
	visitedUndir[0] = true
	for len(q) > 0 {
		u := q[0]
		q = q[1:]
		for _, v := range undir[u] {
			if !visitedUndir[v] {
				visitedUndir[v] = true
				q = append(q, v)
			}
		}
	}
	for _, v := range visitedUndir {
		if !v {
			return nil, false
		}
	}

	// Kahn's topological sort + longest-path rank assignment.
	ranks := make([]int, nStages)
	topo := make([]int, 0, nStages)
	for i := 0; i < nStages; i++ {
		if inDeg[i] == 0 {
			topo = append(topo, i)
		}
	}
	for head := 0; head < len(topo); head++ {
		u := topo[head]
		for _, v := range adj[u] {
			if ranks[u]+1 > ranks[v] {
				ranks[v] = ranks[u] + 1
			}
			inDeg[v]--
			if inDeg[v] == 0 {
				topo = append(topo, v)
			}
		}
	}
	if len(topo) != nStages {
		return nil, false
	}

	// Require a strict linear pipeline (1 frame per rank 0..nStages-1).
	byRank := make([]*leafBankStage, nStages)
	for i, r := range ranks {
		if r < 0 || r >= nStages || byRank[r] != nil {
			return nil, false
		}
		stages[i].rank = r
		byRank[r] = stages[i]
	}

	rankedStageOf := make(map[*layoutgraph.Node]int, len(stageOf))
	for r, st := range byRank {
		for _, leaf := range st.leaves {
			rankedStageOf[leaf] = r
		}
	}
	return &leafBankPipeline{
		stages:  byRank,
		stageOf: rankedStageOf,
	}, true
}

type leafBankEdge struct {
	fromStage int
	toStage   int
	from      *layoutgraph.Node
	to        *layoutgraph.Node
}

// PlaceLeafBankPipeline jointly orders the independent leaf banks of a linear
// multi-stage container pipeline to minimize cross-stage crossings and span,
// strips derived interior cluster/tree/near metadata, aligns connected leaves
// across stage gaps via monotonic PAVA spacing, and refits all stage containers
// and wrappers cleanly. All computations stay off-graph until MaxGraphSize and
// guard.Finish() pass so cancellation leaves g unmodified.
func PlaceLeafBankPipeline(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	pipe, ok := detectLeafBankPipeline(g)
	if !ok {
		return false, nil
	}
	guard, err := limits.NewWorkGuard(ctx, "LeafBankPipeline", 2_000_000)
	if err != nil {
		return false, err
	}

	dir := g.Direction(nil)
	horizontal := dir == geo.NONE || dir.IsHorizontal()
	reverse := dir == geo.Left || dir == geo.Top

	type corridorKey struct{ a, b int }
	type neighborEntry struct {
		peer  *layoutgraph.Node
		stage int
		dist  int
	}
	corridors := make(map[corridorKey][]leafBankEdge)
	var corridorKeys []corridorKey
	neighbors := make(map[*layoutgraph.Node][]neighborEntry, len(g.Nodes))
	maxCorridorEdges := 0
	hasEdgeLabels := false

	for _, e := range g.Edges {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if e.Label != nil {
			hasEdgeLabels = true
		}
		a, b, _ := e.DirectedEndpoints()
		sa, sb := pipe.stageOf[a], pipe.stageOf[b]
		le := leafBankEdge{fromStage: sa, toStage: sb, from: a, to: b}
		ck := corridorKey{sa, sb}
		if _, exists := corridors[ck]; !exists {
			corridorKeys = append(corridorKeys, ck)
		}
		corridors[ck] = append(corridors[ck], le)
		if len(corridors[ck]) > maxCorridorEdges {
			maxCorridorEdges = len(corridors[ck])
		}
		d := sb - sa
		if d < 0 {
			d = -d
		}
		neighbors[a] = append(neighbors[a], neighborEntry{peer: b, stage: sb, dist: d})
		neighbors[b] = append(neighbors[b], neighborEntry{peer: a, stage: sa, dist: d})
	}
	xsort.SharedFunc(corridorKeys, func(a, b corridorKey) int {
		if d := cmp.Compare(a.a, b.a); d != 0 {
			return d
		}
		return cmp.Compare(a.b, b.b)
	})

	nStages := len(pipe.stages)
	stageCorridors := make([][]corridorKey, nStages)
	for _, ck := range corridorKeys {
		stageCorridors[ck.a] = append(stageCorridors[ck.a], ck)
		stageCorridors[ck.b] = append(stageCorridors[ck.b], ck)
	}

	cols := make([][]*layoutgraph.Node, nStages)
	slotOf := make(map[*layoutgraph.Node]int, len(pipe.stageOf))
	normOf := make(map[*layoutgraph.Node]float64, len(pipe.stageOf))

	updateStageIndices := func(r int) {
		col := cols[r]
		nf := float64(len(col))
		for i, n := range col {
			slotOf[n] = i
			normOf[n] = (float64(i) + 0.5) / nf
		}
	}
	updateAllIndices := func() {
		for r := 0; r < nStages; r++ {
			updateStageIndices(r)
		}
	}

	evalCorridors := func(keys []corridorKey) (int64, float64, error) {
		var crossings int64
		span := 0.0
		for _, ck := range keys {
			ce := corridors[ck]
			for i := 0; i < len(ce); i++ {
				u1, v1 := slotOf[ce[i].from], slotOf[ce[i].to]
				span += math.Abs(normOf[ce[i].from] - normOf[ce[i].to])
				for j := i + 1; j < len(ce); j++ {
					if err := guard.Step(); err != nil {
						return 0, 0, err
					}
					u2, v2 := slotOf[ce[j].from], slotOf[ce[j].to]
					if (u1 < u2 && v1 > v2) || (u1 > u2 && v1 < v2) {
						crossings++
					}
				}
			}
		}
		return crossings, span, nil
	}

	sortStageBySide := func(r int, useUpstream, useMedian bool) {
		col := cols[r]
		type item struct {
			node  *layoutgraph.Node
			score float64
			orig  int
		}
		items := make([]item, len(col))
		var vals []float64
		for i, n := range col {
			vals = vals[:0]
			sumW, sumVW := 0.0, 0.0
			for _, nb := range neighbors[n] {
				if useUpstream && nb.stage >= r {
					continue
				}
				if !useUpstream && nb.stage <= r {
					continue
				}
				w := 1.0 / float64(max(1, nb.dist))
				pos := normOf[nb.peer]
				sumW += w
				sumVW += w * pos
				vals = append(vals, pos)
			}
			score := normOf[n]
			if sumW > 0 {
				if useMedian {
					xsort.Ordered(vals)
					m := len(vals) / 2
					if len(vals)%2 == 1 {
						score = vals[m]
					} else {
						score = (vals[m-1] + vals[m]) / 2.0
					}
				} else {
					score = sumVW / sumW
				}
			}
			items[i] = item{node: n, score: score, orig: i}
		}
		xsort.SharedFunc(items, func(a, b item) int {
			if math.Abs(a.score-b.score) > 1e-9 {
				return cmp.Compare(a.score, b.score)
			}
			return cmp.Compare(a.orig, b.orig)
		})
		for i, it := range items {
			col[i] = it.node
		}
		updateStageIndices(r)
	}

	siftAllStages := func() error {
		for pass := 0; pass < 6; pass++ {
			if err := guard.Step(); err != nil {
				return err
			}
			improved := false
			for r := 0; r < nStages; r++ {
				col := cols[r]
				if len(col) <= 1 {
					continue
				}
				curX, curS, err := evalCorridors(stageCorridors[r])
				if err != nil {
					return err
				}
				snapshot := append([]*layoutgraph.Node(nil), col...)
				for _, leaf := range snapshot {
					if err := guard.Step(); err != nil {
						return err
					}
					curIdx := slices.Index(col, leaf)
					if curIdx < 0 {
						continue
					}
					bestIdx := curIdx
					bestX, bestS := curX, curS
					copy(col[curIdx:], col[curIdx+1:])
					for target := 0; target < len(col); target++ {
						if target == curIdx {
							continue
						}
						copy(col[target+1:], col[target:len(col)-1])
						col[target] = leaf
						updateStageIndices(r)
						tx, ts, err := evalCorridors(stageCorridors[r])
						if err != nil {
							return err
						}
						if tx < bestX || (tx == bestX && ts+1e-8 < bestS) {
							bestX, bestS = tx, ts
							bestIdx = target
						}
						copy(col[target:], col[target+1:])
					}
					copy(col[bestIdx+1:], col[bestIdx:len(col)-1])
					col[bestIdx] = leaf
					updateStageIndices(r)
					if bestIdx != curIdx {
						curX, curS = bestX, bestS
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

	coordOrders := make([][]*layoutgraph.Node, nStages)
	idOrders := make([][]*layoutgraph.Node, nStages)
	for r, st := range pipe.stages {
		co := append([]*layoutgraph.Node(nil), st.leaves...)
		xsort.Func(co, func(a, b *layoutgraph.Node) int {
			pa, pb := a.TopLeft.X, b.TopLeft.X
			if horizontal {
				pa, pb = a.TopLeft.Y, b.TopLeft.Y
			}
			if d := cmp.Compare(pa, pb); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})
		coordOrders[r] = co

		io := append([]*layoutgraph.Node(nil), st.leaves...)
		xsort.Func(io, func(a, b *layoutgraph.Node) int {
			return cmp.Compare(a.ID, b.ID)
		})
		idOrders[r] = io
	}

	type startCfg struct {
		useID      bool
		reverse    bool
		useMedian  bool
		startRight bool
	}
	starts := []startCfg{
		{useID: false, reverse: false, useMedian: false, startRight: false},
		{useID: false, reverse: true, useMedian: true, startRight: true},
		{useID: true, reverse: false, useMedian: false, startRight: false},
		{useID: true, reverse: true, useMedian: true, startRight: true},
	}

	bestCols := make([][]*layoutgraph.Node, nStages)
	bestX := int64(math.MaxInt64)
	bestS := math.Inf(1)

	for _, cfg := range starts {
		if err := guard.Step(); err != nil {
			return false, err
		}
		src := coordOrders
		if cfg.useID {
			src = idOrders
		}
		for r := 0; r < nStages; r++ {
			cols[r] = append([]*layoutgraph.Node(nil), src[r]...)
			if cfg.reverse {
				slices.Reverse(cols[r])
			}
		}
		updateAllIndices()

		for pass := 0; pass < 10; pass++ {
			forward := (pass%2 == 0) != cfg.startRight
			if forward {
				for r := 1; r < nStages; r++ {
					sortStageBySide(r, true, cfg.useMedian)
				}
			} else {
				for r := nStages - 2; r >= 0; r-- {
					sortStageBySide(r, false, cfg.useMedian)
				}
			}
		}
		if err := siftAllStages(); err != nil {
			return false, err
		}
		cx, cs, err := evalCorridors(corridorKeys)
		if err != nil {
			return false, err
		}
		if cx < bestX || (cx == bestX && cs+1e-8 < bestS) {
			bestX, bestS = cx, cs
			for r := 0; r < nStages; r++ {
				bestCols[r] = append([]*layoutgraph.Node(nil), cols[r]...)
			}
		}
	}
	cols = bestCols
	updateAllIndices()

	leafGap := float64(layoutgraph.NodeGap)
	if hasEdgeLabels {
		leafGap = 30.0
	}
	leafCross := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.Height
		}
		return n.Width
	}
	leafFlow := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.Width
		}
		return n.Height
	}

	stageStacks := make([]float64, nStages)
	maxStack := 0.0
	for r, col := range cols {
		s := 0.0
		for i, l := range col {
			if i > 0 {
				s += leafGap
			}
			s += leafCross(l)
		}
		stageStacks[r] = s
		maxStack = math.Max(maxStack, s)
	}

	leafPos := make(map[*layoutgraph.Node]float64, len(pipe.stageOf))
	for r, col := range cols {
		slack := maxStack - stageStacks[r]
		cursor := slack / 2.0
		for _, l := range col {
			leafPos[l] = cursor
			cursor += leafCross(l) + leafGap
		}
	}

	solveMonotonicColumn := func(col []*layoutgraph.Node, targets []float64) {
		n := len(col)
		if n == 0 {
			return
		}
		off := make([]float64, n)
		for i := 1; i < n; i++ {
			off[i] = off[i-1] + leafCross(col[i-1]) + leafGap
		}
		type block struct {
			start, end int
			sum        float64
		}
		blocks := make([]block, 0, n)
		for i := 0; i < n; i++ {
			b := block{start: i, end: i, sum: targets[i] - off[i]}
			for len(blocks) > 0 {
				prev := blocks[len(blocks)-1]
				prevAvg := prev.sum / float64(prev.end-prev.start+1)
				curAvg := b.sum / float64(b.end-b.start+1)
				if prevAvg <= curAvg {
					break
				}
				b.start = prev.start
				b.sum += prev.sum
				blocks = blocks[:len(blocks)-1]
			}
			blocks = append(blocks, b)
		}
		for _, b := range blocks {
			avg := b.sum / float64(b.end-b.start+1)
			for i := b.start; i <= b.end; i++ {
				leafPos[col[i]] = math.Round(avg + off[i])
			}
		}
		// Enforce exact >= leafGap separation after rounding fractional heights.
		for i := 1; i < n; i++ {
			minPos := math.Ceil(leafPos[col[i-1]] + leafCross(col[i-1]) + leafGap)
			if leafPos[col[i]] < minPos {
				leafPos[col[i]] = minPos
			}
		}
		if leafPos[col[0]] < 0 {
			shift := -leafPos[col[0]]
			for _, l := range col {
				leafPos[l] += shift
			}
		}
		last := col[n-1]
		if end := leafPos[last] + leafCross(last); end > maxStack {
			shift := math.Min(leafPos[col[0]], end-maxStack)
			if shift > 0 {
				for _, l := range col {
					leafPos[l] -= shift
				}
			}
		}
	}

	for iter := 0; iter < 6; iter++ {
		if err := guard.Step(); err != nil {
			return false, err
		}
		for r := 0; r < nStages; r++ {
			col := cols[r]
			targets := make([]float64, len(col))
			for i, l := range col {
				if err := guard.Step(); err != nil {
					return false, err
				}
				sumW, sumY := 0.0, 0.0
				for _, nb := range neighbors[l] {
					w := 1.0 / float64(max(1, nb.dist))
					sumW += w
					sumY += w * (leafPos[nb.peer] + leafCross(nb.peer)/2.0)
				}
				if sumW > 0 {
					targets[i] = sumY/sumW - leafCross(l)/2.0
				} else {
					targets[i] = leafPos[l]
				}
			}
			solveMonotonicColumn(col, targets)
		}
	}

	stageGap := math.Round(math.Min(140, math.Max(80, 60+float64(maxCorridorEdges)*6)))
	if hasEdgeLabels {
		stageGap = math.Max(stageGap, 120)
	}

	flowStages := make([]int, nStages)
	for i := 0; i < nStages; i++ {
		if reverse {
			flowStages[i] = nStages - 1 - i
		} else {
			flowStages[i] = i
		}
	}

	type plannedGeom struct {
		node *layoutgraph.Node
		tl   geo.Point
		w, h float64
	}
	planned := make(map[*layoutgraph.Node]*plannedGeom, len(g.Nodes))

	makeScratchNode := func(orig *layoutgraph.Node, tl geo.Point, w, h float64) *layoutgraph.Node {
		sn := layoutgraph.NewNode(orig.ID, w, h)
		if st := orig.ShapeType(); st != "" {
			sn.SetShape(st)
		}
		sn.TopLeft = tl.Copy()
		sn.Label = orig.Label
		sn.Icon = orig.Icon
		sn.Is3D = orig.Is3D
		sn.IsMultiple = orig.IsMultiple
		sn.LoopOffsets = orig.LoopOffsets
		sn.DesiredWidth = orig.DesiredWidth
		sn.DesiredHeight = orig.DesiredHeight
		return sn
	}

	flowCursor := 0.0
	minAllX, minAllY := math.Inf(1), math.Inf(1)
	maxAllX, maxAllY := math.Inf(-1), math.Inf(-1)

	for _, r := range flowStages {
		if err := guard.Step(); err != nil {
			return false, err
		}
		st := pipe.stages[r]
		col := cols[r]
		maxLeafFlow := 0.0
		for _, l := range col {
			maxLeafFlow = math.Max(maxLeafFlow, leafFlow(l))
		}
		for _, l := range col {
			lf := leafFlow(l)
			flowOff := math.Round((maxLeafFlow - lf) / 2.0)
			var pt geo.Point
			if horizontal {
				pt = geo.Point{X: flowOff, Y: leafPos[l]}
			} else {
				pt = geo.Point{X: leafPos[l], Y: flowOff}
			}
			planned[l] = &plannedGeom{node: l, tl: pt, w: l.Width, h: l.Height}
		}

		// Fit bank and enclosing wrappers bottom-up using fresh scratch nodes so
		// each scratch node's Shape binds to its own Box (not the live node's Box).
		var scFrame *layoutgraph.Node
		for wi := len(st.wrappers) - 1; wi >= 0; wi-- {
			c := st.wrappers[wi]
			kids := g.Containers[c]
			scratchKids := make([]*layoutgraph.Node, 0, len(kids))
			for _, k := range kids {
				pg := planned[k]
				scratchKids = append(scratchKids, makeScratchNode(k, pg.tl, pg.w, pg.h))
			}
			tl, br := layoutgraph.Nodes(scratchKids).BoundingBox()
			if tl == nil || br == nil {
				return false, nil
			}
			pad := g.ContainerPadding(c, false)
			sc := makeScratchNode(c, geo.Point{}, c.Width, c.Height)
			sc.FitToBoundingBox(tl, br, pad)
			inside := sc.InsidePlacement(br.X-tl.X, br.Y-tl.Y, pad)
			pos := geo.Point{X: math.Round(tl.X - inside.X), Y: math.Round(tl.Y - inside.Y)}
			sc.TopLeft = pos.Copy()
			planned[c] = &plannedGeom{node: c, tl: pos, w: sc.Width, h: sc.Height}
			if wi == 0 {
				scFrame = sc
			}
		}

		f := st.frame
		fp := planned[f]
		fl, ft, fr, fb := shapeMargins(scFrame)
		var dx, dy float64
		if horizontal {
			dx = math.Round(flowCursor + fl - fp.tl.X)
		} else {
			dy = math.Round(flowCursor + ft - fp.tl.Y)
		}
		for _, w := range st.wrappers {
			pg := planned[w]
			pg.tl.X += dx
			pg.tl.Y += dy
		}
		for _, l := range col {
			pg := planned[l]
			pg.tl.X += dx
			pg.tl.Y += dy
		}
		minAllX = math.Min(minAllX, fp.tl.X-fl)
		minAllY = math.Min(minAllY, fp.tl.Y-ft)
		maxAllX = math.Max(maxAllX, fp.tl.X+fp.w+fr)
		maxAllY = math.Max(maxAllY, fp.tl.Y+fp.h+fb)
		if horizontal {
			flowCursor = fp.tl.X + fp.w + fr + stageGap
		} else {
			flowCursor = fp.tl.Y + fp.h + fb + stageGap
		}
	}

	if maxAllX-minAllX > limits.MaxGraphSize || maxAllY-minAllY > limits.MaxGraphSize {
		return false, nil
	}
	if err := guard.Finish(); err != nil {
		return false, err
	}

	// Commit atomically: strip derived cluster, tree, near, and hierarchy
	// metadata and apply all planned geometries.
	for _, n := range g.Nodes {
		n.Cluster = nil
		if len(n.Nears) > 0 {
			n.Nears = nil
		}
		if n.Hierarchy != nil {
			delete(n.Hierarchy.Levels(), n)
			n.Hierarchy = nil
		}
		if pg := planned[n]; pg != nil {
			n.TopLeft = pg.tl.Copy()
			n.Width = pg.w
			n.Height = pg.h
		}
	}
	clear(g.Clusters)
	clear(g.Trees)
	clear(g.NodeToTree)
	return true, nil
}
