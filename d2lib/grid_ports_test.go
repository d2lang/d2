package d2lib

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridFacingPorts(t *testing.T) {
	for _, flow := range []struct {
		count, side, opp, axis string
		vertical               bool
	}{
		{"columns", "right", "left", "horizontal-gap", false},
		{"rows", "bottom", "top", "vertical-gap", true},
	} {
		for _, gap := range []string{"", "gap: 40", "gap: 0", "gap: 3; " + flow.axis + ": 4", "gap: 140"} {
			for _, caption := range []string{"", ": authorize payment"} {
				src := fmt.Sprintf(`layout: grid {%s: 3; %s}
Orders.Pay.shape: port {side: %s; marker: tab}
Billing.Charge.shape: port {side: %s; marker: tab}
Spare
Orders.Pay -> Billing.Charge%s`, flow.count, gap, flow.side, flow.opp, caption)
				d, _ := compileSizedGrid(t, src)
				a, b := shapeByID(t, d, "Orders.Pay"), shapeByID(t, d, "Billing.Charge")
				bill, c := shapeByID(t, d, "Billing"), shapeByID(t, d, "Spare")
				distance := b.Pos.X - a.Pos.X - a.Width
				unused := c.Pos.X - bill.Pos.X - bill.Width
				if flow.vertical {
					distance = b.Pos.Y - a.Pos.Y - a.Height
					unused = c.Pos.Y - bill.Pos.Y - bill.Height
				}
				want := 40
				switch gap {
				case "gap: 0":
					want = 0
				case "gap: 140":
					want = 140
				case "gap: 3; " + flow.axis + ": 4":
					want = 4
				}
				if distance < 47 || unused != want {
					t.Errorf("%s: port clearance %d, unrelated gap %d (want %d)", src, distance, unused, want)
				}
				if caption != "" {
					edge := d.Connections[0]
					pt := edge.GetLabelTopLeft()
					x, y, w, h := edge.LabelFillBounds(pt.X, pt.Y)
					if !flow.vertical && (x < float64(a.Pos.X+a.Width) || x+w > float64(b.Pos.X)) || flow.vertical && (y < float64(a.Pos.Y+a.Height) || y+h > float64(b.Pos.Y)) {
						t.Errorf("%s: caption (%f,%f) %fx%f does not clear the tabs", src, x, y, w, h)
					}
				}
			}
		}
	}
}

func TestGridPortGapUsesEveryWire(t *testing.T) {
	const source = `layout: grid {columns: 2; gap: 0}
a: {
 p.shape: port {side: right; marker: tab}
 q.shape: port {side: right; marker: tab}
}
b: {
 p.shape: port {side: left; marker: tab}
 q.shape: port {side: left; marker: tab}
}
`
	const short = "a.p -> b.p: check"
	const long = "b.q -> a.q: record settled transaction"
	for _, links := range []string{short + "\n" + long, long + "\n" + short} {
		d, _ := compileSizedGrid(t, source+links)
		a, b := shapeByID(t, d, "a.p"), shapeByID(t, d, "b.p")
		for _, e := range d.Connections {
			pt := e.GetLabelTopLeft()
			x, _, w, _ := e.LabelFillBounds(pt.X, pt.Y)
			if x < float64(a.Pos.X+a.Width) || x+w > float64(b.Pos.X) {
				t.Errorf("caption %q extends outside the gap [%d,%d]", e.Label, a.Pos.X+a.Width, b.Pos.X)
			}
		}
	}
}

func TestGridPortFrame(t *testing.T) {
	for _, tc := range []struct {
		name, sides, params              string
		width, height, side, top, bottom int
	}{
		{"lateral", "left;right", "padding: 10", 570, 210, 80, 46, 10},
		{"vertical", "top;bottom", "padding: 10", 570, 310, 10, 80, 80},
		{"all", "left;right;top;bottom", "padding: 10", 570, 310, 80, 80, 80},
		{"padded", "left;right", "padding: 110", 570, 310, 110, 110, 110},
		{"no padding", "left;right", "padding: 0", 570, 210, 80, 46, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fmt.Sprintf(`layout: grid {columns: 1}
Service: {
 layout: grid {widths: 2 1; gap: 10; %s}
 width: %d
 height: %d
 API; DB
 API -> DB
}
`, tc.params, tc.width, tc.height)
			for i, side := range strings.Split(tc.sides, ";") {
				s += fmt.Sprintf("Service.p%d.shape: port {side: %s}\n", i, side)
			}
			d, g := compileSizedGrid(t, s)
			p, a, b := shapeByID(t, d, "Service"), shapeByID(t, d, "Service.API"), shapeByID(t, d, "Service.DB")
			left, right := a.Pos.X-p.Pos.X, p.Pos.X+p.Width-b.Pos.X-b.Width
			if p.Width != tc.width || p.Height != tc.height || left < tc.side || left > tc.side+1 || right < tc.side || right > tc.side+1 ||
				a.Pos.Y-p.Pos.Y != tc.top || p.Pos.Y+p.Height-a.Pos.Y-a.Height != tc.bottom || a.Pos.Y != b.Pos.Y || b.Height != a.Height || a.Width < 2*b.Width-1 || a.Width > 2*b.Width+1 {
				t.Errorf("frame %+v %dx%d, API %+v %dx%d, DB %+v %dx%d", p.Pos, p.Width, p.Height, a.Pos, a.Width, a.Height, b.Pos, b.Width, b.Height)
			}
			checkGridRoutes(t, g)
		})
	}
}

func TestGridPortFrameFillsParentSlot(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 1}
Service: {
 layout: grid {widths: equal; gap: 20; padding: 12}
 API -> DB
 in.shape: port {side: left}
}
Queue: {width: 720}`)
	p, a, b := shapeByID(t, d, "Service"), shapeByID(t, d, "Service.API"), shapeByID(t, d, "Service.DB")
	if p.Width != 720 || a.Pos.X-p.Pos.X != 80 || p.Pos.X+p.Width-b.Pos.X-b.Width != 12 || a.Width != b.Width {
		t.Fatalf("frame %+v %d, API %+v %d, DB %+v %d", p.Pos, p.Width, a.Pos, a.Width, b.Pos, b.Width)
	}
	checkGridRoutes(t, g)
}

func TestGridPortsKeepTitleClear(t *testing.T) {
	for _, side := range []string{"top", "bottom"} {
		for _, align := range []string{"left", "center", "right"} {
			for _, marker := range []string{"tab", "square"} {
				src := fmt.Sprintf(`layout: grid
Service: Payment processor {
 label.near: %s-%s
 layout: grid {columns: 2; padding: 0}
 a; b
 ingress.shape: port {side: %s; marker: %s}
}`, side, align, side, marker)
				_, g := compileSizedGrid(t, src)
				host := g.Root.Children["service"]
				port := host.Children["ingress"]
				title := geo.NewBox(host.GetLabelTopLeft(), float64(host.LabelDimensions.Width), float64(host.LabelDimensions.Height))
				name := geo.NewBox(port.GetLabelTopLeft(), float64(port.LabelDimensions.Width), float64(port.LabelDimensions.Height))
				if title.Overlaps(*name) || title.Overlaps(*port.Box) {
					t.Errorf("%s: port interferes with title", src)
				}
			}
		}
	}
}
