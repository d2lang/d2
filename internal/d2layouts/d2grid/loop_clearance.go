package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Avoid moving a loop until the ordinary connections have chosen their
// sides. The loop already has a measured footprint and a placed label.
type loopPlan struct {
	objects  []*d2graph.Object
	edges    []*d2graph.Edge
	captions []geo.Box
}

// Also bound the number of waypoints supplied by a custom router.
func (p *loopPlan) bounded() bool {
	remaining := 1024
	for _, e := range p.edges {
		remaining -= len(e.Route)
		if remaining < 0 || len(e.Route) < 2 || e.IsCurve {
			return false
		}
	}
	return true
}

// Slide just the last segment of a rectangular loop along its existing
// face. The outer corner and the measured overhang stay in place.
func (p *loopPlan) separateTips(loops []*d2graph.Edge) {
	_, height := d2target.DefaultArrowhead.Dimensions(loops[0].StrokeWidth())
	half, pitch := height/2, height+3
	for _, e := range loops {
		n := e.Src
		if len(e.Route) != 5 || !plainCell(n) || n.IsContainer() || n.Box.Contains(e.Route[2]) {
			continue
		}
		for _, end := range [...]int{0, 4} {
			if end == 0 && !e.SrcArrow || end == 4 && !e.DstArrow {
				continue
			}
			bend := 1
			if end == 4 {
				bend = 3
			}
			tip, turn := e.Route[end], e.Route[bend]
			if !p.occupied(e, n, tip, half) {
				continue
			}
			horizontal := tip.Y == turn.Y
			lo, hi := loopSpan(n.Box, horizontal)
			z := tip.X
			if horizontal {
				z = tip.Y
				if tip.X == turn.X || turn.X != e.Route[2].X || turn.Y == e.Route[2].Y {
					continue
				}
			} else if tip.X != turn.X || turn.Y != e.Route[2].Y || turn.X == e.Route[2].X {
				continue
			}
			lo += half
			hi -= half
			if hi <= lo {
				continue
			}

			// Try a free corner and the lanes beside the original port
			// before looking across the rest of the side.
			near, far, step := lo, hi, -pitch
			if z > (lo+hi)/2 {
				near, far, step = hi, lo, pitch
			}
			for _, slot := range [...]float64{near, z + step, z - step, (lo + hi) / 2, far, near - step, far + step} {
				if slot < lo || slot > hi || slot == z {
					continue
				}
				a, b := *tip, *turn
				if horizontal {
					a.Y, b.Y = slot, slot
				} else {
					a.X, b.X = slot, slot
				}
				if p.occupied(e, n, &a, half) || !p.clear(e, &a, &b, turn, half) {
					continue
				}
				path := append(geo.Route(nil), e.Route...)
				path[end], path[bend] = &a, &b
				if !anchorLoopCaption(e, path, end) {
					continue
				}
				e.Route = path
				break
			}
		}
	}
}

// Leave room for the arrow even when it shares a face with a bare line.
func (p *loopPlan) occupied(e *d2graph.Edge, node *d2graph.Object, tip *geo.Point, half float64) bool {
	for _, o := range p.edges {
		if e == o || len(o.Route) < 2 {
			continue
		}
		for _, first := range [...]bool{true, false} {
			if first && o.Src != node || !first && o.Dst != node {
				continue
			}
			arrow, q := o.SrcArrow, o.Route[0]
			if !first {
				arrow, q = o.DstArrow, o.Route[len(o.Route)-1]
			}
			clearance := 2*half + 1
			if !arrow {
				clearance = half + 2
			}
			if math.Abs(q.X-tip.X)+math.Abs(q.Y-tip.Y) < clearance {
				return true
			}
		}
	}
	return false
}

func loopCaptionBoxes(edges []*d2graph.Edge) []geo.Box {
	boxes := []geo.Box{}
	for _, e := range edges {
		if e.Label.Value == "" || e.LabelPosition == nil || len(e.Route) < 2 {
			continue
		}
		var c d2target.Connection
		d2exporter.ExportConnectionForLayout(&c, e, nil)
		if b := captionBox(&c); b.TopLeft != nil {
			boxes = append(boxes, b)
		}
	}
	return boxes
}

// The terminal and its extension are axis-aligned. A strip also
// catches a collinear wire or one entirely inside its bounds.
func loopStrip(a, b *geo.Point, pad float64) geo.Box {
	return geo.Box{
		TopLeft: geo.NewPoint(min(a.X, b.X)-pad, min(a.Y, b.Y)-pad),
		Width:   math.Abs(a.X-b.X) + 2*pad,
		Height:  math.Abs(a.Y-b.Y) + 2*pad,
	}
}

func hitsLoopStrip(box geo.Box, s geo.Segment) bool {
	return box.Contains(s.Start) || box.Contains(s.End) || box.Intersects(s, 0)
}

// A straight link moves as a whole. For a loop, also test the
// newly occupied part of the following segment if the turn moved out.
func (p *loopPlan) clear(e *d2graph.Edge, a, b, old *geo.Point, half float64) bool {
	box := loopStrip(a, b, half)
	var extra, marker geo.Box
	if old != nil {
		c := e.Route[2]
		if math.Abs(b.X-c.X)+math.Abs(b.Y-c.Y) > math.Abs(old.X-c.X)+math.Abs(old.Y-c.Y) {
			extra = loopStrip(b, old, 1)
		}
		marker = loopMarker(e, e.Src, a, b)
	}
	for _, n := range p.objects {
		if n != e.Src && n != e.Dst && (box.Overlaps(*n.Box) || extra.TopLeft != nil && extra.Overlaps(*n.Box)) {
			return false
		}
	}
	if p.captions == nil {
		p.captions = loopCaptionBoxes(p.edges)
	}
	for _, caption := range p.captions {
		if extra.TopLeft != nil && extra.Overlaps(caption) {
			return false
		}
		if !box.Overlaps(caption) {
			continue
		}
		// Behind a loop arrow the shaft is narrower than the marker.
		if old == nil || marker.Overlaps(caption) || caption.Overlaps(loopStrip(a, b, 1)) {
			return false
		}
	}
	for _, o := range p.edges {
		if o == e {
			continue
		}
		for j := 1; j < len(o.Route); j++ {
			s := geo.Segment{Start: o.Route[j-1], End: o.Route[j]}
			if hitsLoopStrip(box, s) || extra.TopLeft != nil && hitsLoopStrip(extra, s) {
				return false
			}
		}
	}
	return true
}

// Preserve distance from the unchanged end, accounting for the precision
// used at export. Reject a turn that would move the painted caption.
func anchorLoopCaption(e *d2graph.Edge, path geo.Route, end int) bool {
	if e.Label.Value == "" {
		return true
	}
	if e.LabelPosition == nil {
		return false
	}
	c := d2exporter.ToConnection(e, nil)
	old := c.GetLabelTopLeft()
	pos, at := label.FromString(c.LabelPosition).RouteFraction(c.LabelPercentage)
	before, after := geo.Route(e.Route).Length(), path.Length()
	dist := at * before
	if end == 0 {
		dist += after - before
	}
	if dist <= 0 || dist >= after {
		return false
	}
	at = dist / after
	text := pos.String()
	c.Route, c.LabelPosition, c.LabelPercentage = path, text, float64(float32(at))
	next := c.GetLabelTopLeft()
	if old == nil || next == nil || !old.Equals(next) {
		return false
	}
	e.LabelPosition, e.LabelPercentage = &text, &at
	return true
}

// Check the full painted bounds, including the cell outline.
func loopMarker(e *d2graph.Edge, n *d2graph.Object, tip, other *geo.Point) geo.Box {
	return markerBox(e, n, d2target.DefaultArrowhead, tip, other)
}

func markerBox(e *d2graph.Edge, n *d2graph.Object, head d2target.Arrowhead, tip, other *geo.Point) geo.Box {
	lo, hi, _ := head.MarkerBounds(other, tip, e.StrokeWidth(), n.StrokeWidth())
	return geo.Box{TopLeft: &lo, Width: hi.X - lo.X, Height: hi.Y - lo.Y}
}

// A straight, unlabeled call may fit beside the caption without any
// growth. Return true only if there is still an obscured marker.
func (p *loopPlan) maskedArrow(loops, links []*d2graph.Edge) bool {
	captions := loopCaptionBoxes(loops)
	if len(captions) == 0 {
		return false
	}
	for _, e := range links {
		path := e.Route
		last := len(path) - 1
		var from, to geo.Box
		if e.SrcArrow {
			from = loopMarker(e, e.Src, path[0], path[1])
		}
		if e.DstArrow {
			to = loopMarker(e, e.Dst, path[last], path[last-1])
		}
		for _, box := range captions {
			if e.SrcArrow && box.Overlaps(from) || e.DstArrow && box.Overlaps(to) {
				if !p.slideLink(e, box) {
					return true
				}
				break
			}
		}
	}
	return false
}

func loopSpan(box *geo.Box, horizontal bool) (float64, float64) {
	if horizontal {
		return box.TopLeft.Y, box.TopLeft.Y + box.Height
	}
	return box.TopLeft.X, box.TopLeft.X + box.Width
}

func (p *loopPlan) slideLink(e *d2graph.Edge, caption geo.Box) bool {
	if len(e.Route) != 2 || e.Label.Value != "" || !plainCell(e.Src) || !plainCell(e.Dst) || e.Src.IsContainer() || e.Dst.IsContainer() {
		return false
	}
	a, b := *e.Route[0], *e.Route[1]
	horizontal := a.Y == b.Y
	if !horizontal && a.X != b.X {
		return false
	}
	_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
	half := height / 2
	startMin, startMax := loopSpan(e.Src.Box, horizontal)
	endMin, endMax := loopSpan(e.Dst.Box, horizontal)
	left, right := loopSpan(&caption, horizontal)
	for _, slot := range [...]float64{left - half - 1, right + half + 1} {
		if slot < max(startMin, endMin)+half || slot > min(startMax, endMax)-half {
			continue
		}
		if horizontal {
			a.Y, b.Y = slot, slot
		} else {
			a.X, b.X = slot, slot
		}
		if p.occupied(e, e.Src, &a, half) || p.occupied(e, e.Dst, &b, half) {
			continue
		}
		if p.clear(e, &a, &b, nil, half) {
			e.Route[0], e.Route[1] = &a, &b
			return true
		}
	}
	return false
}

// A line through an empty slot can miss a neighboring cell by less
// than half an arrowhead. Slide the whole line into the open lane.
func (p *loopPlan) freeStraight(links []*d2graph.Edge) {
	for _, e := range links {
		if len(e.Route) != 2 || e.Label.Value != "" {
			continue
		}
		a, b := e.Route[0], e.Route[1]
		if a.X != b.X && a.Y != b.Y {
			continue
		}
		src, dst := loopMarker(e, e.Src, a, b), loopMarker(e, e.Dst, b, a)
		for _, o := range p.objects {
			if o == e.Src || o == e.Dst {
				continue
			}
			if (e.SrcArrow && src.Overlaps(*o.Box) || e.DstArrow && dst.Overlaps(*o.Box)) && p.slideLink(e, *o.Box) {
				break
			}
		}
	}
}
