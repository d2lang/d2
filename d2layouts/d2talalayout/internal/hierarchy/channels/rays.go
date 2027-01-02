package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Launch a perpendicular segment from each available face. Clipping
// these rays once per port gives all common tracks for a two-turn path.
// The same construction covers a child pointing to its enclosing frame:
// only the frame's rays point inwards.
type ray struct {
	origin        geo.Point
	vertical      bool
	lo, hi, clear float64
}

func (r ray) at(along float64) geo.Point {
	if r.vertical {
		return geo.Point{X: r.origin.X, Y: along}
	}
	return geo.Point{X: along, Y: r.origin.Y}
}

// clear is the first perpendicular wire on this ray. No earlier
// point can cross a wire, and castRays has ruled out parallel overlaps.
func (r ray) clearTo(q geo.Point) bool {
	a, x := r.origin.X, q.X
	if r.vertical {
		a, x = r.origin.Y, q.Y
	}
	return min(a, r.clear) <= x && x <= max(a, r.clear)
}

func (r ray) near() float64 {
	if r.vertical && r.origin.Y < r.lo || !r.vertical && r.origin.X < r.lo {
		return r.lo
	}
	return r.hi
}

func (r ray) samples(buf *[6]float64, full bool) []float64 {
	mid := (r.lo + r.hi) / 2
	// Leave room for one intervening ray, even at the nearest sample.
	a := append(buf[:0], mid, min(mid, r.lo+14), max(mid, r.hi-14))
	if r.clear > r.lo && r.clear < r.hi {
		a = append(a, r.clear)
	}
	if full {
		a = append(a, r.lo, r.hi)
	}
	return a
}

func (r ray) across() float64 {
	if r.vertical {
		return r.origin.X
	}
	return r.origin.Y
}

func (r ray) includes(x float64) bool { return r.lo <= x && x <= r.hi }

func (b rect) swap() rect { return rect{b.y, b.x, b.b, b.r} }

func castRays(out []ray, node *layoutgraph.Node, a, b, frame rect, inside, otherInside bool, blocked, ink []rect, offset int) []ray {
	for _, vertical := range [...]bool{true, false} {
		if !vertical {
			a, b, frame = a.swap(), b.swap(), frame.swap()
		}
		m := (a.x + a.r) / 2
		lo, hi := max(a.x, b.x), min(a.r, b.r)
		for _, end := range [...]bool{true, false} {
			start, sign := a.y, -1.
			if end {
				start, sign = a.b, 1
			}
			if inside {
				sign = -sign
			}
			x := m
			switch offset {
			case 0:
				if lo+12 <= hi {
					x = (lo + hi) / 2
				}
			case 1:
				if lo+12 > hi || (lo+hi)/2 == m {
					continue
				}
			case 2, 3:
				pitch := 18.
				if !node.Shape.IsRectangular() {
					pitch = 12
				}
				x += float64(offset*2-5) * min(pitch, (a.r-a.x)/2-7)
			case 4, 5:
				if a.r-a.x < 68 {
					continue
				}
				x += float64(offset*2-9) * ((a.r-a.x)/2 - 10)
			}
			if x < a.x+4 || x > a.r-4 {
				continue
			}
			length := frame.b - start
			if sign < 0 {
				length = start - frame.y
			}
			clip := func(o rect, gap float64) {
				if o.x-gap >= x || o.r+gap <= x {
					return
				}
				u, v := o.y-start, start-o.b
				if sign < 0 {
					u, v = v, u
				}
				if v < gap {
					length = min(length, u-gap)
				}
			}
			if !otherInside {
				clip(b, 0)
			}
			for _, o := range blocked {
				if !vertical {
					o = o.swap()
				}
				clip(o, 6)
				if length < 10 {
					break
				}
			}
			clear := length
			for _, o := range ink {
				if !vertical {
					o = o.swap()
				}
				// Clipping to curved faces rounds the tip to a whole pixel.
				if o.r-o.x <= layoutgraph.AxisAlignmentTolerance {
					clip(o, 12)
				} else {
					length, clear = clear, length
					clip(o, 12)
					length, clear = clear, length
				}
			}
			if length < 10 {
				continue
			}
			r := ray{vertical: vertical, origin: geo.Point{X: x, Y: start}, lo: start + sign*10, hi: start + sign*length, clear: start + sign*clear}
			if !vertical {
				r.origin.X, r.origin.Y = r.origin.Y, r.origin.X
			}
			if sign < 0 {
				r.lo, r.hi = r.hi, r.lo
			}
			// A port on a diamond or a curved face lies inside its
			// bounding rectangle. Other ports can extend into this same
			// space. Check the complete stub before scoring a route.
			if !inside && !node.Shape.IsRectangular() {
				peer := r.at(start + sign*10)
				tip := hierarchy.ClipToNodeShape(node, &r.origin, &peer)
				stub := segmentBox(*tip, r.origin)
				clear := true
				for _, o := range ink {
					if stub.hits(o, 4) {
						clear = false
						break
					}
				}
				if !clear {
					continue
				}
			}
			out = append(out, r)
		}
	}
	return out
}

// Many candidate elbows use the same strip of the drawing. On a
// large grid, gather the obstacles in each strip only on first use.
// Both the unsorted and filtered lists retain the original order.
type bandIndex struct {
	frame rect
	x, y  [16][]rect
}

func (h *bandIndex) along(s rect, boxes []rect) []rect {
	if len(boxes) < 64 || s.r != s.x && s.y != s.b {
		return boxes
	}
	vertical := s.r == s.x
	slots, low, high, coord := &h.y, h.frame.y, h.frame.b, s.y
	if vertical {
		slots, low, high, coord = &h.x, h.frame.x, h.frame.r, s.x
	}
	stride := max(1., (high-low)/float64(len(slots)))
	i := min(len(slots)-1, max(0, int((coord-low)/stride)))
	if slots[i] == nil {
		lo := low + float64(i)*stride - 6
		hi := lo + stride + 12
		if i == 0 {
			lo = math.Inf(-1)
		}
		if i == len(slots)-1 {
			hi = math.Inf(1)
		}
		candidates := make([]rect, 0, len(boxes)/4)
		for _, o := range boxes {
			if vertical && o.r >= lo && o.x <= hi || !vertical && o.b >= lo && o.y <= hi {
				candidates = append(candidates, o)
			}
		}
		slots[i] = candidates
	}
	return slots[i]
}
