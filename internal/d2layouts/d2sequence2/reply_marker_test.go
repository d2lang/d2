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
		// The reply misses the rounded tip of an outlined triangle,
		// even though it crosses the extension of one side.
		"App; CDN\nApp <- CDN: Cached copy {height: 379; vertical-gap: 0; style.stroke-width: 3; source-arrowhead.style.filled: false}\nApp -> CDN: ACK {style.stroke-width: 1}",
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

// The far wing can clear the reply while the round line cap
// still cuts the sloping side of the arrowhead. Check the painted
// shaft against points along that side, including its two ends.
func TestReplyClearsMarkerSide(t *testing.T) {
	for _, style := range []string{"", "; target-arrowhead.style.filled: false", "; style.stroke-dash: 3"} {
		es := messages(compile(t, `App; CDN
CDN -> App.slot: Cached copy {height: 200; vertical-gap: 0`+style+`}
App.slot -> CDN: ACK {style.stroke-width: 4}`))
		call, reply := d2exporter.ToConnection(es[0], nil), d2exporter.ToConnection(es[1], nil)
		a, b := reply.ArrowheadAdjustmentsForWidths(es[1].EndpointStrokeWidths())
		start := slices.Collect(reply.PathCommands(a, b))[0].End
		sender, at := call.Route[0], call.Route[1]
		dx, dy := sender.X-at.X, sender.Y-at.Y
		length := math.Hypot(dx, dy)
		dx, dy = dx/length, dy/length
		_, border := es[0].EndpointStrokeWidths()
		w, h := call.DstArrow.InkDimensions(call.StrokeWidth)
		pen := 0.
		if style != "" {
			pen = call.StrokeWidth / 2
		}
		if start.X-at.X > w+h/2 {
			t.Fatalf("reply unnecessarily shortened by %g px", start.X-at.X)
		}
		for i := 0; i <= 128; i++ {
			f := float64(i) / 128
			along, across := border/2+pen+f*(w-2*pen), f*(h/2-pen)
			x, y := at.X+along*dx-across*dy, at.Y+along*dy+across*dx
			gap := math.Hypot(max(0, start.X-x), start.Y-y) - pen - reply.StrokeWidth/2
			if gap <= 0 {
				t.Errorf("style %q, %.0f%% along the marker, reply overlaps by %.3f px", style, 100*f, -gap)
				break
			}
		}
	}
}
