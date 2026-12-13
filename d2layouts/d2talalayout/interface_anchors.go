package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

// extractInterfaceHints maps each eligible child to the wall facing its
// external peers. The flag reports detours or isolated external endpoints.
// Crossings are checked separately with the other quality metrics.
func extractInterfaceHints(g *layoutgraph.Graph) (placement.InterfaceHints, bool) {
	if g == nil || len(g.Nodes) > 60 || len(g.Edges) > 85 || g.HasFixedNode() {
		return nil, false
	}

	hints := make(placement.InterfaceHints)
	stressed := false

	// Map each node to its direct container chain so we can find the direct child
	// of any container C containing endpoint u.
	directChildOf := func(node, cont *layoutgraph.Node) *layoutgraph.Node {
		cur := node
		for cur != nil && cur.Container != cont {
			cur = cur.Container
		}
		return cur
	}

	wallToward := func(cont, ext *layoutgraph.Node) layoutgraph.WallMask {
		if cont == nil || ext == nil || cont.TopLeft == nil || ext.TopLeft == nil {
			return 0
		}
		cx0, cy0 := cont.TopLeft.X, cont.TopLeft.Y
		cx1, cy1 := cx0+cont.Width, cy0+cont.Height
		ex0, ey0 := ext.TopLeft.X, ext.TopLeft.Y
		ex1, ey1 := ex0+ext.Width, ey0+ext.Height
		// Strictly separated on one axis takes precedence.
		above := ey1 <= cy0+1
		below := ey0 >= cy1-1
		left := ex1 <= cx0+1
		right := ex0 >= cx1-1
		if above && !left && !right {
			return layoutgraph.WallTop
		}
		if below && !left && !right {
			return layoutgraph.WallBottom
		}
		if left && !above && !below {
			return layoutgraph.WallLeft
		}
		if right && !above && !below {
			return layoutgraph.WallRight
		}
		// Corner / diagonal: choose the axis with larger gap between boxes.
		dx := 0.0
		if right {
			dx = ex0 - cx1
		} else if left {
			dx = cx0 - ex1
		}
		dy := 0.0
		if below {
			dy = ey0 - cy1
		} else if above {
			dy = cy0 - ey1
		}
		if dy >= dx && (above || below) {
			if above {
				return layoutgraph.WallTop
			}
			return layoutgraph.WallBottom
		}
		if left {
			return layoutgraph.WallLeft
		}
		if right {
			return layoutgraph.WallRight
		}
		// Fallback to center delta.
		dcx := (ex0 + ex1 - cx0 - cx1) / 2
		dcy := (ey0 + ey1 - cy0 - cy1) / 2
		if math.Abs(dcy) >= math.Abs(dcx) {
			if dcy < 0 {
				return layoutgraph.WallTop
			}
			return layoutgraph.WallBottom
		}
		if dcx < 0 {
			return layoutgraph.WallLeft
		}
		return layoutgraph.WallRight
	}

	recordEnd := func(u, v *layoutgraph.Node, edgeStressed bool) {
		for cont := u.Container; cont != nil; cont = cont.Container {
			if cont.IsDescendantOf(v) || v.IsDescendantOf(cont) || v == cont {
				break
			}
			if cont.FixedTopLeft != nil || cont.Hierarchy != nil || cont.Sequence != nil || cont.Shape.AspectRatio1() {
				continue
			}
			children := g.Containers[cont]
			if len(children) < 2 || len(children) > 28 {
				continue
			}
			ch := directChildOf(u, cont)
			if ch == nil || ch.FixedTopLeft != nil || ch.Hierarchy != nil || ch.Sequence != nil {
				continue
			}
			wall := wallToward(cont, v)
			if wall == 0 {
				continue
			}
			if hints[cont.ID] == nil {
				hints[cont.ID] = make(map[layoutgraph.EntityID]layoutgraph.WallMask)
			}
			hints[cont.ID][ch.ID] |= wall
			if edgeStressed {
				stressed = true
			}
		}
	}

	// Count internal degree inside each node's immediate container.
	internalDeg := make(map[*layoutgraph.Node]int, len(g.Nodes))
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || e.From == nil || e.To == nil {
			continue
		}
		if e.From.Container == e.To.Container {
			internalDeg[e.From]++
			internalDeg[e.To]++
		}
	}

	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || e.From == nil || e.To == nil {
			continue
		}
		if e.From.Container == e.To.Container {
			continue
		}
		edgeStressed := false
		if len(e.Points) >= 3 {
			first, last := e.Points[0], e.Points[len(e.Points)-1]
			manh := math.Abs(last.X-first.X) + math.Abs(last.Y-first.Y)
			rlen := 0.0
			for i := 1; i < len(e.Points); i++ {
				rlen += math.Hypot(e.Points[i].X-e.Points[i-1].X, e.Points[i].Y-e.Points[i-1].Y)
			}
			if len(e.Points) >= 4 || (manh > 40 && rlen > manh*1.15) {
				edgeStressed = true
			}
		}
		if (e.From.Container != nil && internalDeg[e.From] == 0) || (e.To.Container != nil && internalDeg[e.To] == 0) {
			edgeStressed = true
		}
		recordEnd(e.From, e.To, edgeStressed)
		recordEnd(e.To, e.From, edgeStressed)
	}

	return hints, stressed
}

func interfaceQualityScore(s elasticQualitySnapshot) float64 {
	return 12.0*float64(s.intCross) +
		3.0*s.crossings +
		10.0*float64(s.diags) +
		3.5*s.detour +
		0.5*s.penalty +
		2.0*float64(s.hidden) +
		2.0*float64(s.textOcc)
}

func interfaceCandidateImproves(incumbent, cand elasticQualitySnapshot) bool {
	if math.IsNaN(cand.area) || math.IsInf(cand.area, 0) ||
		math.IsNaN(cand.penalty) || math.IsInf(cand.penalty, 0) ||
		math.IsNaN(cand.detour) || math.IsInf(cand.detour, 0) {
		return false
	}
	// Strict non-regression on all hard readability & topological defects.
	if cand.nodeOv > incumbent.nodeOv ||
		cand.routeObs > incumbent.routeObs ||
		cand.textOcc > incumbent.textOcc ||
		cand.hidden > incumbent.hidden ||
		cand.escapes > incumbent.escapes ||
		cand.boxOv > incumbent.boxOv ||
		cand.loops > incumbent.loops ||
		cand.diags > incumbent.diags ||
		cand.intCross > incumbent.intCross ||
		cand.crossings > incumbent.crossings {
		return false
	}
	// Guard against trading a clean direct layout for a wrap-around detour.
	crossSaved := math.Max(0, incumbent.crossings-cand.crossings)
	maxDetourIncrease := 0.25
	if crossSaved >= 2 {
		maxDetourIncrease = 0.40 * crossSaved
	}
	if cand.hardDefects >= incumbent.hardDefects && cand.detour > incumbent.detour+maxDetourIncrease {
		return false
	}
	// Area guard: allow modest growth only when eliminating a crossing or hard defect.
	eliminatesHardOrCross := cand.hardDefects < incumbent.hardDefects ||
		cand.intCross < incumbent.intCross ||
		cand.crossings < incumbent.crossings
	maxAreaRatio := 1.12
	if eliminatesHardOrCross {
		maxAreaRatio = 1.28
	}
	if incumbent.area > 0 && cand.area > incumbent.area*maxAreaRatio {
		return false
	}
	if cand.hardDefects < incumbent.hardDefects {
		return true
	}
	bScore := interfaceQualityScore(incumbent)
	cScore := interfaceQualityScore(cand)
	if cScore < bScore-0.75 {
		return true
	}
	// If quality is at least as good and canvas area shrinks meaningfully (> 8%).
	if cScore <= bScore+0.1 && incumbent.area > 0 && cand.area < incumbent.area*0.92 {
		return true
	}
	return false
}

// interfaceCandidateBeatsBest selects the cleaner candidate among Pass-2 seeds
// that have already passed interfaceCandidateImproves against the incumbent.
func interfaceCandidateBeatsBest(best, cand elasticQualitySnapshot) bool {
	if cand.hardDefects != best.hardDefects {
		return cand.hardDefects < best.hardDefects
	}
	if cand.intCross != best.intCross {
		return cand.intCross < best.intCross
	}
	if cand.crossings != best.crossings {
		return cand.crossings < best.crossings
	}
	if cand.diags != best.diags {
		return cand.diags < best.diags
	}
	bScore := interfaceQualityScore(best)
	cScore := interfaceQualityScore(cand)
	if math.Abs(cScore-bScore) > 0.05 {
		return cScore < bScore
	}
	return cand.area < best.area
}

// considerInterfaceAnchors runs a Pass-2 interface-anchored layout trial when
// Pass 1 leaves cross-container routing stress (crossings, wrap-around detours,
// or isolated external children trapped inside containers). Pass 1's actual
// outer node positions provide exact cardinal wall hints for each container's
// interior placement. The trial is kept only when it strictly improves layout
// quality without introducing any hard or topological regression.
func considerInterfaceAnchors(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	seeds []int64,
	placementSeed int64,
	incumbent seedResult,
) (seedResult, error) {
	if incumbent.graph == nil || len(incumbent.graph.Nodes) > 60 || len(incumbent.graph.Edges) > 85 {
		return incumbent, nil
	}
	hints, stressed := extractInterfaceHints(incumbent.graph)
	if len(hints) == 0 {
		return incumbent, nil
	}
	incMetrics, err := incumbent.inspectQuality(ctx)
	if err != nil {
		if isContextCancelErr(ctx, err) {
			return seedResult{}, err
		}
		return incumbent, nil
	}
	// Two direct routes can cross even when neither takes a detour and
	// both endpoints have internal neighbors. Use the measured intersections
	// so unrelated crossings entirely inside a container don't trigger a trial.
	if !stressed && incMetrics.CrossContainerCrossings == 0 {
		return incumbent, nil
	}
	// If Pass 1 is already crossing-free and nearly detour-free, don't churn.
	if incMetrics.InteriorCrossings == 0 && incMetrics.Crossings == 0 && incMetrics.Detour < 0.25 &&
		incMetrics.NodeOverlaps == 0 && incMetrics.RouteObstructions == 0 {
		return incumbent, nil
	}
	incSnap, err := snapshotElasticQuality(ctx, incumbent)
	if err != nil {
		if isContextCancelErr(ctx, err) {
			return seedResult{}, err
		}
		return incumbent, nil
	}

	anchoredCtx := placement.WithInterfaceHints(ctx, hints)
	best := incumbent
	bestSnap := incSnap

	// Order configured seeds with the winning seed first, bounded to at most 3 seeds.
	trySeeds := selectInterfaceAnchorSeeds(seeds, incumbent.seed, placementSeed)

	type anchorOutcome struct {
		cand      seedResult
		snap      elasticQualitySnapshot
		valid     bool
		cancelErr error
	}
	evalSeed := func(idx int, seed int64) anchorOutcome {
		if err := ctx.Err(); err != nil {
			return anchorOutcome{cancelErr: err}
		}
		attempt := runLocalSeedOptions(anchoredCtx, input, idx, seed, true, nil)
		if attempt.err != nil {
			if isContextCancelErr(ctx, attempt.err) {
				return anchorOutcome{cancelErr: attempt.err}
			}
			return anchorOutcome{}
		}
		cand := attempt.result
		cand.seed = seed
		if err := finishLayout(anchoredCtx, source, input, &cand); err != nil {
			if isContextCancelErr(ctx, err) {
				return anchorOutcome{cancelErr: err}
			}
			return anchorOutcome{}
		}
		elCtx := anchoredCtx
		if cand.elasticTightGaps {
			elCtx = placement.WithTightGaps(elCtx)
		}
		if cand.elasticHerdRows {
			elCtx = placement.WithHerdRows(elCtx)
		}
		cand, stretchErr := considerElasticStretch(elCtx, source, input, cand)
		if stretchErr != nil {
			if isContextCancelErr(ctx, stretchErr) {
				return anchorOutcome{cancelErr: stretchErr}
			}
			return anchorOutcome{}
		}
		candSnap, snapErr := snapshotElasticQuality(ctx, cand)
		if snapErr != nil {
			if isContextCancelErr(ctx, snapErr) {
				return anchorOutcome{cancelErr: snapErr}
			}
			return anchorOutcome{}
		}
		return anchorOutcome{cand: cand, snap: candSnap, valid: true}
	}

	applyOutcome := func(o anchorOutcome) (done bool, err error) {
		if o.cancelErr != nil {
			return true, o.cancelErr
		}
		if o.valid && interfaceCandidateImproves(incSnap, o.snap) && (best.graph == incumbent.graph || interfaceCandidateBeatsBest(bestSnap, o.snap)) {
			best = o.cand
			bestSnap = o.snap
			if bestSnap.hardDefects == 0 && bestSnap.intCross == 0 && bestSnap.crossings == 0 && bestSnap.diags == 0 && bestSnap.detour < 0.01 && bestSnap.penalty <= 0.01 {
				return true, nil
			}
		}
		return false, nil
	}

	if len(trySeeds) > 0 {
		if done, err := applyOutcome(evalSeed(0, trySeeds[0])); err != nil {
			return seedResult{}, err
		} else if !done && len(trySeeds) > 1 {
			_, hasTxGuard, _ := layoutgraph.ExistingTransactionWorkGuard(anchoredCtx, "")
			rest := trySeeds[1:]
			var outcomes [2]anchorOutcome
			if len(rest) > 1 && !hasTxGuard {
				runParallelTasks(len(rest), func(i int) {
					outcomes[i] = evalSeed(i+1, rest[i])
				})
			} else {
				for i, seed := range rest {
					outcomes[i] = evalSeed(i+1, seed)
				}
			}
			for i := range rest {
				if done, err := applyOutcome(outcomes[i]); err != nil {
					return seedResult{}, err
				} else if done {
					break
				}
			}
		}
	}

	return best, nil
}

func selectInterfaceAnchorSeeds(seeds []int64, incumbentSeed, placementSeed int64) []int64 {
	trySeeds := make([]int64, 0, min(len(seeds), 3))
	if slices.Contains(seeds, incumbentSeed) {
		trySeeds = append(trySeeds, incumbentSeed)
	} else if slices.Contains(seeds, placementSeed) {
		trySeeds = append(trySeeds, placementSeed)
	}
	for _, s := range seeds {
		if len(trySeeds) >= 3 {
			break
		}
		if !slices.Contains(trySeeds, s) {
			trySeeds = append(trySeeds, s)
		}
	}
	return trySeeds
}
