package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestAlignLinkedGroups(t *testing.T) {
	t.Parallel()
	for _, flip := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		a := clearanceNode(g, 0, 0, 60, 60)
		b := clearanceNode(g, 240, 80, 60, 60)
		c := clearanceNode(g, 400, 80, 60, 60)
		jog := g.Connect(a, b)
		jog.Points = geo.Route{geo.NewPoint(60, 21), geo.NewPoint(140, 21), geo.NewPoint(140, 101), geo.NewPoint(240, 101)}
		straight := g.Connect(b, c)
		straight.Points = geo.Route{geo.NewPoint(300, 110), geo.NewPoint(400, 110)}
		if flip {
			for _, n := range g.Nodes {
				n.TopLeft.Transpose()
			}
			for _, e := range g.Edges {
				for _, p := range e.Points {
					p.Transpose()
				}
			}
		}
		if changed, err := alignLinkedGroups(t.Context(), g, nil); !changed || err != nil {
			t.Fatalf("alignment: %v, %v", changed, err)
		}
		if len(jog.Points) != 2 || jog.Length() != 180 || straight.Length() != 100 {
			t.Fatalf("unexpected paths %v and %v", jog.Points, straight.Points)
		}
		if flip {
			for _, n := range g.Nodes {
				n.TopLeft.Transpose()
			}
			for _, e := range g.Edges {
				for _, p := range e.Points {
					p.Transpose()
				}
			}
		}
		if a.TopLeft.Y != b.TopLeft.Y || b.TopLeft.Y != c.TopLeft.Y || jog.SourcePort().Y != a.TopLeft.Y+21 || jog.TargetPort().Y != b.TopLeft.Y+21 || straight.SourcePort().Y != b.TopLeft.Y+30 || straight.TargetPort().Y != c.TopLeft.Y+30 {
			t.Fatal("lost rigid row or changed an attachment")
		}
	}
}

func TestAlignLinkedGroupsCentersRow(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 60, 60)
	b := clearanceNode(g, 0, 210, 60, 60)
	c := clearanceNode(g, 150, 190, 60, 60)
	d := clearanceNode(g, 300, 190, 60, 60)
	g.Connect(a, b).Points = geo.Route{geo.NewPoint(30, 60), geo.NewPoint(30, 210)}
	g.Connect(c, d).Points = geo.Route{geo.NewPoint(210, 220), geo.NewPoint(300, 220)}
	if changed, err := alignLinkedGroups(t.Context(), g, nil); !changed || err != nil {
		t.Fatalf("alignment: %v, %v", changed, err)
	}
	if b.TopLeft.Y != 190 || c.TopLeft.Y != 190 || d.TopLeft.Y != 190 || g.Edges[0].TargetPort().Y != 190 {
		t.Fatal("expected a straight row and a shorter approach")
	}
}

func TestAlignLinkedGroupsProtectsFork(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 120, 60, 60)
	for _, y := range []float64{0, 240} {
		n := clearanceNode(g, 220, y, 60, 60)
		g.Connect(a, n).Points = geo.Route{geo.NewPoint(60, 150), geo.NewPoint(120, 150), geo.NewPoint(120, y+30), geo.NewPoint(220, y+30)}
	}
	if changed, err := alignLinkedGroups(t.Context(), g, nil); changed || err != nil {
		t.Fatalf("broke a centered fork: %v, %v", changed, err)
	}
}

func TestAlignLinkedGroupsRejectsUnsafeMoves(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(*layoutgraph.Graph, *layoutgraph.Edge){
		"caption": func(_ *layoutgraph.Graph, e *layoutgraph.Edge) {
			e.Label = &layoutgraph.Label{Text: "caption", Width: 80, Height: 15, Position: label.OutsideTopCenter}
		},
		"arrowhead label": func(_ *layoutgraph.Graph, e *layoutgraph.Edge) {
			e.TargetArrowheadLabel = &layoutgraph.Label{Text: "endpoint", Width: 45, Height: 15}
		},
		"blocked": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			clearanceNode(g, 0, 95, 60, 60)
			clearanceNode(g, 240, -15, 60, 60)
		},
		"parallel": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			// The two end rows are close to short, unrelated wires on opposite
			// sides of the jog. A straightening would extend one coincidence.
			for _, y := range []float64{30, 70, 110} {
				l, r := clearanceNode(g, -170, y-5, 10, 10), clearanceNode(g, 470, y-5, 10, 10)
				l.SetContainer(true)
				r.SetContainer(true)
				g.Connect(l, r).Points = geo.Route{geo.NewPoint(-160, y), geo.NewPoint(470, y)}
			}
		},
		"mirror": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			c := clearanceNode(g, -100, -140, 510, 450)
			c.SetContainer(true)
			e.From.Container = c
			clearanceNode(g, 0, -80, 60, 60).Container = c
			e.To.SetContainer(true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := clearanceNode(g, 0, 0, 60, 60)
			b := clearanceNode(g, 240, 80, 60, 60)
			e := g.Connect(a, b)
			e.Points = geo.Route{geo.NewPoint(60, 30), geo.NewPoint(140, 30), geo.NewPoint(140, 110), geo.NewPoint(240, 110)}
			setup(g, e)
			if changed, err := alignLinkedGroups(t.Context(), g, nil); changed || err != nil {
				t.Fatalf("unsafe shift: %v, %v", changed, err)
			}
			if a.TopLeft.Y != 0 || b.TopLeft.Y != 80 || len(e.Points) != 4 || e.Points[1].Y != 30 {
				t.Fatal("rejected move mutated input")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if changed, err := alignLinkedGroups(ctx, layoutgraph.NewGraph(), nil); changed || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v %v", changed, err)
	}
}

func TestAlignLinkedGroupsKeepsLoopInsideFrame(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	frame := paddingFrame(g, nil, 0, 0, 440, 500)
	a := paddingFrame(g, frame, 100, 80, 60, 60)
	b := paddingFrame(g, frame, 160, 300, 60, 60)
	jog := g.Connect(a, b)
	jog.Points = geo.Route{geo.NewPoint(130, 140), geo.NewPoint(130, 220), geo.NewPoint(190, 220), geo.NewPoint(190, 300)}
	loop := g.Connect(a, a)
	loop.Points = geo.Route{geo.NewPoint(160, 90), geo.NewPoint(378, 90), geo.NewPoint(378, 130), geo.NewPoint(160, 130)}
	if changed, err := alignLinkedGroups(t.Context(), g, nil); !changed || err != nil || len(jog.Points) != 2 {
		t.Fatalf("expected a safe straight route, got %v (%v)", jog.Points, err)
	}
	if gap := frame.Width - loop.Points[1].X; gap < 30 || loop.Points[1].X-a.TopLeft.X != 278 {
		t.Fatalf("loop did not keep its shape and inside margin: %v, gap %g", loop.Points, gap)
	}
}

func TestAlignLinkedGroupsKeepsForkJunction(t *testing.T) {
	t.Parallel()
	for _, x := range []float64{80, 120, 220} {
		g := layoutgraph.NewGraph()
		hub := clearanceNode(g, 0, 90, 60, 60)
		for _, y := range []float64{0, 150, 300} {
			n := clearanceNode(g, 240, y, 60, 60)
			g.Connect(hub, n).Points = geo.Route{geo.NewPoint(60, 120), geo.NewPoint(x, 120), geo.NewPoint(x, y+30), geo.NewPoint(240, y+30)}
		}
		changed, err := alignLinkedGroups(t.Context(), g, nil)
		mid := g.Edges[1].Points
		if err != nil || changed != (x == 120) {
			t.Fatalf("junction at %g: changed=%v, err=%v", x, changed, err)
		}
		if changed && (len(mid) != 3 || *mid[1] != *g.Edges[0].Points[1] || *mid[1] != *g.Edges[2].Points[1] || mid[0].Y != mid[2].Y) {
			t.Fatalf("lost junction on the straight branch: %v", mid)
		}
	}
}

func TestAlignLinkedGroupsKeepsConnectedGap(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 60, 60)
	b := clearanceNode(g, 140, 0, 60, 60)
	e := g.Connect(a, b)
	e.Points = geo.Route{{X: 60, Y: 30}, {X: 140, Y: 30}}
	e.SourceArrowhead, e.TargetArrowhead = "triangle", "triangle"
	s := linkedShift{axis: 0, group: map[*layoutgraph.Node]int{a: 1, b: 2}, a: 1, b: 2, da: 38}
	if _, ok := s.route(e, nil); ok {
		t.Fatal("alignment consumed the clear span of a two-headed connection")
	}
	s.da = 8
	if _, ok := s.route(e, nil); !ok {
		t.Fatal("a full connected gap should be sufficient")
	}
}

func TestAlignLinkedGroupsKeepsUnrelatedWireClear(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 100, 160)
	b := clearanceNode(g, 210, 0, 80, 80)
	c := clearanceNode(g, 0, 240, 100, 160)
	e := g.Connect(b, c)
	e.Points = geo.Route{{X: 210, Y: 40}, {X: 138, Y: 40}, {X: 138, Y: 280}, {X: 100, Y: 280}}
	before, k := bandGeometry(g)
	a.TopLeft.X = 22
	if linkedClear(g, before, k, [][]*geo.Point{e.Points}) {
		t.Fatal("slide moved an unrelated box within 16 px of a wire")
	}
	a.TopLeft.X = 8
	if !linkedClear(g, before, k, [][]*geo.Point{e.Points}) {
		t.Fatal("a 30 px wire gap should be sufficient")
	}
}
