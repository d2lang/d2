package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Insert a strip of empty space between a caption and the line obscuring it.
// Applying the same monotone map to every cell side, port and bend preserves
// the order of the horizontal and vertical segments, including shared turns.
type captionGap struct{ at, size float64 }
type captionGaps []captionGap

// Share this loop across the projections of cell edges, bends and label anchors.
//
//go:noinline
func (g captionGaps) project(v float64, after bool) float64 {
	x := v
	for _, gap := range g {
		if v > gap.at || v == gap.at && after {
			x += gap.size
		}
		// Leave the origin of the first track fixed when an outer lane grows.
		if gap.at < 0 {
			x -= gap.size
		}
	}
	return x
}

// A port is rounded to a whole pixel beside its cell's side. A gap that
// opens between the two must not pull them apart. The leg from the port to
// next crosses that side.
func projectPort(g captionGaps, port, next, side, size float64) float64 {
	if math.Abs(port-side) > .5 {
		side += size
	}
	if port == next || math.Abs(port-side) > .5 {
		side = port
	}
	return port + g.project(side, false) - side
}

func movePort(x, y captionGaps, port, next *geo.Point, o *d2graph.Object) *geo.Point {
	return geo.NewPoint(projectPort(x, port.X, next.X, o.TopLeft.X, o.Width), projectPort(y, port.Y, next.Y, o.TopLeft.Y, o.Height))
}

// At a crossing, the caption can slide along its own wire into the
// new space. Coincident parallel lines cannot be separated this way.
func (g *captionGaps) reserve(anchor, wire, lo, hi float64, along bool) {
	if len(*g) >= 16 || anchor == wire && !along {
		return
	}
	shift := g.project(anchor, along) - anchor - (g.project(wire, false) - wire)
	pad := wire - lo + 1 - shift
	if wire > anchor {
		pad = hi - wire + 1 + shift
	}
	if pad > 0 {
		*g = append(*g, captionGap{(anchor + wire) / 2, math.Ceil(pad)})
	}
}

func (g captionGaps) move(tracks []mapTrack) {
	for i, t := range tracks {
		tracks[i].start = g.project(t.start, false)
		tracks[i].end = g.project(t.end, false)
	}
}

// A line brushing the edge of the painted background does not justify a
// larger diagram. Protect the text, its stroke mask and a pixel vertically.
func captionBody(e *d2graph.Edge, box geo.Box) geo.Box {
	if e.Language != "" {
		return box
	}
	return geo.Box{TopLeft: geo.NewPoint(box.TopLeft.X+3, box.TopLeft.Y+1), Width: box.Width - 6, Height: box.Height - 2}
}

type captionMarker struct {
	box      geo.Box
	tip      *geo.Point
	owner    *d2graph.Object
	vertical bool
}

// Measure the arrows once. A caption may cover an arrow on a different
// connection, especially where several links arrive on the same face.
func (p *Placement) captionMarkers() []captionMarker {
	markers := make([]captionMarker, 0, len(p.direct))
	for _, e := range p.direct {
		r := e.Route
		last := len(r) - 1
		for _, end := range [...]int{0, last} {
			if end == 0 && !e.SrcArrow || end == last && !e.DstArrow {
				continue
			}
			next, owner := 1, e.Src
			if end == last {
				next, owner = last-1, e.Dst
			}
			tip := r[end]
			if tip.X != r[next].X && tip.Y != r[next].Y {
				continue
			}
			b := loopMarker(e, owner, tip, r[next])
			if p.gd.frame != nil {
				// Stretching the panel can round a caption to the next pixel.
				b.TopLeft.X -= .5
				b.TopLeft.Y -= .5
				b.Width++
				b.Height++
			}
			markers = append(markers, captionMarker{b, tip, owner, tip.X == r[next].X})
		}
	}
	return markers
}

// Open a gap along the arrow's approach. If a cell already touches
// the far edge of the caption, allow room on both sides.
func (m captionMarker) reserve(gd *gridDiagram, b geo.Box, a *geo.Point, x, y *captionGaps, vertical bool) {
	axis, anchor, stop, depth := x, a.X, m.tip.X, m.box.Width
	if m.vertical {
		axis, anchor, stop, depth = y, a.Y, m.tip.Y, m.box.Height
	}
	along := vertical == m.vertical
	lo, hi := loopSpan(&b, m.vertical)
	for _, o := range gd.objects {
		if o == m.owner || !b.Overlaps(*o.Box) {
			continue
		}
		near, far := loopSpan(o.Box, m.vertical)
		if anchor > near {
			near = far
		}
		if (near-anchor)*(stop-anchor) < 0 {
			axis.reserve(anchor, near, lo-2, hi+2, along)
		}
	}
	depth += m.owner.StrokeWidth() / 2
	axis.reserve(anchor, stop, lo-depth, hi+depth, along)
}

// Called after trying the available label positions on a bounded set of
// automatic connections. Respect explicit dimensions and shared tracks.
func (p *Placement) spaceCaptions() {
	gd := p.gd
	if gd.slots != nil || gd.fitted || len(gd.widths) > 0 || len(gd.heights) > 0 {
		return
	}
	for _, o := range gd.objects {
		if !plainCell(o) || o.IsContainer() || o.WidthAttr != nil || o.HeightAttr != nil {
			return
		}
	}
	diagonal, rich := false, false
	left, top, right, bottom := 0.0, 0.0, gd.width, gd.height
	for _, e := range p.direct {
		rich = rich || e.Language != ""
		for i, v := range e.Route {
			if i > 0 {
				prev := e.Route[i-1]
				if v.X != prev.X && v.Y != prev.Y {
					if len(e.Route) > 2 {
						return
					}
					diagonal = true
				}
				if *v == *prev {
					return
				}
			}
			left, top, right, bottom = min(left, v.X), min(top, v.Y), max(right, v.X), max(bottom, v.Y)
		}
	}
	if diagonal && !rich {
		return
	}
	var x, y captionGaps
	var c d2target.Connection
	var arrows []captionMarker
	if rich {
		arrows = p.captionMarkers()
	}
	obscured, masked := false, false
	for _, e := range p.direct {
		if e.Label.Value == "" || e.LabelPosition == nil {
			continue
		}
		exportRoute(&c, e)
		b := captionBox(&c)
		if b.TopLeft == nil {
			continue
		}
		body := captionBody(e, b)
		_, _, a, i := captionAnchor(e)
		// A rich caption has no painted background. Its mask extends
		// past the measured text and can hide the wing of an arrow.
		if e.Language != "" && (e.Route[i].X == e.Route[i+1].X || e.Route[i].Y == e.Route[i+1].Y) {
			for _, m := range arrows {
				if b.Overlaps(m.box) {
					m.reserve(gd, b, a, &x, &y, e.Route[i].X == e.Route[i+1].X)
					masked = true
				}
			}
		}
		for _, other := range p.direct {
			if other == e {
				continue
			}
			padding := 0.
			if e.Language != "" {
				padding = other.StrokeWidth() / 2
			}
			for j, q := range other.Route[1:] {
				u := other.Route[j]
				if u.X != q.X && u.Y != q.Y {
					continue
				}
				run := loopStrip(u, q, padding)
				if !b.Overlaps(run) {
					continue
				}
				obscured = obscured || body.Overlaps(run)
				if u.X == q.X {
					x.reserve(a.X, u.X, b.TopLeft.X, b.TopLeft.X+b.Width, e.Route[i].Y == e.Route[i+1].Y)
				} else {
					y.reserve(a.Y, u.Y, b.TopLeft.Y, b.TopLeft.Y+b.Height, e.Route[i].X == e.Route[i+1].X)
				}
			}
		}
	}
	if len(x)+len(y) == 0 || !masked && (!obscured || diagonal) {
		return
	}
	// Include outside loops when limiting the cost of a clearer caption.
	w, h := x.project(right, false)-x.project(left, false), y.project(bottom, false)-y.project(top, false)
	// Hiding an arrow can change the meaning of the diagram. Allow more
	// room for it than for a wire passing behind a label.
	limit := 1.25
	if masked {
		limit = 1.5
	}
	if w > maxGridExtent || h > maxGridExtent || w*h > limit*(right-left)*(bottom-top) {
		return
	}
	p.applyCaptionGaps(x, y)
}

func (p *Placement) applyCaptionGaps(x, y captionGaps) {
	gd := p.gd
	occupied := make([]geo.Box, 0, len(gd.objects)+3*len(p.direct))
	for _, o := range gd.objects {
		l, t := x.project(o.TopLeft.X, false), y.project(o.TopLeft.Y, false)
		occupied = append(occupied, geo.Box{TopLeft: geo.NewPoint(l, t), Width: x.project(o.TopLeft.X+o.Width, false) - l, Height: y.project(o.TopLeft.Y+o.Height, false) - t})
	}
	slant, firstMarker := -1, 0
	moved := make([]*d2graph.Edge, 0, len(p.direct))
	for _, e := range p.direct {
		n := *e
		path := make(geo.Route, len(e.Route))
		for i, v := range e.Route {
			path[i] = geo.NewPoint(x.project(v.X, false), y.project(v.Y, false))
		}
		last := len(path) - 1
		path[0] = movePort(x, y, e.Route[0], e.Route[1], e.Src)
		path[last] = movePort(x, y, e.Route[last], e.Route[last-1], e.Dst)
		if e.Label.Value != "" && e.LabelPosition != nil {
			side, _, a, i := captionAnchor(e)
			pt := geo.NewPoint(x.project(a.X, e.Route[i].Y == e.Route[i+1].Y), y.project(a.Y, e.Route[i].X == e.Route[i+1].X))
			if !anchorCaption(&n, path, i, pt, side) {
				return
			}
		}
		n.Route = path
		if len(path) == 2 && path[0].X != path[1].X && path[0].Y != path[1].Y {
			a, b := e.Route[0], e.Route[1]
			if a.X-path[0].X != b.X-path[1].X || a.Y-path[0].Y != b.Y-path[1].Y {
				if slant >= 0 {
					return
				}
				// Limit the extra intersection checks to one changed slope.
				slant, firstMarker = len(moved), len(occupied)
			}
		}
		if e.SrcArrow {
			occupied = append(occupied, loopMarker(e, e.Src, path[0], path[1]))
		}
		if e.DstArrow {
			i := len(path) - 1
			occupied = append(occupied, loopMarker(e, e.Dst, path[i], path[i-1]))
		}
		moved = append(moved, &n)
	}
	if slant >= 0 && !p.clearDiagonal(slant, firstMarker, moved, occupied) {
		return
	}
	// Text and arrowheads stay the same size. Check their rounded positions
	// before committing any change to the cells or connections.
	var c d2target.Connection
	for _, e := range moved {
		if e.Label.Value == "" || e.LabelPosition == nil {
			continue
		}
		exportRoute(&c, e)
		b := captionBox(&c)
		m := captionMove{edge: e}
		if b.TopLeft == nil || captionBlocked(e, b, occupied, nil) || m.coversWire(captionBody(e, b), moved) {
			return
		}
		occupied = append(occupied, b)
	}
	for i, m := range moved {
		e := p.direct[i]
		e.Route, e.LabelPosition, e.LabelPercentage = m.Route, m.LabelPosition, m.LabelPercentage
	}
	for i, o := range gd.objects {
		*o.Box = occupied[i]
	}
	if gd.mapped != nil {
		x.move(gd.mapped.x)
		y.move(gd.mapped.y)
	}
	gd.width, gd.height = x.project(gd.width, false), y.project(gd.height, false)
}

// Unequal translations at the endpoints change the angle of a diagonal.
// Check the projected stroke and arrows, and reject any new crossings.
func (p *Placement) clearDiagonal(slant, firstMarker int, moved []*d2graph.Edge, occupied []geo.Box) bool {
	e := moved[slant]
	s := geo.Segment{Start: e.Route[0], End: e.Route[1]}
	for i, n := range p.gd.objects {
		if n != e.Src && n != e.Dst && occupied[i].Intersects(s, (e.StrokeWidth()+n.StrokeWidth())/2) {
			return false
		}
	}
	// The rotated arrow can reach a neighboring cell or another marker.
	end := firstMarker
	if e.SrcArrow {
		end++
	}
	if e.DstArrow {
		end++
	}
	for _, arrow := range occupied[firstMarker:end] {
		for j, box := range occupied {
			if j >= firstMarker && j < end {
				continue
			}
			if j < len(p.gd.objects) && (p.gd.objects[j] == e.Src || p.gd.objects[j] == e.Dst) {
				continue
			}
			if arrow.Overlaps(box) {
				return false
			}
		}
	}
	old := geo.Segment{Start: p.direct[slant].Route[0], End: p.direct[slant].Route[1]}
	for i, o := range moved {
		if o == e {
			continue
		}
		before := p.direct[i].Route
		for j, v := range o.Route[1:] {
			if s.Intersects(geo.Segment{Start: o.Route[j], End: v}) && !old.Intersects(geo.Segment{Start: before[j], End: before[j+1]}) {
				return false
			}
		}
	}
	return true
}
