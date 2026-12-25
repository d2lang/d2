package d2scenebuild

import (
	"context"
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

func TestSketchRectangleFollowsBorderRadius(t *testing.T) {
	t.Parallel()

	build := func(t *testing.T, double bool, radius int) *d2scene.Node {
		t.Helper()
		target := sketchTestShape("shape", d2target.ShapeRectangle, 10, 20, 140, 90)
		target.BorderRadius = radius
		target.DoubleBorder = double
		b := newSketchShapeTestBuilder(context.Background(), d2target.NewDiagram(), largeSketchTestBudget())
		node, err := b.buildShape(target, nil)
		if err != nil {
			t.Fatalf("buildShape() error = %v", err)
		}
		return node
	}
	// overlayRadii collects the corner radii of the texture overlays.
	overlayRadii := func(root *d2scene.Node) []float64 {
		var radii []float64
		walkSketchTestNodes(root, func(node *d2scene.Node) {
			if !hasSketchTestClass(node, "sketch-streak-overlay") {
				return
			}
			if rect, ok := node.Primitive.(d2scene.Rect); ok {
				radii = append(radii, rect.RadiusX)
				if rect.RadiusX != rect.RadiusY {
					t.Errorf("overlay radii differ: %v vs %v", rect.RadiusX, rect.RadiusY)
				}
			}
		})
		return radii
	}

	for _, double := range []bool{false, true} {
		name := "single border"
		if double {
			name = "double border"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			square := build(t, double, 0)
			rounded := build(t, double, 12)
			if reflect.DeepEqual(square, rounded) {
				t.Fatal("border radius was ignored in sketch mode")
			}
			if radii := overlayRadii(square); len(radii) == 0 || radii[0] != 0 {
				t.Fatalf("square overlay radii = %v, want zero", radii)
			}
			if radii := overlayRadii(rounded); len(radii) == 0 || radii[0] != 12 {
				t.Fatalf("rounded overlay radii = %v, want 12", radii)
			}
			// Half of the shorter side is the largest radius that can be drawn.
			if radii := overlayRadii(build(t, double, 1000)); len(radii) == 0 || radii[0] != 45 {
				t.Fatalf("oversized overlay radii = %v, want 45", radii)
			}
		})
	}
}

// The default border of a container is a faint line in the SVG and in the
// ordinary native exports.
func TestSketchStrokeOpacity(t *testing.T) {
	t.Parallel()
	for _, shapeType := range []string{d2target.ShapeRectangle, d2target.ShapeOval, d2target.ShapeCloud} {
		target := sketchTestShape("container", shapeType, 10, 20, 140, 90)
		target.Stroke, target.StrokeOpacity = "#ff0000", .3
		b := newSketchShapeTestBuilder(context.Background(), d2target.NewDiagram(), largeSketchTestBudget())
		node, err := b.buildShape(target, nil)
		if err != nil {
			t.Fatal(err)
		}
		borders := 0
		walkSketchTestNodes(node, func(node *d2scene.Node) {
			path, ok := node.Primitive.(d2scene.Path)
			if !ok || path.Stroke == nil {
				return
			}
			if paint, ok := path.Stroke.Paint.(d2scene.SolidPaint); ok && paint.Color.R == 0xff && paint.Color.G == 0 {
				borders++
				if paint.Color.A != 77 {
					t.Errorf("%s border alpha = %d, want 77", shapeType, paint.Color.A)
				}
			}
		})
		if borders == 0 {
			t.Errorf("%s has no border", shapeType)
		}
	}
}
