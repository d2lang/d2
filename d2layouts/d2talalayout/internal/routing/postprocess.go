package routing

import (
	"context"
	"fmt"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func BalanceEdgeSegments(ctx context.Context, g *layoutgraph.Graph) error {
	return balanceEdgeSegmentsWithLimit(ctx, g, maxRouteStageWorkUnits)
}

func balanceEdgeSegmentsWithLimit(ctx context.Context, g *layoutgraph.Graph, workLimit uint64) error {
	return runAtomicRouteStage(ctx, "BalanceEdgeSegments", g, nil, workLimit, func(guard *routeWorkGuard) error {
		return balanceEdgeSegmentsGuarded(g, guard)
	})
}

func balanceEdgeSegmentsGuarded(g *layoutgraph.Graph, guard *routeWorkGuard) error {
	// Special nodes get special routing, don't mess with them
	specialEdges := make([]*layoutgraph.Edge, 0)
	regularEdges := make([]*layoutgraph.Edge, 0)
	for _, e := range g.Edges {
		if err := guard.step(); err != nil {
			return err
		}
		if len(e.Points) < 2 {
			return fmt.Errorf("TALA BalanceEdgeSegments edge %d has an incomplete route", e.IDValue())
		}
		if isSpecialEdgeForBalancing(g, e) {
			specialEdges = append(specialEdges, e)
			continue
		}
		regularEdges = append(regularEdges, e)
	}

	if err := balanceRegularEdgesGuarded(g, specialEdges, regularEdges, nil, guard); err != nil {
		return err
	}
	return balancePortInteriorsGuarded(g, guard)
}

// isSpecialEdgeForBalancing identifies routes whose ports or rule-generated
// geometry balancing must leave unchanged.
func isSpecialEdgeForBalancing(g *layoutgraph.Graph, e *layoutgraph.Edge) bool {
	if _, in := g.NodeToTree[e.From]; in {
		return true
	}
	if _, in := g.NodeToTree[e.To]; in {
		return true
	}
	if e.HasTableColumn() || e.IsLoop() {
		return true
	}
	// We want edges locked to diamond ports strictly.
	if e.From.Shape.GetType() == shape.DIAMOND_TYPE || e.To.Shape.GetType() == shape.DIAMOND_TYPE {
		return true
	}
	// When node A (width even) aligns with node B (width odd), the centers can
	// end up misaligned by 1.
	first := e.Points[0]
	last := e.Points[len(e.Points)-1]
	return math.Abs(first.X-last.X) == 1 || math.Abs(first.Y-last.Y) == 1
}

func balanceRegularEdgesGuarded(g *layoutgraph.Graph, specialEdges, regularEdges []*layoutgraph.Edge, obstacleBoxes []geo.Box, guard *routeWorkGuard) error {
	// Row and diamond ports fix the endpoint and its short approach segment,
	// while longer interior corridors can still be balanced.
	fixedPortPoints := make(map[*geo.Point]bool)
	for _, edge := range regularEdges {
		if err := guard.step(); err != nil {
			return err
		}
		if !hasFixedBalancingPorts(edge) {
			continue
		}
		for _, point := range edge.Points[:min(2, len(edge.Points))] {
			fixedPortPoints[point] = true
		}
		for _, point := range edge.Points[max(0, len(edge.Points)-2):] {
			fixedPortPoints[point] = true
		}
	}
	// A segment touching a unit node is fixed. The four possible contacts
	// never move, so index them once instead of scanning all nodes at both
	// ends of every segment, even on boards with no unit nodes.
	var fixedCorners map[geo.Point]bool
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
		if n.Width != 1 || n.Height != 1 || n.TopLeft == nil {
			continue
		}
		if fixedCorners == nil {
			fixedCorners = make(map[geo.Point]bool)
		}
		x, y := n.TopLeft.X, n.TopLeft.Y
		fixedCorners[*n.TopLeft] = true
		fixedCorners[geo.Point{X: x + 1, Y: y}] = true
		fixedCorners[geo.Point{X: x, Y: y + 1}] = true
		fixedCorners[geo.Point{X: x + 1, Y: y + 1}] = true
	}

	getSharedCluster := func(edgeA, edgeB *layoutgraph.Edge) *layoutgraph.Cluster {
		fromA := edgeA.From.Cluster
		toA := edgeA.To.Cluster

		fromB := edgeB.From.Cluster
		toB := edgeB.To.Cluster
		if fromA != nil && (fromA == fromB || fromA == toB) {
			return fromA
		}
		if toA != nil && (toA == fromB || toA == toB) {
			return toA
		}
		return nil
	}

	// sameBalanceCoord checks whether two parallel segments already occupy the
	// same coordinate rather than sitting 1px apart (e.g., from adjacent
	// odd/even node widths).
	sameBalanceCoord := func(a, b float64) bool {
		return math.Abs(a-b) <= 1e-6
	}

	diagonalEdges, err := collectDiagonalEdgesGuarded(g.Edges, guard)
	if err != nil {
		return err
	}

	for _, isHorizontal := range []bool{true, false} {
		rawNodeSegments, err := nodeSegmentsGuarded(layoutgraph.Nodes(g.Nodes), !isHorizontal, guard)
		if err != nil {
			return err
		}
		rawBoxSegments, err := boxSegmentsGuarded(obstacleBoxes, !isHorizontal, guard)
		if err != nil {
			return err
		}
		lockedSegments := make([]balanceBoundSegment, 0, len(rawNodeSegments)+len(rawBoxSegments))
		for _, ns := range rawNodeSegments {
			lockedSegments = append(lockedSegments, balanceBoundSegment{segment: ns})
		}
		markCellSides(g.Nodes, lockedSegments)
		for _, bs := range rawBoxSegments {
			lockedSegments = append(lockedSegments, balanceBoundSegment{segment: bs})
		}
		for _, n := range g.Nodes {
			if n == nil || n.IsInvisible || n.TopLeft == nil || !n.HasIconDecoration() || !n.Icon.Position.IsOutside() {
				continue
			}
			size := n.IconSize(n.Icon.Position)
			tl := n.IconTopLeft(n.Icon.Position, size, size)
			if isHorizontal {
				lockedSegments = append(lockedSegments,
					balanceBoundSegment{segment: geo.NewSegment(geo.NewPoint(tl.X, tl.Y), geo.NewPoint(tl.X, tl.Y+size))},
					balanceBoundSegment{segment: geo.NewSegment(geo.NewPoint(tl.X+size, tl.Y), geo.NewPoint(tl.X+size, tl.Y+size))},
				)
			} else {
				lockedSegments = append(lockedSegments,
					balanceBoundSegment{segment: geo.NewSegment(geo.NewPoint(tl.X, tl.Y), geo.NewPoint(tl.X+size, tl.Y))},
					balanceBoundSegment{segment: geo.NewSegment(geo.NewPoint(tl.X, tl.Y+size), geo.NewPoint(tl.X+size, tl.Y+size))},
				)
			}
		}
		// Frame, label and icon boundaries stay fixed while the edge
		// segments change. Index only complete blocks of that stable prefix.
		var blocks []layoutgraph.RouteBounds
		if largeGrid(g.Nodes) {
			blocks, err = gridBlocks(len(lockedSegments)/gridBlockSize*gridBlockSize, guard.step, func(i int, b *layoutgraph.RouteBounds) {
				b.Include(lockedSegments[i].segment.Start)
				b.Include(lockedSegments[i].segment.End)
			})
			if err != nil {
				return err
			}
		}
		lockedEdgeSegments := make(map[layoutgraph.EdgeSegment]bool)
		// When we balance vertical segments horizontally, we get the vertical segments
		allEdgeSegments, err := edgeSegmentsGuarded(layoutgraph.Edges(regularEdges), !isHorizontal, guard)
		if err != nil {
			return err
		}

		edgeSegments := make([]*layoutgraph.EdgeSegment, 0, len(allEdgeSegments))
		var fixedSegments []balanceBoundSegment
		for _, segment := range allEdgeSegments {
			if fixedPortPoints[segment.Start] || fixedPortPoints[segment.End] {
				fixedSegments = append(fixedSegments, makeBalanceBoundSegment(segment, isHorizontal))
				continue
			}
			if err := guard.step(); err != nil {
				return err
			}
			if !fixedCorners[*segment.Start] && !fixedCorners[*segment.End] {
				edgeSegments = append(edgeSegments, segment)
			}
		}
		// Special edges shouldn't be moved, but they're still considered for bounds checking
		specialEdgeSegments := fixedSegments
		guardedSpecialEdgeSegments, err := edgeSegmentsGuarded(layoutgraph.Edges(specialEdges), !isHorizontal, guard)
		if err != nil {
			return err
		}
		for _, specialEdgeSegment := range guardedSpecialEdgeSegments {
			if err := guard.step(); err != nil {
				return err
			}
			specialEdgeSegments = append(specialEdgeSegments, makeBalanceBoundSegment(specialEdgeSegment, isHorizontal))
		}
		// Regular edges shared with special edges should also be locked
		for _, s := range edgeSegments {
			for _, ses := range specialEdgeSegments {
				if err := guard.step(); err != nil {
					return err
				}
				if !s.Segment.Overlaps(*ses.segment, isHorizontal, 1) {
					continue
				}
				if isHorizontal {
					if sameBalanceCoord(s.Start.X, ses.segment.Start.X) {
						specialEdgeSegments = append(specialEdgeSegments, makeBalanceBoundSegment(s, isHorizontal))
						lockedEdgeSegments[*s] = true
						break
					}
				} else {
					if sameBalanceCoord(s.Start.Y, ses.segment.Start.Y) {
						specialEdgeSegments = append(specialEdgeSegments, makeBalanceBoundSegment(s, isHorizontal))
						lockedEdgeSegments[*s] = true
						break
					}
				}
			}
		}
		lockedSegments = append(lockedSegments, specialEdgeSegments...)
		var previousLocks [][2]geo.Point
		bounds := make([]balanceSegmentBounds, len(edgeSegments))
		// Each round overwrites the range of every unlocked segment.
		// Later batches can pull in neighbors outside the narrowest range,
		// but never a locked segment. Reuse their bounds across rounds.
		segmentRangeBySeg := make(map[*layoutgraph.EdgeSegment]Range, len(edgeSegments))
		var narrowest []*layoutgraph.EdgeSegment
		for len(lockedEdgeSegments) != len(edgeSegments) {
			if err := guard.step(); err != nil {
				return err
			}
			minRange := Range{start: math.Inf(-1), end: math.Inf(1)}
			narrowest = narrowest[:0]

			// Each round only adds locked segments. If a shared endpoint has
			// moved, its previous contribution to the bounds must be recomputed.
			known := len(previousLocks)
			for i, locked := range lockedSegments {
				if err := guard.step(); err != nil {
					return err
				}
				position := [2]geo.Point{*locked.segment.Start, *locked.segment.End}
				if i == len(previousLocks) {
					previousLocks = append(previousLocks, position)
				} else if previousLocks[i] != position {
					previousLocks[i] = position
					if locked.edgeSegment != nil {
						lockedSegments[i] = makeBalanceBoundSegment(locked.edgeSegment, isHorizontal)
					}
					known = 0
				}
			}
			for i, es := range edgeSegments {
				if err := guard.step(); err != nil {
					return err
				}
				if _, ok := lockedEdgeSegments[*es]; ok {
					continue
				}
				floor, ceil, err := bounds[i].updateBound(makeBalanceBoundSegment(es, isHorizontal), lockedSegments, known, blocks, guard)
				if err != nil {
					return err
				}
				if isHorizontal {
					if math.IsInf(floor, -1) {
						floor = es.Start.X - unboundedSegmentMove
					}
					if math.IsInf(ceil, 1) {
						ceil = es.Start.X + unboundedSegmentMove
					}
				} else {
					if math.IsInf(floor, -1) {
						floor = es.Start.Y - unboundedSegmentMove
					}
					if math.IsInf(ceil, 1) {
						ceil = es.Start.Y + unboundedSegmentMove
					}
				}
				movementRange := Range{start: floor, end: ceil}

				segmentRangeBySeg[es] = movementRange
				// Only the first shortest interval is processed. Keep its
				// segments in input order, including exact matches only.
				if movementRange.length() < minRange.length() {
					minRange = movementRange
					narrowest = narrowest[:0]
				}
				if movementRange == minRange {
					narrowest = append(narrowest, es)
				}
			}

			// For all the segments which share the same min range, we want to further split them up by overlap
			// E.g. if two segments don't overlap, they can both take the 50% point between its range
			// But if they overlap, they share the same space, so have to evenly distribute at 33% and 66% points
			for _, s := range narrowest {
				if err := guard.step(); err != nil {
					return err
				}
				if _, ok := lockedEdgeSegments[*s]; ok {
					continue
				}
				sBound := makeBalanceBoundSegment(s, isHorizontal)
				balanceBatch := []*layoutgraph.EdgeSegment{s}
				balanceBatchSet := map[*layoutgraph.EdgeSegment]bool{s: true}
				for _, otherS := range narrowest {
					if err := guard.step(); err != nil {
						return err
					}
					if s == otherS {
						continue
					}
					if _, ok := lockedEdgeSegments[*otherS]; ok {
						continue
					}
					var buffer float64 = segmentSpacingBuffer
					// Segments of the same edge don't need to maintain a buffer from each other
					if s.Owner() == otherS.Owner() {
						buffer = 0
					}
					if balanceSegmentsOverlap(sBound, makeBalanceBoundSegment(otherS, isHorizontal), isHorizontal, buffer) {
						balanceBatch = append(balanceBatch, otherS)
						balanceBatchSet[otherS] = true
					}
				}
				// Even if the same range is not shared, if a segment shares a route with another segment (even partially), it should be balanced together to maintain shared route
				for _, otherS := range edgeSegments {
					if err := guard.step(); err != nil {
						return err
					}
					if _, ok := balanceBatchSet[otherS]; ok {
						continue
					}
					if _, ok := lockedEdgeSegments[*otherS]; ok {
						continue
					}
					if cluster := getSharedCluster(s.Owner(), otherS.Owner()); cluster != nil && cluster.Arrangement == cluster.DesiredArrangement {
						// we usually want to balance cluster edge segments normally (Example with Arrangement=Row && IsHorizontal):
						//        before       |        after
						//       ┌─────┐       |       ┌─────┐
						//       │     │       |       │     │
						//       └┬────┘       |       └──┬──┘
						//        │            |          │
						//      ┌─┴─────┐      |    ┌─────┴─────┐
						//      │       │      |    │           │
						// ┌────▼┐     ┌▼────┐ | ┌──▼──┐     ┌──▼──┐
						// │     │     │     │ | │     │     │     │
						// └─────┘     └─────┘ | └─────┘     └─────┘
						//
						// but we want to balance cluster mid-segments in a combined range
						//             before                      |              separate ranges            |             combined range
						// ┌──────┐                      ┌───────┐ | ┌──────┐                      ┌───────┐ | ┌──────┐                      ┌───────┐
						// │      │          ┌───────────►       │ | │      │          ┌───────────►       │ | │      │             ┌────────►       │
						// └──────┘          │           └───────┘ | └──────┘          │           └───────┘ | └──────┘             │        └───────┘
						// ┌──────┐          │           ┌───────┐ | ┌──────┐          │           ┌───────┐ | ┌──────┐             │        ┌───────┐
						// │      ├──────────┼───────────►       │ | │      ├──────────┴──┬────────►       │ | │      ├─────────────┼────────►       │
						// └──────┘          │           └───────┘ | └──────┘             │        └───────┘ | └──────┘             │        └───────┘
						// ┌───────────┐     │           ┌───────┐ | ┌───────────┐        │        ┌───────┐ | ┌───────────┐        │        ┌───────┐
						// │           │     └───────────►       │ | │           │        └────────►       │ | │           │        └────────►       │
						// └───────────┘                 └───────┘ | └───────────┘                 └───────┘ | └───────────┘                 └───────┘
						var shouldBalanceTogether bool
						if isHorizontal {
							shouldBalanceTogether = cluster.Arrangement == layoutgraph.Column && sameBalanceCoord(s.Start.X, otherS.Start.X)
						} else {
							shouldBalanceTogether = cluster.Arrangement == layoutgraph.Row && sameBalanceCoord(s.Start.Y, otherS.Start.Y)
						}
						if shouldBalanceTogether {
							balanceBatch = append(balanceBatch, otherS)
							balanceBatchSet[otherS] = true
							continue
						}
					}
					if !s.Segment.Overlaps(otherS.Segment, isHorizontal, 1) {
						continue
					}
					var shared bool
					if isHorizontal {
						shared = sameBalanceCoord(s.Start.X, otherS.Start.X)
					} else {
						shared = sameBalanceCoord(s.Start.Y, otherS.Start.Y)
					}
					if shared {
						balanceBatch = append(balanceBatch, otherS)
						balanceBatchSet[otherS] = true
					}
				}
				// Also include any unlocked unrelated segment that strictly
				// overlaps collinearly at the same coordinate with any batch
				// member (not just the seed s), so balancing separates them
				// into distinct tracks regardless of iteration order.
				for bi := 0; bi < len(balanceBatch); bi++ {
					member := balanceBatch[bi]
					for _, otherS := range edgeSegments {
						if err := guard.step(); err != nil {
							return err
						}
						if _, ok := balanceBatchSet[otherS]; ok {
							continue
						}
						if _, ok := lockedEdgeSegments[*otherS]; ok {
							continue
						}
						var shared bool
						if isHorizontal {
							shared = sameBalanceCoord(member.Start.X, otherS.Start.X)
						} else {
							shared = sameBalanceCoord(member.Start.Y, otherS.Start.Y)
						}
						if !shared || balanceSegmentsCanShareTrack(member, otherS) {
							continue
						}
						if balanceParallelSpanOverlap(member, otherS, isHorizontal) > 1e-6 {
							balanceBatch = append(balanceBatch, otherS)
							balanceBatchSet[otherS] = true
						}
					}
				}
				if err := stableSortRouteValues(balanceBatch, func(a, b *layoutgraph.EdgeSegment) bool {
					var primaryDimensionI, primaryDimensionJ float64
					var secondaryDimensionI, secondaryDimensionJ float64
					if isHorizontal {
						primaryDimensionI = a.Start.X
						primaryDimensionJ = b.Start.X
						secondaryDimensionI = a.Start.Y
						secondaryDimensionJ = b.Start.Y
					} else {
						primaryDimensionI = a.Start.Y
						primaryDimensionJ = b.Start.Y
						secondaryDimensionI = a.Start.X
						secondaryDimensionJ = b.Start.X
					}
					if primaryDimensionI == primaryDimensionJ {
						return secondaryDimensionI < secondaryDimensionJ
					}
					return primaryDimensionI < primaryDimensionJ
				}, guard); err != nil {
					return err
				}
				// Among the overlapping segments, group only those that already occupy
				// the exact same coordinate so distinct routes separated by 1px (e.g.,
				// from adjacent odd/even node widths) are never merged onto one track.
				coordOf := func(seg *layoutgraph.EdgeSegment) float64 {
					if isHorizontal {
						return seg.Start.X
					}
					return seg.Start.Y
				}
				splitLanes := false
				slotGroups := make([][]int, 0, len(balanceBatch))
				for runStart := 0; runStart < len(balanceBatch); {
					if err := guard.step(); err != nil {
						return err
					}
					runCoord := coordOf(balanceBatch[runStart])
					runEnd := runStart + 1
					for runEnd < len(balanceBatch) && sameBalanceCoord(runCoord, coordOf(balanceBatch[runEnd])) {
						if err := guard.step(); err != nil {
							return err
						}
						runEnd++
					}
					groups, split, err := splitUnrelatedCollinearRun(balanceBatch, runStart, runEnd, isHorizontal, guard)
					splitLanes = splitLanes || split
					if err != nil {
						return err
					}
					slotGroups = append(slotGroups, groups...)
					runStart = runEnd
				}

				batchLo, batchHi := minRange.start, minRange.end
				for _, seg := range balanceBatch {
					if r, ok := segmentRangeBySeg[seg]; ok {
						batchLo = math.Max(batchLo, r.start)
						batchHi = math.Min(batchHi, r.end)
					}
				}
				if batchLo >= batchHi {
					for _, seg := range balanceBatch {
						if err := guard.step(); err != nil {
							return err
						}
						lockedEdgeSegments[*seg] = true
						lockedSegments = append(lockedSegments, makeBalanceBoundSegment(seg, isHorizontal))
					}
					continue
				}

				// Now we take the overlapping segments with the same range of movement, and rebalance them
				proposeInRange := func(rangeLo, rangeHi float64) ([]float64, error) {
					distributionVals, err := evenlyDistributeGuarded(rangeLo, rangeHi, len(slotGroups), guard)
					if err != nil {
						return nil, err
					}
					needsOpenRedist := false
					effLo, effHi := rangeLo, rangeHi
					for valIndex := 0; valIndex < len(distributionVals) && valIndex < len(slotGroups); valIndex++ {
						val := distributionVals[valIndex]
						for _, segIndex := range slotGroups[valIndex] {
							seg := balanceBatch[segIndex]
							if portMin, portMax, bounded := balancePortSideBounds(seg, isHorizontal); bounded {
								if span, ok := segmentRangeBySeg[seg]; ok {
									portMin, portMax, err = balanceGridMarkerBounds(seg, isHorizontal, span, portMin, portMax, rawNodeSegments, blocks, guard)
									if err != nil {
										return nil, err
									}
								}
								effLo = math.Max(effLo, portMin)
								effHi = math.Min(effHi, portMax)
								if val < portMin-1e-6 || val > portMax+1e-6 {
									needsOpenRedist = true
								}
							}
						}
					}
					if needsOpenRedist {
						distributionVals, err = distributeWithinOpenBounds(rangeLo, rangeHi, effLo, effHi, distributionVals, len(slotGroups), guard)
						if err != nil {
							return nil, err
						}
					}
					if len(distributionVals) > 1 && len(distributionVals) == len(slotGroups) && gridLaneEdge(balanceBatch[0].Owner()) {
						if err := guard.add(uint64(len(balanceBatch))); err != nil {
							return nil, err
						}
						fitGridLanes(balanceBatch, slotGroups, distributionVals, isHorizontal && splitLanes, rangeLo, rangeHi, effLo, effHi)
					}
					candidate := make([]float64, len(balanceBatch))
					for i, segment := range balanceBatch {
						if err := guard.step(); err != nil {
							return nil, err
						}
						candidate[i] = coordOf(segment)
					}
					for valIndex := 0; valIndex < len(distributionVals) && valIndex < len(slotGroups); valIndex++ {
						if err := guard.step(); err != nil {
							return nil, err
						}
						val := distributionVals[valIndex]
						for _, segIndex := range slotGroups[valIndex] {
							if err := guard.step(); err != nil {
								return nil, err
							}
							candidate[segIndex] = val
						}
					}
					return candidate, nil
				}
				proposed, err := proposeInRange(batchLo, batchHi)
				if err != nil {
					return err
				}
				order, err := checkBalanceOrder(balanceBatch, balanceBatchSet, allEdgeSegments, proposed, isHorizontal, guard)
				if err != nil {
					return err
				}
				if order != balanceOrderContactChanged {
					specialOrder, err := checkBalanceOrder(balanceBatch, balanceBatchSet, guardedSpecialEdgeSegments, proposed, isHorizontal, guard)
					if err != nil {
						return err
					}
					order = max(order, specialOrder)
				}
				accept := order == balanceOrderPreserved
				if order == balanceOrderReversed {
					accept, err = balanceReversalRemovesCrossings(g, balanceBatch, proposed, isHorizontal, guard)
					if err != nil {
						return err
					}
				}
				splitFitsOwnRange := func(candidate []float64) bool {
					for i, seg := range balanceBatch {
						if r, ok := segmentRangeBySeg[seg]; ok {
							if candidate[i] <= r.start || candidate[i] >= r.end {
								return false
							}
						}
					}
					return true
				}
				if accept && (!balanceKeepsEndpointsAttached(balanceBatch, proposed, isHorizontal) || !splitFitsOwnRange(proposed)) {
					accept = false
				}
				if accept && len(diagonalEdges) > 0 {
					worsens, err := balanceWorsensDiagonalCrossings(g, balanceBatch, proposed, diagonalEdges, isHorizontal, guard)
					if err != nil {
						return err
					}
					if worsens {
						accept = false
					}
				}
				if !accept && order != balanceOrderPreserved {
					orderLo, orderHi, ok, err := balanceOrderSafeRange(balanceBatch, balanceBatchSet, allEdgeSegments, batchLo, batchHi, isHorizontal, guard)
					if err != nil {
						return err
					}
					if ok {
						orderLo, orderHi, ok, err = balanceOrderSafeRange(balanceBatch, balanceBatchSet, guardedSpecialEdgeSegments, orderLo, orderHi, isHorizontal, guard)
						if err != nil {
							return err
						}
					}
					if ok && (orderLo > batchLo || orderHi < batchHi) {
						fallbackProposed, err := proposeInRange(orderLo, orderHi)
						if err != nil {
							return err
						}
						fbOrder, err := checkBalanceOrder(balanceBatch, balanceBatchSet, allEdgeSegments, fallbackProposed, isHorizontal, guard)
						if err != nil {
							return err
						}
						if fbOrder == balanceOrderPreserved {
							fbSpecial, err := checkBalanceOrder(balanceBatch, balanceBatchSet, guardedSpecialEdgeSegments, fallbackProposed, isHorizontal, guard)
							if err != nil {
								return err
							}
							fbOrder = max(fbOrder, fbSpecial)
						}
						if fbOrder == balanceOrderPreserved && balanceKeepsEndpointsAttached(balanceBatch, fallbackProposed, isHorizontal) && splitFitsOwnRange(fallbackProposed) {
							worsens := false
							if len(diagonalEdges) > 0 {
								worsens, err = balanceWorsensDiagonalCrossings(g, balanceBatch, fallbackProposed, diagonalEdges, isHorizontal, guard)
								if err != nil {
									return err
								}
							}
							if !worsens {
								proposed = fallbackProposed
								accept = true
							}
						}
					}
				}
				if accept {
					for i, segment := range balanceBatch {
						if err := guard.step(); err != nil {
							return err
						}
						if isHorizontal {
							segment.Start.X = proposed[i]
							segment.End.X = proposed[i]
						} else {
							segment.Start.Y = proposed[i]
							segment.End.Y = proposed[i]
						}
					}
				}
				for _, s := range balanceBatch {
					if err := guard.step(); err != nil {
						return err
					}
					lockedEdgeSegments[*s] = true
					lockedSegments = append(lockedSegments, makeBalanceBoundSegment(s, isHorizontal))
				}
			}
		}
	}
	for _, e := range regularEdges {
		points, err := removeDuplicatePointsGuarded(e.Points, guard)
		if err != nil {
			return err
		}
		e.Points = points
	}
	return nil
}

// balanceKeepsEndpointsAttached rejects a candidate balance shift if moving any
// port-attached segment would detach an edge endpoint from its owner node border,
// slide a port off a non-rectangular shape contour, or push a port outside the
// open [5%, 95%] span of its attached side.
func balanceKeepsEndpointsAttached(batch []*layoutgraph.EdgeSegment, proposed []float64, isHorizontal bool) bool {
	const tol = 0.5
	withinOpenSide := func(v, cur, lo, hi float64, rectangular bool) bool {
		openLo, openHi := layoutgraph.OpenSideRange(lo, hi)
		if v >= openLo-1e-6 && v <= openHi+1e-6 {
			return true
		}
		// Preserve bespoke non-rectangular snap points (e.g. cloud lobe,
		// package tab) that start outside 5%–95%, as long as balancing does
		// not slide them closer to the corner.
		if !rectangular {
			if cur < openLo && v >= cur-1e-6 && v <= openHi+1e-6 {
				return true
			}
			if cur > openHi && v <= cur+1e-6 && v >= openLo-1e-6 {
				return true
			}
		}
		return false
	}
	for i, seg := range batch {
		owner := seg.Owner()
		if owner == nil || len(owner.Points) < 2 {
			continue
		}
		v := proposed[i]
		checkNode := func(n *layoutgraph.Node, pt *geo.Point, isTableCol bool) bool {
			if n == nil || n.TopLeft == nil || (seg.Start != pt && seg.End != pt) {
				return true
			}
			nx, ny := pt.X, pt.Y
			if isHorizontal {
				nx = v
			} else {
				ny = v
			}
			if math.Abs(nx-pt.X) <= 1e-6 && math.Abs(ny-pt.Y) <= 1e-6 {
				return true
			}
			minX, maxX := n.TopLeft.X, n.TopLeft.X+n.Width
			minY, maxY := n.TopLeft.Y, n.TopLeft.Y+n.Height
			onPerimeter := func(x, y float64) bool {
				onVert := (math.Abs(x-minX) <= tol || math.Abs(x-maxX) <= tol) &&
					y >= minY-tol && y <= maxY+tol
				onHoriz := (math.Abs(y-minY) <= tol || math.Abs(y-maxY) <= tol) &&
					x >= minX-tol && x <= maxX+tol
				return onVert || onHoriz
			}
			// If the endpoint starts on the bounding-box perimeter, shifting it
			// must keep it on the perimeter (blocking both detaching outside the
			// box and sliding tangentially into the node interior). Non-rectangular
			// shapes with interior snap points are traced back to their contour by
			// TraceEdgesToShapeBorder, so they only need to stay within the box.
			if onPerimeter(pt.X, pt.Y) {
				if !onPerimeter(nx, ny) {
					return false
				}
			} else if isHorizontal {
				if nx < minX-tol || nx > maxX+tol {
					return false
				}
			} else if ny < minY-tol || ny > maxY+tol {
				return false
			}
			if isTableCol || n.IsDiamond() {
				return true
			}
			rectangular := n.Shape == nil || n.Shape.IsRectangular()
			if isHorizontal {
				return withinOpenSide(nx, pt.X, minX, maxX, rectangular)
			}
			return withinOpenSide(ny, pt.Y, minY, maxY, rectangular)
		}
		if !checkNode(owner.From, owner.Points[0], owner.FromTableColumnIndex != nil) ||
			!checkNode(owner.To, owner.Points[len(owner.Points)-1], owner.ToTableColumnIndex != nil) {
			return false
		}
	}
	return true
}

// FixClusterEdgeBranching resolves route branching at cluster boundaries.
func FixClusterEdgeBranching(ctx context.Context, g *layoutgraph.Graph) error {
	return fixClusterEdgeBranchingWithLimit(ctx, g, maxRouteStageWorkUnits)
}

func fixClusterEdgeBranchingWithLimit(ctx context.Context, g *layoutgraph.Graph, workLimit uint64) error {
	return runAtomicRouteStage(ctx, "FixClusterEdgeBranching", g, nil, workLimit, func(guard *routeWorkGuard) error {
		return fixClusterEdgeBranchingGuarded(g, guard)
	})
}

func fixClusterEdgeBranchingGuarded(g *layoutgraph.Graph, guard *routeWorkGuard) error {
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return err
		}
		if len(n.Edges) <= 1 {
			continue
		}
		if n.Cluster != nil {
			continue
		}
		if isDiamondNode(n) && len(n.Edges) <= 4 {
			continue
		}
		clusterEdges := make(map[*layoutgraph.Cluster][]*layoutgraph.Edge)
		for _, e := range n.Edges {
			if err := guard.step(); err != nil {
				return err
			}
			if len(e.Points) != 4 {
				continue
			}
			adj := n.Adjacent(e)
			if adj.Cluster != nil {
				if adj.Cluster.DesiredArrangement != adj.Cluster.Arrangement {
					continue
				}
				if _, ok := clusterEdges[adj.Cluster]; !ok {
					clusterEdges[adj.Cluster] = []*layoutgraph.Edge{e}
				} else {
					clusterEdges[adj.Cluster] = append(clusterEdges[adj.Cluster], e)
				}
			}
		}

		for cluster, edges := range clusterEdges {
			if err := guard.step(); err != nil {
				return err
			}
			// Do not merge cluster stems across differently-styled, marker-mismatched,
			// or moving-icon edges.
			canMerge := len(edges) >= 2
			for i := 1; i < len(edges) && canMerge; i++ {
				if !edgesCanShareStem(edges[0], edges[i]) {
					canMerge = false
				}
			}
			if !canMerge {
				continue
			}
			backOfCenterFound := false
			frontOfCenterFound := false
			for _, e := range edges {
				if err := guard.step(); err != nil {
					return err
				}
				hubPt, clusterPt := e.Points[3], e.Points[0]
				if e.From == n {
					hubPt, clusterPt = e.Points[0], e.Points[3]
				}
				if cluster.Arrangement == layoutgraph.Row {
					if clusterPt.X < hubPt.X {
						backOfCenterFound = true
					}
					if clusterPt.X > hubPt.X {
						frontOfCenterFound = true
					}
				} else {
					if clusterPt.Y < hubPt.Y {
						backOfCenterFound = true
					}
					if clusterPt.Y > hubPt.Y {
						frontOfCenterFound = true
					}
				}
			}
			if !backOfCenterFound || !frontOfCenterFound {
				continue
			}

			originalP1 := make(map[*layoutgraph.Edge]*geo.Point)
			originalP2 := make(map[*layoutgraph.Edge]*geo.Point)
			var potentialMovePoints []*geo.Point
			for _, e := range edges {
				if err := guard.step(); err != nil {
					return err
				}
				if e.From == n {
					potentialMovePoints = append(potentialMovePoints, e.Points[1].Copy())
				} else {
					potentialMovePoints = append(potentialMovePoints, e.Points[2].Copy())
				}
				originalP1[e] = e.Points[1].Copy()
				originalP2[e] = e.Points[2].Copy()
			}

			validOrthogonalClusterRoute := func(e *layoutgraph.Edge) bool {
				const eps = 1e-6
				for i := 0; i+1 < len(e.Points); i++ {
					dx := math.Abs(e.Points[i+1].X - e.Points[i].X)
					dy := math.Abs(e.Points[i+1].Y - e.Points[i].Y)
					if dx <= eps && dy <= eps {
						return false
					}
					if dx > eps && dy > eps {
						return false
					}
				}
				return true
			}

			var bestPoint *geo.Point
			var bestPointCost float64
			crossingCost := g.CrossingCost()

		OUTER:
			for _, p := range potentialMovePoints {
				if err := guard.step(); err != nil {
					return err
				}
				for _, e := range edges {
					if err := guard.step(); err != nil {
						return err
					}
					e.Points[1] = originalP1[e].Copy()
					e.Points[2] = originalP2[e].Copy()
				}
				cost := 0.
				for _, e := range edges {
					if err := guard.step(); err != nil {
						return err
					}
					originalCost, err := estimateRouteCostGuarded(layoutgraph.Edges(g.Edges), e, crossingCost, guard)
					if err != nil {
						return err
					}
					if e.From == n {
						if nonNilEquals(e.Points[1], p) {
							cost += originalCost
							continue
						}
						e.Points[1] = p.Copy()
						if cluster.Arrangement == layoutgraph.Row {
							e.Points[2].Y = p.Y
						} else {
							e.Points[2].X = p.X
						}
					} else {
						if nonNilEquals(e.Points[2], p) {
							cost += originalCost
							continue
						}
						e.Points[2] = p.Copy()
						if cluster.Arrangement == layoutgraph.Row {
							e.Points[1].Y = p.Y
						} else {
							e.Points[1].X = p.X
						}
					}

					revert := !validOrthogonalClusterRoute(e)
					if !revert {
						intersectsNode, err := routeIntersectsNodeGuarded(layoutgraph.Nodes(g.Nodes), e, guard)
						if err != nil {
							return err
						}
						if intersectsNode {
							revert = true
						}
					}
					if !revert {
						newCost, err := estimateRouteCostGuarded(layoutgraph.Edges(g.Edges), e, crossingCost, guard)
						if err != nil {
							return err
						}
						cost += newCost
						if newCost > originalCost {
							revert = true
						}
					}
					if revert {
						continue OUTER
					}
				}
				if bestPoint == nil || cost < bestPointCost {
					bestPoint = p
					bestPointCost = cost
				}
			}

			for _, e := range edges {
				if err := guard.step(); err != nil {
					return err
				}
				e.Points[1] = originalP1[e].Copy()
				e.Points[2] = originalP2[e].Copy()
			}

			if bestPoint != nil {
				for _, e := range edges {
					if err := guard.step(); err != nil {
						return err
					}
					if e.From == n {
						e.Points[1] = bestPoint.Copy()
						if cluster.Arrangement == layoutgraph.Row {
							e.Points[2].Y = bestPoint.Y
						} else {
							e.Points[2].X = bestPoint.X
						}
					} else {
						e.Points[2] = bestPoint.Copy()
						if cluster.Arrangement == layoutgraph.Row {
							e.Points[1].Y = bestPoint.Y
						} else {
							e.Points[1].X = bestPoint.X
						}
					}
				}
			}
		}
	}

	return guard.finish()
}
