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

// Fit internal connections to the final drawing, including layouts that
// skip the alternative placement search, such as an explicitly ranked root.
func considerLayoutAlternatives(ctx context.Context, source *d2graph.Graph, input seedInput, seeds []int64, concurrency int, placementSeed int64, ordinary seedResult, preview *trialPreview) (seedResult, error) {
	best, err := selectLayoutAlternative(ctx, source, input, seeds, concurrency, placementSeed, ordinary, preview)
	if err != nil {
		return best, err
	}
	g := best.graph
	if len(g.Containers) <= 1 || len(g.Edges) == 0 || len(g.Nodes) > 200 || len(g.Edges) > 200 || g.IsTweenSample || !canFinishSpacing(source) {
		return best, nil
	}
	best, err = containFrameConnections(ctx, input, best)
	if err != nil {
		return best, err
	}
	return repairCrossedLanes(ctx, input, best)
}

func canTryPlacement(ctx context.Context, source *d2graph.Graph, g *layoutgraph.Graph) bool {
	if !hasFinishGeometry(source) {
		return false
	}
	if !source.IsWholeLayout() {
		hints := nestedhints.LayoutHintsFromContext(ctx, source)
		if hints == nil || !hints.OnlyDetachedNears {
			return false
		}
	}
	for _, n := range source.Objects {
		if n.Top != nil || n.Left != nil || n.NearKey != nil || n.GridRows != nil || n.GridColumns != nil || n.IsSequenceDiagram() {
			return false
		}
	}
	for _, e := range g.Edges {
		if e.IsNestedProxy || e.IsCurve || e.MovingIcon.Footprint != 0 {
			return false
		}
	}
	return true
}

func canTryAlternative(ctx context.Context, source *d2graph.Graph, g *layoutgraph.Graph) bool {
	return len(g.Nodes) >= 3 && len(g.Nodes) <= 100 && len(g.Edges) >= 2 && len(g.Edges) <= 120 &&
		!g.IsRootHierarchy && !g.HasRootNear && !g.IsTweenSample && canTryPlacement(ctx, source, g)
}

type alternativeBuilder func(context.Context, seedInput, seedResult) (seedInput, bool, error)

type placementTrial struct {
	build   alternativeBuilder
	reorder bool
}

func placementTrials() [3]placementTrial {
	return [3]placementTrial{
		{frameOrderTrial, true},
		{perpendicularScopeTrial, false},
		{rankedScopeTrial, false},
	}
}

// A changed discovery order gets one configured start. A star of
// independent banks gets a second arrangement of its interchangeable
// arms. A local scope trial reuses the ordinary placement's seed.
func (t placementTrial) starts(input seedInput, seeds []int64, winner int64) []int64 {
	if !t.reorder {
		return []int64{winner}
	}
	for scope := range input.graph.Containers {
		if bankFan(input.graph, scope) {
			return seeds[:min(2, len(seeds))]
		}
	}
	return seeds[:1]
}

// Try a different placement only after the ordinary seeds have produced a
// complete drawing. Each builder changes private placement hints; the final
// result is validated against the original input before it can be selected.
func selectLayoutAlternative(ctx context.Context, source *d2graph.Graph, input seedInput, seeds []int64, concurrency int, placementSeed int64, ordinary seedResult, preview *trialPreview) (seedResult, error) {
	if !canTryAlternative(ctx, source, ordinary.graph) {
		return ordinary, nil
	}
	var baseline, selected *alternativeMeasure
	triedPlacement := false
	relayout := func(t placementTrial) (seedResult, error) {
		if triedPlacement {
			return ordinary, nil
		}
		trial, ok, err := t.build(ctx, input, ordinary)
		if err != nil || !ok {
			return ordinary, err
		}
		triedPlacement = true
		reorder := t.reorder
		starts := t.starts(trial, seeds, placementSeed)
		result := preview.placement
		if !preview.matches(trial, reorder, starts) {
			result, err = runLocalSeeds(ctx, trial, starts, min(concurrency, len(starts)))
		}
		if err != nil {
			return ordinary, err
		}
		before, err := measureAlternative(ctx, ordinary)
		if err != nil {
			return ordinary, err
		}
		baseline, selected = &before, &before
		rough, err := measureAlternative(ctx, result)
		if err != nil {
			return ordinary, err
		}
		// Structural finishing is expensive. The new placement should already
		// fix part of the problem before spending another search on it.
		if !rough.worthFinishing(before, reorder) {
			return ordinary, nil
		}
		// A fully routed start that already untangles a dense group needs
		// only spacing and the final comparison against the ordinary drawing.
		untangled := reorder && before.InteriorCrossings >= 4 && 2*rough.InteriorCrossings <= before.InteriorCrossings &&
			rough.bends <= before.bends && rough.wire <= before.wire
		if !untangled {
			if err := finishLayout(ctx, source, trial, &result); err != nil {
				return ordinary, err
			}
		}
		result, err = finishSpacing(ctx, trial, result, rankedScopes(input.graph))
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
	// Spend one placement search on the first eligible structural change.
	// Try ordering a congested frame graph, then turning a chain, then ranking.
	// Packing is a local reroute and can also improve a selected order.
	trials := placementTrials()
	for i := 0; i <= len(trials); i++ {
		build := func() (seedResult, error) {
			if i == len(trials) {
				return inventoryPackingCandidate(ctx, source, input, best)
			}
			return relayout(trials[i])
		}
		var err error
		best, err = refineSeedResult(ctx, best, func() (seedResult, error) {
			candidate, err := build()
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

type alternativeMeasure struct {
	quality.Metrics
	bends, coincident, backward, escapes int
	corners                              map[layoutgraph.EntityID][2]float64
	area, wire, width, height            float64
}

func measureAlternative(ctx context.Context, r seedResult) (alternativeMeasure, error) {
	g := r.graph
	m, err := r.inspectQuality(ctx)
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

// A wide, shallow board can save area by making every label smaller in
// a width-limited document. Allow one normal gap of growth on small drawings.
func (m alternativeMeasure) exceedsSizeLimits(b alternativeMeasure) (tooWide, tooLarge, tooLong bool) {
	return m.width > max(b.width/0.8, b.width+layoutgraph.ConnectedNodeGap),
		m.area > 1.12*b.area, m.wire > 1.12*b.wire
}

func (m alternativeMeasure) worthFinishing(b alternativeMeasure, reorderedFrames bool) bool {
	// A reordered frame layout already places its frames. A ranked scope
	// still needs the hierarchy finisher to align and compact its new ranks.
	if reorderedFrames {
		tooWide, tooLarge, tooLong := m.exceedsSizeLimits(b)
		if tooWide && tooLarge && tooLong {
			return false
		}
	}
	return m.InteriorCrossings <= b.InteriorCrossings && m.materialGain(b)
}

func (m alternativeMeasure) improves(b alternativeMeasure) bool {
	tooWide, tooLarge, tooLong := m.exceedsSizeLimits(b)
	if tooWide || tooLarge || tooLong {
		return false
	}
	if m.NodeOverlaps > b.NodeOverlaps || m.RouteObstructions > b.RouteObstructions || m.TextOcclusions > b.TextOcclusions ||
		m.HiddenTerminals > b.HiddenTerminals || m.InteriorCrossings > b.InteriorCrossings || m.coincident > b.coincident ||
		m.escapes > b.escapes || !m.preservesCorners(b) || m.backward > b.backward {
		return false
	}
	extra := max(0, m.bends-b.bends)
	// Pay for extra turns with actual route savings. Inventory layouts may
	// incur additional turns outside a newly compact frame.
	if extra > 2 && (m.area > .8*b.area || m.wire > .8*b.wire || b.wire-m.wire < float64(extra)*layoutgraph.ConnectedNodeGap) {
		return false
	}
	return m.materialGain(b)
}

func (m alternativeMeasure) materialGain(b alternativeMeasure) bool {
	return m.wire < .84*b.wire || m.area < .76*b.area && m.wire <= b.wire ||
		m.InteriorCrossings < b.InteriorCrossings && float64(m.InteriorCrossings) <= .67*float64(b.InteriorCrossings) ||
		m.bends+4 <= b.bends && float64(m.bends) <= .7*float64(b.bends) ||
		m.coincident < b.coincident && m.bends <= b.bends && m.wire <= b.wire
}
