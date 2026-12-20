package d2lib

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestGridHoleUnderSpan(t *testing.T) {
	for _, tc := range []struct {
		policy, rows string
		x, y         int
	}{
		{"widths: auto", "API API\n_ Worker", 40, 0},
		{"widths: fit", "API API\nWorker _", 0, 0},
		{"widths: fit 1", "API API\n_ Worker", 40, 0},
		{"heights: auto", "API _\nAPI Worker", 0, 40},
		{"heights: fit 1", "API _\nAPI Worker", 0, 40},
	} {
		t.Run(tc.policy+tc.rows, func(t *testing.T) {
			d, _ := compileSizedGrid(t, fmt.Sprintf("layout: grid {gap: 0; %s; map: |\n%s\n|}", tc.policy, tc.rows))
			a, w := shapeByID(t, d, "API"), shapeByID(t, d, "Worker")
			if strings.HasPrefix(tc.policy, "widths") {
				if w.Pos.X-a.Pos.X != tc.x || a.Width-w.Width != 40 {
					t.Fatalf("x offset %d, hole width %d", w.Pos.X-a.Pos.X, a.Width-w.Width)
				}
			} else if w.Pos.Y-a.Pos.Y != tc.y || a.Height-w.Height != 40 {
				t.Fatalf("y offset %d, hole height %d", w.Pos.Y-a.Pos.Y, a.Height-w.Height)
			}
		})
	}
}

func TestGridDefaultInsets(t *testing.T) {
	for _, tc := range []struct {
		options string
		x, y    int
	}{
		{"", 40, 40},
		{"gap: 40", 40, 40},
		{"gap: 0", 0, 0},
		{"vertical-gap: 12", 40, 12},
		{"gap: 24; horizontal-gap: 8", 8, 24},
		{"gap: 24; horizontal-gap: 8; padding: 5", 5, 5},
	} {
		d, _ := compileSizedGrid(t, fmt.Sprintf(`p: "" {layout: grid {columns: 2; %s}; API; DB}`, tc.options))
		p, a, b := shapeByID(t, d, "p"), shapeByID(t, d, "p.API"), shapeByID(t, d, "p.DB")
		if a.Pos.X-p.Pos.X != tc.x || a.Pos.Y-p.Pos.Y != tc.y || p.Pos.X+p.Width-b.Pos.X-b.Width != tc.x || p.Height-a.Height != 2*tc.y {
			t.Errorf("insets for %q: frame %v %dx%d, cells %v %v", tc.options, p.Pos, p.Width, p.Height, a.Pos, b.Pos)
		}
	}
}

func TestGridExtentLimit(t *testing.T) {
	for _, src := range []string{
		"layout: grid {gap: 1000000000}\na;b",
		"layout: grid {gap: 1000000000; widths: fit}\na;b",
		"layout: grid {gap: 1000000000; map: | a b |}",
		"p: {layout: grid {padding: 500000000}; a}",
	} {
		if _, _, err := Compile(log.WithDefault(t.Context()), src, gridCompileOptions()); err == nil || !strings.Contains(err.Error(), "grid exceeds") {
			t.Errorf("%s: got %v", src, err)
		}
	}
}

func TestGridCycleFrame(t *testing.T) {
	for _, title := range []string{`""`, "Services"} {
		d, _ := compileSizedGrid(t, fmt.Sprintf(`layout: cycle
Q: %s {layout: grid {widths: 2 1; padding: 10; gap: 10}; width: 480; height: 200; API; DB}
Z; T`, title))
		q, api, db := shapeByID(t, d, "Q"), shapeByID(t, d, "Q.API"), shapeByID(t, d, "Q.DB")
		if q.Width != 480 || q.Height != 200 || api.Width != 300 || db.Width != 150 ||
			api.Pos.X-q.Pos.X != 10 || db.Pos.X-api.Pos.X != 310 || db.Pos.Y+db.Height != q.Pos.Y+190 {
			t.Errorf("%s: frame %dx%d at %v, API %dx%d at %v, DB %dx%d at %v", title, q.Width, q.Height, q.Pos, api.Width, api.Height, api.Pos, db.Width, db.Height, db.Pos)
		}
		if title == "Services" && (q.LabelPosition != label.InsideTopCenter.String() || api.Pos.Y-q.Pos.Y < q.LabelHeight) {
			t.Errorf("title at %s overlaps cells", q.LabelPosition)
		}
	}
}

func TestGridNestedTitleClearance(t *testing.T) {
	for _, pos := range []string{"", "label.near: top-center", "label.near: top-left"} {
		for _, link := range []string{"Gateway -> Storage.DB", "Storage.DB -> Gateway"} {
			for _, tc := range []struct{ gateway, title string }{
				{"Gateway", "Storage"},
				{"Gateway: {width: fit}", "Storage"},
				{"Gateway: {width: fit}", "Persistent storage"},
			} {
				src := fmt.Sprintf(`layout: grid {columns: 1}
%s
Storage: %s {layout: grid {rows: 1}; Redis; DB; Kafka; %s}
%s`, tc.gateway, tc.title, pos, link)
				_, g := compileSizedGrid(t, src)
				storage := g.Root.Children["storage"]
				title := geo.NewBox(storage.GetLabelTopLeft(), float64(storage.LabelDimensions.Width), float64(storage.LabelDimensions.Height))
				if pos == "label.near: top-center" && *storage.LabelPosition != label.InsideTopCenter.String() {
					t.Fatal("moved explicit heading")
				}
				checkGridRoutes(t, g)
				route := g.Edges[0].Route
				if tc.gateway == "Gateway" && pos == "" && len(route) > 3 {
					t.Errorf("%s: a wide gateway can reach the side of DB in one bend, got %v", src, route)
				}
				for i := 1; i < len(route); i++ {
					if title.Intersects(geo.Segment{Start: route[i-1], End: route[i]}, 3) {
						t.Errorf("%s: route crosses title %v", src, title)
					}
				}
			}
		}
	}
}

// The parent temporarily treats a nested panel as a single cell with
// a centered caption. The panel itself puts its title at the top.
func TestGridCaptionsClearPanelTitle(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"pair", `Active: {
  layout: grid {columns: 2; gap: 0}
  API; Queue; Search; DB
  Queue -> API: "place order\nwith retries"
  Queue -> API: status
}
Standby: {height: 120}`},
		{"mapped", `Active: {
  layout: grid {gap: 0; map: |
    Service Books
    Outbox Catalog
  |}
  Books -> Service: |md **notify** |
  Books -> Service: |md **return order status** |
}
Standby: {height: 120}`},
		{"offset", `Standby: {height: 120}
Active: {
  layout: grid {columns: 2; gap: 0}
  Console; Outbox; Jobs; Stock; Cache; Web; Auth; Shipping
  Jobs <-> Auth: "lookup\nrecord event"
  Outbox -> Console: "schedule delivery\nschedule delivery"
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, "layout: grid {columns: 2; gap: 12}\n"+tc.body)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			panel := g.Root.Children["active"]
			title := geo.NewBox(panel.GetLabelTopLeft(), float64(panel.LabelDimensions.Width), float64(panel.LabelDimensions.Height))
			if len(d.Connections) != 2 {
				t.Fatalf("got %d connections", len(d.Connections))
			}
			for _, c := range d.Connections {
				pt := c.GetLabelTopLeft()
				if pt == nil {
					t.Fatalf("missing caption on %s", c.ID)
				}
				x, y, w, h := c.LabelFillBounds(pt.X, pt.Y)
				b := geo.NewBox(geo.NewPoint(x, y), w, h)
				if b.Overlaps(*title) {
					t.Errorf("%q covers the panel title at %v", c.Label, title)
				}
				if !panel.Box.Contains(b.TopLeft) || !panel.Box.Contains(geo.NewPoint(x+w, y+h)) {
					t.Errorf("%q is outside its panel", c.Label)
				}
			}
		})
	}
}

// When the hexagon gets wider, its loop needs a new path. The old
// path left the sync label clear, but the new one runs under Store.
func TestGridCaptionAfterReroutingLoop(t *testing.T) {
	const src = `Production: {
  width: 923
  layout: grid {
    gap: 0
    heights: equal
    map: |
      Store    Reader
      DB       DB
      DB       DB
      Standby  Writer
    |
  }
  Store.shape: cylinder
  DB.shape: hexagon
  Standby.width: fit
  DB <-> DB: sync
  Reader <-> Store: cache miss
}`
	for _, s := range []string{src, "layout: grid {columns: 1}\n" + src} {
		d, g := compileSizedGrid(t, s)
		if len(d.Connections) != 2 {
			t.Fatalf("got %d connections, want 2", len(d.Connections))
		}
		if c := d.Connections[0]; c.Src != c.Dst || c.Label != "sync" || len(c.Route) < 2 {
			t.Fatal("missing the labeled loop")
		}
		checkTurnClearance(t, d, g)
		checkGridCaptionWires(t, d)
	}
}

func TestGridFilledPanelCaptionClearsLoop(t *testing.T) {
	d, g := compileSizedGrid(t, `Region: {
  width: 1021
  height: 520
  layout: grid {columns: 3; gap: 0}
  Cart; Invoices; Bus
  Client; Billing; Tax
  Billing -> Bus
  Invoices -> Bus: publish
  Tax -> Bus
  Bus -> Bus
}`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
}

// A label can cover its own wire, but another wire should not disappear
// into its background.
func checkGridCaptionWires(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	for i, c := range d.Connections {
		if c.Label == "" {
			continue
		}
		p := c.GetLabelTopLeft()
		if p == nil {
			t.Fatalf("missing position for caption %q", c.Label)
		}
		x, y, w, h := c.LabelFillBounds(p.X, p.Y)
		b := geo.NewBox(geo.NewPoint(x, y), w, h)
		for j, other := range d.Connections {
			if j == i {
				continue
			}
			for k, v := range other.Route[1:] {
				u := other.Route[k]
				if b.Contains(u) || b.Contains(v) || b.Intersects(geo.Segment{Start: u, End: v}, 0) {
					t.Errorf("%q covers the wire from %s to %s", c.Label, other.Src, other.Dst)
					break
				}
			}
		}
	}
}
func TestGridPanelCaptionPair(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 2; gap: 12}
Active: {
  layout: grid {columns: 2; gap: 0}
  Books; Gateway; Jobs; Payments; Billing; Index; Orders; Store
  Index -> Index: poll
  Jobs -> Index: |md **pack and dispatch** |
  Payments <-> Index: |md **ship item** |
  Jobs <- Index
}
Standby: {height: 804}`)
	if len(d.Connections) != 4 {
		t.Fatalf("expected four calls, got %d", len(d.Connections))
	}
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
}

func TestGridMarkdownArrowClearance(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"turn in a panel", `layout: grid {columns: 2; gap: 12}
Active: {
  layout: grid {gap: 0; map: |
    Console Books Replica
    Console Region Cache
  |}
  Console -> Cache: |md **record event** |
  Books -> Region: |md **sync** |
}
Standby: {height: 120}`},
		{"crossing between arrows", `Active: {
  layout: grid {columns: 4; gap: 10}
  Store; Queue; Index; Outbox; Catalog; API; Auth; Users
  Queue <-> API: |md **notify** |
  Store -> Auth
}`},
		{"turn with an outside caption", `Primary: {height: 480
  layout: grid {columns: 4; gap: 10}
  Store; Payments; Index; Client; Admin; Search; Region; Cart
  Client <- Payments
  Payments <-> Client: |md **schedule delivery** |
  Store -> Client
}`},
		{"neighboring arrow", `layout: grid {columns: 3; gap: 0}
Service; Admin; Region; Logs; Web; Replica; Books; Catalog; Metrics
Service -> Region
Admin <-> Logs
Service <-> Catalog
Admin -> Logs: |md **verify address** |
Admin -> Catalog: |md **verify address** |`},
		{"between two columns", `West: {width: 1180; height: 531
  layout: grid {columns: 2; gap: 0}
  Shipping; Region; Books; Store; Edge; Console
  Store -> Shipping: status
  Console -> Shipping: |md **apply credit** |
  Edge <-> Shipping: |md **schedule delivery** |
}`},
		{"beside a diagonal", `layout: grid {columns: 4; gap: 0}
Stock; Auth; Search; Catalog; Shipping; Books; Queue; Web; Service; Console; Logs; Cache
Search -> Search: retry now
Cache -> Search
Web <- Console: archive
Console -> Search
Queue <- Search: |md **record event** |
Console <- Logs
Console -> Search`},
		{"arrow by a hole", `layout: grid {gap: 0; map: |
  Gateway _
  _ Cart
  Admin Replica
|}
Gateway <- Replica
Gateway -> Admin
Gateway -> Admin: |md **pack and dispatch** |
Gateway <-> Cart`},
		{"below a span", `Primary: {height: 840
  layout: grid {gap: 0; map: |
    Index Index Index Index Index
    Stock Store Edge API Console
    Stock Orders Cart Books Console
    Stock Logs Web Outbox Console
    Region Region Region Region Region
  |}
  Cart -> Books: |md **record event** |
  Stock <-> Outbox: |md **return order status** |
  Index <-> Edge: |md **ship item** |
  Index -> Orders
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			seen := 0
			for _, c := range d.Connections {
				if c.Language == "" {
					continue
				}
				seen++
				p := c.GetLabelTopLeft()
				// SVG rounds the viewport, then masks two extra pixels on either side.
				mask := geo.NewBox(geo.NewPoint(math.Round(p.X)-2, math.Round(p.Y)), float64(c.LabelWidth+4), float64(c.LabelHeight))
				for _, edge := range d.Connections {
					check := func(id string, head d2target.Arrowhead, a, b *geo.Point) {
						if head == d2target.NoArrowhead {
							return
						}
						lo, hi, ok := head.MarkerBounds(a, b, edge.StrokeWidth, shapeByID(t, d, id).StrokeWidth)
						if !ok {
							t.Fatalf("missing arrow bounds for %s", id)
						}
						if mask.Overlaps(*geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)) {
							t.Errorf("Markdown mask for %q covers the arrow at %s", c.Label, id)
						}
					}
					i := len(edge.Route) - 1
					check(edge.Src, edge.SrcArrow, edge.Route[1], edge.Route[0])
					check(edge.Dst, edge.DstArrow, edge.Route[i-1], edge.Route[i])
				}
			}
			if want := strings.Count(tc.src, "|md"); seen != want {
				t.Fatalf("got %d Markdown captions, want %d", seen, want)
			}
		})
	}
}
