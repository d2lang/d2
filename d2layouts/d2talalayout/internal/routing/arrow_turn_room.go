package routing

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

type stripCut struct {
	at float64
	// A cut on the upper boundary moves the box starting there. On the
	// lower boundary the last point on the box stays in place.
	inclusive bool
}

// OpenHierarchyArrowTurns reserves space for a rounded bend and arrowhead
// when their approach runs between two ranked siblings. Insert whitespace
// across empty strips of the completed orthogonal drawing. The transform is
// monotone in each coordinate, so box sizes, port order, straight lines and
// the topology of all existing routes are preserved.
func OpenHierarchyArrowTurns(ctx context.Context, g *layoutgraph.Graph) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if shortcutInputTooLarge(g) {
		return ctx.Err()
	}
	var ranked bool
	for _, n := range g.Nodes {
		ranked = ranked || n.Hierarchy != nil
		if n.FixedTopLeft != nil || len(n.Nears) > 0 || n.Label != nil && (n.Label.Position.IsOutside() || n.Label.Width > n.Width || n.Label.Height > n.Height) {
			return nil
		}
	}
	if !ranked {
		return nil
	}
	for _, e := range g.Edges {
		if e.IsCurve || !shortcutOrthogonal(e.Points) || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return nil
		}
	}
	cuts := [2]map[stripCut]float64{{}, {}}
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.IsInvisible || len(e.Points) < 3 {
			continue
		}
		for _, n := range []*layoutgraph.Node{e.From, e.To} {
			if n.Hierarchy == nil || n.IsInvisible || e.ArrowheadTo(n) != layoutgraph.TriangleArrowhead {
				continue
			}
			i, step := 0, 1
			if n == e.To {
				i, step = len(e.Points)-1, -1
			}
			tip, bend, other := e.Points[i], e.Points[i+step], e.Points[i+2*step]
			xAxis := tip.Y == bend.Y
			face, lane := channelCoordinate(tip, xAxis), channelCoordinate(bend, xAxis)
			if math.Abs(face-lane) >= layoutgraph.MinArrowheadClearance || channelCoordinate(other, xAxis) != lane {
				continue
			}
			axis := 1
			if xAxis {
				axis = 0
			}
			reserveArrowStrip(g, n, face, lane, channelCoordinate(bend, !xAxis), channelCoordinate(other, !xAxis), xAxis, cuts[axis])
		}
	}
	if len(cuts[0])+len(cuts[1]) == 0 {
		return nil
	}
	tl, br := g.BoundingBox()
	for axis, strip := range cuts {
		extent := channelCoordinate(br, axis == 0) - channelCoordinate(tl, axis == 0)
		for _, extra := range strip {
			extent += extra
		}
		if extent > limits.MaxGraphSize {
			return nil
		}
	}
	shift := func(v float64, axis int) float64 {
		delta := 0.0
		for cut, extra := range cuts[axis] {
			if v > cut.at || v == cut.at && cut.inclusive {
				delta += extra
			}
		}
		return v + delta
	}
	move := func(p *geo.Point) *geo.Point { return geo.NewPoint(shift(p.X, 0), shift(p.Y, 1)) }
	// All checks precede this commit. Replace coordinates rather than moving
	// shared point values more than once.
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, n := range g.Nodes {
		n.TopLeft = move(n.TopLeft)
	}
	for _, e := range g.Edges {
		points := make([]*geo.Point, len(e.Points))
		for i, p := range e.Points {
			points[i] = move(p)
		}
		e.Points = points
	}
	return nil
}

func reserveArrowStrip(g *layoutgraph.Graph, target *layoutgraph.Node, face, lane, start, end float64, xAxis bool, cuts map[stripCut]float64) {
	// Find the maximal box-free strip containing this bend. Its two walls
	// must be the target face and an opposing sibling reached by the same run.
	lo, hi := math.Inf(-1), math.Inf(1)
	opposite := math.Inf(1)
	if lane < face {
		opposite = math.Inf(-1)
	}
	for _, n := range g.Nodes {
		near, far := corridorSideRange(n, xAxis)
		switch {
		case far <= lane:
			lo = max(lo, far)
		case near >= lane:
			hi = min(hi, near)
		default:
			return
		}
		if n == target || n.IsInvisible || n.Hierarchy != target.Hierarchy || n.HierarchyLevel() != target.HierarchyLevel() || n.Container != target.Container {
			continue
		}
		p, q := corridorSideRange(n, !xAxis)
		if min(q, max(start, end)) <= max(p, min(start, end)) {
			continue
		}
		if lane > face && near >= lane {
			opposite = min(opposite, near)
		}
		if lane < face && far <= lane {
			opposite = max(opposite, far)
		}
	}
	if math.IsInf(opposite, 0) || lo != min(face, opposite) || hi != max(face, opposite) {
		return
	}
	a, b := float64(layoutgraph.MinRouteNodeClearance), float64(layoutgraph.MinRouteNodeClearance)
	if lo == face {
		a = layoutgraph.MinArrowheadClearance + fanCornerRadius
	} else {
		b = layoutgraph.MinArrowheadClearance + fanCornerRadius
	}
	reserve := func(cut stripCut, need float64) {
		if need > 0 {
			cuts[cut] = max(cuts[cut], math.Ceil(need))
		}
	}
	reserve(stripCut{at: lo}, a-(lane-lo))
	reserve(stripCut{at: hi, inclusive: true}, b-(hi-lane))
}

// HasTerminalRoom requires space along the face as well as along the
// approach. A straight route can still put a marker against a corner.
func HasTerminalRoom(e *layoutgraph.Edge) bool {
	if len(e.Points) < 2 || e.IsCurve || !movableFanMarker(e.SourceArrowhead) || !movableFanMarker(e.TargetArrowhead) || crampedFanEdge(e) {
		return false
	}
	if len(e.Points) == 2 {
		need := float64(layoutgraph.MinPortClearance)
		if e.HasSourceArrow() && e.HasTargetArrow() {
			need = 2 * layoutgraph.MinArrowheadClearance
		}
		return e.Length() >= need
	}
	for _, end := range []*layoutgraph.Node{e.From, e.To} {
		tip, next := fanEndpoint(e, end)
		need := float64(layoutgraph.MinPortClearance)
		if e.HasArrowTo(end) {
			need = layoutgraph.MinArrowheadClearance + fanCornerRadius
		}
		if math.Hypot(tip.X-next.X, tip.Y-next.Y) < need {
			return false
		}
	}
	return true
}

// CenterCrampedLeaf trades a straight connection near a corner for a
// centered approach to a leaf. Only use on a private layout candidate
// which will still be checked for collisions and total route cost.
func CenterCrampedLeaf(e *layoutgraph.Edge) {
	if len(e.Points) != 2 || e.KeepExplicit || e.IsCurve || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
		e.From.Container != e.To.Container || !fanRectangle(e.From) || !fanRectangle(e.To) || !crampedFanEdge(e) {
		return
	}
	hub, leaf := e.From, e.To
	if len(hub.Edges) == 1 {
		hub, leaf = leaf, hub
	}
	if len(leaf.Edges) != 1 || leaf.IsContainer() || hub.IsContainer() {
		return
	}
	p, q := fanEndpoint(e, hub)
	dir := fanFace(hub, p, q)
	if dir == geo.NONE || fanFace(leaf, q, p) != dir.GetOpposite() {
		return
	}
	t := nestedTrack{dir: dir}
	start, end := t.face(hub, true, .5), t.face(leaf, false, .5)
	lo, hi := siblingPortInterior(fanFaceSpan(hub, dir))
	start.Y = min(hi, max(lo, end.Y))
	if start.Y != end.Y && math.Abs(start.Y-end.Y) < layoutgraph.MinPortClearance {
		return
	}
	e.Points = t.branchRoute(start, end, (start.X+end.X)/2, e.From != hub)
}
