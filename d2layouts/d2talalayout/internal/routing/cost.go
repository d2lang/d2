package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func pointsNearlyEqual(a, b *geo.Point) bool {
	return a != nil && b != nil &&
		math.Abs(a.X-b.X) <= geo.PRECISION &&
		math.Abs(a.Y-b.Y) <= geo.PRECISION
}

func isNonSharedCrossing(edge, otherEdge *layoutgraph.Edge, edgeSegment, otherSegment int) bool {
	p0, p1 := edge.Points[edgeSegment], edge.Points[edgeSegment+1]
	q0, q1 := otherEdge.Points[otherSegment], otherEdge.Points[otherSegment+1]
	if pointsNearlyEqual(p0, q0) || pointsNearlyEqual(p0, q1) ||
		pointsNearlyEqual(p1, q0) || pointsNearlyEqual(p1, q1) {
		return false
	}
	if !nonParallelIntersection(p0, p1, q0, q1) {
		return false
	}

	// Skip intersections at the exact end of the segment to avoid counting
	// bends off shared edges.
	segmentStartX := p0.X
	segmentStartY := p0.Y
	if segmentStartX == p1.X && (segmentStartX == q0.X || segmentStartX == q1.X) {
		return false
	}
	if segmentStartY == p1.Y && (segmentStartY == q0.Y || segmentStartY == q1.Y) {
		return false
	}
	return true
}

func equalSigns(first, second float64) bool {
	return first > 0 && second > 0 || first == 0 && second == 0 || first < 0 && second < 0
}

// nonParallelIntersection reports whether segments ab and cd intersect at an
// angle. Collinear overlap is intentionally not a routing crossing.
func nonParallelIntersection(a, b, c, d *geo.Point) bool {
	abcOrientation := orientation(a, b, c)
	abdOrientation := orientation(a, b, d)
	if equalSigns(abcOrientation, abdOrientation) {
		return false
	}

	cdaOrientation := orientation(c, d, a)
	cdbOrientation := orientation(c, d, b)
	return !equalSigns(cdaOrientation, cdbOrientation)
}
