package d2cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func renderVideoFrames(ctx context.Context, inputPath string, cacheImages bool, diagram *d2target.Diagram, opts d2svg.RenderOpts, intervalMS int, layers gifLayerOptions, duration time.Duration, forceAppendix bool, size videoSize, emit func(image.Image, int) error) error {
	p, err := planVideo(diagram, intervalMS, layers, duration)
	if err != nil {
		return err
	}
	work, err := p.work(ctx)
	if err != nil {
		return err
	}
	return p.renderFrames(ctx, work, inputPath, cacheImages, opts, forceAppendix, size, emit)
}

func TestVideoStaticHoldAndStablePlacement(t *testing.T) {
	// The additional box grows a related board to the left. Both the first
	// red box and the new padding column must stay in place across this cut.
	root, next := simpleRasterDiagramWithSize(11, 11), simpleRasterDiagramWithSize(11, 11)
	blue := next.Shapes[0]
	blue.ID, blue.Fill, blue.Pos.X = "other", "#0000ff", -22
	next.Shapes = append(next.Shapes, blue)
	next.LayoutContinuity = true
	root.Steps = []*d2target.Diagram{next}
	var red []image.Rectangle
	opts := d2svg.RenderOpts{Pad: new(int64)}
	err := renderVideoFrames(t.Context(), "-", false, root, opts, 60_000, gifLayerOptions{}, 0, false, videoSize{}, func(im image.Image, repeats int) error {
		if want := []int{3600, 3599, 1}; len(red) >= len(want) || repeats != want[len(red)] || im.Bounds().Dx()%2 != 0 || im.Bounds().Dy()%2 != 0 {
			t.Fatalf("frame repeated %d times with bounds %v", repeats, im.Bounds())
		}
		var box image.Rectangle
		for y := range im.Bounds().Dy() {
			for x := range im.Bounds().Dx() {
				c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
				if c.A != 255 {
					t.Fatalf("transparent output at (%d,%d)", x, y)
				}
				if c.R == 255 && c.G == 0 && c.B == 0 {
					box = box.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		red = append(red, box)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(red) != 3 || red[0].Empty() || red[0] != red[1] || red[1] != red[2] {
		t.Fatalf("expected stationary red box through the final tick, got %v", red)
	}
}

func TestVideoSingleBoardContinuousMotion(t *testing.T) {
	board := animatedConnectionRasterDiagram()
	opts := d2svg.RenderOpts{Pad: new(int64)}
	var first []byte
	moved := false
	var count int
	err := renderVideoFrames(t.Context(), "-", false, board, opts, 1, gifLayerOptions{}, 300*time.Millisecond, false, videoSize{}, func(im image.Image, repeats int) error {
		if repeats != 1 {
			t.Fatalf("animated frame repeated %d times", repeats)
		}
		var raw bytes.Buffer
		if err := writeVideoFrame(&raw, im); err != nil {
			t.Fatal(err)
		}
		pixels := raw.Bytes()
		if first == nil {
			first = bytes.Clone(pixels)
		} else if !bytes.Equal(pixels, first) {
			moved = true
		}
		count++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 18 || !moved {
		t.Fatalf("%d samples, motion = %t", count, moved)
	}
}

func TestVideoLayerCameraAndFinalHold(t *testing.T) {
	root, child := simpleRasterDiagramWithSize(21, 21), simpleRasterDiagramWithSize(51, 31)
	root.Shapes[0].Link = "root.layers.detail"
	child.Name, child.Shapes[0].Fill = "detail", "#0000ff"
	root.Layers = []*d2target.Diagram{child}
	opts := d2svg.RenderOpts{Pad: new(int64)}
	var count int
	var size image.Point
	err := renderVideoFrames(t.Context(), "-", false, root, opts, 200, gifLayerOptions{duration: 100}, 0, false, videoSize{}, func(im image.Image, repeats int) error {
		if count == 0 {
			size = im.Bounds().Size()
		}
		if im.Bounds().Size() != size {
			t.Fatalf("canvas jumps from %v to %v", size, im.Bounds())
		}
		count += repeats
		if count == 24 {
			c := color.NRGBAModel.Convert(im.At(size.X/2, size.Y/2)).(color.NRGBA)
			if repeats != 1 || c.B != 255 || c.R != 0 {
				t.Fatalf("final hold repeated %d times, center %v", repeats, c)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 24 {
		t.Fatalf("got %d frames", count)
	}
	p, err := planVideo(root, 200, gifLayerOptions{duration: 100}, 800*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, leg, _ := p.sample(23)
	if leg == nil || leg.Zoom.Inward {
		t.Fatalf("repeated clip lost its return zoom: %v", leg)
	}
}

func TestVideoLayerCameraHoldsAtWaypoints(t *testing.T) {
	root, left, leftDetail := simpleRasterDiagram(), simpleRasterDiagram(), simpleRasterDiagram()
	right, rightDetail := simpleRasterDiagram(), simpleRasterDiagram()
	left.Name, right.Name = "left", "right"
	leftDetail.Name, rightDetail.Name = "detail", "detail"
	root.Shapes[0].Link = "root.layers.left"
	portal := root.Shapes[0]
	portal.ID, portal.Link = "right", "root.layers.right"
	root.Shapes = append(root.Shapes, portal)
	left.Shapes[0].Link = "root.layers.left.layers.detail"
	right.Shapes[0].Link = "root.layers.right.layers.detail"
	root.Layers = []*d2target.Diagram{left, right}
	left.Layers = []*d2target.Diagram{leftDetail}
	right.Layers = []*d2target.Diagram{rightDetail}
	layers := gifLayerOptions{duration: 600}
	plan, err := planVideo(root, 300, layers, 0)
	if err != nil {
		t.Fatal(err)
	}
	if plan.period != 3200*time.Millisecond {
		t.Fatalf("one-pass playback period = %s, want 3.2s", plan.period)
	}
	for _, test := range []struct {
		at   time.Duration
		from *d2target.Diagram
		to   *d2target.Diagram
	}{
		{1450 * time.Millisecond, leftDetail, left},
		{1600 * time.Millisecond, leftDetail, left},
		{1900 * time.Millisecond, left, root},
		{2050 * time.Millisecond, left, root},
	} {
		_, local, _, leg, progress := plan.sample(videoFrameCount(test.at))
		if leg == nil || leg.From != test.from || leg.To != test.to || progress != 1 {
			t.Fatalf("at %s: leg %v progress %v, want completed outgoing leg and a stationary waypoint", test.at, leg, progress)
		}
		if test.from == left && local != 0 {
			t.Fatalf("revisited board's clock at %s = %s, want 0", test.at, local)
		}
	}
	_, _, _, leg, progress := plan.sample(videoFrameCount(1750 * time.Millisecond))
	if leg == nil || leg.From != left || leg.To != root || progress != .5 {
		t.Fatalf("between waypoint holds: leg %v progress %v, want the midpoint of left-to-root movement", leg, progress)
	}
	last, _, _, leg, _ := plan.sample(plan.frames - 1)
	if leg != nil || plan.segments[last].Diagram != rightDetail {
		t.Fatal("one-pass playback should finish on the last board")
	}

	layers.loop = true
	looped, err := planVideo(root, 300, layers, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, leg, _ = looped.sample(looped.frames - 1)
	if looped.duration != 3750*time.Millisecond || leg == nil || leg.To != root {
		t.Fatalf("a loop of %s ends on leg %v, want 3.75s and a return to the first board", looped.duration, leg)
	}
	layers.loop = false

	repeated, err := planVideo(root, 300, layers, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.period != 3750*time.Millisecond {
		t.Fatalf("repeat period = %s, want 3.75s", repeated.period)
	}
	_, _, _, leg, progress = repeated.sample(videoFrameCount(3300 * time.Millisecond))
	if leg == nil || leg.From != rightDetail || leg.To != right || progress <= .8 || progress >= 1 {
		t.Fatalf("before pullback waypoint: leg %v progress %v, want approaching intermediate board", leg, progress)
	}
	_, local, _, leg, progress := repeated.sample(videoFrameCount(3350 * time.Millisecond))
	if leg == nil || leg.From != right || leg.To != root || progress <= 0 || progress >= .2 || local != 0 {
		t.Fatalf("after pullback waypoint: leg %v progress %v clock %s, want continuing camera motion with resting intermediate artwork", leg, progress, local)
	}
}

func TestVideoClockRoundsOnceAndHonorsCaptions(t *testing.T) {
	root := simpleRasterDiagram()
	root.Root.Annotation = &d2target.Annotation{Label: "Give the replica time to catch up."}
	captionMS := root.ReadingMS()
	step := simpleRasterDiagram()
	root.Steps = []*d2target.Diagram{step}
	p, err := planVideo(root, 9, gifLayerOptions{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Duration(captionMS+9) * time.Millisecond; p.duration != want {
		t.Fatalf("duration %s, want %s", p.duration, want)
	}
	last, _, _, _, _ := p.sample(p.frames - 1)
	if p.segments[last].Diagram != step {
		t.Fatal("last frame missed the final board")
	}

	root.Root.Annotation = nil
	root.Steps = append(root.Steps, simpleRasterDiagram())
	p, err = planVideo(root, 39, gifLayerOptions{}, 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{0, 0, 0, 1, 1, 2, 2, 2, 0, 0, 1, 1, 2, 2, 2, 0, 0, 1} {
		got, _, _, _, _ := p.sample(i)
		if got != want {
			t.Fatalf("at frame %d got segment %d, want %d", i, got, want)
		}
	}
}

func TestVideoEveryTweenPoseAt60FPS(t *testing.T) {
	root, step := simpleRasterDiagram(), simpleRasterDiagram()
	root.Steps = []*d2target.Diagram{step}
	step.TweenDurationMS = 1000
	for range 60 {
		step.TweenFrames = append(step.TweenFrames, simpleRasterDiagram())
	}
	// 1017 ms offsets the transition from the video's clock by 1/3 ms.
	plan, err := planVideo(root, 1017, gifLayerOptions{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	first := videoFrameCount(1017 * time.Millisecond)
	for i, want := range step.TweenFrames {
		index, _, repeats, _, _ := plan.sample(first + i)
		if plan.segments[index].Diagram != want || repeats != 1 {
			t.Fatalf("tick %d: got segment %d held for %d ticks, want tween pose %d for one tick", first+i, index, repeats, i)
		}
	}
}

func TestVideoKeepsExplicitMillisecondBoundaries(t *testing.T) {
	root, step := simpleRasterDiagram(), simpleRasterDiagram()
	root.Steps = []*d2target.Diagram{step}
	step.TweenDurationMS = 50
	step.TweenFrames = []*d2target.Diagram{simpleRasterDiagram(), simpleRasterDiagram(), simpleRasterDiagram()}
	step.TweenFrameEndsMS = []int{16, 33, 50}
	plan, err := planVideo(root, 34, gifLayerOptions{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Tick 3 is exactly 50 ms: 16 ms after the tween started.
	segment, _, _, _, _ := plan.sample(3)
	if plan.segments[segment].Diagram != step.TweenFrames[1] {
		t.Fatal("video moved the explicit 16ms boundary")
	}
}

func TestVideoPropagatesConsumerError(t *testing.T) {
	stop := errors.New("consumer stopped")
	err := renderVideoFrames(t.Context(), "-", false, simpleRasterDiagram(), d2svg.RenderOpts{}, 1000, gifLayerOptions{}, 0, false, videoSize{}, func(image.Image, int) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("got %v", err)
	}
}

func TestVideoDenseTourBudgets(t *testing.T) {
	// Six incoming transitions contribute 600 native tween scenes, plus
	// seven endpoint boards. A shared SVG tests resolver reuse in both passes.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10" fill="#00ff00"/></svg>`))
	}))
	defer server.Close()
	asset, err := url.Parse(server.URL + "/icon.svg")
	if err != nil {
		t.Fatal(err)
	}
	root := rasterImageDiagram(asset)
	for range 6 {
		step := simpleRasterDiagram()
		step.TweenDurationMS = 4000
		for range 100 {
			step.TweenFrames = append(step.TweenFrames, simpleRasterDiagram())
		}
		root.Steps = append(root.Steps, step)
	}
	var frames, runs int
	err = renderVideoFrames(trustedAssetContext(), "-", false, root, d2svg.RenderOpts{Pad: new(int64)}, 18_000, gifLayerOptions{}, 120*time.Second, false, videoSize{}, func(im image.Image, n int) error {
		if frames == 0 {
			c := color.NRGBAModel.Convert(im.At(im.Bounds().Dx()/2, im.Bounds().Dy()/2)).(color.NRGBA)
			if c.G != 255 || c.R != 0 || c.B != 0 {
				t.Fatalf("first board lost its SVG: %v", c)
			}
		}
		frames += n
		runs++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || frames != 7200 || runs != 608 {
		t.Fatalf("got %d asset requests, %d frames in %d runs", requests.Load(), frames, runs)
	}
}

func TestVideoWorkUsesActualPaintsAndPreservesTrimFraming(t *testing.T) {
	root, next := simpleRasterDiagram(), simpleRasterDiagramWithSize(241, 151)
	root.Layers = []*d2target.Diagram{next}
	opts := d2svg.RenderOpts{Pad: new(int64)}
	var full image.Rectangle
	for _, duration := range []time.Duration{0, 100 * time.Millisecond} {
		calls := 0
		ctx := t.Context()
		plan, err := planVideo(root, 60_000, gifLayerOptions{}, duration)
		if err != nil {
			t.Fatal(err)
		}
		work, err := plan.work(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = renderVideoFrames(ctx, "-", false, root, opts, 60_000, gifLayerOptions{}, duration, false, videoSize{}, func(im image.Image, repeats int) error {
			calls++
			if duration == 0 {
				full = im.Bounds()
			} else if im.Bounds() != full {
				t.Fatalf("trimmed canvas %v, full canvas %v", im.Bounds(), full)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if work.builds != 2 || work.samples != calls || work.paints != calls-1 || videoWorkDivisor(work.paints) != 1 {
			t.Fatalf("unexpected work on %v clip: %+v for %d emitted runs", duration, work, calls)
		}
	}
	p, err := planVideo(animatedConnectionRasterDiagram(), 1000, gifLayerOptions{}, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	work, err := p.work(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if work.builds != 1 || work.paints != 7200 || videoWorkDivisor(work.paints) <= 1 {
		t.Fatalf("unbudgeted continuous motion: %+v", work)
	}
}

func TestVideoWorkOnlyCountsVisibleMotion(t *testing.T) {
	root := simpleRasterDiagram()
	root.Layers = []*d2target.Diagram{animatedConnectionRasterDiagram()}
	for _, tc := range []struct {
		duration time.Duration
		moving   bool
	}{
		{200 * time.Millisecond, false},
		{2 * time.Second, true},
	} {
		plan, err := planVideo(root, 1000, gifLayerOptions{}, tc.duration)
		if err != nil {
			t.Fatal(err)
		}
		work, err := plan.work(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if work.hasMotion != tc.moving {
			t.Fatalf("%s clip has motion = %t, want %t", tc.duration, work.hasMotion, tc.moving)
		}
	}
}

func TestVideoLong4KBudget(t *testing.T) {
	const duration = 30 * time.Minute
	uhd := image.Rect(0, 0, 3840, 2160)
	for _, tc := range []struct {
		diagram         *d2target.Diagram
		paints, samples int
		exceeds         bool
	}{
		{simpleRasterDiagram(), 1, 2, false},
		{animatedConnectionRasterDiagram(), 108_000, 108_000, true},
	} {
		p, err := planVideo(tc.diagram, 1000, gifLayerOptions{}, duration)
		if err != nil {
			t.Fatal(err)
		}
		work, err := p.work(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if work.paints != tc.paints || work.samples != tc.samples || (work.checkPixels(uhd) != nil) != tc.exceeds {
			t.Fatalf("unexpected 30-minute UHD work %+v, budget error %v", work, work.checkPixels(uhd))
		}
	}
}

func TestVideoCompactsDrainedIconStream(t *testing.T) {
	root, stop := animatedConnectionRasterDiagram(), animatedConnectionRasterDiagram()
	root.Steps = []*d2target.Diagram{stop}
	for _, b := range []*d2target.Diagram{root, stop} {
		b.Connections[0].Animated = false
	}
	root.Connections[0].IconAnimation = &d2target.ConnectionIconAnimation{Rate: new(10.)}
	stop.Connections[0].IconAnimation = &d2target.ConnectionIconAnimation{Rate: new(0.)}
	plan, err := planVideo(root, 30_000, gifLayerOptions{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{20 * time.Second, 30 * time.Second} {
		if _, _, repeats, _, _ := plan.sample(videoFrameCount(at)); repeats != 1 {
			t.Fatalf("at %s, holding %d frames while an icon is moving", at, repeats)
		}
	}
	// By 32s every carried icon has landed. The remaining 28s can be held.
	if _, _, repeats, _, _ := plan.sample(videoFrameCount(32 * time.Second)); repeats != 28*videoFPS {
		t.Fatalf("drained interval spans %d frames, want %d", repeats, 28*videoFPS)
	}
	stop.Connections[0].Animated = true
	plan, err = planVideo(root, 30_000, gifLayerOptions{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, repeats, _, _ := plan.sample(videoFrameCount(32 * time.Second)); repeats != 1 {
		t.Fatal("holding the drained stream stopped the animated wire")
	}
	legendWire := stop.Connections[0]
	legendWire.Label = "Traffic"
	stop.Connections[0].Animated = false
	stop.Legend = &d2target.Legend{Connections: []d2target.Connection{legendWire}}
	if rasterMovingUntil(stop) < time.Hour {
		t.Fatal("the legend's moving dashes should keep the hold animated")
	}
}

func TestVideoFinishesInFlightIcons(t *testing.T) {
	root, drain := animatedConnectionRasterDiagram(), animatedConnectionRasterDiagram()
	root.Steps = []*d2target.Diagram{drain}
	for _, board := range []*d2target.Diagram{root, drain} {
		c := &board.Connections[0]
		c.Animated, c.Stroke = false, "#ff0000"
	}
	root.Connections[0].IconAnimation = &d2target.ConnectionIconAnimation{Rate: new(.25)}
	drain.Connections[0].IconAnimation = &d2target.ConnectionIconAnimation{Rate: new(0.)}
	// The video records a finite 400ms excerpt from a four-second stream.
	// The first icon is still crossing when the second board stops launches.
	var centers []int
	opts := d2svg.RenderOpts{Pad: new(int64)}
	err := renderVideoFrames(t.Context(), "-", false, root, opts, 200, gifLayerOptions{}, 0, false, videoSize{}, func(frame image.Image, repeats int) error {
		center := redIconCenter(frame)
		for range repeats {
			centers = append(centers, center)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(centers) != 24 || centers[0] < 0 || centers[12] <= centers[10] || centers[14] <= centers[12] || centers[23] != -1 {
		t.Fatalf("expected the dot to travel across the stop boundary and land, got x centers %v", centers)
	}
}

func redIconCenter(frame image.Image) int {
	var sum, columns int
	for x := frame.Bounds().Min.X; x < frame.Bounds().Max.X; x++ {
		var red int
		for y := frame.Bounds().Min.Y; y < frame.Bounds().Max.Y; y++ {
			r, g, _, _ := frame.At(x, y).RGBA()
			if r > 0xe000 && g < 0x2000 {
				red++
			}
		}
		// The wire itself is only two pixels thick.
		if red >= 6 {
			sum += x
			columns++
		}
	}
	if columns == 0 {
		return -1
	}
	return sum / columns
}
