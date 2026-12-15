package routing

import (
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func flightTestGraph(n int) (*OVG, *layoutgraph.Edge) {
	nodes := make(layoutgraph.Nodes, n)
	for i := range nodes {
		nodes[i] = &layoutgraph.Node{
			Box:         *geo.NewBox(geo.NewPoint(float64(i%17)*30-.5, float64(i/17)*20+.25), 12.5, 10),
			IsInvisible: i%13 == 7,
		}
	}
	nodes[0].Container = nodes[1]
	nodes[2].Cluster = &layoutgraph.Cluster{Vessel: nodes[3]}
	nodes[4].TopLeft = nil
	nodes[n-1] = nodes[1]
	return &OVG{NodesInsideBoundingBox: nodes, immutable: true}, layoutgraph.NewEdge(nodes[0], nodes[2])
}

func TestFlightObstacles(t *testing.T) {
	g, edge := flightTestGraph(256)
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	r := ovgEdgeRouter{ovg: g, work: guard}
	scan := r.flightScan(edge)
	if scan.index == nil {
		t.Fatal("expected indexed scan")
	}
	check := func(a, b *geo.Point, limit uint64) {
		*guard = routeSearchWorkGuard{ctx: t.Context(), done: t.Context().Done(), used: 1000, nextCheck: 1024, limit: 1000 + limit}
		ref := *guard
		edge.Points = []*geo.Point{a, b}
		want, werr := routeIntersectsNodeGuarded(scan.nodes, edge, &ref)
		got, gerr := scan.intersects(a, b)
		if got != want || (werr == nil) != (gerr == nil) || gerr != nil && !errors.Is(gerr, errRouteSearchWorkLimit) ||
			guard.used != ref.used || guard.nextCheck != ref.nextCheck {
			t.Fatalf("%v to %v, limit %d: got %t %v (%d/%d), want %t %v (%d/%d)", a, b, limit, got, gerr, guard.used, guard.nextCheck, want, werr, ref.used, ref.nextCheck)
		}
	}
	for _, n := range scan.nodes {
		if n.TopLeft == nil {
			continue
		}
		x, y := n.TopLeft.X+n.Width, n.TopLeft.Y+n.Height
		check(&geo.Point{X: x, Y: y}, &geo.Point{X: x, Y: y + 3}, 1000)
		check(&geo.Point{X: x, Y: y}, &geo.Point{X: x - 1, Y: y}, 1000)
		check(&geo.Point{X: x, Y: y}, &geo.Point{X: x, Y: y}, 1000)
		x = math.Nextafter(x, math.Inf(1))
		check(&geo.Point{X: x, Y: -10}, &geo.Point{X: x, Y: 400}, 1000)
	}
	for i := range 512 {
		check(&geo.Point{X: -40, Y: 270}, &geo.Point{X: 600, Y: 270}, uint64(i))
		check(&geo.Point{X: 0, Y: -30}, &geo.Point{X: 15, Y: -30}, uint64(i))
	}
	check(&geo.Point{}, &geo.Point{X: 50, Y: 50}, 1000)
}

func TestFlightObstacleFallbacks(t *testing.T) {
	for _, size := range []int{6, 257, 40} {
		g, e := flightTestGraph(size)
		switch size {
		case 6:
			g.immutable = false
		case 40:
			for i := 0; i < 20; i++ {
				g.NodesInsideBoundingBox[i].Container = g.NodesInsideBoundingBox[i+1]
			}
		}
		r := ovgEdgeRouter{ovg: g}
		if r.flightScan(e).index != nil {
			t.Fatalf("unexpected index for %d nodes", size)
		}
	}
}

func BenchmarkFlightObstacles(b *testing.B) {
	g, e := flightTestGraph(192)
	e.Points = []*geo.Point{{X: 500, Y: -10}, {X: 500, Y: 300}}
	for _, indexed := range []bool{false, true} {
		name := "linear"
		if indexed {
			name = "indexed"
		}
		b.Run(name, func(b *testing.B) {
			w, err := newRouteSearchWorkGuard(b.Context(), Default, math.MaxUint64)
			if err != nil {
				b.Fatal(err)
			}
			g.immutable = indexed
			r := ovgEdgeRouter{ovg: g, work: w}
			scan := r.flightScan(e)
			b.ReportAllocs()
			for b.Loop() {
				var hit bool
				if indexed {
					hit, err = scan.intersects(e.Points[0], e.Points[1])
				} else {
					hit, err = routeIntersectsNodeGuarded(g.NodesInsideBoundingBox, e, w)
				}
				if hit || err != nil {
					b.Fatal(hit, err)
				}
			}
		})
	}
}
