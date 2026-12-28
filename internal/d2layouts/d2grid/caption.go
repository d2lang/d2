package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func exportRoute(c *d2target.Connection, e *d2graph.Edge) d2exporter.LabelAdjustment {
	var theme *d2themes.Theme
	if e.Src.Graph != nil {
		theme = e.Src.Graph.Theme
	}
	return d2exporter.ExportConnectionForLayout(c, e, theme)
}

func captionBox(c *d2target.Connection) geo.Box {
	if p := c.GetLabelTopLeft(); p != nil {
		return captionAt(c, p)
	}
	return geo.Box{}
}

func captionAt(c *d2target.Connection, p *geo.Point) geo.Box {
	x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
	// The SVG stroke mask extends two pixels past the text on each side.
	// Plain captions already reserve a wider painted background.
	if c.Language != "" {
		x -= 2
		w += 4
	}
	p.X, p.Y = x, y
	return geo.Box{TopLeft: p, Width: w, Height: h}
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
		exportRoute(&c, e)
		if box := captionBox(&c); box.TopLeft != nil {
			labels = append(labels, captionMove{edge: e, original: box})
		}
	}
	return labels
}

func panelHeading(container *d2graph.Object) geo.Box {
	if container != nil && container.HasLabel() && container.LabelPosition != nil {
		if pt := container.GetLabelTopLeft(); pt != nil {
			return geo.Box{TopLeft: pt, Width: float64(container.LabelDimensions.Width), Height: float64(container.LabelDimensions.Height)}
		}
	}
	return geo.Box{}
}

func movableTopHeading(frame *d2graph.Object) bool {
	return frame.Attributes.LabelPosition == nil && frame.LabelPosition != nil &&
		*frame.LabelPosition == label.InsideTopCenter.String() &&
		frame.Icon == nil && frame.Tooltip == nil && frame.Link == nil && plainCell(frame)
}

// ClearTopEntries moves an automatic heading to the foot of a grid when
// it blocks a straight connection from above. Only the parent layout knows
// which side faces the other endpoint. Do this before routing that link.
func ClearTopEntries(g *d2graph.Graph, links []*d2graph.Edge) {
	// Leave panels with internal routes, competing links or connections to
	// the frame itself alone. Count once, even for a large set of panels.
	degree := make(map[*d2graph.Object]int)
	for _, e := range g.Edges {
		for _, n := range []*d2graph.Object{e.Src, e.Dst} {
			if n.Parent.IsGridDiagram() {
				degree[n.Parent]++
			}
			if n.IsGridDiagram() {
				degree[n]++
			}
		}
	}
	for _, e := range links {
		if talapaint.InvisibleEdge(e) {
			continue
		}
		cell, other := e.Src, e.Dst
		if cell.Box == nil || other.Box == nil || cell.TopLeft == nil || other.TopLeft == nil {
			continue
		}
		if cell.TopLeft.Y < other.TopLeft.Y {
			cell, other = other, cell
		}
		frame := cell.Parent
		if degree[frame] != 1 || !movableTopHeading(frame) || frame.GridMap != nil || frame.Parent.ClosestGridDiagram() != nil {
			continue
		}
		// A layered layout may stagger the two centers. If each center
		// faces the other box, check the middle of their shared span.
		if other.TopLeft.Y+other.Height > frame.TopLeft.Y || math.Abs(cell.Center().X-other.Center().X) > min(cell.Width, other.Width)/2 {
			continue
		}
		left := max(cell.TopLeft.X, other.TopLeft.X)
		right := min(cell.TopLeft.X+cell.Width, other.TopLeft.X+other.Width)
		x := (left + right) / 2
		title := panelHeading(frame)
		if title.TopLeft == nil || x < title.TopLeft.X || x > title.TopLeft.X+title.Width {
			continue
		}
		clearTopEntry(frame, cell)
	}
}

func clearTopEntry(frame, cell *d2graph.Object) {
	// Swap the top and bottom insets without reversing the rows. Every
	// cell moves by the same amount and the outer box stays fixed.
	top, bottom := cell.TopLeft.Y, cell.TopLeft.Y+cell.Height
	for _, c := range frame.ChildrenArray {
		if c.TopLeft.Y < top || len(c.ChildrenArray) != 0 || c.Icon != nil || c.Top != nil || c.Left != nil ||
			c.Is3D() || c.IsMultiple() || c.NearKey != nil {
			return
		}
		if c.LabelPosition != nil {
			pos := label.FromString(*c.LabelPosition)
			if pos.IsOutside() || pos.IsBorder() {
				return
			}
		}
		bottom = max(bottom, c.TopLeft.Y+c.Height)
	}
	dy := (frame.TopLeft.Y + frame.Height - bottom) - (top - frame.TopLeft.Y)
	if dy > 0 || -dy > float64(frame.LabelDimensions.Height+2*label.PADDING) {
		return
	}
	for _, c := range frame.ChildrenArray {
		c.TopLeft.Y += dy
	}
	frame.LabelPosition = new(label.InsideBottomCenter.String())
}

// Collect all obstructions at the current size. The caller may be
// testing a proposed route, so use the current tips and tangents.
func captionObstacles(objects []*d2graph.Object, edges []*d2graph.Edge, container *d2graph.Object, extra int) []geo.Box {
	occupied := make([]geo.Box, 0, len(objects)+2*len(edges)+extra+1)
	for _, o := range objects {
		occupied = append(occupied, *o.Box)
	}
	if heading := panelHeading(container); heading.TopLeft != nil {
		occupied = append(occupied, heading)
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

// A panel with cross-cell links or nested diagrams cannot check
// its captions against just the cells and direct connections.
func (p *Placement) canCheckCaptions() bool {
	return p.gd.canInspectRoutes(len(p.direct)) && len(p.children) == 0 && len(p.cross) == 0
}

// A panel can stretch a line or change its angle. Text and marker sizes
// stay fixed, and the label background rounds to whole pixels. Check
// the final positions of automatically placed captions in small panels.
func (p *Placement) checkCaptions(container *d2graph.Object) {
	p.hiddenWire = false
	if !p.canCheckCaptions() {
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
	// Trace approaches after fitting a nested panel and before
	// testing the label positions on those final routes.
	if container != nil && p.moveTips {
		for _, e := range p.direct {
			stopAtOutline(e)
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
			b = m.widen(inner, occupied, labels, p)
		}
		if b.TopLeft == nil {
			if len(labels) == 1 {
				p.hiddenWire = true
				continue
			}
			b = m.place(inner, occupied, nil, p.direct)
			if b.TopLeft == nil || !m.makeRoom(b, inner, occupied, labels, p.direct) {
				m.side = ""
				p.hiddenWire = true
				continue
			}
		}
		m.apply(b)
	}

	// Two or more blocked captions can require a coordinated move.
	// Commit only if the entire group fits.
	base := len(occupied)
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
			// A line can move with its caption once the panel is final.
			if p.moveTips && p.gd.hasInsetCells && !p.gd.linkedNames &&
				(container != nil || p.gd.frame == nil) {
				plan := loopPlan{objects: p.gd.objects, edges: p.direct, frame: container, inner: inner, final: true, captions: labels}
				if plan.bounded() {
					plan.clearCaption(occupied[:base])
				}
			}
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
func (m *captionMove) widen(inner *geo.Box, occupied []geo.Box, labels []captionMove, grid *Placement) geo.Box {
	e := m.edge
	p := e.Route
	if len(p) != 4 || e.Src == e.Dst || e.SrcEdge != nil || e.DstEdge != nil ||
		e.SrcArrowhead != nil || e.DstArrowhead != nil || e.Style.StrokeWidth != nil {
		return geo.Box{}
	}
	// The two bends in a U can be slightly offset from their ports
	// after rounding a curved border. Keep their approaches on the same
	// side of the shape, and allow only the rounding error to straighten.
	plan := loopPlan{inner: inner}
	if !plan.canSlide(e.Src) || !plan.canSlide(e.Dst) ||
		!grid.moveTips && (!plainCell(e.Src) || !plainCell(e.Dst)) {
		return geo.Box{}
	}
	a, b := *p[1], *p[2]
	vertical := a.X == b.X
	d, extent := a.Y-p[0].Y, m.original.Height
	if vertical {
		if (p[0].X-a.X)*(p[3].X-b.X) <= 0 || (a.Y-b.Y)*(p[0].Y-p[3].Y) <= 0 ||
			math.Abs(p[0].Y-a.Y) > .5 || math.Abs(p[3].Y-b.Y) > .5 {
			return geo.Box{}
		}
		d, extent = a.X-p[0].X, m.original.Width
	} else if a.Y != b.Y || (p[0].Y-a.Y)*(p[3].Y-b.Y) <= 0 || (a.X-b.X)*(p[0].X-p[3].X) <= 0 ||
		math.Abs(p[0].X-a.X) > .5 || math.Abs(p[3].X-b.X) > .5 {
		return geo.Box{}
	}
	const pad = 2
	shift := extent/2 + pad - math.Abs(d)
	if shift <= 0 {
		return geo.Box{}
	}
	if vertical {
		a.X += math.Copysign(shift, d)
		b.X = a.X
		a.Y, b.Y = p[0].Y, p[3].Y
	} else {
		a.Y += math.Copysign(shift, d)
		b.Y = a.Y
		a.X, b.X = p[0].X, p[3].X
	}
	box := loopStrip(p[1], &b, pad)
	if !inner.Contains(&a) || !inner.Contains(&b) || captionBlocked(e, box, occupied, labels) {
		return geo.Box{}
	}
	if !sweepEmpty(e, grid.direct, box, a, b, vertical) {
		return geo.Box{}
	}
	old := e.LabelPercentage
	e.Route, e.LabelPercentage = geo.Route{p[0], &a, &b, p[3]}, new(.5)
	var cells []*d2graph.Object
	if grid.gd.hasInsetCells && grid.moveTips {
		cells = grid.gd.objects
	}
	next := m.placeBeside(inner, occupied, labels, grid.direct, cells)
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
	return captionBlockedBy(e, b, occupied, remaining, nil)
}

// During the last search, the first obstacles correspond to the grid
// cells in order. A caption can use the empty corner of a curved cell.
func captionBlockedBy(e *d2graph.Edge, b geo.Box, occupied []geo.Box, remaining []captionMove, cells []*d2graph.Object) bool {
	for i, o := range occupied {
		if b.Overlaps(o) {
			if i < len(cells) && !cells[i].IsContainer() && captionCorner(cells[i], b) {
				continue
			}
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
	return m.placeBeside(inner, occupied, remaining, edges, nil)
}

func (m *captionMove) placeBeside(inner *geo.Box, occupied []geo.Box, remaining []captionMove, edges []*d2graph.Edge, cells []*d2graph.Object) geo.Box {
	return m.findSpot(inner, occupied, remaining, edges, cells, nil)
}

// After a path exchange, reject positions that leave the text on
// another call. Continue the same bounded search on the new route.
func (m *captionMove) findSpot(inner *geo.Box, occupied []geo.Box, remaining []captionMove, edges []*d2graph.Edge, cells []*d2graph.Object, peers *loopPlan) geo.Box {
	var c d2target.Connection
	// Search on the original route and check the painted position.
	// Storing a fraction from the rounded route applies the correction twice.
	adj := exportRoute(&c, m.edge)
	side, at := captionFraction(m.edge)
	length := geo.Route(m.edge.Route).Length()
	if length <= 0 {
		return geo.Box{}
	}

	// Prefer a small shift along the wire. Only try the ends once the
	// regular positions are exhausted and we know the final cell outlines.
	steps := [...]float64{0, 2, -2, 5, -5, 10, -10, 16, -16, 24, -24, 40, -40, 64, -64, 14, -14, 128, -128,
		(.5 - at) * length, (.25 - at) * length, (.75 - at) * length,
		// A caption already on the route can slide past another line of
		// text. Try the actual height of the painted labels.
		2 * m.original.Height, -2 * m.original.Height, (.125 - at) * length, (.875 - at) * length}
	offsets := steps[:]
	if cells == nil {
		offsets = offsets[:len(offsets)-2]
		if m.original.TopLeft == nil {
			offsets = offsets[:len(offsets)-2]
		}
	}
	// The renderer adjusts sequence messages and moving icons separately.
	// A plain grid label can use the same route measurement directly,
	// leaving rejected positions on the stack.
	ordinary := c.SequenceRole == "" && c.SequenceLabelOffsetY == 0 && c.MotionLabel == nil && c.IconAnimation == nil

	for i, s := range [...]label.Position{side, label.UnlockedTop, label.UnlockedBottom, label.UnlockedMiddle} {
		if i != 0 && s == side {
			continue
		}
		c.LabelPosition = s.String()
		for _, delta := range offsets {
			v := float64(float32(at + delta/length))
			if v < 0 || v > 1 {
				continue
			}
			c.LabelPercentage = adj.Project(v)
			var b geo.Box
			seg := -1
			if ordinary {
				var pt *geo.Point
				pt, seg = s.GetPointOnRoute(c.Route, c.StrokeWidth, c.LabelPercentage, float64(c.LabelWidth), float64(c.LabelHeight))
				if pt == nil {
					continue
				}
				b = captionAt(&c, pt)
			} else {
				b = captionBox(&c)
			}
			if b.TopLeft == nil || !inner.Contains(b.TopLeft) || !inner.Contains(&geo.Point{X: b.TopLeft.X + b.Width, Y: b.TopLeft.Y + b.Height}) || captionBlockedBy(m.edge, b, occupied, remaining, cells) {
				continue
			}
			body := b
			// Exchanging two calls must keep the full painted background clear.
			if cells != nil && peers == nil {
				body = captionBody(m.edge, b)
			}
			if m.coversWire(body, edges) {
				continue
			}
			if peers != nil && !peers.clearCall(m.edge, b, seg, s) {
				continue
			}
			m.side, m.at = c.LabelPosition, v
			// Copy the chosen point so trial positions stay local to the loop.
			return geo.Box{TopLeft: b.TopLeft.Copy(), Width: b.Width, Height: b.Height}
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

// A caption may use the unpainted corner of a cell. Test its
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

// As a last resort, free one caption within the existing panel. Each
// candidate is checked against the unchanged labels and real arrowheads.
// Return after a move since all the cached positions refer to the old route.
func (p *loopPlan) clearCaption(occupied []geo.Box) {
	labels := p.captions
	for _, m := range labels {
		if !m.movable() || !captionBlocked(m.edge, m.original, occupied, labels) {
			continue
		}
		edges := p.edges
		if b := m.placeBeside(p.inner, occupied, labels, edges, p.objects); b.TopLeft != nil {
			m.apply(b)
			return
		}

		// An existing crossing behind a label may be unavoidable. Protect
		// every wire that was clear while uncovering the cell or arrowhead.
		body := captionBody(m.edge, m.original)
		if m.coversWire(body, edges) {
			var clear []*d2graph.Edge
			for i, e := range edges {
				if !m.coversWire(body, edges[i:i+1]) {
					clear = append(clear, e)
				}
			}
			if b := m.placeBeside(p.inner, occupied, labels, clear, p.objects); b.TopLeft != nil {
				m.apply(b)
				return
			}
		}
		for _, e := range p.edges {
			if len(e.Route) != 2 {
				continue
			}
			marks := linkMarkers(e)
			if e != m.edge && !marks.overlaps(m.original) {
				continue
			}
			if p.slideLink(e, m.original, shiftCaption) {
				return
			}
		}
	}
}
