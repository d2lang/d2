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

// compoundScopeResult holds the laid-out Sugiyama geometry of a single container
// scope (nil = root, or a non-empty container node) in coordinates relative to
// that scope's own top-left origin until translated to final world space.
type compoundScopeResult struct {
	scope       *layoutgraph.Node
	levels      [][]*denseNode
	allNodes    []*denseNode
	realToDense map[*layoutgraph.Node]*denseNode
	chains      []*denseEdgeChain // edges whose LCA is this scope (lifted to direct children)
	rankBands   [][2]float64      // [entry, exit] in flow coordinates (translated to world)
	gapBounds   [][2]float64
	portCross   map[*denseEdgeChain]edgePortPair

	// Virtual boundary dummy chains for edges crossing out of / into this container
	// from an interior rank (so cross-container splines thread clear dummy alleys).
	exitChain  map[*layoutgraph.Edge][]*denseNode // dummies from child.level+1 .. lastRank
	entryChain map[*layoutgraph.Edge][]*denseNode // dummies from 0 .. child.level-1

	// Content bounds inside this container (excluding container padding).
	contentW, contentH float64
	padLeft, padTop    float64
	padRight, padBot   float64
	crossings          int64
}

// layoutDenseCompound runs a recursive bottom-up Sugiyama layout with
// boundary-aligned crossing refinement and unified obstacle-free funnel spline
// routing for explicitly-directed dense graphs that contain nested containers.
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

	// Precompute container ancestry helpers.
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

	// Classify every non-loop edge by its LCA scope and reject ancestor-descendant edges.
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

	// Step 1: Coarse top-down ranking of every scope so interior layouts know which
	// side (forward exit vs backward entry) each cross-boundary edge leaves/enters.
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

	// For each non-empty container c, collect cross-boundary edges and classify
	// whether each exits c forward (through c's exit face) or enters from above
	// (through c's entry face) based on the coarse rank of c vs the peer sibling at LCA.
	type boundaryEdgeRef struct {
		edge        *layoutgraph.Edge
		localChild  *layoutgraph.Node // direct child of container c containing the local endpoint
		exitForward bool              // true => passes through c's bottom/right exit; false => passes through c's top/left entry
	}
	boundaryOf := make(map[*layoutgraph.Node][]boundaryEdgeRef)
	for _, e := range allNonLoopEdges {
		lca := lcaScope(e.From, e.To)
		aTop := directChildUnder(e.From, lca)
		bTop := directChildUnder(e.To, lca)
		if aTop == nil || bTop == nil || aTop == bTop {
			continue
		}
		// Edge goes from aTop (rank rA) to bTop (rank rB) inside lca.
		// If rA <= rB, from-side exits forward (bottom) and to-side enters from top.
		// If rA > rB (back-edge across containers), from-side exits top and to-side enters bottom.
		aForward := scopeRankOfChild[aTop] <= scopeRankOfChild[bTop]
		for cur := e.From; cur != nil && cur != aTop; cur = cur.Container {
			parent := cur.Container
			if parent != nil && parent != lca {
				boundaryOf[parent] = append(boundaryOf[parent], boundaryEdgeRef{
					edge:        e,
					localChild:  cur,
					exitForward: aForward,
				})
			}
		}
		if aTop.IsContainer() && e.From != aTop {
			boundaryOf[aTop] = append(boundaryOf[aTop], boundaryEdgeRef{
				edge:        e,
				localChild:  directChildUnder(e.From, aTop),
				exitForward: aForward,
			})
		}
		for cur := e.To; cur != nil && cur != bTop; cur = cur.Container {
			parent := cur.Container
			if parent != nil && parent != lca {
				boundaryOf[parent] = append(boundaryOf[parent], boundaryEdgeRef{
					edge:        e,
					localChild:  cur,
					exitForward: !aForward,
				})
			}
		}
		if bTop.IsContainer() && e.To != bTop {
			boundaryOf[bTop] = append(boundaryOf[bTop], boundaryEdgeRef{
				edge:        e,
				localChild:  directChildUnder(e.To, bTop),
				exitForward: !aForward,
			})
		}
	}

	// Step 2: Bottom-up recursive Sugiyama layout of every container scope.
	scopeResults := make(map[*layoutgraph.Node]*compoundScopeResult)
	relOffsets := make(map[*layoutgraph.Node]geo.Point) // child TopLeft relative to parent container TopLeft

	layoutSingleScope := func(
		scope *layoutgraph.Node,
		anchorCross map[*layoutgraph.Node][]float64, // optional external peer X targets for boundary-aligned ordering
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

		// Ensure empty containers have sensible fallback dimensions.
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

		// Determine levels from coarse ranks (normalized to 0..maxLevel).
		maxLvl := 0
		for _, ch := range children {
			if r := scopeRankOfChild[ch]; r > maxLvl {
				maxLvl = r
			}
		}
		levelCount := maxLvl + 1
		levels := make([][]*denseNode, levelCount)
		realToDense := make(map[*layoutgraph.Node]*denseNode, len(children))
		var allNodes []*denseNode

		addNode := func(dn *denseNode) {
			dn.idx = len(allNodes)
			dn.order = len(levels[dn.level])
			allNodes = append(allNodes, dn)
			levels[dn.level] = append(levels[dn.level], dn)
		}

		for _, ch := range children {
			cs, rs := ch.Width, ch.Height
			if horizontal {
				cs, rs = ch.Height, ch.Width
			}
			dn := &denseNode{
				real:      ch,
				level:     scopeRankOfChild[ch],
				crossSize: cs,
				rankSize:  rs,
			}
			addNode(dn)
			realToDense[ch] = dn
		}

		const dummyCrossSize = 16.0
		scopeEdges := edgesByLCA[scope]
		chains := make([]*denseEdgeChain, 0, len(scopeEdges))
		for _, e := range scopeEdges {
			uReal := directChildUnder(e.From, scope)
			vReal := directChildUnder(e.To, scope)
			u, v := realToDense[uReal], realToDense[vReal]
			if u == nil || v == nil || u == v {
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

		// Attach virtual boundary exit/entry dummy chains for cross-container edges
		// whose endpoint sits on an interior rank of this container, so they get
		// dedicated obstacle-free dummy alleys out to the container border.
		exitChain := make(map[*layoutgraph.Edge][]*denseNode)
		entryChain := make(map[*layoutgraph.Edge][]*denseNode)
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
					var dums []*denseNode
					prev := dn
					for lvl := dn.level + 1; lvl < levelCount; lvl++ {
						d := &denseNode{
							level:     lvl,
							isDummy:   true,
							crossSize: dummyCrossSize,
						}
						addNode(d)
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
						d := &denseNode{
							level:     lvl,
							isDummy:   true,
							crossSize: dummyCrossSize,
						}
						addNode(d)
						dums[lvl] = d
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

		// Optional initial ordering hint from already-placed upstream containers so
		// cross-container edges align directly underneath their source columns!
		if len(anchorCross) > 0 {
			for r := range levels {
				row := levels[r]
				hasHint := false
				type keyed struct {
					dn   *denseNode
					hint float64
					has  bool
					orig int
				}
				items := make([]keyed, len(row))
				for i, dn := range row {
					var sum float64
					cnt := 0
					if dn.real != nil {
						for _, x := range anchorCross[dn.real] {
							sum += x
							cnt++
						}
					}
					if cnt > 0 {
						hasHint = true
						items[i] = keyed{dn: dn, hint: sum / float64(cnt), has: true, orig: i}
					} else {
						items[i] = keyed{dn: dn, orig: i}
					}
				}
				if hasHint {
					xsort.Func(items, func(a, b keyed) int {
						if a.has != b.has {
							if a.has {
								return -1
							}
							return 1
						}
						if a.has {
							if d := cmp.Compare(a.hint, b.hint); d != 0 {
								return d
							}
						}
						return cmp.Compare(a.orig, b.orig)
					})
					for i, it := range items {
						row[i] = it.dn
						it.dn.order = i
					}
				}
			}
		}

		// Crossing minimization (preserving anchor-aligned rank 0 when anchor hints exist!).
		if levelCount >= 2 {
			if len(anchorCross) > 0 {
				// Anchor-guided refinement: sweep downward from anchor-ordered top rank,
				// then standard sweeps, keeping whichever yields fewer total crossings
				// weighted with anchor alignment!
				if err := optimizeAnchoredCrossings(ctx, levels, anchorCross, guard); err != nil {
					return nil, err
				}
			} else {
				if err := optimizeDenseCrossings(ctx, levels, guard); err != nil {
					return nil, err
				}
			}
		}
		compCross, _ := countAllDenseCrossings(levels)

		// Choose spacing: slightly tighter inside containers, generous between containers.
		hasChildContainers := false
		for _, ch := range children {
			if ch.IsContainer() {
				hasChildContainers = true
				break
			}
		}
		nodeGap := opts.NodeGap
		baseRankGap := opts.RankGap
		if scope != nil && !hasChildContainers {
			nodeGap = min(nodeGap, 40.0)
			baseRankGap = min(baseRankGap, 58.0)
		} else if hasChildContainers {
			nodeGap = max(nodeGap, 56.0)
			baseRankGap = max(baseRankGap, 78.0)
		}

		// Horizontal (cross-axis) coordinates via exact Network Simplex LP.
		if err := assignDenseCrossCoords(ctx, levels, allNodes, nodeGap, guard); err != nil {
			return nil, err
		}

		// Rank thicknesses and gaps.
		rankThickness := make([]float64, levelCount)
		for r, row := range levels {
			for _, dn := range row {
				rankThickness[r] = max(rankThickness[r], dn.rankSize)
			}
		}
		gapCount := max(0, levelCount-1)
		gapEdges := make([]int, gapCount)
		gapLabelDemand := make([]float64, gapCount)
		gapHasFlatArch := make([]bool, gapCount)
		for r := 0; r < gapCount; r++ {
			for _, dn := range levels[r] {
				gapEdges[r] += len(dn.down)
			}
		}
		for _, ch := range chains {
			if ch.flat {
				if d := ch.nodes[0].order - ch.nodes[1].order; d > 1 || d < -1 {
					gIdx := ch.nodes[0].level
					if gIdx >= gapCount && gIdx > 0 {
						gIdx--
					}
					if gIdx >= 0 && gIdx < gapCount {
						gapHasFlatArch[gIdx] = true
					}
				}
				continue
			}
			if ch.edge.Label != nil {
				lRank := ch.edge.Label.Height
				if horizontal {
					lRank = ch.edge.Label.Width
				}
				midGap := ch.nodes[0].level + (len(ch.nodes)-1)/2
				if midGap < gapCount {
					gapLabelDemand[midGap] = max(gapLabelDemand[midGap], lRank+28)
				}
			}
		}

		rankGaps := make([]float64, gapCount)
		for r := range rankGaps {
			gap := max(baseRankGap, gapLabelDemand[r])
			if gapHasFlatArch[r] {
				gap = max(gap, 84.0)
			}
			// Give heavily connected inter-container gaps extra fanning room so cross-container
			// splines flow cleanly clear of container header labels.
			if hasChildContainers && gapEdges[r] >= 8 {
				gap = max(gap, min(140.0, 66.0+float64(gapEdges[r])*2.8))
			}
			rankGaps[r] = gap
		}

		rankBands := make([][2]float64, levelCount)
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
		totalRankSpan := cursor
		if reversedFlow {
			for _, dn := range allNodes {
				dn.rankPos = totalRankSpan - dn.rankPos
			}
			for r := range rankBands {
				rankBands[r] = [2]float64{totalRankSpan - rankBands[r][0], totalRankSpan - rankBands[r][1]}
			}
		}

		// Compute local bounding box of this scope's real children + dummy corridors.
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
		contentCross := max(0.0, maxCross)
		contentRank := max(0.0, totalRankSpan)
		contentW, contentH := contentCross, contentRank
		if horizontal {
			contentW, contentH = contentRank, contentCross
		}

		res := &compoundScopeResult{
			scope:       scope,
			levels:      levels,
			allNodes:    allNodes,
			realToDense: realToDense,
			chains:      chains,
			rankBands:   rankBands,
			exitChain:   exitChain,
			entryChain:  entryChain,
			contentW:    contentW,
			contentH:    contentH,
			crossings:   compCross,
		}

		// Compute padding and final dimensions if scope is a container node.
		if scope != nil {
			padL, padR, padT, padB := 34.0, 34.0, 34.0, 34.0
			if scope.Label != nil && !scope.Label.Position.IsOutside() {
				lblH := scope.Label.Height + 2*label.PADDING + 12.0
				lblW := scope.Label.Width + 2*label.PADDING + 24.0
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
				if contentW+padL+padR < lblW {
					extra := math.Ceil((lblW - (contentW + padL + padR)) / 2)
					padL += extra
					padR += extra
				}
			}
			res.padLeft, res.padRight, res.padTop, res.padBot = padL, padR, padT, padB
			scope.Width = math.Round(contentW + padL + padR)
			scope.Height = math.Round(contentH + padT + padB)
		}

		// Record each direct child's TopLeft relative to scope's own TopLeft.
		for _, dn := range allNodes {
			if dn.isDummy || dn.real == nil {
				continue
			}
			cx, cy := dn.crossPos, dn.rankPos
			if horizontal {
				cx, cy = dn.rankPos, dn.crossPos
			}
			relX := math.Round(res.padLeft + cx - dn.real.Width/2)
			relY := math.Round(res.padTop + cy - dn.real.Height/2)
			relOffsets[dn.real] = geo.Point{X: relX, Y: relY}
		}

		return res, nil
	}

	// Recursive bottom-up pass: sizes every container and computes initial layout.
	var buildBottomUp func(scope *layoutgraph.Node) error
	buildBottomUp = func(scope *layoutgraph.Node) error {
		for _, ch := range g.Containers[scope] {
			if ch.IsContainer() && len(g.Containers[ch]) > 0 {
				if err := buildBottomUp(ch); err != nil {
					return err
				}
			}
		}
		res, err := layoutSingleScope(scope, nil)
		if err != nil {
			return err
		}
		scopeResults[scope] = res
		return nil
	}
	if err := buildBottomUp(nil); err != nil {
		return stats, false, err
	}

	// Commit root-to-leaf world coordinates helper (also shifts scope denseNode coords & rankBands!).
	commitWorldCoords := func() {
		var applyScope func(scope *layoutgraph.Node, originX, originY float64)
		applyScope = func(scope *layoutgraph.Node, originX, originY float64) {
			res := scopeResults[scope]
			if res == nil {
				return
			}
			// Translate direct children to world TopLeft, then recurse.
			for _, ch := range g.Containers[scope] {
				off := relOffsets[ch]
				ch.TopLeft = geo.NewPoint(originX+off.X, originY+off.Y)
				if ch.IsContainer() && len(g.Containers[ch]) > 0 {
					applyScope(ch, ch.TopLeft.X, ch.TopLeft.Y)
				}
			}
		}
		applyScope(nil, 0, 0)
	}
	commitWorldCoords()

	// Step 3: Top-down boundary-aligned interior refinement pass!
	// Walk every parent scope's ranks in flow order; for each child container C at
	// rank r > 0, gather the world cross-axis coordinates of upstream external peers
	// feeding into C, re-order C's interior to align with them, and re-commit!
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
					hints := make(map[*layoutgraph.Node][]float64)
					for _, bref := range boundaryOf[c] {
						if bref.exitForward {
							continue // only pull from upstream (already-finalized) containers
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
						hints[bref.localChild] = append(hints[bref.localChild], peerCross)
					}
					if len(hints) > 0 {
						oldW, oldH := c.Width, c.Height
						refined, err := layoutSingleScope(c, hints)
						if err == nil && refined != nil && refined.contentW <= oldW && refined.contentH <= oldH {
							// Preserve container outer dimensions so parent rank spacing stays exact,
							// centering the refined interior cleanly inside c's existing box.
							extraX := math.Round((oldW - (refined.contentW + refined.padLeft + refined.padRight)) / 2)
							extraY := math.Round((oldH - (refined.contentH + refined.padTop + refined.padBot)) / 2)
							if extraX > 0 {
								refined.padLeft += extraX
								refined.padRight += extraX
							}
							if extraY > 0 {
								refined.padTop += extraY
								refined.padBot += extraY
							}
							c.Width, c.Height = oldW, oldH
							for _, ch := range g.Containers[c] {
								off := relOffsets[ch]
								relOffsets[ch] = geo.Point{X: off.X + max(0, extraX), Y: off.Y + max(0, extraY)}
							}
							scopeResults[c] = refined
							commitWorldCoords()
						} else {
							c.Width, c.Height = oldW, oldH
						}
					}
				}
				if err := refineTopDown(c); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := refineTopDown(nil); err != nil {
		return stats, false, err
	}

	// Translate every scope's denseNodes and rankBands into final world coordinates
	// so both intra-container and cross-container spline routing share one coordinate system!
	for scope, res := range scopeResults {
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

	// Step 4: Route ALL edges cleanly in world coordinates!
	//  - Intra-scope leaf-to-leaf edges: exact per-scope funnel smooth splines (ELC = 0).
	//  - Cross-container / container-endpoint edges: unified global funnel smooth splines
	//    threading interior boundary dummy alleys + parent skip-container dummy alleys,
	//    verified against ALL non-endpoint leaf boxes AND all unrelated container boxes!
	if err := routeCompoundDenseEdges(g, scopeResults, edgesByLCA, directChildUnder, isAncestor, horizontal, reversedFlow, flowSign, opts.RouteStyle); err != nil {
		return stats, false, err
	}

	// Normalize graph so TopLeft bounding box starts at (0, 0).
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

// rankScopeChildren assigns Sugiyama ranks 0..K-1 to direct children of a scope
// using lifted directed edges. Falls back cleanly to single rank 0 when acyclic/empty.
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
	// Build a lightweight temporary layoutgraph on direct children + lifted edges.
	tmp := layoutgraph.NewGraph()
	tmp.Directions[nil] = geo.Bottom
	childToTmp := make(map[*layoutgraph.Node]*layoutgraph.Node, len(children))
	tmpToChild := make(map[*layoutgraph.Node]*layoutgraph.Node, len(children))
	tmpDecl := make(map[layoutgraph.EntityID]int, len(children))
	for i, ch := range children {
		tn := layoutgraph.NewNode(ch.ID, max(10.0, ch.Width), max(10.0, ch.Height))
		tmp.AddNewNodeToContainer(nil, tn)
		childToTmp[ch] = tn
		tmpToChild[tn] = ch
		if ord, ok := declOrder[ch.ID]; ok {
			tmpDecl[tn.ID] = ord
		} else {
			tmpDecl[tn.ID] = i
		}
	}
	hasEdge := false
	for _, e := range scopeEdges {
		u := childToTmp[directChildUnder(e.From, scope)]
		v := childToTmp[directChildUnder(e.To, scope)]
		if u == nil || v == nil || u == v {
			continue
		}
		te := tmp.Connect(u, v)
		te.SourceArrowhead = e.SourceArrowhead
		te.TargetArrowhead = e.TargetArrowhead
		hasEdge = true
	}
	if !hasEdge {
		return ranks, nil
	}

	components, journal, err := tmp.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, guard)
	if err != nil {
		return nil, err
	}
	defer journal.Restore()

	placer := directedScopePlacer{
		g:         tmp,
		guard:     guard,
		declOrder: tmpDecl,
	}
	for _, comp := range components {
		if len(comp.Nodes) <= 1 {
			continue
		}
		h, ok, err := placer.rankDirectedComponent(ctx, comp)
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

// optimizeAnchoredCrossings keeps rank 0 ordered by upstream external peer anchors
// while sweeping subsequent ranks downward + transposing ranks 1..R-1, so cross-container
// edges drop straight down into matching columns without twisting.
func optimizeAnchoredCrossings(
	ctx context.Context,
	levels [][]*denseNode,
	anchorCross map[*layoutgraph.Node][]float64,
	guard *limits.WorkGuard,
) error {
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
	refreshOrders()

	// Sweep downward from anchor-aligned rank 0 and refine with adjacent transposes
	// on ranks 1..R-1 (keeping rank 0 aligned with upstream external peers).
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
		// Transpose ranks 1..R-1 only so rank 0 keeps its upstream alignment.
		for iter := 0; iter < 12; iter++ {
			improved := false
			for r := 1; r < len(levels); r++ {
				row := levels[r]
				for i := 0; i+1 < len(row); i++ {
					bC, aC, bS, aS := localSwapDelta(row[i], row[i+1])
					if aC < bC || (aC == bC && aS < bS) {
						row[i], row[i+1] = row[i+1], row[i]
						row[i].order, row[i+1].order = i, i+1
						improved = true
					}
				}
			}
			if !improved {
				break
			}
		}
		// Allow gentle upward pass on ranks R-2..1 (never scrambling rank 0).
		for r := len(levels) - 2; r >= 1; r-- {
			sortDenseRank(levels[r], false, true, flipTies)
		}
	}
	refreshOrders()
	return nil
}

func routeCompoundDenseEdges(
	g *layoutgraph.Graph,
	scopeResults map[*layoutgraph.Node]*compoundScopeResult,
	edgesByLCA map[*layoutgraph.Node][]*layoutgraph.Edge,
	directChildUnder func(n, scope *layoutgraph.Node) *layoutgraph.Node,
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
	clipToShape := func(n *layoutgraph.Node, borderPt, interiorPeer *geo.Point) *geo.Point {
		if n == nil || n.Shape == nil {
			return borderPt
		}
		if traced := shape.TraceToShapeBorder(n.Shape, borderPt, interiorPeer); traced != nil {
			return traced
		}
		return borderPt
	}

	// Build a denseSplineContext per scope (gives us per-scope dummy portals & rank boxes).
	splineCtxByScope := make(map[*layoutgraph.Node]*denseSplineContext, len(scopeResults))
	for scope, res := range scopeResults {
		if len(res.levels) > 0 {
			splineCtxByScope[scope] = buildDenseSplineContext(res.levels, res.rankBands, horizontal, flowSign)
		}
	}

	// Precompute global leaf + container obstacle boxes in monotone (c, u) space.
	type globalBox struct {
		node        *layoutgraph.Node
		isContainer bool
		cLo, cHi    float64
		uLo, uHi    float64
	}
	allObs := make([]globalBox, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n == nil || n.TopLeft == nil || n.Width <= 0 || n.Height <= 0 || n.IsInvisible {
			continue
		}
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
		allObs = append(allObs, globalBox{
			node:        n,
			isContainer: n.IsContainer(),
			cLo:         cLo,
			cHi:         cHi,
			uLo:         uLo,
			uHi:         uHi,
		})
	}

	cubicClearsGlobal := func(p0, c1, c2, p3 cuPt, srcNode, dstNode *layoutgraph.Node) bool {
		const margin = 3.5
		const steps = 14
		hCLo := min(min(p0.c, c1.c), min(c2.c, p3.c))
		hCHi := max(max(p0.c, c1.c), max(c2.c, p3.c))
		hULo := min(min(p0.u, c1.u), min(c2.u, p3.u))
		hUHi := max(max(p0.u, c1.u), max(c2.u, p3.u))

		var nearby []globalBox
		for _, ob := range allObs {
			if ob.node == srcNode || ob.node == dstNode {
				continue
			}
			// Edges are allowed to pass through containers that enclose either endpoint.
			if ob.isContainer && (isAncestor(ob.node, srcNode) || isAncestor(ob.node, dstNode)) {
				continue
			}
			if hCHi < ob.cLo-margin || hCLo > ob.cHi+margin ||
				hUHi < ob.uLo-margin || hULo > ob.uHi+margin {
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

	// 1. Route every pure intra-scope edge (where both From and To are direct children
	// of the same scope) using our exact battle-tested per-scope funnel router.
	var crossChains []struct {
		lca   *layoutgraph.Node
		chain *denseEdgeChain
	}
	var allRoutedChains []*denseEdgeChain

	for scope, res := range scopeResults {
		if len(res.chains) == 0 {
			continue
		}
		var intra []*denseEdgeChain
		for _, ch := range res.chains {
			if ch.edge.From.Container == scope && ch.edge.To.Container == scope {
				intra = append(intra, ch)
				allRoutedChains = append(allRoutedChains, ch)
			} else {
				crossChains = append(crossChains, struct {
					lca   *layoutgraph.Node
					chain *denseEdgeChain
				}{lca: scope, chain: ch})
				allRoutedChains = append(allRoutedChains, ch)
			}
		}
		if len(intra) > 0 {
			ports := assignDensePorts(intra, horizontal, style == DenseRouteOrtho)
			var orthoTracks []orthoGapPlan
			if style == DenseRouteOrtho {
				orthoTracks = planDenseOrthoGaps(res.levels, intra, ports)
			}
			routeDenseEdges(res.levels, intra, ports, res.rankBands, res.gapBounds, orthoTracks, horizontal, reversedFlow, style)
		}
	}

	// 2. Spread ports cleanly across faces of every endpoint touched by cross-container edges.
	type crossStub struct {
		idx       int
		node      *layoutgraph.Node
		topEnd    bool // true => leaving forward face (bottom/right); false => entering backward face (top/left)
		peerCross float64
		edgeID    layoutgraph.EntityID
	}
	byFace := make(map[struct {
		n   *layoutgraph.Node
		top bool
	}][]crossStub)
	nodeCenter := func(n *layoutgraph.Node) (cross, rank, cSize, rSize float64) {
		if horizontal {
			return n.TopLeft.Y + n.Height/2, n.TopLeft.X + n.Width/2, n.Height, n.Width
		}
		return n.TopLeft.X + n.Width/2, n.TopLeft.Y + n.Height/2, n.Width, n.Height
	}

	type crossEndpoints struct {
		topNode, botNode *layoutgraph.Node
		reversed         bool
		topCross         float64
		botCross         float64
	}
	ceList := make([]crossEndpoints, len(crossChains))
	for i, item := range crossChains {
		e := item.chain.edge
		topN, botN := e.From, e.To
		rev := item.chain.reversed
		if rev {
			topN, botN = e.To, e.From
		}
		cTop, rTop, _, _ := nodeCenter(topN)
		cBot, rBot, _, _ := nodeCenter(botN)
		// If flat at LCA, ensure topN has smaller u (or if same u, use original order).
		if item.chain.flat && flowSign*rTop > flowSign*rBot {
			topN, botN = botN, topN
			cTop, cBot = cBot, cTop
			rev = !rev
		}
		ceList[i] = crossEndpoints{topNode: topN, botNode: botN, reversed: rev, topCross: cTop, botCross: cBot}
		kTop := struct {
			n   *layoutgraph.Node
			top bool
		}{n: topN, top: true}
		byFace[kTop] = append(byFace[kTop], crossStub{idx: i, node: topN, topEnd: true, peerCross: cBot, edgeID: e.ID})
		kBot := struct {
			n   *layoutgraph.Node
			top bool
		}{n: botN, top: false}
		byFace[kBot] = append(byFace[kBot], crossStub{idx: i, node: botN, topEnd: false, peerCross: cTop, edgeID: e.ID})
	}
	for k, stubs := range byFace {
		xsort.Func(stubs, func(a, b crossStub) int {
			if d := cmp.Compare(a.peerCross, b.peerCross); d != 0 {
				return d
			}
			return cmp.Compare(a.edgeID, b.edgeID)
		})
		n := len(stubs)
		cc, _, span, _ := nodeCenter(k.n)
		for j, st := range stubs {
			frac := 0.5
			if n > 1 {
				margin := max(0.14, 0.5-0.14*float64(n-1))
				frac = margin + (1.0-2*margin)*float64(j)/float64(n-1)
			}
			pos := cc - span/2 + frac*span
			if st.topEnd {
				ceList[st.idx].topCross = pos
			} else {
				ceList[st.idx].botCross = pos
			}
		}
	}

	// 3. Route each cross-container edge as a single smooth C1 funnel spline threading:
	//    topNode -> interior exit dummy alleys -> LCA skip-container dummy alleys -> interior entry dummy alleys -> botNode.
	// Track per-(scope, rank, side) lane slots so skip-container edges choose the
	// closer side of any skipped container and stay neatly spaced without crossing over it.
	type skipSideKey struct {
		scope *layoutgraph.Node
		level int
		right bool
	}
	skipSideUsed := make(map[skipSideKey]int)
	const obsPad = 12.0
	const skipLanePitch = 12.0
	for i, item := range crossChains {
		ch := item.chain
		e := ch.edge
		ce := ceList[i]
		topN, botN := ce.topNode, ce.botNode
		_, rTop, _, rsTop := nodeCenter(topN)
		_, rBot, _, rsBot := nodeCenter(botN)

		topFace := rTop + flowSign*(rsTop/2)
		botFace := rBot - flowSign*(rsBot/2)
		topPort := clipToShape(topN, makePt(ce.topCross, topFace), makePt(ce.topCross, rTop))
		botPort := clipToShape(botN, makePt(ce.botCross, botFace), makePt(ce.botCross, rBot))

		start := toCU(topPort)
		end := toCU(botPort)

		var portals []cuPortal
		addDummyPortals := func(scope *layoutgraph.Node, dums []*denseNode) {
			sc := splineCtxByScope[scope]
			if sc == nil {
				return
			}
			for _, d := range dums {
				bounds := sc.dummyPortals[d]
				u0, u1 := sc.rankBandsU[d.level][0], sc.rankBandsU[d.level][1]
				if u0 > start.u+1.0 && u0 < end.u-1.0 {
					portals = append(portals, cuPortal{u: u0, lo: bounds[0], hi: bounds[1]})
				}
				if u1 > u0+1.0 && u1 > start.u+1.0 && u1 < end.u-1.0 {
					portals = append(portals, cuPortal{u: u1, lo: bounds[0], hi: bounds[1]})
				}
			}
		}

		// Collect interior exit dummy alleys from topN up toward lca.
		var topScopes []*layoutgraph.Node
		for c := topN.Container; c != nil && c != item.lca; c = c.Container {
			topScopes = append(topScopes, c)
		}
		for _, c := range topScopes {
			if res := scopeResults[c]; res != nil {
				// Partial rank-band portal if topN sits in a rank with taller neighbors.
				if sc := splineCtxByScope[c]; sc != nil && c == topN.Container {
					if dn := res.realToDense[topN]; dn != nil {
						if bExit := sc.rankBandsU[dn.level][1]; bExit > start.u+1.5 && bExit < end.u-1.5 {
							pLo, pHi := -1e6, 1e6
							for _, ob := range sc.rankBoxes[dn.level] {
								if ob.node == topN || ob.uHi <= start.u+1.0 {
									continue
								}
								if ob.cHi <= ce.topCross {
									pLo = max(pLo, ob.cHi+obsPad)
								} else if ob.cLo >= ce.topCross {
									pHi = min(pHi, ob.cLo-obsPad)
								}
							}
							if pLo > -1e5 || pHi < 1e5 {
								portals = append(portals, cuPortal{u: bExit, lo: min(pLo, ce.topCross), hi: max(pHi, ce.topCross)})
							}
						}
					}
				}
				if dums := res.exitChain[e]; len(dums) > 0 {
					addDummyPortals(c, dums)
				}
			}
		}

		// Collect LCA skip-container dummy alleys. When a skipped rank holds a single
		// container (or outer edge corridor), route along the side closer to the
		// actual leaf endpoints rather than swinging across the entire container.
		if !ch.flat && len(ch.nodes) > 2 {
			sc := splineCtxByScope[item.lca]
			if sc != nil {
				avgCross := (ce.topCross + ce.botCross) / 2
				for _, d := range ch.nodes[1 : len(ch.nodes)-1] {
					u0, u1 := sc.rankBandsU[d.level][0], sc.rankBandsU[d.level][1]
					bounds := sc.dummyPortals[d]
					if boxes := sc.rankBoxes[d.level]; len(boxes) == 1 {
						ob := boxes[0]
						goRight := avgCross >= (ob.cLo+ob.cHi)/2
						sk := skipSideKey{scope: item.lca, level: d.level, right: goRight}
						slot := skipSideUsed[sk]
						skipSideUsed[sk] = slot + 1
						lane := float64(slot) * skipLanePitch
						if goRight {
							p := ob.cHi + obsPad + 8.0 + lane
							bounds = [2]float64{p, p + 120.0}
						} else {
							p := ob.cLo - obsPad - 8.0 - lane
							bounds = [2]float64{p - 120.0, p}
						}
					}
					if u0 > start.u+1.0 && u0 < end.u-1.0 {
						portals = append(portals, cuPortal{u: u0, lo: bounds[0], hi: bounds[1]})
					}
					if u1 > u0+1.0 && u1 > start.u+1.0 && u1 < end.u-1.0 {
						portals = append(portals, cuPortal{u: u1, lo: bounds[0], hi: bounds[1]})
					}
				}
			}
		}

		// Collect interior entry dummy alleys from lca down into botN.
		var botScopes []*layoutgraph.Node
		for c := botN.Container; c != nil && c != item.lca; c = c.Container {
			botScopes = append(botScopes, c)
		}
		slices.Reverse(botScopes)
		for _, c := range botScopes {
			if res := scopeResults[c]; res != nil {
				if dums := res.entryChain[e]; len(dums) > 0 {
					addDummyPortals(c, dums)
				}
				if sc := splineCtxByScope[c]; sc != nil && c == botN.Container {
					if dn := res.realToDense[botN]; dn != nil {
						if bEntry := sc.rankBandsU[dn.level][0]; bEntry < end.u-1.5 && bEntry > start.u+1.5 {
							pLo, pHi := -1e6, 1e6
							for _, ob := range sc.rankBoxes[dn.level] {
								if ob.node == botN || ob.uLo >= end.u-1.0 {
									continue
								}
								if ob.cHi <= ce.botCross {
									pLo = max(pLo, ob.cHi+obsPad)
								} else if ob.cLo >= ce.botCross {
									pHi = min(pHi, ob.cLo-obsPad)
								}
							}
							if pLo > -1e5 || pHi < 1e5 {
								portals = append(portals, cuPortal{u: bEntry, lo: min(pLo, ce.botCross), hi: max(pHi, ce.botCross)})
							}
						}
					}
				}
			}
		}

		// Keep portals strictly sorted and monotonically increasing in u.
		xsort.Func(portals, func(a, b cuPortal) int { return cmp.Compare(a.u, b.u) })
		filtered := portals[:0]
		for _, pr := range portals {
			if len(filtered) > 0 && pr.u <= filtered[len(filtered)-1].u+1.0 {
				// Intersect overlapping portals at same u if non-empty.
				prev := &filtered[len(filtered)-1]
				nLo, nHi := max(prev.lo, pr.lo), min(prev.hi, pr.hi)
				if nLo <= nHi {
					prev.lo, prev.hi = nLo, nHi
				}
				continue
			}
			filtered = append(filtered, pr)
		}

		var pts []*geo.Point
		if end.u > start.u+1.0 {
			verts := funnelShortestPath(start, end, filtered)
			nSeg := len(verts) - 1
			chords := make([]float64, nSeg)
			valid := nSeg >= 1
			for k := 0; k < nSeg; k++ {
				du := verts[k+1].u - verts[k].u
				if du <= 1e-6 {
					valid = false
					break
				}
				chords[k] = (verts[k+1].c - verts[k].c) / du
			}
			if valid {
				slopes := make([]float64, len(verts))
				if nSeg == 1 {
					slopes[0] = 0.50 * chords[0]
					slopes[1] = 0.50 * chords[0]
				} else {
					slopes[0] = 0.42 * chords[0]
					slopes[nSeg] = 0.42 * chords[nSeg-1]
					for k := 1; k < nSeg; k++ {
						m0, m1 := chords[k-1], chords[k]
						if m0*m1 <= 0 {
							slopes[k] = 0
						} else {
							slopes[k] = (2 * m0 * m1) / (m0 + m1)
						}
					}
				}
				scales := [5]float64{1.0, 0.65, 0.35, 0.12, 0.0}
				pts = make([]*geo.Point, 0, 1+3*nSeg)
				pts = append(pts, topPort)
				for k := 0; k < nSeg; k++ {
					p0, p3 := verts[k], verts[k+1]
					du := p3.u - p0.u
					m := chords[k]
					var bestC1, bestC2 cuPt
					for _, scFactor := range scales {
						s0 := m + (slopes[k]-m)*scFactor
						s1 := m + (slopes[k+1]-m)*scFactor
						c1 := cuPt{c: p0.c + s0*du/3.0, u: p0.u + du/3.0}
						c2 := cuPt{c: p3.c - s1*du/3.0, u: p3.u - du/3.0}
						bestC1, bestC2 = c1, c2
						if cubicClearsGlobal(p0, c1, c2, p3, topN, botN) {
							break
						}
					}
					pts = append(pts, makePt(bestC1.c, flowSign*bestC1.u), makePt(bestC2.c, flowSign*bestC2.u))
					if k == nSeg-1 {
						pts = append(pts, botPort)
					} else {
						pts = append(pts, makePt(p3.c, flowSign*p3.u))
					}
				}
			}
		}

		if len(pts) < 4 {
			// Fallback: clean direct S-cubic between topPort and botPort.
			c1 := makePt(start.c+(end.c-start.c)*0.22, flowSign*(start.u+(end.u-start.u)*0.35))
			c2 := makePt(start.c+(end.c-start.c)*0.78, flowSign*(start.u+(end.u-start.u)*0.65))
			pts = []*geo.Point{topPort, c1, c2, botPort}
		}

		if ce.reversed {
			slices.Reverse(pts)
		}
		e.Points = pts
		e.IsCurve = true
		if e.Label != nil {
			e.Label.Position = label.InsideMiddleCenter
			e.LabelPercentage = 0.5
		}
	}

	// 4. Deconflict edge labels globally across all routed edges.
	hasLabels := false
	for _, ch := range allRoutedChains {
		if ch.edge.Label != nil {
			hasLabels = true
			break
		}
	}
	if hasLabels {
		var leafNodes []*layoutgraph.Node
		for _, n := range g.Nodes {
			if n != nil && !n.IsContainer() {
				leafNodes = append(leafNodes, n)
			}
		}
		deconflictDenseEdgeLabels(leafNodes, allRoutedChains)
	}
	return nil
}
