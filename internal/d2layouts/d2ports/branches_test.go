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
		monitor := branchNode(g, "monitor", 200, 156)
		branch := &d2graph.Edge{SrcEdge: h, Dst: monitor, DstArrow: true}
		g.Edges = append(g.Edges, branch)
		p := plan{branches: []*d2graph.Edge{branch}}
		if err := p.routeBranches(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		c := d2exporter.ToConnection(h, nil)
		path := c.EndpointMotionPath(h.EndpointStrokeWidths())
		anchor := path.PointAt(branch.SrcEdgePosition * path.Length())
		if math.Hypot(anchor.X-200, anchor.Y-branch.Route[0].Y) > 1 || math.Abs(anchor.X-branch.Route[0].X) > .01 || anchor.Y > 60 {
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

func TestBranchGroupProjection(t *testing.T) {
	for _, direction := range []string{"right", "left", "down", "up"} {
		t.Run(direction, func(t *testing.T) {
			g := d2graph.NewGraph()
			g.Root.Direction.Value = direction
			a, b := branchNode(g, "a", 0, 0), branchNode(g, "b", 0, 0)
			h := branchHost(g, a, b)
			for _, name := range []string{"cli", "ide", "web", "ci"} {
				branchNode(g, name, 0, 0)
				if _, err := g.Root.ConnectEndpoints([]d2ast.String{d2ast.RawString(name, true)}, nil, nil, h, false, true, ""); err != nil {
					t.Fatal(err)
				}
			}
			entry := branchHost(g, branchNode(g, "start", 0, 0), a)
			exit := branchHost(g, b, branchNode(g, "end", 0, 0))
			layout := func(_ context.Context, projected *d2graph.Graph) error {
				if len(projected.Objects) != 3 || len(projected.Edges) != 2 {
					t.Fatalf("expected one grouped block with entry and exit, got %d boxes and %d edges", len(projected.Objects), len(projected.Edges))
				}
				for _, o := range projected.Objects {
					o.TopLeft = geo.NewPoint(0, 0)
					if o.ID == "a" {
						continue
					}
					side := direction
					if direction == "up" {
						side = "top"
					} else if direction == "down" {
						side = "bottom"
					}
					if o.ID == "start" {
						side = opposite(side)
					}
					pos := branchOffset(*projected.Root.Children["a"].Center(), side, 600)
					o.TopLeft = geo.NewPoint(pos.X-o.Width/2, pos.Y-o.Height/2)
				}
				return nil
			}
			if err := Layout(t.Context(), g, "", layout); err != nil {
				t.Fatal(err)
			}
			if len(h.Route) != 2 || len(entry.Route) < 2 || len(exit.Route) < 2 || len(g.Objects) != 8 || len(g.Edges) != 7 {
				t.Fatalf("an ordinary wire or one of the original shapes went missing")
			}
			for _, e := range g.Edges[1:5] {
				if len(e.Route) != 2 || (e.Route[0].X == e.Route[1].X) != lateral(direction) {
					t.Fatalf("expected perpendicular tap on %s, got %s", e.AbsID(), geo.Points(e.Route).ToString())
				}
			}
			for i, o := range g.Objects {
				for _, other := range g.Objects[:i] {
					if o.Overlaps(*other.Box) {
						t.Fatalf("overlap of %s and %s", o.ID, other.ID)
					}
				}
			}
		})
	}
}

func TestBranchGroupConstraints(t *testing.T) {
	for _, kind := range []string{"pin", "parallel", "fork", "loop", "connected leaf"} {
		t.Run(kind, func(t *testing.T) {
			g := d2graph.NewGraph()
			a, b := branchNode(g, "a", 0, 0), branchNode(g, "b", 0, 0)
			h := branchHost(g, a, b)
			o := branchNode(g, "leaf", 0, 0)
			if _, err := g.Root.ConnectEndpoints(nil, []d2ast.String{d2ast.FlatUnquotedString(o.ID)}, h, nil, false, true, ""); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "pin":
				o.Left = &d2graph.Scalar{Value: "24"}
			case "parallel":
				branchHost(g, a, b)
			case "fork":
				branchHost(g, a, branchNode(g, "c", 0, 0))
			case "loop":
				branchHost(g, b, a)
			case "connected leaf":
				branchHost(g, o, branchNode(g, "c", 0, 0))
			}
			p := plan{}
			p.groupBranches(g)
			if len(p.groups) != 0 {
				t.Fatalf("collapsed a constrained group")
			}
		})
	}
}
