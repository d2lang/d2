package routing

import (
	"math"
	"sync"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestFlavorBoundPreservesFixedOrder(t *testing.T) {
	var cases []GenerateRouteResponse
	for _, offset := range []float64{0, .5, 1, 1.5, 2.5, 3, 3.5, 4, 10, 1000} {
		cases = append(cases, GenerateRouteResponse{Distance: 100 + offset*geo.PRECISION})
	}
	cases = append(cases, GenerateRouteResponse{Distance: 1, BlindFallbackCount: 1}, GenerateRouteResponse{Err: errRouteSearchWorkLimit})
	choose := func(rs [3]GenerateRouteResponse) int {
		winner := -1
		for i, r := range rs {
			if r.Err != nil {
				continue
			}
			if winner < 0 || isBetterRouteFlavorResponse(r, rs[winner].BlindFallbackCount, rs[winner].Distance) {
				winner = i
			}
		}
		return winner
	}
	// Check every completion order. Full cost is the largest prefix
	// that could be observed, hence the earliest possible disqualification.
	for _, a := range cases {
		for _, b := range cases {
			for _, c := range cases {
				raw := [3]GenerateRouteResponse{a, b, c}
				want := choose(raw)
				for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
					rs := raw
					var bound flavorBound
					bound.distance.Store(math.Float64bits(math.Inf(1)))
					for _, i := range order {
						r := rs[i]
						if bound.lost(r.BlindFallbackCount, r.Distance) {
							rs[i].Err = errDominatedFlavor
						} else {
							bound.completed(r)
						}
					}
					if got := choose(rs); got != want {
						t.Fatalf("completion order %v for %+v selected %d, want %d", order, raw, got, want)
					}
				}
			}
		}
	}
}

func TestFlavorBoundRequiresRoomForWholeStage(t *testing.T) {
	stage, err := newRouteWorkGuard(t.Context(), "EdgeRouting", maxEdgeRoutingStageWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	ctx := contextWithRouteAggregateWork(t.Context(), stage)
	g := &ovgBuildGuard{stage: stage, pending: 17}
	var routers []*ovgEdgeRouter
	for range maxRouteSearchFlavors {
		w, err := newRouteSearchWorkGuard(ctx, TopDownLeftRight, maxRouteSearchWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		routers = append(routers, &ovgEdgeRouter{work: w})
	}
	checkOff := func(msg string) {
		t.Helper()
		shareFlavorBound(routers, g)
		for _, r := range routers {
			if r.bound != nil {
				t.Fatalf("shortcut active with %s", msg)
			}
		}
	}
	checkOff("another component to route")
	g.tailUnits = 53
	stage.used = stage.limit - maxRouteSearchFlavors*maxRouteSearchWorkUnits - g.pending - g.tailUnits + 1
	checkOff("one unit missing")
	stage.used--
	routers[0].work.metrics = &routeSearchTelemetry{}
	checkOff("a calibration observer")
	routers[0].work.metrics = nil
	routers[0].work.deferAggregate = false
	checkOff("a nonstandard budget")
	routers[0].work.deferAggregate = true
	shareFlavorBound(routers, g)
	b := routers[0].bound
	if b == nil || routers[1].bound != b || routers[2].bound != b {
		t.Fatal("missing shared bound at exact capacity")
	}
	for _, r := range []GenerateRouteResponse{{Err: errRouteStageWorkLimit}, {BlindFallbackCount: 1}, {Distance: math.NaN()}, {Distance: -1}} {
		b.completed(r)
	}
	if b.lost(1, 100) {
		t.Fatal("invalid or blind route stopped a search")
	}
	var wg sync.WaitGroup
	for _, d := range []float64{200, 100, 300} {
		wg.Go(func() { b.completed(GenerateRouteResponse{Distance: d}) })
	}
	wg.Wait()
	if b.lost(0, 100+geo.PRECISION) || !b.lost(0, 101) || !b.lost(1, 1) {
		t.Fatal("incorrect cutoff after concurrent completions")
	}
}
