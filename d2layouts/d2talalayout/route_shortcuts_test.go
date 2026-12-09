package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// The centers do not line up. The facing sides still have an interval where
// both endpoints can take the same straight, unobstructed lane.
func TestShortcutProjectedPorts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		block    bool
		explicit bool
	}{{"clear", false, false}, {"obstacle", true, false}, {"explicit", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := clearanceNode(g, 0, 0, 100, 80)
			b := clearanceNode(g, 20, 200, 100, 80)
			a.SetShape(shape.SQUARE_TYPE)
			b.SetShape(shape.SQUARE_TYPE)
			e := g.Connect(a, b)
			e.Points = geo.Route{{X: 100, Y: 40}, {X: 200, Y: 40}, {X: 200, Y: 240}, {X: 120, Y: 240}}
			e.KeepExplicit = tc.explicit
			if tc.block {
				clearanceNode(g, -40, 100, 200, 80)
			}
			_, err := (shortcutPaint{margin: 12}).shortenRoutes(t.Context(), g)
			if err != nil {
				t.Fatal(err)
			}
			if tc.explicit {
				if e.Length() != 380 {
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
			if len(e.Points) != 2 || e.Points[0].X != e.Points[1].X || e.Length() != 120 {
				t.Fatalf("dogleg was not straightened: %v", e.Points)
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
