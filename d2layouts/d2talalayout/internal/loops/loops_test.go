package loops

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestEdgesInOrderPreservesEqualLabelOrder(t *testing.T) {
	node := layoutgraph.NewNode(1, 10, 10)
	newLabeledEdge := func(width, height float64) *layoutgraph.Edge {
		edge := layoutgraph.NewEdge(node, node)
		edge.Label = &layoutgraph.Label{Width: width, Height: height}
		return edge
	}

	firstEqual := newLabeledEdge(10, 10)
	larger := newLabeledEdge(20, 10)
	secondEqual := newLabeledEdge(20, 5)
	smaller := newLabeledEdge(5, 10)
	input := []*layoutgraph.Edge{firstEqual, larger, secondEqual, smaller}

	got := edgesInOrder(input)
	want := []*layoutgraph.Edge{smaller, firstEqual, secondEqual, larger}
	if !slices.Equal(got, want) {
		t.Fatalf("edge order = %v; want %v", got, want)
	}
	if !slices.Equal(input, []*layoutgraph.Edge{firstEqual, larger, secondEqual, smaller}) {
		t.Fatal("edgesInOrder mutated its input")
	}
}

func TestEdgesInOrderPreservesOneSidedArrowOrder(t *testing.T) {
	node := layoutgraph.NewNode(1, 10, 10)
	targetOnly := layoutgraph.NewEdge(node, node)
	targetOnly.TargetArrowhead = layoutgraph.TriangleArrowhead
	sourceOnly := layoutgraph.NewEdge(node, node)
	sourceOnly.SourceArrowhead = layoutgraph.TriangleArrowhead
	plain := layoutgraph.NewEdge(node, node)

	got := edgesInOrder([]*layoutgraph.Edge{targetOnly, plain, sourceOnly})
	want := []*layoutgraph.Edge{targetOnly, sourceOnly, plain}
	if !slices.Equal(got, want) {
		t.Fatalf("edge order = %v; want %v", got, want)
	}
}

func TestEdgesInOrderPreservesNaNLabelTie(t *testing.T) {
	node := layoutgraph.NewNode(1, 10, 10)
	nonFinite := layoutgraph.NewEdge(node, node)
	nonFinite.Label = &layoutgraph.Label{Width: math.NaN(), Height: 10}
	finite := layoutgraph.NewEdge(node, node)
	finite.Label = &layoutgraph.Label{Width: 10, Height: 10}

	got := edgesInOrder([]*layoutgraph.Edge{nonFinite, finite})
	if got[0] != nonFinite || got[1] != finite {
		t.Fatal("NaN label area no longer remains equivalent to a finite area")
	}
}

func TestUpdateOffsetsAfterLastLoopIsReconnected(t *testing.T) {
	g := layoutgraph.NewGraph()
	host := g.AddNode(layoutgraph.NewNode(1, 100, 70))
	other := g.AddNode(layoutgraph.NewNode(2, 80, 60))
	loop := g.Connect(host, host)
	UpdateOffsets(host)
	if len(host.LoopOffsets) == 0 || host.TopLeft != nil {
		t.Fatalf("before reconnect: offsets %v, position %v", host.LoopOffsets, host.TopLeft)
	}
	loop.Reconnect(other, true)
	loop.Points = []*geo.Point{geo.NewPoint(5, 8), geo.NewPoint(55, 8)}
	UpdateOffsets(host)
	if len(host.LoopOffsets) != 0 || host.TopLeft != nil || len(loop.Points) != 2 {
		t.Fatalf("after reconnect: offsets %v, position %v, route %v", host.LoopOffsets, host.TopLeft, loop.Points)
	}
}

func TestGridLoopPreservesOccupiedCorners(t *testing.T) {
	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 100, 60)
	n.GridCell = true
	n.TopLeft = geo.NewPoint(100, 100)
	g.AddNewNodeToContainer(nil, n)
	loop := func(id int) *layoutgraph.Edge {
		e := g.Connect(n, n)
		e.ID = layoutgraph.EntityID(id)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		return e
	}
	frozen := loop(1)
	Route(n)
	var keep []geo.Point
	for _, p := range frozen.Points {
		keep = append(keep, *p)
	}
	moving := make(map[*layoutgraph.Edge]struct{})
	for i := 2; i <= 5; i++ {
		moving[loop(i)] = struct{}{}
	}
	routed := RouteSelected(n, moving)
	if len(routed) != 4 || len(frozen.Points) != len(keep) {
		t.Fatal("unexpected number of routed loops or retained bends")
	}
	for i, p := range keep {
		if p != *frozen.Points[i] {
			t.Fatal("routing selected loops moved a frozen loop")
		}
	}
	corners := map[geo.Point]bool{keep[2]: true}
	ports := map[geo.Point]bool{keep[0]: true}
	for _, e := range routed {
		if len(e.Points) != 5 || corners[*e.Points[2]] {
			t.Fatalf("lost a loop or duplicated an outside bend: %v", e.Points)
		}
		corners[*e.Points[2]] = true
		ports[*e.Points[0]] = true
	}
	if len(ports) != 4 {
		t.Fatalf("only %d of four corners used", len(ports))
	}
}
