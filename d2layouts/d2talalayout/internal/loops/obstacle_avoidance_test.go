package loops

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestRouteAvoidingObstaclesRotatesAroundBlocker(t *testing.T) {
	g := layoutgraph.NewGraph()
	host := g.AddNode(layoutgraph.NewNode(1, 80, 80))
	host.TopLeft = geo.NewPoint(100, 140)
	blocker := g.AddNode(layoutgraph.NewNode(2, 120, 120))
	blocker.TopLeft = geo.NewPoint(80, 0) // 20px above host, blocks corner 0 (Left, Top)
	loop := g.Connect(host, host)
	loop.TargetArrowhead = layoutgraph.TriangleArrowhead
	loop.Label = &layoutgraph.Label{Text: "c", Width: 12, Height: 17}

	routed := RouteAvoidingObstacles(host, g.Nodes, nil)
	if len(routed) != 1 || len(routed[0].Points) < 2 {
		t.Fatalf("expected 1 routed loop, got %d", len(routed))
	}
	ob := geo.Box{TopLeft: blocker.TopLeft, Width: blocker.Width, Height: blocker.Height}
	for i := 1; i < len(routed[0].Points); i++ {
		if loopSegmentEntersBox(ob, routed[0].Points[i-1], routed[0].Points[i]) {
			t.Fatalf("routed loop still enters blocker box %+v: points=%v", ob, routed[0].Points)
		}
	}
	if host.LoopOffsets[geo.Bottom] == 0 && host.LoopOffsets[geo.Right] == 0 {
		t.Fatalf("expected refreshed LoopOffsets on rotated side, got %+v", host.LoopOffsets)
	}
}

func TestRouteAvoidingObstaclesKeepsDefaultWhenClear(t *testing.T) {
	g := layoutgraph.NewGraph()
	host := g.AddNode(layoutgraph.NewNode(1, 80, 80))
	host.TopLeft = geo.NewPoint(100, 200)
	far := g.AddNode(layoutgraph.NewNode(2, 80, 80))
	far.TopLeft = geo.NewPoint(500, 500)
	loop := g.Connect(host, host)
	loop.TargetArrowhead = layoutgraph.TriangleArrowhead

	routed := RouteAvoidingObstacles(host, g.Nodes, nil)
	if len(routed) != 1 || len(routed[0].Points) < 3 {
		t.Fatalf("expected routed loop, got %d", len(routed))
	}
	// Default corner 0 (Left, Top) goes left of host.TopLeft.X and above host.TopLeft.Y.
	foundTopLeft := false
	for _, pt := range routed[0].Points {
		if pt.X < host.TopLeft.X && pt.Y < host.TopLeft.Y {
			foundTopLeft = true
			break
		}
	}
	if !foundTopLeft {
		t.Fatalf("expected default top-left corner when clear, got points=%v", routed[0].Points)
	}
}

func TestRouteAvoidingObstaclesKeepsLabelOffShape(t *testing.T) {
	g := layoutgraph.NewGraph()
	host := g.AddNode(layoutgraph.NewNode(1, 80, 80))
	host.TopLeft = geo.NewPoint(100, 200)
	other := g.AddNode(layoutgraph.NewNode(2, 80, 80))
	other.TopLeft = geo.NewPoint(230, 260)
	loop := g.Connect(host, host)
	loop.TargetArrowhead = layoutgraph.TriangleArrowhead
	loop.Label = &layoutgraph.Label{Text: "retry", Width: 60, Height: 17}

	// An arrow passes at every corner but the one where the label has no room.
	RouteAvoidingObstacles(host, g.Nodes, func(loop *layoutgraph.Edge) int {
		if tl := loop.RenderedLabelTopLeft(); tl.X > 200 && tl.Y > 200 {
			return 0
		}
		return 2
	})
	label := geo.NewBox(loop.RenderedLabelTopLeft(), loop.Label.Width, loop.Label.Height)
	if label.Overlaps(geo.Box{TopLeft: other.TopLeft, Width: other.Width, Height: other.Height}) {
		t.Fatalf("the label at %s covers another shape", label.ToString())
	}
}

func TestRouteAvoidingObstaclesStaysInsideContainer(t *testing.T) {
	g := layoutgraph.NewGraph()
	container := g.AddNode(layoutgraph.NewNode(1, 260, 260))
	container.TopLeft = geo.NewPoint(0, 0)
	host := layoutgraph.NewNode(2, 80, 80)
	host.TopLeft = geo.NewPoint(10, 10) // Tight against container's top-left corner
	g.AddNewNodeToContainer(container, host)
	loop := g.Connect(host, host)
	loop.TargetArrowhead = layoutgraph.TriangleArrowhead

	routed := RouteAvoidingObstacles(host, g.Nodes, nil)
	if len(routed) != 1 || len(routed[0].Points) < 2 {
		t.Fatalf("expected 1 routed loop, got %d", len(routed))
	}
	for _, pt := range routed[0].Points {
		if pt.X < container.TopLeft.X || pt.X > container.TopLeft.X+container.Width ||
			pt.Y < container.TopLeft.Y || pt.Y > container.TopLeft.Y+container.Height {
			t.Fatalf("expected rotated loop to stay inside container [0..260, 0..260], got point %+v", pt)
		}
	}
}
