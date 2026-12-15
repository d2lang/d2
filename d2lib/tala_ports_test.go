package d2lib

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// The first link is a return signal and the stage declarations are reversed.
// These are physical sides, independent of the direction of each signal.
const portPipeline = `classes: {
  in.shape: port {side: left}
  out.shape: port {side: right}
}
archive: {clock.class: in; data.class: in}
filter: {sync.class: in; samples.class: in; clock.class: out; result.class: out}
sensor: {sync.class: out; samples.class: out}
filter.sync -> sensor.sync
archive.clock -- filter.clock
sensor.samples -> filter.samples
filter.result -> archive.data
`

func TestTALAPortPipeline(t *testing.T) {
	for _, dir := range []string{"", "right", "left", "down", "up"} {
		t.Run("direction-"+dir, func(t *testing.T) {
			src := portPipeline
			vertical := dir == "down" || dir == "up"
			if vertical {
				src = strings.NewReplacer("side: left", "side: top", "side: right", "side: bottom").Replace(src)
			}
			if dir != "" {
				src = "direction: " + dir + "\n" + src
			}
			d, g := compileContinuity(t, src, nil)
			checkExamplePorts(t, d)
			if len(d.Connections) != 4 {
				t.Fatal("lost an original connection")
			}
			for _, e := range d.Connections {
				if len(e.Route) != 2 || (e.Route[0].X == e.Route[1].X) != vertical {
					t.Fatalf("%s: expected a straight connection on the port axis, got %v", e.ID, e.Route)
				}
			}
			// Neither the inferred order nor the proxy coordinates are source attributes.
			if g.Root.Direction.Value != dir {
				t.Errorf("rewrote direction to %q", g.Root.Direction.Value)
			}
			for _, o := range g.Root.ChildrenArray {
				if o.Top != nil || o.Left != nil {
					t.Errorf("froze %s in the original graph", o.ID)
				}
			}
			if e := continuityWire(t, d, "filter.sync", "sensor.sync"); e.DstArrow == "" || e.DstArrow == d2target.NoArrowhead {
				t.Error("lost return arrow")
			}
			if e := continuityWire(t, d, "archive.clock", "filter.clock"); e.DstArrow != d2target.NoArrowhead || e.SrcArrow != d2target.NoArrowhead {
				t.Error("added an arrow to an undirected connection")
			}
		})
	}
}

// An observer of a wire is not another stage. Keep the bank of ports on
// each face aligned, including return signals and unequal bank sizes.
func TestTALAPortPipelineTaps(t *testing.T) {
	sonar, err := os.ReadFile("../docs/examples/ports/sonar.d2")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, taps string
		vertical           bool
	}{
		{"return", portPipeline, "(filter.sync -> sensor.sync)[0] -> Audit: copy", false},
		{"spare", strings.NewReplacer("{sync.class: in", "{spare.class: in; sync.class: in", "{sync.class: out", "{spare.class: out; sync.class: out").Replace(portPipeline),
			"(filter.sync -> sensor.sync)[0] -> Audit: copy", false},
		{"last", "direction: right\n" + portPipeline, "Audit <- (sensor.samples -> filter.samples)[0]: copy", false},
		{"vertical", strings.NewReplacer("side: left", "side: top", "side: right", "side: bottom").Replace(portPipeline),
			"probe -> (filter.sync -> sensor.sync)[0]: clock\n(filter.result -> archive.data)[0] -> log", true},
		{"unequal", string(sonar), "(receiver.raw -> beam.raw)[0] -> Recorder: copy", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := compileContinuity(t, tc.source, nil)
			d, g := compileContinuity(t, tc.source+"\n"+tc.taps, nil)
			if err := d2target.ValidateRenderTarget(d); err != nil {
				t.Fatal(err)
			}
			if len(d.Connections) != len(base.Connections)+strings.Count(tc.taps, "[0]") {
				t.Fatal("lost a connection")
			}
			for _, e := range d.Connections {
				branch := e.SrcIsConnection || e.DstIsConnection
				checkJunctionAxis(t, e, branch == tc.vertical)
				if e.SrcIsConnection {
					verifyBranchContact(t, d, e.Src, e.Route[0], 0, .001)
				}
				if e.DstIsConnection {
					verifyBranchContact(t, d, e.Dst, e.Route[len(e.Route)-1], 0, 10)
				}
			}
			origin := base.Shapes[0].ID
			delta := continuityRect(t, d, origin).Min.Sub(continuityRect(t, base, origin).Min)
			for _, s := range base.Shapes {
				if continuityRect(t, d, s.ID).Sub(delta) != continuityRect(t, base, s.ID) {
					t.Fatalf("tap moved %s relative to %s", s.ID, origin)
				}
			}
			for _, o := range g.Root.ChildrenArray {
				if o.Top != nil || o.Left != nil {
					t.Errorf("wrote a temporary pin to %s", o.ID)
				}
			}
		})
	}
}

// The same projection would stack both observers on top of each other.
// Fall back to junction layout and give each its own contact.
func TestTALAPortPipelineCrowdedTaps(t *testing.T) {
	d, _ := compileContinuity(t, portPipeline+`
(filter.sync -> sensor.sync)[0] -> Audit
(filter.sync -> sensor.sync)[0] -> Metrics
`, nil)
	if continuityRect(t, d, "Audit").Overlaps(continuityRect(t, d, "Metrics")) {
		t.Fatal("overlapping observers")
	}
	host := continuityWire(t, d, "filter.sync", "sensor.sync")
	a := continuityWire(t, d, host.ID, "Audit").Route[0]
	b := continuityWire(t, d, host.ID, "Metrics").Route[0]
	verifyBranchContact(t, d, host.ID, a, 0, .6)
	verifyBranchContact(t, d, host.ID, b, 0, .6)
	if math.Hypot(a.X-b.X, a.Y-b.Y) < 8 {
		t.Fatal("overlapping branch contacts")
	}
}

func TestTALAPortPipelineFallback(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"perpendicular", "direction: down\n" + portPipeline},
		{"fixed", portPipeline + "sensor.left: 90\nsensor.top: 90"},
		{"near", portPipeline + "note: {near: sensor}"},
		{"other side", strings.Replace(portPipeline, "samples.class: out", "samples.shape: port {side: bottom}", 1)},
		{"ordinary", portPipeline + "sensor -> archive"},
		{"auto", "sender.data.shape: port\nreceiver.data.shape: port\nsender.data -> receiver.data"},
		{"parallel", portPipeline + "filter.sync -> sensor.sync"},
		{"permutation", strings.NewReplacer("archive.clock --", "archive.data --", " -> archive.data", " -> archive.clock").Replace(portPipeline)},
		{"perpendicular spare", portPipeline + "archive.aux.shape: port {side: bottom}"},
		{"fork", portPipeline + "mirror.data.class: in\nsensor.samples -> mirror.data"},
		{"cycle", portPipeline + "archive.extra.class: out\nsensor.extra.class: in\narchive.extra -> sensor.extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			d, _, err := Compile(t.Context(), tc.src, &CompileOptions{Layout: new("tala"), LayoutFunc: func(ctx context.Context, g *d2graph.Graph) error {
				calls++
				if len(g.Edges) == 0 {
					t.Error("dropped placement constraints outside a simple pipeline")
				}
				return d2talalayout.DefaultLayout(ctx, g)
			}})
			if err != nil {
				t.Fatal(err)
			}
			if calls == 0 {
				t.Fatal("missing placement pass")
			}
			checkExamplePorts(t, d)
		})
	}
}

func TestTALAPortDirectClearance(t *testing.T) {
	const src = `a: "" {left: 0; top: 0; width: 240; height: 240; out: Response {shape: port {side: right; marker: tab}}}
b: "" {left: 660; top: 120; width: 240; height: 240; in.shape: port {side: left}}
a.out -> b.in
`
	clear := compileTALAPorts(t, src)
	r := portWire(t, clear, "a.out", "b.in")
	if len(r) != 2 || r[0].Y != r[1].Y || math.Abs(r[0].Y-180) > 1 {
		t.Fatalf("expected an aligned run, got %v", r)
	}
	for _, expect := range []struct {
		id   string
		rect image.Rectangle
	}{{"a", image.Rect(0, 0, 240, 240)}, {"b", image.Rect(660, 120, 900, 360)}} {
		if got := continuityRect(t, clear, expect.id); got != expect.rect {
			t.Errorf("fixed box %s moved from %v to %v", expect.id, expect.rect, got)
		}
	}
	// The proposed straight wire clears the blocker, but its tab would cover it.
	blocked := compileTALAPorts(t, src+"keep: \"\" {left: 248; top: 183; width: 20; height: 20}")
	obstacle := continuityRect(t, blocked, "keep")
	if !continuityRect(t, clear, "a.out").Overlaps(obstacle) || r[0].Y >= float64(obstacle.Min.Y) {
		t.Fatal("test obstacle should cover only the proposed tab")
	}
	if continuityRect(t, blocked, "a.out").Overlaps(obstacle) || len(portWire(t, blocked, "a.out", "b.in")) == 2 {
		t.Fatal("committed an obstructed move")
	}
}

func TestTALAPortHalfPixel(t *testing.T) {
	d := compileTALAPorts(t, `a: "" { left: 0; top: 0; width: 190; height: 240; out: Send {shape: port {side: right; marker: tab}} }
b: "" { left: 460; top: 48; width: 190; height: 240; in: "" {shape: port {side: left; marker: none}} }
a.out -> b.in`)
	r := portWire(t, d, "a.out", "b.in")
	in := portOnSide(t, d, "b", "in", "left")
	if len(r) != 2 || r[0].Y != r[1].Y || r[1].Y != float64(in.Pos.Y) {
		t.Fatalf("lost invisible contact or inserted subpixel bends: %v", r)
	}
}

func portBundle(vertical, reverse bool) string {
	x, y := 780, 270
	start, end := "right", "left"
	if vertical {
		x, y = y, x
		start, end = "bottom", "top"
	}
	var src strings.Builder
	for i, name := range []string{"a", "b"} {
		side := start
		if i == 1 {
			side = end
		}
		fmt.Fprintf(&src, "%s: \"\" { left: %d; top: %d; width: 440; height: 440\n", name, i*x, i*y)
		for j := range 8 {
			fmt.Fprintf(&src, "p%d.shape: port {side: %s}\n", j, side)
		}
		src.WriteString("}\n")
	}
	for _, j := range []int{5, 2, 0, 7, 1, 3, 6, 4} {
		if reverse {
			j = 7 - j
		}
		fmt.Fprintf(&src, "a.p%d -- b.p%d\n", j, j)
	}
	return src.String()
}

func TestTALAPortBundle(t *testing.T) {
	for _, vertical := range []bool{true, false} {
		for _, rev := range []bool{true, false} {
			d := compileTALAPorts(t, portBundle(vertical, rev))
			checkExamplePorts(t, d)
			var previous, step float64
			for i := range 8 {
				r := portWire(t, d, fmt.Sprintf("a.p%d", i), fmt.Sprintf("b.p%d", i))
				if len(r) != 4 {
					t.Fatalf("need exactly two turns per connection: %v", r)
				}
				turn := r[1].X
				if vertical {
					turn = r[1].Y
				}
				// Later wires in this bundle must turn earlier to avoid crossings.
				if i > 0 && previous-turn < 12 {
					t.Fatalf("tracks out of order or crowded: %v then %v", previous, turn)
				}
				if i >= 2 && previous-turn != step {
					t.Fatalf("uneven spacing: %v then %v", step, previous-turn)
				}
				step = previous - turn
				previous = turn
			}
		}
	}
}

func TestTALAPortFanout(t *testing.T) {
	// A shared port is locked, but the first leaf can accept the wire
	// off center. Neither its box nor the other leg may move with it.
	d := compileTALAPorts(t, `bridge: "" {left: 0; top: 0; width: 260; height: 200; in.shape: port {side: right}}
first: "" {left: 520; top: 48; height: 66; width: 220}
second: "" {left: 520; top: 200; height: 66; width: 220}
bridge.in -> first
bridge.in -> second`)
	a, b := portWire(t, d, "bridge.in", "first"), portWire(t, d, "bridge.in", "second")
	if len(a) != 2 || a[0].Y != 100 || !a[0].Equals(b[0]) || continuityRect(t, d, "first").Min.Y != 48 {
		t.Fatalf("bad fanout: %v, %v", a, b)
	}
}

const terminalStack = `direction: right
Gateway: {
  intake.shape: port
  live.shape: port
  logs.shape: port
  retry.shape: port
}
one.height: 110
two.height: 110
three.height: 110
four.height: 110
five.height: 110
six.height: 110
Gateway.intake -> one: Journal
Gateway.live -> two: Update
Gateway.live -> three: Snapshot
Gateway.logs -> four: Entries
Gateway.retry -> five: Retry
Gateway.retry -> six: Expired
`

func TestTALAPortTerminalStack(t *testing.T) {
	d := compileTALAPorts(t, terminalStack)
	checkExamplePorts(t, d)
	gateway := continuityRect(t, d, "Gateway")
	first, last := continuityRect(t, d, "one"), continuityRect(t, d, "six")
	if first.Min.Y >= gateway.Min.Y || last.Max.Y <= gateway.Max.Y {
		t.Fatalf("terminal overflow should be shared between both ends: %v, %v, %v", first, gateway, last)
	}
	prev := first
	for _, id := range []string{"two", "three", "four", "five", "six"} {
		b := continuityRect(t, d, id)
		if b.Min.X != prev.Min.X || b.Min.Y < prev.Max.Y+28 {
			t.Fatalf("misaligned or crowded terminal %q: %v after %v", id, b, prev)
		}
		prev = b
	}
	for _, c := range d.Connections {
		l := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(l.X, l.Y)
		if x < float64(gateway.Max.X) || x+w > float64(first.Min.X) || h <= 0 {
			t.Errorf("caption %q at (%g,%g) leaves the routing channel", c.Label, x, y)
		}
	}
}

// At this pitch the glyphs fit but the painted backgrounds of opposing
// captions overlap. A clear position exists on the other side of the run.
func TestTALAPortCaptionBackgrounds(t *testing.T) {
	d := compileTALAPorts(t, `sender: "" {left: 0; top: 0; width: 260; height: 190; a.shape: port {side: right}; b.shape: port {side: right}; c.shape: port {side: right}; d.shape: port {side: right}}
receiver: "" {left: 560; top: 0; width: 260; height: 190; a.shape: port {side: left}; b.shape: port {side: left}; c.shape: port {side: left}; d.shape: port {side: left}}
sender.a -> receiver.a: sample
sender.b -> receiver.b: stream
receiver.c <- sender.c: state
sender.d -> receiver.d: backup`)
	checkWireBackgrounds(t, d)
}

// Several port connections share a stem and end at fractional coordinates.
// Rounding the route and fraction for export used to overlap the first
// two printed backgrounds by one pixel.
func TestTALAPortExportedCaptions(t *testing.T) {
	d := compileTALAPorts(t, `direction: up
classes: {
  device.height: 214
  pin.shape: port {side: top}
}
a: {class: device; width: 103}
b: {class: device; width: 129}
c: {class: device; width: 98}
d: {class: device; width: 108}
e: {class: device; width: 142}
f: {class: device; width: 136}
g: {class: device; width: 131}
h: {class: device; width: 138}
i: {class: device; width: 140}
Matrix: {
  width: 291
  height: 200
  one.class: pin
  two.class: pin
  three.class: pin
  four.class: pin
  five.shape: port {side: top; marker: none}
  six.class: pin
}
Matrix.one -> a: Order processing state
Matrix.three -> e: Order processing state
Matrix.five -> g: Order processing state
Matrix.four -> f: Order processing state
h -> Matrix.five: Order processing state
Matrix.one -> b: Order processing state
d -- Matrix.three: Order processing state
Matrix.two -- c: Order processing state
i <- Matrix.six: Order processing state`)
	checkWireBackgrounds(t, d)
}

func TestTALAPortSharedPitch(t *testing.T) {
	// The facing rows have different amounts of unused space. None of the
	// return signals should put a caption on top of an adjacent wire.
	d := compileTALAPorts(t, `classes: {
   source.shape: port {side: bottom}
   sink.shape: port {side: top}
 }
 samples: {width: 870; a.class: source; b.class: source; c.class: source}
 filter: {a.class: sink; b.class: sink; c.class: sink}
 samples.a -> filter.a: acquisition clock {style.font-size: 21}
 filter.b -> samples.b: feedback phase lock {style.font-size: 21}
 samples.c -> filter.c: continuous sampling {style.font-size: 21}`)
	checkExamplePorts(t, d)
	checkWireBackgrounds(t, d)
	for _, c := range d.Connections {
		if len(c.Route) != 2 || c.Route[0].X != c.Route[1].X {
			t.Fatalf("unaligned stage ports on %q: %v", c.ID, c.Route)
		}
		l := c.GetLabelTopLeft()
		x, _, w, _ := c.LabelFillBounds(l.X, l.Y)
		for _, other := range d.Connections {
			if other.ID != c.ID && x < other.Route[0].X && other.Route[0].X < x+w {
				t.Errorf("%q covered %q", c.ID, other.ID)
			}
		}
	}
}

func checkWireBackgrounds(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	var labels []*geo.Box
	for _, c := range d.Connections {
		l := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(l.X, l.Y)
		box := geo.NewBox(geo.NewPoint(x, y), w, h)
		for _, b := range labels {
			if b.Overlaps(*box) {
				t.Errorf("painted caption %q at %v overlaps a prior caption at %v", c.ID, box.TopLeft, b.TopLeft)
			}
		}
		labels = append(labels, box)
	}
}

func BenchmarkTALAPortLayout(b *testing.B) {
	for _, tc := range []struct{ name, source string }{
		{"pipeline", portPipeline}, {"bundle", portBundle(false, false)}, {"terminals", terminalStack},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := Compile(b.Context(), tc.source, &CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout, Ruler: layoutReuseTestRuler}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
