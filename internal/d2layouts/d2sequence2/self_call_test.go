package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

func TestReversedSelfCall(t *testing.T) {
	const tail = ": Inspect {vertical-gap: 52}\nWorker.audit -> Queue: Ready"
	forward := compile(t, "Worker -> Worker.audit"+tail)
	reverse := compile(t, "Worker.audit <- Worker"+tail)
	finiteBounds(t, reverse)
	es := messages(reverse)
	f, r := messages(forward)[0].Route, es[0].Route
	for i := range f {
		if *f[i] != *r[3-i] {
			t.Fatalf("reversed self-call point %d = %v, want %v", 3-i, r[3-i], f[i])
		}
	}
	span := obj(t, reverse, "Worker.audit")
	if span.TopLeft.Y <= r[3].Y || span.TopLeft.Y >= r[0].Y || es[1].Route[0].Y != r[0].Y+52 {
		t.Fatalf("activation %v and reply at %g must respect receipt time %g", span.Box, es[1].Route[0].Y, r[0].Y)
	}
	c := d2exporter.ToConnection(es[0], nil)
	if c.SrcArrow == d2target.NoArrowhead || c.DstArrow != d2target.NoArrowhead || c.GetLabelTopLeft().Y+float64(c.LabelHeight) > r[3].Y {
		t.Fatal("the arrow must return on the lower leg with its caption above the upper leg")
	}
}

func TestReversedSelfCallInFrame(t *testing.T) {
	g := compile(t, "Worker; f: {shape: edge-group; Worker.audit <- Worker: Inspect}")
	frame, span := obj(t, g, "f"), obj(t, g, "Worker.audit")
	if gap := frame.TopLeft.Y + frame.Height - (span.TopLeft.Y + span.Height); gap != 10 {
		t.Fatalf("expected 10px below receiving activation, got %g", gap)
	}
}

func TestSelfCallEndpointCaptions(t *testing.T) {
	for _, src := range []string{
		"API -> API.auth: Validate token {source-arrowhead: raw; target-arrowhead: valid}",
		"API.auth <- API: Validate token {source-arrowhead: valid; source-arrowhead.shape: diamond; target-arrowhead: raw; label.near: outside-bottom-center}",
		"API -> API.auth: Validate {source-arrowhead: raw {style.font-size: 30}}",
		"API.auth <- API: Validate {target-arrowhead: raw {style.font-size: 30}}",
		"API -> API.auth: {target-arrowhead: valid}",
		"API.auth <- API: {source-arrowhead: valid}",
		"API -> API.auth: {source-arrowhead: raw; target-arrowhead: valid}",
		"API.auth <- API: {source-arrowhead: valid; target-arrowhead: raw}",
		"API <-> API.auth: Sync {source-arrowhead: raw; target-arrowhead: valid {style.stroke-width: 4}}",
	} {
		t.Run(src, func(t *testing.T) {
			g := compile(t, "shape.numbered: false\n"+src+"\nAPI.auth -> Store: Read profile")
			finiteBounds(t, g)
			e := messages(g)[0]
			c := d2exporter.ToConnection(e, nil)
			upper, lower := c.Route[0].Y, c.Route[3].Y
			if e.SrcArrow && !e.DstArrow {
				upper, lower = lower, upper
			}
			if upper >= lower {
				t.Fatal("the receiving end of the loop must follow the sending end")
			}
			top, bottom := upper, lower
			for i, end := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
				if end == nil {
					continue
				}
				y := c.GetArrowheadLabelPosition(i == 1).Y
				if end.Label == "raw" {
					top = y + float64(end.LabelHeight) + end.LabelStrokeWidth/2
					if y != upper+c.ArrowheadLabelGap() {
						t.Errorf("outgoing label at %g, upper leg %g", y, upper)
					}
				} else {
					bottom = y - end.LabelStrokeWidth/2
					if y+float64(end.LabelHeight) != lower-c.ArrowheadLabelGap() {
						t.Errorf("return label at %g, lower leg %g", y, lower)
					}
				}
			}
			if c.SrcLabel != nil && c.DstLabel != nil {
				if gap := bottom - top; gap != label.PADDING {
					t.Errorf("got %gpx between captions, want %g", gap, float64(label.PADDING))
				}
			} else if gap := bottom - top; gap < c.ArrowheadLabelGap() {
				t.Errorf("only %gpx to opposite leg", gap)
			}
		})
	}
}
