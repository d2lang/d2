package routing

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Three rows of boxes can share a stem in the incumbent. Give each branch
// its own port, or leave the entire family alone if one elbow is obstructed.
func TestSiblingFanPorts(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Top, geo.Bottom} {
		for _, scenario := range []string{"fork", "join", "blocked", "two facing", "narrow overlap", "unranked component"} {
			t.Run(dir.ToString()+"/"+scenario, func(t *testing.T) {
				g, add := corridorFixture()
				box := func(x, y, w, h float64) *layoutgraph.Node {
					diagonal := fromFlowCoordinates([]geo.Point{{X: x, Y: y}, {X: x + w, Y: y + h}}, dir, false)
					a, b := diagonal[0], diagonal[1]
					return add(min(a.X, b.X), min(a.Y, b.Y), math.Abs(b.X-a.X), math.Abs(b.Y-a.Y))
				}
				hubHalf := 30.
				if scenario == "two facing" {
					hubHalf = 50
				}
				hub := box(-36, -hubHalf, 72, 2*hubHalf)
				if scenario == "blocked" {
					box(-8, -80, 16, 20)
				}
				ys := []float64{-95, 0, 95}
				if scenario == "two facing" {
					ys = []float64{-35, 35, 135}
				} else if scenario == "narrow overlap" {
					ys = []float64{-30, 30, 135}
				}
				var edges []*layoutgraph.Edge
				var original [][]*geo.Point
				for i, y := range ys {
					peer := box(178, y-23, 64, 46)
					// Mix declarations of the same logical direction as a -> b and b <- a.
					reverseStorage := i%2 == 0
					a, b := hub, peer
					if reverseStorage {
						a, b = b, a
					}
					e := g.Connect(a, b)
					if reverseStorage == (scenario == "join") {
						e.TargetArrowhead = layoutgraph.TriangleArrowhead
					} else {
						e.SourceArrowhead = layoutgraph.TriangleArrowhead
					}
					points := []geo.Point{{X: 36, Y: 0}, {X: 178, Y: y}}
					if y != 0 {
						points = []geo.Point{{X: 36, Y: 0}, {X: 104, Y: 0}, {X: 104, Y: y}, {X: 178, Y: y}}
					}
					e.Points = fromFlowCoordinates(points, dir, reverseStorage)
					edges = append(edges, e)
					original = append(original, slices.Clone(e.Points))
				}
				if scenario == "unranked component" {
					for _, n := range g.Nodes {
						n.Hierarchy = nil
					}
					// Ranking one component must leave a disconnected fork alone.
					mid := box(800, 0, 60, 60)
					for _, y := range []float64{-36, 96} {
						tip := box(920, y-16, 32, 32)
						e := g.Connect(mid, tip)
						e.TargetArrowhead = layoutgraph.TriangleArrowhead
						e.Points = fromFlowCoordinates([]geo.Point{{X: 860, Y: 30}, {X: 890, Y: 30}, {X: 890, Y: y}, {X: 920, Y: y}}, dir, false)
					}
				}
				if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
					t.Fatal(err)
				}
				ports := map[geo.Point]bool{}
				straight, bends := 0, 0
				for i, e := range edges {
					if (scenario == "blocked" || scenario == "unranked component") && !slices.Equal(original[i], e.Points) {
						t.Fatalf("obstruction displaced branch %d", i)
					}
					if scenario == "narrow overlap" && crampedFanEdge(e) {
						t.Fatalf("branch %d has a cramped endpoint after rerouting", i)
					}
					p, _ := fanEndpoint(e, hub)
					ports[*p] = true
					if len(e.Points) == 2 {
						straight++
					}
					bends += shortcutBends(e.Points)
				}
				wantPorts, wantStraight, wantBends := 3, 1, 2
				switch scenario {
				case "blocked", "unranked component":
					wantPorts, wantStraight, wantBends = 1, 1, 4
				case "two facing":
					wantStraight, wantBends = 2, 1
				case "narrow overlap":
					wantStraight, wantBends = 0, 5
				}
				if len(ports) != wantPorts || straight != wantStraight || bends != wantBends {
					t.Errorf("ports / straight branches / bends = %d / %d / %d, want %d / %d / %d", len(ports), straight, bends, wantPorts, wantStraight, wantBends)
				}
			})
		}
	}
}

// With 16px of overlap the best straight connection clears each corner by
// only 8px. Two side exits per face leave the four peers a mirror-symmetric
// row of single elbows. An explicitly narrow hub cannot fit those side exits.
func TestSiblingFanCornerSetback(t *testing.T) {
	for _, width := range []float64{72, 24} {
		g, add := corridorFixture()
		hub := add(-width/2, -26, width, 52)
		var edges []*layoutgraph.Edge
		for _, y := range []float64{-108, -36, 36, 108} {
			peer := add(178, y-26, 64, 52)
			e := g.Connect(hub, peer)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			if math.Abs(y) == 36 {
				lane := math.Copysign(18, y)
				e.Points = shortcutTestPoints(width/2, lane, 178, lane)
			} else {
				e.Points = shortcutTestPoints(0, math.Copysign(26, y), 0, y, 178, y)
			}
			edges = append(edges, e)
		}
		if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
			t.Fatal(err)
		}
		for i, e := range edges {
			if width == 24 {
				if crampedFanEdge(e) {
					t.Fatal("a side port was squeezed next to a corner")
				}
				wantPoints := 3
				if i == 1 || i == 2 {
					wantPoints = 4
				}
				if len(e.Points) != wantPoints {
					t.Errorf("narrow hub, branch %d: got %v", i, e.Points)
				}
				continue
			}
			lane := []float64{-108, -46, 46, 108}[i]
			slot := []float64{-8, 8, 8, -8}[i]
			want := shortcutTestPoints(slot, math.Copysign(26, lane), slot, lane, 178, lane)
			if !slices.EqualFunc(e.Points, want, func(a, b *geo.Point) bool { return *a == *b }) {
				t.Errorf("branch %d: got %v, want %v", i, e.Points, want)
			}
		}
	}
}

// Preserve the peer midpoint when it fits on the hub. For partial overlap,
// bisect the overlap so both endpoints get the largest possible setback.
func TestSiblingFanStraightSetback(t *testing.T) {
	g, add := corridorFixture()
	hub := add(-36, -48, 72, 96)
	for _, span := range [][2]float64{{-106, -10}, {8, 32}} {
		peer := add(178, span[0], 64, span[1]-span[0])
		e := g.Connect(hub, peer)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		mid := (span[0] + span[1]) / 2
		e.Points = shortcutTestPoints(36, 0, 104, 0, 104, mid, 178, mid)
	}
	if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
		t.Fatal(err)
	}
	for i, e := range g.Edges {
		want := []float64{-29, 20}[i]
		if len(e.Points) != 2 || e.Points[0].Y != want || e.Points[1].Y != want {
			t.Errorf("branch %d: want a straight at %g, got %v", i, want, e.Points)
		}
	}
}

// The same mixed pair admits two reflected Ls or two reflected doglegs.
// The lower side exit and the forward turn can be blocked independently.
func TestSiblingFanPrefersFewerClearBends(t *testing.T) {
	for _, tc := range []struct {
		name      string
		markerX   float64
		blockSide bool
		twoWay    bool
		wantBends int // -1 keeps the asymmetric original.
	}{
		{"both clear", 400, false, false, 1},
		{"reversed two-way branch", 400, false, true, 1},
		{"diamond blocks dogleg", 128, false, false, 1},
		{"side exit blocked", 400, true, false, 2},
		{"both blocked", 128, true, false, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, add := corridorFixture()
			hub := add(0, -45, 60, 90)
			up := g.Connect(add(180, -130, 44, 40), hub)
			down := g.Connect(hub, add(180, 90, 44, 40))
			up.SourceArrowhead, down.TargetArrowhead = layoutgraph.TriangleArrowhead, layoutgraph.TriangleArrowhead
			hub.Hierarchy.Levels()[up.From], hub.Hierarchy.Levels()[down.To] = 1, 1
			if tc.twoWay {
				up.TargetArrowhead = layoutgraph.TriangleArrowhead
			}
			up.Points = shortcutTestPoints(180, -110, 30, -110, 30, -45)
			down.Points = shortcutTestPoints(60, 20, 120, 20, 120, 110, 180, 110)
			x := tc.markerX
			other := g.Connect(add(x-3, -95, 6, 6), add(x-3, -60, 6, 6))
			other.TargetArrowhead = "diamond"
			other.Points = shortcutTestPoints(x, -89, x, -60)
			if tc.blockSide {
				add(-4, 66, 68, 12)
			}
			u, d, fixed := captureExactRouteTest(up), captureExactRouteTest(down), captureExactRouteTest(other)

			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			if fixed.changed() {
				t.Fatal("moved the wire carrying the diamond")
			}
			if tc.wantBends < 0 {
				if u.changed() || d.changed() {
					t.Fatal("installed part of an obstructed fan")
				}
				return
			}
			if shortcutBends(up.Points) != tc.wantBends || shortcutBends(down.Points) != tc.wantBends || len(up.Points) != len(down.Points) {
				t.Fatalf("want %d bend(s) per branch, got %s and %s", tc.wantBends, geo.Points(up.Points).ToString(), geo.Points(down.Points).ToString())
			}
			for i, p := range up.Points {
				q := down.Points[len(down.Points)-1-i] // the first branch was declared in reverse
				if p.X != q.X || p.Y != -q.Y {
					t.Errorf("vertices %s and %s are not reflected", p.ToString(), q.ToString())
				}
			}
		})
	}
}

func TestSiblingFanBalancesWireAndBendsAtEqualReflection(t *testing.T) {
	for _, tc := range []struct {
		name             string
		hubDepth, lowerY float64
		wantBends        int
	}{
		// The off-center peers give both pairs the same reflection error.
		{"off-center peers", 60, 160, 1},
		// The pairs reflect perfectly, but two side exits on this deep hub
		// would add 136px of wire to save only two bends.
		{"deep hub", 180, 110, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, add := corridorFixture()
			hub := add(0, -45, tc.hubDepth, 90)
			for _, y := range []float64{-110, tc.lowerY} {
				e := g.Connect(add(300, y-20, 44, 40), hub)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				slot := math.Copysign(23, y)
				e.Points = shortcutTestPoints(300, y, 240, y, 240, slot, tc.hubDepth, slot)
			}
			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			for _, e := range g.Edges {
				if bends := shortcutBends(e.Points); bends != tc.wantBends {
					t.Errorf("want %d bends, got %v", tc.wantBends, geo.Points(e.Points))
				}
			}
		})
	}
}

func TestFanReflectionIgnoresStraightWaypoints(t *testing.T) {
	g, add := corridorFixture()
	hub := add(0, -45, 60, 90)
	up := g.Connect(add(180, -130, 44, 40), hub)
	down := g.Connect(hub, add(180, 90, 44, 40))
	up.Points = shortcutTestPoints(180, -110, 30, -110, 30, -45)
	down.Points = shortcutTestPoints(30, 45, 30, 80, 30, 110, 80, 110, 180, 110)
	edges := []*layoutgraph.Edge{up, down}
	track := &nestedTrack{dir: geo.Right}
	if got := fanReflectionError(hub, edges, nil, track); got != 0 {
		t.Fatalf("reflected Ls with different waypoints: error %g, want 0", got)
	}
	down.Points = shortcutTestPoints(60, 20, 120, 20, 120, 110, 180, 110)
	if got := fanReflectionError(hub, edges, nil, track); !math.IsInf(got, 1) {
		t.Fatalf("one elbow and two elbows: error %g, want +Inf", got)
	}
}

// A narrow peer can sit within a taller hub's transverse span and still have
// no space for the compact planner's marker. An elbow from the top face must
// turn above that face even if a different branch blocks the interior trial.
func TestSiblingFanCannotTurnBackIntoItsHub(t *testing.T) {
	g, add := corridorFixture()
	hub := add(0, 0, 100, 177)
	for _, row := range [][2]float64{{-93, 123}, {70, 13}, {89, 19}} {
		peer := add(325, row[0], 74, row[1])
		e := g.Connect(hub, peer)
		e.SourceArrowhead = layoutgraph.TriangleArrowhead
		y := row[0] + row[1]/2
		e.Points = shortcutTestPoints(100, 88.5, 160, 88.5, 160, y, 325, y)
	}
	add(45, -21, 10, 14)
	if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
		t.Fatal(err)
	}
	for _, e := range hub.Edges {
		p, q := fanEndpoint(e, hub)
		if fanFace(hub, p, q) == geo.NONE {
			t.Errorf("branch %d enters its own hub: %v → %v", e.To.ID, *p, *q)
		}
	}
}

// A balanced six-way fork can use all three exposed faces while keeping
// both center branches on-axis at their peers. Four leaves already have a
// balanced pair of side exits and do not justify the additional bends.
func TestSiblingFanDistributesCrowdedFaces(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Top, geo.Bottom} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, add := corridorFixture()
			box := func(x, y, w, h float64) *layoutgraph.Node {
				d := fromFlowCoordinates([]geo.Point{{X: x, Y: y}, {X: x + w, Y: y + h}}, dir, false)
				a, b := d[0], d[1]
				return add(min(a.X, b.X), min(a.Y, b.Y), math.Abs(b.X-a.X), math.Abs(b.Y-a.Y))
			}
			hub := box(-48, -26, 96, 52)
			for i, y := range []float64{-180, -108, -36, 36, 108, 180} {
				peer := box(150, y-26, 64, 52)
				e := g.Connect(hub, peer)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				sideX := []float64{-16, 0, 16, 16, 0, -16}[i]
				end := y
				if math.Abs(y) == 36 {
					end = math.Copysign(46, y)
				}
				e.Points = fromFlowCoordinates([]geo.Point{{X: sideX, Y: math.Copysign(26, y)}, {X: sideX, Y: end}, {X: 150, Y: end}}, dir, false)
			}
			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			if peak := siblingPeakFaceLoad(hub, hub.Edges); peak != 2 {
				t.Fatalf("maximum face load = %d, want 2", peak)
			}
			track := nestedTrack{dir: dir}
			for i, e := range hub.Edges {
				if crampedFanEdge(e) {
					t.Fatalf("branch %d has a cramped attachment", i)
				}
				want := 3
				if i == 2 || i == 3 {
					want = 4
					peer := hub.Adjacent(e)
					end, _ := fanEndpoint(e, peer)
					if channelCoordinate(end, dir.IsVertical()) != track.face(peer, false, .5).Y {
						t.Fatalf("branch %d misses peer midpoint", i)
					}
				}
				if len(e.Points) != want {
					t.Fatalf("branch %d: got %d points, want %d", i, len(e.Points), want)
				}
			}
		})
	}
}

// Already-straight branches on a compact hub whose incumbent port sits closer
// than fanMarkerPitch (but at least fanMarkerPitch/2) to one corner still
// reflect symmetrically instead of staying lopsided.
func TestFitReflectedStraightLanesCompactStraightHub(t *testing.T) {
	g, add := corridorFixture()
	hub := add(62, 104, 71, 44)
	left := add(0, 0, 94, 44)
	right := add(114, 0, 70, 44)
	e1 := g.Connect(hub, left)
	e1.SourceArrowhead = layoutgraph.TriangleArrowhead
	e1.Points = shortcutTestPoints(86, 104, 86, 44)
	e2 := g.Connect(hub, right)
	e2.SourceArrowhead = layoutgraph.TriangleArrowhead
	e2.Points = shortcutTestPoints(122, 104, 122, 44)

	if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
		t.Fatal(err)
	}
	center := hub.TopLeft.X + hub.Width/2
	if len(e1.Points) != 2 || len(e2.Points) != 2 {
		t.Fatalf("want straight branches, got %v and %v", geo.Points(e1.Points), geo.Points(e2.Points))
	}
	if math.Abs(e1.Points[0].X+e2.Points[0].X-2*center) > 1 {
		t.Fatalf("compact hub branches %v and %v do not reflect about x=%g", e1.Points[0], e2.Points[0], center)
	}
}

func TestSiblingFanWithSelfLoops(t *testing.T) {
	t.Run("unrelated loop preserves fan refinement", func(t *testing.T) {
		for _, arrow := range []layoutgraph.Arrowhead{layoutgraph.TriangleArrowhead, layoutgraph.Arrowhead("diamond")} {
			g, add := corridorFixture()
			hub := add(0, 100, 159, 164)
			b := add(2, 344, 39, 44)
			c := add(61, 344, 39, 44)
			d := add(120, 344, 40, 44)
			z := add(61, 30, 38, 44)

			eb := g.Connect(hub, b)
			eb.TargetArrowhead = layoutgraph.TriangleArrowhead
			eb.Points = shortcutTestPoints(21, 264, 21, 304, 21, 344)
			ec := g.Connect(hub, c)
			ec.TargetArrowhead = layoutgraph.TriangleArrowhead
			ec.Points = shortcutTestPoints(80, 264, 80, 304, 81, 304, 81, 344)
			ed := g.Connect(hub, d)
			ed.TargetArrowhead = layoutgraph.TriangleArrowhead
			ed.Points = shortcutTestPoints(110, 264, 110, 324, 139, 324, 139, 344)

			loop := g.Connect(z, z)
			loop.TargetArrowhead = arrow
			loopPts := shortcutTestPoints(61, 41, 31, 41, 31, 0, 71, 0, 71, 30)
			loop.Points = slices.Clone(loopPts)

			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			for _, e := range []*layoutgraph.Edge{eb, ec, ed} {
				if len(e.Points) != 2 || e.Points[0].X != e.Points[1].X {
					t.Fatalf("arrow=%s: expected straight branch, got %v", arrow, geo.Points(e.Points))
				}
			}
			if !slices.EqualFunc(loop.Points, loopPts, func(p, q *geo.Point) bool { return *p == *q }) {
				t.Fatalf("arrow=%s: self-loop route was modified: %v", arrow, geo.Points(loop.Points))
			}
		}
	})

	t.Run("hub self-loop does not block fan group", func(t *testing.T) {
		g, add := corridorFixture()
		hub := add(0, 100, 159, 164)
		b := add(2, 344, 39, 44)
		c := add(61, 344, 39, 44)
		d := add(120, 344, 40, 44)

		eb := g.Connect(hub, b)
		eb.TargetArrowhead = layoutgraph.TriangleArrowhead
		eb.Points = shortcutTestPoints(21, 264, 21, 304, 21, 344)
		ec := g.Connect(hub, c)
		ec.TargetArrowhead = layoutgraph.TriangleArrowhead
		ec.Points = shortcutTestPoints(80, 264, 80, 304, 81, 304, 81, 344)
		ed := g.Connect(hub, d)
		ed.TargetArrowhead = layoutgraph.TriangleArrowhead
		ed.Points = shortcutTestPoints(110, 264, 110, 324, 139, 324, 139, 344)

		loop := g.Connect(hub, hub)
		loop.TargetArrowhead = layoutgraph.TriangleArrowhead
		loopPts := shortcutTestPoints(0, 130, -30, 130, -30, 70, 30, 70, 30, 100)
		loop.Points = slices.Clone(loopPts)

		if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
			t.Fatal(err)
		}
		for _, e := range []*layoutgraph.Edge{eb, ec, ed} {
			if len(e.Points) != 2 || e.Points[0].X != e.Points[1].X {
				t.Fatalf("expected straight branch despite top-left hub loop, got %v", geo.Points(e.Points))
			}
		}
		if !slices.EqualFunc(loop.Points, loopPts, func(p, q *geo.Point) bool { return *p == *q }) {
			t.Fatalf("hub self-loop was modified: %v", geo.Points(loop.Points))
		}
	})

	t.Run("peer loop target arrowhead blocks colliding lane", func(t *testing.T) {
		for _, arrow := range []layoutgraph.Arrowhead{layoutgraph.TriangleArrowhead, layoutgraph.Arrowhead("diamond")} {
			g, add := corridorFixture()
			hub := add(0, 100, 159, 164)
			b := add(2, 344, 39, 44)
			c := add(61, 344, 39, 44)
			d := add(120, 344, 40, 44)

			eb := g.Connect(hub, b)
			eb.TargetArrowhead = layoutgraph.TriangleArrowhead
			eb.Points = shortcutTestPoints(32, 264, 32, 344)
			ec := g.Connect(hub, c)
			ec.TargetArrowhead = layoutgraph.TriangleArrowhead
			ec.Points = shortcutTestPoints(80, 264, 80, 344)
			ed := g.Connect(hub, d)
			ed.TargetArrowhead = layoutgraph.TriangleArrowhead
			ed.Points = shortcutTestPoints(138, 264, 138, 344)

			// Loop source exits b's left side; loop target arrow lands on b's top
			// right over the reflected candidate lane x=20.5.
			loop := g.Connect(b, b)
			loop.TargetArrowhead = arrow
			loop.Points = shortcutTestPoints(2, 355, -28, 355, -28, 314, 20, 314, 20, 344)

			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			if math.Abs(eb.Points[len(eb.Points)-1].X-20) < fanMarkerPitch/2 {
				t.Fatalf("arrow=%s: branch to b collided with peer loop target arrowhead at x=20: %v", arrow, geo.Points(eb.Points))
			}
		}
	})

	t.Run("directed forward fan fits reflected straight lanes before doglegs", func(t *testing.T) {
		g, add := corridorFixture()
		g.Directions = map[*layoutgraph.Node]geo.Orientation{nil: geo.Bottom}
		hub := add(0, 100, 159, 164)
		b := add(2, 344, 39, 44)
		c := add(61, 344, 39, 44)
		d := add(120, 344, 40, 44)

		eb := g.Connect(hub, b)
		eb.TargetArrowhead = layoutgraph.TriangleArrowhead
		eb.Points = shortcutTestPoints(21, 264, 21, 304, 21, 344)
		ec := g.Connect(hub, c)
		ec.TargetArrowhead = layoutgraph.TriangleArrowhead
		ec.Points = shortcutTestPoints(80, 264, 80, 304, 81, 304, 81, 344)
		ed := g.Connect(hub, d)
		ed.TargetArrowhead = layoutgraph.TriangleArrowhead
		ed.Points = shortcutTestPoints(110, 264, 110, 324, 139, 324, 139, 344)

		if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
			t.Fatal(err)
		}
		for _, e := range []*layoutgraph.Edge{eb, ec, ed} {
			if len(e.Points) != 2 || e.Points[0].X != e.Points[1].X {
				t.Fatalf("expected straight reflected branch on directed forward fan, got %v", geo.Points(e.Points))
			}
		}
		if math.Abs(eb.Points[0].X+ed.Points[0].X-hub.Width) > 1 || math.Abs(ec.Points[0].X-hub.Width/2) > 1 {
			t.Fatalf("branches %g, %g, %g do not reflect about hub center %g", eb.Points[0].X, ec.Points[0].X, ed.Points[0].X, hub.Width/2)
		}
	})
}
