package engine

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/shape"
)

// HasNestedHierarchy reports whether a compound scope has requested or already
// selected layered placement. Flat diagrams use the ordinary layout pipeline.
func HasNestedHierarchy(graph *layoutgraph.Graph) bool {
	if len(graph.Nodes) > 128 || len(graph.Edges) > 256 || len(graph.Containers) <= 1 {
		return false
	}
	if graph.IsRootHierarchy {
		return true
	}
	for _, n := range graph.Nodes {
		if n.IsContainer() && (n.ForceHierarchy || n.Hierarchy != nil) {
			return true
		}
	}
	return false
}

// NestedHierarchyCandidate evaluates the containment tree on a private graph.
func NestedHierarchyCandidate(ctx context.Context, graph *layoutgraph.Graph, order map[layoutgraph.EntityID]int) (*layoutgraph.Graph, error) {
	if !HasNestedHierarchy(graph) {
		return graph, nil
	}
	for _, n := range graph.Nodes {
		if n.FixedTopLeft != nil || len(n.Nears) > 0 || n.Sequence != nil || n.Cluster != nil || n.IsInvisible || (n.IsContainer() && n.ShapeType() != shape.SQUARE_TYPE && n.ShapeType() != "") {
			return graph, nil
		}
	}
	candidate, err := layoutgraph.Clone(ctx, graph)
	if err != nil {
		return nil, err
	}
	// Full-layout clones release automatically chosen decoration positions.
	// Preserve authored fixed positions while reflowing existing boxes.
	for i, n := range graph.Nodes {
		if n.Hierarchy != nil && candidate.Nodes[i].Hierarchy != nil {
			// Clone retains membership but clears discovery metadata. Local
			// forced scopes leave neighboring, already-ranked components in place.
			candidate.Nodes[i].Hierarchy.LevelCount = n.Hierarchy.LevelCount
		}
		if n.Label != nil && n.Label.PositionFixed() {
			candidate.Nodes[i].Label.FixPosition()
		}
		if n.Icon != nil && n.Icon.PositionFixed() {
			candidate.Nodes[i].Icon.FixPosition()
		}
	}
	for i, e := range graph.Edges {
		if e.Label != nil && e.Label.PositionFixed() {
			candidate.Edges[i].Label.FixPosition()
		}
	}
	headers := make(map[*layoutgraph.Node]bool)
	changed, err := hierarchy.PlaceNested(ctx, candidate, order, headers)
	if err != nil {
		return nil, err
	}
	if !changed {
		return graph, nil
	}
	if err := reroutePlaced(ctx, candidate); err != nil {
		return nil, err
	}
	if err := routing.RouteNestedChannels(ctx, candidate, headers, false); err != nil {
		return nil, err
	}
	if err := routing.PreferNestedHeaders(ctx, candidate, headers); err != nil {
		return nil, err
	}
	placement.Normalize(candidate)
	return candidate, nil
}
