package routing

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridDetourApproach(t *testing.T) {
	g := linkedGridPanels()
	e := g.Edges[0]
	e.SourceArrowhead = layoutgraph.TriangleArrowhead
	// Center, port, three bends, port, center. The vertical run crosses
	// the last horizontal run only eight pixels short of the destination.
	nodes := []*OVGNode{}
	for _, p := range []geo.Point{{X: 378, Y: 22}, {X: 425, Y: 33}, {X: 433, Y: 33}, {X: 433, Y: 410}, {X: 464, Y: 410}, {X: 464, Y: 308}, {X: 425, Y: 308}, {X: 378, Y: 308}} {
		nodes = append(nodes, NewOVGNode(&p))
	}
	if !tightGridEnd(e, e.TargetArrowhead, e.To, nodes, len(nodes)-2, -1) {
		t.Fatal("loop removal will put a bend in the marker")
	}
	slices.Reverse(nodes)
	if !tightGridEnd(e, e.SourceArrowhead, e.From, nodes, 1, 1) {
		t.Fatal("missing source marker clearance on the reverse route")
	}
}

func TestGridDetourDiagonalMarker(t *testing.T) {
	g := linkedGridPanels()
	e := g.Edges[0]
	e.SourceArrowhead = layoutgraph.TriangleArrowhead
	e.From.TopLeft = geo.NewPoint(1427, 357)
	e.From.Width, e.From.Height = 92, 44
	e.To.TopLeft = geo.NewPoint(1179, 60)
	e.To.Width, e.To.Height = 144, 44
	a, b := geo.NewPoint(1496, 357), geo.NewPoint(1323, 93)
	worker := layoutgraph.NewNode(1000, 84, 44)
	worker.TopLeft = geo.NewPoint(1333, 60)
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	nodes := layoutgraph.Nodes{e.From, e.To, worker}
	if worker.PassesThroughCoords(a.X, a.Y, b.X, b.Y) {
		t.Fatal("fixture must leave the centerline clear")
	}
	for _, want := range []bool{false, true} {
		got, err := gridLineMarkersClear(e, a, b, nodes, guard)
		if err != nil || got != want {
			t.Fatalf("worker at %v: clear=%v err=%v", worker.TopLeft, got, err)
		}
		worker.TopLeft.X += 10
	}
}

func TestGridDetourWork(t *testing.T) {
	for _, mode := range []string{"clear", "exhausted", "canceled", "pinned"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			g := linkedGridPanels()
			e := g.Edges[0]
			ovg, err := buildOVGFromGraph(ctx, g, nil)
			if err != nil {
				t.Fatal(err)
			}
			r, err := newOVGEdgeRouter(ctx, Default, ovg, g, nil, g.Edges)
			if err != nil {
				t.Fatal(err)
			}
			defer r.releaseSearchScratch()
			var want error
			switch mode {
			case "exhausted":
				r.work.limit = r.work.used + uint64(len(g.Nodes)) + 1
				want = errRouteSearchWorkLimit
			case "canceled":
				cancel()
				want = context.Canceled
			case "pinned":
				e.KeepExplicit = true
			}
			path, err := r.gridDetour(e, nil, true, nil)
			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			if mode == "clear" {
				if len(path) < 4 || path[0] != ovg.Centers[e.From] || path[len(path)-1] != ovg.Centers[e.To] {
					t.Fatalf("bad detour %v", path)
				}
				for i, p := range path[1:] {
					if p.X != path[i].X && p.Y != path[i].Y {
						t.Fatal("diagonal step")
					}
				}
			} else if path != nil {
				t.Fatal("unexpected partial route")
			}
		})
	}
}

func TestGridDetourProjection(t *testing.T) {
	// Neither end of a long step is in the box.
	if !math.IsInf(detourCost(0, 300, 50, 75, 120, 30, 60, false, 0), 1) {
		t.Fatal("wall between two lane points was missed")
	}
	if v := detourCost(0, 300, 50, 75, 120, 30, 60, true, 0); v <= 0 || math.IsInf(v, 1) {
		t.Fatal("panel whitespace must remain a last resort")
	}
}

func TestGridDetourLanes(t *testing.T) {
	all := make([]float64, 10000)
	for i := range all {
		all[i] = float64(i)
	}
	for _, pair := range [][2]int{{1, 2}, {122, 8912}, {9998, 1}, {5000, 5000}} {
		got := localDetourLanes(all, all[pair[0]], all[pair[1]], 64)
		if len(got) > 64 || !slices.IsSorted(got) || got[0] != all[0] || got[len(got)-1] != all[len(all)-1] {
			t.Fatalf("bounded lane selection for %v: %v", pair, got)
		}
		for _, i := range pair {
			for _, v := range all[i-1 : i+2] {
				if !slices.Contains(got, v) {
					t.Fatalf("missing lane %v for %v", v, pair)
				}
			}
		}
	}
}

func TestGridDetourAfterWorkersJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker, stop := context.WithCancel(ctx)
	defer stop()
	g := linkedGridPanels()
	e := g.Edges[0]
	ovg, err := buildOVGFromGraph(ctx, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := newOVGEdgeRouter(worker, Default, ovg, g, nil, g.Edges)
	if err != nil {
		t.Fatal(err)
	}
	r.releaseSearchScratch()
	stop()
	before := r.work.used
	route := &Route{GEdge: e, blind: true, OVGNodes: make([]*OVGNode, 4)}
	selected := map[*layoutgraph.Edge]struct{}{e: {}}
	if err := r.repairGridRoutes(ctx, []*Route{route}, selected); err != nil {
		t.Fatal(err)
	}
	if route.OVGNodes[0] == nil || r.work.used <= before {
		t.Fatal("detour must continue charging the selected worker's budget")
	}
	cancel()
	if err := r.repairGridRoutes(ctx, nil, selected); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation lost: %v", err)
	}
}

func TestGridDetourNarrowSeam(t *testing.T) {
	// The centerline y=100 fits between the two cells. The two wings
	// of a 12px arrow do not fit through an 8px seam.
	for _, vertical := range []bool{false, true} {
		point := func(x, y float64) *geo.Point {
			if vertical {
				x, y = y, x
			}
			return geo.NewPoint(x, y)
		}
		g := layoutgraph.NewGraph()
		box := func(x, y, w, h float64) *layoutgraph.Node {
			if vertical {
				w, h = h, w
			}
			n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
			n.GridCell = true
			n.TopLeft = point(x, y)
			g.AddNewNodeToContainer(nil, n)
			return n
		}
		src, dst := box(0, 80, 60, 40), box(200, 40, 80, 120)
		for j := 0; j < 2*gridBlockSize; j++ {
			box(300+float64(j)*40, 0, 20, 40)
		}
		box(100, 40, 92, 56)
		box(100, 104, 92, 56)
		e := g.Connect(src, dst)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		ovg, err := buildOVGFromGraph(t.Context(), g, nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := newOVGEdgeRouter(t.Context(), Default, ovg, g, nil, g.Edges)
		if err != nil {
			t.Fatal(err)
		}
		defer r.releaseSearchScratch()
		route := &Route{GEdge: e, OVGNodes: []*OVGNode{
			ovg.Centers[src], NewOVGNode(point(60, 100)), NewOVGNode(point(200, 100)), ovg.Centers[dst],
		}}
		blocks, err := gridBlocks(len(g.Nodes), r.work.step, func(i int, b *layoutgraph.RouteBounds) { b.IncludeBox(g.Nodes[i].Box) })
		if err != nil {
			t.Fatal(err)
		}
		for _, index := range [][]layoutgraph.RouteBounds{nil, blocks} {
			path, err := r.gridDetour(e, route.OVGNodes, false, index)
			if err != nil {
				t.Fatal(err)
			}
			if len(path) < 5 {
				t.Fatal("kept a marker inside the narrow seam")
			}
			tip := path[len(path)-2].Point
			if tip.Equals(point(200, 100)) {
				t.Errorf("detour returned to blocked marker port %v", tip)
			}
		}
	}
}
