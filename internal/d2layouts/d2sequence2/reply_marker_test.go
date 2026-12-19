package sequencediagram_test

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2exporter"
)

// An immediate reply starts at the exact time and activation of receipt.
// Only its visible shaft should start beyond the incoming marker.
func TestShallowReplyMarker(t *testing.T) {
	for _, order := range []string{"App; CDN", "CDN; App"} {
		for _, call := range []string{"CDN -> App.receive", "App.receive <- CDN"} {
			for _, reply := range []string{"App.receive -> CDN", "CDN <- App.receive"} {
				src := order + "\n" + call + ": Cached copy {height: 24; vertical-gap: 0}\n" + reply + ": ACK {style.stroke-dash: 3}"
				es := messages(compile(t, src))
				prev, resp := d2exporter.ToConnection(es[0], nil), d2exporter.ToConnection(es[1], nil)
				tip, back, head := prev.Route[1], prev.Route[0], prev.DstArrow
				if es[0].SrcArrow {
					tip, back, head = back, tip, prev.SrcArrow
				}
				a, b := resp.ArrowheadAdjustmentsForWidths(es[1].EndpointStrokeWidths())
				path := slices.Collect(resp.PathCommands(a, b))
				start, other, ink := resp.Route[0], resp.Route[1], path[0].End
				if es[1].SrcArrow {
					start, other, ink = other, start, path[1].End
				}
				if *start != *tip || start.Y != other.Y || tip.Y-back.Y != 24 || ink.Y != tip.Y {
					t.Fatalf("%s: changed the receipt time or reply row", src)
				}
				w, h := head.InkDimensions(prev.StrokeWidth)
				dx, dy := math.Abs(tip.X-back.X), tip.Y-back.Y
				extent := (dx*w + dy*h/2) / math.Hypot(dx, dy)
				if clear := (ink.X-start.X)*math.Copysign(1, other.X-start.X) - resp.StrokeWidth/2 - extent; clear <= 0 || clear > 6 {
					t.Errorf("%s: reply clears the marker by %g px", src, clear)
				}
			}
		}
	}
}

func TestReplyWithoutMarkerConflict(t *testing.T) {
	for _, src := range []string{
		"A -> B: Call {height: 360; vertical-gap: 0}\nB -> A: Reply",
		"A -> B: Call {height: 20; vertical-gap: 12}\nB -> A: Reply",
		"A; B; C\nA -> B: Call {height: 20; vertical-gap: 0}\nB -> C: Forward",
	} {
		e := messages(compile(t, src))[1]
		c := d2exporter.ToConnection(e, nil)
		srcWidth, dstWidth := e.EndpointStrokeWidths()
		if got := c.EndpointInsets(srcWidth, dstWidth)[0]; got != (srcWidth+c.StrokeWidth)/2 {
			t.Errorf("%s: unexpected inset %g", src, got)
		}
	}
}

func TestInterleavedReplyMarker(t *testing.T) {
	es := messages(compile(t, `Origin; App; CDN
App -> Origin: Fetch {vertical-gap: 0}
App -> CDN: Fetch
Origin -> App: Fresh data {height: 160; vertical-gap: -100}
CDN -> App: Cached copy {height: 40; vertical-gap: 0; style.stroke-width: 6}
App -> CDN: ACK {style.stroke-dash: 3; height: 12}
App -> Origin: ACK {style.stroke-dash: 3}`))
	for i, e := range es {
		c := d2exporter.ToConnection(e, nil)
		if i != 4 {
			if c.SequenceReplyInset != 0 {
				t.Errorf("%s has an unrelated inset of %g", c.ID, c.SequenceReplyInset)
			}
			continue
		}
		if *c.Route[0] != *es[3].Route[1] || c.Route[1].Y-c.Route[0].Y != 12 {
			t.Fatal("reply shifted in time")
		}
		if start := c.EndpointInsets(e.EndpointStrokeWidths())[0]; start < 22 || start > 35 {
			t.Fatalf("reply starts %g px from a 22 px marker", start)
		}
	}
}
