package routing

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

var errTrackBounds = errors.New("separated tracks exceed supported drawing extent")

// SeparateHierarchyTracks opens coincident marked ports and separates the
// middle runs of unrelated edges. Sharing a trunk is useful at a fan, but
// implies a false junction when neither endpoint belongs to the other edge.
func SeparateHierarchyTracks(ctx context.Context, g *layoutgraph.Graph) error {
	if ctx != nil && shortcutInputTooLarge(g) {
		return ctx.Err()
	}
	err := runAtomicRouteStage(ctx, "SeparateHierarchyTracks", g, nil, maxRouteStageWorkUnits, func(guard *routeWorkGuard) error {
		env, err := hierarchyRouteObstacles(g, guard)
		if err != nil || env == nil {
			return err
		}
		for _, e := range g.Edges {
			if e.From.Hierarchy == nil || e.From.Hierarchy != e.To.Hierarchy || e.IsInvisible || e.IsLoop() || e.HasTableColumn() {
				continue
			}
			if err := env.straightenParallelTrack(e); err != nil {
				return err
			}
			for i := 0; i+1 < len(e.Points); i++ {
				target, err := env.coincidentTrack(e, i)
				if err != nil {
					return err
				}
				if target == nil {
					continue
				}
				if err := env.openTrack(e, i, target); err != nil {
					return err
				}
			}
		}
		// Moving a conflicting bypass can open a straight lane for an edge
		// visited earlier in the same bundle.
		for _, e := range g.Edges {
			if e.From.Hierarchy != nil && e.From.Hierarchy == e.To.Hierarchy && !e.IsInvisible && !e.IsLoop() && !e.HasTableColumn() {
				if err := env.straightenParallelTrack(e); err != nil {
					return err
				}
			}
		}
		return checkTrackExtent(g)
	})
	if errors.Is(err, errTrackBounds) || errors.Is(err, errRouteStageWorkLimit) {
		return ctx.Err()
	}
	return err
}

func checkTrackExtent(g *layoutgraph.Graph) error {
	tl, br := g.BoundingBox()
	if tl != nil && br != nil && (br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize) {
		return errTrackBounds
	}
	return nil
}

func (env fanObstacles) coincidentTrack(e *layoutgraph.Edge, i int) (*layoutgraph.Edge, error) {
	p := e.Points
	for _, end := range []*layoutgraph.Node{e.From, e.To} {
		if (end == e.From && i != 0) || (end == e.To && i != len(p)-2) || !automaticFanFace(end) {
			continue
		}
		a, b := fanEndpoint(e, end)
		face := fanFace(end, a, b)
		for _, other := range end.Edges {
			if err := env.guard.step(); err != nil {
				return nil, err
			}
			if e == other {
				continue
			}
			// A shared departure is useful for a common message; separately
			// labeled messages need separately traceable source terminals.
			distinct := e.Label != nil && other.Label != nil && e.Label.Text != other.Label.Text
			last := len(other.Points) - 1
			for _, ep := range [2]struct {
				match  bool
				marked bool
				c, d   *geo.Point
			}{
				{other.From == end, other.HasSourceArrow(), other.Points[0], other.Points[1]},
				{other.To == end, other.HasTargetArrow(), other.Points[last], other.Points[last-1]},
			} {
				if !ep.match {
					continue
				}
				marked := e.HasArrowTo(end) && ep.marked
				if !marked && !distinct {
					continue
				}
				if *a == *ep.c && face != geo.NONE && fanFace(end, ep.c, ep.d) == face {
					return other, nil
				}
			}
		}
	}
	if i == 0 || i == len(p)-2 {
		return nil, nil
	}
	for _, other := range env.g.Edges {
		if e == other || e.From == other.From || e.From == other.To || e.To == other.From || e.To == other.To {
			continue
		}
		for j := 1; j < len(other.Points); j++ {
			if err := env.guard.step(); err != nil {
				return nil, err
			}
			if balanceCollinearOverlap(p[i], p[i+1], other.Points[j-1], other.Points[j]) >= 2*fanCornerRadius {
				return other, nil
			}
		}
	}
	return nil, nil
}

func (env fanObstacles) openTrack(e *layoutgraph.Edge, i int, conflict *layoutgraph.Edge) error {
	old := e.Points
	x := old[i].X == old[i+1].X
	t := channelCoordinate(old[i], x)
	tryOffsets := func() ([]*geo.Point, *layoutgraph.Label, error) {
		var candBest []*geo.Point
		var candLabel *layoutgraph.Label
		candLen := math.Inf(1)
		for _, d := range []float64{-fanMarkerPitch, fanMarkerPitch, -2 * fanMarkerPitch, 2 * fanMarkerPitch} {
			lane := t + d
			if i == 0 && !corridorSlidingPort(e.From, old[0], x, lane) || i+2 == len(old) && !corridorSlidingPort(e.To, old[i+1], x, lane) {
				continue
			}
			pts := slices.Clone(old)
			pts[i] = atCorridorCoordinate(old[i], x, lane)
			pts[i+1] = atCorridorCoordinate(old[i+1], x, lane)
			if i > 0 && !sameRouteDirection(old[i-1], old[i], pts[i-1], pts[i]) || i+2 < len(old) && !sameRouteDirection(old[i+1], old[i+2], pts[i+1], pts[i+2]) {
				continue
			}
			length := shortcutLength(pts)
			if length >= candLen {
				continue
			}
			candidate := *e
			candidate.Points = pts
			for _, caption := range trackLabels(e.Label) {
				candidate.Label = caption
				clear, err := env.safeTrack(e, &candidate, conflict)
				if err != nil {
					return nil, nil, err
				}
				if clear {
					candBest, candLen, candLabel = pts, length, caption
					break
				}
			}
		}
		return candBest, candLabel, nil
	}
	best, bestLabel, err := tryOffsets()
	if err != nil {
		return err
	}
	if best != nil {
		e.Points, e.Label = best, bestLabel
		return nil
	}
	// If an adjacent straight lane on the same face crowds out the only corner
	// room for a coincident marked arrival, try sliding that straight lane away
	// by up to one marker pitch so both arrivals get distinct slots.
	if i+2 == len(old) && e.HasArrowTo(e.To) && conflict != nil && conflict.To == e.To {
		faceCoord := channelCoordinate(old[i+1], !x)
		for _, other := range env.g.Edges {
			if other == e || other == conflict || other.IsInvisible || other.To != e.To || len(other.Points) != 2 {
				continue
			}
			if (other.Points[0].X == other.Points[1].X) != x {
				continue
			}
			if math.Abs(channelCoordinate(other.Points[1], !x)-faceCoord) > shortcutEpsilon {
				continue
			}
			ot := channelCoordinate(other.Points[1], x)
			if math.Abs(ot-t) > 2*fanMarkerPitch {
				continue
			}
			shift := -fanMarkerPitch
			if ot > t {
				shift = fanMarkerPitch
			}
			slot := ot + shift
			if !corridorSlidingPort(other.From, other.Points[0], x, slot) || !corridorSlidingPort(other.To, other.Points[1], x, slot) {
				continue
			}
			savedPts, savedLbl := other.Points, other.Label
			shifted := []*geo.Point{
				atCorridorCoordinate(savedPts[0], x, slot),
				atCorridorCoordinate(savedPts[1], x, slot),
			}
			clear, err := env.installClearTrack(other, shifted)
			if err != nil {
				return err
			}
			if !clear {
				continue
			}
			best, bestLabel, err = tryOffsets()
			if err != nil {
				other.Points, other.Label = savedPts, savedLbl
				return err
			}
			if best != nil {
				e.Points, e.Label = best, bestLabel
				return nil
			}
			other.Points, other.Label = savedPts, savedLbl
		}
	}
	// When a straight bypass and a shorter approach share a port,
	// separating the bypass onto an exterior track can keep both arrivals
	// visible without crossing the other shaft or either caption.
	if len(e.Points) == 2 && e.From.Container == e.To.Container && e.HasArrowTo(e.To) && automaticFanFace(e.From) && automaticFanFace(e.To) && e.To == conflict.To &&
		(*e.TargetPort() == *conflict.TargetPort() || conflict.IsLoop() && *e.TargetPort() == *conflict.SourcePort()) {
		return env.exteriorBypass(e)
	}
	return nil
}

func (env fanObstacles) safeTrack(e, candidate, conflict *layoutgraph.Edge) (bool, error) {
	old, ok := edgeLabelInk(e)
	if !ok {
		return false, nil
	}
	next, ok := edgeLabelInk(candidate)
	if !ok || len(old) != len(next) || textClearanceGain(old, next, nil) < 0 {
		return false, nil
	}
	for _, end := range []*layoutgraph.Node{e.From, e.To} {
		if !e.HasArrowTo(end) {
			continue
		}
		a, b := fanEndpoint(e, end)
		c, d := fanEndpoint(candidate, end)
		if math.Abs(c.X-d.X)+math.Abs(c.Y-d.Y) < min(fanMarkerPitch, math.Abs(a.X-b.X)+math.Abs(a.Y-b.Y)) {
			return false, nil
		}
	}
	for i := 1; i < len(candidate.Points); i++ {
		if err := env.guard.add(uint64(i)); err != nil {
			return false, err
		}
		for j := 1; j+1 < i; j++ {
			if shortcutSegmentsMeet(candidate.Points[i-1], candidate.Points[i], candidate.Points[j-1], candidate.Points[j]) {
				return false, nil
			}
		}
	}
	for _, n := range env.g.Nodes {
		if err := env.guard.add(uint64(len(next) + 2*len(env.g.Nodes))); err != nil {
			return false, err
		}
		// Endpoint ancestors enclose part of the route. The moved track must
		// preserve the number of crossings of each rectangular wall.
		ancestor := n != e.From && n != e.To && (e.From.IsDescendantOf(n) || e.To.IsDescendantOf(n))
		if ancestor {
			before, ok := wallTransitions(e.Points, n)
			after, safe := wallTransitions(candidate.Points, n)
			if !ok || !safe || before != after || !n.Shape.IsRectangular() {
				return false, nil
			}
		}
		for i, ink := range next {
			if ancestor && !ink.shaft && inkTouchesFrame(ink.box, n.Box) && !inkTouchesFrame(old[i].box, n.Box) {
				return false, nil
			}
			if !ancestor && overlapArea(ink.box, n.Box) > overlapArea(old[i].box, n.Box)+shortcutEpsilon {
				return false, nil
			}
			if n.Label != nil && n.Label.Position != label.Unset {
				box := nodeTextBox(n)
				if overlapArea(ink.box, box) > overlapArea(old[i].box, box)+shortcutEpsilon {
					return false, nil
				}
			}
			if n.Icon != nil {
				return false, nil
			}
		}
	}
	for _, other := range env.g.Edges {
		if other == e {
			continue
		}
		paint, ok := edgeLabelInk(other)
		if !ok {
			return false, nil
		}
		if err := env.guard.add(uint64(len(paint) * len(next))); err != nil {
			return false, err
		}
		for i, a := range next {
			for _, b := range paint {
				if a.shaft && b.shaft {
					// A transverse crossing occupies a stroke-width square. A
					// larger footprint is a pair of wires running together.
					if overlapArea(a.box, b.box) > max(4., overlapArea(old[i].box, b.box))+shortcutEpsilon {
						return false, nil
					}
					continue
				}
				if overlapArea(a.box, b.box) > overlapArea(old[i].box, b.box)+shortcutEpsilon {
					return false, nil
				}
			}
		}
		before, after := 0, 0
		beforeInterior, afterInterior := 0, 0
		oldOverlap, newOverlap := 0., 0.
		for i := 1; i < len(e.Points); i++ {
			for j := 1; j < len(other.Points); j++ {
				a, b := other.Points[j-1], other.Points[j]
				prev := balanceCollinearOverlap(e.Points[i-1], e.Points[i], a, b)
				cur := balanceCollinearOverlap(candidate.Points[i-1], candidate.Points[i], a, b)
				if cur > prev+shortcutEpsilon {
					return false, nil
				}
				oldOverlap += prev
				newOverlap += cur
				if straightSegmentsCross(e.Points[i-1], e.Points[i], a, b) {
					beforeInterior++
				}
				if straightSegmentsCross(candidate.Points[i-1], candidate.Points[i], a, b) {
					afterInterior++
				}
				if isNonSharedCrossing(e, other, i-1, j-1) {
					before++
				}
				if isNonSharedCrossing(candidate, other, i-1, j-1) {
					after++
				}
			}
		}
		// A single perpendicular crossing makes the identity of both wires
		// visible. Only the exact pair losing its shared run earns this trade.
		allowance := 0
		if other == conflict && e.From != other.From && e.From != other.To && e.To != other.From && e.To != other.To && oldOverlap > 0 && newOverlap == 0 {
			allowance = 1
		}
		if after > before+allowance || afterInterior > beforeInterior+allowance {
			return false, nil
		}
	}
	return true, nil
}

// A bent route in a parallel bundle may have a straight line of sight
// between two facing sides. Check every painted part of that lane, including
// its newly projected caption, before replacing the old pair of ports.
func (env fanObstacles) straightenParallelTrack(e *layoutgraph.Edge) error {
	if len(e.Points) <= 2 || e.From.Container != e.To.Container || !automaticFanFace(e.From) || !automaticFanFace(e.To) {
		return nil
	}
	if !slices.ContainsFunc(e.From.Edges, func(other *layoutgraph.Edge) bool { return e != other && e.To == other.To && e.From == other.From }) {
		return nil
	}
	x := !hierarchy.IsHorizontal([]*layoutgraph.Node{e.From, e.To})
	a, b := corridorSideRange(e.From, x)
	c, d := corridorSideRange(e.To, x)
	fromMargin := faceCornerMargin(b-a, fanMarkerPitch/2)
	toMargin := faceCornerMargin(d-c, fanMarkerPitch/2)
	lo, hi := max(a+fromMargin, c+toMargin), min(b-fromMargin, d-toMargin)
	if hi < lo {
		return nil
	}
	a, b = corridorSideRange(e.From, !x)
	c, d = corridorSideRange(e.To, !x)
	first, last := b, c
	if b >= c {
		if d >= a {
			return nil
		}
		first, last = a, d
	}
	for _, t := range []float64{math.Ceil(lo), math.Floor(hi), math.Round((lo + hi) / 2)} {
		if t < lo || t > hi {
			continue
		}
		p, q := geo.NewPoint(first, t), geo.NewPoint(last, t)
		if x {
			p, q = geo.NewPoint(t, first), geo.NewPoint(t, last)
		}
		clear, err := env.installClearTrack(e, []*geo.Point{p, q})
		if err != nil || clear {
			return err
		}
	}
	return nil
}

func (env fanObstacles) installClearTrack(e *layoutgraph.Edge, p []*geo.Point) (bool, error) {
	for i := 1; i < len(p); i++ {
		if orthogonalSegmentEntersNode(e.From, p[i-1], p[i]) || orthogonalSegmentEntersNode(e.To, p[i-1], p[i]) {
			return false, nil
		}
	}
	others := slices.DeleteFunc(slices.Clone(env.g.Edges), func(other *layoutgraph.Edge) bool { return other == e })
	inventory := &layoutgraph.Graph{Nodes: env.g.Nodes, Edges: others}
	var err error
	env.labels, err = shortcutLabelBoxes(inventory, env.guard, true, nil)
	if err != nil {
		return false, err
	}
	ignore := map[*layoutgraph.Edge]bool{e: true}
	trial := *e
	trial.Points = p
	for _, caption := range trackLabels(e.Label) {
		trial.Label = caption
		paint, ok := edgeLabelInk(&trial)
		if !ok {
			continue
		}
		clear := true
		for i, ink := range paint {
			if ink.text {
				if ink.box.Overlaps(e.From.Box) || ink.box.Overlaps(e.To.Box) {
					clear = false
					break
				}
				// A main caption may intentionally sit over its own shaft.
				// Keep labels clear of each other and their own arrowheads.
				ownShaft := i == 0 && caption != nil && caption.Position.IsOnEdge()
				for j, other := range paint {
					if i == j || !ink.box.Overlaps(other.box) {
						continue
					}
					if ownShaft && other.shaft {
						ownShaft = false
						continue
					}
					clear = false
					break
				}
			}
			if !clear {
				break
			}
			clear, err = env.clear(&ink.box, e.From, e.To, ignore)
			if err != nil {
				return false, err
			}
			if !clear {
				break
			}
		}
		if clear {
			e.Points, e.Label = trial.Points, caption
			return true, nil
		}
	}
	return false, nil
}

func (env fanObstacles) exteriorBypass(e *layoutgraph.Edge) error {
	p, q := e.Points[0], e.Points[1]
	x := p.X == q.X
	a, b := corridorSideRange(e.From, x)
	c, d := corridorSideRange(e.To, x)
	u, v := channelCoordinate(e.From.Box.Center(), !x), channelCoordinate(e.To.Box.Center(), !x)
	for _, towardHigh := range []bool{false, true} {
		from, to, sign := a, c, -1.
		if towardHigh {
			from, to, sign = b, d, 1
		}
		for _, gap := range []float64{2 * fanMarkerPitch, 4 * fanMarkerPitch} {
			track := sign * (max(sign*from, sign*to) + gap)
			point := func(side, depth float64) *geo.Point {
				if x {
					return geo.NewPoint(side, depth)
				}
				return geo.NewPoint(depth, side)
			}
			clear, err := env.installClearTrack(e, []*geo.Point{point(from, u), point(track, u), point(track, v), point(to, v)})
			if err != nil || clear {
				return err
			}
		}
	}
	return nil
}

// Endpoint touches (including a wire leaving a shared trunk) can disappear
// without paying for a new crossing in the interior of two segments.
func straightSegmentsCross(a, b, c, d *geo.Point) bool {
	if (a.X == b.X) == (c.X == d.X) {
		return false
	}
	if a.X == b.X {
		a, b, c, d = c, d, a, b
	}
	return min(a.X, b.X) < c.X && c.X < max(a.X, b.X) && min(c.Y, d.Y) < a.Y && a.Y < max(c.Y, d.Y)
}

// Keep an automatic caption at the same distance along the wire. If the
// new lane is clean but its caption covers a neighbor, try the opposite side.
func trackLabels(l *layoutgraph.Label) []*layoutgraph.Label {
	if l == nil || l.PositionFixed() {
		return []*layoutgraph.Label{l}
	}
	p := *l
	switch p.Position {
	case label.UnlockedTop:
		p.Position = label.UnlockedBottom
	case label.UnlockedBottom:
		p.Position = label.UnlockedTop
	case label.OutsideTopCenter:
		p.Position = label.OutsideBottomCenter
	case label.OutsideBottomCenter:
		p.Position = label.OutsideTopCenter
	case label.OutsideTopLeft:
		p.Position = label.OutsideBottomLeft
	case label.OutsideBottomLeft:
		p.Position = label.OutsideTopLeft
	case label.OutsideTopRight:
		p.Position = label.OutsideBottomRight
	case label.OutsideBottomRight:
		p.Position = label.OutsideTopRight
	default:
		return []*layoutgraph.Label{l}
	}
	return []*layoutgraph.Label{l, &p}
}

// A marker or caption may be inside an ancestor while its wire crosses the
// frame. Keep its painted box off any previously clear border.
func inkTouchesFrame(ink, frame geo.Box) bool {
	if !ink.Overlaps(frame) {
		return false
	}
	p := ink.TopLeft
	b := frame.TopLeft
	return p.X <= b.X+1 || p.Y <= b.Y+1 || p.X+ink.Width >= b.X+frame.Width-1 || p.Y+ink.Height >= b.Y+frame.Height-1
}
