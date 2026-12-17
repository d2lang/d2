package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func captionBox(c *d2target.Connection) geo.Box {
	if p := c.GetLabelTopLeft(); p != nil {
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		// The SVG stroke mask extends two pixels past the text on each side.
		// Plain captions already reserve a wider painted background.
		if c.Language != "" {
			x -= 2
			w += 4
		}
		return geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
	}
	return geo.Box{}
}

type captionMove struct {
	edge     *d2graph.Edge
	original geo.Box
	side     string
	at       float64
}

// A panel can stretch a line or change its angle. Text and marker sizes
// stay fixed, and the label background rounds to whole pixels. Check
// the final positions of automatically placed captions in small panels.
func (p *Placement) checkCaptions(container *d2graph.Object) {
	if len(p.direct) == 0 || len(p.direct) > 64 || len(p.gd.objects) > 128 || len(p.children) > 0 || len(p.cross) > 0 {
		return
	}
	count := 0
	for _, e := range p.direct {
		if len(e.Route) < 2 || len(e.Route) > 64 || e.IsCurve {
			return
		}
		if e.Label.Value != "" && e.LabelPosition != nil {
			count++
		}
	}
	if count == 0 {
		return
	}
	occupied := make([]geo.Box, 0, len(p.gd.objects)+2*len(p.direct)+count+1)
	for _, o := range p.gd.objects {
		occupied = append(occupied, *o.Box)
	}
	if container != nil && container.HasLabel() && container.LabelPosition != nil {
		if pt := container.GetLabelTopLeft(); pt != nil {
			occupied = append(occupied, geo.Box{TopLeft: pt, Width: float64(container.LabelDimensions.Width), Height: float64(container.LabelDimensions.Height)})
		}
	}
	labels := make([]captionMove, 0, count)
	var c d2target.Connection
	for _, e := range p.direct {
		if e.Label.Value != "" && e.LabelPosition != nil {
			d2exporter.ExportConnectionForLayout(&c, e, nil)
			if box := captionBox(&c); box.TopLeft != nil {
				labels = append(labels, captionMove{edge: e, original: box})
			}
		}
		src, dst := e.Arrowheads()
		if src != d2target.NoArrowhead {
			occupied = append(occupied, markerBox(e, e.Src, src, e.Route[0], e.Route[1]))
		}
		if dst != d2target.NoArrowhead {
			n := len(e.Route) - 1
			occupied = append(occupied, markerBox(e, e.Dst, dst, e.Route[n], e.Route[n-1]))
		}
	}

	var inner *geo.Box
	if container != nil {
		inner = container.LayoutInnerBox()
	} else {
		// Before the parent is measured, try to uncover the wire without
		// growing the footprint of the grid or any of its outside lanes.
		l, t, r, b := p.gd.routeExtent(p.direct)
		inner = geo.NewBox(geo.NewPoint(l, t), r-l, b-t)
	}
	// First try to uncover a wire without disturbing the rest of the panel.
	// Keep an explicit position or an attached icon with its owner.
	for i := range labels {
		m := &labels[i]
		if !m.movable() {
			continue
		}
		if !captionBlocked(m.edge, m.original, occupied, labels) && !m.coversWire(m.original, p.direct) {
			continue
		}
		b := m.place(inner, occupied, labels, p.direct)
		if b.TopLeft == nil && captionBlocked(m.edge, m.original, occupied, nil) {
			b = m.widen(inner, occupied, labels, p.direct)
		}
		if b.TopLeft == nil {
			if len(labels) == 1 {
				continue
			}
			b = m.place(inner, occupied, nil, p.direct)
			if b.TopLeft == nil || !m.makeRoom(b, inner, occupied, labels, p.direct) {
				m.side = ""
				continue
			}
		}
		m.apply(b)
	}

	// Two or more blocked captions can require a coordinated move.
	// Commit only if the entire group fits.
	var moves []captionMove
	for _, l := range labels {
		if l.movable() && captionBlocked(l.edge, l.original, occupied, labels) {
			moves = append(moves, l)
		} else {
			occupied = append(occupied, l.original)
		}
	}
	for i := range moves {
		m := &moves[i]
		remaining := moves[i+1:]
		box := m.place(inner, occupied, remaining, p.direct)
		if box.TopLeft == nil && len(remaining) > 0 {
			box = m.place(inner, occupied, nil, p.direct)
		}
		if box.TopLeft == nil {
			return
		}
		occupied = append(occupied, box)
	}
	for i := range moves {
		m := &moves[i]
		m.edge.LabelPosition, m.edge.LabelPercentage = &m.side, &m.at
	}
}

// A short U-shaped bypass can leave its caption overlapping a cell.
// Try moving the two turns together just far enough to fit the text.
// Keep the ports, both approach directions and the panel size fixed.
func (m *captionMove) widen(inner *geo.Box, occupied []geo.Box, labels []captionMove, edges []*d2graph.Edge) geo.Box {
	e := m.edge
	p := e.Route
	if len(p) != 4 || e.Src == e.Dst || e.SrcEdge != nil || e.DstEdge != nil ||
		e.SrcArrowhead != nil || e.DstArrowhead != nil || e.Style.StrokeWidth != nil ||
		!plainCell(e.Src) || !plainCell(e.Dst) || e.Src.IsContainer() || e.Dst.IsContainer() {
		return geo.Box{}
	}
	a, b := *p[1], *p[2]
	vertical := a.X == b.X
	d, extent := a.Y-p[0].Y, m.original.Height
	if vertical {
		if p[0].X != p[3].X || p[0].Y != a.Y || p[3].Y != b.Y || a.Y == b.Y {
			return geo.Box{}
		}
		d, extent = a.X-p[0].X, m.original.Width
	} else if a.Y != b.Y || p[0].Y != p[3].Y || p[0].X != a.X || p[3].X != b.X {
		return geo.Box{}
	}
	const pad = 2
	shift := extent/2 + pad - math.Abs(d)
	if d == 0 || shift <= 0 {
		return geo.Box{}
	}
	if vertical {
		a.X += math.Copysign(shift, d)
		b.X = a.X
	} else {
		a.Y += math.Copysign(shift, d)
		b.Y = a.Y
	}
	box := loopStrip(p[1], &b, pad)
	if !inner.Contains(&a) || !inner.Contains(&b) || captionBlocked(e, box, occupied, labels) {
		return geo.Box{}
	}
	// A wire that crosses the entire swept region keeps its crossing.
	// Never pass another bend, endpoint or parallel run.
	for _, o := range edges {
		if e == o {
			continue
		}
		for i, q := range o.Route[1:] {
			u := o.Route[i]
			if vertical && u.Y == q.Y && min(a.Y, b.Y) < u.Y && u.Y < max(a.Y, b.Y) &&
				min(u.X, q.X) < box.TopLeft.X && max(u.X, q.X) > box.TopLeft.X+box.Width {
				continue
			}
			if !vertical && u.X == q.X && min(a.X, b.X) < u.X && u.X < max(a.X, b.X) &&
				min(u.Y, q.Y) < box.TopLeft.Y && max(u.Y, q.Y) > box.TopLeft.Y+box.Height {
				continue
			}
			if hitsLoopStrip(box, geo.Segment{Start: u, End: q}) {
				return geo.Box{}
			}
		}
	}
	old := e.LabelPercentage
	e.Route, e.LabelPercentage = geo.Route{p[0], &a, &b, p[3]}, new(.5)
	next := m.place(inner, occupied, labels, edges)
	e.LabelPercentage = old
	if next.TopLeft == nil {
		e.Route = p
	}
	return next
}

// Each caption can move at most once. A failed candidate leaves no reservation.
func (m *captionMove) movable() bool {
	return m.side == "" && m.edge.Attributes.LabelPosition == nil && !m.edge.HasIcon()
}

func (m *captionMove) apply(b geo.Box) {
	m.original = b
	m.edge.LabelPosition, m.edge.LabelPercentage = &m.side, &m.at
}

// If only one caption is in the way, see if it can use the other side
// of its own wire. Reserve the proposed spot during that one search.
func (m *captionMove) makeRoom(b geo.Box, inner *geo.Box, occupied []geo.Box, labels []captionMove, edges []*d2graph.Edge) bool {
	var neighbor *captionMove
	for i := range labels {
		n := &labels[i]
		if n == m || !n.original.Overlaps(b) {
			continue
		}
		if neighbor != nil || !n.movable() {
			return false
		}
		neighbor = n
	}
	if neighbor == nil {
		return false
	}
	old := m.original
	m.original = b
	next := neighbor.place(inner, occupied, labels, edges)
	m.original = old
	if next.TopLeft == nil {
		return false
	}
	neighbor.apply(next)
	return true
}

func captionBlocked(e *d2graph.Edge, b geo.Box, occupied []geo.Box, remaining []captionMove) bool {
	for _, o := range occupied {
		if b.Overlaps(o) {
			return true
		}
	}
	for _, l := range remaining {
		if l.edge != e && b.Overlaps(l.original) {
			return true
		}
	}
	return false
}

func (m *captionMove) place(inner *geo.Box, occupied []geo.Box, remaining []captionMove, edges []*d2graph.Edge) geo.Box {
	var c d2target.Connection
	d2exporter.ExportConnectionForLayout(&c, m.edge, nil)
	side, at := label.FromString(c.LabelPosition).RouteFraction(c.LabelPercentage)
	length := geo.Route(c.Route).Length()
	if length <= 0 {
		return geo.Box{}
	}

	// Prefer a small shift along the wire.
	for _, s := range [...]label.Position{side, label.UnlockedTop, label.UnlockedBottom, label.UnlockedMiddle} {
		c.LabelPosition = s.String()
		for _, delta := range [...]float64{0, 2, -2, 5, -5, 10, -10, 16, -16, 24, -24, 40, -40, 64, -64} {
			v := float64(float32(at + delta/length))
			if v < 0 || v > 1 {
				continue
			}
			c.LabelPercentage = v
			b := captionBox(&c)
			if b.TopLeft == nil || !inner.Contains(b.TopLeft) || !inner.Contains(&geo.Point{X: b.TopLeft.X + b.Width, Y: b.TopLeft.Y + b.Height}) || captionBlocked(m.edge, b, occupied, remaining) {
				continue
			}
			if m.coversWire(b, edges) {
				continue
			}
			m.side, m.at = c.LabelPosition, v
			return b
		}
	}
	return geo.Box{}
}

func (m *captionMove) coversWire(b geo.Box, edges []*d2graph.Edge) bool {
	for _, e := range edges {
		if e == m.edge {
			continue
		}
		for j, q := range e.Route[1:] {
			p := e.Route[j]
			if max(p.X, q.X) < b.TopLeft.X || min(p.X, q.X) > b.TopLeft.X+b.Width ||
				max(p.Y, q.Y) < b.TopLeft.Y || min(p.Y, q.Y) > b.TopLeft.Y+b.Height {
				continue
			}
			if hitsLoopStrip(b, geo.Segment{Start: p, End: q}) {
				return true
			}
		}
	}
	return false
}
