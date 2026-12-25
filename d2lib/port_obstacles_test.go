package d2lib

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestPortRouteAvoidsUnrelatedTab(t *testing.T) {
	// Pin the endpoints on a vertical line that clears the third box
	// but passes through its unused tab.
	d, _ := compileContinuity(t, `sender: {left: 0; top: 0; width: 200; out.shape: port {side: bottom}}
receiver: {left: 0; top: 500; width: 200; in.shape: port {side: top}}
other: {left: 130; top: 230; spare: Diagnostics {shape: port {side: left; icon: tab}}}
sender.out -> receiver.in
`, nil)
	route := portWire(t, d, "sender.out", "receiver.in")
	tab := portOnSide(t, d, "other", "spare", "left")
	box := geo.NewBox(geo.NewPoint(float64(tab.Pos.X), float64(tab.Pos.Y)), float64(tab.Width), float64(tab.Height))
	direct := geo.Segment{Start: route[0], End: route[len(route)-1]}
	owner := continuityRect(t, d, "other")
	if direct.Start.X != direct.End.X || direct.Start.X >= float64(owner.Min.X) || !box.Intersects(direct, 0) {
		t.Fatal("expected a straight path through the tab alone")
	}
	for i, end := range route[1:] {
		if box.Intersects(geo.Segment{Start: route[i], End: end}, 0) {
			t.Fatalf("route %s crosses unrelated tab %s", geo.Points(route).ToString(), box.ToString())
		}
	}
}

func TestPortRouteSeparatesParallelLabels(t *testing.T) {
	// Neither caption fits between the vertical wires. Both outer sides are clear.
	d, _ := compileContinuity(t, `sender: {left: 200; top: 0; width: 144; a.shape: port; b.shape: port}
receiver: {left: 200; top: 500; width: 144; a.shape: port; b.shape: port}
sender.a -> receiver.a: Reserve warehouse stock
sender.b -> receiver.b: Release warehouse stock
`, nil)
	if len(d.Connections) != 2 {
		t.Fatalf("expected two wires, got %d", len(d.Connections))
	}
	var labels [2]*geo.Box
	for i, edge := range d.Connections {
		pos := edge.GetLabelTopLeft()
		if pos == nil || edge.LabelWidth <= 0 || edge.LabelHeight <= 0 {
			t.Fatalf("%s -> %s has no visible label", edge.Src, edge.Dst)
		}
		labels[i] = geo.NewBox(pos, float64(edge.LabelWidth), float64(edge.LabelHeight))
		other := d.Connections[1-i]
		route := portWire(t, d, other.Src, other.Dst)
		for j, end := range route[1:] {
			if labels[i].Intersects(geo.Segment{Start: route[j], End: end}, 0) {
				t.Errorf("label %q intersects adjacent route %s", edge.Label, geo.Points(route).ToString())
			}
		}
	}
	if labels[0].Overlaps(*labels[1]) {
		t.Errorf("overlapping port labels: %s and %s", labels[0].ToString(), labels[1].ToString())
	}
}

func TestPortWireCaptionBetweenNeighbors(t *testing.T) {
	d, _ := compileContinuity(t, `sender: {a.shape: port; b.shape: port; c.shape: port}
receiver: {a.shape: port; b.shape: port; c.shape: port}
sender.a -> receiver.a
sender.b -> receiver.b: Update cache
sender.c -> receiver.c
`, nil)
	c := continuityWire(t, d, "sender.b", "receiver.b")
	box := geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))
	for _, name := range []string{"a", "c"} {
		route := portWire(t, d, "sender."+name, "receiver."+name)
		for i, end := range route[1:] {
			if box.Intersects(geo.Segment{Start: route[i], End: end}, 0) {
				t.Errorf("middle caption %s crosses neighboring wire %s", box.ToString(), geo.Points(route).ToString())
			}
		}
	}
}

// A small shape has less room than the usual distance between two wires
// for each of these. They still have to leave it in order, side by side,
// and keep their labels off the box with the ports.
func TestPortWideFanout(t *testing.T) {
	labels := []string{"sign in", "add item", "place order", "give back", "find", "reserve"}
	for _, direction := range []string{"down", "right"} {
		for _, wire := range []string{"Client -> API.p", "API.p -> Client"} {
			for _, shape := range []string{"rectangle", "circle", "diamond", "labels"} {
				var src strings.Builder
				fmt.Fprintf(&src, "direction: %s\nAPI: {\n", direction)
				for i := range 6 {
					fmt.Fprintf(&src, "p%d.shape: port\n", i)
				}
				src.WriteString("}\n")
				if shape != "labels" {
					src.WriteString("Client: {shape: " + shape + "; width: 40; height: 40}\n")
				}
				for i := range 6 {
					src.WriteString(strings.Replace(wire, "API.p", fmt.Sprintf("API.p%d", i), 1))
					if shape == "labels" {
						src.WriteString(": " + labels[i])
					}
					src.WriteString("\n")
				}
				t.Run(direction+"/"+wire+"/"+shape, func(t *testing.T) {
					testPortLayouts(t, src.String(), checkPortFan)
				})
			}
		}
	}
}

func checkPortFan(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	for i, a := range d.Connections {
		if len(a.Route) > 4 {
			t.Errorf("%s has needless bends: %s", a.ID, geo.Points(a.Route).ToString())
		}
		if pt := a.GetLabelTopLeft(); pt != nil {
			box := image.Rect(int(pt.X), int(pt.Y), int(pt.X)+a.LabelWidth, int(pt.Y)+a.LabelHeight)
			for _, s := range d.Shapes {
				if box.Overlaps(continuityRect(t, d, s.ID)) {
					t.Errorf("label of %s is on %s", a.ID, s.ID)
				}
			}
		}
		for _, b := range d.Connections[:i] {
			for j, end := range a.Route[1:] {
				for k, other := range b.Route[1:] {
					run := geo.NewBox(geo.NewPoint(min(b.Route[k].X, other.X)-1, min(b.Route[k].Y, other.Y)-1), math.Abs(b.Route[k].X-other.X)+2, math.Abs(b.Route[k].Y-other.Y)+2)
					if run.Intersects(geo.Segment{Start: a.Route[j], End: end}, 0) {
						t.Errorf("%s runs into %s: %s, %s", a.ID, b.ID, geo.Points(a.Route).ToString(), geo.Points(b.Route).ToString())
					}
				}
			}
		}
	}
}

func TestPortWireAvoidsNames(t *testing.T) {
	for name, src := range map[string]string{
		// Both wires turn towards the handler, past the names of the ports.
		"shared child": `direction: right
API: {
  a: GET /orders {shape: port}
  b: POST /orders {shape: port}
  a -> Handler
  b -> Handler
}
`,
		"several children": `direction: right
API: Orders API {
  a: GET /orders {shape: port}
  b: POST /orders {shape: port}
  c: DELETE /orders {shape: port}
  Auth; Store
  a -> Store
  b -> Auth
  c -> Store
  Auth -> Store: allowed
}
Web -> API.a
Web -> API.b
Admin -> API.c
`,
		// The name reaches further than the person above it.
		"person": `direction: right
Shop: {
  order.shape: port
  customer: Returning customer {shape: person}
  order -> customer
  order -> account
  order -> basket
  customer -> basket
}
`,
	} {
		t.Run(name, func(t *testing.T) {
			testPortLayouts(t, src, func(t *testing.T, d *d2target.Diagram) {
				for _, s := range d.Shapes {
					if s.Label == "" || s.PortMarker == "" && s.Type != d2target.ShapePerson {
						continue
					}
					box := captionBox(s)
					for _, c := range d.Connections {
						for i, end := range c.Route[1:] {
							if (s.PortMarker != "" || c.Src != s.ID && c.Dst != s.ID) && box.Intersects(geo.Segment{Start: c.Route[i], End: end}, 0) {
								t.Errorf("%s runs through the name of %s", c.ID, s.ID)
							}
						}
					}
				}
			})
		})
	}
}

// A box with ports, or on a cycle, is laid out apart from the rest of the
// board. It has to fit the text next to its shapes and connections too.
func TestPortBoxFitsLabels(t *testing.T) {
	const image = "Primary database server: {shape: image; icon: https://icons.terrastruct.com/essentials%2F112-server.svg; width: 48; height: 48}"
	for name, src := range map[string]string{
		"name":       "Shop: {\n in.shape: port\n in -> db\n db: " + image + "\n}",
		"connection": "Shop: {\n out.shape: port {side: right}\n cart -> stock: reserve every item of the order\n}",
		"arrowhead":  "Shop: {\n in.shape: port {side: left}\n cart -> stock: {target-arrowhead: many of them {shape: cf-many}}\n in -> cart\n}",
	} {
		t.Run(name, func(t *testing.T) {
			testPortLayouts(t, src, checkBoxFitsLabels)
		})
	}
	t.Run("cycle", func(t *testing.T) {
		checkBoxFitsLabels(t, compileTALAPorts(t, "layout: cycle\nShop: {\n db: "+image+"\n}\nShop -> Billing -> Shipping -> Shop"))
	})
}

func checkBoxFitsLabels(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	shop := shapeByID(t, d, "Shop")
	inner := geo.NewBox(geo.NewPoint(float64(shop.Pos.X), float64(shop.Pos.Y)), float64(shop.Width), float64(shop.Height))
	var labels []*geo.Box
	for _, s := range d.Shapes {
		if s.Type == d2target.ShapeImage {
			labels = append(labels, captionBox(s))
		}
	}
	for _, c := range d.Connections {
		if c.Label != "" {
			labels = append(labels, geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight)))
		}
		if c.DstLabel != nil {
			labels = append(labels, geo.NewBox(c.GetArrowheadLabelPosition(true), float64(c.DstLabel.LabelWidth), float64(c.DstLabel.LabelHeight)))
		}
	}
	if len(labels) != 1 {
		t.Fatalf("got %d labels", len(labels))
	}
	for _, box := range labels {
		if !inner.Contains(box.TopLeft) || !inner.Contains(geo.NewPoint(box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height)) || box.Overlaps(*captionBox(shop)) {
			t.Errorf("label %s does not fit in %s", box.ToString(), inner.ToString())
		}
	}
}
