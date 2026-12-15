package routing

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// randomRoutingGraph places size nodes on a coarse grid without overlaps and
// connects random pairs.
func randomRoutingGraph(random *rand.Rand, size int) *layoutgraph.Graph {
	graph := layoutgraph.NewGraph()
	used := map[[2]int]bool{}
	var nodes []*layoutgraph.Node
	for id := 1; len(nodes) < size; id++ {
		cell := [2]int{random.Intn(6), random.Intn(6)}
		if used[cell] {
			continue
		}
		used[cell] = true
		node := layoutgraph.NewNode(layoutgraph.EntityID(id), float64(8+random.Intn(3)*4), float64(8+random.Intn(3)*4))
		node.TopLeft = geo.NewPoint(float64(cell[0]*40), float64(cell[1]*40))
		graph.AddNode(node)
		nodes = append(nodes, node)
	}
	for range size + random.Intn(size) {
		a, b := nodes[random.Intn(len(nodes))], nodes[random.Intn(len(nodes))]
		if a != b {
			graph.Connect(a, b)
		}
	}
	return graph
}

func routedPoints(t *testing.T, graph *layoutgraph.Graph) [][]geo.Point {
	t.Helper()
	if err := RouteEdges(context.Background(), graph, nil); err != nil {
		t.Fatal(err)
	}
	routes := make([][]geo.Point, len(graph.Edges))
	for i, edge := range graph.Edges {
		for _, point := range edge.Points {
			routes[i] = append(routes[i], *point)
		}
	}
	return routes
}

// Routing calls hand their search scratch to the next call. Routing a set of
// graphs in two different orders (so every graph meets scratch left by
// graphs of other sizes) must give the same routes as routing each graph
// alone first.
func TestRouteSearchScratchReuseKeepsRoutes(t *testing.T) {
	const graphs = 8
	seeds := make([]int64, graphs)
	sizes := make([]int, graphs)
	random := rand.New(rand.NewSource(3))
	for i := range graphs {
		seeds[i] = random.Int63()
		sizes[i] = 2 + random.Intn(12)
	}
	build := func(i int) *layoutgraph.Graph {
		return randomRoutingGraph(rand.New(rand.NewSource(seeds[i])), sizes[i])
	}
	want := make([][][]geo.Point, graphs)
	for i := range graphs {
		want[i] = routedPoints(t, build(i))
	}
	for _, order := range [][]int{{7, 6, 5, 4, 3, 2, 1, 0}, {3, 0, 7, 1, 6, 2, 5, 4, 0, 3}} {
		for _, i := range order {
			got := routedPoints(t, build(i))
			if len(got) != len(want[i]) {
				t.Fatalf("graph %d: %d routes, want %d", i, len(got), len(want[i]))
			}
			for e := range got {
				if len(got[e]) != len(want[i][e]) {
					t.Fatalf("graph %d edge %d: %v, want %v", i, e, got[e], want[i][e])
				}
				for p := range got[e] {
					if got[e][p] != want[i][e][p] {
						t.Fatalf("graph %d edge %d: %v, want %v", i, e, got[e], want[i][e])
					}
				}
			}
		}
	}
}

// A released scratch holds no non-nil state pointers and an empty queue, so
// the next router's carved prefix equals a fresh allocation.
func TestRouteSearchScratchCleanAfterRelease(t *testing.T) {
	random := rand.New(rand.NewSource(11))
	for trial := range 20 {
		graph := randomRoutingGraph(random, 3+random.Intn(10))
		ovg, err := buildOVGFromGraphWithLimits(context.Background(), graph, nil, defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		router, err := newOVGEdgeRouter(context.Background(), Default, ovg, graph, nil, graph.Edges)
		if err != nil {
			t.Fatal(err)
		}
		for _, edge := range graph.Edges {
			if _, _, err := router.search(context.Background(), edge); err != nil {
				t.Fatal(err)
			}
			// entryNode records every push, including the states already
			// popped. Improving a state should decrease its key in place.
			seen := make(map[uint32]bool)
			for i, state := range router.scratch.queue.entryNode {
				if i > 0 && state>>1 == router.scratch.queue.entryNode[0]>>1 {
					t.Fatalf("trial %d: expanded the source twice", trial)
				}
				if seen[state] {
					t.Fatalf("trial %d: enqueued node %d, axis %d twice", trial, state>>1, state&1)
				}
				seen[state] = true
			}
		}
		scratch := router.scratch
		router.releaseSearchScratch()
		if scratch == nil {
			continue
		}
		for i, edge := range scratch.occupiedEdges[:cap(scratch.occupiedEdges)] {
			if edge != nil {
				t.Fatalf("trial %d: occupiedEdges[%d] not cleared", trial, i)
			}
		}
		for i, edge := range scratch.overlappingEdges[:cap(scratch.overlappingEdges)] {
			if edge != nil {
				t.Fatalf("trial %d: overlappingEdges[%d] not cleared", trial, i)
			}
		}
		if !scratch.queue.empty() || len(scratch.queue.heapIndex) != 0 || len(scratch.queue.entryNode) != 0 {
			t.Fatalf("trial %d: queue not reset", trial)
		}
		if router.states != nil || router.scratch != nil {
			t.Fatalf("trial %d: router still refers to released scratch", trial)
		}
	}
}

// Keep the first routes alive while other graphs reuse their OVG storage.
// None of the published points may refer to a recycled slab.
func TestRecycledOVGKeepsRoutePoints(t *testing.T) {
	route := func(seed int64, size int, recycle bool) *layoutgraph.Graph {
		g := randomRoutingGraph(rand.New(rand.NewSource(seed)), size)
		if _, err := RouteGraph(context.Background(), g, GraphRouteOptions{RecycleOVG: recycle}); err != nil {
			t.Fatal(err)
		}
		return g
	}
	want := route(31, 12, false)
	got := route(31, 12, true)
	for i := range 4 {
		route(int64(i), 4+i*3, true)
	}
	for i, edge := range want.Edges {
		points := got.Edges[i].Points
		if len(points) != len(edge.Points) {
			t.Fatalf("edge %d: got %d points, want %d", i, len(points), len(edge.Points))
		}
		for j, point := range edge.Points {
			if *points[j] != *point {
				t.Fatalf("edge %d point %d: got %v, want %v", i, j, *points[j], *point)
			}
		}
	}
}

func TestSlingshotMemosResetPerEdge(t *testing.T) {
	var router ovgEdgeRouter
	a, b := new(OVGNode), new(OVGNode)
	for i := range 2 {
		blocked := router.newFallibleRouteChecker(func(from, to *OVGNode) (bool, error) { return (from == a) == (i == 0), nil })
		crossings := router.newRouteCrossingCounter(func(from, to *OVGNode) (int, error) {
			if from == a {
				return i, nil
			}
			return i + 1, nil
		})
		for j, seg := range [][2]*OVGNode{{a, b}, {b, a}} {
			if got, err := blocked.check(seg[0], seg[1]); err != nil || got != (i == j) {
				t.Fatalf("edge %d direction %d: blocked %v (%v)", i, j, got, err)
			}
			if got, err := crossings.count(seg[0], seg[1]); err != nil || got != i+j {
				t.Fatalf("edge %d direction %d: crossings %d (%v)", i, j, got, err)
			}
		}
	}
}
