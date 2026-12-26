package routing

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func titleFixture(dir geo.Orientation, outer, inner float64) (*layoutgraph.Graph, *layoutgraph.Edge) {
	g := layoutgraph.NewGraph()
	add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		p := fromFlowCoordinates([]geo.Point{{X: x, Y: y}, {X: x + w, Y: y + h}}, dir, false)
		a, b := p[0], p[1]
		n := layoutgraph.NewNode(int64(len(g.Nodes)+1), math.Abs(b.X-a.X), math.Abs(b.Y-a.Y))
		n.TopLeft = geo.NewPoint(min(a.X, b.X), min(a.Y, b.Y))
		g.AddNewNodeToContainer(parent, n)
		return n
	}
	outside := add(nil, 0, -outer/2, 60, outer)
	frame := add(nil, 140, -160, 220, 320)
	inside := add(frame, 250, -inner/2, 70, inner)
	pos := map[geo.Orientation]label.Position{
		geo.Top: label.InsideBottomCenter, geo.Bottom: label.InsideTopCenter,
		geo.Left: label.InsideMiddleRight, geo.Right: label.InsideMiddleLeft,
	}[dir]
	frame.Label = &layoutgraph.Label{Text: "Title", Position: pos, Width: 30, Height: 90}
	if dir.IsVertical() {
		frame.Label.Width, frame.Label.Height = 90, 30
	}
	frame.Label.FixPosition()
	e := g.Connect(outside, inside)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	e.Points = fromFlowCoordinates([]geo.Point{{X: 60, Y: 0}, {X: 250, Y: 0}}, dir, false)
	return g, e
}

func TestFrameTitleApproaches(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Top, geo.Bottom, geo.Left, geo.Right} {
		for _, tc := range []struct {
			name         string
			outer, inner float64
			bends        int
		}{
			{"offset straight", 180, 200, 0},
			{"exit from side", 60, 200, 1},
			{"enter from side", 200, 60, 1},
			{"two side ports", 60, 80, 2},
		} {
			t.Run(dir.ToString()+"/"+tc.name, func(t *testing.T) {
				g, e := titleFixture(dir, tc.outer, tc.inner)
				frame := e.To.Container
				before := *frame.Label
				if !HasBlockedTitle(g) {
					t.Fatal("expected original wire to cross title")
				}
				if err := ClearBlockedTitles(t.Context(), g); err != nil {
					t.Fatal(err)
				}
				if len(e.Points) != tc.bends+2 || !shortcutOrthogonal(e.Points) {
					t.Fatalf("want %d bends, got %v", tc.bends, e.Points)
				}
				if before.Position != frame.Label.Position || !frame.Label.PositionFixed() {
					t.Fatal("moved fixed title")
				}
				if count, ok := wallTransitions(e.Points, frame); !ok || count != 1 {
					t.Fatal("must cross frame exactly once")
				}
				box, _ := nodeLabelObstacleBox(frame)
				for j := 1; j < len(e.Points); j++ {
					if segmentIntersectsBox(e.Points[j-1], e.Points[j], &box) {
						t.Fatal("still crosses title")
					}
				}
			})
		}
	}
}

func TestFrameTitleFallback(t *testing.T) {
	for _, mode := range []string{"blocked", "explicit", "labeled", "pinned", "canceled", "already clear"} {
		t.Run(mode, func(t *testing.T) {
			g, e := titleFixture(geo.Bottom, 60, 200)
			ctx := t.Context()
			switch mode {
			case "blocked":
				for i, x := range []float64{-188, 28} {
					n := layoutgraph.NewNode(int64(i+4), 160, 30)
					n.TopLeft = geo.NewPoint(x, 92)
					g.AddNewNodeToContainer(nil, n)
				}
			case "explicit":
				e.KeepExplicit = true
			case "labeled":
				e.Label = &layoutgraph.Label{Text: "send", Width: 32, Height: 16, Position: label.UnlockedMiddle}
			case "pinned":
				e.From.FixedTopLeft = e.From.TopLeft.Copy()
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "already clear":
				e.To.Container.Label.Position = label.InsideTopLeft
			}
			prev := slices.Clone(e.Points)
			err := ClearBlockedTitles(ctx, g)
			if !errors.Is(err, ctx.Err()) {
				t.Fatalf("unexpected error %v", err)
			}
			if !slices.Equal(prev, e.Points) {
				t.Fatalf("changed %s route to %v", mode, geo.Route(e.Points))
			}
		})
	}
}

// The heading leaves no usable part of the child's front face. Both
// sides of the source have neighbors, so turn in the gap between ranks.
func TestFrameTitleCrowdedSides(t *testing.T) {
	g, e := titleFixture(geo.Right, 60, 80)
	frame := e.To.Container
	for _, y := range []float64{-144, 44} {
		n := layoutgraph.NewNode(int64(len(g.Nodes)+1), 60, 100)
		n.TopLeft = geo.NewPoint(0, y)
		g.AddNewNodeToContainer(nil, n)
	}
	start := *e.Points[0]
	if err := ClearBlockedTitles(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if len(e.Points) != 5 || *e.Points[0] != start || e.Points[1].X >= frame.TopLeft.X {
		t.Fatalf("want three bends with a turn before the frame, got %v", geo.Route(e.Points))
	}
	box, _ := nodeLabelObstacleBox(frame)
	for i := 1; i < len(e.Points); i++ {
		if segmentIntersectsBox(e.Points[i-1], e.Points[i], &box) {
			t.Fatal("still crosses title")
		}
	}
}

// A short heading and an off-center source can leave a sliver of space
// beside the text. The elbow must turn before the frame, even if the
// unpadded text alone would let a later turn through.
func TestFrameTitleNearMiss(t *testing.T) {
	g, e := titleFixture(geo.Bottom, 40, 144)
	frame := e.To.Container
	frame.Label.Width = 8
	e.From.TopLeft.X += 7
	for _, x := range []float64{-150, 35} {
		n := layoutgraph.NewNode(int64(len(g.Nodes)+1), 110, 60)
		n.TopLeft = geo.NewPoint(x, 0)
		g.AddNewNodeToContainer(nil, n)
	}
	if err := ClearBlockedTitles(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	box, _ := nodeLabelObstacleBox(frame)
	for i := 1; i < len(e.Points); i++ {
		if segmentIntersectsBox(e.Points[i-1], e.Points[i], &box) {
			t.Fatalf("turn enters title padding between %v and %v", *e.Points[i-1], *e.Points[i])
		}
	}
}

// Only the stroke touching the lettering should trigger a detour. Nearby
// straight wires need not give up their ports to provide extra padding.
func TestFrameTitleStrokeContact(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Right} {
		for _, gap := range []float64{0.5, 2, 4, 5, 6} {
			g, e := titleFixture(dir, 180, 180)
			for _, p := range e.Points {
				if dir.IsVertical() {
					p.X = 45 + gap
				} else {
					p.Y = 45 + gap
				}
			}
			before := slices.Clone(e.Points)
			if got := HasBlockedTitle(g); got != (gap < 1) {
				t.Errorf("direction %v gap %g: detected contact %v", dir, gap, got)
			}
			if err := ClearBlockedTitles(t.Context(), g); err != nil {
				t.Fatal(err)
			}
			if changed := !slices.Equal(before, e.Points); changed != (gap < 1) {
				t.Errorf("direction %v gap %g: rerouted %v", dir, gap, changed)
			}
		}
	}
}
