package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// Leave this much space between an outside name and a passing arrow.
const nameWireGap = 2

// Pick a free face before measuring margins. Keep the bottom free for
// a detour at a corner. For a spanning cell, prefer the side away from
// its busiest neighbors. Explicit label positions never enter the plan.
func (gd *gridDiagram) planNames(edges []*d2graph.Edge) {
	type sides struct {
		top, left, right bool
		bottom           int
		bottomLane       float64
		bias, calls      int
		movable          bool
	}
	cells := make(map[*d2graph.Object]int, len(gd.objects))
	busy := make([]sides, len(gd.objects))
	for i, o := range gd.objects {
		cells[o] = i
		busy[i].movable = o.HasOutsideBottomLabel() && o.HasLabel() && o.LabelPosition == nil && o.Attributes.LabelPosition == nil && len(o.ChildrenArray) == 0
	}
	add := func(o, p *d2graph.Object, e *d2graph.Edge) {
		i, here := cells[o]
		j, there := cells[p]
		if o == p || !here || !there || !busy[i].movable {
			return
		}
		a, b := gd.area(i), gd.area(j)
		n := &busy[i]
		n.calls++
		if a.Columns > 1 && b.Columns < a.Columns {
			delta := 2*(b.Column-a.Column) + b.Columns - a.Columns
			switch {
			case delta < 0:
				n.bias++
			case delta > 0:
				n.bias--
			}
		}
		n.top = n.top || b.Row+b.Rows <= a.Row
		if b.Row >= a.Row+a.Rows {
			n.bottom++
			if b.Column < a.Column+a.Columns && a.Column < b.Column+b.Columns {
				// Match the marker and the gap used by placeLine for shiftLane.
				_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
				n.bottomLane = height + nameWireGap
			}
		}
		n.left = n.left || b.Column+b.Columns <= a.Column
		n.right = n.right || b.Column >= a.Column+a.Columns
	}
	for _, e := range edges {
		add(e.Src, e.Dst, e)
		add(e.Dst, e.Src, e)
	}
	gd.names = make(map[*d2graph.Object]label.Position)
	for i, n := range busy {
		area, o := gd.area(i), gd.objects[i]
		if n.calls == 0 {
			// A link between two other cells can pass below the figure.
			if n.movable {
				gd.names[o] = label.OutsideBottomCenter
			}
			continue
		}
		gd.linkedNames = true
		// Bound track growth even when hundreds of lines share a face.
		// Use the default 16px pitch, with room for a caption on each
		// horizontal run or two columns of arrivals on a wide service.
		const pitch = 16
		// The head and shoulder cutouts on a person leave only part of
		// each face usable. Leave room for two independent approaches.
		crowded := n.calls > 2 || n.calls == 2 && (n.left || n.right) && gd.rows > 1
		if crowded && o.Shape.Value == d2target.ShapePerson && o.HeightAttr == nil {
			const minPersonHeight = 4 * (pitch + 2*label.PADDING)
			o.Height = max(o.Height, minPersonHeight, pitch*float64(min(10, n.calls)))
		}
		// A wide panel can distribute these ports as it grows. A
		// fixed-width span needs room for both groups before routing.
		if area.Columns > 1 && n.calls >= 6 && o.WidthAttr == nil && (gd.frame == nil || o.GridSizing != nil && o.GridSizing.FitWidth) {
			o.Width = max(o.Width, 2*pitch*float64(min(8, n.calls)))
			if o.Shape.Value == d2target.ShapePerson && o.HeightAttr == nil {
				o.Height = max(o.Height, math.Ceil(o.Width/shape.PERSON_AR_LIMIT))
			}
		}
		if area.Rows > 1 && o.HeightAttr == nil {
			o.Height = max(o.Height, (pitch+2*label.PADDING)*float64(min(10, n.calls)))
		}
		if area.Rows > 1 && o.WidthAttr == nil && o.Shape.Value == d2target.ShapePerson {
			o.Width = max(o.Width, math.Ceil(o.Height/shape.PERSON_AR_LIMIT))
		}
		switch {
		case area.Rows > 1 && n.left && n.right:
			gd.names[o] = label.OutsideLeftMiddle
		case n.top && n.bottom == 0 && n.right != n.left:
			if n.right {
				gd.names[o] = label.OutsideLeftMiddle
			} else {
				gd.names[o] = label.OutsideRightMiddle
			}
		case n.bottom == 0:
			gd.names[o] = label.OutsideBottomCenter
		case !n.top:
			gd.names[o] = label.OutsideTopCenter
		case n.left && n.right:
			// A diagonal can turn onto either face. Only reserve a lane
			// beside the name for a call aligned with the bottom face.
			// Calls on the other three sides do not consume this lane.
			if n.bottomLane == 0 {
				gd.names[o] = label.OutsideBottomCenter
				break
			}
			if n.bottom == 1 && o.WidthAttr == nil {
				gd.names[o] = label.OutsideBottomCenter
				o.Width = max(o.Width, float64(o.LabelDimensions.Width)+2*n.bottomLane)
				break
			}
			gd.names[o] = label.OutsideLeftTop
			// Keep the approach at mid-height clear of the label.
			if o.HeightAttr == nil {
				o.Height = max(o.Height, 2*float64(o.LabelDimensions.Height)+4*label.PADDING)
			}
		case n.left || !n.right && n.bias > 0:
			gd.names[o] = label.OutsideRightMiddle
		default:
			gd.names[o] = label.OutsideLeftMiddle
		}
	}
}

func sideName(pos label.Position) bool {
	return pos == label.OutsideLeftMiddle || pos == label.OutsideLeftTop || pos == label.OutsideRightMiddle
}

// Side labels in different rows can share a gutter. Leave space for
// both when two labels face each other across the same gap.
func (gd *gridDiagram) spaceNames(x *axisTracks) {
	var sides [][2]float64
	for o, pos := range gd.names {
		if !sideName(pos) {
			continue
		}
		slot := x.slots[o]
		i, side := slot.track, 0
		if pos == label.OutsideRightMiddle {
			i, side = slot.last+1, 1
		}
		if i <= 0 || i >= len(x.extra) {
			continue
		}
		if sides == nil {
			sides = make([][2]float64, len(x.extra))
		}
		sides[i][side] = max(sides[i][side], float64(o.LabelDimensions.Width)+2*label.PADDING)
		x.extra[i] = max(x.extra[i], sides[i][0]+sides[i][1]-float64(gd.horizontalGap))
	}
}

func (gd *gridDiagram) nameClearance(a, b *d2graph.Object, horizontal, busy bool, extent int, need float64) float64 {
	// Stretching can reclaim the old label margin. Keep
	// the shaft clear even when that margin disappears.
	if gd.frame != nil {
		for _, o := range [...]*d2graph.Object{a, b} {
			pos, ok := gd.names[o]
			if !ok {
				continue
			}
			m := o.GetMargin()
			if horizontal {
				need += m.Left + m.Right
			} else {
				need += m.Top + m.Bottom
				if pos == label.OutsideLeftTop {
					need = max(need, float64(o.LabelDimensions.Height)+2*label.PADDING)
				}
			}
		}
	}
	// A turn sharing a gap with a caption needs room for the
	// stroke, the label background and the neighboring arrow.
	if (gd.fitted || gd.frame == nil && busy) && horizontal && extent > 0 {
		need += 3 * label.PADDING
	}
	return need
}

func nameBox(o *d2graph.Object) geo.Box {
	return geo.Box{TopLeft: o.GetLabelTopLeft(), Width: float64(o.LabelDimensions.Width), Height: float64(o.LabelDimensions.Height)}
}

// Actual paths can arrive on a different face than their endpoints
// suggest. First try to separate arrows on the finished outline. Then
// revisit each name within the final bounds. A side label can return
// to the bottom if the new frame has opened up enough space.
func (p *Placement) placeNames(container *d2graph.Object) {
	if !p.gd.canInspectRoutes(len(p.direct)) {
		return
	}
	plan := loopPlan{frame: container, objects: p.gd.objects, edges: p.direct, final: true}
	if !plan.bounded() {
		return
	}
	var inner *geo.Box
	// The arrows are already in place if no name belongs to one of their ends.
	moveTips := p.moveTips && p.gd.linkedNames
	if container != nil || moveTips {
		inner = p.routeBounds(container)
	}
	if moveTips {
		plan.inner = inner
		// Try to keep the usual name position by sliding a straight link.
		for _, e := range p.direct {
			if len(e.Route) != 2 || e.Src == e.Dst {
				continue
			}
			for _, o := range [...]*d2graph.Object{e.Src, e.Dst} {
				if _, ok := p.gd.names[o]; !ok {
					continue
				}
				b := nameBox(o)
				if hitsLoopStrip(b, geo.Segment{Start: e.Route[0], End: e.Route[1]}) && plan.slideLink(e, b, shiftLane) {
					break
				}
			}
		}
		plan.freeStraight(p.direct)
		if container == nil {
			plan.separateTips(p.direct)
		}
	}
	fixed := captionObstacles(p.gd.objects, p.direct, container, len(p.gd.objects)+len(p.direct))
	for _, m := range routeLabels(p.direct, 0) {
		fixed = append(fixed, m.original)
	}
	// Preserve declaration order when two names compete for one spot.
	moving := make([]*d2graph.Object, 0, len(p.gd.names))
	for _, o := range p.gd.objects {
		if _, ok := p.gd.names[o]; ok {
			moving = append(moving, o)
		} else if o.HasLabel() && o.LabelPosition != nil && label.FromString(*o.LabelPosition).IsOutside() {
			fixed = append(fixed, nameBox(o))
		}
	}
	n := len(fixed)
	for _, o := range moving {
		fixed = append(fixed, nameBox(o))
	}
	for i, o := range moving {
		idx := n + i
		clear := func(b geo.Box) bool {
			if container != nil && (!inner.Contains(b.TopLeft) || !inner.Contains(geo.NewPoint(b.TopLeft.X+b.Width, b.TopLeft.Y+b.Height))) {
				return false
			}
			b.TopLeft = geo.NewPoint(b.TopLeft.X-nameWireGap, b.TopLeft.Y-nameWireGap)
			b.Width += 2 * nameWireGap
			b.Height += 2 * nameWireGap
			for j, other := range fixed {
				if j != idx && b.Overlaps(other) {
					return false
				}
			}
			var name captionMove
			return !name.coversWire(b, p.direct)
		}
		box := fixed[idx]
		if (container == nil || !sideName(p.gd.names[o])) && clear(box) {
			continue
		}
		for _, pos := range [...]label.Position{
			label.OutsideBottomCenter, label.OutsideTopCenter,
			label.OutsideLeftMiddle, label.OutsideRightMiddle,
			label.OutsideLeftTop, label.OutsideLeftBottom,
			label.OutsideRightTop, label.OutsideRightBottom,
			label.OutsideTopLeft, label.OutsideTopRight,
			label.OutsideBottomLeft, label.OutsideBottomRight,
			label.OutsideCornerSE, label.OutsideCornerSW, label.OutsideCornerNE, label.OutsideCornerNW,
		} {
			box.TopLeft = pos.GetPointOnBox(o.Box, label.PADDING, box.Width, box.Height)
			if clear(box) {
				o.LabelPosition = new(pos.String())
				fixed[idx] = box
				break
			}
		}
	}
	// Moving a name can expose a free lane for parallel arrivals.
	if container != nil && moveTips {
		plan.captions = nil
		plan.separateTips(p.direct)
	}
}
