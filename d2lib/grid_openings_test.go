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
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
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
