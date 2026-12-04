package d2lib

import (
	"context"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/animation"
	d2log "github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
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
	d := compileEndpointLabels(t, `vars.d2-config: {animate-duration: 200ms; animate-interval: 1s}
direction: right
a -> b: HTTPS {source-arrowhead: GET; target-arrowhead: ACK}
steps: {exchange: {(a -> b)[0]: {source-arrowhead: ACK; target-arrowhead: GET}}}`)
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
