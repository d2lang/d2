package labeling

import (
	"math/rand"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Compare to a fresh scan after every append, including the first and
// last entries of partial blocks and routes crossing from a distant block.
func TestGridLabelIndex(t *testing.T) {
	g := layoutgraph.NewGraph()
	rng := rand.New(rand.NewSource(18))
	point := func(row int) *geo.Point { return geo.NewPoint(float64(rng.Intn(500)), float64(row*50+rng.Intn(40))) }
	for i := 0; i < 5*labelBlockSize+3; i++ {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 32, 20)
		n.TopLeft = point(i)
		g.AddNodeUnchecked(n)
		if i == 0 {
			continue
		}
		e := g.Connect(g.Nodes[i-1], n)
		e.Points = []*geo.Point{point(i - 1), point(i)}
		if i%51 == 0 {
			e.Points = append(e.Points, point(i-49))
		}
		e.Label = &layoutgraph.Label{Width: 53, Height: 22}
	}
	guard, err := newLabelPlacementWorkGuard(t.Context(), "grid", maxLabelPlacementWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	all := edgeLabelObstacles{nodes: g.Nodes, labels: g.Nodes[: labelBlockSize-1 : labelBlockSize-1], edges: g.Edges}
	idx, err := newGridLabelIndex(g, all.labels, guard)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range g.Edges {
		n := g.Nodes[rng.Intn(len(g.Nodes))]
		idx.labels.addNode(n)
		all.labels = append(all.labels, n)
		w, got, err := all.nearRoute(e, idx, guard)
		if err != nil {
			t.Fatal(err)
		}
		ref, want, err := all.nearRoute(e, nil, guard)
		if err != nil {
			t.Fatal(err)
		}
		if w != ref || !slices.Equal(got.nodes, want.nodes) || !slices.Equal(got.labels, want.labels) ||
			!slices.Equal(got.edges, want.edges) || !slices.Equal(got.otherEdges, want.otherEdges) {
			t.Fatal("block pruning changed route candidates or their order")
		}
	}
	guard.limit = guard.used
	if _, err := newGridLabelIndex(g, nil, guard); err == nil {
		t.Fatal("built index after exhausting budget")
	}
	if _, _, err := all.nearRoute(g.Edges[0], idx, guard); err == nil {
		t.Fatal("queried index after exhausting budget")
	}
}

func TestGridLabelPlacementRetriesOutsideWindow(t *testing.T) {
	g := layoutgraph.NewGraph()
	for i := 0; i < labelBlockSize+1; i++ {
		y := float64(300 * i)
		a, b := layoutgraph.NewNode(layoutgraph.EntityID(2*i+1), 40, 40), layoutgraph.NewNode(layoutgraph.EntityID(2*i+2), 40, 40)
		a.GridCell, b.GridCell = true, true
		a.TopLeft, b.TopLeft = geo.NewPoint(0, y), geo.NewPoint(360, y)
		g.AddNodeUnchecked(a)
		g.AddNodeUnchecked(b)
		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(40, y+20), geo.NewPoint(360, y+20)}
		e.Label = &layoutgraph.Label{Text: "sync", Width: 40, Height: 20, Position: label.UnlockedTop}
		e.LabelPercentage = .35
	}
	// Force every candidate on this edge to escape the ordinary window.
	e := g.Edges[0]
	e.Label.PadY = 96
	guard, err := newLabelPlacementWorkGuard(t.Context(), "grid", maxLabelPlacementWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := newGridLabelIndex(g, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	hint := locationOf(e)
	if _, err := findBestEdgeLabelPosition(e, g, nil, nil, nil, nil, idx, guard); err != errOutsideGridWindow {
		t.Fatalf("expected a wider search, got %v", err)
	}
	hint.apply(e)
	want, err := findBestEdgeLabelPosition(e, g, nil, nil, nil, nil, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	hint.apply(e)
	if err := placeMovableEdgeLabels(g, g.Edges, nil, nil, nil, guard, nil); err != nil {
		t.Fatal(err)
	}
	if got := locationOf(e); got != want.edgeLabelLocation {
		t.Fatalf("retried position %+v, want %+v", got, want.edgeLabelLocation)
	}
}

// Include faces exactly on tile boundaries, negative coordinates,
// multi-tile segments and a growing set of captions in shuffled order.
func TestGridLabelIndexShuffled(t *testing.T) {
	rng := rand.New(rand.NewSource(5103))
	g := layoutgraph.NewGraph()
	const count = 512
	for _, i := range rng.Perm(count) {
		w, h := float64(1+rng.Intn(225)), float64(1+rng.Intn(100))
		if i%37 == 0 {
			w = 2048
		}
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), w, h)
		n.TopLeft = geo.NewPoint(float64(i%32-16)*128, float64(i/32-8)*128)
		g.AddNodeUnchecked(n)
	}
	for i, n := range g.Nodes {
		e := g.Connect(n, g.Nodes[(i+1)%count])
		a := n.TopLeft.Copy()
		b := a.Copy()
		b.X += 128
		if i%7 == 0 {
			b.X -= 2048
		}
		e.Points = geo.Route{a, b, geo.NewPoint(b.X, b.Y-128)}
		e.Label = &layoutgraph.Label{Width: 120, Height: 32}
	}
	guard, err := newLabelPlacementWorkGuard(t.Context(), "grid", maxLabelPlacementWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	all := edgeLabelObstacles{nodes: g.Nodes, edges: g.Edges}
	idx, err := newGridLabelIndex(g, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range g.Edges {
		n := g.Nodes[rng.Intn(count)]
		if i == count-8 {
			// The 32-bit coordinate fallback must include all existing items.
			n = layoutgraph.NewNode(count+1, 1<<38, 64)
			n.TopLeft = geo.NewPoint(-1<<37, 0)
		}
		idx.labels.addNode(n)
		all.labels = append(all.labels, n)
		_, got, err := all.nearRoute(e, idx, guard)
		if err != nil {
			t.Fatal(err)
		}
		_, want, err := all.nearRoute(e, nil, guard)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.nodes, want.nodes) || !slices.Equal(got.edges, want.edges) ||
			!slices.Equal(got.labels, want.labels) || !slices.Equal(got.otherEdges, want.otherEdges) {
			t.Fatalf("candidate or order changed at edge %d", i)
		}
	}
}

// A wide marker can reach the caption's search window even if its
// centerline is outside the window. Include it in both placement paths.
func TestGridLabelMarkerIndex(t *testing.T) {
	g := layoutgraph.NewGraph()
	a, b := layoutgraph.NewNode(1, 40, 40), layoutgraph.NewNode(2, 40, 40)
	a.GridCell, b.GridCell = true, true
	a.TopLeft, b.TopLeft = geo.NewPoint(-40, -20), geo.NewPoint(120, -20)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)
	owner := g.Connect(a, b)
	owner.Points = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(120, 0)}
	owner.Label = &layoutgraph.Label{Width: 46, Height: 12}
	owner.TargetArrowhead = layoutgraph.TriangleArrowhead
	// The search window ends at y=32. Only the marker reaches inside.
	for i := range 4 * labelBlockSize {
		e := g.Connect(a, b)
		y := float64(40 + 300*i)
		e.Points = []*geo.Point{geo.NewPoint(0, y), geo.NewPoint(88, y)}
		e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "12"}
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	guard, err := newLabelPlacementWorkGuard(t.Context(), "grid", maxLabelPlacementWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	index, err := newGridLabelIndex(g, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	all := edgeLabelObstacles{edges: g.Edges, nodes: g.Nodes}
	if err := all.excludeOwner(owner, guard); err != nil {
		t.Fatal(err)
	}
	for _, idx := range []*gridLabelIndex{nil, index} {
		_, near, err := all.nearRoute(owner, idx, guard)
		if err != nil {
			t.Fatal(err)
		}
		if len(near.markers) != 2 || !slices.Equal(near.markers, all.markers[:2]) || !slices.Equal(near.otherEdges, g.Edges[1:2]) {
			t.Fatalf("missing or extraneous markers: %v", near.markers)
		}
	}
}

func TestGridCaptionLaneClearance(t *testing.T) {
	g := layoutgraph.NewGraph()
	a, b := g.AddNode(layoutgraph.NewNode(1, 80, 80)), g.AddNode(layoutgraph.NewNode(2, 80, 80))
	e, other := g.Connect(a, b), g.Connect(b, a)
	e.Points = []*geo.Point{geo.NewPoint(80, 40), geo.NewPoint(200, 40), geo.NewPoint(200, 170)}
	guard, err := newLabelPlacementWorkGuard(t.Context(), "detour", maxLabelPlacementWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		a, b  geo.Point
		clear bool
	}{
		{geo.Point{X: 180, Y: 40}, geo.Point{X: 110, Y: 40}, false},
		{geo.Point{X: 130, Y: 55}, geo.Point{X: 210, Y: 55}, false},
		{geo.Point{X: 130, Y: 56}, geo.Point{X: 210, Y: 56}, true},
		{geo.Point{X: 190, Y: 110}, geo.Point{X: 190, Y: 60}, false},
		{geo.Point{X: 200, Y: 180}, geo.Point{X: 200, Y: 270}, true},
		{geo.Point{X: 150, Y: 10}, geo.Point{X: 150, Y: 80}, true},
	} {
		other.Points = []*geo.Point{&tc.a, &tc.b}
		if ok, err := guard.freeGridLane(g, e); err != nil || ok != tc.clear {
			t.Errorf("lane beside %v to %v: clear=%t, err=%v", tc.a, tc.b, ok, err)
		}
	}
	guard.limit = guard.used
	if ok, err := guard.freeGridLane(g, e); ok || err == nil {
		t.Error("accepted an unchecked detour")
	}
}
