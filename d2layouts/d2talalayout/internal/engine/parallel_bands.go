package engine

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

func ParallelBandCandidate(ctx context.Context, g *layoutgraph.Graph, grow bool) (*layoutgraph.Graph, error) {
	candidate, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return nil, err
	}
	headers := make(map[*layoutgraph.Node]bool)
	for i, n := range g.Nodes {
		dst := candidate.Nodes[i]
		if n.Hierarchy != nil {
			dst.Hierarchy.LevelCount = n.Hierarchy.LevelCount
		}
		if n.Label != nil && n.Label.PositionFixed() {
			dst.Label.FixPosition()
		}
		if n.IsContainer() && n.Label != nil && !n.Label.PositionFixed() {
			headers[dst] = true
		}
	}
	ok, err := hierarchy.PlaceParallelBands(ctx, candidate, grow)
	if err != nil || !ok {
		return g, err
	}
	if err = reroutePlaced(ctx, candidate); err != nil {
		return nil, err
	}
	if err = routing.RouteNestedChannels(ctx, candidate, headers, true); err != nil {
		return nil, err
	}
	if err = routing.PreferNestedHeaders(ctx, candidate, headers); err != nil {
		return nil, err
	}
	placement.Normalize(candidate)
	return candidate, nil
}

func LeafBankPipelineCandidate(ctx context.Context, g *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	candidate, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return nil, err
	}
	headers := make(map[*layoutgraph.Node]bool)
	for i, n := range g.Nodes {
		dst := candidate.Nodes[i]
		if n.Label != nil && n.Label.PositionFixed() {
			dst.Label.FixPosition()
		}
		if n.IsContainer() && n.Label != nil && !n.Label.PositionFixed() {
			headers[dst] = true
		}
	}
	ok, err := hierarchy.PlaceLeafBankPipeline(ctx, candidate)
	if err != nil || !ok {
		return g, err
	}
	if err = reroutePlaced(ctx, candidate); err != nil {
		return nil, err
	}
	if err = routing.PreferNestedHeaders(ctx, candidate, headers); err != nil {
		return nil, err
	}
	placement.Normalize(candidate)
	return candidate, nil
}
