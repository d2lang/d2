package d2ports

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func checkPortRoute(t *testing.T, path []*geo.Point, start, end *geo.Point, from, to string, obstacles []*geo.Box) {
	t.Helper()
	if len(path) < 2 || !path[0].Equals(start) || !path[len(path)-1].Equals(end) {
		t.Fatalf("unexpected endpoints: %s", geo.Points(path).ToString())
	}
	side := func(a, b *geo.Point) string {
		switch {
		case a.X < b.X:
			return "right"
		case a.X > b.X:
			return "left"
		case a.Y > b.Y:
			return "top"
		case a.Y < b.Y:
			return "bottom"
		}
		return ""
	}
	if side(path[0], path[1]) != from || side(path[len(path)-1], path[len(path)-2]) != to {
		t.Fatalf("wrong directions for %s to %s: %s", from, to, geo.Points(path).ToString())
	}
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		if (a.X == b.X) == (a.Y == b.Y) || (i > 1 && (path[i-2].X == a.X) == (a.X == b.X)) {
			t.Fatalf("expected alternating orthogonal segments, got %s", geo.Points(path).ToString())
		}
		for _, box := range obstacles {
			if box.Intersects(geo.Segment{Start: a, End: b}, -0.01) {
				t.Fatalf("route %s intersects %s", geo.Points(path).ToString(), box.ToString())
			}
		}
	}
}

func TestRouteDirections(t *testing.T) {
	for _, pos := range []geo.Point{{X: 180, Y: 140}, {X: 180, Y: 0}, {X: 0, Y: 140}} {
		source, target := geo.NewBox(geo.NewPoint(0, 0), 80, 60), geo.NewBox(&pos, 80, 60)
		sides := []string{"left", "right", "top", "bottom"}
		port := func(b *geo.Box, s string) *geo.Point {
			p := b.Center()
			switch s {
			case "left":
				p.X -= 40
			case "right":
				p.X += 40
			case "top":
				p.Y -= 30
			case "bottom":
				p.Y += 30
			}
			return p
		}
		for _, from := range sides {
			for _, to := range sides {
				start, end := port(source, from), port(target, to)
				boxes := []*geo.Box{source, target}
				path := route(start, end, from, to, boxes, nil, nil)
				checkPortRoute(t, path, start, end, from, to, boxes)
			}
		}
	}
}

func TestRouteDogleg(t *testing.T) {
	start, end := geo.NewPoint(0, 10), geo.NewPoint(100, 90)
	path := route(start, end, "right", "left", nil, nil, nil)
	want := []*geo.Point{start, geo.NewPoint(50, 10), geo.NewPoint(50, 90), end}
	if !slices.EqualFunc(path, want, (*geo.Point).Equals) {
		t.Fatalf("expected centered dogleg, got %s", geo.Points(path).ToString())
	}
	shared := route(geo.NewPoint(0, 30), geo.NewPoint(100, 110), "right", "left", nil, nil, [][]*geo.Point{path})
	if len(shared) != 4 || math.Abs(shared[1].X-50) < 10 {
		t.Fatalf("parallel wires share a segment: %s", geo.Points(shared).ToString())
	}
}

// A lane a few pixels beside an end would let a path fold back on itself or
// bend for a pixel or two. Only the lead of a tight exit can be that close
// to its own end.
func TestRouteTracksBesideEnds(t *testing.T) {
	got := routeTracks([]float64{40.0005, 43, 57, 96.5}, 40, 100, 100.0005, 98, 70, 4)
	want := []float64{20, 40, 57, 60, 70, 80, 98, 100, 120}
	if !slices.Equal(got, want) {
		t.Fatalf("got tracks %v, want %v", got, want)
	}
	// Without a lane there, go straight ahead and pass a wire or a box a
	// little closer instead of taking a detour.
	start, end := geo.NewPoint(0, 0), geo.NewPoint(200, 60)
	for name, beside := range map[string]*geo.Box{"wire": nil, "box": geo.NewBox(geo.NewPoint(10, 9), 80, 20)} {
		var boxes []*geo.Box
		var existing [][]*geo.Point
		if beside != nil {
			boxes = append(boxes, beside)
		} else {
			existing = append(existing, []*geo.Point{geo.NewPoint(10, 9), geo.NewPoint(90, 9)})
		}
		if path := route(start, end, "right", "left", boxes, nil, existing); len(path) != 4 || path[1].Y != 0 {
			t.Errorf("detour around a %s: %s", name, geo.Points(path).ToString())
		}
	}
}

// A shape and its own port have their ends right beside each other. The way
// from one to the other needs the lane between them.
func TestRouteBetweenCloseEnds(t *testing.T) {
	for _, gap := range []float64{.5, 3, 8} {
		start, end := geo.NewPoint(100+gap, 0), geo.NewPoint(100, 0)
		path := route(start, end, "left", "left", nil, nil, nil)
		n := len(path)
		if n != 6 || path[1].X >= start.X || path[1].X <= end.X || path[n-2].X >= end.X || math.Abs(path[2].Y) < 4 {
			t.Errorf("no loop between ends %g px apart: %s", gap, geo.Points(path).ToString())
		}
	}
}

func TestRouteBlocked(t *testing.T) {
	start, end := geo.NewPoint(0, 20), geo.NewPoint(200, 20)
	path := route(start, end, "right", "left", nil, nil, nil)
	if len(path) != 2 {
		t.Fatalf("expected straight route, got %s", geo.Points(path).ToString())
	}
	for _, gap := range []float64{50, 8} {
		boxes := []*geo.Box{geo.NewBox(geo.NewPoint(-40, 0), 40, 40), geo.NewBox(geo.NewPoint(gap, -10), 200-2*gap, 60), geo.NewBox(geo.NewPoint(200, 0), 40, 40)}
		path = route(start, end, "right", "left", boxes, nil, nil)
		checkPortRoute(t, path, start, end, "right", "left", boxes)
		if len(path) != 6 {
			t.Fatalf("expected 4 bends around obstacle, got %s", geo.Points(path).ToString())
		}
		again := route(start, end, "right", "left", boxes, nil, nil)
		if !slices.EqualFunc(path, again, (*geo.Point).Equals) {
			t.Fatal("inconsistent routing")
		}
	}
}

func TestRouteAvoidsSquareSockets(t *testing.T) {
	// The owner can be absent from the obstacles (an internal wire).
	// Its unused input must still block the otherwise direct route.
	for _, horizontal := range []bool{true, false} {
		start, end := geo.NewPoint(0, 0), geo.NewPoint(0, 200)
		from, to := "bottom", "top"
		socket := geo.NewBox(geo.NewPoint(-4, 95), 10, 10)
		if horizontal {
			end.X, end.Y = end.Y, end.X
			from, to = "right", "left"
			socket.TopLeft.X, socket.TopLeft.Y = socket.TopLeft.Y, socket.TopLeft.X
		}
		sockets := []*geo.Box{socket}
		path := route(start, end, from, to, nil, sockets, nil)
		checkPortRoute(t, path, start, end, from, to, sockets)
	}
}

func TestRouteCrossing(t *testing.T) {
	// A perpendicular crossing is preferable to detouring far off the board.
	start, end := geo.NewPoint(0, 0), geo.NewPoint(160, 0)
	crossing := []*geo.Point{geo.NewPoint(80, -500), geo.NewPoint(80, 500)}
	path := route(start, end, "right", "left", nil, nil, [][]*geo.Point{crossing})
	if len(path) != 2 {
		t.Fatalf("expected a single perpendicular crossing, got %s", geo.Points(path).ToString())
	}
}

func TestRouteSelf(t *testing.T) {
	p := geo.NewPoint(0, 10)
	owner := []*geo.Box{geo.NewBox(geo.NewPoint(-40, 0), 40, 40)}
	for _, end := range []*geo.Point{p, geo.NewPoint(0, 30)} {
		path := route(p, end, "right", "right", owner, nil, nil)
		checkPortRoute(t, path, p, end, "right", "right", owner)
	}
}

func BenchmarkRouteLarge(b *testing.B) {
	start, end := geo.NewPoint(0, 0), geo.NewPoint(500, 500)
	var boxes []*geo.Box
	var existing [][]*geo.Point
	for i := 1; i <= 200; i++ {
		x, y := float64((i*48)%640), float64((i*28)%700)
		boxes = append(boxes, geo.NewBox(geo.NewPoint(x, y), 18, 14))
		existing = append(existing, []*geo.Point{geo.NewPoint(y, x), geo.NewPoint(y+40, x), geo.NewPoint(y+40, x+20)})
	}
	for b.Loop() {
		route(start, end, "right", "left", boxes, nil, existing)
	}
}

func TestRouteUnrelatedShortOverlap(t *testing.T) {
	start, end := geo.NewPoint(0, 0), geo.NewPoint(200, 0)
	existing := []*geo.Point{geo.NewPoint(99, 0), geo.NewPoint(101, 0)}
	path := route(start, end, "right", "left", nil, nil, [][]*geo.Point{existing})
	checkPortRoute(t, path, start, end, "right", "left", nil)
	for i, b := range path[1:] {
		a := path[i]
		if a.Y == 0 && b.Y == 0 && max(a.X, b.X) > 99 && min(a.X, b.X) < 101 {
			t.Fatalf("unrelated connection shares a trunk: %s", geo.Points(path).ToString())
		}
	}
}

func TestRouteCrossingGridTrackSymmetric(t *testing.T) {
	// An existing vertical wire lying directly on a grid track xs[k] == x must
	// charge both adjacent segments equally (+44 each) so crossing left->right
	// and right->left incur the same penalty, and x == xs[0] is not dropped.
	xs := []float64{0, 50, 100}
	ys := []float64{0}
	existingMid := [][]*geo.Point{{geo.NewPoint(50, -100), geo.NewPoint(50, 100)}}
	costs := make([]float64, len(xs)*len(ys))
	routeCosts(costs, xs, ys, false, nil, nil, existingMid, nil, nil)
	if costs[0] != 44 || costs[1] != 44 {
		t.Fatalf("expected symmetric split [44, 44] on grid track x=50, got %v", costs[:2])
	}

	existingEdge := [][]*geo.Point{{geo.NewPoint(0, -100), geo.NewPoint(0, 100)}}
	edgeCosts := make([]float64, len(xs)*len(ys))
	routeCosts(edgeCosts, xs, ys, false, nil, nil, existingEdge, nil, nil)
	if edgeCosts[0] != 44 || edgeCosts[1] != 0 {
		t.Fatalf("expected [44, 0] for crossing on first track x=0, got %v", edgeCosts[:2])
	}
}
