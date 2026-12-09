package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestAlternativeCornerClearanceIsPerEndpoint(t *testing.T) {
	for _, other := range []map[layoutgraph.EntityID][2]float64{
		{0: {0, 6}},
		{1: {6, 0}},
	} {
		before := alternativeMeasure{corners: map[layoutgraph.EntityID][2]float64{0: {6, 0}}}
		after := alternativeMeasure{corners: other}
		if after.preservesCorners(before) {
			t.Fatal("moving a cramped corner to another endpoint should be rejected")
		}
		if !(alternativeMeasure{}).preservesCorners(before) {
			t.Fatal("correcting a cramped corner should qualify")
		}
	}
}

func TestAlternativeStraightPortSlide(t *testing.T) {
	for _, obstacle := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		a := clearanceNode(g, 0, 0, 120, 60)
		b := clearanceNode(g, -8, 160, 65, 60)
		a.SetShape(shape.SQUARE_TYPE)
		b.SetShape(shape.SQUARE_TYPE)
		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(14, 60), geo.NewPoint(14, 160)}
		if obstacle {
			clearanceNode(g, 33, 80, 70, 60)
		}
		moved := insetStraightAlternatives(g, alternativeMeasure{})
		if obstacle {
			if moved || e.Points[0].X != 14 {
				t.Fatal("a nearby box should keep the original shaft in place")
			}
			continue
		}
		if !moved || e.Points[0].X != 20 || e.Points[1].X != 20 {
			t.Fatalf("expected one straight shaft inset on both faces; got %v to %v", *e.Points[0], *e.Points[1])
		}
		_, gaps := alternativePorts(g)
		if len(gaps) != 0 {
			t.Fatalf("corrected line still has a corner shortfall: %v", gaps)
		}
	}
}

func TestAlternativeCornerClearanceOnNarrowFaceAndBentRoute(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 36, 60)
	b := clearanceNode(g, 90, 140, 100, 60)
	e := g.Connect(a, b)
	e.Points = []*geo.Point{geo.NewPoint(12, 60), geo.NewPoint(12, 100), geo.NewPoint(96, 100), geo.NewPoint(96, 140)}
	_, gaps := alternativePorts(g)
	if p := gaps[e.ID]; p != [2]float64{0, 14} {
		t.Fatalf("unexpected narrow-face or bent endpoint shortfall %v", p)
	}
	if insetStraightAlternatives(g, alternativeMeasure{}) || (alternativeMeasure{corners: gaps}).preservesCorners(alternativeMeasure{}) {
		t.Fatal("crowded bent route should retain its port and lose the comparison")
	}
}
