package d2talalayout

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// Two horizontal connections between frames detour into the middle of
// the drawing. Each crosses every straight vertical link.
func crossedLaneGraph(columns ...float64) *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
		n.SetShape(shape.SQUARE_TYPE)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(parent, n)
		return n
	}
	left, right := add(nil, 0, 0, 200, 680), add(nil, 700, 0, 200, 680)
	for _, row := range []struct{ y, lane float64 }{{100, 310}, {580, 370}} {
		a, b := add(left, 60, row.y-30, 80, 60), add(right, 760, row.y-30, 80, 60)
		e := g.Connect(a, b)
		e.ID = layoutgraph.EntityID(100 + len(g.Edges))
		e.Points = geo.Route{geo.NewPoint(140, row.y), geo.NewPoint(260, row.y), geo.NewPoint(260, row.lane),
			geo.NewPoint(640, row.lane), geo.NewPoint(640, row.y), geo.NewPoint(760, row.y)}
	}
	for _, x := range columns {
		a, b := add(nil, x-30, 170, 60, 60), add(nil, x-30, 450, 60, 60)
		e := g.Connect(a, b)
		e.ID = layoutgraph.EntityID(100 + len(g.Edges))
		e.Points = geo.Route{geo.NewPoint(x, 230), geo.NewPoint(x, 450)}
	}
	return g
}

func TestRepairCrossedLanes(t *testing.T) {
	g := crossedLaneGraph(350, 550)
	// An edge that must remain explicit may still change its route.
	g.Edges[0].KeepExplicit = true
	g.Edges[0].Style.StrokeDash = &layoutgraph.StyleScalar{Value: "5"}
	input := seedInput{graph: g}
	before, err := evaluateSeedResult(t.Context(), input, g)
	if err != nil {
		t.Fatal(err)
	}
	if before.metrics.InteriorCrossings != 4 {
		t.Fatalf("expected four crossings before the repair, got %+v", before.metrics)
	}
	before.seed = 123
	after, err := repairCrossedLanes(t.Context(), input, before)
	if err != nil {
		t.Fatal(err)
	}
	if after.graph == g || after.metrics.InteriorCrossings != 0 || after.metrics.Crossings != 0 || after.metrics.RouteLength >= before.metrics.RouteLength {
		t.Fatalf("expected a shorter drawing without crossings, got %+v", after.metrics)
	}
	if after.seed != before.seed {
		t.Fatal("lost the selected seed")
	}
	if e := after.graph.Edges[0]; !e.KeepExplicit || e.Style.StrokeDash == nil || e.Style.StrokeDash.Value != "5" {
		t.Fatal("rerouting lost the edge decoration")
	}
	unchanged := crossedLaneGraph(350, 550)
	same := func(a, b *geo.Point) bool { return *a == *b }
	for i, original := range unchanged.Edges {
		if !slices.EqualFunc(g.Edges[i].Points, original.Points, same) {
			t.Fatalf("mutated original edge %d", i)
		}
		if i >= 2 && !slices.EqualFunc(after.graph.Edges[i].Points, original.Points, same) {
			t.Fatalf("moved straight edge %d", i)
		}
	}
}

func TestCrossedLanes(t *testing.T) {
	if got := crossedLanes(crossedLaneGraph(350, 550)); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("want only the two detours, got %v", got)
	}
	if got := crossedLanes(crossedLaneGraph(450)); got != nil {
		t.Fatalf("selected routes with only one crossing each: %v", got)
	}
	for _, tc := range []struct {
		name      string
		constrain func(*layoutgraph.Edge)
	}{
		{"source anchor", func(e *layoutgraph.Edge) { e.FromAnchor.Valid = true }},
		{"target anchor", func(e *layoutgraph.Edge) { e.ToAnchor.Valid = true }},
		{"moving icon", func(e *layoutgraph.Edge) { e.MovingIcon.Footprint = 16 }},
		{"table column", func(e *layoutgraph.Edge) { e.FromTableColumnIndex = new(int) }},
		{"curve", func(e *layoutgraph.Edge) { e.IsCurve = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := crossedLaneGraph(350, 550)
			tc.constrain(g.Edges[0])
			if got := crossedLanes(g); got != nil {
				t.Fatalf("one eligible detour remains, got %v", got)
			}
		})
	}
}
