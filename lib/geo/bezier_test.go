package geo

import (
	"math"
	"testing"
)

// The x coordinate is 30*t. Reversing the segment must not reverse
// the order of the hits along the curve.
func TestCurveSegmentIntersections(t *testing.T) {
	for _, tc := range []struct {
		name     string
		y        []float64
		from, to float64
		x        []float64
	}{
		{"three roots", []float64{-13.5, 45.5, -45.5, 13.5}, 31, -1, []float64{3, 15, 27}},
		{"close roots", []float64{-8, 14, -14, 8}, 31, -1, []float64{6, 15, 24}},
		{"past curve end", []float64{-3.00001, -2.00001, -1.00001, -.00001}, 0, 31, nil},
		{"past segment end", []float64{-3, -1, 1, 3}, 0, 14.99999, nil},
		{"clipped segment", []float64{-13.5, 45.5, -45.5, 13.5}, 12, 21, []float64{15}},
		{"one root", []float64{-4, -4, 4, 4}, 0, 30, []float64{15}},
		{"both ends", []float64{0, 4, 4, 0}, 0, 30, []float64{0, 30}},
		{"tangent", []float64{3, -1, -1, 3}, 0, 30, []float64{15, 15}},
		{"tangent at start", []float64{0, 0, 1, 3}, 0, 30, []float64{0, 0}},
		{"triple root", []float64{-1, 1, -1, 1}, 0, 30, []float64{15, 15, 15}},
		{"flat edge", []float64{0, 0, 0, 0}, 0, 30, []float64{0, 30}},
		{"nearly quadratic", []float64{-.5625, .4375, .4375, -.5625 + 1e-11}, -5e7, 5e7, []float64{7.5, 22.5}},
		{"past long segment", []float64{-3, -1, 1, 3}, -1e8, 14.75, nil},
		{"linear", []float64{-3, -1, 1, 3}, 0, 30, []float64{15}},
		{"no real roots", []float64{4, 0, 0, 4}, 0, 30, nil},
		{"outside curve", []float64{-7, -5, -3, -1}, 0, 40, nil},
		{"parallel", []float64{1, 1, 1, 1}, 0, 30, nil},
		{"point segment", []float64{-3, -1, 1, 3}, 15, 15, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, vertical := range []bool{false, true} {
				x, y := []float64{0, 10, 20, 30}, tc.y
				lx, ly := []float64{tc.from, tc.to}, []float64{0, 0}
				if vertical {
					x, y, lx, ly = y, x, ly, lx
				}
				hits := ComputeIntersections(x, y, lx, ly)
				if len(hits) != len(tc.x) {
					t.Fatalf("vertical=%t got %d hits, want %d", vertical, len(hits), len(tc.x))
				}
				for i, p := range hits {
					a, b := p.X, p.Y
					if vertical {
						a, b = b, a
					}
					if !(math.Hypot(a-tc.x[i], b) < 1e-8) {
						t.Errorf("vertical=%t hit %d is (%v, %v), want (%v, 0) along segment", vertical, i, a, b, tc.x[i])
					}
				}
			}
		})
	}
}
