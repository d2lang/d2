package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2target"
)

// Direct links compete only on free meshes. With no rank or annotation
// constraints, moving a hub can make all of its neighbors visible at once.
func considerSightlines(ctx context.Context, d *d2graph.Graph, input seedInput, best, preElastic seedResult) (seedResult, error) {
	g := best.graph
	if len(g.Nodes) < 6 || len(g.Nodes) > 64 || len(g.Edges) < len(g.Nodes) || len(g.Edges) > 128 ||
		d.Root.GridRows != nil || d.Root.GridColumns != nil || g.IsTweenSample || g.IsRootHierarchy || d.Root.Direction.Value != "" || d.Root.WidthAttr != nil || d.Root.HeightAttr != nil ||
		!canFinishSpacing(d) || !supportsRouteRefinements(d) {
		return best, nil
	}
	for _, o := range d.Objects {
		if o.Shape.Value != "" && o.Shape.Value != d2target.ShapeRectangle || o.NearKey != nil || o.Left != nil || o.Top != nil || o.GridRows != nil || o.GridColumns != nil || o.IsContainer() {
			return best, nil
		}
	}
	for _, n := range g.Nodes {
		if n.ForceHierarchy || n.RigidSize || n.FixedTopLeft != nil || n.IsInvisible || n.Label != nil && (n.Label.Position.IsOutside() || n.Label.Position.IsBorder()) || min(n.Width, n.Height) < 32 {
			return best, nil
		}
	}
	turns := 0
	for _, e := range g.Edges {
		if e.From == e.To || e.KeepExplicit || e.IsInvisible || e.IsCurve || e.IsNestedProxy || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.MovingIcon.Footprint != 0 ||
			e.SourceArrowhead != layoutgraph.NoArrowhead && e.SourceArrowhead != layoutgraph.TriangleArrowhead || e.TargetArrowhead != layoutgraph.NoArrowhead && e.TargetArrowhead != layoutgraph.TriangleArrowhead {
			return best, nil
		}
		turns += len(e.Points) - 2
	}
	if turns < 4 {
		return best, nil
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		before, err := best.inspectQuality(ctx)
		if err != nil || before.InteriorCrossings == 0 {
			return best, err
		}
		trial, err := layoutgraph.Clone(ctx, g)
		if err != nil {
			return best, err
		}
		// Elastic stretching may have expanded compact nodes to relieve
		// orthogonal OVG port crowding. Direct sightline links leave along
		// center rays without orthogonal port contention, so restore natural
		// node dimensions before searching for a direct mesh.
		origByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(input.graph.Nodes))
		for _, orig := range input.graph.Nodes {
			if orig != nil {
				origByID[orig.ID] = orig
			}
		}
		restoredElastic := false
		for _, n := range trial.Nodes {
			if n == nil || n.RigidSize {
				continue
			}
			orig := origByID[n.ID]
			if orig == nil || orig.Width <= 0 || orig.Height <= 0 {
				continue
			}
			if n.Width > orig.Width+0.5 || n.Height > orig.Height+0.5 {
				restoredElastic = true
				n.Width = orig.Width
				n.Height = orig.Height
				if n.FontSize != nil && orig.FontSize != nil {
					fs := *orig.FontSize
					n.FontSize = &fs
				}
				if n.Label != nil && orig.Label != nil {
					n.Label.Width = orig.Label.Width
					n.Label.Height = orig.Label.Height
				}
			}
		}
		ok, err := placement.PlaceSightlinesWithMaxArea(ctx, trial, best.score.area*1.1, func(n int, run func(int)) bool {
			return runParallelTrials(ctx, n, nil, run)
		})
		if err != nil || !ok {
			return best, err
		}
		after, err := quality.Inspect(ctx, trial)
		// When elastic stretching inflated box sizes in g, its border-to-border
		// orthogonal wire length shrank artificially as box edges grew closer.
		// Compare natural-sized direct links against the matching natural-sized
		// pre-elastic orthogonal wire baseline when elastic stretch was undone.
		wireBaseline := totalVisibleRouteLength(g)
		if restoredElastic && preElastic.graph != nil && preElastic.graph != g {
			wireBaseline = max(wireBaseline, totalVisibleRouteLength(preElastic.graph))
		}
		if err != nil || after.NodeOverlaps != 0 || after.RouteObstructions != 0 || after.TextOcclusions != 0 || after.HiddenTerminals != 0 ||
			after.InteriorCrossings > before.InteriorCrossings || after.Crossings > before.Crossings || totalVisibleRouteLength(trial) > wireBaseline*.8 {
			return best, err
		}
		candidate, err := evaluateSeedResult(ctx, input, trial)
		if err != nil || candidate.score.area > best.score.area*1.1 {
			return best, err
		}
		candidate.seed = best.seed
		return candidate, nil
	})
}
