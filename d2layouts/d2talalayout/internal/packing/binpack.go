package packing

import (
	"context"
	"fmt"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	subgraphPadding = 20.0
)

// Pack recursively arranges disconnected subgraphs into compact containers.
// Containers may shrink but never grow, and packing may interleave subgraph
// bounding boxes while preserving edge lengths. Hierarchy subgraphs remain
// separate to avoid obstructing routes.
func Pack(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node) error {
	guard, err := newWorkGuard(ctx, limits.MaxBinPackWorkUnits)
	if err != nil {
		return err
	}
	return packAtomic(ctx, g, root, guard)
}

func packAtomic(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, guard *limits.WorkGuard) (err error) {
	if guard == nil {
		return fmt.Errorf("TALA BinPack requires a work guard")
	}
	ctx = layoutgraph.ContextWithTransactionWorkGuard(ctx, guard)
	state := layoutgraph.NewGraphStateSnapshot(layoutgraph.GraphStateSnapshotOptions{
		CaptureEdgeRoutes: true,
	})
	if err := state.UpdateWithWorkGuard(g, guard); err != nil {
		return err
	}
	snapshot := &layoutgraph.Transaction{Graph: g, PriorGraphState: state}
	complete := false
	defer func() {
		if recovered := recover(); recovered != nil {
			snapshot.Rollback()
			panic(recovered)
		}
		if !complete {
			snapshot.Rollback()
		}
	}()
	if err := packGuarded(ctx, g, root, guard, layoutgraph.NewPackingReachability(g)); err != nil {
		return err
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

func binPackHasFixedDescendant(g *layoutgraph.Graph, node *layoutgraph.Node) bool {
	if node == nil {
		return false
	}
	if node.FixedTopLeft != nil {
		return true
	}
	if node.IsContainer() {
		for _, child := range g.Containers[node] {
			if binPackHasFixedDescendant(g, child) {
				return true
			}
		}
	}
	if cluster := g.Clusters[node]; cluster != nil {
		for _, child := range cluster.Nodes {
			if binPackHasFixedDescendant(g, child) {
				return true
			}
		}
	}
	if sequence := g.Sequences[node]; sequence != nil {
		for _, child := range sequence.Nodes {
			if binPackHasFixedDescendant(g, child) {
				return true
			}
		}
	}
	return false
}

func packGuarded(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, guard *limits.WorkGuard, reach *layoutgraph.PackingReachability) error {
	checkCanceled := func() error {
		return guard.Step()
	}
	if err := checkCanceled(); err != nil {
		return err
	}
	edgesPlaced, graphIncidentEdges, err := allEdgesHaveCompleteRoutesGuarded(g, root, guard)
	if err != nil {
		return err
	}

	// Pack more nested before less nested
	for _, n := range g.Containers[root] {
		if err := checkCanceled(); err != nil {
			return err
		}
		if n.IsContainer() {
			if err := packGuarded(ctx, g, n, guard, reach); err != nil {
				return err
			}
		}
	}
	// For this container level, split subgraphs into 3 categories:
	// 0. Fixed nodes and their subgraphs cannot move
	// 1. Cross-container subgraphs (have edges to another container) cannot move
	// 2. Contained subgraphs can move
	var crossContainerSubgraphs []layoutgraph.Nodes
	var containedSubgraphs []layoutgraph.Nodes
	added := make(map[*layoutgraph.Node]struct{})

	// we create the fixedNodesSubgraph first to ensure no subgraph with a fixed node is packed
	// for simplicity we add all nodes to the fixedNodesSubgraph list instead of creating one for each fixed subgraph
	var fixedNodesSubgraph layoutgraph.Nodes
	for _, n := range g.Containers[root] {
		if err := checkCanceled(); err != nil {
			return err
		}
		if !binPackHasFixedDescendant(g, n) {
			continue
		}

		reachable, err := reach.Reachable(n, root, true, nil, guard)
		if err != nil {
			return err
		}
		for _, rn := range reachable {
			if err := guard.Step(); err != nil {
				return err
			}
			if _, was := added[rn]; !was {
				fixedNodesSubgraph = append(fixedNodesSubgraph, rn)
			}
			added[rn] = struct{}{}
		}
	}

	var visitErr error
	shouldVisit := func(n *layoutgraph.Node) bool { return true }
	if root != nil {
		shouldVisit = func(n *layoutgraph.Node) bool {
			if visitErr != nil {
				return false
			}
			var inside bool
			inside, visitErr = binPackIsDescendantOf(n, root, guard)
			return inside
		}
	}

	// 1. get subgraphs contained in root
	// 2. get subgraphs not contained in root
	// 3. filter out subgraphs contained in root from subgraphs not contained in root
	contained := make(map[*layoutgraph.Node]struct{})
	for _, n := range g.Containers[root] {
		if err := checkCanceled(); err != nil {
			return err
		}
		if _, ok := added[n]; ok {
			continue
		}

		reachable, err := reach.Reachable(n, root, true, shouldVisit, guard)
		if err != nil {
			return err
		}
		if visitErr != nil {
			return visitErr
		}
		cross := false
		for _, rn := range reachable {
			if err := guard.Step(); err != nil {
				return err
			}
			if rn.Hierarchy != nil {
				cross = true
				break
			}
			// Reachability follows sibling hints. Preserve the position chosen by
			// the combiner for an attachment in another container.
			if len(rn.Nears) > 0 {
				if err := guard.Add(int64(len(rn.Nears))); err != nil {
					return err
				}
				for near := range rn.Nears {
					if near != nil && near.OwningContainer() != rn.OwningContainer() {
						cross = true
						break
					}
				}
				if cross {
					break
				}
			}
			hasExternalEdge, err := binPackHasExternalConnection(g, rn, root, false, edgesPlaced, guard)
			if err != nil {
				return err
			}
			if hasExternalEdge {
				cross = true
				break
			}
			hasExternalNear, err := binPackHasExternalConnection(g, rn, root, true, false, guard)
			if err != nil {
				return err
			}
			if hasExternalNear {
				cross = true
				break
			}
		}
		if !cross {
			for _, rn := range reachable {
				if err := guard.Step(); err != nil {
					return err
				}
				added[rn] = struct{}{}
				contained[rn] = struct{}{}
			}
			containedSubgraphs = append(containedSubgraphs, layoutgraph.Nodes(reachable))
		}
	}
	for _, n := range g.Containers[root] {
		if err := checkCanceled(); err != nil {
			return err
		}
		if _, ok := added[n]; ok {
			continue
		}
		var filtered []*layoutgraph.Node
		allReachable, err := reach.Reachable(n, root, false, nil, guard)
		if err != nil {
			return err
		}
		for _, rn := range allReachable {
			if err := guard.Step(); err != nil {
				return err
			}
			if _, in := contained[rn]; in {
				continue
			}
			filtered = append(filtered, rn)
		}

		for _, rn := range filtered {
			if err := guard.Step(); err != nil {
				return err
			}
			added[rn] = struct{}{}
		}
		crossContainerSubgraphs = append(crossContainerSubgraphs, layoutgraph.Nodes(filtered))
	}

	if len(containedSubgraphs) == 0 {
		if err := checkCanceled(); err != nil {
			return err
		}
		return nil
	}

	packed := crossContainerSubgraphs
	toPack := containedSubgraphs

	if len(fixedNodesSubgraph) > 0 {
		packed = append(packed, fixedNodesSubgraph)
	}

	rootTL, err := binPackContainerTopLeft(g, root, toPack[0], guard)
	if err != nil {
		return err
	}

	hasBorderLabels := false
	for _, n := range g.Containers[root] {
		if err := guard.Step(); err != nil {
			return err
		}
		if n != nil && n.Label != nil && n.Label.Position.IsBorder() {
			hasBorderLabels = true
			break
		}
	}

	frame, err := newPackingFrame(root, g.Containers[root], len(g.Edges) == 0, guard)
	if err != nil {
		return err
	}
	hasUnscoredFixedDecos := false
	for _, n := range g.Containers[root] {
		if err := guard.Step(); err != nil {
			return err
		}
		if n == nil || frame.canCompareDecorations(n) {
			continue
		}
		if (n.Label != nil && n.Label.PositionFixed() && n.Label.Position.IsOutside()) ||
			(n.HasIconDecoration() && n.Icon.PositionFixed() && n.Icon.Position.IsOutside()) {
			hasUnscoredFixedDecos = true
			break
		}
	}
	originalScore, err := frame.score(layoutgraph.Nodes(g.Containers[root]), guard)
	if err != nil {
		return err
	}
	originalPos := make(map[*layoutgraph.Node]pointerSnapshot[geo.Point])
	var originalPosOrder []*layoutgraph.Node
	originalRoute := make(map[*layoutgraph.Edge][]*geo.Point)
	var originalRouteOrder []*layoutgraph.Edge
	returnIfCanceled := func() error {
		return checkCanceled()
	}

	// Capture each movable subgraph's true original bounding-box top-left
	// before parking, plus a safe dynamic parking offset beyond existing coordinates
	// (accounting for negative coordinates as well as positive extents).
	origSubgraphTLs := make([]geo.Point, len(toPack))
	minCoordX, minCoordY := 0.0, 0.0
	maxCoordX, maxCoordY := 0.0, 0.0
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if n != nil && n.TopLeft != nil {
			if n.TopLeft.X < minCoordX {
				minCoordX = n.TopLeft.X
			}
			if n.TopLeft.Y < minCoordY {
				minCoordY = n.TopLeft.Y
			}
			if rx := n.TopLeft.X + n.Width; rx > maxCoordX {
				maxCoordX = rx
			}
			if by := n.TopLeft.Y + n.Height; by > maxCoordY {
				maxCoordY = by
			}
		}
	}
	parkOffsetX := math.Max(100000, math.Ceil(maxCoordX-minCoordX)+100000)
	parkOffsetY := math.Max(100000, math.Ceil(maxCoordY-minCoordY)+100000)

	for i, ns := range toPack {
		if err := guard.Step(); err != nil {
			return err
		}
		origTL, _, err := packBoundingBox(ns, guard)
		if err != nil {
			return err
		}
		origSubgraphTLs[i] = origTL
		for _, n := range ns {
			if err := guard.Step(); err != nil {
				return err
			}
			if _, exists := originalPos[n]; !exists {
				originalPos[n] = snapshotPointer(n.TopLeft)
				originalPosOrder = append(originalPosOrder, n)
			}
			if edgesPlaced {
				for _, e := range n.Edges {
					if err := guard.Step(); err != nil {
						return err
					}
					if _, exists := originalRoute[e]; exists {
						continue
					}
					route := make([]*geo.Point, 0, len(e.Points))
					for _, p := range e.Points {
						if err := guard.Step(); err != nil {
							return err
						}
						route = append(route, p.Copy())
					}
					originalRoute[e] = route
					originalRouteOrder = append(originalRouteOrder, e)
				}
			}
		}
	}

	// When all subgraphs at this container level are movable (len(packed) == 0),
	// evaluate our multi-strategy global 2D layouts (balanced shelves, skyline,
	// MaxRects) as a competing candidate before the sequential concave packer.
	var best2DOffsets []geo.Point
	best2DScore := worstPackingScore
	best2DEffective := worstPackingScore
	if len(packed) == 0 && len(toPack) >= 2 && len(g.Clusters) == 0 && len(g.Sequences) == 0 {
		var err error
		best2DOffsets, best2DScore, best2DEffective, err = evaluateBinPack2DLayouts(
			ctx, g, root, rootTL, toPack, originalPos, originalPosOrder, originalRoute, frame, edgesPlaced, hasUnscoredFixedDecos, guard,
		)
		if err != nil {
			return err
		}
		// Inside a container whose movable children are all single edge-free
		// direct children (no multi-node concave subgraphs or self-edge loops
		// to interlock) and whose pre-pack layout has no decoration overlaps or
		// authored-frame excess, the 2D layout portfolio is authoritative.
		// Skipping the greedy sequential corner packer preserves row-major
		// declaration order and enforces evaluateBinPack2DLayouts' padded
		// container bounds.
		if root != nil && originalScore.decorationBodyOverlaps == 0 && originalScore.decorationPairs == 0 && originalScore.excessArea == 0 {
			flatConvex, err := allSingleEdgeFreeRootChild(toPack, root, guard)
			if err != nil {
				return err
			}
			if flatConvex {
				if best2DOffsets == nil || !best2DScore.usable() || best2DScore.compare(originalScore) > 0 {
					return guard.Finish()
				}
				// Apply the 2D layout only when its raw score strictly improves
				// on originalScore; on exact ties (== 0), preserve the original
				// child positions while still letting container wrapping shrink
				// an oversized container tightly around its children.
				if best2DScore.compare(originalScore) < 0 {
					if err := applyBinPack2DOffsets(containedSubgraphs, best2DOffsets, edgesPlaced, originalPos, guard); err != nil {
						return err
					}
				}
				canMoveLeft, canMoveRight, canMoveTop, canMoveBottom, err := binPackMovableSides(root, edgesPlaced, guard)
				if err != nil {
					return err
				}
				if err := binPackWrapAndValidateContainer(
					g, root, edgesPlaced, graphIncidentEdges,
					canMoveLeft, canMoveRight, canMoveTop, canMoveBottom,
					originalPos, originalPosOrder, originalRouteOrder, originalRoute, guard,
				); err != nil {
					return err
				}
				return guard.Finish()
			}
		}
	}

	// Move out of the way for sequential concave-aware corner packing.
	for _, ns := range toPack {
		if err := guard.Step(); err != nil {
			return err
		}
		for _, n := range ns {
			if err := guard.Step(); err != nil {
				return err
			}
			n.Translate(parkOffsetX, parkOffsetY)
		}
	}

	toPackOrigTL := origSubgraphTLs
	if len(packed) == 0 {
		currTL, _, err := packBoundingBox(toPack[0], guard)
		if err != nil {
			return err
		}
		offsetX := rootTL.X - currTL.X
		offsetY := rootTL.Y - currTL.Y
		for _, n := range toPack[0] {
			if err := guard.Step(); err != nil {
				return err
			}
			n.Translate(offsetX, offsetY)
		}
		if edgesPlaced {
			if err := translateSubgraphRoutes(toPack[0], originalPos, guard); err != nil {
				return err
			}
		}
		packed = []layoutgraph.Nodes{toPack[0]}
		toPack = toPack[1:]
		toPackOrigTL = toPackOrigTL[1:]
	}
	if err := returnIfCanceled(); err != nil {
		return err
	}

	var packedRootChildren layoutgraph.Nodes
	var packedSegments []*geo.Segment
	// If edges are already placed, use their actual routes (orthogonal & diagonal).
	// Otherwise consider multiple possible good routes.
	if edgesPlaced {
		var edges []*layoutgraph.Edge
		unique := make(map[*layoutgraph.Edge]struct{})
		for _, ns := range packed {
			if err := guard.Step(); err != nil {
				return err
			}
			for _, n := range ns {
				if err := guard.Step(); err != nil {
					return err
				}
				if n == root {
					continue
				}
				inside, err := binPackIsDescendantOf(n, root, guard)
				if err != nil {
					return err
				}
				if !inside {
					continue
				}
				for _, e := range n.Edges {
					if err := guard.Step(); err != nil {
						return err
					}
					if _, ok := unique[e]; !ok {
						unique[e] = struct{}{}
						edges = append(edges, e)
					}
				}
			}
		}
		segs, err := routedEdgeSegmentsAll(layoutgraph.Edges(edges), guard)
		if err != nil {
			return err
		}
		for _, s := range segs {
			if err := guard.Step(); err != nil {
				return err
			}
			packedSegments = append(packedSegments, &s.Segment)
		}
		for _, ns := range packed {
			if err := guard.Step(); err != nil {
				return err
			}
			for _, n := range ns {
				if err := guard.Step(); err != nil {
					return err
				}
				if n.Container == root {
					packedRootChildren = append(packedRootChildren, n)
				}
			}
		}
	} else {
		packedSegments = make([]*geo.Segment, 0, len(packed[0])*10)
		for _, ns := range packed {
			if err := guard.Step(); err != nil {
				return err
			}
			for _, n := range ns {
				if err := guard.Step(); err != nil {
					return err
				}
				if n.Container == root {
					packedRootChildren = append(packedRootChildren, n)
				}
			}
			// We only care about segments of packed nodes that are descendants of root.
			var filtered layoutgraph.Nodes
			for _, n := range ns {
				if err := guard.Step(); err != nil {
					return err
				}
				if n == root {
					continue
				}
				inside, err := binPackIsDescendantOf(n, root, guard)
				if err != nil {
					return err
				}
				if inside {
					filtered = append(filtered, n)
				}
			}
			segments, err := estimateRouteSegments(filtered, g, guard)
			if err != nil {
				return err
			}
			for _, segment := range segments {
				if err := guard.Step(); err != nil {
					return err
				}
				packedSegments = append(packedSegments, segment)
			}
		}
	}

	occupied := make(map[geo.Point]struct{})

	canMoveLeft, canMoveRight, canMoveTop, canMoveBottom, err := binPackMovableSides(root, edgesPlaced, guard)
	if err != nil {
		return err
	}

	failed := false
	var ordering candidateOrdering
	// Each commit consumes its candidate before the next component.
	// Keep point values and reuse the deduplication table between components.
	var candidates, placementCandidates []geo.Point
	set := make(map[geo.Point]struct{})

	for len(toPack) > 0 {
		if err := returnIfCanceled(); err != nil {
			return err
		}
		candidates = candidates[:0]
		clear(set)
		addCandidate := func(p geo.Point) {
			if _, ok := set[p]; !ok {
				candidates = append(candidates, p)
				set[p] = struct{}{}
			}
		}
		hierarchyBoxes, err := binPackHierarchyBoxes(packed, guard)
		if err != nil {
			return err
		}

		addCandidate(geo.Point{X: rootTL.X, Y: rootTL.Y})

		packedTLX := math.Inf(1)
		packedTLY := math.Inf(1)
		for _, ns := range packed {
			if err := guard.Step(); err != nil {
				return err
			}
			tl, _, err := packBoundingBox(ns, guard)
			if err != nil {
				return err
			}
			packedTLX = math.Min(packedTLX, tl.X)
			packedTLY = math.Min(packedTLY, tl.Y)
			canPlaceWithin := ns[0].Hierarchy == nil
			placementCandidates, err = placementCandidatesGuarded(placementCandidates[:0], ns, root, canPlaceWithin, edgesPlaced, guard)
			if err != nil {
				return err
			}
			for _, p := range placementCandidates {
				if err := guard.Step(); err != nil {
					return err
				}
				if _, ok := occupied[p]; ok {
					continue
				}
				insideHierarchy, err := binPackPointInHierarchy(hierarchyBoxes, &p, guard)
				if err != nil {
					return err
				}
				if insideHierarchy {
					continue
				}
				addCandidate(p)
			}
		}

		currPacking := toPack[0]
		toPack = toPack[1:]
		currOrigTL := toPackOrigTL[0]
		toPackOrigTL = toPackOrigTL[1:]

		currPackingTL, currPackingBR, err := packFixedBoundingBox(currPacking, guard)
		if err != nil {
			return err
		}
		currPackingWidth := currPackingBR.X - currPackingTL.X
		currPackingHeight := currPackingBR.Y - currPackingTL.Y

		if canMoveTop {
			addCandidate(geo.Point{X: packedTLX, Y: packedTLY - currPackingHeight - subgraphPadding})
		}
		if canMoveLeft {
			addCandidate(geo.Point{X: packedTLX - currPackingWidth - subgraphPadding, Y: packedTLY})
		}
		if canMoveTop && canMoveLeft {
			addCandidate(geo.Point{X: packedTLX - currPackingWidth - subgraphPadding, Y: packedTLY - currPackingHeight - subgraphPadding})
		}
		// Add left/above/right-aligned/bottom-aligned candidates relative to each
		// packed subgraph, honoring occupied points, hierarchy exclusions, movement
		// constraints, and table gaps.
		addFilteredCandidate := func(p geo.Point) error {
			if _, ok := occupied[p]; ok {
				return nil
			}
			insideHierarchy, err := binPackPointInHierarchy(hierarchyBoxes, &p, guard)
			if err != nil {
				return err
			}
			if !insideHierarchy {
				addCandidate(p)
			}
			return nil
		}
		currGapX := subgraphPadding
		for _, n := range currPacking {
			if err := guard.Step(); err != nil {
				return err
			}
			if n.Container == root && n.IsTable() {
				currGapX = layoutgraph.TableNodeGap
				break
			}
		}
		for _, ns := range packed {
			if err := guard.Step(); err != nil {
				return err
			}
			var directInRoot layoutgraph.Nodes
			nsGapX := currGapX
			for _, n := range ns {
				if err := guard.Step(); err != nil {
					return err
				}
				if n.Container == root {
					directInRoot = append(directInRoot, n)
					if n.IsTable() {
						nsGapX = layoutgraph.TableNodeGap
					}
				}
			}
			if len(directInRoot) == 0 {
				continue
			}
			nsTL, nsBR, err := packFixedBoundingBox(directInRoot, guard)
			if err != nil {
				return err
			}
			var positions [6]geo.Point
			rel := positions[:0]
			if canMoveTop {
				rel = append(rel,
					geo.Point{X: nsTL.X, Y: nsTL.Y - currPackingHeight - subgraphPadding},
					geo.Point{X: nsBR.X - currPackingWidth, Y: nsTL.Y - currPackingHeight - subgraphPadding},
				)
			}
			if canMoveLeft {
				rel = append(rel,
					geo.Point{X: nsTL.X - currPackingWidth - nsGapX, Y: nsTL.Y},
					geo.Point{X: nsTL.X - currPackingWidth - nsGapX, Y: nsBR.Y - currPackingHeight},
				)
			}
			if canMoveRight {
				rel = append(rel, geo.Point{X: nsBR.X + nsGapX, Y: nsBR.Y - currPackingHeight})
			}
			if canMoveBottom {
				rel = append(rel, geo.Point{X: nsBR.X - currPackingWidth, Y: nsBR.Y + subgraphPadding})
			}
			for _, p := range rel {
				if err := addFilteredCandidate(p); err != nil {
					return err
				}
			}
		}

		// True original top-left of this subgraph (rather than arbitrary member positions).
		addCandidate(currOrigTL)

		txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{
			IgnoreContainerEscape: true,
			AffectEdgeRoutes:      edgesPlaced,
		})
		if err != nil {
			return err
		}

		currTL, _, err := packBoundingBox(currPacking, guard)
		if err != nil {
			return err
		}
		packedWithCurr := make(layoutgraph.Nodes, 0, len(packedRootChildren)+len(currPacking))
		for _, node := range packedRootChildren {
			if err := guard.Step(); err != nil {
				return err
			}
			packedWithCurr = append(packedWithCurr, node)
		}
		for _, node := range currPacking {
			if err := guard.Step(); err != nil {
				return err
			}
			if node.Container == root {
				packedWithCurr = append(packedWithCurr, node)
			}
		}
		candidateFrame, err := frame.forCandidates(packedRootChildren, currPacking, root, guard)
		if err != nil {
			return err
		}
		bestScore := worstPackingScore

		// evaluate commits currPacking's translation to p and runs the checks
		// that follow it; for a valid position it reports the packing's score
		// there. The transaction is rolled back either way.
		evaluate := func(p *geo.Point) (score packingScore, valid bool, err error) {
			txn.Clear()
			txn.AddOp(func() error {
				offsetX := p.X - currTL.X
				offsetY := p.Y - currTL.Y
				for _, n := range currPacking {
					if err := guard.Step(); err != nil {
						return err
					}
					n.Translate(offsetX, offsetY)
				}
				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				if layoutgraph.IsCandidateRejection(err) {
					return packingScore{}, false, nil
				}
				if canceledErr := checkCanceled(); canceledErr != nil {
					return packingScore{}, false, canceledErr
				}
				return packingScore{}, false, err
			}
			// Not allowed to expand out of containers
			if root != nil {
				tl, br, err := packBoundingBox(packedWithCurr, guard)
				if err != nil {
					txn.Rollback()
					return packingScore{}, false, err
				}
				w, h := br.X-tl.X, br.Y-tl.Y
				innerBox := root.InnerBox()
				if w > innerBox.Width || h > innerBox.Height {
					txn.Rollback()
					return packingScore{}, false, nil
				}
			}
			if !edgesPlaced {
				// Not allowed for any node to go into the bounding box of a placed hierarchy
				is := false
				for _, n := range currPacking {
					tl, br, err := packNodeBoundingBox(n, nil, guard)
					if err != nil {
						txn.Rollback()
						return packingScore{}, false, err
					}
					overlapsHierarchy, err := binPackBoxOverlapsHierarchy(hierarchyBoxes, tl, br, guard)
					if err != nil {
						txn.Rollback()
						return packingScore{}, false, err
					}
					if overlapsHierarchy {
						is = true
						break
					}
				}
				if is {
					txn.Rollback()
					return packingScore{}, false, nil
				}
			}
			if hasBorderLabels {
				borderCollide, err := borderLabelsCollide(currPacking, packedRootChildren, root, guard)
				if err != nil {
					txn.Rollback()
					return packingScore{}, false, err
				}
				if borderCollide {
					txn.Rollback()
					return packingScore{}, false, nil
				}
			}
			if hasUnscoredFixedDecos {
				decoCollide, err := fixedOutsideDecosCollide(currPacking, packedRootChildren, root, guard)
				if err != nil {
					txn.Rollback()
					return packingScore{}, false, err
				}
				if decoCollide {
					txn.Rollback()
					return packingScore{}, false, nil
				}
			}
			blocked, err := blocksRoutesWithModeGuarded(
				g, currPacking, packed, packedSegments, edgesPlaced, originalPos, guard,
			)
			if err != nil {
				txn.Rollback()
				return packingScore{}, false, err
			}
			if blocked {
				txn.Rollback()
				return packingScore{}, false, nil
			}
			score, err = candidateFrame.score(packedWithCurr, guard)
			txn.Rollback()
			if err != nil {
				return packingScore{}, false, err
			}
			return score, true, nil
		}

		// The chosen position is the valid candidate with the lowest score,
		// the first in candidate order among equal scores.
		var bestCandidate *geo.Point
		ordered, err := ordering.prepare(txn, g, candidates, currPacking, currTL, packedWithCurr, candidateFrame, guard)
		if err != nil {
			return err
		}
		if ordered {
			for _, k := range ordering.order {
				trial := ordering.trials[k]
				if err := returnIfCanceled(); err != nil {
					return err
				}
				p := &candidates[trial.index]
				score, valid, err := evaluate(p)
				if err != nil {
					return err
				}
				if !valid {
					continue
				}
				if score != trial.score {
					ordered = false
					break
				}
				bestScore = score
				bestCandidate = p
				break
			}
		}
		if !ordered {
			bestScore = worstPackingScore
			bestCandidate = nil
			for j := range candidates {
				p := &candidates[j]
				if err := returnIfCanceled(); err != nil {
					return err
				}
				score, valid, err := evaluate(p)
				if err != nil {
					return err
				}
				if valid && score.usable() && score.compare(bestScore) < 0 {
					bestScore = score
					bestCandidate = p
				}
			}
		}
		if err := returnIfCanceled(); err != nil {
			return err
		}

		if bestCandidate == nil {
			txn.Release()
			failed = true
			break
		}

		txn.Clear()
		txn.AddOp(func() error {
			offsetX := bestCandidate.X - currTL.X
			offsetY := bestCandidate.Y - currTL.Y
			for _, n := range currPacking {
				if err := guard.Step(); err != nil {
					return err
				}
				n.Translate(offsetX, offsetY)
			}
			if edgesPlaced {
				if err := translateSubgraphRoutes(currPacking, originalPos, guard); err != nil {
					return err
				}
			}
			return nil
		})
		if err := txn.Commit(ctx); err != nil {
			if canceledErr := checkCanceled(); canceledErr != nil {
				return canceledErr
			}
			return err
		}
		txn.Release()
		occupied[*bestCandidate] = struct{}{}

		for _, node := range currPacking {
			if err := guard.Step(); err != nil {
				return err
			}
			if node.Container == root {
				packedRootChildren = append(packedRootChildren, node)
			}
		}
		packed = append(packed, currPacking)

		if edgesPlaced {
			var edges []*layoutgraph.Edge
			unique := make(map[*layoutgraph.Edge]struct{})
			for _, n := range currPacking {
				if err := guard.Step(); err != nil {
					return err
				}
				if n == root {
					continue
				}
				inside, err := binPackIsDescendantOf(n, root, guard)
				if err != nil {
					return err
				}
				if !inside {
					continue
				}
				for _, e := range n.Edges {
					if err := guard.Step(); err != nil {
						return err
					}
					if _, ok := unique[e]; !ok {
						unique[e] = struct{}{}
						edges = append(edges, e)
					}
				}
			}
			segs, err := routedEdgeSegmentsAll(layoutgraph.Edges(edges), guard)
			if err != nil {
				return err
			}
			for _, s := range segs {
				if err := guard.Step(); err != nil {
					return err
				}
				packedSegments = append(packedSegments, &s.Segment)
			}
		} else {
			var filtered layoutgraph.Nodes
			for _, n := range currPacking {
				if err := guard.Step(); err != nil {
					return err
				}
				if n == root {
					continue
				}
				inside, err := binPackIsDescendantOf(n, root, guard)
				if err != nil {
					return err
				}
				if inside {
					filtered = append(filtered, n)
				}
			}

			segments, err := estimateRouteSegments(filtered, g, guard)
			if err != nil {
				return err
			}
			for _, segment := range segments {
				if err := guard.Step(); err != nil {
					return err
				}
				packedSegments = append(packedSegments, segment)
			}
		}
	}
	if err := returnIfCanceled(); err != nil {
		return err
	}

	var afterBinPackScore packingScore
	if failed {
		afterBinPackScore = worstPackingScore
	} else {
		afterBinPackScore, err = frame.score(layoutgraph.Nodes(g.Containers[root]), guard)
		if err != nil {
			return err
		}
	}
	if !failed && edgesPlaced && afterBinPackScore.compare(originalScore) < 0 {
		// A wire can cross this container or canvas with both endpoints elsewhere.
		// Its geometry stays fixed during this pack.
		failed, err = packedLeavesBlockFixedRoutes(g, originalPosOrder, originalPos, originalRoute, guard)
		if err != nil {
			return err
		}
		if failed {
			afterBinPackScore = worstPackingScore
		}
	}

	// Compare the multi-strategy 2D layout (if found) against the sequential
	// concave packing result. Require the true raw score best2DScore to strictly
	// improve on originalScore so a discounted aligned 2D candidate can never
	// displace a winning sequential layout and then fail the final acceptance check.
	use2D := best2DOffsets != nil && best2DScore.usable() && best2DScore.compare(originalScore) < 0 &&
		(failed || !afterBinPackScore.usable() || best2DEffective.compare(afterBinPackScore) < 0)

	if use2D {
		// Restore original state cleanly, then apply the winning 2D offsets.
		if err := restoreOriginalPackState(g, originalPosOrder, originalPos, originalRouteOrder, originalRoute, guard); err != nil {
			return err
		}
		if err := applyBinPack2DOffsets(containedSubgraphs, best2DOffsets, edgesPlaced, originalPos, guard); err != nil {
			return err
		}
		afterBinPackScore = best2DScore
		failed = false
	}

	if failed || !afterBinPackScore.usable() || afterBinPackScore.compare(originalScore) >= 0 {
		if err := restoreOriginalPackState(g, originalPosOrder, originalPos, originalRouteOrder, originalRoute, guard); err != nil {
			return err
		}
		// When packing tied (e.g. dissolved fused sequence steps on Pass 2),
		// keep the original node arrangement instead of churning ties, but
		// still let the container wrap expand if its children's labels now
		// need more room than the pre-dissolution container box provided.
		if failed || root == nil || root.Cluster != nil || !afterBinPackScore.usable() || afterBinPackScore.compare(originalScore) > 0 {
			return guard.Finish()
		}
	}

	if err := binPackWrapAndValidateContainer(
		g, root, edgesPlaced, graphIncidentEdges,
		canMoveLeft, canMoveRight, canMoveTop, canMoveBottom,
		originalPos, originalPosOrder, originalRouteOrder, originalRoute, guard,
	); err != nil {
		return err
	}
	return guard.Finish()
}

func binPackMovableSides(
	root *layoutgraph.Node,
	edgesPlaced bool,
	guard *limits.WorkGuard,
) (canMoveLeft, canMoveRight, canMoveTop, canMoveBottom bool, err error) {
	canMoveLeft, canMoveRight, canMoveTop, canMoveBottom = true, true, true, true
	if !edgesPlaced || root == nil {
		return canMoveLeft, canMoveRight, canMoveTop, canMoveBottom, nil
	}
	for _, e := range root.Edges {
		if err := guard.Step(); err != nil {
			return false, false, false, false, err
		}
		var seg *geo.Segment
		if e.From == root {
			seg = geo.NewSegment(e.Points[0], e.Points[1])
		} else {
			seg = geo.NewSegment(e.Points[len(e.Points)-1], e.Points[len(e.Points)-2])
		}
		if seg.Start.Y == seg.End.Y {
			if seg.Start.X < seg.End.X {
				canMoveRight = false
			}
			if seg.Start.X > seg.End.X {
				canMoveLeft = false
			}
		} else if seg.Start.X == seg.End.X {
			if seg.Start.Y < seg.End.Y {
				canMoveBottom = false
			}
			if seg.Start.Y > seg.End.Y {
				canMoveTop = false
			}
		} else {
			// It's a diagonal line, can't risk any movement
			return false, false, false, false, nil
		}
	}
	return canMoveLeft, canMoveRight, canMoveTop, canMoveBottom, nil
}

func applyBinPack2DOffsets(
	containedSubgraphs []layoutgraph.Nodes,
	offsets []geo.Point,
	edgesPlaced bool,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	guard *limits.WorkGuard,
) error {
	for i, ns := range containedSubgraphs {
		if err := guard.Step(); err != nil {
			return err
		}
		dx, dy := offsets[i].X, offsets[i].Y
		for _, n := range ns {
			if err := guard.Step(); err != nil {
				return err
			}
			n.Translate(dx, dy)
		}
		if edgesPlaced {
			if err := translateSubgraphRoutes(ns, originalPos, guard); err != nil {
				return err
			}
		}
	}
	return nil
}

func binPackWrapAndValidateContainer(
	g *layoutgraph.Graph,
	root *layoutgraph.Node,
	edgesPlaced bool,
	graphIncidentEdges []*layoutgraph.Edge,
	canMoveLeft, canMoveRight, canMoveTop, canMoveBottom bool,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	originalPosOrder []*layoutgraph.Node,
	originalRouteOrder []*layoutgraph.Edge,
	originalRoute map[*layoutgraph.Edge][]*geo.Point,
	guard *limits.WorkGuard,
) error {
	if root == nil {
		return nil
	}
	if root.Cluster != nil {
		// The cluster sets this container's size, so the packed children have
		// to fit the box as it is.
		innerBox := root.InnerBox()
		for _, child := range g.Containers[root] {
			if err := guard.Step(); err != nil {
				return err
			}
			if !layoutgraph.Covers(innerBox, &child.Box) {
				return restoreOriginalPackState(g, originalPosOrder, originalPos, originalRouteOrder, originalRoute, guard)
			}
		}
		return nil
	}
	// record state to revert to if fitting to the children's packed position causes a bad state
	// we need to save positions of packed children not in toPack
	descendants, err := g.AllDescendantNodesWithWorkGuard(root, true, guard)
	if err != nil {
		return err
	}
	for _, node := range descendants {
		if err := guard.Step(); err != nil {
			return err
		}
		if _, in := originalPos[node]; !in {
			originalPos[node] = snapshotPointer(node.TopLeft)
			originalPosOrder = append(originalPosOrder, node)
		}
	}

	rootX := root.TopLeft.X
	rootY := root.TopLeft.Y
	rootWidth, rootHeight := root.Width, root.Height
	originalRootBox := geo.Box{
		TopLeft: geo.NewPoint(rootX, rootY),
		Width:   rootWidth,
		Height:  rootHeight,
	}

	if err := binPackWrapChildren(root, guard); err != nil {
		return err
	}
	routedContainerHandled := false
	if edgesPlaced {
		decision, err := binPackCanUseRoutedContainerBox(
			g, root, &originalRootBox, graphIncidentEdges, guard,
		)
		if err != nil {
			return err
		}
		switch decision {
		case routedContainerDeferToSideConstraints:
		case routedContainerUseProposedBox:
			routedContainerHandled = true
		case routedContainerKeepOriginalBox:
			routedContainerHandled = true
			root.TopLeft.X = rootX
			root.TopLeft.Y = rootY
			root.Width = rootWidth
			root.Height = rootHeight
		default:
			return fmt.Errorf("TALA BinPack received an invalid routed-container decision")
		}
	}
	if !routedContainerHandled {
		// Preserve each immovable border coordinate independently instead of
		// resetting width/height after shifting TopLeft.
		newLeft := root.TopLeft.X
		newRight := root.TopLeft.X + root.Width
		newTop := root.TopLeft.Y
		newBottom := root.TopLeft.Y + root.Height
		if !canMoveLeft {
			newLeft = rootX
		}
		if !canMoveRight {
			newRight = rootX + rootWidth
		}
		if !canMoveTop {
			newTop = rootY
		}
		if !canMoveBottom {
			newBottom = rootY + rootHeight
		}
		root.TopLeft.X = newLeft
		root.TopLeft.Y = newTop
		root.Width = newRight - newLeft
		root.Height = newBottom - newTop
		if root.Shape.AspectRatio1() {
			size := math.Max(root.Width, root.Height)
			root.Width = size
			root.Height = size
		}
	}

	childrenFit := root.Width > 0 && root.Height > 0
	if childrenFit {
		innerBox := root.InnerBox()
		for _, child := range g.Containers[root] {
			if err := guard.Step(); err != nil {
				return err
			}
			if !layoutgraph.Covers(innerBox, &child.Box) {
				childrenFit = false
				break
			}
		}
	}
	badState := false
	if childrenFit {
		badState, err = g.IsBadStateWithWorkGuard(root, nil, false, guard)
		if err != nil {
			return err
		}
	}
	if !childrenFit || badState {
		if err := restoreOriginalPackState(g, originalPosOrder, originalPos, originalRouteOrder, originalRoute, guard); err != nil {
			return err
		}
		root.TopLeft.X = rootX
		root.TopLeft.Y = rootY
		root.Width = rootWidth
		root.Height = rootHeight
	}
	return nil
}

// nodeTopDecorationOverhang returns how far node's outside-top or border-top
// label or outside-top icon extends above node.TopLeft.Y (matching
// packNodeBounds and expandBorderLabelBounds). Self-edge loop offsets and
// 3d/multiple modifier offsets are excluded so only top decorations trigger
// row body-top alignment.
func nodeTopDecorationOverhang(node *layoutgraph.Node) float64 {
	if node == nil || node.TopLeft == nil {
		return 0
	}
	top := node.TopLeft.Y
	if node.Label != nil {
		if node.Label.Position.IsOutside() {
			labelTL := packOutsideLabelTopLeft(node, node.Label.Position, node.Label.Width, node.Label.Height, true)
			if labelTL.Y < node.TopLeft.Y {
				top = math.Min(top, math.Floor(labelTL.Y-float64(label.PADDING)))
			}
		} else if node.Label.Position.IsBorder() {
			if labelTL := node.LabelTopLeft(node.Label.Position, node.Label.Width, node.Label.Height); labelTL != nil && labelTL.Y < node.TopLeft.Y {
				top = math.Min(top, math.Floor(labelTL.Y-float64(label.PADDING)))
			}
		}
	}
	if node.Icon != nil && !node.IsImage() && node.Icon.Position.IsOutside() {
		iconSize := node.OutsideIconReserve()
		iconTL := packOutsideLabelTopLeft(node, node.Icon.Position, iconSize, iconSize, false)
		outsidePadding := 2. * label.PADDING
		top = math.Min(top, math.Floor(iconTL.Y-outsidePadding))
	}
	if node.TopLeft.Y > top {
		return node.TopLeft.Y - top
	}
	return 0
}

// allSingleEdgeFreeRootChild reports whether every subgraph in subgraphs is a
// single direct child of root with no edges (including self-edges), so each
// movable item is a simple convex box with no multi-node concave corners or
// loop overhangs to interlock.
func allSingleEdgeFreeRootChild(subgraphs []layoutgraph.Nodes, root *layoutgraph.Node, guard *limits.WorkGuard) (bool, error) {
	for _, ns := range subgraphs {
		if err := guard.Step(); err != nil {
			return false, err
		}
		direct := 0
		for _, n := range ns {
			if err := guard.Step(); err != nil {
				return false, err
			}
			if n == nil {
				return false, nil
			}
			if n.Container == root {
				if len(n.Edges) > 0 {
					return false, nil
				}
				direct++
				if direct > 1 {
					return false, nil
				}
			}
		}
		if direct != 1 {
			return false, nil
		}
	}
	return true, nil
}

func restoreOriginalPackState(
	g *layoutgraph.Graph,
	originalPosOrder []*layoutgraph.Node,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	originalRouteOrder []*layoutgraph.Edge,
	originalRoute map[*layoutgraph.Edge][]*geo.Point,
	guard *limits.WorkGuard,
) error {
	for _, node := range originalPosOrder {
		if err := guard.Step(); err != nil {
			return err
		}
		node.TopLeft = originalPos[node].restore()
	}
	if err := binPackSyncClusters(g, guard); err != nil {
		return err
	}
	if err := binPackSyncSequences(g, guard); err != nil {
		return err
	}
	for _, edge := range originalRouteOrder {
		if err := guard.Step(); err != nil {
			return err
		}
		route := originalRoute[edge]
		for i, p := range route {
			if err := guard.Step(); err != nil {
				return err
			}
			edge.Points[i].X = p.X
			edge.Points[i].Y = p.Y
		}
	}
	return nil
}

func translateSubgraphRoutes(
	nodes layoutgraph.Nodes,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	guard *limits.WorkGuard,
) error {
	moved := make(map[*layoutgraph.Edge]struct{})
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		dx := n.TopLeft.X - originalPos[n].value.X
		dy := n.TopLeft.Y - originalPos[n].value.Y
		if dx == 0 && dy == 0 {
			continue
		}
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return err
			}
			if _, ok := moved[e]; ok {
				continue
			}
			moved[e] = struct{}{}
			for _, p := range e.Points {
				if err := guard.Step(); err != nil {
					return err
				}
				p.X += dx
				p.Y += dy
			}
		}
	}
	return nil
}

// evaluateBinPack2DLayouts generates global 2D layouts for a fully movable
// container level and validates the top candidates via request transactions,
// container fit checks, and route-clearance checks. Always leaves g unchanged.
func evaluateBinPack2DLayouts(
	ctx context.Context,
	g *layoutgraph.Graph,
	root *layoutgraph.Node,
	rootTL *geo.Point,
	subgraphs []layoutgraph.Nodes,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	originalPosOrder []*layoutgraph.Node,
	originalRoute map[*layoutgraph.Edge][]*geo.Point,
	frame packingFrame,
	edgesPlaced bool,
	hasUnscoredFixedDecos bool,
	guard *limits.WorkGuard,
) ([]geo.Point, packingScore, packingScore, error) {
	n := len(subgraphs)
	items := make([]packItem, n)
	itemTLs := make([]geo.Point, n)
	for i, ns := range subgraphs {
		if err := guard.Step(); err != nil {
			return nil, worstPackingScore, worstPackingScore, err
		}
		tl, br, err := packBoundingBox(ns, guard)
		if err != nil {
			return nil, worstPackingScore, worstPackingScore, err
		}
		minBodyTop := math.Inf(1)
		gapX := subgraphPadding
		for _, node := range ns {
			if err := guard.Step(); err != nil {
				return nil, worstPackingScore, worstPackingScore, err
			}
			if node.Container == root {
				if node.TopLeft != nil && node.TopLeft.Y < minBodyTop {
					minBodyTop = node.TopLeft.Y
				}
				expandBorderLabelBounds(node, &tl, &br)
				if node.IsTable() {
					gapX = layoutgraph.TableNodeGap
				}
			}
		}
		topOverhang := 0.0
		if !math.IsInf(minBodyTop, 0) {
			for _, node := range ns {
				if err := guard.Step(); err != nil {
					return nil, worstPackingScore, worstPackingScore, err
				}
				if node.Container != root || node.TopLeft == nil {
					continue
				}
				if over := nodeTopDecorationOverhang(node); over > 0 {
					// Measure only the portion of the decoration that actually
					// extends above the subgraph's topmost body edge.
					if eff := minBodyTop - (node.TopLeft.Y - over); eff > topOverhang {
						topOverhang = eff
					}
				}
			}
		}
		itemTLs[i] = tl
		items[i] = packItem{
			index:       i,
			width:       br.X - tl.X,
			height:      br.Y - tl.Y,
			gapX:        gapX,
			gapY:        subgraphPadding,
			topOverhang: topOverhang,
		}
	}

	maxW, maxH := math.Inf(1), math.Inf(1)
	var anchor geo.Point
	if root != nil {
		innerBox := root.InnerBox()
		padX := frame.containerPadding.Left() + frame.containerPadding.Right()
		padY := frame.containerPadding.Top() + frame.containerPadding.Bottom()
		maxW = innerBox.Width - padX
		maxH = innerBox.Height - padY
		if maxW <= 0 || maxH <= 0 {
			return nil, worstPackingScore, worstPackingScore, nil
		}
		if rootTL != nil {
			anchor = *rootTL
		} else {
			anchor = geo.Point{
				X: innerBox.TopLeft.X + frame.containerPadding.Left(),
				Y: innerBox.TopLeft.Y + frame.containerPadding.Top(),
			}
		}
	} else {
		canvasTL, _, err := packBoundingBox(layoutgraph.Nodes(g.Containers[nil]), guard)
		if err != nil {
			return nil, worstPackingScore, worstPackingScore, err
		}
		anchor = canvasTL
	}

	layouts, err := generatePackLayouts(items, frame, maxW, maxH, 6, guard)
	if err != nil {
		return nil, worstPackingScore, worstPackingScore, err
	}
	if len(layouts) == 0 {
		return nil, worstPackingScore, worstPackingScore, nil
	}

	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{
		IgnoreContainerEscape: true,
		AffectEdgeRoutes:      edgesPlaced,
	})
	if err != nil {
		return nil, worstPackingScore, worstPackingScore, err
	}
	defer txn.Release()

	var bestOffsets []geo.Point
	bestScore := worstPackingScore
	bestEffective := worstPackingScore

	for _, cand := range layouts {
		if err := guard.Step(); err != nil {
			return nil, worstPackingScore, worstPackingScore, err
		}
		offsets := make([]geo.Point, n)
		for i := range subgraphs {
			offsets[i] = geo.Point{
				X: anchor.X + cand.positions[i].X - itemTLs[i].X,
				Y: anchor.Y + cand.positions[i].Y - itemTLs[i].Y,
			}
		}

		txn.Clear()
		txn.AddOp(func() error {
			for i, ns := range subgraphs {
				dx, dy := offsets[i].X, offsets[i].Y
				for _, node := range ns {
					if err := guard.Step(); err != nil {
						return err
					}
					node.Translate(dx, dy)
				}
			}
			return nil
		})
		if err := txn.Commit(ctx); err != nil {
			if layoutgraph.IsCandidateRejection(err) {
				continue
			}
			if canceledErr := guard.Step(); canceledErr != nil {
				return nil, worstPackingScore, worstPackingScore, canceledErr
			}
			return nil, worstPackingScore, worstPackingScore, err
		}

		valid := true
		if root != nil {
			tl, br, err := packBoundingBox(layoutgraph.Nodes(g.Containers[root]), guard)
			if err != nil {
				txn.Rollback()
				return nil, worstPackingScore, worstPackingScore, err
			}
			if br.X-tl.X > maxW+1e-6 || br.Y-tl.Y > maxH+1e-6 {
				valid = false
			}
		}
		if valid && hasUnscoredFixedDecos {
			for i := 0; i < len(subgraphs) && valid; i++ {
				for j := i + 1; j < len(subgraphs) && valid; j++ {
					decoCollide, err := fixedOutsideDecosCollide(subgraphs[i], subgraphs[j], root, guard)
					if err != nil {
						txn.Rollback()
						return nil, worstPackingScore, worstPackingScore, err
					}
					if decoCollide {
						valid = false
					}
				}
			}
		}
		if valid && edgesPlaced {
			blocked, err := packedLeavesBlockFixedRoutes(g, originalPosOrder, originalPos, originalRoute, guard)
			if err != nil {
				txn.Rollback()
				return nil, worstPackingScore, worstPackingScore, err
			}
			if blocked {
				valid = false
			}
		}
		if valid && edgesPlaced {
			// Ensure no translated routed edge of one moving subgraph cuts across another.
			blocked, err := movingSubgraphRoutesCollide(subgraphs, originalPos, guard)
			if err != nil {
				txn.Rollback()
				return nil, worstPackingScore, worstPackingScore, err
			}
			if blocked {
				valid = false
			}
		}

		var sc packingScore
		if valid {
			sc, err = frame.score(layoutgraph.Nodes(g.Containers[root]), guard)
			if err != nil {
				txn.Rollback()
				return nil, worstPackingScore, worstPackingScore, err
			}
		}
		txn.Rollback()

		if !valid || !sc.usable() {
			continue
		}
		effective := sc
		effective.footprint = scaleCandidateFootprint(effective.footprint, cand.reordered, cand.aligned, cand.columnMajor)
		if bestOffsets == nil || effective.compare(bestEffective) < 0 {
			bestOffsets = offsets
			bestScore = sc
			bestEffective = effective
		}
	}
	return bestOffsets, bestScore, bestEffective, nil
}

func movingSubgraphRoutesCollide(
	subgraphs []layoutgraph.Nodes,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	guard *limits.WorkGuard,
) (bool, error) {
	routes := make([][]*geo.Segment, len(subgraphs))
	for i, ns := range subgraphs {
		segs, err := translatedRoutedSegments(ns, originalPos, guard)
		if err != nil {
			return false, err
		}
		if len(segs) == 0 {
			continue
		}
		routes[i] = segs
		for j, other := range subgraphs {
			if i == j {
				continue
			}
			for _, seg := range segs {
				if met, err := meetsRoute(seg, routes[j], guard); err != nil || met {
					return met, err
				}
			}
			for _, node := range other {
				for _, seg := range segs {
					if err := guard.Step(); err != nil {
						return false, err
					}
					if node.OverlapsLine(seg.Start, seg.End, layoutgraph.NodeGap) {
						return true, nil
					}
				}
			}
		}
	}
	return false, nil
}

// meetsRoute reports whether a wire crosses, touches or runs along a route of
// another subgraph.
func meetsRoute(a *geo.Segment, route []*geo.Segment, guard *limits.WorkGuard) (bool, error) {
	for _, b := range route {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if math.Max(a.Start.X, a.End.X) < math.Min(b.Start.X, b.End.X) || math.Max(b.Start.X, b.End.X) < math.Min(a.Start.X, a.End.X) ||
			math.Max(a.Start.Y, a.End.Y) < math.Min(b.Start.Y, b.End.Y) || math.Max(b.Start.Y, b.End.Y) < math.Min(a.Start.Y, a.End.Y) {
			continue
		}
		// Two axis-aligned segments meet wherever their bounding boxes do.
		if (a.Start.X == a.End.X || a.Start.Y == a.End.Y) && (b.Start.X == b.End.X || b.Start.Y == b.End.Y) || a.Intersects(*b) {
			return true, nil
		}
	}
	return false, nil
}

// Check the proposed positions once, before accepting a routed compaction.
// originalRoutes contains exactly the edges translated with the moving nodes.
func packedLeavesBlockFixedRoutes(g *layoutgraph.Graph, nodes layoutgraph.Nodes, originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point], originalRoutes map[*layoutgraph.Edge][]*geo.Point, guard *limits.WorkGuard) (bool, error) {
	for _, node := range nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if node.IsContainer() || node.IsInvisible || *node.TopLeft == originalPos[node].value {
			continue
		}
		for _, edge := range g.Edges {
			if err := guard.Step(); err != nil {
				return false, err
			}
			if _, moves := originalRoutes[edge]; moves {
				continue
			}
			for i := 1; i < len(edge.Points); i++ {
				if err := guard.Step(); err != nil {
					return false, err
				}
				if node.PassesThrough(edge.Points[i-1], edge.Points[i]) {
					return true, nil
				}
			}
		}
	}
	return false, guard.Finish()
}

func fixedOutsideDecosCollide(moving, stationary layoutgraph.Nodes, root *layoutgraph.Node, guard *limits.WorkGuard) (bool, error) {
	var movingDirect, stationaryDirect []*layoutgraph.Node
	for _, n := range moving {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if n != nil && n.TopLeft != nil && n.Container == root {
			movingDirect = append(movingDirect, n)
		}
	}
	for _, n := range stationary {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if n != nil && n.TopLeft != nil && n.Container == root {
			stationaryDirect = append(stationaryDirect, n)
		}
	}
	movingDecos, err := subgraphFixedDecorations(movingDirect, guard)
	if err != nil {
		return false, err
	}
	stationaryDecos, err := subgraphFixedDecorations(stationaryDirect, guard)
	if err != nil {
		return false, err
	}
	if len(movingDecos) == 0 && len(stationaryDecos) == 0 {
		return false, nil
	}
	movingBodies := make([]geo.Box, len(movingDirect))
	for i, n := range movingDirect {
		movingBodies[i] = n.Box
	}
	stationaryBodies := make([]geo.Box, len(stationaryDirect))
	for i, n := range stationaryDirect {
		stationaryBodies[i] = n.Box
	}
	if len(movingDecos) > 0 {
		if hit, err := boxesOverlapShifted(movingDecos, 0, 0, stationaryBodies, guard); err != nil || hit {
			return hit, err
		}
		if len(stationaryDecos) > 0 {
			if hit, err := boxesOverlapShifted(movingDecos, 0, 0, stationaryDecos, guard); err != nil || hit {
				return hit, err
			}
		}
	}
	if len(stationaryDecos) > 0 {
		if hit, err := boxesOverlapShifted(movingBodies, 0, 0, stationaryDecos, guard); err != nil || hit {
			return hit, err
		}
	}
	return false, nil
}

func borderLabelsCollide(moving, stationary layoutgraph.Nodes, root *layoutgraph.Node, guard *limits.WorkGuard) (bool, error) {
	boxWithBorder := func(n *layoutgraph.Node) geo.Box {
		tl := geo.Point{X: n.TopLeft.X, Y: n.TopLeft.Y}
		br := geo.Point{X: math.Round(tl.X + n.Width), Y: math.Round(tl.Y + n.Height)}
		expandBorderLabelBounds(n, &tl, &br)
		return geo.Box{TopLeft: geo.NewPoint(tl.X, tl.Y), Width: br.X - tl.X, Height: br.Y - tl.Y}
	}
	for _, a := range moving {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if a == nil || a.TopLeft == nil || a.Container != root {
			continue
		}
		aHas := a.Label != nil && a.Label.Position.IsBorder()
		aBox := boxWithBorder(a)
		for _, b := range stationary {
			if err := guard.Step(); err != nil {
				return false, err
			}
			if b == nil || b.TopLeft == nil || b.Container != root {
				continue
			}
			if !aHas && (b.Label == nil || !b.Label.Position.IsBorder()) {
				continue
			}
			bBox := boxWithBorder(b)
			if aBox.TopLeft.X < bBox.TopLeft.X+bBox.Width &&
				aBox.TopLeft.X+aBox.Width > bBox.TopLeft.X &&
				aBox.TopLeft.Y < bBox.TopLeft.Y+bBox.Height &&
				aBox.TopLeft.Y+aBox.Height > bBox.TopLeft.Y {
				return true, nil
			}
		}
	}
	return false, nil
}

// placementCandidatesGuarded returns the candidate points in the graph that are
// suitable to pack more nodes/subgraphs at.
func placementCandidatesGuarded(
	candidatePoints []geo.Point,
	nodes layoutgraph.Nodes,
	root *layoutgraph.Node,
	considerWithin, edgesPlaced bool,
	guard *limits.WorkGuard,
) ([]geo.Point, error) {
	var inContainer layoutgraph.Nodes
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		// Avoid placement points that'd move into different container
		if n.Container != root {
			continue
		}
		inContainer = append(inContainer, n)
	}
	if considerWithin {
		for _, n := range inContainer {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			ntl, nbr, err := packNodeBoundingBox(n, inContainer, guard)
			if err != nil {
				return nil, err
			}
			expandBorderLabelBounds(n, &ntl, &nbr)
			sideDelta := subgraphPadding
			if n.IsTable() {
				sideDelta = layoutgraph.TableNodeGap
			}
			if edgesPlaced {
				candidatePoints = append(candidatePoints, geo.Point{X: nbr.X + sideDelta, Y: ntl.Y})
				candidatePoints = append(candidatePoints, geo.Point{X: ntl.X, Y: nbr.Y + subgraphPadding})
				candidatePoints = append(candidatePoints, geo.Point{X: nbr.X + sideDelta, Y: nbr.Y + subgraphPadding})
				candidatePoints = append(candidatePoints, geo.Point{X: nbr.X + sideDelta, Y: nbr.Y})
			} else {
				// Avoid placement points that are likely to cause obstructions
				hasRight := false
				hasBottom := false
				hasBottomRight := false
				for _, e := range n.Edges {
					if err := guard.Step(); err != nil {
						return nil, err
					}
					adj := n.Adjacent(e)
					switch n.Orientation(adj) {
					case geo.Left:
						hasRight = true
					case geo.Top:
						hasBottom = true
					case geo.TopLeft:
						hasBottomRight = true
					}
					if hasRight && hasBottom && hasBottomRight {
						break
					}
				}

				if !hasRight {
					candidatePoints = append(candidatePoints, geo.Point{X: nbr.X + sideDelta, Y: ntl.Y})
				}
				if !hasBottom {
					candidatePoints = append(candidatePoints, geo.Point{X: ntl.X, Y: nbr.Y + subgraphPadding})
				}
				if !hasBottomRight {
					candidatePoints = append(candidatePoints, geo.Point{X: nbr.X + sideDelta, Y: nbr.Y + subgraphPadding})
					candidatePoints = append(candidatePoints, geo.Point{X: nbr.X + sideDelta, Y: nbr.Y})
				}
			}
		}
	}

	graphTL, graphBR, err := packFixedBoundingBox(inContainer, guard)
	if err != nil {
		return nil, err
	}

	candidatePoints = append(candidatePoints,
		geo.Point{X: graphBR.X + subgraphPadding, Y: graphTL.Y},
		geo.Point{X: graphTL.X, Y: graphBR.Y + subgraphPadding},
		geo.Point{X: graphBR.X + subgraphPadding, Y: graphBR.Y + subgraphPadding},
		geo.Point{X: graphBR.X + subgraphPadding, Y: graphBR.Y},
		geo.Point{X: graphBR.X, Y: graphTL.Y},
		geo.Point{X: graphBR.X, Y: graphBR.Y},
		geo.Point{X: graphTL.X, Y: graphBR.Y},
	)
	return candidatePoints, guard.Finish()
}

// blocksRoutesWithModeGuarded checks if the given `packing` placement overlaps
// with desired routes in `packed`, if `packed` nodes overlap with routes in
// `packing`, or if routes of the two meet.
func blocksRoutesWithModeGuarded(
	g *layoutgraph.Graph,
	packing layoutgraph.Nodes,
	packed []layoutgraph.Nodes,
	packedSegments []*geo.Segment,
	edgesPlaced bool,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	guard *limits.WorkGuard,
) (bool, error) {
	if guard == nil {
		return false, fmt.Errorf("TALA BinPack route check requires a work guard")
	}
	var packingSegments []*geo.Segment
	var err error
	if edgesPlaced && originalPos != nil {
		packingSegments, err = translatedRoutedSegments(packing, originalPos, guard)
	} else {
		packingSegments, err = estimateRouteSegments(packing, g, guard)
	}
	if err != nil {
		return false, err
	}

	// On a large board most of `packed` is out of reach of any one position.
	// Pass over it in single steps, not one for each node and wire of `packing`.
	const reach = layoutgraph.NodeGap + 1
	tl, br, err := packBoundingBox(packing, guard)
	if err != nil {
		return false, err
	}
	for _, seg := range packingSegments {
		tl.X, br.X = math.Min(tl.X, math.Min(seg.Start.X, seg.End.X)), math.Max(br.X, math.Max(seg.Start.X, seg.End.X))
		tl.Y, br.Y = math.Min(tl.Y, math.Min(seg.Start.Y, seg.End.Y)), math.Max(br.Y, math.Max(seg.Start.Y, seg.End.Y))
	}
	area := geo.Segment{Start: &tl, End: &br}

	// check if `packed` nodes could block routes in `packing`
	for _, nodes := range packed {
		if err := guard.Step(); err != nil {
			return false, err
		}
		for _, n := range nodes {
			if err := guard.Step(); err != nil {
				return false, err
			}
			if n.TopLeft.X-br.X >= reach || tl.X-n.TopLeft.X-n.Width >= reach || n.TopLeft.Y-br.Y >= reach || tl.Y-n.TopLeft.Y-n.Height >= reach {
				continue
			}
			for _, seg := range packingSegments {
				if err := guard.Step(); err != nil {
					return false, err
				}
				if n.OverlapsLine(seg.Start, seg.End, layoutgraph.NodeGap) {
					if err := guard.Finish(); err != nil {
						return false, err
					}
					return true, nil
				}
			}
		}
	}
	// check if `packing` could block or meet routes in `packed`
	for _, seg := range packedSegments {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if !seg.Overlaps(area, true, reach) || !seg.Overlaps(area, false, reach) {
			continue
		}
		for _, n := range packing {
			if err := guard.Step(); err != nil {
				return false, err
			}
			if n.OverlapsLine(seg.Start, seg.End, layoutgraph.NodeGap) {
				return true, guard.Finish()
			}
		}
		if met, err := meetsRoute(seg, packingSegments, guard); err != nil || met {
			return met, err
		}
	}
	return false, guard.Finish()
}

// translatedRoutedSegments builds the actual routed segments of a moving
// subgraph translated by each node's current displacement from originalPos.
func translatedRoutedSegments(
	nodes layoutgraph.Nodes,
	originalPos map[*layoutgraph.Node]pointerSnapshot[geo.Point],
	guard *limits.WorkGuard,
) ([]*geo.Segment, error) {
	var segments []*geo.Segment
	seen := make(map[*layoutgraph.Edge]struct{})
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		orig, ok := originalPos[n]
		if !ok || n.TopLeft == nil {
			continue
		}
		dx := n.TopLeft.X - orig.value.X
		dy := n.TopLeft.Y - orig.value.Y
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if _, exists := seen[e]; exists {
				continue
			}
			seen[e] = struct{}{}
			for i := 0; i < len(e.Points)-1; i++ {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				a, b := e.Points[i], e.Points[i+1]
				if a == nil || b == nil {
					return nil, invariant.New("BinPack routed segment scan encountered a nil point")
				}
				segments = append(segments, geo.NewSegment(
					geo.NewPoint(a.X+dx, a.Y+dy),
					geo.NewPoint(b.X+dx, b.Y+dy),
				))
			}
		}
	}
	return segments, guard.Finish()
}

// estimateRouteSegments generates all L-shaped and S-shaped estimates between
// connected nodes, sharing the complete BinPack operation's guard.
func estimateRouteSegments(
	nodes layoutgraph.Nodes,
	g *layoutgraph.Graph,
	guard *limits.WorkGuard,
) ([]*geo.Segment, error) {
	segments := make([]*geo.Segment, 0, len(nodes)*6)
	unique := make(map[*layoutgraph.Edge]struct{})
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if _, exists := unique[e]; exists {
				continue
			}
			unique[e] = struct{}{}
			edgeSegments, err := estimateEdgeSegments(e, g, guard)
			if err != nil {
				return nil, err
			}
			segments = append(segments, edgeSegments...)
		}
	}
	return segments, guard.Finish()
}

// routedEdgeSegmentsAll collects all routed edge segments (horizontal,
// vertical, and diagonal) so routed packing never places a node onto a
// diagonal straight-line fallback route.
func routedEdgeSegmentsAll(edges layoutgraph.Edges, guard *limits.WorkGuard) ([]*layoutgraph.EdgeSegment, error) {
	out := make([]*layoutgraph.EdgeSegment, 0)
	for _, edge := range edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if edge == nil {
			return nil, invariant.New("BinPack routed segment scan encountered a nil edge")
		}
		for index := 0; index < len(edge.Points)-1; index++ {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			first, second := edge.Points[index], edge.Points[index+1]
			if first == nil || second == nil {
				return nil, invariant.New("BinPack routed segment scan encountered a nil point")
			}
			if first.X == second.X && first.Y == second.Y {
				continue
			}
			start, end := first, second
			if first.Y == second.Y && first.X > second.X {
				start, end = second, first
			} else if first.X == second.X && first.Y > second.Y {
				start, end = second, first
			}
			out = append(out, layoutgraph.NewEdgeSegment(start, end, edge))
		}
	}
	return out, guard.Finish()
}

// estimateEdgeSegments generates horizontal and vertical segments for the given edge.
func estimateEdgeSegments(e *layoutgraph.Edge, g *layoutgraph.Graph, guard *limits.WorkGuard) ([]*geo.Segment, error) {
	if err := guard.Step(); err != nil {
		return nil, err
	}
	if e == nil || e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil {
		return nil, invariant.New("BinPack segment estimate encountered an incomplete edge")
	}
	o := e.From.Orientation(e.To)

	// Short straight lines count too: a gap too small for a whole subgraph can
	// still take one of its nodes.
	if !o.IsDiagonal() && !e.From.IsClusterVessel() && !e.To.IsClusterVessel() {
		if o.IsHorizontal() || o.IsVertical() {
			return []*geo.Segment{geo.NewSegment(e.From.Center(), e.To.Center())}, nil
		}
		return nil, nil
	}

	clusterEndpoints := func(c *layoutgraph.Cluster) []*geo.Point {
		center := c.Vessel.Center()
		tl, br := c.Vessel.BoundingBox(nil)
		if c.Arrangement == layoutgraph.Row {
			return []*geo.Point{geo.NewPoint(tl.X, center.Y), geo.NewPoint(br.X, center.Y)}
		}
		if c.Arrangement == layoutgraph.Column {
			return []*geo.Point{geo.NewPoint(center.X, tl.Y), geo.NewPoint(center.X, br.Y)}
		}
		return nil
	}
	segments := make([]*geo.Segment, 0, 6)
	var fromPoints []*geo.Point
	var toPoints []*geo.Point
	if e.From.IsClusterVessel() {
		fromPoints = clusterEndpoints(g.Clusters[e.From])
	} else {
		fromPoints = []*geo.Point{e.From.Center()}
	}
	if e.To.IsClusterVessel() {
		toPoints = clusterEndpoints(g.Clusters[e.To])
	} else {
		toPoints = []*geo.Point{e.To.Center()}
	}

	for _, from := range fromPoints {
		for _, to := range toPoints {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			// L-shaped estimate
			segments = append(segments, geo.NewSegment(from, geo.NewPoint(from.X, to.Y)))
			segments = append(segments, geo.NewSegment(geo.NewPoint(from.X, to.Y), to))
			segments = append(segments, geo.NewSegment(from, geo.NewPoint(to.X, from.Y)))
			segments = append(segments, geo.NewSegment(geo.NewPoint(to.X, from.Y), to))
			// S-shaped estimate
			midX := math.Round((from.X + to.X) / 2.)
			segments = append(segments, geo.NewSegment(geo.NewPoint(midX, from.Y), geo.NewPoint(midX, to.Y)))
			midY := math.Round((from.Y + to.Y) / 2.)
			segments = append(segments, geo.NewSegment(geo.NewPoint(from.X, midY), geo.NewPoint(to.X, midY)))
		}
	}

	return segments, guard.Finish()
}
