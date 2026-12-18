package geomath

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

// SegmentBounds returns the top-left coordinates and size of the
// padded bounding box. Callers can construct the box on the stack.
func SegmentBounds(a, b *geo.Point, pad float64) (x, y, width, height float64) {
	return min(a.X, b.X) - pad, min(a.Y, b.Y) - pad, math.Abs(a.X-b.X) + 2*pad, math.Abs(a.Y-b.Y) + 2*pad
}

// SegmentIntersectsBoxBounds reports whether a segment has an endpoint
// in the closed box or crosses it for a positive distance. A single
// tangent point between two outside endpoints does not count. Bounds
// must be ordered.
func SegmentIntersectsBoxBounds(x1, y1, x2, y2, left, top, right, bottom float64) bool {
	if left != left || right != right || top != top || bottom != bottom {
		return false
	}
	if (x1 < left && x2 < left) || (x1 > right && x2 > right) ||
		(y1 < top && y2 < top) || (y1 > bottom && y2 > bottom) {
		return false
	}
	if (left <= x1 && x1 <= right && top <= y1 && y1 <= bottom) ||
		(left <= x2 && x2 <= right && top <= y2 && y2 <= bottom) {
		return true
	}

	// Clip the segment against the closed box. Both endpoints are outside here,
	// so a zero-length clipped interval is a single-point tangency rather than a
	// crossover. We allow that case, while a positive-length interval means the
	// segment crosses the box or overlaps one of its boundaries.
	tEnter, tExit := 0.0, 1.0
	if dx := x2 - x1; dx == 0 {
		if !(left <= x1 && x1 <= right) {
			return false
		}
	} else {
		t1 := (left - x1) / dx
		t2 := (right - x1) / dx
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 != t1 || t2 != t2 {
			return false
		}
		if t1 > tEnter {
			tEnter = t1
		}
		if t2 < tExit {
			tExit = t2
		}
		if !(tEnter <= tExit) {
			return false
		}
	}
	if dy := y2 - y1; dy == 0 {
		if !(top <= y1 && y1 <= bottom) {
			return false
		}
	} else {
		t1 := (top - y1) / dy
		t2 := (bottom - y1) / dy
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 != t1 || t2 != t2 {
			return false
		}
		if t1 > tEnter {
			tEnter = t1
		}
		if t2 < tExit {
			tExit = t2
		}
		if !(tEnter <= tExit) {
			return false
		}
	}
	return tEnter < tExit
}
