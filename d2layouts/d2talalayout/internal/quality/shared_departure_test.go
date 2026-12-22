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
					var forks int64
					c, err := countRouteCrossings(pair, guard, inspectionDetails{departures: &forks})
					if err != nil {
						t.Fatal(err)
					}
					ordinary, err := countRouteCrossings(pair, guard, inspectionDetails{})
					if err != nil || ordinary != c {
						t.Fatalf("nested inspection changed ordinary crossings: got %+v, want %+v, err %v", c, ordinary, err)
					}
					if c.interior != 0 || forks != c.scored || (pair[0] == a && forks != 1) {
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

// Every pair of arrows in this fan has a contact. The ordinary scorer
// must count it without also checking whether it is a shared departure.
func BenchmarkSharedStemCrossings(b *testing.B) {
	g := layoutgraph.NewGraph()
	hub := g.AddNode(layoutgraph.NewNode(1, 20, 20))
	for i := 1; i <= 64; i++ {
		e := g.Connect(hub, g.AddNode(layoutgraph.NewNode(int64(i+1), 20, 20)))
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		x := float64(10 * i)
		e.Points = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(x, 0), geo.NewPoint(x, 680)}
	}
	for _, nested := range []bool{false, true} {
		name := "score"
		if nested {
			name = "nested"
		}
		b.Run(name, func(b *testing.B) {
			var details inspectionDetails
			var forks int64
			if nested {
				details.departures = &forks
			}
			b.ReportAllocs()
			for b.Loop() {
				guard, err := limits.NewWorkGuard(b.Context(), "crossings", maxEvaluationWorkUnits)
				if err != nil {
					b.Fatal(err)
				}
				forks = 0
				counts, err := countRouteCrossings(g.Edges, guard, details)
				if err != nil || counts.scored != 64*63/2 || (nested && forks != counts.scored) {
					b.Fatalf("crossings=%+v forks=%d err=%v", counts, forks, err)
				}
			}
		})
	}
}
