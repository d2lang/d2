package d2lib

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridClearOpening(t *testing.T) {
	for _, tc := range []struct{ name, size string }{{"natural", ""}, {"resized", "width: 721; height: 1280"}} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, `Zone: {`+tc.size+`
  layout: grid {gap: 0; padding: 0; map: |
    Edge    Edge    Edge    Store
    Cache   API     _       Store
    _       Auth    Replay  Store
    Control Control Control Store
    Logs    Logs    Logs    Backup
  |}
  Store.shape: hexagon
  Cache.shape: cylinder
  Edge.shape: diamond
  Control.shape: oval
  Edge <-> Replay
}`)
			z := g.Root.Children["zone"]
			api, store := z.Children["api"], z.Children["store"]
			r := d.Connections[0].Route
			if len(r) != 2 || r[0].X != r[1].X || r[0].X <= api.TopLeft.X+api.Width+6 || r[0].X >= store.TopLeft.X-6 {
				t.Fatalf("expected a straight line in the open column beside API, got %v", geo.Points(r).ToString())
			}
			edge := z.Children["edge"]
			c := edge.Center()
			ratio := math.Abs(r[0].X-c.X)/edge.Width + math.Abs(r[0].Y-c.Y)/edge.Height
			if math.Abs(ratio-.5) > .02 || math.Abs(r[1].Y-z.Children["replay"].TopLeft.Y) > 1 {
				t.Errorf("line ends off the outline at %v", geo.Points(r).ToString())
			}
		})
	}
}

func TestGridFittedNeighborMarker(t *testing.T) {
	d, g := compileSizedGrid(t, `Zone: {width: 946; height: 1734
  layout: grid {gap: 4; padding: 8; widths: 2 2 4; heights: 2 1 1 1; map: |
    Gateway Gateway Metrics
    API     Tasks   Metrics
    Bus     Bus     Metrics
    Store   Backup  Metrics
  |}
  API.shape: hexagon
  Backup.shape: square
  Tasks.shape: cylinder
  Metrics.shape: cylinder
  Metrics.width: fit
  Gateway.shape: hexagon
  Store.shape: cylinder
  Bus.shape: square
  API <- Store: store
}`)
	r := d.Connections[0].Route
	bus := g.Root.Children["zone"].Children["bus"]
	if len(r) != 2 || r[0].X != r[1].X || r[0].X+6 >= bus.TopLeft.X {
		t.Fatalf("marker must fit left of Bus, got %v", geo.Points(r).ToString())
	}
	checkGridCaptionWires(t, d)
}

func TestGridHorizontalOpening(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {gap: 6; widths: 6 1 2 1; heights: equal; map: |
  Gateway Art   Art   Art
  Gateway _     _     Replay
  Gateway API   DB    Replay
  Gateway Cache Cache Cache
|}
Gateway.shape: diamond
Gateway.height: fit
Replay <-> Gateway: retry`)
	r := d.Connections[0].Route
	row := g.Root.Children["api"]
	if len(r) != 2 || r[0].Y != r[1].Y || r[0].Y+6 >= row.TopLeft.Y {
		t.Fatalf("retry arrow overlaps the next row, got %v", geo.Points(r).ToString())
	}
	checkGridCaptionWires(t, d)
}

func TestGridRoundedBendBelowHeading(t *testing.T) {
	d, g := compileSizedGrid(t, `Zone: {width: 2122; height: 541
  layout: grid {gap: 2; padding: 6; map: |
    Gateway API Replay
    Gateway API Replay
    Gateway API Replay
  |}
  Gateway.shape: diamond
  Gateway.width: fit
  Replay.shape: oval
  Gateway -> Replay
}`)
	z := g.Root.Children["zone"]
	heading := geo.NewBox(z.GetLabelTopLeft(), float64(z.LabelDimensions.Width), float64(z.LabelDimensions.Height))
	r := d.Connections[0].Route
	for i, b := range r[1:] {
		a := r[i]
		if *a == *b || heading.Intersects(geo.Segment{Start: a, End: b}, 1) {
			t.Errorf("invalid bend or heading collision on %v", geo.Points(r).ToString())
		}
	}
}

func TestGridCaptionOpenings(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"beside a square", `Event processing: {
  layout: grid {
    gap: 1
    padding: 20
    map: |
      Ingest  API  Replay
      Jobs    API  Logs
    |
  }
  Ingest.shape: hexagon
  API.shape: square
  Replay.shape: cylinder
  Logs.shape: circle
  Ingest <- Replay: write events
}`},
		{"weighted rows", `Zone: {
  layout: grid {
    gap: 0
    heights: 1 3 3
    padding: 20
    map: |
      Logs  Replay
      API   API
      EDGE  EDGE
    |
  }
  Logs.shape: diamond
  Replay.shape: square
  EDGE.shape: square
  Replay <-> EDGE: write events
  API <- EDGE: load
  Logs <- Replay
  Logs <-> Replay: retry
}`},
		{"parallel requests", `Zone: {
  layout: grid {
    gap: 2
    padding: 20
    map: |
      EDGE     API      Replay
      Tasks    API      Logs
      Monitor  Monitor  Monitor
    |
  }
  EDGE.shape: diamond
  API.shape: square
  API.width: fit
  Replay.shape: queue
  Tasks.shape: queue
  EDGE <-> Replay: retry
  Logs <-> EDGE
  Replay <-> EDGE: load
  EDGE <- Tasks
}`},
		{"self loop", `layout: grid {
  gap: 12
  map: |
    Worker    ETL  ETL  Batch
    Accounts  ETL  ETL  Billing
  |
}
ETL.shape: square
ETL.width: fit
Accounts.shape: diamond
Billing -> Accounts: wake worker
ETL -> Billing
Billing -> Accounts: copy
Accounts -> Accounts`},
		{"vertical caption beside a short row", `layout: grid {
  gap: 6
  map: |
    API      SW   SW   App
    Archive  SW   SW   User
    SMS      SMS  SMS  SMS
  |
}
API.shape: oval
SW.shape: square
App.shape: circle
User.shape: queue
SMS.shape: square
SMS.width: fit
SMS <- SW: load shipping address`},
		{"square beside a spanning neighbor", `Plane: {
  layout: grid {
    gap: 6
    padding: 28
    map: |
      App   App  App  App
      User  SW   API  Archive
      Logs  SMS  API  Archive
    |
  }
  API.shape: square
  Logs.shape: diamond
  App -> API: look up permissions
}`},
		{"loop under the call", `Plane: {
  layout: grid {
    gap: 25
    padding: 12
    map: |
      Billing  ETL  Accounts
      Billing  ETL  Accounts
      Batch    ETL  Worker
    |
  }
  ETL.height: fit
  Billing -> Accounts: load shipping address
  ETL <-> ETL: serve
}`},
		{"three calls over a circle", `layout: grid {
  gap: 2
  widths: equal
  map: |
    MQ      Auth  Agent
    Backup  Auth  DB
  |
}
MQ.shape: hexagon
Auth.shape: circle
MQ -> Agent: apply change
Agent <-> MQ: load
MQ -> Backup: retry
Agent -> MQ`},
		{"return beside a hexagon", `Plane: {
  layout: grid {
    gap: 16
    padding: 12
    heights: 1 1
    map: |
      Queue   Auth  Ledger
      Reader  Auth  Ledger
    |
  }
  Auth.shape: square
  Ledger.shape: hexagon
  Reader.shape: queue
  Ledger <-> Reader: serve
  Ledger -> Reader: heartbeat
  Queue <- Reader
  Ledger -> Reader
}`},
		{"parallel calls crossing a row boundary", `layout: grid {
  gap: 6
  widths: 3 1 1
  map: |
    Service  Auth  HTTP
    Replica  Auth  Indexer
    Replica  Web   Indexer
    Docs     Docs  Journal
  |
}
HTTP.shape: diamond
Replica.shape: cylinder
Indexer.shape: oval
Web.shape: square
Replica -> Indexer: load shipping address
Web <- HTTP
Replica <- Indexer: wake worker`},
		{"parallel calls in a fixed width panel", `Plane: {
  width: 441
  layout: grid {
    gap: 4
    padding: 48
    map: |
      Accounts  ETL  Billing
      Worker    ETL  Batch
    |
  }
  ETL.shape: square
  Billing.shape: circle
  Accounts <-> Billing: rollback
  Accounts <- Billing: record payment received
  ETL <- Batch
  Billing <- Accounts: update index
}`},
		{"lone call to a cylinder", `layout: grid {
  gap: 20
  heights: equal
  map: |
    App      App  App  App
    Archive  API  SW   User
    Archive  API  SMS  Logs
  |
}
App.shape: cylinder
API.shape: square
API -> App: look up permissions`},
		{"three calls around a growing square", `Plane: {
  height: 589
  layout: grid {
    gap: 0
    padding: 48
    widths: equal
    map: |
      App  User     Logs
      SW   _        Edge
      SW   _        Edge
      API  Archive  SMS
    |
  }
  App.shape: queue
  User.shape: cylinder
  Logs.shape: queue
  SW.shape: square
  Edge.shape: square
  Edge.height: fit
  Archive.shape: circle
  Archive.width: fit
  API -> App: data feed
  App -> API: deploy image
  App <-> API: verify
  User -> User
}`},
		{"caption on a crossing", `layout: grid {
  gap: 0
  widths: 1 2 1 3
  heights: equal
  map: |
    Store  EDGE    EDGE   EDGE
    Store  _       API    Cache
    Store  Replay  Logs   _
    Store  Batch   Batch  Batch
  |
}
Replay.shape: oval
EDGE <-> Replay: retry
API -> Store: write events`},
		{"loop against a vertical call", `Plane: {
  height: 589
  layout: grid {
    gap: 56
    padding: 4
    widths: equal
    map: |
      Admin     ETL  ETL  Batch
      Worker    ETL  ETL  Batch
      Accounts  ETL  ETL  Billing
    |
  }
  Admin.shape: diamond
  ETL.shape: circle
  Accounts.shape: oval
  Billing.width: fit
  Accounts <-> Billing: prefetch
  Accounts -> Accounts: data feed
  Accounts <-> Worker: record payment received
  Accounts <-> Billing: ack
  Accounts <- Billing: data feed
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			checkGridCaptionWires(t, d)
			var captions []geo.Box
			for _, c := range d.Connections {
				if c.Label == "" {
					continue
				}
				p := c.GetLabelTopLeft()
				if p == nil {
					t.Fatalf("missing position for %q", c.Label)
				}
				x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
				b := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, o := range g.Objects {
					if !o.IsContainer() && b.Overlaps(*o.Box) {
						t.Errorf("caption %q covers %s", c.Label, o.ID)
					}
				}
				for _, other := range captions {
					if b.Overlaps(other) {
						t.Errorf("caption %q overlaps another caption", c.Label)
					}
				}
				captions = append(captions, *b)
				for _, o := range d.Connections {
					check := func(id string, head d2target.Arrowhead, from, to *geo.Point) {
						lo, hi, ok := head.MarkerBounds(from, to, o.StrokeWidth, shapeByID(t, d, id).StrokeWidth)
						if ok && b.Overlaps(*geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)) {
							t.Errorf("caption %q covers the arrow at %s", c.Label, id)
						}
					}
					r := o.Route
					check(o.Src, o.SrcArrow, r[1], r[0])
					check(o.Dst, o.DstArrow, r[len(r)-2], r[len(r)-1])
				}
			}
			if len(captions) == 0 {
				t.Fatal("missing captions")
			}
		})
	}
}

func TestGridCaptionNearRoundedQueue(t *testing.T) {
	d, g := compileSizedGrid(t, `Plane: {
  height: 589
  layout: grid {
    gap: 0
    padding: 48
    widths: equal
    map: |
      App  User     Logs
      SW   _        Edge
      SW   _        Edge
      API  Archive  SMS
    |
  }
  App.shape: queue
  User.shape: cylinder
  Logs.shape: queue
  SW.shape: square
  Edge.shape: square
  Edge.height: fit
  Archive.shape: circle
  Archive.width: fit
  API -> App: data feed
  User <- Archive
  App -> API: deploy image
  App <-> API: verify
  User -> User
}`)
	sw := g.Root.Children["plane"].Children["sw"]
	c := d.Connections[0]
	p := c.GetLabelTopLeft()
	if p == nil {
		t.Fatalf("missing caption on %s", c.ID)
	}
	x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
	if b := geo.NewBox(geo.NewPoint(x, y), w, h); b.Overlaps(*sw.Box) {
		t.Errorf("caption %q inside the square", c.Label)
	}
	if len(c.Route) != 4 || c.Route[1].X != c.Route[2].X || math.Abs(c.Route[3].Y-c.Route[2].Y) > .5 {
		t.Errorf("lost the two turns beside the queue in %v", geo.Points(c.Route).ToString())
	}
}

func TestGridCaptionProtectsMultilineText(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {columns: 2; gap: 12}
Active: {
  layout: grid {
    gap: 0
    map: |
      Shipping  Shipping  Shipping  Shipping  Shipping
      Cache     Stock     Metrics   Orders    Payments
      Cache     Service   Search    Console   Payments
      Index     Index     Index     Index     Index
    |
  }
  Metrics -> Cache: "apply credit\nship item"
  Shipping <- Orders: "事前承認\narchive"
  Metrics -> Cache: "schedule delivery\nrecord event"
  Payments <- Stock: "sync\nship item"
  Shipping <-> Search: "事前承認\nlookup"
  Shipping <-> Metrics: "status\nstatus"
  Cache -> Search: "callback\nschedule delivery"
  Shipping -> Stock: "verify address\narchive"
}
Standby: {height: 512}`)
	c := d.Connections[7]
	p := c.GetLabelTopLeft()
	if p == nil {
		t.Fatalf("missing caption on %s", c.ID)
	}
	x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
	// A line that brushes the background should stay outside the text.
	b := geo.NewBox(geo.NewPoint(x+3, y+1), w-6, h-2)
	other := d.Connections[2]
	for j, v := range other.Route[1:] {
		u := other.Route[j]
		if b.Contains(u) || b.Contains(v) || b.Intersects(geo.Segment{Start: u, End: v}, 0) {
			t.Errorf("%q covers the wire from %s to %s", c.Label, other.Src, other.Dst)
			break
		}
	}
}

func TestGridCaptionKeepsOpenLane(t *testing.T) {
	// The diagonal already clears the square and fits its caption.
	d, _ := compileSizedGrid(t, `layout: grid {
  gap: 0
  map: |
    Writer  API  Reader
    Writer  API  Store
  |
}
Writer.shape: square
API.shape: square
Reader.shape: hexagon
Store.shape: diamond
Store.height: fit
Writer <-> Reader: reserve capacity`)
	c := d.Connections[0]
	writer, reader := shapeByID(t, d, "Writer"), shapeByID(t, d, "Reader")
	gap := reader.Pos.X - writer.Pos.X - writer.Width
	if len(c.Route) != 2 || gap >= c.LabelWidth {
		t.Errorf("wanted a direct link through the opening, got %d points and gap %d for %d px caption", len(c.Route), gap, c.LabelWidth)
	}
}

func TestGridTurnsAtSharedEnd(t *testing.T) {
	d, _ := compileSizedGrid(t, `Plane: {
  height: 367
  layout: grid {
    gap: 16
    padding: 28
    map: |
      Z              Z      SMS
      Notifications  U      UI
      Notifications  Cache  UI
      Viewer         Cache  Jobs
    |
  }
  Notifications.shape: diamond
  Notifications.width: fit
  U.shape: circle
  UI.shape: diamond
  Viewer.shape: oval
  Notifications <- UI: look up permissions
  Jobs <-> Notifications
  Jobs <-> U
  Z -> Notifications: data feed
  UI <-> Notifications: record payment received
}`)
	checkGridArrowSpacing(t, d, "Plane.Jobs", 2)
	checkGridCaptionWires(t, d)
	a, b := d.Connections[1].Route, d.Connections[2].Route
	if len(a) != 4 || len(b) != 4 {
		t.Fatalf("expected two turns per call out of Jobs, got %v and %v", a, b)
	}
	for i := 1; i < len(a); i++ {
		for j := 1; j < len(b); j++ {
			if geo.NewSegment(a[i-1], a[i]).Intersects(geo.Segment{Start: b[j-1], End: b[j]}) {
				t.Errorf("calls out of Jobs cross at segments %v and %v", i, j)
			}
		}
	}
}

func TestGridCaptionKeepsArrivalsSeparate(t *testing.T) {
	t.Run("return beside a bypass", func(t *testing.T) {
		d, _ := compileSizedGrid(t, `Zone: {
  layout: grid {
    gap: 1
    padding: 0
    widths: equal
    heights: equal
    map: |
      MQ     MQ     MQ      MQ
      _      Auth   Backup  Backup
      Agent  Agent  Agent   DB
    |
  }
  MQ.shape: square
  Auth.shape: oval
  Auth.width: fit
  Agent.shape: oval
  MQ -> Agent: list invoices
  Backup -> Auth: retry
  Auth <-> Backup: write events
  DB <-> MQ: list invoices
}`)
		checkGridArrowSpacing(t, d, "Zone.Auth", 2)
	})
	t.Run("diagonal crossing", func(t *testing.T) {
		d, _ := compileSizedGrid(t, `layout: grid {
  gap: 20
  map: |
    Service  Auth  Auth  HTTP
    Replica  Auth  Auth  Indexer
  |
}
Service.shape: queue
Auth.shape: square
Auth.width: fit
HTTP.shape: diamond
Replica.height: fit
Indexer.shape: diamond
Indexer -> Replica: load shipping address
HTTP -> Auth
HTTP -> Service: look up permissions
HTTP -> Indexer: wake worker
HTTP -> Replica: refresh token
Auth -> Service`)
		checkGridArrowSpacing(t, d, "Replica", 2)
	})
}
