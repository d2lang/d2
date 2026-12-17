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

func TestGridResizedSquare(t *testing.T) {
	d, g := compileSizedGrid(t, `Region: {width: 914
  layout: grid {gap: 0; map: |
    Bus Bus Bus
    _ API _
    Logs API Agent
    Logs API CLI
    Logs API Web
  |}
  Bus.shape: square
  Agent.shape: cylinder
  Agent: Account services
  Web -> Bus: dispatch
  Logs <- Bus: dispatch
  API -> Bus: queue messages
  Bus <- Bus
  Agent <- Bus: queue messages
  CLI -> Bus: validate
}`)
	checkTurnClearance(t, d, g)
	checkGridArrowSpacing(t, d, "Region.Bus", 4)
	checkGridCaptionWires(t, d)
	// The retry loop should follow the square as it slides within its track.
	for _, e := range g.Edges {
		if e.Src != e.Dst {
			continue
		}
		for _, q := range e.Route[1 : len(e.Route)-1] {
			if e.Src.Box.Contains(q) {
				t.Errorf("loop folded into the bus at %v", q)
			}
		}
	}
}

func TestGridResizedRoutes(t *testing.T) {
	for _, tc := range []struct{ name, src string }{

		{"spanning oval", `Region: {width: 1200
  layout: grid {map: |
    Queue Queue Queue Metrics
    Auth Store API Metrics
    Auth Cache API Metrics
    Mobile Web API _
  |}
  Queue.shape: oval
  Web <-> Queue
  Auth: {height: fit; width: fit}
}`},
		{"diagonal into an oval", `Region: {height: 720
  layout: grid {map: |
    Mobile Web API _
    Auth Cache API Metrics
    Auth Store API Metrics
    Queue Queue Queue Metrics
  |}
  Metrics.shape: oval
  Metrics <-> Store
}`},
		{"circle centered in a span", `Region: {height: 1810
  layout: grid {map: |
    Source Source Source Source
    Worker Worker Worker Worker
    Sink Queue _ DB
  |}
  Worker.shape: circle
  Source <- Queue
}`},
		{"short interior bend", `Region: {height: 1440
  layout: grid {gap: 8; map: |
    Audit Audit Audit Audit
    Events Rates Fraud _
    Events _ Store Store
    Events Tax Billing Catalog
  |}
  Events.shape: cylinder
  Fraud.shape: oval
  Fraud: Edge cache
  Fraud -> Audit: requests
  Events <- Audit
  Tax <- Audit
  Catalog -> Audit
  Audit -> Tax: reply
}`},
		{"one pixel gutter", `Zone: {width: 2548
  layout: grid {gap: 1; map: |
    Client Edge Core Store
    Client Edge Core _
    Client API Updates Worker
  |}
  Store.shape: cylinder
  Store -> API
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
		})
	}
}

func TestGridResizedGap(t *testing.T) {
	d, g := compileSizedGrid(t, `Region: {width: 1010
  layout: grid {gap: 8; heights: equal; map: |
    Clients _ DB Logs
    Clients Gateway DB Logs
    _ Cache Cache Logs
  |}
  Cache.shape: circle
  DB.shape: diamond
  Clients -> DB: requests
  Gateway <-> DB
}`)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
	if len(d.Connections) != 2 {
		t.Fatalf("got %d calls", len(d.Connections))
	}
	c, other := d.Connections[0], d.Connections[1]

	if len(c.Route) != 2 {
		t.Fatalf("call across the hole has %d points", len(c.Route))
	}
	a, b := other.Route[0], other.Route[1]
	lo, hi, ok := other.SrcArrow.MarkerBounds(b, a, other.StrokeWidth, shapeByID(t, d, "Region.Gateway").StrokeWidth)
	if !ok {
		t.Fatal("missing Gateway marker")
	}
	box := geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)
	if box.Intersects(geo.Segment{Start: c.Route[0], End: c.Route[1]}, 0) {
		t.Fatal("requests runs through the gateway marker")
	}
}

// The first diagonal crosses a horizontal and vertical track boundary
// close together, just off the rounded corner of Order.
func TestGridResizedQueueCorner(t *testing.T) {
	d, _ := compileSizedGrid(t, `Region: {width: 1520; height: 820
  layout: grid {gap: 0; map: |
    DB Billing Order Queue
    DB _ Audit Queue
    DB Rules Return Queue
  |}
  Rules -> Rules
  Return <- Rules
  Audit -> Rules
  Order <- Rules
  DB -> Rules
  Rules -> Queue: reply
  Queue -> Rules: store
  Billing -> Rules
  Order.shape: queue
}`)
	audit := shapeByID(t, d, "Region.Audit")
	for _, c := range d.Connections {
		if c.Src != "Region.Order" {
			continue
		}
		lo, hi, ok := c.SrcArrow.MarkerBounds(c.Route[1], c.Route[0], c.StrokeWidth, shapeByID(t, d, c.Src).StrokeWidth)
		if !ok {
			t.Fatalf("missing marker on %s", c.ID)
		}
		if hi.X > float64(audit.Pos.X) && hi.Y > float64(audit.Pos.Y) {
			t.Errorf("Order marker from %v to %v overlaps Audit", lo, hi)
		}
		return
	}
	t.Fatal("lost the call from Rules to Order")
}

// A projected track boundary can coincide with the box around the
// queue. That is still several pixels short of its curved outline.
func TestGridResizedQueuePort(t *testing.T) {
	d, _ := compileSizedGrid(t, `Zone: {width: 3189
  layout: grid {gap: 0; map: |
    Clients _ DB Logs
    Clients Gateway DB Logs
    _ Cache Cache Logs
  |}
  DB.shape: queue
  Clients -> DB
  DB -> Clients
  Logs <- Clients
  Gateway <- Clients
}`)
	for _, c := range d.Connections {
		if c.Src != "Zone.DB" {
			continue
		}
		a, b := c.Route[0], c.Route[1]
		if math.Hypot(a.X-b.X, a.Y-b.Y) < 1 {
			t.Fatalf("collapsed segment at the left end of the queue, %v to %v", a, b)
		}
		return
	}
	t.Fatal("lost the reply from DB")
}

// When the lanes fan out over a fitted cylinder, the outside lane can
// run along the side wall. It should approach the top beside the other
// link while leaving both captions clear.
func TestGridFittedDatabasePorts(t *testing.T) {
	d, _ := compileSizedGrid(t, `Region: {
  width: 550
  height: 420
  layout: grid {gap: 12; map: |
    Web    Mobile  _
    API    API     Logs
    Orders Billing Logs
    DB     DB      Logs
  |}
  DB: Primary database {shape: cylinder; width: fit}
  Logs.shape: queue
  Mobile.shape: square
  API.shape: oval

  Mobile <- Billing
  API -> Billing: requests
  Billing -> DB: reply
  DB <-> Billing: get
}`)
	const db = "Region.DB"
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, db, 2)
	for _, s := range d.Shapes {
		if s.ID != db {
			continue
		}
		for _, c := range d.Connections {
			if c.Src != db && c.Dst != db {
				continue
			}
			if len(c.Route) != 2 {
				t.Fatalf("expected a single segment for %s, got %d points", c.ID, len(c.Route))
			}
			if math.Abs(c.Route[0].X-c.Route[1].X) > .5 {
				t.Errorf("expected a vertical lane for %s, got %v to %v", c.ID, c.Route[0], c.Route[1])
			}
			p := c.Route[0]
			if c.Dst == db {
				p = c.Route[len(c.Route)-1]
			}
			if p.X < float64(s.Pos.X+5) || p.X > float64(s.Pos.X+s.Width-5) || p.Y > float64(s.Pos.Y+12) {
				t.Errorf("%s meets the side of the database at %v", c.ID, p)
			}
		}
		return
	}
	t.Fatal("missing database")
}

func TestGridResizedOvalTangent(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		link         int
		vertical     bool
	}{
		{"left", `Zone: {width: 960; height: 2930
  layout: grid {gap: 0; padding: 0; map: |
    Replay Logs DB
    _      API  Cache
    EDGE   EDGE EDGE
  |}
  Replay.shape: diamond
  Replay.width: fit
  API.shape: square
  EDGE.shape: oval
  EDGE -> Replay
}`, 0, true},
		{"caption", `Zone: {width: 1360; height: 2930
  layout: grid {gap: 6; widths: 2 1 6; padding: 6; map: |
    EDGE   EDGE    EDGE
    _      API     API
    Replay Replay1 Replay1
  |}
  EDGE.shape: oval
  API.shape: oval
  Replay.shape: hexagon
  Replay -> EDGE
  EDGE -> Replay
  API -> Replay
  Replay1 <- EDGE: load
}`, 3, true},
		{"top", `Zone: {width: 3911; height: 541
  layout: grid {gap: 4; heights: 3 1 6; padding: 20; map: |
    EDGE Cache _
    EDGE Cache Replay
    EDGE API   Replay
  |}
  EDGE.shape: oval
  EDGE.height: fit
  Replay.shape: circle
  Replay <-> EDGE: retry
  API <-> EDGE: write events
  EDGE -> Cache
  Cache <-> API: retry
}`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			path := d.Connections[tc.link].Route
			if len(path) != 2 || tc.vertical && math.Abs(path[0].X-path[1].X) > 1 || !tc.vertical && math.Abs(path[0].Y-path[1].Y) > 1 {
				t.Fatalf("expected a straight lane, got %s", geo.Points(path).ToString())
			}
			api := g.Root.Children["zone"].Children["api"]
			if api.Box.Intersects(geo.Segment{Start: path[0], End: path[1]}, 1) {
				t.Errorf("lane cuts through API")
			}
		})
	}
}
