package d2lib

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridNestedInsets(t *testing.T) {
	for _, tc := range []struct {
		name, src, panel string
		vertical         bool
	}{
		{"wider parent", `layout: grid {columns: 2; gap: 8}
Zone: {width: 720; layout: grid {columns: 1; padding: 12}
  Active: {layout: grid {columns: 2; padding: 8}; API -> DB}
}
Notes`, "Zone.Active", false},
		{"taller parent", `layout: grid {rows: 2; gap: 8}
Zone: {height: 480; layout: grid {columns: 1; padding: 12}
  Active: {layout: grid {rows: 2; padding: 8}; API -> DB}
}
Notes`, "Zone.Active", true},
		{"second panel", `layout: grid {columns: 1; gap: 8}
Zone: {layout: grid {columns: 2; padding: 12}
  Active: {layout: grid {columns: 1; padding: 8}; API -> DB}
  Standby: {layout: grid {columns: 1; padding: 8}; API -> DB}
}
Notes: {width: 774}`, "Zone.Standby", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			panel := shapeByID(t, d, tc.panel)
			first, last := shapeByID(t, d, tc.panel+".API"), shapeByID(t, d, tc.panel+".DB")
			if tc.vertical {
				if got := panel.Pos.Y + panel.Height - last.Pos.Y - last.Height; got != 8 {
					t.Errorf("bottom inset %d, want 8", got)
				}
			} else if first.Pos.X-panel.Pos.X != 8 || panel.Pos.X+panel.Width-last.Pos.X-last.Width != 8 {
				t.Errorf("panel x range %d..%d contains API through DB at %d..%d, want 8px insets", panel.Pos.X, panel.Pos.X+panel.Width, first.Pos.X, last.Pos.X+last.Width)
			}
		})
	}
}

func TestGridReflow(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"sibling", `layout: grid {columns: 1; gap: 8}
Region: {
  layout: grid {gap: 4; map: |
    Logs Logs Auth
    Search API _
    DB Cart Users
  |}
  Search -> Users: get
  API -> Users: requests
  Users -> Users: requeue failed events
}
Control: {layout: grid {rows: 1}; Orchestration; "Event aggregation"; Configuration; Reporting}`},
		{"title", `layout: grid {columns: 2; gap: 12}
Region: {
  layout: grid {gap: 12; widths: equal; map: |
    _ Queue Payments Orders Ingress
    Logs Queue Tax _ Ingress
    _ Queue Cache Cache Ingress
  |}
  Orders <- Orders: requeue failed events
  Queue <-> Orders: fetch
}
Services: {layout: grid {columns: 1}; Configuration; Analytics; Reporting; Workers; Security; Routing}`},
		{"loop", `layout: grid {columns: 1; gap: 8}
Region: {
  layout: grid {gap: 20; map: |
    Users _ Auth
    Cart API Logs
    DB Search Logs
  |}
  Logs <- Search
  Cart -> Search: store
  Search -> Logs: reply
  Search <- Search: retry
}
Control: {layout: grid {rows: 1}; "Health checks"; "Event aggregation"; Configuration; Analytics; Reporting}`},
		{"fitted diagonal", `Region: {width: 1132; height: 407
  layout: grid {gap: 40; map: |
    Queue Queue Queue Metrics
    Auth Store API Metrics
    Auth Cache API Metrics
    Mobile Web API _
  |}
  Web -> Metrics
  Queue -> Cache: requests
  Queue.height: fit
}`},
		{"narrow detour", `layout: grid {columns: 2; gap: 12}
Region: {
  layout: grid {gap: 1; map: |
    Client Payments
    Logs Catalog
    Billing Orders
    Outbox Index
  |}
  Catalog -> Payments: "sync\narchive"
  Logs -> Payments: callback
  Logs -> Payments
  Catalog -> Orders
  Billing -> Payments
}
Standby: {height: 804}`},
		{"narrow caption", `layout: grid {columns: 2; gap: 12}
Region: {
  layout: grid {gap: 1; map: |
    Replica Edge
    Queue Service
    Web Admin
    Books Jobs
  |}
  Admin -> Admin: "apply credit\nrecord event"
  Queue <-> Admin
  Queue -> Admin: notify
}
Standby: {height: 480}`},
		{"rounding", `Region: {
  layout: grid {gap: 60; map: |
    Web API Queue DB
    Mobile API Billing DB
    _ API Cache DB
    Logs Logs Logs Logs
  |}
  Mobile <- Mobile: renew lease
  Billing <-> Mobile
  Web -> Mobile: send events
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
			frame := shapeByID(t, d, "Region")
			box := geo.NewBox(geo.NewPoint(float64(frame.Pos.X), float64(frame.Pos.Y)), float64(frame.Width), float64(frame.Height))
			for _, c := range d.Connections {
				for _, pt := range c.Route {
					if !box.Contains(pt) {
						t.Errorf("%s leaves Region at %v", c.ID, pt)
					}
				}
				if c.Label != "" {
					pt := c.GetLabelTopLeft()
					x, y, w, h := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
					if !box.Contains(geo.NewPoint(x, y)) || !box.Contains(geo.NewPoint(x+w, y+h)) {
						t.Errorf("%q leaves Region", c.Label)
					}
				}
			}
		})
	}
}

func TestGridFittedTurn(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 1}
Zone: {layout: grid {columns: 2; padding: 12}
Primary: {
  layout: grid {gap: 20; map: |
    Queue Queue Queue
    Return Audit Order
    Rules _ Billing
    DB DB DB
  |}
  Billing -> Queue: fetch
  DB -> Queue: dispatch
  Rules <- Queue: dispatch
  Queue.width: fit
  Rules.height: fit
}
Secondary: {layout: grid {columns: 1; padding: 12}; Queue -> Replica: restore}
}
Control: {width: 1153; height: 48}`)
	checkTurnClearance(t, d, g)
	checkGridRoutes(t, g)
}

func TestGridReflowCaptionPair(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 2}
Zone: {width: 840; layout: grid {columns: 1}
Active: {
  layout: grid {gap: 12; heights: equal; map: |
    DB Queue API Web
    DB Billing API Mobile
    DB Cache API _
    Logs Logs Logs Logs
  |}
  Logs <-> Cache: store
  Queue -> Cache: requests
  Billing <-> Cache
  Cache -> Mobile: reply
  Web -> Cache: send events
  API -> Cache: send events
  Mobile -> Cache: requests
  Cache -> Cache: retry
}
}
Notes: {height: 854; width: 122}`)
	checkTurnClearance(t, d, g)
}

func TestGridReflowHexagon(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {columns: 1}
Zone: {layout: grid {columns: 2}; height: 709
Primary: {
  layout: grid {columns: 5; gap: 0}
  Users; Search; Tax; Catalog; Pricing
  Auth; Payouts; Bus; API; Cache
  Auth <-> Bus
  Search -> Tax
  Tax.shape: hexagon
}
}`)
	if len(d.Connections) != 2 {
		t.Fatalf("lost link to the hexagon: %d connections", len(d.Connections))
	}
	for _, c := range d.Connections {
		if len(c.Route) < 2 || geo.Route(c.Route).Length() == 0 {
			t.Errorf("collapsed %s", c.ID)
		}
	}
}

func TestGridFacingHole(t *testing.T) {
	t.Run("later row of a span", func(t *testing.T) {
		d, g := compileSizedGrid(t, `layout: grid {columns: 2}
Region: {
  layout: grid {gap: 0; map: |
    Queue Return Rules DB
    Queue Audit _ DB
    Queue Order Billing DB
  |}
  DB -> Audit: queue messages
  Rules -> Audit: dispatch
}`)
		checkTurnClearance(t, d, g)
		c := d.Connections[0]
		pt := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
		n := len(c.Route) - 1
		lo, hi, ok := c.DstArrow.MarkerBounds(c.Route[n-1], c.Route[n], c.StrokeWidth, shapeByID(t, d, c.Dst).StrokeWidth)
		if !ok || geo.NewBox(geo.NewPoint(x, y), w, h).Overlaps(*geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)) {
			t.Fatalf("caption covers the arrow to %s", c.Dst)
		}
	})
	t.Run("loop in the opening", func(t *testing.T) {
		d, g := compileSizedGrid(t, `Region: {
  layout: grid {gap: 0; padding: 8; map: |
    Clients Clients _
    _ Gateway Cache
    DB DB Cache
    Logs Logs Logs
  |}
  Clients: Edge cache
  Logs -> DB: requests
  DB -> DB
  Cache <-> DB: requests
  Clients <- DB
}`)
		checkTurnClearance(t, d, g)
		c := d.Connections[len(d.Connections)-1]
		cell := shapeByID(t, d, "Region.Gateway")
		_, hi, ok := c.SrcArrow.MarkerBounds(c.Route[1], c.Route[0], c.StrokeWidth, shapeByID(t, d, c.Src).StrokeWidth)
		if !ok || hi.X > float64(cell.Pos.X) {
			t.Fatalf("arrow to Clients extends to %g, Gateway starts at %d", hi.X, cell.Pos.X)
		}
	})
}

func TestGridShapedParallelTurn(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {columns: 2; gap: 12}
API; Pricing
Cache; Orders
Pricing -> Cache
Orders -> Cache
Cache -> Pricing
Pricing.shape: hexagon`)
	for _, c := range d.Connections {
		last := len(c.Route) - 1
		length, _ := c.DstArrow.Dimensions(c.StrokeWidth)
		if got := geo.Route(c.Route[last-1:]).Length(); got < length {
			t.Errorf("%s has only %g px for its %g px marker", c.ID, got, length)
		}
	}
}

func TestGridFlushShapedColumns(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {columns: 2; gap: 0}
A; B; C; D
A.shape: cylinder
A -> D
D -> A`)
	a, b := shapeByID(t, d, "A"), shapeByID(t, d, "B")
	if a.Pos.X+a.Width != b.Pos.X {
		t.Errorf("opened a %d px gap between flush columns", b.Pos.X-a.Pos.X-a.Width)
	}
}
