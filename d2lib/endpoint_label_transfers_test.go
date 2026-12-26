package d2lib

import (
	"context"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/animation"
	d2log "github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

func compileEndpointLabels(t *testing.T, source string) *d2target.Diagram {
	t.Helper()
	var calls int
	board, _, err := Compile(d2log.WithDefault(context.Background()), source, talaCompileOptions(&calls))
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

func TestEndpointLabelReplacementWaitsForDepartingMessage(t *testing.T) {
	const source = `vars.d2-config: {animate-duration: 1s; animate-interval: 2s}
a: {left: 0; top: 0; width: 100; height: 60}
b: {left: 430; top: 0; width: 100; height: 60}
a -> b: {source-arrowhead.label: GET; target-arrowhead.label: OLD}
steps: {
  send: {(a -> b)[0]: {source-arrowhead.label: NEW; target-arrowhead.label: GET}}
  reply: {(a -> b)[0]: {source-arrowhead.label: GET; target-arrowhead.label: NEXT}}
}`
	d, _ := compileContinuity(t, source, d2talalayout.ContinueBoard)
	for i, step := range d.Steps {
		toSource := i == 1
		prev := d
		if toSource {
			prev = d.Steps[0]
		}
		frames := step.TweenFrames
		if len(frames) < 3 || !reflect.DeepEqual(frames[0].Connections, prev.Connections) {
			t.Fatalf("%s: departing board changed", step.Name)
		}
		final := &step.Connections[0]
		nextLabel, message := final.SrcLabel, final.DstLabel
		want := "NEW"
		if toSource {
			nextLabel, message, want = final.DstLabel, final.SrcLabel, "NEXT"
		}
		if endpointText(nextLabel) != want || endpointText(message) != "GET" || message.MotionTopLeft != nil || nextLabel.MotionTopLeft != nil {
			t.Fatalf("%s: arriving board lost its resting labels", step.Name)
		}
		for j, frame := range frames[1:] {
			c := frame.Connections[0]
			visible, flight := c.SrcLabel, c.DstLabel
			if toSource {
				visible, flight = c.DstLabel, c.SrcLabel
				c.DstLabel = nextLabel
			} else {
				c.SrcLabel = nextLabel
			}
			if endpointText(flight) != "GET" || flight.MotionTopLeft == nil {
				t.Fatalf("%s sample %d: missing traveling GET", step.Name, j+1)
			}
			dock := tweenRouteTextBox(c.GetArrowheadLabelPosition(toSource), nextLabel.LabelWidth, nextLabel.LabelHeight)
			moving := tweenRouteTextBox(flight.MotionTopLeft, flight.LabelWidth, flight.LabelHeight)
			covered := dock.Overlaps(moving)
			if (visible == nil) != covered || visible != nil && visible.Label != want {
				t.Fatalf("%s sample %d: dock covered=%t, visible label=%q", step.Name, j+1, covered, endpointText(visible))
			}
			if j == 0 && !covered || j == len(frames)-2 && covered {
				t.Fatalf("%s: expected departure overlap and clearance before arrival", step.Name)
			}
		}
	}
}

func TestEndpointLabelTransferClearsCaptions(t *testing.T) {
	for _, tc := range []struct {
		name, example string
		steps         []int
		moving        int
		reverseWire   bool
	}{
		{"request and reply", "session-handshake", []int{0, 2}, 1, false},
		{"caption below wire", "session-handshake", []int{0, 2}, 1, true},
		{"two passing hashes", "peer-sync", []int{0}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, err := os.ReadFile("../docs/examples/endpoint-label-transfers/" + tc.example + ".d2")
			if err != nil {
				t.Fatal(err)
			}
			input := string(source)
			if tc.reverseWire {
				// Reverse the edge between the same two pinned nodes. TALA places
				// the caption on the other side of this horizontal wire.
				input = strings.ReplaceAll(input, "browser -> auth", "auth -> browser")
			}
			board, _ := compileContinuity(t, input, d2talalayout.ContinueBoard)
			for _, index := range tc.steps {
				step := board.Steps[index]
				if len(step.TweenFrames) < 2 {
					t.Fatalf("%s: missing transfer samples", step.Name)
				}
				if tc.moving == 1 {
					from := board
					if index > 0 {
						from = board.Steps[index-1]
					}
					checkLevelTransfer(t, from, step)
				}
				passed := make([]bool, tc.moving)
				for i, frame := range step.TweenFrames {
					edge := &frame.Connections[0]
					boxes := tweenRouteDecorations(edge, true)
					if len(boxes) != 1+tc.moving {
						t.Fatalf("%s sample %d: expected caption and %d messages, got %v", step.Name, i, tc.moving, boxes)
					}
					caption := boxes[0]
					wireY := edge.Route[0].Y
					captionAbove := float64(caption.Max.Y) < wireY
					captionBelow := float64(caption.Min.Y) > wireY
					if tc.reverseWire && !captionBelow || !tc.reverseWire && !captionAbove {
						t.Fatalf("%s sample %d: unexpected caption %v for wire y=%.1f", step.Name, i, caption, wireY)
					}
					for j, message := range boxes[1:] {
						for _, other := range boxes[:j+1] {
							if message.Overlaps(other) {
								t.Fatalf("%s sample %d: message %v overlaps %v", step.Name, i, message, other)
							}
						}
						if message.Min.X >= caption.Max.X || message.Max.X <= caption.Min.X {
							continue
						}
						passed[j] = true
						if captionAbove && float64(message.Min.Y) < wireY || captionBelow && float64(message.Max.Y) > wireY {
							t.Fatalf("%s sample %d: message %v passes on the occupied side of wire y=%.1f, caption %v", step.Name, i, message, wireY, caption)
						}
					}
				}
				for _, ok := range passed {
					if !ok {
						t.Fatalf("%s: expected each message to pass the caption", step.Name)
					}
				}
			}
		})
	}
}

// Check both resting boards and every frame. Checking the midpoint alone
// misses a message that crosses the wire on departure and arrival.
func checkLevelTransfer(t *testing.T, from, to *d2target.Diagram) {
	t.Helper()
	labelY := func(b *d2target.Diagram) float64 {
		edge := &b.Connections[0]
		return edge.GetArrowheadLabelPosition(endpointText(edge.SrcLabel) == "").Y
	}
	y := labelY(from)
	for i, frame := range append([]*d2target.Diagram{to}, to.TweenFrames...) {
		if got := labelY(frame); math.Abs(got-y) > 0.5 {
			t.Fatalf("%s: label left its starting height %.2f for %.2f (sample %d)", to.Name, y, got, i)
		}
	}
}

func TestEndpointLabelStaticPlacement(t *testing.T) {
	const nodes = `a: {left: 0; top: 0; width: 100; height: 60}
b: {left: 520; top: 0; width: 100; height: 60}
`
	for _, tc := range []struct {
		name, edge string
		below      bool
	}{
		{"rightward wire", "a -> b:", true},
		{"leftward wire", "b -> a:", true},
		{"caption above", "a -> b: HTTPS", true},
		{"caption below", "b -> a: HTTPS", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board, _ := compileContinuity(t, nodes+tc.edge+" {source-arrowhead.label: from; target-arrowhead.label: to}", nil)
			edge := &board.Connections[0]
			wireY := edge.Route[0].Y
			for _, dst := range []bool{false, true} {
				message := edge.SrcLabel
				if dst {
					message = edge.DstLabel
				}
				y := edge.GetArrowheadLabelPosition(dst).Y
				if tc.below && y <= wireY || !tc.below && y+float64(message.LabelHeight) >= wireY {
					t.Errorf("%s rests at y=%.2f..%.2f, wire y=%.2f, want below=%t", message.Label, y, y+float64(message.LabelHeight), wireY, tc.below)
				}
			}
		})
	}
}

func TestEndpointLabelTransferAnticipatesArrivingCaption(t *testing.T) {
	const source = `vars.d2-config: {animate-duration: 1s; animate-interval: 2s}
browser: {left: 0; top: 0; width: 100; height: 60}
auth: {left: 520; top: 0; width: 100; height: 60}
browser -> auth: {source-arrowhead.label: verify}
steps.send: {(browser -> auth)[0]: HTTPS {source-arrowhead.label: ""; target-arrowhead.label: verify}}`
	board, graph := compileContinuity(t, source, d2talalayout.ContinueBoard)
	arrival := board.Steps[0]
	plan := planEndpointLabelTransfers(board, arrival, graph, graph.Steps[0])
	// A structural transition can render outgoing geometry while the transfer
	// is already underway. Choose the clear lane before the caption appears.
	frame := *board
	plan.apply(&frame, .4, true)
	moving, arrived := &frame.Connections[0], &arrival.Connections[0]
	wireY := moving.Route[0].Y
	caption := tweenRouteTextBox(arrived.GetLabelTopLeft(), arrived.LabelWidth, arrived.LabelHeight)
	if moving.HasLabel() || float64(caption.Max.Y) >= wireY {
		t.Fatalf("expected an arriving caption above the wire: %v, wire y=%.1f", caption, wireY)
	}
	if pos := moving.GetArrowheadLabelPosition(true); pos.Y < wireY {
		t.Fatalf("message left on the side where the caption will appear: %v, wire y=%.1f", pos, wireY)
	}

	// A lower caption on the receiving board changes the settled dock.
	// The first and last samples must still meet their respective boards.
	arrived.LabelPosition = label.OutsideBottomCenter.String()
	plan = planEndpointLabelTransfers(board, arrival, graph, graph.Steps[0])
	for _, tc := range []struct {
		board    *d2target.Diagram
		progress float64
		outgoing bool
	}{
		{board, 0, true},
		{arrival, 1, false},
	} {
		sample := *tc.board
		rest := sample.Connections[0].GetArrowheadLabelPosition(!tc.outgoing)
		if (rest.Y > wireY) != tc.outgoing {
			t.Fatalf("expected docks on opposite sides, got y=%.2f on %q", rest.Y, sample.Name)
		}
		plan.apply(&sample, tc.progress, tc.outgoing)
		if got := sample.Connections[0].GetArrowheadLabelPosition(true); !got.Equals(rest) {
			t.Fatalf("progress %.0f: message at %v, settled dock at %v", tc.progress, got, rest)
		}
	}
}

func TestEndpointLabelSwapClearsInlineCaption(t *testing.T) {
	// TALA puts this caption beside the wire, so place it on the wire
	// after layout, as an engine with inline captions would.
	var calls int
	opts := talaCompileOptions(&calls)
	tala, err := opts.LayoutResolver("tala")
	if err != nil {
		t.Fatal(err)
	}
	opts.LayoutResolver = func(string) (d2graph.LayoutGraph, error) {
		return func(ctx context.Context, g *d2graph.Graph) error {
			if err := tala(ctx, g); err != nil {
				return err
			}
			for _, e := range g.Edges {
				e.LabelPosition = go2.Pointer(label.InsideMiddleCenter.String())
			}
			return nil
		}, nil
	}
	d, _, err := Compile(d2log.WithDefault(context.Background()), `vars.d2-config: {animate-duration: 200ms; animate-interval: 1s}
direction: right
a -> b: HTTPS {source-arrowhead: GET; target-arrowhead: ACK}
steps: {exchange: {(a -> b)[0]: {source-arrowhead: ACK; target-arrowhead: GET}}}`, opts)
	if err != nil {
		t.Fatal(err)
	}
	frames := d.Steps[0].TweenFrames
	c := &frames[len(frames)/2].Connections[0]
	boxes := tweenRouteDecorations(c, true)
	caption, first, second := boxes[0], boxes[1], boxes[2]
	wireY := c.Route[0].Y
	if float64(caption.Min.Y) > wireY || float64(caption.Max.Y) < wireY {
		t.Fatalf("expected inline caption, got %v for wire y=%.1f", caption, wireY)
	}
	if first.Min.Y > second.Min.Y {
		first, second = second, first
	}
	if first.Max.Y > caption.Min.Y || second.Min.Y < caption.Max.Y {
		t.Fatalf("expected messages to pass above and below the inline caption: %v, %v, %v", first, caption, second)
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
		bottom, _ := c.EndpointLabelLane()
		docks := endpointLabelDocks{bottom, bottom}
		tl := travelingEndpointLabel(c, path, label, .5, docks, false, nil).MotionTopLeft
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
			moving := travelingEndpointLabel(c, path, label, progress, docks, false, nil).MotionTopLeft
			if math.Hypot(rest.X-moving.X, rest.Y-moving.Y) > 1e-8 {
				t.Fatalf("label moved away from resting endpoint: %v, %v", rest, moving)
			}
			// Even a caption covering the dock should only shift in-flight samples.
			c.Label, c.LabelWidth, c.LabelHeight = "caption", 70, 20
			c.MotionLabel = &d2target.MotionLabel{Point: d2target.Point{X: int(rest.X), Y: int(rest.Y)}}
			moving = travelingEndpointLabel(c, path, label, progress, docks, bottom, nil).MotionTopLeft
			if !moving.Equals(rest) {
				t.Fatalf("caption shifted the dock at t=%.0f: got %v, want %v", progress, moving, rest)
			}
			c.Label, c.MotionLabel = "", nil
		}
	}
}

// While a label rounds the inside of a bend, its turning normal points through
// the wire at a caption on the outside. Only a caption in its way calls for a
// detour, and that one starts before the two texts touch.
func TestEndpointLabelTransferIgnoresCaptionAcrossWire(t *testing.T) {
	uturn := []*geo.Point{{X: 237, Y: 27}, {X: 0, Y: 27}, {X: 0, Y: 58}, {X: 69, Y: 58}}
	corner := []*geo.Point{{X: 167, Y: 22}, {X: 252, Y: 22}, {X: 252, Y: 133}}
	step := []*geo.Point{{X: 125, Y: 62}, {X: 178, Y: 62}, {X: 178, Y: 94}, {X: 232, Y: 94}}
	for _, tc := range []struct {
		name     string
		route    []*geo.Point
		width    int
		bottom   bool
		pos      label.Position
		fraction float64
		maxStep  float64
	}{
		{"outside the turn", uturn, 31, false, label.UnlockedBottom, .55, 4},
		{"on the wire", uturn, 31, false, label.UnlockedMiddle, .3, 4},
		{"same side", uturn, 31, false, label.UnlockedTop, .3, 4},
		{"wide label reaches across", corner, 73, true, label.UnlockedTop, .5, 10},
		{"touches at the corner", step, 45, true, label.UnlockedTop, .5, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := *d2target.BaseConnection()
			c.Route, c.BorderRadius, c.StrokeWidth, c.DstArrow = tc.route, 8, 1.5, d2target.TriangleArrowhead
			c.Label, c.LabelWidth, c.LabelHeight = "HTTPS", 38, 17
			c.LabelPosition, c.LabelPercentage = tc.pos.String(), tc.fraction
			caption := tweenRouteTextBox(c.GetLabelTopLeft(), c.LabelWidth, c.LabelHeight)
			text := &d2target.Text{Label: "req", LabelWidth: tc.width, LabelHeight: 21}
			path := c.EndpointMotionPath(1.5, 1.5)
			docks := endpointLabelDocks{tc.bottom, tc.bottom}
			for _, c.FlipEndpointLabels = range []bool{false, true} {
				prev := travelingEndpointLabel(c, path, text, 0, docks, tc.bottom, nil).MotionTopLeft
				for i := 1; i <= 240; i++ {
					p := travelingEndpointLabel(c, path, text, float64(i)/240, docks, tc.bottom, nil).MotionTopLeft
					if math.Hypot(p.X-prev.X, p.Y-prev.Y) > tc.maxStep {
						t.Fatalf("sample %d: label jumped from %v to %v", i, prev, p)
					}
					if tweenRouteTextBox(p, text.LabelWidth, text.LabelHeight).Inset(1).Overlaps(caption) {
						t.Fatalf("sample %d: label at %v covers the caption %v", i, p, caption)
					}
					prev = p
				}
			}
		})
	}
}

func TestEndpointLabelTransferRoundsFanoutCorners(t *testing.T) {
	source, err := os.ReadFile("../docs/examples/endpoint-label-transfers/regional-fanout.d2")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("showcase", func(t *testing.T) {
		checkFanoutCorners(t, string(source))
	})
	t.Run("tight turns", func(t *testing.T) {
		// A label wider than the bend radius used to reverse at the inside turn.
		input := strings.Replace(string(source), "\nsteps:", "\nclasses.replication.style.border-radius: 10\nsteps:", 1)
		checkFanoutCorners(t, input)
	})
}

func checkFanoutCorners(t *testing.T, source string) {
	t.Helper()
	board, _ := compileContinuity(t, source, d2talalayout.ContinueBoard)
	step := board.Steps[0]
	if len(step.TweenFrames) < 2 {
		t.Fatal("missing publish transition")
	}
	bends := 0
	for i, edge := range board.Connections {
		if len(edge.Route) == 2 {
			continue
		}
		bends++
		start := edge.GetArrowheadLabelPosition(false)
		end := step.Connections[i].GetArrowheadLabelPosition(true)
		xDirection, yDirection := math.Copysign(1, end.X-start.X), math.Copysign(1, end.Y-start.Y)
		prev := start
		distances := []float64{0}
		for j := 1; j <= len(step.TweenFrames); j++ {
			p := end
			if j < len(step.TweenFrames) {
				p = step.TweenFrames[j].Connections[i].GetArrowheadLabelPosition(true)
			}
			dx, dy := p.X-prev.X, p.Y-prev.Y
			if dx*xDirection < -1e-8 || dy*yDirection < -1e-8 {
				t.Fatalf("%s sample %d reversed around the bend: %v to %v", edge.ID, j, prev, p)
			}
			distances = append(distances, distances[j-1]+math.Hypot(dx, dy))
			prev = p
		}
		// Progress along both the inner and outer bend should follow the board's easing.
		// Frame-to-frame chords undercount the distance traveled around a curved corner.
		length := distances[len(distances)-1]
		for j, d := range distances {
			want := length * animation.EaseInOut(float64(j)/float64(len(step.TweenFrames)))
			if math.Abs(d-want) > .5 {
				t.Fatalf("%s sample %d traveled %.2f along the label path, want %.2f", edge.ID, j, d, want)
			}
		}
	}
	if bends != 2 {
		t.Fatalf("expected an inner and an outer turn, saw %d bent routes", bends)
	}
}

func TestEndpointLabelDirectCrossNodeHandoffsAndFanout(t *testing.T) {
	const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
client -> api: {source-arrowhead: "POST /pay"}
api -> ledger
ledger -> f1
ledger -> f2

steps: {
  arrive_api: {
    (client -> api)[0]: {source-arrowhead: null; target-arrowhead: "POST /pay"}
  }
  handoff_ledger: {
    (client -> api)[0].target-arrowhead: null
    (api -> ledger)[0].target-arrowhead: "TX commit"
  }
  fanout_replicas: {
    (api -> ledger)[0].target-arrowhead: null
    (ledger -> f1)[0].target-arrowhead: "log #48"
    (ledger -> f2)[0].target-arrowhead: "log #48"
  }
  reply_from_ledger: {
    (ledger -> f1)[0].target-arrowhead: null
    (ledger -> f2)[0].target-arrowhead: null
    (api -> ledger)[0].source-arrowhead: "ok"
  }
  reply_to_client: {
    (api -> ledger)[0].source-arrowhead: null
    (client -> api)[0].source-arrowhead: "200 OK"
  }
}`
	board := compileEndpointLabels(t, source)

	findConn := func(d *d2target.Diagram, src, dst string) *d2target.Connection {
		for i := range d.Connections {
			if d.Connections[i].Src == src && d.Connections[i].Dst == dst {
				return &d.Connections[i]
			}
		}
		t.Fatalf("missing edge %s -> %s on %s", src, dst, d.Name)
		return nil
	}

	// Step 1 (arrive_api): api -> ledger must remain completely clean (no premature label).
	if c := findConn(board.Steps[0], "api", "ledger"); endpointText(c.SrcLabel) != "" || endpointText(c.DstLabel) != "" {
		t.Fatalf("next hop appeared prematurely during step 1: %+v", c)
	}

	// Step 2 (handoff_ledger): frame 0 has POST /pay at api and empty api->ledger;
	// intermediate frames glide "TX commit" monotonically from api to ledger.
	handoff := board.Steps[1]
	if len(handoff.TweenFrames) < 3 {
		t.Fatalf("cross-node handoff produced %d frames, want >= 3", len(handoff.TweenFrames))
	}
	if c := findConn(handoff.TweenFrames[0], "api", "ledger"); endpointText(c.SrcLabel) != "" || endpointText(c.DstLabel) != "" {
		t.Fatalf("handoff frame 0 showed next-hop label prematurely: %+v", c)
	}
	if c := findConn(handoff.TweenFrames[0], "client", "api"); endpointText(c.DstLabel) != "POST /pay" {
		t.Fatalf("handoff frame 0 lost departing arrival label: %+v", c)
	}
	endEdge := findConn(handoff, "api", "ledger")
	endPos := endEdge.GetArrowheadLabelPosition(true)
	prevDist := math.Inf(1)
	for i, f := range handoff.TweenFrames[1:] {
		c := findConn(f, "api", "ledger")
		if c.DstLabel == nil || c.DstLabel.MotionTopLeft == nil || c.DstLabel.Label != "TX commit" {
			t.Fatalf("handoff sample %d missing traveling TX commit: %+v", i+1, c)
		}
		if prev := findConn(f, "client", "api"); endpointText(prev.DstLabel) != "" {
			t.Fatalf("handoff sample %d left stale incoming label at api: %+v", i+1, prev)
		}
		d := math.Hypot(c.DstLabel.MotionTopLeft.X-endPos.X, c.DstLabel.MotionTopLeft.Y-endPos.Y)
		if d > prevDist+0.01 {
			t.Fatalf("handoff sample %d moved away from ledger: %.2f > %.2f", i+1, d, prevDist)
		}
		prevDist = d
	}

	// Step 3 (fanout_replicas): both ledger -> f1 and ledger -> f2 glide in parallel.
	fanout := board.Steps[2]
	if len(fanout.TweenFrames) < 3 {
		t.Fatalf("fanout handoff produced %d frames, want >= 3", len(fanout.TweenFrames))
	}
	for _, dst := range []string{"f1", "f2"} {
		mid := findConn(fanout.TweenFrames[len(fanout.TweenFrames)/2], "ledger", dst)
		if mid.DstLabel == nil || mid.DstLabel.MotionTopLeft == nil || mid.DstLabel.Label != "log #48" {
			t.Fatalf("fanout mid sample missing traveling log #48 to %s: %+v", dst, mid)
		}
	}

	// Step 5 (reply_to_client): reverse return handoff glides "200 OK" from api back to client.
	reply := board.Steps[4]
	if len(reply.TweenFrames) < 3 {
		t.Fatalf("reverse return handoff produced %d frames, want >= 3", len(reply.TweenFrames))
	}
	midReply := findConn(reply.TweenFrames[len(reply.TweenFrames)/2], "client", "api")
	if midReply.SrcLabel == nil || midReply.SrcLabel.MotionTopLeft == nil || midReply.SrcLabel.Label != "200 OK" {
		t.Fatalf("reverse handoff mid sample missing traveling 200 OK: %+v", midReply)
	}
}

func TestUnionReservedEndpointLabelLayoutReuseZeroJump(t *testing.T) {
	const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right

client: Client
edge_tier: Edge {
  api: API Gateway
}
core_tier: Core {
  ledger: Ledger DB { shape: sql_table; id: uuid; amount: int }
  outbox: Outbox { shape: queue }
}
psp: Stripe

client -> edge_tier.api: HTTPS {
  source-arrowhead: { label: "POST /pay"; style.fill: "#EFF6FF"; style.stroke: "#3B82F6" }
}
edge_tier.api -> core_tier.ledger: SQL
core_tier.ledger -> core_tier.outbox: CDC
core_tier.outbox -> psp: Webhook

steps: {
  s1_api: {
    (client -> edge_tier.api)[0]: {
      source-arrowhead: null
      target-arrowhead: { label: "POST /pay"; style.fill: "#EFF6FF"; style.stroke: "#3B82F6" }
    }
    edge_tier.api.style.fill: "#DBEAFE"
  }
  s2_ledger: {
    (client -> edge_tier.api)[0].target-arrowhead: null
    (edge_tier.api -> core_tier.ledger)[0].target-arrowhead: { label: "INSERT tx #941"; style.fill: "#FEF3C7"; style.stroke: "#D97706" }
    edge_tier.api.style.fill: "#FFFFFF"
    core_tier.ledger.style.fill: "#FEF3C7"
  }
  s3_outbox: {
    (edge_tier.api -> core_tier.ledger)[0].target-arrowhead: null
    (core_tier.ledger -> core_tier.outbox)[0].target-arrowhead: { label: "evt.payment.created"; style.fill: "#EDE9FE"; style.stroke: "#7C3AED" }
  }
  s4_psp: {
    (core_tier.ledger -> core_tier.outbox)[0].target-arrowhead: null
    (core_tier.outbox -> psp)[0].target-arrowhead: { label: "charge $49.00"; style.fill: "#ECFDF5"; style.stroke: "#059669" }
  }
}`

	// With and without TALA's continuations and tweens.
	for _, continuations := range []bool{true, false} {
		t.Run(fmt.Sprintf("continuations=%v", continuations), func(t *testing.T) {
			engine := "tala"
			var layoutCalls int
			opts := talaCompileOptions(&layoutCalls)
			opts.LayoutReuse = true
			if continuations {
				opts.LayoutContinuations = map[string]d2graph.LayoutContinuation{"tala": d2talalayout.ContinueBoard}
				opts.LayoutTweens = map[string]d2graph.LayoutTween{"tala": d2talalayout.TweenResize}
			}
			d, _, err := Compile(d2log.WithDefault(context.Background()), source, opts)
			if err != nil {
				t.Fatal(err)
			}
			if err := d2target.ValidateRenderTarget(d); err != nil {
				t.Fatal(err)
			}
			if layoutCalls != 1 {
				t.Fatalf("%s layout calls = %d, want 1 (union-reserved reuse)", engine, layoutCalls)
			}
			canonicalGeom := func(diag *d2target.Diagram) diagramGeometry {
				g := diagramGeometryOf(diag)
				slices.SortFunc(g.shapes, func(a, b shapeGeometry) int { return strings.Compare(a.id, b.id) })
				slices.SortFunc(g.connections, func(a, b connectionGeometry) int { return strings.Compare(a.id, b.id) })
				return g
			}
			wantGeom := canonicalGeom(d)
			for _, step := range d.Steps {
				if got := canonicalGeom(step); !reflect.DeepEqual(got, wantGeom) {
					t.Fatalf("%s step %q jumped layout geometry:\ngot  %#v\nwant %#v", engine, step.Name, got, wantGeom)
				}
				for j, frame := range step.TweenFrames {
					if got := canonicalGeom(frame); !reflect.DeepEqual(got, wantGeom) {
						t.Fatalf("%s step %q tween frame %d jumped layout geometry", engine, step.Name, j)
					}
				}
			}
		})
	}
}

func TestEndpointLabelInPlaceEditDoesNotHandoffAndDeletedEdgeHandsOff(t *testing.T) {
	t.Run("in-place edit stays static", func(t *testing.T) {
		const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
client -> api: {target-arrowhead: "v1"}
api -> ledger
steps.rename: {
  (client -> api)[0].target-arrowhead: "v2"
  (api -> ledger)[0].target-arrowhead: "1..*"
}`
		board := compileEndpointLabels(t, source)
		step := board.Steps[0]
		for _, frame := range step.TweenFrames {
			for _, c := range frame.Connections {
				if c.Src == "api" && c.Dst == "ledger" && c.DstLabel != nil && c.DstLabel.MotionTopLeft != nil {
					t.Fatalf("in-place edit falsely triggered cross-node handoff on api -> ledger: %+v", c.DstLabel)
				}
			}
		}
	})

	t.Run("deleted incoming edge triggers handoff", func(t *testing.T) {
		const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
client -> api: {target-arrowhead: "POST /pay"}
api -> ledger
steps.forward: {
  (client -> api)[0]: null
  (api -> ledger)[0].target-arrowhead: "TX commit"
}`
		board := compileEndpointLabels(t, source)
		step := board.Steps[0]
		if len(step.TweenFrames) < 3 {
			t.Fatalf("deleted-edge handoff produced %d frames, want >= 3", len(step.TweenFrames))
		}
		mid := step.TweenFrames[len(step.TweenFrames)/2]
		foundMoving := false
		for _, c := range mid.Connections {
			if c.Src == "api" && c.Dst == "ledger" && c.DstLabel != nil && c.DstLabel.MotionTopLeft != nil && c.DstLabel.Label == "TX commit" {
				foundMoving = true
			}
		}
		if !foundMoving {
			t.Fatalf("expected api -> ledger to glide TX commit after client -> api was removed")
		}
	})
}

func TestTALALayoutReuseSafetyAndNestedUnionBounds(t *testing.T) {
	compileTALA := func(t *testing.T, source string) (*d2target.Diagram, int) {
		t.Helper()
		engine := "tala"
		var calls int
		opts := &CompileOptions{
			Layout:      &engine,
			LayoutReuse: true,
			LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
				return func(ctx context.Context, g *d2graph.Graph) error {
					calls++
					return d2talalayout.Layout(ctx, g, nil)
				}, nil
			},
			LayoutContinuations: map[string]d2graph.LayoutContinuation{"tala": d2talalayout.ContinueBoard},
			LayoutTweens:        map[string]d2graph.LayoutTween{"tala": d2talalayout.TweenResize},
		}
		d, _, err := Compile(d2log.WithDefault(context.Background()), source, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := d2target.ValidateRenderTarget(d); err != nil {
			t.Fatal(err)
		}
		return d, calls
	}

	t.Run("pinned subpixel motion does not collide", func(t *testing.T) {
		const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 300ms}
a: {left: 0; top: 0}
steps.move: {
  a: {left: 3; top: 0}
}`
		d, _ := compileTALA(t, source)
		frames := d.Steps[0].TweenFrames
		if len(frames) < 3 {
			t.Fatalf("expected pinned tween frames, got %d", len(frames))
		}
		distinctX := make(map[float64]bool)
		for _, f := range frames {
			s := shapeByID(t, f, "a")
			x := float64(s.Pos.X)
			if s.MotionOffset != nil {
				x += s.MotionOffset.X
			}
			distinctX[math.Round(x*1000)/1000] = true
		}
		if len(distinctX) < 3 {
			t.Fatalf("pinned subpixel motion collapsed across frames: distinct X = %v", distinctX)
		}
	})

	t.Run("shape step skips reuse safely", func(t *testing.T) {
		const source = `direction: right
a: Step 1 {shape: step}
b: Step 2 {shape: step}
a -> b: {source-arrowhead: "s"}
steps.next: {
  (a -> b)[0]: {source-arrowhead: null; target-arrowhead: "s"}
}`
		d, calls := compileTALA(t, source)
		if calls < 2 {
			t.Fatalf("shape: step should not reuse layout across steps, got %d calls", calls)
		}
		if len(d.Steps) != 1 {
			t.Fatalf("expected 1 step, got %d", len(d.Steps))
		}
	})

	t.Run("tala style overrides reject reuse", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			step string
		}{
			{"link", `a.link: https://d2lang.com`},
			{"tooltip", `a.tooltip: "extra info"`},
			{"border-radius", `a.style.border-radius: 0`},
			{"stroke-width", `a.style.stroke-width: 4`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				source := "a -> b\nsteps.s1: {\n  " + tc.step + "\n}\n"
				_, calls := compileTALA(t, source)
				if calls != 2 {
					t.Fatalf("tala %s change reused layout (calls=%d, want 2)", tc.name, calls)
				}
			})
		}
	})

	t.Run("nested scenario union bounds", func(t *testing.T) {
		const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
a -> b: {source-arrowhead: "ok"}
steps.s1: {
  (a -> b)[0]: {source-arrowhead: null; target-arrowhead: "ok"}
  scenarios.long_err: {
    (a -> b)[0].target-arrowhead: "503 Service Temporarily Unavailable"
  }
}`
		d, calls := compileTALA(t, source)
		if calls != 1 {
			t.Fatalf("nested matching scenario should share single union-reserved layout, got %d calls", calls)
		}
		if got, want := diagramGeometryOf(d.Steps[0].Scenarios[0]), diagramGeometryOf(d); !reflect.DeepEqual(got, want) {
			t.Fatalf("nested scenario jumped geometry")
		}
	})

	t.Run("sample tween before endpoint step keeps zero jump", func(t *testing.T) {
		const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
a -> b
steps.add_c: {
  b -> c
  a.style.fill: "#DBEAFE"
}
steps.send: {
  (b -> c)[0].target-arrowhead: "evt.payment.settled"
}`
		d, _ := compileTALA(t, source)
		if got, want := diagramGeometryOf(d.Steps[1]), diagramGeometryOf(d.Steps[0]); !reflect.DeepEqual(got, want) {
			t.Fatalf("step after style-tweened structural step jumped layout:\ngot  %#v\nwant %#v", got, want)
		}
	})

	t.Run("union apply rejects oversized unreserved endpoint label", func(t *testing.T) {
		const source = `direction: right
a -> b: {source-arrowhead: "ok"}`
		g1, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
		if err != nil {
			t.Fatal(err)
		}
		g2, _, err := d2compiler.Compile("", strings.NewReader(`direction: right
a -> b: {source-arrowhead: "very wide unreserved endpoint label"}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		ruler, err := textmeasure.NewRuler()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range []*d2graph.Graph{g1, g2} {
			if err := g.ApplyTheme(0); err != nil {
				t.Fatal(err)
			}
			if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		exact1, ok1, err := newLayoutInputSignature(g1, "tala", false)
		if err != nil || !ok1 {
			t.Fatalf("sig1 err=%v ok=%v", err, ok1)
		}
		union1, ok1, err := newLayoutInputSignature(g1, "tala", true)
		if err != nil || !ok1 {
			t.Fatalf("union1 err=%v ok=%v", err, ok1)
		}
		exact2, ok2, err := newLayoutInputSignature(g2, "tala", false)
		if err != nil || !ok2 {
			t.Fatalf("sig2 err=%v ok=%v", err, ok2)
		}
		union2, ok2, err := newLayoutInputSignature(g2, "tala", true)
		if err != nil || !ok2 {
			t.Fatalf("union2 err=%v ok=%v", err, ok2)
		}
		if union1 != union2 {
			t.Fatalf("expected matching union signatures")
		}
		geom := captureLayoutGeometry(g1, union1, true, []endpointLabelBounds{{
			maxSrcW: g1.Edges[0].SrcArrowhead.LabelDimensions.Width,
			maxSrcH: g1.Edges[0].SrcArrowhead.LabelDimensions.Height,
		}})
		if geom.apply(g2, exact2, union2) {
			t.Fatalf("union geometry must reject board whose endpoint label exceeds reserved bounds")
		}
		_ = exact1
	})

	t.Run("fanout branch style split rejects reuse", func(t *testing.T) {
		const source = `direction: right
a -> b
a -> c
a -> d
steps.highlight: {
  (a -> c)[0].style.stroke: blue
}`
		_, calls := compileTALA(t, source)
		if calls != 2 {
			t.Fatalf("diverging fan-out branch stroke reused layout (calls=%d, want 2)", calls)
		}
	})

	t.Run("non-endpoint-label differences do not trigger union reuse", func(t *testing.T) {
		const source = `direction: right
a -> b: {target-arrowhead.shape: triangle}
steps.reset: {
  (a -> b)[0].target-arrowhead: null
}`
		_, calls := compileTALA(t, source)
		if calls != 2 {
			t.Fatalf("arrowhead marker removal without endpoint labels falsely reused layout (calls=%d, want 2)", calls)
		}
	})

	t.Run("non-one opacity rejects tala reuse", func(t *testing.T) {
		const source = `direction: right
a -> b
steps.fade: {
  a.style.opacity: 0.4
}`
		_, calls := compileTALA(t, source)
		if calls != 2 {
			t.Fatalf("opacity change on TALA falsely reused layout (calls=%d, want 2)", calls)
		}
	})

	t.Run("later tween samples still look ahead past non-matching frame 0", func(t *testing.T) {
		const source = `vars.d2-config: {animate-interval: 1s; animate-duration: 200ms}
direction: right
a: {style.opacity: 0}
a -> b
steps.appear: {
  a.style.opacity: 1
  (a -> b)[0].source-arrowhead: "hi"
}
steps.deliver: {
  (a -> b)[0]: {source-arrowhead: null; target-arrowhead: "hello world"}
}`
		d, _ := compileTALA(t, source)
		if got, want := diagramGeometryOf(d.Steps[1]), diagramGeometryOf(d.Steps[0]); !reflect.DeepEqual(got, want) {
			t.Fatalf("deliver step jumped layout after opacity-0 -> 1 tween:\ngot  %#v\nwant %#v", got, want)
		}
	})
}
