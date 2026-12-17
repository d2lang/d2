package engine

import (
	"context"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// A hub with six connections grows to space out their ports, of two shapes
// between the same two others, a cluster, the smaller grows to the size of
// the larger, and a run of steps is drawn at the height of its tallest,
// unless the layout runs under placement.KeepShapeSizes. Under it, a circle
// is still drawn as wide as it is tall.
func TestLayoutKeepsShapeSizesWhenTold(t *testing.T) {
	node := func(g *layoutgraph.Graph, id layoutgraph.EntityID, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, w, h)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	hub := func() *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		hub := node(g, 1, 60, 44)
		circle := node(g, 2, 50, 30)
		circle.SetShape(shape.CIRCLE_TYPE)
		g.Connect(hub, circle)
		for id := layoutgraph.EntityID(3); id < 8; id++ {
			g.Connect(hub, node(g, id, 60, 44))
		}
		return g
	}
	cluster := func() *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		a, b := node(g, 1, 60, 44), node(g, 2, 60, 44)
		for _, n := range []*layoutgraph.Node{node(g, 3, 90, 60), node(g, 4, 60, 44)} {
			g.Connect(a, n)
			g.Connect(n, b)
		}
		return g
	}
	steps := func() *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		var prev *layoutgraph.Node
		for i, h := range []float64{44, 60, 80} {
			n := node(g, layoutgraph.EntityID(i+1), 120, h)
			n.SetShape(shape.STEP_TYPE)
			if prev != nil {
				g.Connect(prev, n)
			}
			prev = n
		}
		return g
	}
	sizes := func(ctx context.Context, g *layoutgraph.Graph) map[layoutgraph.EntityID][2]float64 {
		t.Helper()
		g, err := Layout(ctx, g, LayoutOptions{Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[layoutgraph.EntityID][2]float64, len(g.Nodes))
		for _, n := range g.Nodes {
			got[n.ID] = [2]float64{n.Width, n.Height}
		}
		return got
	}
	if grown := sizes(t.Context(), hub())[1]; grown[0] <= 60 && grown[1] <= 44 {
		t.Fatalf("the hub is %vx%v without placement.KeepShapeSizes, so the test checks nothing", grown[0], grown[1])
	}
	if grown := sizes(t.Context(), cluster())[4]; grown != [2]float64{90, 60} {
		t.Fatalf("the smaller shape of the cluster is %vx%v without placement.KeepShapeSizes, so the test checks nothing", grown[0], grown[1])
	}
	if grown := sizes(t.Context(), steps())[1]; grown != [2]float64{120, 80} {
		t.Fatalf("the shortest step is %vx%v without placement.KeepShapeSizes, so the test checks nothing", grown[0], grown[1])
	}
	keep := placement.KeepShapeSizes(t.Context())
	for name, tc := range map[string]struct {
		graph func() *layoutgraph.Graph
		want  map[layoutgraph.EntityID][2]float64
	}{
		"hub":     {hub, map[layoutgraph.EntityID][2]float64{1: {60, 44}, 2: {50, 50}}},
		"cluster": {cluster, map[layoutgraph.EntityID][2]float64{3: {90, 60}, 4: {60, 44}}},
		"steps":   {steps, map[layoutgraph.EntityID][2]float64{1: {120, 44}, 2: {120, 60}, 3: {120, 80}}},
	} {
		want := tc.want
		got := sizes(keep, tc.graph())
		for id, size := range want {
			if got[id] != size {
				t.Errorf("%s: shape %d is %vx%v under placement.KeepShapeSizes, want %vx%v", name, id, got[id][0], got[id][1], size[0], size[1])
			}
		}
	}
}

// The nested placement grows a leaf to give the five arrows that come into it
// from two containers room on its face, unless the layout runs under
// placement.KeepShapeSizes.
func TestNestedPlacementKeepsShapeSizesWhenTold(t *testing.T) {
	height := func(ctx context.Context) float64 {
		t.Helper()
		g := layoutgraph.NewGraph()
		g.IsRootHierarchy = true
		g.Directions[nil] = geo.Left
		order := make(map[layoutgraph.EntityID]int)
		add := func(parent *layoutgraph.Node, w, h float64) *layoutgraph.Node {
			id := layoutgraph.EntityID(len(order) + 1)
			order[id] = len(order)
			n := layoutgraph.NewNode(id, w, h)
			n.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(parent, n)
			return n
		}
		connect := func(from, to *layoutgraph.Node) {
			g.Connect(from, to).TargetArrowhead = layoutgraph.TriangleArrowhead
		}
		c0, c1 := add(nil, 300, 200), add(nil, 300, 200)
		a, b := add(c0, 60, 44), add(c1, 76, 44)
		connect(add(c0, 60, 44), a)
		connect(add(c1, 60, 44), add(c1, 60, 44))
		leaf := add(nil, 61, 44)
		for range 4 {
			connect(b, leaf)
		}
		connect(a, leaf)
		i := slices.Index(g.Nodes, leaf)
		candidate, _, err := NestedHierarchyCandidate(ctx, g, order, true)
		if err != nil || candidate == g {
			t.Fatalf("no nested candidate (%v)", err)
		}
		return candidate.Nodes[i].Height
	}
	if h := height(t.Context()); h <= 44 {
		t.Fatalf("the leaf is %v tall without placement.KeepShapeSizes, so the test checks nothing", h)
	}
	if h := height(placement.KeepShapeSizes(t.Context())); h != 44 {
		t.Errorf("the leaf is %v tall under placement.KeepShapeSizes, want 44", h)
	}
}
