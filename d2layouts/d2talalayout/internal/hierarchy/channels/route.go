package channels

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func (w *wire) head(end bool) *layoutgraph.Label {
	if end != w.reversed {
		return w.edge.TargetArrowheadLabel
	}
	return w.edge.SourceArrowheadLabel
}

func (p *plan) tracks(r *row, start float64, compact bool) error {
	// Each turn assignment compares pairs for direction, track reuse
	// and port separation. A caption strip has two sets of turns
	// and an additional interval assignment.
	work := int64(len(r.links)) * int64(len(r.links))
	if err := p.guard.Add(3 * work); err != nil {
		return err
	}
	// Keep every turn outside the endpoint captions, even when the
	// first and last tracks are used by different connections.
	before, after := 24., 24.
	for _, l := range r.links {
		w := l.wire
		if w.pitch == 0 {
			continue
		}
		if a := w.head(false); a != nil && l == w.path[0] {
			_, along := p.axes(a.Width, a.Height)
			before = max(before, along+14)
		}
		if a := w.head(true); a != nil && l == w.path[len(w.path)-1] {
			_, along := p.axes(a.Width, a.Height)
			after = max(after, along+14)
		}
	}
	if r.reserve {
		if err := p.guard.Add(6 * work); err != nil {
			return err
		}
		depth := p.captionBand(r)
		first := turns(r.links, 0, true)
		last := turns(r.links, 0, false)
		r.gap = first + depth + last + before + after
		for _, l := range r.links {
			l.turn += start + before
			l.turn2 += start + before + first + depth
			l.mid = start + before + first + depth/2
		}
		return nil
	}
	gap := float64(layoutgraph.ConnectedNodeGap)
	if compact {
		gap = 0
	}
	for _, l := range r.links {
		gap = max(gap, l.wire.minGap)
		if a := l.wire.edge.Label; a != nil {
			_, h := p.axes(a.Width, a.Height)
			gap = max(gap, h+56)
		}
	}
	height := turns(r.links, 0, true)
	r.gap = max(gap, height+before+after)
	offset := max(before, min((r.gap-height)/2, r.gap-height-after))
	for _, l := range r.links {
		l.turn += start + offset
	}
	return nil
}

// Left turns leave in source order, right turns in reverse order. The
// horizontal part cannot cut through an earlier departure traveling the
// same way. Disjoint intervals reuse a track.
func turns(links []*link, offset float64, first bool) float64 {
	ends := func(l *link) (float64, float64) {
		if !l.band {
			return l.x1(), l.x2()
		}
		if first {
			return l.x1(), l.via
		}
		return l.via, l.x2()
	}
	// Tracks traveling in opposite directions can be placed in
	// either order. If one track ends where another starts, let
	// the departing shaft turn first to avoid sharing a segment.
	preferRight := 0
	for i, a := range links {
		x, u := ends(a)
		if x == u || a.sideA != 0 || a.sideB != 0 {
			continue
		}
		for _, b := range links[:i] {
			y, v := ends(b)
			if (x > u) == (y > v) || y == v || b.sideA != 0 || b.sideB != 0 {
				continue
			}
			delta := 1
			if x < u {
				delta = -1
			}
			if math.Abs(y-u) < 6 {
				preferRight += delta
			}
			if math.Abs(x-v) < 6 {
				preferRight -= delta
			}
		}
	}
	xsort.StableFunc(links, func(a, b *link) int {
		x, u := ends(a)
		y, v := ends(b)
		left, other := x > u, y > v
		if left != other {
			if left != (preferRight > 0) {
				return -1
			}
			return 1
		}
		if left {
			return cmp.Compare(x, y)
		}
		return cmp.Compare(y, x)
	})
	height := 0.
	for i, l := range links {
		x, y := ends(l)
		if l.sideA != 0 || l.sideB != 0 || math.Abs(x-y) < .01 {
			continue
		}
		lo, hi := min(x, y), max(x, y)
		turn := offset
		for _, prev := range links[:i] {
			a, b := ends(prev)
			if prev.sideA != 0 || prev.sideB != 0 || math.Abs(a-b) < .01 {
				continue
			}
			if max(a, b)+12 > lo && min(a, b)-12 < hi {
				t := prev.turn
				if !first {
					t = prev.turn2
				}
				pitch := 14.
				if prev.wire.edge.MovingIcon.Footprint != 0 || l.wire.edge.MovingIcon.Footprint != 0 {
					pitch = 2 * layoutgraph.MinRouteNodeClearance
				}
				turn = max(turn, t+pitch)
			}
		}
		if first {
			l.turn = turn
		} else {
			l.turn2 = turn
		}
		height = max(height, turn)
	}
	// Opposing turns can demand inconsistent track orders in the
	// same channel. Separate coincident shafts at a free face instead.
	for i, l := range links {
		x, y := ends(l)
		if x == y || l.sideA != 0 || l.sideB != 0 {
			continue
		}
		for _, o := range links[:i] {
			a, b := ends(o)
			if a == b || o.sideA != 0 || o.sideB != 0 || math.Abs(x-b) >= 6 || (x-y)*(a-b) >= 0 {
				continue
			}
			if first && l.shiftPort(false) {
				break
			}
			if (!first || !o.band) && o.shiftPort(true) {
				break
			}
		}
	}
	return height
}

func (l *link) shiftPort(incoming bool) bool {
	v, x, pos, slot, pitch := l.a, l.dx, &l.dx, l.slotA, l.pitchA
	if incoming {
		v, x, pos, slot, pitch = l.b, l.ex, &l.ex, l.slotB, l.pitchB
	}
	if slot < 0 || v.node == nil || v.node.IsContainer() || !v.node.Shape.IsRectangular() || len(v.node.LoopOffsets) > 0 || l.wire.pitch > 0 || l.wire.edge.HasTableColumn() || v.labeledBefore || v.labeledAfter {
		return false
	}
	face := v.after
	if incoming {
		face = v.before
	}
	// Distinct shafts can share the slack between the ordinary
	// fan pitch and one marker width.
	e := l.wire.edge
	unmarked := v.node == e.From && !e.HasSourceArrow() || v.node == e.To && !e.HasTargetArrow()
	clearance := min(pitch, layoutgraph.FanCornerInset)
	if unmarked {
		clearance = min(clearance, 14)
	}
	lo, hi := v.reach(slot, clearance, face, incoming)
	// An unmarked shaft can turn closer to a rectangular corner.
	// Preserve the spacing to its neighbor on the other side.
	if hi-x < 6 && x-lo < 6 && unmarked {
		if slot == 0 {
			lo = min(lo, -v.w/2+8)
		}
		if slot == len(face)-1 {
			hi = max(hi, v.w/2-8)
		}
	}
	if hi-x >= 6 && hi-x >= x-lo {
		*pos = min(hi, x+10)
		return true
	}
	if x-lo >= 6 {
		*pos = max(lo, x-10)
		return true
	}
	return false
}

func (p *plan) route() error {
	var captions []*wire
	for i := range p.wires {
		w := &p.wires[i]
		if err := p.guard.Add(int64(len(w.path))); err != nil {
			return err
		}
		a, b := w.start, w.end
		begin, end := w.path[0], w.path[len(w.path)-1]
		x, y := a.x+begin.dx, b.x+end.ex
		first := p.point(x, a.y+a.h)
		last := p.point(y, b.y)
		pts := make([]*geo.Point, 0, 2+len(w.path)*2)
		if begin.outerTrack < 0 {
			back := float64(begin.outerTrack)*14 - 10
			pts = append(pts, p.point(a.x, a.y), p.point(a.x, back), p.point(x, back))
		} else if !p.horizontal && w.column(a) != nil {
			pt := w.tablePort(a, x)
			pts = append(pts, pt, geo.NewPoint(x, pt.Y))
		} else if begin.sideA != 0 {
			next := begin.b.x + begin.ex
			z := a.x + math.Copysign(a.w/2, next-a.x)
			first = p.point(z, a.y+begin.sideA)
			pts = append(pts, hierarchy.ClipToNodeShape(a.node, first, p.point(next, a.y+begin.sideA)), p.point(next, a.y+begin.sideA))
			x = next
		} else {
			pts = append(pts, hierarchy.ClipToNodeShape(a.node, first, p.point(x, a.y+a.h+20)))
		}
		for _, l := range w.path {
			if l.sideA != 0 || l.sideB != 0 {
				continue
			}
			turn := l.turn
			if l.band {
				if math.Abs(x-l.via) > .01 {
					pts = append(pts, p.point(x, turn), p.point(l.via, turn))
					x = l.via
				}
				turn = l.turn2
			}
			next := l.b.x + l.ex
			if math.Abs(x-next) > 0.01 {
				pts = append(pts, p.point(x, turn), p.point(next, turn))
				x = next
			}
		}
		if end.outerTrack > 0 {
			back := p.root.h + float64(end.outerTrack)*14 + 10
			pts = append(pts, p.point(y, back), p.point(b.x, back), p.point(b.x, b.y+b.h))
		} else if !p.horizontal && w.column(b) != nil {
			pt := w.tablePort(b, y)
			pts = append(pts, geo.NewPoint(y, pt.Y), pt)
		} else if end.sideB != 0 {
			z := b.x + math.Copysign(b.w/2, x-b.x)
			last = p.point(z, b.y+end.sideB)
			outside := p.point(x, b.y+end.sideB)
			pts = append(pts, outside, hierarchy.ClipToNodeShape(b.node, last, outside))
		} else {
			pts = append(pts, hierarchy.ClipToNodeShape(b.node, last, p.point(y, b.y-20)))
		}
		e := w.edge
		if w.reversed {
			slices.Reverse(pts)
		}
		e.Points = pts
		if e.Label != nil {
			if p.columnFan {
				// The gap runs alongside the entire column. Align captions
				// there even when the leaves have different widths or a frame.
				tip := pts[0]
				last := (begin.sideA != 0) == w.reversed
				if last {
					tip = pts[len(pts)-1]
				}
				d := math.Abs(begin.mid-p.local(tip).X) / geo.Route(pts).Length()
				if last {
					d = 1 - d
				}
				e.Label.Position, e.LabelPercentage = label.UnlockedMiddle, d
				continue
			}
			if e.Label.Position == label.Unset {
				e.Label.Position = label.UnlockedMiddle
				e.LabelPercentage = .5
			}
			if !e.IsInvisible {
				captions = append(captions, w)
			}
		}
	}
	if p.columnFan {
		return nil
	}
	var routes routeScene
	if err := p.shortcuts(&routes); err != nil {
		return err
	}
	if routes.lines == nil && len(captions) == 0 {
		return nil
	}
	// First fit the captions to the best full routes. Shrinking a step
	// later must keep those captions clear, including on adjacent wires.
	var scene captionScene
	if len(captions) > 0 {
		scene.boxes = make([]rect, 0, len(p.cells)+len(captions))
		scene.ink = make([]inkBox, 0, max(len(p.wires)*2, routes.points-len(p.wires)))
		for i := 1; i < len(p.cells); i++ {
			v := &p.cells[i]
			scene.addNode(v.node, p.dock && len(v.children) == 0)
		}
	}
	firstLabel := len(scene.boxes)
	for i := range p.wires {
		w := &p.wires[i]
		if len(captions) > 0 {
			w.inkIndex = len(scene.ink)
			scene.addEdge(w.edge)
		} else if !w.edge.IsInvisible && (w.edge.SourceArrowheadLabel != nil || w.edge.TargetArrowheadLabel != nil) {
			scene.addHeads(w.edge)
		}
	}
	if len(captions) > 0 {
		if err := p.captions(captions, &scene); err != nil {
			return err
		}
		for _, w := range captions {
			if w.crowded || w.boxIndex < 0 {
				return nil
			}
		}
	}
	if routes.lines == nil {
		return nil
	}
	return p.trimJogs(&routes, &scene, firstLabel)
}
