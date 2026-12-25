package d2ascii_test

import (
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func textBox(id string, x, y, width, height int) d2target.Shape {
	s := *d2target.BaseShape()
	s.ID, s.Type, s.Label = id, d2target.ShapeRectangle, id
	s.LabelPosition = label.InsideMiddleCenter.String()
	s.Pos, s.Width, s.Height = d2target.NewPoint(x, y), width, height
	return s
}

func textWire(src, dst string, route ...*geo.Point) d2target.Connection {
	c := *d2target.BaseConnection()
	c.Src, c.Dst, c.DstArrow, c.Route = src, dst, d2target.TriangleArrowhead, route
	return c
}

func renderText(t *testing.T, d *d2target.Diagram) string {
	t.Helper()
	out, err := d2ascii.Render(t.Context(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// A layout with ports or fixed positions can start away from the origin.
func TestDrawingAwayFromOrigin(t *testing.T) {
	render := func(x, y int) string {
		d := d2target.NewDiagram()
		d.Shapes = []d2target.Shape{textBox("Hub", x, y, 78, 54), textBox("Bill", x+156, y, 78, 54)}
		wireY := float64(y + 27)
		d.Connections = []d2target.Connection{textWire("Hub", "Bill", geo.NewPoint(float64(x+78), wireY), geo.NewPoint(float64(x+156), wireY))}
		return renderText(t, d)
	}
	want := render(0, 0)
	// Whole cells, so that only the position differs.
	for _, at := range [][2]int{{390, 0}, {0, 360}} {
		if got := render(at[0], at[1]); got != want {
			t.Errorf("at %v:\n%s\nwant:\n%s", at, got, want)
		}
	}
}
