package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// Projecting a diagonal can carry its original port to the far side
// of the fitted cell. Stop at the first outline, ignoring differences
// of up to two pixels from rounding both the vertex and the port.
func stopAtOutline(e *d2graph.Edge) {
	if e.Src == e.Dst || len(e.Route) != 2 || e.Route[0].X == e.Route[1].X || e.Route[0].Y == e.Route[1].Y {
		return
	}
	for i, n := range [...]*d2graph.Object{e.Src, e.Dst} {
		tip, other := e.Route[i], e.Route[1-i]
		if solidFace(n) || n.Box.Contains(other) {
			continue
		}
		q, ok := shape.TraceBorderHit(n.ToShape(), tip, other)
		if ok && math.Hypot(q.X-other.X, q.Y-other.Y)+2 < math.Hypot(tip.X-other.X, tip.Y-other.Y) {
			e.Route[i] = q
		}
	}
}

// A sloping arrival can hit another arrow on the near side of a
// curved cell. Try aiming closer to the center without moving the
// other end of the line. Keep the same budget as the stepped routes.
func (p *loopPlan) turnDiagonal(e *d2graph.Edge, half float64) bool {
	u, v := e.Route[0], e.Route[1]
	if u.X == v.X || u.Y == v.Y || e.Src == e.Dst || !p.canSlide(e.Src) || !p.canSlide(e.Dst) {
		return false
	}
	for end := range 2 {
		n, far, arrow := e.Src, e.Dst, e.SrcArrow
		if end == 1 {
			n, far, arrow = e.Dst, e.Src, e.DstArrow
		}
		if !arrow || solidFace(n) {
			continue
		}
		old, other := e.Route[end], e.Route[1-end]
		mid := n.Center()
		for _, fraction := range [...]float64{.25, .5, 1, .125, .75} {
			if p.portsTested >= maxPortTrials {
				return false
			}
			p.portsTested++
			tip := projectedHit(n, other, old.Interpolate(mid, fraction), minimumLinkGap(e, 0, false))
			if tip == nil || p.occupied(e, n, tip, half) || !leavesFace(far, other, tip) {
				continue
			}
			path := geo.Route{u, v}
			path[end] = tip
			if p.clearLine(e, path, old, other) && p.takePath(e, path) {
				return true
			}
		}
	}
	return false
}

// A turn at the opposite end must not send the line through this cell.
func leavesFace(n *d2graph.Object, a, b *geo.Point) bool {
	if a.X <= n.TopLeft.X && b.X <= a.X || a.X >= n.TopLeft.X+n.Width && b.X >= a.X ||
		a.Y <= n.TopLeft.Y && b.Y <= a.Y || a.Y >= n.TopLeft.Y+n.Height && b.Y >= a.Y {
		return true
	}
	if solidFace(n) {
		return false
	}
	q, ok := shape.TraceBorderHit(n.ToShape(), a, b)
	return ok && math.Hypot(q.X-a.X, q.Y-a.Y) <= 1
}

// Check the shaft and the rotated markers. Both ends can turn
// even when only one port moves. A rotated diagonal can keep a
// crossing with enough room on either side. A new lane must be empty.
func (p *loopPlan) clearLine(e *d2graph.Edge, path geo.Route, old, other *geo.Point) bool {
	a, b := path[0], path[1]
	s := geo.Segment{Start: a, End: b}
	marks := pathMarkers(e, path)
	if marks[0].TopLeft != nil && marks[1].TopLeft != nil && marks[0].Overlaps(marks[1]) {
		return false
	}
	blocks := func(box geo.Box) bool {
		return marks.overlaps(box) || box.Intersects(s, 1) || box.Contains(a) || box.Contains(b)
	}
	for _, n := range p.objects {
		if n == e.Src || n == e.Dst || !blocks(*n.Box) {
			continue
		}
		if solidFace(n) || hitsInterior(path, marks, n) {
			return false
		}
		for _, m := range marks {
			if m.TopLeft != nil && m.Overlaps(*n.Box) && !captionCorner(n, m) {
				return false
			}
		}
	}
	for _, l := range p.labels() {
		if l.edge != e && blocks(l.original) {
			return false
		}
	}
	for _, o := range p.edges {
		if o == e {
			continue
		}
		for _, m := range linkMarkers(o) {
			if m.TopLeft != nil && blocks(m) {
				return false
			}
		}
		for i, v := range o.Route[1:] {
			wire := geo.Segment{Start: o.Route[i], End: v}
			for _, m := range marks {
				if m.TopLeft != nil && hitsLoopStrip(m, wire) {
					return false
				}
			}
			if s.Intersects(wire) && (old == nil || !crossesLane(wire, old, other) || !crossesLane(wire, a, b)) {
				return false
			}
		}
	}
	return true
}
