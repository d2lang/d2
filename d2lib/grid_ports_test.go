package d2lib

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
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
Orders.Pay.shape: port {side: %s; icon: tab}
Billing.Charge.shape: port {side: %s; icon: tab}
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
 p.shape: port {side: right; icon: tab}
 q.shape: port {side: right; icon: tab}
}
b: {
 p.shape: port {side: left; icon: tab}
 q.shape: port {side: left; icon: tab}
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

func TestGridPortStaysOnMovingBorder(t *testing.T) {
	for _, tc := range []struct{ name, side, size, port, prefix string }{
		{"bottom", "bottom", "height: 300", "a.p", ""},
		{"right", "right", "width: 400", "a.p", ""},
		{"nested", "bottom", "height: 300", "g.a.p", "g."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := tc.prefix + "a"
			board, graph := compileGridMotionTest(t, fmt.Sprintf(`layout: grid {columns: 2}
%[1]s; b; c; d
steps: {
  enter: {
    %[1]s.%[2]s
    %[1]s.p: {shape: port; shape.side: %[3]s}
    %[1]s.p -> d
  }
  leave: {
    %[1]s.p: null
    %[1]s: {width: 60; height: 60}
  }
}`, owner, tc.size, tc.side))
			enter, leave := board.Steps[0], board.Steps[1]
			seen, resized := 0, 0
			for i, motion := range []*gridMotion{
				newGridMotion(board, enter, graph, graph.Steps[0]),
				newGridMotion(enter, leave, graph.Steps[0], graph.Steps[1]),
			} {
				if motion == nil {
					t.Fatal("missing grid motion")
				}
				for ms := 5; ms < 600; ms += 5 {
					frame := motion.sample(board.Steps[i], float64(ms), 600)
					j := slices.IndexFunc(frame.Shapes, func(s d2target.Shape) bool { return s.ID == tc.port })
					if j < 0 {
						continue
					}
					seen++
					port, a := frame.Shapes[j], shapeByID(t, frame, owner)
					if a.Width != shapeByID(t, enter, owner).Width || a.Height != shapeByID(t, enter, owner).Height {
						resized++
					}
					at, corner := port.RenderedPosition(), a.RenderedPosition()
					gap := at.Y + float64(port.Height)/2 - corner.Y - float64(a.Height)
					if tc.side == "right" {
						gap = at.X + float64(port.Width)/2 - corner.X - float64(a.Width)
					}
					if math.Abs(gap) > 1.5 {
						t.Fatalf("%s at %dms: port is %.1fpx off the border", board.Steps[i].Name, ms, gap)
					}
				}
			}
			if seen < 60 || resized < 20 {
				t.Fatalf("saw the port in %d frames, %d of them while its shape changed size", seen, resized)
			}
		})
	}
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
 ingress.shape: port {side: %s; icon: %s}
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

func TestGridInternalPortCaptions(t *testing.T) {
	for _, side := range []string{"left", "right", "top", "bottom"} {
		for _, marker := range []string{"tab", "square", "none"} {
			for _, variant := range []string{"1", "3", "1/plain", "3/plain"} {
				t.Run(fmt.Sprintf("%s/%s/%s", side, marker, variant), func(t *testing.T) {
					axis := "rows"
					if side == "left" || side == "right" {
						axis = "columns"
					}
					var src strings.Builder
					src.WriteString("Service: {\n")
					count := int(variant[0] - '0')
					if len(variant) == 1 {
						fmt.Fprintf(&src, " layout: grid {%s: 1; gap: 8; padding: 18}\n", axis)
					}
					for i := range count {
						fmt.Fprintf(&src, " In%d.shape: port {side: %s; icon: %s}\n Job%d\n", i, side, marker, i)
						if i%2 == 0 {
							fmt.Fprintf(&src, " In%d -> Job%d: authenticate incoming requests\n", i, i)
						} else {
							fmt.Fprintf(&src, " Job%d -> In%d: authenticate incoming requests\n", i, i)
						}
					}
					src.WriteString("}\n")
					d, g := compileSizedGrid(t, src.String())
					if len(d.Connections) != count {
						t.Fatal("missing port wire")
					}
					h := g.Root.Children["service"]
					var obstacles []*geo.Box
					for _, o := range g.Objects {
						if o != h {
							obstacles = append(obstacles, o.Box)
						}
						if o.HasLabel() {
							obstacles = append(obstacles, geo.NewBox(o.GetLabelTopLeft(), float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)))
						}
					}
					for _, e := range d.Connections {
						pt := e.GetLabelTopLeft()
						x, y, w, height := e.LabelFillBounds(pt.X, pt.Y)
						bounds := geo.NewBox(geo.NewPoint(x, y), w, height)
						if x < h.TopLeft.X || x+w > h.TopLeft.X+h.Width || y < h.TopLeft.Y || y+height > h.TopLeft.Y+h.Height {
							t.Fatalf("%s: caption %v leaves frame %v", e.ID, bounds, h.Box)
						}
						for _, obstacle := range obstacles {
							if bounds.Overlaps(*obstacle) {
								t.Fatalf("%s: painted caption %v overlaps %v", e.ID, bounds, obstacle)
							}
						}
						obstacles = append(obstacles, bounds)
					}
				})
			}
		}
	}
}
