package placement

import (
	"context"
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func sightlineMesh() *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	for i := range 8 {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 80, 64)
		n.TopLeft = geo.NewPoint(float64(i%4)*300, float64(i/4)*500)
		g.AddNewNodeToContainer(nil, n)
	}
	for i, p := range [][2]int{{0, 1}, {1, 2}, {2, 3}, {3, 0}, {0, 4}, {1, 5}, {2, 6}, {3, 7}, {4, 5}, {5, 6}, {6, 7}, {7, 4}} {
		e := g.Connect(g.Nodes[p[0]], g.Nodes[p[1]])
		e.ID = layoutgraph.EntityID(9 + i)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Points = []*geo.Point{e.From.Center(), e.To.Center()}
	}
	return g
}

func TestSightlinesDeterministicMesh(t *testing.T) {
	a, b := sightlineMesh(), sightlineMesh()
	for _, g := range []*layoutgraph.Graph{a, b} {
		ok, err := PlaceSightlines(t.Context(), g)
		if err != nil || !ok {
			t.Fatalf("expected a clear mesh, got %v, %v", ok, err)
		}
		for _, n := range g.Nodes {
			if n.Graph != g {
				t.Fatal("temporary subgraph retained node ownership")
			}
		}
		for _, e := range g.Edges {
			if len(e.Points) != 2 {
				t.Fatal("expected a direct link")
			}
			for _, n := range g.Nodes {
				if n == e.From || n == e.To {
					continue
				}
				l := meshLink{p: *e.Points[0], q: *e.Points[1]}
				if l.blocked(meshBox{n.Center().X, n.Center().Y, n.Width / 2, n.Height / 2}, 16) {
					t.Fatalf("edge %d obstructed by %d", e.ID, n.ID)
				}
			}
		}
	}
	for i, e := range a.Edges {
		if !reflect.DeepEqual(e.Points, b.Edges[i].Points) {
			t.Fatal("route changed on repeat")
		}
	}
}

func TestSightlinesRejectCrowdingAndNearMisses(t *testing.T) {
	a := meshBox{0, 0, 20, 110}
	b := meshBox{104, 165, 130, 35}
	p, q := a.port(b, 84, 84), b.port(a, 84, -84)
	if a.accepts(p, q, math.Hypot(p.X-q.X, p.Y-q.Y)) {
		t.Fatal("outer lane enters its own source")
	}
	wide := meshBox{0, 0, 300, 60}
	r := wide.port(meshBox{500, 101, 30, 30}, 0, 0)
	if r.X > 270 {
		t.Fatal("wide port violates the 5% inset")
	}
	horizontal := meshLink{a: 0, b: 1, p: geo.Point{}, q: geo.Point{X: 100}}
	for _, other := range []meshLink{
		{a: 2, b: 3, p: geo.Point{X: 10, Y: 4}, q: geo.Point{X: 140, Y: 4}},
		{a: 2, b: 3, p: geo.Point{Y: -3}, q: geo.Point{X: 100, Y: 3}},
		{a: 0, b: 3, p: geo.Point{X: 50, Y: -30}, q: geo.Point{X: 50, Y: 30}},
	} {
		if horizontal.clearOf(&other) {
			t.Fatalf("accepted crowded or ambiguous segment %+v", other)
		}
	}
}

func TestSightlinesParallelLanesKeepTheirDirection(t *testing.T) {
	g := sightlineMesh()
	g.Connect(g.Nodes[1], g.Nodes[0])
	m := newMesh(g)
	m.apply(g)
	a, b := g.Edges[0], g.Edges[len(g.Edges)-1]
	if a.Points[0].X >= a.Points[1].X || b.Points[0].X <= b.Points[1].X || math.Abs(a.Points[0].Y-b.Points[1].Y) != meshLaneGap {
		t.Fatal("opposing connections must occupy distinct lanes")
	}
	g.Connect(g.Nodes[0], g.Nodes[1])
	if newMesh(g) != nil {
		t.Fatal("bundle too wide for either face")
	}
}

func TestSightlinesCancelAndSkipSparseComponents(t *testing.T) {
	g := sightlineMesh()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := newMesh(g).search(ctx, 0, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v instead of cancellation", err)
	}
	g = layoutgraph.NewGraph()
	for i := range 8 {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 80, 64)
		n.TopLeft = geo.NewPoint(float64(i)*180, 0)
		g.AddNewNodeToContainer(nil, n)
		if i > 0 {
			e := g.Connect(g.Nodes[i-1], n)
			e.ID = layoutgraph.EntityID(i + 10)
		}
	}
	for i := range 2 {
		e := g.Connect(g.Nodes[0], g.Nodes[1])
		e.ID = layoutgraph.EntityID(30 + i)
	}
	if changed, err := PlaceSightlines(t.Context(), g); changed || err != nil {
		t.Fatalf("parallel links should not qualify a chain: %v,%v", changed, err)
	}
}

func TestSightlinesConcurrentTrials(t *testing.T) {
	// Run the same mesh serially, in reverse trial order and with concurrent workers.
	serial := sightlineMesh()
	if ok, err := PlaceSightlines(t.Context(), serial); err != nil || !ok {
		t.Fatalf("serial layout = %v, %v", ok, err)
	}
	for _, concurrent := range []bool{false, true} {
		g := sightlineMesh()
		count := 0
		ok, err := PlaceSightlinesWithMaxArea(t.Context(), g, 0, func(n int, run func(int)) bool {
			count = n
			var wg sync.WaitGroup
			for i := n - 1; i >= 0; i-- {
				if concurrent {
					wg.Go(func() { run(i) })
				} else {
					run(i)
				}
			}
			wg.Wait()
			return true
		})
		if count != 8 || err != nil || !ok {
			t.Fatalf("ran %d trials, layout = %v, %v", count, ok, err)
		}
		for i, n := range g.Nodes {
			if !reflect.DeepEqual(n.Box, serial.Nodes[i].Box) {
				t.Fatalf("node %d moved with concurrent = %v", i, concurrent)
			}
		}
		for i, e := range g.Edges {
			if !reflect.DeepEqual(e.Points, serial.Edges[i].Points) {
				t.Fatalf("edge %d changed with concurrent = %v", i, concurrent)
			}
		}
	}
}

func TestSightlinesCanceledTrials(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := newMesh(sightlineMesh()).search(ctx, 0, func(n int, run func(int)) bool {
		cancel()
		for i := range n {
			run(i)
		}
		return true
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation returned %v", err)
	}
}

// The search compares sums of these costs, so one different bit can lead to
// another drawing. A fused multiply-add on arm64 used to change them.
func TestSightlinesCostSameOnEveryMachine(t *testing.T) {
	e := &layoutgraph.Edge{TargetArrowhead: layoutgraph.TriangleArrowhead}
	for _, tc := range []struct {
		at              [6]float64
		footprint, cost float64
	}{
		{[6]float64{480, 0, 40, 80, 320, 460}, 15.187600000000002, 47.786243975244744},
		{[6]float64{200, 140, 360, 120, 200, 340}, 4.879200000000001, 22.431274621156902},
		{[6]float64{100, 120, 540, 580, 240, 340}, 15.187600000000002, 139.01320408737132},
	} {
		m := &sightMesh{
			links:    []meshLink{{a: 0, b: 1, edges: []*layoutgraph.Edge{e}}, {a: 1, b: 2, edges: []*layoutgraph.Edge{e}}},
			incident: [][]int{{0}, {0, 1}, {1}},
		}
		for i := range 3 {
			m.boxes = append(m.boxes, meshBox{tc.at[2*i], tc.at[2*i+1], 40, 33})
		}
		for i := range m.links {
			m.update(i)
		}
		if f, c := m.footprint(), m.localCost(1, .7); f != tc.footprint || c != tc.cost {
			t.Errorf("%v: got %v, %v, want %v, %v", tc.at, f, c, tc.footprint, tc.cost)
		}
	}
}
