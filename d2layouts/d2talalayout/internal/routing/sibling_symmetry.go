package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Compare outside-in pairs in peer order, tracing both paths in the same
// direction relative to the hub. A different number of elbows cannot reflect;
// otherwise measure the worst displacement from a reflected vertex in pixels.
// A nil proposal compares the installed routes.
func fanReflectionError(hub *layoutgraph.Node, ordered []*layoutgraph.Edge, routes [][]*geo.Point, t *nestedTrack) float64 {
	mid := t.face(hub, true, .5).Y
	worst := 0.
	vertical := t.dir.IsVertical()
	for i := range (len(ordered) + 1) / 2 {
		k := len(ordered) - 1 - i
		left, right := ordered[i].Points, ordered[k].Points
		if routes != nil {
			left, right = routes[i], routes[k]
		}
		l, r, step := 0, 0, 1
		if (ordered[i].From == hub) != (ordered[k].From == hub) {
			r, step = len(right)-1, -1
		}
		for l < len(left) && r >= 0 && r < len(right) {
			a, b := left[l], right[r]
			along := channelCoordinate(a, !vertical) - channelCoordinate(b, !vertical)
			across := channelCoordinate(a, vertical) + channelCoordinate(b, vertical) - 2*mid
			worst = max(worst, math.Abs(along), math.Abs(across))
			l, r = nextFanVertex(left, l, 1), nextFanVertex(right, r, step)
		}
		if l < len(left) || (r >= 0 && r < len(right)) {
			return math.Inf(1)
		}
	}
	return worst
}

// A waypoint along a straight run does not add a turn to its reflection.
func nextFanVertex(points []*geo.Point, i, step int) int {
	i += step
	for i > 0 && i+1 < len(points) && (points[i-1].X == points[i+1].X || points[i-1].Y == points[i+1].Y) {
		i += step
	}
	return i
}

// With the peer ports fixed, opposite side exits can replace two doglegs by
// two Ls. Keep the straighter pair only at equal or better reflection and
// wire cost (one port-clearance length per bend), with both paths clear.
func (env fanObstacles) preferSingleElbows(hub *layoutgraph.Node, es []*layoutgraph.Edge, t *nestedTrack) error {
	near, far := t.face(hub, false, 0), t.face(hub, true, 1)
	if far.X-near.X < fanMarkerPitch {
		return nil
	}
	mid := (near.X + far.X) / 2
	var trial [2][]*geo.Point
	var side [2]float64
	var bends [2]int
	extraLength := 0.
	for i, e := range es {
		peer := hub.Adjacent(e)
		tip, next := fanEndpoint(e, peer)
		bends[i] = shortcutBends(e.Points)
		if bends[i] == 0 || e.KeepExplicit || fanFace(peer, tip, next) != t.dir.GetOpposite() {
			return nil
		}
		end := t.face(peer, false, .5)
		end.Y = channelCoordinate(tip, t.dir.IsVertical())
		side[i] = near.Y
		if end.Y >= far.Y+layoutgraph.MinPortClearance {
			side[i] = far.Y
		} else if end.Y > near.Y-layoutgraph.MinPortClearance {
			return nil
		}
		if end.X-mid < layoutgraph.MinArrowheadClearance {
			return nil
		}
		trial[i] = t.branchRoute(geo.Point{X: mid, Y: side[i]}, end, mid, e.From != hub)
		extraLength += shortcutLength(trial[i]) - shortcutLength(e.Points)
	}
	savedBends := bends[0] + bends[1] - 2
	if side[0] == side[1] || savedBends == 0 || extraLength > float64(savedBends)*layoutgraph.MinPortClearance {
		return nil
	}
	// Opposite side ports reflect exactly. The only remaining error is at
	// the fixed peer ports, so an existing mirror cannot get worse. When
	// the original branches had unlike shapes, require a recognizable mirror.
	if bends[0] != bends[1] && fanReflectionError(hub, es, trial[:], t) > fanMarkerPitch {
		return nil
	}
	if len(hub.Edges) > len(es) {
		planned := map[*layoutgraph.Edge]bool{es[0]: true, es[1]: true}
		for i, e := range es {
			tip, _ := routeEndpoint(trial[i], e.From == hub)
			if clear, err := fanPortAvailable(hub, tip, planned, env.guard); err != nil || !clear {
				return err
			}
		}
	}
	_, err := env.installSiblingFan(es, trial[:])
	return err
}

// Across a frame wall, the peer port and its approach must stay put. Check
// all newly painted shaft, including the part that used to be a rounded turn.
// The untouched tail can then cross its original frame walls at the same slots.
func (env fanObstacles) clearSiblingRoute(e *layoutgraph.Edge, original []*geo.Point) (bool, error) {
	points := e.Points
	if e.From.Container == e.To.Container {
		return env.clearFanPaint(e, original, points, points)
	}
	if len(points) != 3 {
		return false, nil
	}
	shafts := [3]*geo.Point{points[0], points[1], points[2]}
	left, right := fanRankBlocks(e)
	for i, block := range [2]*layoutgraph.Node{left, right} {
		node := e.From
		if i == 1 {
			node = e.To
		}
		if block == node {
			continue
		}
		tip, bend := routeEndpoint(original, node == e.From)
		if *tip != *points[2*i] || !shortcutPointOnSegment(bend, tip, points[1]) {
			return false, nil
		}
		dx, dy := tip.X-bend.X, tip.Y-bend.Y
		keep := min(1., (2*fanCornerRadius+1)/(math.Abs(dx)+math.Abs(dy)))
		shafts[2*i] = geo.NewPoint(bend.X+keep*dx, bend.Y+keep*dy)
	}
	return env.clearFanPaint(e, original, points, shafts[:])
}

// Straight parallel wires need not hit the peer midpoints. Intersect the
// usable faces with their twin's reflected interval. Keep matching peer
// midpoints when they fit, otherwise bisect the interval for corner clearance.
// An unmarked shaft needs only half a marker pitch.
func fitReflectedStraightLanes(hub *layoutgraph.Node, ordered []*layoutgraph.Edge, t *nestedTrack, ends []geo.Point) bool {
	if fitReflectedStraightLanesWithInset(hub, ordered, t, ends, fanMarkerPitch) {
		return true
	}
	// When every branch already enters this face straight, compact nodes may
	// leave the incumbent straight port slightly closer than fanMarkerPitch to
	// a corner. Allow reflecting at no tighter than that existing setback so an
	// already-straight pair still mirrors cleanly instead of staying lopsided.
	hubLo, hubHi := fanFaceSpan(hub, t.dir)
	existingSetback := fanMarkerPitch
	for _, e := range ordered {
		if shortcutBends(e.Points) != 0 {
			return false
		}
		p, q := fanEndpoint(e, hub)
		if fanFace(hub, p, q) != t.dir {
			return false
		}
		lane := channelCoordinate(p, t.dir.IsVertical())
		existingSetback = min(existingSetback, min(lane-hubLo, hubHi-lane))
	}
	if existingSetback >= fanMarkerPitch || existingSetback < fanMarkerPitch/2 {
		return false
	}
	return fitReflectedStraightLanesWithInset(hub, ordered, t, ends, existingSetback)
}

func fitReflectedStraightLanesWithInset(hub *layoutgraph.Node, ordered []*layoutgraph.Edge, t *nestedTrack, ends []geo.Point, hubArrowInset float64) bool {
	mid := t.face(hub, true, .5).Y
	span := func(n *layoutgraph.Node, e *layoutgraph.Edge) (float64, float64) {
		lo, hi := fanFaceSpan(n, t.dir)
		inset := fanMarkerPitch / 2
		if e.HasArrowTo(n) {
			inset = fanMarkerPitch
			if n == hub {
				inset = hubArrowInset
			}
		}
		inset = faceCornerMargin(hi-lo, inset)
		return lo + inset, hi - inset
	}
	interval := func(i int) (float64, float64) {
		e := ordered[i]
		peer := hub.Adjacent(e)
		lo, hi := span(hub, e)
		p, q := span(peer, e)
		if len(peer.Edges) > 1 {
			p, q = max(p, ends[i].Y), min(q, ends[i].Y)
		}
		return max(lo, p), min(hi, q)
	}
	slots := make([]float64, len(ordered))
	for i := range (len(slots) + 1) / 2 {
		j := len(slots) - 1 - i
		a, b := interval(i)
		c, d := interval(j)
		lo, hi := max(a, 2*mid-d), min(b, 2*mid-c)
		if lo > hi {
			return false
		}
		slots[i] = (lo + hi) / 2
		if ends[i].Y == 2*mid-ends[j].Y && lo <= ends[i].Y && ends[i].Y <= hi {
			slots[i] = ends[i].Y
		}
		slots[j] = 2*mid - slots[i]
	}
	for i := 1; i < len(slots); i++ {
		if slots[i]-slots[i-1] < fanMarkerPitch {
			return false
		}
	}
	for i, slot := range slots {
		ends[i].Y = slot
	}
	return true
}
