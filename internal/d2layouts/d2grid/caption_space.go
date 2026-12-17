package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Insert a strip of empty space between a caption and the line obscuring it.
// Applying the same monotone map to every cell side, port and bend preserves
// the order of the horizontal and vertical segments, including shared turns.
type captionGap struct{ at, size float64 }
type captionGaps []captionGap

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

// Called after trying the available label positions on a bounded set of
// automatic connections. Respect explicit dimensions and shared tracks.
func (p *Placement) spaceCaptions() {
	gd := p.gd
	if len(p.direct) > 64 || gd.slots != nil || gd.fitted || len(gd.widths) > 0 || len(gd.heights) > 0 {
		return
	}
	for _, o := range gd.objects {
		if !plainCell(o) || o.IsContainer() || o.WidthAttr != nil || o.HeightAttr != nil {
			return
		}
	}
	left, top, right, bottom := 0.0, 0.0, gd.width, gd.height
	for _, e := range p.direct {
		for i, v := range e.Route {
			if i > 0 {
				prev := e.Route[i-1]
				if *v == *prev || v.X != prev.X && v.Y != prev.Y {
					return // Only nonempty orthogonal segments survive this operation.
				}
			}
			left, top, right, bottom = min(left, v.X), min(top, v.Y), max(right, v.X), max(bottom, v.Y)
		}
	}
	var x, y captionGaps
	var c d2target.Connection
	obscured := false
	for _, e := range p.direct {
		if e.Label.Value == "" || e.LabelPosition == nil {
			continue
		}
		d2exporter.ExportConnectionForLayout(&c, e, nil)
		b := captionBox(&c)
		if b.TopLeft == nil {
			continue
		}
		body := captionBody(e, b)
		_, _, a, i := captionAnchor(e)
		for _, other := range p.direct {
			if other == e {
				continue
			}
			for j, q := range other.Route[1:] {
				u := other.Route[j]
				run := loopStrip(u, q, 0)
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
	if !obscured || len(x)+len(y) == 0 {
		return
	}
	// Include outside loops when limiting the cost of a clearer caption.
	w, h := x.project(right, false)-x.project(left, false), y.project(bottom, false)-y.project(top, false)
	if w > maxGridExtent || h > maxGridExtent || w*h > 1.25*(right-left)*(bottom-top) {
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
	moved := make([]*d2graph.Edge, 0, len(p.direct))
	for _, e := range p.direct {
		n := *e
		path := make(geo.Route, len(e.Route))
		for i, v := range e.Route {
			path[i] = geo.NewPoint(x.project(v.X, false), y.project(v.Y, false))
		}
		if e.Label.Value != "" && e.LabelPosition != nil {
			side, _, a, i := captionAnchor(e)
			pt := geo.NewPoint(x.project(a.X, e.Route[i].Y == e.Route[i+1].Y), y.project(a.Y, e.Route[i].X == e.Route[i+1].X))
			if !anchorCaption(&n, path, i, pt, side) {
				return
			}
		}
		n.Route = path
		if e.SrcArrow {
			occupied = append(occupied, loopMarker(e, e.Src, path[0], path[1]))
		}
		if e.DstArrow {
			i := len(path) - 1
			occupied = append(occupied, loopMarker(e, e.Dst, path[i], path[i-1]))
		}
		moved = append(moved, &n)
	}
	// Text and arrowheads stay the same size. Check their rounded positions
	// before committing any change to the cells or connections.
	var c d2target.Connection
	for _, e := range moved {
		if e.Label.Value == "" || e.LabelPosition == nil {
			continue
		}
		d2exporter.ExportConnectionForLayout(&c, e, nil)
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
