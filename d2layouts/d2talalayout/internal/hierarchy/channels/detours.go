package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// The largest candidate is two rays joined by a five-turn detour.
// One crossing costs more than routing around the whole drawing.
const (
	maxPoints      = 7
	crossing       = 8 * limits.MaxGraphSize
	captionPenalty = crossing / 2
	bendCost       = 140
)

type connectorSearch struct {
	e     *layoutgraph.Edge
	goal  routeGoal
	guard *limits.WorkGuard
	err   error

	from, to, frame  rect
	insideA, insideB bool
	blocked, ink     []rect
	solid, lines     bandIndex

	wide, upper     bool
	outside         float64
	limit           int
	maxLength, cost float64
	best            []geo.Point
}

// Join fixed boxes in their nearest shared frame. Search the cheap
// direct turns first, then spend work on detours only if needed.
func joinCells(e *layoutgraph.Edge, blocked, ink []rect, guard *limits.WorkGuard, goal routeGoal) ([]*geo.Point, error) {
	a, b := e.From, e.To
	insideA, insideB := b.IsDescendantOf(a), a.IsDescendantOf(b)
	owner := a.NearestSharedAncestor(b)
	if insideA {
		owner = a
	} else if insideB {
		owner = b
	}
	from, to := captionBox(a.TopLeft, a.Width, a.Height), captionBox(b.TopLeft, b.Width, b.Height)
	frame := rect{min(from.x, to.x) - 80, min(from.y, to.y) - 80, max(from.r, to.r) + 80, max(from.b, to.b) + 80}
	if owner != nil {
		frame = captionBox(owner.TopLeft, owner.Width, owner.Height)
	} else {
		for _, o := range blocked {
			frame.x = min(frame.x, o.x-36)
			frame.y = min(frame.y, o.y-36)
			frame.r = max(frame.r, o.r+36)
			frame.b = max(frame.b, o.b+36)
		}
	}

	var buf [maxPoints]geo.Point
	c := connectorSearch{
		e: e, goal: goal, guard: guard,
		from: from, to: to, frame: frame,
		insideA: insideA, insideB: insideB,
		blocked: blocked, ink: ink,
		limit: len(buf), maxLength: math.Inf(1), cost: math.Inf(1), best: buf[:0],
	}
	c.solid.frame, c.lines.frame = frame, frame
	if goal != connect {
		c.maxLength = 1.55*geo.Route(e.Points).Length() + 120
	}
	if goal == straighten {
		// An uncrossed route can only improve by losing a bend.
		c.limit = min(c.limit, len(e.Points)-1)
		c.maxLength = 1.1*geo.Route(e.Points).Length() + 20
		c.cost = crossing
	}
	if e.Label != nil {
		c.labelTrack(owner)
	}

	var left, right [24]ray
	as, bs := c.commonTracks(left[:0], right[:0])
	if c.err == nil && c.limit >= 5 && c.cost >= captionPenalty/2 {
		c.elbows(as, bs)
	}
	if c.err == nil && c.cost >= crossing && goal == connect && a.Container != b.Container {
		both := a.Container != nil && b.Container != nil
		if !insideA && !insideB && (both || len(c.best) == 0) {
			c.outerTrack(as, bs)
		}
		if both && c.err == nil && c.cost >= crossing && a.Container.Container == owner && b.Container.Container == owner {
			c.frameGap(as, bs)
		}
	}
	if c.err == nil && goal == uncross && c.cost >= crossing && len(e.Points) >= 5 && b.Shape.IsRectangular() {
		c.keepArrival(as)
	}
	if c.err != nil {
		return nil, c.err
	}
	best := c.best
	if len(best) == 0 {
		return nil, nil
	}
	path := make([]*geo.Point, len(best))
	for i := range best {
		path[i] = &best[i]
	}
	end := len(path) - 1
	if !insideA {
		path[0] = hierarchy.ClipToNodeShape(a, path[0], path[1])
	}
	if !insideB {
		path[end] = hierarchy.ClipToNodeShape(b, path[end], path[end-1])
	}
	return path, nil
}

// A grid can stretch its cells after routing. A name wider than
// the gap needs its own track, clear of both cells, before the
// grid fits its outer bounds to the routes.
func (c *connectorSearch) labelTrack(owner *layoutgraph.Node) {
	a, b := c.e.From, c.e.To
	gap := max(c.from.x-c.to.r, c.to.x-c.from.r)
	c.wide = gap >= 0 && gap < c.e.Label.Width+12 && max(c.from.y-c.to.b, c.to.y-c.from.b) < c.e.Label.Height+12
	c.upper = c.from.y+c.from.b < c.to.y+c.to.b
	if c.from.b-c.from.y > c.to.b-c.to.y {
		c.upper = !c.upper
	}
	if c.wide {
		side := func(n *layoutgraph.Node) float64 {
			for n.Container != nil && n.Container != owner {
				n = n.Container
			}
			if c.upper {
				return n.TopLeft.Y - 20
			}
			return n.TopLeft.Y + n.Height + 20
		}
		c.outside = max(side(a), side(b))
		if c.upper {
			c.outside = min(side(a), side(b))
		}
	}
}

// Ray segments already clear the obstacles. Check any intermediate
// segments and prefer the fewest crossings, then turns and length.
func (c *connectorSearch) try(u, v ray, bends ...geo.Point) {
	if len(bends)+2 > c.limit {
		return
	}
	var points [maxPoints]geo.Point
	path := points[:len(bends)+2]
	path[0], path[len(path)-1] = u.origin, v.origin
	copy(path[1:], bends)
	score := bendCost * float64(len(path)-2)
	// Keep adjacent captions in the order of their terminal rows.
	if c.wide {
		if len(path) < 4 {
			if len(c.best) > 0 {
				return
			}
		} else {
			track := path[1].Y
			if path[1].X == path[2].X {
				track = path[2].Y
			}
			if c.upper && track > c.outside+8 || !c.upper && track < c.outside-8 {
				score += captionPenalty / 2
			}
		}
	}
	if score >= c.cost || c.err != nil {
		return
	}
	if c.err = c.guard.Add(int64((len(path)-2)*len(c.blocked) + len(path)*len(c.ink) + 1)); c.err != nil {
		return
	}
	fits := c.e.Label == nil
	var segments [maxPoints - 1]rect
	for i, q := range path[1:] {
		s := segmentBox(path[i], q)
		d := s.r - s.x + s.b - s.y
		score += d
		if c.e.Label != nil {
			if c.wide {
				fits = fits || i > 0 && i < len(path)-2 && s.r-s.x >= c.e.Label.Width+12
			} else {
				fits = fits || s.r-s.x >= c.e.Label.Width+12 || s.b-s.y >= c.e.Label.Height+12
			}
		}
		if d < 10 || score >= c.cost {
			return
		}
		// A detour around a frame may double back over its
		// own first turn. Keep the entire path simple.
		if len(path) >= 5 {
			for j := 0; j+1 < i; j++ {
				if s.hits(segments[j], 4) {
					return
				}
			}
		}
		segments[i] = s
	}
	if score-bendCost*float64(len(path)-2) > c.maxLength {
		return
	}
	if !fits {
		score += captionPenalty
	}
	if score >= c.cost {
		return
	}
	for i, s := range segments[:len(path)-1] {
		if i == 0 && u.clearTo(path[1]) || i == len(path)-2 && v.clearTo(path[i]) {
			continue
		}
		if i != 0 && i < len(path)-2 {
			if !c.insideA && s.hits(c.from, 6) || !c.insideB && s.hits(c.to, 6) {
				return
			}
			for _, o := range c.solid.along(s, c.blocked) {
				if s.hits(o, 6) {
					return
				}
			}
		}
		for _, o := range c.lines.along(s, c.ink) {
			if !s.hits(o, 6) {
				continue
			}
			if s.parallelOverlap(o) {
				return
			}
			if s.hits(o, 3) {
				score += crossing
				if score >= c.cost {
					return
				}
			}
		}
	}
	c.cost = score
	c.best = append(c.best[:0], path...)
}

// Keep the rays from earlier passes. A newly exposed port can meet
// one on the other shape that was already visible from the center.
func (c *connectorSearch) commonTracks(as, bs []ray) ([]ray, []ray) {
	a, b := c.e.From, c.e.To
	for pass := 0; pass < 6; pass++ {
		if c.err = c.guard.Add(int64(8 * (1 + len(c.blocked) + len(c.ink)))); c.err != nil {
			return as, bs
		}
		lastA, lastB := len(as), len(bs)
		as = castRays(as, a, c.from, c.to, c.frame, c.insideA, c.insideB, c.blocked, c.ink, pass)
		bs = castRays(bs, b, c.to, c.from, c.frame, c.insideB, c.insideA, c.blocked, c.ink, pass)
		for i, u := range as {
			for j, v := range bs {
				if i < lastA && j < lastB || c.wide && len(c.best) > 0 && (!u.vertical || !v.vertical) {
					continue
				}
				x, y := u.across(), v.across()
				if u.vertical != v.vertical {
					if u.includes(y) && v.includes(x) {
						c.try(u, v, u.at(y))
					}
					continue
				}
				lo, hi := max(u.lo, v.lo), min(u.hi, v.hi)
				if x == y {
					t := v.origin.Y
					if !u.vertical {
						t = v.origin.X
					}
					if u.includes(t) && lo <= hi+10 {
						c.try(u, v)
					}
				} else if c.limit >= 4 && lo <= hi {
					c.try(u, v, u.at((lo+hi)/2), v.at((lo+hi)/2))
					if c.cost >= captionPenalty || len(c.best) > 3 && pass == 0 {
						for _, z := range [...]float64{min(hi, lo+10), max(lo, hi-10)} {
							c.try(u, v, u.at(z), v.at(z))
						}
						if c.goal != connect && c.cost >= crossing && pass <= 2 {
							for _, z := range [...]float64{u.clear, v.clear} {
								if z < lo || z > hi {
									continue
								}
								c.try(u, v, u.at(z), v.at(z))
							}
						}
					}
				}
			}
		}
		if c.err != nil {
			return as, bs
		}
		if c.cost < captionPenalty/2 && (len(c.best) < 4 || pass >= 2 || c.wide) || !c.wide && pass >= 3 && len(c.best) > 0 && (c.goal == connect || c.cost < crossing) {
			break
		}
	}

	return as, bs
}

// With no common track, connect two perpendicular rays with an
// elbow. Sampling the middle and ends of each clear interval
// also reaches corridors behind an intervening row of boxes.
func (c *connectorSearch) elbows(as, bs []ray) {
	var sx, sy [6]float64
	for i, u := range as {
		for j, v := range bs {
			if !c.wide && (c.goal == connect || c.cost < crossing) && len(c.best) > 0 && (i >= 10 || j >= 10) {
				break
			}
			if u.vertical == v.vertical {
				continue
			}
			full := c.goal == uncross && c.cost >= crossing
			xs, ys := u.samples(&sx, full), v.samples(&sy, full)
			if c.wide {
				if u.vertical {
					if !u.includes(c.outside) {
						continue
					}
					xs[0] = c.outside
				} else {
					if !v.includes(c.outside) {
						continue
					}
					ys[0] = c.outside
				}
			}
			for _, x := range xs {
				p := u.at(x)
				for _, y := range ys {
					q := v.at(y)
					mid := geo.Point{X: q.X, Y: p.Y}
					if !u.vertical {
						mid.X, mid.Y = p.X, q.Y
					}
					c.try(u, v, p, mid, q)
				}
			}
			if c.err != nil {
				return
			}
			if c.cost < captionPenalty/2 {
				break
			}
		}
		if c.cost < captionPenalty/2 {
			break
		}
	}
}

// Join parallel rays around an intervening obstacle. With only one
// nested endpoint the first strip outside its frame can be much
// closer than the perimeter, even if the way to that perimeter is
// blocked. Start from the nested port for both directions of flow.
func (c *connectorSearch) outerTrack(as, bs []ray) {
	a, b := c.e.From.Container, c.e.To.Container
	reverse := a == nil
	if reverse {
		as, bs = bs, as
		a, b = b, a
	}
	for _, u := range as {
		frame := c.frame
		if !u.vertical {
			frame = frame.swap()
		}
		for _, v := range bs {
			if u.vertical != v.vertical {
				continue
			}
			track := frame.x + 10
			if u.across() > v.across() {
				track = frame.r - 10
			}
			if b == nil {
				side := captionBox(a.TopLeft, a.Width, a.Height)
				if !u.vertical {
					side = side.swap()
				}
				track = side.x - 12
				if u.across() < v.across() {
					track = side.r + 12
				}
				if track <= frame.x || track >= frame.r {
					continue
				}
			}
			f := u.near()
			// A ray may encounter other wires before hitting a box.
			// Try one track either side of that first obstruction.
			for _, d := range [...]float64{v.near(), (v.lo + v.hi) / 2, v.lo + v.hi - v.near(), v.clear, v.clear + 14, v.clear - 14} {
				if !v.includes(d) {
					continue
				}
				m, x := geo.Point{X: track, Y: f}, geo.Point{X: track, Y: d}
				if !u.vertical {
					m.X, m.Y = f, track
					x.X, x.Y = d, track
				}
				if reverse {
					c.try(v, u, v.at(d), x, m, u.at(f))
				} else {
					c.try(u, v, u.at(f), m, x, v.at(d))
				}
			}
		}
		if c.err != nil || c.cost < crossing {
			return
		}
	}
}

// When a port must leave from the back of one frame and enter
// the near side of a hidden terminal in the next, approach the
// common gap along the free margin inside the sender.
func (c *connectorSearch) frameGap(as, bs []ray) {
	a, b := c.e.From, c.e.To
	left := captionBox(a.Container.TopLeft, a.Container.Width, a.Container.Height)
	right := captionBox(b.Container.TopLeft, b.Container.Width, b.Container.Height)
	for _, u := range as {
		l, r := left, right
		if !u.vertical {
			l, r = l.swap(), r.swap()
		}
		z := u.near()
		rail := 0.
		switch {
		case r.b+24 <= l.y && z == u.lo:
			rail = r.b + 10
			z = min(z+10, u.hi)
		case l.b+24 <= r.y && z == u.hi:
			rail = r.y - 10
			z = max(z-10, u.lo)
		default:
			continue
		}
		for _, v := range bs {
			if v.vertical == u.vertical {
				continue
			}
			track := v.near()
			if track == v.lo {
				track = min(v.hi, track+10)
			} else {
				track = max(v.lo, track-10)
			}
			t := l.x + 20
			if track > u.across() {
				t = l.r - 20
			}
			at := func(x, y float64) geo.Point {
				if !u.vertical {
					x, y = y, x
				}
				return geo.Point{X: x, Y: y}
			}
			for _, d := range [...]float64{z, u.near(), (u.lo + u.hi) / 2} {
				for _, h := range [...]float64{t, l.x + 48, l.r - 48} {
					c.try(u, v, u.at(d), at(h, d), at(h, rail), at(track, rail), v.at(track))
				}
			}
		}
		if c.err != nil {
			return
		}
		if c.cost < crossing {
			break
		}
	}
}

// When the last turn goes behind another node, keep that clear
// approach. Only the first half needs to change sides.
func (c *connectorSearch) keepArrival(as []ray) {
	var sx [6]float64
	n := len(c.e.Points)
	p, q, z := *c.e.Points[n-3], *c.e.Points[n-2], *c.e.Points[n-1]
	v := ray{origin: z, vertical: q.X == z.X, clear: z.X}
	if v.vertical {
		v.clear = z.Y
	}
	for _, u := range as {
		if (v.vertical && p.Y != q.Y) || (!v.vertical && p.X != q.X) {
			continue
		}
		if u.vertical != v.vertical {
			near := u.at(u.near())
			left, right := near, p
			if u.vertical {
				left.X, right.X = c.frame.x+10, c.frame.x+10
				if u.origin.X > p.X {
					left.X, right.X = c.frame.r-10, c.frame.r-10
				}
			} else {
				left.Y, right.Y = c.frame.y+10, c.frame.y+10
				if u.origin.Y > p.Y {
					left.Y, right.Y = c.frame.b-10, c.frame.b-10
				}
			}
			c.try(u, v, near, left, right, p, q)
			continue
		}
		for _, x := range u.samples(&sx, true) {
			t := u.at(x)
			m := geo.Point{X: t.X, Y: p.Y}
			if u.vertical {
				m.X, m.Y = p.X, t.Y
			}
			c.try(u, v, t, m, p, q)
		}
	}
}
