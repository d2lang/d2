package asciiroute

import (
	"math"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Grid caches shape bounds for slanted and curved wires on one text canvas.
type Grid struct {
	boxes []Boundary
	hosts map[string][]*geo.Point
	joins map[joinKey]Point
}

func gridCell(rd RouteDrawer, p geo.Point) Point {
	x, y := rd.CalibrateXY(p.X, p.Y)
	return Point{int(x), int(y)}
}

func gridDistance(p, q Point) int {
	// Each text row is approximately two columns high.
	return absInt(p.X-q.X) + 2*absInt(p.Y-q.Y)
}

// Leave an existing straight run alone unless it would erase another tip.
func occupiedTip(rd RouteDrawer, a, b Point, from, to Boundary) bool {
	canvas := rd.GetCanvas()
	if a.X > b.X || a.Y > b.Y {
		a, b, from, to = b, a, to, from
	}
	if a.X == b.X {
		return isArrow(rd, canvas.Get(a.X, from.BR.Y+1)) || isArrow(rd, canvas.Get(b.X, to.TL.Y-1))
	}
	return isArrow(rd, canvas.Get(from.BR.X+1, a.Y)) || isArrow(rd, canvas.Get(to.TL.X-1, b.Y))
}

// gridRoute fits the endpoints and midpoint of a painted arc or diagonal
// to the text grid. Using Bézier handles as bends can take a wire back
// through a node. Reserve a cell for each tip before placing the bends.
func (g *Grid) gridRoute(rd RouteDrawer, c *d2target.Connection, from, to Boundary) []*geo.Point {
	r := c.Route
	if c.SequenceRole != "" || from.port || to.port || len(r) < 2 {
		return nil
	}
	if c.Src == c.Dst {
		to = from
	}
	a, b := gridCell(rd, *r[0]), gridCell(rd, *r[len(r)-1])
	if c.IsCurve && (len(r)-1)%3 != 0 {
		return nil
	}
	if c.SrcIsConnection {
		from = g.hostRun(c.Src, a)
	}
	if c.DstIsConnection {
		to = g.hostRun(c.Dst, b)
	}
	if !c.SrcIsConnection && !c.DstIsConnection && !c.IsCurve {
		if len(r) != 2 {
			return nil
		}
		// A small offset between two shape outlines can disappear on the grid.
		straight := a.X == b.X || a.Y == b.Y
		if straight && !occupiedTip(rd, a, b, from, to) {
			return nil
		}
	}
	if from.TL == from.BR || to.TL == to.BR {
		return nil
	}
	if g.boxes == nil {
		for _, s := range rd.GetDiagram().Shapes {
			tl, br := rd.GetBoundaryForShape(s)
			g.boxes = append(g.boxes, Boundary{TL: tl, BR: br})
		}
	}

	path := c.EndpointMotionPath(0, 0)
	m := gridCell(rd, path.PointAt(path.Length()/2))
	canvas := rd.GetCanvas()
	// Prefer a nearby open cell to a corner, a shared terminal, or a
	// detour through a third node, in that order.
	penalty := func(p Point, box Boundary) int {
		if isArrow(rd, canvas.Get(p.X, p.Y)) {
			return 256
		}
		if p.X == box.TL.X || p.X == box.BR.X || p.Y == box.TL.Y || p.Y == box.BR.Y {
			return 16
		}
		if canvas.Get(p.X, p.Y) != " " {
			return 8
		}
		return 0
	}
	freeJoin := func(tip Point, box Boundary) bool {
		v := box.nearest(tip)
		return v != box.TL && v != box.BR && !isArrow(rd, canvas.Get(v.X, v.Y))
	}
	score := math.MaxInt
	var best []*geo.Point
	gridCandidates(from, to, a, m, b, func(points ...Point) {
		src, dst := points[0], points[len(points)-1]
		if c.SrcIsConnection && !freeJoin(src, from) || c.DstIsConnection && !freeJoin(dst, to) {
			return
		}
		cost := gridDistance(src, a) + gridDistance(dst, b) + penalty(src, from) + penalty(dst, to) + len(points)
		if cost >= score {
			return
		}
		drift := math.MaxInt
		for i, p := range points[1:] {
			q := points[i]
			if p == q || !canvas.IsInBounds(q.X, q.Y) || !canvas.IsInBounds(p.X, p.Y) {
				return
			}
			left, right := min(p.X, q.X), max(p.X, q.X)
			top, bottom := min(p.Y, q.Y), max(p.Y, q.Y)
			for _, box := range g.boxes {
				if left > box.BR.X || right < box.TL.X || top > box.BR.Y || bottom < box.TL.Y {
					continue
				}
				if box == from || box == to {
					return
				}
				// A wire can leave the enclosing frame of either end.
				if !box.Contains(a.X, a.Y) && !box.Contains(b.X, b.Y) {
					cost += 1024
				}
			}
			if cost >= score {
				return
			}
			drift = min(drift, gridDistance(m, Point{min(right, max(left, m.X)), min(bottom, max(top, m.Y))}))
		}
		cost += 3 * drift
		if cost < score {
			score = cost
			best = best[:0]
			for _, p := range points {
				best = append(best, geo.NewPoint(float64(p.X), float64(p.Y)))
			}
		}
	})
	if len(best) > 0 {
		if c.CenteredJunction(false) {
			g.record(c, false, from, best[0])
		}
		if c.CenteredJunction(true) {
			g.record(c, true, to, best[len(best)-1])
		}
	}
	return best
}

// Try straight bridges, elbows, and a common track near the arc midpoint.
// Transposing the grid covers vertical departures with the same rules.
func gridCandidates(from, to Boundary, a, m, b Point, consider func(...Point)) {
	for _, vertical := range []bool{false, true} {
		xy := func(p Point) Point {
			if vertical {
				return Point{p.Y, p.X}
			}
			return p
		}
		l, h, u, v := xy(from.TL), xy(from.BR), xy(to.TL), xy(to.BR)
		start, mid, end := xy(a), xy(m), xy(b)
		// Check neighboring cells on a crowded face. Bound this search
		// independently of the canvas and the number of connections.
		for _, shift := range []int{0, -1, 1, -2, 2, -3, 3} {
			sy := min(h.Y, max(l.Y, start.Y+shift))
			if lo, hi := max(l.Y, u.Y), min(h.Y, v.Y); lo < hi {
				y := min(hi, max(lo, mid.Y+shift))
				sx, ex, step := h.X+1, u.X-1, 1
				if v.X < l.X {
					sx, ex, step = l.X-1, v.X+1, -1
				}
				if step*(ex-sx) > 0 {
					consider(xy(Point{sx, y}), xy(Point{ex, y}))
					// The arc can bulge just beyond both faces. Retain
					// its centerline where a branch can attach.
					if step*(ex-sx) > 2 && (mid.Y < lo || mid.Y > hi) {
						consider(
							xy(Point{sx, y}), xy(Point{sx + step, y}),
							xy(Point{sx + step, mid.Y}), xy(Point{ex - step, mid.Y}),
							xy(Point{ex - step, y}), xy(Point{ex, y}),
						)
					}
				}
			}
			for _, dy := range []int{shift, -shift} {
				// Elbow in the open quadrant between the boxes.
				ex := min(v.X, max(u.X, end.X+dy))
				if (ex > h.X+1 || ex < l.X-1) && (sy > v.Y+1 || sy < u.Y-1) {
					sx, ty := h.X+1, v.Y+1
					if ex < l.X {
						sx = l.X - 1
					}
					if sy < u.Y {
						ty = u.Y - 1
					}
					consider(xy(Point{sx, sy}), xy(Point{ex, sy}), xy(Point{ex, ty}))
				}
				// Three segments allow both ends to leave the same side
				// (a loop or a semicircle) or opposite sides (a chord).
				for _, x := range []int{mid.X, mid.X - 1, mid.X + 1} {
					if x >= l.X-1 && x <= h.X+1 || x >= u.X-1 && x <= v.X+1 {
						continue
					}
					sx, ex := h.X+1, v.X+1
					if x < l.X {
						sx = l.X - 1
					}
					if x < u.X {
						ex = u.X - 1
					}
					ey := min(v.Y, max(u.Y, end.Y+dy))
					consider(xy(Point{sx, sy}), xy(Point{x, sy}), xy(Point{x, ey}), xy(Point{ex, ey}))
				}
				if shift == 0 {
					break
				}
			}
		}
	}
}

// Passes orders arrowless guides first, then ordinary arrows. Only
// diagrams with branches on curves need a final pass to attach those
// branches after the host has been fitted to the grid.
func (g *Grid) Passes(d *d2target.Diagram) int {
	for i := range d.Connections {
		c := &d.Connections[i]
		if !c.SrcIsConnection && !c.DstIsConnection {
			continue
		}
		if g.hosts == nil {
			g.hosts = make(map[string][]*geo.Point)
		}
		if c.SrcIsConnection {
			g.hosts[c.Src] = nil
		}
		if c.DstIsConnection {
			g.hosts[c.Dst] = nil
		}
	}
	if len(g.hosts) == 0 {
		return 2
	}
	for i := range d.Connections {
		host := &d.Connections[i]
		r := host.Route
		if !host.IsCurve && (len(r) != 2 || r[0].X == r[1].X || r[0].Y == r[1].Y) {
			delete(g.hosts, host.ID)
		}
	}
	if len(g.hosts) == 0 {
		return 2
	}
	return 3
}

func (g *Grid) Pass(c *d2target.Connection) int {
	if c.SrcIsConnection || c.DstIsConnection {
		_, src := g.hosts[c.Src]
		_, dst := g.hosts[c.Dst]
		if src || dst {
			return 2
		}
	}
	if c.SrcArrow != d2target.NoArrowhead || c.DstArrow != d2target.NoArrowhead {
		return 1
	}
	return 0
}

type joinKey struct {
	id  string
	dst bool
}

func (g *Grid) record(c *d2target.Connection, dst bool, box Boundary, p *geo.Point) {
	if g.joins == nil {
		g.joins = make(map[joinKey]Point)
	}
	g.joins[joinKey{c.ID, dst}] = box.nearest(Point{int(p.X), int(p.Y)})
}

func (g *Grid) Junction(c *d2target.Connection, dst bool) (Point, bool) {
	p, ok := g.joins[joinKey{c.ID, dst}]
	return p, ok
}

func (box Boundary) nearest(p Point) Point {
	return Point{min(box.BR.X, max(box.TL.X, p.X)), min(box.BR.Y, max(box.TL.Y, p.Y))}
}

// For a join use the closest straight run on the fitted host in place
// of a shape boundary. The same routing rules then yield a perpendicular
// approach and a dot exactly on the host, clear of its tips and bends.
func (g *Grid) hostRun(id string, at Point) Boundary {
	var best Boundary
	cost := math.MaxInt
	host := g.hosts[id]
	for i := 1; i < len(host); i++ {
		a, b := host[i-1], host[i]
		box := Boundary{
			TL: Point{int(min(a.X, b.X)), int(min(a.Y, b.Y))},
			BR: Point{int(max(a.X, b.X)), int(max(a.Y, b.Y))},
		}
		if max(box.BR.X-box.TL.X, box.BR.Y-box.TL.Y) < 2 {
			continue
		}
		if d := gridDistance(at, box.nearest(at)); d < cost {
			best, cost = box, d
		}
	}
	return best
}
