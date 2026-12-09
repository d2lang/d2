package placement

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

type clusterDesiredArrangementSnapshot struct {
	cluster     *layoutgraph.Cluster
	arrangement layoutgraph.ClusterArrangement
	set         bool
}

type optimizeClustersRollback struct {
	graph              *layoutgraph.Graph
	graphState         *layoutgraph.GraphState
	desiredArrangement clusterDesiredArrangementSnapshot
	cellSize           float64
	costs              *layoutgraph.PlacementCostSnapshot
}

func (rollback *optimizeClustersRollback) recordDesiredArrangement(cluster *layoutgraph.Cluster, arrangement layoutgraph.ClusterArrangement) {
	// The first transaction snapshot contains every later cluster's entry value.
	// Only a change made before that snapshot exists needs a separate journal.
	if rollback.graphState != nil || rollback.desiredArrangement.set || cluster.DesiredArrangement == arrangement {
		return
	}
	rollback.desiredArrangement = clusterDesiredArrangementSnapshot{
		cluster:     cluster,
		arrangement: cluster.DesiredArrangement,
		set:         true,
	}
}

func (rollback *optimizeClustersRollback) recordGraphState(txn *layoutgraph.Transaction) bool {
	if rollback.graphState != nil {
		return false
	}
	rollback.graphState = txn.PriorGraphState
	return true
}

func (rollback *optimizeClustersRollback) capturePlacementCosts(guard *limits.WorkGuard) error {
	if rollback.costs != nil {
		return nil
	}
	cacheEntries := rollback.graph.EdgeLengthCacheEntries()
	if int64(cacheEntries) > layoutgraph.MaxTopologyReferences {
		return fmt.Errorf("TALA OptimizeClustersTransactions edge-length cache entries exceed limit %d", layoutgraph.MaxTopologyReferences)
	}
	for range cacheEntries {
		if err := guard.Step(); err != nil {
			return err
		}
	}
	costs := rollback.graph.SnapshotPlacementCosts()
	if err := guard.Finish(); err != nil {
		return err
	}
	rollback.costs = costs
	return nil
}

func (rollback *optimizeClustersRollback) restore() {
	if rollback.graphState != nil {
		layoutgraph.RestoreGraphState(rollback.graph, rollback.graphState)
	}
	if rollback.desiredArrangement.set {
		rollback.desiredArrangement.cluster.DesiredArrangement = rollback.desiredArrangement.arrangement
	}
	rollback.graph.CellSize = rollback.cellSize
	if rollback.costs != nil {
		rollback.costs.Restore()
	}
}

func alignConnectedNodes(c *layoutgraph.Cluster, horizontally bool) {
	externalNodes := clusterExternalConnectedNodes(c)
	if len(externalNodes) == 0 {
		return
	}
	sideCounts := map[int]int{}
	for _, n := range externalNodes {
		if side := strictSideAlongFlow(c.Vessel, n, horizontally); side != 0 {
			sideCounts[side]++
		}
	}

	// align every node center with cluster center (only for single-node sides;
	// multi-node sides are centered as a group by alignClusterSides).
	for _, n := range externalNodes {
		if n.FixedTopLeft != nil {
			continue
		}
		if side := strictSideAlongFlow(c.Vessel, n, horizontally); side != 0 && sideCounts[side] >= 2 {
			continue
		}
		// Don't want it to travel too far, risk of fucking up other things
		if !n.OverlapsAlongDimension(c.Vessel, !horizontally, true) {
			continue
		}
		xDelta := 0.0
		yDelta := 0.0
		if horizontally {
			xDelta = math.Round(c.Vessel.TopLeft.X + c.Vessel.Width/2 - n.TopLeft.X - n.Width/2)
		} else {
			yDelta = math.Round(c.Vessel.TopLeft.Y + c.Vessel.Height/2 - n.TopLeft.Y - n.Height/2)
		}
		n.MoveWithChildren(xDelta, yDelta)
	}
}

func alignVessel(c *layoutgraph.Cluster, horizontally bool) {
	externalNodes := clusterExternalConnectedNodes(c)
	if len(externalNodes) == 0 {
		return
	}

	avgExternalX := 0.0
	avgExternalY := 0.0
	for _, n := range externalNodes {
		avgExternalX += n.Center().X
		avgExternalY += n.Center().Y
	}
	avgExternalX /= float64(len(externalNodes))
	avgExternalY /= float64(len(externalNodes))

	xDelta := 0.0
	yDelta := 0.0
	// align cluster center with avg external node center
	if horizontally {
		xDelta = avgExternalX - c.Vessel.Width/2 - c.Vessel.TopLeft.X
	} else {
		yDelta = avgExternalY - c.Vessel.Height/2 - c.Vessel.TopLeft.Y
	}

	c.Vessel.TopLeft.X += math.Round(xDelta)
	c.Vessel.TopLeft.Y += math.Round(yDelta)
}

func partitionClusterExternalSides(c *layoutgraph.Cluster, horizontally bool) (sideNeg, sidePos []*layoutgraph.Node, ok bool) {
	if c == nil || c.Vessel == nil || c.Vessel.TopLeft == nil {
		return nil, nil, false
	}
	externalNodes := clusterExternalConnectedNodes(c)
	if len(externalNodes) == 0 {
		return nil, nil, false
	}
	for _, n := range externalNodes {
		if n == nil || n.TopLeft == nil {
			return nil, nil, false
		}
		side := strictSideAlongFlow(c.Vessel, n, horizontally)
		switch side {
		case -1:
			sideNeg = append(sideNeg, n)
		case 1:
			sidePos = append(sidePos, n)
		default:
			return nil, nil, false
		}
	}
	return sideNeg, sidePos, true
}

func hasMultiNodeClusterSide(c *layoutgraph.Cluster, horizontally bool) bool {
	sideNeg, sidePos, ok := partitionClusterExternalSides(c, horizontally)
	return ok && (len(sideNeg) >= 2 || len(sidePos) >= 2)
}

func clusterSideAligned(side []*layoutgraph.Node, horizontally bool) bool {
	if len(side) < 2 {
		return true
	}
	container := side[0].Container
	for _, n := range side[1:] {
		if n.Container != container {
			return false
		}
		if !withinAlignedRowBand(side[0], n, horizontally) {
			return false
		}
	}
	return true
}

func axisInterval(n *layoutgraph.Node, horizontally bool) (start, size float64) {
	if horizontally {
		return n.TopLeft.X, n.Width
	}
	return n.TopLeft.Y, n.Height
}

func axisCenterCoord(n *layoutgraph.Node, horizontally bool) float64 {
	start, size := axisInterval(n, horizontally)
	return start + size/2
}

func groupAxisCenter(nodes []*layoutgraph.Node, horizontally bool) float64 {
	minStart := math.Inf(1)
	maxEnd := math.Inf(-1)
	for _, n := range nodes {
		start, size := axisInterval(n, horizontally)
		minStart = math.Min(minStart, start)
		maxEnd = math.Max(maxEnd, start+size)
	}
	return (minStart + maxEnd) / 2
}

func centerAlignDelta(target, current float64) float64 {
	diff := target - current
	if math.Abs(diff) < 1 {
		return 0
	}
	return math.Round(diff)
}

func translateNodesAlongAxis(nodes []*layoutgraph.Node, delta float64, horizontally bool) {
	if delta == 0 {
		return
	}
	for _, n := range nodes {
		if horizontally {
			n.Translate(delta, 0)
		} else {
			n.Translate(0, delta)
		}
	}
}

func movableSideComponent(g *layoutgraph.Graph, seeds []*layoutgraph.Node, excluded []*layoutgraph.Node, blocked map[*layoutgraph.Node]struct{}) ([]*layoutgraph.Node, bool) {
	seen := make(map[*layoutgraph.Node]struct{}, len(seeds))
	comp := make([]*layoutgraph.Node, 0, len(seeds))
	for _, seed := range seeds {
		for _, n := range seed.ConnectedNodeSet(excluded, g) {
			if _, exists := seen[n]; exists {
				continue
			}
			if _, isBlocked := blocked[n]; isBlocked {
				return nil, false
			}
			if n.TopLeft == nil || n.FixedTopLeft != nil || n.Hierarchy != nil || n.Sequence != nil || g.IsSequenceVessel(n) {
				return nil, false
			}
			seen[n] = struct{}{}
			comp = append(comp, n)
		}
	}
	for _, n := range comp {
		if t := g.NodeToTree[n]; t != nil && t.Node != nil {
			if _, ok := seen[t.Node]; !ok {
				return nil, false
			}
		}
	}
	return comp, len(comp) > 0
}

func clusterSideHasLabeledEdges(c *layoutgraph.Cluster, side []*layoutgraph.Node) bool {
	if c == nil || len(side) == 0 {
		return false
	}
	sideSet := make(map[*layoutgraph.Node]struct{}, len(side))
	for _, n := range side {
		sideSet[n] = struct{}{}
	}
	for _, ea := range c.EdgeAbductions {
		if ea == nil || ea.Edge == nil || ea.Edge.Label == nil {
			continue
		}
		if _, ok := sideSet[ea.CurrentFrom]; ok {
			return true
		}
		if _, ok := sideSet[ea.CurrentTo]; ok {
			return true
		}
	}
	return false
}

func compactAlignedClusterSide(g *layoutgraph.Graph, c *layoutgraph.Cluster, side []*layoutgraph.Node, oppSet map[*layoutgraph.Node]struct{}, horizontally bool) bool {
	if len(side) < 2 || !clusterSideAligned(side, horizontally) {
		return false
	}
	// Preserve extra horizontal/vertical breathing room when edges between the
	// cluster and this sibling fan carry labels so labels do not crowd together.
	if clusterSideHasLabeledEdges(c, side) {
		return false
	}
	ordered := slices.Clone(side)
	xsort.Func(ordered, func(a, b *layoutgraph.Node) int {
		if order := cmp.Compare(axisCenterCoord(a, horizontally), axisCenterCoord(b, horizontally)); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})

	excluded := []*layoutgraph.Node{c.Vessel}
	branches := make([][]*layoutgraph.Node, len(ordered))
	claimed := make(map[*layoutgraph.Node]struct{}, len(ordered))
	for i, peer := range ordered {
		blocked := make(map[*layoutgraph.Node]struct{}, len(oppSet)+len(ordered)-1)
		for n := range oppSet {
			blocked[n] = struct{}{}
		}
		for j, other := range ordered {
			if j != i {
				blocked[other] = struct{}{}
			}
		}
		branch, ok := movableSideComponent(g, []*layoutgraph.Node{peer}, excluded, blocked)
		if !ok {
			return false
		}
		for _, n := range branch {
			if _, dup := claimed[n]; dup {
				return false
			}
			claimed[n] = struct{}{}
		}
		branches[i] = branch
	}

	padding := math.Max(c.Padding, layoutgraph.NodeGap)
	placed := make([]*layoutgraph.Node, 0, len(claimed))
	placed = append(placed, branches[0]...)
	moved := false

	const maxPairwiseChecks = 4096
	for i := 1; i < len(ordered); i++ {
		prevStart, prevSize := axisInterval(ordered[i-1], horizontally)
		curStart, _ := axisInterval(ordered[i], horizontally)
		curGap := curStart - (prevStart + prevSize)
		minReq := float64(ordered[i-1].DeltaTo(ordered[i], ordered[i-1].TopLeft))
		targetGap := math.Max(padding, minReq)
		if curGap <= targetGap {
			placed = append(placed, branches[i]...)
			continue
		}
		desiredShift := curGap - targetGap
		if len(placed)*len(branches[i]) > maxPairwiseChecks {
			placed = append(placed, branches[i]...)
			continue
		}
		maxShift := desiredShift
		for _, u := range placed {
			for _, v := range branches[i] {
				if u.Container != v.Container {
					continue
				}
				reqGap := float64(u.DeltaTo(v, u.TopLeft))
				uPerpStart, uPerpSize := axisInterval(u, !horizontally)
				vPerpStart, vPerpSize := axisInterval(v, !horizontally)
				if !(uPerpStart < vPerpStart+vPerpSize+reqGap && vPerpStart < uPerpStart+uPerpSize+reqGap) {
					continue
				}
				uStart, uSize := axisInterval(u, horizontally)
				vStart, _ := axisInterval(v, horizontally)
				if vStart >= uStart+uSize {
					clearance := vStart - (uStart + uSize) - reqGap
					if clearance < maxShift {
						maxShift = clearance
					}
				}
			}
		}
		shift := math.Floor(maxShift)
		if shift > 0 {
			translateNodesAlongAxis(branches[i], -shift, horizontally)
			moved = true
		}
		placed = append(placed, branches[i]...)
	}
	return moved
}

// reclaimBackwardClusterPeers moves leaf peers that are connected exclusively
// to c.Vessel via edges opposing the container's explicit direction onto the
// aligned peer row on the forward side so directed bipartite fans stay forward
// and cleanly crosshatched.
func reclaimBackwardClusterPeers(
	g *layoutgraph.Graph,
	c *layoutgraph.Cluster,
	sideNeg, sidePos []*layoutgraph.Node,
	horizontally bool,
) ([]*layoutgraph.Node, []*layoutgraph.Node, bool) {
	dir := g.Direction(c.Container)
	if dir == geo.NONE {
		return sideNeg, sidePos, false
	}
	if horizontally != dir.IsVertical() {
		return sideNeg, sidePos, false
	}
	positiveForward := dir == geo.Bottom || dir == geo.Right

	isEligible := func(n *layoutgraph.Node, wantFromVessel bool) bool {
		if n == nil || n.TopLeft == nil || n.Container != c.Container || n.FixedTopLeft != nil ||
			n.IsContainer() || n.Cluster != nil || n.Hierarchy != nil || n.Sequence != nil ||
			len(n.Nears) > 0 || g.IsTreeSentinel(n) || len(n.Edges) == 0 {
			return false
		}
		if _, inTree := g.NodeToTree[n]; inTree {
			return false
		}
		for _, e := range n.Edges {
			if e == nil || e.IsLoop() {
				return false
			}
			from, to, directed := e.DirectedEndpoints()
			if !directed {
				return false
			}
			if wantFromVessel {
				if from != c.Vessel || to != n {
					return false
				}
			} else {
				if from != n || to != c.Vessel {
					return false
				}
			}
		}
		return true
	}

	moveStranded := func(src, dst []*layoutgraph.Node, wantFromVessel bool) ([]*layoutgraph.Node, []*layoutgraph.Node, bool) {
		if len(src) == 0 || len(dst) < 2 || !clusterSideAligned(dst, horizontally) {
			return src, dst, false
		}
		var stranded, kept []*layoutgraph.Node
		for _, n := range src {
			if isEligible(n, wantFromVessel) {
				stranded = append(stranded, n)
			} else {
				kept = append(kept, n)
			}
		}
		if len(stranded) == 0 {
			return src, dst, false
		}
		xsort.Func(stranded, func(a, b *layoutgraph.Node) int { return cmp.Compare(a.ID, b.ID) })
		padding := math.Max(c.Padding, layoutgraph.NodeGap)
		maxEnd := math.Inf(-1)
		flowCenter := 0.0
		for _, n := range dst {
			start, size := axisInterval(n, horizontally)
			if start+size > maxEnd {
				maxEnd = start + size
			}
			flowCenter += axisCenterCoord(n, !horizontally)
		}
		flowCenter /= float64(len(dst))
		cursor := maxEnd
		for _, n := range stranded {
			cursor += padding
			if horizontally {
				n.TopLeft = geo.NewPoint(math.Round(cursor), math.Round(flowCenter-n.Height/2))
				cursor += n.Width
			} else {
				n.TopLeft = geo.NewPoint(math.Round(flowCenter-n.Width/2), math.Round(cursor))
				cursor += n.Height
			}
			dst = append(dst, n)
		}
		return kept, dst, true
	}

	alignStaggered := func(side, oppSide []*layoutgraph.Node, wantFromVessel bool) bool {
		if len(side) < 2 || clusterSideAligned(side, horizontally) {
			return false
		}
		// Find the dominant flow-axis row on this side, preferring anchored
		// (non-leaf) peers or the largest aligned group, breaking ties further
		// from the vessel so peers never crowd into c.Vessel.
		type rowGroup struct {
			center   float64
			count    int
			anchored int
		}
		var groups []rowGroup
		for _, n := range side {
			fc := axisCenterCoord(n, !horizontally)
			anch := 0
			if !isEligible(n, wantFromVessel) {
				anch = 1
			}
			matched := false
			for i := range groups {
				if math.Abs(groups[i].center-fc) <= 1.0 {
					groups[i].center = (groups[i].center*float64(groups[i].count) + fc) / float64(groups[i].count+1)
					groups[i].count++
					groups[i].anchored += anch
					matched = true
					break
				}
			}
			if !matched {
				groups = append(groups, rowGroup{center: fc, count: 1, anchored: anch})
			}
		}
		vesselFlow := axisCenterCoord(c.Vessel, !horizontally)
		best := groups[0]
		for _, grp := range groups[1:] {
			if grp.anchored != best.anchored {
				if grp.anchored > best.anchored {
					best = grp
				}
				continue
			}
			if grp.count != best.count {
				if grp.count > best.count {
					best = grp
				}
				continue
			}
			if math.Abs(grp.center-vesselFlow) > math.Abs(best.center-vesselFlow) {
				best = grp
			}
		}
		if best.count < 2 && best.anchored == 0 {
			return false
		}
		// If the only anchored row sits farther from c.Vessel than an eligible
		// row, try pulling those anchored peer components rigidly closer to the
		// eligible row so alignment shortens rather than lengthens cluster edges.
		if best.anchored > 0 && len(groups) > 1 {
			var closer *rowGroup
			for i := range groups {
				g2 := &groups[i]
				if g2.anchored > 0 {
					continue
				}
				if math.Abs(g2.center-vesselFlow) < math.Abs(best.center-vesselFlow)-1.0 {
					if closer == nil || math.Abs(g2.center-vesselFlow) < math.Abs(closer.center-vesselFlow) {
						closer = g2
					}
				}
			}
			if closer != nil {
				oppSet := make(map[*layoutgraph.Node]struct{}, len(oppSide))
				for _, n := range oppSide {
					oppSet[n] = struct{}{}
				}
				var farPeers []*layoutgraph.Node
				var closerPeers []*layoutgraph.Node
				for _, n := range side {
					if math.Abs(axisCenterCoord(n, !horizontally)-closer.center) <= 1.0 {
						closerPeers = append(closerPeers, n)
					} else {
						farPeers = append(farPeers, n)
					}
				}
				for _, n := range closerPeers {
					oppSet[n] = struct{}{}
				}
				if len(farPeers) > 0 && len(closerPeers) > 0 {
					canPull := true
					var pullComps [][]*layoutgraph.Node
					var pullDeltas []float64
					for _, n := range farPeers {
						comp, ok := movableSideComponent(g, []*layoutgraph.Node{n}, []*layoutgraph.Node{c.Vessel}, oppSet)
						if !ok {
							canPull = false
							break
						}
						delta := math.Round(closer.center - axisCenterCoord(n, !horizontally))
						// Ensure shifting does not crowd c.Vessel along the flow axis.
						vStart, vSize := axisInterval(c.Vessel, !horizontally)
						nStart, nSize := axisInterval(n, !horizontally)
						shiftedStart := nStart + delta
						if shiftedStart+nSize+layoutgraph.NodeGap > vStart && vStart+vSize+layoutgraph.NodeGap > shiftedStart {
							canPull = false
							break
						}
						pullComps = append(pullComps, comp)
						pullDeltas = append(pullDeltas, delta)
					}
					if canPull {
						seenMoved := make(map[*layoutgraph.Node]bool)
						for idx, comp := range pullComps {
							d := pullDeltas[idx]
							var unique []*layoutgraph.Node
							for _, m := range comp {
								if !seenMoved[m] {
									seenMoved[m] = true
									unique = append(unique, m)
								}
							}
							translateNodesAlongAxis(unique, d, !horizontally)
						}
						return true
					}
				}
			}
		}
		padding := math.Max(c.Padding, layoutgraph.NodeGap)
		maxEnd := math.Inf(-1)
		var aligned []*layoutgraph.Node
		var staggered []*layoutgraph.Node
		for _, n := range side {
			if math.Abs(axisCenterCoord(n, !horizontally)-best.center) <= 1.0 {
				aligned = append(aligned, n)
				start, size := axisInterval(n, horizontally)
				if start+size > maxEnd {
					maxEnd = start + size
				}
			} else if isEligible(n, wantFromVessel) {
				staggered = append(staggered, n)
			}
		}
		if len(staggered) == 0 {
			return false
		}
		xsort.Func(staggered, func(a, b *layoutgraph.Node) int {
			if order := cmp.Compare(axisCenterCoord(a, horizontally), axisCenterCoord(b, horizontally)); order != 0 {
				return order
			}
			return cmp.Compare(a.ID, b.ID)
		})
		for _, n := range staggered {
			var cand *geo.Point
			if horizontally {
				cand = geo.NewPoint(n.TopLeft.X, math.Round(best.center-n.Height/2))
			} else {
				cand = geo.NewPoint(math.Round(best.center-n.Width/2), n.TopLeft.Y)
			}
			start, size := axisInterval(n, horizontally)
			conflicts := false
			for _, other := range aligned {
				oStart, oSize := axisInterval(other, horizontally)
				if start < oStart+oSize+padding && oStart < start+size+padding {
					conflicts = true
					break
				}
			}
			if conflicts {
				pos := maxEnd + padding
				if horizontally {
					cand = geo.NewPoint(math.Round(pos), math.Round(best.center-n.Height/2))
					maxEnd = cand.X + n.Width
				} else {
					cand = geo.NewPoint(math.Round(best.center-n.Width/2), math.Round(pos))
					maxEnd = cand.Y + n.Height
				}
			} else if start+size > maxEnd {
				maxEnd = start + size
			}
			n.TopLeft = cand
			aligned = append(aligned, n)
		}
		return true
	}

	moved := false
	// Align staggered leaf peers on each directed side first, then reclaim
	// leaf peers stranded on the opposite side of the cluster.
	if positiveForward {
		a1 := alignStaggered(sidePos, sideNeg, true)
		a2 := alignStaggered(sideNeg, sidePos, false)
		var m1, m2 bool
		sideNeg, sidePos, m1 = moveStranded(sideNeg, sidePos, true)
		sidePos, sideNeg, m2 = moveStranded(sidePos, sideNeg, false)
		moved = a1 || a2 || m1 || m2
	} else {
		a1 := alignStaggered(sideNeg, sidePos, true)
		a2 := alignStaggered(sidePos, sideNeg, false)
		var m1, m2 bool
		sidePos, sideNeg, m1 = moveStranded(sidePos, sideNeg, true)
		sideNeg, sidePos, m2 = moveStranded(sideNeg, sidePos, false)
		moved = a1 || a2 || m1 || m2
	}
	return sideNeg, sidePos, moved
}

// alignClusterSides compacts over-wide aligned external sibling fans facing a
// cluster and centers each facing side's component onto the cluster's axis.
func alignClusterSides(c *layoutgraph.Cluster, horizontally bool) bool {
	sideNeg, sidePos, ok := partitionClusterExternalSides(c, horizontally)
	if !ok || (len(sideNeg) < 2 && len(sidePos) < 2) {
		return false
	}
	g := c.Graph
	moved := false
	if nextNeg, nextPos, reclaimed := reclaimBackwardClusterPeers(g, c, sideNeg, sidePos, horizontally); reclaimed {
		sideNeg, sidePos = nextNeg, nextPos
		moved = true
	}
	negSet := make(map[*layoutgraph.Node]struct{}, len(sideNeg))
	for _, n := range sideNeg {
		negSet[n] = struct{}{}
	}
	posSet := make(map[*layoutgraph.Node]struct{}, len(sidePos))
	for _, n := range sidePos {
		posSet[n] = struct{}{}
	}

	if compactAlignedClusterSide(g, c, sideNeg, posSet, horizontally) {
		moved = true
	}
	if compactAlignedClusterSide(g, c, sidePos, negSet, horizontally) {
		moved = true
	}

	excluded := []*layoutgraph.Node{c.Vessel}
	vesselCenter := axisCenterCoord(c.Vessel, horizontally)
	alignSide := func(side []*layoutgraph.Node, oppSet map[*layoutgraph.Node]struct{}) {
		if len(side) == 0 {
			return
		}
		if len(side) >= 2 && !clusterSideAligned(side, horizontally) {
			return
		}
		comp, ok := movableSideComponent(g, side, excluded, oppSet)
		if !ok {
			return
		}
		delta := centerAlignDelta(vesselCenter, groupAxisCenter(side, horizontally))
		if delta != 0 {
			translateNodesAlongAxis(comp, delta, horizontally)
			moved = true
		}
	}
	alignSide(sideNeg, posSet)
	alignSide(sidePos, negSet)
	if moved {
		g.SyncClusters()
		g.SyncSequences()
	}
	return moved
}

// A cluster is considered optimized when
// - its orientation is perpendicular to its edges
// - it's aligned symmetrically to its connected nodes
// If we cannot rotate to the right orientation, then give up (wrongly oriented + symmetrical looks worse than nonsymmetrical)
// If we are able to rotate to the right orientation (or we already are), then try to align
// If it's diagonal, use the one that matches the aspect ratio
func optimizeCluster(ctx context.Context, c *layoutgraph.Cluster, onlyFlip bool) (bool, error) {
	return optimizeClusterWithRollback(ctx, c, onlyFlip, nil)
}

func optimizeClusterWithRollback(ctx context.Context, c *layoutgraph.Cluster, onlyFlip bool, rollback *optimizeClustersRollback) (bool, error) {
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "OptimizeClusterTransactions")
	if err != nil {
		return false, err
	}
	horizontalCount := 0
	verticalCount := 0
	changed := false
	for _, externalNode := range clusterExternalConnectedNodes(c) {
		orientation := c.Vessel.Orientation(externalNode)
		if orientation == geo.NONE {
			continue
		}

		switch orientation {
		case geo.Left, geo.Right:
			horizontalCount++
		case geo.Top, geo.Bottom:
			verticalCount++
		default:
			// Diagonal
			xDistance := math.Abs(externalNode.Center().X - c.Vessel.Center().X)
			yDistance := math.Abs(externalNode.Center().Y - c.Vessel.Center().Y)
			if xDistance > yDistance {
				horizontalCount++
			} else if yDistance > xDistance {
				verticalCount++
			}
		}
	}

	desiredArrangement := c.DesiredArrangement
	if verticalCount > horizontalCount {
		desiredArrangement = layoutgraph.Row
	} else if horizontalCount > verticalCount {
		desiredArrangement = layoutgraph.Column
	}
	if rollback != nil {
		rollback.recordDesiredArrangement(c, desiredArrangement)
	}
	c.DesiredArrangement = desiredArrangement

	var txn *layoutgraph.Transaction
	ownsRollbackState := false
	if c.Arrangement != desiredArrangement {
		var transactionErr error
		txn, transactionErr = c.Graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true})
		if transactionErr != nil {
			return changed, transactionErr
		}
		if rollback != nil {
			ownsRollbackState = rollback.recordGraphState(txn)
		}
		// first try flipping around center, if that fails try flipping around top left
		tryCenter := true
		txn.AddOp(func() error {
			switch c.Arrangement {
			case layoutgraph.Column:
				c.Arrangement = layoutgraph.Row
			case layoutgraph.Row:
				c.Arrangement = layoutgraph.Column
			}
			c.Padding = grouping.PaddingBetween(c, true)
			c.SyncGeometry()

			if tryCenter {
				// sync from column to row (top left is fixed):
				// ┌┼┐ ┌┼────┐  ┼: original centerX
				// │ │ │     │
				// │ │ └─────┘
				// │ │
				// └─┘
				// then centering:
				// ┌──┼──┐
				// │     │
				// └─────┘
				switch c.Arrangement {
				case layoutgraph.Column:
					_, originalHeight := txn.OriginalDimensions(c.Vessel)
					heightDelta := originalHeight - c.Vessel.Height
					c.Vessel.MoveWithChildren(0, math.Round(heightDelta/2))
				case layoutgraph.Row:
					originalWidth, _ := txn.OriginalDimensions(c.Vessel)
					widthDelta := originalWidth - c.Vessel.Width
					c.Vessel.MoveWithChildren(math.Round(widthDelta/2), 0)
				}
			}

			if c.Container != nil && c.Container.TopLeft != nil {
				children := layoutgraph.Nodes(c.Graph.Containers[c.Container])
				childrenTL, childrenBR := children.FixedBoundingBox()
				padding := c.Graph.ContainerPadding(c.Container, false)
				c.Container.FitToBoundingBox(childrenTL, childrenBR, padding)
				c.Container.PositionContainerChildren(true)
			}
			return nil
		})
		if err := txn.Commit(ctx); err != nil {
			if !layoutgraph.IsCandidateRejection(err) {
				return changed, err
			}
			tryCenter = false
			if err := txn.Commit(ctx); err != nil {
				if !layoutgraph.IsCandidateRejection(err) {
					return changed, err
				}
				return changed, nil
			}
		}
		if err := txn.UpdateState(); err != nil {
			return changed, err
		}
		txn.Clear()
		changed = true
	}

	if !onlyFlip && c.Arrangement == desiredArrangement {
		// There's two ways alignment can happen, vessel moves or external nodes move
		// First try vessel move
		if txn == nil {
			var transactionErr error
			txn, transactionErr = c.Graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true})
			if transactionErr != nil {
				return changed, transactionErr
			}
			if rollback != nil {
				ownsRollbackState = rollback.recordGraphState(txn)
			}
		}
		if rollback != nil {
			if err := rollback.capturePlacementCosts(guard); err != nil {
				return changed, err
			}
		}
		bestLength, err := placementcost.EdgeLength(ctx, c.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			return changed, err
		}
		moveVessel := false
		moveNodes := false
		moveClusterSides := false

		txn.AddOp(func() error {
			switch c.Arrangement {
			case layoutgraph.Column:
				alignVessel(c, false)
			case layoutgraph.Row:
				alignVessel(c, true)
			}
			return nil
		})
		err = txn.Commit(ctx)
		if err == nil {
			length, scoreErr := placementcost.EdgeLength(ctx, c.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
			if scoreErr != nil {
				txn.Rollback()
				txn.Clear()
				return changed, scoreErr
			}
			if geo.PrecisionCompare(length, bestLength, geo.PRECISION) < 0 {
				bestLength = length
				moveVessel = true
			}
		} else if !layoutgraph.IsCandidateRejection(err) {
			return changed, err
		}
		txn.Rollback()
		txn.Clear()

		txn.AddOp(func() error {
			switch c.Arrangement {
			case layoutgraph.Column:
				alignConnectedNodes(c, false)
			case layoutgraph.Row:
				alignConnectedNodes(c, true)
			}

			return nil
		})
		err = txn.Commit(ctx)
		if err == nil {
			length, scoreErr := placementcost.EdgeLength(ctx, c.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
			if scoreErr != nil {
				txn.Rollback()
				txn.Clear()
				return changed, scoreErr
			}
			if geo.PrecisionCompare(length, bestLength, geo.PRECISION) < 0 {
				bestLength = length
				moveNodes = true
				moveVessel = false
			}
		} else if !layoutgraph.IsCandidateRejection(err) {
			return changed, err
		}

		txn.Rollback()
		txn.Clear()

		horizontally := c.Arrangement == layoutgraph.Row
		if hasMultiNodeClusterSide(c, horizontally) {
			baseSymmetry, symErr := placementcost.NodeSymmetry(ctx, c.Vessel, nil)
			if symErr != nil {
				return changed, symErr
			}
			didMoveSides := false
			txn.AddOp(func() error {
				didMoveSides = alignClusterSides(c, horizontally)
				if !didMoveSides {
					return layoutgraph.ErrNonImprovingCandidate
				}
				return nil
			})
			err = txn.Commit(ctx)
			if err == nil {
				length, scoreErr := placementcost.EdgeLength(ctx, c.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
				if scoreErr != nil {
					txn.Rollback()
					txn.Clear()
					return changed, scoreErr
				}
				cmpLen := geo.PrecisionCompare(length, bestLength, geo.PRECISION)
				improved := cmpLen < 0
				if !improved && cmpLen == 0 {
					afterSymmetry, symErr := placementcost.NodeSymmetry(ctx, c.Vessel, nil)
					if symErr != nil {
						txn.Rollback()
						txn.Clear()
						return changed, symErr
					}
					improved = geo.PrecisionCompare(afterSymmetry, baseSymmetry, geo.PRECISION) > 0
				}
				if improved {
					bestLength = length
					moveClusterSides = true
					moveNodes = false
					moveVessel = false
				}
			} else if !layoutgraph.IsCandidateRejection(err) {
				return changed, err
			}
			txn.Rollback()
			txn.Clear()
		}

		if moveClusterSides {
			txn.AddOp(func() error {
				alignClusterSides(c, horizontally)
				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				return changed, err
			}
			changed = true
		} else if moveNodes {
			txn.AddOp(func() error {
				switch c.Arrangement {
				case layoutgraph.Column:
					alignConnectedNodes(c, false)
				case layoutgraph.Row:
					alignConnectedNodes(c, true)
				}

				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				return changed, err
			}
			changed = true
		} else if moveVessel {
			txn.AddOp(func() error {
				switch c.Arrangement {
				case layoutgraph.Column:
					alignVessel(c, false)
				case layoutgraph.Row:
					alignVessel(c, true)
				}
				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				return changed, err
			}
			changed = true
		}

		if moveClusterSides || moveNodes || moveVessel {
			// after flipping we may need to pull connected nodes closer
			txn.Clear()
			if ownsRollbackState {
				// The first transaction's original graph state is the stage rollback
				// point. Detach before a second refresh could recycle that state as
				// transaction scratch.
				var cloneErr error
				txn, cloneErr = txn.CloneGeometryContext()
				if cloneErr != nil {
					return changed, cloneErr
				}
			}
			if err := txn.UpdateState(); err != nil {
				return changed, err
			}
			txn.AddOp(func() error {
				_, _, err := reduceGapToNeighbors(ctx, c.Vessel, nil, gapReductionOptions{
					axis:                   axisForArrangement(c.Arrangement),
					direction:              forwardDirection,
					attemptRecoverSymmetry: true,
				})
				return err
			})
			if err := txn.Commit(ctx); err != nil {
				if !layoutgraph.IsCandidateRejection(err) {
					return changed, err
				}
			}
		}
	}

	return changed, nil
}

// make clusters horizontal if cluster connections are above or below cluster
func OptimizeClusters(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "OptimizeClustersTransactions")
	if err != nil {
		return false, err
	}
	order := g.ClusterRDFSOrder()
	if len(order) == 0 {
		return false, nil
	}
	return optimizeClustersAtomic(ctx, g, order)
}

func optimizeClustersAtomic(ctx context.Context, g *layoutgraph.Graph, order []*layoutgraph.Node) (bool, error) {
	rollback := &optimizeClustersRollback{graph: g, cellSize: g.CellSize}
	complete := false
	defer func() {
		if !complete {
			rollback.restore()
		}
	}()
	changed := false
	for _, vessel := range order {
		cluster := g.Clusters[vessel]
		changed2, err := optimizeClusterWithRollback(ctx, cluster, false, rollback)
		if err != nil {
			return false, err
		}
		if changed2 {
			changed = true
		}
	}

	complete = true
	return changed, nil
}
