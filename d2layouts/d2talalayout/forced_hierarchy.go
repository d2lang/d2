package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy/channels"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// layoutForcedHierarchy is deliberately opt-in. In particular, a hierarchical
// container on an automatic board does not change placement of its siblings.
// A uniformly non-orthogonal hierarchy already has a dedicated solver.
func layoutForcedHierarchy(ctx context.Context, graph *d2graph.Graph, seed int64, room map[string]int64) (bool, error) {
	if !nestedhints.WantsHierarchy(ctx, graph.Root) || len(graph.Objects) == 0 {
		return false, nil
	}
	if graph.Root.IsNonOrthogonalHierarchy() && denseKeepsKeywords(graph, true) {
		return false, nil
	}
	if len(graph.Objects) == 1 && len(graph.Edges) == 0 {
		if ok, err := placeMeasuredLeaf(ctx, graph); ok || err != nil {
			return ok, err
		}
	}
	// This drawing has a single owner. A declined attempt may have resized
	// shapes or placed child scopes. Discard it before starting any seeds.
	input, err := newLayoutInput(ctx, graph)
	if err != nil {
		return false, err
	}
	// A nested port projection may give positions to every leaf.
	// Only the wires between the pinned boxes still need layout.
	projected := graph.RootLevel > 0 && !graph.Root.IsHierarchical()
	if (len(graph.Edges) == 0 || projected) && placePinnedBoxes(graph, input, true) {
		remaining, err := channels.Connect(ctx, input.graph, input.graph.Edges)
		if err != nil || len(remaining) > 0 {
			return false, err
		}
		return true, applySeedResult(ctx, graph, seedResult{graph: input.graph, bindings: input.bindings})
	}
	if room != nil {
		for _, e := range input.graph.Edges {
			if e.D2ID == nil {
				continue
			}
			span := room[*e.D2ID]
			if span > maxResultCoordinate {
				return false, errJunctionSpace
			}
			e.JunctionSpan = int(span)
		}
	}
	ok, err := engine.LayoutChannels(ctx, input.graph, seed)
	if err != nil || !ok {
		return false, err
	}

	result := seedResult{graph: input.graph, bindings: input.bindings, seed: seed}
	steps := len(input.graph.Sequences) > 0
	stages := !steps && hierarchy.MayHaveParallelStages(input.graph)
	handoffs := supportsGroupedHandoffs(graph)
	if steps || stages || handoffs {
		// Only step expansion can consume edges. The other two
		// refinements compare complete candidates. In either case keep
		// the original measurements separate from the placed graph.
		measured, err := newLayoutInput(ctx, graph)
		if err != nil {
			return false, err
		}
		if stages || handoffs {
			// Both comparisons use the incumbent's score, including
			// its area when a shorter path trades a bend for a crossing.
			result, err = evaluateSeedResult(ctx, measured, result.graph)
			result.seed = seed
			if err == nil && stages {
				result, err = considerParallelStages(ctx, graph, measured, result)
			}
		} else {
			result.sequenceEdges, err = validateLayoutResultTopology(ctx, measured.graph, result.graph)
			if err == nil {
				err = validateLayoutResultMetadata(ctx, measured.graph, result.graph, result.sequenceEdges)
			}
		}
		if err != nil {
			return false, err
		}
		if handoffs {
			result, err = considerHandoffs(ctx, graph, measured, result)
			if err != nil {
				return false, err
			}
		}
	}
	applyNonOrthogonalHierarchyContainers(graph, input, result.graph)
	return true, applySeedResult(ctx, graph, result)
}

// Each frame of a tween is a separate request. A single measured rectangle
// with a centered caption has a unique placement. Avoid constructing an
// entire engine graph and identity maps on every frame, while retaining
// the ordinary input validation, font metadata and atomic patch.
func placeMeasuredLeaf(ctx context.Context, g *d2graph.Graph) (bool, error) {
	o := g.Objects[0]
	if o == nil || o.Box == nil || g.Root.Parent != nil || len(g.Root.ChildrenArray) != 1 ||
		g.Root.ChildrenArray[0] != o || o.Parent != g.Root || len(o.ChildrenArray) > 0 {
		return false, nil
	}
	if o.Shape.Value != "" && o.Shape.Value != d2target.ShapeRectangle || o.Port != nil || o.Layout != nil ||
		o.Top != nil || o.Left != nil || o.NearKey != nil || o.Icon != nil || o.Is3D() || o.IsMultiple() ||
		o.ContentAspectRatio != nil || o.LabelPosition != nil || o.Language != "" {
		return false, nil
	}
	if o.Width > limits.MaxGraphSize || o.Height > limits.MaxGraphSize ||
		float64(o.LabelDimensions.Width) > o.Width || float64(o.LabelDimensions.Height) > o.Height ||
		nestedhints.LayoutHintsFromContext(ctx, g) != nil {
		return false, nil
	}
	visits := []d2ObjectVisit{{object: o, parent: g.Root, depth: 1}}
	if err := validateD2GraphStructure(g, visits, map[*d2graph.Object]struct{}{o: {}}); err != nil {
		return false, err
	}
	if err := validateD2Objects(ctx, visits, false); err != nil {
		return false, err
	}
	n := layoutgraph.Node{Box: geo.Box{TopLeft: &geo.Point{}, Width: o.Width, Height: o.Height}}
	if o.HasLabel() {
		n.Label = &layoutgraph.Label{Position: label.InsideMiddleCenter, Width: float64(o.LabelDimensions.Width), Height: float64(o.LabelDimensions.Height)}
	}
	if o.Style.FontSize == nil || o.HasLayoutFontSize() {
		n.FontSize = new(o.Text().FontSize)
	}
	obj, err := buildObjectPatch(ctx, o, &n)
	if err != nil {
		return false, err
	}
	return true, commitLayoutPatch(ctx, d2Patch{graph: g, objects: []d2ObjectPatch{obj}})
}
