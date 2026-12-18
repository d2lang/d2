package geo

import (
	"math"
)

type Route []*Point

func (route Route) Length() float64 {
	l := 0.
	for i := 0; i < len(route)-1; i++ {
		l += EuclideanDistance(
			route[i].X, route[i].Y,
			route[i+1].X, route[i+1].Y,
		)
	}
	return l
}

// GetPointAtDistance returns the point and segment index at a distance along the route.
func (route Route) GetPointAtDistance(distance float64) (*Point, int) {
	p, i := route.pointAtDistance(distance)
	return &p, i
}

// Keep the value separate from its address so callers measuring many
// possible positions can reuse a single point.
func (route Route) pointAtDistance(distance float64) (Point, int) {
	remaining := distance
	var curr, next *Point
	var length float64
	for i := 0; i < len(route)-1; i++ {
		curr, next = route[i], route[i+1]
		length = EuclideanDistance(curr.X, curr.Y, next.X, next.Y)

		if remaining <= length {
			// On an orthogonal segment the distance is already the
			// coordinate offset. A round trip through a fraction can
			// make a label at exactly its required gap look too close.
			// Keep extrapolation on the original interpolation path.
			switch {
			case remaining == length:
				return *next, i
			case remaining >= 0 && curr.X == next.X:
				dy := math.Copysign(remaining, next.Y-curr.Y)
				return Point{X: curr.X, Y: curr.Y + dy}, i
			case remaining >= 0 && curr.Y == next.Y:
				dx := math.Copysign(remaining, next.X-curr.X)
				return Point{X: curr.X + dx, Y: curr.Y}, i
			}
			return *curr.Interpolate(next, remaining/length), i
		}
		remaining -= length
	}

	// distance > length, so continue with last segment
	// Note: distance < 0 handled above with first segment
	return *curr.Interpolate(next, 1+remaining/length), len(route) - 2
}

func (route Route) GetBoundingBox() (tl, br *Point) {
	minX := math.Inf(1)
	minY := math.Inf(1)
	maxX := math.Inf(-1)
	maxY := math.Inf(-1)

	for _, p := range route {
		if p.X < minX {
			minX = p.X
		}
		if p.X > maxX {
			maxX = p.X
		}
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	return NewPoint(minX, minY), NewPoint(maxX, maxY)
}
