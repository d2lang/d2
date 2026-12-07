package routing

import (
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
