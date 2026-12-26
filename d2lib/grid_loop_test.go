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

// A turn can leave the loop at their old junction, or move a second
// arrival instead. The caption should stay on the same segment.
func TestGridSharedTurns(t *testing.T) {
	for _, tc := range []struct {
		name, cell string
		arrows     int
		src        string
	}{
		{"move loop", "DB", 3, `layout: grid {columns: 2; gap: 16}
Payouts; API
Client; DB
Client -> DB
DB -> API
Payouts -> DB
DB -> DB: exponential backoff`},
		{"move incoming call", "DB", 4, `layout: grid {columns: 2; gap: 0}
Client; Users
Pricing; DB
Client -> DB
Pricing -> DB
Users -> DB
DB -> DB: retry`},
		{"keep caption", "services.API", 4, `services: {
  layout: grid {columns: 2; gap: 40}
  Catalog; Store
  Tax; API
  Store <-> API
  Tax -> API
  Catalog -> API: call
  API -> API: retry
}`},
		{"without loop", "Cache", 3, `layout: grid {columns: 2; gap: 0}
Payments; Cache
Cart; Pricing
Catalog; Billing
Billing -> Cache: cache
Pricing -> Cache
Billing -> Catalog
Cache <-> Billing: ack`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			checkGridArrowSpacing(t, d, tc.cell, tc.arrows)
		})
	}
}

// The loop's ports can be close on perpendicular faces. Both should
// remain clear of the other calls that arrive on those faces.
func TestGridLoopAtCorner(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 3; gap: 0}
Cache; Auth; Catalog
API; DB; Payouts
Auth -> Cache
Cache <-> Cache: retry
DB <-> Cache
Payouts -> Cache
Catalog -> Cache
API -> Cache`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	loop := d.Connections[1].Route
	for j, c := range d.Connections {
		if j == 1 {
			continue
		}
		at := c.Route[len(c.Route)-1]
		for _, i := range [...]int{0, len(loop) - 1} {
			p := loop[i]
			if math.Hypot(at.X-p.X, at.Y-p.Y) < 13 {
				t.Errorf("call from %s at %v crowds loop port %v", c.Src, at, p)
			}
		}
	}
}

// The labels at the ends of a loop go outside it, away from its own line,
// its caption and the other arrows at the same shape.
func TestLoopEndLabels(t *testing.T) {
	const loop = "B -> B: retry {source-arrowhead: one; target-arrowhead: many}\n"
	for _, src := range []string{
		loop,
		"B.shape: circle\n" + loop,
		"A -> B\n" + loop + "B -> C\nB -> D",
		"layout: hierarchical\nA -> B\n" + loop + "B -> C",
		"layout: grid {columns: 2}\nA; B\n" + loop + "A -> B",
	} {
		t.Run(src, func(t *testing.T) {
			d, _ := compileSizedGrid(t, src)
			for _, c := range d.Connections {
				if c.Src != c.Dst {
					continue
				}
				box := func(p *geo.Point, w, h int) *geo.Box {
					return geo.NewBox(p, float64(w), float64(h))
				}
				one := box(c.GetArrowheadLabelPosition(false), c.SrcLabel.LabelWidth, c.SrcLabel.LabelHeight)
				many := box(c.GetArrowheadLabelPosition(true), c.DstLabel.LabelWidth, c.DstLabel.LabelHeight)
				caption := box(c.GetLabelTopLeft(), c.LabelWidth, c.LabelHeight)
				if one.Overlaps(*many) || one.Overlaps(*caption) || many.Overlaps(*caption) {
					t.Errorf("labels at %v, %v and %v overlap", one.TopLeft, many.TopLeft, caption.TopLeft)
				}
				for _, o := range d.Connections {
					for i, q := range o.Route[1:] {
						s := geo.Segment{Start: o.Route[i], End: q}
						if one.Intersects(s, 0) || many.Intersects(s, 0) {
							t.Errorf("a label covers %s between %v and %v", o.ID, *s.Start, *s.End)
						}
					}
				}
			}
		})
	}
}
