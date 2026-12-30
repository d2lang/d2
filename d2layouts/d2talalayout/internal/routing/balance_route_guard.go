package routing

import (
	"math"

	"github.com/d2lang/d2/lib/geo"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func removeDuplicatePointsGuarded(points []*geo.Point, guard *routeWorkGuard) ([]*geo.Point, error) {
	if len(points) <= 1 {
		return points, guard.step()
	}

	result := make([]*geo.Point, 0, len(points))
	result = append(result, points[0])
	for index := 1; index < len(points); index++ {
		if err := guard.step(); err != nil {
			return nil, err
		}
		n := len(result)
		previous, current := result[n-1], points[index]
		if *previous != *current {
			result = append(result, current)
		} else if n >= 3 && index+2 < len(points) && oppositeRouteDirection(result[n-2], previous, current, points[index+1]) {
			// Two bends collapsed onto each other. Drop the out-and-back
			// portion of the line as well, keeping both terminal legs.
			result = result[:n-1]
		}
	}

	if len(result) == 1 {
		secondPoint := result[0].Copy()
		secondPoint.X++
		result = append(result, secondPoint)
	}
	return result, nil
}

func nodeSegmentsGuarded(nodes layoutgraph.Nodes, isHorizontal bool, guard *routeWorkGuard) ([]*geo.Segment, error) {
	out := make([]*geo.Segment, 0, len(nodes)*2)
	for _, node := range nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if node.IsInvisible && len(node.Edges) == 0 {
			continue
		}
		if isHorizontal {
			out = append(out, &geo.Segment{Start: node.TopLeft, End: geo.NewPoint(node.TopLeft.X+node.Width, node.TopLeft.Y)})
			out = append(out, &geo.Segment{Start: geo.NewPoint(node.TopLeft.X, node.TopLeft.Y+node.Height), End: geo.NewPoint(node.TopLeft.X+node.Width, node.TopLeft.Y+node.Height)})
		} else {
			out = append(out, &geo.Segment{Start: node.TopLeft, End: geo.NewPoint(node.TopLeft.X, node.TopLeft.Y+node.Height)})
			out = append(out, &geo.Segment{Start: geo.NewPoint(node.TopLeft.X+node.Width, node.TopLeft.Y), End: geo.NewPoint(node.TopLeft.X+node.Width, node.TopLeft.Y+node.Height)})
		}
	}
	return out, nil
}

// markCellSides expects the segments of nodeSegmentsGuarded. The first of each
// node's two segments starts at the node's own corner.
func markCellSides(nodes []*layoutgraph.Node, segments []balanceBoundSegment) {
	for _, n := range nodes {
		if len(segments) > 1 && segments[0].segment.Start == n.TopLeft {
			segments[0].cellSide = n.GridCell && !n.IsContainer()
			segments = segments[2:]
		}
	}
}

func boxSegmentsGuarded(boxes []geo.Box, isHorizontal bool, guard *routeWorkGuard) ([]*geo.Segment, error) {
	out := make([]*geo.Segment, 0, len(boxes)*2)
	for _, box := range boxes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if box.TopLeft == nil || box.Width <= 0 || box.Height <= 0 {
			continue
		}
		if isHorizontal {
			out = append(out, &geo.Segment{Start: box.TopLeft, End: geo.NewPoint(box.TopLeft.X+box.Width, box.TopLeft.Y)})
			out = append(out, &geo.Segment{Start: geo.NewPoint(box.TopLeft.X, box.TopLeft.Y+box.Height), End: geo.NewPoint(box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height)})
		} else {
			out = append(out, &geo.Segment{Start: box.TopLeft, End: geo.NewPoint(box.TopLeft.X, box.TopLeft.Y+box.Height)})
			out = append(out, &geo.Segment{Start: geo.NewPoint(box.TopLeft.X+box.Width, box.TopLeft.Y), End: geo.NewPoint(box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height)})
		}
	}
	return out, nil
}

func edgeSegmentsGuarded(edges layoutgraph.Edges, isHorizontal bool, guard *routeWorkGuard) ([]*layoutgraph.EdgeSegment, error) {
	var out []*layoutgraph.EdgeSegment
	for _, edge := range edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if edge.IsInvisible {
			continue
		}
		for index := 0; index < len(edge.Points)-1; index++ {
			if err := guard.step(); err != nil {
				return nil, err
			}
			var start, end *geo.Point
			if isHorizontal {
				if edge.Points[index].Y == edge.Points[index+1].Y {
					if edge.Points[index].X < edge.Points[index+1].X {
						start, end = edge.Points[index], edge.Points[index+1]
					} else {
						start, end = edge.Points[index+1], edge.Points[index]
					}
				}
			} else if edge.Points[index].X == edge.Points[index+1].X {
				if edge.Points[index].Y < edge.Points[index+1].Y {
					start, end = edge.Points[index], edge.Points[index+1]
				} else {
					start, end = edge.Points[index+1], edge.Points[index]
				}
			}
			if start != nil && end != nil {
				out = append(out, layoutgraph.NewEdgeSegment(start, end, edge))
			}
		}
	}
	return out, nil
}

const (
	balancePortTouchTolerance = 0.5
	balancePortTouchBuffer    = balancePortTouchTolerance + 1e-6
)

// faceCornerMargin returns the corner setback for a face of length span,
// enforcing at least minMargin and at least SidePortMarginFraction of span
// (never exceeding half the face).
//
//go:noinline
func faceCornerMargin(span, minMargin float64) float64 {
	if span <= 0 {
		return 0
	}
	return min(max(minMargin, span*layoutgraph.SidePortMarginFraction), span/2)
}

// openBalanceSideBounds returns the integer-snapped open span along a node face
// [lo, hi]. Faces >= 160px use the exact middle [5%, 95%] span; smaller faces
// add up to half a standard arrowhead pitch (8px, capped at 20% per side so
// 25%/75% snap points remain open) to keep arrowheads off rounded corners.
func openBalanceSideBounds(lo, hi float64) (float64, float64) {
	span := hi - lo
	if span <= 0 {
		return lo, hi
	}
	margin := math.Min(math.Max(span*layoutgraph.SidePortMarginFraction, fanMarkerPitch/2), span*0.20)
	openLo, openHi := lo+margin, hi-margin
	cLo, fHi := math.Ceil(openLo), math.Floor(openHi)
	if cLo <= fHi {
		return cLo, fHi
	}
	return openLo, openHi
}

// The space available to a segment is measured at its centerline.
// When sliding a port past a neighboring cell, also keep the full
// width of the arrowhead clear for the length of its approach.
func balanceGridMarkerBounds(s *layoutgraph.EdgeSegment, x bool, span Range, lo, hi float64, sides []*geo.Segment, blocks []layoutgraph.RouteBounds, guard *routeWorkGuard) (float64, float64, error) {
	e := s.Owner()
	if !gridLaneEdge(e) || len(e.Points) < 2 {
		return lo, hi, nil
	}
	last := len(e.Points) - 1
	for _, i := range [...]int{0, last} {
		p := e.Points[i]
		if p != s.Start && p != s.End {
			continue
		}
		n, head, next := e.From, e.SourceArrowhead, e.Points[1]
		if i == last {
			n, head, next = e.To, e.TargetArrowhead, e.Points[last-1]
		}
		_, height := e.MarkerSize(head)
		r := height/2 + 2 // Include the cell border and rounding of the port.
		if height == 0 || span.start+r <= lo && span.end-r >= hi {
			continue
		}
		b := e.MarkerBounds(n, head, p, next)
		at := channelCoordinate(p, x)
		// The fixed cell sides are the first entries in the existing
		// obstacle index. Sweep only the part the marker can reach.
		if x {
			b.Left, b.Right = lo-r, hi+r
		} else {
			b.Top, b.Bottom = lo-r, hi+r
		}
		for j := 0; j < len(sides); j++ {
			if err := guard.step(); err != nil {
				return 0, 0, err
			}
			if j%gridBlockSize == 0 && j/gridBlockSize < len(blocks) && !gridBoundsMeet(b, blocks[j/gridBlockSize]) {
				j += gridBlockSize - 1
				continue
			}
			w := sides[j]
			if x {
				if w.Start.Y >= b.Bottom || w.End.Y <= b.Top {
					continue
				}
			} else if w.Start.X >= b.Right || w.End.X <= b.Left {
				continue
			}
			edge := channelCoordinate(w.Start, x)
			if edge <= at {
				lo = max(lo, edge+r)
			} else {
				hi = min(hi, edge-r)
			}
		}
	}
	return lo, hi, nil
}

// balancePortSideBounds returns the open-side clamping bounds along the balance
// axis for any port endpoint of es that slides along its owner node's face.
// Interior segments are free except for the turn immediately behind
// a grid arrowhead. Table rows and diamonds have fixed ports.
func balancePortSideBounds(es *layoutgraph.EdgeSegment, isHorizontal bool) (minBound, maxBound float64, bounded bool) {
	owner := es.Owner()
	if owner == nil || len(owner.Points) < 2 {
		return 0, 0, false
	}
	const tol = balancePortTouchTolerance
	minBound, maxBound = math.Inf(-1), math.Inf(1)
	apply := func(n *layoutgraph.Node, pt *geo.Point, isTableCol bool) {
		if n == nil || n.TopLeft == nil || isTableCol || n.IsDiamond() || (es.Start != pt && es.End != pt) {
			return
		}
		minX, maxX := n.TopLeft.X, n.TopLeft.X+n.Width
		minY, maxY := n.TopLeft.Y, n.TopLeft.Y+n.Height
		insideBox := pt.X > minX+tol && pt.X < maxX-tol && pt.Y > minY+tol && pt.Y < maxY-tol
		var lo, hi, curr float64
		if isHorizontal {
			if n.Width <= 0 {
				return
			}
			onHorizFace := math.Abs(pt.Y-minY) <= tol || math.Abs(pt.Y-maxY) <= tol
			if !onHorizFace && !insideBox {
				return
			}
			lo, hi, curr = minX, maxX, pt.X
		} else {
			if n.Height <= 0 {
				return
			}
			onVertFace := math.Abs(pt.X-minX) <= tol || math.Abs(pt.X-maxX) <= tol
			if !onVertFace && !insideBox {
				return
			}
			lo, hi, curr = minY, maxY, pt.Y
		}
		openLo, openHi := openBalanceSideBounds(lo, hi)
		rawLo, rawHi := layoutgraph.OpenSideRange(lo, hi)
		rectangular := n.Shape == nil || n.Shape.IsRectangular()
		if !rectangular {
			if curr < rawLo-1e-6 {
				openLo = math.Min(openLo, curr)
			}
			if curr > rawHi+1e-6 {
				openHi = math.Max(openHi, curr)
			}
		}
		minBound = math.Max(minBound, openLo)
		maxBound = math.Min(maxBound, openHi)
		bounded = true
	}
	p0, pLast := owner.Points[0], owner.Points[len(owner.Points)-1]
	apply(owner.From, p0, owner.FromTableColumnIndex != nil)
	apply(owner.To, pLast, owner.ToTableColumnIndex != nil)
	if len(owner.Points) > 2 && owner.From != nil && owner.To != nil && owner.From.GridCell && owner.To.GridCell {
		// Sliding the next segment toward a marker shortens the approach.
		// Measure from the box face because tracing a curved shape can
		// move its port outward. Preserve a previously tighter bound.
		limit := func(n *layoutgraph.Node, tip, bend *geo.Point, head layoutgraph.Arrowhead) {
			if n.TopLeft == nil || es.Start != bend && es.End != bend || es.Start == tip || es.End == tip {
				return
			}
			length, _ := owner.MarkerSize(head)
			if length == 0 || channelCoordinate(tip, !isHorizontal) != channelCoordinate(bend, !isHorizontal) {
				return
			}
			port, at := channelCoordinate(tip, isHorizontal), channelCoordinate(bend, isHorizontal)
			lo, hi := corridorSideRange(n, isHorizontal)
			if at > port {
				minBound = max(minBound, min(at, hi+length+1))
			} else if at < port {
				maxBound = min(maxBound, max(at, lo-length-1))
			} else {
				return
			}
			bounded = true
		}
		limit(owner.From, p0, owner.Points[1], owner.SourceArrowhead)
		limit(owner.To, pLast, owner.Points[len(owner.Points)-2], owner.TargetArrowhead)
	}
	return minBound, maxBound, bounded
}

// distributeWithinOpenBounds redistributes count slot groups inside [effLo, effHi]
// when evenlyDistributeGuarded over [minStart, minEnd] would place a port outside
// its node's open side span. For a single slot group, clamping rawVal directly
// onto [effLo, effHi] keeps maximal clearance from obstacle walls while staying
// inside the open side. For multiple slot groups, bounds clamped inward from the
// node's own corners may be occupied directly while obstacle bounds keep a gap.
func distributeWithinOpenBounds(minStart, minEnd, effLo, effHi float64, rawVals []float64, count int, guard *routeWorkGuard) ([]float64, error) {
	if count <= 0 || effLo > effHi {
		return []float64{}, guard.step()
	}
	if count == 1 && len(rawVals) == 1 {
		if err := guard.step(); err != nil {
			return nil, err
		}
		val := math.Max(effLo, math.Min(effHi, rawVals[0]))
		if (effLo <= minStart && val <= minStart) || (effHi >= minEnd && val >= minEnd) {
			return []float64{}, nil
		}
		return []float64{val}, nil
	}
	leftGap := 0
	if effLo <= minStart {
		leftGap = 1
	}
	rightGap := 0
	if effHi >= minEnd {
		rightGap = 1
	}
	denom := float64(count - 1 + leftGap + rightGap)
	if effHi-effLo < denom {
		return []float64{}, guard.step()
	}
	out := make([]float64, 0, count)
	for i := 0; i < count; i++ {
		if err := guard.step(); err != nil {
			return nil, err
		}
		val := math.Round(effLo + (effHi-effLo)*float64(i+leftGap)/denom)
		val = math.Max(effLo, math.Min(effHi, val))
		out = append(out, val)
	}
	return out, nil
}

type balanceBoundSegment struct {
	segment     *geo.Segment
	edgeSegment *layoutgraph.EdgeSegment
	balanceSegmentFlags
}

// These are apart because Go keeps only structs of up to four fields in registers.
type balanceSegmentFlags struct {
	startBlocked bool
	endBlocked   bool
	cellSide     bool // left or top side of a grid cell, from the cell's own corner
}

type balanceSegmentBounds struct {
	position     [2]geo.Point
	startBlocked bool
	endBlocked   bool
	floor, ceil  float64
}

func (bounds *balanceSegmentBounds) updateBound(target balanceBoundSegment, locked []balanceBoundSegment, known int, blocks []layoutgraph.RouteBounds, guard *routeWorkGuard) (float64, float64, error) {
	position := [2]geo.Point{*target.segment.Start, *target.segment.End}
	if bounds.position != position || bounds.startBlocked != target.startBlocked || bounds.endBlocked != target.endBlocked {
		known = 0
	}
	if known > 0 {
		blocks = nil
	}
	floor, ceil, err := balanceBoundSegmentBounds(target, locked[known:], segmentSpacingBuffer, blocks, guard)
	if err != nil {
		return 0, 0, err
	}
	if known > 0 {
		floor = max(floor, bounds.floor)
		ceil = min(ceil, bounds.ceil)
	}
	bounds.position = position
	bounds.startBlocked = target.startBlocked
	bounds.endBlocked = target.endBlocked
	bounds.floor, bounds.ceil = floor, ceil
	return floor, ceil, nil
}

// balanceSegmentEndBlocked reports whether the Start (-run) or End (+run) of
// an orthogonal edge segment is backed by its owner node's body. A solid node
// behind a port prevents the longitudinal spacing buffer from reaching through
// the node to collide with unrelated segments on the opposite side (for example,
// consecutive edges in a vertical chain of nodes shorter than segmentSpacingBuffer).
func balanceSegmentEndBlocked(es *layoutgraph.EdgeSegment, isHorizontal bool) (startBlocked, endBlocked bool) {
	owner := es.Owner()
	if owner == nil || len(owner.Points) < 2 {
		return false, false
	}
	const tol = balancePortTouchTolerance
	check := func(node *layoutgraph.Node, pt *geo.Point, checkStart bool) bool {
		if node == nil || node.TopLeft == nil {
			return false
		}
		minX, maxX := node.TopLeft.X, node.TopLeft.X+node.Width
		minY, maxY := node.TopLeft.Y, node.TopLeft.Y+node.Height
		insideBox := pt.X > minX+tol && pt.X < maxX-tol && pt.Y > minY+tol && pt.Y < maxY-tol
		if isHorizontal {
			// Vertical segment (Start.Y <= End.Y) balancing horizontally.
			if node.Height <= 2*tol {
				return false
			}
			inSpan := pt.X >= minX-tol && pt.X <= maxX+tol
			if checkStart {
				return insideBox || (inSpan && math.Abs(pt.Y-maxY) <= tol)
			}
			return insideBox || (inSpan && math.Abs(pt.Y-minY) <= tol)
		}
		// Horizontal segment (Start.X <= End.X) balancing vertically.
		if node.Width <= 2*tol {
			return false
		}
		inSpan := pt.Y >= minY-tol && pt.Y <= maxY+tol
		if checkStart {
			return insideBox || (inSpan && math.Abs(pt.X-maxX) <= tol)
		}
		return insideBox || (inSpan && math.Abs(pt.X-minX) <= tol)
	}
	p0, pLast := owner.Points[0], owner.Points[len(owner.Points)-1]
	if es.Start == p0 {
		startBlocked = check(owner.From, es.Start, true)
	} else if es.Start == pLast {
		startBlocked = check(owner.To, es.Start, true)
	}
	if es.End == p0 {
		endBlocked = check(owner.From, es.End, false)
	} else if es.End == pLast {
		endBlocked = check(owner.To, es.End, false)
	}
	return startBlocked, endBlocked
}

func makeBalanceBoundSegment(es *layoutgraph.EdgeSegment, isHorizontal bool) balanceBoundSegment {
	startBlocked, endBlocked := balanceSegmentEndBlocked(es, isHorizontal)
	return balanceBoundSegment{
		segment:             &es.Segment,
		edgeSegment:         es,
		balanceSegmentFlags: balanceSegmentFlags{startBlocked: startBlocked, endBlocked: endBlocked},
	}
}

func balanceBoundSegmentBounds(target balanceBoundSegment, segments []balanceBoundSegment, buffer float64, blocks []layoutgraph.RouteBounds, guard *routeWorkGuard) (float64, float64, error) {
	segment := *target.segment
	ceil := math.Inf(1)
	floor := math.Inf(-1)
	if segment.Start.X == segment.End.X && segment.Start.Y == segment.End.Y {
		return floor, ceil, guard.step()
	}
	isHorizontal := segment.Start.X == segment.End.X
	var owner *layoutgraph.Edge
	if target.edgeSegment != nil {
		owner = target.edgeSegment.Owner()
	}
	for i := 0; i < len(segments); i++ {
		if i%gridBlockSize == 0 && i/gridBlockSize < len(blocks) {
			if err := guard.step(); err != nil {
				return 0, 0, err
			}
			b := &blocks[i/gridBlockSize]
			if isHorizontal && (b.Bottom < segment.Start.Y-buffer || b.Top > segment.End.Y+buffer) ||
				!isHorizontal && (b.Right < segment.Start.X-buffer || b.Left > segment.End.X+buffer) {
				i += gridBlockSize - 1
				continue
			}
		}
		other := segments[i]

		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		otherSegment := other.segment
		startBuf := buffer
		if target.startBlocked || other.endBlocked {
			startBuf = balancePortTouchBuffer
		}
		endBuf := buffer
		if target.endBlocked || other.startBlocked {
			endBuf = balancePortTouchBuffer
		}
		// A wire along the left or top side of another cell belongs in the
		// gap before the cell, not between its two sides.
		before := other.cellSide && (owner == nil || owner.From.TopLeft != otherSegment.Start && owner.To.TopLeft != otherSegment.Start)
		if isHorizontal {
			if otherSegment.End.Y < segment.Start.Y-startBuf {
				continue
			}
			if otherSegment.Start.Y > segment.End.Y+endBuf {
				continue
			}
			if otherSegment.Start.X > segment.Start.X || before && otherSegment.Start.X == segment.Start.X {
				ceil = math.Min(ceil, otherSegment.Start.X)
			} else {
				floor = math.Max(floor, otherSegment.Start.X)
			}
		} else {
			if otherSegment.End.X < segment.Start.X-startBuf {
				continue
			}
			if otherSegment.Start.X > segment.End.X+endBuf {
				continue
			}
			if otherSegment.Start.Y > segment.Start.Y || before && otherSegment.Start.Y == segment.Start.Y {
				ceil = math.Min(ceil, otherSegment.Start.Y)
			} else {
				floor = math.Max(floor, otherSegment.Start.Y)
			}
		}
	}
	return floor, ceil, nil
}

func balanceSegmentsOverlap(a, b balanceBoundSegment, isHorizontal bool, buffer float64) bool {
	var aStart, aEnd, bStart, bEnd float64
	aStartBlocked, aEndBlocked := a.startBlocked, a.endBlocked
	bStartBlocked, bEndBlocked := b.startBlocked, b.endBlocked
	if isHorizontal {
		aStart, aEnd = a.segment.Start.Y, a.segment.End.Y
		bStart, bEnd = b.segment.Start.Y, b.segment.End.Y
	} else {
		aStart, aEnd = a.segment.Start.X, a.segment.End.X
		bStart, bEnd = b.segment.Start.X, b.segment.End.X
	}
	if aStart > aEnd {
		aStart, aEnd = aEnd, aStart
		aStartBlocked, aEndBlocked = aEndBlocked, aStartBlocked
	}
	if bStart > bEnd {
		bStart, bEnd = bEnd, bStart
		bStartBlocked, bEndBlocked = bEndBlocked, bStartBlocked
	}
	startBuf := buffer
	if startBuf > 0 && (aStartBlocked || bEndBlocked) {
		startBuf = balancePortTouchBuffer
	}
	if aStart-bEnd >= startBuf {
		return false
	}
	endBuf := buffer
	if endBuf > 0 && (aEndBlocked || bStartBlocked) {
		endBuf = balancePortTouchBuffer
	}
	if bStart-aEnd >= endBuf {
		return false
	}
	return true
}

// routeSegmentBounds is the cancellable equivalent of geo.Segment.GetBounds.
// Keep its comparisons byte-for-byte equivalent so successful layouts do not
// change while long locked-segment scans become interruptible.
func routeSegmentBounds(segment geo.Segment, segments []*geo.Segment, buffer float64, guard *routeWorkGuard) (float64, float64, error) {
	ceil := math.Inf(1)
	floor := math.Inf(-1)
	if segment.Start.X == segment.End.X && segment.Start.Y == segment.End.Y {
		return floor, ceil, guard.step()
	}
	isHorizontal := segment.Start.X == segment.End.X
	for _, otherSegment := range segments {
		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		if isHorizontal {
			if otherSegment.End.Y < segment.Start.Y-buffer {
				continue
			}
			if otherSegment.Start.Y > segment.End.Y+buffer {
				continue
			}
			if otherSegment.Start.X <= segment.Start.X {
				floor = math.Max(floor, otherSegment.Start.X)
			}
			if otherSegment.Start.X > segment.Start.X {
				ceil = math.Min(ceil, otherSegment.Start.X)
			}
		} else {
			if otherSegment.End.X < segment.Start.X-buffer {
				continue
			}
			if otherSegment.Start.X > segment.End.X+buffer {
				continue
			}
			if otherSegment.Start.Y <= segment.Start.Y {
				floor = math.Max(floor, otherSegment.Start.Y)
			}
			if otherSegment.Start.Y > segment.Start.Y {
				ceil = math.Min(ceil, otherSegment.Start.Y)
			}
		}
	}
	return floor, ceil, nil
}

func evenlyDistributeGuarded(floor, ceil float64, count int, guard *routeWorkGuard) ([]float64, error) {
	if count <= 0 || floor >= ceil {
		return []float64{}, guard.step()
	}
	increment := math.Floor((ceil - floor) / float64(count+1))
	if increment <= 0 {
		return []float64{}, guard.step()
	}
	out := make([]float64, 0, count)
	for index := 1; index <= count; index++ {
		if err := guard.step(); err != nil {
			return nil, err
		}
		out = append(out, floor+float64(index)*increment)
	}
	return out, nil
}

type balanceOrderStatus int

const (
	balanceOrderPreserved balanceOrderStatus = iota
	balanceOrderReversed
	balanceOrderContactChanged
)

// checkBalanceOrder checks a batch against parallel routes that
// belong to another movement range. Such routes are not locked yet when the
// narrowest range is balanced, but moving past one can drag an attached elbow
// across it. Sorting within each batch alone cannot preserve this ordering.
//
// Check every member, including partial shared trunks, before changing any
// coordinates. Rejecting the whole proposal preserves shared routes; the caller
// still locks the unchanged batch so balancing always makes progress.
func checkBalanceOrder(batch []*layoutgraph.EdgeSegment, batchSet map[*layoutgraph.EdgeSegment]bool, segments []*layoutgraph.EdgeSegment, proposed []float64, isHorizontal bool, guard *routeWorkGuard) (balanceOrderStatus, error) {
	moving := false
	for i, segment := range batch {
		if err := guard.step(); err != nil {
			return balanceOrderPreserved, err
		}
		old := segment.Start.Y
		if isHorizontal {
			old = segment.Start.X
		}
		if proposed[i] != old {
			moving = true
			break
		}
	}
	if !moving {
		return balanceOrderPreserved, nil
	}
	status := balanceOrderPreserved
	// Skip batch members before scanning proposals. A parallel bundle already
	// balanced together needs only a linear scan when no outside routes exist.
	for _, other := range segments {
		if err := guard.step(); err != nil {
			return balanceOrderPreserved, err
		}
		if batchSet[other] {
			continue
		}
		for i, segment := range batch {
			if err := guard.step(); err != nil {
				return balanceOrderPreserved, err
			}
			// Segments of one route may meet while eliminating an elbow.
			// Preserve ordering between distinct routes, not within a route.
			if segment.Owner() == other.Owner() {
				continue
			}
			old, position := segment.Start.Y, other.Start.Y
			start, end := segment.Start.X, segment.End.X
			otherStart, otherEnd := other.Start.X, other.End.X
			if isHorizontal {
				old, position = segment.Start.X, other.Start.X
				start, end = segment.Start.Y, segment.End.Y
				otherStart, otherEnd = other.Start.Y, other.End.Y
			}
			if proposed[i] == old {
				continue
			}
			// Closed intervals matter: an elbow at the end of either segment
			// moves with it, so touching intervals can also acquire a crossing.
			if math.Max(start, end) < math.Min(otherStart, otherEnd) || math.Max(otherStart, otherEnd) < math.Min(start, end) {
				continue
			}
			if old == position || proposed[i] == position {
				// Creating a shared coordinate or splitting one is not a
				// crossing improvement: crossing counts omit collinear contact.
				return balanceOrderContactChanged, nil
			}
			if (old < position) != (proposed[i] < position) {
				status = balanceOrderReversed
				// Keep checking: a later relation may prohibit fallback.
			}
		}
	}
	return status, nil
}

// balanceOrderSafeRange narrows [lo, hi] to the widest sub-range that keeps
// every member of batch strictly on its current side of all overlapping outside
// segments. When a wider-range unlocked route blocks balancing across the full
// node-bounded channel, balancing inside the narrowed range still pulls segments
// away from adjacent node walls without crossing or touching the outside route.
func balanceOrderSafeRange(
	batch []*layoutgraph.EdgeSegment,
	batchSet map[*layoutgraph.EdgeSegment]bool,
	segments []*layoutgraph.EdgeSegment,
	lo, hi float64,
	isHorizontal bool,
	guard *routeWorkGuard,
) (float64, float64, bool, error) {
	for _, other := range segments {
		if err := guard.step(); err != nil {
			return 0, 0, false, err
		}
		if batchSet[other] {
			continue
		}
		for _, segment := range batch {
			if err := guard.step(); err != nil {
				return 0, 0, false, err
			}
			if segment.Owner() == other.Owner() {
				continue
			}
			old, position := segment.Start.Y, other.Start.Y
			start, end := segment.Start.X, segment.End.X
			otherStart, otherEnd := other.Start.X, other.End.X
			if isHorizontal {
				old, position = segment.Start.X, other.Start.X
				start, end = segment.Start.Y, segment.End.Y
				otherStart, otherEnd = other.Start.Y, other.End.Y
			}
			if math.Max(start, end) < math.Min(otherStart, otherEnd) || math.Max(otherStart, otherEnd) < math.Min(start, end) {
				continue
			}
			if old == position {
				return 0, 0, false, nil
			}
			if position < old {
				lo = math.Max(lo, position)
			} else {
				hi = math.Min(hi, position)
			}
		}
	}
	if lo >= hi {
		return 0, 0, false, nil
	}
	return lo, hi, true, nil
}

// balanceSegmentsCanShareTrack reports whether two parallel segments belonging
// to different edges may legitimately occupy the same coordinate when their
// run spans overlap. Clusters and ordinary graph connections can have
// shared trunks. Automatic links in a grid should stay distinguishable
// all the way to the cell, even when they have a common endpoint.
func balanceSegmentsCanShareTrack(a, b *layoutgraph.EdgeSegment) bool {
	ea, eb := a.Owner(), b.Owner()
	if ea == nil || eb == nil || ea == eb {
		return true
	}
	if ea.From == eb.From || ea.To == eb.To || ea.From == eb.To || ea.To == eb.From {
		return !gridLaneEdge(ea) || !gridLaneEdge(eb)
	}
	if ea.From != nil && ea.From.Cluster != nil &&
		((eb.From != nil && ea.From.Cluster == eb.From.Cluster) || (eb.To != nil && ea.From.Cluster == eb.To.Cluster)) {
		return true
	}
	if ea.To != nil && ea.To.Cluster != nil &&
		((eb.From != nil && ea.To.Cluster == eb.From.Cluster) || (eb.To != nil && ea.To.Cluster == eb.To.Cluster)) {
		return true
	}
	return false
}

// balanceParallelSpanOverlap returns the overlap length along the run axis of
// two parallel segments (Y when moving horizontally, X when moving vertically).
func balanceParallelSpanOverlap(a, b *layoutgraph.EdgeSegment, isHorizontal bool) float64 {
	var aLo, aHi, bLo, bHi float64
	if isHorizontal {
		aLo, aHi = math.Min(a.Start.Y, a.End.Y), math.Max(a.Start.Y, a.End.Y)
		bLo, bHi = math.Min(b.Start.Y, b.End.Y), math.Max(b.Start.Y, b.End.Y)
	} else {
		aLo, aHi = math.Min(a.Start.X, a.End.X), math.Max(a.Start.X, a.End.X)
		bLo, bHi = math.Min(b.Start.X, b.End.X), math.Max(b.Start.X, b.End.X)
	}
	return math.Max(0, math.Min(aHi, bHi)-math.Max(aLo, bLo))
}

// balanceSegmentElbowDir reports whether adjacent perpendicular legs attached
// to seg pull toward smaller coordinates (-1), larger coordinates (+1), or
// neither/both (0). Used to order separated collinear segments so opposite-side
// turns avoid introducing crossings.
func balanceSegmentElbowDir(seg *layoutgraph.EdgeSegment, isHorizontal bool) int {
	owner := seg.Owner()
	if owner == nil || len(owner.Points) < 3 {
		return 0
	}
	coord := func(p *geo.Point) float64 {
		if isHorizontal {
			return p.X
		}
		return p.Y
	}
	segCoord := coord(seg.Start)
	dir := 0
	for i := 0; i < len(owner.Points)-1; i++ {
		a, b := owner.Points[i], owner.Points[i+1]
		if (a == seg.Start && b == seg.End) || (a == seg.End && b == seg.Start) {
			if i > 0 {
				if d := coord(owner.Points[i-1]) - segCoord; d < -1e-6 {
					dir--
				} else if d > 1e-6 {
					dir++
				}
			}
			if i+2 < len(owner.Points) {
				if d := coord(owner.Points[i+2]) - segCoord; d < -1e-6 {
					dir--
				} else if d > 1e-6 {
					dir++
				}
			}
			break
		}
	}
	switch {
	case dir < 0:
		return -1
	case dir > 0:
		return 1
	default:
		return 0
	}
}

// splitUnrelatedCollinearRun partitions indices [runStart, runEnd) of batch
// (all occupying the same coordinate) into slot groups so no single slot group
// holds two overlapping segments that require separate tracks. Other
// runs keep their original slot.
func splitUnrelatedCollinearRun(batch []*layoutgraph.EdgeSegment, runStart, runEnd int, isHorizontal bool, guard *routeWorkGuard) ([][]int, bool, error) {
	if runEnd-runStart <= 1 {
		return [][]int{{runStart}}, false, nil
	}
	hasConflict := false
	for i := runStart; i < runEnd && !hasConflict; i++ {
		for j := i + 1; j < runEnd; j++ {
			if err := guard.step(); err != nil {
				return nil, false, err
			}
			if !balanceSegmentsCanShareTrack(batch[i], batch[j]) &&
				balanceParallelSpanOverlap(batch[i], batch[j], isHorizontal) > 1e-6 {
				hasConflict = true
				break
			}
		}
	}
	if !hasConflict {
		group := make([]int, 0, runEnd-runStart)
		for i := runStart; i < runEnd; i++ {
			group = append(group, i)
		}
		return [][]int{group}, false, nil
	}
	// Order the conflicting run by elbow pull direction first so segments
	// turning toward smaller coordinates take earlier slots and segments
	// turning toward larger coordinates take later slots.
	grid := true
	ordered := make([]int, 0, runEnd-runStart)
	for i := runStart; i < runEnd; i++ {
		ordered = append(ordered, i)
		grid = grid && gridLaneEdge(batch[i].Owner())
	}
	if err := stableSortRouteValues(ordered, func(a, b int) bool {
		x, y := batch[a], batch[b]
		dx, dy := balanceSegmentElbowDir(x, isHorizontal), balanceSegmentElbowDir(y, isHorizontal)
		if !grid || dx != dy || dx == 0 {
			return dx < dy
		}
		// For turns in the same direction put the shorter run on the inside.
		// A returning path also needs the inside lane when both lengths tie.
		lx, backX := gridLaneReach(x, isHorizontal)
		ly, backY := gridLaneReach(y, isHorizontal)
		if lx == ly {
			return backX != backY && backX == (dx < 0)
		}
		return (lx < ly) == (dx < 0)
	}, guard); err != nil {
		return nil, false, err
	}
	var groups [][]int
	for _, idx := range ordered {
		placed := false
		for gi, grp := range groups {
			conflict := false
			for _, member := range grp {
				if err := guard.step(); err != nil {
					return nil, false, err
				}
				if !balanceSegmentsCanShareTrack(batch[idx], batch[member]) &&
					balanceParallelSpanOverlap(batch[idx], batch[member], isHorizontal) > 1e-6 {
					conflict = true
					break
				}
			}
			if !conflict {
				groups[gi] = append(groups[gi], idx)
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, []int{idx})
		}
	}
	return groups, true, nil
}
