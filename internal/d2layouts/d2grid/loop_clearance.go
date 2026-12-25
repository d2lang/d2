package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/geomath"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Keep loops and ordinary arrivals clear of one another after the
// router has chosen their sides and placed their labels.
type loopPlan struct {
	frame       *d2graph.Object // Include the panel heading when moving a caption.
	inner       *geo.Box        // Bounds for a final pass over projected routes or exterior names.
	final       bool            // Tracks have their final sizes. No more rerouting for spacing.
	objects     []*d2graph.Object
	edges       []*d2graph.Edge
	captions    []captionMove
	detourLimit float64 // Maximum replacement length for this edge.
	detourCalls int     // One or two calls in a final detour. Zero for ordinary moves.
	portsTested int
	searches    int // Bound the extra caption searches when several arrows need to move.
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

type lineMove uint8

const (
	avoidObstacle lineMove = iota // Preserve all nearby wires and captions.
	shiftLane                     // Keep existing crossings and let the caption follow.
	pairLane                      // Try the outside of the opening to leave room for a second line.
	openLane                      // Also allow a diagonal to become straight.
	outsideLane                   // Give the wings room next to an exterior caption.
	shiftCaption                  // Clear a blocked label inside the finished panel.
)

// Check for blocked lanes and shared ports at the final cell positions.
// A nested panel may still stretch. Only adjust a caption on the
// outside of the grid before Fit measures the space it needs.
// Grids with outside names on linked cells handle both jobs together in
// placeNames. Any other name moves out of the way of the finished routes.
func (p *Placement) finishRoutes(container *d2graph.Object) {
	if len(p.gd.names) > 0 {
		defer p.placeNames(container)
	}
	if p.gd.linkedNames {
		return
	}
	if !p.moveTips {
		return
	}
	plan := loopPlan{objects: p.gd.objects, edges: p.direct, final: true, frame: container}
	if !plan.bounded() {
		return
	}
	var retry bool
	measure := container == nil && p.gd.frame != nil
	if measure && !p.gd.hasInsetCells {
		return
	}
	// A stretched diagonal can have a short segment per track.
	// Prefer a straight line, then look for an unobstructed turn.
	for _, e := range p.direct {
		if measure && (len(e.Route) != 2 || e.Label.Value == "") {
			continue
		}
		block, inside := plan.blockedCell(e)
		if block == nil || !inside && container == nil && len(e.Route) > 2 {
			continue
		}
		exterior := inside && container == nil && solidFace(block) && p.gd.outsideCaption(e)
		if measure && !exterior {
			continue
		}
		if plan.inner == nil {
			plan.inner = p.routeBounds(container)
		}
		if plan.clearOpening(e, block.Box, openLane, exterior) || !inside {
			continue
		}
		// A return path can occupy the only clear slot. Try moving
		// both calls together before sending either around a cell.
		if solidFace(block) && plan.pairedOpening(e, block.Box, exterior) {
			continue
		}
		if measure || plan.routeAround(e, block.Box) {
			continue
		}
		if len(e.Route) == 2 {
			_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
			if plan.turnDiagonal(e, height/2) {
				continue
			}
		}
		retry = true
	}
	if measure || len(p.direct) == 1 {
		return
	}
	_, height := d2target.DefaultArrowhead.Dimensions(p.direct[0].StrokeWidth())
	half := height / 2
	for _, e := range p.direct {
		pt := plan.crowdedTip(e, half)
		if pt == nil {
			continue
		}
		// Measure the available room only for grids that need it. Use
		// the existing extent so a caption cannot grow the panel again.
		if plan.inner == nil {
			plan.inner = p.routeBounds(container)
		}
		if len(e.Route) == 2 {
			plan.slideLink(e, loopStrip(pt, pt, half), shiftLane)
		}
	}
	if plan.inner != nil {
		plan.separateTips(p.direct)
	}
	// A shifted caption may still hide another wire. Only revisit
	// panels where the first pass ran out of clear positions.
	if p.hiddenWire {
		if plan.inner == nil {
			plan.inner = p.routeBounds(container)
		}
		// Several calls can cover one another. Bound this work
		// across the whole panel, sharing the port and caption budgets.
		for range 3 {
			plan.captions = nil
			if !plan.uncover(half) {
				break
			}
		}
	}
	if plan.inner != nil {
		plan.detourLimit = 0
		// Settle the existing bends first. A neighboring elbow can
		// already have made room for a diagonal arrival.
		for _, e := range p.direct {
			if len(e.Route) == 2 && plan.crowdedTip(e, half) != nil {
				plan.turnDiagonal(e, half)
			}
		}
		// Once all independent moves are exhausted, a group of parallel
		// calls may still share a terminal. Give the pair search its own
		// fixed set of trials and share the remaining caption searches.
		if container == nil {
			// The first moves may already have brought an outside route in.
			plan.inner = p.routeBounds(nil)
		}
		plan.portsTested = 0
		for range 3 {
			plan.captions = nil
			if !plan.spreadCalls(half) {
				break
			}
		}
	}
	// A regular move can free the lane we need. Try moving calls
	// together or taking a longer detour only after all ordinary moves.
	if retry {
		plan.detourBlocked()
	}
	p.alignCalls(&plan, half)
	// An outer route can have room for text that no longer fits on
	// the inner one. Prefer staggering labels on the original paths
	// before exchanging any calls.
	if p.hiddenWire {
		plan.inner = plan.visibleBounds()
		plan.captions = nil
		plan.exchangeCalls(half)
	}
}

func (p *loopPlan) crowdedTip(e *d2graph.Edge, half float64) *geo.Point {
	var q *geo.Point
	if e.SrcArrow {
		q, _ = p.neighbor(e, e.Src, e.Route[0], half)
	}
	if q == nil && e.DstArrow {
		q, _ = p.neighbor(e, e.Dst, e.Route[len(e.Route)-1], half)
	}
	return q
}

// A terminal can slide along a face if the next segment
// can follow it. Keep the other bends and the painted label in place.
// Without an arrowhead, only a loop needs a port away from other calls.
func (p *loopPlan) separateTips(edges []*d2graph.Edge) bool {
	moved := false
	_, height := d2target.DefaultArrowhead.Dimensions(edges[0].StrokeWidth())
	half, pitch := height/2, height+3
	for _, e := range edges {
		last := len(e.Route) - 1
		if last < 2 || e.Src == e.Dst && (last < 4 || p.inner == nil && last != 4 || e.Src.IsContainer() || e.Src.Box.Contains(e.Route[2])) {
			continue
		}
		for _, end := range [...]int{0, last} {
			if e.Src != e.Dst && (end == 0 && !e.SrcArrow || end == last && !e.DstArrow) {
				continue
			}
			bend, next, n := 1, 2, e.Src
			if end == last {
				bend, next, n = last-1, last-2, e.Dst
			}
			if !p.canSlide(n) {
				continue
			}
			curved := !plainCell(n) && n.Shape.Value != d2target.ShapeSquare
			tip, turn, corner := e.Route[end], e.Route[bend], e.Route[next]
			horizontal := tip.Y == turn.Y || curved && math.Abs(tip.Y-turn.Y) <= .5
			// A projected bend can differ from a snapped port by half a pixel.
			if !horizontal && tip.X != turn.X && (!curved || math.Abs(tip.X-turn.X) > .5) {
				continue
			}
			x, y := turn.X, turn.Y
			a, b := corner.X, corner.Y
			if !horizontal {
				x, y = y, x
				a, b = b, a
			}
			if y == b || x != a && (p.inner == nil || math.Abs(x-a) > .5) {
				continue
			}
			q, space := p.neighbor(e, n, tip, half)
			if q == nil && p.inner != nil {
				marker := loopMarker(e, n, tip, turn)
				for _, l := range p.labels() {
					box := l.original
					if box.Overlaps(marker) {
						q = box.Center()
						low, high := loopSpan(&box, horizontal)
						space = half + (high-low)/2 + 1
						break
					}
				}
			}
			if q == nil {
				continue
			}
			lo, hi := loopSpan(n.Box, horizontal)
			z, at := tip.X, q.X
			if horizontal {
				z, at = tip.Y, q.Y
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
				lo + space, hi - space, at - 2*space, at + 2*space,
				at - 3*space, at + 3*space, at - 4*space, at + 4*space,
				z - 4*pitch, z + 4*pitch, z - 6*pitch, z + 6*pitch, z - 8*pitch, z + 8*pitch,
			}
			choices := slots[:7]
			if p.final {
				choices = slots[:11]
				if p.inner != nil {
					// The cell may now have room for several arrivals on one side.
					choices = slots[:]
				}
				// Keep the tip on the face even if the wings extend a little
				// beyond it. Leave explicitly rounded corners alone.
				if n.Style.BorderRadius == nil {
					lo -= half / 2
					hi += half / 2
				}
			}
			var minGap float64
			if curved {
				// The name already has its own margin. Reserve just this
				// terminal marker between the bend and the outline.
				if n.HasOutsideBottomLabel() {
					minGap = minimumTurnGap(e) / 2
				} else {
					minGap = minimumLinkGap(e, 0, false)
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
				if curved {
					point := slideHit(n, &a, &b, horizontal)
					if point == nil || math.Hypot(b.X-point.X, b.Y-point.Y) < minGap {
						continue
					}
					a = *point
				}
				if p.occupied(e, n, &a, half) || !p.clear(e, &a, &b, t, half) {
					continue
				}
				path := append(geo.Route(nil), e.Route...)
				path[end], path[bend] = &a, &b
				if !anchorLoopCaption(e, path, end) && (p.inner == nil || !p.acceptCaption(e, path, false)) {
					continue
				}
				e.Route = path
				moved = true
				break
			}
		}
	}
	return moved
}

// Return the first interfering endpoint and the space required beside
// it. A bare shaft needs less clearance than another arrowhead.
func (p *loopPlan) neighbor(e *d2graph.Edge, node *d2graph.Object, tip *geo.Point, half float64) (*geo.Point, float64) {
	for _, o := range p.edges {
		if e == o && (p.inner == nil || e.Src != e.Dst) || len(o.Route) < 2 {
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
			if e == o && tip == q {
				continue
			}
			clearance := 2*half + 1
			if !arrow {
				clearance = half + 2
			}
			dx, dy := math.Abs(q.X-tip.X), math.Abs(q.Y-tip.Y)
			if (p.final && len(e.Route) == 2 || p.inner != nil) && arrow && dx+dy < 5*half && (tip == e.Route[0] || tip == e.Route[len(e.Route)-1]) {
				u, v := e.Route[1], o.Route[1]
				if tip != e.Route[0] {
					u = e.Route[len(e.Route)-2]
				}
				if !first {
					v = o.Route[len(o.Route)-2]
				}
				if loopMarker(e, node, tip, u).Overlaps(loopMarker(o, node, q, v)) {
					return q, clearance
				}
			}
			if dx+dy < clearance || p.inner != nil && arrow && math.Hypot(dx, dy) < clearance+1 {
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

func (p *loopPlan) labels() []captionMove {
	if p.captions == nil {
		p.captions = routeLabels(p.edges, 0)
		if p.inner != nil {
			if box := panelHeading(p.frame); box.TopLeft != nil {
				p.captions = append(p.captions, captionMove{original: box})
			}
			for _, o := range p.objects {
				if o.HasOutsideBottomLabel() && o.HasLabel() && o.LabelPosition != nil {
					p.captions = append(p.captions, captionMove{original: nameBox(o)})
				}
			}
		}
	}
	return p.captions
}

// The terminal and its extension are axis-aligned. A strip also
// catches a collinear wire or one entirely inside its bounds.
func loopStrip(a, b *geo.Point, pad float64) geo.Box {
	x, y, w, h := geomath.SegmentBounds(a, b, pad)
	return geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
}

func hitsLoopStrip(box geo.Box, s geo.Segment) bool {
	return box.Contains(s.Start) || box.Contains(s.End) || box.Intersects(s, 0)
}

type tipTurn struct {
	node      *d2graph.Object
	old, next *geo.Point
	straight  bool       // A straight replacement can retain an existing crossing.
	relocate  bool       // Replacing the whole path, including the label anchor.
	markers   []tipBoxes // The other arrows stay fixed while we try different lanes.
}

// A replacement path checks every leg and its markers separately,
// then tests its own caption against the whole path before committing.
// A straight link moves as a whole. For a turn, also check any extension
// of the following segment. A bend must never pass the next corner.
func (p *loopPlan) clear(e *d2graph.Edge, a, b *geo.Point, turn tipTurn, half float64) bool {
	box := loopStrip(a, b, half)
	var extra, marker geo.Box
	var corner geo.Point
	old, c := turn.old, turn.next
	if old != nil {
		dx, dy := b.X-c.X, b.Y-c.Y
		if e.Src != e.Dst {
			// Leave room for the arrow at the other end of a two-segment path.
			span := 2 * half
			if p.inner != nil && (len(e.Route) > 3 || c == e.Route[0] && !e.SrcArrow || c == e.Route[len(e.Route)-1] && !e.DstArrow) {
				span = 2
			}
			if dx*(old.X-c.X)+dy*(old.Y-c.Y) <= 0 || math.Abs(dx)+math.Abs(dy) < span {
				return false
			}
		}
		if math.Abs(dx)+math.Abs(dy) > math.Abs(old.X-c.X)+math.Abs(old.Y-c.Y) {
			extra = loopStrip(b, old, 1)
		}
		marker = markerBoxAt(e, turn.node, d2target.DefaultArrowhead, a, b, &corner)
	} else if turn.relocate && (turn.node == e.Src && e.SrcArrow || turn.node == e.Dst && e.DstArrow) {
		// Only the last part of this leg needs the full marker clearance.
		extra = markerBoxAt(e, turn.node, d2target.DefaultArrowhead, a, b, &corner)
	}
	for _, n := range p.objects {
		if n == turn.node || old == nil && !turn.relocate && (n == e.Src || n == e.Dst) {
			continue
		}
		if box.Overlaps(*n.Box) && (!turn.relocate || n.IsContainer() || !captionCorner(n, box)) {
			return false
		}
		if extra.TopLeft != nil && extra.Overlaps(*n.Box) {
			return false
		}
	}
	for _, l := range p.labels() {
		caption := l.original
		if l.edge == e && (turn.straight || turn.relocate || p.inner != nil && old != nil && !marker.Overlaps(caption)) {
			continue
		}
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
	for i, o := range p.edges {
		if o == e && (old == nil || e.Src == e.Dst) {
			continue
		}
		if turn.relocate {
			var m tipBoxes
			if turn.markers == nil {
				m = linkMarkers(o)
			} else {
				m = turn.markers[i]
			}
			if m.overlaps(box) || extra.TopLeft != nil && m.overlaps(extra) {
				return false
			}
		}
		for j := 1; j < len(o.Route); j++ {
			s := geo.Segment{Start: o.Route[j-1], End: o.Route[j]}
			if o == e && (s.Start == old || s.End == old) {
				continue
			}
			hit := hitsLoopStrip(box, s)
			longer := extra.TopLeft != nil
			extension := longer && hitsLoopStrip(extra, s)
			if !hit && !extension {
				continue
			}
			// A replacement can keep a crossing away from bends and markers.
			// A final detour must be clear of every other call.
			if (turn.straight || turn.relocate) && !extension && p.detourCalls == 0 && turn.keepsCrossing(e, s, a, b, p.detourLimit > 0) {
				continue
			}
			if old == nil || o == e || !p.final {
				return false
			}
			shared := o.Src == turn.node || o.Dst == turn.node
			if p.inner != nil && turn.preservesCrossing(s, a, b, marker, hit, extension, shared) {
				continue
			}
			if shared && turn.sharedBend(s, a, b, marker, hit, longer) {
				continue
			}
			return false
		}
	}
	return true
}

// A crossing that runs through the whole swept strip remains a
// crossing. Never pass another bend or cover the new arrowhead.
func (t tipTurn) preservesCrossing(s geo.Segment, a, b *geo.Point, marker geo.Box, hit, extension, shared bool) bool {
	if marker.Overlaps(loopStrip(s.Start, s.End, 1)) {
		return false
	}
	vertical := a.X == b.X
	at, was := b.Y, t.old.Y
	if vertical {
		at, was = b.X, t.old.X
	}
	if hit && crossesStrip(s, a, b, min(at, was), max(at, was), vertical) {
		return true
	}

	x, y := s.Start.X, s.Start.Y
	u, v := s.End.X, s.End.Y
	lane, tip, front := b.X, b.Y, a.X
	if vertical {
		x, y, u, v = y, x, v, u
		lane, tip, front = b.Y, b.X, a.Y
	}
	if !hitsLoopStrip(loopStrip(a, b, 2), s) {
		if !extension {
			return true
		}
		// The extension may start at the original shared junction.
		return (s.Start.Equals(t.old) || s.End.Equals(t.old)) && math.Abs(y-was) < 1 && math.Abs(v-was) < 1
	}
	// Arrivals sharing a lane may branch off along the old junction.
	// Half-pixel differences can put the neighboring lane on the
	// way to the cell. Do not introduce a crossing there.
	if extension || !shared || x != u || math.Abs(x-lane) > .5 || (x-lane)*(front-lane) > 0 {
		return false
	}
	return min(y, v) <= was && was <= max(y, v) || min(y, v) < tip && tip < max(y, v)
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
	var c d2target.Connection
	exportRoute(&c, e)
	old := c.GetLabelTopLeft()
	pos, at := captionFraction(e)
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
	// The new port may need a different correction for a rounded corner.
	trial := *e
	trial.Route, trial.LabelPosition, trial.LabelPercentage = path, &text, &at
	exportRoute(&c, &trial)
	next := c.GetLabelTopLeft()
	if old == nil || next == nil || !old.Equals(next) {
		return false
	}
	e.LabelPosition, e.LabelPercentage = &text, &at
	return true
}

// Both ends in route order. Leave the box empty at an unmarked end.
type tipBoxes [2]geo.Box

func (m *tipBoxes) overlaps(b geo.Box) bool {
	return m[0].TopLeft != nil && b.Overlaps(m[0]) || m[1].TopLeft != nil && b.Overlaps(m[1])
}

func linkMarkers(e *d2graph.Edge) tipBoxes { return pathMarkers(e, e.Route) }
func pathMarkers(e *d2graph.Edge, path geo.Route) (m tipBoxes) {
	if e.SrcArrow {
		m[0] = loopMarker(e, e.Src, path[0], path[1])
	}
	if e.DstArrow {
		last := len(path) - 1
		m[1] = loopMarker(e, e.Dst, path[last], path[last-1])
	}
	return
}

// Check the full painted bounds, including the cell outline.
func loopMarker(e *d2graph.Edge, n *d2graph.Object, tip, other *geo.Point) geo.Box {
	return markerBox(e, n, d2target.DefaultArrowhead, tip, other)
}

func markerBox(e *d2graph.Edge, n *d2graph.Object, head d2target.Arrowhead, tip, other *geo.Point) geo.Box {
	return markerBoxAt(e, n, head, tip, other, new(geo.Point))
}

func markerBoxAt(e *d2graph.Edge, n *d2graph.Object, head d2target.Arrowhead, tip, other, at *geo.Point) geo.Box {
	lo, hi, _ := head.MarkerBounds(other, tip, e.StrokeWidth(), n.StrokeWidth())
	*at = lo
	return geo.Box{TopLeft: at, Width: hi.X - lo.X, Height: hi.Y - lo.Y}
}

// A straight, unlabeled call may fit beside the caption without any
// growth. Return true only if there is still an obscured marker.
func (p *loopPlan) maskedArrow(loops, links []*d2graph.Edge) bool {
	captions := routeLabels(loops, 0)
	if len(captions) == 0 {
		return false
	}
	for _, e := range links {
		marks := linkMarkers(e)
		for _, l := range captions {
			box := l.original
			if marks.overlaps(box) {
				if !p.slideLink(e, box, avoidObstacle) {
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

// A curved face is safe to retrace after resizing. Outside labels,
// custom shapes and ports stay where their router put them.
func (p *loopPlan) canSlide(n *d2graph.Object) bool {
	if n.IsContainer() {
		return false
	}
	if plainCell(n) {
		return true
	}
	if p.inner != nil && n.HasOutsideBottomLabel() && n.Attributes.LabelPosition == nil {
		return true
	}
	if p.inner != nil && n.GetMargin() == (geo.Spacing{}) {
		switch n.Shape.Value {
		case d2target.ShapeSquare, d2target.ShapeCircle, d2target.ShapeOval, d2target.ShapeDiamond, d2target.ShapeHexagon, d2target.ShapeQueue, d2target.ShapeCylinder:
			return true
		}
	}
	return false
}

// slideHit traces the new port from the bend, keeping the fixed
// coordinate of the line despite rounding at the outline.
func slideHit(n *d2graph.Object, a, b *geo.Point, horizontal bool) *geo.Point {
	if plainCell(n) || n.Shape.Value == d2target.ShapeSquare {
		return a
	}
	lo, hi := loopSpan(n.Box, !horizontal)
	at := b.Y
	if horizontal {
		at = b.X
	}
	if lo+0.5 < at && at < hi-0.5 {
		return nil
	}
	side := lo
	if at >= hi-.5 {
		side = hi
	}
	if horizontal {
		a.X = side
	} else {
		a.Y = side
	}
	// A busy hub may test many slots along the same ellipse.
	// Intersect the axis directly, without building a new shape per slot.
	if n.Shape.Value == d2target.ShapeCircle || n.Shape.Value == d2target.ShapeOval {
		mid, radius := (lo+hi)/2, (hi-lo)/2
		start, end := loopSpan(n.Box, horizontal)
		axis, slot := (end-start)/2, a.X
		if horizontal {
			slot = a.Y
		}
		off := slot - (start+end)/2
		if axis <= 0 || math.Abs(off) > axis {
			return nil
		}
		delta := radius * math.Sqrt(max(0, axis*axis-off*off)) / axis
		hit := geo.RoundToPixel(mid + math.Copysign(delta, side-mid))
		if horizontal {
			a.X = hit
		} else {
			a.Y = hit
		}
		return a
	}
	hit := tracePort(n, a, b)
	if horizontal {
		hit.Y = a.Y
	} else {
		hit.X = a.X
	}
	return hit
}

// A person or image can have a shallow approach because a label
// offsets its cell. Try replacing it with a straight lane, tracing both
// ends against the actual outlines and testing the whole new segment.
func (p *loopPlan) straightTolerance(e *d2graph.Edge) float64 {
	if p.inner == nil {
		return 0
	}
	if e.Src.HasOutsideBottomLabel() || e.Dst.HasOutsideBottomLabel() {
		a, b := e.Route[0], e.Route[1]
		return max(.5, min(20, math.Hypot(a.X-b.X, a.Y-b.Y)/5))
	}
	return .5
}

func (p *loopPlan) slideLink(e *d2graph.Edge, obstacle geo.Box, move lineMove) bool {
	if len(e.Route) != 2 || move == avoidObstacle && e.Label.Value != "" || !p.canSlide(e.Src) || !p.canSlide(e.Dst) {
		return false
	}
	u, v := e.Route[0], e.Route[1]
	tolerance := p.straightTolerance(e)
	horizontal := math.Abs(u.Y-v.Y) <= tolerance
	if !horizontal && math.Abs(u.X-v.X) > tolerance {
		return false
	}
	return p.placeLine(e, u, v, horizontal, &obstacle, move)
}

// Keep both ends on their visible outlines. Commit the replacement
// only once the line and any caption fit.
func (p *loopPlan) placeLine(e *d2graph.Edge, u, v *geo.Point, horizontal bool, obstacle *geo.Box, move lineMove) bool {
	_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
	half := height / 2
	startMin, startMax := loopSpan(e.Src.Box, horizontal)
	endMin, endMax := loopSpan(e.Dst.Box, horizontal)
	lo, hi := max(startMin, endMin), min(startMax, endMax)
	left, right := loopSpan(obstacle, horizontal)
	slots := []float64{left - half - 1, right + half + 1}
	margin := half
	switch move {
	case pairLane:
		slots = []float64{lo + half, hi - half, (lo + left) / 2, (right + hi) / 2}
	case openLane, outsideLane:
		// The final two slots clear a crossing arrow. Outside the
		// grid, leave enough room for a second parallel call.
		offset := height + half + 1
		if move == outsideLane {
			offset = height + half + 4
		}
		slots = []float64{(lo + hi) / 2, (lo + left) / 2, (right + hi) / 2, left - half - 2, right + half + 2, lo + half, hi - half, left - offset, right + offset}
		if len(e.Route) != 2 {
			slots = slots[:7]
			// A second arrival can occupy the corner of a fitted cell.
			if obstacle == e.Src.Box || obstacle == e.Dst.Box {
				slots = append(slots, lo+height+1, hi-height-1)
			}
		}
		if move == outsideLane && solidFace(e.Src) && solidFace(e.Dst) && e.Src.Style.BorderRadius == nil && e.Dst.Style.BorderRadius == nil {
			// A wing can extend beyond a straight face by two pixels.
			// Try the slots clear of the obstacle's outline first.
			margin -= 2
			slots[0], slots[3] = slots[3], slots[0]
			slots[1], slots[4] = slots[4], slots[1]
		}
	case shiftLane, shiftCaption:
		slots = []float64{
			right + half + nameWireGap, left - half - nameWireGap, left - 4, right + 4,
			left - height - 4, right + height + 4, left - 2*height - 4, right + 2*height + 4,
			lo + half, hi - half,
			left - height, right + height,
		}
	}
	// A small offset from the center can line up a caption that
	// just touches a curved neighbor.
	if move == shiftCaption {
		mid := (left + right) / 2
		slots = append(slots, mid-label.PADDING, mid+label.PADDING)
	}
	for _, slot := range slots {
		if slot < lo+margin || slot > hi-margin {
			continue
		}
		a, b := *u, *v
		if horizontal {
			a.Y, b.Y = slot, slot
		} else {
			a.X, b.X = slot, slot
		}
		if p.detourLimit > 0 {
			if p.portsTested >= p.portLimit() {
				return false
			}
			p.portsTested++
		}
		if p.inner != nil {
			x, y := slideHit(e.Src, &a, &b, horizontal), slideHit(e.Dst, &b, &a, horizontal)
			if x == nil || y == nil {
				continue
			}
			a, b = *x, *y
			if (a.X-b.X)*(u.X-v.X)+(a.Y-b.Y)*(u.Y-v.Y) <= 0 ||
				math.Hypot(a.X-b.X, a.Y-b.Y) < minimumLinkGap(e, 0, false) {
				continue
			}
		}
		if p.occupied(e, e.Src, &a, half) || p.occupied(e, e.Dst, &b, half) {
			continue
		}
		if p.detourLimit > 0 && math.Hypot(a.X-b.X, a.Y-b.Y) > p.detourLimit {
			continue
		}
		if move != avoidObstacle {
			if !p.canCross(e, &a, &b, horizontal, half, move) {
				continue
			}
		} else if !p.clear(e, &a, &b, tipTurn{}, half) {
			continue
		}
		e.Route = e.Route[:2]
		e.Route[0], e.Route[1] = &a, &b
		return true
	}
	return false
}

// Check only the rounded ends. The sides of a cylinder or queue
// are straight and can accept a port close to the corner.
func onRim(n *d2graph.Object, a, b *geo.Point, half float64) bool {
	horizontal := math.Abs(a.Y-b.Y) <= .5
	if !horizontal && math.Abs(a.X-b.X) > .5 {
		return false
	}
	switch n.Shape.Value {
	case d2target.ShapeCylinder:
		if horizontal {
			return false
		}
	case d2target.ShapeQueue:
		if !horizontal {
			return false
		}
	case d2target.ShapeCircle, d2target.ShapeOval:
	default:
		return false
	}
	lo, hi := loopSpan(n.Box, horizontal)
	v := a.X
	if horizontal {
		v = a.Y
	}
	return min(v-lo, hi-v) < half
}

// A line through an empty slot can miss a neighboring cell by less
// than half an arrowhead. Slide the whole line into the open lane.
func (p *loopPlan) freeStraight(links []*d2graph.Edge) {
next:
	for _, e := range links {
		if len(e.Route) != 2 || e.Label.Value != "" && p.inner == nil {
			continue
		}
		a, b := e.Route[0], e.Route[1]
		if a.X != b.X && a.Y != b.Y && math.Min(math.Abs(a.X-b.X), math.Abs(a.Y-b.Y)) > p.straightTolerance(e) {
			continue
		}
		if p.inner != nil {
			_, h := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
			pt := p.crowdedTip(e, h/2)
			// If a projected line runs along the edge of a rounded face,
			// its marker lands tangent to the outline. Treat the rim as
			// an occupied port and try the adjacent lane.
			if pt == nil && e.SrcArrow && onRim(e.Src, a, b, h/2) {
				pt = a
			}
			if pt == nil && e.DstArrow && onRim(e.Dst, b, a, h/2) {
				pt = b
			}
			if pt != nil && p.slideLink(e, loopStrip(pt, pt, h/2), shiftLane) {
				continue
			}
		}
		marks := linkMarkers(e)
		if p.inner != nil && e.Label.Value != "" {
			for _, m := range p.labels() {
				if m.edge != e {
					continue
				}
				if marks.overlaps(m.original) {
					if p.slideLink(e, m.original, shiftLane) {
						continue next
					}
				}
				break
			}
		}
		for _, o := range p.objects {
			if o == e.Src || o == e.Dst {
				continue
			}
			if marks.overlaps(*o.Box) && p.slideLink(e, *o.Box, avoidObstacle) {
				break
			}
		}
	}
}

// Fall back to moving the caption only when the original anchor
// cannot stay put. Do not apply either change if the new text would
// hide a cell, a wire or another marker.
func (p *loopPlan) acceptCaption(e *d2graph.Edge, path geo.Route, keepBends bool) bool {
	m := captionMove{edge: e}
	if e.LabelPosition == nil || !m.movable() || p.searches >= maxCaptionSearches {
		return false
	}
	p.searches++
	labels := p.labels()
	saved := e.Route
	e.Route = path
	extra := 0
	if keepBends && p.detourLimit > 0 {
		extra = len(path) - 2
	}
	occupied := captionObstacles(p.objects, p.edges, p.frame, extra)
	if extra > 0 {
		// The current path is already blocked. Let the search
		// consider other positions clear of the new bends.
		for _, turn := range path[1 : len(path)-1] {
			occupied = append(occupied, loopStrip(turn, turn, 3))
		}
		keepBends = false
	}
	b := m.place(p.inner, occupied, labels, p.edges)
	e.Route = saved
	if b.TopLeft == nil {
		return false
	}
	if keepBends {
		// A label can mask its own straight wire, but a new turn
		// underneath it would hide which direction the wire takes.
		for _, turn := range path[1 : len(path)-1] {
			if b.Overlaps(loopStrip(turn, turn, 3)) {
				return false
			}
		}
	}
	m.apply(b)
	p.captions = nil
	return true
}

// A straight link crossing a hole may graze another arrow. Measure
// each marker once, updating just the pair on a wire that moves.
func (p *loopPlan) separateCrossings() bool {
	moved := false
	boxes := make([]tipBoxes, len(p.edges))
	for i, e := range p.edges {
		boxes[i] = linkMarkers(e)
	}
	for i, e := range p.edges {
		if len(e.Route) != 2 {
			continue
		}
		a, b := e.Route[0], e.Route[1]
		if math.Min(math.Abs(a.X-b.X), math.Abs(a.Y-b.Y)) > p.straightTolerance(e) {
			continue
		}
		wire := loopStrip(a, b, 1)
	search:
		for j, pair := range boxes {
			if j == i {
				continue
			}
			for _, m := range pair {
				if m.TopLeft != nil && m.Overlaps(wire) {
					if p.slideLink(e, m, shiftLane) {
						boxes[i] = linkMarkers(e)
						moved = true
					}
					break search
				}
			}
		}
	}
	return moved
}

func (p *loopPlan) canCross(e *d2graph.Edge, a, b *geo.Point, horizontal bool, half float64, move lineMove) bool {
	box := loopStrip(a, b, half)
	for _, n := range p.objects {
		if n != e.Src && n != e.Dst && box.Overlaps(*n.Box) {
			return false
		}
	}
	// An overlapping arrival can block the original position. A
	// completely empty destination needs no crossing to be preserved.
	// The original caption can occupy the new lane. For a straight
	// replacement it moves with the line and is checked below.
	straight := p.detourLimit > 0 || move == pairLane || move == outsideLane || move == openLane && len(e.Route) == 2
	if (p.detourLimit > 0 || !sweepEmpty(e, p.edges, loopStrip(e.Route[0], b, 1), *a, *b, !horizontal)) &&
		(p.inner == nil || !p.clear(e, a, b, tipTurn{straight: straight}, half)) {
		return false
	}
	for _, o := range p.edges {
		if o == e {
			continue
		}
		n := len(o.Route) - 1
		if o.SrcArrow && loopMarker(o, o.Src, o.Route[0], o.Route[1]).Overlaps(box) || o.DstArrow && loopMarker(o, o.Dst, o.Route[n], o.Route[n-1]).Overlaps(box) {
			return false
		}
	}
	for _, l := range p.labels() {
		if l.edge != e && box.Overlaps(l.original) {
			// The arrow is wider than the shaft. When fitting text between
			// two lanes, check their actual footprints.
			if move != shiftCaption || loopStrip(a, b, e.StrokeWidth()/2+1).Overlaps(l.original) ||
				e.SrcArrow && loopMarker(e, e.Src, a, b).Overlaps(l.original) ||
				e.DstArrow && loopMarker(e, e.Dst, b, a).Overlaps(l.original) {
				return false
			}
		}
	}
	return e.Label.Value == "" || p.acceptCaption(e, geo.Route{a, b}, false)
}

// Keep the caption on its wire if the corner of a shaped cell
// has room. Otherwise try moving the wire it hides, then its own
// wire. A changed path invalidates the cached positions and markers.
func (p *loopPlan) uncover(half float64) bool {
	labels := p.labels()
	var occupied []geo.Box
	for i := range labels {
		m := &labels[i]
		if m.edge == nil || !m.movable() || m.edge.Src == m.edge.Dst {
			continue
		}
		b := m.original
		if !m.coversWire(b, p.edges) {
			continue
		}
		if occupied == nil {
			occupied = captionObstacles(p.objects, p.edges, p.frame, 0)
		}
		if at := m.placeBeside(p.inner, occupied, labels, p.edges, p.objects); at.TopLeft != nil && !m.coversWire(at, p.edges) {
			m.apply(at)
			continue
		}
		// Leave a passing line alone when only the background
		// brushes it and the arrows already fit.
		if !m.coversWire(captionBody(m.edge, b), p.edges) && p.crowdedTip(m.edge, half) == nil {
			continue
		}
		// Try both straight replacements before adding any bends.
		for _, straight := range [...]bool{true, false} {
			for j, e := range p.edges {
				if e.Src != e.Dst && m.coversWire(b, p.edges[j:j+1]) && p.bypassLabel(e, &b, straight) {
					return true
				}
			}
			if p.bypassLabel(m.edge, &b, straight) {
				return true
			}
		}
	}
	return false
}

// A short link should not travel around the grid to dodge a word.
// Bound both the proportional increase and the distance past the text.
func (p *loopPlan) bypassLabel(e *d2graph.Edge, box *geo.Box, straight bool) bool {
	if p.portsTested >= maxPortTrials || len(e.Route) > 17 {
		return false
	}
	length := geo.Route(e.Route).Length()
	p.detourLimit = length + min(length*.8, max(box.Width, box.Height)+2*minimumTurnGap(e))
	if straight {
		return p.slideLink(e, *box, shiftCaption) || len(e.Route) > 2 && p.clearOpening(e, box, openLane, false)
	}
	return p.routeAround(e, box)
}
