package d2grid

import (
	"math"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A fitted cell can leave an opening in an otherwise occupied track.
// The first set of routes tells us which openings are in use. Take
// the maximum shortfall at each boundary so calls can share the gap.
func (p *Placement) openCaptions(root *d2graph.Object) bool {
	gd := p.gd
	// moveTips excludes ports, shared tracks, fixed connections and grids
	// with more than 128 cells.
	plan := loopPlan{edges: p.direct}
	if !p.moveTips || gd.mapped == nil || len(p.direct) > 64 || !plan.bounded() {
		return false
	}
	var x, y, pending []float64
	var occupied []geo.Box
	overlap := false
	for _, m := range plan.labels() {
		e := m.edge
		if e.Src == e.Dst {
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
		gap, extent := b.TopLeft.X-a.TopLeft.X-a.Width, e.LabelDimensions.Width
		if !horizontal {
			if s.Column >= t.Column+t.Columns || t.Column >= s.Column+s.Columns {
				continue
			}
			gap, extent = b.TopLeft.Y-a.TopLeft.Y-a.Height, e.LabelDimensions.Height
		}
		need := minimumLinkGap(e, extent, true)
		short := gap <= need
		if !gd.hasInsetCells && (len(e.Route) != 2 || gap >= need) {
			continue
		}
		r := e.Route
		// A vertical line can retain a waypoint on a row boundary.
		straight := len(r) == 2 || len(r) == 3 && r[0].X == r[1].X && r[1].X == r[2].X
		adjacent := s.Row+s.Rows == t.Row
		if !straight {
			if root.HeightAttr != nil && !horizontal && s.Column == t.Column && !adjacent && m.boxedIn(p, s, t) {
				if y == nil {
					x, y = make([]float64, gd.columns), make([]float64, gd.rows)
				}
				y[t.Row] = max(y[t.Row], m.original.Height+2*label.PADDING)
				continue
			}
			// A bypass does not need its entire label between the faces.
			// Only ask for room where the approach is actually obstructed.
			last := len(r) - 1
			if horizontal && r[0].Y != r[last].Y ||
				!horizontal && (!adjacent || r[0].X != r[1].X || r[last].X != r[last-1].X) {
				continue
			}
			need = gap
		}
		if gap >= need && !gd.fitted && gd.rows*gd.columns == len(gd.objects) {
			continue
		}
		if occupied == nil {
			occupied = captionObstacles(gd.objects, p.direct, nil, 0)
		}
		crowded := captionBlocked(e, m.original, nil, plan.captions)
		if !crowded && !captionBlocked(e, m.original, occupied, nil) {
			// After the columns widen, a short dogleg can straighten
			// into a neighboring cell. Only apply its row clearance if
			// we actually change the column gaps.
			if !horizontal && !straight && short {
				if d := need - m.verticalGap(gd, a, b, adjacent, false, gap); d > 0 {
					if pending == nil {
						pending = make([]float64, gd.rows)
					}
					pending[t.Row] = max(pending[t.Row], d)
				}
			}
			continue
		}
		overlap = overlap || crowded && gd.hasInsetCells
		if x == nil {
			x, y = make([]float64, gd.columns), make([]float64, gd.rows)
		}
		if !horizontal {
			if gd.hasInsetCells {
				marks := linkMarkers(e)
				masked := marks.overlaps(m.original)
				// A crossing next to a flat face can pin the text against
				// its own arrowhead. Leave room for a separate caption.
				pinned := masked && straight && adjacent && (plainCell(a) || plainCell(b)) &&
					m.coversWire(captionBody(e, m.original), p.direct) &&
					!captionBlocked(e, m.original, occupied[:len(gd.objects)], nil)
				if gap <= need && (crowded || pinned) {
					y[t.Row] = max(y[t.Row], m.original.Height+2*label.PADDING)
				}
				gap = m.verticalGap(gd, a, b, adjacent, masked, gap)
			}
			y[t.Row] = max(y[t.Row], need-gap)
			continue
		}
		if !gd.hasInsetCells {
			x[t.Column] = max(x[t.Column], need-gap)
			continue
		}
		group := gd.links[linkPair(a, b)]
		if root.WidthAttr != nil && gap < need && group.labels > 2 {
			// Filling a fixed panel can change which of the parallel calls
			// uses this opening. Fit the widest of their captions.
			need = max(need, minimumLinkGap(e, int(group.labelWidth), true))
		}
		x[t.Column] = max(x[t.Column], need-gap)
		marks := linkMarkers(e)
		opening := captionOpening{
			left: a, right: b, start: s, end: t,
			shared:   s.Row == t.Row && s.Rows == t.Rows,
			parallel: group.labels > 1,
			masked:   gap >= need && marks.overlaps(m.original),
		}
		opening.across(gd, &m, x, y, crowded, gap < need && group.count > 2)
		if captionBlocked(e, m.original, occupied[len(gd.objects):], nil) {
			opening.arrows(p, &m, x, y)
		}
	}
	if x == nil {
		return false
	}
	if root.WidthAttr != nil && !overlap && gd.keepParallelLanes(root, sum(x)) {
		return false
	}
	if pending != nil && sum(x) > 0 {
		for i, d := range pending {
			y[i] = max(y[i], d)
		}
	}
	return gd.adjustTracks(x, y, false)
}

// Widening one gap can consume the room that separates a group of
// parallel calls when filling a fixed panel. If the tracks grow past
// the requested width there is no extra space to distribute.
func (gd *gridDiagram) keepParallelLanes(root *d2graph.Object, extra float64) bool {
	width, _ := strconv.Atoi(root.WidthAttr.Value)
	pad, _ := gd.padding(root)
	initial := gd.width + float64(2*pad)
	if gd.hasInsetCells && initial < float64(width) && initial+extra >= float64(width) {
		return false
	}
	for _, group := range gd.links {
		if group.count > 2 && group.labels > 1 {
			return true
		}
	}
	return false
}

// A fitted shape can grow into the innermost of several U-shaped
// bypasses as the panel stretches. Leave room at the last row for
// the label if the outer lanes prevent moving the turns outward.
func (m *captionMove) boxedIn(p *Placement, s, t d2graph.GridArea) bool {
	gd := p.gd
	e, box := m.edge, m.original
	r := e.Route
	if len(r) != 4 || r[1].X != r[2].X || gd.links[linkPair(e.Src, e.Dst)].labels < 3 {
		return false
	}
	// A circle or square in the intervening track can grow sideways
	// when the parent increases the height.
	track := gd.mapped.x[s.Column]
	if box.TopLeft.X+box.Width <= track.start || box.TopLeft.X >= track.end {
		return false
	}
	for i, shape := range gd.objects {
		v := gd.area(i)
		if v.Row < s.Row+s.Rows || v.Row >= t.Row || v.Column != s.Column {
			continue
		}
		if box.TopLeft.Y < shape.TopLeft.Y+shape.Height && box.TopLeft.Y+box.Height > shape.TopLeft.Y &&
			gridAspectLimit(shape.Shape.Value) == 1 && shape.Width < track.end-track.start {
			// If there is room outside the track, widen the two turns at
			// their final positions without requesting another route.
			x := track.end + 2
			if r[1].X < track.start {
				x = track.start - box.Width - 2
			} else if r[1].X <= track.end {
				return false
			}
			box.TopLeft = geo.NewPoint(x, box.TopLeft.Y)
			return m.coversWire(captionBody(e, box), p.direct)
		}
	}
	return false
}

// A short cell centered in a tall track can leave a misleadingly large
// gap. A wide caption must clear the cells on either side of the wire.
func (m *captionMove) verticalGap(gd *gridDiagram, a, b *d2graph.Object, adjacent, masked bool, gap float64) float64 {
	box := m.original
	top, bottom := a.TopLeft.Y+a.Height, b.TopLeft.Y
	for _, o := range gd.objects {
		if o == a || o == b || o.TopLeft.X >= box.TopLeft.X+box.Width || o.TopLeft.X+o.Width <= box.TopLeft.X {
			continue
		}
		near, far := o.TopLeft.Y, o.TopLeft.Y+o.Height
		if adjacent {
			inGap := near < bottom && far > top
			obstructs := box.Overlaps(*o.Box) || inGap && (masked || len(m.edge.Route) > 2)
			if room := max(bottom-far, near-top); room >= 0 && obstructs {
				gap = min(gap, room)
			}
		} else if masked {
			// A label tucked against an intervening cell can hide its own tip.
			if d := near - (box.TopLeft.Y + box.Height); d >= 0 && d <= label.PADDING {
				gap = min(gap, near-top)
			}
			if d := box.TopLeft.Y - far; d >= 0 && d <= label.PADDING {
				gap = min(gap, bottom-far)
			}
		}
	}
	return gap
}

// Keep the physical cell bounds together with their logical spans.
// Track indices run left to right regardless of the arrow direction.
type captionOpening struct {
	left, right              *d2graph.Object
	start, end               d2graph.GridArea
	shared, parallel, masked bool
}

func (o *captionOpening) across(gd *gridDiagram, m *captionMove, x, y []float64, crowded, wideningGroup bool) {
	s, t, box := o.start, o.end, m.original

	// When three or more links move into the wider opening, a second
	// label can land on an inset cell that was flush with the first.
	stacked := wideningGroup && o.shared && s.Rows == 1 && o.parallel &&
		!box.Overlaps(*o.left.Box) && !box.Overlaps(*o.right.Box)
	for i, n := range gd.objects {
		if n == o.left || n == o.right {
			continue
		}
		v := gd.area(i)
		if v.Row > max(s.Row, t.Row) && box.TopLeft.Y < n.TopLeft.Y && box.Overlaps(*n.Box) && !captionCorner(n, box) {
			y[v.Row] = max(y[v.Row], box.Height)
		}
		if stacked && v.Row == s.Row && v.Rows > 1 && v.Column >= s.Column+s.Columns && v.Column < t.Column &&
			math.Abs(box.TopLeft.Y+box.Height-n.TopLeft.Y) < 1 {
			// A cell centered over a gap moves by half the extra distance.
			y[v.Row+1] = max(y[v.Row+1], 2*(box.Height+label.PADDING))
		}
	}
	if !o.shared || s.Rows == 1 || s.Column+s.Columns == t.Column {
		return
	}

	switch {
	case o.masked && box.Overlaps(*o.right.Box):
		x[t.Column] = max(x[t.Column], math.Ceil(2*(box.TopLeft.X+box.Width-o.right.TopLeft.X)))
	case o.masked && box.Overlaps(*o.left.Box):
		k := s.Column + s.Columns
		x[k] = max(x[k], math.Ceil(2*(o.left.TopLeft.X+o.left.Width-box.TopLeft.X)))
	case crowded && box.TopLeft.Y >= gd.mapped.y[t.Row].end && o.parallel:
		y[t.Row+1] = max(y[t.Row+1], box.Height+2*label.PADDING)
	}
}

// A marker can protrude into the opening even when its cell does
// not. Move the boundary on the side from which the arrow arrives.
func (o *captionOpening) arrows(p *Placement, m *captionMove, x, y []float64) {
	s, t, box := o.start, o.end, m.original

	for _, e := range p.direct {
		if e == m.edge {
			continue
		}
		vertical := len(e.Route) == 2 && math.Abs(e.Route[0].X-e.Route[1].X) <= 1
		for j, mark := range linkMarkers(e) {
			if mark.TopLeft == nil || !mark.Overlaps(box) {
				continue
			}
			owner := e.Src
			if j == 1 {
				owner = e.Dst
			}
			i := slices.Index(p.gd.objects, owner)
			if i < 0 {
				continue
			}
			v := p.gd.area(i)
			between := v.Column >= s.Column+s.Columns && v.Column < t.Column
			switch {
			case vertical && o.shared && o.masked && between && v.Row > s.Row && v.Row < s.Row+s.Rows:
				// Two opposing tips leave no room to slide the text.
				// Reserve space up to the crossing instead of the far cell.
				need := minimumLinkGap(m.edge, m.edge.LabelDimensions.Width, true)
				x[v.Column] = max(x[v.Column], need-(e.Route[0].X-o.left.TopLeft.X-o.left.Width))
			case vertical && v.Row+v.Rows <= min(s.Row, t.Row):
				row := v.Row + v.Rows
				y[row] = max(y[row], math.Ceil(mark.TopLeft.Y+mark.Height-box.TopLeft.Y+label.PADDING))
			case vertical && v.Row >= max(s.Row+s.Rows, t.Row+t.Rows):
				y[v.Row] = max(y[v.Row], math.Ceil(box.TopLeft.Y+box.Height-mark.TopLeft.Y+2))
			case o.shared && v.Row == s.Row && v.Rows < s.Rows && len(e.Route) == 2 &&
				owner.TopLeft.Y+owner.Height < box.TopLeft.Y && mark.Overlaps(captionBody(m.edge, box)):
				x[t.Column] = max(x[t.Column], math.Ceil(mark.Width+label.PADDING))
			case e.Src == e.Dst && v.Rows > 1 && s.Row == t.Row && v.Row == t.Row && mark.TopLeft.Y >= box.TopLeft.Y:
				// Keep the center of a loop on a whole pixel.
				row := v.Row + v.Rows - 1
				y[row] = max(y[row], 2*math.Ceil(box.Height/2))
			}
		}
	}
}
