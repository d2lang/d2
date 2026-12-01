package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

type cancelOnFanGrowth struct {
	context.Context
	hub   *layoutgraph.Node
	width float64
}

func (ctx *cancelOnFanGrowth) Err() error {
	if ctx.hub.Width != ctx.width {
		return context.Canceled
	}
	return ctx.Context.Err()
}

func TestSiblingFanGrowthEarnsItsTwoNewStrips(t *testing.T) {
	for _, kind := range []string{"clear", "authored", "obstacle", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			g, add := corridorFixture()
			hub := add(-26, 0, 52, 66)
			measured := layoutgraph.NewGraph()
			natural := measured.AddNode(layoutgraph.NewNode(hub.ID, 52, 66))
			if kind == "authored" {
				natural.DesiredWidth = &natural.Width
			}
			for _, x := range []float64{-35, 35} {
				node := add(x-27, 140, 54, 66)
				e := g.Connect(hub, node)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				port, turn := -26., -46.
				if x > 0 {
					port, turn = 26, 46
				}
				e.Points = shortcutTestPoints(port, 33, turn, 33, turn, 140)
			}
			if kind == "obstacle" {
				add(41, 8, 14, 10)
			}
			ctx := context.Context(t.Context())
			box := hub.Box
			routes := []exactRouteTestSnapshot{captureExactRouteTest(hub.Edges[0]), captureExactRouteTest(hub.Edges[1])}
			if kind == "cancel" {
				ctx = &cancelOnFanGrowth{Context: context.Background(), hub: hub, width: hub.Width}
			}
			err := RefineSiblingFans(ctx, g, measured)
			if kind == "cancel" {
				if !errors.Is(err, context.Canceled) || hub.Box != box {
					t.Fatalf("growth or routes survived cancel: %v, %v", err, hub.Box)
				}
				for _, r := range routes {
					r.assertRestored(t)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind != "clear" {
				if hub.Box.Width != box.Width || hub.TopLeft != box.TopLeft {
					t.Fatalf("resized without free space or permission: %v", hub.Box)
				}
				return
			}
			if hub.Width != 102 || hub.Height != 66 || hub.TopLeft.X != -51 {
				t.Fatal(hub.Box)
			}
			for i, e := range hub.Edges {
				x := []float64{-35, 35}[i]
				if len(e.Points) != 2 || e.Points[0].X != x || e.Points[1].X != x {
					t.Errorf("branch %d misses centered straight lane at %v", i, x)
				}
			}
		})
	}
}
