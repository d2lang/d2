package d2sketch_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2sketch"
	"github.com/d2lang/d2/d2target"
)

func TestSketchRectBorderRadius(t *testing.T) {
	draw := func(t *testing.T, double bool, radius, width, height int) string {
		t.Helper()
		s := *d2target.BaseShape()
		s.ID, s.Fill, s.Stroke = "x", "B1", "B2"
		s.Width, s.Height = width, height
		s.BorderRadius = radius
		render := d2sketch.Rect
		if double {
			render = d2sketch.DoubleRect
		}
		out, err := render(s, "test")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	for _, double := range []bool{false, true} {
		name := "rect"
		if double {
			name = "double rect"
		}
		t.Run(name, func(t *testing.T) {
			square := draw(t, double, 0, 100, 60)
			if strings.Contains(square, ` rx="`) {
				t.Fatalf("a shape without a border radius must keep square corners: %s", square)
			}

			rounded := draw(t, double, 12, 100, 60)
			if rounded == square {
				t.Fatal("border radius was ignored in sketch mode")
			}
			if !strings.Contains(rounded, ` rx="12"`) {
				t.Fatalf("the texture overlay must follow the rounded corners: %s", rounded)
			}

			// A radius larger than half of the shorter side is clamped like SVG's rx.
			if clamped, exact := draw(t, double, 1000, 100, 60), draw(t, double, 30, 100, 60); clamped != exact {
				t.Fatalf("an oversized radius must draw like half of the shorter side:\n%s\n%s", clamped, exact)
			}
		})
	}
}
