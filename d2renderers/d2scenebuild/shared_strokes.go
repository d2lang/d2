package d2scenebuild

import (
	"fmt"

	"github.com/d2lang/d2/d2renderers/d2scene"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
)

func (b *builder) sharedStrokes(crossings [][]d2target.ConnectionGap) (map[int][]d2scene.PathCommand, map[string]d2target.ShapeBorderPlan) {
	if b.options.Sketch {
		return nil, nil
	}
	edges, shapes := b.diagram.Connections, b.diagram.Shapes
	eligibleEdge := func(i int) bool {
		return len(crossings[i]) == 0 && d2themes.OpaqueStrokeIn(edges[i].Stroke, b.theme)
	}
	var covering []d2target.Connection
	if b.connectionMask == nil {
		covering = d2target.SharedBorderConnections(edges, shapes, eligibleEdge)
	}
	return b.sharedShaftCommands(eligibleEdge), b.sharedShapeBorders(shapes, covering)
}

func (b *builder) sharedShapeBorders(shapes []d2target.Shape, covering []d2target.Connection) map[string]d2target.ShapeBorderPlan {
	if b.options.Sketch {
		return nil
	}
	return d2target.SharedShapeBorders(shapes, func(i int) bool {
		_, stroke := d2themes.ShapeTheme(shapes[i])
		return d2themes.OpaqueStrokeIn(stroke, b.theme)
	}, covering)
}

// Preserve the original body primitive for its fill; return just the part
// of its stroke which this primitive still owns.
func splitShapeBorder(body *d2scene.Node, outline d2target.ShapeBorder) ([]*d2scene.Node, error) {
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
	if strip := outline.Strip; strip != nil {
		x, y := float64(strip.X), float64(strip.Y)
		box := d2scene.Box{X: x, Y: y, Width: float64(strip.Width), Height: float64(strip.Height)}
		perimeter := d2scene.NewNode(d2scene.Rect{Box: box, Stroke: stroke})
		var dividers []d2scene.PathCommand
		for _, pos := range strip.Horizontal {
			dy := float64(pos)
			dividers = append(dividers, d2scene.MoveTo(x, dy), d2scene.LineTo(x+box.Width, dy))
		}
		for _, pos := range strip.Vertical {
			dx := float64(pos)
			dividers = append(dividers, d2scene.MoveTo(dx, y), d2scene.LineTo(dx, y+box.Height))
		}
		return []*d2scene.Node{perimeter, d2scene.NewNode(d2scene.Path{Commands: dividers, Stroke: stroke})}, nil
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
