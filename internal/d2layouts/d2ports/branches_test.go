package d2ports

import (
	"context"
	"errors"
	"math"
	"slices"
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

func TestBranchElbow(t *testing.T) {
	from := branchSite{point: geo.Point{X: 20, Y: 30}, side: "bottom"}
	to := branchSite{point: geo.Point{X: 90, Y: 100}, side: "left"}
	host := []*geo.Point{geo.NewPoint(0, 30), geo.NewPoint(40, 30)}
	clear := [][]*geo.Point{host}
	bend := geo.Point{X: 20, Y: 100}
	for _, rev := range []bool{false, true} {
		a, b := from, to
		if rev {
			a, b = b, a
		}
		path := branchElbow(&a, &b, nil, clear, 16, 16)
		if len(path) != 3 || *path[0] != a.point || *path[1] != bend || *path[2] != b.point {
			t.Errorf("wrong elbow %v", path)
		}
	}
	boxes := []*geo.Box{geo.NewBox(geo.NewPoint(10, 60), 20, 10)}
	lines := [][]*geo.Point{host, {geo.NewPoint(50, 80), geo.NewPoint(50, 120)}}
	if branchElbow(&from, &to, boxes, clear, 0, 0) != nil || branchElbow(&from, &to, nil, lines, 0, 0) != nil {
		t.Error("elbow ignored an obstacle")
	}
	if branchElbow(&from, &to, nil, clear, 80, 0) != nil || branchElbow(&from, &to, nil, clear, 0, 80) != nil {
		t.Error("elbow left no room for a marker")
	}
	to.side = "right"
	if branchElbow(&from, &to, nil, clear, 0, 0) != nil {
		t.Error("elbow approached from the wrong direction")
	}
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

// The start of the host is closer to the center of the wide cell
// than its vertical leg. The latter offers a straight branch.
func TestBranchBeyondNearestEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		gap   float64
		arrow bool
	}{
		{"arrow", 29, true},
		{"short", 17, false},
		{"inside preferred lead", 14, false},
		{"padding beyond lead", 26, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := d2graph.NewGraph()
			x := branchNode(g, "x", 25, 200)
			peer := branchNode(g, "peer", 25, 270)
			x.Width, peer.Width = 210, 210
			y := branchNode(g, "y", 580, 495)
			lane := 210 + tc.gap
			h := branchHost(g, x, y, geo.NewPoint(210, 200), geo.NewPoint(lane, 200), geo.NewPoint(lane, 390), geo.NewPoint(580, 390), geo.NewPoint(580, 480))
			h.SrcArrow = tc.arrow
			e := &d2graph.Edge{Src: peer, DstEdge: h, DstArrow: tc.arrow}
			g.Edges = append(g.Edges, e)
			p := plan{branches: []*d2graph.Edge{e}, junctions: true}
			if err := p.routeBranches(t.Context(), g); err != nil {
				t.Fatal(err)
			}
			if len(e.Route) != 2 || math.Abs(e.Route[0].Y-peer.Center().Y) > .001 || e.Route[0].Y != e.Route[1].Y {
				t.Fatalf("expected a direct horizontal branch, got %s", geo.Points(e.Route).ToString())
			}
			_, arrow := e.Arrowheads()
			want := lane - JunctionGap(arrow, h.StrokeWidth())
			if math.Abs(e.Route[1].X-want) > .001 {
				t.Fatalf("expected tap at x=%g with marker clearance, got %g", want, e.Route[1].X)
			}
		})
	}
}

// The junction dot and the arrowhead fit with a small shared gap. The
// preferred lead for a bend must not displace an aligned straight tap.
func TestBranchMarkerGap(t *testing.T) {
	for _, gap := range []float64{16, 17, 20, 21} {
		g := d2graph.NewGraph()
		x := branchNode(g, "x", 0, 0)
		y := branchNode(g, "y", 0, 300)
		peer := branchNode(g, "peer", 25+gap, 105)
		host := branchHost(g, x, y, geo.NewPoint(0, 15), geo.NewPoint(0, 285))
		e := &d2graph.Edge{SrcEdge: host, Dst: peer, DstArrow: true}
		g.Edges = append(g.Edges, e)
		p := plan{branches: []*d2graph.Edge{e}, junctions: true}
		if err := p.routeBranches(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		if len(e.Route) != 2 || math.Abs(e.Route[0].Y-105) > .001 || e.Route[0].Y != e.Route[1].Y {
			t.Errorf("gap %g: expected straight tap, got %s", gap, geo.Points(e.Route).ToString())
		}
	}
}

// A clear lane between two panels is cheaper than going around them,
// even when it is narrower than twice the preferred shape clearance.
func TestBranchClearTurn(t *testing.T) {
	for _, tc := range []string{"clear", "reversed", "shape", "wire", "too close"} {
		t.Run(tc, func(t *testing.T) {
			board := branchBoard{boxes: []*geo.Box{
				geo.NewBox(geo.NewPoint(-50, 10), 50, 230),
				geo.NewBox(geo.NewPoint(14, 10), 40, 230),
			}}
			path := geo.Route{
				{X: 0, Y: 200}, {X: 7, Y: 200}, {X: 7, Y: 260}, {X: -60, Y: 260},
				{X: -60, Y: -10}, {X: 70, Y: -10}, {X: 70, Y: -50},
			}
			switch tc {
			case "reversed":
				slices.Reverse(path)
			case "shape":
				board.boxes = append(board.boxes, geo.NewBox(geo.NewPoint(3, 50), 8, 20))
			case "wire":
				board.lines = [][]*geo.Point{{geo.NewPoint(0, 50), geo.NewPoint(14, 50)}}
			case "too close":
				board.boxes[1].TopLeft.X = 12
			}
			if tc != "clear" && tc != "reversed" {
				// Close the longer alternative around the right side too.
				board.boxes[1].Width = 80
			}
			original := slices.Clone(path)
			got := board.shortenBranch(path, 0, 0)
			if tc == "clear" || tc == "reversed" {
				if len(got) != 5 || *got[2] != (geo.Point{X: 7, Y: -10}) || got[0] != original[0] || got[4] != original[6] {
					t.Fatalf("wanted the clear gutter, got %s", geo.Points(got).ToString())
				}
			} else if !slices.Equal(got, original) {
				t.Fatalf("used a blocked lane: %s", geo.Points(got).ToString())
			}
		})
	}
}

func TestBranchFirstContact(t *testing.T) {
	for _, tc := range []string{"clear", "arrow", "peer marker", "near bend", "label", "wire", "tap", "two crossings"} {
		t.Run(tc, func(t *testing.T) {
			var board branchBoard
			path := d2target.IconMotionPath{
				Points:    []geo.Point{{X: 0, Y: 100}, {X: 200, Y: 100}},
				Distances: []float64{0, 200},
			}
			w := &branchWire{path: path, stroke: 2}
			end, peer := branchEnd{wire: w, arrow: d2target.NoArrowhead}, branchEnd{}
			route := geo.Route{{X: 100, Y: 200}, {X: 100, Y: 50}, {X: 180, Y: 50}, {X: 180, Y: 100}}
			frac := .9
			switch tc {
			case "arrow":
				end.arrow, end.run = d2target.TriangleArrowhead, 14
			case "peer marker":
				peer.run = 90
			case "near bend":
				route[0].X, route[1].X = 5, 5
			case "label":
				board.boxes = []*geo.Box{geo.NewBox(geo.NewPoint(105, 96), 25, 12)}
			case "wire":
				board.lines = [][]*geo.Point{{geo.NewPoint(95, 0), geo.NewPoint(95, 300)}}
			case "tap":
				board.used = []geo.Point{{X: 118, Y: 100}}
			case "two crossings":
				w.path.Points = []geo.Point{{}, {X: 200}, {X: 200, Y: 100}, {Y: 100}}
				w.path.Distances = []float64{0, 200, 300, 500}
				route[1].Y, route[2].Y = -40, -40
			}
			before := slices.Clone(route)
			got := board.trimToHost(route, &end, &peer, &frac)
			if tc != "clear" && tc != "arrow" && tc != "two crossings" {
				if !slices.Equal(before, got) || frac != .9 {
					t.Fatalf("moved tap onto a blocked crossing: %v at %g", got, frac)
				}
				return
			}
			tap := w.path.PointAt(frac * w.path.Length())
			if len(got) != 2 || tap.X != 100 || tap.Y != 100 || got[1].X != tap.X || got[1].Y != tap.Y+JunctionGap(end.arrow, w.stroke) {
				t.Fatalf("expected a straight tap at (100,100), got %v at %v", got, tap)
			}
		})
	}
}

// A tap directly across from the peer would need four bends to go
// around the box. A tap above or below the box needs only one.
func TestBranchBlockedAlignment(t *testing.T) {
	g := d2graph.NewGraph()
	a := branchNode(g, "a", 120, -515)
	b := branchNode(g, "b", 120, 515)
	h := branchHost(g, a, b, geo.NewPoint(120, -500), geo.NewPoint(120, 500))
	h.SrcArrow = true
	peer := branchNode(g, "peer", -25, 0)
	branchNode(g, "block", 60, 0)
	e := &d2graph.Edge{Src: peer, DstEdge: h}
	g.Edges = append(g.Edges, e)
	p := plan{branches: []*d2graph.Edge{e}, junctions: true}
	if err := p.routeBranches(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if len(e.Route) != 3 || e.Route[2].X != 120 || math.Abs(e.Route[2].Y) <= 15 {
		t.Fatalf("expected one turn past the box, got %s", geo.Points(e.Route).ToString())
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

// Straight runs between the middles of two wires all cost the same. Rounding
// must not choose among them, or a wire that grows by a pixel moves its branch
// to another place. A run that something blocks must not win at all, nor must
// one so close to a wall that the router would give it a kink.
func TestBranchStraightRun(t *testing.T) {
	for _, blocker := range []string{"nothing", "shape", "label", "container", "wall"} {
		t.Run(blocker, func(t *testing.T) {
			for grow := range 60 {
				g := d2graph.NewGraph()
				end := 900 + float64(grow)
				upper := branchHost(g, branchNode(g, "a", 375, 33), branchNode(g, "b", end+25, 33), geo.NewPoint(400, 33), geo.NewPoint(end, 33))
				lower := branchHost(g, branchNode(g, "c", 0, 385), branchNode(g, "d", 1000, 385), geo.NewPoint(0, 400), geo.NewPoint(0, 493), geo.NewPoint(1000, 493), geo.NewPoint(1000, 400))
				e := &d2graph.Edge{SrcEdge: upper, DstEdge: lower, DstArrow: true}
				g.Edges = append(g.Edges, e)
				switch blocker {
				case "shape":
					branchNode(g, "x", 500, 225)
				case "label":
					h := branchHost(g, branchNode(g, "x", 315, 225), branchNode(g, "y", 445, 225), geo.NewPoint(340, 225), geo.NewPoint(420, 225))
					h.Label.Value = "retries three times"
					h.LabelDimensions = d2target.TextDimensions{Width: 280, Height: 20}
					h.LabelPosition = new(label.OutsideTopCenter.String())
				case "container":
					x := branchNode(g, "x", 460, 225)
					x.Width = 80
					x.EnsureChild([]d2ast.String{d2ast.RawString("y", true)}).Box = geo.NewBox(geo.NewPoint(445, 215), 20, 10)
				case "wall":
					branchNode(g, "x", 530, 225)
				}
				p := plan{branches: []*d2graph.Edge{e}}
				if err := p.routeBranches(t.Context(), g); err != nil {
					t.Fatal(err)
				}
				if len(e.Route) != 2 || blocker == "nothing" && math.Abs(e.Route[0].X-500) > 1 {
					t.Fatalf("upper wire %d longer: got %s, want a clear straight run nearest the start", grow, geo.Points(e.Route).ToString())
				}
			}
		})
	}
}

// Two wires can be too close for a straight run. The branch then leaves both
// on the same side, and must not turn between two almost equal coordinates.
// A segment without a length is an error, and the diagram was not drawn.
func TestBranchCloseWires(t *testing.T) {
	for grow := range 400 {
		g := d2graph.NewGraph()
		end := 1000 + float64(grow)/4
		lower := branchHost(g, branchNode(g, "a", end+25, 257), branchNode(g, "b", 245, 272), geo.NewPoint(end, 257), geo.NewPoint(580, 257), geo.NewPoint(580, 272), geo.NewPoint(270, 272))
		upper := branchHost(g, branchNode(g, "c", 336, 200), branchNode(g, "d", end+25, 200), geo.NewPoint(336, 215), geo.NewPoint(336, 243), geo.NewPoint(end+25, 243), geo.NewPoint(end+25, 215))
		e := &d2graph.Edge{SrcEdge: lower, DstEdge: upper, DstArrow: true}
		g.Edges = append(g.Edges, e)
		p := plan{branches: []*d2graph.Edge{e}}
		if err := p.routeBranches(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		for i := 1; i < len(e.Route); i++ {
			if a, b := e.Route[i-1], e.Route[i]; math.Hypot(b.X-a.X, b.Y-a.Y) < .01 {
				t.Fatalf("wires to %g: segment %d has no length in %s", end, i, geo.Points(e.Route).ToString())
			}
		}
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
