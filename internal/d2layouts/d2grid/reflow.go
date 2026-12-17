package d2grid

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// routeStretch records the tracks of a measured panel before its parent
// assigns the final size. Reusing those paths keeps bends in their gutters
// and labels on the same side of the same segment. Routing across the whole
// parent again could send a local call through its title or another panel.
type routeStretch struct {
	x, y           routeAxis
	inset          []*d2graph.Object
	loops          map[*d2graph.Object]*geo.Box
	dx, dy         float64
	turns          []projectedTurn
	automaticNames bool
}

type routeBand struct {
	lo, hi, shift, growth float64
	fit                   bool
}

type routeAxis []routeBand

func (p *Placement) measureRoutes(x, y []float64, dx, dy float64) *routeStretch {
	if len(p.children) > 0 || len(p.cross) > 0 {
		return nil
	}
	var loops map[*d2graph.Object]*geo.Box
	for _, e := range p.direct {
		if len(e.Route) < 2 || e.IsCurve || e.Attributes.LabelPosition != nil || e.HasIcon() ||
			e.SrcEdge != nil || e.DstEdge != nil || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
			return nil
		}
		// A fixed-size shape can move inside its slot. Its loop belongs
		// to the shape, even when the loop passes through another track.
		if e.Src == e.Dst && !plainCell(e.Src) && loops[e.Src] == nil {
			if loops == nil {
				loops = make(map[*d2graph.Object]*geo.Box)
			}
			loops[e.Src] = e.Src.Box.Copy()
		}
	}
	return &routeStretch{loops: loops, x: p.gd.routeAxis(x, true), y: p.gd.routeAxis(y, false), dx: dx, dy: dy}
}

// A shape with a fixed aspect ratio can grow sideways when only the other
// dimension of its track grew. Project the old sides through the same
// transformation as the bends. Preserve the center and natural size.
func (r *routeStretch) keepLanes(o *d2graph.Object, before geo.Box, slot slotBounds, dx, dy float64, edges []*d2graph.Edge) {
	x, y := before.TopLeft.X, before.TopLeft.Y
	if len(edges) <= 64 && len(r.inset) < 128 {
		r.inset = append(r.inset, o)
	}
	w, h := o.Width, o.Height
	if slot.insetX > 0 && w > before.Width {
		mid := x + dx + w/2 - r.dx
		w = min(w, max(before.Width, 2*min(mid-r.x.project(x), r.x.project(x+before.Width)-mid)))
	}
	if slot.insetY > 0 && h > before.Height {
		mid := y + dy + h/2 - r.dy
		h = min(h, max(before.Height, 2*min(mid-r.y.project(y), r.y.project(y+before.Height)-mid)))
	}
	if w == o.Width && h == o.Height {
		return
	}
	if !r.laneInBox(o, dx, dy, edges) {
		return
	}
	o.Width, o.Height = w, h
	fitGridAspectRatio(o, before.Width, before.Height)
}

// Unused space is available to the cell. Bound the search on dense
// panels by preserving the existing lanes when there are too many.
func (r *routeStretch) laneInBox(o *d2graph.Object, dx, dy float64, edges []*d2graph.Edge) bool {
	if len(edges) > 64 {
		return true
	}
	box := *o.Box
	box.TopLeft = geo.NewPoint(o.TopLeft.X+dx, o.TopLeft.Y+dy)
	for _, e := range edges {
		if e.Src == o || e.Dst == o || len(e.Route) > 64 {
			return true
		}
		a := r.point(e.Route[0])
		for _, q := range e.Route[1:] {
			b := r.point(q)
			if hitsLoopStrip(box, geo.Segment{Start: a, End: b}) {
				return true
			}
			a = b
		}
	}
	return false
}

// Record the old track boundaries in diagram coordinates. Mapped tracks
// keep their local coordinates even after injection into the parent.
func (gd *gridDiagram) routeAxis(offsets []float64, horizontal bool) routeAxis {
	if offsets == nil {
		return nil
	}
	slot := func(j int) (int, float64, float64) {
		i, _, size := gd.span(j, horizontal)
		start := gd.objects[j].TopLeft
		at := start.X
		if !horizontal {
			at = start.Y
		}
		if gd.slots != nil {
			s := gd.slots[j]
			if horizontal {
				at -= s.insetX
				size = s.width
			} else {
				at -= s.insetY
				size = s.height
			}
		}
		return i, at, size
	}
	var bands routeAxis
	if m := gd.mapped; m != nil {
		tracks := m.x
		if !horizontal {
			tracks = m.y
		}
		i, start, _ := slot(0)
		origin := start - tracks[i].start
		bands = make(routeAxis, len(tracks))
		for j, t := range tracks {
			bands[j].lo, bands[j].hi = origin+t.start, origin+t.end
		}
	} else {
		rows, cols := gd.occupiedDimensions()
		n := cols
		if !horizontal {
			n = rows
		}
		bands = make(routeAxis, n)
		for j := range gd.objects {
			i, at, size := slot(j)
			bands[i].lo, bands[i].hi = at, at+size
		}
	}
	for i := range bands {
		bands[i].shift = offsets[i]
		bands[i].growth = offsets[i+1] - offsets[i]
	}
	// A fitted object stays centered in a single expanded track.
	// Translate its interior ports by the same distance.
	if gd.slots != nil {
		allSpan, hasFit := len(bands) > 1, false
		for j, o := range gd.objects {
			s := o.GridSizing
			i, n, _ := gd.span(j, horizontal)
			allSpan = allSpan && n == len(bands)
			if o.Shape.Value == d2target.ShapePerson || gridAspectLimit(o.Shape.Value) == 1 || s != nil && (horizontal && s.FitWidth || !horizontal && s.FitHeight) {
				hasFit = true
				if n == 1 {
					bands[i].fit = true
				}
			}
		}
		// If every cell spans the whole axis, no interior boundary
		// divides the ports of a fitted shape.
		if allSpan && hasFit {
			n := len(bands)
			return routeAxis{{lo: bands[0].lo, hi: bands[n-1].hi, fit: true, growth: offsets[n] - offsets[0], shift: offsets[0]}}
		}
	}
	return bands
}

func (a routeAxis) index(v float64) int {
	return sort.Search(len(a), func(i int) bool { return a[i].hi >= v })
}

// Gutters translate rigidly. Inside a track the displacement varies
// linearly between its two edges, except for a centered fitted cell.
func (a routeAxis) project(v float64) float64 {
	if len(a) == 0 {
		return v
	}
	i := a.index(v)
	if i == len(a) {
		last := a[i-1]
		return v + last.shift + last.growth
	}
	b := a[i]
	if v <= b.lo {
		return v + b.shift
	}
	if b.fit && v < b.hi {
		return v + b.shift + b.growth/2
	}
	return v + b.shift + (v-b.lo)*b.growth/(b.hi-b.lo)
}

func (r *routeStretch) point(p *geo.Point) *geo.Point {
	return geo.NewPoint(r.dx+r.x.project(p.X), r.dy+r.y.project(p.Y))
}

// A fitted shape moves with the center of its entire span. An orthogonal
// lane passing the shape may move with just one of the tracks underneath.
// Keep the lane alongside the new outline, inside both endpoint faces.
func (r *routeStretch) clearSpans(e *d2graph.Edge, path geo.Route) {
	if len(r.inset) == 0 || len(path) > 64 || e.Src == e.Dst {
		return
	}
	for i, b := range path[1:] {
		a := path[i]
		horizontal := a.Y == b.Y
		if !horizontal && a.X != b.X {
			continue
		}
		at, x, y := a.Y, a.X, b.X
		if !horizontal {
			at, x, y = a.X, a.Y, b.Y
		}
		// A translated segment cannot leave a face or reverse a turn.
		fits := func(slot float64, n *d2graph.Object, next int) bool {
			if next < 0 || next >= len(path) {
				lo, hi := loopSpan(n.Box, horizontal)
				return slot >= lo+4 && slot <= hi-4
			}
			stop := path[next].X
			if horizontal {
				stop = path[next].Y
			}
			return (at-stop)*(slot-stop) > 0
		}
		for _, o := range r.inset {
			if o == e.Src || o == e.Dst {
				continue
			}
			lo, hi := loopSpan(o.Box, horizontal)
			l, h := loopSpan(o.Box, !horizontal)
			if at <= lo || at >= hi || min(x, y) >= h || max(x, y) <= l {
				continue
			}
			// Prefer the nearer side, leaving space for the outline and shaft.
			lo -= 8
			hi += 8
			if at-lo > hi-at {
				lo, hi = hi, lo
			}
			for _, slot := range [...]float64{lo, hi} {
				if fits(slot, e.Src, i-1) && fits(slot, e.Dst, i+2) {
					if horizontal {
						a.Y, b.Y = slot, slot
					} else {
						a.X, b.X = slot, slot
					}
					at = slot
					break
				}
			}
		}
	}
}

// A diagonal crossing several tracks can cut a corner if only its ends
// move. Split at the crossed boundaries, leaving room for the arrowheads.
func (a routeAxis) breaks(ts []float64, u, v float64) ([]float64, bool) {
	// Bound the work even if many diagonals cross a very wide grid.
	start := a.index(min(u, v))
	for i := start; i < len(a) && a[i].lo < max(u, v); i++ {
		if i-start >= 64 {
			return nil, false
		}
		b := a[i]
		if b.growth == 0 {
			continue
		}
		for _, at := range [...]float64{b.lo, b.hi} {
			if t := (at - u) / (v - u); t > 0 && t < 1 {
				ts = append(ts, t)
			}
		}
	}
	return ts, true
}

func (r *routeStretch) diagonal(path, old geo.Route, reach float64, e *d2graph.Edge) (geo.Route, []float64) {
	a, b := old[0], old[1]
	ts, ok := r.x.breaks(nil, a.X, b.X)
	if !ok {
		return nil, nil
	}
	ts, ok = r.y.breaks(ts, a.Y, b.Y)
	if !ok {
		return nil, nil
	}
	if len(ts) == 0 {
		return path, nil
	}
	xsort.Ordered(ts)
	last := path[1]
	path = path[:1]
	kept := ts[:0]
	for _, t := range ts {
		q := r.point(a.Interpolate(b, t))
		prev := path[len(path)-1]
		// Keep close interior bends on either side of a narrow gap.
		// Once clear of the endpoint boxes only the first and last
		// segments have to fit a marker.
		spacing := 1.
		if e.Src.Box.Contains(prev) || e.Dst.Box.Contains(q) {
			spacing = reach
		}
		if math.Hypot(q.X-prev.X, q.Y-prev.Y) > spacing &&
			math.Hypot(q.X-path[0].X, q.Y-path[0].Y) > reach &&
			math.Hypot(q.X-last.X, q.Y-last.Y) > reach {
			path = append(path, q)
			kept = append(kept, t)
		}
	}
	return append(path, last), kept
}

// Find the first outline hit along a projected segment. The box
// intersections are in side order, and a ray may reach the shape
// beyond the segment when it passes through an empty corner.
func projectedHit(n *d2graph.Object, from, to *geo.Point, reach float64) *geo.Point {
	if n.Box.Contains(from) {
		return nil
	}
	hits := n.Box.Intersections(geo.Segment{Start: from, End: to})
	if len(hits) == 0 {
		return nil
	}
	at := hits[0]
	for _, pt := range hits[1:] {
		if math.Hypot(pt.X-from.X, pt.Y-from.Y) < math.Hypot(at.X-from.X, at.Y-from.Y) {
			at = pt
		}
	}
	q, ok := shape.TraceBorderHit(n.ToShape(), at, from)
	if !ok || (to.X-q.X)*(from.X-q.X)+(to.Y-q.Y)*(from.Y-q.Y) >= 0 || math.Hypot(q.X-from.X, q.Y-from.Y) < reach {
		return nil
	}
	return q
}

// A track boundary can put an intermediate segment across
// the cell before the projected turn. A bare line can stop
// there without moving a caption anchored on a later segment.
func trimProjectedRoute(e *d2graph.Edge, path geo.Route, reach float64) geo.Route {
	for _, first := range [...]bool{true, false} {
		node := e.Dst
		if first {
			node = e.Src
		}
		if plainCell(node) {
			continue
		}
		for k := 0; k+2 < len(path); k++ {
			i, j := k, k+1
			if first {
				i, j = len(path)-1-k, len(path)-2-k
			}
			if !throughCell(geo.Route{path[i], path[j]}, node.Box) {
				continue
			}
			if q := projectedHit(node, path[i], path[j], reach); q != nil {
				path[j] = q
				if first {
					path = path[j:]
				} else {
					path = path[:j+1]
				}
				break
			}
		}
	}
	return path
}

// Turn into the nearer face if the projected lane misses a fitted cell.
// For a diagonal, retain its old port as a bend when projecting it outside
// the cell. A shortcut to the center can now cut across another row.
func (r *routeStretch) attachRoute(path geo.Route, e *d2graph.Edge, first bool, reach float64) (geo.Route, bool) {
	n, arrow := e.Src, e.SrcArrow
	i, j := 0, 1
	if !first {
		n, arrow = e.Dst, e.DstArrow
		i = len(path) - 1
		j = i - 1
	}
	a, b := path[i], path[j]
	x, y := n.TopLeft.X, n.TopLeft.Y
	outside := a.Y == b.Y && (a.Y < y || a.Y > y+n.Height) ||
		a.X == b.X && (a.X < x || a.X > x+n.Width)
	var port *geo.Point
	if a.X != b.X && a.Y != b.Y && !plainCell(n) {
		switch {
		case x <= a.X && a.X <= x+n.Width && (a.Y < y-reach || a.Y > y+n.Height+reach):
			port = geo.NewPoint(a.X, y+n.Height/2)
		case y <= a.Y && a.Y <= y+n.Height && (a.X < x-reach || a.X > x+n.Width+reach):
			port = geo.NewPoint(x+n.Width/2, a.Y)
		}
	}
	if outside {
		corner := *a
		mid := n.Center()
		// Approach the near half of the new face, leaving the
		// middle free for calls from the opposite direction.
		point := e.Route[0]
		if !first {
			point = e.Route[len(e.Route)-1]
		}
		t := r.turnOffset(point)
		if t == 0 && r.automaticNames && n.HasOutsideBottomLabel() {
			t = .25
		}
		if t > 0 {
			if a.Y == b.Y {
				mid.X += math.Copysign(n.Width*t, b.X-a.X)
			} else {
				mid.Y += math.Copysign(n.Height*t, b.Y-a.Y)
			}
		}
		if a.Y == b.Y {
			corner.X = mid.X
			if a.Y < y {
				mid.Y = y
			} else {
				mid.Y = y + n.Height
			}
		} else {
			corner.Y = mid.Y
			if a.X < x {
				mid.X = x
			} else {
				mid.X = x + n.Width
			}
		}
		gap := math.Hypot(corner.X-mid.X, corner.Y-mid.Y)
		if gap >= reach || gap > 0 && len(path) > 2 {
			// If the last elbow is too close for an arrowhead,
			// back up along the preceding segment.
			if arrow && gap < reach {
				if corner.X == mid.X {
					corner.Y = mid.Y + math.Copysign(reach+1, corner.Y-mid.Y)
					b.Y = corner.Y
				} else {
					corner.X = mid.X + math.Copysign(reach+1, corner.X-mid.X)
					b.X = corner.X
				}
			}
			*a = corner
			port = mid
		}
	}
	// A projected diagonal may already go through the fitted cell.
	// Stop at the near edge before adding a turn back from the far side.
	if port != nil && !outside {
		if q := projectedHit(n, b, a, reach); q != nil {
			path[i] = q
			return path, true
		}
	}
	if port != nil {
		if first {
			path = slices.Insert(path, 0, port)
		} else {
			path = append(path, port)
			i++
		}
		a, b = port, a
	}
	switch {
	case a.Y == b.Y:
		a.Y = max(y, min(y+n.Height, a.Y))
		// The other end may have been traced to a sloping face.
		// Only slide it along a flat edge, within that edge.
		if first || len(path) > 2 || plainCell(e.Src) && a.Y >= e.Src.TopLeft.Y && a.Y <= e.Src.TopLeft.Y+e.Src.Height {
			b.Y = a.Y
		}
		if b.X > x+n.Width || b.X >= x && a.X < b.X {
			a.X = x + n.Width
		} else {
			a.X = x
		}
	case a.X == b.X:
		a.X = max(x, min(x+n.Width, a.X))
		if first || len(path) > 2 || plainCell(e.Src) && a.X >= e.Src.TopLeft.X && a.X <= e.Src.TopLeft.X+e.Src.Width {
			b.X = a.X
		}
		if b.Y > y+n.Height || b.Y >= y && a.Y < b.Y {
			a.Y = y + n.Height
		} else {
			a.Y = y
		}
	case !plainCell(n) || math.Abs(max(x-a.X, a.X-x-n.Width, y-a.Y, a.Y-y-n.Height)) > 1:
		target := diagonalTarget(n, a, b, reach, len(path) == 2)
		if hits := n.Box.Intersections(geo.Segment{Start: b, End: target}); len(hits) > 0 {
			a = hits[0]
		}
	}
	if !plainCell(n) {
		// Make room for a marker or reopen a collapsed bend. An unmarked
		// half-pixel leg in a narrow gutter must keep its original turn.
		const epsilon = .01 // The intersection and projected bend can differ by rounding.
		gap := math.Hypot(a.X-b.X, a.Y-b.Y)
		if (gap < epsilon || arrow && gap < 1) && len(path) > 2 && !n.Box.Contains(b) {
			original := path[i]
			switch {
			case math.Abs(a.X-x) < epsilon || math.Abs(a.X-x-n.Width) < epsilon:
				a.Y = max(y, min(y+n.Height, original.Y))
				b.X, b.Y = a.X+math.Copysign(reach+1, a.X-n.Center().X), a.Y
			case math.Abs(a.Y-y) < epsilon || math.Abs(a.Y-y-n.Height) < epsilon:
				a.X = max(x, min(x+n.Width, original.X))
				b.X, b.Y = a.X, a.Y+math.Copysign(reach+1, a.Y-n.Center().Y)
			}
		}
		a = tracePort(n, a, b)
	}
	path[i] = a
	// Snapping the outline can consume the last pixel up to a bend.
	// A bare shaft can start at the bend if the next segment stays
	// outside the cell. Keep labels on their measured segment.
	if !arrow && *a == *b && len(path) > 2 && e.Label.Value == "" && !n.Box.Contains(b) {
		k := 2
		if !first {
			k = i - 2
		}
		if *path[k] != *b && !n.Box.Intersects(geo.Segment{Start: b, End: path[k]}, 0) {
			if first {
				return path[1:], true
			}
			return path[:i], true
		}
	}
	// An unmarked end can turn halfway across a one-pixel gap. Discarding
	// that short leg would route the wire again after sizing the panel,
	// potentially taking a detour through its title or a neighboring panel.
	return path, math.Hypot(b.X-a.X, b.Y-a.Y) >= 1 ||
		!arrow && len(path) > 2 && *b != *a
}

// Project long diagonals to their original port. A shortcut to the
// center of a long bar can cross several unrelated cells. For a short
// turn prefer a direct approach to the face, unless the bend is already
// too close to that face to fit an arrow.
func diagonalTarget(n *d2graph.Object, a, b *geo.Point, reach float64, straight bool) *geo.Point {
	mid := n.Center()
	if plainCell(n) || !n.Box.Contains(a) {
		return mid
	}
	// Approach a pointed vertex through the center to clear both slopes.
	if n.Shape.Value == d2target.ShapeDiamond && (max(n.Width, n.Height) <= 2*min(n.Width, n.Height) ||
		math.Min(math.Abs(a.X-mid.X), math.Abs(a.Y-mid.Y)) <= 1) {
		return mid
	}
	length := math.Hypot(a.X-b.X, a.Y-b.Y)
	gap := max(math.Abs(b.X-mid.X)-n.Width/2, math.Abs(b.Y-mid.Y)-n.Height/2)
	if straight || length > 2*reach || length > reach && gap < reach {
		return a
	}
	return mid
}

// A bend in the corner of an oval or hexagon may be inside the bounding
// box but outside the shape. Approach the same face from just beyond the
// box, keeping the direction of the last segment.
func tracePort(n *d2graph.Object, a, b *geo.Point) *geo.Point {
	if n.Box.Contains(b) {
		x, y := n.TopLeft.X, n.TopLeft.Y
		if a.Y == b.Y && (a.X == x || a.X == x+n.Width) {
			b = geo.NewPoint(a.X+math.Copysign(2, a.X-n.Center().X), b.Y)
		} else if a.X == b.X && (a.Y == y || a.Y == y+n.Height) {
			b = geo.NewPoint(b.X, a.Y+math.Copysign(2, a.Y-n.Center().Y))
		}
	}
	s := n.ToShape()
	pt, ok := shape.TraceBorderHit(s, a, b)
	if ok {
		return pt
	}
	// The projected ray can pass through an empty corner. Approach
	// through the center instead of ending the wire in empty space.
	mid := n.Center()
	if hits := n.Box.Intersections(geo.Segment{Start: b, End: mid}); len(hits) > 0 {
		if hit, yes := shape.TraceBorderHit(s, hits[0], b); yes {
			return hit
		}
	}
	return pt
}

// Only drop a bend that is actually covered by the new outline.
func coveredBend(n *d2graph.Object, a, b *geo.Point) bool {
	if !n.Box.Contains(b) {
		return false
	}
	x, y := n.TopLeft.X, n.TopLeft.Y
	if a.X == b.X {
		if a.Y < b.Y {
			y += n.Height
		}
		tip := tracePort(n, geo.NewPoint(b.X, y), b)
		return (a.Y-b.Y)*(tip.Y-b.Y) <= 0
	}
	if a.Y == b.Y {
		if a.X < b.X {
			x += n.Width
		}
		tip := tracePort(n, geo.NewPoint(x, b.Y), b)
		return (a.X-b.X)*(tip.X-b.X) <= 0
	}
	return true
}

// The tracer snaps a port to a pixel. A fraction of a pixel at one end
// of a straight run can grow to a long diagonal when its track stretches.
// Detect the alignment on the measured path, before scaling the bend.
func alignProjectedPort(n *d2graph.Object, path, old geo.Route, i, j int) {
	if plainCell(n) {
		return
	}
	dx, dy := math.Abs(old[i].X-old[j].X), math.Abs(old[i].Y-old[j].Y)
	if dx <= .5 && dy > 1 {
		path[i].X = path[j].X
	}
	if dy <= .5 && dx > 1 {
		path[i].Y = path[j].Y
	}
}

func (r *routeStretch) apply(e *d2graph.Edge) bool {
	if e.Src == e.Dst {
		if b := r.loops[e.Src]; b != nil && b.Width == e.Src.Width && b.Height == e.Src.Height {
			e.Move(e.Src.TopLeft.X-b.TopLeft.X, e.Src.TopLeft.Y-b.TopLeft.Y)
			return true
		}
	}
	old := geo.Route(e.Route)
	path := make(geo.Route, len(old))
	for i, p := range old {
		path[i] = r.point(p)
	}
	alignProjectedPort(e.Src, path, old, 0, 1)
	last := len(old) - 1
	alignProjectedPort(e.Dst, path, old, last, last-1)
	r.clearSpans(e, path)
	// A vertical call just outside the head would travel down to
	// the shoulder, occupying the approach of a horizontal link. Keep
	// the shaft within the head, which starts about 13% in from either edge,
	// when the other endpoint can still accept the vertical run.
	if r.automaticNames && len(path) == 2 && math.Abs(path[0].X-path[1].X) <= .5 {
		n, other := e.Dst, e.Src
		if path[0].Y > path[1].Y {
			n, other = other, n
		}
		if n.Shape.Value == d2target.ShapePerson {
			x := path[0].X
			if x >= n.TopLeft.X && x <= n.TopLeft.X+n.Width {
				slot := min(max(x, n.TopLeft.X+n.Width/7), n.TopLeft.X+n.Width*6/7)
				if x != slot && slot > other.TopLeft.X+4 && slot < other.TopLeft.X+other.Width-4 {
					path[0].X, path[1].X = slot, slot
				}
			}
		}
	}
	// Allow for the actual marker, including heavier strokes.
	left, right, shaft := wireDimensions(e)
	from, to := e.EndpointStrokeWidths()
	reach := math.Ceil(max(left+from/2, right+to/2, shaft))
	var stops []float64
	// Ignore the half-pixel difference from snapping a straight port.
	if len(old) == 2 && math.Abs(path[0].X-path[1].X) > .5 && math.Abs(path[0].Y-path[1].Y) > .5 {
		path, stops = r.diagonal(path, old, reach, e)
		if len(path) < 2 {
			return false
		}
	}
	// A shape can cover an old bend when growing into a larger slot.
	// Keep projected breakpoints in step with their path. If the changed
	// segment carried an anchored label, reroute it with the panel.
	for _, first := range [...]bool{true, false} {
		node := e.Src
		if !first {
			node = e.Dst
		}
		if plainCell(node) {
			continue
		}
		for len(path) > 2 {
			i, j := 0, 1
			if !first {
				i, j = len(path)-1, len(path)-2
			}
			if !coveredBend(node, path[i], path[j]) {
				break
			}
			if len(stops) > 0 {
				if first {
					stops = stops[1:]
				} else {
					stops = stops[:len(stops)-1]
				}
			} else if e.LabelPosition != nil && e.Label.Value != "" {
				return false
			}
			if first {
				path = path[1:]
			} else {
				path = path[:len(path)-1]
			}
		}
	}
	vertical := len(path) == 2 && path[0].X == path[1].X
	horizontal := len(path) == 2 && path[0].Y == path[1].Y
	count := len(path)
	path, ok := r.attachRoute(path, e, true, reach)
	if !ok {
		return false
	}
	start := len(path) - count
	// Snapping the first end to the border must not turn a straight
	// line into a diagonal when we project the other end.
	if len(path) == 2 {
		if vertical && math.Abs(path[0].X-path[1].X) <= .5 {
			path[1].X = path[0].X
		}
		if horizontal && math.Abs(path[0].Y-path[1].Y) <= .5 {
			path[1].Y = path[0].Y
		}
	}
	path, ok = r.attachRoute(path, e, false, reach)
	if !ok {
		return false
	}
	if len(stops) > 0 && len(path) > 2 && len(path) <= 32 && e.Label.Value == "" {
		path = trimProjectedRoute(e, path, reach)
	}
	if e.Label.Value != "" && e.LabelPosition != nil && !r.anchor(e, path, stops, start) {
		return false
	}
	e.Route = path
	return true
}

// Project a label by its distance along the original path. Simply keeping
// the old percentage can carry it around a bend or onto the opposite side.
func (r *routeStretch) anchor(e *d2graph.Edge, path geo.Route, stops []float64, start int) bool {
	pos, frac, anchor, j := captionAnchor(e)
	pt := r.point(anchor)
	if len(stops) > 0 {
		j, _ = slices.BinarySearch(stops, frac)
	}
	if len(path) == 2 && path[0].X != path[1].X && path[0].Y != path[1].Y {
		pt = path[0].Interpolate(path[1], frac)
	}
	if len(path) == 2 && (!plainCell(e.Src) || !plainCell(e.Dst)) {
		anchorInGap(e, path, pt)
	}
	return anchorCaption(e, path, j+start, pt, pos)
}

// Keep the caption on the same segment and the same side after a change in length.
func anchorCaption(e *d2graph.Edge, path geo.Route, j int, pt *geo.Point, pos label.Position) bool {
	length := path.Length()
	dist := math.Hypot(pt.X-path[j].X, pt.Y-path[j].Y)
	segment := path[j : j+2].Length()
	// Keep the anchor on its measured segment after float32 export.
	epsilon := min(segment/4, max(.01, length*1e-6))
	at := (path[:j+1].Length() + min(segment-epsilon, max(epsilon, dist))) / length
	if math.IsNaN(at) || at < 0 || at > 1 {
		return false
	}
	s := pos.String()
	e.LabelPosition, e.LabelPercentage = &s, &at
	return true
}

// Use export precision, before any correction for rounded ports.
func captionFraction(e *d2graph.Edge) (label.Position, float64) {
	at := 0.
	if e.LabelPercentage != nil {
		at = *e.LabelPercentage
	}
	return label.FromString(*e.LabelPosition).RouteFraction(float64(float32(at)))
}

func captionAnchor(e *d2graph.Edge) (label.Position, float64, *geo.Point, int) {
	old := geo.Route(e.Route)
	pos, frac := captionFraction(e)
	anchor, j := old.GetPointAtDistance(frac * old.Length())
	return pos, frac, anchor, j
}

// A sloping side can move its port far behind the edge of the cell
// when a frame stretches. If the projected anchor now falls inside
// either box, put it back in the gap. Tracing the port of a straight
// link can move either end by half a pixel.
func anchorInGap(e *d2graph.Edge, path geo.Route, pt *geo.Point) {
	a, b := e.Src, e.Dst
	if !a.Box.Contains(pt) && !b.Box.Contains(pt) {
		return
	}
	p, q := path[0], path[1]
	if math.Abs(p.X-q.X) <= 1 {
		if p.Y > q.Y {
			a, b = b, a
		}
		if lo, hi := a.TopLeft.Y+a.Height, b.TopLeft.Y; lo < hi {
			pt.Y = (lo + hi) / 2
		}
	} else if math.Abs(p.Y-q.Y) <= 1 {
		if p.X > q.X {
			a, b = b, a
		}
		if lo, hi := a.TopLeft.X+a.Width, b.TopLeft.X; lo < hi {
			pt.X = (lo + hi) / 2
		}
	}
}

type projectedTurn struct {
	node                 *d2graph.Object
	point                *geo.Point
	across, low, fromLow bool
	distance             float64
}

// A fraction of the new face length, measured from its center.
func (r *routeStretch) turnOffset(point *geo.Point) float64 {
	for i, t := range r.turns {
		if t.point != point {
			continue
		}
		rank, count := 0, 0
		for j, k := range r.turns {
			if t.node != k.node || t.across != k.across || t.low != k.low || t.fromLow != k.fromLow {
				continue
			}
			count++
			if k.distance > t.distance || k.distance == t.distance && j < i {
				rank++
			}
		}
		return (float64(rank) + .5) / (2 * float64(count))
	}
	return 0
}

// Keep parallel calls in order when their old tracks move past a
// fitted cell. The lane nearest a new face must turn into it first.
// Each incoming direction gets half of that face. Only small automatic
// panels reach this pass, with at most 64 links. Rank just the missed
// endpoints, breaking ties in declaration order.
func (r *routeStretch) orderTurns(edges []*d2graph.Edge) {
	r.automaticNames = true
	for _, e := range edges {
		if len(e.Route) != 2 || e.Src == e.Dst {
			continue
		}
		for i, o := range [...]*d2graph.Object{e.Src, e.Dst} {
			if !o.HasOutsideBottomLabel() {
				continue
			}
			a, b := e.Route[i], e.Route[1-i]
			across := math.Abs(a.Y-b.Y) <= .5
			if !across && math.Abs(a.X-b.X) > .5 {
				continue
			}
			p := r.point(b)
			at, fromLow := p.X, b.Y < a.Y
			if across {
				at, fromLow = p.Y, b.X < a.X
			}
			lo, hi := loopSpan(o.Box, across)
			if at >= lo && at <= hi {
				continue
			}
			r.turns = append(r.turns, projectedTurn{o, a, across, at < lo, fromLow, max(lo-at, at-hi)})
		}
	}
}
