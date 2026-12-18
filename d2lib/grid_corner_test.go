package d2lib

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridArrowsAtCorners(t *testing.T) {
	// Exercise both a short list of obstacles and the block index
	// used when the same corner appears in a much wider grid.
	var wide strings.Builder
	wide.WriteString("layout: grid {gap: 10; map: |\n")
	for j, row := range []string{"Metrics Cart Cart", "Client _ Console", "Queue Gateway Region"} {
		wide.WriteString(row)
		for i := range 44 {
			fmt.Fprintf(&wide, " Tile%d", 3*i+j)
		}
		wide.WriteByte('\n')
	}
	wide.WriteString("|}\nQueue -> Cart\nQueue <-> Cart\nMetrics -> Cart")
	for name, source := range map[string]string{
		"indexed": wide.String(),
		"narrow column": `West: {
  width: 600
  layout: grid {columns: 2; gap: 1}
  Search; Jobs
  Metrics; Replica
  Orders; Region
  Orders -> Metrics
  Metrics -> Orders: lookup
  Region <- Metrics
  Region <-> Metrics
}`,
		"flush": `layout: grid {columns: 4; gap: 0}
Catalog; Queue; Region; Index
Users; Jobs; Auth; API
Queue -> Jobs
Jobs -> Queue: "verify address\nsync"
Region <-> Jobs: "return order status\nrecord event"
Region <-> Jobs`,
		"stretch": `West: {
  width: 758
  layout: grid {gap: 7; map: |
    Outbox  Batch Gateway
    Outbox  _     Search
    Replica _     Cache
  |}
  Search -> Outbox
  Outbox -> Search
  Cache <- Outbox
}`,
		"hole": `West: {
  width: 878
  layout: grid {gap: 10; map: |
    Client Cache   Cache
    API    _       Search
    Outbox Console Users
  |}
  Cache <-> Outbox
}`,
		"balance": `layout: grid {gap: 10; map: |
  Metrics Cart    Cart
  Client  _       Console
  Queue   Gateway Region
|}
Queue -> Cart
Queue <-> Cart
Metrics -> Cart`,
		"paired": `layout: grid {columns: 2; gap: 12}
Active: {
  layout: grid {columns: 2; gap: 1}
  Stock; Web
  Batch; Region
  Batch -> Stock
  Stock -> Batch
  Stock -> Stock
  Region <-> Stock
  Region <-> Stock
  Stock -> Batch: "record event\nrecord event"
}
Standby: {height: 804}`,
	} {
		t.Run(name, func(t *testing.T) {
			d, g := compileSizedGrid(t, source)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			checkGridCaptionWires(t, d)
			checkGridCornerMarkers(t, d, g)
		})
	}
}

func checkGridCornerMarkers(t *testing.T, d *d2target.Diagram, g *d2graph.Graph) {
	t.Helper()
	for _, c := range d.Connections {
		check := func(head d2target.Arrowhead, id string, a, b *geo.Point) {
			t.Helper()
			lo, hi, ok := head.MarkerBounds(a, b, c.StrokeWidth, shapeByID(t, d, id).StrokeWidth)
			if !ok {
				return
			}
			marker := geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)
			for _, o := range g.Objects {
				if !o.IsContainer() && o.AbsID() != id && marker.Overlaps(*o.Box) {
					t.Errorf("%s marker at %s overlaps %s", c.ID, id, o.AbsID())
				}
			}
		}
		last := len(c.Route) - 1
		if last < 1 {
			t.Fatalf("missing route %s", c.ID)
		}
		check(c.SrcArrow, c.Src, c.Route[1], c.Route[0])
		check(c.DstArrow, c.Dst, c.Route[last-1], c.Route[last])
	}
}

func TestGridCaptionBesideOuterTrack(t *testing.T) {
	t.Run("above a square", func(t *testing.T) {
		d, g := compileSizedGrid(t, `layout: grid {gap: 1; heights: 1 1; map: |
  MQ     Auth _    Agent
  Backup Auth User DB
|}
Auth.shape: square
MQ <-> Agent: write events`)
		checkGridCornerMarkers(t, d, g)
		c := d.Connections[0]
		r := c.Route
		if len(r) != 2 || r[0].Y != r[1].Y {
			t.Fatalf("expected a straight call, got %s", geo.Points(r).ToString())
		}
		_, hi, ok := c.SrcArrow.MarkerBounds(r[1], r[0], c.StrokeWidth, shapeByID(t, d, c.Src).StrokeWidth)
		auth := g.Root.Children["auth"]
		if !ok || hi.Y >= auth.TopLeft.Y-auth.StrokeWidth()/2 {
			t.Errorf("wing at %g touches the outline of Auth at %g", hi.Y, auth.TopLeft.Y)
		}
		checkTurnClearance(t, d, g)
	})
	t.Run("at the left edge", func(t *testing.T) {
		d, g := compileSizedGrid(t, `Zone: {
  layout: grid {gap: 0; padding: 0; heights: equal; map: |
    Agent DB
    Auth  Auth
    MQ    Backup
  |}
  Agent.shape: hexagon
  Auth.shape: square
  MQ.shape: diamond
  MQ.width: fit
  MQ <-> Agent: persist response
}`)
		checkGridCornerMarkers(t, d, g)
		zone := g.Root.Children["zone"]
		c := d.Connections[0]
		p := c.GetLabelTopLeft()
		if p == nil {
			t.Fatal("missing response caption")
		}
		x, _, w, _ := c.LabelFillBounds(p.X, p.Y)
		if x < zone.TopLeft.X || x+w > zone.Children["auth"].TopLeft.X {
			t.Errorf("caption from %g to %g does not fit beside Auth", x, x+w)
		}
	})
}

func TestGridTurnAroundBlockedCell(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"above the cap of a cylinder", `Zone: {
  height: 900
  layout: grid {
    gap: 10
    padding: 0
    heights: equal
    map: |
      Registry  Worker  Worker  Git
      Registry  Logs    _       Git
      Registry  Runner  Runner  Git
    |
  }
  Git.shape: cylinder
  Git.height: fit
  Registry.shape: diamond
  Registry.width: fit
  Worker.shape: square
  Worker.width: fit
  Logs.shape: cylinder
  Logs.width: fit
  Runner.shape: hexagon
  Git <-> Registry: list bundles
  Git <-> Logs: invalidate
  Registry -> Git: received
}`},
		{"two calls above an inset row", `Cluster: {
  height: 1000
  layout: grid {
    gap: 0
    padding: 0
    heights: equal
    map: |
      Router  Billing  Clients
      Router  Watcher  Clients
      Router  API      Clients
    |
  }
  Clients.height: fit
  Router.shape: circle
  Router.height: fit
  Billing.shape: oval
  Clients <- Router: publish event
  Clients <-> Router: reserve
}`},
		{"caption beside the middle row", `Plane: {
  width: 723
  layout: grid {gap: 1; padding: 48; map: |
    UI     UI             UI
    Cache  Jobs           U
    Cache  Viewer         U
    SMS    Notifications  Notifications
  |}
  UI.shape: circle
  Cache.shape: oval
  U.shape: square
  Notifications.shape: square
  UI <- Notifications: look up permissions
}`},
		{"arrow at a short turn", `Production: {
  layout: grid {gap: 4; heights: equal; map: |
    Cache  Proxy     Agent     Backup
    Cache  API       Auth      Frontend
    DB     API       Auth      Frontend
    DB     Firewall  Firewall  _
  |}
  Auth.shape: square
  Frontend.shape: oval
  Firewall.shape: cylinder
  Frontend <- Proxy
  Auth <-> API: write events
}`},
		{"above the queue", `Cluster: {
  width: 2390
  height: 1985
  layout: grid {gap: 2; heights: equal; map: |
    DB     Queue  Tier   Auth
    DB     Queue  _      Auth
    Proxy  Proxy  Agent  Service
  |}
  DB.shape: square
  Proxy.shape: oval
  DB -> Service
  Proxy <- Tier
}`},
		{"a narrow gap for the shaft", `Production: {
  height: 810
  layout: grid {
    gap: 8
    padding: 32
    map: |
      Clients  API      Router
      Clients  Watcher  Router
      Clients  Billing  Router
    |
  }
  Clients.height: fit
  Router.shape: circle
  Router.height: fit
  Billing.shape: oval
  Clients <- Router: lookup
  Clients <-> Router: reserve
}`},
		{"one existing crossing", `Production: {
  height: 810
  layout: grid {
    gap: 8
    padding: 8
    map: |
      Watcher  Router    API       Clients
      Billing  Router    API       Clients
      Billing  Postgres  Postgres  Postgres
    |
  }
  Watcher.shape: square
  API.width: fit
  Clients.shape: square
  Postgres.shape: oval
  Clients -> Router: run checks
  Billing <-> API: ack
  Watcher <- Postgres
  Router -> API: retry
}`},
		{"an empty corner followed by a square", `Plane: {
  height: 1080
  layout: grid {
    gap: 0
    padding: 12
    map: |
      Replica  Auth  Indexer  Indexer
      Replica  Auth  Web      Web
      Journal  HTTP  Web      Web
    |
  }
  Replica.shape: diamond
  Auth.shape: square
  Indexer.shape: square
  Web.shape: oval
  Journal.shape: cylinder
  HTTP.height: fit
  Replica <-> Indexer: rollback
  Indexer <-> Journal: serve
}`},
		{"a circular obstruction", `Zone: {
  width: 1360
  height: 2930
  layout: grid {
    gap: 0
    padding: 6
    map: |
      Replay  _    Logs
      Replay  API  EDGE
      Logs2   API  EDGE
    |
  }
  Replay.shape: diamond
  API.shape: circle
  API.width: fit
  EDGE.shape: diamond
  Logs2.shape: cylinder
  Replay -> EDGE
  Logs2 -> Logs: retry
  EDGE <-> API: retry
}`},
		{"a sloping face", `Production: {
  height: 810
  layout: grid {
    gap: 52
    padding: 0
    widths: equal
    map: |
      Clients  API      API      Watcher  Router
      Clients  _        _        Watcher  Router
      Clients  Billing  Billing  Billing  Router
    |
  }
  Clients.height: fit
  API.width: fit
  Watcher.shape: hexagon
  Billing.shape: circle
  Clients <-> Router: ack
  Clients <- API: "retry\nwith backoff"
  Billing -> Router
  Clients <-> Billing
  Billing -> Watcher
  Clients <-> Billing: get inventory
  Watcher -> Clients: update cache
}`},
		{"rich caption near a rounded port", `Zone: {
  height: 690
  layout: grid {
    gap: 12
    padding: 48
    heights: equal
    map: |
      Session  Backup   Backup
      Session  Memory   Token
      Master   Sidecar  Token
      Gateway  Sidecar  Front
    |
  }
  Backup.width: fit
  Front.style.border-radius: 200
  Backup <-> Sidecar
  Front <- Session: lookup session and confirm
  Front <-> Memory: |md **rebuild** |
}`},
		{"four calls to a rounded face", `Zone: {
  layout: grid {
    gap: 16
    padding: 60
    heights: fit 2 2
    map: |
      Payment  Dedup  Checkout
      Payment  Dedup  Checkout
      Fraud    Dedup  Store
    |
  }
  Payment.style.border-radius: 22
  Dedup.height: fit
  Store <-> Dedup
  Store <-> Payment: invalidate
  Checkout <-> Payment: retry
  Payment <-> Checkout
  Checkout <-> Payment: authorize
  Store -> Checkout: invalidate
}`},
		{"a crossing beside the arrow", `layout: grid {
  gap: 1
  heights: equal
  map: |
    MQ  Backup  Backup  Backup
    MQ  _       _       Agent
    MQ  Auth    Logs    Agent
    MQ  DB      DB      DB
  |
}
MQ.shape: hexagon
Backup.shape: queue
Agent.shape: diamond
Auth.shape: square
Logs.shape: square
Agent <- MQ: launch job
Auth <-> Backup: write events`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			checkTurnClearance(t, d, g)
			checkGridCornerMarkers(t, d, g)
			checkGridCaptionWires(t, d)
		})
	}
}

func TestGridPairBesideCell(t *testing.T) {
	for _, tc := range []struct {
		name, source, node string
		tips               int
	}{
		{"inset between the faces", `Plane: {
  height: 367
  layout: grid {
    gap: 1
    padding: 20
    map: |
      Replica  Replica  Web
      Auth     Auth     Web
      Auth     Auth     Indexer
      HTTP     Docs     Indexer
    |
  }
  Replica.shape: cylinder
  Auth.shape: square
  Indexer.shape: circle
  Docs.shape: circle
  Indexer <-> Replica: notify
  HTTP <-> Replica: verify
  Replica <-> HTTP
}`, "Plane.HTTP", 2},
		{"return beside the caption", `Plane: {
  layout: grid {
    gap: 0
    padding: 0
    map: |
      Jobs    Jobs    UI
      Cache   Cache   Cache
      Viewer  Viewer  Notifications
    |
  }
  Jobs.shape: hexagon
  UI.shape: diamond
  UI.height: fit
  Cache.shape: square
  Viewer.height: fit
  Notifications.shape: queue
  UI <-> Notifications: record payment received
  Notifications <-> UI
}`, "Plane.UI", 2},
		{"return facing a long label", `layout: grid {
  gap: 1
  heights: equal
  map: |
    Notifications  Viewer  Viewer
    Cache          Cache   Cache
    UI             Jobs    Jobs
  |
}
Jobs.shape: hexagon
UI.shape: diamond
UI.height: fit
Cache.shape: square
Viewer.height: fit
UI <-> Notifications: record payment received
Notifications <-> UI`, "UI", 2},
		{"two labeled returns", `layout: grid {
  gap: 4
  heights: equal
  map: |
    Viewer  Viewer  Notifications
    Cache   Cache   Cache
    Jobs    Jobs    UI
  |
}
Jobs.shape: hexagon
UI.shape: diamond
UI.height: fit
Cache.shape: square
Viewer.height: fit
Notifications.shape: queue
UI <-> Notifications: record payment received
Notifications <-> UI: lookup`, "UI", 2},
		{"four calls through a hole", `layout: grid {
  gap: 1
  map: |
    MQ  Backup  Backup  Backup
    MQ  _       _       Agent
    MQ  Auth    Logs    Agent
    MQ  DB      DB      DB
  |
}
Agent.shape: circle
Auth.shape: circle
Logs.shape: hexagon
Agent <-> MQ: send update
Agent -> MQ: retry
MQ <-> Agent: apply change
Agent <- MQ: issue credit`, "MQ", 3},
		{"parallel above a square", `layout: grid {
  gap: 6
  widths: 3 2 1 2
  map: |
    Reader  _       API  Writer
    Store   Client  API  Standby
  |
}
Reader.shape: hexagon
API.shape: square
Standby.height: fit
Reader <-> Writer: fetch
Writer <-> Reader`, "Writer", 2},
		{"retain one outside turn", `Zone: {
  layout: grid {
    gap: 0
    padding: 20
    widths: 2 2 2 2
    map: |
      MQ  Backup  Backup  Backup
      MQ  _       _       Agent
      MQ  Auth    Logs    Agent
      MQ  DB      DB      DB
    |
  }
  Agent.shape: circle
  Auth.shape: circle
  Logs.shape: hexagon
  Agent <-> MQ: send update
  Agent -> MQ: retry
  MQ <-> Agent: apply change
}`, "Zone.MQ", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			checkGridCornerMarkers(t, d, g)
			checkGridArrowSpacing(t, d, tc.node, tc.tips)
			checkTurnClearance(t, d, g)
			checkGridCaptionWires(t, d)
			// At least one path should now fit between the two cells.
			direct := false
			for _, c := range d.Connections {
				direct = direct || len(c.Route) == 2
			}
			if !direct {
				t.Error("both calls still detour around the grid")
			}
		})
	}
}

func TestGridPairPrefersClearGap(t *testing.T) {
	d, g := compileSizedGrid(t, `Zone: {
  width: 1450
  layout: grid {
    gap: 4
    padding: 60
    widths: equal
    map: |
      DB       Scheduler  Scheduler
      Poll     Scheduler  Scheduler
      Webhook  Relay      Relay
      Webhook  Queue      Dead
    |
  }
  Webhook.shape: queue
  Webhook.width: fit
  Scheduler.shape: diamond
  Scheduler.height: fit
  Dead.shape: cylinder
  Relay.shape: queue
  Poll.shape: hexagon
  DB.width: fit
  DB -> Relay
  Scheduler <-> Webhook: retry
  Webhook <- Scheduler: schedule job
}`)
	checkTurnClearance(t, d, g)
	checkGridCornerMarkers(t, d, g)
	checkGridCaptionWires(t, d)
	// Both calls can use the gap between Poll and Relay. Moving the
	// second one around Poll instead would cross the retry.
	if len(d.Connections) != 3 {
		t.Fatalf("got %d connections, want 3", len(d.Connections))
	}
	a, b := d.Connections[1].Route, d.Connections[2].Route
	for i, v := range a[1:] {
		for j, w := range b[1:] {
			if p := geo.IntersectionPoint(a[i], v, b[j], w); p != nil {
				t.Fatalf("schedule and retry intersect at %v", p)
			}
		}
	}
}

func TestGridDiagonalMarker(t *testing.T) {
	// The bounding box of the rotated marker extends past the top
	// right of Logs. Its wings clear Payouts without a detour.
	d, _ := compileSizedGrid(t, `layout: grid {columns: 3; gap: 0}
Cart
Auth
Search
Shipping
Logs
Payouts
Shipping <-> Logs
Search -> Logs
Logs -> Logs
Cart -> Logs
Payouts -> Logs
Auth <-> Logs`)
	r := d.Connections[1].Route
	if len(r) != 2 || r[0].X == r[1].X || r[0].Y == r[1].Y {
		t.Errorf("expected a direct diagonal to Logs, got %s", geo.Points(r).ToString())
	}
}

func TestGridTurnBesideDiamond(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"one bend", `layout: grid {gap: 10; map: |
  DB        DB        Cache     Cache
  Firewall  API       API       Proxy
  Firewall  Auth      Auth      Agent
  _         Frontend  Frontend  Backup
|}
API.shape: diamond
Proxy.shape: oval
Auth.shape: circle
Frontend.shape: oval
Backup.shape: oval
Proxy -> Frontend`},
		{"two bends", `Cluster: {
  height: 525
  layout: grid {gap: 4; map: |
    _         Frontend  Frontend  Backup
    Firewall  Auth      Auth      Agent
    Firewall  API       API       Proxy
    DB        DB        Cache     Cache
  |}
  Frontend.shape: queue
  Auth.shape: diamond
  Agent.shape: square
  Proxy.shape: oval
  Proxy <-> Frontend
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			checkGridCornerMarkers(t, d, g)
			// An open corner of a diamond can carry a wire, but a line
			// crossing the sloped face is still blocked.
			var diamond *d2graph.Object
			for _, n := range g.Objects {
				if n.Shape.Value == d2target.ShapeDiamond {
					diamond = n
				}
			}
			if diamond == nil {
				t.Fatal("missing diamond")
			}
			center := diamond.Center()
			path := d.Connections[0].Route
			for i, b := range path[1:] {
				a := path[i]
				if a.X != b.X && a.Y != b.Y || *a == *b {
					t.Fatalf("expected an orthogonal turn, got %s", geo.Points(path).ToString())
				}
				dx := max(0, min(a.X, b.X)-center.X, center.X-max(a.X, b.X))
				dy := max(0, min(a.Y, b.Y)-center.Y, center.Y-max(a.Y, b.Y))
				if dx/diamond.Width+dy/diamond.Height <= .5 {
					t.Errorf("wire crosses %s in %s", diamond.ID, geo.Points(path).ToString())
				}
			}
		})
	}
}

func TestGridCaptionOnBypass(t *testing.T) {
	d, g := compileSizedGrid(t, `West: {
  width: 918
  layout: grid {gap: 6; map: |
    Edge    Console Console Console  Store
    Index   Batch   Users   Gateway  Store
    Client  Stock   Metrics Orders   Store
    Region  Queue   Cache   Shipping Store
    Billing Web     Web     Web      Store
  |}
  Cache <- Users: "pack and dispatch\narchive"
  Metrics -> Edge
}`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
}

// The opposite direction of a call should still be visible when the label
// cannot slide along its current path. Prefer moving a straight wire before
// adding a turn. Keep the new path inside the existing lanes.
func TestGridCaptionOverParallelWire(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		legs         []int
	}{
		{"slide the labeled call", `layout: grid {
  gap: 12
  map: |
    Backup  MQ
    Auth    Auth
    Auth    Auth
    DB      Agent
  |
}
Auth.shape: square
MQ <- Agent: persist response
Agent <-> Backup`, []int{1, 4}},
		{"turn beside the caption", `Cluster: {
  width: 1293
  layout: grid {
    gap: 0
    padding: 0
    widths: auto
    map: |
      DB  Agent Agent Backup
      DB  Logs  _     Backup
      DB  Auth  _     Backup
      MQ  MQ    MQ    MQ
    |
  }
  Agent.shape: circle
  Auth.shape: circle
  Logs.shape: hexagon
  Agent -> MQ: retry
  MQ <-> Agent: publish event
  Agent <-> MQ: send update
}`, []int{1, 1, 2}},
		{"return above checkout", `Zone: {
  width: 360
  layout: grid {
    gap: 0
    padding: 60
    heights: fit 2 2
    map: |
      Payment  Dedup  Checkout
      Payment  Dedup  Checkout
      Fraud    Dedup  Store
    |
  }
  Payment.width: fit
  Dedup.height: fit
  Store <-> Dedup
  Store <-> Payment: invalidate
  Checkout <-> Payment: retry
  Payment <-> Checkout
  Checkout <-> Payment: authorize
  Store -> Checkout: invalidate
}`, []int{2, 3, 1, 3, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			checkTurnClearance(t, d, g)
			checkGridCornerMarkers(t, d, g)
			checkGridCaptionWires(t, d)
			if len(d.Connections) != len(tc.legs) {
				t.Fatalf("got %d connections, want %d", len(d.Connections), len(tc.legs))
			}
			for i, c := range d.Connections {
				if n := len(c.Route) - 1; n < 1 || n > tc.legs[i] {
					t.Errorf("%s to %s has %d segments, want 1 to %d", c.Src, c.Dst, n, tc.legs[i])
				}
			}
		})
	}
}

// There is room for the write caption below EDGE. Moving the turn above
// the cell instead would cross the call that approaches EDGE from Tasks.
func TestGridPreserveClearCaption(t *testing.T) {
	d, g := compileSizedGrid(t, `Zone: {
  width: 960
  height: 2930
  layout: grid {
    gap: 8
    padding: 20
    map: |
      Tasks  API  Logs
      EDGE   API  Replay
    |
  }
  API.shape: square
  Logs.shape: cylinder
  EDGE.shape: square
  Replay.shape: oval
  EDGE <- Replay
  Tasks -> Replay: write events
  Replay -> Logs: retry
  EDGE <- Tasks
}`)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
	if len(d.Connections) != 4 {
		t.Fatalf("got %d connections, want 4", len(d.Connections))
	}
	a, b := d.Connections[1].Route, d.Connections[3].Route
	for i, v := range a[1:] {
		for j, w := range b[1:] {
			if p := geo.IntersectionPoint(a[i], v, b[j], w); p != nil {
				t.Fatalf("write crosses the call to EDGE at %v", p)
			}
		}
	}
}

// With both outside lanes occupied, a call can still leave and arrive
// on facing sides. Keep the whole route and its caption clear, including
// after the parent applies a new width or height.
func TestGridCallsBetweenFacingSides(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"vertical", `Region: {
  width: 872
  layout: grid {
    gap: 0
    map: |
      Web      Web    Web    Web
      Billing  _      _      Queue
      Billing  Users  Users  Queue
      API      API    API    API
    |
  }
  Web.width: fit
  API.width: fit
  Queue.shape: circle
  API <- Web
  Web -> API: update order
  API <-> Web: receipt
  Billing -> Users: write
}`},
		{"horizontal", `Region: {
  height: 798
  layout: grid {
    gap: 0
    map: |
      Publisher  Metrics  Metrics  _      Broker
      Publisher  Schema   Schema   _      Broker
      Publisher  _        Index    Index  Broker
    |
  }
  Publisher.height: fit
  Broker.height: fit
  Broker.shape: oval
  Publisher -- Broker: ack
  Publisher <-> Broker: publish
  Broker -> Publisher: commit
  Publisher <-> Broker
}`},
		{"caption after stretch", `Region: {
  height: 996
  layout: grid {
    gap: 18
    heights: 2 1 2
    map: |
      Web  _      Billing  _      API
      Web  Users  Users    Users  API
      Web  _      Queue    _      API
    |
  }
  Web.height: fit
  API <-> Web
  Web <-> API: receipt
  API <-> Web
  API -> Web: write
  Web -> API: sync
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
			checkGridCornerMarkers(t, d, g)
			checkGridCaptionWires(t, d)
		})
	}
}
