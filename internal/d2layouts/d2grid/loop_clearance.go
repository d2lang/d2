package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Keep loops and ordinary arrivals clear of one another after the
// router has chosen their sides and placed their labels.
type loopPlan struct {
	final    bool // Tracks have their final sizes. No more rerouting for spacing.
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

// A terminal can slide along a rectangular face if the next segment
// can follow it. Keep the other bends and the painted label in place.
func (p *loopPlan) separateTips(edges []*d2graph.Edge) {
	_, height := d2target.DefaultArrowhead.Dimensions(edges[0].StrokeWidth())
	half, pitch := height/2, height+3
	for _, e := range edges {
		last := len(e.Route) - 1
		if last < 2 || e.Src == e.Dst && (last != 4 || e.Src.IsContainer() || e.Src.Box.Contains(e.Route[2])) {
			continue
		}
		for _, end := range [...]int{0, last} {
			if end == 0 && !e.SrcArrow || end == last && !e.DstArrow {
				continue
			}
			bend, next, n := 1, 2, e.Src
			if end == last {
				bend, next, n = last-1, last-2, e.Dst
			}
			if !plainCell(n) || n.IsContainer() {
				continue
			}
			tip, turn, corner := e.Route[end], e.Route[bend], e.Route[next]
			q, space := p.neighbor(e, n, tip, half)
			if q == nil {
				continue
			}
			horizontal := tip.Y == turn.Y
			lo, hi := loopSpan(n.Box, horizontal)
			z, at := tip.X, q.X
			if horizontal {
				z, at = tip.Y, q.Y
				if tip.X == turn.X || turn.X != corner.X || turn.Y == corner.Y {
					continue
				}
			} else if tip.X != turn.X || turn.Y != corner.Y || turn.X == corner.X {
				continue
			}
			lo += half
			hi -= half
			if hi <= lo {
				continue
			}
			near, far, step := lo, hi, -pitch
			if z > (lo+hi)/2 {
				near, far, step = hi, lo, pitch
			}

			// Try a free corner, then lanes beside the existing port.
			// When the grid can no longer grow, also try sitting just
			// clear of the neighboring marker or shaft.
			slots := [...]float64{
				near, z + step, z - step, (lo + hi) / 2, far, near - step, far + step,
				at - space, at + space, lo - half/2, hi + half/2,
			}
			choices := slots[:7]
			if p.final {
				choices = slots[:]
				// Keep the tip on the face even if the wings extend a little
				// beyond it. Leave explicitly rounded corners alone.
				if n.Style.BorderRadius == nil {
					lo -= half / 2
					hi += half / 2
				}
			}
			t := tipTurn{node: n, old: turn, next: corner}
			for _, slot := range choices {
				if slot < lo || slot > hi || slot == z {
					continue
				}
				a, b := *tip, *turn
				if horizontal {
					a.Y, b.Y = slot, slot
				} else {
					a.X, b.X = slot, slot
				}
				if p.occupied(e, n, &a, half) || !p.clear(e, &a, &b, t, half) {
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

// Return the first interfering endpoint and the space required beside
// it. A bare shaft needs less clearance than another arrowhead.
func (p *loopPlan) neighbor(e *d2graph.Edge, node *d2graph.Object, tip *geo.Point, half float64) (*geo.Point, float64) {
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
				return q, clearance
			}
		}
	}
	return nil, 0
}

func (p *loopPlan) occupied(e *d2graph.Edge, node *d2graph.Object, tip *geo.Point, half float64) bool {
	q, _ := p.neighbor(e, node, tip, half)
	return q != nil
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

type tipTurn struct {
	node      *d2graph.Object
	old, next *geo.Point
}

// A straight link moves as a whole. For a turn, also check any extension
// of the following segment. A bend must never pass the next corner.
func (p *loopPlan) clear(e *d2graph.Edge, a, b *geo.Point, turn tipTurn, half float64) bool {
	box := loopStrip(a, b, half)
	var extra, marker geo.Box
	old, c := turn.old, turn.next
	if old != nil {
		dx, dy := b.X-c.X, b.Y-c.Y
		if e.Src != e.Dst {
			// Leave room for the arrow at the other end of a two-segment path.
			if dx*(old.X-c.X)+dy*(old.Y-c.Y) <= 0 || math.Abs(dx)+math.Abs(dy) < 2*half {
				return false
			}
		}
		if math.Abs(dx)+math.Abs(dy) > math.Abs(old.X-c.X)+math.Abs(old.Y-c.Y) {
			extra = loopStrip(b, old, 1)
		}
		marker = loopMarker(e, turn.node, a, b)
	}
	for _, n := range p.objects {
		if n == turn.node || old == nil && (n == e.Src || n == e.Dst) {
			continue
		}
		if box.Overlaps(*n.Box) || extra.TopLeft != nil && extra.Overlaps(*n.Box) {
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
		// Behind an arrow the shaft is narrower than the marker.
		if old == nil || marker.Overlaps(caption) || caption.Overlaps(loopStrip(a, b, 1)) {
			return false
		}
	}
	for _, o := range p.edges {
		if o == e && (old == nil || e.Src == e.Dst) {
			continue
		}
		for j := 1; j < len(o.Route); j++ {
			s := geo.Segment{Start: o.Route[j-1], End: o.Route[j]}
			if o == e && (s.Start == old || s.End == old) {
				continue
			}
			hit := hitsLoopStrip(box, s)
			if !hit && (extra.TopLeft == nil || !hitsLoopStrip(extra, s)) {
				continue
			}
			if p.final && old != nil && o != e && (o.Src == turn.node || o.Dst == turn.node) && turn.sharedBend(s, a, b, marker, hit, extra.TopLeft != nil) {
				continue
			}
			return false
		}
	}
	return true
}

// Two arrivals sometimes share the same last bend. Let them separate
// without treating the old junction as a new crossing. Reject extensions
// along the other wire or through its arrow.
func (t tipTurn) sharedBend(s geo.Segment, a, b *geo.Point, marker geo.Box, hit, extends bool) bool {
	other := s.End
	if s.End.Equals(t.old) {
		other = s.Start
	} else if !s.Start.Equals(t.old) {
		return false
	}
	if extends && (b.X-t.old.X)*(other.X-t.old.X)+(b.Y-t.old.Y)*(other.Y-t.old.Y) > 0 {
		return false
	}
	if hit {
		alongBend := a.X == b.X && other.Y == b.Y || a.Y == b.Y && other.X == b.X
		if !alongBend {
			return false
		}
	}
	return !marker.Overlaps(loopStrip(t.old, other, 1))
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
		if p.clear(e, &a, &b, tipTurn{}, half) {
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
