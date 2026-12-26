package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
)

func TestEndpointLabelsUseOppositeSideOfMessage(t *testing.T) {
	const labels = "source-arrowhead: Expired session token; target-arrowhead: New session token"
	for _, arrow := range []string{"App -> API", "API -> App", "API <- App"} {
		g := compile(t, "App; API\n"+arrow+": Refresh {"+labels+"}")
		finiteBounds(t, g)
		e := messages(g)[0]
		c := d2exporter.ToConnection(e, nil)
		width := math.Abs(c.Route[1].X - c.Route[0].X)
		want := float64(c.SrcLabel.LabelWidth+c.DstLabel.LabelWidth) + 48
		if width != want {
			t.Errorf("%s takes %g px, want %g for endpoint labels alone", arrow, width, want)
		}
		src, dst := c.GetArrowheadLabelPosition(false), c.GetArrowheadLabelPosition(true)
		if src.X+float64(c.SrcLabel.LabelWidth) >= dst.X && dst.X+float64(c.DstLabel.LabelWidth) >= src.X {
			t.Fatal("endpoint labels overlap")
		}
		if c.GetLabelTopLeft().Y+float64(c.LabelHeight) >= min(src.Y, dst.Y) {
			t.Fatal("main and endpoint captions overlap")
		}
	}
}

func TestEndpointLabelClearance(t *testing.T) {
	const arrow = "App -> API: Refresh {source-arrowhead: Expired session token"
	for _, extra := range []string{"", "; height: 32", "; label.near: center-center"} {
		g := compile(t, arrow+extra+"}")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		run := c.Route[1].X - c.Route[0].X
		if extra == "" {
			if want := float64(c.SrcLabel.LabelWidth) + 48; run != want {
				t.Errorf("one endpoint label should fit in %g, got %g", want, run)
			}
		} else if c.GetArrowheadLabelPosition(false).X+float64(c.SrcLabel.LabelWidth) >= c.GetLabelTopLeft().X {
			t.Errorf("lost horizontal clearance with %s", extra)
		}
	}
	for _, call := range []string{"API -> API: Refresh", "API <- API: Refresh", "layout.numbered: false\nAPI -> API:"} {
		g := compile(t, call+" {source-arrowhead: Expired session token; target-arrowhead: New token}")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		if width, want := c.Route[1].X-c.Route[0].X, float64(c.SrcLabel.LabelWidth)+48; width != want {
			t.Errorf("self-call legs should share the same width, got %g, want %g", width, want)
		}
	}
}
