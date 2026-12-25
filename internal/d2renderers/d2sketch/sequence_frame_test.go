package d2sketch

import (
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
	rough "github.com/d2lang/rough-go"
)

// Both hand-drawn strokes of a sequence frame stop at its title, and the mask
// that does this leaves the rest of the outline whole.
func TestSequenceFrameMaskFitsSketchedOutline(t *testing.T) {
	for _, size := range [][2]int{{120, 80}, {199, 80}, {240, 4700}, {320, 80}, {520, 80}, {640, 80}, {1500, 80}} {
		for _, animated := range []bool{false, true} {
			s := d2target.BaseShape()
			s.SequenceRole, s.Width, s.Height, s.StrokeWidth, s.Animated = "group", size[0], size[1], 1, animated
			s.BorderRadius = d2target.SequenceFrameRadius
			s.Label, s.LabelWidth, s.LabelHeight = "Shipping", 60, 21
			s.LabelPosition = label.BorderTopCenter.String()
			backing, gap := s.SequenceFrameMask(true)
			crossings := 0
			var x0, y0 float64
			for _, set := range Rectangle(newGenerator(), float64(s.Width), float64(s.Height), s.BorderRadius, baseOptions(s.StrokeWidth)).Sets {
				for _, op := range set.Ops {
					d := op.Data
					if op.Op != rough.OpBCurveTo {
						x0, y0 = d[0], d[1]
						continue
					}
					for i := 0.; i <= 200; i++ {
						u := i / 200
						v := 1 - u
						x := v*v*v*x0 + 3*u*v*v*d[0] + 3*u*u*v*d[2] + u*u*u*d[4]
						y := v*v*v*y0 + 3*u*v*v*d[1] + 3*u*u*v*d[3] + u*u*u*d[5]
						r := s.StrokeWidth / 2
						if x-r < backing.TopLeft.X || x+r > backing.TopLeft.X+backing.Width || y-r < backing.TopLeft.Y || y+r > backing.TopLeft.Y+backing.Height {
							t.Fatalf("%v: the mask clips the outline at %.1f, %.1f", size, x, y)
						}
						if x > gap.TopLeft.X && x < gap.TopLeft.X+gap.Width && y < 40 {
							crossings++
							if y-r < gap.TopLeft.Y || y+r > gap.TopLeft.Y+gap.Height {
								t.Fatalf("%v, animated %v: a stroke crosses the title at y = %.1f", size, animated, y)
							}
						}
					}
					x0, y0 = d[4], d[5]
				}
			}
			if crossings == 0 {
				t.Fatalf("%v: found no stroke at the title", size)
			}
		}
	}
}
