package d2lib

import (
	"math"
	"testing"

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
