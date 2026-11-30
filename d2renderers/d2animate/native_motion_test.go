package d2animate

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/animation"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

func TestNativeMotionUsesOneShapeAndTheAuthoredClock(t *testing.T) {
	var frames []Frame
	var fragments [][]byte
	for i, x := range []int{0, 0, 0, 1, 1, 9} {
		board := d2target.NewDiagram()
		s := d2target.Shape{ID: "a", Pos: d2target.Point{X: x}}
		tx := ""
		if i == 1 || i == 2 {
			s.MotionOffset = geo.NewPoint(0, 0)
		}
		if i == 2 {
			s.MotionOffset.X = 0.5
			tx = ` transform="translate(0.5 0)"`
		}
		board.Shapes = []d2target.Shape{s}
		f := Frame{Diagram: board, DurationMS: 10, TweenSample: i == 1 || i == 2}
		if i == 2 {
			f.start = frameStart{fraction: time.Millisecond / 2}
		}
		frames = append(frames, f)
		fragments = append(fragments, []byte(fmt.Sprintf(`<g class="d2-test "><rect x="0" y="0"/><g class="YQ=="%s><g class="shape"><rect x="%d" y="0" width="10" height="5"/></g><text x="%d" y="3">A</text></g></g>`, tx, x, x+2)))
	}
	art, css, frameClock := nativeMotion(frames, fragments, "d2-test", 60)
	if frameClock || bytes.Count(art, []byte(`class="YQ=="`)) != 1 || bytes.Count(art, []byte(">A</text>")) != 1 {
		t.Fatalf("unexpected artwork %s", art)
	}
	for _, want := range []string{
		"16.666666667%{transform:translate(0px,0px)}",
		"34.166666667%{transform:translate(0.5px,0px)}",
		"50%{transform:translate(1px,0px);animation-timing-function:steps(1,end)}",
		"66.666666667%{transform:translate(1px,0px);animation-timing-function:steps(1,end)}",
		"@media(prefers-reduced-motion:reduce)",
	} {
		if !bytes.Contains(css, []byte(want)) {
			t.Errorf("missing %s in %s", want, css)
		}
	}
}

func TestNativeMotionKeepsLegacyPositionJumpsAndNamedPaint(t *testing.T) {
	var frames []Frame
	var fragments [][]byte
	for i, paint := range []string{"#000000", "#808080", "#ffffff"} {
		board := d2target.NewDiagram()
		board.Shapes = []d2target.Shape{{ID: "a", Pos: d2target.Point{X: i}}}
		frames = append(frames, Frame{Diagram: board, TweenSample: i < 2, DurationMS: 10})
		fragments = append(fragments, []byte(fmt.Sprintf(`<g class="d2-test"><g class="YQ==" style="opacity:0.%d"><rect x="%d" y="0" fill="%s" class="stroke-B1" stroke="#123456"/></g></g>`, i+1, i, paint)))
	}
	art, css, _ := nativeMotion(frames, fragments, "d2-test", 30)
	if art == nil {
		t.Fatal("expected native paint track")
	}
	for _, want := range []string{"0%{transform:translate(0px,0px);animation-timing-function:steps(1,end)}", "33.333333333%{opacity:0.2}", "33.333333333%{fill:#808080}"} {
		if !bytes.Contains(css, []byte(want)) {
			t.Errorf("missing %s in %s", want, css)
		}
	}
	if bytes.Contains(css, []byte("stroke:")) {
		t.Fatal("unexpected override of adaptive theme stroke")
	}
}

func TestNativeMotionIsolatesChangingArtworkAndResourceOrder(t *testing.T) {
	var frames []Frame
	for _, x := range []int{0, 1} {
		board := d2target.NewDiagram()
		board.Shapes = []d2target.Shape{{ID: "a", Pos: d2target.Point{X: x}, MotionOffset: geo.NewPoint(0, 0)}}
		frames = append(frames, Frame{Diagram: board, TweenSample: x == 0, DurationMS: 10})
	}
	frame := func(x int, before, after string) []byte {
		return []byte(fmt.Sprintf(`<g class="d2-test">%s<g class="YQ=="><rect x="%d" y="0" width="10" height="4"/></g>%s</g>`, before, x, after))
	}
	mask := `<mask id="d2-123"><rect x="0" y="0" fill="white"/></mask>`
	changing := `<g><path d="M0 0L10 0" mask="url(#d2-123)"/></g>`
	out, _, clock := nativeMotion(frames, [][]byte{frame(0, mask, changing), frame(1, mask, `<ellipse cx="3" cy="2"/>`)}, "d2-test", 20)
	if !clock || !bytes.Contains(out, []byte("d2Motion-")) || bytes.Count(out, []byte("d2Transition-")) != 2 {
		t.Fatalf("mixed scene %s", out)
	}
	for name, bad := range map[string][]byte{
		"duplicate resource moved across paint slots": frame(1, "", mask+changing),
		"local animation":      frame(1, "", `<rect><animate attributeName="x"/></rect>`),
		"nested SVG":           frame(1, "", `<svg><rect/></svg>`),
		"authored style":       frame(1, "", `<style>.shape{opacity:0}</style>`),
		"link":                 frame(1, "", `<a href="dest"><rect/></a>`),
		"unsupported geometry": []byte(strings.Replace(string(frame(1, mask, "")), `width="10"`, `width="11"`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			if out, _, _ := nativeMotion(frames, [][]byte{frame(0, mask, changing), bad}, "d2-test", 20); out != nil {
				t.Fatalf("expected original frame rendering, got %s", out)
			}
		})
	}
}

func TestNativeStrokeWidthKeepsFractionalInk(t *testing.T) {
	var frames []Frame
	var parts [][]byte
	for i, w := range []string{"1", "1.25", "1.5"} {
		board := d2target.NewDiagram()
		board.Shapes = []d2target.Shape{{ID: "s"}}
		frames = append(frames, Frame{Diagram: board, TweenSample: i != 2, DurationMS: 10})
		parts = append(parts, []byte(`<g class="d2-test"><g class="cw=="><rect x="0" y="0" style="stroke-width:`+w+`;stroke-dasharray:2 2"/></g></g>`))
	}
	out, css, clock := nativeMotion(frames, parts, "d2-test", 30)
	if clock || bytes.Count(out, []byte("<rect ")) != 1 || !bytes.Contains(css, []byte("stroke-width:1.25px")) || !bytes.Contains(out, []byte("stroke-dasharray:2 2")) {
		t.Fatalf("fractional stroke not preserved in native playback: %s %s", out, css)
	}
}

func TestNativeCubicTranslation(t *testing.T) {
	full := make([]float64, 61)
	for i := range full {
		full[i] = float64(i) / 60
	}
	for _, tc := range []struct {
		name                      string
		times                     []float64
		arrival                   int
		unverified, perturb, want bool
	}{
		{"full", full, 1000, false, false, true},
		{"projected", []float64{0, .25, .5, .75, 1}, 1000, false, false, true},
		{"nonuniform", []float64{0, .2, .5, .8, 1}, 1000, false, false, true},
		{"missing midpoint", []float64{0, .2, .4, .6, .8, 1}, 1000, false, false, false},
		{"missing first half", []float64{0, .5, .6, .8, 1}, 1000, false, false, false},
		{"short final period", full, 992, false, false, false},
		{"nonlinear deviation", full, 1000, false, true, false},
		{"unverified integer samples", full, 1000, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var frames []Frame
			var imgs [][]byte
			for i, f := range tc.times {
				u := animation.EaseInOut(f)
				x, y := -2-5*u, 3+9*u
				if tc.perturb && i == len(tc.times)/3 {
					y += .01
				}
				s := d2target.Shape{ID: "a", Pos: d2target.Point{X: int(math.Round(x)), Y: int(math.Round(y))}}
				if !tc.unverified && i < len(tc.times)-1 {
					s.MotionOffset = geo.NewPoint(x-float64(s.Pos.X), y-float64(s.Pos.Y))
				}
				board := d2target.NewDiagram()
				board.Shapes = []d2target.Shape{s}
				frame := Frame{Diagram: board}
				offset := ""
				if s.MotionOffset != nil {
					offset = ` transform="translate(` + svg.FormatFloat(s.MotionOffset.X) + " " + svg.FormatFloat(s.MotionOffset.Y) + `)"`
				}
				if i+1 < len(tc.times) {
					frame.TweenSample = true
					start := time.Duration(f * 1000 * float64(time.Millisecond))
					end := time.Duration(tc.times[i+1] * 1000 * float64(time.Millisecond))
					if i+2 == len(tc.times) {
						end = time.Duration(tc.arrival) * time.Millisecond
					}
					frame.DurationMS = int(end/time.Millisecond - start/time.Millisecond)
					frame.start = frameStart{fraction: start % time.Millisecond}
				} else {
					board.TweenDurationMS = 1000
					frame.DurationMS = 1100 - tc.arrival
				}
				frames = append(frames, frame)
				imgs = append(imgs, []byte(fmt.Sprintf(`<g class="d2-test"><g class="YQ=="%s><rect x="%d" y="%d" width="10" height="5"/></g></g>`, offset, s.Pos.X, s.Pos.Y)))
			}
			art, css, frameClock := nativeMotion(frames, imgs, "d2-test", 1100)
			if art == nil || frameClock {
				t.Fatalf("unexpected shape fallback")
			}
			first, _, _ := strings.Cut(string(css), "}@keyframes")
			in := strings.Count(first, "cubic-bezier(.3333333333,0,.6666666667,0)")
			out := strings.Count(first, "cubic-bezier(.3333333333,1,.6666666667,1)")
			if tc.want {
				if in != 1 || out != 1 || strings.Count(first, "transform:") != 4 ||
					!strings.Contains(first, "45.454545455%{transform:translate(-2.5px,4.5px)") ||
					!strings.Contains(first, "90.909090909%{transform:translate(-5px,9px);animation-timing-function:steps(1,end)") {
					t.Fatalf("expected exact cubic halves and arrival, got %s", first)
				}
			} else if in != 0 || out != 0 {
				t.Fatalf("unexpected inferred curve: %s", first)
			}
			if strings.Count(string(css), "cubic-bezier(") != in+out {
				t.Fatal("reduced-motion track contains easing")
			}
		})
	}
}

func TestNativeCubicSelectedPerObjectAndMove(t *testing.T) {
	var clock []motionTick
	var forward, backward []motionPose
	for move := range 2 {
		for j := 0; j <= 4; j++ {
			tm := float64(j) / 4
			x, y := animation.EaseInOut(tm), tm
			if move == 1 {
				x, y = 1-tm, 1-animation.EaseInOut(tm)
			}
			at := move*1250 + j*250
			tick := motionTick{at: float64(at), pct: percentage(100*float64(at)/2500, 9), tween: j < 4}
			if j == 4 {
				tick.incomingMS = 1000
			}
			clock = append(clock, tick)
			forward = append(forward, motionPose{x: x, continuous: j < 4})
			backward = append(backward, motionPose{y: y, continuous: j < 4})
		}
	}
	clock = append(clock, motionTick{at: 2500, pct: "100%"})
	for _, tc := range []struct {
		poses      []motionPose
		first, mid string
	}{
		{forward, "0%{transform:translate(0px,0px)", "20%{transform:translate(0.5px,0px)"},
		{backward, "50%{transform:translate(0px,1px)", "70%{transform:translate(0px,0.5px)"},
	} {
		var css bytes.Buffer
		if !writeNativeShape(&css, "track", clock, tc.poses, 2500) {
			t.Fatal("missing track")
		}
		for _, want := range []string{tc.first + ";animation-timing-function:cubic-bezier(.3333333333,0,.6666666667,0)", tc.mid + ";animation-timing-function:cubic-bezier(.3333333333,1,.6666666667,1)"} {
			if !strings.Contains(css.String(), want) {
				t.Errorf("missing %s in %s", want, css.String())
			}
		}
		if strings.Count(css.String(), "cubic-bezier(") != 2 {
			t.Errorf("unexpected extra eased segment: %s", css.String())
		}
	}
}

func TestNativeMotionKeepsPaintThatReturnsToItsStartingColor(t *testing.T) {
	const still = `<g class="YQ=="><rect x="0" y="0" fill="#000000"/></g>`
	const white = `<rect x="0" y="0" fill="#ffffff"/>`
	for _, tc := range []struct{ name, middle string }{
		{"return to start", `<g class="YQ==">` + white + `</g>`},
		{"nested copy of still artwork", `<g>` + still + `</g><g class="YQ==">` + white + `</g>`},
		{"encoded class and nested copy", `<g>` + still + `</g><g class="&#89;Q==">` + white + `</g>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board := d2target.NewDiagram()
			board.Shapes = []d2target.Shape{{ID: "a"}}
			var frames []Frame
			var parts [][]byte
			for i, artwork := range []string{still, still, tc.middle, still, still} {
				frames = append(frames, Frame{Diagram: board, TweenSample: i < 4, DurationMS: 10})
				parts = append(parts, []byte(`<g class="d2-test">`+artwork+`</g>`))
			}
			art, css, _ := nativeMotion(frames, parts, "d2-test", 50)
			if art == nil || !bytes.Contains(css, []byte("fill:#ffffff")) {
				t.Fatal("missing the intermediate paint between equal endpoint drawings")
			}
		})
	}
}

func TestNativeMotionDeduplicatesPerFrameMaskAndMarkerIDs(t *testing.T) {
	const edge = "KGEgLSZndDsgYilbMF0=" // (a -&gt; b)[0]
	var frames []Frame
	var parts [][]byte
	for i, fill := range []string{"#000000", "#808080", "#ffffff"} {
		board := d2target.NewDiagram()
		board.Shapes = []d2target.Shape{{ID: "a"}}
		frames = append(frames, Frame{Diagram: board, TweenSample: i < 2, DurationMS: 10})
		maskID := fmt.Sprintf("d2-%d", 1000+i)
		startID := fmt.Sprintf("mk-d2-%d-0", 1000+i)
		endID := fmt.Sprintf("mk-d2-%d-1", 1000+i)
		mask := fmt.Sprintf(`<mask id="%s" maskUnits="userSpaceOnUse"><rect fill="white" width="200" height="100"/><rect fill="rgba(0,0,0,0.75)" x="40" y="10" width="30" height="12"/></mask>`, maskID)
		// Bidirectional connection with two identical arrowheads per frame.
		conn := fmt.Sprintf(`<g class="%s"><marker id="%s"><path d="M0 0L10 5 0 10Z" fill="#000000"/></marker><marker id="%s"><path d="M0 0L10 5 0 10Z" fill="#000000"/></marker><path d="M0 0L100 0" marker-start="url(#%s)" marker-end="url(#%s)" mask="url(#%s)"/></g>`, edge, startID, endID, startID, endID, maskID)
		shape := fmt.Sprintf(`<g class="YQ=="><rect x="0" y="0" width="20" height="20" fill="%s"/></g>`, fill)
		parts = append(parts, []byte(`<g class="d2-test">`+mask+shape+conn+`</g>`))
	}
	art, css, frameClock := nativeMotion(frames, parts, "d2-test", 30)
	if art == nil || frameClock {
		t.Fatalf("expected single-copy native motion without frame clock, got clock=%v art=%s", frameClock, art)
	}
	if hasDuplicateXMLID(art) {
		t.Fatalf("duplicate XML ID in native motion output: %s", art)
	}
	if got := bytes.Count(art, []byte("<mask ")); got != 1 {
		t.Fatalf("expected 1 mask, got %d in %s", got, art)
	}
	if got := bytes.Count(art, []byte("<marker ")); got != 2 {
		t.Fatalf("expected 2 distinct markers, got %d in %s", got, art)
	}
	if bytes.Contains(css, []byte("d2Transition-")) {
		t.Fatalf("unexpected fallback frame-clock keyframes in %s", css)
	}
	if !bytes.Contains(css, []byte("fill:#808080")) {
		t.Fatalf("expected animated shape fill track in %s", css)
	}
}

func TestNativeMotionMixedFallbackAvoidsDuplicateCanonicalIDs(t *testing.T) {
	var frames []Frame
	var parts [][]byte
	for i := range 3 {
		board := d2target.NewDiagram()
		board.Shapes = []d2target.Shape{{ID: "a", Pos: d2target.Point{X: i * 10}, MotionOffset: geo.NewPoint(0, 0)}}
		frames = append(frames, Frame{Diagram: board, TweenSample: i < 2, DurationMS: 10})
		maskID := fmt.Sprintf("d2-%d", 3000+i)
		mask := fmt.Sprintf(`<mask id="%s"><rect fill="white" width="200" height="100"/><rect fill="rgba(0,0,0,0.75)" x="40" y="10" width="30" height="12"/></mask>`, maskID)
		changing := fmt.Sprintf(`<g><path d="M0 %dL100 0" mask="url(#%s)"/></g>`, i*5, maskID)
		shape := fmt.Sprintf(`<g class="YQ=="><rect x="%d" y="0" width="20" height="20"/></g>`, i*10)
		parts = append(parts, []byte(`<g class="d2-test">`+mask+shape+changing+`</g>`))
	}
	art, _, frameClock := nativeMotion(frames, parts, "d2-test", 30)
	if art == nil || !frameClock {
		t.Fatalf("expected mixed native motion with frame clock, got clock=%v art=%s", frameClock, art)
	}
	if hasDuplicateXMLID(art) {
		t.Fatalf("duplicate XML ID in mixed native motion output: %s", art)
	}
	if got := bytes.Count(art, []byte("<mask ")); got != 1 {
		t.Fatalf("expected 1 pooled mask, got %d in %s", got, art)
	}
}

func TestNativeCubicLargeDisplacementUniformTimeline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		duration int
		samples  int
		dx       float64
	}{
		{"300ms wide move", 300, 18, 1600},
		{"1000ms wide move", 1000, 60, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := d2target.NewDiagram()
			root.Shapes = []d2target.Shape{{ID: "a", Pos: d2target.Point{X: 0, Y: 0}}}
			step := d2target.NewDiagram()
			step.Shapes = []d2target.Shape{{ID: "a", Pos: d2target.Point{X: int(tc.dx), Y: 0}}}
			step.TweenDurationMS = tc.duration
			for i := range tc.samples {
				x := tc.dx * animation.EaseInOut(float64(i)/float64(tc.samples))
				rx := math.Round(x)
				s := d2target.Shape{ID: "a", Pos: d2target.Point{X: int(rx), Y: 0}}
				if i > 0 {
					s.MotionOffset = geo.NewPoint(x-rx, 0)
				}
				sample := d2target.NewDiagram()
				sample.Shapes = []d2target.Shape{s}
				step.TweenFrames = append(step.TweenFrames, sample)
			}
			root.Steps = []*d2target.Diagram{step}

			interval := tc.duration + 500
			frames, err := Timeline(root, interval)
			if err != nil {
				t.Fatal(err)
			}
			imgs := make([][]byte, len(frames))
			total := 0
			for i, f := range frames {
				total += f.DurationMS
				s := f.Diagram.Shapes[0]
				offset := ""
				if s.MotionOffset != nil {
					offset = ` transform="translate(` + svg.FormatFloat(s.MotionOffset.X) + " " + svg.FormatFloat(s.MotionOffset.Y) + `)"`
				}
				imgs[i] = []byte(fmt.Sprintf(`<g class="d2-test"><g class="YQ=="%s><rect x="%d" y="0" width="10" height="5"/></g></g>`, offset, s.Pos.X))
			}
			art, css, frameClock := nativeMotion(frames, imgs, "d2-test", total)
			if art == nil || frameClock {
				t.Fatalf("unexpected fallback: art=%v frameClock=%v", art != nil, frameClock)
			}
			first, _, _ := strings.Cut(string(css), "}@keyframes")
			in := strings.Count(first, "cubic-bezier(.3333333333,0,.6666666667,0)")
			out := strings.Count(first, "cubic-bezier(.3333333333,1,.6666666667,1)")
			if in != 1 || out != 1 || strings.Count(first, "transform:") != 5 {
				t.Fatalf("expected 2-half cubic compression for dx=%g over %dms, got %s", tc.dx, tc.duration, first)
			}
		})
	}
}
