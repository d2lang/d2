package d2lib

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2layouts/d2elklayout"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
)

func compilePortReplay(t *testing.T, input, engine string, reuse bool) (*d2target.Diagram, int) {
	t.Helper()
	layout := map[string]d2graph.LayoutGraph{
		"dagre": d2dagrelayout.DefaultLayout,
		"elk":   d2elklayout.DefaultLayout,
		"tala":  d2talalayout.DefaultLayout,
	}[engine]
	calls := 0
	d, _, err := Compile(t.Context(), input, &CompileOptions{
		Layout: &engine, LayoutReuse: reuse, Ruler: layoutReuseTestRuler,
		LayoutFunc: func(ctx context.Context, g *d2graph.Graph) error {
			calls++
			return layout(ctx, g)
		},
		LayoutContinuations: map[string]d2graph.LayoutContinuation{"tala": d2talalayout.ContinueBoard},
		LayoutTweens:        map[string]d2graph.LayoutTween{"tala": d2talalayout.TweenResize},
	})
	if err != nil {
		t.Fatal(err)
	}
	return d, calls
}

func TestPortLayoutReuse(t *testing.T) {
	const input = `direction: right
svc: {
  in.shape: port {marker: tab}
  out.shape: port
  worker.style.fill: red
  in -> worker -> out
}
client -> svc.in: fetch
svc.out -> reports
scenarios: {
  recolor: {svc.in.style.fill: orange}
  move: {svc.in.shape.side: top}
  rename: {svc.in.label: a much longer caption}
  marker: {svc.in.shape.marker: square}
  width: {svc.worker.width: 320}
  stroke: {(client -> svc.in)[0].style.stroke-width: 8}
}
steps: {
  first: {svc.worker.style.fill: blue}
  second: {svc.out.style.fill: red}
  moveOut: {svc.out.shape.side: bottom}
  third: {svc.out.style.fill: green}
}
`
	for _, engine := range []string{"tala", "dagre", "elk"} {
		t.Run(engine, func(t *testing.T) {
			d, calls := compilePortReplay(t, input, engine, true)
			want, all := compilePortReplay(t, input, engine, false)
			assertExactDiagramAndSVG(t, d, want)
			// Two scopes per board. Only the base and the six geometry
			// changes should call the placement engine.
			if calls != 2*7 || all != 2*11 {
				t.Fatalf("layout calls with reuse %d, without %d", calls, all)
			}
			portOnSide(t, d, "svc", "in", "left")
			portOnSide(t, d.Scenarios[1], "svc", "in", "top")
			portOnSide(t, d.Steps[3], "svc", "out", "bottom")
			portWire(t, d.Steps[3], "svc.out", "reports")
		})
	}
}

func TestPortLayoutReuseSamples(t *testing.T) {
	const input = `vars: {alpha: 1; d2-config: {animate-interval: 200ms; animate-duration: 64ms}}
direction: right
svc: {
  in.shape: port {marker: tab}
  in.style.opacity: ${alpha}
  db.query.shape: port
  in -> db.query
}
web -> svc.in
steps: {
  fade: {vars.alpha: 0}
  restore: {vars.alpha: 1; svc.db.query.style.fill: blue}
}
`
	d, calls := compilePortReplay(t, input, "tala", true)
	want, all := compilePortReplay(t, input, "tala", false)
	assertExactDiagramAndSVG(t, d, want)
	boards := 1
	for _, step := range d.Steps {
		if len(step.TweenFrames) == 0 {
			t.Fatal("expected transition samples")
		}
		boards += 1 + len(step.TweenFrames)
		for _, frame := range step.TweenFrames {
			portOnSide(t, frame, "svc.db", "query", "left")
			portWire(t, frame, "svc.in", "svc.db.query")
		}
	}
	if calls != 2 || all != 2*boards {
		t.Fatalf("layout calls with reuse %d, without %d across %d boards", calls, all, boards)
	}
}

// Endpoint labels cannot share union reservations on a port board. A wider
// tab or box must also invalidate the placement of every affected wire.
func TestPortLayoutReuseEndpointLabels(t *testing.T) {
	const input = `direction: right
source.out.shape: port {marker: tab}
sink.in.shape: port {marker: tab}
source.out -> sink.in: {source-arrowhead.label: GET}
steps: {
  send: {(source.out -> sink.in)[0]: {source-arrowhead: null; target-arrowhead.label: GET}}
  resize: {source.width: 340}
  caption: {sink.in.style.font-size: 26}
  highlight: {source.out.style.fill: orange}
}
`
	d, calls := compilePortReplay(t, input, "tala", true)
	want, all := compilePortReplay(t, input, "tala", false)
	assertExactDiagramAndSVG(t, d, want)
	if calls != 4 || all != 5 {
		t.Fatalf("layout calls with reuse %d, without %d", calls, all)
	}
	for _, step := range d.Steps {
		portOnSide(t, step, "source", "out", "right")
		portOnSide(t, step, "sink", "in", "left")
		portWire(t, step, "source.out", "sink.in")
	}
}

func TestPortLayoutReuseRouting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		engine string
		input  string
		scopes int
	}{
		{"transparent label", "tala", `direction: right
a: {left: 0; top: 0; width: 150; height: 100; p.shape: port}
b: {left: 600; top: 0; width: 150; height: 100}
barrier: {left: 300; top: 0; width: 150; height: 100; style.fill: transparent; style.stroke: transparent; style.font-color: transparent}
a -> b
steps.show.barrier.style.font-color: black
steps.recolor.barrier.style.font-color: green
`, 1},
		{"camouflaged spacer", "tala", `direction: right
group: {
  l.shape: port
  style.fill: red
  a: {left: 0; top: 0; width: 150; height: 100}
  b: {left: 600; top: 0; width: 150; height: 100}
  barrier: "" {left: 300; top: 0; width: 150; height: 100; style.fill: red; style.stroke: red}
  a -> b
}
steps.show.group.style.fill: blue
steps.recolor.group.style.fill: green
`, 2},
		{"animated wire", "tala", `a: {left: 610; top: 499; p.shape: port}
b: {height: 80; left: 32; top: 484}
c: {left: 957; top: 708}
d: {height: 57; left: 21; top: 678}
d -> a: {style.stroke: blue}
d -> c: {style.stroke: red}
steps.show.(d -> c)[0].style.animated: true
steps.recolor.(d -> c)[0].style.stroke: orange
`, 1},
		{"hierarchy captions", "tala", `shape: hierarchy
a.p.shape: port
a -> b0: a
a -> b1: a
a -> b3: a
a -> b4: a
a -> b5: a
a -> b6: a
a -> b7: a
a -> b8: a
steps.show: {
  (a -> b1)[0]: b
  (a -> b3)[0]: b
  (a -> b5)[0]: b
  (a -> b7)[0]: b
}
steps.recolor.a.p.style.fill: red
`, 1},
		{"rounded self-loop", "elk", `worker.p.shape: port
worker -> worker: retry {style.border-radius: 0}
steps.show.(worker -> worker)[0].style.border-radius: 20
steps.recolor.worker.p.style.fill: red
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, calls := compilePortReplay(t, tc.input, tc.engine, true)
			want, all := compilePortReplay(t, tc.input, tc.engine, false)
			assertExactDiagramAndSVG(t, d, want)
			// Only the final recolor should replay the previous routes.
			if calls != 2*tc.scopes || all != 3*tc.scopes {
				t.Fatalf("layout calls with reuse %d, without %d", calls, all)
			}
		})
	}
}
