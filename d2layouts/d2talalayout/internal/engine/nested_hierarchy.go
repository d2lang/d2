package engine

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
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
// The caller must refuse authored nears first: every near and cluster in a
// scope that is laid out again is taken for one the ordinary placement
// derived, and dropped. Align, and the report that lining up moved a block,
// are those of hierarchy.PlaceNested.
func NestedHierarchyCandidate(ctx context.Context, graph *layoutgraph.Graph, order map[layoutgraph.EntityID]int, align bool) (*layoutgraph.Graph, bool, error) {
	if !HasNestedHierarchy(graph) {
		return graph, false, nil
	}
	// Nears and clusters do not stop the route: PlaceNested drops those of
	// the scopes it lays out again.
	for _, n := range graph.Nodes {
		if n.FixedTopLeft != nil || n.Sequence != nil || n.IsInvisible || (n.IsContainer() && n.ShapeType() != shape.SQUARE_TYPE && n.ShapeType() != "") {
			return graph, false, nil
		}
	}
	candidate, err := cloneGraphForPlacement(ctx, graph)
	if err != nil {
		return nil, false, err
	}
	// The graph of a finished layout is a clone, which keeps no loop extents.
	// Measure them, as the layout pipeline does before placement, so the
	// nested placement keeps room for the loops. Every route is redrawn below.
	loops.ComputeOffsets(candidate)
	headers := make(map[*layoutgraph.Node]bool)
	changed, aligned, err := hierarchy.PlaceNested(ctx, candidate, order, headers, align)
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return graph, false, nil
	}
	if err := reroutePlaced(ctx, candidate); err != nil {
		return nil, false, err
	}
	if err := routing.RouteNestedChannels(ctx, candidate, headers, false); err != nil {
		return nil, false, err
	}
	if err := routing.PreferNestedHeaders(ctx, candidate, headers); err != nil {
		return nil, false, err
	}
	placement.Normalize(candidate)
	return candidate, aligned, nil
}

// cloneGraphForPlacement clones graph while preserving fixed decoration
// positions, self-loop extents, and existing hierarchy level counts for
// untouched components.
func cloneGraphForPlacement(ctx context.Context, graph *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	candidate, err := layoutgraph.Clone(ctx, graph)
	if err != nil {
		return nil, err
	}
	for i, n := range graph.Nodes {
		if n.Hierarchy != nil && candidate.Nodes[i].Hierarchy != nil {
			candidate.Nodes[i].Hierarchy.LevelCount = n.Hierarchy.LevelCount
		}
		if n.Label != nil && n.Label.PositionFixed() {
			candidate.Nodes[i].Label.FixPosition()
		}
		if n.Icon != nil && n.Icon.PositionFixed() {
			candidate.Nodes[i].Icon.FixPosition()
		}
		candidate.Nodes[i].SeparateLoopCorners = n.SeparateLoopCorners
		if len(n.LoopOffsets) > 0 {
			candidate.Nodes[i].LoopOffsets = make(map[geo.Orientation]float64, len(n.LoopOffsets))
			for k, v := range n.LoopOffsets {
				candidate.Nodes[i].LoopOffsets[k] = v
			}
		}
	}
	for i, e := range graph.Edges {
		if e.Label != nil && e.Label.PositionFixed() {
			candidate.Edges[i].Label.FixPosition()
		}
	}
	return candidate, nil
}
