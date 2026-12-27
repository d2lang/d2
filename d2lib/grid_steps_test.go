package d2lib

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/internal/d2renderers/animtrack"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2animate"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/animation"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	d2log "github.com/d2lang/d2/internal/log"
)

// gridFrameAt requires an actual sample boundary, including for uniform clocks.
func gridFrameAt(t *testing.T, step *d2target.Diagram, ms int) *d2target.Diagram {
	t.Helper()
	start := 0
	for i, frame := range step.TweenFrames {
		if start == ms {
			return frame
		}
		start = step.TweenFrameEndMS(i)
	}
	t.Fatalf("missing grid sample at %dms", ms)
	return nil
}

func TestGridStepTimingAndComposition(t *testing.T) {
	const input = `vars: {d2-config: {animate-interval: 350ms; animate-duration: 300ms}}
layout: grid {columns: 2; flow: column}
a: Alpha {style.fill: red}
b: Beta
steps: {
  arrive: {a.style.fill: blue; c: Gamma}
  retire: {b: null}
  hold: {}
}
layers: {separate: {layout: grid {columns: 1; flow: column}; a; b; steps: {expand: {c}}}}
`
	compile := func(opts *CompileOptions) *d2target.Diagram {
		t.Helper()
		d, _, err := Compile(d2log.WithDefault(context.Background()), input, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := d2target.ValidateRenderTarget(d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	calls := 0
	opts := talaCompileOptions(&calls)
	d := compile(opts)
	first, second := d.Steps[0], d.Steps[1]
	if len(first.TweenFrames) < d2target.TweenFrameCount(300) || len(second.TweenFrames) < d2target.TweenFrameCount(160) || first.TweenDurationMS != 300 || !first.GridMotion || !second.GridMotion {
		t.Fatalf("grid changes did not share the configured clock")
	}
	mid := gridFrameAt(t, first, 150)
	if got := shapeByID(t, mid, "a").Fill; got != "#800080" {
		t.Fatalf("midpoint fill = %q", got)
	}
	if p := shapeByID(t, gridFrameAt(t, first, 200), "c").Opacity; p <= 0 || p >= 1 {
		t.Fatalf("incoming opacity = %v", p)
	}
	if got := shapeByID(t, second.TweenFrames[0], "c").Pos; got != shapeByID(t, first, "c").Pos {
		t.Fatalf("second step started c at %v", got)
	}
	if len(d.Steps[2].TweenFrames) != 0 || len(d.Layers[0].TweenFrames) != 0 || !d.Layers[0].Steps[0].GridMotion {
		t.Fatal("grid motion should follow step ancestry and skip a hold")
	}

	disabled := false
	opts = talaCompileOptions(&calls)
	opts.AnimateTweens = &disabled
	static := compile(opts)
	if len(static.Steps[0].TweenFrames) != 0 || static.Steps[0].GridMotion {
		t.Fatal("static compile animated the grid")
	}
	opts = talaCompileOptions(&calls)
	zero := int64(0)
	opts.AnimateDuration = &zero
	if len(compile(opts).Steps[0].TweenFrames) != 0 {
		t.Fatal("explicit zero did not override source duration")
	}
}

func TestGridPopUsesAuthoredSlotDuringConcurrentResize(t *testing.T) {
	board, _ := compileGridMotionTest(t, `vars: {d2-config: {animate-interval: 1200ms; animate-duration: 900ms}}
layout: grid {rows: 1; columns: 3; gap: 10}
a: A {width: 80; height: 46}
b: B {width: 80; height: 46}
steps: {expand: {a.width: 380; c: C {width: 80; height: 46}}}`)
	next := board.Steps[0]
	target := shapeByID(t, next, "c")
	centerX := 2*target.Pos.X + target.Width
	grew := false
	for i, frame := range next.TweenFrames {
		for _, cell := range frame.Shapes {
			if cell.ID != target.ID {
				continue
			}
			// Width and x are independently rounded to whole pixels.
			delta := 2*cell.Pos.X + cell.Width - centerX
			if delta < -1 || delta > 1 {
				t.Fatalf("frame %d: incoming cell left its slot by %.1fpx", i, float64(delta)/2)
			}
			grew = grew || cell.Width < target.Width
		}
	}
	if !grew {
		t.Fatal("expected an intermediate arrival")
	}
}

func TestGridPopScalesFractionalStrokeWidth(t *testing.T) {
	board, graph := compileGridMotionTest(t, `vars: {n: 1; d2-config: {animate-interval: 200ms; animate-duration: 160ms}}
layout: grid {columns: 1; flow: column}
a: {style.stroke-width: ${n}}
steps: {grow: {vars: {n: 2}; b: {style.stroke-width: ${n}}}}
`)
	step := board.Steps[0]
	sample := gridFrameAt(t, step, 80)
	if got := shapeByID(t, sample, "a").StrokeWidth; got != 1.5 {
		t.Fatalf("existing cell has width %v, want 1.5", got)
	}
	motion := newGridMotion(board, step, graph, graph.Steps[0])
	start, end, _ := motion.popWindows(160)
	scale, _ := gridPop(gridPhase(80, float64(start), float64(end)))
	if got := shapeByID(t, sample, "b").StrokeWidth; got != 1.5*scale {
		t.Errorf("entering cell has width %v, want %v", got, 1.5*scale)
	}
}

func TestGridStepCanStartAndFinishEmpty(t *testing.T) {
	const input = `vars: {d2-config: {animate-interval: 300ms; animate-duration: 200ms}}
layout: grid {columns: 2; flow: column}
steps: {
  attach: { worker: Worker }
  drain: { worker: null }
}`
	calls := 0
	d, _, err := Compile(d2log.WithDefault(context.Background()), input, talaCompileOptions(&calls))
	if err != nil {
		t.Fatal(err)
	}
	if d.IsFolderOnly || d.Steps[1].IsFolderOnly {
		t.Fatal("empty grid endpoint skipped in animated export")
	}
	if len(d.Steps[0].TweenFrames) < 8 || len(d.Steps[1].TweenFrames) < 8 {
		t.Fatal("missing animation to/from empty")
	}
	for _, step := range d.Steps {
		translucent := false
		for _, frame := range step.TweenFrames {
			for _, s := range frame.Shapes {
				translucent = translucent || (s.ID == "worker" && s.Opacity > 0 && s.Opacity < 1)
			}
		}
		if !translucent {
			t.Fatalf("step %s has no partially visible worker", step.Name)
		}
	}
	if len(d.Steps[1].Shapes) != 0 {
		t.Fatal("final grid should be empty")
	}
}

func TestGridSampleTimes(t *testing.T) {
	move := gridMotion{moves: true}
	if got := len(move.sampleBoundaries(1000, 0)) - 1; got != d2target.TweenFPS {
		t.Fatalf("one second of grid movement has %d samples, want %d", got, d2target.TweenFPS)
	}
	for _, duration := range []int{1, 2, 13, 161, 1050, 4830, d2target.MaxTweenDurationMS} {
		for _, paint := range []int{0, d2target.TweenFrameCount(duration)} {
			for _, m := range []gridMotion{{moves: true}, {hasEnter: true}, {hasExit: true}, {hasEnter: true, hasExit: true}, {moves: true, hasEnter: true, hasExit: true}} {
				bounds := m.sampleBoundaries(duration, paint)
				times := bounds[:len(bounds)-1]
				if len(times) == 0 || times[0] != 0 || len(times) > d2target.MaxTweenFrames {
					t.Fatalf("invalid sample schedule for duration %d: %v", duration, times)
				}
				enterStart, enterEnd, exitEnd := m.popWindows(duration)
				if !m.moves && paint == 0 && bounds[len(bounds)-1] != max(enterEnd, exitEnd) {
					t.Fatal("pure membership change should hand off to the endpoint at the end of its gesture")
				}
				for i, start := range times {
					end := bounds[i+1]
					if end <= start || end > duration {
						t.Fatalf("invalid sample boundary %d to %d of %d", start, end, duration)
					}
					if (start < exitEnd || (start >= enterStart && start < enterEnd)) && end-start > 17 {
						t.Fatalf("membership change paused for %dms at %d of %d", end-start, start, duration)
					}
				}
			}
		}
	}
}

func TestGridStepsShareDocumentBudget(t *testing.T) {
	// This small budget exercises the same fallback as a long export without
	// building thousands of frames. A separate paint-only layer already owns
	// three frames. The two grid transitions share the remaining seven.
	const input = `layout: grid {rows: 1}
a; b
layers: {colors: {x; steps: {paint: {x.style.fill: red}}}}
steps: {add: {c}; remove: {c: null}}`
	board, g := compileGridMotionTest(t, input)
	paint := board.Layers[0].Steps[0]
	paint.TweenFrames = []*d2target.Diagram{d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()}
	paint.TweenDurationMS = 240
	// This grid transition's existing paint frames must be replaced, not
	// counted in addition to the new ones.
	add := board.Steps[0]
	for range 6 {
		frame := *add
		frame.TweenFrames = nil
		add.TweenFrames = append(add.TweenFrames, &frame)
	}
	add.TweenDurationMS = 240
	const limit = 15 // Five authored boards, three paint frames, seven grid frames.
	if err := sampleBoardTransitions(context.Background(), board, g, 240, limit, false, false); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, step := range board.Steps {
		if n := len(step.TweenFrames); n < 2 || n > 5 {
			t.Fatalf("unbalanced grid samples: %d", n)
		}
		// The add includes a 240 ms paint tween. A pure removal returns
		// control to the authored endpoint when its 240 ms removal ends.
		if end := step.TweenFrameEndMS(len(step.TweenFrames) - 1); end != 240 || step.TweenDurationMS != 240 || !step.GridMotion {
			t.Fatalf("%s: last sample ends at %d ms, duration %d ms, grid motion %t", step.Name, end, step.TweenDurationMS, step.GridMotion)
		}
		total += len(step.TweenFrames)
	}
	if total != 7 || len(paint.TweenFrames) != 3 {
		t.Fatalf("got %d grid and %d paint frames", total, len(paint.TweenFrames))
	}
	if err := d2target.ValidateRenderTarget(board); err != nil {
		t.Fatal(err)
	}
}

func TestGridSampleBudgetIncludesGeometry(t *testing.T) {
	plans := []boardTransitionPlan{
		{bounds: []int{0, 10, 20, 30, 40}, cost: 3},
		{bounds: []int{0, 10, 20, 30, 40}, cost: 6},
	}
	if err := fitBoardSamples(plans, 100, 18); err != nil {
		t.Fatal(err)
	}
	for _, p := range plans {
		if !slices.Equal(p.bounds, []int{0, 20, 40}) {
			t.Fatalf("got sample boundaries %v", p.bounds)
		}
	}
	// Even the two starting samples need nine geometry elements.
	if err := fitBoardSamples(plans, 100, 8); err == nil {
		t.Fatal("accepted a schedule whose first samples exceed the geometry limit")
	}
}

func renderAnimatedSVGForTest(t *testing.T, root *d2target.Diagram, intervalMS int) ([]d2animate.Frame, []byte) {
	t.Helper()
	frames, err := d2animate.Timeline(root, intervalMS)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := root.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := d2svg.RenderOpts{MasterID: hash}
	projected, svgs, err := d2animate.RenderSVGFrames(root, nil, frames, opts, 0, func(d *d2target.Diagram) ([]byte, error) {
		return d2svg.Render(d, &opts)
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := d2animate.WrapTimeline(root, nil, projected, svgs, d2svg.RenderOpts{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return projected, out
}

func TestGridMotionCubicBezierCompression(t *testing.T) {
	for _, tc := range []struct {
		name        string
		source      string
		intervalMS  int
		wantSamples int
		moving      []string
	}{
		{
			name: "grid-columns 2 to 4",
			source: `vars: {d2-config: {animate-interval: 1500ms; animate-duration: 1000ms}}
layout: grid {columns: 2; flow: column}
a: A {width: 120; height: 60}
b: B {width: 120; height: 60}
c: C {width: 120; height: 60}
d: D {width: 120; height: 60}
steps: {wide: {layout: grid {columns: 4; flow: column}}}`,
			intervalMS:  1500,
			wantSamples: 60,
			moving:      []string{"b", "c", "d"},
		},
		{
			name: "horizontal-gap 24 to 120",
			source: `vars: {d2-config: {animate-interval: 1500ms; animate-duration: 1000ms}}
layout: grid {columns: 4; horizontal-gap: 24; flow: column}
a: A {width: 100; height: 60}
b: B {width: 100; height: 60}
c: C {width: 100; height: 60}
d: D {width: 100; height: 60}
steps: {spread: {layout.horizontal-gap: 120}}`,
			intervalMS:  1500,
			wantSamples: 60,
			moving:      []string{"b", "c", "d"},
		},
		{
			name: "wide 300ms grid-columns 2 to 4",
			source: `vars: {d2-config: {animate-interval: 500ms; animate-duration: 300ms}}
layout: grid {columns: 2; horizontal-gap: 40; flow: column}
a: A {width: 360; height: 60}
b: B {width: 360; height: 60}
c: C {width: 360; height: 60}
d: D {width: 360; height: 60}
steps: {wide: {layout: grid {columns: 4; flow: column}}}`,
			intervalMS:  500,
			wantSamples: 18,
			moving:      []string{"b", "c", "d"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board, _ := compileGridMotionTest(t, tc.source)
			if err := d2target.ValidateRenderTarget(board); err != nil {
				t.Fatal(err)
			}
			step := board.Steps[0]
			if len(step.TweenFrameEndsMS) != 0 {
				t.Fatalf("expected implicit uniform clock, got explicit ends %v", step.TweenFrameEndsMS)
			}
			if len(step.TweenFrames) != tc.wantSamples {
				t.Fatalf("got %d samples, want %d", len(step.TweenFrames), tc.wantSamples)
			}
			for _, id := range tc.moving {
				from := shapeOf(t, board, id).RenderedPosition()
				to := shapeOf(t, step, id).RenderedPosition()
				if from == to {
					t.Fatalf("expected %s to move", id)
				}
				for i, frame := range step.TweenFrames {
					u := animation.EaseInOut(float64(i) / float64(tc.wantSamples))
					got := shapeOf(t, frame, id).RenderedPosition()
					wantX := from.X + (to.X-from.X)*u
					wantY := from.Y + (to.Y-from.Y)*u
					if math.Abs(got.X-wantX) > 1e-12 || math.Abs(got.Y-wantY) > 1e-12 {
						t.Fatalf("%s frame %d: got %v, want (%g,%g) on exact uniform clock", id, i, got, wantX, wantY)
					}
				}
			}

			tracks := animtrack.TranslationTracks(step)
			if len(tracks) != len(tc.moving) {
				t.Fatalf("TranslationTracks returned %d tracks (%v), want %d", len(tracks), tracks, len(tc.moving))
			}
			for _, id := range tc.moving {
				tr := tracks[id]
				if len(tr.Keyframes) != 3 || tr.Keyframes[1].Offset != .5 ||
					tr.Keyframes[0].Easing.Kind != d2scene.EaseCubicBezier ||
					tr.Keyframes[1].Easing.Kind != d2scene.EaseCubicBezier {
					t.Fatalf("%s did not compress to 2-half cubic TranslationTrack: %+v", id, tr.Keyframes)
				}
			}

			_, out := renderAnimatedSVGForTest(t, board, tc.intervalMS)
			svgText := string(out)
			inCurves := strings.Count(svgText, "cubic-bezier(.3333333333,0,.6666666667,0)")
			outCurves := strings.Count(svgText, "cubic-bezier(.3333333333,1,.6666666667,1)")
			if inCurves != len(tc.moving) || outCurves != len(tc.moving) {
				t.Fatalf("got %d ease-in and %d ease-out cubic curves, want %d each", inCurves, outCurves, len(tc.moving))
			}
			// Each compressed moving cell emits 5 transform stops in its motion track
			// (hold, ease-in, ease-out, arrival, end) plus 3 in its reduced-motion track,
			// instead of ~66 explicit stops for a 60fps transition.
			if stops := strings.Count(svgText, "transform:translate("); stops != len(tc.moving)*8 {
				t.Fatalf("got %d transform:translate stops for %d moving cells, want %d", stops, len(tc.moving), len(tc.moving)*8)
			}
		})
	}
}

func TestGridMotionNonUniformAndMixedSchedules(t *testing.T) {
	t.Run("grid move with entering cell uses explicit clock", func(t *testing.T) {
		const source = `vars: {d2-config: {animate-interval: 1500ms; animate-duration: 1000ms}}
layout: grid {columns: 2; flow: column}
a: A {width: 120; height: 60}
b: B {width: 120; height: 60}
c: C {width: 120; height: 60}
d: D {width: 120; height: 60}
steps: {grow: {
  layout: grid {columns: 5; flow: column}
  e: E {width: 120; height: 60}
}}`
		board, _ := compileGridMotionTest(t, source)
		step := board.Steps[0]
		if len(step.TweenFrameEndsMS) == 0 {
			t.Fatal("expected explicit non-uniform TweenFrameEndsMS when a cell pops in")
		}
		fromD, toD := shapeOf(t, board, "d").RenderedPosition(), shapeOf(t, step, "d").RenderedPosition()
		if fromD == toD {
			t.Fatal("expected d to move")
		}
		start := 0
		sawPartialE := false
		for i, frame := range step.TweenFrames {
			u := animation.EaseInOut(float64(start) / 1000)
			got := shapeOf(t, frame, "d").RenderedPosition()
			if math.Abs(got.X-(fromD.X+(toD.X-fromD.X)*u)) > 1e-12 || math.Abs(got.Y-(fromD.Y+(toD.Y-fromD.Y)*u)) > 1e-12 {
				t.Fatalf("frame %d (%dms): d=%v disagrees with explicit clock", i, start, got)
			}
			var foundE *d2target.Shape
			for j := range frame.Shapes {
				if frame.Shapes[j].ID == "e" {
					foundE = &frame.Shapes[j]
					break
				}
			}
			if start <= 500 && foundE != nil {
				t.Fatalf("frame %d (%dms): entering cell e appeared before 500ms", i, start)
			}
			if start > 500 && start < 860 && foundE != nil && foundE.Opacity > 0 && foundE.Opacity < 1 {
				sawPartialE = true
			}
			start = step.TweenFrameEndMS(i)
		}
		if !sawPartialE {
			t.Fatal("expected partially visible entering cell during pop window")
		}
		// Because 500ms is an explicit boundary and timestamps agree, surviving moving cells still compress.
		_, out := renderAnimatedSVGForTest(t, board, 1500)
		svgText := string(out)
		if in := strings.Count(svgText, "cubic-bezier(.3333333333,0,.6666666667,0)"); in != 3 {
			t.Fatalf("expected 3 surviving moving cells to compress to cubic-bezier, got %d", in)
		}
	})

	t.Run("grid move with opacity and paint tween stays uniform", func(t *testing.T) {
		const source = `vars: {d2-config: {animate-interval: 1500ms; animate-duration: 1000ms}}
layout: grid {columns: 2; flow: column}
a: A {width: 120; height: 60; style.fill: red}
b: B {width: 120; height: 60; style.opacity: 0}
c: C {width: 120; height: 60}
d: D {width: 120; height: 60}
steps: {reveal: {
  layout: grid {columns: 4; flow: column}
  a.style.fill: blue
  b.style.opacity: 1
}}`
		board, _ := compileGridMotionTest(t, source)
		step := board.Steps[0]
		if len(step.TweenFrameEndsMS) != 0 || len(step.TweenFrames) != 60 {
			t.Fatalf("expected 60 uniform frames, got len=%d ends=%v", len(step.TweenFrames), step.TweenFrameEndsMS)
		}
		for i, frame := range step.TweenFrames {
			wantOpacity := animation.EaseInOut(float64(i) / 60)
			if got := shapeByID(t, frame, "b").Opacity; math.Abs(got-wantOpacity) > 1e-12 {
				t.Fatalf("frame %d: b opacity = %v, want %v", i, got, wantOpacity)
			}
		}
		// c and d have unchanged SVG structure across all frames and compress to cubic-bezier;
		// b omits its label at opacity 0 on the initial board so only c and d are native-motion shapes.
		_, out := renderAnimatedSVGForTest(t, board, 1500)
		svgText := string(out)
		if in := strings.Count(svgText, "cubic-bezier(.3333333333,0,.6666666667,0)"); in != 2 {
			t.Fatalf("expected 2 moving visible cells to compress to cubic-bezier, got %d", in)
		}
	})

	t.Run("PrepareSketchTransitions preserves uniform sub-ms clock", func(t *testing.T) {
		const source = `vars: {d2-config: {animate-interval: 1500ms; animate-duration: 1000ms}}
layout: grid {columns: 2; flow: column}
a: A {width: 120; height: 60; style.fill: white}
b: B {width: 120; height: 60}
c: C {width: 120; height: 60}
d: D {width: 120; height: 60}
steps: {wide: {layout: grid {columns: 4; flow: column}; a.style.fill: green}}`
		board, _ := compileGridMotionTest(t, source)
		if err := PrepareSketchTransitions(context.Background(), board, 1000); err != nil {
			t.Fatal(err)
		}
		step := board.Steps[0]
		if len(step.TweenFrameEndsMS) != 0 || len(step.TweenFrames) != 60 {
			t.Fatalf("expected 60 uniform frames after PrepareSketchTransitions, got len=%d ends=%v", len(step.TweenFrames), step.TweenFrameEndsMS)
		}
		fromC, toC := shapeOf(t, board, "c").RenderedPosition(), shapeOf(t, step, "c").RenderedPosition()
		for i, frame := range step.TweenFrames {
			wantProgress := float64(i) / 60
			fill := shapeByID(t, frame, "a").SketchFillTransition
			if fill == nil || math.Abs(fill.Progress-wantProgress) > 1e-12 {
				t.Fatalf("frame %d: sketch progress = %+v, want %v", i, fill, wantProgress)
			}
			u := animation.EaseInOut(wantProgress)
			got := shapeOf(t, frame, "c").RenderedPosition()
			if math.Abs(got.X-(fromC.X+(toC.X-fromC.X)*u)) > 1e-12 || math.Abs(got.Y-(fromC.Y+(toC.Y-fromC.Y)*u)) > 1e-12 {
				t.Fatalf("frame %d: c position drifted after PrepareSketchTransitions", i)
			}
		}
	})

	t.Run("uniform board transfer uses exact fractional progress", func(t *testing.T) {
		const timing = "vars: {d2-config: {animate-interval: 1500ms; animate-duration: 1000ms}}\n"
		board, _ := compileContinuity(t, timing+nestedContinuityExample, d2talalayout.ContinueBoard)
		prev, step := board.Steps[0], board.Steps[1]
		if len(step.TweenFrameEndsMS) != 0 || len(step.TweenFrames) != 60 {
			t.Fatalf("expected 60 uniform transfer frames, got len=%d ends=%v", len(step.TweenFrames), step.TweenFrameEndsMS)
		}
		fromPanel := shapeOf(t, prev, "platform.telemetry").RenderedPosition()
		toPanel := shapeOf(t, step, "reliability.telemetry").RenderedPosition()
		// Sample i=28 (466.666...ms) falls strictly inside [transferDepart, transferArrive] and differs from 466/1000.
		const idx = 28
		travel := boardGlide(gridPhase(float64(idx)/60, transferDepart, transferArrive))
		got := shapeOf(t, step.TweenFrames[idx], "reliability.telemetry").RenderedPosition()
		wantX := fromPanel.X + (toPanel.X-fromPanel.X)*travel
		wantY := fromPanel.Y + (toPanel.Y-fromPanel.Y)*travel
		if math.Abs(got.X-wantX) > 1e-12 || math.Abs(got.Y-wantY) > 1e-12 {
			t.Fatalf("transfer frame %d: got %v, want (%g,%g)", idx, got, wantX, wantY)
		}
	})

	t.Run("budget thinning preserves clock consistency", func(t *testing.T) {
		const source = `layout: grid {columns: 2; flow: column}
a: A {width: 120; height: 60}
b: B {width: 120; height: 60}
c: C {width: 120; height: 60}
d: D {width: 120; height: 60}
steps: {wide: {layout: grid {columns: 4; flow: column}}}`
		for _, tc := range []struct {
			name        string
			boardLimit  int
			wantFrames  int
			wantUniform bool
			wantCubic   int
		}{
			// 2 authored boards + 30 thinned frames = 32; 60->30 divides evenly so clock stays uniform.
			{"even thin stays uniform", 32, 30, true, 3},
			// 2 authored boards + 29 thinned frames = 31; 60->29 is non-uniform so explicit ms ends are kept.
			{"uneven thin uses explicit ends", 31, 29, false, 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				board, g := compileGridMotionTest(t, source)
				if err := sampleBoardTransitions(context.Background(), board, g, 1000, tc.boardLimit, false, false); err != nil {
					t.Fatal(err)
				}
				step := board.Steps[0]
				if len(step.TweenFrames) != tc.wantFrames {
					t.Fatalf("got %d frames, want %d", len(step.TweenFrames), tc.wantFrames)
				}
				if gotUniform := len(step.TweenFrameEndsMS) == 0; gotUniform != tc.wantUniform {
					t.Fatalf("uniform=%t, want %t (ends=%v)", gotUniform, tc.wantUniform, step.TweenFrameEndsMS)
				}
				fromD, toD := shapeOf(t, board, "d").RenderedPosition(), shapeOf(t, step, "d").RenderedPosition()
				start := 0
				for i, frame := range step.TweenFrames {
					fraction := float64(start) / 1000
					if tc.wantUniform {
						fraction = float64(i) / float64(tc.wantFrames)
					}
					u := animation.EaseInOut(fraction)
					got := shapeOf(t, frame, "d").RenderedPosition()
					if math.Abs(got.X-(fromD.X+(toD.X-fromD.X)*u)) > 1e-12 || math.Abs(got.Y-(fromD.Y+(toD.Y-fromD.Y)*u)) > 1e-12 {
						t.Fatalf("frame %d: d=%v disagrees with %s clock", i, got, tc.name)
					}
					start = step.TweenFrameEndMS(i)
				}
				_, out := renderAnimatedSVGForTest(t, board, 1500)
				if in := strings.Count(string(out), "cubic-bezier(.3333333333,0,.6666666667,0)"); in != tc.wantCubic {
					t.Fatalf("got %d cubic curves, want %d", in, tc.wantCubic)
				}
			})
		}
	})
}
