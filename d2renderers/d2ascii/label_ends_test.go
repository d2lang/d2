package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A label near one end of a connection belongs next to that end. Its place used
// to be read in pixels, which put the label far to the right of the drawing.
func TestLabelNearEnd(t *testing.T) {
	for _, tc := range []struct{ position, want string }{
		{"INSIDE_MIDDLE_LEFT", "│──pay───────────▶│"},
		{"INSIDE_MIDDLE_CENTER", "│───────pay──────▶│"},
		{"INSIDE_MIDDLE_RIGHT", "│────────────pay─▶│"},
	} {
		t.Run(tc.position, func(t *testing.T) {
			d := d2target.NewDiagram()
			for i, id := range []string{"shop", "bank"} {
				s := *d2target.BaseShape()
				s.ID, s.Type, s.Pos.X, s.Width, s.Height = id, d2target.ShapeRectangle, 600+i*260, 70, 60
				s.Label, s.LabelPosition = id, "INSIDE_MIDDLE_CENTER"
				d.Shapes = append(d.Shapes, s)
			}
			c := *d2target.BaseConnection()
			c.ID, c.Src, c.Dst, c.DstArrow = "(shop -> bank)[0]", "shop", "bank", d2target.TriangleArrowhead
			c.Route = []*geo.Point{geo.NewPoint(670, 30), geo.NewPoint(860, 30)}
			c.Label, c.LabelPosition, c.LabelWidth, c.LabelHeight = "pay", tc.position, 25, 21
			d.Connections = append(d.Connections, c)
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("got\n%s\nwant a row %s", out, tc.want)
			}
		})
	}
}
