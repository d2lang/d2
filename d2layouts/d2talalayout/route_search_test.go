package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func laneReturn() (*layoutgraph.Graph, *layoutgraph.Edge) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 200, -30, 60, 60)
	b := clearanceNode(g, 200, 130, 60, 60)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 200}, {X: 40}, {X: 40, Y: 160}, {X: 200, Y: 160}}
	return g, e
}

func TestSearchRouteLanesReturn(t *testing.T) {
	t.Parallel()
	for _, transpose := range []bool{false, true} {
		g, e := laneReturn()
		if transpose {
			for _, n := range g.Nodes {
				n.TopLeft.Transpose()
			}
			for _, p := range e.Points {
				p.Transpose()
			}
		}
		a, b := *e.SourcePort(), *e.TargetPort()
		before := e.Length()
		moved, err := searchRouteLanes(t.Context(), g)
		if err != nil || !moved || e.Length() > before-48 || *e.SourcePort() != a || *e.TargetPort() != b {
			t.Fatalf("return did not retract with fixed ports: %v, %v", e.Points, err)
		}
		if again, err := searchRouteLanes(t.Context(), g); err != nil || again {
			t.Fatalf("unstable return: %v, %v", e.Points, err)
		}
	}
}

func TestSearchRouteLanesCrossing(t *testing.T) {
	t.Parallel()
	g, e := clearanceGraph()
	// The vertical leg initially crosses a fixed wire. Reaching a clear
	// corridor requires going past the wire's end, outside the current lane.
	wire := g.Connect(e.From, e.To)
	wire.Points = geo.Route{{X: -30, Y: 50}, {X: 100, Y: 50}}
	before := e.Length()
	moved, err := searchRouteLanes(t.Context(), g)
	if err != nil || !moved || e.Points[1].X < 115 || e.Points[1].X != e.Points[2].X || e.Length() != before {
		t.Fatalf("failed to escape crossing: %v, %v", e.Points, err)
	}
}

func TestSearchRouteLanesSharedTrunk(t *testing.T) {
	t.Parallel()
	g, e := laneReturn()
	branch := g.Connect(e.From, clearanceNode(g, 200, -190, 60, 60))
	branch.Points = geo.Route{e.Points[0], e.Points[1], {X: 40, Y: -160}, {X: 200, Y: -160}}
	branch.Label = &layoutgraph.Label{Text: "branch", Width: 40, Height: 20, Position: label.OutsideTopCenter}
	if moved, err := searchRouteLanes(t.Context(), g); err != nil || moved {
		t.Fatalf("split a labeled trunk: %v", err)
	}
	branch.Label = nil
	if moved, err := searchRouteLanes(t.Context(), g); err != nil || !moved || e.Points[1].X != branch.Points[1].X || e.Points[1].X <= 40 {
		t.Fatalf("failed to move shared trunk: %v, %v", branch.Points, err)
	}
}

func TestSearchRouteLanesPreservesClearance(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(*layoutgraph.Graph, *layoutgraph.Edge){
		"balanced channel": func(g *layoutgraph.Graph, e *layoutgraph.Edge) { clearanceNode(g, -180, 35, 60, 90) },
		"clear corner":     func(g *layoutgraph.Graph, e *layoutgraph.Edge) { clearanceNode(g, 75, 45, 120, 70) },
		"container boundary": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			clearanceNode(g, 100, -90, 240, 340).SetContainer(true)
		},
		"terminal trunk": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			g.Connect(e.From, e.To).Points = geo.Route{{X: 40, Y: 100}, {X: 40, Y: 220}}
		},
		"small saving": func(g *layoutgraph.Graph, e *layoutgraph.Edge) { e.Points[1].X, e.Points[2].X = 140, 140 },
		"large diamond": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			e.SourceArrowhead = "diamond"
			e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "12"}
			e.Points[1].X, e.Points[2].X = 75, 75
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, e := laneReturn()
			setup(g, e)
			before := e.Length()
			if moved, err := searchRouteLanes(t.Context(), g); err != nil || moved || e.Length() != before {
				t.Fatalf("unsafe move: %v, %v", e.Points, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g, _ := laneReturn()
	if moved, err := searchRouteLanes(ctx, g); !errors.Is(err, context.Canceled) || moved {
		t.Fatalf("canceled search returned %v, %v", moved, err)
	}
}

func TestSearchRouteLanesNoCrossingTrade(t *testing.T) {
	t.Parallel()
	g, e := clearanceGraph()
	// Two coincident branches make it tempting to replace their crossings
	// with a single new crossing on a different connection.
	for range 2 {
		g.Connect(e.From, e.To).Points = geo.Route{{X: -30, Y: 30}, {X: 100, Y: 30}}
	}
	g.Connect(e.From, e.To).Points = geo.Route{{X: 80, Y: 70}, {X: 240, Y: 70}}
	if moved, err := searchRouteLanes(t.Context(), g); err != nil || moved || e.Points[1].X != 40 {
		t.Fatalf("exchanged crossings: %v, %v", e.Points, err)
	}
}

func TestSearchRouteLanesMoveExistingCrossing(t *testing.T) {
	t.Parallel()
	g, e := clearanceGraph()
	// The full-height wire must cross the Z on one horizontal segment.
	// Moving that crossing to the other segment avoids the short wire.
	g.Connect(e.From, e.To).Points = geo.Route{{X: 100, Y: -30}, {X: 100, Y: 140}}
	g.Connect(e.From, e.To).Points = geo.Route{{X: -30, Y: 50}, {X: 100, Y: 50}}
	if moved, err := searchRouteLanes(t.Context(), g); err != nil || !moved || e.Points[1].X < 115 {
		t.Fatalf("failed to carry crossing past bend: %v, %v", e.Points, err)
	}
}

func TestSearchRouteLanesLeavesRoomForParallelWires(t *testing.T) {
	t.Parallel()
	g, e := laneReturn()
	u := clearanceNode(g, 178, 0, 60, 60)
	v := clearanceNode(g, 178, 130, 60, 60)
	w := g.Connect(u, v)
	w.Points = geo.Route{{X: 178, Y: 60}, {X: 178, Y: 130}}
	group := []routeRun{{runPart{e, 1}, 0, 40, 0, 160}}
	wires := []laneWire{{w, laneSegment(w, 0)}}
	if cut, _ := laneClearance(group, nil, wires, 162); cut >= 0 {
		t.Fatal("pushed long parallel runs within 16 pixels")
	}
	if cut, _ := laneClearance(group, nil, wires, 154); cut < 0 {
		t.Fatal("rejected a clear parallel lane")
	}
}
