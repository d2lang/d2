package hierarchy

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Turning the rows inside blocks toward the shapes they connect to belongs to
// the bound placement too (see turnRows): PlaceNested keeps the rows inside
// upper and lower in the orders their own scopes give them, though the
// connections between them cross.
func TestPlaceNestedKeepsTheRowsInsideBlocks(t *testing.T) {
	bound, nested := placeBoth(t, func() (*layoutgraph.Graph, map[layoutgraph.EntityID]int, []*layoutgraph.Node) {
		g, order, add := nestedTestGraph()
		writeKeyword(g, nil)
		upper := add(nil, 400, 400)
		rankInside(g, upper, geo.Bottom)
		top, a1, a2 := add(upper, 60, 60), add(upper, 60, 60), add(upper, 60, 60)
		lower := add(nil, 400, 400)
		rankInside(g, lower, geo.Bottom)
		b1, b2, bottom := add(lower, 60, 60), add(lower, 60, 60), add(lower, 60, 60)
		connectFixedHierarchyTestEdge(g, top, a1)
		connectFixedHierarchyTestEdge(g, top, a2)
		connectFixedHierarchyTestEdge(g, b1, bottom)
		connectFixedHierarchyTestEdge(g, b2, bottom)
		connectFixedHierarchyTestEdge(g, a1, b2)
		connectFixedHierarchyTestEdge(g, a2, b1)
		return g, order, []*layoutgraph.Node{a1, a2, b1, b2}
	})
	left := func(shapes []*layoutgraph.Node, i, j int) bool { return shapes[i].Center().X < shapes[j].Center().X }
	if left(bound, 0, 1) == left(bound, 2, 3) {
		t.Fatalf("the bound placement leaves the connections crossed, so this diagram tests nothing")
	}
	if !left(nested, 0, 1) || !left(nested, 2, 3) {
		t.Fatalf("a row turned: a1 %v, a2 %v, b1 %v, b2 %v", *nested[0].TopLeft, *nested[1].TopLeft, *nested[2].TopLeft, *nested[3].TopLeft)
	}
}

// rowsToTurn returns a diagram with the keyword where turning the row of a1
// and a2 inside upper uncrosses a1 -> b2 and a2 -> b1, which the connections
// from b1 and b2 to west and east keep from turning lower's row instead.
// inside adds more to upper before the connections are drawn.
func rowsToTurn(inside func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, upper, top *layoutgraph.Node, a [2]*layoutgraph.Node)) (*layoutgraph.Graph, map[layoutgraph.EntityID]int, [2]*layoutgraph.Node) {
	g, order, add := nestedTestGraph()
	writeKeyword(g, nil)
	upper := add(nil, 400, 400)
	rankInside(g, upper, geo.Bottom)
	top, a := add(upper, 60, 60), [2]*layoutgraph.Node{add(upper, 60, 60), add(upper, 60, 60)}
	if inside != nil {
		inside(g, add, upper, top, a)
	}
	lower := add(nil, 400, 400)
	rankInside(g, lower, geo.Bottom)
	b1, b2 := add(lower, 60, 60), add(lower, 60, 60)
	west, east := add(nil, 60, 60), add(nil, 60, 60)
	connectFixedHierarchyTestEdge(g, top, a[0])
	connectFixedHierarchyTestEdge(g, top, a[1])
	connectFixedHierarchyTestEdge(g, a[0], b2)
	connectFixedHierarchyTestEdge(g, a[1], b1)
	connectFixedHierarchyTestEdge(g, b1, west)
	connectFixedHierarchyTestEdge(g, b2, east)
	return g, order, a
}

// requireRowsTurn requires that the bound placement turns upper's row in
// rowsToTurn's diagram as it is, so that a test on more in upper tests
// something.
func requireRowsTurn(t *testing.T) {
	t.Helper()
	g, order, a := rowsToTurn(nil)
	if _, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
		t.Fatal(err)
	}
	if a[0].Center().X < a[1].Center().X {
		t.Fatalf("upper's row keeps a1 left of a2, so this diagram tests nothing")
	}
}

// A satellite stands beside the shape it is written to be near, placed with
// its scope (see satellites). Turning the rows of that scope later would take
// the shape away from it, so a scope with satellites keeps its rows: s stays
// nearer the shape it is written near, though turning upper's row would
// uncross a1 -> b2 and a2 -> b1.
func TestPlaceBoundKeepsTheRowsOfScopesWithSatellites(t *testing.T) {
	requireRowsTurn(t)
	for i := range 2 {
		var s *layoutgraph.Node
		authored := make(map[layoutgraph.EntityID]layoutgraph.EntityID)
		g, order, a := rowsToTurn(func(_ *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, upper, _ *layoutgraph.Node, a [2]*layoutgraph.Node) {
			s = add(upper, 30, 30)
			authored[s.ID] = a[i].ID
		})
		if _, _, err := PlaceBound(t.Context(), g, order, authored, map[*layoutgraph.Node]bool{}, true); err != nil {
			t.Fatal(err)
		}
		near, other := a[i], a[1-i]
		if math.Abs(s.Center().X-near.Center().X) >= math.Abs(s.Center().X-other.Center().X) {
			t.Errorf("s, written near a%d at %v, stands at %v, nearer a%d at %v", i+1, *near.TopLeft, *s.TopLeft, 2-i, *other.TopLeft)
		}
	}
}

// A run of steps ranks as one block that stands for the steps by the run's
// vessel, which is no shape of the run and does not move with it (see
// runBlock), so a scope with a run keeps its rows as well: the steps of the
// run beside a1 and a2 keep their places in it, one step's advance apart.
func TestPlaceBoundKeepsTheRowsOfScopesWithRuns(t *testing.T) {
	requireRowsTurn(t)
	var steps []*layoutgraph.Node
	g, order, a := rowsToTurn(func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, upper, top *layoutgraph.Node, _ [2]*layoutgraph.Node) {
		run := &layoutgraph.Sequence{Vessel: layoutgraph.NewNode(99, 0, 0), Graph: g}
		x := 0.0
		for range 2 {
			step := add(upper, 60, 40)
			step.TopLeft = geo.NewPoint(x, 0)
			x += layoutgraph.SequenceAdvance(step.Width)
			step.Sequence = run
			steps = append(steps, step)
		}
		run.Nodes = steps
		connectFixedHierarchyTestEdge(g, top, steps[0])
	})
	if _, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
		t.Fatal(err)
	}
	if d := steps[1].TopLeft.X - steps[0].TopLeft.X; d != layoutgraph.SequenceAdvance(steps[0].Width) || steps[1].TopLeft.Y != steps[0].TopLeft.Y {
		t.Errorf("the steps stand at %v and %v, not one advance apart", *steps[0].TopLeft, *steps[1].TopLeft)
	}
	for _, step := range steps {
		for _, shape := range a {
			if step.TopLeft.X < shape.TopLeft.X+shape.Width && shape.TopLeft.X < step.TopLeft.X+step.Width {
				t.Errorf("a step at %v overlaps the shape at %v across the flow", *step.TopLeft, *shape.TopLeft)
			}
		}
	}
}
