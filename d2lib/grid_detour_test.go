package d2lib

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestGridDetour(t *testing.T) {
	for _, tc := range []struct {
		name, outer  string
		count        int
		panel, links string
	}{
		{"surrounded", "flow: column; rows: 3; gap: 40", 8,
			`"" {layout: grid {columns: 2}; API; Cache; SQL; Log}`, "P4.Log -> P0.Log: sync"},
		{"headings", "columns: 3; gap: 40", 9,
			`Region {layout: grid {columns: 3; padding: 8; gap: 40}; API; Job: Worker; Data: Postgres {shape: cylinder}; Log: Queue}`,
			"P6.API <- P4.Job: connect\nP1.API <-> P7.Data: import\nP5.API -> P1.API: sync\nP4.Log -> P0.Log: connect"},
		{"middle panel", "columns: 5; gap: 12", 15,
			`"" {layout: grid {columns: 2; padding: 16; gap: 16}; API; Job: Worker; Data: Postgres {shape: cylinder}; Log: Queue}`, "P5.Log <-> P7.Data: sync"},
		{"flush", "columns: 5; gap: 0", 15,
			`Central America {layout: grid {columns: 1; padding: 0; gap: 0}; API; Job: Worker; Data: Postgres {shape: cylinder}; Log: Queue}`, "P0.Data -> P6.Data"},
		{"both arrows", "columns: 4; gap: 0", 12,
			`AWS {layout: grid {columns: 1; padding: 8; gap: 0}; API; Job: Worker; Data: Postgres; Log: Queue}`,
			"P0.Job <-> P5.Job\nP6.Job <-> P4.Job: import"},
		{"two wires in the caption gap", "rows: 3; flow: column; gap: 0", 9,
			`Production {layout: grid {columns: 1; padding: 0; gap: 0}; API; Data: SQL}`,
			"P5.API -> P3.API: replication lag\nP4.API -> P0.Data"},
		{"gap for caption", "rows: 4; flow: column; gap: 16", 12,
			`Central America {layout: grid {columns: 1; padding: 4; gap: 0}; API; Job: Worker; Data: Postgres; Log: Queue}`,
			"P4.Job <- P6.Job: write events"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var source strings.Builder
			fmt.Fprintf(&source, "layout: grid {%s}\n", tc.outer)
			for i := 0; i < tc.count; i++ {
				fmt.Fprintf(&source, "P%d: %s\n", i, tc.panel)
			}
			source.WriteString(tc.links)
			d, g := compileSizedGrid(t, source.String())
			checkGridRoutes(t, g)
			if len(d.Connections) != strings.Count(tc.links, "\n")+1 {
				t.Fatal("lost a cross-panel connection")
			}
			for _, c := range d.Connections {
				var caption *geo.Box
				if c.Label != "" {
					p := c.GetLabelTopLeft()
					x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
					caption = geo.NewBox(geo.NewPoint(x, y), w, h)
				}
				for _, s := range d.Shapes {
					var box *geo.Box
					if strings.Contains(s.ID, ".") {
						box = geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
					} else {
						if s.Label == "" {
							continue
						}
						pos := label.FromString(s.LabelPosition)
						box = geo.NewBox(s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
					}
					if caption != nil && box.Overlaps(*caption) {
						t.Errorf("caption of %s covers %s", c.ID, s.ID)
					}
					if s.ID == c.Src || s.ID == c.Dst {
						continue
					}
					for j, b := range c.Route[1:] {
						a := c.Route[j]
						if box.Intersects(geo.Segment{Start: a, End: b}, -1) || box.Contains(a) {
							t.Errorf("%s crosses %s at %v to %v", c.ID, s.ID, a, b)
						}
					}
				}
				if len(c.Route) > 2 {
					for _, m := range []struct {
						head    d2target.Arrowhead
						i, step int
					}{{c.SrcArrow, 0, 1}, {c.DstArrow, len(c.Route) - 1, -1}} {
						a, b := c.Route[m.i], c.Route[m.i+m.step]
						length, _ := m.head.Dimensions(c.StrokeWidth)
						if math.Hypot(a.X-b.X, a.Y-b.Y) < length {
							t.Errorf("%s bends through its %s marker at %v to %v", c.ID, m.head, a, b)
						}
					}
				}
			}
		})
	}
}

// Leave the middle region intact but keep a horizontal sync in the gap
// directly below that row. The nearest visible ports used to send the link
// around all three regions of the bottom row.
func TestGridSyncStaysNearItsRow(t *testing.T) {
	var src strings.Builder
	src.WriteString("layout: grid {columns: 3; gap: 12}\n")
	for i := 0; i < 9; i++ {
		fmt.Fprintf(&src, "P%d: Region {layout: grid {columns: 2; padding: 24; gap: 12}; API; Queue; DB: SQL {shape: cylinder}; Log: Audit}\n", i)
	}
	src.WriteString("P3.DB -> P5.DB: sync")
	d, g := compileSizedGrid(t, src.String())
	checkGridRoutes(t, g)
	middle, next := shapeByID(t, d, "P4"), shapeByID(t, d, "P7")
	c := d.Connections[0]
	if len(c.Route) != 4 || c.Route[1].Y != c.Route[2].Y || c.Route[1].Y <= float64(middle.Pos.Y+middle.Height) || c.Route[1].Y >= float64(next.Pos.Y) {
		t.Fatalf("expected two bends in the gap below the middle region, got %v", c.Route)
	}
}

// The vertical exit from x crosses a lane supplied by a different
// connection. The visibility graph has no turn at that intersection.
func TestGridClearTurn(t *testing.T) {
	const panels = `classes: {
  col.layout: grid {columns: 1; gap: 6; padding: 20}
  floor: {layout: grid {rows: 1; gap: 20; padding: 5}; label.near: top-left}
}
upper: Upper {
  class: floor
  a: {class: col; a-wide-shape-name; x; a3}
  b: {class: col; medium-shape}
}
lower: Lower {
  class: floor
  left-box: {
    g: "" {
      layout: grid {
        gap: 8
        map: |
          p1  two2  thre3
          p4  hub   hub
        |
      }
      [two2; thre3; p4] -> hub
    }
    h: "" {}
  }
  d: {
    class: col
    e: "" {class: col; layout.padding: 8}
    k: "" {}
  }
}
%s
upper.c.n.hub -> lower.d.e.hub
lower.left-box.g.hub -> lower.d.e.hub`
	const markerLabel = "upper.a.x -> lower.d.e.y: {target-arrowhead.label: dest}"
	for _, link := range []string{
		"upper.a.x -> lower.d.e.y",
		"lower.d.e.y -> upper.a.x",
		"upper.a.x <-> lower.d.e.y: msg",
		"upper.a.x -> lower.d.e.y: {style.stroke-width: 4; target-arrowhead.shape: diamond}",
		"upper.a.x <-> lower.d.e.y: {style.stroke-width: 6; source-arrowhead.label: x; source-arrowhead.shape: diamond}",
		markerLabel,
	} {
		t.Run(link, func(t *testing.T) {
			d, g := compileSizedGrid(t, fmt.Sprintf(panels, link))
			checkGridRoutes(t, g)
			checkGridHeadingClear(t, g.Root.Children["lower"], g.Edges)
			frame := g.Root.Children["lower"].Children["d"]
			title := geo.NewBox(frame.GetLabelTopLeft(), float64(frame.LabelDimensions.Width), float64(frame.LabelDimensions.Height))
			for _, c := range d.Connections {
				if l := c.DstLabel; l != nil && l.Label != "" {
					box := geo.NewBox(c.GetArrowheadLabelPosition(true), float64(l.LabelWidth), float64(l.LabelHeight))
					if title.Overlaps(*box) {
						t.Errorf("marker label %s covers the title of d at %s", box.ToString(), title.ToString())
					}
				}
			}
			for _, e := range g.Edges {
				if e.Src.ID != "x" && e.Dst.ID != "x" {
					continue
				}
				p := e.Route
				if len(p) != 5 {
					t.Fatalf("want one turn between the two approaches, got %s", geo.Points(p).ToString())
				}
				for i, b := range p[1:] {
					a := p[i]
					if (b.X-a.X)*(p[4].X-p[0].X) < 0 || (b.Y-a.Y)*(p[4].Y-p[0].Y) < 0 || a.X != b.X && a.Y != b.Y {
						t.Fatalf("expected a direct orthogonal route, got %s", geo.Points(p).ToString())
					}
				}
				return
			}
			t.Fatal("missing connection to x")
		})
	}
	// The second link crosses the host before balancing. A branch
	// initially routes all the way to y, then attaches to the host.
	for _, tc := range []struct{ name, layout, link string }{
		{"shared target", "", "upper.a.a3 -> lower.d.e.y"},
		{"branch", "layout: grid {columns: 1; gap: 0}\n", "upper.a.a3 -- (upper.a.x -> lower.d.e.y)[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.layout + fmt.Sprintf(panels, "upper.a.x -> lower.d.e.y") + "\n" + tc.link
			d, g := compileSizedGrid(t, src)
			checkGridHeadingClear(t, g.Root.Children["lower"], g.Edges)
			var host, other d2target.Connection
			for _, c := range d.Connections {
				switch c.Src {
				case "upper.a.x":
					host = c
				case "upper.a.a3":
					other = c
				}
			}
			p := host.Route
			if len(p) != 5 || p[1].X != p[2].X || p[2].Y != p[3].Y || p[2].X >= p[3].X {
				t.Fatalf("want one direct turn below Lower, got %s", geo.Points(p).ToString())
			}
			q := other.Route
			if len(q) < 2 {
				t.Fatal("missing route from a3")
			}
			end := q[len(q)-1]
			if tc.name == "branch" {
				if other.Dst != host.ID || end.X != p[1].X || end.Y <= p[1].Y || end.Y >= p[2].Y {
					t.Fatalf("branch %v detached from %v", q, p)
				}
			} else {
				checkGridRoutes(t, g)
			}
		})
	}
	t.Run("explicit heading", func(t *testing.T) {
		_, g := compileSizedGrid(t, fmt.Sprintf(panels, markerLabel)+"\nlower.d.label.near: top-center")
		frame := g.Root.Children["lower"].Children["d"]
		if *frame.LabelPosition != label.InsideTopCenter.String() {
			t.Fatal("moved an explicitly positioned heading")
		}
	})
}

// After the outer grid stretches its cells, the second routing pass
// sees the inner frame in addition to the rows it originally routed.
func TestGridSharedGutter(t *testing.T) {
	const firstGrid = "layout: grid {rows: 1; padding: 8}; target; extra"
	const lastGrid = "layout: grid {rows: 1; padding: 8}; c; source"
	for _, tc := range []struct {
		name, first, last, link          string
		frameGap, padding, rowGap, inset int
	}{
		{"forward", "target", lastGrid, "row3.source -> row1.target", 40, 20, 40, 8},
		{"reverse", "target", lastGrid, "row1.target -> row3.source", 40, 20, 40, 8},
		{"caption", "target", lastGrid, "row3.source -> row1.target: msg", 40, 20, 40, 8},
		{"marker", "target", lastGrid, "row3.source -> row1.target: {target-arrowhead.shape: diamond}", 40, 20, 40, 8},
		{"marker label", "target", lastGrid, "row3.source -> row1.target: {target-arrowhead.label: dest}", 40, 20, 40, 8},
		{"ordinary descendants", "target", "source", "row3.source -> row1.target: {target-arrowhead.shape: diamond}", 40, 10, 40, 8},
		{"opposite gutter", "target", "source", "row3.source -> row1.target: {target-arrowhead.label: dest}", 40, 10, 40, 8},
		{"two grids", firstGrid, lastGrid, "row3.source -> row1.target", 40, 20, 40, 8},
		{"opposite corners", firstGrid, "layout: grid {rows: 1; padding: 8}; source; spare", "row3.source -> row1.extra; row3.spare -> row1.target", 40, 20, 40, 8},
		{"two calls", "target; extra", "layout: grid {rows: 1; padding: 8}; source; spare", "row3.source -> row1.target; row3.source -> row1.target", 40, 20, 40, 8},
		{"one pixel offset", firstGrid, "layout: grid {rows: 1; gap: 48; padding: 7}; source", "row3.source <-> row1.target", 0, 16, 48, 7},
		{"extra turn", "target; b", "layout: grid {rows: 1; gap: 26; padding: 0}; c; source", "row1.target -> row3.source", 20, 16, 26, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`outer: {
  layout: grid {rows: 1}
  inner: {
    layout: grid {columns: 1; gap: %d; padding: %d}
    row1: {%s}
    row2: {layout: grid {rows: 1; gap: %d; padding: %d}; a; b}
    row3: {%s}
    %s
  }
}`, tc.frameGap, tc.padding, tc.first, tc.rowGap, tc.inset, tc.last, tc.link)
			d, g := compileSizedGrid(t, src)
			checkGridRoutes(t, g)
			inner := g.Root.Children["outer"].Children["inner"]
			checkGridHeadingClear(t, inner, g.Edges)
			if strings.Contains(tc.link, "target-arrowhead.label") {
				c := d.Connections[0]
				if c.DstLabel == nil || c.DstLabel.Label != "dest" {
					t.Fatal("missing marker label")
				}
				at := c.GetArrowheadLabelPosition(true)
				box := geo.NewBox(at, float64(c.DstLabel.LabelWidth), float64(c.DstLabel.LabelHeight))
				row := inner.Children["row1"]
				if !row.Box.Contains(at) || !row.Box.Contains(geo.NewPoint(at.X+box.Width, at.Y+box.Height)) ||
					box.Overlaps(*row.Children["target"].Box) {
					t.Fatalf("marker label no longer fits beside the target: %s", box.ToString())
				}
			}
			if len(g.Edges) != strings.Count(tc.link, "->") {
				t.Fatalf("missing connection in %q", tc.link)
			}
			middle := inner.Children["row2"].Box
			for j, e := range g.Edges {
				for i, b := range e.Route[1:] {
					leg := geo.Segment{Start: e.Route[i], End: b}
					if !inner.Box.Contains(b) || middle.Intersects(leg, 1) || middle.Contains(b) {
						t.Fatalf("expected a clear gutter inside inner, got %s", geo.Points(e.Route).ToString())
					}
					for _, other := range g.Edges[:j] {
						for k, q := range other.Route[1:] {
							if leg.Intersects(geo.Segment{Start: other.Route[k], End: q}) {
								t.Fatalf("routes cross in the gutter: %v and %v", e.Route, other.Route)
							}
						}
					}
				}
			}
		})
	}
}

// The old caption fraction no longer fits on the shorter route. The
// rounded background needs to clear the frame, even in a tight gutter.
func TestGridSharedGutterCaption(t *testing.T) {
	for _, tc := range []struct{ name, inner string }{
		{"vertical", `layout: grid {columns: 1; padding: 16}
    row1: {target}
    row2: {layout: grid {columns: 1; padding: 16}; a; b}
    row3: {layout: grid {columns: 1; padding: 16}; source; c}`},
		{"horizontal", `layout: grid {rows: 1; padding: 4}
    row1: {layout: grid {rows: 1; padding: 8}; target; extra}
    row2: {layout: grid {columns: 1; padding: 40}; a; b}
    row3: {layout: grid {columns: 1; padding: 40}; c; source}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, fmt.Sprintf(`outer: {
  layout: grid {rows: 1}
  inner: {
    %s
    row3.source -> row1.target: msg
  }
}`, tc.inner))
			checkGridRoutes(t, g)
			inner := g.Root.Children["outer"].Children["inner"]
			c := d.Connections[0]
			p := c.GetLabelTopLeft()
			x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
			if !inner.Box.Contains(geo.NewPoint(x-1, y-1)) || !inner.Box.Contains(geo.NewPoint(x+w+1, y+h+1)) {
				t.Fatalf("caption at (%g, %g) to (%g, %g) needs a gap inside %s", x, y, x+w, y+h, inner.Box.ToString())
			}
		})
	}
}
