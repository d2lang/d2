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

func TestShortcutPortPreservesMirroredFanSlots(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 100, 200)
	b := clearanceNode(g, 300, 100, 40, 40)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 100, Y: 125}, {X: 200, Y: 125}, {X: 200, Y: 120}, {X: 300, Y: 120}}
	// Sorted port coordinates are 30, 75, 125, 170. Aligning with the target
	// at 120 would improve uniform spacing but break the reflected middle pair.
	for _, y := range []float64{170, 30, 75} {
		c := clearanceNode(g, 300, y-10, 40, 20)
		g.Connect(a, c).Points = geo.Route{{X: 100, Y: y}, {X: 300, Y: y}}
	}
	ports := shortcutPorts(e, a, b, e.Points[0], e.Points[1])
	if len(ports) != 1 || *ports[0].p != *e.Points[0] {
		t.Fatalf("offered a different port in a symmetric fan: %v", ports)
	}
}

func TestShortcutPortPreservesThroughLine(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 100, 80)
	b := clearanceNode(g, 80, 200, 40, 40)
	c := clearanceNode(g, 30, -120, 40, 40)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 50, Y: 80}, {X: 50, Y: 140}, {X: 100, Y: 140}, {X: 100, Y: 200}}
	g.Connect(c, a).Points = geo.Route{{X: 50, Y: -80}, {X: 50, Y: 0}}
	ports := shortcutPorts(e, a, b, e.Points[0], e.Points[1])
	if len(ports) != 1 || *ports[0].p != *e.Points[0] {
		t.Fatalf("offered a different departure along a through line: %v", ports)
	}
}

func TestShortcutKeepsMatchedBranchElbows(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 200, 80)
	b := clearanceNode(g, 40, 200, 40, 80)
	c := clearanceNode(g, 200, 200, 40, 80)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 108, Y: 80}, {X: 108, Y: 130}, {X: 60, Y: 130}, {X: 60, Y: 200}}
	peer := g.Connect(a, c)
	peer.Points = geo.Route{{X: 150, Y: 80}, {X: 150, Y: 130}, {X: 220, Y: 130}, {X: 220, Y: 200}}
	if ports := shortcutPorts(e, a, b, e.Points[0], e.Points[1]); len(ports) > 0 {
		t.Fatalf("offered a route that can erase one of two aligned turns: %v", ports)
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
