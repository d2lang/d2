package geo

import "math"

type Ellipse struct {
	Center *Point
	Rx     float64
	Ry     float64
}

func NewEllipse(center *Point, rx, ry float64) *Ellipse {
	return &Ellipse{
		Center: center,
		Rx:     rx,
		Ry:     ry,
	}
}

func (e Ellipse) Intersections(segment Segment) []*Point {
	// Work relative to the center. Use the longer component as the
	// independent variable so a nearly vertical line has a finite slope.
	a, b := e.Rx, e.Ry
	if a <= 0 || b <= 0 {
		return nil
	}
	offsetX, offsetY := e.Center.X, e.Center.Y
	x1, y1 := segment.Start.X-offsetX, segment.Start.Y-offsetY
	x2, y2 := segment.End.X-offsetX, segment.End.Y-offsetY
	swap := math.Abs(y2-y1) > math.Abs(x2-x1)
	if swap {
		x1, y1, x2, y2, a, b = y1, x1, y2, x2, b, a
		offsetX, offsetY = offsetY, offsetX
	}

	// Intersect y = m*x + c with (x/a)^2 + (y/b)^2 = 1.
	// A point segment uses the horizontal line through that point.
	m := 0.0
	if x1 != x2 {
		m = (y2 - y1) / (x2 - x1)
	}
	c := y1 - float64(m*x1)
	a2, b2 := a*a, b*b
	denominator := float64(a2*m*m) + b2

	// At a tangent, ARM can fuse the multiply and subtraction and
	// give the discriminant a different sign than WebAssembly.
	// Round the products before subtracting.
	disc := denominator - float64(c*c)
	// Allow a few ulps for the squared terms and the precision
	// lost subtracting the center at large diagram coordinates.
	// The x component of that error scales with the slope.
	const epsilon = 0x1p-52
	offset := math.Abs(m*offsetX) + math.Abs(offsetY)
	tolerance := epsilon * (8*denominator + math.Abs(c)*offset)
	if disc < -tolerance {
		return nil
	}
	if disc <= tolerance {
		disc = 0
	}
	x, y := -m*c*a2, c*b2
	dx := math.Sqrt(a2 * b2 * disc)
	dy := m * dx

	// Preserve the order of hits, largest original x first (largest y
	// for a vertical segment). Only return the tangent point once.
	if swap && m < 0 {
		dx, dy = -dx, -dy
	}

	// Project the segment tolerance onto the independent axis.
	// Axis-aligned segments only need a rounding allowance.
	slack := PRECISION / math.Sqrt(1+float64(m*m))
	if m == 0 {
		slack = epsilon * (8*a + math.Abs(offsetX))
	}
	lo, hi := min(x1, x2)-slack, max(x1, x2)+slack
	var hits []*Point
	for range 2 {
		px, py := (x+dx)/denominator, (y+dy)/denominator
		if m == 0 {
			// Keep an axis-aligned port on the exact line.
			py = c
		}
		if px >= lo && px <= hi {
			if swap {
				px, py = py, px
			}
			hits = append(hits, NewPoint(e.Center.X+px, e.Center.Y+py))
		}
		if dx == 0 {
			break
		}
		dx, dy = -dx, -dy
	}
	return hits
}
