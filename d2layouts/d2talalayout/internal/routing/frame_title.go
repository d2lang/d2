package routing

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// HasBlockedTitle lets the adapter defer style checks and obstacle
// collection until a straight wire actually intersects a placed title.
func HasBlockedTitle(g *layoutgraph.Graph) bool {
	return len(g.Containers) > 0 && !shortcutInputTooLarge(g) && slices.ContainsFunc(g.Edges, func(e *layoutgraph.Edge) bool {
		inside, _, _ := blockedTitle(e)
		return inside != nil
	})
}

// In a nested handoff one segment can cut through several titles. Project
// them onto the axis across the wire, stopping at the common ancestor.
func blockedTitle(e *layoutgraph.Edge) (*layoutgraph.Node, float64, float64) {
	if len(e.Points) != 2 || e.From.Container == e.To.Container ||
		e.IsCurve || e.IsInvisible || e.KeepExplicit || e.IsLoop() || e.HasTableColumn() ||
		e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
		!movableFanMarker(e.SourceArrowhead) || !movableFanMarker(e.TargetArrowhead) ||
		!shortcutOrthogonal(e.Points) {
		return nil, 0, 0
	}
	for _, n := range []*layoutgraph.Node{e.From, e.To} {
		if n.IsContainer() || n.IsTable() || n.IsInvisible || n.GridCell || n.Sequence != nil || n.FixedTopLeft != nil {
			return nil, 0, 0
		}
	}
	// Test the stroke against the text itself. Reserve extra padding
	// for new paths without displacing a wire that already clears it.
	shaft := fanShaftBounds(e.Points[0], e.Points[1])
	left, _ := fanRankBlocks(e)
	var inside *layoutgraph.Node
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, n := range []*layoutgraph.Node{e.From, e.To} {
		for frame := n.Container; frame != nil && frame != left.Container; frame = frame.Container {
			if !hasPlacedContainerInsideTitle(frame) || frame.GridFrame {
				continue
			}
			text := frame.Label
			box := geo.Box{
				TopLeft: frame.LabelTopLeft(text.Position, text.Width, text.Height),
				Width:   text.Width, Height: text.Height,
			}
			if box.TopLeft == nil || !shaft.Overlaps(box) {
				continue
			}
			a, b := boxInterval(box, e.Points[0].X == e.Points[1].X)
			lo, hi = min(lo, a), max(hi, b)
			inside = n
		}
	}
	return inside, lo, hi
}

// ClearBlockedTitles moves only unlabeled wires. The existing clearance
// inventory covers the strokes, corners, markers, text and other shapes.
func ClearBlockedTitles(ctx context.Context, g *layoutgraph.Graph) error {
	err := runAtomicRouteStage(ctx, "ClearBlockedTitles", g, nil, maxRouteStageWorkUnits, func(guard *routeWorkGuard) error {
		env, err := collectFanObstacles(g, guard, true)
		if env == nil || err != nil {
			return err
		}
		// Ordinary fan checks reserve the lettering. Keep the title's
		// padding clear too, including at bends outside the chosen lane.
		for _, n := range g.Nodes {
			if err := guard.step(); err != nil {
				return err
			}
			if hasPlacedContainerInsideTitle(n) {
				if box, ok := nodeLabelObstacleBox(n); ok {
					env.labels = append(env.labels, box)
				}
			}
		}
		for _, e := range g.Edges {
			if err := guard.step(); err != nil {
				return err
			}
			n, lo, hi := blockedTitle(e)
			if n == nil {
				continue
			}
			if err := env.clearTitleApproach(e, n, lo, hi); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errRouteStageWorkLimit) {
		return ctx.Err()
	}
	return err
}

// In flow coordinates X runs from outside the frame to its child.
// A port can join any lane in [lo,hi] at X. A facing port is already
// on that lane. A side port needs one turn from its tip. To turn in
// the gap instead, keep the facing tip and use two turns.
type titlePort struct {
	x, lo, hi float64
	tip       geo.Point
	bends     int
}

func titlePorts(t nestedTrack, n *layoutgraph.Node, outside bool, sign, mid float64) []titlePort {
	front, back := t.face(n, outside, .5), t.face(n, !outside, .5)
	lo, hi := fanFaceSpan(n, t.dir)
	if sign < 0 {
		lo, hi = -hi, -lo
	}
	side := func(x float64) titlePort {
		return titlePort{x: x, lo: hi + layoutgraph.MinPortClearance, hi: math.Inf(1), tip: geo.Point{X: x, Y: sign * hi}, bends: 1}
	}
	ports := make([]titlePort, 2, 3)
	ports[0] = titlePort{x: front.X, lo: lo + fanMarkerPitch, hi: hi - fanMarkerPitch}
	ports[1] = side(math.Round((front.X + back.X) / 2))
	if !outside {
		// The center of a child's side can already be in use.
		ports = append(ports, side(math.Ceil(front.X+faceCornerMargin(back.X-front.X, fanMarkerPitch))))
	} else if mid-front.X >= layoutgraph.MinPortClearance {
		// If a neighbor blocks the side exit, move across in the gap.
		ports = append(ports, titlePort{x: mid, lo: sign*front.Y + layoutgraph.MinPortClearance, hi: math.Inf(1),
			tip: front, bends: 2})
	}
	return ports
}

// Use the middle of the common interval when a facing port constrains
// the lane. Otherwise enter from the side. A wide title may force the
// lane past the frame wall, in which case leave a visible gap there too.
func titleLane(t nestedTrack, inside *layoutgraph.Node, a, b titlePort, sign, limit float64) (float64, bool) {
	lo, hi := max(limit+fanCornerRadius, a.lo, b.lo), min(a.hi, b.hi)
	if lo > hi {
		return 0, false
	}
	if !math.IsInf(hi, 1) {
		x := math.Round((lo + hi) / 2)
		return sign * x, lo <= x && x <= hi
	}
	lane := math.Ceil(lo)
	for frame := inside.Container; frame != nil; frame = frame.Container {
		left, right := fanFaceSpan(frame, t.dir)
		if sign < 0 {
			right = -left
		}
		if math.Abs(lane-right) < fanCornerRadius {
			lane = math.Ceil(right + layoutgraph.MinPortClearance)
		}
	}
	return sign * lane, true
}

func (env fanObstacles) clearTitleApproach(e *layoutgraph.Edge, inside *layoutgraph.Node, lo, hi float64) error {
	paint, frames, old, err := env.boundaryObstacles(e)
	if err != nil || len(frames) == 0 {
		return err
	}
	outside := inside.Adjacent(e)
	tip, other := fanEndpoint(e, inside)
	t := nestedTrack{dir: tip.GetOrientation(other)}
	// Put the fallback turn between the two blocks in their shared
	// parent. Halfway to the child can already be under the heading.
	from, to := fanRankBlocks(e)
	if e.From == inside {
		from, to = to, from
	}
	mid := math.Round((t.face(from, true, .5).X + t.face(to, false, .5).X) / 2)
	var best []*geo.Point
	for _, sign := range []float64{-1, 1} {
		limit := hi
		if sign < 0 {
			limit = -lo
		}
		ends := titlePorts(t, inside, false, sign, mid)
		for _, a := range titlePorts(t, outside, true, sign, mid) {
			for _, b := range ends {
				if best != nil && a.bends+b.bends+2 > len(best) {
					break
				}
				lane, ok := titleLane(t, inside, a, b, sign, limit)
				if !ok || b.x-a.x < layoutgraph.MinPortClearance {
					continue
				}
				// Start with the two ends of the lane. Each turn adds a
				// point to that end, at most two outside and one inside.
				points := [...]geo.Point{a.tip, {X: a.x, Y: a.tip.Y}, {X: a.x, Y: lane}, {X: b.x, Y: lane}, b.tip}
				route := fromFlowCoordinates(points[2-a.bends:4+b.bends], t.dir, e.From == inside)
				if !traceTitleTerminals(e, route) || (len(route) == len(best) && shortcutLength(route) >= shortcutLength(best)) {
					continue
				}
				ok, err := env.titleLaneClear(route, e, frames, old)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				ok, err = paint.clearFanPaint(e, e.Points, route, route)
				if err != nil {
					return err
				}
				if ok {
					best = route
					break // Prefer a centered side entry over the offset fallback.
				}
			}
		}
	}
	if best != nil {
		e.Points = best
	}
	return nil
}

// Keep the same wall crossings. A route hugging a neighboring shape
// can look connected to it even if the stroke narrowly clears the box.
func (env fanObstacles) titleLaneClear(route []*geo.Point, e *layoutgraph.Edge, frames layoutgraph.Nodes, old []int) (bool, error) {
	if err := env.guard.add(uint64(len(route) * len(frames))); err != nil {
		return false, err
	}
	for i, n := range frames {
		if crossings, ok := wallTransitions(route, n); !ok || crossings != old[i] {
			return false, nil
		}
	}
	for j := 1; j < len(route); j++ {
		ok, err := shortcutWallClearance(env.g, e.Points, route[j-1], route[j], fanCornerRadius, false, env.guard)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// All templates leave the bounding box outwards. For a non-rectangular
// shape, check the whole shaft and marker from the visible outline.
func traceTitleTerminals(e *layoutgraph.Edge, route []*geo.Point) bool {
	for _, n := range []*layoutgraph.Node{e.From, e.To} {
		port, next := routeEndpoint(route, n == e.From)
		hit, ok := shape.TraceBorderHit(n.Shape.Shape, port, next)
		if !ok || !sameRouteDirection(port, next, hit, next) || math.Hypot(hit.X-next.X, hit.Y-next.Y) < layoutgraph.MinPortClearance {
			return false
		}
		*port = *hit
	}
	return true
}
