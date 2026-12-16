package d2lib

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridLoopPaint(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"outer edge", "layout: grid {columns: 2; gap: 0}\na: API; b: Worker; a -> a: retry"},
		{"touching", "layout: grid {columns: 3; gap: 0}\na;b;c;d;e;f;g;h;i\ne -> e: retry"},
		{"column flow", "layout: grid {rows: 3; gap: 4; flow: column}\na;b;c;d;e;f;g;h;i\ne <- e: retry"},
		{"same arrowheads", "layout: grid {columns: 3; gap: 12}\na;b;c;d;e;f;g;h;i\ne -> e: retry\ne -> e: refresh"},
		{"queue", `layout: grid {gap: 40; map: |
a a b c
d e e f
g h i i
|}
a;b;c;d;e;f;g;h;i
i: Order fulfillment {shape: queue}
i <- i: record payment for acquirer {style.font-size: 19}
i <-> i: store summaries
i <-> i: test long caption for payment acknowledgements {style.font-size: 19}`},
		{"four corners", `layout: grid {columns: 3; rows: 3; gap: 0}
a;b;c;d;e;f;g;h;i
e -> e: commit orders
e -> e: deliver reports
e -> e: check for failed payments
e -> e: poll external gateway`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			tl, br := d.BoundingBox()
			var labels []*geo.Box
			seen := make(map[geo.Point]bool)
			for _, c := range d.Connections {
				if len(c.Route) < 2 {
					t.Fatalf("missing loop %s", c.ID)
				}
				for _, port := range []*geo.Point{c.Route[0], c.Route[len(c.Route)-1]} {
					if seen[*port] {
						t.Errorf("loops share attachment %v", port)
					}
					seen[*port] = true
				}
				p := c.GetLabelTopLeft()
				x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
				if x < float64(tl.X) || y < float64(tl.Y) || x+w > float64(br.X) || y+h > float64(br.Y) {
					t.Errorf("%q paint extends beyond canvas %v to %v", c.Label, tl, br)
				}
				paint := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, o := range g.Objects {
					if paint.Overlaps(*o.Box) {
						t.Errorf("%q covers %s", c.Label, o.ID)
					}
				}
				for _, prior := range labels {
					if paint.Overlaps(*prior) {
						t.Errorf("%q collides with another label", c.Label)
					}
				}
				labels = append(labels, paint)
			}
			if tc.name == "touching" {
				e, f, h := g.Root.Children["e"], g.Root.Children["f"], g.Root.Children["h"]
				if e.TopLeft.X+e.Width != f.TopLeft.X || e.TopLeft.Y+e.Height != h.TopLeft.Y {
					t.Error("loop opened a gap on an unused side")
				}
			}
		})
	}
}
