package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// The narrower target receives a straight centered connection while the two
// independent departures on the wider source become more evenly distributed.
func TestShortcutProjectedPorts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		block    bool
		explicit bool
	}{{"clear", false, false}, {"obstacle", true, false}, {"explicit", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := clearanceNode(g, 0, 0, 200, 80)
			b := clearanceNode(g, 40, 200, 40, 80)
			c := clearanceNode(g, 125, 300, 50, 80)
			a.SetShape(shape.SQUARE_TYPE)
			b.SetShape(shape.SQUARE_TYPE)
			e := g.Connect(a, b)
			e.Points = geo.Route{{X: 108, Y: 80}, {X: 108, Y: 130}, {X: 60, Y: 130}, {X: 60, Y: 200}}
			peer := g.Connect(a, c)
			peer.Points = geo.Route{{X: 150, Y: 80}, {X: 150, Y: 300}}
			e.KeepExplicit = tc.explicit
			if tc.block {
				clearanceNode(g, 32, 100, 56, 80)
			}
			_, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
			if err != nil {
				t.Fatal(err)
			}
			if tc.explicit {
				if e.Length() != 168 {
					t.Fatalf("changed explicit path: %v", e.Points)
				}
				return
			}
			if tc.block {
				if len(e.Points) == 2 {
					t.Fatalf("routed through intervening node: %v", e.Points)
				}
				return
			}
			if len(e.Points) != 2 || e.Points[0].X != 60 || e.Points[1].X != 60 || e.Length() != 120 {
				t.Fatalf("dogleg was not straightened: %v", e.Points)
			}
			if len(peer.Points) != 2 || peer.Points[0].X != 150 || peer.Points[1].X != 150 {
				t.Fatalf("other branch moved: %v", peer.Points)
			}
			changed, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
			if err != nil || changed {
				t.Fatalf("repeat changed a straight route: %v, %v", changed, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if changed, err := (shortcutPaint{margin: 12}).shortenRoutes(ctx, g); changed || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled shortcut returned %v, %v", changed, err)
			}
		})
	}
}

// Geometry trials must preserve the connectivity of a routed path. Returning
// through the same ancestor wall can be shorter but visually misstates which
// container the connection belongs to.
func TestShortcutKeepsAncestorTransitions(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 70, 40, 40)
	b := clearanceNode(g, 150, 70, 40, 40)
	e := g.Connect(a, b)
	env := shortcutEnvironment{shortcutPaint: shortcutPaint{margin: 12}, walls: []finishRect{{-25, 0, 220, 150}}}
	straight := geo.Route{{X: 40, Y: 90}, {X: 150, Y: 90}}
	excursion := geo.Route{{X: 20, Y: 70}, {X: 20, Y: -55}, {X: 170, Y: -55}, {X: 170, Y: 70}}
	if !env.clear(e, straight) || env.clear(e, excursion) {
		t.Fatal("candidate changed the ancestor-wall crossing count")
	}
}

func TestShortcutRejectsSelfIntersection(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, -50, -15, 50, 30)
	b := clearanceNode(g, 40, -85, 30, 30)
	e := g.Connect(a, b)
	env := shortcutEnvironment{shortcutPaint: shortcutPaint{margin: 12}}
	path := geo.Route{{X: 0, Y: 0}, {X: 140, Y: 0}, {X: 140, Y: 110}, {X: 55, Y: 110}, {X: 55, Y: -55}}
	if env.clear(e, path) {
		t.Fatal("accepted a connector that crosses itself")
	}
}

func TestShortcutPreservesSharedFan(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 100, 80)
	b := clearanceNode(g, 20, 200, 100, 80)
	c := clearanceNode(g, 400, 200, 100, 80)
	for _, n := range g.Nodes {
		n.SetShape(shape.SQUARE_TYPE)
	}
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 100, Y: 40}, {X: 200, Y: 40}, {X: 200, Y: 240}, {X: 120, Y: 240}}
	branch := g.Connect(a, c)
	branch.Points = geo.Route{{X: 100, Y: 40}, {X: 450, Y: 40}, {X: 450, Y: 200}}
	if shortcutWorthTrying(e) || shortcutWorthTrying(branch) {
		t.Fatal("shortcut would split a shared terminal shaft")
	}
}

func TestShortcutPreservesSharedReturningLoop(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 100, 80)
	b := clearanceNode(g, 20, 200, 100, 80)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 100, Y: 40}, {X: 200, Y: 40}, {X: 200, Y: 240}, {X: 120, Y: 240}}
	loop := g.Connect(a, a)
	loop.Points = geo.Route{{X: 50, Y: 0}, {X: 50, Y: -40}, {X: 140, Y: -40}, {X: 140, Y: 40}, {X: 100, Y: 40}}
	if !sharesShortcutPort(e, a) {
		t.Fatal("shortcut would split the return leg of the loop")
	}
}

// A straight connection to a centered receiver can be clearer than four
// perfectly spaced exits, even when the original elbows turned on one line.
func TestShortcutStraightensIndependentFanBranch(t *testing.T) {
	const targetY = 143
	for _, tc := range []struct {
		name         string
		oldY, outerY float64
		crossing     bool
		wantStraight bool
	}{
		{"clear", 125, 170, false, true},
		{"crowded", 125, 156, false, false},
		{"changes order", 98, 125, false, false},
		{"crossing", 98, 170, true, false},
	} {
		for _, orientation := range []string{"right", "down"} {
			t.Run(tc.name+"/"+orientation, func(t *testing.T) {
				g := layoutgraph.NewGraph()
				a := clearanceNode(g, 0, 0, 100, 200)
				b := clearanceNode(g, 300, targetY-20, 40, 40)
				a.SetShape(shape.SQUARE_TYPE)
				b.SetShape(shape.SQUARE_TYPE)
				e := g.Connect(a, b)
				e.Points = geo.Route{{X: 100, Y: tc.oldY}, {X: 220, Y: tc.oldY}, {X: 220, Y: targetY}, {X: 300, Y: targetY}}
				// The last neighbor turns at the same distance from the source as the candidate.
				for _, y := range []float64{30, 75, tc.outerY} {
					peerY := y
					if y == tc.outerY {
						peerY = 205
					}
					c := clearanceNode(g, 450, peerY-10, 40, 20)
					peer := g.Connect(a, c)
					peer.KeepExplicit = true
					if y == tc.outerY {
						peer.Points = geo.Route{{X: 100, Y: y}, {X: 220, Y: y}, {X: 220, Y: peerY}, {X: 450, Y: peerY}}
					} else {
						peer.Points = geo.Route{{X: 100, Y: y}, {X: 450, Y: y}}
					}
				}
				if tc.crossing {
					// A vertical wire occupies the proposed lane outside both endpoint boxes.
					top := clearanceNode(g, 145, 112, 20, 16)
					bottom := clearanceNode(g, 145, 205, 20, 20)
					g.Connect(top, bottom).Points = geo.Route{{X: 155, Y: 128}, {X: 155, Y: 205}}
				}
				start, finish := geo.NewPoint(100, targetY), geo.NewPoint(300, targetY)
				if orientation == "down" {
					for _, node := range g.Nodes {
						node.TopLeft.Transpose()
						node.Width, node.Height = node.Height, node.Width
					}
					for _, wire := range g.Edges {
						for _, point := range wire.Points {
							point.Transpose()
						}
					}
					start.Transpose()
					finish.Transpose()
				}
				_, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
				if err != nil {
					t.Fatal(err)
				}
				if tc.wantStraight {
					if len(e.Points) != 2 || *e.Points[0] != *start || *e.Points[1] != *finish {
						t.Fatalf("expected a single centered branch from %v to %v, got %v", start, finish, e.Points)
					}
				} else if len(e.Points) == 2 {
					t.Fatalf("new straight wire would crowd or cross its neighbor: %v", e.Points)
				}
			})
		}
	}
}

func TestShortcutPreservesReflectedBranchPaths(t *testing.T) {
	g := layoutgraph.NewGraph()
	hub := clearanceNode(g, 0, 0, 100, 200)
	upper := clearanceNode(g, 300, 37, 40, 40)
	lower := clearanceNode(g, 300, 123, 40, 40)
	hub.SetShape(shape.SQUARE_TYPE)
	lower.SetShape(shape.SQUARE_TYPE)
	// One branch arrives at the hub and the other departs. Seen from the hub
	// their entire paths are reflections across its horizontal center line.
	a := g.Connect(lower, hub)
	a.Points = geo.Route{{X: 300, Y: 143}, {X: 220, Y: 143}, {X: 220, Y: 125}, {X: 100, Y: 125}}
	b := g.Connect(hub, upper)
	b.Points = geo.Route{{X: 100, Y: 75}, {X: 220, Y: 75}, {X: 220, Y: 57}, {X: 300, Y: 57}}
	b.KeepExplicit = true
	_, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Points) != len(b.Points) {
		t.Fatalf("changed a reflected branch independently: %v versus %v", a.Points, b.Points)
	}
	for i, p := range a.Points {
		q := b.Points[len(b.Points)-1-i]
		if p.X != q.X || p.Y+q.Y != 200 {
			t.Fatalf("branch paths no longer reflect across the hub: %v versus %v", p, q)
		}
	}
}

func TestShortcutPortPreservesThroughLine(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 200, 80)
	b := clearanceNode(g, 40, 200, 40, 80)
	a.SetShape(shape.SQUARE_TYPE)
	b.SetShape(shape.SQUARE_TYPE)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 108, Y: 80}, {X: 108, Y: 130}, {X: 60, Y: 130}, {X: 60, Y: 200}}
	c := clearanceNode(g, 125, 300, 50, 80)
	g.Connect(a, c).Points = geo.Route{{X: 150, Y: 80}, {X: 150, Y: 300}}
	source := clearanceNode(g, 88, -140, 40, 40)
	incoming := g.Connect(source, a)
	incoming.Points = geo.Route{{X: 108, Y: -100}, {X: 108, Y: 0}}
	_, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if *e.SourcePort() != (geo.Point{X: 108, Y: 80}) || e.SourcePort().X != incoming.TargetPort().X {
		t.Fatalf("split the line through the node: incoming %v, outgoing %v", incoming.TargetPort(), e.SourcePort())
	}
}

func TestShortcutRejectsCornerToCornerProjection(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 142, 120)
	b := clearanceNode(g, 118, 338, 177, 66)
	c := clearanceNode(g, 19, 300, 40, 40)
	a.SetShape(shape.SQUARE_TYPE)
	b.SetShape(shape.SQUARE_TYPE)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 78, Y: 120}, {X: 78, Y: 371}, {X: 118, Y: 371}}
	g.Connect(a, c).Points = geo.Route{{X: 39, Y: 120}, {X: 39, Y: 300}}
	// Only the last 24px of the source overlaps the destination horizontally.
	// A vertical shortcut would land near both corners and abandon a centered entry.
	_, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Points) == 2 {
		t.Fatalf("replaced a centered entry with a corner-to-corner shortcut: %v", e.Points)
	}
}
