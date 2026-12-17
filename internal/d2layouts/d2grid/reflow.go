package d2grid

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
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
	x, y   routeAxis
	dx, dy float64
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
	for _, e := range p.direct {
		if len(e.Route) < 2 || e.IsCurve || e.Attributes.LabelPosition != nil || e.HasIcon() ||
			e.SrcEdge != nil || e.DstEdge != nil || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
			return nil
		}
	}
	return &routeStretch{x: p.gd.routeAxis(x, true), y: p.gd.routeAxis(y, false), dx: dx, dy: dy}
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
		for j, o := range gd.objects {
			if o.GridSizing != nil && (horizontal && o.GridSizing.FitWidth || !horizontal && o.GridSizing.FitHeight) {
				i, n, _ := gd.span(j, horizontal)
				if n == 1 {
					bands[i].fit = true
				}
			}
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

func (r *routeStretch) diagonal(path, old geo.Route, reach float64) (geo.Route, []float64) {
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
		if math.Hypot(q.X-prev.X, q.Y-prev.Y) > reach && math.Hypot(q.X-last.X, q.Y-last.Y) > reach {
			path = append(path, q)
			kept = append(kept, t)
		}
	}
	return append(path, last), kept
}

// A fitted cell can move inside its slot. Turn into its nearer face
// when the original lane now runs past the cell instead of through it.
func attachRoute(path geo.Route, n *d2graph.Object, first, arrow bool, reach float64) (geo.Route, bool) {
	i, j := 0, 1
	if !first {
		i = len(path) - 1
		j = i - 1
	}
	a, b := path[i], path[j]
	x, y := n.TopLeft.X, n.TopLeft.Y
	outside := a.Y == b.Y && (a.Y < y || a.Y > y+n.Height) ||
		a.X == b.X && (a.X < x || a.X > x+n.Width)
	if n.GridSizing != nil && outside {
		corner := *a
		mid := n.Center()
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
		if gap >= reach || gap >= 1 && len(path) > 2 {
			// If the last elbow is too close for an arrowhead,
			// back up along the preceding segment.
			if gap < reach {
				if corner.X == mid.X {
					corner.Y = mid.Y + math.Copysign(reach+1, corner.Y-mid.Y)
					b.Y = corner.Y
				} else {
					corner.X = mid.X + math.Copysign(reach+1, corner.X-mid.X)
					b.X = corner.X
				}
			}
			*a = corner
			if first {
				path = append(path, nil)
				copy(path[1:], path)
				path[0] = mid
			} else {
				path = append(path, mid)
				i++
			}
			a, b = mid, a
		}
	}
	switch {
	case a.Y == b.Y:
		a.Y = max(y, min(y+n.Height, a.Y))
		b.Y = a.Y
		if a.X < b.X {
			a.X = x + n.Width
		} else {
			a.X = x
		}
	case a.X == b.X:
		a.X = max(x, min(x+n.Width, a.X))
		b.X = a.X
		if a.Y < b.Y {
			a.Y = y + n.Height
		} else {
			a.Y = y
		}
	case !plainCell(n) || math.Abs(max(x-a.X, a.X-x-n.Width, y-a.Y, a.Y-y-n.Height)) > 1:
		// Only recast a diagonal that missed the new outline. A
		// corner port on a wide bar can be far from its center.
		if hits := n.Box.Intersections(geo.Segment{Start: b, End: n.Center()}); len(hits) > 0 {
			a = hits[0]
		}
	}
	if !plainCell(n) {
		// A diagonal may pass through the bounding box of a non-rectangular
		// shape. Keep a bend on that boundary clear of the actual arrow.
		if math.Hypot(a.X-b.X, a.Y-b.Y) < 1 && len(path) > 2 {
			original := path[i]
			switch {
			case a.X == x || a.X == x+n.Width:
				a.Y = max(y, min(y+n.Height, original.Y))
				b.X, b.Y = a.X+math.Copysign(reach+1, a.X-n.Center().X), a.Y
			case a.Y == y || a.Y == y+n.Height:
				a.X = max(x, min(x+n.Width, original.X))
				b.X, b.Y = a.X, a.Y+math.Copysign(reach+1, a.Y-n.Center().Y)
			}
		}
		a = shape.TraceToShapeBorder(n.ToShape(), a, b)
	}
	path[i] = a
	// An unmarked end can turn halfway across a one-pixel gap. Discarding
	// that short leg would route the wire again after sizing the panel,
	// potentially taking a detour through its title or a neighboring panel.
	return path, math.Hypot(b.X-a.X, b.Y-a.Y) >= 1 ||
		!arrow && len(path) > 2 && *b != *a && plainCell(n)
}

func (r *routeStretch) apply(e *d2graph.Edge) bool {
	old := geo.Route(e.Route)
	path := make(geo.Route, len(old))
	for i, p := range old {
		path[i] = r.point(p)
	}
	// Allow for the actual marker, including heavier strokes.
	left, right, shaft := wireDimensions(e)
	from, to := e.EndpointStrokeWidths()
	reach := math.Ceil(max(left+from/2, right+to/2, shaft))
	var stops []float64
	if len(old) == 2 && old[0].X != old[1].X && old[0].Y != old[1].Y {
		path, stops = r.diagonal(path, old, reach)
		if len(path) < 2 {
			return false
		}
	}
	count := len(path)
	path, ok := attachRoute(path, e.Src, true, e.SrcArrow, reach)
	if !ok {
		return false
	}
	start := len(path) - count
	path, ok = attachRoute(path, e.Dst, false, e.DstArrow, reach)
	if !ok {
		return false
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

// Use the precision of the exported position when locating the anchor.
func captionAnchor(e *d2graph.Edge) (label.Position, float64, *geo.Point, int) {
	old := geo.Route(e.Route)
	at := 0.
	if e.LabelPercentage != nil {
		at = *e.LabelPercentage
	}
	pos, frac := label.FromString(*e.LabelPosition).RouteFraction(float64(float32(at)))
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
