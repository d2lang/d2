package d2animate

import (
	"bytes"
	"math"
	"regexp"
	"strconv"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestLayerZoomPlayback(t *testing.T) {
	root, child := d2target.NewDiagram(), d2target.NewDiagram()
	child.Name = "detail"
	root.Layers = []*d2target.Diagram{child}
	root.Shapes = []d2target.Shape{{ID: "gateway", Type: "rectangle", Link: "root.layers.detail", Width: 40, Height: 20}}
	frames, err := Timeline(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	svgs := [][]byte{[]byte(`<g><a href="root.layers.detail" xlink:href="root.layers.detail"><g class="Z2F0ZXdheQ=="><rect id="outer-artwork"/></g></a></g>`), []byte(`<g><rect id="inner-artwork"/></g>`)}
	for _, tc := range []struct {
		name       string
		duration   int
		total      string
		transition bool
	}{
		{"positive duration", 40, "200ms", true},
		{"motion extends outgoing slot", 200, "400ms", true},
		{"disabled motion", 0, "200ms", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{}, tc.duration)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(out, []byte(tc.total+" steps(1,end) infinite")) {
				t.Errorf("missing timeline duration %s", tc.total)
			}
			if !bytes.Contains(out, []byte(`href="#d2-layer-link-`)) {
				t.Fatal("missing manual link during timed playback")
			}
			if tc.duration == 0 {
				for _, forbidden := range []string{"@keyframes d2-click-", "@keyframes d2-hold-", "@keyframes d2-hide-", "<filter"} {
					if bytes.Contains(out, []byte(forbidden)) {
						t.Fatalf("zero-duration navigation emitted unused %q", forbidden)
					}
				}
			}
			if got := bytes.Contains(out, []byte("@media (prefers-reduced-motion:no-preference){@keyframes d2Transition-")); got != tc.transition {
				t.Errorf("linked layers have camera keyframes = %v", got)
			}
			for _, name := range []string{"outer-artwork", "inner-artwork"} {
				if n := bytes.Count(out, []byte(name)); n != 1 {
					t.Errorf("found %d copies of %s", n, name)
				}
			}
			if tc.duration == 40 {
				// Root holds until 60ms, moves in over 40ms, returns over
				// the final 40ms of the loop, and ends at identity.
				for _, pose := range []string{"30%{transform:matrix(1,0,0,1,0,0);opacity:1", "80%{transform:matrix(1,0,0,1,0,0);opacity:1", "100%{transform:matrix(1,0,0,1,0,0);opacity:1"} {
					if !bytes.Contains(out, []byte(pose)) {
						t.Errorf("missing %s", pose)
					}
				}
			}
		})
	}
	out, err := WrapTimeline(root, nil, frames, [][]byte{[]byte("<g/>"), svgs[1]}, d2svg.RenderOpts{}, 40)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("200ms steps(1,end) infinite")) || bytes.Contains(out, []byte("d2-layer-link-")) {
		t.Fatal("a raw fragment without a portal needs a complete tour and no synthetic click route")
	}
	if frames[0].DurationMS != 100 || frames[1].DurationMS != 100 {
		t.Fatal("composing the animation mutated the original timeline")
	}
}

func TestLayerStepTimelines(t *testing.T) {
	root, child, peer := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	outerStep, innerStep, sample := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	child.Name, peer.Name = "child", "peer"
	r := d2target.Shape{ID: "portal", Width: 10, Height: 10, Link: "root.layers.child"}
	c := d2target.Shape{ID: "back", Width: 10, Height: 10, Link: "root"}
	root.Shapes, child.Shapes = []d2target.Shape{r}, []d2target.Shape{c}
	outerStep.Shapes, innerStep.Shapes, sample.Shapes = []d2target.Shape{r}, []d2target.Shape{c}, []d2target.Shape{c}
	root.Layers = []*d2target.Diagram{child, peer}
	root.Steps = []*d2target.Diagram{outerStep}
	child.Steps = []*d2target.Diagram{innerStep}
	innerStep.TweenFrames, innerStep.TweenDurationMS = []*d2target.Diagram{sample}, 50
	frames, err := Timeline(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	nav := NewLayerNavigation(root, nil)
	links := layerLinks(nav, frames, 25)
	slots := layerSlots(nav, frames, links)
	// Root, child, its tween and step, unlinked peer, root step.
	for i, expected := range []struct {
		lane, start, total int
	}{
		{0, 0, 300}, {1, 0, 200}, {1, 100, 200}, {1, 150, 200}, {0, 100, 300}, {0, 200, 300},
	} {
		if got := slots[i]; got.id != expected.lane || got.startMS != expected.start || got.totalMS != expected.total {
			t.Errorf("frame %d: got %+v start %d, want %+v", i, *got.layerSequence, got.startMS, expected)
		}
	}
	if len(links) != 5 || links[len(links)-1].from != 5 || links[len(links)-1].to != 1 {
		t.Fatalf("expected portals in both layers' authored steps and sample, got %+v", links)
	}
}

// Check the emitted CSS on the 60 Hz display clock. Starting a board a
// fraction of a display tick late used to drop and repeat poses.
func TestSVGTweenPosesOnGlobalAndLayerClocks(t *testing.T) {
	root, child, step := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	root.Layers, child.Steps = []*d2target.Diagram{child}, []*d2target.Diagram{step}
	child.Name = "detail"
	root.Shapes = []d2target.Shape{{ID: "portal", Link: "root.layers.detail", Width: 10, Height: 10}}
	step.TweenDurationMS = 1000
	for range 60 {
		step.TweenFrames = append(step.TweenFrames, d2target.NewDiagram())
	}
	frames, err := Timeline(root, 1017)
	if err != nil {
		t.Fatal(err)
	}
	artwork := make([][]byte, len(frames))
	for i := range artwork {
		artwork[i] = []byte(`<g viewBox="0 0 10 10"/>`)
	}
	artwork[0] = []byte(`<g viewBox="0 0 10 10"><a href="root.layers.detail" xlink:href="root.layers.detail"><g class="cG9ydGFs"><rect/></g></a></g>`)
	svg, err := WrapTimeline(root, nil, frames, artwork, d2svg.RenderOpts{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, clock := range []struct {
		name             string
		startMS, totalMS int
	}{
		{"d2Transition", 2034, 3051}, {"d2LayerStep", 1017, 2034},
	} {
		rule := regexp.MustCompile(`@keyframes ` + clock.name + `-d2-[0-9]+-([0-9]+)\{0%\{[^}]+\}([0-9.]+)%\{opacity:1[^}]*\}([0-9.]+)%,100%`)
		seen := 0
		for _, m := range rule.FindAllStringSubmatch(string(svg), -1) {
			index, _ := strconv.Atoi(m[1])
			if !frames[index].TweenSample {
				continue
			}
			start, _ := strconv.ParseFloat(m[2], 64)
			end, _ := strconv.ParseFloat(m[3], 64)
			// Two exact boards precede these sixty tween poses.
			tick := (clock.startMS*60+999)/1000 + index - 2
			elapsed := 100 * (float64(tick) * 1000 / 60) / float64(clock.totalMS)
			if !(start <= elapsed && elapsed < end) {
				t.Fatalf("%s tick %d at %f%%: pose %d is only visible from %f%% to %f%%", clock.name, tick, elapsed, index-2, start, end)
			}
			// A display tick exactly at the tween boundary must also reveal it.
			aligned := 100 * (float64(clock.startMS) + float64(index-2)*1000/60) / float64(clock.totalMS)
			if !(start <= aligned && aligned < end) {
				t.Fatalf("%s pose %d switches after its display tick at %.12f%%", clock.name, index-2, aligned)
			}
			seen++
		}
		if seen != 60 {
			t.Fatalf("%s: found %d tween rules, want 60", clock.name, seen)
		}
	}
}

func TestLayerZoomPlaybackGuards(t *testing.T) {
	root, child, sample := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	child.Name = "child"
	root.Layers = []*d2target.Diagram{child}
	root.Shapes = []d2target.Shape{{ID: "portal", Width: 10, Height: 10, Link: "root.layers.child"}}
	child.TweenFrames = []*d2target.Diagram{sample}
	child.TweenDurationMS = 10
	frames, err := Timeline(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	nav := NewLayerNavigation(root, nil)
	zooms := playbackZooms(nav, frames)
	if len(zooms) != 1 || zooms[len(frames)-1][0].zoom.Inward {
		t.Fatalf("only the return from the authored endpoint should zoom, got %+v", zooms)
	}

	for _, check := range []struct {
		name     string
		frames   []Frame
		duration int
	}{
		{"missing diagram", []Frame{{Diagram: nil, DurationMS: 100}}, 10},
		{"invalid slot", []Frame{{Diagram: root, DurationMS: 0}, {Diagram: child, DurationMS: 100}}, 100},
		{"overflow", []Frame{{Diagram: root, DurationMS: math.MaxInt}, {Diagram: child, DurationMS: 1}}, 10},
		{"invalid duration", []Frame{{Diagram: root, DurationMS: 100}}, -1},
	} {
		t.Run(check.name, func(t *testing.T) {
			svgs := make([][]byte, len(check.frames))
			_, err := WrapTimeline(root, nil, check.frames, svgs, d2svg.RenderOpts{}, check.duration)
			if err == nil {
				t.Fatalf("expected timeline validation error, got %v", err)
			}
		})
	}
}

func TestTransitHoldsExistingWaypointFrames(t *testing.T) {
	portal := func(id, link string) d2target.Shape {
		return d2target.Shape{ID: id, Link: link, Width: 20, Height: 20}
	}
	a := &d2target.Diagram{Name: "a", Shapes: []d2target.Shape{portal("deep", "root.layers.a.layers.deep")}}
	deep, b := &d2target.Diagram{Name: "deep"}, &d2target.Diagram{Name: "b"}
	a.Layers = []*d2target.Diagram{deep}
	root := &d2target.Diagram{
		Layers: []*d2target.Diagram{a, b},
		Shapes: []d2target.Shape{portal("a", "root.layers.a"), portal("b", "root.layers.b")},
	}
	frames, err := Timeline(root, 1000)
	if err != nil {
		t.Fatal(err)
	}
	nav := NewLayerNavigation(root, nil)
	if routes := playbackZooms(nav, []Frame{frames[0], frames[2], frames[3]}); len(routes[0]) != 0 || len(routes[1]) != 0 {
		t.Fatal("a subset missing its intermediate board must cut")
	}
	svgs := [][]byte{[]byte(`<g><rect id="overview-art"/></g>`), []byte(`<g><rect id="a-art"/></g>`), []byte(`<g><rect id="deep-art"/></g>`), []byte(`<g><rect id="b-art"/></g>`)}
	for _, duration := range []int{300, 1} {
		out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{}, duration)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, []byte("4000ms steps(1,end) infinite")) || bytes.Count(out, []byte(`id="overview-art"`)) != 1 || bytes.Count(out, []byte(`id="a-art"`)) != 1 {
			t.Fatal("branch movement duplicated artwork or extended the tour")
		}
		if duration == 300 {
			// Three 100 ms legs and two 250 ms holds occupy 2200..3000 ms.
			for _, boundary := range []string{"57.5%", "63.75%", "66.25%", "72.5%"} {
				if !bytes.Contains(out, []byte(boundary+"{transform:matrix(1,0,0,1,0,0);opacity:1")) {
					t.Errorf("missing full intermediate artwork at the hold boundary %s", boundary)
				}
			}
		}
	}
	root.Connections = iconTestBoard(10).Connections
	short, err := SVGTimeline(root, nil, 300, 300)
	if err != nil {
		t.Fatal(err)
	}
	if schedule := short[0].Picture().Connections[0].IconSchedule; schedule == nil || schedule.FilmMS != 1700 {
		t.Fatalf("the SVG icon clock must include the extended slot, got %+v", schedule)
	}
	out, err := WrapTimeline(root, nil, short, svgs, d2svg.RenderOpts{}, 300)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("1700ms steps(1,end) infinite")) {
		t.Fatal("the three-leg transition must extend its 300 ms slot to 800 ms")
	}
}

func TestContinuousLayerPullbackSVG(t *testing.T) {
	root, worker, inbox := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	worker.Name, inbox.Name = "worker", "inbox"
	root.Layers, worker.Layers = []*d2target.Diagram{worker}, []*d2target.Diagram{inbox}
	root.Root.Fill, worker.Root.Fill = "#efe4d5", "#d1e0ca"
	root.Shapes = []d2target.Shape{{ID: "a", Width: 80, Height: 60, Link: "root.layers.worker"}}
	worker.Shapes = []d2target.Shape{{ID: "b", Width: 48, Height: 30, Link: "root.layers.worker.layers.inbox"}}
	inbox.Shapes = []d2target.Shape{{ID: "back", Width: 52, Height: 26, Link: "root"}}
	frames, err := Timeline(root, 1000)
	if err != nil {
		t.Fatal(err)
	}
	svgs := [][]byte{
		[]byte(`<g><a href="root.layers.worker" xlink:href="root.layers.worker"><g class="YQ=="><rect/></g></a></g>`),
		[]byte(`<g><a href="root.layers.worker.layers.inbox" xlink:href="root.layers.worker.layers.inbox"><g class="Yg=="><rect/></g></a></g>`),
		[]byte(`<g><a href="root" xlink:href="root"><g class="YmFjaw=="><rect/></g></a></g>`),
	}
	progress := true
	out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{AnimateProgress: &progress}, 300)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"3000ms steps(1,end) infinite",
		"90.833333333%{transform:matrix(1,0,0,1,0,0);opacity:0.55;filter:blur(1.2px);animation-timing-function:linear",
		"50%{transform:matrix(1,0,0,1,0,0);opacity:0.55;filter:blur(1.2px);animation-timing-function:linear",
		"33.333333333%{opacity:1;transform:none;pointer-events:inherit;--d2-link-visibility:initial;filter:none}",
		"var(--d2-click-time,550ms)",
		"--d2-click-time:0s;--d2-step-play:paused",
		"[class^=d2-matte-]{filter:none!important}",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("continuous pullback is missing %s", want)
		}
	}
}
