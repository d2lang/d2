package gridspacing

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

// Both axes, both signs, both traversal directions and an optional
// subdivision of a leg. A shorter local span must not hide the best one.
func TestShorterTurn(t *testing.T) {
	for variant := range 32 {
		path := geo.Route{
			{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 30}, {X: 20, Y: 30},
			{X: 20, Y: 60}, {X: 90, Y: 60}, {X: 90, Y: 100},
		}
		if variant&1 != 0 {
			path = slices.Insert(path, 2, geo.NewPoint(40, 10))
		}
		want := geo.NewPoint(90, 0)
		for _, p := range append(slices.Clone(path), want) {
			if variant&2 != 0 {
				p.X, p.Y = p.Y, p.X
			}
			if variant&4 != 0 {
				p.X = -p.X
			}
			if variant&8 != 0 {
				p.Y = -p.Y
			}
		}
		if variant&16 != 0 {
			slices.Reverse(path)
		}
		before := slices.Clone(path)
		got, err := ShorterTurn(path, Shortest, func(geo.Route, int, int) (bool, error) { return true, nil })
		if err != nil || len(got) != 3 || got[0] != path[0] || got[2] != path[len(path)-1] || *got[1] != *want {
			t.Fatalf("variant %d: wanted a single turn at %v, got %s, %v", variant, want, geo.Points(got).ToString(), err)
		}
		if !slices.Equal(path, before) {
			t.Fatal("mutated the original path")
		}
	}
}

func TestShorterTurnLimits(t *testing.T) {
	path := geo.Route{{}, {X: 100}, {X: 100, Y: 30}, {X: 80, Y: 30}, {X: 80, Y: 70}}
	stop := func(geo.Route, int, int) (bool, error) { return false, context.Canceled }
	if got, err := ShorterTurn(path, Shortest, stop); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v, %v", got, err)
	}
	for _, route := range []geo.Route{path[:3], slices.Repeat(path, 7)} {
		if got, err := ShorterTurn(route, Shortest, stop); got != nil || err != nil {
			t.Fatalf("unexpected trial for %d points", len(route))
		}
	}
}

func TestShorterTurnEqualLength(t *testing.T) {
	path := geo.Route{{}, {X: 10}, {X: 10, Y: 20}, {X: 30, Y: 20}, {X: 30, Y: 40}}
	clear := func(geo.Route, int, int) (bool, error) { return true, nil }
	if got, err := ShorterTurn(path, Shortest, clear); got != nil || err != nil {
		t.Fatalf("moved a monotone grid route: %v, %v", got, err)
	}
	if got, err := ShorterTurn(path, Simplify, clear); len(got) != 3 || err != nil {
		t.Fatalf("missed a simpler branch: %v, %v", got, err)
	}
}

// Two elbows save the same distance. Before balancing, stay on the
// first clear track. Once settled, minimize the changed stretch.
func TestShorterTurnTrackOrder(t *testing.T) {
	path := geo.Route{{}, {Y: 80}, {X: 60, Y: 80}, {X: 60, Y: 70}, {X: 90, Y: 70}, {X: 90, Y: 100}}
	clear := func(geo.Route, int, int) (bool, error) { return true, nil }
	for _, tc := range []struct {
		mode TurnMode
		want float64
	}{{FirstLocal, 70}, {Shortest, 80}} {
		got, err := ShorterTurn(path, tc.mode, clear)
		if err != nil || len(got) != 4 || got[1].Y != tc.want || got[2].Y != tc.want {
			t.Errorf("mode %v: want track %g, got %s, %v", tc.mode, tc.want, geo.Points(got).ToString(), err)
		}
	}
}
