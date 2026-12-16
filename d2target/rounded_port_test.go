package d2target

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestPillMarkerContact(t *testing.T) {
	// A vertical lane one pixel from the outside of a pill. The near
	// flank of a triangle and the near corner of a box reach the border
	// before the middle of the marker does.
	b := geo.NewBox(geo.NewPoint(0, 0), 84, 120)
	const stroke = 2.
	for _, a := range []Arrowhead{TriangleArrowhead, FilledBoxArrowhead, CircleArrowhead, NoArrowhead} {
		t.Run(string(a), func(t *testing.T) {
			p, q := geo.NewPoint(83, 120), geo.NewPoint(83, 200)
			if !a.FitToRoundedBox(p, q, b, 999, 2, stroke) || p.X != 83 {
				t.Fatal("lost the vertical lane")
			}
			// Distance between the closest painted point and the center
			// of the bottom arc. The radius includes half the box stroke.
			const radius = 43.
			w, h := a.Dimensions(stroke)
			x, y := p.X-42, p.Y+1-78
			var d float64
			switch a {
			case TriangleArrowhead:
				// Project the arc center onto the finite marker flank.
				t := min(1., max(0., (x*h/2-y*w)/(h*h/4+w*w)))
				d = math.Hypot(x-t*h/2, y+t*w)
			case FilledBoxArrowhead:
				d = math.Hypot(x-h/2, y)
			case CircleArrowhead:
				r := (w - stroke) / 2
				d = math.Hypot(x, y+r) - r
			case NoArrowhead:
				d = math.Hypot(x, y+stroke/2) - stroke/2
			}
			if !(math.Abs(d-radius) < 1e-6) {
				t.Fatalf("%s is %.3fpx from the border", a, d-radius)
			}
		})
	}
}

func TestPillBuriedPort(t *testing.T) {
	b := geo.NewBox(geo.NewPoint(0, 0), 84, 120)
	for _, q := range []*geo.Point{geo.NewPoint(42, 119), geo.NewPoint(42, 120)} {
		p := geo.Point{X: 42, Y: 119}
		orig := p
		if TriangleArrowhead.FitToRoundedBox(&p, q, b, 999, 2, 2) || p != orig {
			t.Fatal("a collapsed leg must stay unchanged")
		}
	}
}
