package d2talalayout

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/label"
)

type placementMode uint8

const (
	reseed placementMode = iota
	alignRows
	rankRoot
	rankGroups
)

type automaticPlan struct {
	mode placementMode
	seed int64
}

// Use the first routed drawing as a cheap indication of where the ordinary
// placement is struggling. Spend at most one additional start. The seed values
// are deterministic samples chosen empirically for each kind of placement.
// Only the finished drawing can displace the ordinary result.
func chooseAutomaticLayout(ctx context.Context, src *d2graph.Graph, input seedInput, seeds []int64, best seedResult) automaticPlan {
	g, m := input.graph, best.metrics
	edges, x := int64(len(g.Edges)), m.InteriorCrossings
	if edges < 6 || edges > 80 || len(g.Nodes) > 200 || x >= edges || m.HiddenTerminals*4 > edges ||
		x < 2 && m.TextOcclusions == 0 && m.HiddenTerminals < 4 {
		return automaticPlan{}
	}
	if _, explicit := src.Data["tala-seeds"]; explicit || !slices.Equal(seeds, DefaultOptions().Seeds) ||
		g.IsRootHierarchy || g.HasRootNear || g.IsTweenSample || g.HasFixedNode() || layoutgraph.HasTransactionWorkGuard(ctx) ||
		src.Root.IsGridDiagram() || src.Root.IsSequenceDiagram() || src.Root.WidthAttr != nil || src.Root.HeightAttr != nil ||
		!canTryPlacement(ctx, src, g) {
		return automaticPlan{}
	}
	for _, n := range g.Nodes {
		if n.ForceHierarchy || len(n.Nears) != 0 {
			return automaticPlan{}
		}
	}

	var labels int64
	var crossesScope bool
	for _, e := range g.Edges {
		if e.From.Container != e.To.Container {
			crossesScope = true
		}
		if e.Label != nil {
			labels++
		}
	}
	// Let the dedicated parallel layouts align split-and-join paths.
	// With captions, only defer to matched branches across two frames.
	// Other fans can still need a different placement to uncover text.
	if labels == 0 && (hierarchy.MayHaveParallelStages(g) || findPathLanes(best.graph) != nil) ||
		labels > 0 && m.TextOcclusions == 0 && hierarchy.HasMatchedBranches(best.graph) {
		return automaticPlan{}
	}
	// Caption-heavy searches are costly. Reserve them for a combination of
	// obscured text, multiple crossings and routes leaking out of a frame.
	if edges > 16 && labels*2 > edges && (x < 2 || m.TextOcclusions < 2 || containedSeedRoutes(best.graph)) {
		return automaticPlan{}
	}
	switch {
	case len(g.Containers) == 1:
		// Without groups, vary the placement of crowded branches directly.
		if x >= 2 && x*4 < edges && m.HiddenTerminals > 0 && m.TextOcclusions == 0 && labels > 0 {
			return automaticPlan{reseed, 32}
		}
	case x > 0 && m.TextOcclusions > 0 && edges >= 16:
		return automaticPlan{reseed, 23}
	case g.IsRootOrthogonal:
		// The remaining trials can force ranks across the entire board.
		return automaticPlan{}
	case x*2 >= edges:
		// Many crossing pairs justify a sweep in both directions.
		return automaticPlan{rankRoot, 1}
	case x >= 4 && m.HiddenTerminals > 0:
		// Rows can open up the channels between groups. If some of the
		// crossings are internal, vary the interiors as well.
		if m.CrossContainerCrossings == x {
			return automaticPlan{alignRows, 37}
		}
		return automaticPlan{reseed, 14}
	case x >= 2 && m.CrossContainerCrossings == x && edges <= 32:
		// Preserve the winning seed when opening crowded ports between frames.
		if m.HiddenTerminals > 0 {
			return automaticPlan{rankGroups, best.seed}
		}
		return automaticPlan{rankGroups, 2}
	case m.TextOcclusions > 0 && edges <= 16 && (crossesScope || hasLocalBranches(g)),
		crossesScope && x == 0 && m.HiddenTerminals >= 4 && int64(len(g.Nodes)) > edges:
		return automaticPlan{rankGroups, 2}
	}
	return automaticPlan{}
}

// With no wires between scopes, reserve the small caption repair trial
// for independent branches of a fork or join. Ranking a chain with a
// shortcut, repeated wire or return link rarely opens up space for text.
func hasLocalBranches(g *layoutgraph.Graph) bool {
	type link struct{ from, to *layoutgraph.Node }
	links := make(map[link]bool)
	for _, e := range g.Edges {
		from, to, ok := e.DirectedEndpoints()
		if ok && from != to && !from.IsContainer() && !to.IsContainer() {
			links[link{from, to}] = true
		}
	}
	adjacent := func(a, b *layoutgraph.Node) bool {
		return links[link{a, b}] || links[link{b, a}]
	}
	for a := range links {
		if links[link{a.to, a.from}] {
			continue
		}
		for b := range links {
			if a == b || links[link{b.to, b.from}] {
				continue
			}
			if a.from == b.from && !adjacent(a.to, b.to) ||
				a.to == b.to && !adjacent(a.from, b.from) {
				return true
			}
		}
	}
	return false
}

func (p automaticPlan) build(ctx context.Context, src *d2graph.Graph, input seedInput) seedResult {
	// Keep the trial's two-way flow detection private even on the serial
	// path. A failed optional placement leaves the ordinary search intact.
	var found atomic.Bool
	r, _ := refineSeedResult(ctx, seedResult{}, func() (seedResult, error) {
		return p.place(hierarchy.WithTwoWayFlows(ctx, &found), src, input)
	})
	return r
}

func (p automaticPlan) place(ctx context.Context, src *d2graph.Graph, input seedInput) (seedResult, error) {
	trial := input
	if p.mode == rankGroups || p.mode == rankRoot {
		g, err := layoutgraph.Clone(ctx, input.graph)
		if err != nil {
			return seedResult{}, err
		}
		g.IsRootHierarchy = true
		if p.mode == rankGroups {
			free := freeLayoutScopes(input, 2)
			for _, n := range g.Nodes {
				if free[n.ID] {
					n.ForceHierarchy = true
				}
			}
		}
		g.MarkSharedInput()
		trial.graph = g
	}
	if p.mode == alignRows {
		ctx = placement.WithHerdRows(ctx)
	}

	// Only nested ranks need a second structural search to fit the frames.
	// A new seed or a sweep can go directly to routing and spacing.
	var candidate seedResult
	var err error
	if p.mode == rankGroups {
		candidate, err = runLocalSeeds(ctx, trial, []int64{p.seed}, 1)
		if err != nil {
			return seedResult{}, err
		}
		if err := finishLayout(ctx, src, trial, &candidate); err != nil {
			return seedResult{}, err
		}
	} else {
		opts := engine.LayoutOptions{Seed: p.seed}
		if p.mode == rankRoot {
			opts.ReorderHierarchyLayers = true
			opts.CompactHierarchyChannels = true
		}
		var g *layoutgraph.Graph
		g, err = runSeedWithOptions(engine.WrapFastContext(ctx), trial, opts)
		if err != nil {
			return seedResult{}, err
		}
		candidate, err = evaluateSeedResult(ctx, trial, g)
		if err != nil {
			return seedResult{}, err
		}
		candidate.seed = p.seed
		candidate, err = finishSelectedLayout(ctx, src, trial, candidate, supportsRouteRefinements(src))
		if err != nil {
			return seedResult{}, err
		}
	}
	// A crossing-free start is worth fitting to crowded attachment points.
	if candidate.metrics.InteriorCrossings == 0 && (p.mode == reseed || candidate.metrics.HiddenTerminals > 0) {
		candidate, err = considerElasticStretch(ctx, src, trial, candidate)
		if err != nil {
			return seedResult{}, err
		}
		candidate, err = considerGeometryPolish(ctx, trial, candidate)
		if err != nil {
			return seedResult{}, err
		}
	}
	if canFinishSpacing(src) {
		candidate, err = finishSpacing(ctx, trial, candidate, rankedScopes(input.graph))
		if err != nil {
			return seedResult{}, err
		}
		candidate, err = containFrameConnections(ctx, trial, candidate)
		if err != nil {
			return seedResult{}, err
		}
		candidate, err = repairCrossedLanes(ctx, trial, candidate)
		if err != nil {
			return seedResult{}, err
		}
	}
	if supportsRefinementStyles(src) {
		if err := routing.SeparateSharedArrivals(ctx, candidate.graph); err != nil {
			return seedResult{}, err
		}
	}
	if trial.graph != input.graph {
		restoreScopeHints(input, candidate.graph)
	}
	r, err := evaluateSeedResult(ctx, input, candidate.graph)
	r.seed = p.seed
	return r, err
}

func selectAutomaticLayout(ctx context.Context, src *d2graph.Graph, input seedInput, best, trial seedResult) (seedResult, error) {
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		// Geometry-only passes can retain the earlier score and metrics.
		original := best
		original.flags &^= seedHasMetrics
		b, err := measureAlternative(ctx, original)
		if err != nil {
			return best, err
		}
		if insetStraightAlternatives(trial.graph, b) {
			seed := trial.seed
			trial, err = evaluateSeedResult(ctx, input, trial.graph)
			if err != nil {
				return best, err
			}
			trial.seed = seed
		}
		if trial.metrics.TextOcclusions > 0 && trial.metrics.TextOcclusions < b.TextOcclusions {
			trial, err = alignTrialCaption(ctx, input, best, trial)
			if err != nil || trial.graph == best.graph {
				return best, err
			}
		}
		m, err := measureAlternative(ctx, trial)
		if err != nil || !autoImproves(m, b) || !containedSeedRoutes(trial.graph) {
			return best, err
		}
		// Detached titles and sidebars are absent from these bounds.
		if !src.IsWholeLayout() && (m.width > 1.25*b.width || m.height > 1.25*b.height) {
			return best, nil
		}
		if ok, err := preservesRouteClearance(ctx, best.graph, trial.graph); err != nil || !ok {
			return best, err
		}
		return trial, nil
	})
}

func autoImproves(m, b alternativeMeasure) bool {
	if m.NodeOverlaps > b.NodeOverlaps || m.RouteObstructions > b.RouteObstructions ||
		m.InteriorCrossings > b.InteriorCrossings || m.TextOcclusions > b.TextOcclusions ||
		m.HiddenTerminals > b.HiddenTerminals || m.escapes > b.escapes || m.coincident > b.coincident {
		return false
	}
	clearer := m.TextOcclusions < b.TextOcclusions
	// Endpoint contacts include intentional shared branches. Allow a small
	// increase only for a substantial simplification or clearer text.
	simpler := m.bends+4 <= b.bends && 2*m.bends <= b.bends && m.wire < b.wire
	if m.Crossings > b.Crossings && !(clearer && m.Crossings <= b.Crossings+1 || simpler && m.Crossings <= b.Crossings+2) {
		return false
	}
	// Measure the final bounds. A substantial untangling may trade some
	// whitespace for shorter, straighter wires.
	area, before := m.width*m.height, b.width*b.height
	if max(m.width, m.height) > 1.4*max(b.width, b.height) || area > 1.5*before ||
		m.wire > 1.2*b.wire || m.bends > b.bends+4 {
		return false
	}
	untangled := m.InteriorCrossings+4 <= b.InteriorCrossings && 2*m.InteriorCrossings <= b.InteriorCrossings
	if area > 1.2*before && !(untangled && m.bends < b.bends && m.wire < b.wire) {
		return false
	}
	if !clearer {
		// Allow one extra dogleg to clear the last crossing within the
		// existing footprint and roughly the same length of wire.
		cleared := m.InteriorCrossings == 0 && b.InteriorCrossings > 0 && m.bends <= b.bends+2 && m.wire <= 1.05*b.wire
		if m.wire > 1.1*b.wire || m.bends > b.bends && (area > before || m.wire >= b.wire && !cleared) {
			return false
		}
	}
	margin := 2.0
	if untangled {
		// On a much cleaner drawing a port may give up at most a third
		// of the preferred corner inset.
		margin = pathInset / 3.0
	}
	for id, pair := range m.corners {
		old := b.corners[id]
		if pair[0] > old[0]+margin || pair[1] > old[1]+margin {
			return false
		}
	}
	// After a caption repair both drawings can be clear. If the trial
	// halves the bends and shortens the routes, keep it within the area
	// budget above. Smaller bend savings still need a smaller footprint.
	return clearer || m.InteriorCrossings < b.InteriorCrossings || simpler ||
		m.bends+4 <= b.bends && m.wire <= b.wire && area < before
}

// If a single newly obstructed caption spoils an otherwise clearer drawing,
// try nearby positions on its own wire, checking every painted contact.
func alignTrialCaption(ctx context.Context, input seedInput, best, trial seedResult) (seedResult, error) {
	a, err := quality.InspectLoopClearance(ctx, best.graph)
	if err != nil {
		return best, err
	}
	b, err := quality.InspectLoopClearance(ctx, trial.graph)
	if err != nil {
		return best, err
	}
	labels := make(map[layoutgraph.EntityID]bool)
	if !b.CollectObstructedRoutes(a, nil, labels, nil) || len(labels) != 1 {
		return trial, nil
	}
	for _, e := range trial.graph.Edges {
		if !labels[e.ID] || e.Label == nil || e.Label.PositionFixed() {
			continue
		}
		for _, pos := range []label.Position{label.UnlockedTop, label.UnlockedBottom} {
			for _, v := range []float64{.5, .4, .6} {
				e.Label.Position, e.LabelPercentage = pos, v
				m, err := quality.InspectLoopClearance(ctx, trial.graph)
				if err != nil {
					return best, err
				}
				if m.PreservesExceptCrossings(a) && containedSeedRoutes(trial.graph) {
					r, err := evaluateSeedResult(ctx, input, trial.graph)
					r.seed = trial.seed
					return r, err
				}
			}
		}
		return best, nil
	}
	return trial, nil
}
