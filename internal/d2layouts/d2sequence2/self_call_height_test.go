package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/label"
)

func TestSelfCallOutsideCaptionHeight(t *testing.T) {
	const payload = `|json
  {
    "order": 704,
    "price": 18,
    "currency": "USD"
  }
|`
	for _, tc := range []struct {
		call   string
		bottom bool
	}{
		{"API -> API: " + payload, false},
		{"API <- API: " + payload + " {label.near: outside-bottom-left}", true},
	} {
		g := compile(t, "App -> API: Place order {height: 40}\n"+tc.call+"\nAPI -> App: Order accepted")
		finiteBounds(t, g)
		es := messages(g)
		c := d2exporter.ToConnection(es[1], nil)
		upper, lower := c.Route[0].Y, c.Route[3].Y
		if tc.bottom {
			upper, lower = lower, upper
		}
		if drop := lower - upper; drop != 32 {
			t.Errorf("%s: return leg is %gpx, want 32px", tc.call, drop)
		}
		lo, hi := es[0].Route[1].Y, upper
		if tc.bottom {
			reply := d2exporter.ToConnection(es[2], nil)
			lo, hi = lower, reply.GetLabelTopLeft().Y
		}
		top := c.GetLabelTopLeft().Y
		if c.LabelHeight <= 32 || top <= lo || top+float64(c.LabelHeight) >= hi {
			t.Errorf("%s: %dpx panel at %g must fit between %g and %g", tc.call, c.LabelHeight, top, lo, hi)
		}
	}
}

func TestSelfCallInsideCaptionHeight(t *testing.T) {
	g := compile(t, `API -> API: "Read\nParse\nCache" {label.near: center-center}
API -> API: "Read\nParse\nCache" {source-arrowhead: raw; target-arrowhead: cached}`)
	es := messages(g)
	inline := d2exporter.ToConnection(es[0], nil)
	top := inline.GetLabelTopLeft().Y
	if top <= inline.Route[0].Y || top+float64(inline.LabelHeight) >= inline.Route[3].Y {
		t.Fatal("inline caption must fit between the horizontal legs")
	}
	endpoints := d2exporter.ToConnection(es[1], nil)
	end := endpoints.GetArrowheadLabelPosition(false).Y + float64(endpoints.SrcLabel.LabelHeight) + endpoints.SrcLabel.LabelStrokeWidth/2
	start := endpoints.GetArrowheadLabelPosition(true).Y - endpoints.DstLabel.LabelStrokeWidth/2
	if gap := start - end; gap != label.PADDING {
		t.Fatalf("gap between endpoint captions = %gpx, want %gpx", gap, float64(label.PADDING))
	}
}
