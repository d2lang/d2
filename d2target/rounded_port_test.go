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

// A shallow arrow can meet the outline with one wing. Keep the shaft
// on its original line and check the actual contact, including where a
// flank straddles the transition from the flat side to the corner.
func TestShallowMarkerContact(t *testing.T) {
	b := geo.NewBox(geo.NewPoint(0, 0), 100, 60)
	const border = 2.
	const stroke = 2.
	u, v := 3/math.Sqrt(10), -1/math.Sqrt(10)
	for _, tc := range []struct {
		name string
		x, r float64
	}{
		{"flat", 30, 9}, {"flat into arc", 82, 9}, {"square corner", 87, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port, outer := geo.NewPoint(tc.x, 0), geo.NewPoint(tc.x+150, -50)
			if !TriangleArrowhead.FitToRoundedBox(port, outer, b, tc.r, border, stroke) {
				t.Fatal("failed to fit marker")
			}
			if math.Abs((port.X-tc.x)*v-port.Y*u) > 1e-6 {
				t.Fatal("the shaft moved off its line")
			}
			// The low wing points right and down. Project the center of the
			// adjoining corner onto this finite flank when the wing passes it.
			x, y := port.X+u, port.Y+v
			w, h := TriangleArrowhead.Dimensions(stroke)
			dx, dy := u*w-v*h/2, v*w+u*h/2
			distance := -y - dy
			if x+dx > b.Width-tc.r {
				x -= b.Width - tc.r
				y -= tc.r
				t := min(1., max(0., -(x*dx+y*dy)/(dx*dx+dy*dy)))
				distance = math.Hypot(x+t*dx, y+t*dy) - tc.r
			}
			if !(math.Abs(distance-border/2) < 1e-6) {
				t.Errorf("flank is %.4f px from painted outline", distance-border/2)
			}
		})
	}
}

// A fused multiply-add on arm64 used to move these ports by their last bit,
// so the same diagram had other coordinates than on amd64.
func TestPortFitSameOnEveryMachine(t *testing.T) {
	for _, tc := range []struct{ w, h, port, outerX, outerY, radius, x, y float64 }{
		{120, 50, 0, 25, 70, 20, 12.678664502535414, 49.00084510426551},
		{120, 100, 3, -39, 141, 8, 4.035651624755431, 98.98900674726255},
		{150, 50, 56, 110, 71, 12, 62.69887783111145, 52.60511915654334},
	} {
		p := geo.NewPoint(tc.port, tc.h)
		b := geo.NewBox(geo.NewPoint(0, 0), tc.w, tc.h)
		if !TriangleArrowhead.FitToRoundedBox(p, geo.NewPoint(tc.outerX, tc.outerY), b, tc.radius, 2, 2) {
			t.Fatal("lost the port")
		}
		if p.X != tc.x || p.Y != tc.y {
			t.Errorf("port %v: got %v, %v, want %v, %v", tc.port, p.X, p.Y, tc.x, tc.y)
		}
	}
}
