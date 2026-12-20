package d2ports

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func branchNode(g *d2graph.Graph, name string, x, y float64) *d2graph.Object {
	o := g.Root.EnsureChild([]d2ast.String{d2ast.RawString(name, true)})
	o.Box = geo.NewBox(geo.NewPoint(x-25, y-15), 50, 30)
	return o
}

func branchHost(g *d2graph.Graph, a, b *d2graph.Object, points ...*geo.Point) *d2graph.Edge {
	e := &d2graph.Edge{Src: a, Dst: b, Route: points, DstArrow: true}
	g.Edges = append(g.Edges, e)
	return e
}

func TestBranchPaintedPath(t *testing.T) {
	for _, curve := range []bool{false, true} {
		g := d2graph.NewGraph()
		a, b := branchNode(g, "a", 0, 200), branchNode(g, "b", 400, 200)
		h := branchHost(g, a, b, geo.NewPoint(0, 185), geo.NewPoint(0, 0), geo.NewPoint(400, 0), geo.NewPoint(400, 185))
		h.IsCurve = curve
		// The closest sample on the arch is slightly off the monitor's axis.
		monitor := branchNode(g, "monitor", 200.5, 156)
		branch := &d2graph.Edge{SrcEdge: h, Dst: monitor, DstArrow: true}
		g.Edges = append(g.Edges, branch)
		p := plan{branches: []*d2graph.Edge{branch}}
		if err := p.routeBranches(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		c := d2exporter.ToConnection(h, nil)
		path := c.EndpointMotionPath(h.EndpointStrokeWidths())
		anchor := path.PointAt(branch.SrcEdgePosition * path.Length())
		if len(branch.Route) != 2 || branch.Route[0].X != branch.Route[1].X || branch.Route[1].X != monitor.Center().X {
			t.Fatalf("curve=%v: expected a vertical branch, got %s", curve, geo.Points(branch.Route).ToString())
		}
		if math.Hypot(anchor.X-branch.Route[0].X, anchor.Y-branch.Route[0].Y) > .001 || anchor.Y > 60 {
			t.Fatalf("curve=%v: expected tap on the arch, got %v, route %s", curve, anchor, geo.Points(branch.Route).ToString())
		}
		if len(h.Route) != 4 || h.IsCurve != curve {
			t.Fatal("branch modified its host")
		}
	}
}

func TestBranchToBranch(t *testing.T) {
	g := d2graph.NewGraph()
	line := func(name string, x, y float64) *d2graph.Edge {
		return branchHost(g, branchNode(g, name+"1", x-25, y), branchNode(g, name+"2", x+425, y), geo.NewPoint(x, y), geo.NewPoint(x+400, y))
	}
	x := line("a", 0, 0)
	y := line("b", 45, 150)
	e := &d2graph.Edge{SrcEdge: x, DstEdge: y, DstArrow: true}
	g.Edges = append(g.Edges, e)
	p := plan{branches: []*d2graph.Edge{e}}
	if err := p.routeBranches(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if len(e.Route) != 2 || e.Route[0].X != e.Route[1].X || e.Route[0].Y != 0 || e.Route[1].Y >= 148 || e.Route[1].Y < 140 {
		t.Fatalf("expected one straight run with arrow clearance, got %s", geo.Points(e.Route).ToString())
	}
}

func TestBranchSpacing(t *testing.T) {
	g := d2graph.NewGraph()
	h := branchHost(g, branchNode(g, "a", -25, 0), branchNode(g, "b", 425, 0), geo.NewPoint(0, 0), geo.NewPoint(400, 0))
	p := plan{}
	for i, x := range []float64{350, 50, 250, 150} {
		e := &d2graph.Edge{Src: branchNode(g, string(rune('c'+i)), x, 100), DstEdge: h, DstArrow: true, DstArrowhead: &d2graph.Attributes{Shape: d2graph.Scalar{Value: "circle"}}}
		p.branches = append(p.branches, e)
		g.Edges = append(g.Edges, e)
	}
	if err := p.routeBranches(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	for _, e := range p.branches {
		end := e.Route[len(e.Route)-1]
		if end.Y != 0 || math.Abs(e.Src.Center().X-end.X) > .01 || len(e.Route) != 2 {
			t.Errorf("%s: expected a straight run to the circle centered on host, got %s", e.Src.ID, geo.Points(e.Route).ToString())
		}
	}
}

func TestBranchClearance(t *testing.T) {
	for _, caseName := range []string{"label", "crossing", "shared"} {
		t.Run(caseName, func(t *testing.T) {
			g := d2graph.NewGraph()
			a, b := branchNode(g, "a", -25, 0), branchNode(g, "b", 425, 0)
			h := branchHost(g, a, b, geo.NewPoint(0, 0), geo.NewPoint(400, 0))
			margin := 60.
			switch caseName {
			case "label":
				h.Label.Value = "version control"
				h.LabelDimensions = d2target.TextDimensions{Width: 110, Height: 20}
				h.LabelPosition = new(label.InsideMiddleCenter.String())
			case "crossing":
				branchHost(g, branchNode(g, "north", 200, -105), branchNode(g, "south", 200, 240), geo.NewPoint(200, -90), geo.NewPoint(200, 225))
				margin = 10
			case "shared":
				branchHost(g, a, branchNode(g, "north", 260, -105), geo.NewPoint(0, 0), geo.NewPoint(260, 0), geo.NewPoint(260, -90))
			}
			e := &d2graph.Edge{SrcEdge: h, Dst: branchNode(g, "c", 200, 120), DstArrow: true}
			g.Edges = append(g.Edges, e)
			p := plan{branches: []*d2graph.Edge{e}}
			if err := p.routeBranches(t.Context(), g); err != nil {
				t.Fatal(err)
			}
			anchor := e.Route[0]
			if anchor.Y != 0 || math.Abs(anchor.X-200) < margin || caseName == "shared" && anchor.X < 260 {
				t.Fatalf("branch overlaps %s: %v", caseName, anchor)
			}
		})
	}
}

func TestBranchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g := d2graph.NewGraph()
	g.Edges = []*d2graph.Edge{{}}
	p := plan{branches: g.Edges}
	if err := p.routeBranches(ctx, g); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestBranchGuide(t *testing.T) {
	g := d2graph.NewGraph()
	host := func(name string, y float64) *d2graph.Edge {
		return branchHost(g, branchNode(g, name+"1", -25, y), branchNode(g, name+"2", 425, y), geo.NewPoint(0, y), geo.NewPoint(400, y))
	}
	// Both ends touch their hosts, even at the point with the greater
	// Y coordinate. Neither contact is an obstacle.
	e := &d2graph.Edge{SrcEdge: host("a", 0), DstEdge: host("b", 170)}
	g.Edges = append(g.Edges, e)
	branchNode(g, "block", 200, 85)
	p := plan{branches: []*d2graph.Edge{e}}
	for _, x := range []float64{-1, 200, 450, 92.5} {
		p.guide = func(view BranchGeometry) *geo.Point {
			if view.Edge != e || len(view.Lines) != 2 || len(view.Obstacles) < 5 {
				t.Fatal("guide needs both painted paths and all five obstacles")
			}
			return geo.NewPoint(x, 85)
		}
		err := p.routeBranches(t.Context(), g)
		if x != 92.5 {
			if !errors.Is(err, ErrBranchDetour) {
				t.Fatalf("obstructed or unavailable projection at %g returned %v", x, err)
			}
		} else if err != nil || len(e.Route) != 2 || e.Route[0].X != x || e.Route[1].X != x {
			t.Fatalf("missed clear projection at %g, route %v, error %v", x, e.Route, err)
		}
	}
}
