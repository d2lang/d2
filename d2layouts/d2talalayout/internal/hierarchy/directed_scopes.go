package hierarchy

import (
	"cmp"
	"context"
	"maps"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// DirectedScopeOptions configures one scoped directed-layout trial.
type DirectedScopeOptions struct {
	Compact               bool
	LatestRanks           bool
	AlignEndpoints        bool
	EnableFacePorts       bool
	SplitCyclicContainers bool
	Measured              map[layoutgraph.EntityID]*layoutgraph.Node
	FixedSize             map[layoutgraph.EntityID]bool
}

// PlaceDirectedScopes lays out the direct children of every scope (root or
// container) that explicitly sets a direction, proceeding bottom-up so inner
// containers retain their own independent layout and dimensions. Scopes without
// an explicit direction are never forced into an ancestor's direction.
func PlaceDirectedScopes(
	ctx context.Context,
	g *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	authoredNears map[layoutgraph.EntityID]bool,
	opts DirectedScopeOptions,
) (bool, error) {
	if len(g.Directions) == 0 {
		return false, nil
	}
	if err := layoutgraph.Validate(ctx, "PlaceDirectedScopes", g); err != nil {
		return false, err
	}
	guard, err := limits.NewWorkGuard(ctx, "DirectedScopes", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, err
	}

	p := directedScopePlacer{
		g:             g,
		guard:         guard,
		declOrder:     declOrder,
		authoredNears: authoredNears,
		measured:      opts.Measured,
		opts:          opts,
	}
	changed, repackedBanks, err := p.visit(ctx, nil)
	if err != nil {
		return false, err
	}
	if err := guard.Finish(); err != nil {
		return false, err
	}
	clearRepackedBankMetadata(g, repackedBanks)
	return changed, nil
}

// clearRepackedBankMetadata removes stale cluster and hierarchy references for
// leaves inside port-bank and hybrid directed-bank containers that were
// repacked by a committed directed parent scope. Because those containers have
// Direction == NONE, their leaves would otherwise retain pre-directed cluster
// or hierarchy metadata that conflicts with their repacked positions.
func clearRepackedBankMetadata(g *layoutgraph.Graph, banks []*layoutgraph.Node) {
	if len(banks) == 0 {
		return
	}
	cleared := make(map[*layoutgraph.Node]bool)
	for _, bank := range banks {
		for _, k := range g.Containers[bank] {
			if prev := k.Hierarchy; prev != nil {
				delete(prev.Levels(), k)
				k.Hierarchy = nil
			}
			k.Cluster = nil
			cleared[k] = true
		}
	}
	if len(cleared) == 0 || len(g.Clusters) == 0 {
		return
	}
	var deletedVessels []*layoutgraph.Node
	for vessel, c := range g.Clusters {
		if c == nil {
			delete(g.Clusters, vessel)
			vessel.UnmarkClusterVessel()
			deletedVessels = append(deletedVessels, vessel)
			continue
		}
		nodes := c.Nodes[:0]
		for _, n := range c.Nodes {
			if !cleared[n] {
				nodes = append(nodes, n)
			}
		}
		c.Nodes = nodes
		if len(c.Nodes) == 0 {
			delete(g.Clusters, vessel)
			vessel.UnmarkClusterVessel()
			deletedVessels = append(deletedVessels, vessel)
		}
	}
	g.DetachClusterVesselReferences(deletedVessels...)
}

type directedScopePlacer struct {
	g             *layoutgraph.Graph
	guard         *limits.WorkGuard
	declOrder     map[layoutgraph.EntityID]int
	authoredNears map[layoutgraph.EntityID]bool
	measured      map[layoutgraph.EntityID]*layoutgraph.Node
	opts          DirectedScopeOptions
}

func (p *directedScopePlacer) orderOf(id layoutgraph.EntityID) int {
	if idx, ok := p.declOrder[id]; ok {
		return idx
	}
	return math.MaxInt
}

func (p *directedScopePlacer) canRefitContainer(parent *layoutgraph.Node, children []*layoutgraph.Node) bool {
	if parent == nil {
		return true
	}
	if parent.Sequence != nil || parent.IsInvisible || parent.FixedTopLeft != nil || p.authoredNears[parent.ID] {
		return false
	}
	for _, child := range children {
		if child.FixedTopLeft != nil || p.authoredNears[child.ID] {
			return false
		}
		for _, desc := range p.g.AllDescendantNodes(child, false) {
			if desc.FixedTopLeft != nil || p.authoredNears[desc.ID] {
				return false
			}
		}
	}
	return true
}

func (p *directedScopePlacer) visit(ctx context.Context, parent *layoutgraph.Node) (bool, []*layoutgraph.Node, error) {
	if err := p.guard.Step(); err != nil {
		return false, nil, err
	}
	children := p.g.Containers[parent]
	if len(children) == 0 {
		return false, nil, nil
	}

	parentDir := p.g.Direction(parent)
	canRefit := p.canRefitContainer(parent, children)
	type childSnap struct {
		child  *layoutgraph.Node
		origTL geo.Point
		snap   []nodePosSnap
	}
	var grown []childSnap
	changedChildren := make(map[*layoutgraph.Node]bool)
	changedOrigTL := make(map[*layoutgraph.Node]geo.Point)
	childRepacked := make(map[*layoutgraph.Node][]*layoutgraph.Node)
	needSnap := len(children) > 1 || (parent != nil && !canRefit)
	var origRects map[*layoutgraph.Node]effectiveRect
	var immovableSiblings map[*layoutgraph.Node]bool
	if len(children) > 1 && canRefit {
		origRects = make(map[*layoutgraph.Node]effectiveRect, len(children))
		immovableSiblings = make(map[*layoutgraph.Node]bool, len(children))
		for _, child := range children {
			if err := p.guard.Step(); err != nil {
				return false, nil, err
			}
			if r, ok := nodeEffectiveRect(child); ok {
				origRects[child] = r
			}
			imm, err := p.isImmovableSibling(child)
			if err != nil {
				return false, nil, err
			}
			immovableSiblings[child] = imm
		}
	}
	for _, child := range children {
		if !child.IsContainer() || child.TopLeft == nil {
			continue
		}
		origW, origH := child.Width, child.Height
		origTL := *child.TopLeft
		var snap []nodePosSnap
		if needSnap {
			snap = snapshotSubtree(p.g, child)
		}
		ch, rep, err := p.visit(ctx, child)
		if err != nil {
			return false, nil, err
		}
		if !ch {
			continue
		}
		changedChildren[child] = true
		changedOrigTL[child] = origTL
		if len(rep) > 0 {
			childRepacked[child] = rep
		}
		if needSnap && (child.Width > origW+1 || child.Height > origH+1) {
			grown = append(grown, childSnap{child: child, origTL: origTL, snap: snap})
		}
	}

	rollbackGrown := func(forceAll bool) error {
		if forceAll {
			for _, gs := range grown {
				restoreSubtree(gs.snap)
				delete(changedChildren, gs.child)
				delete(changedOrigTL, gs.child)
				delete(childRepacked, gs.child)
			}
			// Non-grown changed children stay anchored at their original TopLeft
			// so they remain inside an unrefittable parent container.
			for _, child := range children {
				if !changedChildren[child] || child.TopLeft == nil {
					continue
				}
				origTL := changedOrigTL[child]
				dx, dy := origTL.X-child.TopLeft.X, origTL.Y-child.TopLeft.Y
				if dx != 0 || dy != 0 {
					translateSubtree(p.g, child, dx, dy)
				}
			}
			return nil
		}
		if len(grown) == 0 {
			return nil
		}
		// Anchor every grown child back at its original TopLeft before checking
		// sibling collisions, then roll back overlapping grown children to a
		// fixed point so restoring a later child cannot leave an earlier kept
		// child overlapping the restored footprint.
		for _, gs := range grown {
			if gs.child.TopLeft == nil {
				continue
			}
			dx, dy := gs.origTL.X-gs.child.TopLeft.X, gs.origTL.Y-gs.child.TopLeft.Y
			if dx != 0 || dy != 0 {
				translateSubtree(p.g, gs.child, dx, dy)
			}
		}
		rolledBack := make([]bool, len(grown))
		for {
			if err := p.guard.Step(); err != nil {
				return err
			}
			anyRolledBack := false
			for i, gs := range grown {
				if rolledBack[i] {
					continue
				}
				overlaps := false
				for _, sib := range children {
					if err := p.guard.Step(); err != nil {
						return err
					}
					if sib != gs.child && sib.TopLeft != nil && nodesOverlapWithGap(gs.child, sib, layoutgraph.NodeGap) {
						overlaps = true
						break
					}
				}
				if overlaps {
					restoreSubtree(gs.snap)
					rolledBack[i] = true
					anyRolledBack = true
					delete(changedChildren, gs.child)
					delete(changedOrigTL, gs.child)
					delete(childRepacked, gs.child)
				}
			}
			if !anyRolledBack {
				break
			}
		}
		return nil
	}

	resolveGrown := func(forceAll bool) error {
		if forceAll || len(grown) == 0 {
			return rollbackGrown(forceAll)
		}
		if len(children) > 1 && canRefit {
			// Anchor every grown child back at its original TopLeft before
			// attempting minimum-displacement sibling separation.
			for _, gs := range grown {
				if gs.child.TopLeft == nil {
					continue
				}
				dx, dy := gs.origTL.X-gs.child.TopLeft.X, gs.origTL.Y-gs.child.TopLeft.Y
				if dx != 0 || dy != 0 {
					translateSubtree(p.g, gs.child, dx, dy)
				}
			}
			grownSet := make(map[*layoutgraph.Node]bool, len(grown))
			for _, gs := range grown {
				grownSet[gs.child] = true
			}
			pushed, err := p.pushSiblingsForGrown(children, grownSet, origRects, immovableSiblings)
			if err != nil {
				return err
			}
			if pushed {
				return nil
			}
		}
		return rollbackGrown(false)
	}

	collectRepacked := func(extra []*layoutgraph.Node) []*layoutgraph.Node {
		var out []*layoutgraph.Node
		for _, child := range children {
			if rep := childRepacked[child]; len(rep) > 0 {
				out = append(out, rep...)
			}
		}
		out = append(out, extra...)
		return out
	}

	// If this scope has no explicit direction, never bleed an ancestor direction
	// into it. Push movable siblings to make room for grown directed children
	// and refit the container frame when permitted.
	if parentDir == geo.NONE {
		if err := resolveGrown(parent != nil && !canRefit); err != nil {
			return false, nil, err
		}
		descendantChanged := len(changedChildren) > 0
		if descendantChanged && parent != nil && canRefit {
			refitContainerWithInsidePlacement(p.g, parent, children)
		}
		return descendantChanged, collectRepacked(nil), nil
	}

	placed, scopeRepacked, err := p.placeScope(ctx, parent, parentDir)
	if err != nil {
		return false, nil, err
	}
	if !placed {
		if err := resolveGrown(parent != nil && !canRefit); err != nil {
			return false, nil, err
		}
		descendantChanged := len(changedChildren) > 0
		if descendantChanged && parent != nil && canRefit {
			refitContainerWithInsidePlacement(p.g, parent, children)
		}
		return descendantChanged, collectRepacked(nil), nil
	}
	return true, collectRepacked(scopeRepacked), nil
}

type effectiveRect struct {
	x0, y0, x1, y1 float64
}

func nodeEffectiveRect(n *layoutgraph.Node) (effectiveRect, bool) {
	if n == nil || n.TopLeft == nil {
		return effectiveRect{}, false
	}
	return effectiveRect{
		x0: n.TopLeft.X - n.LoopOffsets[geo.Left],
		y0: n.TopLeft.Y - n.LoopOffsets[geo.Top],
		x1: n.TopLeft.X + n.Width + n.LoopOffsets[geo.Right],
		y1: n.TopLeft.Y + n.Height + n.LoopOffsets[geo.Bottom],
	}, true
}

func (p *directedScopePlacer) isImmovableSibling(n *layoutgraph.Node) (bool, error) {
	if n == nil {
		return true, nil
	}
	if n.FixedTopLeft != nil || p.authoredNears[n.ID] ||
		n.Sequence != nil || p.g.IsSequenceVessel(n) || n.IsClusterVessel() ||
		n.Cluster != nil || p.g.NodeToTree[n] != nil || isTreeSentinelNode(p.g, n) {
		return true, nil
	}
	for _, desc := range p.g.AllDescendantNodes(n, false) {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		if desc.FixedTopLeft != nil || p.authoredNears[desc.ID] {
			return true, nil
		}
	}
	return false, nil
}

// pushSiblingsForGrown resolves overlaps caused by grown directed children
// inside a refittable undirected scope by pushing movable siblings outward
// along their side-preserving minimum-displacement axis. It either reaches a
// completely overlap-free state for all touched siblings or atomically restores
// all sibling positions and returns false.
func (p *directedScopePlacer) pushSiblingsForGrown(
	children []*layoutgraph.Node,
	grownSet map[*layoutgraph.Node]bool,
	origRects map[*layoutgraph.Node]effectiveRect,
	immovable map[*layoutgraph.Node]bool,
) (bool, error) {
	allSnaps := make([][]nodePosSnap, 0, len(children))
	snapByChild := make(map[*layoutgraph.Node][]nodePosSnap, len(children))
	grownList := make([]*layoutgraph.Node, 0, len(grownSet))
	for _, c := range children {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		snap := snapshotSubtree(p.g, c)
		if err := p.guard.Add(int64(len(snap))); err != nil {
			return false, err
		}
		allSnaps = append(allSnaps, snap)
		snapByChild[c] = snap
		if grownSet[c] {
			grownList = append(grownList, c)
		}
	}
	restoreAll := func() {
		for _, snap := range allSnaps {
			restoreSubtree(snap)
		}
	}

	touched := make(map[*layoutgraph.Node]bool, len(children))
	distToGrown := make(map[*layoutgraph.Node]float64, len(children))
	for _, c := range children {
		if grownSet[c] {
			touched[c] = true
			distToGrown[c] = 0
			continue
		}
		cr, okC := origRects[c]
		if !okC {
			distToGrown[c] = math.Inf(1)
			continue
		}
		bestD := math.Inf(1)
		for _, gNode := range grownList {
			if err := p.guard.Step(); err != nil {
				restoreAll()
				return false, err
			}
			gr, okG := origRects[gNode]
			if !okG {
				continue
			}
			dx := math.Max(0, math.Max(gr.x0-cr.x1, cr.x0-gr.x1))
			dy := math.Max(0, math.Max(gr.y0-cr.y1, cr.y0-gr.y1))
			d := dx*dx + dy*dy
			if d < bestD {
				bestD = d
			}
		}
		distToGrown[c] = bestD
	}

	// Sort a working copy into strict static outward priority order:
	// immovable < grown < movable ordered by original distance from grownSet,
	// breaking ties by node ID. Iterating pairs in this order makes the push
	// cascade monotonic and completely independent of g.Containers[parent]
	// slice order.
	ordered := append([]*layoutgraph.Node(nil), children...)
	xsort.Func(ordered, func(a, b *layoutgraph.Node) int {
		if immovable[a] != immovable[b] {
			if immovable[a] {
				return -1
			}
			return 1
		}
		if grownSet[a] != grownSet[b] {
			if grownSet[a] {
				return -1
			}
			return 1
		}
		if d := cmp.Compare(distToGrown[a], distToGrown[b]); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})

	maxPasses := max(8, len(ordered)*4)
	for range maxPasses {
		if err := p.guard.Step(); err != nil {
			restoreAll()
			return false, err
		}
		anyPushed := false
		for i := 0; i < len(ordered); i++ {
			anchor := ordered[i]
			for j := i + 1; j < len(ordered); j++ {
				if err := p.guard.Step(); err != nil {
					restoreAll()
					return false, err
				}
				mover := ordered[j]
				if !touched[anchor] && !touched[mover] {
					continue
				}
				if !nodesOverlapWithGap(anchor, mover, layoutgraph.NodeGap) {
					continue
				}
				if immovable[anchor] && immovable[mover] {
					restoreAll()
					return false, nil
				}
				ar, okA := nodeEffectiveRect(anchor)
				br, okB := nodeEffectiveRect(mover)
				if !okA || !okB {
					continue
				}
				origA, hasOrigA := origRects[anchor]
				origB, hasOrigB := origRects[mover]
				if !hasOrigA {
					origA = ar
				}
				if !hasOrigB {
					origB = br
				}
				dx, dy := minSiblingPushVector(ar, br, origA, origB, layoutgraph.NodeGap)
				if dx == 0 && dy == 0 {
					restoreAll()
					return false, nil
				}
				moverSnap := snapByChild[mover]
				if err := p.guard.Add(int64(len(moverSnap))); err != nil {
					restoreAll()
					return false, err
				}
				for _, s := range moverSnap {
					if s.node.TopLeft != nil {
						s.node.Translate(dx, dy)
					}
				}
				touched[mover] = true
				anyPushed = true
			}
		}
		if !anyPushed {
			return true, nil
		}
	}
	restoreAll()
	return false, nil
}

// minSiblingPushVector returns the smallest axis-aligned translation (dx, dy)
// moving br clear of ar with margin gap, preferring directions that preserve
// the siblings' original relative side so topological ordering stays intact.
func minSiblingPushVector(ar, br, origA, origB effectiveRect, gap float64) (float64, float64) {
	type pushOption struct {
		dx, dy    float64
		cost      float64
		preserved bool
	}
	rightDX := math.Ceil((ar.x1 + gap) - br.x0)
	if rightDX < 1 {
		rightDX = 1
	}
	downDY := math.Ceil((ar.y1 + gap) - br.y0)
	if downDY < 1 {
		downDY = 1
	}
	leftDX := math.Floor((ar.x0 - gap) - br.x1)
	if leftDX > -1 {
		leftDX = -1
	}
	upDY := math.Floor((ar.y0 - gap) - br.y1)
	if upDY > -1 {
		upDY = -1
	}
	options := [4]pushOption{
		{dx: rightDX, dy: 0, cost: math.Abs(rightDX), preserved: origB.x0 >= origA.x1-1},
		{dx: 0, dy: downDY, cost: math.Abs(downDY), preserved: origB.y0 >= origA.y1-1},
		{dx: leftDX, dy: 0, cost: math.Abs(leftDX), preserved: origB.x1 <= origA.x0+1},
		{dx: 0, dy: upDY, cost: math.Abs(upDY), preserved: origB.y1 <= origA.y0+1},
	}
	anyPreserved := false
	for _, opt := range options {
		if opt.preserved {
			anyPreserved = true
			break
		}
	}
	bestIdx := -1
	for i, opt := range options {
		if anyPreserved && !opt.preserved {
			continue
		}
		if bestIdx < 0 || opt.cost < options[bestIdx].cost {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return 0, 0
	}
	return options[bestIdx].dx, options[bestIdx].dy
}

func nodesOverlapWithGap(a, b *layoutgraph.Node, gap float64) bool {
	if a == nil || b == nil || a.TopLeft == nil || b.TopLeft == nil {
		return false
	}
	ax0 := a.TopLeft.X - a.LoopOffsets[geo.Left]
	ay0 := a.TopLeft.Y - a.LoopOffsets[geo.Top]
	ax1 := a.TopLeft.X + a.Width + a.LoopOffsets[geo.Right]
	ay1 := a.TopLeft.Y + a.Height + a.LoopOffsets[geo.Bottom]
	bx0 := b.TopLeft.X - b.LoopOffsets[geo.Left]
	by0 := b.TopLeft.Y - b.LoopOffsets[geo.Top]
	bx1 := b.TopLeft.X + b.Width + b.LoopOffsets[geo.Right]
	by1 := b.TopLeft.Y + b.Height + b.LoopOffsets[geo.Bottom]
	return ax0 < bx1+gap && bx0 < ax1+gap && ay0 < by1+gap && by0 < ay1+gap
}

func refitContainerWithInsidePlacement(g *layoutgraph.Graph, parent *layoutgraph.Node, children []*layoutgraph.Node) {
	tl, br := nodesBoundingBoxWithLoops(children)
	if tl == nil || br == nil {
		return
	}
	padding := g.ContainerPadding(parent, false)
	parent.FitToBoundingBox(tl, br, padding)
	start := parent.InsidePlacement(br.X-tl.X, br.Y-tl.Y, padding)
	dx, dy := start.X-tl.X, start.Y-tl.Y
	if dx != 0 || dy != 0 {
		for _, child := range children {
			translateSubtree(g, child, dx, dy)
		}
	}
}

func nodesBoundingBoxWithLoops(nodes []*layoutgraph.Node) (*geo.Point, *geo.Point) {
	if len(nodes) == 0 {
		return nil, nil
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	any := false
	if btl, bbr := layoutgraph.Nodes(nodes).BoundingBox(); btl != nil && bbr != nil {
		minX, minY, maxX, maxY = btl.X, btl.Y, bbr.X, bbr.Y
		any = true
	}
	for _, n := range nodes {
		if n == nil || n.TopLeft == nil {
			continue
		}
		any = true
		x0 := n.TopLeft.X - n.LoopOffsets[geo.Left]
		y0 := n.TopLeft.Y - n.LoopOffsets[geo.Top]
		x1 := n.TopLeft.X + n.Width + n.LoopOffsets[geo.Right]
		y1 := n.TopLeft.Y + n.Height + n.LoopOffsets[geo.Bottom]
		minX = math.Min(minX, x0)
		minY = math.Min(minY, y0)
		maxX = math.Max(maxX, x1)
		maxY = math.Max(maxY, y1)
	}
	if !any {
		return nil, nil
	}
	return geo.NewPoint(minX, minY), geo.NewPoint(maxX, maxY)
}

func blocksBoundingBoxWithLoops(blocks []*compoundBlock) (*geo.Point, *geo.Point) {
	if len(blocks) == 0 {
		return nil, nil
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	any := false
	for _, b := range blocks {
		if b == nil || b.proxy == nil || b.proxy.TopLeft == nil || b.original == nil {
			continue
		}
		any = true
		x0 := b.proxy.TopLeft.X - b.original.LoopOffsets[geo.Left] - b.beside
		y0 := b.proxy.TopLeft.Y - b.original.LoopOffsets[geo.Top] - b.above
		x1 := b.proxy.TopLeft.X + b.proxy.Width + b.original.LoopOffsets[geo.Right] + b.beside
		y1 := b.proxy.TopLeft.Y + b.proxy.Height + b.original.LoopOffsets[geo.Bottom] + b.above
		if b.original.TopLeft != nil {
			if otl, obr := layoutgraph.Nodes([]*layoutgraph.Node{b.original}).BoundingBox(); otl != nil && obr != nil {
				overL := math.Max(0, b.original.TopLeft.X-otl.X)
				overT := math.Max(0, b.original.TopLeft.Y-otl.Y)
				overR := math.Max(0, obr.X-(b.original.TopLeft.X+b.original.Width))
				overB := math.Max(0, obr.Y-(b.original.TopLeft.Y+b.original.Height))
				x0 = math.Min(x0, b.proxy.TopLeft.X-overL)
				y0 = math.Min(y0, b.proxy.TopLeft.Y-overT)
				x1 = math.Max(x1, b.proxy.TopLeft.X+b.proxy.Width+overR)
				y1 = math.Max(y1, b.proxy.TopLeft.Y+b.proxy.Height+overB)
			}
		}
		minX = math.Min(minX, x0)
		minY = math.Min(minY, y0)
		maxX = math.Max(maxX, x1)
		maxY = math.Max(maxY, y1)
	}
	if !any {
		return nil, nil
	}
	return geo.NewPoint(minX, minY), geo.NewPoint(maxX, maxY)
}

type nodePosSnap struct {
	node           *layoutgraph.Node
	hasTL          bool
	tl             geo.Point
	w, h           float64
	hasFontSize    bool
	fontSize       int
	hasLabelSize   bool
	labelW, labelH float64
	hier           *layoutgraph.Hierarchy
	level          int
	hasLvl         bool
}

func snapshotNode(n *layoutgraph.Node) nodePosSnap {
	s := nodePosSnap{node: n, w: n.Width, h: n.Height, hier: n.Hierarchy}
	if n.TopLeft != nil {
		s.hasTL = true
		s.tl = *n.TopLeft
	}
	if n.FontSize != nil {
		s.hasFontSize = true
		s.fontSize = *n.FontSize
	}
	if n.Label != nil {
		s.hasLabelSize = true
		s.labelW, s.labelH = n.Label.Width, n.Label.Height
	}
	if n.Hierarchy != nil {
		if lvl, ok := n.Hierarchy.Levels()[n]; ok {
			s.level, s.hasLvl = lvl, true
		}
	}
	return s
}

func snapshotSubtree(g *layoutgraph.Graph, root *layoutgraph.Node) []nodePosSnap {
	members := append([]*layoutgraph.Node{root}, g.AllDescendantNodes(root, false)...)
	snap := make([]nodePosSnap, len(members))
	for i, n := range members {
		snap[i] = snapshotNode(n)
	}
	return snap
}

func restoreSubtree(snap []nodePosSnap) {
	for _, s := range snap {
		if s.hasTL {
			s.node.TopLeft = geo.NewPoint(s.tl.X, s.tl.Y)
		} else {
			s.node.TopLeft = nil
		}
		s.node.Width, s.node.Height = s.w, s.h
		if s.hasFontSize && s.node.FontSize != nil {
			*s.node.FontSize = s.fontSize
		}
		if s.hasLabelSize && s.node.Label != nil {
			s.node.Label.Width, s.node.Label.Height = s.labelW, s.labelH
		}
		s.node.Hierarchy = s.hier
		if s.hier != nil && s.hasLvl {
			s.hier.Levels()[s.node] = s.level
		}
	}
}

func translateSubtree(g *layoutgraph.Graph, root *layoutgraph.Node, dx, dy float64) {
	if root.TopLeft != nil {
		root.Translate(dx, dy)
	}
	for _, desc := range g.AllDescendantNodes(root, false) {
		if desc.TopLeft != nil {
			desc.Translate(dx, dy)
		}
	}
}

// packPortBankContainer aligns an edge-less container whose leaf children serve
// purely as endpoints for cross-container edges in an explicitly directed parent
// scope. Because the container has zero internal edges, packing its items along
// the parent's transverse axis never imposes a direction on internal edges; it
// simply presents a clean port bank facing the outer flow.
func (p *directedScopePlacer) isPortBankContainer(c *layoutgraph.Node, scopeSiblings map[*layoutgraph.Node]bool) (bool, error) {
	g := p.g
	if !c.IsContainer() || g.Direction(c) != geo.NONE || c.Sequence != nil || c.IsInvisible ||
		p.opts.FixedSize[c.ID] || c.DesiredWidth != nil || c.DesiredHeight != nil ||
		(c.Shape != nil && c.Shape.AspectRatio1()) {
		return false, nil
	}
	kids := g.Containers[c]
	if len(kids) < 2 || len(kids) > 12 {
		return false, nil
	}
	kidSet := make(map[*layoutgraph.Node]bool, len(kids))
	for _, k := range kids {
		if k.IsContainer() || k.FixedTopLeft != nil || k.Sequence != nil || k.IsClusterVessel() ||
			k.Is3D || k.IsMultiple || k.Icon != nil ||
			(k.Label != nil && k.Label.Position.IsOutside()) ||
			p.authoredNears[k.ID] || g.NodeToTree[k] != nil || isTreeSentinelNode(g, k) ||
			k.LoopOffsets[geo.Top] > 0 || k.LoopOffsets[geo.Bottom] > 0 || k.LoopOffsets[geo.Left] > 0 || k.LoopOffsets[geo.Right] > 0 {
			return false, nil
		}
		kidSet[k] = true
	}
	externalTouched := make(map[*layoutgraph.Node]bool)
	for _, e := range g.Edges {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		inFrom, inTo := kidSet[e.From], kidSet[e.To]
		if inFrom && inTo {
			// Has internal edges: not an edge-less port bank.
			return false, nil
		}
		if inFrom && !inTo {
			// Verify peer belongs to another sibling block in this scope.
			peer := ancestorInScope(e.To, c.Container)
			if peer != nil && peer != c && scopeSiblings[peer] {
				externalTouched[e.From] = true
			}
		} else if inTo && !inFrom {
			peer := ancestorInScope(e.From, c.Container)
			if peer != nil && peer != c && scopeSiblings[peer] {
				externalTouched[e.To] = true
			}
		}
	}
	return len(externalTouched) >= 2, nil
}

func isTreeSentinelNode(g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	if g == nil || n == nil || len(g.Trees) == 0 {
		return false
	}
	_, is := g.Trees[n]
	return is
}

func ancestorInScope(n, scope *layoutgraph.Node) *layoutgraph.Node {
	cur := n
	for depth := 0; cur != nil && cur.Container != scope && depth < layoutgraph.MaxTopologyDepth; depth++ {
		cur = cur.Container
	}
	if cur != nil && cur.Container != scope {
		return nil
	}
	return cur
}

func (p *directedScopePlacer) packPortBank(c *layoutgraph.Node, horizontalParent bool, orderedKids []*layoutgraph.Node) {
	g := p.g
	if len(orderedKids) == 0 {
		return
	}
	if horizontalParent {
		// Stack vertically in 1 column, centered horizontally.
		maxW := 0.0
		for _, k := range orderedKids {
			maxW = math.Max(maxW, k.Width)
		}
		y := 0.0
		for _, k := range orderedKids {
			k.TopLeft = geo.NewPoint(math.Round((maxW-k.Width)/2), math.Round(y))
			y += k.Height + layoutgraph.NodeGap
		}
	} else {
		// Stack horizontally in 1 row, centered vertically.
		maxH := 0.0
		for _, k := range orderedKids {
			maxH = math.Max(maxH, k.Height)
		}
		x := 0.0
		for _, k := range orderedKids {
			k.TopLeft = geo.NewPoint(math.Round(x), math.Round((maxH-k.Height)/2))
			x += k.Width + layoutgraph.NodeGap
		}
	}
	tl, br := layoutgraph.Nodes(orderedKids).BoundingBox()
	if tl != nil && br != nil {
		padding := g.ContainerPadding(c, false)
		c.FitToBoundingBox(tl, br, padding)
		start := c.InsidePlacement(br.X-tl.X, br.Y-tl.Y, padding)
		dx, dy := start.X-tl.X, start.Y-tl.Y
		for _, k := range orderedKids {
			k.Translate(dx, dy)
		}
	}
}

// packHybridDirectedBank lays out an unconstrained container inside a directed
// parent scope whose children are plain leaves with an acyclic set of internal
// directed edges feeding into/out of cross-container boundary banks (e.g., an
// upstream element-definition container whose internal dependencies feed a
// bottom exit row of elements connecting to downstream workflow stages).
func (p *directedScopePlacer) packHybridDirectedBank(
	c *layoutgraph.Node,
	dir geo.Orientation,
	scopeSiblings map[*layoutgraph.Node]bool,
) (bool, error) {
	g := p.g
	if c == nil || c.TopLeft == nil || !c.IsContainer() || g.Direction(c) != geo.NONE || c.Sequence != nil || c.IsInvisible ||
		p.opts.FixedSize[c.ID] || c.DesiredWidth != nil || c.DesiredHeight != nil ||
		(c.Shape != nil && c.Shape.AspectRatio1()) {
		return false, nil
	}
	kids := append([]*layoutgraph.Node(nil), g.Containers[c]...)
	if len(kids) < 2 || len(kids) > 16 {
		return false, nil
	}
	xsort.Func(kids, func(a, b *layoutgraph.Node) int {
		if d := cmp.Compare(p.orderOf(a.ID), p.orderOf(b.ID)); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	kidSet := make(map[*layoutgraph.Node]bool, len(kids))
	for _, k := range kids {
		if k.IsContainer() || k.FixedTopLeft != nil || k.Sequence != nil || k.IsClusterVessel() ||
			k.IsTable() || k.Is3D || k.IsMultiple || k.Icon != nil ||
			(k.Label != nil && (k.Label.Position.IsOutside() || k.Label.Position.IsBorder())) ||
			p.authoredNears[k.ID] || g.NodeToTree[k] != nil || isTreeSentinelNode(g, k) ||
			k.LoopOffsets[geo.Top] > 0 || k.LoopOffsets[geo.Bottom] > 0 || k.LoopOffsets[geo.Left] > 0 || k.LoopOffsets[geo.Right] > 0 {
			return false, nil
		}
		kidSet[k] = true
	}

	intOut := make(map[*layoutgraph.Node][]*layoutgraph.Node, len(kids))
	intIn := make(map[*layoutgraph.Node][]*layoutgraph.Node, len(kids))
	inDeg := make(map[*layoutgraph.Node]int, len(kids))
	extOut := make(map[*layoutgraph.Node]bool, len(kids))
	extIn := make(map[*layoutgraph.Node]bool, len(kids))
	internalEdges := 0
	maxInternalLabelW := 0.0
	maxInternalLabelH := 0.0

	for _, e := range g.Edges {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		inFrom, inTo := kidSet[e.From], kidSet[e.To]
		if inFrom && inTo {
			from, to, directed := e.DirectedEndpoints()
			if !directed || from == to {
				return false, nil
			}
			internalEdges++
			if e.Label != nil {
				if !math.IsNaN(e.Label.Width) && !math.IsInf(e.Label.Width, 0) && e.Label.Width > maxInternalLabelW {
					maxInternalLabelW = e.Label.Width
				}
				if !math.IsNaN(e.Label.Height) && !math.IsInf(e.Label.Height, 0) && e.Label.Height > maxInternalLabelH {
					maxInternalLabelH = e.Label.Height
				}
			}
			intOut[from] = append(intOut[from], to)
			intIn[to] = append(intIn[to], from)
			inDeg[to]++
			continue
		}
		if inFrom != inTo {
			from, to, directed := e.DirectedEndpoints()
			if !directed {
				return false, nil
			}
			if kidSet[from] && !kidSet[to] {
				peer := ancestorInScope(to, c.Container)
				if peer == nil || peer == c || !scopeSiblings[peer] {
					return false, nil
				}
				extOut[from] = true
			} else if kidSet[to] && !kidSet[from] {
				peer := ancestorInScope(from, c.Container)
				if peer == nil || peer == c || !scopeSiblings[peer] {
					return false, nil
				}
				extIn[to] = true
			}
		}
	}
	if internalEdges == 0 {
		return false, nil
	}

	// Verify internal edges form a DAG and compute longest-path ranks.
	rank := make(map[*layoutgraph.Node]int, len(kids))
	remDeg := make(map[*layoutgraph.Node]int, len(kids))
	queue := make([]*layoutgraph.Node, 0, len(kids))
	for _, k := range kids {
		remDeg[k] = inDeg[k]
		if remDeg[k] == 0 {
			queue = append(queue, k)
		}
	}
	visited := 0
	maxRank := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visited++
		for _, v := range intOut[u] {
			if err := p.guard.Step(); err != nil {
				return false, err
			}
			if rank[u]+1 > rank[v] {
				rank[v] = rank[u] + 1
				if rank[v] > maxRank {
					maxRank = rank[v]
				}
			}
			remDeg[v]--
			if remDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if visited != len(kids) || maxRank == 0 {
		return false, nil
	}

	// Identify pure exit and pure entry bank leaves.
	pureExit := make(map[*layoutgraph.Node]bool)
	pureEntry := make(map[*layoutgraph.Node]bool)
	extTouched := 0
	for _, k := range kids {
		if extOut[k] || extIn[k] {
			extTouched++
		}
		if extOut[k] && !extIn[k] && len(intOut[k]) == 0 {
			pureExit[k] = true
		} else if extIn[k] && !extOut[k] && len(intIn[k]) == 0 {
			pureEntry[k] = true
		}
	}
	if extTouched < 2 || (len(pureExit) < 2 && len(pureEntry) < 2) {
		return false, nil
	}
	for k := range pureExit {
		rank[k] = maxRank
	}
	for k := range pureEntry {
		rank[k] = 0
	}

	// Group nodes per rank (preserving declaration order) and guard against
	// excessively wide/tall single ranks.
	levels := make([][]*layoutgraph.Node, maxRank+1)
	for _, k := range kids {
		r := rank[k]
		levels[r] = append(levels[r], k)
	}
	const maxHybridRankWidth = 12
	for _, row := range levels {
		if len(row) > maxHybridRankWidth {
			return false, nil
		}
	}

	horizontal := dir.IsHorizontal()
	crossSize := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.Height
		}
		return n.Width
	}
	flowSize := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.Width
		}
		return n.Height
	}

	// Choose the widest rank as the anchor rank, pack it cleanly with NodeGap,
	// then align neighboring ranks to the cross-axis centers of their internal
	// neighbors using weighted 1D PAVA so parent nodes center above their
	// children with zero overlaps.
	anchorRank := 0
	bestSpan := -1.0
	for r, row := range levels {
		span := 0.0
		for i, k := range row {
			if i > 0 {
				span += layoutgraph.NodeGap
			}
			span += crossSize(k)
		}
		if span > bestSpan {
			bestSpan = span
			anchorRank = r
		}
	}

	crossPos := make(map[*layoutgraph.Node]float64, len(kids))
	packRowSequential := func(row []*layoutgraph.Node) {
		pos := 0.0
		for _, k := range row {
			crossPos[k] = math.Round(pos)
			pos += crossSize(k) + layoutgraph.NodeGap
		}
	}
	alignRowToTargets := func(row []*layoutgraph.Node, neighborFn func(*layoutgraph.Node) []*layoutgraph.Node) {
		if len(row) == 0 {
			return
		}
		targets := make([]float64, len(row))
		weights := make([]float64, len(row))
		spans := make([]float64, len(row))
		hasTarget := make([]bool, len(row))
		firstTargeted := -1
		for i, k := range row {
			spans[i] = crossSize(k)
			var sum float64
			cnt := 0
			for _, nb := range neighborFn(k) {
				if p, ok := crossPos[nb]; ok {
					sum += p + crossSize(nb)/2
					cnt++
				}
			}
			if cnt > 0 {
				targets[i] = sum / float64(cnt)
				weights[i] = 1.0
				hasTarget[i] = true
				if firstTargeted < 0 {
					firstTargeted = i
				}
			} else {
				weights[i] = 1e-3
			}
		}
		if firstTargeted < 0 {
			packRowSequential(row)
			return
		}
		// Anchor leading untargeted siblings tightly before the first targeted
		// sibling, and trailing untargeted siblings tightly after their
		// predecessor, with tiny weights so real internal targets govern the row.
		for i := firstTargeted - 1; i >= 0; i-- {
			targets[i] = targets[i+1] - (spans[i]+spans[i+1])/2 - layoutgraph.NodeGap
		}
		for i := firstTargeted + 1; i < len(row); i++ {
			if !hasTarget[i] {
				targets[i] = targets[i-1] + (spans[i-1]+spans[i])/2 + layoutgraph.NodeGap
			}
		}
		offsets := make([]float64, len(row))
		for i := 1; i < len(row); i++ {
			offsets[i] = offsets[i-1] + (spans[i-1]+spans[i])/2 + layoutgraph.NodeGap
		}
		projected := solveWeightedPAVA(targets, weights, offsets)
		for i, k := range row {
			crossPos[k] = math.Round(projected[i] - spans[i]/2)
		}
	}

	packRowSequential(levels[anchorRank])
	for r := anchorRank - 1; r >= 0; r-- {
		alignRowToTargets(levels[r], func(k *layoutgraph.Node) []*layoutgraph.Node { return intOut[k] })
	}
	for r := anchorRank + 1; r <= maxRank; r++ {
		alignRowToTargets(levels[r], func(k *layoutgraph.Node) []*layoutgraph.Node { return intIn[k] })
	}

	// Assign flow-axis coordinates along dir, leaving room for internal edge labels.
	rankGap := 56.0
	if horizontal && maxInternalLabelW > 0 {
		rankGap = math.Max(rankGap, math.Ceil(maxInternalLabelW)+32.0)
	} else if !horizontal && maxInternalLabelH > 0 {
		rankGap = math.Max(rankGap, math.Ceil(maxInternalLabelH)+32.0)
	}
	reverseFlow := dir == geo.Top || dir == geo.Left
	flowCursor := 0.0
	for step := 0; step <= maxRank; step++ {
		r := step
		if reverseFlow {
			r = maxRank - step
		}
		row := levels[r]
		if len(row) == 0 {
			continue
		}
		maxDepth := 0.0
		for _, k := range row {
			maxDepth = math.Max(maxDepth, flowSize(k))
		}
		for _, k := range row {
			d := flowSize(k)
			f := math.Round(flowCursor + (maxDepth-d)/2)
			if horizontal {
				k.TopLeft = geo.NewPoint(f, crossPos[k])
			} else {
				k.TopLeft = geo.NewPoint(crossPos[k], f)
			}
		}
		flowCursor += maxDepth + rankGap
	}

	tl, br := layoutgraph.Nodes(kids).BoundingBox()
	if tl != nil && br != nil {
		padding := g.ContainerPadding(c, false)
		c.FitToBoundingBox(tl, br, padding)
		start := c.InsidePlacement(br.X-tl.X, br.Y-tl.Y, padding)
		dx, dy := start.X-tl.X, start.Y-tl.Y
		for _, k := range kids {
			k.Translate(dx, dy)
		}
	}
	return true, nil
}

type scopedEdgeRef struct {
	edge *layoutgraph.Edge
	from *compoundBlock
	to   *compoundBlock
}

func (p *directedScopePlacer) placeScope(ctx context.Context, parent *layoutgraph.Node, dir geo.Orientation) (bool, []*layoutgraph.Node, error) {
	g := p.g
	children := append([]*layoutgraph.Node(nil), g.Containers[parent]...)
	if len(children) < 2 {
		return false, nil, nil
	}
	if parent != nil && (parent.Sequence != nil || parent.IsInvisible) {
		return false, nil, nil
	}
	xsort.Func(children, func(a, b *layoutgraph.Node) int {
		if d := cmp.Compare(p.orderOf(a.ID), p.orderOf(b.ID)); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})

	siblingSet := make(map[*layoutgraph.Node]bool, len(children))
	for _, child := range children {
		siblingSet[child] = true
	}

	// Validate all children and descendants BEFORE any in-place port-bank or
	// interface mutations, and capture an atomic rollback snapshot so any early
	// abort or error leaves p.g completely untouched.
	childMembers := make([][]*layoutgraph.Node, len(children))
	for i, child := range children {
		if err := p.guard.Step(); err != nil {
			return false, nil, err
		}
		if child.TopLeft == nil || child.FixedTopLeft != nil || child.Sequence != nil || child.IsClusterVessel() || g.IsSequenceVessel(child) || p.authoredNears[child.ID] {
			return false, nil, nil
		}
		members := append([]*layoutgraph.Node{child}, g.AllDescendantNodes(child, false)...)
		for _, m := range members {
			if m.TopLeft == nil || m.FixedTopLeft != nil || p.authoredNears[m.ID] {
				return false, nil, nil
			}
		}
		childMembers[i] = members
	}

	var scopeSnap []nodePosSnap
	if parent != nil {
		scopeSnap = append(scopeSnap, snapshotNode(parent))
	}
	for _, child := range children {
		scopeSnap = append(scopeSnap, snapshotSubtree(g, child)...)
	}
	committed := false
	defer func() {
		if !committed {
			restoreSubtree(scopeSnap)
		}
	}()

	// Pre-pack edge-less port-bank and hybrid directed-bank containers along the
	// transverse axis so their outer dimensions are accurate before layered placement runs.
	portBanks := make(map[*layoutgraph.Node]bool)
	hybridBanks := make(map[*layoutgraph.Node]bool)
	var repackedBanks []*layoutgraph.Node
	for _, child := range children {
		if err := p.guard.Step(); err != nil {
			return false, nil, err
		}
		isBank, err := p.isPortBankContainer(child, siblingSet)
		if err != nil {
			return false, nil, err
		}
		if isBank {
			kids := append([]*layoutgraph.Node(nil), g.Containers[child]...)
			xsort.Func(kids, func(a, b *layoutgraph.Node) int {
				if d := cmp.Compare(p.orderOf(a.ID), p.orderOf(b.ID)); d != 0 {
					return d
				}
				return cmp.Compare(a.ID, b.ID)
			})
			p.packPortBank(child, dir.IsHorizontal(), kids)
			portBanks[child] = true
			repackedBanks = append(repackedBanks, child)
		} else {
			hybrid, err := p.packHybridDirectedBank(child, dir, siblingSet)
			if err != nil {
				return false, nil, err
			}
			if hybrid {
				hybridBanks[child] = true
				repackedBanks = append(repackedBanks, child)
			}
		}
	}

	blocks := make([]*compoundBlock, 0, len(children))
	owners := make(map[*layoutgraph.Node]*compoundBlock, len(children)*2)
	proxy := layoutgraph.NewGraph()
	proxy.Directions[nil] = dir

	for i, child := range children {
		if err := p.guard.Step(); err != nil {
			return false, nil, err
		}
		members := childMembers[i]
		n := layoutgraph.NewNode(child.ID, child.Width, child.Height)
		if child.ShapeType() == shape.DIAMOND_TYPE {
			n.SetShape(shape.DIAMOND_TYPE)
		}
		if len(child.LoopOffsets) > 0 {
			n.LoopOffsets = maps.Clone(child.LoopOffsets)
		}
		n.TopLeft = child.TopLeft.Copy()
		proxy.AddNewNodeToContainer(nil, n)
		block := &compoundBlock{original: child, proxy: n, members: members}
		blocks = append(blocks, block)
		for _, m := range members {
			owners[m] = block
		}
	}

	var edgeRefs []scopedEdgeRef
	var interfaces []compoundInterface
	pairOrigEndpoints := make(map[directedNodePair]map[[2]layoutgraph.EntityID]struct{})
	for _, edge := range g.Edges {
		if err := p.guard.Step(); err != nil {
			return false, nil, err
		}
		if edge.IsInvisible || edge.IsLoop() {
			continue
		}
		a, b := owners[edge.From], owners[edge.To]
		if a == nil || b == nil || a == b {
			continue
		}
		pe := proxy.Connect(a.proxy, b.proxy)
		pe.ID = edge.ID
		pe.SourceArrowhead = edge.SourceArrowhead
		pe.TargetArrowhead = edge.TargetArrowhead
		if edge.Label != nil {
			copied := *edge.Label
			pe.Label = &copied
		}
		if origFrom, origTo, directed := edge.DirectedEndpoints(); directed && origFrom != origTo {
			fp, tp := a.proxy, b.proxy
			if origFrom == edge.To {
				fp, tp = b.proxy, a.proxy
			}
			dp := directedNodePair{fp, tp}
			seenOrig := pairOrigEndpoints[dp]
			if seenOrig == nil {
				seenOrig = make(map[[2]layoutgraph.EntityID]struct{})
				pairOrigEndpoints[dp] = seenOrig
			}
			seenOrig[[2]layoutgraph.EntityID{origFrom.ID, origTo.ID}] = struct{}{}
		}
		edgeRefs = append(edgeRefs, scopedEdgeRef{edge: edge, from: a, to: b})
		interfaces = append(interfaces, compoundInterface{
			from:       a,
			to:         b,
			fromOffset: compoundEndpointOffset(edge.From, a.original, edge.FromTableColumnIndex),
			toOffset:   compoundEndpointOffset(edge.To, b.original, edge.ToTableColumnIndex),
		})
	}
	pairWeights := buildDirectedPairWeights(pairOrigEndpoints)
	if len(interfaces) == 0 {
		return false, nil, nil
	}

	// A scope with the keyword keeps each of its blocks whole, at its own size.
	// Split across the scope's ranks, a block would stretch over the ranks
	// between its pieces and hold them as an empty band.
	if p.opts.SplitCyclicContainers && !p.g.HasHierarchyKeyword(parent) {
		splitPlan, err := p.buildSplitProxyPlan(children, childMembers, blocks, proxy, pairWeights, dir)
		if err != nil {
			return false, nil, err
		}
		if splitPlan != nil {
			// Snapshot child subtrees (post-packPortBank) before attempting the
			// split placement so any in-place refineContainerInterfaces edits
			// are rolled back cleanly if the split attempt rejects and falls
			// back to rigid placement.
			preSplitSnaps := make([][]nodePosSnap, 0, len(children))
			for _, child := range children {
				if err := p.guard.Step(); err != nil {
					return false, nil, err
				}
				snap := snapshotSubtree(g, child)
				if err := p.guard.Add(int64(len(snap))); err != nil {
					return false, nil, err
				}
				preSplitSnaps = append(preSplitSnaps, snap)
			}
			ok, err := p.placeScopeBlocks(ctx, parent, dir, splitPlan.blocks, splitPlan.proxy, splitPlan.edgeRefs, splitPlan.interfaces, splitPlan.pairWeight, portBanks, hybridBanks, splitPlan)
			if err != nil {
				return false, nil, err
			}
			if ok {
				committed = true
				return true, repackedBanks, nil
			}
			for _, snap := range preSplitSnaps {
				restoreSubtree(snap)
			}
		}
	}

	ok, err := p.placeScopeBlocks(ctx, parent, dir, blocks, proxy, edgeRefs, interfaces, pairWeights, portBanks, hybridBanks, nil)
	if err != nil || !ok {
		return false, nil, err
	}
	committed = true
	return true, repackedBanks, nil
}

func (p *directedScopePlacer) placeScopeBlocks(
	ctx context.Context,
	parent *layoutgraph.Node,
	dir geo.Orientation,
	blocks []*compoundBlock,
	proxy *layoutgraph.Graph,
	edgeRefs []scopedEdgeRef,
	interfaces []compoundInterface,
	pairWeights map[directedNodePair]int,
	portBanks map[*layoutgraph.Node]bool,
	hybridBanks map[*layoutgraph.Node]bool,
	splitPlan *splitProxyPlan,
) (bool, error) {
	g := p.g
	components, journal, err := proxy.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, p.guard)
	if err != nil {
		return false, err
	}
	defer journal.Restore()

	byProxy := make(map[*layoutgraph.Node]*compoundBlock, len(blocks))
	for _, b := range blocks {
		byProxy[b.proxy] = b
	}

	compOrder := func(comp *layoutgraph.Graph) (int, layoutgraph.EntityID) {
		bestOrd := math.MaxInt
		var bestID layoutgraph.EntityID
		for _, n := range comp.Nodes {
			o := p.orderOf(n.ID)
			if o < bestOrd || (o == bestOrd && (bestID == 0 || n.ID < bestID)) {
				bestOrd, bestID = o, n.ID
			}
		}
		return bestOrd, bestID
	}
	xsort.Func(components, func(a, b *layoutgraph.Graph) int {
		oa, ia := compOrder(a)
		ob, ib := compOrder(b)
		if d := cmp.Compare(oa, ob); d != 0 {
			return d
		}
		return cmp.Compare(ia, ib)
	})

	anyRanked := false
	ranks := make(map[*layoutgraph.Hierarchy]*layoutgraph.Hierarchy)
	sizedLeaves := make(map[*compoundBlock]*directedLeafSize)
	var placedComps []*layoutgraph.Graph
	var isolatedBlocks []*compoundBlock
	roomFn := nestedRoom(dir.IsHorizontal())

	for _, comp := range components {
		if len(comp.Nodes) == 1 {
			blk := byProxy[comp.Nodes[0]]
			if splitPlan != nil && splitPlan.byPiece[blk] != nil {
				return false, nil
			}
			isolatedBlocks = append(isolatedBlocks, blk)
			continue
		}
		comp.Directions[nil] = dir
		// SplitSubgraphsTracked aliases proxy.Containers onto each component;
		// isolate comp.Containers[nil] so Placement.Place only places this
		// component and never overwrites previously placed components.
		comp.Containers = map[*layoutgraph.Node][]*layoutgraph.Node{
			nil: append([]*layoutgraph.Node(nil), comp.Nodes...),
		}
		xsort.Func(comp.Nodes, func(a, b *layoutgraph.Node) int {
			if d := cmp.Compare(p.orderOf(a.ID), p.orderOf(b.ID)); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})

		h, ok, err := p.rankDirectedComponentWeighted(ctx, comp, pairWeights)
		if err != nil {
			return false, err
		}
		if !ok || h == nil || h.LevelCount < 2 {
			if splitPlan != nil {
				for _, n := range comp.Nodes {
					if splitPlan.byPiece[byProxy[n]] != nil {
						return false, nil
					}
				}
			}
			placedComps = append(placedComps, comp)
			continue
		}

		anyRanked = true
		members := make([]*compoundBlock, 0, len(comp.Nodes))
		hasContainer := false
		for _, n := range comp.Nodes {
			n.Hierarchy = h
			blk := byProxy[n]
			members = append(members, blk)
			if blk.original.IsContainer() || (splitPlan != nil && splitPlan.byPiece[blk] != nil) {
				hasContainer = true
			}
		}
		p.prepareDirectedLeafSizes(comp, parent, byProxy, dir, sizedLeaves)
		extraSiblingGap := 0.0
		if !p.opts.Compact {
			labeled := 0
			maxCrossLabel := 0.0
			for _, e := range comp.Edges {
				if e.Label == nil {
					continue
				}
				labeled++
				if dir.IsHorizontal() {
					maxCrossLabel = math.Max(maxCrossLabel, e.Label.Height)
				} else {
					maxCrossLabel = math.Max(maxCrossLabel, e.Label.Width)
				}
			}
			if labeled >= 2 && maxCrossLabel > 40 {
				extraSiblingGap = math.Round(math.Min(60, math.Max(0, maxCrossLabel*0.65-20)))
			}
		}
		placement := Placement{
			Random:          nil,
			CompactSpacing:  p.opts.Compact,
			CompactChannels: p.opts.Compact,
			DirectedMode:    true,
			ClearLoopRanks:  true,
			ExtraSiblingGap: extraSiblingGap,
		}
		if err := placement.Place(ctx, comp, nil); err != nil {
			return false, err
		}
		clearIconRanks(members, dir)

		var compIfaces []compoundInterface
		if hasContainer {
			var compEdgeRefs []scopedEdgeRef
			for i, iface := range interfaces {
				if iface.from.proxy.Hierarchy == h {
					ref := edgeRefs[i]
					iface.fromOffset = blockEndpointOffset(ref.edge.From, ref.from, ref.edge.FromTableColumnIndex, sizedLeaves)
					iface.toOffset = blockEndpointOffset(ref.edge.To, ref.to, ref.edge.ToTableColumnIndex, sizedLeaves)
					compIfaces = append(compIfaces, iface)
					compEdgeRefs = append(compEdgeRefs, ref)
				}
			}
			slotOrder := p.declOrder
			if len(members) > 16 {
				// Bound orderCompoundSlots to 2 sweeps on larger compound scopes.
				slotOrder = nil
			}
			if len(compIfaces) <= 120 {
				if err := orderCompoundSlots(members, compIfaces, dir.IsHorizontal(), p.guard, slotOrder); err != nil {
					return false, err
				}
				// Refine unconstrained container port alignment without ever bleeding
				// direction into inner scopes:
				// 1) Reorder edge-less port-bank leaves by external peer barycenters.
				// 2) Test safe rigid reflections on unconstrained containers with
				//    internal edges to remove stale pre-directed orientation artifacts.
				refined, err := p.refineContainerInterfaces(members, compIfaces, compEdgeRefs, portBanks, hybridBanks, sizedLeaves, dir)
				if err != nil {
					return false, err
				}
				if refined {
					if err := orderCompoundSlots(members, compIfaces, dir.IsHorizontal(), p.guard, slotOrder); err != nil {
						return false, err
					}
				}
			}
			// Optionally align compound blocks along the cross axis toward their
			// real interior endpoint offsets via exact 1D PAVA centering.
			if p.opts.AlignEndpoints {
				if err := alignCompoundBlocksPAVA(members, compIfaces, dir.IsHorizontal(), pavaOptions{room: roomFn}, p.guard); err != nil {
					return false, err
				}
				if len(members) <= 16 && len(compIfaces) <= 120 {
					// Re-check sibling slot order now that neighbors reflect real
					// interior endpoint heights, then re-align.
					if err := orderCompoundSlots(members, compIfaces, dir.IsHorizontal(), p.guard, slotOrder); err != nil {
						return false, err
					}
					if err := alignCompoundBlocksPAVA(members, compIfaces, dir.IsHorizontal(), pavaOptions{room: roomFn}, p.guard); err != nil {
						return false, err
					}
				}
				if len(portBanks) > 0 && len(compIfaces) <= 120 {
					refined, err := p.refineContainerInterfaces(members, compIfaces, compEdgeRefs, portBanks, hybridBanks, sizedLeaves, dir)
					if err != nil {
						return false, err
					}
					if refined {
						if err := alignCompoundBlocksPAVA(members, compIfaces, dir.IsHorizontal(), pavaOptions{room: roomFn}, p.guard); err != nil {
							return false, err
						}
					}
				}
			}
		}
		if err := p.alignStretchedLeaves(comp, byProxy, dir, sizedLeaves); err != nil {
			return false, err
		}
		if splitPlan != nil {
			ok, err := p.reconcileSplitContainersInComp(comp, byProxy, compIfaces, splitPlan, dir)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}

		outH := layoutgraph.NewHierarchy()
		outH.LevelCount = h.LevelCount
		ranks[h] = outH
		placedComps = append(placedComps, comp)
	}

	if !anyRanked {
		return false, nil
	}

	commitBlocks := blocks
	if splitPlan != nil {
		for _, sg := range splitPlan.groups {
			if sg.outerBlock == nil {
				return false, nil
			}
		}
		emitted := make(map[*splitContainerGroup]bool, len(splitPlan.groups))
		commitBlocks = make([]*compoundBlock, 0, len(blocks))
		for _, b := range blocks {
			if pi := splitPlan.byPiece[b]; pi != nil {
				if !emitted[pi.group] {
					emitted[pi.group] = true
					commitBlocks = append(commitBlocks, pi.group.outerBlock)
				}
				continue
			}
			commitBlocks = append(commitBlocks, b)
		}
	}

	compMaxW, compMaxH, crossOffset := packPlacedDirectedComponents(placedComps, byProxy, dir.IsHorizontal())
	packIsolatedDirectedBlocks(isolatedBlocks, dir, compMaxW, compMaxH, crossOffset)

	tl, br := blocksBoundingBoxWithLoops(commitBlocks)
	if tl == nil || br == nil {
		return false, nil
	}
	if br.X-tl.X > limits.MaxGraphSize || br.Y-tl.Y > limits.MaxGraphSize {
		return false, nil
	}

	start := geo.Point{}
	if parent != nil {
		padding := g.ContainerPadding(parent, false)
		parent.FitToBoundingBox(tl, br, padding)
		start = parent.InsidePlacement(br.X-tl.X, br.Y-tl.Y, padding)
	}

	for _, block := range commitBlocks {
		if splitPlan != nil {
			if sg := splitPlan.byOuter[block]; sg != nil {
				c := sg.container
				c.TopLeft = geo.NewPoint(
					block.proxy.TopLeft.X-tl.X+start.X,
					block.proxy.TopLeft.Y-tl.Y+start.Y,
				)
				c.Width = block.proxy.Width
				c.Height = block.proxy.Height
				if prev := c.Hierarchy; prev != nil {
					delete(prev.Levels(), c)
					c.Hierarchy = nil
				}
				for _, pi := range sg.pieces {
					dx := (c.TopLeft.X + pi.relToContainer.X) - pi.origTL.X
					dy := (c.TopLeft.Y + pi.relToContainer.Y) - pi.origTL.Y
					for _, member := range pi.members {
						if member.TopLeft != nil {
							member.Translate(dx, dy)
						}
					}
				}
				continue
			}
		}
		dx := block.proxy.TopLeft.X - tl.X + start.X - block.original.TopLeft.X
		dy := block.proxy.TopLeft.Y - tl.Y + start.Y - block.original.TopLeft.Y
		for _, member := range block.members {
			member.Translate(dx, dy)
		}
		if info := sizedLeaves[block]; info != nil {
			block.original.Width = info.width
			block.original.Height = info.height
			if info.restoreFontSize && block.original.FontSize != nil {
				*block.original.FontSize = info.fontSize
			}
			if info.restoreLabel && block.original.Label != nil {
				block.original.Label.Width = info.labelWidth
				block.original.Label.Height = info.labelHeight
			}
		}
		if prev := block.original.Hierarchy; prev != nil {
			delete(prev.Levels(), block.original)
			block.original.Hierarchy = nil
		}
		if outH := ranks[block.proxy.Hierarchy]; outH != nil {
			block.original.Hierarchy = outH
			outH.Levels()[block.original] = block.proxy.HierarchyLevel()
		}
	}

	return true, nil
}

// packPlacedDirectedComponents arranges disconnected multi-node components in
// a directed scope using loop-aware bounding boxes. It defaults to a transverse
// 1D strip when compact (aspect ratio <= 3.0), and switches to a balanced 2D
// shelf or column grid when 1D stacking would create an overly wide/tall ribbon.
func packPlacedDirectedComponents(
	placedComps []*layoutgraph.Graph,
	byProxy map[*layoutgraph.Node]*compoundBlock,
	horizontal bool,
) (compMaxW, compMaxH, crossOffset float64) {
	const compGap = layoutgraph.NodeGap * 2
	type compBox struct {
		comp *layoutgraph.Graph
		tl   geo.Point
		w, h float64
	}
	entries := make([]compBox, 0, len(placedComps))
	for _, comp := range placedComps {
		compBlocks := make([]*compoundBlock, 0, len(comp.Nodes))
		for _, n := range comp.Nodes {
			if b := byProxy[n]; b != nil {
				compBlocks = append(compBlocks, b)
			}
		}
		tl, br := blocksBoundingBoxWithLoops(compBlocks)
		if tl == nil || br == nil {
			continue
		}
		entries = append(entries, compBox{comp: comp, tl: *tl, w: br.X - tl.X, h: br.Y - tl.Y})
	}
	if len(entries) == 0 {
		return 0, 0, 0
	}

	type compPlacement struct {
		pos   []geo.Point
		w, h  float64
		ar    float64
		area  float64
		valid bool
	}
	makePlacement := func(pos []geo.Point, w, h float64) compPlacement {
		ar := math.Max(w/math.Max(h, 1.0), h/math.Max(w, 1.0))
		return compPlacement{pos: pos, w: w, h: h, ar: ar, area: w * h, valid: true}
	}

	// Candidate 1: default transverse 1D strip.
	stripPos := make([]geo.Point, len(entries))
	stripOff, stripW, stripH := 0.0, 0.0, 0.0
	for i, e := range entries {
		if horizontal {
			stripPos[i] = geo.Point{X: 0, Y: stripOff}
			stripW = math.Max(stripW, e.w)
			stripH = stripOff + e.h
			stripOff += e.h + compGap
		} else {
			stripPos[i] = geo.Point{X: stripOff, Y: 0}
			stripW = stripOff + e.w
			stripH = math.Max(stripH, e.h)
			stripOff += e.w + compGap
		}
	}
	chosen := makePlacement(stripPos, stripW, stripH)

	if len(entries) >= 2 && chosen.ar > 3.0 {
		totalArea, maxW, maxH := 0.0, 0.0, 0.0
		for _, e := range entries {
			totalArea += (e.w + compGap) * (e.h + compGap)
			maxW = math.Max(maxW, e.w)
			maxH = math.Max(maxH, e.h)
		}
		sqrtSpan := math.Ceil(math.Sqrt(totalArea * 1.25))

		// Candidate 2: 2D horizontal shelf grid.
		rowLimit := math.Max(maxW, sqrtSpan)
		rowPos := make([]geo.Point, len(entries))
		x, y, rowH, rw, rh := 0.0, 0.0, 0.0, 0.0, 0.0
		for i, e := range entries {
			if x > 0 && x+e.w > rowLimit {
				x = 0
				y += rowH + compGap
				rowH = 0
			}
			rowPos[i] = geo.Point{X: math.Round(x), Y: math.Round(y)}
			rw = math.Max(rw, x+e.w)
			rh = math.Max(rh, y+e.h)
			x += e.w + compGap
			rowH = math.Max(rowH, e.h)
		}
		candRow := makePlacement(rowPos, rw, rh)

		// Candidate 3: 2D vertical column grid.
		colLimit := math.Max(maxH, sqrtSpan)
		colPos := make([]geo.Point, len(entries))
		x, y = 0.0, 0.0
		colW, cw, ch := 0.0, 0.0, 0.0
		for i, e := range entries {
			if y > 0 && y+e.h > colLimit {
				y = 0
				x += colW + compGap
				colW = 0
			}
			colPos[i] = geo.Point{X: math.Round(x), Y: math.Round(y)}
			cw = math.Max(cw, x+e.w)
			ch = math.Max(ch, y+e.h)
			y += e.h + compGap
			colW = math.Max(colW, e.w)
		}
		candCol := makePlacement(colPos, cw, ch)

		alt := candRow
		if candCol.ar < alt.ar*0.9 || (candCol.ar <= alt.ar*1.1 && candCol.area < alt.area) {
			alt = candCol
		}
		if alt.ar < chosen.ar*0.8 {
			chosen = alt
		}
	}

	for i, e := range entries {
		dx := chosen.pos[i].X - e.tl.X
		dy := chosen.pos[i].Y - e.tl.Y
		for _, n := range e.comp.Nodes {
			n.Translate(dx, dy)
		}
	}
	if horizontal {
		return chosen.w, chosen.h, chosen.h + compGap
	}
	return chosen.w, chosen.h, chosen.w + compGap
}

// packIsolatedDirectedBlocks places blocks that no connection joins to a
// sibling next to the components already placed in a scope, in a compact
// shelf grid. compW and compH are the extent of those components, and
// crossOffset is where the next component would start across the flow. The
// boxes include the loops and outside labels of every block whose proxy
// already has a TopLeft, so isolated decorations do not collide with each
// other or with the placed components. The directed and nested passes both
// use it.
func packIsolatedDirectedBlocks(isolated []*compoundBlock, dir geo.Orientation, compW, compH, crossOffset float64) {
	if len(isolated) == 0 {
		return
	}
	horizontal := dir.IsHorizontal()
	const gap = float64(layoutgraph.NodeGap)
	type isoBox struct {
		blk        *compoundBlock
		padL, padT float64
		w, h       float64
	}
	entries := make([]isoBox, len(isolated))
	for i, b := range isolated {
		eb := isoBox{blk: b, w: b.proxy.Width, h: b.proxy.Height}
		if b.proxy.TopLeft != nil {
			if tl, br := blocksBoundingBoxWithLoops([]*compoundBlock{b}); tl != nil && br != nil {
				eb.padL = b.proxy.TopLeft.X - tl.X
				eb.padT = b.proxy.TopLeft.Y - tl.Y
				eb.w = br.X - tl.X
				eb.h = br.Y - tl.Y
			}
		}
		entries[i] = eb
	}
	if len(entries) == 1 {
		e := entries[0]
		if horizontal {
			x := e.padL
			if dir == geo.Left && compW > e.w {
				x = compW - e.w + e.padL
			}
			e.blk.proxy.TopLeft = geo.NewPoint(math.Round(x), math.Round(crossOffset+e.padT))
		} else {
			y := e.padT
			if dir == geo.Top && compH > e.h {
				y = compH - e.h + e.padT
			}
			e.blk.proxy.TopLeft = geo.NewPoint(math.Round(crossOffset+e.padL), math.Round(y))
		}
		return
	}

	totalArea := 0.0
	for _, e := range entries {
		totalArea += (e.w + gap) * (e.h + gap)
	}
	sqrtSpan := math.Ceil(math.Sqrt(totalArea * 1.4))

	// Pack into horizontal rows below placed components when the scope flows
	// horizontally or when placed components are already wider than tall;
	// otherwise pack into vertical columns to the right of placed components.
	if horizontal || compW >= compH {
		rowLimit := math.Max(compW, sqrtSpan)
		startY := crossOffset
		if !horizontal {
			startY = compH + gap*2
		}
		x, y, rowH := 0.0, startY, 0.0
		for _, e := range entries {
			if x > 0 && x+e.w > rowLimit {
				x = 0
				y += rowH + gap
				rowH = 0
			}
			e.blk.proxy.TopLeft = geo.NewPoint(math.Round(x+e.padL), math.Round(y+e.padT))
			x += e.w + gap
			rowH = math.Max(rowH, e.h)
		}
		return
	}

	colLimit := math.Max(compH, sqrtSpan)
	x, y, colW := crossOffset, 0.0, 0.0
	for _, e := range entries {
		if y > 0 && y+e.h > colLimit {
			y = 0
			x += colW + gap
			colW = 0
		}
		e.blk.proxy.TopLeft = geo.NewPoint(math.Round(x+e.padL), math.Round(y+e.padT))
		y += e.h + gap
		colW = math.Max(colW, e.w)
	}
}

func blockEndpointOffset(
	endpoint *layoutgraph.Node,
	block *compoundBlock,
	column *int,
	sized map[*compoundBlock]*directedLeafSize,
) geo.Point {
	if block == nil {
		return geo.Point{}
	}
	if block.proxy != nil && sized[block] != nil {
		return geo.Point{X: block.proxy.Width / 2, Y: block.proxy.Height / 2}
	}
	if block.original == nil {
		return geo.Point{}
	}
	return compoundEndpointOffset(endpoint, block.original, column)
}

// refineContainerInterfaces improves cross-container port alignment after outer
// blocks are placed in ranks:
//   - For edge-less port-bank containers, reorders their leaves along the
//     transverse axis by external neighbor barycenters (2 passes so adjacent
//     port-banks mutually align).
//   - For unconstrained containers with internal edges, tests safe rigid X/Y
//     reflections (never reversing positive natural internal flow and never
//     touching containers with explicit direction) when reflection strictly
//     reduces cross-container crossings or wire span.
func (p *directedScopePlacer) refineContainerInterfaces(
	members []*compoundBlock,
	interfaces []compoundInterface,
	edgeRefs []scopedEdgeRef,
	portBanks map[*layoutgraph.Node]bool,
	hybridBanks map[*layoutgraph.Node]bool,
	sized map[*compoundBlock]*directedLeafSize,
	dir geo.Orientation,
) (bool, error) {
	if len(interfaces) == 0 {
		return false, nil
	}
	horizontal := dir.IsHorizontal()
	g := p.g
	recomputeOffsets := func() {
		for i, ref := range edgeRefs {
			interfaces[i].fromOffset = blockEndpointOffset(ref.edge.From, ref.from, ref.edge.FromTableColumnIndex, sized)
			interfaces[i].toOffset = blockEndpointOffset(ref.edge.To, ref.to, ref.edge.ToTableColumnIndex, sized)
		}
	}

	// flowInteriorTravel measures how deep cross-container endpoints sit from
	// the entry/exit boundary face of block b along the outer scope's flow axis.
	// Lower travel means incoming edges land near the entry face and outgoing
	// edges depart near the exit face instead of tunneling through b's interior.
	flowInteriorTravel := func(b *compoundBlock) float64 {
		travel := 0.0
		bLvl := b.proxy.HierarchyLevel()
		w, h := b.original.Width, b.original.Height
		distToFace := func(off geo.Point, towardEntry bool) float64 {
			switch dir {
			case geo.Right:
				if towardEntry {
					return off.X
				}
				return w - off.X
			case geo.Left:
				if towardEntry {
					return w - off.X
				}
				return off.X
			case geo.Top:
				if towardEntry {
					return h - off.Y
				}
				return off.Y
			default: // Bottom
				if towardEntry {
					return off.Y
				}
				return h - off.Y
			}
		}
		for _, iface := range interfaces {
			if iface.from == b && iface.to != b {
				peerLvl := iface.to.proxy.HierarchyLevel()
				if peerLvl > bLvl {
					travel += distToFace(iface.fromOffset, false)
				} else if peerLvl < bLvl {
					travel += distToFace(iface.fromOffset, true)
				}
			} else if iface.to == b && iface.from != b {
				peerLvl := iface.from.proxy.HierarchyLevel()
				if peerLvl < bLvl {
					travel += distToFace(iface.toOffset, true)
				} else if peerLvl > bLvl {
					travel += distToFace(iface.toOffset, false)
				}
			}
		}
		return travel
	}

	changed := false
	// Pass 1: Reorder leaves inside edge-less port-bank containers (up to 3 sweeps
	// so adjacent port-banks converge to parallel, zero-crossing alignment).
	hasPortBanks := false
	for _, b := range members {
		if portBanks[b.original] {
			hasPortBanks = true
			break
		}
	}
	if hasPortBanks {
		// Sort members by level order (left-to-right, then right-to-left).
		ordered := append([]*compoundBlock(nil), members...)
		xsort.StableFunc(ordered, func(a, b *compoundBlock) int {
			return cmp.Compare(a.proxy.HierarchyLevel(), b.proxy.HierarchyLevel())
		})
		for sweep := 0; sweep < 3; sweep++ {
			sweepOrder := ordered
			if sweep%2 == 1 {
				rev := make([]*compoundBlock, len(ordered))
				for i := range ordered {
					rev[i] = ordered[len(ordered)-1-i]
				}
				sweepOrder = rev
			}
			for _, b := range sweepOrder {
				if err := p.guard.Step(); err != nil {
					return changed, err
				}
				if !portBanks[b.original] {
					continue
				}
				if p.reorderPortBankByPeers(b, interfaces, edgeRefs, horizontal) {
					recomputeOffsets()
					changed = true
				}
			}
		}
	}

	// Pass 2: Test safe rigid reflections on unconstrained containers with internal edges.
	baseScore, err := compoundInterfaceScore(interfaces, horizontal, p.guard)
	if err != nil {
		return changed, err
	}
	for _, b := range members {
		c := b.original
		if !c.IsContainer() || portBanks[c] || g.Direction(c) != geo.NONE || c.Sequence != nil || c.IsInvisible {
			continue
		}
		if !canSafelyReflectContainer(g, c, p.authoredNears) {
			continue
		}
		// Require at least 2 cross-container interfaces touching this block.
		touchCount := 0
		for _, iface := range interfaces {
			if iface.from == b || iface.to == b {
				touchCount++
			}
		}
		if touchCount < 2 {
			continue
		}

		netX, netY, err := internalDirectedNetFlow(g, c, p.guard)
		if err != nil {
			return changed, err
		}
		hasNestedContainer := false
		for _, kid := range g.Containers[c] {
			if kid.IsContainer() {
				hasNestedContainer = true
				break
			}
		}
		// Never flip an axis that would turn a natural left-to-right (+X) or
		// top-to-bottom (+Y) internal flow backwards. For hybrid directed-bank
		// containers already oriented along dir (including geo.Top / geo.Left),
		// never reflect along the flow axis.
		allowFlipX := netX <= 0
		allowFlipY := !hasNestedContainer && netY <= 0
		if hybridBanks[c] {
			if horizontal {
				allowFlipX = false
			} else {
				allowFlipY = false
			}
		}

		type reflCandidate struct {
			flipX, flipY bool
		}
		var trials []reflCandidate
		if allowFlipX {
			trials = append(trials, reflCandidate{true, false})
		}
		if allowFlipY {
			trials = append(trials, reflCandidate{false, true})
		}
		if allowFlipX && allowFlipY {
			trials = append(trials, reflCandidate{true, true})
		}
		if len(trials) == 0 {
			continue
		}

		origSnap := snapshotSubtree(g, c)
		bestSnap := origSnap
		bestScore := baseScore
		bestTravel := flowInteriorTravel(b)
		bestReflected := false

		for _, tr := range trials {
			restoreSubtree(origSnap)
			reflectContainerChildren(g, c, tr.flipX, tr.flipY)
			recomputeOffsets()
			candScore, err := compoundInterfaceScore(interfaces, horizontal, p.guard)
			if err != nil {
				restoreSubtree(origSnap)
				recomputeOffsets()
				return changed, err
			}
			candTravel := flowInteriorTravel(b)
			betterCross := candScore.crossings < bestScore.crossings
			betterTravel := candScore.crossings == bestScore.crossings && candTravel < bestTravel*0.85 && bestTravel-candTravel > 40
			betterSpan := candScore.crossings == bestScore.crossings && candTravel <= bestTravel+10 && candScore.span < bestScore.span*0.90 && bestScore.span-candScore.span > 15
			if betterCross || betterTravel || betterSpan {
				bestScore = candScore
				bestTravel = candTravel
				bestSnap = snapshotSubtree(g, c)
				bestReflected = true
			}
		}
		restoreSubtree(bestSnap)
		recomputeOffsets()
		if bestReflected {
			baseScore = bestScore
			changed = true
		}
	}

	return changed, nil
}

func (p *directedScopePlacer) reorderPortBankByPeers(
	b *compoundBlock,
	interfaces []compoundInterface,
	edgeRefs []scopedEdgeRef,
	horizontal bool,
) bool {
	c := b.original
	kids := append([]*layoutgraph.Node(nil), p.g.Containers[c]...)
	if len(kids) < 2 || c.TopLeft == nil || b.proxy == nil || b.proxy.TopLeft == nil {
		return false
	}
	kidIdx := make(map[*layoutgraph.Node]int, len(kids))
	for i, k := range kids {
		kidIdx[k] = i
	}
	type target struct {
		sum float64
		cnt int
	}
	targets := make([]target, len(kids))
	for i, ref := range edgeRefs {
		iface := interfaces[i]
		if idx, ok := kidIdx[ref.edge.From]; ok && ref.from == b {
			pt := geo.Point{X: iface.to.proxy.TopLeft.X + iface.toOffset.X, Y: iface.to.proxy.TopLeft.Y + iface.toOffset.Y}
			if horizontal {
				targets[idx].sum += pt.Y
			} else {
				targets[idx].sum += pt.X
			}
			targets[idx].cnt++
		}
		if idx, ok := kidIdx[ref.edge.To]; ok && ref.to == b {
			pt := geo.Point{X: iface.from.proxy.TopLeft.X + iface.fromOffset.X, Y: iface.from.proxy.TopLeft.Y + iface.fromOffset.Y}
			if horizontal {
				targets[idx].sum += pt.Y
			} else {
				targets[idx].sum += pt.X
			}
			targets[idx].cnt++
		}
	}

	type item struct {
		node  *layoutgraph.Node
		pos   float64
		score float64
	}
	items := make([]item, len(kids))
	for i, k := range kids {
		// Express current positions in proxy coordinate space so unconnected
		// leaves compare on the same axis as peer targets.
		pos := b.proxy.TopLeft.X + (k.Center().X - c.TopLeft.X)
		if horizontal {
			pos = b.proxy.TopLeft.Y + (k.Center().Y - c.TopLeft.Y)
		}
		it := item{node: k, pos: pos}
		if targets[i].cnt > 0 {
			it.score = targets[i].sum / float64(targets[i].cnt)
		} else {
			it.score = pos
		}
		items[i] = it
	}
	// Sort by current position first to compare against proposed order.
	xsort.Func(items, func(a, b item) int { return cmp.Compare(a.pos, b.pos) })
	before := make([]*layoutgraph.Node, len(items))
	for i, it := range items {
		before[i] = it.node
	}

	xsort.StableFunc(items, func(a, b item) int {
		if d := cmp.Compare(a.score, b.score); d != 0 {
			return d
		}
		return cmp.Compare(p.orderOf(a.node.ID), p.orderOf(b.node.ID))
	})

	changed := false
	ordered := make([]*layoutgraph.Node, len(items))
	for i, it := range items {
		ordered[i] = it.node
		if ordered[i] != before[i] {
			changed = true
		}
	}
	if !changed {
		return false
	}

	// Repack leaves in-place preserving container TopLeft, Width, and Height.
	origTL := c.TopLeft.Copy()
	origW, origH := c.Width, c.Height
	p.packPortBank(c, horizontal, ordered)
	c.TopLeft = origTL
	c.Width, c.Height = origW, origH
	tl, br := layoutgraph.Nodes(ordered).BoundingBox()
	if tl != nil && br != nil {
		padding := p.g.ContainerPadding(c, false)
		start := c.InsidePlacement(br.X-tl.X, br.Y-tl.Y, padding)
		dx, dy := start.X-tl.X, start.Y-tl.Y
		for _, k := range ordered {
			k.Translate(dx, dy)
		}
	}
	return true
}

func canSafelyReflectContainer(g *layoutgraph.Graph, c *layoutgraph.Node, authoredNears map[layoutgraph.EntityID]bool) bool {
	if isTreeSentinelNode(g, c) {
		return false
	}
	if st := c.ShapeType(); st != "" && st != shape.SQUARE_TYPE && st != shape.REAL_SQUARE_TYPE {
		return false
	}
	desc := g.AllDescendantNodes(c, false)
	if len(desc) < 2 {
		return false
	}
	for _, n := range desc {
		if n.TopLeft == nil || n.FixedTopLeft != nil || n.Sequence != nil || g.IsSequenceVessel(n) || n.IsClusterVessel() ||
			n.Cluster != nil || g.NodeToTree[n] != nil || isTreeSentinelNode(g, n) ||
			n.IsTable() || n.Hierarchy != nil || n.Is3D || n.IsMultiple || n.Icon != nil ||
			authoredNears[n.ID] || g.Direction(n) != geo.NONE ||
			(n.Label != nil && n.Label.Position.IsOutside()) ||
			n.LoopOffsets[geo.Top] > 0 || n.LoopOffsets[geo.Bottom] > 0 || n.LoopOffsets[geo.Left] > 0 || n.LoopOffsets[geo.Right] > 0 {
			return false
		}
	}
	return true
}

func internalDirectedNetFlow(g *layoutgraph.Graph, c *layoutgraph.Node, guard *limits.WorkGuard) (netX, netY float64, err error) {
	desc := g.AllDescendantNodes(c, false)
	inC := make(map[*layoutgraph.Node]bool, len(desc))
	for _, n := range desc {
		inC[n] = true
	}
	for _, e := range g.Edges {
		if err := guard.Step(); err != nil {
			return 0, 0, err
		}
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		from, to, directed := e.DirectedEndpoints()
		if !directed || !inC[from] || !inC[to] || from.TopLeft == nil || to.TopLeft == nil {
			continue
		}
		a, b := from.Center(), to.Center()
		dx, dy := b.X-a.X, b.Y-a.Y
		if math.Abs(dx) >= math.Abs(dy) {
			if dx > 5 {
				netX++
			} else if dx < -5 {
				netX--
			}
		} else {
			if dy > 5 {
				netY++
			} else if dy < -5 {
				netY--
			}
		}
	}
	return netX, netY, nil
}

func reflectContainerChildren(g *layoutgraph.Graph, c *layoutgraph.Node, flipX, flipY bool) {
	desc := g.AllDescendantNodes(c, false)
	if len(desc) == 0 {
		return
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, n := range desc {
		if n.TopLeft == nil {
			continue
		}
		minX = math.Min(minX, n.TopLeft.X)
		minY = math.Min(minY, n.TopLeft.Y)
		maxX = math.Max(maxX, n.TopLeft.X+n.Width)
		maxY = math.Max(maxY, n.TopLeft.Y+n.Height)
	}
	if math.IsInf(minX, 1) {
		return
	}
	sumX := minX + maxX
	sumY := minY + maxY
	for _, n := range desc {
		if n.TopLeft == nil {
			continue
		}
		x, y := n.TopLeft.X, n.TopLeft.Y
		if flipX {
			x = math.Round(sumX - (n.TopLeft.X + n.Width))
		}
		if flipY {
			y = math.Round(sumY - (n.TopLeft.Y + n.Height))
		}
		n.TopLeft = geo.NewPoint(x, y)
	}
}

const maxDirectedPairWeight = 4

type directedNodePair struct {
	from, to *layoutgraph.Node
}

func buildDirectedPairWeights(origEndpoints map[directedNodePair]map[[2]layoutgraph.EntityID]struct{}) map[directedNodePair]int {
	if len(origEndpoints) == 0 {
		return nil
	}
	weights := make(map[directedNodePair]int, len(origEndpoints))
	for pair, endpoints := range origEndpoints {
		w := len(endpoints)
		if w > maxDirectedPairWeight {
			w = maxDirectedPairWeight
		}
		if w < 1 {
			w = 1
		}
		weights[pair] = w
	}
	return weights
}

func directedPairWeight(pairWeights map[directedNodePair]int, from, to *layoutgraph.Node) int {
	if w := pairWeights[directedNodePair{from, to}]; w > 0 {
		return w
	}
	return 1
}

// rankDirectedComponent builds an acyclic ranking for a connected component in
// an explicitly directed scope using unit pair weights.
func (p *directedScopePlacer) rankDirectedComponent(ctx context.Context, comp *layoutgraph.Graph) (*layoutgraph.Hierarchy, bool, error) {
	return p.rankDirectedComponentWeighted(ctx, comp, nil)
}

// rankDirectedComponentWeighted builds an acyclic ranking for a connected
// component in an explicitly directed scope. Duplicate parallel edges between
// the same leaf endpoints count once so repeated return arcs never flip a
// workflow backwards, while distinct cross-container leaf pairs carry capped
// multiplicity weight (up to maxDirectedPairWeight) so multi-edge forward
// bundles beat smaller return arcs.
func (p *directedScopePlacer) rankDirectedComponentWeighted(ctx context.Context, comp *layoutgraph.Graph, pairWeights map[directedNodePair]int) (*layoutgraph.Hierarchy, bool, error) {
	directedPairs := make(map[directedNodePair]int)
	totalWeight := 0
	for _, e := range comp.Edges {
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		if from, to, directed := e.DirectedEndpoints(); directed && from != to {
			dp := directedNodePair{from, to}
			if _, ok := directedPairs[dp]; !ok {
				w := directedPairWeight(pairWeights, from, to)
				directedPairs[dp] = w
				totalWeight += w
			}
		}
	}

	var bestDAG *layoutgraph.Graph
	if len(directedPairs) > 0 {
		dfsDAG, dfsBack, dfsBackWeight, hasSources, err := p.makeAuthoringOrderDAGWeighted(ctx, comp, false, pairWeights)
		if err != nil {
			return nil, false, err
		}
		bestDAG = dfsDAG
		bestBack := dfsBack
		bestBackWeight := dfsBackWeight

		// If there are back-edges, also evaluate weighted Eades-Lin-Smyth +
		// 1-opt FAS over unique directed pairs. For graphs with true sources,
		// keep the source-anchored authoring order unless FAS saves >1 unique
		// back-edge (or saves >=2 weighted back-edges without adding back-pairs);
		// for pure cyclic graphs without sources, adopt FAS whenever it cuts
		// strictly more weighted back-edges (tie-breaking on unique back-pairs).
		if bestBack > 0 {
			fasDAG, fasBack, fasBackWeight, err := p.makeMinFASDAGWeighted(ctx, comp, pairWeights)
			if err != nil {
				return nil, false, err
			}
			adoptFAS := false
			if fasDAG != nil {
				if hasSources {
					adoptFAS = (bestBack-fasBack > 1 && fasBackWeight <= bestBackWeight) ||
						(bestBackWeight-fasBackWeight >= 2 && fasBack <= bestBack)
				} else {
					adoptFAS = fasBackWeight < bestBackWeight ||
						(fasBackWeight == bestBackWeight && fasBack < bestBack)
				}
			}
			if adoptFAS {
				bestDAG = fasDAG
				bestBack = fasBack
				bestBackWeight = fasBackWeight
			}
		}

		// Refuse to layer if both weighted flow and unique directed pairs fail to go majority-forward.
		if bestBackWeight > totalWeight/2 && bestBack > len(directedPairs)/2 && len(directedPairs) >= 3 {
			return nil, false, nil
		}
	} else {
		// Component has only bidirectional (<->) or undirected (--) edges in an
		// explicitly directed scope: follow authored From -> To declaration order.
		neutralDAG, _, _, _, err := p.makeAuthoringOrderDAGWeighted(ctx, comp, true, nil)
		if err != nil {
			return nil, false, err
		}
		bestDAG = neutralDAG
	}

	if len(bestDAG.Edges) == 0 {
		return nil, false, nil
	}
	ranks, err := rankDAGForPlacement(ctx, bestDAG, p.opts.LatestRanks)
	if err != nil {
		return nil, false, err
	}
	h := layoutgraph.NewHierarchy()
	h.ReplaceLevels(mapDAGToGraphLevels(comp, ranks.nodeToLevel))
	h.LevelCount = ranks.levelCount
	return h, h.LevelCount >= 2, nil
}

// makeMinFASDAG computes a low-back-edge linear ordering on unique directed
// pairs using unit pair weights.
func (p *directedScopePlacer) makeMinFASDAG(ctx context.Context, comp *layoutgraph.Graph) (*layoutgraph.Graph, int, error) {
	dag, backPairs, _, err := p.makeMinFASDAGWeighted(ctx, comp, nil)
	return dag, backPairs, err
}

// makeMinFASDAGWeighted computes a low-back-edge linear ordering on unique
// directed pairs using the weighted Eades-Lin-Smyth greedy FAS heuristic
// followed by deterministic weighted 1-opt single-node insertion hill climbing
// (for components up to 64 nodes).
func (p *directedScopePlacer) makeMinFASDAGWeighted(ctx context.Context, comp *layoutgraph.Graph, pairWeights map[directedNodePair]int) (*layoutgraph.Graph, int, int, error) {
	n := len(comp.Nodes)
	if n < 2 {
		return nil, 0, 0, nil
	}
	idxOf := make(map[*layoutgraph.Node]int, n)
	for i, node := range comp.Nodes {
		idxOf[node] = i
	}

	type edgePair struct{ u, v, weight int }
	type adjEntry struct{ node, weight int }
	seen := make(map[[2]int]bool)
	var pairs []edgePair
	written := writtenOrders(ctx)
	var neutral, inOrder []*layoutgraph.Edge
	for _, e := range comp.Edges {
		if err := p.guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		if from, to, directed := e.DirectedEndpoints(); directed && from != to {
			key := [2]int{idxOf[from], idxOf[to]}
			if !seen[key] {
				seen[key] = true
				pairs = append(pairs, edgePair{
					u:      key[0],
					v:      key[1],
					weight: directedPairWeight(pairWeights, from, to),
				})
			}
		} else if _, ok := written[e.ID]; ok {
			inOrder = append(inOrder, e)
		} else if e.From != e.To {
			neutral = append(neutral, e)
		}
	}
	if len(pairs) == 0 {
		return nil, 0, 0, nil
	}

	// Weighted Eades-Lin-Smyth greedy FAS heuristic.
	outAdj := make([][]adjEntry, n)
	inAdj := make([][]adjEntry, n)
	inDeg := make([]int, n)
	outDeg := make([]int, n)
	for _, ep := range pairs {
		outAdj[ep.u] = append(outAdj[ep.u], adjEntry{node: ep.v, weight: ep.weight})
		inAdj[ep.v] = append(inAdj[ep.v], adjEntry{node: ep.u, weight: ep.weight})
		outDeg[ep.u] += ep.weight
		inDeg[ep.v] += ep.weight
	}
	active := make([]bool, n)
	for i := 0; i < n; i++ {
		active[i] = true
	}
	removeNode := func(u int) {
		active[u] = false
		for _, adj := range outAdj[u] {
			if active[adj.node] {
				inDeg[adj.node] -= adj.weight
			}
		}
		for _, adj := range inAdj[u] {
			if active[adj.node] {
				outDeg[adj.node] -= adj.weight
			}
		}
	}

	var left, right []int
	remaining := n
	for remaining > 0 {
		if err := p.guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		// Peel sinks.
		peeled := true
		for peeled {
			peeled = false
			for i := 0; i < n; i++ {
				if err := p.guard.Step(); err != nil {
					return nil, 0, 0, err
				}
				if active[i] && outDeg[i] == 0 {
					right = append(right, i)
					removeNode(i)
					remaining--
					peeled = true
				}
			}
		}
		// Peel sources.
		peeled = true
		for peeled {
			peeled = false
			for i := 0; i < n; i++ {
				if err := p.guard.Step(); err != nil {
					return nil, 0, 0, err
				}
				if active[i] && inDeg[i] == 0 {
					left = append(left, i)
					removeNode(i)
					remaining--
					peeled = true
				}
			}
		}
		if remaining == 0 {
			break
		}
		// Pick active vertex maximizing weighted (outDeg - inDeg), tie-breaking by authored order.
		bestU := -1
		bestDelta := math.MinInt
		for i := 0; i < n; i++ {
			if !active[i] {
				continue
			}
			delta := outDeg[i] - inDeg[i]
			if delta > bestDelta {
				bestDelta = delta
				bestU = i
			}
		}
		left = append(left, bestU)
		removeNode(bestU)
		remaining--
	}

	order := make([]int, 0, n)
	order = append(order, left...)
	for i := len(right) - 1; i >= 0; i-- {
		order = append(order, right[i])
	}

	// Deterministic weighted 1-opt insertion hill climbing for small/medium cyclic
	// graphs, evaluating every insertion slot j in O(n + deg(u)) incremental time.
	pos := make([]int, n)
	for i, u := range order {
		pos[u] = i
	}
	bestBackPairs := 0
	bestBackWeight := 0
	for _, ep := range pairs {
		if err := p.guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		if pos[ep.u] > pos[ep.v] {
			bestBackPairs++
			bestBackWeight += ep.weight
		}
	}
	if n <= 64 && bestBackPairs > 0 {
		outMark := make([]int, n)
		inMark := make([]int, n)
		outWeight := make([]int, n)
		inWeight := make([]int, n)
		markEpoch := 0
		for pass := 0; pass < 8 && bestBackPairs > 0; pass++ {
			improved := false
			for i := 0; i < n; i++ {
				if err := p.guard.Step(); err != nil {
					return nil, 0, 0, err
				}
				u := order[i]
				markEpoch++
				curIncidentBackPairs := 0
				curIncidentBackWeight := 0
				totalInWeight := 0
				for _, adj := range outAdj[u] {
					if err := p.guard.Step(); err != nil {
						return nil, 0, 0, err
					}
					outMark[adj.node] = markEpoch
					outWeight[adj.node] = adj.weight
					if pos[adj.node] < i {
						curIncidentBackPairs++
						curIncidentBackWeight += adj.weight
					}
				}
				for _, adj := range inAdj[u] {
					if err := p.guard.Step(); err != nil {
						return nil, 0, 0, err
					}
					inMark[adj.node] = markEpoch
					inWeight[adj.node] = adj.weight
					totalInWeight += adj.weight
					if pos[adj.node] > i {
						curIncidentBackPairs++
						curIncidentBackWeight += adj.weight
					}
				}

				// Sweep insertion slot j from 0..n-1 in O(n) by tracking the single
				// neighbor crossing past u at each step.
				pairsAtJ := bestBackPairs - curIncidentBackPairs + len(inAdj[u])
				weightAtJ := bestBackWeight - curIncidentBackWeight + totalInWeight
				bestPos := i
				for j := 0; j < n; j++ {
					if err := p.guard.Step(); err != nil {
						return nil, 0, 0, err
					}
					if j != i && (weightAtJ < bestBackWeight || (weightAtJ == bestBackWeight && pairsAtJ < bestBackPairs)) {
						bestBackWeight = weightAtJ
						bestBackPairs = pairsAtJ
						bestPos = j
					}
					if j < n-1 {
						w := order[j]
						if j >= i {
							w = order[j+1]
						}
						if outMark[w] == markEpoch {
							pairsAtJ++
							weightAtJ += outWeight[w]
						}
						if inMark[w] == markEpoch {
							pairsAtJ--
							weightAtJ -= inWeight[w]
						}
					}
				}
				if bestPos != i {
					if bestPos < i {
						copy(order[bestPos+1:i+1], order[bestPos:i])
						order[bestPos] = u
						for k := bestPos; k <= i; k++ {
							pos[order[k]] = k
						}
					} else {
						copy(order[i:bestPos], order[i+1:bestPos+1])
						order[bestPos] = u
						for k := i; k <= bestPos; k++ {
							pos[order[k]] = k
						}
					}
					improved = true
				}
			}
			if !improved {
				break
			}
		}
	}

	for i, u := range order {
		pos[u] = i
	}

	dag := layoutgraph.NewGraph()
	dagNodes := make([]*layoutgraph.Node, n)
	for i, orig := range comp.Nodes {
		cn := dag.AddNode(layoutgraph.NewNode(orig.ID, orig.Width, orig.Height))
		cn.D2ID = orig.D2ID
		dagNodes[i] = cn
	}
	connect := func(u, v int) {
		e := dag.Connect(dagNodes[u], dagNodes[v])
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	backCount := 0
	backWeight := 0
	for _, ep := range pairs {
		if pos[ep.u] > pos[ep.v] {
			backCount++
			backWeight += ep.weight
			connect(ep.v, ep.u)
		} else {
			connect(ep.u, ep.v)
		}
	}
	if len(inOrder) > 0 {
		nodes := make(map[*layoutgraph.Node]*layoutgraph.Node, n)
		for i, orig := range comp.Nodes {
			nodes[orig] = dagNodes[i]
		}
		if err := orientWritten(dag, nodes, inOrder, written, p.guard); err != nil {
			return nil, 0, 0, err
		}
		// The connections in written order can overrule the linear order, so
		// the remaining neutral edges follow the DAG's order instead.
		topo, err := topologicalOrder(dag, p.guard)
		if err != nil {
			return nil, 0, 0, err
		}
		for i, dn := range dagNodes {
			pos[i] = topo[dn]
		}
	}
	for _, e := range neutral {
		u, v := idxOf[e.From], idxOf[e.To]
		if pos[u] > pos[v] {
			u, v = v, u
		}
		connect(u, v)
	}
	if err := removeDuplicateEdges(ctx, dag); err != nil {
		return nil, 0, 0, err
	}
	if err := chargeHierarchySort(p.guard, len(dag.Edges)); err != nil {
		return nil, 0, 0, err
	}
	xsort.Func(dag.Edges, func(a, b *layoutgraph.Edge) int {
		if d := cmp.Compare(a.From.ID, b.From.ID); d != 0 {
			return d
		}
		return cmp.Compare(a.To.ID, b.To.ID)
	})
	for i, e := range dag.Edges {
		e.ID = layoutgraph.EntityID(i + 1)
	}
	return dag, backCount, backWeight, nil
}

// makeAuthoringOrderDAG constructs a simple DAG by DFS starting at true sources
// (in-degree 0) in authored declaration order using unit pair weights.
func (p *directedScopePlacer) makeAuthoringOrderDAG(ctx context.Context, comp *layoutgraph.Graph, orientNeutralAsAuthored bool) (*layoutgraph.Graph, int, bool, error) {
	dag, backPairs, _, hasSources, err := p.makeAuthoringOrderDAGWeighted(ctx, comp, orientNeutralAsAuthored, nil)
	return dag, backPairs, hasSources, err
}

func (p *directedScopePlacer) makeAuthoringOrderDAGWeighted(ctx context.Context, comp *layoutgraph.Graph, orientNeutralAsAuthored bool, pairWeights map[directedNodePair]int) (*layoutgraph.Graph, int, int, bool, error) {
	dag := layoutgraph.NewGraph()
	nodes := make(map[*layoutgraph.Node]*layoutgraph.Node, len(comp.Nodes))
	inDeg := make(map[*layoutgraph.Node]int, len(comp.Nodes))
	for _, n := range comp.Nodes {
		if err := p.guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		cn := dag.AddNode(layoutgraph.NewNode(n.ID, n.Width, n.Height))
		cn.D2ID = n.D2ID
		nodes[n] = cn
	}

	type rawEdge struct {
		from, to *layoutgraph.Node
		weight   int
	}
	seenPair := make(map[directedNodePair]bool)
	var rawDirected []rawEdge
	written := writtenOrders(ctx)
	var neutral, inOrder []*layoutgraph.Edge
	for _, e := range comp.Edges {
		if err := p.guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		if from, to, directed := e.DirectedEndpoints(); directed && from != to {
			dp := directedNodePair{nodes[from], nodes[to]}
			if !seenPair[dp] {
				seenPair[dp] = true
				rawDirected = append(rawDirected, rawEdge{
					from:   dp.from,
					to:     dp.to,
					weight: directedPairWeight(pairWeights, from, to),
				})
				inDeg[dp.to]++
			}
		} else if _, ok := written[e.ID]; ok {
			inOrder = append(inOrder, e)
		} else if orientNeutralAsAuthored && e.From != e.To {
			dp := directedNodePair{nodes[e.From], nodes[e.To]}
			if !seenPair[dp] {
				seenPair[dp] = true
				rawDirected = append(rawDirected, rawEdge{from: dp.from, to: dp.to, weight: 1})
				inDeg[dp.to]++
			}
		} else if e.From != e.To {
			neutral = append(neutral, e)
		}
	}

	adj := make(map[*layoutgraph.Node][]*layoutgraph.Node, len(dag.Nodes))
	for _, re := range rawDirected {
		adj[re.from] = append(adj[re.from], re.to)
	}

	var starts []*layoutgraph.Node
	hasSources := false
	for _, n := range dag.Nodes {
		if inDeg[n] == 0 {
			starts = append(starts, n)
			hasSources = true
		}
	}
	for _, n := range dag.Nodes {
		if inDeg[n] > 0 {
			starts = append(starts, n)
		}
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[*layoutgraph.Node]int, len(dag.Nodes))
	backPairs := make(map[[2]*layoutgraph.Node]bool)

	type dfsFrame struct {
		u       *layoutgraph.Node
		nextIdx int
	}
	var stack []dfsFrame
	for _, s := range starts {
		if state[s] != unvisited {
			continue
		}
		state[s] = visiting
		stack = append(stack, dfsFrame{u: s})
		for len(stack) > 0 {
			if err := p.guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			top := &stack[len(stack)-1]
			neighbors := adj[top.u]
			if top.nextIdx >= len(neighbors) {
				state[top.u] = visited
				stack = stack[:len(stack)-1]
				continue
			}
			v := neighbors[top.nextIdx]
			top.nextIdx++
			switch state[v] {
			case visiting:
				backPairs[[2]*layoutgraph.Node{top.u, v}] = true
			case unvisited:
				state[v] = visiting
				stack = append(stack, dfsFrame{u: v})
			}
		}
	}

	connect := func(from, to *layoutgraph.Node) {
		e := dag.Connect(from, to)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	backCount := 0
	backWeight := 0
	for _, re := range rawDirected {
		if backPairs[[2]*layoutgraph.Node{re.from, re.to}] {
			backCount++
			backWeight += re.weight
			connect(re.to, re.from)
		} else {
			connect(re.from, re.to)
		}
	}
	if len(inOrder) > 0 {
		if err := orientWritten(dag, nodes, inOrder, written, p.guard); err != nil {
			return nil, 0, 0, false, err
		}
	}

	if len(neutral) > 0 {
		topo, err := topologicalOrder(dag, p.guard)
		if err != nil {
			return nil, 0, 0, false, err
		}
		for _, e := range neutral {
			from, to := nodes[e.From], nodes[e.To]
			if topo[from] > topo[to] {
				from, to = to, from
			}
			connect(from, to)
		}
	}
	if err := removeDuplicateEdges(ctx, dag); err != nil {
		return nil, 0, 0, false, err
	}
	if err := chargeHierarchySort(p.guard, len(dag.Edges)); err != nil {
		return nil, 0, 0, false, err
	}
	xsort.Func(dag.Edges, func(a, b *layoutgraph.Edge) int {
		if d := cmp.Compare(a.From.ID, b.From.ID); d != 0 {
			return d
		}
		return cmp.Compare(a.To.ID, b.To.ID)
	})
	for i, e := range dag.Edges {
		e.ID = layoutgraph.EntityID(i + 1)
	}
	return dag, backCount, backWeight, hasSources, nil
}

// pavaOptions adapt alignCompoundBlocksPAVA to the nested placement. The
// directed pass uses the zero value.
type pavaOptions struct {
	// room, when not nil, gives the least gap that two neighbors of a row, a
	// before b, need; the minimum gap between them widens to it.
	room func(a, b *compoundBlock) float64
	// keep keeps a block where it is unless the links that a pass aligns it
	// by agree on one place, more than half a pixel away. A pass aligns a
	// block by its links to the ranks on one side, the last pass by all of
	// them. The mean of several places would cost the connections that run
	// straight there now, and half a pixel is where two middles round
	// apart: following it would move the blocks a pixel each pass.
	keep bool
	// held, when not nil, marks the interfaces, by index, that must not
	// move their blocks: both blocks of such a link stay where they are in
	// every pass that aligns them by a link. A pass that aligns a block by
	// none weighs it next to nothing, held or not, so it gives way to a
	// neighbor that lines up: a held link cannot run straight between the
	// middles of its blocks anyway.
	held []bool
	// median, with keep and when not nil, moves a block whose links ask for
	// different places, and no held one, toward the lowest place that links
	// of at least half its weight ask for or for less: one of its
	// connections can then run straight, and the rest of the row gives way
	// only as far as its own blocks allow. *median is set when a block moves
	// there.
	median *bool
}

// pavaStay is the weight of a block that stays where it is: its neighbors in
// the row give way to it rather than drag it along.
const pavaStay = 1e6

// alignCompoundBlocksPAVA aligns compound blocks along the cross axis toward
// the actual interior endpoint coordinates of their connected neighbors using
// weighted isotonic regression (Pooled Adjacent Violators Algorithm). Unlike
// greedy left-to-right pushing, PAVA centers colliding sibling groups
// symmetrically around their mean target while strictly preserving sibling
// ordering, minimum gaps, and dummy-node corridor separations.
func alignCompoundBlocksPAVA(blocks []*compoundBlock, interfaces []compoundInterface, horizontal bool, opts pavaOptions, guard *limits.WorkGuard) error {
	if len(blocks) < 2 || len(interfaces) == 0 {
		return nil
	}
	rows := make(map[int][]*compoundBlock)
	maxLevel := 0
	for _, b := range blocks {
		lvl := b.proxy.HierarchyLevel()
		rows[lvl] = append(rows[lvl], b)
		maxLevel = max(maxLevel, lvl)
	}
	posOf := func(b *compoundBlock) float64 {
		if horizontal {
			return b.proxy.TopLeft.Y
		}
		return b.proxy.TopLeft.X
	}
	sizeOf := func(b *compoundBlock) float64 {
		if horizontal {
			return b.proxy.Height
		}
		return b.proxy.Width
	}
	setPos := func(b *compoundBlock, v float64) {
		if horizontal {
			b.proxy.TopLeft.Y = math.Round(v)
		} else {
			b.proxy.TopLeft.X = math.Round(v)
		}
	}
	offOf := func(pt geo.Point) float64 {
		if horizontal {
			return pt.Y
		}
		return pt.X
	}

	for lvl := range rows {
		xsort.StableFunc(rows[lvl], func(a, b *compoundBlock) int {
			return cmp.Compare(posOf(a), posOf(b))
		})
	}

	// Preserve at least siblingSpacing when Brandes-Kopf already left a wide
	// dummy-corridor gap between two siblings on the same row. Using >=
	// siblingSpacing-1 ensures a second PAVA pass never crushes a preserved
	// corridor down to NodeGap.
	rowGaps := make(map[int][]float64, len(rows))
	for lvl, row := range rows {
		if len(row) < 2 {
			continue
		}
		gaps := make([]float64, len(row)-1)
		for i := 0; i+1 < len(row); i++ {
			existing := posOf(row[i+1]) - (posOf(row[i]) + sizeOf(row[i]))
			g := float64(layoutgraph.NodeGap)
			if existing >= siblingSpacing-1 {
				g = siblingSpacing
			}
			if opts.room != nil {
				g = max(g, opts.room(row[i], row[i+1]))
			}
			gaps[i] = g
		}
		rowGaps[lvl] = gaps
	}

	type link struct {
		peer    *compoundBlock
		selfOff float64
		peerOff float64
		peerLvl int
	}
	adj := make(map[*compoundBlock][]link, len(blocks))
	held := make(map[*compoundBlock]bool)
	for i, e := range interfaces {
		adj[e.from] = append(adj[e.from], link{e.to, offOf(e.fromOffset), offOf(e.toOffset), e.to.proxy.HierarchyLevel()})
		adj[e.to] = append(adj[e.to], link{e.from, offOf(e.toOffset), offOf(e.fromOffset), e.from.proxy.HierarchyLevel()})
		if opts.held != nil && opts.held[i] {
			held[e.from], held[e.to] = true, true
		}
	}

	// medianOf returns the lowest of the places that b's links to the ranks
	// on side ask for, from all ranks when side is 0, that links of at least
	// half their weight, wSum, ask for or for less. A link weighs less the
	// more ranks it spans, as in the mean.
	medianOf := func(b *compoundBlock, lvl, side int, wSum float64) (float64, error) {
		if err := guard.Add(int64(len(adj[b])) * int64(len(adj[b]))); err != nil {
			return 0, err
		}
		faces := func(l link) bool {
			return l.peerLvl != lvl && (side == 0 || (side < 0) == (l.peerLvl < lvl))
		}
		median := math.Inf(1)
		for _, l := range adj[b] {
			if !faces(l) {
				continue
			}
			t := posOf(l.peer) + l.peerOff - l.selfOff
			var below float64
			for _, k := range adj[b] {
				if faces(k) && posOf(k.peer)+k.peerOff-k.selfOff <= t {
					below += 1.0 / math.Abs(float64(k.peerLvl-lvl))
				}
			}
			if 2*below >= wSum {
				median = min(median, t)
			}
		}
		return median, nil
	}

	alignRow := func(lvl int, side int) error {
		row := rows[lvl]
		m := len(row)
		if m == 0 {
			return nil
		}
		gaps := rowGaps[lvl]
		cum := make([]float64, m)
		for i := 1; i < m; i++ {
			cum[i] = cum[i-1] + sizeOf(row[i-1]) + gaps[i-1]
		}
		targets := make([]float64, m)
		weights := make([]float64, m)
		pulled := make([]bool, m)
		for i, b := range row {
			if err := guard.Step(); err != nil {
				return err
			}
			var sum, wSum float64
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, l := range adj[b] {
				if (side < 0 && l.peerLvl >= lvl) || (side > 0 && l.peerLvl <= lvl) || l.peerLvl == lvl {
					continue
				}
				w := 1.0 / math.Abs(float64(l.peerLvl-lvl))
				t := posOf(l.peer) + l.peerOff - l.selfOff
				sum += w * t
				wSum += w
				lo, hi = min(lo, t), max(hi, t)
			}
			median := posOf(b)
			if opts.keep && opts.median != nil && !held[b] && hi-lo > 1 {
				var err error
				if median, err = medianOf(b, lvl, side, wSum); err != nil {
					return err
				}
			}
			switch {
			case wSum == 0:
				targets[i] = posOf(b)
				weights[i] = 0.05
			case math.Abs(median-posOf(b)) > 0.5:
				targets[i] = median
				weights[i] = wSum
				pulled[i] = true
			case held[b] || (opts.keep && (hi-lo > 1 || math.Abs(sum/wSum-posOf(b)) <= 0.5)):
				targets[i] = posOf(b)
				weights[i] = pavaStay
			default:
				targets[i] = sum / wSum
				weights[i] = wSum
			}
		}
		solved := solveWeightedPAVA(targets, weights, cum)
		for i, b := range row {
			if pulled[i] && math.Abs(solved[i]-posOf(b)) > 0.5 {
				*opts.median = true
			}
			setPos(b, solved[i])
		}
		return nil
	}

	for range 3 {
		for lvl := 1; lvl <= maxLevel; lvl++ {
			if err := alignRow(lvl, -1); err != nil {
				return err
			}
		}
		for lvl := maxLevel - 1; lvl >= 0; lvl-- {
			if err := alignRow(lvl, +1); err != nil {
				return err
			}
		}
	}
	for lvl := 0; lvl <= maxLevel; lvl++ {
		if err := alignRow(lvl, 0); err != nil {
			return err
		}
	}
	if opts.keep {
		// The two branches of a fork cost the same total wire anywhere
		// between their terminals. Once the peer rows have settled, center
		// a lone hub in that interval. Use the real endpoints inside the
		// frames, and keep any overlap that could carry a straight wire.
		for _, b := range blocks {
			if err := guard.Step(); err != nil {
				return err
			}
			links := adj[b]
			if len(links) != 2 || len(b.original.Edges) != 2 || b.original.IsContainer() || held[b] ||
				len(rows[b.proxy.HierarchyLevel()]) != 1 || links[0].peerLvl != links[1].peerLvl {
				continue
			}
			span := 0.
			for _, e := range b.original.Edges {
				peer := b.original.Adjacent(e)
				if horizontal {
					span = max(span, peer.Height)
				} else {
					span = max(span, peer.Width)
				}
			}
			first := posOf(links[0].peer) + links[0].peerOff - links[0].selfOff
			second := posOf(links[1].peer) + links[1].peerOff - links[1].selfOff
			clearance := (span + sizeOf(b)) / 2
			if min(first, second)+clearance < posOf(b) && posOf(b) < max(first, second)-clearance {
				setPos(b, (first+second)/2)
			}
		}
	}
	return nil
}
