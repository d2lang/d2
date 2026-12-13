package d2lib

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestPortRouteAvoidsUnrelatedTab(t *testing.T) {
	// Pin the endpoints on a vertical line that clears the third box
	// but passes through its unused tab.
	d, _ := compileContinuity(t, `sender: {left: 0; top: 0; width: 200; out.shape: port {side: bottom}}
receiver: {left: 0; top: 500; width: 200; in.shape: port {side: top}}
other: {left: 130; top: 230; spare: Diagnostics {shape: port {side: left; marker: tab}}}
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
