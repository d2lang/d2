package hierarchy

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// compoundScopeResult holds the laid-out Sugiyama geometry of a single container
// scope (nil = root, or a non-empty container node) in coordinates relative to
// that scope's own top-left origin until translated to final world space.
type compoundScopeResult struct {
	scope        *layoutgraph.Node
	levels       [][]*denseNode
	allNodes     []*denseNode
	realToDense  map[*layoutgraph.Node]*denseNode
	chains       []*denseEdgeChain
	rankBands    [][2]float64
	gapBounds    [][2]float64
	exitChain    map[*layoutgraph.Edge][]*denseNode
	entryChain   map[*layoutgraph.Edge][]*denseNode
	childOffsets map[*layoutgraph.Node]geo.Point
	fitW, fitH   float64
	contentW     float64
	contentH     float64
	padLeft      float64
	padTop       float64
	padRight     float64
	padBot       float64
	crossings    int64
}

// layoutDenseCompound runs a recursive bottom-up Sugiyama layout with
// boundary-aligned crossing refinement and unified obstacle-free funnel spline
// routing for directed graphs that contain nested containers.
func layoutDenseCompound(
	ctx context.Context,
	g *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	opts DenseLayeredOptions,
	guard *limits.WorkGuard,
) (DenseLayoutStats, bool, error) {
	var stats DenseLayoutStats
	dir := g.Direction(nil)
	if dir == geo.NONE {
		return stats, false, nil
	}
	horizontal := dir.IsHorizontal()
	reversedFlow := dir == geo.Top || dir == geo.Left
	flowSign := 1.0
	if reversedFlow {
		flowSign = -1.0
	}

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

	isAncestor := func(anc, desc *layoutgraph.Node) bool {
		if anc == nil {
			return desc != nil
		}
		for cur := desc; cur != nil; cur = cur.Container {
			if cur == anc {
				return true
			}
		}
		return false
	}
	directChildUnder := func(n, scope *layoutgraph.Node) *layoutgraph.Node {
		for cur := n; cur != nil; cur = cur.Container {
			if cur.Container == scope {
				return cur
			}
		}
		return nil
	}
	lcaScope := func(a, b *layoutgraph.Node) *layoutgraph.Node {
		anc := make(map[*layoutgraph.Node]bool)
		for cur := a.Container; cur != nil; cur = cur.Container {
			anc[cur] = true
		}
		for cur := b.Container; cur != nil; cur = cur.Container {
			if anc[cur] {
				return cur
			}
		}
		return nil
	}

	// Classify every visible non-loop edge by its LCA scope and reject ancestor-descendant edges.
	edgesByLCA := make(map[*layoutgraph.Node][]*layoutgraph.Edge)
	var allNonLoopEdges []*layoutgraph.Edge
	for _, e := range g.Edges {
		if e == nil || e.IsLoop() || e.IsInvisible || e.From == nil || e.To == nil {
			continue
		}
		if isAncestor(e.From, e.To) || isAncestor(e.To, e.From) {
			return stats, false, nil
		}
		lca := lcaScope(e.From, e.To)
		edgesByLCA[lca] = append(edgesByLCA[lca], e)
		allNonLoopEdges = append(allNonLoopEdges, e)
	}

	// Step 1: Coarse top-down ranking of every scope so interior layouts know
	// which side (forward exit vs backward entry) each cross-boundary edge uses.
	scopeRankOfChild := make(map[*layoutgraph.Node]int)
	var coarseRankScope func(scope *layoutgraph.Node) error
	coarseRankScope = func(scope *layoutgraph.Node) error {
		children := append([]*layoutgraph.Node(nil), g.Containers[scope]...)
		if len(children) == 0 {
			return nil
		}
		xsort.Func(children, func(a, b *layoutgraph.Node) int {
			if d := cmp.Compare(orderOf(a.ID), orderOf(b.ID)); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})
		ranks, err := rankScopeChildren(ctx, children, edgesByLCA[scope], directChildUnder, scope, declOrder, guard)
		if err != nil {
			return err
		}
		for _, ch := range children {
			scopeRankOfChild[ch] = ranks[ch]
			if ch.IsContainer() && len(g.Containers[ch]) > 0 {
				if err := coarseRankScope(ch); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := coarseRankScope(nil); err != nil {
		return stats, false, err
	}

	type boundaryEdgeRef struct {
		edge        *layoutgraph.Edge
		localChild  *layoutgraph.Node
		exitForward bool
	}
	boundaryOf := make(map[*layoutgraph.Node][]boundaryEdgeRef)
	for _, e := range allNonLoopEdges {
		lca := lcaScope(e.From, e.To)
		aTop := directChildUnder(e.From, lca)
		bTop := directChildUnder(e.To, lca)
		if aTop == nil || bTop == nil || aTop == bTop {
			continue
		}
		aForward := scopeRankOfChild[aTop] <= scopeRankOfChild[bTop]
		for cur := e.From; cur != nil && cur != aTop; cur = cur.Container {
			if parent := cur.Container; parent != nil && parent != lca {
				boundaryOf[parent] = append(boundaryOf[parent], boundaryEdgeRef{e, cur, aForward})
			}
		}
		for cur := e.To; cur != nil && cur != bTop; cur = cur.Container {
			if parent := cur.Container; parent != nil && parent != lca {
				boundaryOf[parent] = append(boundaryOf[parent], boundaryEdgeRef{e, cur, !aForward})
			}
		}
	}

	scopeSpacing := func(scope *layoutgraph.Node) (nodeGap, baseRankGap float64, hasChildContainers bool) {
		for _, ch := range g.Containers[scope] {
			if ch.IsContainer() {
				hasChildContainers = true
				break
			}
		}
		nodeGap, baseRankGap = opts.NodeGap, opts.RankGap
		if scope != nil && !hasChildContainers {
			nodeGap = min(nodeGap, 40.0)
			baseRankGap = min(baseRankGap, 58.0)
		} else if hasChildContainers {
			nodeGap = max(nodeGap, 56.0)
			baseRankGap = max(baseRankGap, 78.0)
		}
		return nodeGap, baseRankGap, hasChildContainers
	}

	// Step 2: Bottom-up recursive Sugiyama layout of every container scope.
	scopeResults := make(map[*layoutgraph.Node]*compoundScopeResult)
	// Detours from different scopes can compete for the same obstacle lane.
	// Keep the bottom-up traversal so local edges consistently claim lanes
	// before enclosing routes. Store keys because refinement can replace results.
	scopeOrder := make([]*layoutgraph.Node, 0, len(g.Containers))

	layoutSingleScope := func(
		scope *layoutgraph.Node,
		anchorCross map[*layoutgraph.Node][]float64,
		anchorEdgeCross map[*layoutgraph.Edge]float64,
	) (*compoundScopeResult, error) {
		children := append([]*layoutgraph.Node(nil), g.Containers[scope]...)
		xsort.Func(children, func(a, b *layoutgraph.Node) int {
			if d := cmp.Compare(orderOf(a.ID), orderOf(b.ID)); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})
		if len(children) == 0 {
			return &compoundScopeResult{scope: scope}, nil
		}
		for _, ch := range children {
			if ch.IsContainer() && len(g.Containers[ch]) == 0 {
				if ch.Width <= 0 {
					ch.Width = 100
				}
				if ch.Height <= 0 {
					ch.Height = 66
				}
			}
		}

		maxLvl := 0
		for _, ch := range children {
			maxLvl = max(maxLvl, scopeRankOfChild[ch])
		}
		levelCount := maxLvl + 1
		levels, allNodes, realToDense, chains := buildDenseChains(
			children,
			func(n *layoutgraph.Node) int { return scopeRankOfChild[n] },
			levelCount,
			edgesByLCA[scope],
			func(n *layoutgraph.Node) *layoutgraph.Node { return directChildUnder(n, scope) },
			horizontal,
		)
		addDummy := func(lvl int) *denseNode {
			d := &denseNode{idx: len(allNodes), level: lvl, order: len(levels[lvl]), isDummy: true, crossSize: denseDummyCrossSize}
			allNodes = append(allNodes, d)
			levels[lvl] = append(levels[lvl], d)
			return d
		}

		// Attach virtual boundary exit/entry dummy chains for interior cross-container edges.
		exitChain := make(map[*layoutgraph.Edge][]*denseNode)
		entryChain := make(map[*layoutgraph.Edge][]*denseNode)
		entryDummyEdge := make(map[*denseNode]*layoutgraph.Edge)
		if scope != nil && levelCount > 1 {
			for _, bref := range boundaryOf[scope] {
				dn := realToDense[bref.localChild]
				if dn == nil {
					continue
				}
				if bref.exitForward && dn.level < levelCount-1 {
					if _, exists := exitChain[bref.edge]; exists {
						continue
					}
					dums := make([]*denseNode, 0, levelCount-1-dn.level)
					prev := dn
					for lvl := dn.level + 1; lvl < levelCount; lvl++ {
						d := addDummy(lvl)
						prev.down = append(prev.down, d)
						d.up = append(d.up, prev)
						dums = append(dums, d)
						prev = d
					}
					exitChain[bref.edge] = dums
				} else if !bref.exitForward && dn.level > 0 {
					if _, exists := entryChain[bref.edge]; exists {
						continue
					}
					dums := make([]*denseNode, dn.level)
					for lvl := 0; lvl < dn.level; lvl++ {
						d := addDummy(lvl)
						dums[lvl] = d
						entryDummyEdge[d] = bref.edge
						if lvl > 0 {
							dums[lvl-1].down = append(dums[lvl-1].down, d)
							d.up = append(d.up, dums[lvl-1])
						}
					}
					last := dums[len(dums)-1]
					last.down = append(last.down, dn)
					dn.up = append(dn.up, last)
					entryChain[bref.edge] = dums
				}
			}
		}

		// Apply upstream external anchor hints to rank-0 children and entry dummies.
		if len(anchorCross) > 0 || len(anchorEdgeCross) > 0 {
			for r := range levels {
				row := levels[r]
				type keyed struct {
					dn   *denseNode
					hint float64
					has  bool
					orig int
				}
				items := make([]keyed, len(row))
				hasHint := false
				for i, dn := range row {
					sum, cnt := 0.0, 0
					if dn.real != nil {
						for _, x := range anchorCross[dn.real] {
							sum += x
							cnt++
						}
					} else if eRef := entryDummyEdge[dn]; eRef != nil {
						if x, ok := anchorEdgeCross[eRef]; ok {
							sum, cnt = x, 1
						}
					}
					if cnt > 0 {
						hasHint = true
						items[i] = keyed{dn, sum / float64(cnt), true, i}
					} else {
						items[i] = keyed{dn: dn, orig: i}
					}
				}
				if hasHint {
					sort.Slice(items, func(i, j int) bool {
						if items[i].has != items[j].has {
							return items[i].has
						}
						if items[i].has && items[i].hint != items[j].hint {
							return items[i].hint < items[j].hint
						}
						return items[i].orig < items[j].orig
					})
					for i, it := range items {
						row[i] = it.dn
						it.dn.order = i
					}
				}
			}
		}

		if levelCount >= 2 {
			if len(anchorCross) > 0 || len(anchorEdgeCross) > 0 {
				if err := optimizeAnchoredCrossings(ctx, levels, guard); err != nil {
					return nil, err
				}
			} else {
				if err := optimizeDenseCrossings(ctx, levels, guard); err != nil {
					return nil, err
				}
			}
			// Keep degree-0 unanchored siblings at the outer edge of their rank so
			// isolated nodes never split an active edge/dummy corridor.
			for r, row := range levels {
				if len(row) <= 1 {
					continue
				}
				var active, isolated []*denseNode
				for _, dn := range row {
					if !dn.isDummy && len(dn.up) == 0 && len(dn.down) == 0 && (dn.real == nil || len(anchorCross[dn.real]) == 0) {
						isolated = append(isolated, dn)
					} else {
						active = append(active, dn)
					}
				}
				if len(isolated) > 0 && len(active) > 0 {
					copy(levels[r], append(active, isolated...))
					for i, dn := range levels[r] {
						dn.order = i
					}
				}
			}
		}
		_, compCross, _ := countDenseCrossings(levels)

		nodeGap, baseRankGap, hasChildContainers := scopeSpacing(scope)
		if err := assignDenseCrossCoords(ctx, levels, allNodes, nodeGap, guard); err != nil {
			return nil, err
		}

		rankBands, _, totalRankSpan := assignDenseRankPositions(
			levels, allNodes, chains, baseRankGap, horizontal, reversedFlow,
			func(_, gapEdgeCount int, baseGap float64) float64 {
				if hasChildContainers && gapEdgeCount >= 8 {
					return min(140.0, 66.0+float64(gapEdgeCount)*2.8)
				}
				return baseGap
			},
		)

		minCross, maxCross := math.Inf(1), math.Inf(-1)
		for _, dn := range allNodes {
			minCross = min(minCross, dn.crossPos-dn.crossSize/2)
			maxCross = max(maxCross, dn.crossPos+dn.crossSize/2)
		}
		if !math.IsInf(minCross, 1) && minCross != 0 {
			for _, dn := range allNodes {
				dn.crossPos -= minCross
			}
			maxCross -= minCross
		}
		contentW, contentH := max(0.0, maxCross), max(0.0, totalRankSpan)
		if horizontal {
			contentW, contentH = contentH, contentW
		}

		res := &compoundScopeResult{
			scope:        scope,
			levels:       levels,
			allNodes:     allNodes,
			realToDense:  realToDense,
			chains:       chains,
			rankBands:    rankBands,
			exitChain:    exitChain,
			entryChain:   entryChain,
			childOffsets: make(map[*layoutgraph.Node]geo.Point, len(children)),
			contentW:     contentW,
			contentH:     contentH,
			crossings:    compCross,
		}

		if scope != nil {
			padL, padR, padT, padB := 34.0, 34.0, 34.0, 34.0
			isPkg := scope.Shape != nil && scope.Shape.GetType() == shape.PACKAGE_TYPE
			lblW := 0.0
			if scope.Label != nil && !scope.Label.Position.IsOutside() {
				lblH := scope.Label.Height + 2*label.PADDING + 12.0
				lblW = scope.Label.Width + 2*label.PADDING + 24.0
				inPkgTab := isPkg && (scope.Label.Position == label.InsideTopLeft || scope.Label.Position == label.InsideTopCenter)
				if !inPkgTab {
					switch scope.Label.Position {
					case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight:
						padB = max(padB, lblH)
					case label.InsideMiddleLeft:
						padL = max(padL, lblW)
					case label.InsideMiddleRight:
						padR = max(padR, lblW)
					default:
						padT = max(padT, lblH)
					}
				}
				if contentW+padL+padR < lblW {
					extra := math.Ceil((lblW - (contentW + padL + padR)) / 2)
					padL += extra
					padR += extra
				}
			}
			if scope.Shape != nil && !scope.Shape.IsRectangular() {
				fitW, fitH := scope.Shape.GetDimensionsToFit(contentW, contentH, padL+padR, padT+padB)
				fitW, fitH = math.Round(max(fitW, lblW)), math.Round(fitH)
				inner := shape.NewShape(scope.Shape.GetType(), geo.NewBox(geo.NewPoint(0, 0), fitW, fitH)).GetInnerBox()
				offX := math.Round(inner.TopLeft.X + max(padL, (inner.Width-contentW)/2))
				offY := math.Round(inner.TopLeft.Y + max(padT, (inner.Height-contentH)/2))
				if offX+contentW > fitW-8 {
					offX = math.Round(inner.TopLeft.X + max(0.0, (inner.Width-contentW)/2))
				}
				if offY+contentH > fitH-8 {
					offY = math.Round(inner.TopLeft.Y + max(0.0, (inner.Height-contentH)/2))
				}
				res.padLeft, res.padTop = offX, offY
				res.padRight, res.padBot = max(0.0, fitW-contentW-offX), max(0.0, fitH-contentH-offY)
				res.fitW, res.fitH = fitW, fitH
			} else {
				res.padLeft, res.padRight, res.padTop, res.padBot = padL, padR, padT, padB
				res.fitW, res.fitH = math.Round(contentW+padL+padR), math.Round(contentH+padT+padB)
			}
		}

		for _, dn := range allNodes {
			if dn.isDummy || dn.real == nil {
				continue
			}
			cx, cy := dn.crossPos, dn.rankPos
			if horizontal {
				cx, cy = dn.rankPos, dn.crossPos
			}
			res.childOffsets[dn.real] = geo.Point{X: math.Round(res.padLeft + cx - dn.real.Width/2), Y: math.Round(res.padTop + cy - dn.real.Height/2)}
		}
		return res, nil
	}

	var buildBottomUp func(scope *layoutgraph.Node) error
	buildBottomUp = func(scope *layoutgraph.Node) error {
		for _, ch := range g.Containers[scope] {
			if ch.IsContainer() && len(g.Containers[ch]) > 0 {
				if err := buildBottomUp(ch); err != nil {
					return err
				}
			}
		}
		res, err := layoutSingleScope(scope, nil, nil)
		if err != nil {
			return err
		}
		if scope != nil {
			scope.Width, scope.Height = res.fitW, res.fitH
		}
		scopeResults[scope] = res
		scopeOrder = append(scopeOrder, scope)
		return nil
	}
	if err := buildBottomUp(nil); err != nil {
		return stats, false, err
	}

	commitWorldCoords := func() {
		var applyScope func(scope *layoutgraph.Node, ox, oy float64)
		applyScope = func(scope *layoutgraph.Node, ox, oy float64) {
			res := scopeResults[scope]
			if res == nil {
				return
			}
			for _, ch := range g.Containers[scope] {
				off := res.childOffsets[ch]
				ch.TopLeft = geo.NewPoint(ox+off.X, oy+off.Y)
				if ch.IsContainer() && len(g.Containers[ch]) > 0 {
					applyScope(ch, ch.TopLeft.X, ch.TopLeft.Y)
				}
			}
		}
		applyScope(nil, 0, 0)
	}
	commitWorldCoords()

	// Step 3: Top-down boundary-aligned interior & downstream-rank refinement.
	alignDownstreamRank := func(scope *layoutgraph.Node, res *compoundScopeResult, nextRank int) {
		nextRow := res.levels[nextRank]
		if len(nextRow) <= 1 {
			return
		}
		type rowKey struct {
			dn   *denseNode
			sum  float64
			cnt  int
			orig int
		}
		items := make([]rowKey, len(nextRow))
		idxOf := make(map[*denseNode]int, len(nextRow))
		for i, dn := range nextRow {
			items[i] = rowKey{dn: dn, orig: i}
			idxOf[dn] = i
		}
		hasDeepUpstream := false
		for _, ch := range res.chains {
			if ch.flat {
				continue
			}
			pos, ok := idxOf[ch.nodes[len(ch.nodes)-1]]
			if !ok {
				continue
			}
			topReal := ch.edge.From
			if ch.reversed {
				topReal = ch.edge.To
			}
			if topReal == nil || topReal.TopLeft == nil {
				continue
			}
			if topReal.Container != scope {
				hasDeepUpstream = true
			}
			px := topReal.TopLeft.X + topReal.Width/2
			if horizontal {
				px = topReal.TopLeft.Y + topReal.Height/2
			}
			items[pos].sum += px
			items[pos].cnt++
		}
		if !hasDeepUpstream {
			return
		}
		sort.Slice(items, func(i, j int) bool {
			aHas, bHas := items[i].cnt > 0, items[j].cnt > 0
			if aHas != bHas {
				return aHas
			}
			if aHas {
				ma, mb := items[i].sum/float64(items[i].cnt), items[j].sum/float64(items[j].cnt)
				if ma != mb {
					return ma < mb
				}
			}
			return items[i].orig < items[j].orig
		})
		changed := false
		for i, it := range items {
			if nextRow[i] != it.dn {
				changed = true
				break
			}
		}
		if !changed {
			return
		}
		savedRow := slices.Clone(nextRow)
		_, oldCross, _ := countDenseCrossings(res.levels)
		for i, it := range items {
			nextRow[i] = it.dn
			it.dn.order = i
		}
		rollbackRow := func() {
			copy(nextRow, savedRow)
			for i, n := range nextRow {
				n.order = i
			}
		}
		if _, newCross, _ := countDenseCrossings(res.levels); newCross > oldCross {
			rollbackRow()
			return
		}
		savedPos := make([]float64, len(res.allNodes))
		for i, n := range res.allNodes {
			savedPos[i] = n.crossPos
		}
		nodeGap, _, _ := scopeSpacing(scope)
		if err := assignDenseCrossCoords(ctx, res.levels, res.allNodes, nodeGap, guard); err != nil {
			rollbackRow()
			for i, n := range res.allNodes {
				n.crossPos = savedPos[i]
			}
			return
		}
		minC, maxC := math.Inf(1), math.Inf(-1)
		for _, n := range res.allNodes {
			minC, maxC = min(minC, n.crossPos-n.crossSize/2), max(maxC, n.crossPos+n.crossSize/2)
		}
		newSpan, origSpan := max(0.0, maxC-minC), res.contentW
		if horizontal {
			origSpan = res.contentH
		}
		if scope != nil && newSpan > origSpan+0.5 {
			rollbackRow()
			for i, n := range res.allNodes {
				n.crossPos = savedPos[i]
			}
			return
		}
		if !math.IsInf(minC, 1) && minC != 0 {
			for _, n := range res.allNodes {
				n.crossPos -= minC
			}
		}
		if horizontal {
			res.contentH = newSpan
		} else {
			res.contentW = newSpan
		}
		for _, n := range res.allNodes {
			if n.isDummy || n.real == nil {
				continue
			}
			cx, cy := n.crossPos, n.rankPos
			if horizontal {
				cx, cy = n.rankPos, n.crossPos
			}
			res.childOffsets[n.real] = geo.Point{X: math.Round(res.padLeft + cx - n.real.Width/2), Y: math.Round(res.padTop + cy - n.real.Height/2)}
		}
		commitWorldCoords()
	}

	var refineTopDown func(scope *layoutgraph.Node) error
	refineTopDown = func(scope *layoutgraph.Node) error {
		res := scopeResults[scope]
		if res == nil {
			return nil
		}
		for r := 0; r < len(res.levels); r++ {
			for _, dn := range res.levels[r] {
				if dn.isDummy || dn.real == nil || !dn.real.IsContainer() || len(g.Containers[dn.real]) == 0 {
					continue
				}
				c := dn.real
				if r > 0 {
					nodeHints := make(map[*layoutgraph.Node][]float64)
					edgeHints := make(map[*layoutgraph.Edge]float64)
					for _, bref := range boundaryOf[c] {
						if bref.exitForward {
							continue
						}
						peer := bref.edge.From
						if isAncestor(c, peer) {
							peer = bref.edge.To
						}
						if peer == nil || peer.TopLeft == nil {
							continue
						}
						peerCross := peer.TopLeft.X + peer.Width/2
						if horizontal {
							peerCross = peer.TopLeft.Y + peer.Height/2
						}
						nodeHints[bref.localChild] = append(nodeHints[bref.localChild], peerCross)
						edgeHints[bref.edge] = peerCross
					}
					if len(nodeHints) > 0 || len(edgeHints) > 0 {
						oldW, oldH := c.Width, c.Height
						refined, err := layoutSingleScope(c, nodeHints, edgeHints)
						if err == nil && refined != nil && refined.fitW <= oldW && refined.fitH <= oldH {
							extraX := math.Round((oldW - refined.fitW) / 2)
							extraY := math.Round((oldH - refined.fitH) / 2)
							if extraX > 0 {
								refined.padLeft += extraX
								refined.padRight += oldW - refined.fitW - extraX
							}
							if extraY > 0 {
								refined.padTop += extraY
								refined.padBot += oldH - refined.fitH - extraY
							}
							refined.fitW, refined.fitH = oldW, oldH
							for ch, off := range refined.childOffsets {
								refined.childOffsets[ch] = geo.Point{X: off.X + max(0, extraX), Y: off.Y + max(0, extraY)}
							}
							scopeResults[c] = refined
							commitWorldCoords()
						}
					}
				}
				if err := refineTopDown(c); err != nil {
					return err
				}
			}
			if r+1 < len(res.levels) {
				alignDownstreamRank(scope, res, r+1)
			}
		}
		return nil
	}
	if err := refineTopDown(nil); err != nil {
		return stats, false, err
	}

	// Translate every scope's denseNodes and rankBands into final world space.
	for _, scope := range scopeOrder {
		res := scopeResults[scope]
		var ox, oy float64
		if scope != nil && scope.TopLeft != nil {
			ox, oy = scope.TopLeft.X+res.padLeft, scope.TopLeft.Y+res.padTop
		}
		cOff, rOff := ox, oy
		if horizontal {
			cOff, rOff = oy, ox
		}
		for _, dn := range res.allNodes {
			dn.crossPos += cOff
			dn.rankPos += rOff
		}
		for r := range res.rankBands {
			res.rankBands[r][0] += rOff
			res.rankBands[r][1] += rOff
		}
		res.gapBounds = make([][2]float64, max(0, len(res.rankBands)-1))
		for r := range res.gapBounds {
			res.gapBounds[r] = [2]float64{res.rankBands[r][1], res.rankBands[r+1][0]}
		}
		stats.Crossings += res.crossings
	}

	// Step 4: Route all intra-scope and cross-container edges in unified world space.
	if err := routeCompoundDenseEdges(g, scopeOrder, scopeResults, isAncestor, horizontal, reversedFlow, flowSign, opts.RouteStyle); err != nil {
		return stats, false, err
	}

	if tl, br := g.BoundingBox(); tl != nil && br != nil {
		if br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize {
			return stats, false, nil
		}
		if tl.X != 0 || tl.Y != 0 {
			dx, dy := -tl.X, -tl.Y
			for _, n := range g.Nodes {
				n.Translate(dx, dy)
			}
			for _, e := range g.Edges {
				for _, pt := range e.Points {
					pt.X += dx
					pt.Y += dy
				}
			}
		}
	}

	if err := guard.Finish(); err != nil {
		return stats, false, err
	}
	return stats, true, nil
}

func rankScopeChildren(
	ctx context.Context,
	children []*layoutgraph.Node,
	scopeEdges []*layoutgraph.Edge,
	directChildUnder func(n, scope *layoutgraph.Node) *layoutgraph.Node,
	scope *layoutgraph.Node,
	declOrder map[layoutgraph.EntityID]int,
	guard *limits.WorkGuard,
) (map[*layoutgraph.Node]int, error) {
	ranks := make(map[*layoutgraph.Node]int, len(children))
	if len(children) <= 1 || len(scopeEdges) == 0 {
		return ranks, nil
	}
	tmp := layoutgraph.NewGraph()
	tmp.Directions[nil] = geo.Bottom
	childToTmp := make(map[*layoutgraph.Node]*layoutgraph.Node, len(children))
	tmpToChild := make(map[*layoutgraph.Node]*layoutgraph.Node, len(children))
	tmpDecl := make(map[layoutgraph.EntityID]int, len(children))
	keepIDs := len(junctionSpans(ctx)) > 0
	for i, ch := range children {
		tn := layoutgraph.NewNode(ch.ID, max(10.0, ch.Width), max(10.0, ch.Height))
		if keepIDs {
			tn.D2ID = ch.D2ID
		}
		tmp.AddNewNodeToContainer(nil, tn)
		childToTmp[ch], tmpToChild[tn] = tn, ch
		if ord, ok := declOrder[ch.ID]; ok {
			tmpDecl[tn.ID] = ord
		} else {
			tmpDecl[tn.ID] = i
		}
	}
	hasEdge := false
	pairOrigEndpoints := make(map[directedNodePair]map[[2]layoutgraph.EntityID]struct{})
	for _, e := range scopeEdges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		u := childToTmp[directChildUnder(e.From, scope)]
		v := childToTmp[directChildUnder(e.To, scope)]
		if u == nil || v == nil || u == v {
			continue
		}
		te := tmp.Connect(u, v)
		te.ID = e.ID
		te.SourceArrowhead, te.TargetArrowhead = e.SourceArrowhead, e.TargetArrowhead
		hasEdge = true
		if origFrom, origTo, directed := e.DirectedEndpoints(); directed && origFrom != origTo {
			fu, tv := u, v
			if origFrom == e.To {
				fu, tv = v, u
			}
			dp := directedNodePair{fu, tv}
			seenOrig := pairOrigEndpoints[dp]
			if seenOrig == nil {
				seenOrig = make(map[[2]layoutgraph.EntityID]struct{})
				pairOrigEndpoints[dp] = seenOrig
			}
			seenOrig[[2]layoutgraph.EntityID{origFrom.ID, origTo.ID}] = struct{}{}
		}
	}
	if !hasEdge {
		return ranks, nil
	}
	pairWeights := buildDirectedPairWeights(pairOrigEndpoints)
	components, journal, err := tmp.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, guard)
	if err != nil {
		return nil, err
	}
	defer journal.Restore()

	placer := directedScopePlacer{g: tmp, guard: guard, declOrder: tmpDecl}
	for _, comp := range components {
		if len(comp.Nodes) <= 1 {
			continue
		}
		if err := chargeHierarchySort(guard, len(comp.Nodes)); err != nil {
			return nil, err
		}
		xsort.Func(comp.Nodes, func(a, b *layoutgraph.Node) int {
			if d := cmp.Compare(placer.orderOf(a.ID), placer.orderOf(b.ID)); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})
		h, ok, err := placer.rankDirectedComponentWeighted(ctx, comp, pairWeights)
		if err != nil {
			return nil, err
		}
		if ok && h != nil {
			for tn, lvl := range h.Levels() {
				if orig := tmpToChild[tn]; orig != nil {
					ranks[orig] = lvl
				}
			}
		}
	}
	return ranks, nil
}

func routeCompoundDenseEdges(
	g *layoutgraph.Graph,
	scopeOrder []*layoutgraph.Node,
	scopeResults map[*layoutgraph.Node]*compoundScopeResult,
	isAncestor func(anc, desc *layoutgraph.Node) bool,
	horizontal bool,
	reversedFlow bool,
	flowSign float64,
	style DenseRouteStyle,
) error {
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

	splineCtxByScope := make(map[*layoutgraph.Node]*denseSplineContext, len(scopeResults))
	for _, scope := range scopeOrder {
		res := scopeResults[scope]
		if len(res.levels) > 0 {
			splineCtxByScope[scope] = buildDenseSplineContext(res.levels, res.rankBands, horizontal, flowSign)
		}
	}

	allObs := make([]obsBox, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n != nil && n.TopLeft != nil && n.Width > 0 && n.Height > 0 && !n.IsInvisible {
			allObs = append(allObs, makeObsBox(n, horizontal, flowSign))
		}
	}

	// 1. Partition intra-scope and cross-container edges, then unify face-port
	// spreading across both sets so arrowheads incident to the same (node, face)
	// never stack on top of one another.
	type scopeIntraEntry struct {
		scope *layoutgraph.Node
		res   *compoundScopeResult
		intra []*denseEdgeChain
	}
	var scopeIntras []scopeIntraEntry
	var crossChains []struct {
		lca   *layoutgraph.Node
		chain *denseEdgeChain
	}
	var allRoutedChains []*denseEdgeChain
	for _, scope := range scopeOrder {
		res := scopeResults[scope]
		if len(res.chains) == 0 {
			continue
		}
		var intra []*denseEdgeChain
		for _, ch := range res.chains {
			allRoutedChains = append(allRoutedChains, ch)
			if ch.edge.From.Container == scope && ch.edge.To.Container == scope {
				intra = append(intra, ch)
			} else {
				crossChains = append(crossChains, struct {
					lca   *layoutgraph.Node
					chain *denseEdgeChain
				}{scope, ch})
			}
		}
		if len(intra) > 0 {
			scopeIntras = append(scopeIntras, scopeIntraEntry{scope: scope, res: res, intra: intra})
		}
	}

	ceList := make([]denseCrossSpec, len(crossChains))
	for i, item := range crossChains {
		e := item.chain.edge
		topN, botN, rev := e.From, e.To, item.chain.reversed
		if rev {
			topN, botN = e.To, e.From
		}
		cTop, rTop, _, _ := denseNodeCenter(topN, horizontal)
		cBot, rBot, _, _ := denseNodeCenter(botN, horizontal)
		if item.chain.flat && flowSign*rTop > flowSign*rBot {
			topN, botN, rev = botN, topN, !rev
			cTop, cBot = cBot, cTop
		}
		ceList[i] = denseCrossSpec{edge: e, topN: topN, botN: botN, reversed: rev, topCross: cTop, botCross: cBot}
	}

	type unifiedFaceStub struct {
		intraChain          *denseEdgeChain
		crossIdx            int // -1 for intra-scope chains
		peerCross, farCross float64
		edgeID              layoutgraph.EntityID
		isTopEnd            bool
	}
	unifiedByFace := make(map[denseNodeFaceKey][]unifiedFaceStub)
	intraPorts := make(map[*denseEdgeChain]edgePortPair)
	for _, entry := range scopeIntras {
		for _, ch := range entry.intra {
			if ch.flat || ch.edge.HasTableColumn() {
				continue
			}
			top, bot := ch.nodes[0], ch.nodes[len(ch.nodes)-1]
			if top.real != nil {
				unifiedByFace[denseNodeFaceKey{top.real, true}] = append(unifiedByFace[denseNodeFaceKey{top.real, true}], unifiedFaceStub{
					intraChain: ch, crossIdx: -1, peerCross: ch.nodes[1].crossPos, farCross: bot.crossPos, edgeID: ch.edge.ID, isTopEnd: true,
				})
			}
			if bot.real != nil {
				unifiedByFace[denseNodeFaceKey{bot.real, false}] = append(unifiedByFace[denseNodeFaceKey{bot.real, false}], unifiedFaceStub{
					intraChain: ch, crossIdx: -1, peerCross: ch.nodes[len(ch.nodes)-2].crossPos, farCross: top.crossPos, edgeID: ch.edge.ID, isTopEnd: false,
				})
			}
		}
	}
	pairTotal := make(map[densePairKey]int, len(ceList))
	for i, sp := range ceList {
		pairTotal[densePairKey{min(sp.topN.ID, sp.botN.ID), max(sp.topN.ID, sp.botN.ID)}]++
		if sp.sameRank || sp.edge.HasTableColumn() {
			continue
		}
		unifiedByFace[denseNodeFaceKey{sp.topN, true}] = append(unifiedByFace[denseNodeFaceKey{sp.topN, true}], unifiedFaceStub{
			crossIdx: i, peerCross: sp.botCross, farCross: sp.botCross, edgeID: sp.edge.ID, isTopEnd: true,
		})
		unifiedByFace[denseNodeFaceKey{sp.botN, false}] = append(unifiedByFace[denseNodeFaceKey{sp.botN, false}], unifiedFaceStub{
			crossIdx: i, peerCross: sp.topCross, farCross: sp.topCross, edgeID: sp.edge.ID, isTopEnd: false,
		})
	}
	for k, stubs := range unifiedByFace {
		sort.Slice(stubs, func(i, j int) bool {
			if stubs[i].peerCross != stubs[j].peerCross {
				return stubs[i].peerCross < stubs[j].peerCross
			}
			if stubs[i].farCross != stubs[j].farCross {
				return stubs[i].farCross < stubs[j].farCross
			}
			return stubs[i].edgeID < stubs[j].edgeID
		})
		cc, _, span, _ := denseNodeCenter(k.n, horizontal)
		for j, st := range stubs {
			pos := cc - span/2 + spreadFacePortFraction(j, len(stubs), k.top, style == DenseRouteOrtho)*span
			if st.crossIdx >= 0 {
				if st.isTopEnd {
					ceList[st.crossIdx].topCross = pos
				} else {
					ceList[st.crossIdx].botCross = pos
				}
			} else {
				pp := intraPorts[st.intraChain]
				if st.isTopEnd {
					pp.topCross = pos
				} else {
					pp.botCross = pos
				}
				intraPorts[st.intraChain] = pp
			}
		}
	}

	// 2. Route intra-scope edges using the unified face-port assignments.
	for _, entry := range scopeIntras {
		var orthoTracks []orthoGapPlan
		if style == DenseRouteOrtho {
			orthoTracks = planDenseOrthoGaps(entry.res.levels, entry.intra, intraPorts)
		}
		routeDenseEdges(entry.res.levels, entry.intra, intraPorts, entry.res.rankBands, entry.res.gapBounds, orthoTracks, horizontal, reversedFlow, style)
	}
	pairSeen := make(map[densePairKey]int, len(pairTotal))

	// 3. Route each cross-container edge using shared straight/detour/funnel spline toolkit.
	type skipSideKey struct {
		scope *layoutgraph.Node
		level int
		right bool
	}
	skipSideUsed := make(map[skipSideKey]int)
	detourSideUsed := make(map[detourSideKey]int)
	const obsPad = 12.0

	for i, item := range crossChains {
		ch, ce := item.chain, ceList[i]
		e, topN, botN := ch.edge, ce.topN, ce.botN
		pk := densePairKey{min(topN.ID, botN.ID), max(topN.ID, botN.ID)}
		total, slot := pairTotal[pk], pairSeen[pk]
		pairSeen[pk] = slot + 1
		if e.HasTableColumn() {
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

		_, rTop, _, rsTop := denseNodeCenter(topN, horizontal)
		_, rBot, _, rsBot := denseNodeCenter(botN, horizontal)
		topPort := clipToNodeShape(topN, makePt(ce.topCross, rTop+flowSign*rsTop/2), makePt(ce.topCross, rTop))
		botPort := clipToNodeShape(botN, makePt(ce.botCross, rBot-flowSign*rsBot/2), makePt(ce.botCross, rBot))
		start, end := toCU(topPort), toCU(botPort)

		var pts []*geo.Point
		if end.u > start.u+1.0 {
			if total <= 1 {
				if _, hit := firstHitObs(start, end, allObs, topN, botN, isAncestor, 8.0); !hit {
					pts = straightCubicPoints(topPort, botPort, start, end, makePt, flowSign)
				}
			}
			if len(pts) < 4 {
				var portals []cuPortal
				addDums := func(scope *layoutgraph.Node, dums []*denseNode) {
					sc := splineCtxByScope[scope]
					if sc == nil {
						return
					}
					for _, d := range dums {
						b := sc.dummyPortals[d]
						u0, u1 := sc.rankBandsU[d.level][0], sc.rankBandsU[d.level][1]
						if u0 > start.u+1.0 && u0 < end.u-1.0 {
							portals = append(portals, cuPortal{u0, b[0], b[1]})
						}
						if u1 > u0+1.0 && u1 > start.u+1.0 && u1 < end.u-1.0 {
							portals = append(portals, cuPortal{u1, b[0], b[1]})
						}
					}
				}
				// Interior exit alleys from topN up to lca.
				for c := topN.Container; c != nil && c != item.lca; c = c.Container {
					if res := scopeResults[c]; res != nil {
						if sc := splineCtxByScope[c]; sc != nil && c == topN.Container {
							if dn := res.realToDense[topN]; dn != nil {
								if pr, ok := rankBandClearancePortal(topN, ce.topCross, sc.rankBandsU[dn.level][1], sc.rankBoxes[dn.level], true, start.u, end.u); ok {
									portals = append(portals, pr)
								}
							}
						}
						addDums(c, res.exitChain[e])
					}
				}
				// LCA skip-container alleys.
				if !ch.flat && len(ch.nodes) > 2 {
					if sc := splineCtxByScope[item.lca]; sc != nil {
						avgC := (ce.topCross + ce.botCross) / 2
						for _, d := range ch.nodes[1 : len(ch.nodes)-1] {
							u0, u1 := sc.rankBandsU[d.level][0], sc.rankBandsU[d.level][1]
							b := sc.dummyPortals[d]
							if boxes := sc.rankBoxes[d.level]; len(boxes) == 1 {
								ob := boxes[0]
								goRight := avgC >= (ob.cLo+ob.cHi)/2
								sk := skipSideKey{item.lca, d.level, goRight}
								lane := float64(skipSideUsed[sk]) * 12.0
								skipSideUsed[sk]++
								if goRight {
									p := ob.cHi + obsPad + 8.0 + lane
									b = [2]float64{p, p + 120.0}
								} else {
									p := ob.cLo - obsPad - 8.0 - lane
									b = [2]float64{p - 120.0, p}
								}
							}
							if u0 > start.u+1.0 && u0 < end.u-1.0 {
								portals = append(portals, cuPortal{u0, b[0], b[1]})
							}
							if u1 > u0+1.0 && u1 > start.u+1.0 && u1 < end.u-1.0 {
								portals = append(portals, cuPortal{u1, b[0], b[1]})
							}
						}
					}
				}
				// Interior entry alleys from lca down into botN.
				var botScopes []*layoutgraph.Node
				for c := botN.Container; c != nil && c != item.lca; c = c.Container {
					botScopes = append(botScopes, c)
				}
				slices.Reverse(botScopes)
				for _, c := range botScopes {
					if res := scopeResults[c]; res != nil {
						addDums(c, res.entryChain[e])
						if sc := splineCtxByScope[c]; sc != nil && c == botN.Container {
							if dn := res.realToDense[botN]; dn != nil {
								if pr, ok := rankBandClearancePortal(botN, ce.botCross, sc.rankBandsU[dn.level][0], sc.rankBoxes[dn.level], false, start.u, end.u); ok {
									portals = append(portals, pr)
								}
							}
						}
					}
				}

				verts := detourAroundObstacles(start, end, portals, allObs, topN, botN, isAncestor, detourSideUsed)
				clears := func(p0, c1, c2, p3 cuPt) bool {
					return cubicClearsObs(p0, c1, c2, p3, allObs, topN, botN, isAncestor, 3.5)
				}
				if fitted, ok := fitFunnelSpline(verts, topPort, botPort, slot, total, clears, false, makePt, flowSign); ok {
					pts = fitted
				}
			}
		}
		if len(pts) < 4 {
			pts = straightCubicPoints(topPort, botPort, start, end, makePt, flowSign)
		}
		if ce.reversed {
			slices.Reverse(pts)
		}
		e.Points, e.IsCurve = sanitizeDenseCubic(pts)
		if e.Label != nil {
			e.Label.Position = label.UnlockedMiddle
			e.LabelPercentage = 0.5
		}
	}

	// 4. Emit valid straight routes for invisible layout-hint edges (stroke: transparent).
	for _, e := range g.Edges {
		if e == nil || len(e.Points) >= 2 || e.IsLoop() || e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil {
			continue
		}
		p0 := geo.NewPoint(e.From.TopLeft.X+e.From.Width/2, e.From.TopLeft.Y+e.From.Height/2)
		p1 := geo.NewPoint(e.To.TopLeft.X+e.To.Width/2, e.To.TopLeft.Y+e.To.Height/2)
		e.Points = []*geo.Point{clipToNodeShape(e.From, p0, p1), clipToNodeShape(e.To, p1, p0)}
		e.IsCurve = false
		if e.Label != nil && e.Label.Position == label.Unset {
			e.Label.Position = label.UnlockedMiddle
			e.LabelPercentage = 0.5
		}
	}

	// Fit both intra-scope and cross-container arrows before placing labels.
	if g.RootHierarchyKeyword && style == DenseRouteSpline {
		for _, ch := range allRoutedChains {
			clearSplineMarkers(ch.edge, g.Nodes)
		}
	}

	// 5. Deconflict edge labels globally avoiding both leaves and container titles.
	for _, ch := range allRoutedChains {
		if ch.edge.Label != nil {
			deconflictDenseEdgeLabels(collectLabelAvoidBoxes(g), allRoutedChains, nil)
			break
		}
	}
	return nil
}
