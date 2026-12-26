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
	length := geo.Hypot(dx, dy)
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
	tx, ty := exit(x0, b.Width, port.X, dx), exit(y0, b.Height, port.Y, dy)
	t := min(tx, ty)
	px, py := port.X+float64(t*dx), port.Y+float64(t*dy)
	left, right := x0+r, x0+b.Width-r
	top, bottom := y0+r, y0+b.Height-r
	set := func(t float64) bool {
		if t >= length {
			return false
		}
		port.X += float64((t - inset) * dx)
		port.Y += float64((t - inset) * dy)
		return true
	}
	// A flank can reach a flat side before the tip. Resolve the
	// triangle along the face and its outward normal. At contact
	// the far wing is rise/normal from the ray's intersection.
	pos, lo, hi, alongFace, normal := py, top, bottom, dy, math.Abs(dx)
	if ty < tx {
		pos, lo, hi, alongFace, normal = px, left, right, dx, math.Abs(dy)
	}
	if pos >= lo && pos <= hi {
		overhang := float64(rise*math.Abs(alongFace)) - float64(run*normal)
		if overhang <= 0 {
			return set(t)
		}
		wing := pos + math.Copysign(rise/normal, alongFace)
		if wing >= lo && wing <= hi {
			return set(t + overhang/normal)
		}
		// Contact falls on the adjoining arc, possibly partway down
		// the flank. Use that corner instead of extending the face.
		if ty < tx {
			px = wing
		} else {
			py = wing
		}
	}
	// Resolve the ray into components along and across the approach,
	// measured from the center of the selected quarter circle.
	cornerX, cornerY := min(max(px, left), right), min(max(py, top), bottom)
	x, y := port.X-cornerX, port.Y-cornerY
	along, across := float64(x*dx)+float64(y*dy), float64(x*dy)-float64(y*dx)
	// The renderer trims the line by the stroke inset along its tangent.
	// Intersect the expanded circle and undo that trim along the same line.
	// A shallow approach can touch the curve with the flank of a marker
	// before its tip. Find the tangent on that flank, clamped to its ends.
	across = math.Abs(across)
	offset := 0.
	if rise > 0 {
		h := min(rise, max(0, across-(r+inset)*run/geo.Hypot(run, rise)))
		across -= h
		offset = h * run / rise
	}
	d := float64((r+inset)*(r+inset)) - float64(across*across)
	if d >= 0 {
		return set(math.Sqrt(d) - along - offset)
	}
	// A grazing line can miss the arc. Turn the last leg toward the
	// middle of the visible corner while leaving its bend in place.
	n := geo.Hypot(x, y)
	ax, ay := outer.X-cornerX, outer.Y-cornerY
	m := geo.Hypot(ax, ay)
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
	scale := (r + inset) / geo.Hypot(vx, vy)
	px, py = cornerX+float64(vx*scale), cornerY+float64(vy*scale)
	l := geo.Hypot(outer.X-px, outer.Y-py)
	port.X = px - inset*(outer.X-px)/l
	port.Y = py - inset*(outer.Y-py)/l
	return true
}
