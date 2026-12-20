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
