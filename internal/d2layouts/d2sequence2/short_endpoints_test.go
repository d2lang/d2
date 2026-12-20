package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/geo"
)

func TestShortGapsClearEndpointLabels(t *testing.T) {
	for name, source := range map[string]string{
		"backoff": `App -> API: Login
API -> App: Denied {target-arrowhead: 401; vertical-gap: 24}
App -- API: Wait 2s
App -> API: Retry`,
		"two sends": `App -> Store: Upload {target-arrowhead: part 1; vertical-gap: 24}
App -> Store: Upload {target-arrowhead: part 2}`,
		"opposite direction": `Store; App
App -> Store: Upload {target-arrowhead: part 1; vertical-gap: 24}
App -> Store: Upload {target-arrowhead: part 2}`,
	} {
		t.Run(name, func(t *testing.T) {
			es := messages(compile(t, source))
			if name == "backoff" {
				es = es[1:]
			}
			c := d2exporter.ToConnection(es[0], nil)
			next := d2exporter.ToConnection(es[1], nil)
			if next.Route[0].Y-c.Route[0].Y != 24 {
				t.Fatal("the authored gap changed")
			}
			if c.GetArrowheadLabelPosition(true).Y+float64(c.DstLabel.LabelHeight) >= c.Route[0].Y {
				t.Fatal("first tag overlaps the following row")
			}
			if name != "backoff" && (next.GetLabelTopLeft().Y <= next.Route[0].Y || next.GetArrowheadLabelPosition(true).Y <= next.Route[0].Y) {
				t.Fatal("second caption or tag crosses the first message")
			}
		})
	}
}

func TestChainedGapsKeepEndpointLabelsApart(t *testing.T) {
	es := messages(compile(t, `A -> B: Ask {target-arrowhead: part1; vertical-gap: 8}
A -> B: Again {target-arrowhead: part2; vertical-gap: 40}
B -> A: Reply`))
	tag := func(i int) *geo.Box {
		c := d2exporter.ToConnection(es[i], nil)
		return geo.NewBox(c.GetArrowheadLabelPosition(true), float64(c.DstLabel.LabelWidth), float64(c.DstLabel.LabelHeight))
	}
	if tag(0).Overlaps(*tag(1)) {
		t.Fatal("the second turn pushed both labels to the same side")
	}
}

func TestShortGapCaptionClearsTagAcrossActivation(t *testing.T) {
	es := messages(compile(t, `App; Cache; API
App -> Cache.work: Start
App -> API: Get {source-arrowhead: Very long code 2; vertical-gap: 16}
App -> Cache: Read
App -> Cache.work: End`))
	c := d2exporter.ToConnection(es[1], nil)
	tag := c.GetArrowheadLabelPosition(false)
	if tag.Y+float64(c.SrcLabel.LabelHeight) >= c.Route[0].Y || tag.X+float64(c.SrcLabel.LabelWidth) >= c.GetLabelTopLeft().X {
		t.Fatal("the endpoint label must clear the next arrow and its own caption")
	}
}
