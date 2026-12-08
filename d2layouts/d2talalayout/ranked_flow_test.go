package d2talalayout

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

// Two operations use separate connections to the same nested database.
const databaseFlow = "client -> read -> Store.db\nclient -> write -> Store.db"

// Straight split/rejoin lanes need tall enough faces for both ports.
const roomyDatabaseFlow = databaseFlow + "\nclient.height: 120\nStore.db.height: 120"

func TestRankedFlowKeepsCenteredSplit(t *testing.T) {
	g, in := directionTestInput(t, databaseFlow)
	ctx := t.Context()
	before, err := runLocalSeeds(ctx, in, []int64{17}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = finishLayout(ctx, g, in, &before); err != nil {
		t.Fatal(err)
	}
	after, err := considerRankedFlow(ctx, g, in, 17, before)
	if err != nil {
		t.Fatal(err)
	}
	if countRouteBends(before.graph) == 0 || before.graph != after.graph {
		t.Fatal("straight routes too close to the corners displaced a centered split")
	}
}

func TestRankedFlowSeparatesArrivals(t *testing.T) {
	ctx := t.Context()
	g, input := directionTestInput(t, roomyDatabaseFlow)
	before, err := runLocalSeeds(ctx, input, []int64{17}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := finishLayout(ctx, g, input, &before); err != nil {
		t.Fatal(err)
	}
	original := snapshotD2Graph(t, g)
	after, err := considerRankedFlow(ctx, g, input, 17, before)
	if err != nil {
		t.Fatal(err)
	}
	original.assertUnchanged(t, g)
	for _, graph := range []*layoutgraph.Graph{before.graph, input.graph, after.graph} {
		if graph.IsRootHierarchy || len(graph.Directions) != 0 {
			t.Fatal("trial leaked a layout constraint")
		}
	}
	if after.seed != 17 {
		t.Fatalf("trial seed = %d, want 17", after.seed)
	}
	first, err := quality.Inspect(ctx, before.graph)
	if err != nil {
		t.Fatal(err)
	}
	last, err := quality.Inspect(ctx, after.graph)
	if err != nil {
		t.Fatal(err)
	}
	if first.HiddenTerminals == 0 || last.HiddenTerminals != 0 || countRouteBends(after.graph) != 0 ||
		last.RouteLength >= first.RouteLength || last.Crossings != 0 || last.TextOcclusions != 0 {
		t.Fatalf("expected distinct straight approaches with less wire, before %+v after %+v", first, last)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	selected, err := considerRankedFlow(canceled, g, input, 17, before)
	if !errors.Is(err, context.Canceled) || selected.graph != before.graph {
		t.Fatalf("canceled trial discarded the incumbent or lost cancellation: %v", err)
	}
}

func TestRankedFlowLayout(t *testing.T) {
	var expected [][]*geo.Point
	for _, concurrency := range []int{1, 3} {
		g, _ := directionTestInput(t, roomyDatabaseFlow)
		seeds := []int64{17, -4, 23}
		g.Data = map[string]any{"tala-seeds": seeds}
		if err := Layout(t.Context(), g, &Options{Seeds: []int64{3}, MaxConcurrency: concurrency}); err != nil {
			t.Fatal(err)
		}
		if g.Root.Direction.Value != "" || g.Root.Shape.Value != "" || !reflect.DeepEqual(g.Data["tala-seeds"], []int64{17, -4, 23}) {
			t.Fatal("internal hints changed the authored graph")
		}
		var got [][]*geo.Point
		for _, e := range g.Edges {
			if len(e.Route) != 2 {
				t.Fatalf("want a straight route, got %v", e.Route)
			}
			got = append(got, e.Route)
		}
		if expected != nil && !reflect.DeepEqual(got, expected) {
			t.Fatal("ranked placement depends on the number of seed workers")
		}
		expected = got
	}
}

func TestRankedFlowEligibility(t *testing.T) {
	g, in := directionTestInput(t, databaseFlow)
	placed, err := runSeed(t.Context(), in, 17)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rankedFlowDirection(g, in.graph, placed); !ok {
		t.Fatal("expected a trial on this bend-heavy flow")
	}
	if _, ok := rankedFlowDirection(g, in.graph, in.graph); ok {
		t.Fatal("a flow without bends should not start another placement")
	}
	for name, constraint := range map[string]string{
		"root direction":   "direction: up",
		"nested direction": "Store.direction: left",
		"hierarchy":        "shape: hierarchy",
		"nested hierarchy": "Store.shape: hierarchy",
		"pinned":           "read: {top: 40; left: 20}",
		"near":             "read.near: client",
		"badge":            "read.tooltip: detail",
		"extrusion":        "read.style.3d: true",
		"thick wire":       "(client -> read)[0].style.stroke-width: 10",
	} {
		t.Run(name, func(t *testing.T) {
			graph, constrained := directionTestInput(t, databaseFlow+"\n"+constraint)
			if _, ok := rankedFlowDirection(graph, constrained.graph, placed); ok {
				t.Fatal("unexpected trial")
			}
		})
	}
	g.IsPartialLayout = true
	if _, ok := rankedFlowDirection(g, in.graph, placed); ok {
		t.Fatal("partial layout should preserve its surrounding graph's placement policy")
	}
	g.IsPartialLayout = false
	in.graph.IsTweenSample = true
	if _, ok := rankedFlowDirection(g, in.graph, placed); ok {
		t.Fatal("tween should not start a new structural search")
	}
	in.graph.IsTweenSample = false
	in.graph.Nodes = make([]*layoutgraph.Node, 25)
	if _, ok := rankedFlowDirection(g, in.graph, placed); ok {
		t.Fatal("large layout should not start a new structural search")
	}
}

func TestRankedFlowKeepsBranchingTrees(t *testing.T) {
	// A balanced tree already separates its branches. Its repeated turns
	// should not be taken as evidence that horizontal ranks will help.
	g, input := directionTestInput(t, "start -> blue -> a\nblue -> b\nstart -> gold -> c\ngold -> d")
	placed, err := runSeed(t.Context(), input, 1)
	if err != nil {
		t.Fatal(err)
	}
	if countRouteBends(placed) < len(input.graph.Edges) {
		t.Fatal("expected a bent tree in this test")
	}
	if _, ok := rankedFlowDirection(g, input.graph, placed); ok {
		t.Fatal("a tree without a join should not be ranked again")
	}
}

func TestRankedFlowRejectsNewCollisions(t *testing.T) {
	// The shorter path removes four bends. Moving the obstacle from outside
	// the lane to the middle of the straight route must veto that saving.
	makeGraph := func(straight, obstructed bool) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		box := func(id layoutgraph.EntityID, x, y float64) *layoutgraph.Node {
			n := g.AddNode(layoutgraph.NewNode(id, 40, 40))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		src, dst := box(1, 0, 100), box(2, 300, 100)
		obstacle := box(3, 150, 160)
		if obstructed {
			obstacle.TopLeft.Y = 100
		}
		e := g.Connect(src, dst)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Points = []*geo.Point{geo.NewPoint(40, 120), geo.NewPoint(300, 120)}
		if !straight {
			e.Points = []*geo.Point{e.Points[0], geo.NewPoint(80, 120), geo.NewPoint(80, 40), geo.NewPoint(250, 40), geo.NewPoint(250, 120), e.Points[1]}
		}
		return g
	}
	before := makeGraph(false, true)
	for _, obstruction := range []bool{false, true} {
		after := makeGraph(true, obstruction)
		score, err := quality.Evaluate(t.Context(), after)
		if err != nil {
			t.Fatal(err)
		}
		improved, err := rankedFlowImproves(t.Context(), before, seedResult{graph: after, score: layoutScore{area: score.Area, penalty: score.Penalty}})
		if err != nil || improved == obstruction {
			t.Fatalf("obstructed %t: accepted %t, error %v", obstruction, improved, err)
		}
	}
}

func TestRankedFlowKeepsArrivalsApartFromDepartures(t *testing.T) {
	g := layoutgraph.NewGraph()
	hub := g.AddNode(layoutgraph.NewNode(1, 100, 100))
	hub.TopLeft = geo.NewPoint(0, 0)
	a := g.AddNode(layoutgraph.NewNode(2, 40, 40))
	b := g.AddNode(layoutgraph.NewNode(3, 40, 40))
	in, out := g.Connect(a, hub), g.Connect(b, hub)
	in.TargetArrowhead, out.SourceArrowhead = layoutgraph.TriangleArrowhead, layoutgraph.TriangleArrowhead
	in.Points = []*geo.Point{geo.NewPoint(25, -60), geo.NewPoint(25, 0)}
	out.Points = []*geo.Point{geo.NewPoint(75, -60), geo.NewPoint(75, 0)}
	if !mixesFlowOnFace(hub) {
		t.Fatal("missed a reverse arrow leaving on the input side")
	}
	out.Points = []*geo.Point{geo.NewPoint(75, 160), geo.NewPoint(75, 100)}
	if mixesFlowOnFace(hub) {
		t.Fatal("opposite faces keep arrivals and departures separate")
	}
	out.Points = in.Points
	out.SourceArrowhead, out.TargetArrowhead = in.SourceArrowhead, in.TargetArrowhead
	if mixesFlowOnFace(hub) {
		t.Fatal("a shared incoming trunk has one direction")
	}
}
