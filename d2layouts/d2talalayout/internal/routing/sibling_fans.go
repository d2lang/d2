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

// RefineSiblingFans assigns ports jointly to the branches of a ranked fork
// or join. Facing rectangles can connect straight. Branches to either side
// need one elbow when the side face and the route to their peer are clear.
func RefineSiblingFans(ctx context.Context, g, measured *layoutgraph.Graph) error {
	if ctx != nil && g != nil && (shortcutInputTooLarge(g) || !slices.ContainsFunc(g.Nodes, func(n *layoutgraph.Node) bool { return rankedFanHub(g, n) })) {
		return ctx.Err()
	}
	var growth *siblingFaceGrowth
	committed := false
	defer func() {
		if !committed && growth != nil {
			growth.restore()
		}
	}()
	err := runAtomicRouteStage(ctx, "RefineSiblingFans", g, nil, maxRouteStageWorkUnits, func(guard *routeWorkGuard) error {
		env, err := collectFanObstacles(g, guard, true)
		if err != nil || env == nil {
			return err
		}
		// Establish a separated, low-turn incumbent before refining face
		// clearance. An obstructed interior plan keeps those original lanes.
		if err := env.refineSiblingFans(false, nil, nil); err != nil {
			return err
		}
		// The interior trial replaces point slices without mutating them.
		// Exhausting its optional search leaves the completed compact plan.
		compact := make(map[*layoutgraph.Edge][]*geo.Point, len(g.Edges))
		for _, e := range g.Edges {
			compact[e] = e.Points
		}
		eligible := make(map[*layoutgraph.Edge]bool)
		if measured != nil {
			growth = &siblingFaceGrowth{source: measured}
		}
		err = env.refineSiblingFans(true, eligible, growth)
		if err == nil {
			err = env.alignStraightFanBranches(eligible, compact)
		}
		if errors.Is(err, errRouteStageWorkLimit) {
			if growth != nil {
				growth.restore()
			}
			for _, e := range g.Edges {
				e.Points = compact[e]
			}
			return nil
		}
		return err
	})
	committed = err == nil
	if errors.Is(err, errRouteStageWorkLimit) {
		return ctx.Err()
	}
	return err
}

func (env fanObstacles) refineSiblingFans(interior bool, eligible map[*layoutgraph.Edge]bool, growth *siblingFaceGrowth) error {
	for _, hub := range env.g.Nodes {
		if err := env.guard.add(uint64(1 + len(hub.Edges))); err != nil {
			return err
		}
		if !rankedFanHub(env.g, hub) || hub.TopLeft == nil || hub.IsInvisible || hub.Is3D || hub.IsMultiple {
			continue
		}
		// Only the forward-face trial can trace new ports to an outline.
		// Face growth and side exits assume a rectangular hub.
		if !rectangleOutline(hub) && (!interior || hub.IsContainer() || hub.IsTable()) {
			continue
		}
		var groups [2][]*layoutgraph.Edge
		for _, e := range hub.Edges {
			if e.IsLoop() {
				continue
			}
			left, right := fanRankBlocks(e)
			a, b, ok := fanTraversal(e, left, right)
			if !ok {
				continue
			}
			if a == hub {
				groups[0] = append(groups[0], e)
			} else if b == hub {
				groups[1] = append(groups[1], e)
			}
		}
		for _, es := range groups {
			if err := env.refineSiblingFan(hub, es, interior, eligible, growth); err != nil {
				return err
			}
		}
	}
	return nil
}

// Nested placement may rank the enclosing frame instead of its children.
func rankedFanHub(g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	if n == nil || len(n.Edges) < 2 {
		return false
	}
	if n.Container != nil {
		return n.Hierarchy != nil || n.Container.Hierarchy != nil || n.Container.ForceHierarchy
	}
	return n.Hierarchy != nil || g.IsRootHierarchy
}

// Only plain rectangles have an outline coincident with all four box
// faces. Other shapes need to trace a new port to the visible border.
func rectangleOutline(n *layoutgraph.Node) bool {
	st := n.ShapeType()
	return st == "" || st == shape.SQUARE_TYPE || st == shape.REAL_SQUARE_TYPE
}

func fanRectangle(n *layoutgraph.Node) bool {
	return n.TopLeft != nil && !n.IsInvisible && !n.Is3D && !n.IsMultiple && rectangleOutline(n)
}

func (env fanObstacles) refineSiblingFan(hub *layoutgraph.Node, es []*layoutgraph.Edge, interior bool, eligible map[*layoutgraph.Edge]bool, growth *siblingFaceGrowth) error {
	if len(es) < 2 {
		return nil
	}
	peers := make(map[*layoutgraph.Node]bool, len(es))
	traceHub := !rectangleOutline(hub)
	nested := false
	for _, e := range es {
		peer := hub.Adjacent(e)
		// Only retrace plain departures. A marker on a sloped face
		// would need clearance along the silhouette as well as the shaft.
		if traceHub && (e.KeepExplicit || e.HasArrowTo(hub) || !e.HasArrowTo(peer) || hub.Container != peer.Container) {
			return nil
		}
		if len(e.Points) < 2 || !fanRectangle(peer) || peers[peer] || e.IsInvisible || e.IsCurve || e.HasTableColumn() || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			!movableFanMarker(e.SourceArrowhead) || !movableFanMarker(e.TargetArrowhead) {
			return nil
		}
		nested = nested || hub.Container != peer.Container
		peers[peer] = true
	}
	if nested && (!interior || len(es) != 2) {
		return nil
	}
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Top, geo.Right, geo.Left} {
		if err := env.guard.add(uint64(2 * len(es))); err != nil {
			return err
		}
		t := &nestedTrack{dir: dir}
		front := t.face(hub, true, .5)
		near, far := math.Inf(-1), math.Inf(1)
		for _, e := range es {
			peer := hub.Adjacent(e)
			peerNear := t.face(peer, false, .5).X
			if peerNear <= front.X {
				far = math.Inf(-1)
				break
			}
			near = max(near, peerNear)
			far = min(far, t.face(peer, true, .5).X)
		}
		// Each leaf must lie beyond the hub and the leaves must share
		// an open band along the flow axis (their sizes need not match).
		if near >= far {
			continue
		}
		if nested {
			// Handoffs already have their slots at the frame entrances.
			return env.preferSingleElbows(hub, es, t)
		}
		if traceHub {
			_, err := env.routeForwardSiblingFan(hub, es, t, true)
			return err
		}
		if eligible != nil {
			for _, e := range es {
				eligible[e] = true
			}
		}
		if err := env.routeSiblingFan(hub, es, t, interior, 0); err != nil {
			return err
		}
		if err := env.fitSiblingFace(hub, es, t, growth); err != nil {
			return err
		}
		if interior && len(es) == 2 {
			return env.preferSingleElbows(hub, es, t)
		}
		if interior && len(es) == len(hub.Edges) && len(es) >= 4 {
			// Moving one branch from each side onto the forward face can
			// reduce peak load only if a face started with at least three.
			if peak := siblingPeakFaceLoad(hub, es); peak > 2 {
				return env.routeSiblingFan(hub, es, t, true, peak)
			}
		}
		return nil
	}
	return nil
}

// A port needs space on both sides for its marker and the corner to read
// separately. A face narrower than two marker pitches has one usable port
// at its midpoint, the largest achievable setback on that face.
func siblingPortInterior(lo, hi float64) (float64, float64) {
	inset := faceCornerMargin(hi-lo, fanMarkerPitch)
	return lo + inset, hi - inset
}

func crampedFanEdge(e *layoutgraph.Edge) bool {
	for _, n := range []*layoutgraph.Node{e.From, e.To} {
		p, q := fanEndpoint(e, n)
		face := fanFace(n, p, q)
		if face == geo.NONE {
			continue
		}
		lo, hi := fanFaceSpan(n, face)
		lo, hi = siblingPortInterior(lo, hi)
		lane := channelCoordinate(p, face.IsVertical())
		if lane < lo || lane > hi || (len(e.Points) > 2 && math.Abs(p.X-q.X)+math.Abs(p.Y-q.Y) < layoutgraph.MinPortClearance) {
			return true
		}
	}
	return false
}

const (
	fanLeft = iota
	fanForward
	fanRight
	fanDogleg
)

type siblingBranch struct {
	side      int
	end       geo.Point
	frontSlot float64 // transverse coordinate, for a two-elbow route
}

// A middle box with one port on each facing side can carry the same lane
// through the box. Preserve that axis when it also fits the peer's interior.
func siblingPeerLane(peer *layoutgraph.Node, e *layoutgraph.Edge, t *nestedTrack, lo, hi float64) float64 {
	mid := t.face(peer, false, .5).Y
	if len(peer.Edges) != 2 {
		return mid
	}
	other := peer.Edges[0]
	if other == e {
		other = peer.Edges[1]
	}
	if other.IsLoop() || len(other.Points) < 2 {
		return mid
	}
	p, q := fanEndpoint(other, peer)
	if fanFace(peer, p, q) != t.dir {
		return mid
	}
	lane := channelCoordinate(p, t.dir.IsVertical())
	if lane < lo || lane > hi {
		return mid
	}
	return lane
}

// The fixed straight lanes partition the forward face into independent
// intervals. Place the remaining ports in target order, respecting one full
// marker pitch between neighbors and the setbacks at both face corners.
func allocateSiblingFront(branches []siblingBranch, lo, hi float64, guard *routeWorkGuard) (bool, error) {
	var front []*siblingBranch
	for i := range branches {
		b := &branches[i]
		if b.side == fanForward || b.side == fanDogleg {
			front = append(front, b)
		}
	}
	if err := stableSortRouteValues(front, func(a, b *siblingBranch) bool { return a.end.Y < b.end.Y }, guard); err != nil {
		return false, err
	}
	if float64(len(front)-1)*fanMarkerPitch > hi-lo {
		return false, nil
	}
	mid := (lo + hi) / 2
	// Reserve space for subsequent fixed slots before the ordered forward pass.
	upper := hi
	for i := len(front) - 1; i >= 0; i-- {
		b := front[i]
		if b.side == fanForward {
			upper = min(upper, b.end.Y)
		}
		b.frontSlot = upper
		upper -= fanMarkerPitch
	}
	lower := lo
	for i, b := range front {
		if b.frontSlot < lower {
			return false, nil
		}
		if b.side == fanForward {
			if b.end.Y < lower || b.end.Y > b.frontSlot {
				return false, nil
			}
			b.frontSlot = b.end.Y
		} else {
			ideal := mid + (float64(i)-float64(len(front)-1)/2)*fanMarkerPitch
			b.frontSlot = max(lower, min(ideal, b.frontSlot))
		}
		lower = b.frontSlot + fanMarkerPitch
	}
	return true, nil
}

func siblingPeakFaceLoad(hub *layoutgraph.Node, edges []*layoutgraph.Edge) int {
	var loads [geo.NONE]int
	peak := 0
	for _, e := range edges {
		p, q := fanEndpoint(e, hub)
		face := fanFace(hub, p, q)
		if face == geo.NONE {
			return 0
		}
		loads[face]++
		peak = max(peak, loads[face])
	}
	return peak
}

// Give the nearest partially facing peer on each side an independent
// forward exit if redistributing those two ports relieves the busiest face.
func spreadSiblingPair(hub *layoutgraph.Node, edges []*layoutgraph.Edge, t *nestedTrack, branches []siblingBranch, counts *[4]int, oldPeak int) bool {
	lo, hi := fanFaceSpan(hub, t.dir)
	left, right := -1, -1
	for i, b := range branches { // ordered from the farthest in on either side
		if b.side != fanLeft && b.side != fanRight {
			continue
		}
		peer := hub.Adjacent(edges[i])
		peerLo, peerHi := fanFaceSpan(peer, t.dir)
		if peerLo >= hi || peerHi <= lo {
			continue
		}
		if b.side == fanLeft {
			left = i
		} else {
			right = i
		}
	}
	if left < 0 || right < 0 || max(counts[fanLeft]-1, counts[fanRight]-1, counts[fanForward]+counts[fanDogleg]+2) >= oldPeak {
		return false
	}
	for _, i := range [2]int{left, right} {
		b := &branches[i]
		counts[b.side]--
		b.side = fanDogleg
		counts[fanDogleg]++
		peer := hub.Adjacent(edges[i])
		lo, hi := siblingPortInterior(fanFaceSpan(peer, t.dir))
		b.end.Y = siblingPeerLane(peer, edges[i], t, lo, hi)
	}
	return true
}

func (env fanObstacles) allBranchesOnForwardFace(hub *layoutgraph.Node, es []*layoutgraph.Edge, t *nestedTrack) bool {
	if len(es) < 3 || env.g.Direction(hub.Container) == geo.NONE {
		return false
	}
	lo, hi := fanFaceSpan(hub, t.dir)
	hubSpan := hi - lo
	inset := directedFacePortInset(hubSpan, len(es))
	if hubSpan-2*inset < float64(len(es)-1)*fanMarkerPitch-0.5 {
		return false
	}
	seen := make(map[geo.Point]bool, len(es))
	for _, e := range es {
		if len(e.Points) < 2 {
			return false
		}
		p, q := fanEndpoint(e, hub)
		if fanFace(hub, p, q) != t.dir || seen[*p] {
			return false
		}
		seen[*p] = true
	}
	return true
}

// Try straight lanes or nested elbows on the facing edge of the hub. A
// directed fan already using this face keeps it. For other fans the same
// proposal must improve the reflection of the routes about the hub.
func (env fanObstacles) routeForwardSiblingFan(hub *layoutgraph.Node, es []*layoutgraph.Edge, t *nestedTrack, requireMirror bool) (bool, error) {
	ordered := append([]*layoutgraph.Edge(nil), es...)
	if err := stableSortRouteValues(ordered, func(a, b *layoutgraph.Edge) bool {
		return t.face(hub.Adjacent(a), false, .5).Y < t.face(hub.Adjacent(b), false, .5).Y
	}, env.guard); err != nil {
		return false, err
	}
	hubNear, hubFar := t.face(hub, false, 0), t.face(hub, true, 1)
	hubSpan := hubFar.Y - hubNear.Y
	n := len(ordered)
	inset := directedFacePortInset(hubSpan, n)
	hubLo, hubHi := hubNear.Y+inset, hubFar.Y-inset
	if hubHi-hubLo < float64(n-1)*fanMarkerPitch-0.5 {
		return false, nil
	}

	ends := make([]geo.Point, n)
	nearestPeer := math.Inf(1)
	allFitStraight := true
	for i, e := range ordered {
		peer := hub.Adjacent(e)
		peerLo, peerHi := siblingPortInterior(fanFaceSpan(peer, t.dir))
		end := t.face(peer, false, .5)
		end.Y = siblingPeerLane(peer, e, t, peerLo, peerHi)
		ends[i] = end
		nearestPeer = min(nearestPeer, end.X)
		if end.Y < hubLo-0.5 || end.Y > hubHi+0.5 {
			allFitStraight = false
		}
		if i > 0 && end.Y-ends[i-1].Y < fanMarkerPitch-0.5 {
			allFitStraight = false
		}
	}

	beforeMirror := 0.
	if requireMirror {
		mid := (hubNear.Y + hubFar.Y) / 2
		if ends[0].Y >= mid || ends[n-1].Y <= mid {
			return false, nil
		}
		beforeMirror = fanReflectionError(hub, ordered, nil, t)
		// Different-width peers need not have mirrored centers for their
		// facing edges to admit a pair of mirrored straight lines.
		if fitReflectedStraightLanes(hub, ordered, t, ends) {
			allFitStraight = true
		}
	} else if !allFitStraight && fitReflectedStraightLanes(hub, ordered, t, ends) {
		allFitStraight = true
	}

	frontSlots := make([]float64, n)
	leftJogs, rightJogs := 0, 0
	for i, end := range ends {
		slot := end.Y
		if !allFitStraight {
			slot = math.Round(hubLo + (hubHi-hubLo)*float64(i)/float64(n-1))
			switch {
			case end.Y < slot-0.5:
				// A left turn after a right turn would cross it.
				if rightJogs != 0 {
					return false, nil
				}
				leftJogs++
			case end.Y > slot+0.5:
				rightJogs++
			default:
				slot = end.Y
			}
		}
		frontSlots[i] = slot
	}

	maxJogs := max(leftJogs, rightJogs)
	avail := nearestPeer - hubFar.X - 2*layoutgraph.MinPortClearance
	if maxJogs > 0 && avail < 0 {
		return false, nil
	}
	if maxJogs > 1 && avail < float64(maxJogs-1)*fanMarkerPitch {
		return false, nil
	}
	channelPitch := fanMarkerPitch
	if maxJogs > 1 {
		channelPitch = min(28.0, max(fanMarkerPitch, math.Floor(avail/float64(maxJogs-1))))
	}

	proposals := make([][]*geo.Point, n)
	traceHub := !rectangleOutline(hub)
	oldBends, newBends := 0, 0
	oldLen, newLen := 0.0, 0.0
	// Count channels from the outside in on each side of the fan.
	nextLeft, nextRight := 0, rightJogs-1
	for i, e := range ordered {
		bends := shortcutBends(e.Points)
		oldBends += bends
		oldLen += shortcutLength(e.Points)
		start := geo.Point{X: hubFar.X, Y: frontSlots[i]}
		channel := start.X
		if start.Y != ends[i].Y {
			if requireMirror && bends == 0 {
				return false, nil
			}
			rank := nextLeft
			if ends[i].Y < start.Y {
				nextLeft++
			} else {
				rank = nextRight
				nextRight--
			}
			channel = math.Round((hubFar.X+nearestPeer)/2 + (float64(rank)-float64(maxJogs-1)/2)*channelPitch)
			if min(channel-start.X, ends[i].X-channel) < layoutgraph.MinPortClearance-0.5 {
				return false, nil
			}
		} else if ends[i].X-start.X < layoutgraph.MinArrowheadClearance {
			return false, nil
		}
		proposals[i] = t.branchRoute(start, ends[i], channel, e.From != hub)
		if traceHub {
			// Keep a clean elbow. A turn too close to the arrowhead can
			// justify another bend, provided the fan still saves wire.
			if len(proposals[i])-2 > bends && !crampedFanEdge(e) {
				return false, nil
			}
			// The slot is on the bounding box. Measure and check the whole
			// path from the first visible point on the actual outline.
			port, next := routeEndpoint(proposals[i], e.From == hub)
			hit, ok := shape.TraceBorderHit(hub.Shape.Shape, port, next)
			if !ok || !sameRouteDirection(port, next, hit, next) {
				return false, nil
			}
			*port = *hit
		}
		newBends += len(proposals[i]) - 2
		newLen += shortcutLength(proposals[i])
	}
	// A traced fan must also save wire at the usual cost per bend.
	if traceHub && newLen+float64(newBends-oldBends)*layoutgraph.MinPortClearance >= oldLen {
		return false, nil
	}
	// Do not replace an already cleaner forward fan with more bends or excessive detour.
	if !allFitStraight && (newBends > oldBends+2 || (oldLen > 0 && newLen > oldLen*1.25)) {
		return false, nil
	}
	if requireMirror {
		after := fanReflectionError(hub, ordered, proposals, t)
		improvesMirror := after+layoutgraph.AxisAlignmentTolerance < beforeMirror
		tiedWithFewerBends := newBends < oldBends && after <= beforeMirror+layoutgraph.AxisAlignmentTolerance
		if after > fanMarkerPitch || !(improvesMirror || tiedWithFewerBends) {
			return false, nil
		}
	}
	return env.installSiblingFan(ordered, proposals)
}

func (env fanObstacles) routeSiblingFan(hub *layoutgraph.Node, es []*layoutgraph.Edge, t *nestedTrack, interior bool, oldPeak int) error {
	onForwardFace := env.allBranchesOnForwardFace(hub, es, t)
	if interior && oldPeak == 0 {
		if accepted, err := env.routeForwardSiblingFan(hub, es, t, !onForwardFace); accepted || err != nil {
			return err
		}
	}
	if onForwardFace {
		return nil
	}
	counts := [4]int{}
	oldBends, oldLength := 0, 0.
	branches := make([]siblingBranch, len(es))
	hubNear, hubFar := t.face(hub, false, 0), t.face(hub, true, 1)
	hubMid := (hubNear.Y + hubFar.Y) / 2
	// Sort the side ports from the farthest branch inward. The farthest
	// departs furthest from the opposite rank, so the elbows nest.
	if err := stableSortRouteValues(es, func(a, b *layoutgraph.Edge) bool {
		return math.Abs(t.face(hub.Adjacent(a), false, .5).Y-hubMid) > math.Abs(t.face(hub.Adjacent(b), false, .5).Y-hubMid)
	}, env.guard); err != nil {
		return err
	}
	hubLo, hubHi := siblingPortInterior(hubNear.Y, hubFar.Y)
	sideLo, sideHi := siblingPortInterior(hubNear.X, hubFar.X)
	sideCapacity := 1 + int(math.Floor((sideHi-sideLo)/fanMarkerPitch))
	nearestPeer := math.Inf(1)
	cramped := 0
	needsRepair := false
	occupied := map[geo.Point]bool{}
	for i, e := range es {
		peer := hub.Adjacent(e)
		peerNear, peerFar := fanFaceSpan(peer, t.dir)
		peerLo, peerHi := siblingPortInterior(peerNear, peerFar)
		lo, hi := max(hubLo, peerLo), min(hubHi, peerHi)
		end := t.face(peer, false, .5)
		nearestPeer = min(nearestPeer, end.X)
		if interior {
			end.Y = siblingPeerLane(peer, e, t, peerLo, peerHi)
		} else {
			hubMargin := faceCornerMargin(hubFar.Y-hubNear.Y, fanMarkerPitch/2)
			peerMargin := faceCornerMargin(peerFar-peerNear, fanMarkerPitch/2)
			lo = max(hubNear.Y+hubMargin, peerNear+peerMargin)
			hi = min(hubFar.Y-hubMargin, peerFar-peerMargin)
		}
		side := fanForward
		if lo <= hi {
			if !interior {
				end.Y = min(hi, max(lo, hubMid))
			} else if end.Y < lo || end.Y > hi {
				// Bisect the raw overlap to maximize the smaller corner setback.
				end.Y = min(hi, max(lo, (max(hubNear.Y, peerNear)+min(hubFar.Y, peerFar))/2))
			}
		} else {
			preferred := end.Y
			side = fanRight
			sideFace := hubFar.Y
			if t.face(peer, false, .5).Y < hubMid {
				side = fanLeft
				sideFace = hubNear.Y
			}
			if interior {
				if side == fanLeft {
					end.Y = min(end.Y, sideFace-layoutgraph.MinPortClearance)
				} else {
					end.Y = max(end.Y, sideFace+layoutgraph.MinPortClearance)
				}
				if counts[side] >= sideCapacity || end.Y < peerLo || end.Y > peerHi {
					side = fanDogleg
					end.Y = preferred
				}
			} else if side == fanLeft && sideFace-end.Y < layoutgraph.MinPortClearance ||
				side == fanRight && end.Y-sideFace < layoutgraph.MinPortClearance {
				return nil
			}
		}
		branches[i] = siblingBranch{side: side, end: end}
		counts[side]++
		port, _ := fanEndpoint(e, hub)
		if port == nil {
			return nil
		}
		bends := shortcutBends(e.Points)
		if interior && crampedFanEdge(e) {
			cramped++
		}
		needsRepair = needsRepair || occupied[*port] || (side == fanForward && bends > 0)
		occupied[*port] = true
		oldBends += bends
		oldLength += shortcutLength(e.Points)
	}
	spread := oldPeak > 0
	if spread && !spreadSiblingPair(hub, es, t, branches, &counts, oldPeak) {
		return nil
	}
	newBends := len(es) - counts[fanForward] + counts[fanDogleg]
	if !spread && cramped == 0 && (!needsRepair || newBends >= oldBends) {
		return nil
	}
	extraBends := cramped + min(cramped, counts[fanDogleg])
	if !spread && newBends > oldBends+extraBends || (!interior && hubFar.X-hubNear.X < float64(max(counts[fanLeft], counts[fanRight]))*fanMarkerPitch) {
		return nil
	}
	if counts[fanDogleg] > 0 {
		ok, err := allocateSiblingFront(branches, hubLo, hubHi, env.guard)
		if !ok || err != nil {
			return err
		}
	}
	var allocated [4]int
	var jogs [2]int
	for _, b := range branches {
		if b.side == fanDogleg {
			direction := 0
			if b.end.Y > b.frontSlot {
				direction = 1
			}
			jogs[direction]++
		}
	}
	var jogIndex [2]int
	proposals := make([][]*geo.Point, len(es))
	newLength := 0.
	for i, b := range branches {
		start := geo.Point{X: hubFar.X, Y: b.end.Y}
		channel := start.X
		if b.side == fanDogleg {
			direction := 0
			if b.end.Y > b.frontSlot {
				direction = 1
			}
			start.Y = b.frontSlot
			channel = (hubFar.X+nearestPeer)/2 + (float64(jogIndex[direction])-float64(jogs[direction]-1)/2)*fanMarkerPitch
			jogIndex[direction]++
			if min(channel-start.X, b.end.X-channel) < layoutgraph.MinPortClearance {
				return nil
			}
		} else if b.side != fanForward {
			start.Y = hubNear.Y
			if b.side == fanRight {
				start.Y = hubFar.Y
			}
			start.X = (hubNear.X+hubFar.X)/2 + (float64(allocated[b.side])-float64(counts[b.side]-1)/2)*fanMarkerPitch
			allocated[b.side]++
			channel = start.X
		}
		if b.end.X-channel < layoutgraph.MinArrowheadClearance {
			return nil
		}
		proposals[i] = t.branchRoute(start, b.end, channel, es[i].From != hub)
		if spread && len(es[i].Points) == 2 && len(proposals[i]) != 2 {
			return nil
		}
		newLength += shortcutLength(proposals[i])
	}
	// A new side exit starts near the middle of the hub and needs space
	// before its first turn. Charge both distances to the cramped branches;
	// cap the longitudinal part at one ordinary rank gap on very deep hubs.
	sideReach := min((hubFar.X-hubNear.X)/2, float64(layoutgraph.ConnectedNodeGap)) + layoutgraph.MinPortClearance
	wireAllowance := max(float64(layoutgraph.ConnectedNodeGap), sideReach)
	bendCost := float64(newBends-oldBends) * layoutgraph.MinPortClearance
	clearanceBudget := float64(cramped)*wireAllowance + float64(extraBends)*layoutgraph.MinPortClearance
	cost := newLength - oldLength + bendCost
	if cost > clearanceBudget || (spread && cost >= 0) {
		return nil
	}
	_, err := env.installSiblingFan(es, proposals)
	return err
}

// Validate each candidate against the other branches at their proposed
// positions, including painted terminals and the insides of rounded turns.
func (env fanObstacles) installSiblingFan(es []*layoutgraph.Edge, proposals [][]*geo.Point) (bool, error) {
	original := make([][]*geo.Point, len(es))
	for i, e := range es {
		original[i] = e.Points
		e.Points = proposals[i]
	}
	for i, e := range es {
		clear, err := env.clearSiblingRoute(e, original[i])
		if !clear || err != nil {
			for j, other := range es {
				other.Points = original[j]
			}
			return false, err
		}
	}
	return true, nil
}
