package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestSimplifyChecksBothReplacementLegs(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		for _, obstruction := range []string{"node", "edge", "target approach", "clear"} {
			t.Run(obstruction+map[bool]string{false: "/horizontal", true: "/vertical"}[transpose], func(t *testing.T) {
				g := layoutgraph.NewGraph()
				from := g.AddNode(layoutgraph.NewNode(1, 40, 40))
				from.TopLeft = geo.NewPoint(0, 0)
				to := g.AddNode(layoutgraph.NewNode(2, 40, 40))
				to.TopLeft = geo.NewPoint(240, 50)
				e := g.Connect(from, to)
				e.Points = []*geo.Point{geo.NewPoint(40, 20), geo.NewPoint(80, 20), geo.NewPoint(80, 120), geo.NewPoint(200, 120), geo.NewPoint(200, 70), geo.NewPoint(240, 70)}
				switch obstruction {
				case "node":
					n := g.AddNode(layoutgraph.NewNode(3, 20, 20))
					n.TopLeft = geo.NewPoint(190, 35)
					// Also block the symmetric lower shortcut (80,70)->(240,70)
					// so both hook orientations are tested for second-leg checks.
					lower := g.AddNode(layoutgraph.NewNode(4, 20, 20))
					lower.TopLeft = geo.NewPoint(130, 60)
				case "edge":
					a := g.AddNode(layoutgraph.NewNode(3, 10, 10))
					a.TopLeft = geo.NewPoint(145, 85)
					b := g.AddNode(layoutgraph.NewNode(4, 10, 10))
					b.TopLeft = geo.NewPoint(210, 40)
					other := g.Connect(a, b)
					other.Points = []*geo.Point{geo.NewPoint(150, 85), geo.NewPoint(150, 45), geo.NewPoint(210, 45)}
				case "target approach":
					to.TopLeft = geo.NewPoint(180, 30)
					e.Points = e.Points[:5]
				}
				if transpose {
					for _, n := range g.Nodes {
						n.TopLeft.X, n.TopLeft.Y = n.TopLeft.Y, n.TopLeft.X
						n.Width, n.Height = n.Height, n.Width
					}
					for _, edge := range g.Edges {
						for _, p := range edge.Points {
							p.X, p.Y = p.Y, p.X
						}
					}
				}
				before := captureExactRouteTest(e)
				if err := SimplifyEdgeRoutes(context.Background(), g); err != nil {
					t.Fatal(err)
				}
				if obstruction == "clear" {
					if len(e.Points) != 4 {
						t.Fatalf("clear route retained unnecessary bends: %v", e.Points)
					}
				} else {
					before.assertRestored(t)
				}
			})
		}
	}
}

func TestSimplifyChecksObstacleContainingNewBend(t *testing.T) {
	g, e := simplificationMutationGraph()
	obstacle := g.AddNode(layoutgraph.NewNode(3, 8, 8))
	obstacle.TopLeft = geo.NewPoint(16, -4)
	before := captureExactRouteTest(e)
	if err := SimplifyEdgeRoutes(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	before.assertRestored(t)
}

func TestSimplifyHandlesSymmetricReverseHook(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		for _, obstruction := range []string{"clear", "node", "edge", "source approach"} {
			t.Run(obstruction+map[bool]string{false: "/vertical-first", true: "/horizontal-first"}[transpose], func(t *testing.T) {
				g := layoutgraph.NewGraph()
				from := g.AddNode(layoutgraph.NewNode(1, 61, 66))
				from.TopLeft = geo.NewPoint(300, 300)
				to := g.AddNode(layoutgraph.NewNode(2, 61, 66))
				to.TopLeft = geo.NewPoint(300, 100)
				e := g.Connect(from, to)
				// Mirrors the C-route around the left of two stacked nodes with
				// 1px OVG jogs on both the source leg (forward hook) and target
				// leg (reverse hook).
				e.Points = []*geo.Point{
					geo.NewPoint(300, 333),
					geo.NewPoint(200, 333),
					geo.NewPoint(200, 334),
					geo.NewPoint(100, 334),
					geo.NewPoint(100, 132),
					geo.NewPoint(200, 132),
					geo.NewPoint(200, 133),
					geo.NewPoint(300, 133),
				}
				switch obstruction {
				case "node":
					n := g.AddNode(layoutgraph.NewNode(3, 20, 20))
					n.TopLeft = geo.NewPoint(140, 130)
				case "edge":
					a := g.AddNode(layoutgraph.NewNode(3, 10, 10))
					a.TopLeft = geo.NewPoint(150, 90)
					b := g.AddNode(layoutgraph.NewNode(4, 10, 10))
					b.TopLeft = geo.NewPoint(150, 170)
					other := g.Connect(a, b)
					other.Points = []*geo.Point{geo.NewPoint(155, 100), geo.NewPoint(155, 170)}
				case "source approach":
					// Place a reverse hook directly at the source port whose
					// collapsed intersection would reverse departure out of from.
					from.TopLeft = geo.NewPoint(80, 140)
					e.Points = []*geo.Point{
						geo.NewPoint(110, 140),
						geo.NewPoint(110, 120),
						geo.NewPoint(200, 120),
						geo.NewPoint(200, 160),
						geo.NewPoint(300, 160),
					}
					to.TopLeft = geo.NewPoint(300, 130)
				}
				if transpose {
					for _, n := range g.Nodes {
						n.TopLeft.X, n.TopLeft.Y = n.TopLeft.Y, n.TopLeft.X
						n.Width, n.Height = n.Height, n.Width
					}
					for _, edge := range g.Edges {
						for _, p := range edge.Points {
							p.X, p.Y = p.Y, p.X
						}
					}
				}
				before := captureExactRouteTest(e)
				if err := SimplifyEdgeRoutes(context.Background(), g); err != nil {
					t.Fatal(err)
				}
				switch obstruction {
				case "clear":
					if len(e.Points) != 4 {
						t.Fatalf("expected 4-point C-route after symmetric simplification, got %v", e.Points)
					}
					want := []*geo.Point{
						geo.NewPoint(300, 333),
						geo.NewPoint(100, 333),
						geo.NewPoint(100, 133),
						geo.NewPoint(300, 133),
					}
					if transpose {
						for _, p := range want {
							p.X, p.Y = p.Y, p.X
						}
					}
					for idx := range want {
						if *e.Points[idx] != *want[idx] {
							t.Fatalf("point[%d] = %v, want %v (full: %v)", idx, e.Points[idx], want[idx], e.Points)
						}
					}
				case "source approach":
					before.assertRestored(t)
				default:
					// Bottom jog simplifies, top jog is blocked by obstacle -> 6 points remain.
					if len(e.Points) != 6 {
						t.Fatalf("obstructed reverse hook should stay intact (6 points), got %v", e.Points)
					}
				}
			})
		}
	}
}

func TestSimplifyAvoidsDuplicateAndSelfCrossingOnEqualHook(t *testing.T) {
	t.Run("equal-amplitude bump collapses without duplicates", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		from := g.AddNode(layoutgraph.NewNode(1, 20, 20))
		from.TopLeft = geo.NewPoint(0, 90)
		to := g.AddNode(layoutgraph.NewNode(2, 20, 20))
		to.TopLeft = geo.NewPoint(200, 90)
		e := g.Connect(from, to)
		e.Points = []*geo.Point{
			geo.NewPoint(20, 100),
			geo.NewPoint(60, 100),
			geo.NewPoint(60, 60),
			geo.NewPoint(140, 60),
			geo.NewPoint(140, 100),
			geo.NewPoint(200, 100),
		}
		if err := SimplifyEdgeRoutes(context.Background(), g); err != nil {
			t.Fatal(err)
		}
		if len(e.Points) != 2 || *e.Points[0] != *geo.NewPoint(20, 100) || *e.Points[1] != *geo.NewPoint(200, 100) {
			t.Fatalf("expected straight 2-point route, got %v", e.Points)
		}
	})

	t.Run("self-crossing shortcut is rejected", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		from := g.AddNode(layoutgraph.NewNode(1, 20, 15))
		from.TopLeft = geo.NewPoint(130, 85)
		to := g.AddNode(layoutgraph.NewNode(2, 20, 20))
		to.TopLeft = geo.NewPoint(240, 110)
		e := g.Connect(from, to)
		// Non-self-intersecting route where segment 0 (x=140, y=100..180) is
		// the only obstacle crossing the chord y=120 of the reverse hook at i=2.
		e.Points = []*geo.Point{
			geo.NewPoint(140, 100),
			geo.NewPoint(140, 180),
			geo.NewPoint(60, 180),
			geo.NewPoint(60, 80),
			geo.NewPoint(180, 80),
			geo.NewPoint(180, 120),
			geo.NewPoint(240, 120),
		}
		before := captureExactRouteTest(e)
		if err := SimplifyEdgeRoutes(context.Background(), g); err != nil {
			t.Fatal(err)
		}
		before.assertRestored(t)
	})

	t.Run("blocked upper forward hook falls back to clear lower reverse hook", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		from := g.AddNode(layoutgraph.NewNode(1, 40, 40))
		from.TopLeft = geo.NewPoint(0, 0)
		to := g.AddNode(layoutgraph.NewNode(2, 40, 40))
		to.TopLeft = geo.NewPoint(240, 50)
		obstacle := g.AddNode(layoutgraph.NewNode(3, 20, 20))
		obstacle.TopLeft = geo.NewPoint(190, 35)
		e := g.Connect(from, to)
		e.Points = []*geo.Point{
			geo.NewPoint(40, 20),
			geo.NewPoint(80, 20),
			geo.NewPoint(80, 120),
			geo.NewPoint(200, 120),
			geo.NewPoint(200, 70),
			geo.NewPoint(240, 70),
		}
		if err := SimplifyEdgeRoutes(context.Background(), g); err != nil {
			t.Fatal(err)
		}
		want := []*geo.Point{
			geo.NewPoint(40, 20),
			geo.NewPoint(80, 20),
			geo.NewPoint(80, 70),
			geo.NewPoint(240, 70),
		}
		if len(e.Points) != len(want) {
			t.Fatalf("expected 4-point unobstructed lower shortcut, got %v", e.Points)
		}
		for i := range want {
			if *e.Points[i] != *want[i] {
				t.Fatalf("point[%d] = %v, want %v (full: %v)", i, e.Points[i], want[i], e.Points)
			}
		}
	})
}
