package routing

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestFanRankBlocksUseTheDrawnFrames(t *testing.T) {
	g, add := corridorFixture()
	outer, left, right := add(0, 0, 500, 500), add(20, 40, 140, 160), add(240, 40, 140, 160)
	inner, a, b := add(30, 60, 90, 100), add(40, 75, 40, 40), add(260, 75, 40, 40)
	g.AddNodeToContainer(outer, left)
	g.AddNodeToContainer(outer, right)
	g.AddNodeToContainer(left, inner)
	g.AddNodeToContainer(inner, a)
	g.AddNodeToContainer(right, b)
	// A placement vessel can give a member a different effective container.
	// Route ports and ranks belong to the frames the wire actually crosses.
	vessel := add(250, 60, 100, 100)
	g.AddNodeToContainer(right, vessel)
	a.Cluster = &layoutgraph.Cluster{Vessel: vessel}
	l, r := fanRankBlocks(g.Connect(a, b))
	if l != left || r != right {
		t.Fatal("expected the two sibling frames in the outer scope")
	}
}

func TestNestedChannelsFollowRankInEitherDeclarationOrder(t *testing.T) {
	for _, arrow := range []layoutgraph.Arrowhead{layoutgraph.TriangleArrowhead, layoutgraph.NoArrowhead} {
		t.Run(string(arrow), func(t *testing.T) {
			g, add := corridorFixture()
			hub := add(0, 0, 80, 60)
			child := func(x float64) *layoutgraph.Node {
				frame := add(x-40, 140, 80, 100)
				n := add(x-20, 160, 40, 40)
				g.AddNodeToContainer(frame, n)
				frame.Hierarchy.Levels()[frame] = 1
				return n
			}
			// Both peers follow the hub in rank order. The first edge was
			// written from child to hub and has no unique semantic source.
			back := g.Connect(child(-110), hub)
			back.SourceArrowhead, back.TargetArrowhead = arrow, arrow
			back.Points = shortcutTestPoints(-110, 160, -110, 30, 0, 30)
			forward := g.Connect(hub, child(190))
			forward.TargetArrowhead = layoutgraph.TriangleArrowhead
			forward.Points = shortcutTestPoints(80, 30, 190, 30, 190, 160)

			if err := RouteNestedChannels(t.Context(), g, nil, false); err != nil {
				t.Fatal(err)
			}
			a, b := back.Points, forward.Points
			if len(a) != 4 || len(b) != 4 || *a[0] != (geo.Point{X: -110, Y: 160}) || a[3].Y != 60 || b[0].Y != 60 {
				t.Fatalf("wrong terminal faces or traversal: %s and %s", geo.Points(a).ToString(), geo.Points(b).ToString())
			}
			if a[1].Y != b[1].Y || back.SourceArrowhead != arrow || back.TargetArrowhead != arrow {
				t.Fatalf("missing shared turn or changed arrowheads: %s and %s", geo.Points(a).ToString(), geo.Points(b).ToString())
			}

			// Half a pixel off the right-hand centerline still hits its stroke.
			// Try the new extension, then the part freed by the old rounded turn.
			blocker := add(190.5, 64, 2, 2)
			oldBack, oldForward := captureExactRouteTest(back), captureExactRouteTest(forward)
			for _, y := range []float64{64, b[2].Y + 2} {
				blocker.TopLeft.Y = y
				if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
					t.Fatal(err)
				}
				if oldBack.changed() || oldForward.changed() {
					t.Fatalf("changed a cross-frame pair whose shaft is blocked at y=%g", y)
				}
			}
			blocker.TopLeft.X += 200
			// Neither the boxes nor the centerline of this wire touches the
			// proposal, but the two 2px strokes overlap by half a pixel.
			wire := g.Connect(add(191.5, 64, 4, 4), add(191.5, 82, 4, 4))
			wire.Points = shortcutTestPoints(191.5, 68, 191.5, 82)
			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			if oldBack.changed() || oldForward.changed() {
				t.Fatal("installed a cross-frame pair over another wire's stroke")
			}
			wire.From.TopLeft.X += 4
			wire.To.TopLeft.X += 4
			for _, p := range wire.Points {
				p.X += 4
			}
			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			left, right := back.Points, forward.Points
			if len(left) != 3 || len(right) != 3 || *left[0] != *a[0] || *right[2] != *b[3] ||
				*left[2] != (geo.Point{X: 0, Y: 30}) || *right[0] != (geo.Point{X: 80, Y: 30}) {
				t.Fatalf("want one bend each with original frame entrances, got %s and %s", geo.Points(left).ToString(), geo.Points(right).ToString())
			}
		})
	}
}

// Each case gives the width of a shape that starts at x=0, the left edge and
// width of a lower one in a frame, and where the connection between them should
// leave and arrive.
func TestNestedChannelsKeepOffCorners(t *testing.T) {
	for _, tc := range []struct {
		name                string
		width, toX, toWidth float64
		leave, arrive       float64
	}{
		// The sides share 22 px, so straight is at most 11 px from a corner. The
		// middles are 16 px apart, just enough for a bend.
		{"bends between the middles", 38, 16, 38, 19, 35},
		// Halfway between the middles is 8 px from a corner, but 12 px fits.
		{"runs straight farther in", 100, 47, 26, 59, 59},
		{"runs straight to the middle of a short side", 80, 20, 14, 27, 27},
		// The middles are 15 px apart. Halfway is 7.5 px from a corner.
		{"runs straight 8 px from a corner, not with a tiny bend", 44, 22, 30, 30, 30},
		// The same on a side under 24 px, where a third of the side is the limit.
		{"runs straight a third along a short side", 44, 27, 18, 33, 33},
	} {
		for _, align := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/align=%t", tc.name, align), func(t *testing.T) {
				g, add := corridorFixture()
				from := add(0, 0, tc.width, 60)
				frame := add(tc.toX-40, 140, tc.toWidth+80, 100)
				to := add(tc.toX, 160, tc.toWidth, 40)
				g.AddNodeToContainer(frame, to)
				frame.Hierarchy.Levels()[frame] = 1
				e := g.Connect(from, to)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead

				if err := RouteNestedChannels(t.Context(), g, nil, align); err != nil {
					t.Fatal(err)
				}
				points := 4
				if tc.leave == tc.arrive {
					points = 2
				}
				p := e.Points
				if len(p) != points || math.Abs(p[0].X-tc.leave) > 1e-9 || math.Abs(p[len(p)-1].X-tc.arrive) > 1e-9 {
					t.Fatalf("got %s, want %d points from x=%g to x=%g", geo.Points(p).ToString(), points, tc.leave, tc.arrive)
				}
			})
		}
	}
}

// A port may come nearer a corner to avoid a tiny bend, but not nearer the port
// beside it. Two connections leave a 44 px side at x=14.7 and x=29.3. The second
// one leads to x=16, so straight it would run right beside the first.
func TestNestedChannelsKeepPortsApart(t *testing.T) {
	for _, mirror := range []float64{1, -1} {
		t.Run(fmt.Sprintf("mirror=%g", mirror), func(t *testing.T) {
			g, add := corridorFixture()
			centered := func(x, y, width, height float64) *layoutgraph.Node {
				return add(mirror*x-width/2, y, width, height)
			}
			from := centered(22, 0, 44, 40)
			frame := centered(0, 140, 160, 100)
			frame.Hierarchy.Levels()[frame] = 1
			for _, to := range []*layoutgraph.Node{centered(-40, 160, 40, 40), centered(16, 160, 20, 40)} {
				g.AddNodeToContainer(frame, to)
				g.Connect(from, to).TargetArrowhead = layoutgraph.TriangleArrowhead
			}

			if err := RouteNestedChannels(t.Context(), g, nil, false); err != nil {
				t.Fatal(err)
			}
			p := g.Edges[1].Points
			if len(p) != 4 || math.Abs(p[0].X-mirror*88/3) > 1e-9 || p[3].X != mirror*16 {
				t.Fatalf("got %s", geo.Points(p).ToString())
			}
		})
	}
}

// Three arrowheads fill a 48 px side, 16 px apart. The middle connection could
// run straight at x=19, but there its arrowhead would overlap the one at x=8.
func TestNestedChannelsKeepArrowheadsApart(t *testing.T) {
	g, add := corridorFixture()
	frame := add(-40, 140, 128, 100)
	to := add(0, 160, 48, 40)
	g.AddNodeToContainer(frame, to)
	frame.Hierarchy.Levels()[frame] = 1
	for _, from := range []*layoutgraph.Node{add(-100, 0, 80, 40), add(-10, 0, 41, 40), add(40, 0, 80, 40)} {
		g.Connect(from, to).TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	if err := RouteNestedChannels(t.Context(), g, nil, true); err != nil {
		t.Fatal(err)
	}
	for i, x := range []float64{8, 24, 40} {
		if p := g.Edges[i].Points; len(p) != 4 || math.Abs(p[3].X-x) > 1e-9 {
			t.Errorf("connection %d: got %s, want it to bend and arrive at x=%g", i, geo.Points(p).ToString(), x)
		}
	}
}

// Two shapes each reach 20 px along one end of the 44 px side they connect to.
// Their connections bend, unless ports may slide again, as in a row of frames.
// On a side this crowded they may then come as near as 8 px to its corners. Four
// connections only fit on a 34 px side if they come as near as 5 px. If they
// could not, no port beside them would slide.
func TestNestedChannelsOnCrowdedSide(t *testing.T) {
	for _, tails := range []bool{false, true} {
		for _, align := range []bool{false, true} {
			t.Run(fmt.Sprintf("tails=%t/align=%t", tails, align), func(t *testing.T) {
				g, add := corridorFixture()
				crowded := []*layoutgraph.Node{add(59, 0, 44, 40)}
				others := []*layoutgraph.Node{add(-1, 0, 80, 40), add(83, 0, 80, 40)}
				from, to := others, crowded
				if tails {
					from, to = to, from
				}
				frame := add(-40, 140, 510, 100)
				for _, n := range to {
					n.TopLeft.Y = 160
					g.AddNodeToContainer(frame, n)
				}
				frame.Hierarchy.Levels()[frame] = 1
				for _, a := range from {
					for _, b := range to {
						g.Connect(a, b).TargetArrowhead = layoutgraph.TriangleArrowhead
					}
				}
				small := add(300, 0, 34, 40)
				for _, x := range []float64{190, 250, 330, 390} {
					n := add(x, 160, 40, 40)
					g.AddNodeToContainer(frame, n)
					g.Connect(small, n).TargetArrowhead = layoutgraph.TriangleArrowhead
				}

				if err := RouteNestedChannels(t.Context(), g, nil, align); err != nil {
					t.Fatal(err)
				}
				// 8 px from the corners of the crowded side, at 59 and 103.
				for i, x := range []float64{67, 95} {
					p := g.Edges[i].Points
					if align && (len(p) != 2 || math.Abs(p[0].X-x) > 1e-9) || !align && len(p) != 4 {
						t.Errorf("connection %d: got %s", i, geo.Points(p).ToString())
					}
				}
				if x := g.Edges[2].Points[0].X; align && math.Abs(x-305) > 1e-9 {
					t.Errorf("first of the four leaves at x=%g", x)
				}
			})
		}
	}
}

func TestNestedChannelsAvoidSiblingModifierExtrusion(t *testing.T) {
	run := func(sibling3D bool) []*geo.Point {
		g, add := corridorFixture()
		hub := add(0, 0, 80, 60)
		frame := add(150, 140, 80, 100)
		target := add(170, 160, 40, 40)
		g.AddNodeToContainer(frame, target)
		frame.Hierarchy.Levels()[frame] = 1

		// Place a sibling leaf just below the channel midpoint y=100: its base
		// box starts at y=106 (clear of y=100), while its 15px 3D roof reaches
		// y=91..106 right across the horizontal channel leg at y=100.
		sib := add(80, 106, 50, 40)
		sib.Is3D = sibling3D

		edge := g.Connect(hub, target)
		edge.TargetArrowhead = layoutgraph.TriangleArrowhead
		orig := shortcutTestPoints(80, 30, 190, 30, 190, 160)
		edge.Points = orig

		if err := RouteNestedChannels(t.Context(), g, nil, false); err != nil {
			t.Fatal(err)
		}
		return edge.Points
	}

	// Non-vacuous control: without 3D roof, the channel installs at y=100 (4 points).
	if ctrl := run(false); len(ctrl) != 4 {
		t.Fatalf("control without 3D sibling expected 4-point channel route, got %s", geo.Points(ctrl).ToString())
	}
	// With 3D roof spanning y=91..106, RouteNestedChannels must reject the
	// colliding channel and leave the original 3-point route untouched.
	if got := run(true); len(got) != 3 {
		t.Fatalf("channel sliced through sibling 3D extrusion: got %s", geo.Points(got).ToString())
	}
}
