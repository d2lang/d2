package d2lib

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// The two grids in #1995 have the same three-way branch. The first
// is laid out inside an ordinary container, the second across cells.
func TestGridContainerBranches(t *testing.T) {
	for _, pos := range []string{"", "top-left", "top-right"} {
		t.Run("title="+pos, func(t *testing.T) {
			src := `layout: grid
nested: {
  layout: grid {gap: 24; map: |
    _       origin     _
    outerL  box        outerR
  |}
  box: Container {nodes: {a; b; c}}
  origin -> box.entry
  box.entry -> outerL
  box.entry -> box.nodes.*
  box.entry -> outerR
}
flat: {
  layout: grid {gap: 24; map: |
    _       origin     _
    outerL  entry      outerR
    _       nodes      _
  |}
  nodes: {a; b; c}
  origin -> entry
  entry -> outerL
  entry -> nodes.*
  entry -> outerR
}`
			if pos != "" {
				src += "\nnested.box.label.near: " + pos + "\nflat.nodes.label.near: " + pos
			}
			_, g := compileSizedGrid(t, src)
			checkGridRoutes(t, g)
			nested := g.Root.Children["nested"].Children["box"]
			flat := g.Root.Children["flat"]
			want := label.InsideTopLeft
			if pos == "top-right" {
				want = label.InsideTopRight
			}
			for _, o := range []*d2graph.Object{nested, flat.Children["nodes"]} {
				if *o.LabelPosition != want.String() {
					t.Errorf("%s heading at %s, want %s", o.AbsID(), *o.LabelPosition, want)
				}
				checkGridHeadingClear(t, o, g.Edges)
			}
			checkGridBranch(t, g.Edges, nested.Children["entry"], 3)
			checkGridBranch(t, g.Edges, flat.Children["entry"], 3)
			for _, e := range g.Edges {
				if e.Dst.Parent.ID != "nodes" && len(e.Route) != 2 {
					t.Errorf("%s should be straight, got %v", e.AbsID(), geo.Points(e.Route).ToString())
				}
			}
		})
	}
}

func checkGridHeadingClear(t *testing.T, frame *d2graph.Object, edges []*d2graph.Edge) {
	t.Helper()
	b := geo.NewBox(frame.GetLabelTopLeft(), float64(frame.LabelDimensions.Width), float64(frame.LabelDimensions.Height))
	for _, e := range edges {
		for j, q := range e.Route[1:] {
			if b.Intersects(geo.Segment{Start: e.Route[j], End: q}, 2) {
				t.Errorf("%s crosses %s heading", e.AbsID(), frame.AbsID())
			}
		}
	}
}

func checkGridBranch(t *testing.T, edges []*d2graph.Edge, hub *d2graph.Object, want int) {
	t.Helper()
	var fork *geo.Point
	count := 0
	for _, e := range edges {
		from, to, p := e.Src, e.Dst, e.Route
		if to == hub {
			from, to, p = to, from, slices.Clone(p)
			slices.Reverse(p)
		}
		if from != hub || to.Parent.ID != "nodes" {
			continue
		}
		count++
		start, tip := p[0], p[len(p)-1]
		if math.Abs(start.X-hub.Center().X) > 1 || start.Y != hub.TopLeft.Y+hub.Height ||
			math.Abs(tip.X-to.Center().X) > 1 || tip.Y != to.TopLeft.Y {
			t.Errorf("%s misses a facing midpoint: %s", e.AbsID(), geo.Points(p).ToString())
		}
		if len(p) == 2 && start.X == tip.X {
			continue
		}
		if len(p) != 4 || p[1].X != start.X || p[1].Y != p[2].Y || p[2].X != tip.X ||
			p[1].Y <= start.Y || p[1].Y >= tip.Y || fork != nil && *p[1] != *fork {
			t.Errorf("%s does not branch at %v: %s", e.AbsID(), fork, geo.Points(p).ToString())
			continue
		}
		fork = p[1]
	}
	if count != want {
		t.Fatalf("got %d branches from %s, want %d", count, hub.AbsID(), want)
	}
}

func TestGridContainerEntry(t *testing.T) {
	for _, link := range []string{"hub -> nodes.b", "nodes.b -> hub", "nodes.b <- hub"} {
		_, g := compileSizedGrid(t, fmt.Sprintf(`layout: grid {columns: 1}
hub
nodes: {a; b; c}
%s`, link))
		checkGridRoutes(t, g)
		checkGridHeadingClear(t, g.Root.Children["nodes"], g.Edges)
		p := g.Edges[0].Route
		if len(p) != 2 || p[0].X != p[1].X {
			t.Errorf("%s: got %s, want straight entry", link, geo.Points(p).ToString())
		}
	}
}

func TestGridFittedBranch(t *testing.T) {
	for _, tc := range []struct {
		nodes, links string
		count, gap   int
	}{
		{"a; b", "hub -> nodes.*", 2, 40},
		{"a; b; c", "nodes.* <- hub", 3, 40},
		{"a; b; c", "hub -> nodes.*", 3, 0},
		{"label: Container; a; b; c", "hub -> nodes.*", 3, 40},
		{"label: Container; label.near: top-right; a; b; c", "hub -> nodes.*", 3, 40},
	} {
		_, g := compileSizedGrid(t, fmt.Sprintf(`layout: grid {columns: 1; gap: %d}
hub: {width: fit}
nodes: {%s}
%s`, tc.gap, tc.nodes, tc.links))
		checkGridRoutes(t, g)
		checkGridHeadingClear(t, g.Root.Children["nodes"], g.Edges)
		checkGridBranch(t, g.Edges, g.Root.Children["hub"], tc.count)
	}
}

func TestGridHeadingClearance(t *testing.T) {
	for _, tc := range []struct{ name, hub, title, link string }{
		{"fixed", "hub", "label.near: top-center", "hub -> nodes.*"},
		{"wide", "hub", "label: Server group", "hub -> nodes.b"},
		{"fitted", "hub: {width: fit}", "label.near: top-center", "hub -> nodes.*"},
		{"touching", "hub: {width: fit}", "label.near: top-center", "hub -> nodes.*"},
		{"pinned left", "hub", "label: Server group; label.near: top-left", "hub -> nodes.*"},
		{"incoming", "hub", "label.near: top-center", "nodes.* -> hub"},
		{"clear", "hub", "", "hub -> nodes.a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gap := 40
			if tc.name == "touching" {
				gap = 0
			}
			_, g := compileSizedGrid(t, fmt.Sprintf(`layout: grid {columns: 1; gap: %d}
%s
nodes: {a; b; c; %s}
%s`, gap, tc.hub, tc.title, tc.link))
			checkGridRoutes(t, g)
			frame := g.Root.Children["nodes"]
			want := label.InsideTopCenter
			if tc.name == "pinned left" {
				want = label.InsideTopLeft
			}
			if *frame.LabelPosition != want.String() {
				t.Errorf("moved %s heading to %s", want, *frame.LabelPosition)
			}
			checkGridHeadingClear(t, frame, g.Edges)
			for _, e := range g.Edges {
				child := e.Dst
				if child.Parent != frame {
					child = e.Src
				}
				for _, p := range e.Route {
					if p.Y > child.TopLeft.Y || p.X < frame.TopLeft.X || p.X > frame.TopLeft.X+frame.Width {
						t.Errorf("%s detours around frame: %s", e.AbsID(), geo.Points(e.Route).ToString())
						break
					}
				}
			}
		})
	}
}

func TestGridSeparateBranches(t *testing.T) {
	for _, link := range []string{
		"nodes.* -> hub",
		"hub <-> nodes.*",
		"hub -> nodes.a; nodes.b -> hub; hub -> nodes.c",
		"hub -> nodes.a; hub -> nodes.b: {style.stroke: red}; hub -> nodes.c",
	} {
		_, g := compileSizedGrid(t, `layout: grid {columns: 1}
hub
nodes: {a; b; c}
`+link)
		checkGridRoutes(t, g)
		checkGridHeadingClear(t, g.Root.Children["nodes"], g.Edges)
		ports := map[float64]bool{}
		for _, e := range g.Edges {
			p := e.Route
			if len(p) != 2 || p[0].X != p[1].X || ports[p[0].X] {
				t.Errorf("%s needs separate straight lanes, got %s", link, geo.Points(p).ToString())
			}
			ports[p[0].X] = true
		}
	}
}

func TestGridPreserveHeading(t *testing.T) {
	for _, src := range []string{
		// Invisible spacing constraints leave the heading alone.
		`layout: grid {columns: 1}
hub
nodes: {a; b; c}
hub -> nodes.b: {style.opacity: 0}`,
		// Two independent entries leave the center open.
		`layout: grid {map: |
  west  east
  nodes nodes
|}
west
east
nodes: {a; b; c}
west -> nodes.a
east -> nodes.c`,
		// Neither corner has room above the outer arrowheads.
		`layout: grid {columns: 1}
hub
nodes: {layout: grid {rows: 1}; a; b; c}
hub -> nodes.*`,
	} {
		_, g := compileSizedGrid(t, src)
		checkGridRoutes(t, g)
		frame := g.Root.Children["nodes"]
		if *frame.LabelPosition != label.InsideTopCenter.String() {
			t.Errorf("moved heading to %s for %s", *frame.LabelPosition, src)
		}
		checkGridHeadingClear(t, frame, g.Edges)
	}
}

func TestGridFittedBranchBesideNeighbors(t *testing.T) {
	_, g := compileSizedGrid(t, `layout: grid {gap: 0; map: |
  _     origin  _
  west  entry   east
  _     nodes   _
|}
entry.width: fit
nodes: {label.near: top-center; a; b; c}
origin -> entry
entry -> west
entry -> nodes.*
entry -> east`)
	checkGridRoutes(t, g)
	frame := g.Root.Children["nodes"]
	checkGridHeadingClear(t, frame, g.Edges)
	var start *geo.Point
	for _, e := range g.Edges {
		if e.Dst.Parent != frame {
			continue
		}
		if start != nil && *start != *e.Route[0] {
			t.Errorf("%s leaves the entry at a different point", e.AbsID())
		}
		start = e.Route[0]
	}
}

func TestGridFittedArrivalsClearHeading(t *testing.T) {
	for _, title := range []string{"Container", "Server group", "nodes"} {
		for _, pos := range []string{"top-left", "top-center", "top-right"} {
			_, g := compileSizedGrid(t, fmt.Sprintf(`layout: grid {columns: 1}
hub: {width: fit}
nodes: %s {label.near: %s; a; b; c}
nodes.* -> hub`, title, pos))
			checkGridRoutes(t, g)
			frame := g.Root.Children["nodes"]
			checkGridHeadingClear(t, frame, g.Edges)
			ports := map[geo.Point]bool{}
			for _, e := range g.Edges {
				p := e.Route
				port := *p[len(p)-1]
				if ports[port] {
					t.Errorf("%s at %s hides an arrowhead at %v", title, pos, port)
				}
				ports[port] = true
				for j, q := range p[1:] {
					if q.Y > p[j].Y {
						t.Errorf("%s at %s detours below its source: %s", title, pos, geo.Points(p).ToString())
					}
				}
			}
		}
	}
}

// Four children pack into two rows. Moving the heading out of the
// center here can lead the router between the rows and back up.
func TestGridWrappedBranches(t *testing.T) {
	for _, src := range []string{
		"nodes: {a; b; c; d}\nhub -> nodes.*",
		"nodes: {a; b; c; d}\nnodes.* -> hub",
		"nodes: {alpha; beta; gamma}\nnodes.* -> hub",
	} {
		_, g := compileSizedGrid(t, "layout: grid {columns: 1; gap: 0}\nhub\n"+src)
		checkGridRoutes(t, g)
		frame := g.Root.Children["nodes"]
		checkGridHeadingClear(t, frame, g.Edges)
		if *frame.LabelPosition != label.InsideTopCenter.String() {
			t.Errorf("moved the heading over a gap between children")
		}
		ports := map[geo.Point]bool{}
		for _, e := range g.Edges {
			p := e.Route
			if e.Dst == g.Root.Children["hub"] {
				p = slices.Clone(p)
				slices.Reverse(p)
				if ports[*p[0]] {
					t.Errorf("%s shares an arrowhead with another row", e.AbsID())
				}
				ports[*p[0]] = true
			}
			for i, point := range p[1:] {
				if point.Y < p[i].Y {
					t.Errorf("%s doubles back: %s", e.AbsID(), geo.Points(p).ToString())
				}
			}
		}
	}
}

func TestGridWrappedTitleClearance(t *testing.T) {
	for _, pos := range []string{"top-left", "top-center", "top-right"} {
		for _, link := range []string{"hub -> nodes.*", "nodes.* -> hub"} {
			_, g := compileSizedGrid(t, fmt.Sprintf(`layout: grid {columns: 1; gap: 0}
hub: {width: fit}
nodes: Container {label.near: %s; a; b; c; d; e}
%s`, pos, link))
			checkGridRoutes(t, g)
			checkGridHeadingClear(t, g.Root.Children["nodes"], g.Edges)
		}
	}
}

func TestGridWrappedFrontRow(t *testing.T) {
	for _, link := range []string{"hub -> nodes.*", "nodes.* -> hub"} {
		_, g := compileSizedGrid(t, `layout: grid {columns: 1; gap: 0}
hub
nodes: {a; b; c; d; e}
`+link)
		checkGridRoutes(t, g)
		frame, hub := g.Root.Children["nodes"], g.Root.Children["hub"]
		checkGridHeadingClear(t, frame, g.Edges)
		// Only the first row can connect directly to the hub.
		var front []*d2graph.Edge
		for _, e := range g.Edges {
			if e.Src == hub && e.Dst.TopLeft.Y == frame.Children["a"].TopLeft.Y {
				front = append(front, e)
			}
			if e.Dst == hub && e.Src.TopLeft.Y == frame.Children["a"].TopLeft.Y && len(e.Route) != 2 {
				t.Errorf("%s bends despite a clear entry: %s", e.AbsID(), geo.Points(e.Route).ToString())
			}
		}
		if link == "hub -> nodes.*" {
			checkGridBranch(t, front, hub, 3)
		}
	}
}

// Unequal child widths can crowd two arrows beside a pinned title.
// With several rows, three arrows can all enter one side of a fitted hub.
func TestGridArrivalClearance(t *testing.T) {
	for _, src := range []string{
		"hub\nnodes: Container {label.near: top-left; alpha; beta; gamma}",
		"hub\nnodes: Server group {label.near: top-left; a; b; c; d; e; f}",
		"hub: {width: fit}\nnodes: Server group {a; b; c; d; e; f}",
		"hub: {width: fit}\nnodes: {label.near: top-left; a; b; dashboard}",
		"hub: {width: fit}\nnodes: {label.near: top-right; a; b: Very long box; c}",
		"hub: {width: fit}\nnodes: {label.near: top-left; a; b: load balancer; c}",
		"hub: {width: fit}\nnodes: {a; b: longer server name; c}",
		"hub: {width: fit}\nnodes: Container {label.near: top-center; a: api; b; c}",
		"hub\nnodes: Container {label.near: top-center; a; b: api; c}",
	} {
		_, g := compileSizedGrid(t, "layout: grid {columns: 1; gap: 0}\n"+src+"\nnodes.* -> hub")
		checkGridRoutes(t, g)
		frame := g.Root.Children["nodes"]
		checkGridHeadingClear(t, frame, g.Edges)
		if len(g.Edges) != len(frame.Children) {
			t.Fatalf("%s produced %d arrows for %d children", src, len(g.Edges), len(frame.Children))
		}
		for i, e := range g.Edges {
			tip := e.Route[len(e.Route)-1]
			for _, other := range g.Edges[:i] {
				q := other.Route[len(other.Route)-1]
				// The default triangle is 12px wide. Leave a 2px gap.
				if math.Hypot(tip.X-q.X, tip.Y-q.Y) < 14 {
					t.Errorf("%s: %s and %s have overlapping arrowheads at %v and %v", src, e.AbsID(), other.AbsID(), tip, q)
				}
			}
		}
	}
}
