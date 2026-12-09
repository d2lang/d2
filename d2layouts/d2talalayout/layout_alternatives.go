package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
	"github.com/d2lang/d2/lib/geo"
)

// Try a different placement only after the ordinary seeds have produced a
// complete drawing. Each builder changes private placement hints; the final
// result is validated against the original input before it can be selected.
func considerLayoutAlternatives(ctx context.Context, source *d2graph.Graph, input seedInput, seeds []int64, concurrency int, placementSeed int64, ordinary seedResult) (seedResult, error) {
	g := ordinary.graph
	if len(g.Nodes) < 3 || len(g.Nodes) > 100 || len(g.Edges) < 2 || len(g.Edges) > 120 ||
		g.IsRootHierarchy || g.HasRootNear || g.IsTweenSample || !hasFinishGeometry(source) {
		return ordinary, nil
	}
	if !source.IsWholeLayout() {
		hints := nestedhints.LayoutHintsFromContext(ctx, source)
		if hints == nil || !hints.OnlyDetachedNears {
			return ordinary, nil
		}
	}
	for _, n := range source.Objects {
		if n.Top != nil || n.Left != nil || n.NearKey != nil || n.GridRows != nil || n.GridColumns != nil || n.IsSequenceDiagram() {
			return ordinary, nil
		}
	}
	for _, e := range g.Edges {
		if e.IsNestedProxy || e.IsCurve || e.MovingIcon.Footprint != 0 {
			return ordinary, nil
		}
	}

	type builder func(context.Context, seedInput, seedResult) (seedInput, bool, error)
	relayout := func(build builder, reorder bool) (seedResult, error) {
		trial, ok, err := build(ctx, input, ordinary)
		if err != nil || !ok {
			return ordinary, err
		}
		var result seedResult
		finish := true
		if reorder {
			result, finish, err = placeReorderedFrames(ctx, trial, seeds, concurrency, ordinary)
		} else {
			result, err = runLocalSeeds(ctx, trial, []int64{placementSeed}, 1)
		}
		if err != nil {
			return ordinary, err
		}
		if finish {
			if err := finishLayout(ctx, source, trial, &result); err != nil {
				return ordinary, err
			}
		}
		result, err = finishSpacing(ctx, trial, result)
		if err != nil {
			return ordinary, err
		}
		if reorder {
			restoreFrameOrder(ordinary.graph, result.graph)
		} else {
			restoreScopeHints(input, result.graph)
		}
		candidate, err := evaluateSeedResult(ctx, input, result.graph)
		candidate.seed = result.seed
		return candidate, err
	}
	best := ordinary
	var baseline, selected *alternativeMeasure
	// Try ordering first on a congested frame graph, then a targeted turn
	// before ranking. Stop spending seeds once the major defect is resolved.
	// Packing is a local reroute and can also improve a selected order.
	type alternative struct {
		spendsSeed bool
		build      func() (seedResult, error)
	}
	for _, trial := range []alternative{
		{true, func() (seedResult, error) { return relayout(frameOrderTrial, true) }},
		{true, func() (seedResult, error) { return relayout(perpendicularScopeTrial, false) }},
		{true, func() (seedResult, error) { return relayout(rankedScopeTrial, false) }},
		{false, func() (seedResult, error) { return inventoryPackingCandidate(ctx, source, input, best) }},
	} {
		if trial.spendsSeed && selected != nil && selected.clearGain(*baseline) {
			continue
		}
		var err error
		best, err = refineSeedResult(ctx, best, func() (seedResult, error) {
			candidate, err := trial.build()
			if err != nil || candidate.graph == ordinary.graph || candidate.graph == best.graph {
				return best, err
			}
			if baseline == nil {
				m, err := measureAlternative(ctx, ordinary)
				if err != nil {
					return best, err
				}
				baseline, selected = &m, &m
			}
			// A safe slide can keep a newly straight wire off the corners of both boxes.
			// Each candidate has its own graph; the incumbent stays intact on rejection.
			if insetStraightAlternatives(candidate.graph, *baseline) {
				seed := candidate.seed
				candidate, err = evaluateSeedResult(ctx, input, candidate.graph)
				if err != nil {
					return best, err
				}
				candidate.seed = seed
			}
			candidate, err = protectAlternativeCorridors(ctx, input, ordinary, best, candidate)
			if err != nil || candidate.graph == best.graph {
				return best, err
			}
			m, err := measureAlternative(ctx, candidate)
			if err != nil {
				return best, err
			}
			// A detached title or sidebar can dominate either axis of the final
			// canvas. Its size is absent from the body area measured here.
			if !source.IsWholeLayout() && (m.width > 1.12*baseline.width || m.height > 1.12*baseline.height) {
				return best, nil
			}
			if m.improves(*baseline) && (best.graph == ordinary.graph || m.improves(*selected)) {
				selected = &m
				return candidate, nil
			}
			return best, nil
		})
		if err != nil {
			return best, err
		}
	}
	return best, nil
}

// The ordinary layout already ran every configured seed. Bound the cost of
// changing frame order to two further starts. A tangled layout tries them
// in the caller's order so it can stop after the first clear improvement.
func placeReorderedFrames(ctx context.Context, input seedInput, seeds []int64, concurrency int, ordinary seedResult) (seedResult, bool, error) {
	seeds = seeds[:min(2, len(seeds))]
	before, err := measureAlternative(ctx, ordinary)
	if err != nil {
		return seedResult{}, true, err
	}
	if before.InteriorCrossings < 4 {
		result, err := runLocalSeeds(ctx, input, seeds, min(concurrency, len(seeds)))
		return result, true, err
	}

	var best seedResult
	var lastErr error
	for i, seed := range seeds {
		attempt := runLocalSeed(ctx, input, i, seed)
		if attempt.err != nil {
			if ctx.Err() != nil {
				return seedResult{}, true, ctx.Err()
			}
			lastErr = attempt.err
			continue
		}
		r := attempt.result
		r.seed = seed
		after, err := measureAlternative(ctx, r)
		if err != nil {
			return seedResult{}, true, err
		}
		// A routed start that has already removed most crossings can skip
		// both another seed and the structural passes. Spacing and the
		// final comparison with the ordinary drawing still run.
		if after.improves(before) && 2*after.InteriorCrossings <= before.InteriorCrossings &&
			after.bends <= before.bends && after.wire <= before.wire {
			return r, false, nil
		}
		if best.graph == nil || r.score.compare(best.score) <= 0 {
			best = r
		}
	}
	if best.graph == nil {
		return seedResult{}, true, lastErr
	}
	return best, true, nil
}

type alternativeMeasure struct {
	quality.Metrics
	bends, coincident, backward, escapes int
	corners                              map[layoutgraph.EntityID][2]float64
	area, wire, width, height            float64
}

func measureAlternative(ctx context.Context, r seedResult) (alternativeMeasure, error) {
	g := r.graph
	m, err := quality.Inspect(ctx, g)
	if err != nil {
		return alternativeMeasure{}, err
	}
	tips, corners := alternativePorts(g)
	lo, hi := g.BoundingBox()
	return alternativeMeasure{Metrics: m, bends: countRouteBends(g), coincident: tips, corners: corners, backward: backwardFrameEdges(g), escapes: countContainerEscapes(g),
		area: r.score.area, wire: totalVisibleRouteLength(g), width: hi.X - lo.X, height: hi.Y - lo.Y}, nil
}

// Endpoints may share a shaft intentionally. Count only painted arrowheads
// that land on the same shape at the same point and angle. On rectangles,
// also protect the space between each landing and the nearest corner.
func alternativePorts(g *layoutgraph.Graph) (coincident int, corners map[layoutgraph.EntityID][2]float64) {
	type arrival struct {
		n     *layoutgraph.Node
		p     geo.Point
		angle float64
	}
	seen := map[arrival]bool{}
	add := func(n *layoutgraph.Node, p, q *geo.Point, arrow bool) float64 {
		if arrow {
			key := arrival{n, *p, math.Round(math.Atan2(q.Y-p.Y, q.X-p.X) * 1e5)}
			if seen[key] {
				coincident++
			}
			seen[key] = true
		}
		return cornerShortfall(n, p)
	}
	for _, e := range g.Edges {
		if e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		p := e.Points
		from := add(e.From, p[0], p[1], e.HasSourceArrow())
		to := add(e.To, p[len(p)-1], p[len(p)-2], e.HasTargetArrow())
		if from > 0 || to > 0 {
			if corners == nil {
				corners = make(map[layoutgraph.EntityID][2]float64)
			}
			corners[e.ID] = [2]float64{from, to}
		}
	}
	return
}

// A wire between descendants also connects the two groups a reader sees
// at their common parent. Measure group centers on the author's flow axis.
func backwardFrameEdges(g *layoutgraph.Graph) int {
	if len(g.Directions) == 0 {
		return 0
	}
	total := 0
	for _, e := range g.Edges {
		a, b, directed := e.DirectedEndpoints()
		if !directed || e.IsInvisible || a == b {
			continue
		}
		scope := a.NearestSharedAncestor(b)
		direction := g.Direction(scope)
		if direction == geo.NONE {
			continue
		}
		a, b = childInScope(a, scope), childInScope(b, scope)
		if a == nil || b == nil || a == b {
			continue
		}
		start, end := a.Center(), b.Center()
		delta := end.X - start.X
		if direction.IsVertical() {
			delta = end.Y - start.Y
		}
		if direction == geo.Left || direction == geo.Top {
			delta = -delta
		}
		if delta < -layoutgraph.ConnectedNodeGap/2 {
			total++
		}
	}
	return total
}

func (m alternativeMeasure) clearGain(b alternativeMeasure) bool {
	return (b.InteriorCrossings-m.InteriorCrossings >= 2 && 2*m.InteriorCrossings <= b.InteriorCrossings ||
		m.area < .75*b.area && m.wire < .9*b.wire || m.wire < .7*b.wire) && m.bends <= b.bends
}

func (m alternativeMeasure) improves(b alternativeMeasure) bool {
	// A wide, shallow board can save area by making every label smaller in
	// a width-limited document. Keep at least 80% of the original text scale,
	// allowing one normal gap of growth on small drawings.
	if m.width > max(b.width/0.8, b.width+layoutgraph.ConnectedNodeGap) {
		return false
	}
	if m.NodeOverlaps > b.NodeOverlaps || m.RouteObstructions > b.RouteObstructions || m.TextOcclusions > b.TextOcclusions ||
		m.HiddenTerminals > b.HiddenTerminals || m.InteriorCrossings > b.InteriorCrossings || m.coincident > b.coincident ||
		m.escapes > b.escapes || !m.preservesCorners(b) || m.backward > b.backward || m.area > 1.12*b.area || m.wire > 1.12*b.wire {
		return false
	}
	extra := max(0, m.bends-b.bends)
	// Pay for extra turns with actual route savings. Inventory layouts may
	// incur additional turns outside a newly compact frame.
	if extra > 2 && (m.area > .8*b.area || m.wire > .8*b.wire || b.wire-m.wire < float64(extra)*layoutgraph.ConnectedNodeGap) {
		return false
	}
	return m.wire < .84*b.wire || m.area < .76*b.area && m.wire <= b.wire ||
		m.InteriorCrossings < b.InteriorCrossings && float64(m.InteriorCrossings) <= .67*float64(b.InteriorCrossings) ||
		m.bends+4 <= b.bends && float64(m.bends) <= .7*float64(b.bends) ||
		m.coincident < b.coincident && m.bends <= b.bends && m.wire <= b.wire
}
