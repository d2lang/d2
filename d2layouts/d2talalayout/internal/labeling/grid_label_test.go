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
		nextLabelBlock(&idx.labels, len(all.labels)).IncludeBox(n.Box)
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
