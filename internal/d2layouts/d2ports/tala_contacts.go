package d2ports

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func plainTerminal(o *d2graph.Object) bool {
	return len(o.ChildrenArray) == 0 && (o.Shape.Value == "" || o.Shape.Value == d2target.ShapeRectangle || o.Shape.Value == d2target.ShapeSquare)
}

// contact describes the feasible positions on one face. Only a named
// socket moves its actual marker. A plain leaf can move its contact point.
type contact struct {
	pin        *pin
	at, lo, hi float64
}

func (p *plan) contact(o, peer *d2graph.Object, along axis, at float64) contact {
	a := p.pins[o]
	c := contact{a, at, at, at}
	if a == nil {
		if p.solePeer[o] == peer && plainTerminal(o) {
			// Keep arrowheads clear of the corners.
			span := along.size(o.Box)
			room := max(0, min(span/3, span/2-shapeGap))
			c.lo, c.hi = at-room, at+room
		}
		return c
	}
	// Never move a shared socket, a socket wired through the wall or a
	// point on the sloping side of a diamond.
	if len(a.inside) != 0 || len(a.outside) != 1 || o.Parent.Shape.Value == d2target.ShapeDiamond {
		return c
	}
	h := p.owners[o.Parent]
	row := h.sides[a.side]
	base, length := h.slotRange(a.side)
	// The same caption and marker spans as in measureSide, with a clear
	// routing track between adjacent sockets. Stay near the original slot.
	radius := func(a *pin) float64 {
		_, span := a.footprint()
		return max(16, (span+wireGap)/2)
	}
	room := min(96, 2*length/(3*float64(len(row))))
	r := radius(a)
	lo, hi := max(at-room, base+r), min(at+room, base+length-r)
	if a.index > 0 {
		prev := row[a.index-1]
		lo = max(lo, along.center(prev.node.Box)+radius(prev)+r)
	}
	if a.index+1 < len(row) {
		next := row[a.index+1]
		hi = min(hi, along.center(next.node.Box)-radius(next)-r)
	}
	// Keep the original slot feasible even after pixel rounding.
	c.lo = at + math.Ceil(min(0, lo-at))
	c.hi = at + math.Floor(max(0, hi-at))
	return c
}

// A marker's origin is integral. A line can meet an odd-sized tab half a
// pixel off center. An invisible, zero-size contact must be exact.
func (c contact) shift(track float64) (float64, bool) {
	if c.pin == nil {
		return 0, track >= c.lo && track <= c.hi
	}
	center := max(c.lo, min(c.hi, c.at+math.Round(track-c.at)))
	return center - c.at, center == track || c.pin.node.Width != 0 && math.Abs(track-center) <= .5
}

// The wire itself can be clear while a protruding tab would cover a
// previous route or a neighboring box.
func markerClear(a *pin, along axis, delta float64, boxes, sockets []*geo.Box, lines [][]*geo.Point) bool {
	if a == nil || delta == 0 || a.node.Width == 0 {
		return true
	}
	moved := *a.node.Box
	corner := *moved.TopLeft
	moved.TopLeft = &corner
	along.set(&corner, along.get(&corner)+delta)
	for _, group := range [][]*geo.Box{boxes, sockets} {
		for _, b := range group {
			if b != a.node.Box && b != a.node.Parent.Box && moved.Overlaps(*b) {
				return false
			}
		}
	}
	for _, line := range lines {
		for i, q := range line[1:] {
			r := line[i]
			if max(q.X, r.X) >= corner.X && min(q.X, r.X) <= corner.X+moved.Width && max(q.Y, r.Y) >= corner.Y && min(q.Y, r.Y) <= corner.Y+moved.Height {
				return false
			}
		}
	}
	return true
}

// Slide facing contacts as little as possible. Commit both moves together
// only after checking the wire and the full footprints of the markers.
func (p *plan) directWire(e *d2graph.Edge, from string, start, end *geo.Point, boxes, sockets []*geo.Box, lines [][]*geo.Point) []*geo.Point {
	_, along := axes(from)
	x, y := along.get(start), along.get(end)
	if x == y || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil || e.Src.Port == nil && e.Dst.Port == nil {
		return nil
	}
	u, v := ownerOf(e.Src), ownerOf(e.Dst)
	if u == v || u.Parent != v.Parent || u.HasIcon() && u.Attributes.IconPosition == nil || v.HasIcon() && v.Attributes.IconPosition == nil {
		return nil
	}
	a, b := p.contact(e.Src, e.Dst, along, x), p.contact(e.Dst, e.Src, along, y)
	if a.pin != nil && b.pin != nil && (len(a.pin.outside) > 1 || len(b.pin.outside) > 1 || p.owners[u].crossedBank || p.owners[v].crossedBank) {
		return nil
	}
	lo, hi := max(a.lo, b.lo), min(a.hi, b.hi)
	if lo > hi+.5 {
		return nil
	}
	track := math.Round(max(lo, min(hi, (x+y)/2)))
	// Preserve a common stem at a locked socket, including on an odd tab.
	if a.lo == a.hi {
		track = x
	} else if b.lo == b.hi {
		track = y
	}
	da, okA := a.shift(track)
	db, okB := b.shift(track)
	if !okA || !okB {
		return nil
	}
	s, t := *start, *end
	along.set(&s, track)
	along.set(&t, track)
	d := routeDirection(from)
	route := straightRoute(&s, &t, d, d, 0, boxes, sockets, lines)
	if route == nil || !markerClear(a.pin, along, da, boxes, sockets, lines) || !markerClear(b.pin, along, db, boxes, sockets, lines) {
		return nil
	}
	if da != 0 {
		along.set(a.pin.node.TopLeft, along.get(a.pin.node.TopLeft)+da)
	}
	if db != 0 {
		along.set(b.pin.node.TopLeft, along.get(b.pin.node.TopLeft)+db)
	}
	return route
}
