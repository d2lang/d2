package d2scenebuild

import (
	"fmt"

	"github.com/d2lang/d2/internal/d2renderers/borderplan"
	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

func (b *builder) sharedStrokes(crossings [][]d2target.ConnectionGap, lifelineGaps map[int][]d2target.SequenceLabelGap) (map[int][]d2scene.PathCommand, map[string]borderplan.ShapeBorderPlan) {
	if b.options.Sketch {
		return nil, nil
	}
	edges, shapes := b.diagram.Connections, b.diagram.Shapes
	eligibleEdge := func(i int) bool {
		// A hollow arrowhead masks its own connection's shaft.
		return len(crossings[i]) == 0 && len(lifelineGaps[i]) == 0 && !hollowArrowhead(edges[i].SrcArrow) && !hollowArrowhead(edges[i].DstArrow) &&
			svgtheme.OpaqueStrokeIn(edges[i].Stroke, b.theme)
	}
	eligibleShape := func(i int) bool { return b.opaqueShapeBorder(shapes[i]) }
	var covering []*d2target.Connection
	var borderOwned map[int]bool
	if b.connectionMask == nil {
		covering, borderOwned = borderplan.SharedBorderConnections(edges, shapes, eligibleEdge, eligibleShape)
	}
	return b.sharedShaftCommands(eligibleEdge, borderOwned), borderplan.SharedShapeBorders(shapes, eligibleShape, covering)
}

func (b *builder) opaqueShapeBorder(s d2target.Shape) bool {
	if s.StrokeOpacity > 0 && s.StrokeOpacity < 1 {
		return false
	}
	_, stroke := svgtheme.ShapeTheme(s)
	return svgtheme.OpaqueStrokeIn(stroke, b.theme)
}

// Preserve the original body primitive for its fill; return just the part
// of its stroke which this primitive still owns.
func splitShapeBorder(body *d2scene.Node, outline borderplan.ShapeBorder) ([]*d2scene.Node, error) {
	var stroke *d2scene.Stroke
	switch shape := body.Primitive.(type) {
	case d2scene.Rect:
		stroke, shape.Stroke = shape.Stroke, nil
		body.Primitive = shape
	case d2scene.Ellipse:
		stroke, shape.Stroke = shape.Stroke, nil
		body.Primitive = shape
	case d2scene.Path:
		stroke, shape.Stroke = shape.Stroke, nil
		body.Primitive = shape
	default:
		return nil, fmt.Errorf("scene: unexpected shared outline primitive %T for %q", body.Primitive, body.ID)
	}
	if region := outline.Region; region != nil {
		x, y := float64(region.X), float64(region.Y)
		box := d2scene.Box{X: x, Y: y, Width: float64(region.Width), Height: float64(region.Height)}
		perimeter := d2scene.NewNode(d2scene.Rect{Box: box, Stroke: stroke})
		if region.Outline != nil {
			path, err := scenePath(region.Outline, nil, stroke)
			if err != nil {
				return nil, err
			}
			perimeter = d2scene.NewNode(path)
		}
		nodes := []*d2scene.Node{perimeter}
		// Composite each divider once, including where rows cross columns.
		for _, d := range region.Dividers {
			nodes = append(nodes, d2scene.NewNode(d2scene.Path{
				Commands: []d2scene.PathCommand{d2scene.MoveTo(d.From.X, d.From.Y), d2scene.LineTo(d.To.X, d.To.Y)},
				Stroke:   stroke,
			}))
		}
		return nodes, nil
	}
	if len(outline.Path) == 0 {
		return nil, nil
	}
	path, err := scenePath(outline.Path, nil, stroke)
	if err != nil {
		return nil, err
	}
	return []*d2scene.Node{d2scene.NewNode(path)}, nil
}
