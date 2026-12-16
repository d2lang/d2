package d2target

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

// FitToRoundedBox clips a terminal segment to a rectangle's painted
// outline. The point can be the router's box port or a point inside
// a moving cell. Leave the other end fixed and preserve the lane where
// it intersects the outline. Return false if the run is buried.
func (arrow Arrowhead) FitToRoundedBox(port, outer *geo.Point, b *geo.Box, radius, border, stroke float64) bool {
	inset := border / 2
	w, h := arrow.Dimensions(stroke)
	switch arrow {
	case NoArrowhead:
		inset += stroke / 2
	case FilledDiamondArrowhead:
		w /= 2
	case DiamondArrowhead:
		// An open diamond uses a 0.6 stroke reference, leaving 0.4
		// strokes of air beyond its half-stroke outline.
		inset += .9 * stroke
		w, h = w/2, h*.8
	case CircleArrowhead, FilledCircleArrowhead:
		inset += (w - stroke) / 2
		w, h = 0, 0
	case UnfilledTriangleArrowhead, LineArrowhead:
		inset += stroke / 2
		w, h = w-stroke, h-stroke
	case BoxArrowhead, FilledBoxArrowhead:
		w = 0
	}
	return fitPort(port, outer, b, radius, inset, w, h/2)
}

func fitPort(port, outer *geo.Point, b *geo.Box, radius, inset, run, rise float64) bool {
	r := min(radius, b.Width/2, b.Height/2)
	dx, dy := outer.X-port.X, outer.Y-port.Y
	length := math.Hypot(dx, dy)
	if length == 0 || r < 0 {
		return false
	}
	dx, dy = dx/length, dy/length
	// First try the flat side of the stroked box along the outward ray.
	exit := func(start, size, p, v float64) float64 {
		if v < 0 {
			return (start - inset - p) / v
		}
		if v > 0 {
			return (start + size + inset - p) / v
		}
		return math.Inf(1)
	}
	x0, y0 := b.TopLeft.X, b.TopLeft.Y
	t := min(exit(x0, b.Width, port.X, dx), exit(y0, b.Height, port.Y, dy))
	px, py := port.X+t*dx, port.Y+t*dy
	left, right := x0+r, x0+b.Width-r
	top, bottom := y0+r, y0+b.Height-r
	if px >= left && px <= right || py >= top && py <= bottom {
		if t >= length {
			return false
		}
		port.X += (t - inset) * dx
		port.Y += (t - inset) * dy
		return true
	}
	// Resolve the ray into components along and across the approach,
	// measured from the center of the selected quarter circle.
	cornerX, cornerY := min(max(px, left), right), min(max(py, top), bottom)
	x, y := port.X-cornerX, port.Y-cornerY
	along, across := x*dx+y*dy, x*dy-y*dx
	// The renderer trims the line by the stroke inset along its tangent.
	// Intersect the expanded circle and undo that trim along the same line.
	// A shallow approach can touch the curve with the flank of a marker
	// before its tip. Find the tangent on that flank, clamped to its ends.
	across = math.Abs(across)
	offset := 0.
	if rise > 0 {
		h := min(rise, max(0, across-(r+inset)*run/math.Hypot(run, rise)))
		across -= h
		offset = h * run / rise
	}
	d := (r+inset)*(r+inset) - across*across
	if d >= 0 {
		t := math.Sqrt(d) - along - offset
		if t >= length {
			return false
		}
		port.X += (t - inset) * dx
		port.Y += (t - inset) * dy
		return true
	}
	// A grazing line can miss the arc. Turn the last leg toward the
	// middle of the visible corner while leaving its bend in place.
	n := math.Hypot(x, y)
	ax, ay := outer.X-cornerX, outer.Y-cornerY
	m := math.Hypot(ax, ay)
	if n == 0 || m <= r+inset {
		return false
	}
	vx, vy := x/n+ax/m, y/n+ay/m
	if vx*x < 0 {
		vx = 0
	}
	if vy*y < 0 {
		vy = 0
	}
	if vx == 0 && vy == 0 {
		return false
	}
	scale := (r + inset) / math.Hypot(vx, vy)
	px, py = cornerX+vx*scale, cornerY+vy*scale
	l := math.Hypot(outer.X-px, outer.Y-py)
	port.X = px - inset*(outer.X-px)/l
	port.Y = py - inset*(outer.Y-py)/l
	return true
}
