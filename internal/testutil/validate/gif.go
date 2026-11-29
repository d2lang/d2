package validate

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"

	// The public GIF and PPTX compatibility helpers historically register
	// all three raster formats with image.Decode.
	_ "image/jpeg"
	_ "image/png"
)

const infiniteLoop = 0

// GIF checks the frame count, loop behavior, dimensions, and interval
// of gifBytes against D2's expected GIF output.
func GIF(gifBytes []byte, nFrames int, intervalMS int) error {
	anim, err := gif.DecodeAll(bytes.NewBuffer(gifBytes))
	if err != nil {
		return err
	}

	if nFrames > 1 && anim.LoopCount != infiniteLoop {
		return fmt.Errorf("expected infinite loop, got=%d", anim.LoopCount)
	} else if nFrames == 1 && anim.LoopCount != -1 {
		return fmt.Errorf("wrong loop count for single frame gif, got=%d", anim.LoopCount)
	}

	if len(anim.Image) != nFrames {
		return fmt.Errorf("expected %d frames, got=%d", nFrames, len(anim.Image))
	}

	interval := intervalMS / 10
	canvas := image.Rect(0, 0, anim.Config.Width, anim.Config.Height)
	for i, frame := range anim.Image {
		if frame.Bounds().Empty() || !frame.Bounds().In(canvas) || (i == 0 && frame.Bounds() != canvas) {
			return fmt.Errorf("frame %d bounds %v do not cover a valid part of the logical GIF canvas %v", i, frame.Bounds(), canvas)
		}
		if anim.Delay[i] != interval {
			return fmt.Errorf("expected interval between frames to be %d, got=%d at frame=%d", interval, anim.Delay[i], i)
		}
	}

	return nil
}
