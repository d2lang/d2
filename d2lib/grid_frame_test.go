package d2lib

import (
	"fmt"
	"strings"
	"testing"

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
