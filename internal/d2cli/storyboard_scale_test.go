package d2cli

import (
	"image"
	"image/draw"
	"math/rand"
	"testing"

	xdraw "golang.org/x/image/draw"
)

// The local scaler must give exactly the pixels of the package it replaces.
func TestStoryboardTileScalesLikeXImage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for n := range 3000 {
		at := image.Pt(r.Intn(9)-4, r.Intn(9)-4)
		box := image.Rectangle{Min: at, Max: at.Add(image.Pt(1+r.Intn(40), 1+r.Intn(40)))}
		pix := make([]byte, 4*box.Dx()*box.Dy())
		for i := range pix {
			pix[i] = byte(r.Intn(256))
			if n%3 == 0 && i%4 == 3 {
				pix[i] = 255
			}
		}
		var src image.RGBA64Image = &image.NRGBA{Pix: pix, Stride: 4 * box.Dx(), Rect: box}
		if n%2 == 0 {
			for i := 0; i < len(pix); i += 4 { // valid premultiplied pixels
				for c := range 3 {
					pix[i+c] = min(pix[i+c], pix[i+3])
				}
			}
			src = &image.RGBA{Pix: pix, Stride: 4 * box.Dx(), Rect: box}
		}
		want := image.NewNRGBA(image.Rect(0, 0, 50, 50))
		draw.Draw(want, want.Rect, image.White, image.Point{}, draw.Src)
		got := image.NewNRGBA(want.Rect)
		copy(got.Pix, want.Pix)
		x, y := r.Intn(60)-5, r.Intn(60)-5
		dest := image.Rect(x, y, x+1+r.Intn(60), y+1+r.Intn(60))
		if n%10 == 0 {
			dest.Max = dest.Min.Add(box.Size())
		}
		xdraw.ApproxBiLinear.Scale(want, dest, src, src.Bounds(), draw.Src, nil)
		scaleStoryboardTile(got, dest, src)
		if string(got.Pix) != string(want.Pix) {
			t.Fatalf("case %d: %T %v to %v differs", n, src, box, dest)
		}
	}
}
