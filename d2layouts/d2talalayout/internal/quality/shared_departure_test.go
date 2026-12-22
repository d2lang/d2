package quality

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestSharedDeparture(t *testing.T) {
	guard, err := limits.NewWorkGuard(t.Context(), "shared departure", maxEvaluationWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	for _, vertical := range []bool{false, true} {
		for _, reverseA := range []bool{false, true} {
			for _, reverseB := range []bool{false, true} {
				g := layoutgraph.NewGraph()
				node := func() *layoutgraph.Node { return g.AddNode(layoutgraph.NewNode(int64(len(g.Nodes)+1), 20, 20)) }
				root := node()
				point := func(x, y float64) *geo.Point {
					if vertical {
						return geo.NewPoint(y, x)
					}
					return geo.NewPoint(x, y)
				}
				branch := func(reverse bool, points ...*geo.Point) *layoutgraph.Edge {
					from, to := root, node()
					if reverse {
						from, to = to, from
						slices.Reverse(points)
					}
					e := g.Connect(from, to)
					if reverse {
						e.SourceArrowhead = layoutgraph.TriangleArrowhead
					} else {
						e.TargetArrowhead = layoutgraph.TriangleArrowhead
					}
					e.Points = points
					return e
				}
				a := branch(reverseA, point(0, 0), point(30, 0), point(30, -40), point(100, -40))
				b := branch(reverseB, point(0, 0), point(90, 0))
				// Only one enumeration order scores this contact. In either
				// order the nested check must see zero new conflicts.
				for _, pair := range [][]*layoutgraph.Edge{{a, b}, {b, a}} {
					var c routeCrossings
					if err := c.addEdgePair(pair[0], pair[1], guard); err != nil {
						t.Fatal(err)
					}
					if c.interior != 0 || c.departures != c.scored || (pair[0] == a && c.departures != 1) {
						t.Fatalf("vertical=%v reverse=%v/%v: %+v", vertical, reverseA, reverseB, c)
					}
				}
			}
		}
	}
}

func TestSharedDepartureExclusions(t *testing.T) {
	a, b, c := new(layoutgraph.Node), new(layoutgraph.Node), new(layoutgraph.Node)
	p := geo.NewPoint
	fork := layoutgraph.Edge{From: a, To: b, TargetArrowhead: layoutgraph.TriangleArrowhead, Points: []*geo.Point{p(0, 0), p(30, 0), p(30, 60)}}
	straight := layoutgraph.Edge{From: a, To: c, TargetArrowhead: layoutgraph.TriangleArrowhead, Points: []*geo.Point{p(0, 0), p(70, 0)}}
	for name, edit := range map[string]func(*layoutgraph.Edge){
		"different source": func(e *layoutgraph.Edge) { e.From = new(layoutgraph.Node) },
		"parallel":         func(e *layoutgraph.Edge) { e.To = b },
		"arrival":          func(e *layoutgraph.Edge) { e.TargetArrowhead, e.SourceArrowhead = e.SourceArrowhead, e.TargetArrowhead },
		"curve":            func(e *layoutgraph.Edge) { e.IsCurve = true },
		"bidirectional":    func(e *layoutgraph.Edge) { e.SourceArrowhead = layoutgraph.TriangleArrowhead },
		"distinct ports":   func(e *layoutgraph.Edge) { e.Points = []*geo.Point{p(1, 0), p(70, 0)} },
		"proper crossing":  func(e *layoutgraph.Edge) { e.Points = []*geo.Point{p(0, 10), p(70, 10)} },
		"opposite exit":    func(e *layoutgraph.Edge) { e.Points = []*geo.Point{p(0, 0), p(-70, 0)} },
	} {
		other := straight
		edit(&other)
		if sharedDeparture(&fork, 2, &other, 1) {
			t.Errorf("ignored %s", name)
		}
	}
	fork.Points = append(fork.Points, p(50, 60), p(50, -50))
	if sharedDeparture(&fork, 4, &straight, 1) {
		t.Error("ignored a later crossing after the fork")
	}
}
