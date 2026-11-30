package d2cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/d2/d2renderers/d2animate"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	d2color "github.com/d2lang/d2/internal/color"
	"github.com/d2lang/util-go/go2"
)

var testProgressInk = color.RGBA{R: 0x12, G: 0x9a, B: 0x4f, A: 255}

func progressRenderOpts() d2svg.RenderOpts {
	return d2svg.RenderOpts{
		Pad: new(int64), AnimateProgress: go2.Pointer(true),
		AnimateProgressColor: "#129a4f",
		ThemeOverrides:       &d2target.ThemeOverrides{B1: go2.Pointer("#129a4f")},
	}
}

func checkProgressStrip(t *testing.T, frame image.Image, extent, height int, centers ...int) {
	t.Helper()
	bounds := frame.Bounds()
	lineY := bounds.Max.Y - height
	footer := color.RGBAModel.Convert(frame.At(bounds.Min.X, lineY-1)).(color.RGBA)
	track := progressTrack(footer)
	var gaps []image.Rectangle
	for _, center := range centers {
		gaps = appendBoardGap(gaps, bounds, height, center)
	}
	for y := lineY - 1; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			want := footer
			if y >= lineY {
				want = track
				if x < bounds.Min.X+extent {
					want = testProgressInk
				}
				for _, gap := range gaps {
					if image.Pt(x, y).In(gap) {
						want = footer
					}
				}
			}
			if got := color.RGBAModel.Convert(frame.At(x, y)); got != want {
				t.Fatalf("pixel (%d,%d) on %v is %v, want %v for a %dx%d line with breaks at %v", x, y, bounds, got, want, extent, height, centers)
			}
		}
	}
}

func TestVideoProgressUsesOutputClockAndLetterbox(t *testing.T) {
	root := simpleRasterDiagram()
	root.Steps = []*d2target.Diagram{simpleRasterDiagram()}
	for _, duration := range []time.Duration{time.Millisecond, 200 * time.Millisecond, 20 * time.Second} {
		var tick, runs int
		total := videoFrameCount(duration)
		var centers []int
		for at := 460 * time.Millisecond; at < duration; at += 460 * time.Millisecond {
			if entry := videoFrameCount(at); entry < total {
				centers = append(centers, d2animate.ProgressTickX(int64(entry), int64(total), 48))
			}
		}
		err := renderVideoFrames(t.Context(), "-", false, root, progressRenderOpts(), 460, gifLayerOptions{}, duration, false, videoSize{48, 72}, func(im image.Image, repeats int) error {
			for range repeats {
				want := 48 * tick / total
				if tick == total-1 {
					want = 48
				}
				checkProgressStrip(t, im, want, 2, centers...)
				tick++
			}
			runs++
			return nil
		})
		if err != nil || tick != total {
			t.Fatalf("%s delivered %d/%d ticks: %v", duration, tick, total, err)
		}
		if duration == 20*time.Second && runs >= total/2 {
			t.Fatalf("long clip sent %d runs for %d ticks on a 48-pixel canvas", runs, total)
		}
	}
}

func TestVideoDefaultProgressFollowsCameraMatte(t *testing.T) {
	root, layer := simpleRasterDiagramWithSize(64, 64), simpleRasterDiagramWithSize(80, 80)
	root.Root.Fill, layer.Root.Fill = "transparent", "#101820"
	root.Shapes[0].Link = "root.layers.detail"
	layer.Name = "detail"
	root.Layers = []*d2target.Diagram{layer}
	opts := progressRenderOpts()
	opts.AnimateProgressColor = ""
	tick := 0
	var seenWhite, seenDark, seenFallback bool
	err := renderVideoFrames(t.Context(), "-", false, root, opts, 600, gifLayerOptions{duration: 400}, 0, false, videoSize{}, func(frame image.Image, repeats int) error {
		h := frame.Bounds().Dy()
		bg := color.RGBAModel.Convert(frame.At(0, h-7)).(color.RGBA)
		ink := color.RGBAModel.Convert(frame.At(0, h-1))
		want := d2color.InverseContrast(bg)
		if gap := color.RGBAModel.Convert(frame.At(frame.Bounds().Dx()/2, h-1)); gap != bg {
			t.Fatalf("tick %d: board break %v, want current footer %v", tick, gap, bg)
		}
		if tick < videoFrameCount(1200*time.Millisecond)-1 {
			if track := color.RGBAModel.Convert(frame.At(frame.Bounds().Dx()-1, h-1)); track != progressTrack(bg) {
				t.Fatalf("tick %d: unfilled track %v above %v", tick, track, bg)
			}
		}
		if tick == 0 {
			if ink != progressTrack(bg) {
				t.Fatalf("first picture track %v over %v", ink, bg)
			}
		} else if ink != want {
			t.Fatalf("at tick %d, ink %v over %v, want %v", tick, ink, bg, want)
		}
		seenWhite = seenWhite || bg == (color.RGBA{255, 255, 255, 255})
		seenDark = seenDark || bg == (color.RGBA{0x10, 0x18, 0x20, 255})
		seenFallback = seenFallback || want != (color.RGBA{255 - bg.R, 255 - bg.G, 255 - bg.B, 255})
		tick += repeats
		return nil
	})
	if err != nil || !seenWhite || !seenDark || !seenFallback {
		t.Fatalf("white=%t dark=%t intermediate contrast fallback=%t, error %v", seenWhite, seenDark, seenFallback, err)
	}
}

func TestVideoBoardGapsAcrossTweenAndClipBoundaries(t *testing.T) {
	root, next := simpleRasterDiagram(), simpleRasterDiagram()
	next.TweenDurationMS = 500
	next.TweenFrames = []*d2target.Diagram{simpleRasterDiagram(), simpleRasterDiagram()}
	next.TweenFrameEndsMS = []int{430, 500}
	root.Steps = []*d2target.Diagram{next}
	// Each output column represents 10ms. The second board includes its
	// incoming tween; its two sampled poses and exact endpoint are one slot.
	for _, tc := range []struct {
		duration time.Duration
		width    int
		centers  []int
	}{
		{0, 60, []int{10}},
		{100 * time.Millisecond, 10, nil},
		{700 * time.Millisecond, 70, []int{10, 60}},
		{900 * time.Millisecond, 90, []int{10, 60, 70}},
	} {
		plan, err := planVideo(root, 100, gifLayerOptions{}, tc.duration)
		if err != nil {
			t.Fatal(err)
		}
		canvas := image.Rect(0, 0, tc.width, 48)
		var want []image.Rectangle
		for _, center := range tc.centers {
			want = append(want, image.Rect(center-2, 46, center+2, 48))
		}
		if got := plan.progressGaps(canvas, 2); !slices.Equal(got, want) {
			t.Fatalf("duration %v: board gaps %v, want %v", tc.duration, got, want)
		}
	}
	soleBoard, err := planVideo(next, 100, gifLayerOptions{}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got := soleBoard.progressGaps(image.Rect(0, 0, 100, 48), 2); len(got) != 0 {
		t.Fatalf("repeating a single board with an incoming tween drew %v", got)
	}
}

func TestVideoBoardGapsMergeDenseRepeats(t *testing.T) {
	root := simpleRasterDiagram()
	root.Steps = []*d2target.Diagram{simpleRasterDiagram()}
	plan, err := planVideo(root, 1, gifLayerOptions{}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.progressGaps(image.Rect(0, 0, 32, 40), 2)
	want := []image.Rectangle{image.Rect(4, 38, 8, 40), image.Rect(12, 38, 16, 40), image.Rect(20, 38, 24, 40)}
	if !slices.Equal(got, want) {
		t.Fatalf("3.6 million board entries on a 32-pixel canvas drew %v, want %v", got, want)
	}
}

func TestVideoBoardGapsUseFirstDisplayedPose(t *testing.T) {
	root := simpleRasterDiagram()
	root.Steps = []*d2target.Diagram{simpleRasterDiagram()}
	for _, tc := range []struct {
		duration time.Duration
		frames   int
		entries  []int
	}{
		{255 * time.Millisecond, 16, []int{7, 13}}, // The 101ms and 202ms cuts first appear at 116.7ms and 216.7ms.
		{216 * time.Millisecond, 13, []int{7}},     // The last displayed picture is at 200ms, before the lap wraps.
	} {
		plan, err := planVideo(root, 101, gifLayerOptions{}, tc.duration)
		if err != nil {
			t.Fatal(err)
		}
		canvas := image.Rect(0, 0, 10*tc.frames, 48)
		var want []image.Rectangle
		for _, entry := range tc.entries {
			want = append(want, image.Rect(10*entry-2, 46, 10*entry+2, 48))
		}
		if got := plan.progressGaps(canvas, 2); !slices.Equal(got, want) {
			t.Fatalf("duration %v: displayed gaps %v, want %v", tc.duration, got, want)
		}
	}
	// For a one-pass export the renderer reserves the last frame for an
	// otherwise invisible final board. Its marker must use that picture too.
	root.TweenDurationMS = 101
	root.TweenFrames = []*d2target.Diagram{simpleRasterDiagram()}
	plan, err := planVideo(root, 1, gifLayerOptions{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.progressGaps(image.Rect(0, 0, 70, 48), 2)
	if !plan.finishOnLast || plan.frames != 7 || len(got) != 1 || got[0] != image.Rect(58, 46, 62, 48) {
		t.Fatalf("finishOnLast=%t, %d frames, ticks %v; want one tick on frame 6 of 7", plan.finishOnLast, plan.frames, got)
	}
}

func TestVideoProgressCancellationRestoresBorrowedCanvas(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	frame := image.NewRGBA(image.Rect(3, 7, 51, 11))
	for i := 3; i < len(frame.Pix); i += 4 {
		frame.Pix[i] = 255
	}
	original := bytes.Clone(frame.Pix)
	p := &videoProgressOverlay{ink: func(color.RGBA) color.RGBA { return testProgressInk }, steps: frame.Rect.Dx(), height: 2}
	p.gaps = appendBoardGap(nil, frame.Rect, 2, 24)
	calls := 0
	err := p.emit(ctx, frame, color.RGBA{A: 255}, 5, 50, 60, func(im image.Image, _ int) error {
		checkProgressStrip(t, im, 4, 2, 24)
		calls++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 || !bytes.Equal(original, frame.Pix) {
		t.Fatalf("cancelled overlay: calls %d, err %v, restored %t", calls, err, bytes.Equal(original, frame.Pix))
	}
}

func TestVideoProgressWithinCodedPixelBudget(t *testing.T) {
	const width, height, ticks = 3840, 2160, 1800
	maxSamples := int(videoMaxTotalPixels / (width * height))
	canvas := image.Rect(0, 0, width, height)
	for _, spare := range []int{0, 1, 20, width} {
		work := videoWork{samples: maxSamples - spare}
		steps := work.progressSteps(canvas)
		coded := 0
		for i := 0; i < ticks; {
			run := videoProgressRun(i, ticks, steps)
			if i != ticks-1 && i+run >= ticks || run < 1 {
				t.Fatalf("invalid run of %d from tick %d", run, i)
			}
			i += run
			coded++
		}
		if coded < 2 || coded > 2+spare {
			t.Fatalf("a final static hold with %d spare samples used %d samples", spare, coded)
		}
	}
}

func TestVideoProgressHeightUsesDeliverySize(t *testing.T) {
	for _, tc := range []struct {
		size videoSize
		want int
	}{{videoSize{250, 480}, 3}, {videoSize{1024, 600}, 6}} {
		err := renderVideoFrames(t.Context(), "-", false, simpleRasterDiagram(), progressRenderOpts(), 100, gifLayerOptions{}, time.Millisecond, false, tc.size, func(im image.Image, _ int) error {
			checkProgressStrip(t, im, im.Bounds().Dx(), tc.want)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestGIFProgressUsesEncodedDelaysOnMixedCanvases(t *testing.T) {
	single := simpleRasterDiagramWithSize(70, 10)
	single.Root.Annotation = &d2target.Annotation{Label: "Pause for this caption."}
	sparse := simpleRasterDiagramWithSize(70, 12)
	sparse.TweenDurationMS = 500
	sparse.TweenFrames = []*d2target.Diagram{simpleRasterDiagramWithSize(20, 40), simpleRasterDiagramWithSize(70, 20)}
	sparse.TweenFrameEndsMS = []int{430, 500}
	root := simpleRasterDiagramWithSize(20, 40)
	root.Steps = []*d2target.Diagram{sparse}
	for _, tc := range []struct {
		name                       string
		d                          *d2target.Diagram
		ms, durationCS, lineHeight int
	}{
		{"caption", single, 101, (single.ReadingMS() + 9) / 10, 2},
		{"sparse tween", root, 100, 60, 2},
		{"single frame", simpleRasterDiagram(), 1, 1, 2},
		{"one row", simpleRasterDiagramWithSize(10, 1), 1, 1, 1},
		{"short canvas", simpleRasterDiagramWithSize(10, 3), 100, 10, 2},
		{"medium portrait", simpleRasterDiagramWithSize(350, 600), 1, 1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, _, err := renderGIF(t.Context(), "-", false, tc.d, progressRenderOpts(), tc.ms, false, gifLayerOptions{})
			if err != nil {
				t.Fatal(err)
			}
			a, err := decodeDisplayedGIF(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "short canvas" && a.Config.Height != 13 {
				t.Fatalf("short GIF canvas is %d pixels high, want 13", a.Config.Height)
			}
			elapsed := 0
			for i, frame := range a.Image {
				want := frame.Rect.Dx() * elapsed / tc.durationCS
				if i == len(a.Image)-1 {
					want = frame.Rect.Dx()
				}
				var centers []int
				if tc.name == "sparse tween" {
					// The next board starts at 100ms, before its 500ms incoming tween.
					centers = []int{d2animate.ProgressTickX(10, 60, frame.Rect.Dx())}
				}
				checkProgressStrip(t, frame, want, tc.lineHeight, centers...)
				if tc.name == "sparse tween" && a.Delay[i] > 6 {
					t.Fatalf("progress froze for %dcs inside a sparse pose", a.Delay[i])
				}
				elapsed += a.Delay[i]
			}
			if elapsed != tc.durationCS {
				t.Fatalf("GIF plays for %dcs, want %dcs", elapsed, tc.durationCS)
			}
		})
	}
}

func TestGIFProgressSpendsOnlySpareFrameAndPixelBudget(t *testing.T) {
	a := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Black})
	b := image.NewPaletted(a.Rect, color.Palette{color.White})
	for _, tc := range []struct {
		name                       string
		side, footer, limit, spare int
	}{
		{"frame limit", 8, 0, gifMaxFrames, 2},
		{"normalized pixel limit with footer", 512, 13, int(gifMaxNormalizedPixels / (512 * 525)), 2},
		{"no spare slots", 8, 0, gifMaxFrames, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := tc.limit - tc.spare
			poses := make([]*image.Paletted, n)
			s := gifRenderSummary{maxWidth: tc.side, maxHeight: tc.side, footerHeight: tc.footer, totalFrames: n, delays: make([]int, n), offsets: make([]image.Point, n)}
			for i := range poses {
				poses[i] = a
				s.delays[i] = 3
			}
			poses[n-1], s.delays[n-1], s.offsets[n-1] = b, 300, image.Pt(2, 3)
			frames, err := s.splitProgressHolds(t.Context(), poses)
			if err != nil {
				t.Fatal(err)
			}
			if len(frames) != tc.limit || len(s.delays) != tc.limit || len(s.offsets) != tc.limit || s.totalFrames != tc.limit {
				t.Fatalf("expanded schedule has %d pictures, %d delays and %d offsets; want %d", len(frames), len(s.delays), len(s.offsets), tc.limit)
			}
			total := 0
			for i, frame := range frames {
				if i < n-1 {
					if frame != a || s.delays[i] != 3 || s.offsets[i] != (image.Point{}) {
						t.Fatal("changed an authored picture before the hold")
					}
				} else {
					if frame != b || s.offsets[i] != image.Pt(2, 3) {
						t.Fatal("lost the held picture or its placement")
					}
					total += s.delays[i]
				}
			}
			if total != 300 {
				t.Fatalf("hold duration %dcs, want 300cs", total)
			}
		})
	}
}

func TestGIFProgressColorIndependentOfBoardPalette(t *testing.T) {
	board := simpleRasterDiagramWithSize(48, 48)
	board.Shapes[0].Fill = "B1"
	opts := progressRenderOpts()
	opts.AnimateProgressColor = "lime"
	for _, enabled := range []bool{false, true} {
		opts.AnimateProgress = &enabled
		data, _, err := renderGIF(t.Context(), "-", false, board, opts, 100, false, gifLayerOptions{})
		if err != nil {
			t.Fatal(err)
		}
		animation, err := decodeDisplayedGIF(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		last := animation.Image[len(animation.Image)-1]
		if got := color.RGBAModel.Convert(last.At(24, 24)); got != testProgressInk {
			t.Fatalf("progress %t changed the board's B1 fill to %v", enabled, got)
		}
		want := testProgressInk
		if enabled {
			first := animation.Image[0]
			if got := color.RGBAModel.Convert(first.At(24, first.Rect.Max.Y-1)); got != (color.RGBA{194, 194, 194, 255}) {
				t.Fatalf("custom lime fill changed the unfilled track to %v, want #C2C2C2", got)
			}
			want = color.RGBA{G: 255, A: 255}
		}
		if got := color.RGBAModel.Convert(last.At(24, last.Rect.Max.Y-1)); got != want {
			t.Fatalf("progress %t drew %v at the bottom, want %v", enabled, got, want)
		}
	}
}

func TestGIFProgressFooterPreservesBoardPlacementAndMatte(t *testing.T) {
	for _, multi := range []bool{false, true} {
		root := simpleRasterDiagramWithSize(250, 249)
		root.Root.Fill = "N1"
		opts := progressRenderOpts()
		opts.ThemeOverrides.N1 = go2.Pointer("#102030")
		if multi {
			small := simpleRasterDiagramWithSize(60, 100)
			small.Root.Fill = "#231f40"
			root.Layers = []*d2target.Diagram{small}
		}
		render := func(enabled bool) *gif.GIF {
			opts.AnimateProgress = &enabled
			data, _, err := renderGIF(t.Context(), "-", false, root, opts, 100, false, gifLayerOptions{})
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeDisplayedGIF(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			return decoded
		}
		original, padded := render(false), render(true)
		// The short side of the original canvas rounds to two pixels. The
		// footer itself would put the canvas over the three-pixel threshold.
		if padded.Config.Width != original.Config.Width || padded.Config.Height != original.Config.Height+8+2 {
			t.Fatalf("multi=%t: changed playback or canvas: %v/%v vs %v/%v", multi, original.Config, original.Delay, padded.Config, padded.Delay)
		}
		// Compare the pictures at their playback times: the progress strip
		// splits a static board's single delay into several visible updates.
		at := 0
		for i, frame := range padded.Image {
			board := at / 10 // Each authored board holds for 100ms.
			end := at + padded.Delay[i]
			if board >= len(original.Image) || original.Delay[board] != 10 || end > (board+1)*10 {
				t.Fatalf("multi=%t: frame %d crossed the board boundary: %d..%dcs", multi, i, at, end)
			}
			at = end
			red := color.RGBA{255, 0, 0, 255}
			bg := color.RGBA{0x10, 0x20, 0x30, 255}
			if multi && board != 0 {
				bg = color.RGBA{0x23, 0x1f, 0x40, 255}
			}
			if multi && color.RGBAModel.Convert(frame.At(frame.Rect.Dx()/2, frame.Rect.Max.Y-1)) != bg {
				t.Fatal("board break did not expose the current footer")
			}
			for y := 0; y < original.Config.Height+8; y++ {
				for x := 0; x < frame.Rect.Dx(); x++ {
					want := bg
					if y < original.Config.Height && color.RGBAModel.Convert(original.Image[board].At(x, y)) == red {
						want = red
					}
					if got := color.RGBAModel.Convert(frame.At(x, y)); got != want {
						t.Fatalf("multi=%t frame %d pixel (%d,%d) = %v, want %v", multi, i, x, y, got, want)
					}
				}
			}
		}
		if at != 10*len(original.Image) {
			t.Fatalf("multi=%t: timed footer plays for %dcs", multi, at)
		}
	}
}

func TestGIFProgressFooterBlendsLinkedLayerMattes(t *testing.T) {
	const source = `vars.d2-config: {animate-interval: 600ms; animate-duration: 400ms; pad: 4}
style.fill: "#102030"
portal: A {link: layers.inner}
layers: {inner: {style.fill: "#304050"; b}}`
	data, err := imageCLI(t, t.TempDir(), source, "--stdout-format=gif", "-")
	if err != nil {
		t.Fatal(err)
	}
	clip, err := decodeDisplayedGIF(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	from, to := color.RGBA{0x10, 0x20, 0x30, 255}, color.RGBA{0x30, 0x40, 0x50, 255}
	var atStart, atEnd, blended bool
	for i, im := range clip.Image {
		got := color.RGBAModel.Convert(im.At(0, im.Rect.Max.Y-7)).(color.RGBA)
		if gap := color.RGBAModel.Convert(im.At(im.Rect.Dx()/2, im.Rect.Max.Y-1)); gap != got {
			t.Fatalf("GIF frame %d has board break %v over %v", i, gap, got)
		}
		if i < len(clip.Image)-1 {
			if track := color.RGBAModel.Convert(im.At(im.Rect.Dx()-1, im.Rect.Max.Y-1)); track != progressTrack(got) {
				t.Fatalf("GIF frame %d has unfilled track %v above %v", i, track, got)
			}
		}
		if i > 0 {
			want := color.RGBA{255 - got.R, 255 - got.G, 255 - got.B, 255}
			if ink := color.RGBAModel.Convert(im.At(0, im.Rect.Max.Y-1)); ink != want {
				t.Fatalf("GIF frame %d has progress %v over %v, want %v", i, ink, got, want)
			}
		}
		if got.G != got.R+16 || got.B != got.R+32 || got.R < from.R || got.R > to.R {
			t.Fatalf("unexpected footer matte %v", got)
		}
		switch got {
		case from:
			atStart = true
		case to:
			atEnd = true
		default:
			blended = true
		}
	}
	if !atStart || !atEnd || !blended {
		t.Fatalf("missing linked-layer matte: start=%v end=%v blended=%v", atStart, atEnd, blended)
	}
}

func TestGIFProgressFooterRespectsHeightLimit(t *testing.T) {
	_, _, err := renderGIF(t.Context(), "-", false, simpleRasterDiagramWithSize(8, rasterMaxDimension-8), progressRenderOpts(), 1, false, gifLayerOptions{})
	if err == nil || !strings.Contains(err.Error(), "height limit") {
		t.Fatalf("expected height limit error for padded GIF, got %v", err)
	}
}

func TestGIFProgressPreservesCaptionReadingTime(t *testing.T) {
	board := simpleRasterDiagram()
	board.Root.Annotation = &d2target.Annotation{Label: "Pause for this caption."}
	opts := progressRenderOpts()
	for _, enabled := range []bool{false, true} {
		opts.AnimateProgress = &enabled
		data, _, err := renderGIF(t.Context(), "-", false, board, opts, 101, false, gifLayerOptions{})
		if err != nil {
			t.Fatal(err)
		}
		animation, err := decodeDisplayedGIF(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for _, delay := range animation.Delay {
			total += delay
		}
		if want := (board.ReadingMS() + 9) / 10; total != want {
			t.Fatalf("progress %t: caption plays for %dcs, want %dcs", enabled, total, want)
		}
		if enabled == (len(animation.Delay) == 1) {
			t.Fatalf("progress %t: caption used %d pictures", enabled, len(animation.Delay))
		}
	}
}

func TestGIFProgressIntervalDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		args, env    []string
		want         bool
	}{
		{name: "implicit interval"},
		{name: "authored interval", config: "animate-interval: 100ms", want: true},
		{name: "environment interval", env: []string{"D2_ANIMATE_INTERVAL=100"}, want: true},
		{name: "CLI interval", args: []string{"--animate-interval=100"}, want: true},
		{name: "zero override", config: "animate-interval: 100ms", args: []string{"--animate-interval=0"}},
		{name: "disabled over source interval", config: "animate-interval: 100ms; animate-progress: false"},
		{name: "enabled without an interval", args: []string{"--animate-progress"}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const swatch = `
swatch: "" {width: 48; height: 48; style: {fill: white; stroke-width: 0}}`
			source := "vars.d2-config: {pad: 0; animate-progress-color: lime; " + tc.config + "}" + swatch
			data, err := imageCLIWithEnv(t, t.TempDir(), source, tc.env, append(tc.args, "--stdout-format=gif", "-")...)
			if err != nil {
				t.Fatal(err)
			}
			animation, err := decodeDisplayedGIF(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			final := animation.Image[len(animation.Image)-1]
			got := color.RGBAModel.Convert(final.At(final.Rect.Dx()/2, final.Rect.Max.Y-2))
			want := color.RGBAModel.Convert(color.White)
			if tc.want {
				want = color.RGBA{G: 255, A: 255}
			}
			if got != want {
				t.Errorf("final bar pixel = %v, want %v", got, want)
			}
		})
	}
}

func TestGIFProgressReservesAccentOnFullGrayscalePalette(t *testing.T) {
	palette := make(color.Palette, 256)
	for i := range palette {
		palette[i] = color.Gray{Y: uint8(i)}
	}
	palette[194] = palette[193] // Neither the neutral track nor the custom fill is in the palette.
	im := image.NewPaletted(image.Rect(0, 0, 256, 7), palette)
	for i := range im.Pix {
		im.Pix[i] = uint8(i)
	}
	p := gifProgressOverlay{ink: func(color.RGBA) color.RGBA { return testProgressInk }}
	white := color.RGBA{255, 255, 255, 255}
	matte := rasterMattes{board: white, footer: white}
	p.start(gifRenderSummary{maxWidth: 256, maxHeight: 7, footerHeight: 10, delays: []int{3, 3, 3}, mattes: []rasterMattes{matte, matte, matte}}, nil)
	im = p.extendSingleBoard(im)
	for _, width := range []int{0, 85, 256} {
		if err := p.paint(t.Context(), im); err != nil {
			t.Fatal(err)
		}
		checkProgressStrip(t, im, width, 2)
	}
	if got := color.RGBAModel.Convert(im.At(255, 0)); got != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("white canvas slot changed to %v", got)
	}
}

func TestGIFGlobalPaletteReservesOnlyUnusedInk(t *testing.T) {
	for _, unused := range []bool{false, true} {
		palette := make(color.Palette, 256)
		for i := range palette {
			palette[i] = color.Gray{Y: uint8(i)}
		}
		source := image.NewPaletted(image.Rect(0, 0, 256, 1), palette)
		for i := range source.Pix {
			source.Pix[i] = uint8(i)
		}
		if unused {
			source.Pix[12] = 13
		}
		white := color.RGBA{255, 255, 255, 255}
		matte := rasterMattes{board: white, footer: white}
		p := gifProgressOverlay{ink: func(color.RGBA) color.RGBA { return testProgressInk }}
		p.start(gifRenderSummary{maxWidth: 256, maxHeight: 1, footerHeight: 9, delays: []int{10, 10}, mattes: []rasterMattes{matte, matte}}, nil)
		frame := p.extendSingleBoard(source)
		if err := p.paint(t.Context(), frame); err != nil {
			t.Fatal(err)
		}
		for x, original := range source.Pix {
			if got := color.GrayModel.Convert(frame.At(x, 0)); got != (color.Gray{Y: original}) {
				t.Fatalf("first picture changed artwork at %d from gray %d to %v", x, original, got)
			}
		}
		if reserved := frame.Palette.Index(testProgressInk); (frame.Palette[reserved] == testProgressInk) != unused {
			t.Fatalf("global palette should reserve the fill exactly when an unused slot exists (unused=%t)", unused)
		}
		initial := slices.Clone(frame.Palette)
		if err := p.paint(t.Context(), frame); err != nil {
			t.Fatal(err)
		}
		if unused && !slices.Equal(initial, frame.Palette) {
			t.Fatal("visible fill forced the held picture to emit a local palette")
		}
	}
}
