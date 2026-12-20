package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// The obstacle index also stores labels and reserved corridors. Neither
// has an owner, including when both endpoints are root-level grid cells.
func TestGridParallelReservations(t *testing.T) {
	for _, tc := range []string{"clear", "body", "caption", "partial", "fixed", "crowded", "budget", "canceled"} {
		t.Run(tc, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			cell := func(x, y float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 60, 60)
				n.TopLeft = geo.NewPoint(x, y)
				n.GridCell = true
				g.AddNewNodeToContainer(nil, n)
				return n
			}
			a, b := cell(0, 0), cell(160, 0)
			for _, e := range []*layoutgraph.Edge{g.Connect(a, b), g.Connect(b, a)} {
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				e.Points = shortcutTestPoints(60, 30, 160, 30)
				if e.From == b {
					e.Points[0], e.Points[1] = e.Points[1], e.Points[0]
				}
			}
			edges := g.Edges
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			guard, err := newRouteWorkGuard(ctx, "parallel", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "body":
				cell(80, -2)
			case "caption":
				p := panelPlan{guard: guard, remaining: 1000}
				p.add(*geo.NewBox(geo.NewPoint(90, 8), 30, 20), nil)
				p.separate(a, b, edges, false)
			case "partial":
				edges = edges[:1]
			case "fixed":
				edges[1].KeepExplicit = true
			case "crowded":
				b.Height = 20
			case "budget":
				guard.limit = 32
			case "canceled":
				cancel()
			}
			if tc != "caption" {
				err = separateGridLinks(g, edges, nil, nil, guard)
			}
			if tc == "canceled" {
				if err == nil {
					err = guard.finish()
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for i, e := range g.Edges {
				if tc == "clear" {
					if e.Points[0].Y != float64(15+30*i) || e.Points[0].Y != e.Points[1].Y {
						t.Errorf("unexpected lane %d: %v", i, e.Points)
					}
				} else if e.Points[0].Y != 30 || e.Points[1].Y != 30 {
					t.Errorf("partial route change on %d: %v", i, e.Points)
				}
			}
		})
	}
}

func TestGridTurnReservations(t *testing.T) {
	for _, route := range []string{"diagonal", "bypass"} {
		for _, test := range []string{"clear", "fixed", "label", "partial", "obstacle", "budget"} {
			t.Run(route+"/"+test, func(t *testing.T) {
				g := layoutgraph.NewGraph()
				cell := func(x, y float64) *layoutgraph.Node {
					n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 80, 80)
					n.TopLeft = geo.NewPoint(x, y)
					n.GridCell = true
					g.AddNewNodeToContainer(nil, n)
					return n
				}
				a, b := cell(0, 0), cell(240, 0)
				if route == "diagonal" {
					b.TopLeft.Y = 240
				} else {
					cell(120, 0)
				}
				for _, e := range []*layoutgraph.Edge{g.Connect(a, b), g.Connect(b, a)} {
					e.TargetArrowhead = layoutgraph.TriangleArrowhead
					e.Points = shortcutTestPoints(40, 80, 40, 130, 280, 130, 280, b.TopLeft.Y)
					if e.From == b {
						e.Points[0], e.Points[1], e.Points[2], e.Points[3] = e.Points[3], e.Points[2], e.Points[1], e.Points[0]
					}
				}
				edges := g.Edges
				old := [2]*geo.Point{edges[0].Points[0], edges[1].Points[0]}
				guard, err := newRouteWorkGuard(t.Context(), "turns", maxRouteStageWorkUnits)
				if err != nil {
					t.Fatal(err)
				}
				switch test {
				case "fixed":
					edges[1].KeepExplicit = true
				case "label":
					edges[1].Label = &layoutgraph.Label{Text: "fixed", Width: 40, Height: 16}
					edges[1].Label.FixPosition()
				case "partial":
					edges = edges[:1]
				case "obstacle":
					if route == "diagonal" {
						cell(140, 140)
					} else {
						cell(120, 90)
					}
				case "budget":
					guard.limit = 64
				}
				if err := separateGridLinks(g, edges, nil, nil, guard); err != nil {
					t.Fatal(err)
				}
				for i, e := range g.Edges {
					if (e.Points[0] != old[i]) != (test == "clear") {
						t.Errorf("unexpected change to route %d: %v", i, e.Points)
					}
				}
			})
		}
	}
}

func TestGridBranchReservations(t *testing.T) {
	for _, mode := range []string{"clear", "fixed", "partial", "occupied", "body", "budget"} {
		t.Run(mode, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			cell := func(x, y, w, h float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
				n.TopLeft = geo.NewPoint(x, y)
				n.GridCell = true
				g.AddNewNodeToContainer(nil, n)
				return n
			}
			hub, left, right := cell(100, 0, 80, 60), cell(100, 140, 80, 60), cell(240, 140, 80, 60)
			turn, line := g.Connect(right, hub), g.Connect(left, hub)
			turn.Points = shortcutTestPoints(280, 140, 280, 100, 120, 100, 120, 60)
			line.Points = shortcutTestPoints(160, 140, 160, 60)
			edges := g.Edges
			guard, err := newRouteWorkGuard(t.Context(), "branches", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "fixed":
				turn.KeepExplicit = true
			case "partial":
				edges = edges[:1]
			case "occupied":
				extra := g.Connect(left, right)
				extra.Points = shortcutTestPoints(180, 170, 240, 170)
				edges = g.Edges
			case "body":
				cell(110, 110, 20, 20)
			case "budget":
				guard.limit = 64
			}
			if err := separateGridLinks(g, edges, nil, nil, guard); err != nil {
				t.Fatal(err)
			}
			x, y := 120., 160.
			if mode == "clear" {
				x, y = y, x
			}
			if len(turn.Points) != 4 || turn.Points[2].X != x || turn.Points[3].X != x || len(line.Points) != 2 || line.Points[0].X != y || line.Points[1].X != y {
				t.Errorf("unexpected turn %v or straight route %v", turn.Points, line.Points)
			}
		})
	}
}

func TestGridSharedEnd(t *testing.T) {
	// The first 60 pixels of the turn lie on a straight route. A swap
	// may move the bend toward their common endpoint, never away from it.
	for _, mode := range []string{"same", "shorter", "reversed", "longer", "moved", "other port", "fixed", "crossing", "budget", "single"} {
		t.Run(mode, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			cell := func() *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 40, 40)
				n.GridCell = true
				g.AddNewNodeToContainer(nil, n)
				return n
			}
			a, b, c, d := cell(), cell(), cell(), cell()
			turn, line, partner := g.Connect(a, b), g.Connect(c, a), g.Connect(b, d)
			turn.Points = shortcutTestPoints(0, 0, 60, 0, 60, 80, 120, 80)
			line.Points = shortcutTestPoints(100, 0, 0, 0)
			path := shortcutTestPoints(0, 0, 40, 0, 40, 80, 120, 80)
			guard, err := newRouteWorkGuard(t.Context(), "branches", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			p := panelPlan{guard: guard, remaining: 1000}
			switch mode {
			case "same":
				path = shortcutTestPoints(0, 0, 60, 0, 60, 65, 120, 65)
			case "reversed":
				turn.From, turn.To = b, a
				turn.Points = shortcutTestPoints(120, 80, 60, 80, 60, 0, 0, 0)
				path = shortcutTestPoints(120, 80, 40, 80, 40, 0, 0, 0)
			case "longer":
				path[1].X, path[2].X = 70, 70
			case "moved":
				path[0].X = 10
			case "other port":
				line.Points[1].X = 10
			case "fixed":
				line.KeepExplicit = true
			case "crossing":
				g.Connect(c, d).Points = shortcutTestPoints(30, 20, 50, 20)
			case "budget":
				p.remaining = 8
			case "single":
				partner = nil
			}
			want := mode == "same" || mode == "shorter" || mode == "reversed"
			if got := p.clearBranch(g, turn, partner, path); got != want {
				t.Errorf("accepted shared approach = %v, want %v", got, want)
			}
		})
	}
}

// Four arrows on a 44 px face leave 28 px between the two outer
// ports. With fused arithmetic the first lane can fall just below 8,
// which truncates to 7.999 and can change the panel's rounded bounds.
func TestGridBranchFractionalPitch(t *testing.T) {
	g := layoutgraph.NewGraph()
	a, b := layoutgraph.NewNode(1, 100, 44), layoutgraph.NewNode(2, 100, 44)
	for _, n := range []*layoutgraph.Node{a, b} {
		n.GridCell = true
		g.AddNewNodeToContainer(nil, n)
	}
	b.TopLeft = geo.NewPoint(200, 0)
	var batch []*layoutgraph.EdgeSegment
	for range 4 {
		e := g.Connect(a, b)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Points = shortcutTestPoints(100, 22, 200, 22)
		batch = append(batch, layoutgraph.NewEdgeSegment(e.Points[0], e.Points[1], e))
	}
	groups := [][]int{{0}, {1}, {2}, {3}}
	slots := []float64{19, 21, 23, 25}
	fitGridLanes(batch, groups, slots, false, 0, 44, 8, 36)
	if slots[0] != 8 || slots[3] != 36 {
		t.Errorf("outer lanes should land at 8 and 36, got %v", slots)
	}
}

func TestGridBranchTips(t *testing.T) {
	for _, mode := range []string{"target", "source", "fixed", "partial", "budget", "loop", "loop label", "unrouted loop"} {
		t.Run(mode, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			cell := func(x, y float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 80, 60)
				n.TopLeft = geo.NewPoint(x, y)
				n.GridCell = true
				g.AddNewNodeToContainer(nil, n)
				return n
			}
			hub, left, right := cell(100, 0), cell(100, 140), cell(240, 140)
			line := g.Connect(left, hub)
			line.Points = shortcutTestPoints(140, 140, 140, 60)
			line.TargetArrowhead = layoutgraph.TriangleArrowhead
			line.KeepExplicit = true
			var turn *layoutgraph.Edge
			if mode == "source" {
				turn = g.Connect(hub, right)
				turn.SourceArrowhead = layoutgraph.TriangleArrowhead
				turn.Points = shortcutTestPoints(140, 60, 140, 100, 280, 100, 280, 140)
			} else {
				turn = g.Connect(right, hub)
				turn.TargetArrowhead = layoutgraph.TriangleArrowhead
				turn.Points = shortcutTestPoints(280, 140, 280, 100, 140, 100, 140, 60)
			}
			guard, err := newRouteWorkGuard(t.Context(), "tips", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			edges := g.Edges
			var reserved []*layoutgraph.Edge
			var captions []geo.Box
			switch mode {
			case "fixed":
				turn.KeepExplicit = true
			case "loop", "loop label", "unrouted loop":
				loop := g.Connect(hub, hub)
				if mode != "unrouted loop" {
					loop.Points = shortcutTestPoints(130, 0, 130, -40, 220, -40, 220, 20, 180, 20)
				}
				reserved = []*layoutgraph.Edge{loop}
				if mode == "loop label" {
					captions = []geo.Box{*geo.NewBox(geo.NewPoint(149, 75), 34, 16)}
				}
			case "partial":
				reserved = edges[:1]
				edges = edges[1:]
			case "budget":
				guard.limit = 64
			}
			if err := separateGridLinks(g, edges, reserved, captions, guard); err != nil {
				t.Fatal(err)
			}
			tip, bend := fanEndpoint(turn, hub)
			if mode == "source" || mode == "target" || mode == "loop" {
				if tip.X < 154 || tip.X > 174 || tip.Y != 60 || tip.X != bend.X || bend.Y != 100 {
					t.Errorf("expected an open lane beside the fixed port, got %v", turn.Points)
				}
			} else if mode == "loop label" {
				if tip.X > 126 || tip.X < 106 || tip.X != bend.X {
					t.Errorf("expected a lane opposite the reserved caption, got %v, %v", tip, bend)
				}
			} else if tip.X != 140 || bend.X != 140 {
				t.Errorf("unexpected move %v, %v", tip, bend)
			}
			if line.Points[0].X != 140 || line.Points[1].X != 140 {
				t.Errorf("fixed route moved: %v", line.Points)
			}
		})
	}
}
