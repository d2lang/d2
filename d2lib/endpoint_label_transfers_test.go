package d2lib

import (
	"context"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	d2log "github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
)

func compileEndpointLabels(t *testing.T, source string) *d2target.Diagram {
	t.Helper()
	var calls int
	board, _, err := Compile(d2log.WithDefault(context.Background()), source, dagreCompileOptions(&calls))
	if err != nil {
		t.Fatal(err)
	}
	if err := d2target.ValidateRenderTarget(board); err != nil {
		t.Fatal(err)
	}
	return board
}

func TestEndpointLabelTransfer(t *testing.T) {
	const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
a <- b: HTTP {source-arrowhead: GET}
steps: {
  send: {(a <- b)[0]: {source-arrowhead: null; target-arrowhead: GET}}
  hold: {}
  reply: {(a <- b)[0]: {source-arrowhead: GET; target-arrowhead: null}}
}`
	board := compileEndpointLabels(t, source)
	for _, tc := range []struct {
		from, to *d2target.Diagram
		toSource bool
	}{
		{board, board.Steps[0], false},
		{board.Steps[1], board.Steps[2], true},
	} {
		frames := tc.to.TweenFrames
		if len(frames) != d2target.TweenFrameCount(200) || !reflect.DeepEqual(frames[0].Connections, tc.from.Connections) {
			t.Fatalf("missing transfer or incorrect initial frame on %s: %d samples", tc.to.Name, len(frames))
		}
		at := func(c *d2target.Connection, dst bool) *geo.Point {
			p := c.GetArrowheadLabelPosition(dst)
			l := c.SrcLabel
			if dst {
				l = c.DstLabel
			}
			return geo.NewPoint(p.X+float64(l.LabelWidth)/2, p.Y+float64(l.LabelHeight)/2)
		}
		start, end := at(&tc.from.Connections[0], tc.toSource), at(&tc.to.Connections[0], !tc.toSource)
		dist := func(p *geo.Point) float64 { return math.Hypot(p.X-end.X, p.Y-end.Y) }
		total := dist(start)
		prev := total
		for i, f := range frames[1:] {
			e := &f.Connections[0]
			got, empty := e.DstLabel, e.SrcLabel
			if tc.toSource {
				got, empty = empty, got
			}
			if got == nil || got.MotionTopLeft == nil || got.Label != "GET" || endpointText(empty) != "" || e.Label != "HTTP" {
				t.Fatalf("sample %d does not have exactly one GET and a stationary HTTP caption: %+v", i+1, e)
			}
			remaining := dist(at(e, !tc.toSource))
			if remaining > prev+0.01 {
				t.Fatalf("sample %d moved away from its destination: %.2f > %.2f", i+1, remaining, prev)
			}
			prev = remaining
		}
		if prev > total*0.02 {
			t.Fatalf("label stopped short of endpoint by %.2f of %.2f", prev, total)
		}
	}
	if len(board.Steps[1].TweenFrames) != 0 {
		t.Fatal("inherited hold replayed the transfer")
	}
	disabled := compileEndpointLabels(t, strings.Replace(source, "animate-duration: 200ms", "animate-duration: 0", 1))
	for _, step := range disabled.Steps {
		if len(step.TweenFrames) != 0 {
			t.Fatal("zero-duration board acquired motion")
		}
	}
}

func TestEndpointLabelTransferUsesSampledFontSize(t *testing.T) {
	const source = `vars.d2-config: {animate-duration: 200ms; animate-interval: 1s}
direction: right
a -> b: {style.font-size: 12; source-arrowhead: GET}
steps: {send: {(a -> b)[0]: {style.font-size: 32; source-arrowhead: null; target-arrowhead.label: GET}}}`
	board := compileEndpointLabels(t, source)
	control := compileEndpointLabels(t, strings.Replace(source, "; source-arrowhead: null; target-arrowhead.label: GET", "", 1))
	frames := board.Steps[0].TweenFrames
	still := control.Steps[0].TweenFrames
	if len(frames) < 2 || len(frames) != len(still) {
		t.Fatal("font size and transfer should use the same clock")
	}
	for i := 1; i < len(frames); i++ {
		e := &frames[i].Connections[0]
		baseline := &still[i].Connections[0]
		if e.FontSize != baseline.FontSize || e.DstLabel.LabelWidth != baseline.SrcLabel.LabelWidth || e.DstLabel.LabelHeight != baseline.SrcLabel.LabelHeight {
			t.Fatalf("sample %d lost measured dimensions at font size %d: %v vs %v", i, e.FontSize, e.DstLabel, baseline.SrcLabel)
		}
		if i == 1 {
			// At the first nonzero sample the eased message has barely moved. Its
			// anchor should still match where this frame draws a stationary GET.
			measure := *e
			measure.SrcLabel = baseline.SrcLabel
			rest, moving := measure.GetArrowheadLabelPosition(false), e.GetArrowheadLabelPosition(true)
			if math.Hypot(rest.X-moving.X, rest.Y-moving.Y) > 2 {
				t.Fatalf("font tween displaced the departing label: rest %v, moving %v", rest, moving)
			}
		}
	}
}

func TestEndpointLabelTransferClearsCaptions(t *testing.T) {
	d := compileEndpointLabels(t, `vars.d2-config: {animate-duration: 200ms; animate-interval: 1s}
direction: right
a -> b: HTTPS {source-arrowhead: GET; target-arrowhead: ACK}
steps: {exchange: {(a -> b)[0]: {source-arrowhead: ACK; target-arrowhead: GET}}}`)
	f := d.Steps[0].TweenFrames
	c := &f[len(f)/2].Connections[0]
	type rect struct{ x, y, w, h float64 }
	box := func(p *geo.Point, w, h int) rect { return rect{p.X, p.Y, float64(w), float64(h)} }
	overlaps := func(a, b rect) bool { return a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h }
	caption := box(c.GetLabelTopLeft(), c.LabelWidth, c.LabelHeight)
	src := box(c.GetArrowheadLabelPosition(false), c.SrcLabel.LabelWidth, c.SrcLabel.LabelHeight)
	dst := box(c.GetArrowheadLabelPosition(true), c.DstLabel.LabelWidth, c.DstLabel.LabelHeight)
	if overlaps(caption, src) || overlaps(caption, dst) || overlaps(src, dst) {
		t.Fatalf("midflight text overlaps: HTTPS=%+v, ACK=%+v, GET=%+v", caption, src, dst)
	}
}

func TestEndpointLabelTransferRequiresContinuousEdge(t *testing.T) {
	const config = "vars.d2-config: {animate-duration: 200ms; animate-interval: 1s}\n"
	for _, input := range []string{
		`a -> b: {source-arrowhead: GET}
layers: {unrelated: {x -> y}}
steps: {send: {(a -> b)[0]: {source-arrowhead: null; target-arrowhead: GET}}}`,
		`a; b
scenarios: {one: {a -> b: {source-arrowhead: GET}}; two: {a -> b: {target-arrowhead: GET}}}`,
	} {
		d := compileEndpointLabels(t, config+input)
		for _, group := range [][]*d2target.Diagram{d.Steps, d.Scenarios} {
			for _, board := range group {
				for _, frame := range board.TweenFrames {
					for _, e := range frame.Connections {
						if e.SrcLabel != nil && e.SrcLabel.MotionTopLeft != nil || e.DstLabel != nil && e.DstLabel.MotionTopLeft != nil {
							t.Fatalf("unrelated board %s acquired a moving endpoint", board.Name)
						}
					}
				}
			}
		}
	}
	d := compileEndpointLabels(t, config+`a -> b: retired {source-arrowhead: X}
a -> b: surviving {source-arrowhead: GET}
steps: {send: {(a -> b)[1]: {source-arrowhead: null; target-arrowhead: GET}; (a -> b)[0]: null}}`)
	frames := d.Steps[0].TweenFrames
	if len(frames) < 2 {
		t.Fatal("renumbered edge failed to carry its message")
	}
	for _, f := range frames[1:] {
		seen := false
		for _, e := range f.Connections {
			if e.DstLabel != nil && e.DstLabel.MotionTopLeft != nil {
				if e.Label != "surviving" || e.DstLabel.Label != "GET" {
					t.Fatalf("wrong edge carried GET: %+v", e)
				}
				seen = true
			}
		}
		if !seen {
			t.Fatal("missing GET on renumbered edge")
		}
	}
}

func TestEndpointLabelTransferMatching(t *testing.T) {
	const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 100ms}
a -> b: {source-arrowhead: A; target-arrowhead: B}
steps: {
  swap: {(a -> b)[0]: {source-arrowhead: B; target-arrowhead: A}; a.style.opacity: 0.5}
  copy: {(a -> b)[0].source-arrowhead: A}
  remove: {(a -> b)[0].source-arrowhead: null}
  rename: {(a -> b)[0]: {target-arrowhead: null; source-arrowhead: a}}
}`
	d := compileEndpointLabels(t, source)
	frames := d.Steps[0].TweenFrames
	if len(frames) < 3 {
		t.Fatal("swap failed to produce samples")
	}
	for _, frame := range frames[1:] {
		c := frame.Connections[0]
		if endpointText(c.SrcLabel) != "B" || endpointText(c.DstLabel) != "A" || c.SrcLabel.MotionTopLeft == nil || c.DstLabel.MotionTopLeft == nil {
			t.Fatal("both copies should travel independently in a swap")
		}
	}
	for _, step := range d.Steps[1:] {
		for _, f := range step.TweenFrames {
			c := f.Connections[0]
			if c.SrcLabel != nil && c.SrcLabel.MotionTopLeft != nil || c.DstLabel != nil && c.DstLabel.MotionTopLeft != nil {
				t.Fatalf("unmatched text on %s traveled", step.Name)
			}
		}
	}
}

func TestEndpointLabelTransferFollowsBends(t *testing.T) {
	for _, curved := range []bool{false, true} {
		c := *d2target.BaseConnection()
		c.Route = []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 120}, {X: 200, Y: 120}, {X: 200, Y: 0}}
		c.IsCurve, c.BorderRadius, c.SrcArrow = curved, 14, d2target.TriangleArrowhead
		label := &d2target.Text{Label: "GET", LabelWidth: 32, LabelHeight: 16}
		path := c.EndpointMotionPath(2, 2)
		tl := travelingEndpointLabel(c, path, label, .5, false).MotionTopLeft
		y := tl.Y + 8
		if curved && (y < 70 || y > 81) || !curved && (y < 100 || y > 110) {
			t.Fatalf("middle of bent route (curved=%v) landed at y=%v", curved, y)
		}
		for _, dst := range []bool{false, true} {
			c.SrcLabel, c.DstLabel = label, label
			progress := 0.
			if dst {
				progress = 1
			}
			rest := c.GetArrowheadLabelPosition(dst)
			moving := travelingEndpointLabel(c, path, label, progress, false).MotionTopLeft
			if math.Hypot(rest.X-moving.X, rest.Y-moving.Y) > 1e-8 {
				t.Fatalf("label moved away from resting endpoint: %v, %v", rest, moving)
			}
		}
	}
}
