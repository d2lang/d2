package d2cli

import (
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"io"

	"github.com/d2lang/d2/internal/testutil"
)

// Old and new encoders both quantize each D2 picture to at most 256
// colors. Preserve paletted access for the export tests after compositing.
func decodeDisplayedGIF(r io.Reader) (*gif.GIF, error) {
	animation, err := gif.DecodeAll(r)
	if err != nil {
		return nil, err
	}
	err = testutil.DisplayGIF(animation, func(i int, canvas *image.NRGBA) error {
		if animation.Image[i].Rect == canvas.Rect {
			return nil
		}
		picture := image.NewPaletted(canvas.Rect, nil)
		indexes := map[color.NRGBA]byte{}
		for y := 0; y < canvas.Rect.Dy(); y++ {
			for x := 0; x < canvas.Rect.Dx(); x++ {
				c := canvas.NRGBAAt(x, y)
				n, ok := indexes[c]
				if !ok {
					if len(picture.Palette) == 256 {
						return fmt.Errorf("composited D2 GIF frame %d has over 256 colors", i)
					}
					n = byte(len(picture.Palette))
					indexes[c] = n
					picture.Palette = append(picture.Palette, c)
				}
				picture.Pix[y*picture.Stride+x] = n
			}
		}
		animation.Image[i] = picture
		return nil
	})
	return animation, err
}
