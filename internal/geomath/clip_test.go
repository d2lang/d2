package geomath

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridSegmentBounds(t *testing.T) {
	a, b := geo.NewPoint(3.5, -12), geo.NewPoint(-4, 0)
	for range 2 {
		x, y, w, h := SegmentBounds(a, b, 1.5)
		if x != -5.5 || y != -13.5 || w != 10.5 || h != 15 {
			t.Errorf("bounds (%g,%g) size %g x %g", x, y, w, h)
		}
		a, b = b, a
	}
}

func TestSegmentIntersectsBoxBounds(t *testing.T) {
	for _, tc := range []struct {
		name       string
		x, y, u, v float64
		hit        bool
	}{
		{"inside", 1, 1, 2, 2, true},
		{"diagonal", -1, -2, 4, 6, true},
		{"empty corner", -1, 1, 2, -4, false},
		{"corner tangent", -1, 1, 1, -1, false},
		{"ends on corner", -1, 1, 0, 0, true},
		{"along side", -1, 0, 5, 0, true},
		{"point", 0, 0, 0, 0, true},
		{"outside", -1, -1, -1, -1, false},
	} {
		if SegmentIntersectsBoxBounds(tc.x, tc.y, tc.u, tc.v, 0, 0, 4, 4) != tc.hit || SegmentIntersectsBoxBounds(tc.u, tc.v, tc.x, tc.y, 0, 0, 4, 4) != tc.hit {
			t.Errorf("%s should intersect in both directions = %t", tc.name, tc.hit)
		}
	}
}
