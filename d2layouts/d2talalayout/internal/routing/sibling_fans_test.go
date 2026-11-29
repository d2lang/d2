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
