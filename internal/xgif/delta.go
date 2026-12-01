package xgif

import (
	"bytes"
	"context"
	"image"
)

// The overlay borrows and mutates the canvas's pixels and palette between
// frames. Snapshot one index per pixel and the emitted RGB values.
type opaqueGIFDeltas struct {
	prev  []byte
	rgb   [256]uint32
	patch image.Paletted
}

func (d *opaqueGIFDeltas) frame(ctx context.Context, frame *image.Paletted) (*image.Paletted, error) {
	bounds := frame.Bounds() // Normalized and validated by the caller.
	w, h := bounds.Dx(), bounds.Dy()
	first := d.prev == nil
	if first {
		d.prev = make([]byte, w*h)
	}
	var rgb [256]uint32
	for j, c := range frame.Palette {
		rgb[j] = gifRGB(c)
	}
	samePalette := rgb == d.rgb
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		if y%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		row := frame.Pix[y*frame.Stride : y*frame.Stride+w]
		prev := d.prev[y*w : (y+1)*w]
		if !first {
			if samePalette && bytes.Equal(prev, row) {
				continue
			}
			for x, index := range row {
				if d.rgb[prev[x]] != rgb[index] {
					minX, minY = min(minX, x), min(minY, y)
					maxX, maxY = max(maxX, x), max(maxY, y)
				}
			}
		}
		copy(prev, row)
	}
	d.rgb = rgb
	if first {
		return frame, nil
	}
	change := image.Rect(minX, minY, maxX+1, maxY+1)
	if maxX < 0 {
		// Retain the authored delay even when successive poses are identical.
		change = image.Rect(0, 0, 1, 1)
	}
	if change == bounds {
		return frame, nil
	}

	// Tiny updates may use only one color from a 256-entry board palette.
	// Pack only the entries used by the changed rectangle for its local table.
	size := change.Dx() * change.Dy()
	patch := &d.patch
	if cap(patch.Pix) < size {
		patch.Pix = make([]byte, size)
	}
	patch.Pix = patch.Pix[:size]
	patch.Rect, patch.Stride = change, change.Dx()
	patch.Palette = patch.Palette[:0]
	var used [256]bool
	var lookup [256]uint8
	for y := change.Min.Y; y < change.Max.Y; y++ {
		if y%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		row := frame.Pix[y*frame.Stride+change.Min.X : y*frame.Stride+change.Max.X]
		dst := patch.Pix[(y-change.Min.Y)*patch.Stride:]
		for x, index := range row {
			if !used[index] {
				used[index] = true
				lookup[index] = uint8(len(patch.Palette))
				patch.Palette = append(patch.Palette, frame.Palette[index])
			}
			dst[x] = lookup[index]
		}
	}
	return patch, nil
}
