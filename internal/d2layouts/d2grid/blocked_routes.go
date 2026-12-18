package d2grid

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/geomath"
	"github.com/d2lang/d2/lib/geo"
)

// A lane selected from the center of a wide cell can cross a neighbor.
// Stretching a panel may also move an inset cell into a diagonal.
// Prefer a confirmed obstruction. If there is only a close neighbor,
// try to straighten the line, but never add a bend just for that.
func (p *loopPlan) blockedCell(e *d2graph.Edge) (*d2graph.Object, bool) {
	path := e.Route
	if e.Src == e.Dst || len(path)-1 > 16 {
		return nil, false
	}
	// A fitted cell can move onto a later segment of its own
	// return path. Check both ends before looking for other blockers.
	if len(path) > 2 {
		for _, node := range []*d2graph.Object{e.Src, e.Dst} {
			if solidFace(node) {
				if throughCell(path, node.Box) {
					return node, true
				}
				continue
			}
			// The terminal segment can run inside an empty corner.
			walk := path[:len(path)-1]
			if node == e.Src {
				walk = path[1:]
			}
			if throughCell(walk, node.Box) && hitsInterior(walk, tipBoxes{}, node) {
				return node, true
			}
		}
	}
	marks := linkMarkers(e)
	var near *d2graph.Object
	for _, n := range p.objects {
		if n == e.Src || n == e.Dst {
			continue
		}
		through := throughCell(path, n.Box)
		if !through && !marks.overlaps(*n.Box) {
			continue
		}
		// A diagonal can pass through the empty corner of a diamond
		// and enter the next cell. Prefer the actual obstruction.
		if solidFace(n) {
			last := len(path) - 1
			if through ||
				e.SrcArrow && marks[0].Overlaps(*n.Box) && wingHit(e, e.Src, path[0], path[1], n.Box) ||
				e.DstArrow && marks[1].Overlaps(*n.Box) && wingHit(e, e.Dst, path[last], path[last-1], n.Box) {
				return n, true
			}
		} else if hitsInterior(path, marks, n) {
			return n, true
		}
		if near == nil {
			near = n
		}
	}
	return near, false
}

// A rotated marker's bounding box can cover a neighboring corner
// while both wings clear it. Check the triangle before adding bends.
func wingHit(e *d2graph.Edge, node *d2graph.Object, tip, next *geo.Point, box *geo.Box) bool {
	dx, dy := next.X-tip.X, next.Y-tip.Y
	d := math.Hypot(dx, dy)
	if d == 0 {
		return false
	}
	dx, dy = dx/d, dy/d
	w, h := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
	inset := node.StrokeWidth() / 2
	x, y := tip.X+float64(dx*inset), tip.Y+float64(dy*inset)
	mx, my := x+float64(dx*w), y+float64(dy*w)
	rx, ry := dy*h/2, dx*h/2
	ax, ay := mx+rx, my-ry
	bx, by := mx-rx, my+ry
	hit := func(x1, y1, x2, y2 float64) bool {
		return geomath.SegmentIntersectsBoxBounds(x1, y1, x2, y2, box.TopLeft.X, box.TopLeft.Y, box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height)
	}
	return hit(ax, ay, bx, by) || hit(x, y, ax, ay) || hit(x, y, bx, by)
}

// Ignore a shaft on the boundary of a touching cell.
func throughCell(path geo.Route, b *geo.Box) bool {
	if b.Width <= 2 || b.Height <= 2 {
		return false
	}
	x, y := b.TopLeft.X, b.TopLeft.Y
	for i, q := range path[1:] {
		a := path[i]
		if geomath.SegmentIntersectsBoxBounds(a.X, a.Y, q.X, q.Y, x+1, y+1, x+b.Width-1, y+b.Height-1) {
			return true
		}
	}
	return false
}

func solidFace(n *d2graph.Object) bool {
	return plainCell(n) || n.Shape.Value == d2target.ShapeSquare
}

func (gd *gridDiagram) outsideCaption(e *d2graph.Edge) bool {
	if len(e.Route) != 2 || e.Label.Value == "" || e.LabelPosition == nil {
		return false
	}
	if e.Route[0].X != e.Route[1].X && e.Route[0].Y != e.Route[1].Y {
		return false
	}
	l, t, r, b := routeBounds(e)
	return l < 0 || t < 0 || r > gd.width || b > gd.height
}

// Look for an opening on the part of the face shared by both cells.
// Prefer the middle of the opening, then try beside the obstruction.
func (p *loopPlan) clearOpening(e *d2graph.Edge, block *geo.Box, mode lineMove, exterior bool) bool {
	a, b := e.Src.Box, e.Dst.Box
	horizontal := a.TopLeft.X+a.Width <= b.TopLeft.X || b.TopLeft.X+b.Width <= a.TopLeft.X
	from, end := loopSpan(a, !horizontal)
	start, to := loopSpan(b, !horizontal)
	if end <= start {
		from, to = end, start
	} else if to > from {
		return false
	}
	if !p.canSlide(e.Src) || !p.canSlide(e.Dst) {
		return false
	}
	u, v := geo.Point{X: from}, geo.Point{X: to}
	if !horizontal {
		u, v = geo.Point{Y: from}, geo.Point{Y: to}
	}
	if p.placeLine(e, &u, &v, horizontal, block, mode) {
		return true
	}
	if !exterior {
		return false
	}
	// Before Fit, a caption already outside the cells can follow
	// its wire far enough to clear a marker and the adjacent outline.
	// A finished panel always keeps its original bounds.
	inner := p.inner
	_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
	pad := height/2 + 2
	if mode == outsideLane {
		// The return path took the nearer slot. Allow one more lane.
		pad += height + 4
	}
	p.inner = geo.NewBox(geo.NewPoint(inner.TopLeft.X-pad, inner.TopLeft.Y-pad), inner.Width+2*pad, inner.Height+2*pad)
	ok := p.placeLine(e, &u, &v, horizontal, block, outsideLane)
	p.inner = inner
	return ok
}

// Prefer moving two calls together before adding extra bends.
// Give each search one fixed budget across the entire grid, independent
// of the ordinary moves and the later caption pass.
func (p *loopPlan) detourBlocked() {
	trial := *p
	trial.detourCalls = 2
	trial.portsTested, trial.searches = 0, 0
	single := trial
	single.detourCalls = 1
	// A narrow face may reject every slot before we trace a port.
	// Bound those attempts too, even in a grid full of parallel calls.
	const maxPairs = 16
	pairs := 0
calls:
	for _, e := range p.edges {
		block, hit := trial.blockedCell(e)
		if !hit || !trial.canSlide(e.Src) || !trial.canSlide(e.Dst) {
			continue
		}
		pair := cellPair{e.Src, e.Dst}
		for _, other := range p.edges {
			if other == e || !pair.connects(other) {
				continue
			}
			if pairs >= maxPairs || trial.portsTested >= trial.portLimit() || trial.searches >= maxCaptionSearches {
				break
			}
			pairs++
			// tryPair lays out its second argument on a private copy.
			if trial.tryPair(other, e, block.Box, pairLane, openLane, false) {
				single.captions, p.captions = nil, nil
				continue calls
			}
		}
		// A neighboring cell can leave a narrow opening that an
		// ordinary turn missed. Try those lanes before adding two turns.
		if single.portsTested >= single.portLimit() || single.searches >= maxCaptionSearches {
			continue
		}
		single.detourLimit = maxDetourFactor * geo.Route(e.Route).Length()
		_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
		if single.detourLimit > 0 && single.parallelTurns(e, block.Box, height/2, false) {
			trial.captions, p.captions = nil, nil
		}
	}
}

// Move one other link between the same two cells to the edge of
// the opening. Test both complete paths, including their captions,
// before committing either change. Share the search limits with
// the rest of the grid.
func (p *loopPlan) pairedOpening(e *d2graph.Edge, block *geo.Box, exterior bool) bool {
	pair := cellPair{e.Src, e.Dst}
	for _, o := range p.edges {
		if o == e || !pair.connects(o) {
			continue
		}
		// Try the outer slot first. For a caption already outside
		// the grid, also try putting the other line next to the
		// obstruction and the labeled one farther out.
		return p.tryPair(e, o, block, pairLane, openLane, exterior) ||
			exterior && p.tryPair(e, o, block, shiftLane, outsideLane, true)
	}
	return false
}

func (p *loopPlan) tryPair(e, o *d2graph.Edge, block *geo.Box, otherMode, mode lineMove, exterior bool) bool {
	// placeLine replaces both entries of the route slice.
	other := *o
	other.Route = append(geo.Route(nil), o.Route...)
	trial := *p
	trial.edges = make([]*d2graph.Edge, 0, len(p.edges))
	for _, a := range p.edges {
		if a == e {
			continue
		}
		if a == o {
			a = &other
		}
		trial.edges = append(trial.edges, a)
	}
	trial.captions = nil
	nextLimit := p.detourLimit
	var ok bool
	if p.detourCalls == 2 {
		_, height := d2target.DefaultArrowhead.Dimensions(other.StrokeWidth())
		trial.detourLimit = maxDetourFactor * geo.Route(other.Route).Length()
		nextLimit = maxDetourFactor * geo.Route(e.Route).Length()
		if min(trial.detourLimit, nextLimit) == 0 {
			return false
		}
		ok = trial.parallelTurns(&other, block, height/2, false)
	} else {
		ok = trial.clearOpening(&other, block, otherMode, false)
	}
	if ok {
		trial.edges = append(trial.edges, e)
		trial.captions = nil
		trial.detourLimit = nextLimit
		ok = trial.clearOpening(e, block, mode, exterior) || !exterior && trial.routeAround(e, block)
	}
	p.searches, p.portsTested = trial.searches, trial.portsTested
	if ok {
		o.Route, o.LabelPosition, o.LabelPercentage = other.Route, other.LabelPosition, other.LabelPercentage
		p.captions = nil
	}
	return ok
}

// Before adding bends, distinguish an empty corner from a real
// obstruction. A short segment may lie entirely inside a cell.
func hitsInterior(path geo.Route, marks tipBoxes, n *d2graph.Object) bool {
	if n.Shape.Value == d2target.ShapeCircle || n.Shape.Value == d2target.ShapeOval {
		for _, m := range marks {
			if m.TopLeft != nil && m.Overlaps(*n.Box) && !captionCorner(n, m) {
				return true
			}
		}
	}
	shape := n.ToShape()
	inner := shape.GetInnerBox()
	if marks.overlaps(*inner) {
		return true
	}
	var border []geo.Intersectable
	for i, q := range path[1:] {
		s := geo.Segment{Start: path[i], End: q}
		if hitsLoopStrip(*inner, s) {
			return true
		}
		// The inner text box of a cylinder or queue excludes its cap.
		// Test that outline just as we do the sloping sides of a diamond.
		switch n.Shape.Value {
		case d2target.ShapeOval, d2target.ShapeCircle, d2target.ShapeHexagon,
			d2target.ShapeDiamond, d2target.ShapeCylinder, d2target.ShapeQueue:
			if !hitsLoopStrip(*n.Box, s) {
				continue
			}
			if border == nil {
				border = shape.Perimeter()
			}
			for _, part := range border {
				if len(part.Intersections(s)) > 0 {
					return true
				}
			}
		}
	}
	return false
}

// Bound outline traces and path checks across all obstructed links in a grid.
const (
	maxPortTrials      = 512
	maxCaptionSearches = 64
	// Allow a trip out and back, each at most the original length.
	maxDetourFactor = 3
)

func (p *loopPlan) portLimit() int {
	// Only the paired search needs ports for two paths.
	return max(1, p.detourCalls) * maxPortTrials
}

// Try a single bend first. Start near the middle of each face, then
// use narrower openings on either side. Each leg must be clear all
// the way from the actual outline to the bend.
func (p *loopPlan) routeAround(e *d2graph.Edge, block *geo.Box) bool {
	if p.portsTested >= p.portLimit() || !p.canSlide(e.Src) || !p.canSlide(e.Dst) {
		return false
	}
	_, height := d2target.DefaultArrowhead.Dimensions(e.StrokeWidth())
	half := height / 2
	if p.detourLimit > 0 && p.detourCalls == 0 {
		// Try a bend just outside either edge of the caption.
		for _, horizontal := range [...]bool{true, false} {
			lo, hi := loopSpan(block, !horizontal)
			for _, first := range [...]bool{true, false} {
				face := e.Src
				if !first {
					face = e.Dst
				}
				start, end := loopSpan(face.Box, horizontal)
				for _, at := range [...]float64{lo - half - 2, hi + half + 2} {
					bend := lanePoint(at, (start+end)/2, horizontal)
					// The source leg runs perpendicular to the destination leg.
					if p.tryBend(e, bend, first == horizontal, half) {
						return true
					}
				}
			}
		}
	}
	for _, q := range [...][2]float64{
		{.5, .5},
		{.25, .25}, {.75, .75}, {.25, .75}, {.75, .25},
		{.1, .1}, {.9, .9}, {.1, .9}, {.9, .1},
	} {
		for _, horizontal := range [...]bool{true, false} {
			srcLo, srcHi := loopSpan(e.Src.Box, horizontal)
			dstLo, dstHi := loopSpan(e.Dst.Box, !horizontal)
			bend := lanePoint(dstLo+float64(q[1]*(dstHi-dstLo)), srcLo+float64(q[0]*(srcHi-srcLo)), horizontal)
			if p.tryBend(e, bend, horizontal, half) {
				return true
			}
		}
	}
	// Check both axes before taking a longer path around the cells.
	return p.parallelTurns(e, block, half, false) ||
		p.detourCalls == 0 && p.portsTested < maxPortTrials && p.parallelTurns(e, block, half, true)
}

func (p *loopPlan) tryBend(e *d2graph.Edge, bend *geo.Point, horizontal bool, half float64) bool {
	u := p.cornerPort(e, e.Src, bend, horizontal, half, nil, nil)
	if u == nil {
		return false
	}
	v := p.cornerPort(e, e.Dst, bend, !horizontal, half, nil, nil)
	return v != nil && p.takePath(e, geo.Route{u, bend, v})
}

func (p *loopPlan) takePath(e *d2graph.Edge, path geo.Route) bool {
	if p.detourLimit > 0 && path.Length() > p.detourLimit {
		return false
	}
	if e.Label.Value != "" && !p.acceptCaption(e, path, true) {
		return false
	}
	e.Route = path
	return true
}

// Keep an existing crossing only in the same direction and clear
// of both ends. Terminal legs facing the same side travel in opposite
// directions, so they cannot both claim the same crossing.
func (t tipTurn) keepsCrossing(e *d2graph.Edge, s geo.Segment, a, b *geo.Point, strict bool) bool {
	if s.Start.X != s.End.X && s.Start.Y != s.End.Y || !crossesLane(s, a, b) {
		return false
	}
	if t.node == e.Dst {
		a, b = b, a
	}
	for i, q := range e.Route[1:] {
		p := e.Route[i]
		if (q.X-p.X)*(b.X-a.X)+(q.Y-p.Y)*(b.Y-a.Y) <= 0 {
			continue
		}
		// A brush at an endpoint is not an existing crossing.
		if strict && crossesLane(s, p, q) || !strict && geo.IntersectionPoint(s.Start, s.End, p, q) != nil {
			return true
		}
	}
	return false
}

// Coordinates along a terminal segment and across its face.
func lanePoint(along, across float64, horizontal bool) *geo.Point {
	if horizontal {
		return geo.NewPoint(along, across)
	}
	return geo.NewPoint(across, along)
}

const bendSlotCount = 7

func (p *loopPlan) bendSlots(face, block *geo.Box, horizontal bool, half float64) [bendSlotCount]float64 {
	lo, hi := loopSpan(face, horizontal)
	start, end := loopSpan(block, horizontal)
	start, end = start-half-2, end+half+2
	// A caption can sit between two parallel calls. Aim for a
	// marker's width inside the face when its corner is already taken.
	if p.detourLimit > 0 && p.detourCalls == 0 && hi-lo >= 4*half+4 {
		start, end = lo+2*half+2, hi-2*half-2
	}
	return [...]float64{
		(lo + hi) / 2, (lo*3 + hi) / 4, (lo + hi*3) / 4,
		lo + half + 1, hi - half - 1, start, end,
	}
}

// Parallel terminal segments need a connecting lane. Try the gap
// between faces, then the sides of the obstruction and the two cells.
// Stay inside the existing grid even when routing around all three.
func (p *loopPlan) parallelTurns(e *d2graph.Edge, block *geo.Box, half float64, wide bool) bool {
	// All candidates move just this edge. Snapshot the other arrows
	// once for the two terminal legs and the lane between them.
	var markers []tipBoxes
	if len(p.edges) > 1 {
		markers = make([]tipBoxes, len(p.edges))
		for i, other := range p.edges {
			if other != e {
				markers[i] = linkMarkers(other)
			}
		}
	}
	run := minimumTurnGap(e) / 2
	for _, horizontal := range [...]bool{true, false} {
		srcLo, srcHi := loopSpan(e.Src.Box, !horizontal)
		dstLo, dstHi := loopSpan(e.Dst.Box, !horizontal)
		lo, hi := min(srcHi, dstHi), max(srcLo, dstLo)
		left, right := loopSpan(block, !horizontal)
		start, end := loopSpan(p.inner, !horizontal)
		slots := p.turnSlots(e, block, horizontal, half, markers)
		// Keep the original middle segment if both ends can
		// still reach it. Its caption may already have room there.
		previous := math.Inf(1)
		if len(e.Route) == 4 {
			a, b := e.Route[1], e.Route[2]
			if horizontal && a.X == b.X {
				previous = a.X
			}
			if !horizontal && a.Y == b.Y {
				previous = a.Y
			}
		}
		lanes := []float64{
			previous, (hi + lo) / 2, (2*hi + lo) / 3, (hi + 2*lo) / 3, lo + run, hi - run,
			// A narrow gap can take the shaft by itself.
			left - half - 2, right + half + 2, left - 3, right + 3,
			min(srcLo, dstLo, left) - run, max(srcHi, dstHi, right) + run,
		}
		if p.detourCalls != 0 {
			// A whole row can contribute the same lane. Charge its ports once.
			add := func(v float64) {
				if !slices.Contains(lanes, v) {
					lanes = append(lanes, v)
				}
			}
			// Two paths can fit beside the next cell even when every
			// lane close to the obstruction is taken. Try the center
			// of that gap before skirting the neighboring outline.
			for _, n := range p.objects {
				if n == e.Src || n == e.Dst || n.Box == block {
					continue
				}
				a, b := loopSpan(n.Box, !horizontal)
				if b < left {
					add((left + b) / 2)
				}
				if a > right {
					add((right + a) / 2)
				}
				add(a - 3)
				add(b + 3)
			}
		} else if wide {
			// A second call may already occupy the nearest opening.
			// Leave a full marker and margin between the next lanes.
			step := 3*half + 2
			lanes = []float64{left - step, right + step, left - 2*step, right + 2*step, left - 3*step, right + 3*step}
		}
		for _, at := range lanes {
			if at < start+half || at > end-half || srcLo < at && at < srcHi || dstLo < at && at < dstHi {
				continue
			}
			if p.portsTested >= p.portLimit() {
				return false
			}
			if p.joinTurns(e, &slots, at, at, 0) {
				return true
			}
		}
	}
	return p.detourCalls == 1 && p.portsTested < p.portLimit() && p.fourTurns(e, block, half, run, markers)
}

// For a given approach side, the outline hit depends only on the
// attachment slot. The clearance of the leg still depends on the lane.
type turnSlots struct {
	horizontal   bool
	half         float64
	markers      []tipBoxes
	from, to     [bendSlotCount]float64
	starts, ends [bendSlotCount][2]*geo.Point
	bends        *turnBends
}

// Reuse the points of rejected paths. As soon as a path is accepted
// the search returns, so no later candidate can move a committed bend.
type turnBends struct {
	source, first, last geo.Point
	targets             [bendSlotCount]geo.Point
}

func (p *loopPlan) turnSlots(e *d2graph.Edge, block *geo.Box, horizontal bool, half float64, markers []tipBoxes) turnSlots {
	return turnSlots{
		horizontal: horizontal,
		half:       half,
		markers:    markers,
		bends:      new(turnBends),
		from:       p.bendSlots(e.Src.Box, block, horizontal, half),
		to:         p.bendSlots(e.Dst.Box, block, horizontal, half),
	}
}

// A single lane at first == last joins both end segments directly.
// For separate lanes, join them at side, just outside the obstruction.
func (p *loopPlan) joinTurns(e *d2graph.Edge, slots *turnSlots, first, last, side float64) bool {
	around := first != last
	horizontal, half := slots.horizontal, slots.half
	turn := tipTurn{relocate: true, markers: slots.markers}
	var m, n *geo.Point
	if around {
		m, n = &slots.bends.first, &slots.bends.last
		*m, *n = *lanePoint(first, side, horizontal), *lanePoint(last, side, horizontal)
		if !p.clear(e, m, n, turn, 2) {
			return false
		}
	}
	// A destination leg depends on its own slot and this lane.
	// Reuse it across all the source slots.
	var targets [len(slots.to)]struct{ bend, port *geo.Point }
	for i, s := range slots.from {
		if p.portsTested >= p.portLimit() {
			return false
		}
		if around && math.Abs(s-side) < 5 {
			continue
		}
		a := &slots.bends.source
		*a = *lanePoint(first, s, horizontal)
		u := p.cornerPort(e, e.Src, a, horizontal, half, &slots.starts[i], slots.markers)
		if u == nil || around && !p.clear(e, a, m, turn, 2) {
			continue
		}
		for j, t := range slots.to {
			if (around && math.Abs(t-side) < 5) || (!around && math.Abs(s-t) < 2*half) {
				continue
			}
			q := &targets[j]
			if q.bend == nil {
				q.bend = &slots.bends.targets[j]
				*q.bend = *lanePoint(last, t, horizontal)
				if !around || p.clear(e, n, q.bend, turn, 2) {
					q.port = p.cornerPort(e, e.Dst, q.bend, horizontal, half, &slots.ends[j], slots.markers)
				}
			}
			b, v := q.bend, q.port
			if v == nil {
				continue
			}
			if around {
				if p.takePath(e, geo.Route{u, a, m, n, b, v}) {
					return true
				}
			} else if p.clear(e, a, b, turn, 2) && p.takePath(e, geo.Route{u, a, b, v}) {
				return true
			}
		}
	}
	return false
}

// Keep the two end segments on facing sides when no single lane
// connects them. Leave each cell, turn toward the same side of the
// obstruction, then join the two legs. Work inside the existing frame.
func (p *loopPlan) fourTurns(e *d2graph.Edge, block *geo.Box, half, run float64, markers []tipBoxes) bool {
	for _, horizontal := range [...]bool{true, false} {
		a, b := loopSpan(e.Src.Box, !horizontal)
		c, d := loopSpan(e.Dst.Box, !horizontal)
		near, far := loopSpan(block, !horizontal)
		from, to, sign := b, c, 1.0
		if d <= a {
			from, to, sign = a, d, -1
			near, far = far, near
		}
		if sign*(to-from) < 2*run+6 {
			continue
		}
		lo, hi := loopSpan(block, horizontal)
		start, end := loopSpan(p.inner, horizontal)
		slots := p.turnSlots(e, block, horizontal, half, markers)
		// First leave room for the arrows, then try the middle of
		// each gap and finally the space right beside the obstruction.
		for _, pair := range [...][2]float64{
			{from + sign*run, to - sign*run},
			{(from + near) / 2, (far + to) / 2},
			{near - sign*4, far + sign*4},
		} {
			first, last := pair[0], pair[1]
			if sign*(first-from) < run || sign*(to-last) < run || sign*(last-first) < 6 {
				continue
			}

			for _, lane := range [...]float64{lo - half - 2, hi + half + 2, lo - 3, hi + 3} {
				if lane < start+3 || lane > end-3 {
					continue
				}
				if p.portsTested >= p.portLimit() {
					return false
				}
				if p.joinTurns(e, &slots, first, last, lane) {
					return true
				}
			}
		}
	}
	return false
}

func (p *loopPlan) cornerPort(e *d2graph.Edge, n *d2graph.Object, bend *geo.Point, horizontal bool, half float64, ports *[2]*geo.Point, markers []tipBoxes) *geo.Point {
	if p.portsTested >= p.portLimit() {
		return nil
	}
	along, across := bend.X, bend.Y
	if !horizontal {
		along, across = across, along
	}
	start, end := loopSpan(n.Box, horizontal)
	if min(across-start, end-across) < half+1 {
		return nil
	}
	lo, hi := loopSpan(n.Box, !horizontal)
	if lo < along && along < hi {
		return nil
	}
	side, index := lo, 0
	if along >= hi {
		side, index = hi, 1
	}
	p.portsTested++
	if ports == nil {
		ports = &[2]*geo.Point{}
	}
	if ports[index] == nil {
		ports[index] = slideHit(n, lanePoint(side, across, horizontal), bend, horizontal)
	}
	pt := ports[index]
	if pt == nil || math.Abs(pt.X-bend.X)+math.Abs(pt.Y-bend.Y) < minimumTurnGap(e)/2 {
		return nil
	}
	if p.detourCalls != 0 && (n == e.Src && !e.SrcArrow || n == e.Dst && !e.DstArrow) {
		// An unmarked end can approach another shaft more closely.
		// Keep the full corner margin and still check the other arrows.
		half = 2 * e.StrokeWidth()
	}
	if p.occupied(e, n, pt, half) || !p.clear(e, pt, bend, tipTurn{node: n, relocate: true, markers: markers}, 2) {
		return nil
	}
	return pt
}
