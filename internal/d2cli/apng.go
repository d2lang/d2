package d2cli

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xapng"
)

const (
	// Lossless full-color frames can be larger than paletted GIF frames.
	apngMaxEncodedBytes int64 = 256 * 1024 * 1024
	// Delays count 1/3000s ticks, which divide both the 60fps sampling clock
	// and the millisecond loop periods derived from the diagram.
	apngTickRate       = 3000
	apngTicksPerSample = apngTickRate / videoFPS
)

// renderAPNG samples playback on the video clock and encodes every frame
// losslessly. Unlike MP4 and WebM it needs no external encoder.
func renderAPNG(ctx context.Context, inputPath string, cacheImages bool, diagram *d2target.Diagram, opts d2svg.RenderOpts, intervalMS int, forceAppendix bool, video videoOptions, wantPreview bool, layers gifLayerOptions) (encoded, previewSVG []byte, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if intervalMS == 0 {
		intervalMS, err = automaticAPNGIntervalMS(ctx, diagram)
		if err != nil {
			return nil, nil, err
		}
	}
	layers.loop = true
	plan, err := planVideo(diagram, intervalMS, layers, video.duration)
	if err != nil {
		return nil, nil, err
	}
	work, err := plan.work(ctx)
	if err != nil {
		return nil, nil, err
	}
	// The last 60 Hz sample may be partial. Bound the hold before the
	// encoder splits it across 16-bit APNG delays, including the case
	// where the rounded-up sample alone would require a second delay.
	remaining := max(1, int((plan.duration*apngTickRate+time.Second/2)/time.Second))
	var encoder *xapng.Encoder
	emit := func(frame image.Image, ticks int) error {
		if encoder == nil {
			b := frame.Bounds()
			encoder, err = xapng.NewEncoder(ctx, b.Dx(), b.Dy(), apngTickRate, apngMaxEncodedBytes)
			if err != nil {
				return err
			}
		}
		if remaining == 0 {
			return nil
		}
		delay := min(remaining, ticks*apngTicksPerSample)
		// Browsers display a frame of 10ms or less for 100ms. Show this one
		// through the end of the loop instead of leaving such a remainder,
		// unless the remainder is the only picture of the last board.
		if remaining-delay <= apngTickRate/100 && !plan.finishOnLast {
			delay = remaining
		}
		remaining -= delay
		return encoder.WriteFrame(frame, delay)
	}
	if wantPreview {
		emit = withVideoWatchPreview(ctx, opts.Scale, plan.previewFill(opts), &previewSVG, emit)
	}
	if err := plan.renderFrames(ctx, work, inputPath, cacheImages, opts, forceAppendix, video.size, emit); err != nil {
		return nil, nil, err
	}
	if encoder == nil {
		return nil, nil, fmt.Errorf("APNG animation has no frames")
	}
	encoded, err = encoder.Finish()
	if err != nil {
		return nil, nil, err
	}
	return encoded, previewSVG, nil
}

// A single still or steadily animated board loops seamlessly on the same
// clock as a GIF. Board sequences hold each board for the default interval.
func automaticAPNGIntervalMS(ctx context.Context, diagram *d2target.Diagram) (int, error) {
	boards, err := collectGIFBoards(ctx, diagram, gifMaxFrames)
	if err != nil {
		return 0, err
	}
	if len(boards) == 1 && len(boards[0].TweenFrames) == 0 {
		return automaticGIFLoopMS(boards[0])
	}
	return defaultGIFBoardMS, nil
}
