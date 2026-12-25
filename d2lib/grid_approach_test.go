package d2lib

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A wire can end at the right outline and still cross that cell on the
// way there. Check the whole path, including the unmarked end.
func TestGridFirstContact(t *testing.T) {
	for _, tc := range []struct {
		name, source, cell string
		edge               int
	}{
		{"oval", `Cluster: {
  layout: grid {
    gap: 1
    padding: 24
    widths: equal
    map: |
      _         Frontend  Frontend  Backup
      Firewall  Auth      Auth      Agent
      Firewall  API       API       Proxy
      DB        DB        Cache     Cache
    |
  }
  API.shape: diamond
  Proxy.shape: oval
  Auth.shape: circle
  Frontend.shape: oval
  Backup.shape: oval
  Proxy -> Frontend
}`, "Frontend", 0},
		{"stretched oval", `Zone: {
  width: 780
  height: 1160
  layout: grid {
    gap: 32
    padding: 48
    map: |
      Gateway  Sidecar  Front
      Master   Sidecar  Token
      Session  Memory   Token
      Session  Backup   Backup
    |
  }
  Front.shape: rectangle
  Session.shape: oval
  Session.height: fit
  Backup.height: fit
  Sidecar.shape: oval
  Gateway.shape: rectangle
  Token.shape: square
  Session <-> Front: cache miss
  Front <-> Session: expire
  Session -> Backup
  Front -> Session: rebuild
  Front <- Session: lookup session
  Sidecar -> Session
}`, "Session", 5},
		{"diamond vertex", `Cluster: {
  width: 658
  height: 418
  layout: grid {
    gap: 1
    padding: 24
    widths: equal
    heights: 1 1 1
    map: |
      Client   API      Store
      Reader   API      Writer
      Standby  Standby  Standby
    |
  }
  Writer.shape: diamond
  API.shape: circle
  API.height: fit
  Reader <- Writer: write events
  API <- Writer: fetch user slots
}`, "Writer", 1},
		{"shared face", `Cluster: {
  width: 658
  height: 609
  layout: grid {
    gap: 1
    padding: 0
    widths: 1 2 1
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
  Clients <-> Router: receive
  Clients -- Router: lookup
  Clients <-> Router: reserve
}`, "Clients", 2},
		{"projected bend", `Plane: {
  width: 2764
  layout: grid {
    gap: 12
    padding: 48
    map: |
      GW     GW     Ledger
      Key    Key    _
      DB     Auth   Auth
      Queue  Queue  Reader
    |
  }
  Ledger.shape: circle
  GW.shape: queue
  Key.shape: hexagon
  Key.width: fit
  Auth.shape: circle
  Reader.shape: diamond
  Reader <-> Ledger: serve
  Auth <- Queue
  Ledger -> Queue
}`, "Auth", 1},
		{"projected track", `Plane: {
  width: 1627
  layout: grid {
    gap: 2
    padding: 16
    map: |
      GW     GW     Ledger
      Key    Key    _
      DB     Auth   Auth
      Queue  Queue  Reader
    |
  }
  Ledger.shape: circle
  GW.shape: queue
  Key.shape: hexagon
  Key.width: fit
  Auth.shape: square
  Reader.shape: diamond
  Reader -> Ledger: serve
  Auth <-> Queue
  Ledger <-> Queue
}`, "Auth", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, g := compileSizedGrid(t, tc.source)
			e := g.Edges[tc.edge]
			cell := e.Src
			if cell.ID != tc.cell {
				cell = e.Dst
			}
			if cell.ID != tc.cell || len(e.Route) < 2 {
				t.Fatalf("missing connection to %s", tc.cell)
			}
			center := cell.Center()
			// Allow two pixels for snapping the shape and its vertices.
			for i, b := range e.Route[1:] {
				a := e.Route[i]
				steps := int(math.Ceil(math.Hypot(b.X-a.X, b.Y-a.Y)))
				if steps == 0 {
					t.Fatalf("collapsed segment at %v", a)
				}
				for j := 0; j <= steps; j++ {
					q := a.Interpolate(b, float64(j)/float64(steps))
					x := math.Abs(q.X-center.X) / (cell.Width/2 - 2)
					y := math.Abs(q.Y-center.Y) / (cell.Height/2 - 2)
					distance := max(x, y)
					switch cell.Shape.Value {
					case d2target.ShapeCircle, d2target.ShapeOval:
						distance = math.Hypot(x, y)
					case d2target.ShapeDiamond:
						distance = x + y
					}
					if distance < 1 {
						t.Fatalf("wire enters %s at %v in %s", tc.cell, q, geo.Points(e.Route).ToString())
					}
				}
			}
		})
	}
}

// A wire can start on the exact line of a neighbor's side. Centering it in
// the space beside the arrow must not move it into that neighbor.
func TestGridOutsideArrowBetweenCells(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"rows", `Zone: {
  layout: grid {gap: 20; rows: 2}
  A; B; C; D; E
}
Y <-> Zone.B: publish
Y -> Zone.A`},
		{"beside bar", `Zone: {
  layout: grid {gap: 20; map: |
    A A B C
    _ _ _ _
    _ _ _ _
  |}
}
Y <-> Zone.C
X <- Zone.B
Zone.B <- X: ack`},
		{"single", `Zone: {
  layout: grid {gap: 20; map: |
    A B B C
    D D E _
  |}
}
Zone.A -> Zone.B
X <-> Zone.B`},
		{"columns", `Zone: {
  layout: grid {gap: 20; columns: 3}
  A; B; C; D
}
Zone.B <- X
X -> Zone.B: ack
Zone.B <-> Zone.A`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, g := compileSizedGrid(t, tc.source)
			for _, e := range g.Edges {
				for i, b := range e.Route[1:] {
					s := geo.Segment{Start: e.Route[i], End: b}
					for _, o := range g.Objects {
						if o != e.Src && o != e.Dst && !o.IsContainer() && o.Intersects(s, -1) {
							t.Errorf("%s crosses %s from %v to %v", e.AbsID(), o.AbsID(), *s.Start, *s.End)
						}
					}
				}
			}
		})
	}
}

func TestGridDiagonalArrivals(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {
  gap: 1
  widths: auto
  map: |
    DB         Poll       Webhook  Webhook
    Scheduler  Scheduler  Relay    Queue
    Scheduler  Scheduler  Relay    Dead
  |
}
Webhook.shape: oval
Webhook.height: fit
Scheduler.height: fit
Queue.shape: queue
Dead.shape: hexagon
Relay.width: fit
DB.shape: oval
Webhook -- Scheduler: schedule job
Dead <-> Poll
Poll -> Scheduler
Webhook <- Scheduler: retry
Scheduler -> Webhook: invalidate`)
	checkGridArrowSpacing(t, d, "Webhook", 2)
	checkGridCaptionWires(t, d)
}

// The circle occupies the middle of the row. Three parallel calls
// still fit beside it, even when the UI cell only fits its name.
func TestGridParallelCallsBesideFittedCell(t *testing.T) {
	const cells = `layout: grid {
  gap: %d
  map: |
    Jobs    Jobs    UI
    Cache   Cache   Cache
    Viewer  Viewer  Notifications
  |
}
UI.shape: oval
UI.width: fit
Cache.shape: circle
Viewer.shape: diamond
Notifications.shape: oval
`
	const calls = `UI -> Notifications: copy
UI <-> Notifications: data feed
UI <-> Notifications: copy`
	for _, gap := range []int{0, 1, 2, 4, 8, 16} {
		t.Run(fmt.Sprintf("gap_%d", gap), func(t *testing.T) {
			src := fmt.Sprintf(cells, gap)
			plain, _ := compileSizedGrid(t, src)
			d, _ := compileSizedGrid(t, src+calls)
			checkGridArrowSpacing(t, d, "Notifications", 3)
			checkGridArrowSpacing(t, d, "UI", 2)
			checkGridCaptionWires(t, d)
			lo, hi := plain.InkBoundingBox()
			left, right := d.InkBoundingBox()
			if right.X-left.X > hi.X-lo.X || right.Y-left.Y > hi.Y-lo.Y {
				t.Errorf("calls grew the drawing from %v..%v to %v..%v", lo, hi, left, right)
			}
		})
	}
}

func TestGridParallelCallsAcrossRows(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {
  gap: 24
  map: |
    API   IAM  WWW
    Auth  IAM  WWW
    Auth  IAM  Edge
  |
}
Edge.shape: circle
Auth.shape: oval
WWW.shape: square
IAM.shape: circle
API.shape: diamond
Edge.height: fit
Edge -> Auth: retry
Edge <-> Auth: put
Edge <-> Auth: render`)
	checkGridArrowSpacing(t, d, "Auth", 3)
	checkGridCaptionWires(t, d)
	last := math.Inf(-1)
	for _, c := range d.Connections {
		checkGridInlineCall(t, c, 0)
		if c.Route[0].Y <= last {
			t.Errorf("%q out of order on the face", c.Label)
		}
		last = c.Route[0].Y
	}
}

// A label can clear both wires while sitting exactly halfway between
// them. Check which segment actually carries the text.
func checkGridInlineCall(t *testing.T, c d2target.Connection, segment int) {
	t.Helper()
	pos := label.FromString(c.LabelPosition)
	side, _ := pos.RouteFraction(c.LabelPercentage)
	_, i := pos.GetPointOnRoute(c.Route, c.StrokeWidth, c.LabelPercentage, float64(c.LabelWidth), float64(c.LabelHeight))
	if side != label.UnlockedMiddle || i != segment {
		t.Errorf("%q on %s of segment %d, want it centered on segment %d", c.Label, c.LabelPosition, i, segment)
	}
}

func TestGridVerticalCallLabels(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {
  gap: 0
  map: |
    DB  Agent  Agent  Backup
    DB  Logs   _      Backup
    DB  Auth   _      Backup
    MQ  MQ     MQ     MQ
  |
}
Agent.shape: circle
Auth.shape: circle
Logs.shape: hexagon
Agent -> MQ: retry
Agent <-> MQ: send update
MQ <-> Agent: apply change
MQ <-> Agent: issue credit`)
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, "MQ", 4)
	for _, c := range d.Connections[:3] {
		checkGridInlineCall(t, c, 0)
	}
	// These two captions are wider than the space between the lines.
	a, b := d.Connections[1], d.Connections[2]
	if math.Abs(a.GetLabelTopLeft().Y-b.GetLabelTopLeft().Y) < float64(min(a.LabelHeight, b.LabelHeight)) {
		t.Error("wide labels should be staggered")
	}
}

func TestGridReturnLabelAfterBend(t *testing.T) {
	d, _ := compileSizedGrid(t, `Zone: {
  layout: grid {
    gap: 20
    padding: 60
    map: |
      Git  Worker  Worker  Registry
      Git  _       Logs    Registry
      Git  Runner  Runner  Registry
    |
  }
  Git.width: fit
  Registry.height: fit
  Git.style.border-radius: 10
  Registry.style.border-radius: 64
  Logs.style.border-radius: 32
  Runner.style.border-radius: 64
  Git <- Registry: "list bundles\nbatch 20"
  Registry <-> Runner: invalidate
  Registry <-> Git: 200 OK {style.font-size: 11}
}`)
	checkGridCaptionWires(t, d)
	checkGridInlineCall(t, d.Connections[0], 0)
	checkGridInlineCall(t, d.Connections[2], 1)
}

func TestGridNestedParallelCalls(t *testing.T) {
	d, _ := compileSizedGrid(t, `West: {
  layout: grid {
    gap: 2
    map: |
      UI             Jobs           Jobs
      Cache          Cache          Cache
      Notifications  Notifications  Viewer
    |
  }
  UI.shape: oval
  UI.width: fit
  Notifications.shape: square
  Jobs.shape: square
  Cache.shape: circle
  Viewer.shape: diamond
  UI -> Notifications: copy
  UI <-> Notifications: data feed
}`)
	checkGridCaptionWires(t, d)
}

// The one-way request has the longer text. Its arrow must still point
// to Writer if the two paths change places.
func TestGridExchangeOppositeCalls(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {
  gap: 0
  map: |
    Writer  Writer
    API     API
    Store   Reader
  |
}
Writer <- Reader: rotate credentials
Reader <-> Writer: load`)
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, "Writer", 2)
	checkGridArrowSpacing(t, d, "Reader", 1)
	a, b := d.Connections[0], d.Connections[1]
	if a.Label != "rotate credentials" || a.Src != "Writer" || a.SrcArrow == d2target.NoArrowhead || a.DstArrow != d2target.NoArrowhead {
		t.Fatal("the request must point to Writer")
	}
	if b.Label != "load" || b.Src != "Reader" || b.SrcArrow == d2target.NoArrowhead || b.DstArrow == d2target.NoArrowhead {
		t.Fatal("load must keep both arrows")
	}
	for _, call := range []d2target.Connection{a, b} {
		if len(call.Route) != 4 || call.Route[0].X >= call.Route[1].X || call.Route[2].X <= call.Route[3].X {
			t.Fatalf("unexpected path for %q: %v", call.Label, geo.Points(call.Route))
		}
	}
	if a.Route[1].X <= b.Route[1].X || a.Route[0].Y >= a.Route[3].Y || b.Route[0].Y <= b.Route[3].Y {
		t.Error("the long label needs the outside path, with both routes starting on their original cells")
	}
}

func TestGridExchangeUnlabeledCall(t *testing.T) {
	d, _ := compileSizedGrid(t, `Plane: {
  layout: grid {
    gap: 10
    padding: 0
    map: |
      App   SW  SW  API
      User  SW  SW  Archive
      User  SW  SW  Logs
    |
  }
  App.shape: square
  SW.shape: circle
  App <-> API: prefetch
  App <-> API
  API -> App: sync
}`)
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, "Plane.App", 3)
	checkGridArrowSpacing(t, d, "Plane.API", 2)
	checkGridInlineCall(t, d.Connections[0], 0)
}

func TestGridExchangeBentAndStraightCalls(t *testing.T) {
	d, _ := compileSizedGrid(t, `Zone: {
  layout: grid {
    gap: 4
    padding: 6
    map: |
      Store   Reader
      API     API
      Writer  Writer
    |
  }
  API.shape: circle
  Writer.shape: cylinder
  Writer <-> Reader: write events
  Reader <-> Writer: load
  Writer -> Store
  API <-> Reader
}`)
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, "Zone.Reader", 3)
	if len(d.Connections[0].Route) != 4 || len(d.Connections[1].Route) != 2 {
		t.Error("only the longer caption needs the outer path")
	}
}

// No single swap clears all three calls. The two-way messages still
// need both arrows, even when one of them takes the one-way route.
func TestGridExchangeThreeCalls(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {
  gap: 1
  map: |
    Cart     Store
    Search   Search
    Catalog  Catalog
  |
}
Catalog.shape: square
Catalog.width: fit
Cart.shape: circle
Search.shape: square
Store.shape: cylinder
Cart <-> Catalog: remove item {style.font-size: 16}
Cart <-> Catalog: released {style.font-size: 12}
Cart -> Catalog: reserve stock`)
	checkGridCaptionWires(t, d)
	checkGridArrowSpacing(t, d, "Cart", 2)
	checkGridArrowSpacing(t, d, "Catalog", 3)
	for i, text := range []string{"remove item", "released", "reserve stock"} {
		c := d.Connections[i]
		if c.Label != text || c.Src != "Cart" || c.Dst != "Catalog" || (c.SrcArrow != d2target.NoArrowhead) != (i < 2) || c.DstArrow == d2target.NoArrowhead {
			t.Errorf("changed message or direction for %q", text)
		}
	}
}

// A diagonal through Users and a parallel call both want the lane next
// to it. Give each call a clear path before retrying the pair, even when
// the call that needs to move comes later in the source.
func TestGridDetoursBetweenCells(t *testing.T) {
	d, g := compileSizedGrid(t, `Region: {
  width: 1037
  layout: grid {
    gap: 0
    padding: 1
    map: |
      Web    Web    Web    Web
      Queue  Users  Users  Billing
      API    API    API    API
    |
  }
  Web.width: fit
  API.width: fit
  API -> Web: release
  API -> Web
  API <-> Web: reserve
}`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	checkGridArrowSpacing(t, d, "Region.Web", 3)
	checkGridCaptionWires(t, d)
}

// There is just enough room between the publish and commit calls for
// a wire without arrows. Check the ends after clipping to the rounded
// broker, where a pair of ports on adjacent faces can converge.
func TestGridDetoursAtRoundedCell(t *testing.T) {
	d, g := compileSizedGrid(t, `Region: {
  width: 1263
  height: 382
  layout: grid {
    gap: 3
    padding: 48
    widths: 1 1 1 2
    map: |
      Publisher  Publisher  Publisher  _
      Metrics    Schema     Index      Index
      Broker     Broker     Broker     _
    |
  }
  Publisher.width: fit
  Broker.width: fit
  Broker.style.border-radius: 20
  Metrics.shape: circle
  Schema.height: fit
  Index.shape: diamond
  Index.height: fit
  Publisher <- Broker: commit
  Broker -> Publisher: publish
  Publisher -- Broker: heartbeat
  Publisher <-> Broker: ack
  Broker -> Metrics
}`)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
	commit, beat := d.Connections[0].Route, d.Connections[2].Route
	if n := geo.Route(beat).Length(); n > 300 {
		t.Errorf("heartbeat took the long way around the panel (%g pixels)", n)
	}
	a, b := commit[len(commit)-1], beat[len(beat)-1]
	if math.Hypot(a.X-b.X, a.Y-b.Y) < 4 {
		t.Errorf("commit and heartbeat meet at the rounded corner %v and %v", a, b)
	}
}

// An unsuccessful detour must leave the later caption pass enough
// search budget to separate these two labels.
func TestGridDetoursLeaveCaptionRoom(t *testing.T) {
	d, _ := compileSizedGrid(t, `Cluster: {
  layout: grid {
    gap: 8
    padding: 1
    heights: 2 2 3
    map: |
      UI             Jobs    Jobs
      Cache          Cache   Cache
      Notifications  Viewer  Viewer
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
  Notifications <-> UI: receive
}`)
	checkGridCaptionWires(t, d)
}
