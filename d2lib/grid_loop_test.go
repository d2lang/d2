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

// Each loop owns two ports, even when its arrow points back at
// the source. Keep the caption anchored to its original segment.
func TestGridLoopArrivals(t *testing.T) {
	for _, tc := range []struct {
		cell   string
		arrows int
		src    string
	}{
		{"Search", 3, `layout: grid {columns: 3; gap: 16}
DB; Orders; Cart
Client; Invoices; Search
Search -> Search: retry
Orders -> Search
Cart <-> Search`},
		{"Bus", 4, `layout: grid {columns: 2; gap: 12}
Tax; Shipping
Cache; Bus
Tax -> Bus
Cache <-> Bus
Shipping -> Bus
Bus <- Bus: retry`},
		{"API", 5, `layout: grid {columns: 2; gap: 40}
API; Orders
Payouts; Invoices
Payouts -> API
API -> API
API -> API
Orders <-> API
Invoices -> API`},
	} {
		t.Run(tc.cell, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			checkGridArrowSpacing(t, d, tc.cell, tc.arrows)
			for _, c := range d.Connections {
				if c.Src != c.Dst {
					continue
				}
				if len(c.Route) != 5 {
					t.Fatalf("expected a rectangular loop, got %d points", len(c.Route))
				}
				if c.Label == "retry" {
					p := c.GetLabelTopLeft()
					// Compare with the top of the loop, independent of the
					// row's origin and the label's font metrics.
					a := c.Route[2]
					if p == nil || p.Y+float64(c.LabelHeight) >= a.Y || math.Abs(p.X+float64(c.LabelWidth)/2-a.X) > 8 {
						t.Errorf("retry moved away from the outside corner %v to %v", a, p)
					}
				}
			}
		})
	}
}

func TestGridLoopFacingCaption(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"cycle", `layout: grid {columns: 2; gap: 0}
Catalog; Payouts
Store; Billing
Store <-> Store
Payouts -> Store: save
Catalog -> Store: save
Store -> Payouts: ack
Store -> Catalog: ack`},
		{"pair", `layout: grid {columns: 4; gap: 0}
Logs; Search; Payouts; Invoices
Tax; Shipping; Store; Catalog
Client; Billing; Pricing; Payments
Payouts -> Store: save
Store -> Payouts: ack
Invoices -> Store: save
Store -> Store: retry
Store -> Invoices: ack`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
		})
	}
}

func TestGridLoopTrackClearance(t *testing.T) {
	const calls = `
DB; Store; API
Shipping; Billing; Users
Store <-> Store: retry
Shipping -> Store
Billing -> Store
API -> Store
Users -> Store`
	t.Run("row", func(t *testing.T) {
		d, g := compileSizedGrid(t, "layout: grid {columns: 3; gap: 0}"+calls)
		checkGridRoutes(t, g)
		checkTurnClearance(t, d, g)
		checkGridArrowSpacing(t, d, "Store", 6)
		for id, want := range map[string]int{"DB": 52, "Store": 52, "API": 52, "Billing": 44} {
			if got := shapeByID(t, d, id).Height; got != want {
				t.Errorf("%s height %d, want %d", id, got, want)
			}
		}
	})
	t.Run("span", func(t *testing.T) {
		d, g := compileSizedGrid(t, `layout: grid {gap: 0; map: |
i g e c
h f e b
h d d a
|}
i -> h: check order
h -> i
h -> h: retry`)
		checkGridRoutes(t, g)
		checkTurnClearance(t, d, g)
		checkGridArrowSpacing(t, d, "h", 2)
		h, i := shapeByID(t, d, "h"), shapeByID(t, d, "i")
		if h.Width != 52 || h.Width != i.Width || h.Pos.X != i.Pos.X {
			t.Fatalf("span width %d below %d", h.Width, i.Width)
		}
	})
	t.Run("explicit", func(t *testing.T) {
		d, _ := compileSizedGrid(t, "layout: grid {columns: 3; gap: 0; heights: equal}"+calls)
		if got := shapeByID(t, d, "Store").Height; got != 44 {
			t.Fatalf("loop changed an explicitly sized row to %d", got)
		}
	})
}
