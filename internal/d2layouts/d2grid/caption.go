package d2grid

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A fitted cell can leave an opening in an otherwise occupied track.
// The router may take it, or bypass the whole row. Widen only those
// gaps where a straight caption covers a cell, marker or other caption.
func (p *Placement) openCaptions(root *d2graph.Object) bool {
	gd := p.gd
	// moveTips also excludes ports, shared tracks, fixed connections
	// and grids with more than 128 cells.
	if !p.moveTips || gd.mapped == nil || len(p.direct) > 64 {
		return false
	}
	if root.WidthAttr != nil {
		// A wider gap can use up the room needed to separate three
		// or more parallel calls when filling a fixed width.
		for _, group := range gd.links {
			if group.count > 2 && group.labels > 1 {
				return false
			}
		}
	}
	plan := loopPlan{edges: p.direct}
	if !plan.bounded() {
		return false
	}
	var x, y []float64
	var occupied []geo.Box
	for _, m := range plan.labels() {
		e := m.edge
		if len(e.Route) != 2 || e.Src == e.Dst {
			continue
		}
		a, b := e.Src, e.Dst
		i, j := slices.Index(gd.objects, a), slices.Index(gd.objects, b)
		if i < 0 || j < 0 {
			continue
		}
		s, t := gd.area(i), gd.area(j)
		horizontal := s.Row < t.Row+t.Rows && t.Row < s.Row+s.Rows
		if horizontal && s.Column > t.Column || !horizontal && s.Row > t.Row {
			a, b, s, t = b, a, t, s
		}
		gap := b.TopLeft.X - a.TopLeft.X - a.Width
		extent := e.LabelDimensions.Width
		if !horizontal {
			if s.Column >= t.Column+t.Columns || t.Column >= s.Column+s.Columns {
				continue
			}
			gap = b.TopLeft.Y - a.TopLeft.Y - a.Height
			extent = e.LabelDimensions.Height
		}
		extra := minimumLinkGap(e, extent, true) - gap
		if extra <= 0 {
			continue
		}
		if occupied == nil {
			occupied = captionObstacles(gd.objects, p.direct, nil, 0)
		}
		if !captionBlocked(e, m.original, occupied, plan.captions) {
			continue
		}
		if x == nil {
			x, y = make([]float64, gd.columns), make([]float64, gd.rows)
		}
		if horizontal {
			x[t.Column] = max(x[t.Column], extra)
		} else {
			y[t.Row] = max(y[t.Row], extra)
		}
	}
	if x == nil {
		return false
	}
	return gd.adjustTracks(x, y, false)
}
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

func routeLabels(edges []*d2graph.Edge, count int) []captionMove {
	labels := make([]captionMove, 0, count)
	var c d2target.Connection
	for _, e := range edges {
		if e.Label.Value == "" || e.LabelPosition == nil || len(e.Route) < 2 {
			continue
		}
		d2exporter.ExportConnectionForLayout(&c, e, nil)
		if box := captionBox(&c); box.TopLeft != nil {
			labels = append(labels, captionMove{edge: e, original: box})
		}
	}
	return labels
}

// Collect all obstructions at the current size. The caller may be
// testing a proposed route, so use the current tips and tangents.
func captionObstacles(objects []*d2graph.Object, edges []*d2graph.Edge, container *d2graph.Object, extra int) []geo.Box {
	occupied := make([]geo.Box, 0, len(objects)+2*len(edges)+extra+1)
	for _, o := range objects {
		occupied = append(occupied, *o.Box)
	}
	if container != nil && container.HasLabel() && container.LabelPosition != nil {
		if pt := container.GetLabelTopLeft(); pt != nil {
			occupied = append(occupied, geo.Box{TopLeft: pt, Width: float64(container.LabelDimensions.Width), Height: float64(container.LabelDimensions.Height)})
		}
	}
	for _, e := range edges {
		src, dst := e.Arrowheads()
		if src != d2target.NoArrowhead {
			occupied = append(occupied, markerBox(e, e.Src, src, e.Route[0], e.Route[1]))
		}
		if dst != d2target.NoArrowhead {
			last := len(e.Route) - 1
			occupied = append(occupied, markerBox(e, e.Dst, dst, e.Route[last], e.Route[last-1]))
		}
	}
	return occupied
}

// Work within the final panel. Before measuring its parent, use the
// footprint of the grid including any outside lanes it already needs.
func (p *Placement) routeBounds(container *d2graph.Object) *geo.Box {
	if container != nil {
		return container.LayoutInnerBox()
	}
	l, t, r, b := p.gd.routeExtent(p.direct)
	return geo.NewBox(geo.NewPoint(l, t), r-l, b-t)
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
	occupied := captionObstacles(p.gd.objects, p.direct, container, count)
	labels := routeLabels(p.direct, count)
	inner := p.routeBounds(container)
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
	if !sweepEmpty(e, edges, box, a, b, vertical) {
		return geo.Box{}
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
			if o.TopLeft == e.Src.TopLeft && captionCorner(e.Src, b) || o.TopLeft == e.Dst.TopLeft && captionCorner(e.Dst, b) {
				continue
			}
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
		for _, delta := range [...]float64{0, 2, -2, 5, -5, 10, -10, 16, -16, 24, -24, 40, -40, 64, -64, 14, -14, 128, -128, (.5 - at) * length, (.25 - at) * length, (.75 - at) * length} {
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

// A caption may use the unpainted corner of its own endpoint. Test its
// nearest corner, with room for the outline and rounding in the renderer.
func captionCorner(n *d2graph.Object, b geo.Box) bool {
	switch n.Shape.Value {
	case d2target.ShapeHexagon, d2target.ShapeOval, d2target.ShapeCircle, d2target.ShapeDiamond:
	default:
		return false
	}
	if n.Width <= 0 || n.Height <= 0 {
		return false
	}
	x, y := n.Center(), b.Center()
	pad := n.StrokeWidth()/2 + 2
	dx := max(0, math.Abs(x.X-y.X)-b.Width/2-pad) / n.Width
	dy := max(0, math.Abs(x.Y-y.Y)-b.Height/2-pad) / n.Height
	if n.Shape.Value == d2target.ShapeDiamond {
		// Include the rounding on the four vertices.
		return dx+dy > .51
	}
	if n.Shape.Value == d2target.ShapeHexagon {
		// The top vertices are a quarter-width in. Allow for the slight
		// asymmetry of the two side vertices at 43.6/87.3 of the height.
		return 2*dx+dy > 1.001
	}
	return dx*dx+dy*dy > .25
}

// A perpendicular wire that crosses the whole swept region keeps its
// crossing. Never pass another bend, endpoint or parallel run.
func crossesStrip(s geo.Segment, a, b *geo.Point, lo, hi float64, vertical bool) bool {
	x, y, u, v := s.Start.X, s.Start.Y, s.End.X, s.End.Y
	if vertical {
		return y == v && min(a.Y, b.Y) < y && y < max(a.Y, b.Y) && min(x, u) < lo && max(x, u) > hi
	}
	return x == u && min(a.X, b.X) < x && x < max(a.X, b.X) && min(y, v) < lo && max(y, v) > hi
}

// Leave a full port pitch at both ends of both segments. A shared
// endpoint is not a crossing that can be preserved by moving a line.
func crossesLane(s geo.Segment, a, b *geo.Point) bool {
	hit := geo.IntersectionPoint(a, b, s.Start, s.End)
	if hit == nil {
		return false
	}
	for _, p := range [...]*geo.Point{a, b, s.Start, s.End} {
		if math.Hypot(p.X-hit.X, p.Y-hit.Y) <= 16 {
			return false
		}
	}
	return true
}

func sweepEmpty(e *d2graph.Edge, edges []*d2graph.Edge, box geo.Box, a, b geo.Point, vertical bool) bool {
	lo, hi := loopSpan(&box, !vertical)
	for _, o := range edges {
		if e == o {
			continue
		}
		for i, q := range o.Route[1:] {
			s := geo.Segment{Start: o.Route[i], End: q}
			if len(e.Route) == 2 {
				old := e.Route[0]
				if vertical && math.Abs(old.X-s.Start.X) <= 1 && math.Abs(old.X-s.End.X) <= 1 && math.Abs(a.X-old.X) >= 4 {
					continue
				}
				if !vertical && math.Abs(old.Y-s.Start.Y) <= 1 && math.Abs(old.Y-s.End.Y) <= 1 && math.Abs(a.Y-old.Y) >= 4 {
					continue
				}
			}
			if crossesStrip(s, &a, &b, lo, hi, vertical) || !hitsLoopStrip(box, s) {
				continue
			}
			// Preserve a crossing between two straight connections only.
			// The last segment of a turn can move again when its panel
			// stretches. Prefer a clear lane there.
			if len(e.Route) == 2 && len(o.Route) == 2 && s.Start.X != q.X && s.Start.Y != q.Y &&
				crossesLane(s, e.Route[0], e.Route[1]) && crossesLane(s, &a, &b) {
				continue
			}
			return false
		}
	}
	return true
}
