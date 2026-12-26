package engine

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

type trimmedNodeDelta struct {
	oldBox geo.Box
	newBox geo.Box
	dw, dh float64
}

// TrimPrescaledCandidate clones an already-placed and routed layout, trims only
// the unloaded axes of prescaler-inflated nodes in place (preserving placement
// topology and relative neighbor orientation), collapses reclaimed gaps (for
// ordinary nodes, hierarchies, trees, and enclosing containers), and reroutes.
func TrimPrescaledCandidate(
	ctx context.Context,
	incumbent *layoutgraph.Graph,
	measured *layoutgraph.Graph,
	caps map[layoutgraph.EntityID]placement.AxisPrescale,
	directedMode bool,
) (*layoutgraph.Graph, error) {
	if incumbent == nil || measured == nil || len(caps) == 0 {
		return incumbent, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "TrimPrescaledCandidate")
	if err != nil {
		return nil, err
	}
	g, err := cloneGraphForPlacement(ctx, incumbent)
	if err != nil {
		return nil, err
	}

	measuredByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(measured.Nodes))
	for _, m := range measured.Nodes {
		if m != nil {
			measuredByID[m.ID] = m
		}
	}

	deltas := make(map[*layoutgraph.Node]trimmedNodeDelta)
	trimmedContainer := false
	for _, n := range g.Nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		capSize, ok := caps[n.ID]
		if !ok || n.TopLeft == nil || n.IsContainer() {
			continue
		}
		orig := measuredByID[n.ID]
		if orig == nil {
			continue
		}
		newW := math.Min(n.Width, math.Max(orig.Width, capSize.Width))
		newH := math.Min(n.Height, math.Max(orig.Height, capSize.Height))
		if newW >= n.Width-0.5 && newH >= n.Height-0.5 {
			continue
		}
		oldBox := geo.Box{TopLeft: n.TopLeft.Copy(), Width: n.Width, Height: n.Height}
		dw := n.Width - newW
		dh := n.Height - newH
		dx, dy := math.Round(dw/2), math.Round(dh/2)
		// If n is a tree child (either internal via tr.Parent or a tree root
		// attached via tr.SentinelEdge), anchor its parent-facing edge so it
		// stays aligned with its siblings on the same tree level.
		if tr, ok := g.NodeToTree[n]; ok && tr != nil {
			var p *layoutgraph.Node
			if tr.Parent != nil {
				p = tr.Parent.Node
			} else if tr.SentinelEdge != nil {
				if tr.SentinelEdge.From == n {
					p = tr.SentinelEdge.To
				} else if tr.SentinelEdge.To == n {
					p = tr.SentinelEdge.From
				}
			}
			if p != nil && p.TopLeft != nil {
				if oldBox.TopLeft.Y >= p.TopLeft.Y+p.Height-1 {
					dy = 0
				} else if oldBox.TopLeft.Y+oldBox.Height <= p.TopLeft.Y+1 {
					dy = math.Round(dh)
				} else if oldBox.TopLeft.X >= p.TopLeft.X+p.Width-1 {
					dx = 0
				} else if oldBox.TopLeft.X+oldBox.Width <= p.TopLeft.X+1 {
					dx = math.Round(dw)
				}
			}
		}
		n.TopLeft.X += dx
		n.TopLeft.Y += dy
		n.Width = newW
		n.Height = newH
		placement.SyncPrescaledFont(n, orig)
		deltas[n] = trimmedNodeDelta{
			oldBox: oldBox,
			newBox: geo.Box{TopLeft: n.TopLeft.Copy(), Width: n.Width, Height: n.Height},
			dw:     dw,
			dh:     dh,
		}
		if n.Container != nil {
			trimmedContainer = true
		}
	}
	if len(deltas) == 0 {
		return incumbent, nil
	}

	// Compact inter-rank gaps for any Hierarchy whose nodes shrank along the flow axis.
	compactTrimmedHierarchies(g, deltas)
	// Compact tree root-to-child gaps for any Tree whose root shrank.
	compactTrimmedTrees(g, deltas)

	// Refit enclosing containers bottom-up so gap compaction sees tighter frames.
	if trimmedContainer {
		if err := refitTrimmedContainers(g, guard); err != nil {
			return nil, err
		}
	}

	p := newPipeline(g, 0, false)
	p.resetFullLayoutRouteState()
	g.ComputeCellSize()
	g.ComputeNodeSpacing()
	g.ResetTurnCost()
	g.ResetPlacementCosts()

	if !directedMode {
		if _, err := placement.NormalizeGaps(ctx, g); err != nil {
			return nil, err
		}
		if err := placement.Align(ctx, g); err != nil {
			return nil, err
		}
	}
	if trimmedContainer {
		if err := refitTrimmedContainers(g, guard); err != nil {
			return nil, err
		}
	}

	routeCtx := ctx
	if directedMode {
		routeCtx = routing.WithDirectedFlowOrder(routeCtx)
		if len(g.Edges) <= len(g.Nodes) || (len(g.Edges) <= 25 && len(g.Edges)*5 <= len(g.Nodes)*7) {
			routeCtx = routing.WithDirectedCrossingTurnFloor(routeCtx, 3.5)
		}
		if len(g.Edges) <= 45 {
			routeCtx = routing.WithMultiFlavorHierarchy(routeCtx)
		}
		if enableDirectedFacePorts(g) {
			routeCtx = routing.WithDirectedFacePorts(routeCtx)
		}
	}

	var stages []func(context.Context) error
	if directedMode || len(g.Directions) > 0 {
		stages = []func(context.Context) error{
			p.rescaleStage,
			p.edgeRoutingStage,
			p.simplifyEdgeRoutes,
			p.swapEdgePorts,
			p.balanceEdgeSegments,
			p.fixClusterEdgeBranching,
			p.traceEdgesToShapeBorder,
			p.reorderDuplicates,
			p.binPack,
			p.placeLabels,
			p.nudgeEdgeChannels,
			p.shortcutEdgeRoutes,
			p.placeLabels,
			p.normalizeStage,
		}
	} else {
		stages = []func(context.Context) error{
			p.rescaleStage,
			p.edgeRoutingStage,
			p.crosshatchStage,
			p.dejitterStage,
			p.edgeRoutingStage,
			p.simplifyEdgeRoutes,
			p.swapEdgePorts,
			p.straightEdgesFallback,
			p.balanceEdgeSegments,
			p.fixClusterEdgeBranching,
			p.traceEdgesToShapeBorder,
			p.reorderDuplicates,
			p.binPack,
			p.placeLabels,
			p.nudgeEdgeChannels,
			p.shortcutEdgeRoutes,
			p.normalizeStage,
		}
	}
	for _, stage := range stages {
		if err := routeCtx.Err(); err != nil {
			return nil, err
		}
		if err := stage(routeCtx); err != nil {
			return nil, err
		}
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return g, nil
}

// compactTrimmedHierarchies closes the exact whitespace freed along the flow
// axis when nodes inside a placed Hierarchy shrink, keeping original inter-rank
// gaps intact while preserving 100% of rank structure and alignment.
func compactTrimmedHierarchies(g *layoutgraph.Graph, deltas map[*layoutgraph.Node]trimmedNodeDelta) {
	seen := make(map[*layoutgraph.Hierarchy]bool)
	for _, n := range g.Nodes {
		if _, ok := deltas[n]; !ok {
			continue
		}
		if n.Hierarchy == nil || seen[n.Hierarchy] {
			continue
		}
		seen[n.Hierarchy] = true
		h := n.Hierarchy
		levels := h.Levels()
		if len(levels) < 2 {
			continue
		}
		horizontal := n.ContainerDirection().IsHorizontal()
		// Group nodes by rank level
		byLevel := make(map[int][]*layoutgraph.Node)
		var lvlKeys []int
		for member, lvl := range levels {
			if member == nil || member.TopLeft == nil {
				continue
			}
			if _, ok := byLevel[lvl]; !ok {
				lvlKeys = append(lvlKeys, lvl)
			}
			byLevel[lvl] = append(byLevel[lvl], member)
		}
		if len(lvlKeys) < 2 {
			continue
		}
		// Sort levels in increasing spatial coordinate along flow axis
		rankExtent := func(members []*layoutgraph.Node, useOld bool) (lo, hi float64) {
			lo, hi = math.Inf(1), math.Inf(-1)
			for _, m := range members {
				b := m.Box
				if useOld {
					if d, ok := deltas[m]; ok {
						b = d.oldBox
					}
				}
				if horizontal {
					lo = math.Min(lo, b.TopLeft.X)
					hi = math.Max(hi, b.TopLeft.X+b.Width)
				} else {
					lo = math.Min(lo, b.TopLeft.Y)
					hi = math.Max(hi, b.TopLeft.Y+b.Height)
				}
			}
			return lo, hi
		}
		type rankBand struct {
			lvl          int
			members      []*layoutgraph.Node
			oldLo, oldHi float64
			newLo, newHi float64
		}
		bands := make([]rankBand, 0, len(lvlKeys))
		for _, lvl := range lvlKeys {
			ms := byLevel[lvl]
			olo, ohi := rankExtent(ms, true)
			nlo, nhi := rankExtent(ms, false)
			bands = append(bands, rankBand{lvl: lvl, members: ms, oldLo: olo, oldHi: ohi, newLo: nlo, newHi: nhi})
		}
		// Ranks can start at the same place, and the levels come from a map, so break the
		// tie. Closing up the last rank first leaves fewer connections on top of each other.
		xsort.SharedFunc(bands, func(a, b rankBand) int { return cmp.Or(cmp.Compare(a.oldLo, b.oldLo), b.lvl-a.lvl) })
		// Skip compacting a hierarchy if any rank contains a pinned node or descendant.
		hasPinned := false
		for _, band := range bands {
			for _, m := range band.members {
				if hasFixedPositionInSubtree(g, m) {
					hasPinned = true
					break
				}
			}
			if hasPinned {
				break
			}
		}
		if hasPinned {
			continue
		}
		// Preserve exact original inter-rank gap (oldBand[i].lo - oldBand[i-1].hi)
		shift := 0.0
		prevNewHi := bands[0].newHi
		for i := 1; i < len(bands); i++ {
			origGap := bands[i].oldLo - bands[i-1].oldHi
			if origGap < 0 {
				// Overlapping ranks: don't shift
				prevNewHi = math.Max(prevNewHi, bands[i].newHi+shift)
				continue
			}
			curGap := (bands[i].newLo + shift) - prevNewHi
			if curGap > origGap+0.5 {
				shift -= math.Round(curGap - origGap)
			}
			if shift != 0 {
				for _, m := range bands[i].members {
					if horizontal {
						m.MoveWithChildren(shift, 0)
					} else {
						m.MoveWithChildren(0, shift)
					}
				}
			}
			prevNewHi = bands[i].newHi + shift
		}
	}
}

// compactTrimmedTrees closes the extra gap left between a trimmed tree root and
// its child subtrees when the root shrank along the tree's growth axis.
func compactTrimmedTrees(g *layoutgraph.Graph, deltas map[*layoutgraph.Node]trimmedNodeDelta) {
	for _, root := range g.Nodes {
		info, ok := deltas[root]
		if !ok {
			continue
		}
		if info.dw <= 0.5 && info.dh <= 0.5 {
			continue
		}
		var childTrees []*layoutgraph.Tree
		if tr, ok := g.NodeToTree[root]; ok && tr != nil {
			childTrees = append(childTrees, tr.Children...)
		}
		for _, tr := range g.Trees[root] {
			if tr != nil {
				childTrees = append(childTrees, tr)
			}
		}
		if len(childTrees) == 0 {
			continue
		}
		oldR := info.oldBox.TopLeft.X + info.oldBox.Width
		newR := info.newBox.TopLeft.X + info.newBox.Width
		oldB := info.oldBox.TopLeft.Y + info.oldBox.Height
		newB := info.newBox.TopLeft.Y + info.newBox.Height
		seen := make(map[*layoutgraph.Node]bool)
		// Shift each child subtree by the exact retreat of root's facing edge.
		for _, ch := range childTrees {
			if ch == nil || ch.Node == nil || ch.Node.TopLeft == nil {
				continue
			}
			var dx, dy float64
			if ch.Node.TopLeft.Y >= oldB-1 && newB < oldB-0.5 {
				dy = newB - oldB
			} else if ch.Node.TopLeft.Y+ch.Node.Height <= info.oldBox.TopLeft.Y+1 && info.newBox.TopLeft.Y > info.oldBox.TopLeft.Y+0.5 {
				dy = info.newBox.TopLeft.Y - info.oldBox.TopLeft.Y
			} else if ch.Node.TopLeft.X >= oldR-1 && newR < oldR-0.5 {
				dx = newR - oldR
			} else if ch.Node.TopLeft.X+ch.Node.Width <= info.oldBox.TopLeft.X+1 && info.newBox.TopLeft.X > info.oldBox.TopLeft.X+0.5 {
				dx = info.newBox.TopLeft.X - info.oldBox.TopLeft.X
			}
			if dx == 0 && dy == 0 {
				continue
			}
			subNodes := collectTreeNodes(ch)
			subtreePinned := false
			for _, desc := range subNodes {
				if hasFixedPositionInSubtree(g, desc) {
					subtreePinned = true
					break
				}
			}
			if subtreePinned {
				continue
			}
			for _, desc := range subNodes {
				if !seen[desc] {
					seen[desc] = true
					desc.MoveWithChildren(dx, dy)
				}
			}
		}
	}
}

func hasFixedPositionInSubtree(g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	if n == nil {
		return false
	}
	if n.FixedTopLeft != nil {
		return true
	}
	return hasFixedDescendant(g, n)
}

func hasFixedDescendant(g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	if g == nil || n == nil || !n.IsContainer() {
		return false
	}
	for _, ch := range g.Containers[n] {
		if hasFixedPositionInSubtree(g, ch) {
			return true
		}
	}
	return false
}

// refitTrimmedContainers wraps containers bottom-up while preserving authored
// FixedTopLeft positions. When a pinned container has no pinned descendants, it
// wraps its trimmed children and anchors back onto its original TopLeft.
func refitTrimmedContainers(g *layoutgraph.Graph, guard *limits.WorkGuard) error {
	containers, err := g.ContainerRDFSOrder(nil, guard)
	if err != nil {
		return err
	}
	for _, c := range containers {
		if c == nil || !c.IsContainer() {
			continue
		}
		if c.FixedTopLeft == nil {
			c.WrapChildren()
			continue
		}
		if c.TopLeft == nil || hasFixedDescendant(g, c) {
			continue
		}
		origTL := *c.TopLeft
		c.WrapChildren()
		dx := origTL.X - c.TopLeft.X
		dy := origTL.Y - c.TopLeft.Y
		if dx != 0 || dy != 0 {
			c.MoveWithChildren(dx, dy)
		}
	}
	return nil
}
