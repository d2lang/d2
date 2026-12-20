package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridShortcutAcceptance(t *testing.T) {
	shortcut := shortcutTestPoints(0, 0, 0, 26, 300, 26, 300, 0)
	for _, tc := range []struct {
		name             string
		candidate, other []*geo.Point
		accept           bool
	}{
		{"clear", shortcut, shortcutTestPoints(10, 40, 140, 40), true},
		{"crossing", shortcut, shortcutTestPoints(80, 0, 80, 60), false},
		{"coincident", shortcut, shortcutTestPoints(10, 26, 160, 26), false},
		{"crowded", shortcut, shortcutTestPoints(10, 26.5, 160, 26.5), false},
		{"short marker", shortcutTestPoints(0, 0, 0, 3, 300, 3, 300, 0), nil, false},
		{"small saving", shortcutTestPoints(0, 0, 0, 96, 300, 96, 300, 0), nil, false},
		{"extra bends", shortcutTestPoints(0, 0, 0, 26, 80, 26, 80, 50, 300, 50, 300, 0), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := linkedGridPanels()
			e := g.Edges[0]
			e.Points = shortcutTestPoints(0, 0, 0, 100, 300, 100, 300, 0)
			g.Edges[1].Points = tc.other
			paths := map[*layoutgraph.Edge][]*geo.Point{e: tc.candidate}
			guard, err := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			if err := applyGridShortcuts(g, g.Edges[:1], paths, guard); err != nil {
				t.Fatal(err)
			}
			if accepted := e.Points[0] == tc.candidate[0]; accepted != tc.accept {
				t.Fatalf("shortcut accepted = %v, want %v", accepted, tc.accept)
			}
		})
	}
}

func TestGridShortcutSearchLimits(t *testing.T) {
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
	route := &Route{GEdge: e}
	for _, p := range shortcutTestPoints(70, 60, 70, 40, 70, -400, 370, -400, 370, 40, 370, 60) {
		route.OVGNodes = append(route.OVGNodes, NewOVGNode(p))
	}
	routes := []*Route{route}
	// Exhaust the optional allowance without exhausting the search.
	r.work.used = 0
	r.work.limit = 256
	if err := r.findGridShortcuts(routes); err != nil {
		t.Fatal(err)
	}
	if len(ovg.gridShortcuts) != 0 || r.work.used != 16 || r.work.limit != 256 {
		t.Fatalf("unexpected shortcut budget or partial path: %d/%d, %v", r.work.used, r.work.limit, ovg.gridShortcuts)
	}
	r.work.limit = maxRouteSearchWorkUnits
	if err := r.findGridShortcuts(routes); err != nil {
		t.Fatal(err)
	}
	if len(ovg.gridShortcuts[e]) < 2 {
		t.Fatal("no shortcut through the clear gap")
	}
	cancel()
	if err := r.findGridShortcuts(routes); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if r.work.limit != maxRouteSearchWorkUnits {
		t.Fatal("changed the search limit on cancellation")
	}
}

func TestGridShortcutCaptionRoom(t *testing.T) {
	e := linkedGridPanels().Edges[0]
	e.Label.PadY = 5
	var grid detourGrid
	grid.add(nil, geo.Box{TopLeft: geo.NewPoint(110, 13), Width: 80, Height: 60})
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	for _, y := range []float64{0, -12} {
		var nodes []*OVGNode
		for _, x := range []float64{0, 40, 260, 300} {
			nodes = append(nodes, NewOVGNode(geo.NewPoint(x, y)))
		}
		if fits, err := grid.captionFits(e, nodes, guard); err != nil || fits != (y < 0) {
			t.Fatalf("caption at y=%g, fits=%t err=%v", y, fits, err)
		}
	}
}

func TestGridCaptionRouteWork(t *testing.T) {
	g := linkedGridPanels()
	e := g.Edges[0]
	e.Points = shortcutTestPoints(100, 60, 340, 60)
	ovg, err := buildOVGFromGraph(t.Context(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"canceled", "pinned", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			guard, err := newRouteWorkGuard(ctx, "grid", 160)
			if err != nil {
				t.Fatal(err)
			}
			e.KeepExplicit = mode == "pinned"
			if mode == "canceled" {
				cancel()
			}
			retry := gridCaptionRoute(g, ovg, guard)
			path, err := retry(e, nil, false)
			if mode == "canceled" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation, got %v", err)
				}
				return
			}
			if path != nil || err != nil {
				t.Fatalf("unexpected path %v or error %v", path, err)
			}
			if mode == "pinned" && guard.used != 0 || mode == "exhausted" && guard.used != 10 {
				t.Fatalf("used %d post-routing units", guard.used)
			}
		})
	}
}

func TestGridCaptionSplitsOccupiedLane(t *testing.T) {
	const gap = 24
	for _, busy := range []bool{false, true} {
		lanes := detourLanes([]float64{0, gap, 2 * gap}, 0, 2*gap, map[float64]bool{gap / 2: busy})
		found, side := false, 0
		for _, lane := range lanes {
			if lane == gap/2 {
				found = true
			}
			if lane > 0 && lane < gap {
				side++
			}
		}
		if found == busy || busy && side != 2 || !busy && side != 1 {
			t.Errorf("occupied=%v lanes=%v", busy, lanes)
		}
	}
}
