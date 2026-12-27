package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/lib/geo"
)

func TestFinishSpacingPreservesSeed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	_, in := directionTestInput(t, "a -> b")
	g, err := engine.CloneForPlacement(ctx, in.graph)
	if err != nil {
		t.Fatal(err)
	}
	e := g.Edges[0]
	a, b := e.From, e.To
	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(a.Width+240, 0)
	e.Points = geo.Route{geo.NewPoint(a.Width, a.Height/2), geo.NewPoint(b.TopLeft.X, a.Height/2)}
	best, err := evaluateSeedResult(ctx, in, g)
	if err != nil {
		t.Fatal(err)
	}
	best.seed = 17
	got, err := finishSpacing(ctx, in, best, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.graph == g || got.score.area >= best.score.area || got.seed != best.seed {
		t.Fatal("expected a more compact copy of the winning seed")
	}
	if b.TopLeft.X != a.Width+240 || e.TargetPort().X != b.TopLeft.X {
		t.Fatal("modified the original result")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := finishSpacing(canceled, in, best, nil); !errors.Is(err, context.Canceled) || got.graph != g {
		t.Fatalf("canceled refinement replaced a completed result or lost cancellation: %v", err)
	}
}

func TestFinishSpacingRequiresCompleteStaticLayout(t *testing.T) {
	t.Parallel()
	if !canFinishSpacing(&d2graph.Graph{}) {
		t.Fatal("unexpectedly skipped a complete drawing")
	}
	for _, g := range []*d2graph.Graph{
		{IsPartialLayout: true}, {RootLevel: 1}, {Parent: &d2graph.Graph{}},
		{Steps: []*d2graph.Graph{{}}}, {Scenarios: []*d2graph.Graph{{}}},
	} {
		if canFinishSpacing(g) {
			t.Fatal("unsafe refinement of a partial or related board")
		}
	}
}

// Marks and notes are placed on the finished drawing.
func TestFinishSpacingIgnoresAnnotations(t *testing.T) {
	for _, source := range []string{"a -> b\na.annotation: note", "a -> b\n(a -> b)[0].annotation: note"} {
		g, _ := directionTestInput(t, source)
		if !canFinishSpacing(g) {
			t.Fatalf("%q: an annotation stops the finishing passes", source)
		}
	}
}

// A container with layout: hierarchical {orthogonal: false} redraws only its own
// connections after the finishing passes, so it does not stop them.
func TestFinishSpacingRunsAroundNonOrthogonalScopes(t *testing.T) {
	g, _ := directionTestInput(t, "a -> box.x\nbox: {\n  layout: hierarchical {orthogonal: false}\n  x -> y\n}")
	if !canFinishSpacing(g) {
		t.Fatal("a container with the option stops the finishing passes for the whole drawing")
	}
}

func TestFinishSpacingLeavesSpaceForWideMarkers(t *testing.T) {
	t.Parallel()
	_, in := directionTestInput(t, "a -> b: {style.stroke-width: 15; target-arrowhead.shape: diamond}\nc -> d")
	g, err := engine.CloneForPlacement(t.Context(), in.graph)
	if err != nil {
		t.Fatal(err)
	}
	p, q := g.Edges[0], g.Edges[1]
	for i, n := range g.Nodes {
		n.TopLeft = geo.NewPoint([]float64{200, 460, 0, 640}[i], float64(i/2)*120)
		n.Width = 40
		n.Height = 40
	}
	p.Points = geo.Route{{X: 240, Y: 20}, {X: 460, Y: 20}}
	q.Points = geo.Route{{X: 40, Y: 140}, {X: 640, Y: 140}}
	// The large diamond projects well beyond its
	// shaft and the normal clearance between parallel lanes.
	if !hasWideMarkers(p) || hasWideMarkers(q) {
		t.Fatal("failed to distinguish large and standard markers")
	}
	best, err := evaluateSeedResult(t.Context(), in, g)
	if err != nil {
		t.Fatal(err)
	}
	got, err := finishSpacing(t.Context(), in, best, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.graph.Edges[1].SourcePort().Y-got.graph.Edges[0].TargetPort().Y < 80 {
		t.Fatal("pulled a parallel line into a wide marker")
	}
}

// A straight vertical route would pull the upper-left corner of a child
// through a circle, even though the rectangular insets would still be 40 px.
func TestFinishSpacingPreservesCircularFrame(t *testing.T) {
	t.Parallel()
	_, in := directionTestInput(t, "outer: {shape: circle; a}\nother: {b}\nouter.a -> other")
	ctx := t.Context()
	g, err := engine.CloneForPlacement(ctx, in.graph)
	if err != nil {
		t.Fatal(err)
	}
	e := g.Edges[0]
	a, b := e.From, e.To
	outer := a.Container
	for _, n := range g.Nodes {
		n.TopLeft = geo.NewPoint(70, 650)
		n.Width, n.Height = 48, 40
	}
	outer.TopLeft = geo.NewPoint(0, 0)
	outer.Width, outer.Height = 500, 500
	a.TopLeft = geo.NewPoint(100, 100)
	a.Width, a.Height = 60, 60
	b.TopLeft = geo.NewPoint(0, 600)
	b.Width, b.Height = 140, 160
	e.Points = geo.Route{{X: 130, Y: 160}, {X: 130, Y: 350}, {X: 70, Y: 350}, {X: 70, Y: 600}}
	best, err := evaluateSeedResult(ctx, in, g)
	if err != nil {
		t.Fatal(err)
	}
	got, err := finishSpacing(ctx, in, best, nil)
	if err != nil {
		t.Fatal(err)
	}
	child := got.graph.Edges[0].From
	if child.TopLeft.X-child.Container.TopLeft.X != 100 {
		t.Fatal("moved a child outside the circular frame")
	}
}
