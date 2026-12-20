package d2lib

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridFinalArrivals(t *testing.T) {
	for _, tc := range []struct {
		name, src, cell string
		tips            int
	}{
		{"two bends", `layout: grid {gap: 16; map: |
  Web  _    Logs  _  UI
  Web  CDN  DB    _  UI
  AI   AI   DB    _  _
 |}
DB <-> Web: retry
Web -> DB: fetch`, "DB", 2},
		{"straight and two turns", `layout: grid {gap: 0; map: |
  Queue Users API
  Outbox _ API
  Cache Gateway Gateway
 |}
Outbox -> API: apply credit
Cache <-> API
Cache <-> API
Gateway -> API`, "API", 4},
		{"retry", `layout: grid {columns: 2; gap: 8}
Logs; Search
Cart; Bus
Bus -> Bus: renew lease
Logs -> Bus
Search -> Bus
Cart -> Search`, "Bus", 3},
		{"resized diamond", `Region: {height: 237
  layout: grid {gap: 12; map: |
    Web CLI Agent _ Bus
    API API API API Bus
    Logs Logs Logs _ Bus
  |}
  Bus.shape: diamond
  CLI.shape: square
  API -> Bus
  Web <- Bus
  Bus <- Bus: renew lease
  Logs -> Bus
}`, "Region.Bus", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridArrowSpacing(t, d, tc.cell, tc.tips)
			checkGridCaptionWires(t, d)
			if tc.cell == "Region.Bus" {
				// On a diamond the edge is |x|/w + |y|/h = 1/2 measured
				// from the center. Allow for the rounded vertices.
				box := g.Root.Children["region"].Children["bus"].Box
				center := box.Center()
				for _, c := range d.Connections {
					if c.Dst != tc.cell {
						continue
					}
					p := c.Route[len(c.Route)-1]
					ratio := math.Abs(p.X-center.X)/box.Width + math.Abs(p.Y-center.Y)/box.Height
					if math.Abs(ratio-.5) > .02 {
						t.Errorf("port %v missed the diamond %v", p, box)
					}
				}
				return
			}
			checkGridRoutes(t, g)
			for _, c := range d.Connections {
				for i, b := range c.Route[1:] {
					a := c.Route[i]
					if math.Abs(a.X-b.X) > .5 && math.Abs(a.Y-b.Y) > .5 {
						t.Errorf("connection %s became diagonal between %v and %v", c.ID, a, b)
					}
				}
			}
		})
	}
}

// Moving the short two-way link to free a port can move its caption
// into the panel title. Use the title at its final size and position.
func TestGridFinalArrivalBelowHeading(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 2; gap: 12}
Active: {
  layout: grid {gap: 0; map: |
    Jobs Replica Replica Logs
    Admin Service Outbox Logs
    Web Service Search Edge
  |}
  Web -> Replica
  Replica <-> Jobs: record event
  Jobs -> Web: |md **status** |
  Admin <- Jobs
  Jobs <-> Web: |md **pack and dispatch** |
  Search -> Edge: |md **status** |
  Admin <- Service: status
  Admin <-> Web
}
Standby: {height: 120}`)
	checkGridRoutes(t, g)
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, "Active.Jobs", 2)
	panel := g.Root.Children["active"]
	title := geo.NewBox(panel.GetLabelTopLeft(), float64(panel.LabelDimensions.Width), float64(panel.LabelDimensions.Height))
	for _, c := range d.Connections {
		if c.Label != "record event" {
			continue
		}
		pt := c.GetLabelTopLeft()
		if pt == nil {
			t.Fatal("missing event caption")
		}
		x, y, w, h := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
		box := geo.NewBox(geo.NewPoint(x, y), w, h)
		if box.Overlaps(*title) {
			t.Errorf("event caption %v overlaps panel title %v", box, title)
		}
		return
	}
	t.Fatal("missing record event link")
}
