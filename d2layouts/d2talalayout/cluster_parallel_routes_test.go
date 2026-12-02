package d2talalayout_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func assertOrthogonalRoute(t *testing.T, label string, route []*geo.Point) {
	t.Helper()
	if len(route) < 2 {
		t.Fatalf("%s: expected >= 2 route points, got %d", label, len(route))
	}
	for i := 1; i < len(route); i++ {
		dx := math.Abs(route[i].X - route[i-1].X)
		dy := math.Abs(route[i].Y - route[i-1].Y)
		if dx > 0.5 && dy > 0.5 {
			t.Fatalf("%s: diagonal segment %d (%v -> %v) in route %v", label, i-1, route[i-1], route[i], route)
		}
	}
}

func routesMatch(a, b []*geo.Point) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i].X-b[i].X) > 0.5 || math.Abs(a[i].Y-b[i].Y) > 0.5 {
			return false
		}
	}
	return true
}

func TestClusterInvisibleDuplicateStaysOrthogonal(t *testing.T) {
	const src = `you -> accountant
you -> turbotax
turbotax -> government
accountant -> turbotax
government -> you: You owe\nus this much {
  style.opacity: 0
}
accountant.style.opacity: 0.2
turbotax.style.opacity: 0.2
you -> accountant: { style.opacity: 0.2 }
you -> turbotax: { style.opacity: 0.2 }
accountant -> turbotax: { style.opacity: 0.2 }
turbotax -> government: { style.opacity: 0.2 }
government -> you: {
  style.opacity: 1
  style.animated: true
}
`
	d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
	checked := 0
	for _, conn := range d.Connections {
		if conn.Src == "government" && conn.Dst == "you" && conn.Opacity != 0 {
			assertOrthogonalRoute(t, conn.ID, conn.Route)
			checked++
		}
	}
	if checked != 1 {
		t.Fatalf("expected 1 visible government -> you connection, found %d", checked)
	}
}

func TestClusterVisibleParallelEdgesStayDistinctAndOrthogonal(t *testing.T) {
	const src = `p1: Daphne Snickerdoodle { shape: person }
p2: Prudence McSnortle { shape: person }
p3: Polly Pizzazzle { shape: person }

p1 -> p3
p1 -> p3
p3 -> p1
p2 -> p3
p2 -> p3
p3 -> p2
`
	d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
	byPair := make(map[string][][]*geo.Point)
	for _, conn := range d.Connections {
		assertOrthogonalRoute(t, conn.ID, conn.Route)
		key := conn.Src + "->" + conn.Dst
		byPair[key] = append(byPair[key], conn.Route)
	}
	for _, key := range []string{"p1->p3", "p2->p3"} {
		routes := byPair[key]
		if len(routes) != 2 {
			t.Fatalf("%s: expected 2 parallel routes, got %d", key, len(routes))
		}
		if routesMatch(routes[0], routes[1]) {
			t.Fatalf("%s: parallel routes collapsed onto identical geometry %v", key, routes[0])
		}
	}
}
