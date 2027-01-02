package channels

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

const (
	shortcutLimit      = 384
	minShortcutSegment = 15.0
)

type cellObstacle struct {
	rect
	body *cell
}

// Shared by the direct-route search and the final pass over consecutive turns.
type routeScene struct {
	blocks []cellObstacle
	lines  []polyline
	points int
}

type polyline struct {
	bounds                      rect
	path                        []rect
	first, last                 geo.Point
	moving, bareFirst, bareLast bool
}

func (p *plan) local(q *geo.Point) geo.Point {
	x, y := p.axes(q.X, q.Y)
	if p.reverse {
		y = p.root.h - y
	}
	return geo.Point{X: x, Y: y}
}

func segmentBox(a, b geo.Point) rect {
	return rect{min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y)}
}

func (p *plan) line(w *wire, segments []rect) polyline {
	pts := w.edge.Points
	a := p.local(pts[0])
	l := polyline{first: a, bounds: segmentBox(a, a), moving: w.edge.MovingIcon.Footprint != 0}
	for _, pt := range pts[1:] {
		b := p.local(pt)
		segments = append(segments, segmentBox(a, b))
		l.bounds.x = min(l.bounds.x, b.X)
		l.bounds.y = min(l.bounds.y, b.Y)
		l.bounds.r = max(l.bounds.r, b.X)
		l.bounds.b = max(l.bounds.b, b.Y)
		a = b
	}
	l.bareFirst, l.bareLast = !w.edge.HasSourceArrow(), !w.edge.HasTargetArrow()
	l.path, l.last = segments, a
	if w.reversed {
		l.first, l.last = l.last, l.first
		l.bareFirst, l.bareLast = l.bareLast, l.bareFirst
	}
	return l
}

func (p *plan) blockers() []cellObstacle {
	blocks := make([]cellObstacle, 0, len(p.cells))
	for i := 1; i < len(p.cells); i++ {
		v := &p.cells[i]
		n := v.node
		blocks = append(blocks, cellObstacle{rect{v.x - v.w/2 - v.left, v.y - v.top, v.x + v.w/2 + v.right, v.y + v.h + v.bottom}, v})
		decorations(n, func(b rect) {
			a := p.local(&geo.Point{X: b.x, Y: b.y})
			z := p.local(&geo.Point{X: b.r, Y: b.b})
			blocks = append(blocks, cellObstacle{segmentBox(a, z), nil})
		})
	}
	return blocks
}

func (s rect) crosses(o rect) bool {
	return s.hits(o, -.01)
}

func (s rect) parallelOverlap(o rect) bool {
	// Clipping a sloped shape rounds a terminal by up to half a
	// pixel. The shaft beside a frame port is still parallel.
	const tolerance = layoutgraph.AxisAlignmentTolerance
	if math.Abs(s.r-s.x) <= tolerance && math.Abs(o.r-o.x) <= tolerance {
		return math.Abs(s.x-o.x) < 6 && min(s.b, o.b)-max(s.y, o.y) > 2
	}
	return math.Abs(s.b-s.y) <= tolerance && math.Abs(o.b-o.y) <= tolerance && math.Abs(s.y-o.y) < 6 && min(s.r, o.r)-max(s.x, o.x) > 2
}

// After fitting all the frames, some connections have a clear line of
// sight through several different scopes. Remove their detours only when
// the simplified path clears the actual boxes, titles, ports and shafts.
func (p *plan) shortcuts(routes *routeScene) error {
	points, labels := 0, 0
	for i := range p.wires {
		w := &p.wires[i]
		if len(w.path) == 0 {
			return nil
		}
		points += len(w.edge.Points)
		if w.edge.Label != nil {
			labels++
		}
	}
	if points == 2*len(p.wires) || len(p.wires) > shortcutLimit && !p.hasShortStep(points) {
		return nil
	}
	blocks := p.blockers()
	lines := make([]polyline, len(p.wires))
	segments := make([]rect, points)
	for i := range p.wires {
		lines[i] = p.line(&p.wires[i], segments[:0])
		segments = segments[len(lines[i].path):]
	}
	*routes = routeScene{blocks: blocks, lines: lines, points: points}
	if len(p.wires) > shortcutLimit {
		return nil
	}
	// First give every wire a chance at a direct route. Once those
	// paths are fixed, simplify the detours between sibling frames.
	// Doing both in one pass can block a later straight connection.
	for pass := range 2 {
		for i := range p.wires {
			w := &p.wires[i]
			if pass == 1 && (len(lines[i].path) < 4 || w.start == w.from || w.end == w.to ||
				w.edge.HasTableColumn() || w.edge.MovingIcon.Footprint != 0) {
				continue
			}
			if !p.canShorten(w) || len(w.start.node.LoopOffsets) > 0 || len(w.end.node.LoopOffsets) > 0 {
				continue
			}
			c := shortcutSearch{
				p: p, w: w, i: i, lines: lines, blocks: blocks,
				best: len(lines[i].path) + 1, extend: pass == 1,
			}
			if err := c.improve(labels, points); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *plan) canShorten(w *wire) bool {
	e := w.edge
	return w.enter == nil && w.leave == nil && !(e.HasTableColumn() && p.horizontal) &&
		e.SourceArrowheadLabel == nil && e.TargetArrowheadLabel == nil && !e.IsInvisible
}

// Keep the baseline and candidate in channel coordinates. Only convert
// and commit the best path once all its trials have passed the checks.
type shortcutSearch struct {
	p               *plan
	w               *wire
	i               int
	lines           []polyline
	blocks          []cellObstacle
	best, crossings int
	candidate       [5]geo.Point
	changed, extend bool
	err             error
}

func (c *shortcutSearch) improve(labels, points int) error {
	w, i, p, lines := c.w, c.i, c.p, c.lines
	e, a, b, line := w.edge, w.start, w.end, lines[i]
	reserved := false
	for _, l := range w.path {
		reserved = reserved || l.band
	}
	top, bottom := a.y+a.h, b.y
	if reserved && w.needsStrip || bottom-top < 24 {
		return nil
	}
	if err := p.guard.Add(int64(len(line.path)) * int64(points+len(lines))); err != nil {
		return err
	}

	overlap := false
	for j, o := range lines {
		if i == j || !line.bounds.hits(o.bounds, 1) {
			continue
		}
		for _, u := range line.path {
			for _, v := range o.path {
				if u.parallelOverlap(v) {
					overlap = true
					c.crossings += 2
				}
				if u.crosses(v) {
					c.crossings++
				}
			}
		}
	}
	// When most edges are captioned, a side exit consumes space
	// needed by the adjacent captions and can force a new strip.
	sideLane := len(w.path) > 1 && len(line.path) >= 5 &&
		(a == w.from || len(w.from.children) <= 1) &&
		(b == w.to || len(w.to.children) <= 1) &&
		(labels == 0 || labels*2 <= len(p.wires) && a.parent != b.parent)
	if reserved && c.crossings < 2 && !sideLane {
		return nil
	}
	if c.extend {
		c.direct(overlap)
		if c.best > 3 {
			c.extendLane()
		}
	} else if e.HasTableColumn() {
		c.table()
	} else {
		c.direct(overlap)
		if sideLane && c.best > 4 {
			c.side()
		}
		if c.crossings > 0 {
			c.around()
		}
	}
	if c.err != nil || !c.changed || reserved && c.crossings > 0 {
		return c.err
	}
	e.Points = c.points()
	lines[i] = p.line(w, line.path[:0:len(line.path)])
	return nil
}

func (c *shortcutSearch) points() []*geo.Point {
	p, w := c.p, c.w
	e, a, b := w.edge, w.start, w.end
	best := c.best
	pts := make([]*geo.Point, best)
	for j, q := range c.candidate[:best] {
		pts[j] = p.point(q.X, q.Y)
	}
	pts[0] = hierarchy.ClipToNodeShape(a.node, pts[0], pts[1])
	pts[best-1] = hierarchy.ClipToNodeShape(b.node, pts[best-1], pts[best-2])
	if e.From != a.node {
		slices.Reverse(pts)
	}
	return pts
}

func (c *shortcutSearch) try(path ...geo.Point) {
	moving := c.w.edge.MovingIcon.Footprint != 0
	if c.err != nil || len(path) >= c.best && c.crossings == 0 || moving && len(path) > 2 {
		return
	}
	p, i, lines, blocks := c.p, c.i, c.lines, c.blocks
	a, b := c.w.start, c.w.end
	// Bound every attempted path, including a rejected detour. Only
	// intersect segments on lines whose bounding boxes overlap.
	if c.err = p.guard.Add(int64(len(path)-1)*int64(len(blocks)) + int64(len(lines))); c.err != nil {
		return
	}
	clearance, spacing := 9., 15.
	if moving {
		clearance = layoutgraph.MinRouteNodeClearance
		spacing = 2 * clearance
	}
	var buf [4]rect
	segs := buf[:len(path)-1]
	bounds := segmentBox(path[0], path[len(path)-1])
	for k, v := range path[1:] {
		s := segmentBox(path[k], v)
		segs[k] = s
		bounds.x = min(bounds.x, s.x)
		bounds.y = min(bounds.y, s.y)
		bounds.r = max(bounds.r, s.r)
		bounds.b = max(bounds.b, s.b)
		if s.r-s.x+s.b-s.y < minShortcutSegment {
			return
		}
		for _, o := range blocks {
			if !s.hits(o.rect, clearance) {
				continue
			}
			if o.body == nil || !o.body.encloses(a) && !o.body.encloses(b) {
				return
			}
		}
	}
	// A nominal port may move along the ray on a sloped face.
	// Check separation where the marker will actually be drawn.
	tip := func(v *cell, a, b geo.Point) geo.Point {
		if v.node.Shape.IsRectangular() {
			return a
		}
		q := p.local(hierarchy.ClipToNodeShape(v.node, p.point(a.X, a.Y), p.point(b.X, b.Y)))
		bounds.x, bounds.r = min(bounds.x, q.X), max(bounds.r, q.X)
		bounds.y, bounds.b = min(bounds.y, q.Y), max(bounds.b, q.Y)
		return q
	}
	first, last := tip(a, path[0], path[1]), tip(b, path[len(path)-1], path[len(path)-2])
	count := 0
	for j, o := range lines {
		if i == j || !bounds.hits(o.bounds, max(16, spacing)) {
			continue
		}
		for _, pt := range [...]geo.Point{o.first, o.last} {
			if math.Abs(pt.X-first.X)+math.Abs(pt.Y-first.Y) < spacing || math.Abs(pt.X-last.X)+math.Abs(pt.Y-last.Y) < spacing {
				return
			}
		}
		if c.err = p.guard.Add(int64(len(segs) * len(o.path))); c.err != nil {
			return
		}
		for _, s := range segs {
			for _, v := range o.path {
				if s.parallelOverlap(v) {
					return
				}
				if s.crosses(v) {
					// Preserve the order of branches at a shared endpoint.
					t := &p.wires[j]
					if c.extend && (t.start == a || t.end == a || t.start == b || t.end == b) {
						return
					}
					count++
					if count > c.crossings {
						return
					}
				}
			}
		}
	}
	if count < c.crossings || count == c.crossings && len(path) < c.best {
		c.crossings, c.best = count, len(path)
		c.changed = true
		copy(c.candidate[:], path)
	}
}

func xy(x, y float64) geo.Point { return geo.Point{X: x, Y: y} }

func faceSpan(v *cell) float64 {
	if !v.node.Shape.IsRectangular() {
		return v.w * .22
	}
	return max(0, v.w/2-12)
}

func (c *shortcutSearch) table() {
	w, line := c.w, c.lines[c.i]
	e, a, b := w.edge, w.start, w.end
	// Table rows fix the two y coordinates, but adjacent
	// side lanes often have room to share a single x.
	first, last := line.first, line.last
	start, end := w.column(a) != nil, w.column(b) != nil
	if start && end {
		one, two := line.path[0], line.path[len(line.path)-1]
		if e.From != a.node {
			one, two = two, one
		}
		x, y := one.x+one.r-first.X, two.x+two.r-last.X
		for _, z := range [...]float64{(x + y) / 2, x, y} {
			if (z-first.X)*(first.X-a.x) > 0 && (z-last.X)*(last.X-b.x) > 0 {
				c.try(first, xy(z, first.Y), xy(z, last.Y), last)
			}
		}
	} else if start && (last.X-first.X)*(first.X-a.x) > 0 {
		c.try(first, xy(last.X, first.Y), last)
	} else if end && (first.X-last.X)*(last.X-b.x) > 0 {
		c.try(first, xy(first.X, last.Y), last)
	}
}

func (c *shortcutSearch) direct(overlap bool) {
	p, line := c.p, c.lines[c.i]
	a, b := c.w.start, c.w.end
	top, bottom := a.y+a.h, b.y
	al, bl := faceSpan(a), faceSpan(b)
	lo, hi := max(a.x-al, b.x-bl), min(a.x+al, b.x+bl)
	moving := c.w.edge.MovingIcon.Footprint != 0
	if overlap && len(line.path) == 3 {
		mid := line.path[1].y
		for _, delta := range [...]float64{-8, 8, -14, 14} {
			if math.Abs(line.first.X+delta-a.x) <= al {
				x, y := line.first.X+delta, line.last.X
				c.try(xy(x, top), xy(x, mid), xy(y, mid), xy(y, bottom))
			}
			if math.Abs(line.last.X+delta-b.x) <= bl {
				x, y := line.first.X, line.last.X+delta
				c.try(xy(x, top), xy(x, mid), xy(y, mid), xy(y, bottom))
			}
		}
	}
	if lo <= hi {
		for _, x := range [...]float64{(lo + hi) / 2, line.first.X, line.last.X, a.x, b.x, lo, hi} {
			if x >= lo && x <= hi {
				c.try(xy(x, top), xy(x, bottom))
			}
			if c.best == 2 && c.crossings == 0 {
				break
			}
		}
	}
	if !moving && c.best >= 3 && (c.best > 3 || c.crossings > 0) {
		for _, x := range [...]float64{b.x, line.last.X, b.x + math.Copysign(bl, b.x-a.x)} {
			if !a.node.Shape.IsRectangular() || a.parent != p.root && a.parent != b.parent || math.Abs(x-b.x) > bl || math.Abs(x-a.x) < a.w/2+16 {
				continue
			}
			y := a.y + a.h/2
			c.try(xy(a.x+math.Copysign(a.w/2, x-a.x), y), xy(x, y), xy(x, bottom))
		}
		for _, x := range [...]float64{a.x, line.first.X, a.x + math.Copysign(al, a.x-b.x)} {
			if !b.node.Shape.IsRectangular() || b.parent != p.root && a.parent != b.parent || math.Abs(x-a.x) > al || math.Abs(x-b.x) < b.w/2+16 {
				continue
			}
			y := b.y + b.h/2
			c.try(xy(x, top), xy(x, y), xy(b.x+math.Copysign(b.w/2, x-b.x), y))
		}
	}
	if c.best > 3 && len(line.path) >= 4 {
		for _, s := range line.path {
			if s.y != s.b || s.y <= top+20 || s.y >= bottom-20 {
				continue
			}
			if math.Abs(line.first.X-a.x) <= al && math.Abs(line.last.X-b.x) <= bl {
				c.try(xy(line.first.X, top), xy(line.first.X, s.y), xy(line.last.X, s.y), xy(line.last.X, bottom))
			}
			c.try(xy(a.x, top), xy(a.x, s.y), xy(b.x, s.y), xy(b.x, bottom))
		}
	}
}

func (c *shortcutSearch) side() {
	line := c.lines[c.i]
	a, b := c.w.start, c.w.end
	if len(line.path) == 4 {
		turn := line.path[1]
		if turn.y != turn.b {
			turn = line.path[2]
		}
		if turn.y != turn.b || turn.r-turn.x >= minShortcutSegment {
			return
		}
	}
	// A skip over several ranks may already have a clear lane
	// to one side of both endpoints. Continue that lane along
	// the exposed side faces, avoiding two redundant corners.
	if a.node.Shape.IsRectangular() && b.node.Shape.IsRectangular() {
		for _, seg := range line.path {
			if seg.x != seg.r {
				continue
			}
			x := seg.x
			dir := math.Copysign(1, x-a.x)
			aa, bb := a.x+dir*a.w/2, b.x+dir*b.w/2
			if len(line.path) == 4 {
				// The final pass can let an outside lane move a
				// little farther out to clear both side ports.
				if (x-aa)*dir < -minShortcutSegment || (x-bb)*dir < -minShortcutSegment {
					continue
				}
				x = dir * max(x*dir, max(aa*dir, bb*dir)+layoutgraph.MinPortClearance)
				if dir*x < max(0, dir*c.p.root.w)+12 {
					continue
				}
			}
			if (x-aa)*dir < minShortcutSegment || (x-bb)*dir < minShortcutSegment {
				continue
			}
			for _, inset := range [...]float64{0, 1, -1} {
				y := a.y + a.h/2 + inset*max(0, a.h/2-16)
				z := b.y + b.h/2 - inset*max(0, b.h/2-16)
				c.try(xy(aa, y), xy(x, y), xy(x, z), xy(bb, z))
				if c.best <= 4 {
					break
				}
			}
			if c.best <= 4 {
				break
			}
		}
	}
}

func (c *shortcutSearch) around() {
	w, line, p := c.w, c.lines[c.i], c.p
	a, b := w.start, w.end
	bottom := b.y
	al, bl := faceSpan(a), faceSpan(b)
	// A long edge from the outside of a rank can follow the
	// margin of its frame instead of cutting through the fan.
	// Use only the exposed side and stay inside that frame.
	if (c.crossings >= 2 || c.crossings > 0 && len(line.path) >= 7) && len(p.wires) < 100 && len(w.from.parent.rows) > 2 && a.node.Shape.IsRectangular() && b.node.Shape.IsRectangular() {
		f := w.from.parent
		x0, x1, top, base := f.x-f.w/2+24, f.x+f.w/2-24, f.y+24, f.y+f.h-24
		if f == p.root && f.node == nil {
			x0, x1, top, base = -28, p.root.w+28, -28, p.root.h+28
		}
		for _, inset := range [...]float64{0, 16, -10} {
			for _, dir := range [...]float64{-1, 1} {
				x := x0
				if dir > 0 {
					x = x1
				}
				x -= inset * dir
				top, base := top+inset, base-inset
				aa, bb := xy(a.x+dir*a.w/2, a.y+a.h/2), xy(b.x+dir*b.w/2, b.y+b.h/2)
				if (x-aa.X)*dir > 15 && (x-bb.X)*dir > 15 {
					c.try(aa, xy(x, aa.Y), xy(x, bb.Y), bb)
					if c.crossings > 0 && base > b.y+b.h+15 {
						c.try(aa, xy(x, aa.Y), xy(x, base), xy(b.x, base), xy(b.x, b.y+b.h))
					}
					if c.crossings > 0 && w.from != a && w.to != b && w.to.rank > w.from.rank+1 {
						// Two nested endpoints can leave their own frames before
						// the other departures, then follow the common margin.
						u, v := a.x+dir*al, b.x+dir*bl
						head, tail := w.from.y-24, w.to.y+w.to.h+24
						if head > top {
							c.try(xy(u, a.y), xy(u, head), xy(x, head), xy(x, bb.Y), bb)
						}
						if tail < base {
							c.try(aa, xy(x, aa.Y), xy(x, tail), xy(v, tail), xy(v, b.y+b.h))
						}
					}
					if c.crossings > 0 && top < a.y-15 {
						c.try(xy(a.x, a.y), xy(a.x, top), xy(x, top), xy(x, bb.Y), bb)
					}
				}
			}
		}
	}
	// Let a feedback branch around a rank of frames return through
	// the gap in the center of the fan.
	if c.crossings >= 2 && line.last.Y == bottom {
		if x, tick, ok := p.returns.track(w); ok {
			c.try(xy(a.x, a.y), xy(a.x, tick), xy(x, tick), xy(x, bottom))
			for _, dir := range [...]float64{-1, 1} {
				y := a.y + a.h/2
				u := a.x + dir*a.w/2
				c.try(xy(u, y), xy(u+dir*24, y), xy(u+dir*24, tick), xy(x, tick), xy(x, bottom))
			}
		}
	}
	// An outer connection in a complete pair of ranks can go
	// around the drawing, removing several intersections with a
	// single extra corner. Only the exposed sides of the outermost
	// cells are available. Never leave an enclosing container.
	if c.crossings >= 2 && p.root.node == nil && a.parent == p.root && b.parent == p.root && len(p.root.rows) == 2 && len(a.after) > 1 && len(b.before) > 1 {
		switch {
		case a.order == 0 && b.order == len(p.root.rows[1].cells)-1:
			x, y := p.root.w+28, -28.
			c.try(xy(a.x, a.y), xy(a.x, y), xy(x, y), xy(x, b.y+b.h/2), xy(b.x+b.w/2, b.y+b.h/2))
		case a.order == len(p.root.rows[0].cells)-1 && b.order == 0:
			x, y := -28., p.root.h+28
			c.try(xy(a.x-a.w/2, a.y+a.h/2), xy(x, a.y+a.h/2), xy(x, y), xy(b.x, y), xy(b.x, b.y+b.h))
			c.try(xy(a.x, a.y), xy(a.x, -52), xy(x, -52), xy(x, b.y+b.h/2), xy(b.x-b.w/2, b.y+b.h/2))
		}
	}
}

// The lane between two frames can run straight to the side of a box.
// Preserve the far end of the path when only the near end can move.
func (c *shortcutSearch) extendLane() {
	a, b := c.w.start, c.w.end
	line := c.lines[c.i]
	top, bottom := a.y+a.h, b.y
	al, bl := faceSpan(a), faceSpan(b)
	for _, s := range line.path {
		if s.x != s.r || s.y >= bottom || s.b <= top {
			continue
		}
		if port, bend, ok := sideExit(a, s.x); ok {
			if math.Abs(bend.X-b.x) <= bl {
				c.try(port, bend, xy(bend.X, bottom))
			}
			if s.b <= bottom-minShortcutSegment && math.Abs(line.last.X-b.x) <= bl {
				c.try(port, bend, xy(bend.X, s.b), xy(line.last.X, s.b), xy(line.last.X, bottom))
			}
		}
		if port, bend, ok := sideExit(b, s.x); ok {
			if math.Abs(bend.X-a.x) <= al {
				c.try(xy(bend.X, top), bend, port)
			}
			if s.y >= top+minShortcutSegment && math.Abs(line.first.X-a.x) <= al {
				c.try(xy(line.first.X, top), xy(line.first.X, s.y), xy(bend.X, s.y), bend, port)
			}
		}
		if c.best <= 3 && c.crossings == 0 {
			break
		}
	}
}

// Move a close lane just enough to clear the marker. The caller still
// tests the entire replacement against the other paths and obstacles.
func sideExit(v *cell, lane float64) (port, bend geo.Point, ok bool) {
	if !v.node.Shape.IsRectangular() || math.Abs(lane-v.x) <= v.w/2 {
		return port, bend, false
	}
	port = xy(v.x+math.Copysign(v.w/2, lane-v.x), v.y+v.h/2)
	if math.Abs(lane-port.X) < minShortcutSegment {
		lane = port.X + math.Copysign(minShortcutSegment, lane-port.X)
	}
	return port, xy(lane, port.Y), true
}
