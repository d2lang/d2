package routing

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestOpenHierarchyArrowTurns(t *testing.T) {
	for _, direction := range []string{"above", "below", "left", "right"} {
		t.Run(direction, func(t *testing.T) {
			g, add := corridorFixture()
			target, peer, source := add(140, 0, 80, 60), add(150, 81, 80, 60), add(0, 105, 60, 60)
			e := g.Connect(source, target)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			e.Points = shortcutTestPoints(30, 105, 30, 70, 180, 70, 180, 60)
			transpose := direction == "left" || direction == "right"
			flip := direction == "right" || direction == "below"
			for _, n := range g.Nodes {
				if flip {
					n.TopLeft.Y = -n.TopLeft.Y - n.Height
				}
				if transpose {
					n.TopLeft.Y, n.TopLeft.X = n.TopLeft.X, n.TopLeft.Y
					n.Width, n.Height = n.Height, n.Width
				}
			}
			for _, p := range e.Points {
				if flip {
					p.Y = -p.Y
				}
				if transpose {
					p.X, p.Y = p.Y, p.X
				}
			}
			// Reverse the D2 arrow in two orientations. The physical target and band are unchanged.
			portIndex := len(e.Points) - 1
			if flip {
				e.From, e.To = e.To, e.From
				e.TargetArrowhead, e.SourceArrowhead = layoutgraph.NoArrowhead, layoutgraph.TriangleArrowhead
				slices.Reverse(e.Points)
				portIndex = 0
			}
			port := func() *geo.Point { return e.Points[portIndex] }
			oldX, oldY := port().X-target.TopLeft.X, port().Y-target.TopLeft.Y
			if err := OpenHierarchyArrowTurns(t.Context(), g); err != nil {
				t.Fatal(err)
			}
			turnIndex := 2
			if flip {
				turnIndex = 1
			}
			turn := e.Points[turnIndex]
			dist := math.Abs(channelCoordinate(port(), transpose) - channelCoordinate(turn, transpose))
			if dist != layoutgraph.MinArrowheadClearance+fanCornerRadius {
				t.Fatalf("terminal reach = %v", dist)
			}
			if port().X-target.TopLeft.X != oldX || port().Y-target.TopLeft.Y != oldY {
				t.Fatal("port moved along target face")
			}
			lo, hi := corridorSideRange(peer, transpose)
			p := channelCoordinate(turn, transpose)
			clearance := max(lo-p, p-hi)
			if clearance != layoutgraph.MinRouteNodeClearance {
				t.Fatalf("wall clearance = %v", clearance)
			}
			original := e.Points
			if err := OpenHierarchyArrowTurns(t.Context(), g); err != nil || e.Points[0] != original[0] {
				t.Fatal("second pass changed the layout", err)
			}
		})
	}
}

func TestArrowTurnRoomPreservesOccupiedStripAndFixedCoordinates(t *testing.T) {
	for _, blocked := range []string{"spanning box", "different rank", "fixed", "canceled"} {
		t.Run(blocked, func(t *testing.T) {
			g, add := corridorFixture()
			target, peer, source := add(140, 0, 80, 60), add(150, 81, 80, 60), add(0, 105, 60, 60)
			e := g.Connect(source, target)
			e.SourceArrowhead = layoutgraph.TriangleArrowhead
			e.From, e.To = target, source
			e.Points = shortcutTestPoints(180, 60, 180, 70, 30, 70, 30, 105)
			original := e.Points
			ctx := t.Context()
			switch blocked {
			case "spanning box":
				add(400, 50, 80, 50)
			case "different rank":
				peer.Hierarchy.Levels()[peer] = 1
			case "fixed":
				source.FixedTopLeft = source.TopLeft
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := OpenHierarchyArrowTurns(ctx, g)
			if !errors.Is(err, ctx.Err()) || e.Points[0] != original[0] || peer.TopLeft.Y != 81 {
				t.Fatalf("expected unchanged geometry; error %v", err)
			}
		})
	}
}

func TestHasTerminalRoom(t *testing.T) {
	g, add := corridorFixture()
	left, right := add(0, 0, 80, 60), add(120, 60, 80, 60)
	e := g.Connect(left, right)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	for _, tc := range []struct {
		name           string
		stem, approach float64
		want           bool
	}{
		{"one pixel before arrow", 80, 1, false},
		{"corner overlaps arrow", 80, 20, false},
		{"short plain stem", 1, 32, false},
		{"clears bend and marker", 80, 28, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.Points = shortcutTestPoints(160-tc.stem, 60-tc.approach, 160, 60-tc.approach, 160, 60)
			for _, reverse := range []bool{false, true} {
				edge := *e
				if reverse {
					edge.Points = slices.Clone(e.Points)
					slices.Reverse(edge.Points)
					edge.From, edge.To = e.To, e.From
					edge.SourceArrowhead, edge.TargetArrowhead = e.TargetArrowhead, e.SourceArrowhead
				}
				if got := HasTerminalRoom(&edge); got != tc.want {
					t.Fatalf("reverse %t, got %t, want %t", reverse, got, tc.want)
				}
			}
		})
	}
}

func TestTerminalCornerClearance(t *testing.T) {
	g, add := corridorFixture()
	a, b := add(0, 0, 80, 66), add(160, 0, 80, 66)
	e := g.Connect(a, b)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	for _, y := range []float64{6, 16, 33, 50, 60} {
		e.Points = shortcutTestPoints(80, y, 160, y)
		if HasTerminalRoom(e) != (y >= 16 && y <= 50) {
			t.Fatalf("unexpected clearance for a straight route at y=%g", y)
		}
	}
}

func TestCenterCrampedLeaf(t *testing.T) {
	g, add := corridorFixture()
	hub, a, b := add(0, 43, 80, 66), add(160, 0, 80, 66), add(160, 86, 80, 66)
	upper, lower := g.Connect(hub, a), g.Connect(b, hub)
	upper.TargetArrowhead, lower.SourceArrowhead = layoutgraph.TriangleArrowhead, layoutgraph.TriangleArrowhead
	upper.Points = shortcutTestPoints(80, 58, 160, 58)
	lower.Points = shortcutTestPoints(160, 94, 80, 94)
	for _, e := range []*layoutgraph.Edge{upper, lower} {
		if HasTerminalRoom(e) {
			t.Fatal("expected a cramped straight branch")
		}
		CenterCrampedLeaf(e)
		leaf := hub.Adjacent(e)
		tip, _ := fanEndpoint(e, leaf)
		if len(e.Points) != 4 || tip.Y != leaf.Center().Y || !HasTerminalRoom(e) {
			t.Fatalf("expected a centered approach on a clear route, got %v", e.Points)
		}
	}
}
