package hierarchy

import (
	"cmp"
	"context"
	"math/rand"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// optimizeDirectedCrossings performs deterministic multi-start crossing
// minimization (alternating top-down / bottom-up barycenter and weighted-median
// sweeps, two-sided adjacent transpose, bounded global sifting, and joint
// adjacent-level untangling) and keeps the lowest-crossing, shortest-span layer
// ordering.
func optimizeDirectedCrossings(ctx context.Context, byLevel map[int][]*placementNode, multiStart bool) error {
	widestLevel := 0
	totalNodes := 0
	for _, nodes := range byLevel {
		widestLevel = max(widestLevel, len(nodes))
		totalNodes += len(nodes)
	}
	if len(byLevel) < 2 || (widestLevel <= 1 && !hasReorderableChildren(byLevel)) {
		return nil
	}
	guard, err := limits.NewWorkGuard(ctx, "DirectedCrossings", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}

	var scratch crossingScratch
	initialOrder := snapshotHierarchyOrder(byLevel)
	bestCrossings, bestLength := totalHierarchyCrossings(byLevel, &scratch)
	bestOrder := snapshotHierarchyOrder(byLevel)

	type startMode int
	const (
		startInitial startMode = iota
		startReverse
		startDFSTopDown
		startDFSBottomUp
		startShuffle
	)
	type startConfig struct {
		mode         startMode
		seed         int64
		reverseSweep bool
		useMedian    bool
	}
	starts := []startConfig{
		{mode: startInitial, reverseSweep: false, useMedian: false},
		{mode: startInitial, reverseSweep: true, useMedian: false},
		{mode: startReverse, reverseSweep: false, useMedian: true},
		{mode: startReverse, reverseSweep: true, useMedian: true},
	}
	if multiStart {
		starts = append(starts,
			startConfig{mode: startDFSTopDown, reverseSweep: false, useMedian: true},
			startConfig{mode: startDFSBottomUp, reverseSweep: true, useMedian: true},
		)
		for seed := int64(1); seed <= 12; seed++ {
			starts = append(starts, startConfig{
				mode:         startShuffle,
				seed:         seed,
				reverseSweep: seed%2 == 0,
				useMedian:    (seed/2)%2 == 0,
			})
		}
	}
	// Keep very large hierarchies fast while still running bidirectional sweeps.
	maxMultiNodes := 160
	maxSiftNodes := 120
	if multiStart {
		maxMultiNodes = 260
		maxSiftNodes = 200
	}
	if totalNodes > maxMultiNodes {
		starts = starts[:2]
	}
	allowSift := totalNodes <= maxSiftNodes && widestLevel <= 40

	for _, cfg := range starts {
		if err := guard.Step(); err != nil {
			return err
		}
		restoreHierarchyOrder(byLevel, initialOrder)
		initializeRanks(byLevel)
		switch cfg.mode {
		case startReverse:
			for level := 0; level < len(byLevel); level++ {
				slices.Reverse(byLevel[level])
			}
		case startDFSTopDown:
			orderLevelsByDFS(byLevel, true)
		case startDFSBottomUp:
			orderLevelsByDFS(byLevel, false)
		case startShuffle:
			rng := rand.New(rand.NewSource(cfg.seed))
			for level := 0; level < len(byLevel); level++ {
				row := byLevel[level]
				rng.Shuffle(len(row), func(i, j int) { row[i], row[j] = row[j], row[i] })
			}
		}
		initializeRanks(byLevel)

		if err := runBidirectionalSweeps(byLevel, cfg.reverseSweep, cfg.useMedian, &scratch, guard); err != nil {
			return err
		}
		if allowSift && totalNodes <= 80 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := globalSifting(byLevel); err != nil {
				return err
			}
		}
		if err := untangleAdjacentLevels(ctx, byLevel); err != nil {
			return err
		}
		if allowSift && totalNodes <= 60 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := globalSifting(byLevel); err != nil {
				return err
			}
		}
		if err := transposeHierarchyLevels(byLevel, &scratch, guard); err != nil {
			return err
		}

		crossings, length := totalHierarchyCrossings(byLevel, &scratch)
		if crossings < bestCrossings ||
			(crossings == bestCrossings && geo.PrecisionCompare(length, bestLength, crossingComparisonPrecision) == -1) {
			bestCrossings = crossings
			bestLength = length
			bestOrder = snapshotHierarchyOrder(byLevel)
			if bestCrossings == 0 {
				break
			}
		}
	}

	restoreHierarchyOrder(byLevel, bestOrder)
	initializeRanks(byLevel)
	if bestCrossings > 0 && allowSift {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := globalSifting(byLevel); err != nil {
			return err
		}
		if err := transposeHierarchyLevels(byLevel, &scratch, guard); err != nil {
			return err
		}
		bestCrossings, _ = totalHierarchyCrossings(byLevel, &scratch)
	}
	if bestCrossings > 0 {
		if err := siftLongEdgeChains(ctx, byLevel, &scratch, guard); err != nil {
			return err
		}
	}
	return guard.Finish()
}

// orderLevelsByDFS reorders each level in deterministic DFS discovery order so
// connected clusters sit contiguously before barycenter/median sweeps begin.
func orderLevelsByDFS(byLevel map[int][]*placementNode, topDown bool) {
	nLevels := len(byLevel)
	if nLevels == 0 {
		return
	}
	visited := make(map[*placementNode]bool)
	ordered := make([][]*placementNode, nLevels)
	var scratch []*placementNode
	var dfs func(*placementNode)
	dfs = func(pn *placementNode) {
		if visited[pn] {
			return
		}
		visited[pn] = true
		ordered[pn.level] = append(ordered[pn.level], pn)
		start := len(scratch)
		add := func(m map[*placementNode]struct{}) {
			for nb := range m {
				for nb.container != nil {
					nb = nb.container
				}
				if nb != pn && !visited[nb] {
					scratch = append(scratch, nb)
				}
			}
		}
		if topDown {
			iterAllDescendants([]*placementNode{pn}, func(desc *placementNode) {
				add(desc.belows)
			})
			iterAllDescendants([]*placementNode{pn}, func(desc *placementNode) {
				add(desc.aboves)
			})
		} else {
			iterAllDescendants([]*placementNode{pn}, func(desc *placementNode) {
				add(desc.aboves)
			})
			iterAllDescendants([]*placementNode{pn}, func(desc *placementNode) {
				add(desc.belows)
			})
		}
		nbs := scratch[start:]
		xsort.Func(nbs, func(a, b *placementNode) int {
			if d := cmp.Compare(a.level, b.level); d != 0 {
				if !topDown {
					return -d
				}
				return d
			}
			return cmp.Compare(a.rank, b.rank)
		})
		for _, nb := range nbs {
			dfs(nb)
		}
		scratch = scratch[:start]
	}
	for i := 0; i < nLevels; i++ {
		lvl := i
		if !topDown {
			lvl = nLevels - 1 - i
		}
		for _, pn := range byLevel[lvl] {
			dfs(pn)
		}
	}
	for lvl := 0; lvl < nLevels; lvl++ {
		copy(byLevel[lvl], ordered[lvl])
	}
}

// siftLongEdgeChains tries moving each multi-rank dummy chain as a rigid unit
// to the outer rails, then polishes with local transposes. Single-level sifting
// cannot escape minima where a long edge sits trapped across 1+ intermediate levels.
func siftLongEdgeChains(ctx context.Context, byLevel map[int][]*placementNode, scratch *crossingScratch, guard *limits.WorkGuard) error {
	totalNodes := 0
	for _, row := range byLevel {
		totalNodes += len(row)
	}
	if totalNodes > 80 {
		return nil
	}
	var chains [][]*placementNode
	seen := make(map[*placementNode]bool)
	for level := 0; level < len(byLevel); level++ {
		for _, pn := range byLevel[level] {
			if !pn.isDummy || !pn.isChainningConnection || seen[pn] {
				continue
			}
			// Find chain head (dummy whose above is non-dummy).
			isHead := true
			for up := range pn.aboves {
				if up.isDummy && up.isChainningConnection {
					isHead = false
					break
				}
			}
			if !isHead {
				continue
			}
			var chain []*placementNode
			cur := pn
			for cur != nil && cur.isDummy && cur.isChainningConnection && !seen[cur] {
				seen[cur] = true
				chain = append(chain, cur)
				var next *placementNode
				for dn := range cur.belows {
					if dn.isDummy && dn.isChainningConnection {
						next = dn
						break
					}
				}
				cur = next
			}
			if len(chain) >= 1 {
				chains = append(chains, chain)
			}
		}
	}
	if len(chains) == 0 || len(chains) > 12 {
		return nil
	}

	bestCrossings, bestLength := totalHierarchyCrossings(byLevel, scratch)
	bestOrder := snapshotHierarchyOrder(byLevel)

	moveChainToSide := func(chain []*placementNode, toRight bool) {
		for _, d := range chain {
			row := byLevel[d.level]
			idx := slices.Index(row, d)
			if idx < 0 {
				continue
			}
			if toRight {
				copy(row[idx:], row[idx+1:])
				row[len(row)-1] = d
			} else {
				copy(row[1:idx+1], row[:idx])
				row[0] = d
			}
		}
		initializeRanks(byLevel)
	}

	// Up to 2 passes so moving chain A can unlock moving chain B (e.g. dual outer rails).
	anyImproved := false
	for pass := 0; pass < 2 && bestCrossings > 0; pass++ {
		improved := false
		for _, chain := range chains {
			if err := guard.Step(); err != nil {
				return err
			}
			for _, toRight := range []bool{false, true} {
				restoreHierarchyOrder(byLevel, bestOrder)
				initializeRanks(byLevel)
				moveChainToSide(chain, toRight)
				if err := transposeHierarchyLevels(byLevel, scratch, guard); err != nil {
					return err
				}

				c, l := totalHierarchyCrossings(byLevel, scratch)
				if c < bestCrossings ||
					(c == bestCrossings && geo.PrecisionCompare(l, bestLength, crossingComparisonPrecision) == -1) {
					bestCrossings = c
					bestLength = l
					bestOrder = snapshotHierarchyOrder(byLevel)
					improved = true
					anyImproved = true
				}
			}
		}
		if !improved {
			break
		}
	}

	restoreHierarchyOrder(byLevel, bestOrder)
	initializeRanks(byLevel)
	if anyImproved && bestCrossings > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := globalSifting(byLevel); err != nil {
			return err
		}
		if err := transposeHierarchyLevels(byLevel, scratch, guard); err != nil {
			return err
		}
	}
	return nil
}

func runBidirectionalSweeps(byLevel map[int][]*placementNode, reverseSweep, useMedian bool, scratch *crossingScratch, guard *limits.WorkGuard) error {
	widestLevel := 0
	var members []*placementNode
	for level := 0; level < len(byLevel); level++ {
		widestLevel = max(widestLevel, len(byLevel[level]))
		iterAllDescendants(byLevel[level], func(n *placementNode) { members = append(members, n) })
	}
	previous := make([]int, len(members))

	bestCrossings, bestLength := totalHierarchyCrossings(byLevel, scratch)
	bestOrder := snapshotHierarchyOrder(byLevel)

	maxPasses := min(24, max(6, widestLevel))
	for pass := 0; pass < maxPasses; pass++ {
		if err := guard.Step(); err != nil {
			return err
		}
		sweepDown := (pass%2 == 0) != reverseSweep
		if sweepDown {
			for level := 1; level < len(byLevel); level++ {
				if err := sweepLevelFixed(byLevel[level], byLevel, true, useMedian, scratch, guard); err != nil {
					return err
				}
			}
		} else {
			for level := len(byLevel) - 2; level >= 0; level-- {
				if err := sweepLevelFixed(byLevel[level], byLevel, false, useMedian, scratch, guard); err != nil {
					return err
				}
			}
		}
		if err := transposeHierarchyLevels(byLevel, scratch, guard); err != nil {
			return err
		}

		crossings, length := totalHierarchyCrossings(byLevel, scratch)
		if crossings < bestCrossings ||
			(crossings == bestCrossings && geo.PrecisionCompare(length, bestLength, crossingComparisonPrecision) == -1) {
			bestCrossings = crossings
			bestLength = length
			bestOrder = snapshotHierarchyOrder(byLevel)
		}

		stable := pass > 1
		for i, node := range members {
			stable = stable && previous[i] == node.rank
			previous[i] = node.rank
		}
		if stable || bestCrossings == 0 {
			break
		}
	}
	restoreHierarchyOrder(byLevel, bestOrder)
	initializeRanks(byLevel)
	return nil
}

func totalHierarchyCrossings(byLevel map[int][]*placementNode, scratch *crossingScratch) (int64, float64) {
	var totalCrossings int64
	var totalLength float64
	for level := 0; level < len(byLevel)-1; level++ {
		segments := scratch.crossLevelSegments(byLevel[level], false, true)
		totalCrossings += scratch.countCrossings(segments)
		totalLength += addLengths(segments)
	}
	return totalCrossings, totalLength
}

func snapshotLevelOrder(byLevel map[int][]*placementNode) map[int][]*placementNode {
	snap := make(map[int][]*placementNode, len(byLevel))
	for level, nodes := range byLevel {
		cp := make([]*placementNode, len(nodes))
		copy(cp, nodes)
		snap[level] = cp
	}
	return snap
}

func restoreLevelOrder(byLevel map[int][]*placementNode, snap map[int][]*placementNode) {
	for level, nodes := range snap {
		copy(byLevel[level], nodes)
	}
}

func sweepLevelFixed(nodes []*placementNode, byLevel map[int][]*placementNode, fromAbove, useMedian bool, scratch *crossingScratch, guard *limits.WorkGuard) error {
	if len(nodes) > 1 {
		sortLevelByFixedNeighbors(nodes, fromAbove, useMedian)
		computeLevelRanks(byLevel[nodes[0].level])
		segments := scratch.crossLevelSegments(nodes, fromAbove, !fromAbove)
		crossings := scratch.countCrossings(segments)
		length := addLengths(segments)
		for j := 0; j < len(nodes)-1; j++ {
			if err := guard.Step(); err != nil {
				return err
			}
			nodes[j], nodes[j+1] = nodes[j+1], nodes[j]
			computeLevelRanks(byLevel[nodes[0].level])
			seg := scratch.crossLevelSegments(nodes, fromAbove, !fromAbove)
			nc := scratch.countCrossings(seg)
			nl := addLengths(seg)
			if nc < crossings || (nc == crossings && geo.PrecisionCompare(nl, length, crossingComparisonPrecision) == -1) {
				crossings = nc
				length = nl
			} else {
				nodes[j], nodes[j+1] = nodes[j+1], nodes[j]
				computeLevelRanks(byLevel[nodes[0].level])
			}
		}
	}
	for _, node := range nodes {
		if len(node.children) > 0 && node.optimizeChildrenCrossings {
			if err := sweepLevelFixed(node.children, byLevel, fromAbove, useMedian, scratch, guard); err != nil {
				return err
			}
		}
	}
	return nil
}

func transposeHierarchyLevels(byLevel map[int][]*placementNode, scratch *crossingScratch, guard *limits.WorkGuard) error {
	for level := 0; level < len(byLevel); level++ {
		if err := transposeLevelTwoSided(byLevel[level], byLevel, scratch, guard); err != nil {
			return err
		}
	}
	return nil
}

func transposeLevelTwoSided(nodes []*placementNode, byLevel map[int][]*placementNode, scratch *crossingScratch, guard *limits.WorkGuard) error {
	if len(nodes) > 1 {
		segments := scratch.crossLevelSegments(nodes, true, true)
		crossings := scratch.countCrossings(segments)
		length := addLengths(segments)
		for pass := 0; pass < 2; pass++ {
			improved := false
			for j := 0; j < len(nodes)-1; j++ {
				if err := guard.Step(); err != nil {
					return err
				}
				nodes[j], nodes[j+1] = nodes[j+1], nodes[j]
				computeLevelRanks(byLevel[nodes[0].level])
				seg := scratch.crossLevelSegments(nodes, true, true)
				nc := scratch.countCrossings(seg)
				nl := addLengths(seg)
				if nc < crossings || (nc == crossings && geo.PrecisionCompare(nl, length, crossingComparisonPrecision) == -1) {
					crossings = nc
					length = nl
					improved = true
				} else {
					nodes[j], nodes[j+1] = nodes[j+1], nodes[j]
					computeLevelRanks(byLevel[nodes[0].level])
				}
			}
			if !improved {
				break
			}
		}
	}
	for _, node := range nodes {
		if len(node.children) > 0 && node.optimizeChildrenCrossings {
			if err := transposeLevelTwoSided(node.children, byLevel, scratch, guard); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasReorderableChildren(byLevel map[int][]*placementNode) bool {
	found := false
	for _, row := range byLevel {
		iterAllDescendants(row, func(pn *placementNode) {
			if len(pn.children) > 1 && pn.optimizeChildrenCrossings {
				found = true
			}
		})
		if found {
			return true
		}
	}
	return false
}

func sortLevelByFixedNeighbors(nodes []*placementNode, useConnectionsAbove, useMedian bool) {
	type entry struct {
		node  *placementNode
		score float64
	}
	connected := make([]entry, 0, len(nodes))
	connectedSlots := make([]int, 0, len(nodes))
	var adjRanks []int
	for i, pn := range nodes {
		adjRanks = adjRanks[:0]
		iterAllDescendants([]*placementNode{pn}, func(desc *placementNode) {
			adj := desc.aboves
			if !useConnectionsAbove {
				adj = desc.belows
			}
			for n := range adj {
				adjRanks = append(adjRanks, n.rank)
			}
		})
		if len(adjRanks) == 0 {
			continue
		}
		var score float64
		if useMedian {
			xsort.Ordered(adjRanks)
			score = weightedMedianRank(adjRanks)
		} else {
			sum := 0
			for _, r := range adjRanks {
				sum += r
			}
			score = float64(sum) / float64(len(adjRanks))
		}
		connected = append(connected, entry{node: pn, score: score})
		connectedSlots = append(connectedSlots, i)
	}
	xsort.StableFunc(connected, func(a, b entry) int {
		switch {
		case a.score < b.score:
			return -1
		case b.score < a.score:
			return 1
		default:
			return 0
		}
	})
	for i, slot := range connectedSlots {
		nodes[slot] = connected[i].node
	}
}

// weightedMedianRank implements Gansner et al. (1993) weighted median for a
// sorted slice of neighbor ranks.
func weightedMedianRank(ranks []int) float64 {
	n := len(ranks)
	if n == 0 {
		return -1
	}
	m := n / 2
	if n%2 == 1 {
		return float64(ranks[m])
	}
	if n == 2 {
		return float64(ranks[0]+ranks[1]) / 2.0
	}
	left := float64(ranks[m-1] - ranks[0])
	right := float64(ranks[n-1] - ranks[m])
	if left+right == 0 {
		return float64(ranks[m-1]+ranks[m]) / 2.0
	}
	return (float64(ranks[m-1])*right + float64(ranks[m])*left) / (left + right)
}
