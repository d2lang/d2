package d2ports

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A centered 68px background clips the crossing at x=16. Moving
// to two thirds of the run clears it but covers the right box.
func TestTALACaptionBetweenCrossingAndBox(t *testing.T) {
	g := d2graph.NewGraph()
	a := branchNode(g, "a", -25, 0)
	b := branchNode(g, "b", 121, 0)
	edge := branchHost(g, a, b, geo.NewPoint(0, 0), geo.NewPoint(96, 0))
	edge.Label.Value = "Clock sync"
	edge.LabelDimensions = d2target.TextDimensions{Width: 58, Height: 17}
	c := branchNode(g, "c", 16, -140)
	d := branchNode(g, "d", 16, 140)
	branchHost(g, c, d, geo.NewPoint(16, -125), geo.NewPoint(16, 125))
	p := plan{refine: true, wires: []*d2graph.Edge{edge}}
	if err := p.placeWireLabels(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if edge.LabelPosition == nil || edge.LabelPercentage == nil {
		t.Fatal("missing wire caption")
	}
	pt, _ := label.FromString(*edge.LabelPosition).GetPointOnRoute(edge.Route, edge.StrokeWidth(), *edge.LabelPercentage, 58, 17)
	box := paintedCaption(edge, pt)
	if box.TopLeft.X <= 17 || box.TopLeft.X+box.Width >= 96 {
		t.Fatalf("caption spans x=%g..%g, want it between the crossing and the box", box.TopLeft.X, box.TopLeft.X+box.Width)
	}
}
