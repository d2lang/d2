package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

func considerHandoffs(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult) (seedResult, error) {
	grouped := supportsGroupedHandoffs(source)
	if !grouped && !supportsHandoffs(source) {
		return incumbent, nil
	}
	order := make(map[layoutgraph.EntityID]int, len(source.Objects))
	for i, obj := range source.Objects {
		order[input.bindings.objectIDs[obj]] = i
	}
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		g, err := layoutgraph.Clone(ctx, incumbent.graph)
		if err != nil {
			return seedResult{}, err
		}
		// Clone carries the selected positions but clears the seed's
		// placement flags. Retain title positions supplied by the caller.
		for _, panel := range g.Nodes {
			if panel.IsContainer() && panel.Label != nil && source.Objects[order[panel.ID]].LabelPosition != nil {
				panel.Label.FixPosition()
			}
		}
		for i, e := range g.Edges {
			if e.Label != nil && incumbent.graph.Edges[i].Label.PositionFixed() {
				e.Label.FixPosition()
			}
		}
		var changed bool
		if grouped {
			changed, err = hierarchy.PlaceGroupedHandoffs(ctx, g, order)
		} else {
			changed, err = hierarchy.PlaceHandoffs(ctx, g, order)
		}
		if err != nil || !changed {
			return incumbent, err
		}
		before, err := quality.Inspect(ctx, incumbent.graph)
		if err != nil {
			return seedResult{}, err
		}
		after, err := quality.Inspect(ctx, g)
		if err != nil {
			return seedResult{}, err
		}
		if grouped && (after.RouteObstructions != 0 || after.NodeOverlaps != 0 || after.TextOcclusions != 0) {
			return incumbent, nil
		}
		if after.NodeOverlaps > before.NodeOverlaps || after.TextOcclusions > before.TextOcclusions ||
			after.RouteObstructions > before.RouteObstructions || after.RouteLength >= before.RouteLength {
			return incumbent, nil
		}
		result, err := evaluateSeedResult(ctx, input, g)
		if err != nil {
			return incumbent, err
		}
		extra := max(after.InteriorCrossings-before.InteriorCrossings, int64(after.Crossings-before.Crossings))
		if extra > 0 {
			// Allow a direct two-column interface to replace a perimeter detour
			// when both wires and occupied area shrink. A crossing interrupts two
			// paths. Require more eliminated bends and at least one node length
			// of saved wire for each interruption.
			bends := 0
			for _, edge := range incumbent.graph.Edges {
				bends += max(0, len(edge.Points)-2)
			}
			if !grouped || int64(bends) <= 2*extra || result.score.area >= incumbent.score.area || before.RouteLength-after.RouteLength <= 2*float64(extra) {
				return incumbent, nil
			}
		}
		result.seed = incumbent.seed
		return result, nil
	})
}

// The two facing panels have automatic dimensions and horizontal flow. Keep
// explicitly constrained frames, captions and detailed endpoint shapes in the
// ordinary pipeline; leaf dimensions and ordinary paint styles can be retained.
func supportsHandoffs(source *d2graph.Graph) bool {
	root := source.Root
	if root.IsOrthogonal() || len(root.ChildrenArray) != 2 ||
		(root.Direction.Value != "right" && root.Direction.Value != "left") ||
		root.IsHierarchical() || root.Shape.Value != "" && root.Shape.Value != d2target.ShapeRectangle ||
		root.WidthAttr != nil || root.HeightAttr != nil || root.IsGridDiagram() {
		return false
	}
	rows := len(root.ChildrenArray[0].ChildrenArray)
	// A unique perfect matching has at most the entries of a triangular
	// matrix: all additional edges point forward in a topological row order.
	if rows < 2 || rows > hierarchy.MaxHandoffRows || len(root.ChildrenArray[1].ChildrenArray) != rows ||
		len(source.Objects) != 2+2*rows || len(source.Edges) < rows || len(source.Edges) > rows*(rows+1)/2 ||
		!supportsHandoffShapes(source, false) {
		return false
	}
	return true
}

// Between compound panels the two sides may have different leaf counts and
// several leaves may represent one group. The root hierarchy directive is
// compatible with the two forward ranks. Child scopes retain their constraints.
func supportsGroupedHandoffs(source *d2graph.Graph) bool {
	r := source.Root
	if r.IsOrthogonal() || len(r.ChildrenArray) != 2 || r.Direction.Value != "" && r.Direction.Value != "right" && r.Direction.Value != "left" ||
		r.IsHierarchical() && r.Direction.Value == "" ||
		r.Shape.Value != "" && r.Shape.Value != d2target.ShapeRectangle && r.Shape.Value != d2target.ShapeHierarchy ||
		r.WidthAttr != nil || r.HeightAttr != nil || r.IsGridDiagram() || len(source.Objects) > hierarchy.MaxGroupedHandoffItems || len(source.Edges) > hierarchy.MaxGroupedHandoffItems {
		return false
	}
	grouped := false
	for _, panel := range r.ChildrenArray {
		if len(panel.ChildrenArray) == 0 {
			return false
		}
		for _, child := range panel.ChildrenArray {
			grouped = grouped || len(child.ChildrenArray) > 0
		}
	}
	return grouped && supportsHandoffShapes(source, true)
}

func supportsHandoffShapes(source *d2graph.Graph, captions bool) bool {
	if !supportsRouteRefinements(source) {
		return false
	}
	for _, n := range source.Objects {
		if n.IsOrthogonal() || n.IsHierarchical() || n.Shape.Value != "" && n.Shape.Value != d2target.ShapeRectangle ||
			n.Left != nil || n.Top != nil || n.NearKey != nil || n.Attributes.LabelPosition != nil ||
			n.Direction.Value != "" || n.IsGridDiagram() ||
			n.Language != "" || defaultNumber(n.Style.Opacity, 1) != nil || n.ZIndex != 0 {
			return false
		}
		if len(n.ChildrenArray) > 0 {
			if n.WidthAttr != nil || n.HeightAttr != nil {
				return false
			}
			// A previous layout or API caller may have placed the title on
			// either face. Reserve its existing band in the joint drawing.
			if n.LabelPosition != nil {
				switch label.FromString(*n.LabelPosition) {
				case label.InsideTopCenter, label.InsideBottomCenter:
				default:
					return false
				}
			}
		}
	}
	for _, e := range source.Edges {
		if e.SrcArrow == e.DstArrow || e.SrcArrowhead != nil || e.DstArrowhead != nil ||
			!captions && e.Label.Value != "" || defaultNumber(e.Style.Opacity, 1) != nil {
			return false
		}
	}
	return true
}
