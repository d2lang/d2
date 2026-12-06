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
		previous := points[index-1]
		current := points[index]
		if previous.X != current.X || previous.Y != current.Y {
			result = append(result, current)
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

type balanceBoundSegment struct {
	segment      *geo.Segment
	edgeSegment  *layoutgraph.EdgeSegment
	startBlocked bool
	endBlocked   bool
}

type balanceSegmentBounds struct {
	position     [2]geo.Point
	startBlocked bool
	endBlocked   bool
	floor, ceil  float64
}

func (bounds *balanceSegmentBounds) updateBound(target balanceBoundSegment, locked []balanceBoundSegment, known int, guard *routeWorkGuard) (float64, float64, error) {
	position := [2]geo.Point{*target.segment.Start, *target.segment.End}
	if bounds.position != position || bounds.startBlocked != target.startBlocked || bounds.endBlocked != target.endBlocked {
		known = 0
	}
	floor, ceil, err := balanceBoundSegmentBounds(target, locked[known:], segmentSpacingBuffer, guard)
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
		segment:      &es.Segment,
		edgeSegment:  es,
		startBlocked: startBlocked,
		endBlocked:   endBlocked,
	}
}

func balanceBoundSegmentBounds(target balanceBoundSegment, segments []balanceBoundSegment, buffer float64, guard *routeWorkGuard) (float64, float64, error) {
	segment := *target.segment
	ceil := math.Inf(1)
	floor := math.Inf(-1)
	if segment.Start.X == segment.End.X && segment.Start.Y == segment.End.Y {
		return floor, ceil, guard.step()
	}
	isHorizontal := segment.Start.X == segment.End.X
	for _, other := range segments {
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
		if isHorizontal {
			if otherSegment.End.Y < segment.Start.Y-startBuf {
				continue
			}
			if otherSegment.Start.Y > segment.End.Y+endBuf {
				continue
			}
			if otherSegment.Start.X <= segment.Start.X {
				floor = math.Max(floor, otherSegment.Start.X)
			}
			if otherSegment.Start.X > segment.Start.X {
				ceil = math.Min(ceil, otherSegment.Start.X)
			}
		} else {
			if otherSegment.End.X < segment.Start.X-startBuf {
				continue
			}
			if otherSegment.Start.X > segment.End.X+endBuf {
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
