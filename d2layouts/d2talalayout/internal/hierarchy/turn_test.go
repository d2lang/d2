package hierarchy

import (
	"context"
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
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

// upper's frame was fit to its row as its scope placed it, with the room it
// keeps clear around the boxes inside it, into which the label of a1 may
// reach. Turning the row would put a2 where that label stood when the label
// is left of a1, so the row keeps its order; when the label is right of a1,
// or when a wide top leaves the frame room beside the row, the row turns, and
// in every case every box keeps that room.
func TestTurnedRowsKeepTheBoxesClearOfTheFrame(t *testing.T) {
	requireRowsTurn(t)
	for _, c := range []struct {
		position label.Position
		top      float64
		turns    bool
	}{
		{label.OutsideLeftMiddle, 60, false},
		{label.OutsideRightMiddle, 60, true},
		{label.OutsideLeftMiddle, 400, true},
	} {
		var frame *layoutgraph.Node
		g, order, a := rowsToTurn(func(_ *layoutgraph.Graph, _ func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, upper, top *layoutgraph.Node, a [2]*layoutgraph.Node) {
			frame = upper
			top.Width = c.top
			a[0].Label = &layoutgraph.Label{Text: "a1", Width: 40, Height: 20, Position: c.position}
		})
		if _, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
			t.Fatal(err)
		}
		if turned := a[0].Center().X > a[1].Center().X; turned != c.turns {
			t.Errorf("label %v, top %v wide: the row turned %v, want %v", c.position, c.top, turned, c.turns)
		}
		padding := g.ContainerPadding(frame, false)
		for i, n := range a {
			if left, right := n.TopLeft.X-frame.TopLeft.X, frame.TopLeft.X+frame.Width-n.TopLeft.X-n.Width; left < padding.Left() || right < padding.Right() {
				t.Errorf("label %v, top %v wide: a%d stands %v from upper's left side and %v from its right, inside the room of %v and %v it keeps clear", c.position, c.top, i+1, left, right, padding.Left(), padding.Right())
			}
		}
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

// Nor do the rows of the scopes inside such a scope turn when a scope around
// it is placed, where they hold the shape a satellite stands beside: s, a
// satellite of upper written near a shape of inner, stays nearer that shape,
// though turning inner's row would uncross a1 -> b2 and a2 -> b1.
func TestPlaceBoundKeepsTheRowsHoldingTheShapeOfASatellite(t *testing.T) {
	// place lays the diagram out with s near a[near], or without s when near
	// is -1, and returns a and s.
	place := func(near int) ([2]*layoutgraph.Node, *layoutgraph.Node) {
		g, order, add := nestedTestGraph()
		writeKeyword(g, nil)
		upper := add(nil, 400, 400)
		rankInside(g, upper, geo.Bottom)
		top, inner := add(upper, 60, 60), add(upper, 200, 100)
		rankInside(g, inner, geo.Bottom)
		a := [2]*layoutgraph.Node{add(inner, 60, 60), add(inner, 60, 60)}
		var s *layoutgraph.Node
		authored := make(map[layoutgraph.EntityID]layoutgraph.EntityID)
		if near >= 0 {
			s = add(upper, 30, 30)
			authored[s.ID] = a[near].ID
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
		if _, _, err := PlaceBound(t.Context(), g, order, authored, map[*layoutgraph.Node]bool{}, true); err != nil {
			t.Fatal(err)
		}
		return a, s
	}
	if a, _ := place(-1); a[0].Center().X < a[1].Center().X {
		t.Fatalf("inner's row keeps a1 left of a2 without s, so this diagram tests nothing")
	}
	for i := range 2 {
		a, s := place(i)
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

// settleWork places the bound scopes of g as PlaceBound does and returns the
// work that took.
func settleWork(ctx context.Context, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) (int64, error) {
	guard, err := limits.NewWorkGuard(ctx, "settleWork", limits.MaxEngineWorkUnits)
	if err != nil {
		return 0, err
	}
	p := nestedPlacement{
		g: g, guard: guard, random: rand.New(rand.NewSource(0)), order: order, headers: make(map[*layoutgraph.Node]bool), align: true,
		bound: BoundScopes(g), holds: make(map[*layoutgraph.Node]bool), made: make(map[*layoutgraph.Node]*[2]roomMade),
	}
	for scope := range p.bound {
		for c := scope; c != nil; c = c.Container {
			p.holds[c] = true
		}
	}
	if _, err := p.settle(ctx, nil); err != nil {
		return 0, err
	}
	return guard.Used(), nil
}

// Turning the rows of a part does at most turnWork: inside x, which nothing
// inside joins, each of 60 shapes connects to two of 60 shapes outside, and
// turning that one row toward them took more work than ranking the diagram.
func TestTurnRowsStayWithinTheirWork(t *testing.T) {
	work := func(ctx context.Context) int64 {
		g, order, add := nestedTestGraph()
		writeKeyword(g, nil)
		x := add(nil, 400, 400)
		rankInside(g, x, geo.Bottom)
		const k = 60
		var inside, outside [k]*layoutgraph.Node
		for i := range inside {
			inside[i] = add(x, 60, 60)
		}
		for i := range outside {
			outside[i] = add(nil, 60, 60)
		}
		for i, n := range inside {
			connectFixedHierarchyTestEdge(g, n, outside[i])
			connectFixedHierarchyTestEdge(g, n, outside[(7*i+3)%k])
		}
		used, err := settleWork(ctx, g, order)
		if err != nil {
			t.Fatal(err)
		}
		return used
	}
	turning, kept := work(t.Context()), work(WithRowTurns(t.Context(), true, nil))
	if turning-kept > turnWork {
		t.Errorf("turning the rows did %d units of work, more than turnWork, %d", turning-kept, turnWork)
	}
}

// The rows of a part that need more work than turnWork all keep their orders,
// those turned before the work ran out too (turnRows). Below the diagram of
// rowsToTurn, whose row in upper turns, x holds 60 shapes that each connect
// to two of 60 shapes outside it, as in TestTurnRowsStayWithinTheirWork, and
// top connects to one of them, so the rows of upper and x turn in one part.
// Turning x's row runs out of work after upper's row turned, and upper keeps
// a1 and a2 where they stand with the turns off; with two shapes in x, upper's
// row turns.
func TestTurnRowsPutBackTurnedRowsWhenTheWorkRunsOut(t *testing.T) {
	requireRowsTurn(t)
	place := func(ctx context.Context, k int) [2]geo.Point {
		var add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node
		var top *layoutgraph.Node
		g, order, a := rowsToTurn(func(_ *layoutgraph.Graph, more func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, _, upperTop *layoutgraph.Node, _ [2]*layoutgraph.Node) {
			add, top = more, upperTop
		})
		x := add(nil, 400, 400)
		rankInside(g, x, geo.Bottom)
		inside, outside := make([]*layoutgraph.Node, k), make([]*layoutgraph.Node, k)
		for i := range k {
			inside[i] = add(x, 60, 60)
		}
		for i := range k {
			outside[i] = add(nil, 60, 60)
		}
		for i, n := range inside {
			connectFixedHierarchyTestEdge(g, n, outside[i])
			connectFixedHierarchyTestEdge(g, n, outside[(7*i+3)%k])
		}
		connectFixedHierarchyTestEdge(g, top, inside[0])
		if _, _, err := PlaceBound(ctx, g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
			t.Fatal(err)
		}
		return [2]geo.Point{*a[0].TopLeft, *a[1].TopLeft}
	}
	off := WithRowTurns(t.Context(), true, nil)
	if place(t.Context(), 2) == place(off, 2) {
		t.Fatal("with two shapes in x, upper's row keeps its order, so this diagram tests nothing")
	}
	if on, kept := place(t.Context(), 60), place(off, 60); on != kept {
		t.Errorf("a1 stands at %v and a2 at %v, where they stand at %v and %v with the turns off", on[0], on[1], kept[0], kept[1])
	}
}
