package routing

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
		{"fixed caption", shortcut, nil, true},
		{"crossing", shortcut, shortcutTestPoints(80, 0, 80, 60), false},
		{"existing crossing", shortcut, shortcutTestPoints(80, 0, 80, 150), false},
		{"coincident", shortcut, shortcutTestPoints(10, 26, 160, 26), false},
		{"crowded", shortcut, shortcutTestPoints(10, 26.5, 160, 26.5), false},
		{"moved marker label", shortcut, nil, false},
		{"wide marker", shortcut, shortcutTestPoints(10, 35, 140, 35), false},
		{"short marker", shortcutTestPoints(0, 0, 0, 3, 300, 3, 300, 0), nil, false},
		{"small saving", shortcutTestPoints(0, 0, 0, 96, 300, 96, 300, 0), nil, false},
		{"extra bends", shortcutTestPoints(0, 0, 0, 26, 80, 26, 80, 50, 300, 50, 300, 0), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := linkedGridPanels()
			e := g.Edges[0]
			e.Points = shortcutTestPoints(0, 0, 0, 100, 300, 100, 300, 0)
			e.LabelPercentage = .375
			if tc.name == "fixed caption" {
				e.Label.FixPosition()
			}
			if tc.name == "moved marker label" {
				e.TargetArrowheadLabel = &layoutgraph.Label{Text: "endpoint", Width: 70, Height: 60}
				e.Label = nil
			}
			if tc.name == "wide marker" {
				g.Edges[1].Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "10"}
			}
			g.Edges[1].Points = tc.other
			paths := []gridShortcut{{edge: e, points: tc.candidate}}
			guard, err := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			if err := applyGridShortcuts(g, paths, guard); err != nil {
				t.Fatal(err)
			}
			if accepted := e.Points[0] == tc.candidate[0]; accepted != tc.accept {
				t.Fatalf("shortcut accepted = %v, want %v", accepted, tc.accept)
			}
			want := .375
			if tc.accept && !e.Label.PositionFixed() {
				want = 0
			}
			if e.LabelPercentage != want {
				t.Fatalf("caption fraction %g, want %g", e.LabelPercentage, want)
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
	if len(ovg.gridShortcuts) != 1 || ovg.gridShortcuts[0].edge != e || len(ovg.gridShortcuts[0].points) < 2 {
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

func TestShortenGridTurns(t *testing.T) {
	t.Run("before spacing", func(t *testing.T) { testShortenGridTurns(t, false) })
	t.Run("after spacing", func(t *testing.T) { testShortenGridTurns(t, true) })
}

func testShortenGridTurns(t *testing.T, settled bool) {
	for _, tc := range []string{
		"clear", "distant stroke", "blocked", "label", "crossing", "existing crossing",
		"shifted crossing", "shared corner", "explicit", "budget", "canceled",
	} {
		t.Run(tc, func(t *testing.T) {
			g, e := shortcutTestGraph()
			e.From.GridCell = true
			e.Points = shortcutTestPoints(100, 250, 300, 250, 300, 350, 550, 350, 550, 100)
			before := captureExactRouteTest(e)
			var labels []geo.Box
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			limit := maxRouteStageWorkUnits
			if tc == "budget" {
				limit = 128
			}
			guard, err := newRouteWorkGuard(ctx, "grid", limit)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "blocked":
				n := g.AddNode(layoutgraph.NewNode(3, 40, 40))
				n.TopLeft = geo.NewPoint(380, 230)
			case "label":
				labels = append(labels, geo.Box{TopLeft: geo.NewPoint(380, 230), Width: 40, Height: 40})
			case "crossing", "distant stroke", "existing crossing", "shifted crossing", "shared corner":
				a, b := g.AddNode(layoutgraph.NewNode(3, 20, 20)), g.AddNode(layoutgraph.NewNode(4, 20, 20))
				a.TopLeft, b.TopLeft = geo.NewPoint(390, 150), geo.NewPoint(390, 310)
				fixed := g.Connect(a, b)
				fixed.Points = shortcutTestPoints(400, 170, 400, 310)
				switch tc {
				case "existing crossing":
					a.TopLeft.X, b.TopLeft.X = 190, 190
					fixed.Points = shortcutTestPoints(200, 170, 200, 310)
				case "shifted crossing":
					b.TopLeft.Y = 450
					fixed.Points = shortcutTestPoints(400, 170, 400, 250, 400, 350, 400, 450)
				case "shared corner":
					a.TopLeft.X, b.TopLeft.X, b.TopLeft.Y = 290, 290, 450
					fixed.Points = shortcutTestPoints(300, 170, 300, 450)
				case "distant stroke":
					a.TopLeft.X, b.TopLeft.X = 690, 710
					fixed.Points = shortcutTestPoints(700, 170, 720, 310)
					fixed.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "4"}
				}
				defer captureExactRouteTest(fixed).assertRestored(t)
			case "explicit":
				e.KeepExplicit = true
			case "canceled":
				cancel()
			}
			err = shortenGridTurns(g, g.Edges[:1], labels, settled, guard)
			if !errors.Is(err, ctx.Err()) || guard.limit != limit {
				t.Fatalf("error %v, limit %d", err, guard.limit)
			}
			if tc == "clear" || tc == "distant stroke" || tc == "existing crossing" || tc == "shifted crossing" {
				if len(e.Points) != 3 || *e.Points[1] != (geo.Point{X: 550, Y: 250}) {
					t.Fatalf("expected one direct turn, got %s", geo.Points(e.Points).ToString())
				}
			} else {
				before.assertRestored(t)
			}
		})
	}
}

// A crossing may slide along one straight run, including across
// subdivisions. A crossing elsewhere on the same edge is no substitute.
// Exercise both axes and travel directions. A turn can be clear of a
// nearby panel even though the ordinary 40px channel would not fit.
func TestSettledGridTurns(t *testing.T) {
	for _, gap := range []int{2, 6, 12, 39, 40} {
		for _, transpose := range []bool{false, true} {
			for _, reverse := range []bool{false, true} {
				t.Run(fmt.Sprintf("gap=%d/transpose=%t/reverse=%t", gap, transpose, reverse), func(t *testing.T) {
					g, e := shortcutTestGraph()
					n := g.AddNode(layoutgraph.NewNode(3, 40, 25))
					n.TopLeft = geo.NewPoint(380, 250+float64(gap))
					e.From.GridCell = true
					e.Points = shortcutTestPoints(100, 250, 200, 250, 200, 350, 550, 350, 550, 100)
					want := geo.Point{X: 550, Y: 250}
					if transpose {
						for _, n := range g.Nodes {
							n.TopLeft.X, n.TopLeft.Y = n.TopLeft.Y, n.TopLeft.X
							n.Width, n.Height = n.Height, n.Width
						}
						for _, p := range e.Points {
							p.X, p.Y = p.Y, p.X
						}
						want.X, want.Y = want.Y, want.X
					}
					if reverse {
						e.From, e.To = e.To, e.From
						slices.Reverse(e.Points)
					}
					guard, _ := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
					original := captureExactRouteTest(e)
					if err := shortenGridTurns(g, g.Edges, nil, true, guard); err != nil {
						t.Fatal(err)
					}
					if gap < 6 {
						original.assertRestored(t)
					} else if len(e.Points) != 3 || *e.Points[1] != want {
						t.Fatalf("expected one turn at %v, got %s", want, geo.Points(e.Points).ToString())
					}
				})
			}
		}
	}
}

// Spacing can collapse the middle leg of two neighboring bends.
func TestCollapsedGridTurns(t *testing.T) {
	path := shortcutTestPoints(550, 450, 550, 360, 210, 360, 210, 365, 210, 365, 210, 230, 170, 230)
	guard, _ := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
	got, err := removeDuplicatePointsGuarded(path, guard)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []*geo.Point{path[0], path[1], path[2], path[5], path[6]}) {
		t.Fatalf("left a folded segment: %s", geo.Points(got).ToString())
	}
}

// A crossing may slide along one straight run, including across
// subdivisions. A crossing elsewhere on the same edge is no substitute.
func TestGridTurnContacts(t *testing.T) {
	before := shortcutTestPoints(0, 0, 80, 0, 80, 100, 150, 100, 220, 100)
	after := shortcutTestPoints(0, 0, 150, 0, 220, 0)
	other := shortcutTestPoints(150, -60, 150, 0, 150, 100, 150, 140)
	for _, tc := range []struct {
		name            string
		old, next, wire []*geo.Point
		want            bool
	}{
		{"same run", before, after, other, true},
		{"past a bend", before, after, shortcutTestPoints(150, -60, 150, 50, 125, 50, 125, 140), false},
		{"inside marker", before, after, shortcutTestPoints(150, -12, 150, 140), false},
		{"near miss", before, after, shortcutTestPoints(150, -60, 150, -4), false},
		{"reversed", before, shortcutTestPoints(220, 0, 0, 0), other, false},
		{"two for one", before, shortcutTestPoints(0, 0, 200, 0, 200, -80, -30, -80, -30, 30, 220, 30), other, false},
		{"shared corner and crossing", shortcutTestPoints(0, 0, 150, 0, 150, 50, 75, 50, 75, 100, 220, 100), after, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard, _ := newRouteWorkGuard(t.Context(), tc.name, maxRouteStageWorkUnits)
			ok, err := shortcutContacts(tc.old, tc.next, tc.wire, 6, 16, guard)
			if err != nil || ok != tc.want {
				t.Fatalf("safe=%v want=%v err=%v", ok, tc.want, err)
			}
		})
	}
	guard, _ := newRouteWorkGuard(t.Context(), "ordinary shortcut", maxRouteStageWorkUnits)
	if ok, err := shortcutContactsPreserved(before, after, other, guard); err != nil || ok {
		t.Fatalf("ordinary shortcut moved a crossing: safe=%v err=%v", ok, err)
	}
}

// The coordinates are sorted and deduplicated by detourLanes. A route
// can use a lane exactly at the clearance limit on either side.
func TestInnerGridLanes(t *testing.T) {
	for _, tc := range []struct {
		from, to, size float64
		want           []float64
	}{
		{12, 28, 20, []float64{12, 15, 28}},
		{28, 12, 20, []float64{12, 15, 28}},
		{12, 15, 19, []float64{12, 15}},
		{11, 28, 20, nil},
		{12, 29, 20, nil},
		{12, 12, 3, nil},
		{12, 12, 4, []float64{12}},
	} {
		lanes := []float64{-40, 11, 12, 15, 28, 29, 50}
		got := innerGridLanes(lanes, 10, tc.size, tc.from, tc.to)
		if !slices.Equal(got, tc.want) {
			t.Errorf("centers (%g, %g), size %g: got %v, want %v", tc.from, tc.to, tc.size, got, tc.want)
		}
	}
}

// A projected branch can disappear when it attaches to its real host.
// The first pass reports the opportunity without altering the host.
func TestGridTurnTrial(t *testing.T) {
	g, e := shortcutTestGraph()
	e.From.GridCell = true
	e.Points = shortcutTestPoints(100, 250, 300, 250, 300, 350, 550, 350, 550, 100)
	before := captureExactRouteTest(e)
	run := func(trial *GridTurnTrial) {
		ctx := WithGridTurnTrial(t.Context(), trial)
		guard, err := newRouteWorkGuard(ctx, "grid", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		if err := shortenGridTurns(g, g.Edges, nil, true, guard); err != nil {
			t.Fatal(err)
		}
	}
	trial := new(GridTurnTrial)
	run(trial)
	before.assertRestored(t)
	if !trial.Available.Load() {
		t.Fatal("missed a safe trial")
	}
	run(&GridTurnTrial{Apply: true})
	if len(e.Points) != 3 {
		t.Fatal("did not apply the trial")
	}
}

func TestGridReturnCaption(t *testing.T) {
	g, e := shortcutTestGraph()
	a, b := g.AddNode(layoutgraph.NewNode(3, 20, 20)), g.AddNode(layoutgraph.NewNode(4, 20, 20))
	other := g.Connect(a, b)
	other.Points = shortcutTestPoints(200, 268, 300, 268)
	shortcut := gridShortcut{edge: e, points: shortcutTestPoints(100, 250, 550, 250, 550, 100), kind: gridMovedPorts}
	guard, _ := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
	for _, caption := range []bool{false, true} {
		if caption {
			other.Label = &layoutgraph.Label{Text: "sync", Width: 40, Height: 20}
		}
		ok, err := gridShortcutClear(g, shortcut, guard.limit, guard)
		if err != nil || ok == caption {
			t.Fatalf("caption=%t: clear=%t, err=%v", caption, ok, err)
		}
	}
}
