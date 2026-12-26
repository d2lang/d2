package d2lint

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileWithLayout(t *testing.T, source string, files fs.FS, engine string, layout d2graph.LayoutGraph) (*d2target.Diagram, *d2graph.Graph) {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	opts := &d2lib.CompileOptions{
		InputPath: "film.d2", FS: files, AnimateTweens: new(true), Layout: &engine, Ruler: ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layout, nil },
	}
	d, g, err := d2lib.Compile(log.WithDefault(t.Context()), source, opts)
	if err != nil {
		t.Fatal(err)
	}
	return d, g
}

func compile(t *testing.T, source string, files fs.FS) (*d2target.Diagram, *d2graph.Graph) {
	t.Helper()
	return compileWithLayout(t, source, files, "tala", d2talalayout.DefaultLayout)
}

func TestReviewAuthoredMotion(t *testing.T) {
	d, g := compile(t, `anchor
redis: Redis {slot: empty {style.stroke-dash: 4}}
steps: {
  fill: {
    redis.slot: null
    redis.order: "order:481"
    a; b; c; d; e; f
  }
  hit: {
    latency: 2 ms
    a -> b: hit
  }
  clear: {
    latency: null
    (a -> b)[0]: null
  }
  read: {
    redis.style.opacity: 0
    annotation: |md Read [the cache](redis). |
  }
}`, nil)
	got, err := Motion(t.Context(), d, g, 400)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		code, board, object string
		line                int
		text                string
	}{
		{"crowded-step", "steps.fill", "", 4, "within 200 ms"},
		{"replaced-id", "steps.fill", "redis.slot", 5, "redis.order"},
		{"short-label", "steps.hit", "latency", 10, `"2 ms" is visible for 0.4 s`},
		{"short-label", "steps.hit", "(a -> b)[0]", 11, `"hit" is visible for 0.4 s`},
		{"hidden-cue", "steps.read", "redis", 19, "caption names redis"},
	} {
		if !slices.ContainsFunc(got, func(x Diagnostic) bool {
			return x.Path == "film.d2" && x.Line == want.line && x.Column > 0 && x.Code == want.code && x.Board == want.board && x.Object == want.object && strings.Contains(x.Message, want.text)
		}) {
			t.Errorf("missing %+v among %+v", want, got)
		}
	}
	if slices.ContainsFunc(got, func(x Diagnostic) bool { return x.Code == "short-label" && (x.Object == "anchor" || x.Object == "a") }) {
		t.Errorf("persistent labels should not flash: %+v", got)
	}
}

func TestLabelContinuityAndImports(t *testing.T) {
	const source = `stable
status: Up
steps: {
  off: {status.style.opacity: 0}
  alert: { ...@note }
  hold: {stable.style.fill: red}
  clear: {alert: null; status.style.opacity: 1}
}`
	files := fstest.MapFS{"note.d2": {Data: []byte("# inherited through an import\nalert: 2 ms\n")}}
	d, g := compile(t, source, files)
	// The alert spans two 500ms boards. "Up" spans the final and opening
	// boards of the playback loop. Each has time to be read.
	got, err := Motion(t.Context(), d, g, 500)
	if err != nil || len(got) != 0 {
		t.Fatalf("unexpected findings: %+v, %v", got, err)
	}
	got, err = Motion(t.Context(), d, g, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(got, func(x Diagnostic) bool {
		return x.Path == "note.d2" && x.Line == 2 && x.Object == "alert" && strings.Contains(x.Message, "0.4 s")
	}) {
		t.Fatalf("expected source location and time across inherited boards: %+v", got)
	}
}

func TestSampledOnsetsAndCaptionHold(t *testing.T) {
	d, g := compile(t, `layout: grid {columns: 6; flow: column}
a; b; c; d; e; f
steps: {
  changes: {
    *.style.fill: red
    annotation: |md The six services are now ready to accept requests. |
    message: completed
  }
}`, nil)
	step := d.Steps[0]
	// Use deliberately uneven sample ends: the first three color changes are
	// 300 ms apart from the last three. Endpoint-only lint would group all six.
	copySample := func() *d2target.Diagram {
		s := *d
		s.Steps = nil
		s.Shapes = slices.Clone(d.Shapes)
		return &s
	}
	step.TweenDurationMS = 400
	left, right := copySample(), copySample()
	for i := 0; i < 3; i++ {
		right.Shapes[i].Fill = step.Shapes[i].Fill
	}
	step.TweenFrames = []*d2target.Diagram{left, right}
	step.TweenFrameEndsMS = []int{25, 325}
	got, err := Motion(t.Context(), d, g, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range got {
		if x.Code == "crowded-step" || x.Code == "short-label" && x.Object == "message" {
			t.Fatalf("bad timing: %+v", got)
		}
	}
}

func TestIndependentLayersAndSingleBoards(t *testing.T) {
	d, g := compile(t, `layers: {
  one: {a; b; c; d; e; f}
  two: {g; h; i; j; k; l}
}`, nil)
	got, err := Motion(t.Context(), d, g, 1500)
	if err != nil || len(got) > 0 {
		t.Fatalf("independent boards: %+v, %v", got, err)
	}
	d, g = compile(t, "camera: narration", nil)
	got, err = Motion(t.Context(), d, g, 50)
	if err != nil || len(got) > 0 {
		t.Fatalf("single static board: %+v, %v", got, err)
	}
}

func TestMotionPositionsForDottedBoards(t *testing.T) {
	d, g := compile(t, "base\nsteps.burst: {\n a; b; c; d; e; f\n}", nil)
	got, err := Motion(t.Context(), d, g, 2000)
	if err != nil || len(got) != 1 || got[0].Code != "crowded-step" || got[0].Line != 2 || got[0].Column != 7 {
		t.Fatalf("wrong dotted board location: %+v, %v", got, err)
	}
}

func TestFlashedOpacityPointsToRevealAndNestedPath(t *testing.T) {
	d, g := compile(t, `layers: {
  "cache.v2": {
    redis: Cached {style.opacity: 0}
    steps: {
      show: {redis.style.opacity: 1}
      hide: {redis.style.opacity: 0}
    }
  }
}`, nil)
	got, err := Motion(t.Context(), d, g, 200)
	if err != nil || len(got) != 1 || got[0].Board != `layers."cache.v2".steps.show` || got[0].Line != 5 || got[0].Column != 14 {
		t.Fatalf("expected the visibility change in the nested step: %+v, %v", got, err)
	}
}

func TestHiddenAndIntermediateOnlyObjects(t *testing.T) {
	d, g := compile(t, `anchor
steps: {change: {anchor.style.fill: red}}`, nil)
	step := d.Steps[0]
	sample := *step
	sample.Shapes = slices.Clone(step.Shapes)
	for _, id := range []string{"1", "2", "3", "4", "5", "6"} {
		s := step.Shapes[0]
		s.ID, s.Label = "sample-"+id, "generated"
		sample.Shapes = append(sample.Shapes, s)
	}
	step.TweenDurationMS, step.TweenFrames = 300, []*d2target.Diagram{&sample}
	got, err := Motion(t.Context(), d, g, 400)
	if err != nil || len(got) != 0 {
		t.Fatalf("sample-only shapes should have no authoring warnings: %+v, %v", got, err)
	}
}

func TestCueTargetFadesDuringCaption(t *testing.T) {
	d, g := compile(t, `vars: {d2-config: {animate-interval: 2s; animate-duration: 400ms}}
db
steps: {
  read: {
    annotation: |md Read the [database](db). |
    db.style.opacity: 0
  }
  show: {
    annotation: |md See the [database](db). |
    db.style.opacity: 1
  }
}`, nil)
	got, err := Motion(t.Context(), d, g, 2000)
	if err != nil || len(got) != 1 || got[0].Code != "hidden-cue" || got[0].Board != "steps.read" || got[0].Line != 5 {
		t.Fatalf("only the fade-out should obscure the cue: %+v, %v", got, err)
	}
}

func TestCrowdedStyleTweens(t *testing.T) {
	for _, tc := range []struct{ style, from, to string }{
		{"stroke-width", "2", "9"},
		{"stroke-dash", "0", "8"},
		{"border-radius", "0", "16"},
		{"font-size", "14", "24"},
		{"font-color", "red", "blue"},
	} {
		t.Run(tc.style, func(t *testing.T) {
			source := fmt.Sprintf(`vars.d2-config: {animate-interval: 2s; animate-duration: 400ms}
layout: grid {columns: 6; flow: column}
a; b; c; d; e; f
*.width: 100
*.height: 80
*.style.%[1]s: %[2]s
steps: {
  change: {*.style.%[1]s: %[3]s}
}`, tc.style, tc.from, tc.to)
			d, g := compile(t, source, nil)
			got, err := Motion(t.Context(), d, g, 2000)
			if err != nil || len(got) != 1 || got[0].Code != "crowded-step" || !strings.HasPrefix(got[0].Message, "6 objects") {
				t.Fatalf("expected six simultaneous %s changes: %+v, %v", tc.style, got, err)
			}
		})
	}
}

func TestFlashedConnectionLabelPointsToReveal(t *testing.T) {
	d, g := compile(t, `a -> b: cached {style.opacity: 0}
steps: {
  show: {
    (a -> b)[0].style.opacity: 1
  }
  hide: {(a -> b)[0].style.opacity: 0}
}`, nil)
	got, err := Motion(t.Context(), d, g, 200)
	if err != nil || len(got) != 1 || got[0].Code != "short-label" || got[0].Board != "steps.show" || got[0].Line != 4 || got[0].Column != 5 {
		t.Fatalf("expected the connection reveal in steps.show: %+v, %v", got, err)
	}
}

func TestScenarioComparisonsInMotionLint(t *testing.T) {
	d, g := compile(t, `a; b; c; d; e; f
layers: {independent: {layer_object}}
scenarios: {
  dark: {*.style.fill: black}
  light: {*.style.fill: white}
}`, nil)
	got, err := Motion(t.Context(), d, g, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var crowded []string
	for _, finding := range got {
		if finding.Code == "crowded-step" {
			crowded = append(crowded, finding.Board)
		}
	}
	if !slices.Equal(crowded, []string{"scenarios.light"}) {
		t.Errorf("crowded boards = %v, want the adjacent scenario comparison", crowded)
	}
}

func TestCrowdedEasedSubpixelMoves(t *testing.T) {
	const source = `vars: {d2-config: {animate-interval: 2500ms; animate-duration: 2s}}
a: "" {left: 0; top: 0; width: 40; height: 40}
b: "" {left: 0; top: 100; width: 40; height: 40}
c: "" {left: 0; top: 200; width: 40; height: 40}
d: "" {left: 0; top: 300; width: 40; height: 40}
e: "" {left: 0; top: 400; width: 40; height: 40}
f: "" {left: 0; top: 500; width: 40; height: 40}
steps: {
  move: {
    a.left: 600
    b.left: 300
    c.left: 150
    d.left: 60
    e.left: 25
    f.left: 10
  }
}`
	d, g := compileWithLayout(t, source, nil, "tala", d2talalayout.DefaultLayout)
	step := d.Steps[0]
	if len(step.TweenFrames) < 2 {
		t.Fatalf("expected eased tween samples, got %d", len(step.TweenFrames))
	}
	// Sanity-check that the first moving sample is still subpixel (integer Pos == 0)
	// with non-zero MotionOffset on all six shapes.
	for _, s := range step.TweenFrames[1].Shapes {
		if s.Pos.X != 0 || s.MotionOffset == nil || s.MotionOffset.X <= 0 {
			t.Fatalf("shape %s frame 1: Pos=%v MotionOffset=%v, want subpixel move from 0", s.ID, s.Pos, s.MotionOffset)
		}
	}
	got, err := Motion(t.Context(), d, g, 2500)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Code != "crowded-step" || got[0].Board != "steps.move" || !strings.HasPrefix(got[0].Message, "6 objects") {
		t.Fatalf("expected crowded-step for 6 simultaneous eased moves, got: %+v", got)
	}
}

func TestStationaryMotionOffsetAndSubpixelStagger(t *testing.T) {
	cloneFrame := func(base *d2target.Diagram) *d2target.Diagram {
		s := *base
		s.Steps = nil
		s.TweenFrames = nil
		s.TweenDurationMS = 0
		s.TweenFrameEndsMS = nil
		s.Shapes = slices.Clone(base.Shapes)
		return &s
	}

	t.Run("zero motion offset on stationary shapes", func(t *testing.T) {
		d, g := compile(t, `layout: grid {columns: 6; flow: column}
a; b; c; d; e; f
steps: {
  hold: {}
}`, nil)
		step := d.Steps[0]
		f0, f1 := cloneFrame(d), cloneFrame(d)
		for i := range f0.Shapes {
			f0.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
			f1.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
		}
		step.TweenDurationMS = 400
		step.TweenFrames = []*d2target.Diagram{f0, f1}
		got, err := Motion(t.Context(), d, g, 1000)
		if err != nil || len(got) != 0 {
			t.Fatalf("stationary shapes with zero MotionOffset should not trigger warnings: %+v, %v", got, err)
		}
	})

	t.Run("five moving plus one stationary with zero motion offset", func(t *testing.T) {
		d, g := compile(t, `layout: grid {columns: 6; flow: column}
a; b; c; d; e; f
steps: {
  five: {}
}`, nil)
		step := d.Steps[0]
		f0, f1 := cloneFrame(d), cloneFrame(d)
		for i := range 6 {
			f0.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
			f1.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
		}
		for i := range 5 {
			f1.Shapes[i].MotionOffset = geo.NewPoint(0.25, 0)
			step.Shapes[i].Pos.X += 10
		}
		step.TweenDurationMS = 400
		step.TweenFrames = []*d2target.Diagram{f0, f1}
		got, err := Motion(t.Context(), d, g, 1000)
		if err != nil || len(got) != 0 {
			t.Fatalf("expected only 5 moving shapes (no crowded-step): %+v, %v", got, err)
		}
	})

	t.Run("five moving plus one stationary with equivalent rendered position", func(t *testing.T) {
		d, g := compile(t, `layout: grid {columns: 6; flow: column}
a; b; c; d; e; f
steps: {
  nudge: {}
}`, nil)
		// Give shape f a fractional base position and test an equivalent
		// integer-anchor representation (Pos.X+1, MotionOffset.X-1) in the tween.
		d.Shapes[5].MotionOffset = geo.NewPoint(0.5, 0)
		step := d.Steps[0]
		step.Shapes[5].Pos.X++
		step.Shapes[5].MotionOffset = geo.NewPoint(-0.5, 0)

		f0, f1 := cloneFrame(d), cloneFrame(d)
		f0.Shapes[5].MotionOffset = geo.NewPoint(0.5, 0)
		f1.Shapes[5].Pos.X++
		f1.Shapes[5].MotionOffset = geo.NewPoint(-0.5, 0)
		for i := range 5 {
			f0.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
			f1.Shapes[i].MotionOffset = geo.NewPoint(0.25, 0)
			step.Shapes[i].Pos.X += 10
		}
		step.TweenDurationMS = 400
		step.TweenFrames = []*d2target.Diagram{f0, f1}
		got, err := Motion(t.Context(), d, g, 1000)
		if err != nil || len(got) != 0 {
			t.Fatalf("expected only 5 moving shapes (no crowded-step): %+v, %v", got, err)
		}
	})

	t.Run("staggered subpixel starts stay uncrowded", func(t *testing.T) {
		d, g := compile(t, `layout: grid {columns: 6; flow: column}
a; b; c; d; e; f
steps: {
  stagger: {}
}`, nil)
		step := d.Steps[0]
		f0, f1, f2 := cloneFrame(d), cloneFrame(d), cloneFrame(d)
		for i := range 6 {
			f0.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
			f1.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
			f2.Shapes[i].MotionOffset = geo.NewPoint(0, 0)
			step.Shapes[i].Pos.X += 10
		}
		// First 3 start moving at 25 ms, last 3 stay at offset (0,0) until 325 ms.
		for i := range 3 {
			f1.Shapes[i].MotionOffset = geo.NewPoint(0.1, 0)
			f2.Shapes[i].MotionOffset = geo.NewPoint(0.4, 0)
		}
		for i := 3; i < 6; i++ {
			f2.Shapes[i].MotionOffset = geo.NewPoint(0.1, 0)
		}
		step.TweenDurationMS = 400
		step.TweenFrames = []*d2target.Diagram{f0, f1, f2}
		step.TweenFrameEndsMS = []int{25, 325, 375}
		got, err := Motion(t.Context(), d, g, 1000)
		if err != nil || len(got) != 0 {
			t.Fatalf("staggered subpixel moves >200ms apart should not be crowded: %+v, %v", got, err)
		}
	})
}

func TestVisibleWithMotionClipAndMotionOffset(t *testing.T) {
	clip := &d2target.MotionClip{Point: d2target.Point{X: 10, Y: 20}, Width: 30, Height: 40}
	for _, tc := range []struct {
		name   string
		pos    d2target.Point
		offset *geo.Point
		want   bool
	}{
		{"outside right edge without offset", d2target.Point{X: 40, Y: 20}, nil, false},
		{"nudged inside right edge by negative offset", d2target.Point{X: 40, Y: 20}, geo.NewPoint(-0.25, 0), true},
		{"stays outside right edge with positive offset", d2target.Point{X: 40, Y: 20}, geo.NewPoint(0.25, 0), false},
		{"outside left edge without offset", d2target.Point{X: 0, Y: 20}, nil, false},
		{"nudged inside left edge by positive offset", d2target.Point{X: 0, Y: 20}, geo.NewPoint(0.25, 0), true},
		{"stays outside left edge with negative offset", d2target.Point{X: 0, Y: 20}, geo.NewPoint(-0.25, 0), false},
		{"outside top edge without offset", d2target.Point{X: 10, Y: 10}, nil, false},
		{"nudged inside top edge by positive offset", d2target.Point{X: 10, Y: 10}, geo.NewPoint(0, 0.25), true},
		{"outside bottom edge without offset", d2target.Point{X: 10, Y: 60}, nil, false},
		{"nudged inside bottom edge by negative offset", d2target.Point{X: 10, Y: 60}, geo.NewPoint(0, -0.25), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &d2target.Shape{
				ID: "x", Pos: tc.pos, Width: 10, Height: 10, Opacity: 1,
				MotionClip: clip, MotionOffset: tc.offset,
			}
			if got := visible(s); got != tc.want {
				t.Errorf("visible(%+v) = %v, want %v", s, got, tc.want)
			}
		})
	}
}

func TestReplacedIDUsesRenderedPosition(t *testing.T) {
	const source = `anchor
old: Alpha
steps: {
  swap: {
    old: null
    fresh: Beta
  }
}`
	findShape := func(t *testing.T, d *d2target.Diagram, id string) *d2target.Shape {
		t.Helper()
		for i := range d.Shapes {
			if d.Shapes[i].ID == id {
				return &d.Shapes[i]
			}
		}
		t.Fatalf("missing shape %s", id)
		return nil
	}

	t.Run("distinct motion offset is not same box", func(t *testing.T) {
		d, g := compile(t, source, nil)
		oldShape := findShape(t, d, "old")
		freshShape := findShape(t, d.Steps[0], "fresh")
		oldShape.Pos, oldShape.Width, oldShape.Height = d2target.Point{X: 10, Y: 20}, 50, 40
		oldShape.MotionOffset = geo.NewPoint(0.25, 0)
		freshShape.Pos, freshShape.Width, freshShape.Height = d2target.Point{X: 10, Y: 20}, 50, 40
		freshShape.MotionOffset = nil
		got, err := Motion(t.Context(), d, g, 2000)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(got, func(x Diagnostic) bool { return x.Code == "replaced-id" }) {
			t.Fatalf("different rendered positions should not trigger replaced-id: %+v", got)
		}
	})

	t.Run("equivalent rendered position triggers replaced-id", func(t *testing.T) {
		d, g := compile(t, source, nil)
		oldShape := findShape(t, d, "old")
		freshShape := findShape(t, d.Steps[0], "fresh")
		oldShape.Pos, oldShape.Width, oldShape.Height = d2target.Point{X: 10, Y: 20}, 50, 40
		oldShape.MotionOffset = geo.NewPoint(0.5, 0)
		freshShape.Pos, freshShape.Width, freshShape.Height = d2target.Point{X: 11, Y: 20}, 50, 40
		freshShape.MotionOffset = geo.NewPoint(-0.5, 0)
		got, err := Motion(t.Context(), d, g, 2000)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(got, func(x Diagnostic) bool {
			return x.Code == "replaced-id" && x.Board == "steps.swap" && x.Object == "old"
		}) {
			t.Fatalf("equivalent rendered positions should trigger replaced-id: %+v", got)
		}
	})
}
