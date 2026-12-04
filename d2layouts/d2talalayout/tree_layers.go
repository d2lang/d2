package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/trees"
	"github.com/d2lang/d2/lib/geo"
)

// considerStackedTreeLayers lays out in layers each scope where tree placement
// stacked a group of branches behind another, and keeps that drawing when the
// completed-layout score prefers it.
//
// Tree placement puts each group of an isolated tree's branches on a side of
// its own around the root, a group being the branches that point the same way
// and end in the same arrowhead at the root. A root has four sides, so a fifth
// group is placed beyond a group already on a side, and its connections to the
// root detour around that group. The layered placement that a declared
// direction gets has no such limit. The trial gives each such scope the
// direction down for that placement only and removes it again before the
// drawing is finished and scored, so later passes treat it as undirected.
func considerStackedTreeLayers(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, refineRoutes bool) (seedResult, error) {
	g := incumbent.graph
	if len(input.graph.Directions) > 0 || g.Directions == nil || len(g.Directions) > 0 || len(g.Trees) == 0 || len(g.Nodes) > 250 || len(g.Edges) > 300 {
		return incumbent, nil
	}
	return considerSeedCandidate(ctx, incumbent, func() (seedResult, error) {
		scopes, err := trees.StackedTreeScopes(ctx, g)
		if err != nil || len(scopes) == 0 {
			return incumbent, err
		}
		declOrder, authoredNears, fixedSize := directedScopeInputs(source, input)
		hasContainers := false
		for _, n := range g.Nodes {
			if n.IsContainer() {
				hasContainers = true
				break
			}
		}
		// The candidate is a clone, so the incumbent carries the directions
		// only while the candidate is built.
		for _, scope := range scopes {
			g.Directions[scope] = geo.Bottom
		}
		candidate, err := func() (*layoutgraph.Graph, error) {
			defer clear(g.Directions)
			return engine.DirectedScopeCandidate(ctx, g, input.graph, declOrder, authoredNears, engine.DirectedCandidateOptions{
				Compact:        true,
				AlignEndpoints: hasContainers && len(g.Edges) <= 80,
				FixedSize:      fixedSize,
			})
		}()
		if err != nil || candidate == g {
			return incumbent, err
		}
		clear(candidate.Directions)
		placed, err := evaluateSeedResult(ctx, input, candidate)
		if err != nil {
			return incumbent, err
		}
		finished, err := finishSelectedLayout(ctx, source, input, placed, refineRoutes)
		if err != nil {
			return incumbent, err
		}
		result, err := evaluateSeedResult(ctx, input, finished.graph)
		if err != nil {
			return incumbent, err
		}
		result.seed = incumbent.seed
		return result, nil
	})
}
