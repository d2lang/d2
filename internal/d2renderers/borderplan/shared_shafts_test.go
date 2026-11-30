package borderplan

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/lib/geo"
)

func shaftWire(x1, y1, x2, y2 float64) d2target.Connection {
	c := *d2target.BaseConnection()
	c.Stroke, c.StrokeWidth = "black", 1
	c.Route = []*geo.Point{{X: x1, Y: y1}, {X: x2, Y: y2}}
	return c
}

func TestSharedShaftPaintRuns(t *testing.T) {
	full := shaftWire(0, 30, 100, 30)
	left := shaftWire(5, 30, 25, 30)
	right := shaftWire(75, 30, 85, 30)
	near := shaftWire(0, math.Nextafter(30, 31), 100, math.Nextafter(30, 31))
	transparent := full
	transparent.Stroke = "rgba(0, 0, 0, .9999)"
	dashed := full
	dashed.StrokeDash = 4
	hollow := full
	hollow.DstArrow = d2target.DiamondArrowhead
	lower := full
	lower.ZIndex = -1
	group := func(indices ...int) map[int][]int { return map[int][]int{indices[0]: indices} }
	for _, tc := range []struct {
		name  string
		edges []d2target.Connection
		veto  func(int) bool
		want  map[int][]int
	}{
		{"three sharing different spans", []d2target.Connection{full, left, right}, nil, group(0, 1, 2)},
		{"disjoint", []d2target.Connection{left, right}, nil, nil},
		{"parallel one ulp away", []d2target.Connection{full, near}, nil, nil},
		{"cross without a shared run", []d2target.Connection{full, shaftWire(40, 0, 40, 60)}, nil, nil},
		{"intervening independent wire", []d2target.Connection{full, near, left}, nil, nil},
		{"other layer", []d2target.Connection{full, lower, full}, nil, group(0, 2)},
		{"incompatible layer", []d2target.Connection{full, lower}, nil, nil},
		{"translucent literal", []d2target.Connection{transparent, transparent}, nil, nil},
		{"dash barrier", []d2target.Connection{full, dashed, full}, nil, nil},
		{"individual mask barrier", []d2target.Connection{full, full, full}, func(i int) bool { return i != 1 }, nil},
		{"filled marker order", []d2target.Connection{full, hollow, full}, nil, group(0, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SharedShaftGroups(tc.edges, nil, tc.veto)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("groups = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSharedShaftPathMaximalIntervals(t *testing.T) {
	a, b, c := shaftWire(0, 10, 50, 10), shaftWire(60, 10, 30, 10), shaftWire(80, 10, 45, 10)
	for _, reverse := range []bool{false, true} {
		if reverse {
			slices.Reverse(a.Route)
		}
		edges := []d2target.Connection{a, b, c}
		indices := SharedShaftGroups(edges, nil, nil)[0]
		got := SharedShaftPath(edges, nil, indices)
		start, end := geo.Point{X: .5, Y: 10}, geo.Point{X: 79.5, Y: 10}
		if reverse {
			start, end = end, start
		}
		want := []d2target.ConnectionPathCommand{{Kind: 'M', End: start}, {Kind: 'L', End: end}}
		if !slices.Equal(got, want) {
			t.Fatalf("reverse=%t: commands = %v, want %v", reverse, got, want)
		}
	}
}

func TestSharedShaftIdenticalCubic(t *testing.T) {
	a := shaftWire(0, 0, 80, 10)
	a.IsCurve = true
	a.Route = []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 20}, {X: 80, Y: 20}, {X: 80, Y: 10}}
	single := slices.Collect(a.PathCommands(a.ArrowheadAdjustments(nil)))
	b := a
	b.Route = slices.Clone(a.Route)
	for _, reverse := range []bool{false, true} {
		if reverse {
			slices.Reverse(b.Route)
		}
		edges := []d2target.Connection{a, b}
		group := SharedShaftGroups(edges, nil, nil)[0]
		if !slices.Equal(group, []int{0, 1}) || !slices.Equal(SharedShaftPath(edges, nil, group), single) {
			t.Fatalf("reverse=%t, expected one original cubic in shared group %v", reverse, group)
		}
	}
	p := *b.Route[1]
	p.Y = math.Nextafter(p.Y, 40)
	b.Route[1] = &p
	if got := SharedShaftGroups([]d2target.Connection{a, b}, nil, nil); len(got) != 0 {
		t.Fatalf("different control point produced shared curve %v", got)
	}
}

func TestSharedShaftExactDiagonal(t *testing.T) {
	a, b := shaftWire(0, 0, 30, 30), shaftWire(45, 45, 15, 15)
	got := SharedShaftGroups([]d2target.Connection{a, b}, nil, nil)
	if !slices.Equal(got[0], []int{0, 1}) {
		t.Fatalf("reversed diagonal missed: %v", got)
	}
	b.Route[1].Y = math.Nextafter(b.Route[1].Y, 16)
	if groups := SharedShaftGroups([]d2target.Connection{a, b}, nil, nil); len(groups) != 0 {
		t.Fatalf("near diagonal merged: %v", groups)
	}
}

func TestSharedShaftCollinearCubic(t *testing.T) {
	p := func(x float64) geo.Point { return geo.Point{X: x, Y: x} }
	curve := d2target.ConnectionPathCommand{Kind: 'C', Control1: p(1), Control2: p(2), End: p(3)}
	lines := make(shaftLines)
	if !lines.add(p(0), curve, 0) {
		t.Fatal("straight cubic missed")
	}
	curve.Control1 = p(-1)
	if lines.add(p(0), curve, 1) {
		t.Fatal("backtracking cubic shortened")
	}
	curve.Control1 = geo.Point{X: 1, Y: math.Nextafter(1, 2)}
	if lines.add(p(0), curve, 1) {
		t.Fatal("near-straight cubic classified as straight")
	}

	// A straight cubic can span enough binary exponents that subtracting
	// its start rounds the x and y differences in opposite directions.
	diagonal := func(x float64) geo.Point { return geo.Point{X: x, Y: .75 * x} }
	curve = d2target.ConnectionPathCommand{Kind: 'C', Control1: diagonal(1), Control2: diagonal(3), End: diagonal(12)}
	if !lines.add(diagonal(math.Ldexp(1, -48)), curve, 1) {
		t.Fatal("exactly collinear controls rejected by rounded coordinate differences")
	}
}

func TestSharedShaftDiagonalSlopeBinning(t *testing.T) {
	// Both segments have exact slope 3/4. At very different magnitudes a
	// direct division rounds the coordinate difference and then the slope.
	a := geo.Point{X: 1. / 256, Y: 3. / 1024}
	b := geo.Point{X: 35184372088840, Y: 26388279066630}
	c, d := geo.Point{X: 4, Y: 3}, geo.Point{X: 12, Y: 9}
	lines := make(shaftLines)
	lines.add(a, d2target.ConnectionPathCommand{Kind: 'L', End: b}, 0)
	lines.add(d, d2target.ConnectionPathCommand{Kind: 'L', End: c}, 1)
	overlaps := 0
	lines.overlaps(func(_ shaftLine, _, _ shaftSpan) { overlaps++ })
	if overlaps != 1 {
		t.Fatalf("same diagonal classified into separate bins")
	}
}
