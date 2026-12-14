package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func estimateRouteCostGuarded(edges layoutgraph.Edges, edge *layoutgraph.Edge, crossingCost float64, guard workBudget) (float64, error) {
	geoCost, crossingPenalty, err := estimateRouteCostBreakdownGuarded(edges, edge, crossingCost, guard)
	if err != nil {
		return 0, err
	}
	return geoCost + crossingPenalty, nil
}

func estimateRouteCostBreakdownGuarded(edges layoutgraph.Edges, edge *layoutgraph.Edge, crossingCost float64, guard workBudget) (float64, float64, error) {
	length := 0.0
	for index := 0; index < len(edge.Points)-1; index++ {
		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		length += geo.EuclideanDistance(
			edge.Points[index].X,
			edge.Points[index].Y,
			edge.Points[index+1].X,
			edge.Points[index+1].Y,
		)
	}
	geoCost := length * math.Pow(turnPenalty, float64(len(edge.Points)-2))

	var crossingCount int64
	for _, otherEdge := range edges {
		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		if otherEdge == nil || otherEdge == edge || otherEdge.IsInvisible {
			continue
		}
		for edgeSegment := 0; edgeSegment < len(edge.Points)-1; edgeSegment++ {
			for otherSegment := 0; otherSegment < len(otherEdge.Points)-1; otherSegment++ {
				if err := guard.step(); err != nil {
					return 0, 0, err
				}
				if isNonSharedCrossing(edge, otherEdge, edgeSegment, otherSegment) {
					crossingCount++
				}
			}
		}
	}
	return geoCost, crossingCost * float64(crossingCount), nil
}

// routeAncestors collects the nodes skipped when checking a wire. Deep
// hierarchies use the original per-node ancestry walk on overflow.
func routeAncestors(edge *layoutgraph.Edge, skipBuf *[16]*layoutgraph.Node) (skipLen int, skipOverflow bool) {
	addAncestors := func(start *layoutgraph.Node) {
		for cur := start; cur != nil; {
			for i := 0; i < skipLen; i++ {
				if skipBuf[i] == cur {
					return
				}
			}
			if skipLen == len(skipBuf) {
				skipOverflow = true
				return
			}
			skipBuf[skipLen] = cur
			skipLen++
			if cur.Container != nil {
				cur = cur.Container
			} else if cur.Cluster != nil {
				cur = cur.Cluster.Vessel
			} else if cur.Sequence != nil {
				cur = cur.Sequence.Vessel
			} else {
				return
			}
		}
	}
	addAncestors(edge.From)
	addAncestors(edge.To)
	return skipLen, skipOverflow
}

func routeIntersectsNodeGuarded(nodes layoutgraph.Nodes, edge *layoutgraph.Edge, guard workBudget) (bool, error) {
	var skipBuf [16]*layoutgraph.Node
	skipLen, skipOverflow := routeAncestors(edge, &skipBuf)

	if searchGuard, ok := guard.(*routeSearchWorkGuard); ok {
		workFastLimit := searchGuard.fastLimit()
		pts := edge.Points
		if len(pts) == 2 && pts[0] != nil && pts[1] != nil && !skipOverflow {
			x1, y1 := pts[0].X, pts[0].Y
			x2, y2 := pts[1].X, pts[1].Y
			if skipLen == 2 {
				s0, s1 := skipBuf[0], skipBuf[1]
				for _, otherNode := range nodes {
					if searchGuard.used < workFastLimit {
						searchGuard.used++
					} else {
						if err := searchGuard.step(); err != nil {
							return false, err
						}
						workFastLimit = searchGuard.fastLimit()
					}
					if otherNode.IsInvisible || otherNode == s0 || otherNode == s1 {
						continue
					}
					if searchGuard.used < workFastLimit {
						searchGuard.used++
					} else {
						if err := searchGuard.step(); err != nil {
							return false, err
						}
						workFastLimit = searchGuard.fastLimit()
					}
					if otherNode.PassesThroughCoords(x1, y1, x2, y2) {
						return true, nil
					}
				}
				return false, nil
			}
			skip := skipBuf[:skipLen]
			for _, otherNode := range nodes {
				if searchGuard.used < workFastLimit {
					searchGuard.used++
				} else {
					if err := searchGuard.step(); err != nil {
						return false, err
					}
					workFastLimit = searchGuard.fastLimit()
				}
				if otherNode.IsInvisible {
					continue
				}
				isAnc := false
				for _, s := range skip {
					if otherNode == s {
						isAnc = true
						break
					}
				}
				if isAnc {
					continue
				}
				if searchGuard.used < workFastLimit {
					searchGuard.used++
				} else {
					if err := searchGuard.step(); err != nil {
						return false, err
					}
					workFastLimit = searchGuard.fastLimit()
				}
				if otherNode.PassesThroughCoords(x1, y1, x2, y2) {
					return true, nil
				}
			}
			return false, nil
		}
		for _, otherNode := range nodes {
			if searchGuard.used < workFastLimit {
				searchGuard.used++
			} else {
				if err := searchGuard.step(); err != nil {
					return false, err
				}
				workFastLimit = searchGuard.fastLimit()
			}
			if otherNode.IsInvisible {
				continue
			}
			if skipOverflow {
				if edge.From.IsDescendantOf(otherNode) || edge.To.IsDescendantOf(otherNode) {
					continue
				}
			} else {
				isAnc := false
				for i := 0; i < skipLen; i++ {
					if otherNode == skipBuf[i] {
						isAnc = true
						break
					}
				}
				if isAnc {
					continue
				}
			}
			for index := 0; index < len(pts)-1; index++ {
				if searchGuard.used < workFastLimit {
					searchGuard.used++
				} else {
					if err := searchGuard.step(); err != nil {
						return false, err
					}
					workFastLimit = searchGuard.fastLimit()
				}
				if otherNode.PassesThrough(pts[index], pts[index+1]) {
					return true, nil
				}
			}
		}
		return false, nil
	}

	for _, otherNode := range nodes {
		if err := guard.step(); err != nil {
			return false, err
		}
		if otherNode.IsInvisible || edge.From.IsDescendantOf(otherNode) || edge.To.IsDescendantOf(otherNode) {
			continue
		}
		for index := 0; index < len(edge.Points)-1; index++ {
			if err := guard.step(); err != nil {
				return false, err
			}
			if otherNode.PassesThrough(edge.Points[index], edge.Points[index+1]) {
				return true, nil
			}
		}
	}
	return false, nil
}
