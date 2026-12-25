package routing

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// simplifyEdgeRoutes post-processes edge routes to remove unnecessary bending caused by the constraint that routes have to go through OVG nodes
// It identifies unnecessary bends in routes and eliminates them when possible.
func SimplifyEdgeRoutes(ctx context.Context, g *layoutgraph.Graph) error {
	return simplifyEdgeRoutesWithLimit(ctx, g, maxRouteStageWorkUnits)
}

func simplifyEdgeRoutesWithLimit(ctx context.Context, g *layoutgraph.Graph, workLimit uint64) error {
	return runAtomicRouteStage(ctx, "SimplifyEdgeRoutes", g, nil, workLimit, func(guard *routeWorkGuard) error {
		for _, edge := range g.Edges {
			if err := guard.step(); err != nil {
				return err
			}
			for changed := true; changed; {
				newPoints, err := simplifyPoints(g, edge, guard)
				if err != nil {
					return err
				}
				changed = len(newPoints) < len(edge.Points)
				if changed {
					edge.Points = newPoints
				}
			}
		}
		return nil
	})
}

func simplifyPoints(g *layoutgraph.Graph, edge *layoutgraph.Edge, guard *routeWorkGuard) ([]*geo.Point, error) {
	points := edge.Points

	if len(points) < 5 {
		return points, guard.step()
	}

	if !edge.IsLoop() && !edge.IsCurve {
		unlooped, changed, err := unloopSelfCrossingOrthogonal(edge, points, guard)
		if err != nil {
			return nil, err
		}
		if changed {
			return unlooped, nil
		}
	}

	// Make a copy of the points to avoid modifying the original
	result := []*geo.Point{points[0]}
	i := 0
	simplified := false

	/*
			We want to find these and just simplify to L-shape
			 //                 ▲
		   //                 │
		   //                 │
		   //                 │
		   // ────────┐       │
		   //         │       │
		   //         │       │
		   //         │       │
		   //         └───────┘
	*/
	for i < len(points)-4 {
		if err := guard.step(); err != nil {
			return nil, err
		}
		p1 := points[i]
		p2 := points[i+1]
		p3 := points[i+2]
		p4 := points[i+3]
		p5 := points[i+4]

		vec1X, vec1Y := p2.X-p1.X, p2.Y-p1.Y // p1→p2
		vec2X, vec2Y := p3.X-p2.X, p3.Y-p2.Y // p2→p3
		vec3X, vec3Y := p4.X-p3.X, p4.Y-p3.Y // p3→p4
		vec4X, vec4Y := p5.X-p4.X, p5.Y-p4.Y // p4→p5

		isHorizontal1 := isHorizontalSegment(p1, p2)
		isVertical1 := isVerticalSegment(p1, p2)
		isHorizontal2 := isHorizontalSegment(p2, p3)
		isVertical2 := isVerticalSegment(p2, p3)
		isHorizontal3 := isHorizontalSegment(p3, p4)
		isVertical3 := isVerticalSegment(p3, p4)
		isHorizontal4 := isHorizontalSegment(p4, p5)
		isVertical4 := isVerticalSegment(p4, p5)

		// Pattern detection for 4-segment hook detours that can collapse to an L-turn:
		// Forward orientation:
		//   1. p1→p2 and p3→p4 are parallel in the same direction
		//   2. p2→p3 and p4→p5 are parallel in opposite directions
		isOppositeVerticals24 := isVertical2 && isVertical4 &&
			((vec2Y > 0 && vec4Y < 0) || (vec2Y < 0 && vec4Y > 0))
		isSameHorizontals13 := isHorizontal1 && isHorizontal3 &&
			((vec1X > 0 && vec3X > 0) || (vec1X < 0 && vec3X < 0))

		isOppositeHorizontals24 := isHorizontal2 && isHorizontal4 &&
			((vec2X > 0 && vec4X < 0) || (vec2X < 0 && vec4X > 0))
		isSameVerticals13 := isVertical1 && isVertical3 &&
			((vec1Y > 0 && vec3Y > 0) || (vec1Y < 0 && vec3Y < 0))

		// Reverse orientation (exact mirror when traversing the same route backward):
		//   1. p1→p2 and p3→p4 are parallel in opposite directions
		//   2. p2→p3 and p4→p5 are parallel in the same direction
		isOppositeVerticals13 := isVertical1 && isVertical3 &&
			((vec1Y > 0 && vec3Y < 0) || (vec1Y < 0 && vec3Y > 0))
		isSameHorizontals24 := isHorizontal2 && isHorizontal4 &&
			((vec2X > 0 && vec4X > 0) || (vec2X < 0 && vec4X < 0))

		isOppositeHorizontals13 := isHorizontal1 && isHorizontal3 &&
			((vec1X > 0 && vec3X < 0) || (vec1X < 0 && vec3X > 0))
		isSameVerticals24 := isVertical2 && isVertical4 &&
			((vec2Y > 0 && vec4Y > 0) || (vec2Y < 0 && vec4Y < 0))

		patternFound := (isOppositeVerticals24 && isSameHorizontals13) ||
			(isOppositeHorizontals24 && isSameVerticals13) ||
			(isOppositeVerticals13 && isSameHorizontals24) ||
			(isOppositeHorizontals13 && isSameVerticals24)

		var intersection *geo.Point
		hasObstruction := false

		if patternFound {
			// Find the intersection point between the first segment (p1→p2) and fourth segment (p4→p5)
			intersection = findIntersectionPoint(p1, p2, p4, p5)

			// Both emitted legs must be legal. Checking only the extension of
			// the first leg misses obstacles crossed by the second leg, and can
			// even reverse the approach into a fixed row port.
			hasObstruction = intersection == nil
			if intersection != nil {
				if i == 0 && edge.From.ContainsPoint(p1, 1) && !sameRouteDirection(p1, p2, p1, intersection) {
					hasObstruction = true
				}
				if i+4 == len(points)-1 && edge.To.ContainsPoint(p5, 1) && !sameRouteDirection(p4, p5, intersection, p5) {
					hasObstruction = true
				}
				collapsedToP1 := *intersection == *p1
				collapsedToP5 := *intersection == *p5
				firstNext := intersection
				if collapsedToP1 {
					firstNext = p5
				}
				lastPrev := intersection
				if collapsedToP5 {
					lastPrev = p1
				}
				if edge.HasTableColumn() && (i == 0 && crampsRowEnd(p1, p2, firstNext) || i+4 == len(points)-1 && crampsRowEnd(p5, p4, lastPrev)) {
					hasObstruction = true
				}
				if i > 0 && oppositeRouteDirection(result[len(result)-2], p1, p1, firstNext) {
					hasObstruction = true
				}
				if i+4 < len(points)-1 && oppositeRouteDirection(lastPrev, p5, p5, points[i+5]) {
					hasObstruction = true
				}

				var legs [][2]*geo.Point
				if collapsedToP1 || collapsedToP5 {
					if *p1 == *p5 {
						hasObstruction = true
					} else {
						legs = [][2]*geo.Point{{p1, p5}}
					}
				} else {
					legs = [][2]*geo.Point{{p1, intersection}, {intersection, p5}}
				}

				for legIdx, leg := range legs {
					if hasObstruction {
						break
					}
					blocked, err := lineIntersectsUnrelatedNode(g, edge, leg[0], leg[1], guard)
					if err != nil {
						return nil, err
					}
					hasObstruction = hasObstruction || blocked
					blocked, err = lineIntersectsOtherEdges(g, edge, leg[0], leg[1], guard)
					if err != nil {
						return nil, err
					}
					hasObstruction = hasObstruction || blocked
					if !hasObstruction {
						for j := 0; j < len(points)-1; j++ {
							if err := guard.step(); err != nil {
								return nil, err
							}
							// Skip the replaced window [i, i+4] and the single
							// neighbor segment legitimately sharing leg's endpoint.
							if j >= i && j < i+4 {
								continue
							}
							if j == i-1 && (len(legs) == 1 || legIdx == 0) {
								continue
							}
							if j == i+4 && (len(legs) == 1 || legIdx == 1) {
								continue
							}
							if intersects(leg[0], leg[1], points[j], points[j+1]) {
								hasObstruction = true
								break
							}
						}
					}
				}
			}
		}

		canBeSimplified := patternFound && !hasObstruction

		if canBeSimplified {
			// For a simplified route, we want: p1 → intersection → p5, omitting
			// intersection when it coincides with p1 or p5 (and dropping any
			// newly collinear join point).
			if *intersection == *p1 {
				if len(result) >= 2 && sameRouteDirection(result[len(result)-2], p1, p1, p5) {
					result = result[:len(result)-1]
				}
				result = append(result, p5)
			} else if *intersection == *p5 {
				result = append(result, p5)
			} else {
				result = append(result, intersection, p5)
			}

			i += 4
			simplified = true

			// Assume 1 simplification per edge
			break
		} else {
			// If no pattern detected or it can't be simplified, keep the current point and move to the next
			result = append(result, p2)
			i++
		}
	}

	// Add remaining points, making sure we don't go out of bounds
	remainingStart := i + 1
	if remainingStart < len(points) {
		for j := remainingStart; j < len(points); j++ {
			if err := guard.step(); err != nil {
				return nil, err
			}
			// Drop a redundant collinear vertex created when a collapsed hook
			// landed on p5 and continues straight into points[i+5].
			if simplified && j == remainingStart && len(result) >= 2 &&
				sameRouteDirection(result[len(result)-2], result[len(result)-1], result[len(result)-1], points[j]) {
				result[len(result)-1] = points[j]
				continue
			}
			result = append(result, points[j])
		}
	}

	return result, nil
}

// crampsRowEnd reports whether moving the first turn of a connection to a table
// row brings it too close to the table.
func crampsRowEnd(end, turn, moved *geo.Point) bool {
	room := math.Abs(moved.X-end.X) + math.Abs(moved.Y-end.Y)
	return room < tableLaneRoom && room < math.Abs(turn.X-end.X)+math.Abs(turn.Y-end.Y)
}

// unloopSelfCrossingOrthogonal removes self-crossing orthogonal loops by
// cutting directly through the intersection of two non-adjacent perpendicular
// segments. Both emitted legs are strict sub-segments of the existing route and
// therefore cannot introduce new node obstructions or edge crossings.
func unloopSelfCrossingOrthogonal(edge *layoutgraph.Edge, points []*geo.Point, guard *routeWorkGuard) ([]*geo.Point, bool, error) {
	for i := 0; i < len(points)-4; i++ {
		if err := guard.step(); err != nil {
			return nil, false, err
		}
		p1, p2 := points[i], points[i+1]
		if *p1 == *p2 || (!isHorizontalSegment(p1, p2) && !isVerticalSegment(p1, p2)) {
			continue
		}
		for j := i + 3; j < len(points)-1; j++ {
			if err := guard.step(); err != nil {
				return nil, false, err
			}
			p3, p4 := points[j], points[j+1]
			if *p3 == *p4 {
				continue
			}
			ix := findIntersectionPoint(p1, p2, p3, p4)
			if ix == nil {
				continue
			}
			if !pointOnOrthogonalSegment(ix, p1, p2) || !pointOnOrthogonalSegment(ix, p3, p4) {
				continue
			}
			// Preserve port departure/approach when collapsing touches an endpoint.
			if i == 0 && edge.From != nil && edge.From.TopLeft != nil && edge.From.ContainsPoint(p1, 1) {
				if *ix == *p1 {
					continue
				}
				if !sameRouteDirection(p1, p2, p1, ix) {
					continue
				}
			}
			if j == len(points)-2 && edge.To != nil && edge.To.TopLeft != nil && edge.To.ContainsPoint(p4, 1) {
				if *ix == *p4 {
					continue
				}
				if !sameRouteDirection(p3, p4, ix, p4) {
					continue
				}
			}
			// Validate splice-boundary backtracking in O(1) before allocating so
			// rejected cuts never do O(P) work and untouched tail segments cannot
			// interfere with unlooping an earlier self-crossing.
			if i > 0 && *ix != *p1 && oppositeRouteDirection(points[i-1], p1, p1, ix) {
				continue
			}
			nextIdx := j + 1
			for nextIdx < len(points) && *points[nextIdx] == *ix {
				if err := guard.step(); err != nil {
					return nil, false, err
				}
				nextIdx++
			}
			var inPrev *geo.Point
			if *ix != *p1 {
				inPrev = p1
			} else if i > 0 {
				inPrev = points[i-1]
			}
			if inPrev != nil && nextIdx < len(points) && oppositeRouteDirection(inPrev, ix, ix, points[nextIdx]) {
				continue
			}

			// Accepted cut: charge the splice build once and construct out.
			if err := guard.add(uint64(i + 1 + (len(points) - nextIdx))); err != nil {
				return nil, false, err
			}
			out := make([]*geo.Point, 0, i+2+(len(points)-nextIdx))
			out = append(out, points[:i+1]...)
			if *ix != *out[len(out)-1] {
				if len(out) >= 2 && sameRouteDirection(out[len(out)-2], out[len(out)-1], out[len(out)-1], ix) {
					out[len(out)-1] = ix
				} else {
					out = append(out, ix)
				}
			}
			if nextIdx < len(points) {
				firstTail := points[nextIdx]
				if len(out) >= 2 && sameRouteDirection(out[len(out)-2], out[len(out)-1], out[len(out)-1], firstTail) {
					out[len(out)-1] = firstTail
				} else {
					out = append(out, firstTail)
				}
				out = append(out, points[nextIdx+1:]...)
			}
			if len(out) >= 2 && len(out) < len(points) {
				return out, true, nil
			}
		}
	}
	return points, false, nil
}

func pointOnOrthogonalSegment(p, a, b *geo.Point) bool {
	if p == nil || a == nil || b == nil {
		return false
	}
	if a.Y == b.Y {
		minX, maxX := a.X, b.X
		if minX > maxX {
			minX, maxX = maxX, minX
		}
		return p.Y == a.Y && p.X >= minX && p.X <= maxX
	}
	if a.X == b.X {
		minY, maxY := a.Y, b.Y
		if minY > maxY {
			minY, maxY = maxY, minY
		}
		return p.X == a.X && p.Y >= minY && p.Y <= maxY
	}
	return false
}

// findIntersectionPoint calculates the intersection point of the lines p1→p2 and p3→p4
// This is used to find the intersection point between segments
func findIntersectionPoint(p1, p2, p3, p4 *geo.Point) *geo.Point {
	if isHorizontalSegment(p1, p2) && isVerticalSegment(p3, p4) {
		return &geo.Point{
			X: p4.X,
			Y: p1.Y,
		}
	} else if isVerticalSegment(p1, p2) && isHorizontalSegment(p3, p4) {
		return &geo.Point{
			X: p1.X,
			Y: p4.Y,
		}
	}

	return nil
}

func isHorizontalSegment(p1, p2 *geo.Point) bool {
	return p1.Y == p2.Y
}

func isVerticalSegment(p1, p2 *geo.Point) bool {
	return p1.X == p2.X
}

// sameRouteDirection preserves the signed departure/approach direction, not
// merely the axis. A zero-length replacement cannot preserve a port approach.
func sameRouteDirection(a, b, c, d *geo.Point) bool {
	return (b.X-a.X)*(d.X-c.X)+(b.Y-a.Y)*(d.Y-c.Y) > 0 &&
		(b.X-a.X)*(d.Y-c.Y) == (b.Y-a.Y)*(d.X-c.X)
}

func oppositeRouteDirection(a, b, c, d *geo.Point) bool {
	return (b.X-a.X)*(d.X-c.X)+(b.Y-a.Y)*(d.Y-c.Y) < 0 &&
		(b.X-a.X)*(d.Y-c.Y) == (b.Y-a.Y)*(d.X-c.X)
}

// lineIntersectsUnrelatedNode checks every obstacle's open interior. Contact at
// an endpoint is legal; entering the endpoint's node from its far side is not.
// Ancestor containers are allowed because their descendants route inside them.
func lineIntersectsUnrelatedNode(g *layoutgraph.Graph, edge *layoutgraph.Edge, p1, p2 *geo.Point, guard *routeWorkGuard) (bool, error) {
	for _, node := range g.Nodes {
		if err := guard.step(); err != nil {
			return false, err
		}
		if node.TopLeft == nil || node.Width <= 0 || node.Height <= 0 {
			continue
		}
		if node != edge.From && node != edge.To &&
			(node.IsInvisible || edge.From.IsDescendantOf(node) || edge.To.IsDescendantOf(node)) {
			continue
		}
		if orthogonalSegmentEntersNode(node, p1, p2) {
			return true, nil
		}
	}
	return false, nil
}

func orthogonalSegmentEntersNode(node *layoutgraph.Node, a, b *geo.Point) bool {
	const epsilon = 1e-6
	left, right := node.TopLeft.X+epsilon, node.TopLeft.X+node.Width-epsilon
	top, bottom := node.TopLeft.Y+epsilon, node.TopLeft.Y+node.Height-epsilon
	if a.Y == b.Y {
		return top < a.Y && a.Y < bottom && min(a.X, b.X) < right && max(a.X, b.X) > left
	}
	if a.X == b.X {
		return left < a.X && a.X < right && min(a.Y, b.Y) < bottom && max(a.Y, b.Y) > top
	}
	return true
}

// lineIntersectsOtherEdges checks if the line from p1 to p2 intersects with any
// other edges in the graph (excluding the edge being simplified)
func lineIntersectsOtherEdges(g *layoutgraph.Graph, currentEdge *layoutgraph.Edge, p1, p2 *geo.Point, guard *routeWorkGuard) (bool, error) {
	for _, edge := range g.Edges {
		if err := guard.step(); err != nil {
			return false, err
		}
		if edge == currentEdge {
			continue
		}

		if len(edge.Points) < 2 {
			continue
		}

		for i := 0; i < len(edge.Points)-1; i++ {
			if err := guard.step(); err != nil {
				return false, err
			}
			if intersects(p1, p2, edge.Points[i], edge.Points[i+1]) {
				return true, nil
			}
		}
	}

	return false, nil
}
