package xgif

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"reflect"
	"testing"

	"github.com/d2lang/d2/internal/testutil"
)

func TestOpaqueOverlayDeltasRetainPixelsAndTiming(t *testing.T) {
	palette := color.Palette{color.White, color.RGBA{R: 255, A: 255}, color.Black}
	source := image.NewPaletted(image.Rect(0, 0, 32, 20), palette)
	frames := []*image.Paletted{source, source, source, source}
	delays := []int{3, 1800, 0, 65535}
	want := gif.GIF{LoopCount: 0, Delay: delays, Config: image.Config{Width: 32, Height: 20}}
	// The callback edits the same canvas and palette on every frame.
	// Two pixels change, then their color changes without changing the indices.
	raw, err := AnimateTimedOpaquePalettedImagesWithOverlay(t.Context(), frames, 32, 20, nil, delays, 1<<20, func(_ context.Context, im *image.Paletted) error {
		switch len(want.Image) {
		case 1:
			im.SetColorIndex(5, 7, 1)
			im.SetColorIndex(6, 8, 1)
		case 2:
			im.Palette[1] = color.RGBA{B: 255, A: 255}
		}
		copyFrame := image.NewPaletted(im.Rect, append(color.Palette(nil), im.Palette...))
		copy(copyFrame.Pix, im.Pix)
		want.Image = append(want.Image, copyFrame)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var uncompressed bytes.Buffer
	if err := gif.EncodeAll(&uncompressed, &want); err != nil {
		t.Fatal(err)
	}
	if _, err := testutil.CompareGIF(uncompressed.Bytes(), raw, testutil.GIFCompareOptions{}); err != nil {
		t.Fatal(err)
	}
	decoded, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	patch := image.Rect(5, 7, 7, 9)
	for i, b := range []image.Rectangle{source.Rect, patch, patch, image.Rect(0, 0, 1, 1)} {
		if decoded.Image[i].Rect != b || decoded.Disposal[i] != gif.DisposalNone {
			t.Fatalf("frame %d bounds and disposal: %v/%d", i, decoded.Image[i].Rect, decoded.Disposal[i])
		}
	}
	if !reflect.DeepEqual(decoded.Delay, delays) {
		t.Fatalf("delays %v", decoded.Delay)
	}
}
