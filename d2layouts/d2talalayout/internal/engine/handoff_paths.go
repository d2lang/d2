package engine

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

// HandoffPathCandidate traces the proposed fan ports to the actual shapes
// before using ordinary label placement on a private copy.
func HandoffPathCandidate(ctx context.Context, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) (*layoutgraph.Graph, error) {
	trial, err := cloneGraphForPlacement(ctx, g)
	if err != nil {
		return nil, err
	}
	if !hierarchy.PlaceHandoffPaths(trial, order) {
		return g, ctx.Err()
	}

	if err := routing.TraceEdgesToShapeBorder(ctx, trial); err != nil {
		return nil, err
	}
	if err := labeling.Place(ctx, trial); err != nil {
		return nil, err
	}
	placement.Normalize(trial)
	return trial, nil
}
