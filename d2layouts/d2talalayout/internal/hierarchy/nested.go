package hierarchy

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// PlaceNested contracts each child frame to its measured box. Each real
// connection appears in the sibling graph of its lowest common ancestor. Thus
// internal precedence survives contraction and an external edge still pulls
// its two enclosing blocks into successive ranks. It drops the nears and
// clusters of every shape in a scope it lays out again, so the caller must
// refuse authored nears first. With align, it lines blocks up with the shapes
// they connect to where that helps (see placeConnectedScopes), and reports
// whether that moved any.
func PlaceNested(ctx context.Context, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int, headers map[*layoutgraph.Node]bool, align bool) (changed, aligned bool, err error) {
	guard, err := limits.NewWorkGuard(ctx, "Nested hierarchy", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, false, err
	}
	p := nestedPlacement{g: g, guard: guard, random: rand.New(rand.NewSource(0)), order: order, headers: headers, align: align}
	// Rebuild an outer hierarchy when all its siblings already belong to it,
	// or when the scope is forced. A separately forced nested scope can be
	// laid out in place if its revised contents fit the established frame.
	var visit func(*layoutgraph.Node, geo.Orientation) (bool, error)
	visit = func(parent *layoutgraph.Node, dir geo.Orientation) (bool, error) {
		if own := g.Direction(parent); own != geo.NONE {
			dir = own
		}
		children := g.Containers[parent]
		if len(children) == 0 {
			return true, nil
		}
		h := children[0].Hierarchy
		inferred := h != nil
		hasFrame := false
		for _, n := range children {
			inferred = inferred && n.Hierarchy == h
			hasFrame = hasFrame || n.IsContainer()
		}
		// Refit from the root for matching branches. Moving the hub also
		// moves its upstream port and can change the enclosing frame's size.
		var entries []*layoutgraph.Node
		if hasFrame && parent == nil && !g.ForcesHierarchy(parent) && !inferred {
			entries = staggeredEntries(g)
		}
		if hasFrame && (g.ForcesHierarchy(parent) || inferred || entries != nil) {
			var w, h float64
			if parent != nil {
				w, h = parent.Width, parent.Height
			}
			for _, child := range children {
				p.release(parent, child)
			}
			ok, err := p.scope(ctx, parent, dir)
			if !ok || err != nil {
				return false, err
			}
			if entries != nil && !entriesAligned(entries) {
				return false, nil
			}
			if parent != nil && (parent.Container != nil || len(g.Containers[nil]) > 1) {
				if parent.Width > w || parent.Height > h {
					if parent.Container != nil {
						return false, nil
					}
					// Top-level containers may grow into free canvas space when no
					// sibling top-level node overlaps the centered expansion.
					newW, newH := max(parent.Width, w), max(parent.Height, h)
					dx := math.Round((w - newW) / 2)
					dy := math.Round((h - newH) / 2)
					expanded := geo.NewBox(
						geo.NewPoint(parent.TopLeft.X+dx-layoutgraph.NodeGap, parent.TopLeft.Y+dy-layoutgraph.NodeGap),
						newW+2*layoutgraph.NodeGap,
						newH+2*layoutgraph.NodeGap,
					)
					for _, sib := range g.Containers[nil] {
						if sib == parent || sib.TopLeft == nil {
							continue
						}
						if expanded.Overlaps(sib.Box) {
							return false, nil
						}
					}
					parent.TopLeft.X += dx
					parent.TopLeft.Y += dy
					for _, desc := range g.AllDescendantNodes(parent, false) {
						if desc.TopLeft != nil {
							desc.TopLeft.X += dx
							desc.TopLeft.Y += dy
						}
					}
					parent.Width, parent.Height = newW, newH
				}
				if err := p.realignExternalSiblings(parent, w, h); err != nil {
					return false, err
				}
			}
			changed = true
			return true, nil
		}
		for _, child := range children {
			if child.IsContainer() {
				ok, err := visit(child, dir)
				if !ok || err != nil {
					return false, err
				}
			}
		}
		return true, nil
	}
	ok, err := visit(nil, geo.Bottom)
	return changed && ok, changed && ok && p.aligned, err
}

// realignExternalSiblings adjusts unconstrained siblings of a rebuilt nested
// container so they stay aligned with the rebuilt interior ports they connect
// to and close dead margin left when parent shrunk from (oldW, oldH).
func (p *nestedPlacement) realignExternalSiblings(parent *layoutgraph.Node, oldW, oldH float64) error {
	if parent == nil || parent.TopLeft == nil {
		return nil
	}
	g := p.g
	siblings := g.Containers[parent.Container]
	if len(siblings) <= 1 {
		return nil
	}
	parentMembers := make(map[*layoutgraph.Node]bool)
	parentMembers[parent] = true
	for _, desc := range g.AllDescendantNodes(parent, true) {
		if err := p.guard.Step(); err != nil {
			return err
		}
		parentMembers[desc] = true
	}

	outer := parent.Container
	var outerMinX, outerMinY, outerMaxX, outerMaxY float64
	if outer != nil && outer.TopLeft != nil {
		pad := g.ContainerPadding(outer, false)
		outerMinX = outer.TopLeft.X + pad.Left()
		outerMinY = outer.TopLeft.Y + pad.Top()
		outerMaxX = outer.TopLeft.X + outer.Width - pad.Right()
		outerMaxY = outer.TopLeft.Y + outer.Height - pad.Bottom()
	}

	_, _, pMargR, pMargB := shapeMargins(parent)
	shrunkW := math.Max(0, oldW-parent.Width)
	shrunkH := math.Max(0, oldH-parent.Height)

	type alignPair struct {
		src, dst *layoutgraph.Node
	}

	for _, sib := range siblings {
		if err := p.guard.Step(); err != nil {
			return err
		}
		if sib == nil || sib == parent || sib.TopLeft == nil || sib.FixedTopLeft != nil ||
			len(sib.Nears) > 0 || sib.Cluster != nil || sib.IsClusterVessel() ||
			sib.Sequence != nil || g.Sequences[sib] != nil {
			continue
		}
		sibDescendants := g.AllDescendantNodes(sib, true)
		sibMembers := make(map[*layoutgraph.Node]bool, len(sibDescendants)+1)
		sibMembers[sib] = true
		descBlocked := false
		for _, desc := range sibDescendants {
			if err := p.guard.Step(); err != nil {
				return err
			}
			if desc == nil || desc.TopLeft == nil || desc.FixedTopLeft != nil || desc.Sequence != nil || g.Sequences[desc] != nil {
				descBlocked = true
				break
			}
			sibMembers[desc] = true
		}
		if descBlocked {
			continue
		}
		for _, desc := range sibDescendants {
			for nearNode := range desc.Nears {
				if !sibMembers[nearNode] {
					descBlocked = true
					break
				}
			}
			if descBlocked {
				break
			}
			if desc.Cluster != nil {
				if desc.Cluster.Vessel != nil && !sibMembers[desc.Cluster.Vessel] {
					descBlocked = true
					break
				}
				for _, cm := range desc.Cluster.Nodes {
					if !sibMembers[cm] {
						descBlocked = true
						break
					}
				}
				if descBlocked {
					break
				}
			}
		}
		if descBlocked {
			continue
		}

		var pairs []alignPair
		hasOtherExternalEdge := false
		for _, e := range g.Edges {
			if err := p.guard.Step(); err != nil {
				return err
			}
			if e == nil || e.IsInvisible || e.From == nil || e.To == nil {
				continue
			}
			fromInSib := sibMembers[e.From]
			toInSib := sibMembers[e.To]
			if fromInSib == toInSib {
				continue
			}
			src, dst := e.From, e.To
			if toInSib {
				src, dst = e.To, e.From
			}
			if parentMembers[dst] {
				if src.TopLeft != nil && dst.TopLeft != nil {
					pairs = append(pairs, alignPair{src: src, dst: dst})
				}
			} else {
				hasOtherExternalEdge = true
				break
			}
		}
		if hasOtherExternalEdge || len(pairs) == 0 {
			continue
		}

		// Determine which side of parent sib originally sat on (using oldW/oldH
		// so a sibling near the old bottom/right corner still counts as beside
		// parent after parent shrinks).
		pLeft, pTop := parent.TopLeft.X, parent.TopLeft.Y
		pRight, pBottom := pLeft+parent.Width, pTop+parent.Height
		oldRight, oldBottom := pLeft+oldW, pTop+oldH
		sLeft, sTop := sib.TopLeft.X, sib.TopLeft.Y
		sRight, sBottom := sLeft+sib.Width, sTop+sib.Height
		sMargL, sMargT, sMargR, sMargB := shapeMargins(sib)

		leftOf := sRight <= pLeft
		rightOf := sLeft >= pRight
		aboveOf := sBottom <= pTop
		belowOf := sTop >= pBottom
		origAboveOf := sBottom <= pTop
		origBelowOf := sTop >= oldBottom
		origLeftOf := sRight <= pLeft
		origRightOf := sLeft >= oldRight

		dx, dy := 0.0, 0.0
		switch {
		case (leftOf || rightOf) && !origAboveOf && !origBelowOf:
			minDY, maxDY := math.Inf(1), math.Inf(-1)
			for _, pair := range pairs {
				srcCY := pair.src.TopLeft.Y + pair.src.Height/2
				dstCY := pair.dst.TopLeft.Y + pair.dst.Height/2
				delta := dstCY - srcCY
				minDY = math.Min(minDY, delta)
				maxDY = math.Max(maxDY, delta)
			}
			dy = math.Round((minDY + maxDY) / 2)
			if rightOf && shrunkW > 0 {
				candX := math.Max(pRight+pMargR+sMargL+layoutgraph.NodeGap, sLeft-shrunkW)
				dx = math.Round(candX - sLeft)
			}
		case (aboveOf || belowOf) && !origLeftOf && !origRightOf:
			minDX, maxDX := math.Inf(1), math.Inf(-1)
			for _, pair := range pairs {
				srcCX := pair.src.TopLeft.X + pair.src.Width/2
				dstCX := pair.dst.TopLeft.X + pair.dst.Width/2
				delta := dstCX - srcCX
				minDX = math.Min(minDX, delta)
				maxDX = math.Max(maxDX, delta)
			}
			dx = math.Round((minDX + maxDX) / 2)
			if belowOf && shrunkH > 0 {
				candY := math.Max(pBottom+pMargB+sMargT+layoutgraph.NodeGap, sTop-shrunkH)
				dy = math.Round(candY - sTop)
			}
		default:
			continue
		}
		if dx == 0 && dy == 0 {
			continue
		}

		candLeft, candTop := sLeft+dx, sTop+dy
		candRight, candBottom := candLeft+sib.Width, candTop+sib.Height
		if outer != nil && outer.TopLeft != nil {
			if candLeft-sMargL < outerMinX || candTop-sMargT < outerMinY ||
				candRight+sMargR > outerMaxX || candBottom+sMargB > outerMaxY {
				continue
			}
		}

		// Check collision against every sibling including parent with decoration
		// margins and NodeGap clearance.
		collides := false
		for _, other := range siblings {
			if err := p.guard.Step(); err != nil {
				return err
			}
			if other == nil || other == sib || other.TopLeft == nil {
				continue
			}
			oMargL, oMargT, oMargR, oMargB := shapeMargins(other)
			oLeft, oTop := other.TopLeft.X-oMargL, other.TopLeft.Y-oMargT
			oRight, oBottom := other.TopLeft.X+other.Width+oMargR, other.TopLeft.Y+other.Height+oMargB
			if candLeft-sMargL < oRight+layoutgraph.NodeGap && candRight+sMargR+layoutgraph.NodeGap > oLeft &&
				candTop-sMargT < oBottom+layoutgraph.NodeGap && candBottom+sMargB+layoutgraph.NodeGap > oTop {
				collides = true
				break
			}
		}
		if collides {
			continue
		}

		// Require that moving sib strictly reduces total L1 distance across its
		// incident endpoint pairs into parent.
		beforeDist, afterDist := 0.0, 0.0
		for _, pair := range pairs {
			srcCX, srcCY := pair.src.TopLeft.X+pair.src.Width/2, pair.src.TopLeft.Y+pair.src.Height/2
			dstCX, dstCY := pair.dst.TopLeft.X+pair.dst.Width/2, pair.dst.TopLeft.Y+pair.dst.Height/2
			beforeDist += math.Abs(srcCX-dstCX) + math.Abs(srcCY-dstCY)
			afterDist += math.Abs(srcCX+dx-dstCX) + math.Abs(srcCY+dy-dstCY)
		}
		if afterDist >= beforeDist {
			continue
		}

		sib.MoveWithChildren(dx, dy)
	}
	return nil
}

type nestedPlacement struct {
	g       *layoutgraph.Graph
	guard   *limits.WorkGuard
	random  *rand.Rand
	order   map[layoutgraph.EntityID]int
	headers map[*layoutgraph.Node]bool
	// align lines blocks up with the shapes they connect to, and aligned
	// records that this moved one.
	align, aligned bool
	// bound holds the scopes PlaceBound ranks, and holds those scopes and
	// the containers around them. authored maps a shape to the shape it is
	// written to be near.
	bound, holds map[*layoutgraph.Node]bool
	authored     map[layoutgraph.EntityID]layoutgraph.EntityID
	// made is, for each scope that PlaceBound does not lay out again, the
	// room that making room for its children made along x and y (makeRoom).
	made map[*layoutgraph.Node]*[2]roomMade
	// left holds, for each hierarchy that a shape left for a new placement,
	// the shapes that left it (release).
	left map[*layoutgraph.Hierarchy][]*layoutgraph.Node
	// rows holds the rows of the scopes laid out again (see keepRows).
	rows map[*layoutgraph.Node][]blockRow
}

func (p *nestedPlacement) scope(ctx context.Context, parent *layoutgraph.Node, dir geo.Orientation) (bool, error) {
	g := p.g
	dir = p.direction(parent, dir)
	children := g.Containers[parent]
	blocks := make([]*compoundBlock, 0, len(children))
	owners := make(map[*layoutgraph.Node]*compoundBlock)
	proxy := layoutgraph.NewGraph()
	proxy.Directions[nil] = dir

	runs := make(map[*layoutgraph.Sequence]bool)
	defer func() {
		for run := range runs {
			run.Vessel.Container = nil
		}
	}()
	for _, child := range children {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		if run := child.Sequence; run != nil && !runs[run] {
			if block := p.runBlock(parent, run); block != nil {
				runs[run] = true
				blocks = append(blocks, block)
				for _, member := range block.members {
					owners[member] = block
				}
				continue
			}
		}
		if owners[child] != nil {
			continue
		}
		if child.IsContainer() && p.relaysInside(parent, child) {
			ok, err := p.scope(ctx, child, dir)
			if err != nil || !ok {
				return false, err
			}
		}
		n := layoutgraph.NewNode(child.ID, child.Width, child.Height)
		// The proxy keeps the room of the child's own loops, so the ranks and
		// the frame keep clear of them.
		n.LoopOffsets = maps.Clone(child.LoopOffsets)
		block := &compoundBlock{original: child, proxy: n, members: append([]*layoutgraph.Node{child}, g.AllDescendantNodes(child, false)...)}
		if p.bound != nil && child.IsTable() {
			// A table's connections leave from its columns, on its left and
			// right faces, whichever way the scope runs. Keep the gap the
			// ordinary placement keeps beside a table (TableNodeGap), or its
			// peers in a rank leave those routes no way through.
			block.beside = (layoutgraph.TableNodeGap - layoutgraph.NodeGap) / 2
		}
		blocks = append(blocks, block)
		for _, member := range block.members {
			owners[member] = block
		}
	}
	satellites, near := p.satellites(blocks, owners)
	for _, block := range blocks {
		if near[block] == nil {
			proxy.AddNewNodeToContainer(nil, block.proxy)
		}
	}
	// Grow an unconstrained rectangular leaf face just enough to fit distinct
	// incoming boundary arrowheads when nested channel routing needs them.
	incoming := make(map[*layoutgraph.Node]int)
	for _, edge := range g.Edges {
		a, b := owners[edge.From], owners[edge.To]
		if a == nil || b == nil || a == b {
			continue
		}
		if _, dst, directed := edge.DirectedEndpoints(); directed && !dst.IsContainer() && dst.Container == parent &&
			!edge.IsCurve && !edge.IsInvisible && !edge.HasTableColumn() &&
			edge.Label == nil && edge.SourceArrowheadLabel == nil && edge.TargetArrowheadLabel == nil {
			incoming[dst]++
		}
	}
	for _, block := range blocks {
		n := block.original
		count := incoming[n]
		if count <= 1 || n.IsContainer() || n.IsInvisible || n.Is3D || n.IsMultiple || n.FixedTopLeft != nil ||
			n.IsTable() || n.IsClass() || n.IsImage() || n.Shape.AspectRatio1() ||
			(n.ShapeType() != "" && n.ShapeType() != shape.SQUARE_TYPE && n.ShapeType() != shape.REAL_SQUARE_TYPE) {
			continue
		}
		needed := float64(count) * layoutgraph.FanCornerInset
		budget := max(min(n.Width, n.Height), layoutgraph.MinFaceGrowthBudget)
		if dir.IsHorizontal() {
			if n.DesiredHeight == nil && n.Height < needed && needed <= n.Height+budget {
				n.Height = needed
				block.proxy.Height = needed
			}
		} else {
			if n.DesiredWidth == nil && n.Width < needed && needed <= n.Width+budget {
				n.Width = needed
				block.proxy.Width = needed
			}
		}
	}
	var boundary []compoundInterface
	var crossing []*layoutgraph.Edge
	for _, edge := range g.Edges {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		a, b := owners[edge.From], owners[edge.To]
		if a == nil || b == nil || a == b {
			continue
		}
		e := proxy.Connect(a.proxy, b.proxy)
		e.ID, e.SourceArrowhead, e.TargetArrowhead = edge.ID, edge.SourceArrowhead, edge.TargetArrowhead
		e.Label = edge.Label
		boundary = append(boundary, compoundInterface{a, b, compoundEndpointOffset(edge.From, a.original, edge.FromTableColumnIndex), compoundEndpointOffset(edge.To, b.original, edge.ToTableColumnIndex)})
		crossing = append(crossing, edge)
	}
	ranks := make(map[*layoutgraph.Hierarchy]*layoutgraph.Hierarchy)
	var lanes []*compoundBlock
	var err error
	if len(boundary) > 0 {
		lanes, err = p.placeConnectedScopes(ctx, parent, proxy, blocks, boundary, crossing, dir, ranks)
		if err != nil {
			return false, err
		}
		placed := make([]*compoundBlock, 0, len(blocks))
		for _, block := range blocks {
			if near[block] == nil {
				placed = append(placed, block)
			}
		}
		placeSatellites(placed, satellites, near, owners, dir.IsHorizontal())
	} else {
		if parent == nil && len(blocks) > 1 {
			return false, nil
		}
		// These siblings have no precedence constraints. Keep their relative
		// order on the transverse axis and remove space inherited from other ranks.
		sort.SliceStable(blocks, func(i, j int) bool {
			a, b := blocks[i].original.Center(), blocks[j].original.Center()
			if dir.IsHorizontal() {
				return a.Y < b.Y
			}
			return a.X < b.X
		})
		// Keep each clear of the loops and outside label of the last.
		offset := 0.0
		for _, b := range blocks {
			left, top, right, bottom := b.margins()
			if dir.IsHorizontal() {
				b.proxy.TopLeft = geo.NewPoint(-b.proxy.Width/2, offset+top)
				offset += top + b.proxy.Height + bottom + layoutgraph.NodeGap
			} else {
				b.proxy.TopLeft = geo.NewPoint(offset+left, -b.proxy.Height/2)
				offset += left + b.proxy.Width + right + layoutgraph.NodeGap
			}
		}
	}
	for _, s := range satellites {
		proxy.AddNewNodeToContainer(nil, s.proxy)
	}
	tl, br := layoutgraph.Nodes(proxy.Nodes).BoundingBox()
	if tl == nil || br == nil {
		return false, nil
	}
	// A lane past the blocks of every rank keeps its way inside the frame.
	for _, lane := range lanes {
		at := lane.proxy.TopLeft
		tl = geo.NewPoint(min(tl.X, at.X-laneBeside), min(tl.Y, at.Y-laneBeside))
		br = geo.NewPoint(max(br.X, at.X+lane.proxy.Width+laneBeside), max(br.Y, at.Y+lane.proxy.Height+laneBeside))
	}
	start := geo.Point{}
	if parent != nil {
		// The proxies keep the room of their loops but not of their icons.
		// Fit the frame round the outside icons whose place is authored too.
		// Its padding keeps room for the icons the labels pass places.
		tl, br = withAuthoredIcons(blocks, tl, br)
		// Reserve the measured title band before fitting children. The
		// router may still use another side if a flow enters through the top.
		var previous label.Position
		if title := parent.Label; title != nil && !title.PositionFixed() {
			p.headers[parent] = true
			previous, title.Position = title.Position, label.InsideTopCenter
		}
		padding := g.ContainerPadding(parent, true)
		parent.FitToBoundingBox(tl, br, padding)
		start = parent.InsidePlacement(br.X-tl.X, br.Y-tl.Y, padding)
		if p.headers[parent] {
			parent.Label.Position = previous
		}
	}
	for _, block := range blocks {
		dx := block.proxy.TopLeft.X - tl.X + start.X - block.original.TopLeft.X
		dy := block.proxy.TopLeft.Y - tl.Y + start.Y - block.original.TopLeft.Y
		ranked := ranks[block.proxy.Hierarchy]
		for _, member := range block.members {
			member.Translate(dx, dy)
			if ranked != nil && member.Hierarchy == nil {
				member.Hierarchy = ranked
				ranked.Levels()[member] = block.proxy.HierarchyLevel()
			}
		}
	}
	// A satellite stands beside the shape it is near, and the block of a run
	// stands for its steps by the run's vessel, which does not move with them
	// (see runBlock), so a scope with either keeps its rows as they are. So
	// do the scopes inside it that hold the shape a satellite is near: a
	// scope around this one would turn their rows when it is placed.
	if p.bound != nil && len(satellites) == 0 && len(runs) == 0 {
		p.keepRows(parent, blocks, len(boundary) > 0, dir.IsHorizontal())
	}
	for _, s := range satellites {
		for c := near[s].Container; c != parent; c = c.Container {
			delete(p.rows, c)
		}
	}
	return true, p.guard.Finish()
}

// runBlock returns the block of a run of steps whose steps are all children
// of parent, or nil. A run is drawn as one strip of chevrons that interlock,
// and the connections between its steps are taken out of the graph
// (grouping.AddSequences), so it ranks as one block: the box round its steps,
// which keep their places in it. The run's retired vessel stands for that box
// while parent is placed.
func (p *nestedPlacement) runBlock(parent *layoutgraph.Node, run *layoutgraph.Sequence) *compoundBlock {
	if len(run.Nodes) == 0 || run.Nodes[0].Container != parent || wholeRun(run.Nodes[0]) != run {
		return nil
	}
	var members []*layoutgraph.Node
	loops := make(map[geo.Orientation]float64)
	for _, step := range run.Nodes {
		members = append(members, step)
		members = append(members, p.g.AllDescendantNodes(step, false)...)
		for side, offset := range step.LoopOffsets {
			loops[side] = max(loops[side], offset)
		}
	}
	tl, br := layoutgraph.Nodes(run.Nodes).BoundingBox()
	v := run.Vessel
	v.TopLeft = tl.Copy()
	v.Width, v.Height = br.X-tl.X, br.Y-tl.Y
	v.Container = parent
	n := layoutgraph.NewNode(v.ID, v.Width, v.Height)
	n.LoopOffsets = loops
	return &compoundBlock{original: v, proxy: n, members: members}
}

// satellites returns, in the order to place them, the blocks that stand beside
// a sibling rather than in the ranks, and near, which maps each to the shape
// it is written to be near (see PlaceBound). Such a block is a child written
// to be near a shape that another block holds, with no connection to a shape
// outside it. No connection ranks it, and ranked after the block that holds
// that shape it would land past that block's whole rank, however far that
// reaches. A block beside one that stands beside another comes after it. In a
// ring of them, the block where the ring closes stays in the ranks, so the
// others stand beside it; a block near a shape of its own is such a ring.
func (p *nestedPlacement) satellites(blocks []*compoundBlock, owners map[*layoutgraph.Node]*compoundBlock) ([]*compoundBlock, map[*compoundBlock]*layoutgraph.Node) {
	near := make(map[*compoundBlock]*layoutgraph.Node)
	if len(p.authored) == 0 {
		return nil, near
	}
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(owners))
	for member := range owners {
		byID[member.ID] = member
	}
	for _, b := range blocks {
		to, ok := p.authored[b.original.ID]
		if shape := byID[to]; ok && shape != nil && !linkedOutside(b) {
			near[b] = shape
		}
	}
	var order []*compoundBlock
	const visiting, done = 1, 2
	state := make(map[*compoundBlock]int, len(near))
	var visit func(b *compoundBlock)
	visit = func(b *compoundBlock) {
		state[b] = visiting
		if anchor := owners[near[b]]; near[anchor] != nil {
			switch state[anchor] {
			case visiting:
				delete(near, b)
			case 0:
				visit(anchor)
			}
		}
		state[b] = done
		if near[b] != nil {
			order = append(order, b)
		}
	}
	for _, b := range blocks {
		if near[b] != nil && state[b] == 0 {
			visit(b)
		}
	}
	return order, near
}

// placeSatellites puts each of satellites, in order, beside the block of
// placed that holds the shape near maps it to: in that block's rank, across
// the flow from it, and along the flow level with the shape as far as that
// block's extent allows. It takes the side of that block nearer the shape or,
// with the shape in its middle, the side that needs less room. It makes room
// as makeRoom does: every block that starts past the line beside that block
// moves across the flow and, when the satellite reaches past that block's end
// along the flow, every block that starts past that end moves along it, each
// set as far as keeps its nearest member clear of the satellite, with their
// loops, outside labels and decoration (see shapeMargins). Blocks keep their
// order along both axes, so a connection that ran forward still does, and
// none lands on another.
func placeSatellites(placed, satellites []*compoundBlock, near map[*compoundBlock]*layoutgraph.Node, owners map[*layoutgraph.Node]*compoundBlock, horizontal bool) {
	across, along := 0, 1
	if horizontal {
		across, along = 1, 0
	}
	// extent returns the corners of b's box with its margins.
	extent := func(b *compoundBlock) (lo, hi [2]float64) {
		left, top, right, bottom := b.margins()
		x, y := b.proxy.TopLeft.X, b.proxy.TopLeft.Y
		return [2]float64{x - left, y - top}, [2]float64{x + b.proxy.Width + right, y + b.proxy.Height + bottom}
	}
	shift := func(blocks []*compoundBlock, axis int, by float64) {
		for _, b := range blocks {
			at := [2]float64{b.proxy.TopLeft.X, b.proxy.TopLeft.Y}
			at[axis] += by
			b.proxy.TopLeft = geo.NewPoint(at[0], at[1])
		}
	}
	const gap = layoutgraph.NodeGap
	for _, s := range satellites {
		t := owners[near[s]]
		tlo, thi := extent(t)
		left, top, right, bottom := s.margins()
		mlo := [2]float64{left, top}
		size := [2]float64{s.proxy.Width, s.proxy.Height}
		length := [2]float64{left + size[0] + right, top + size[1] + bottom}
		c := near[s].Center()
		at := [2]float64{t.proxy.TopLeft.X + c.X - t.original.TopLeft.X, t.proxy.TopLeft.Y + c.Y - t.original.TopLeft.Y}
		middle := [2]float64{t.proxy.TopLeft.X + t.proxy.Width/2, t.proxy.TopLeft.Y + t.proxy.Height/2}
		// lo and hi are the corners of the satellite's extent.
		var lo, hi [2]float64
		lo[along] = at[along] - size[along]/2 - mlo[along]
		if length[along] <= thi[along]-tlo[along] {
			lo[along] = min(max(lo[along], tlo[along]), thi[along]-length[along])
		} else {
			lo[along] = tlo[along]
		}
		hi[along] = lo[along] + length[along]
		// room returns where the satellite's extent starts across the flow on
		// side, 1 after t and -1 before it, the blocks past the line between,
		// and how far those must move.
		room := func(side float64) (from float64, past []*compoundBlock, by float64) {
			from = thi[across] + gap
			if side < 0 {
				from = tlo[across] - gap - length[across]
			}
			for _, b := range placed {
				blo, bhi := extent(b)
				if side > 0 && blo[across] < thi[across]+gap/2 || side < 0 && bhi[across] > tlo[across]-gap/2 {
					continue
				}
				past = append(past, b)
				if blo[along] < hi[along]+gap && bhi[along] > lo[along]-gap {
					if side > 0 {
						by = max(by, from+length[across]+gap-blo[across])
					} else {
						by = min(by, from-gap-bhi[across])
					}
				}
			}
			return from, past, by
		}
		side := 1.0
		switch {
		case at[across] < middle[across]-0.5:
			side = -1
		case at[across] <= middle[across]+0.5:
			_, _, after := room(1)
			_, _, before := room(-1)
			if -before < after {
				side = -1
			}
		}
		lo[across], _, _ = room(side)
		hi[across] = lo[across] + length[across]
		if hi[along] > thi[along] {
			var past []*compoundBlock
			var by float64
			for _, b := range placed {
				blo, bhi := extent(b)
				if blo[along] < thi[along]+gap/2 {
					continue
				}
				past = append(past, b)
				if blo[across] < hi[across]+gap && bhi[across] > lo[across]-gap {
					by = max(by, hi[along]+gap-blo[along])
				}
			}
			shift(past, along, by)
		}
		_, past, by := room(side)
		shift(past, across, by)
		s.proxy.TopLeft = geo.NewPoint(lo[0]+mlo[0], lo[1]+mlo[1])
		placed = append(placed, s)
	}
}

type localOrderKey struct{}

// WithLocalOrder returns a context under which PlaceBound orders the blocks of
// a ranked part by the connections between them alone: no lane keeps a way
// through a rank for a connection that skips it (laneLongLinks), and no
// stand-in counts a connection to a shape outside the scope
// (outsideInterfaces).
func WithLocalOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, localOrderKey{}, true)
}

// Rank weak components independently. A disconnected note or a parallel
// workflow must not force the connected children back to ordinary placement.
// crossing holds the connection of each boundary interface.
func (p *nestedPlacement) placeConnectedScopes(ctx context.Context, parent *layoutgraph.Node, proxy *layoutgraph.Graph, blocks []*compoundBlock, boundary []compoundInterface, crossing []*layoutgraph.Edge, dir geo.Orientation, ranks map[*layoutgraph.Hierarchy]*layoutgraph.Hierarchy) (allLanes []*compoundBlock, err error) {
	components, journal, err := proxy.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, p.guard)
	if err != nil {
		return nil, err
	}
	defer journal.Restore()
	wide := p.bound != nil && ctx.Value(localOrderKey{}) == nil
	byNode := make(map[*layoutgraph.Node]*compoundBlock, len(blocks))
	for _, b := range blocks {
		byNode[b.proxy] = b
	}
	byLane := make(map[*layoutgraph.Graph][]*compoundBlock)
	offset := 0.0
	var placed, loose []*compoundBlock
	for _, component := range components {
		component.Directions[nil] = dir
		// The split shares one container map between its components. Give each
		// its own children, so placing one leaves the others where they are.
		component.Containers = map[*layoutgraph.Node][]*layoutgraph.Node{nil: component.Nodes}
		if len(component.Nodes) == 1 {
			// A lone block has no connection to rank it by, so it has no
			// position yet. Start it at the origin: the strip below moves it,
			// and packIsolatedDirectedBlocks measures its loops and outside
			// labels from there. Only a block linked outside this scope keeps
			// a place of its own in the strip, for a clear way out.
			block := byNode[component.Nodes[0]]
			block.proxy.TopLeft = geo.NewPoint(0, 0)
			if !linkedOutside(block) {
				loose = append(loose, block)
				continue
			}
		} else {
			h, err := new(Discovery).build(ctx, component, true, Candidates(component), nil)
			if err != nil {
				return nil, err
			}
			if h == nil {
				return nil, fmt.Errorf("connected nested component has no ranks")
			}
			var members []*compoundBlock
			for _, n := range component.Nodes {
				n.Hierarchy = h
				members = append(members, byNode[n])
			}
			if err := (Placement{Random: p.random, CompactSpacing: true, CompactChannels: true, ClearLoopRanks: true}).Place(ctx, component, nil); err != nil {
				return nil, err
			}
			clearIconRanks(members, dir)
			var lanes []*compoundBlock
			var chains map[int][]*compoundBlock
			if wide {
				lanes, chains = laneLongLinks(members, h, boundary, dir.IsHorizontal())
				allLanes = append(allLanes, lanes...)
				byLane[component] = lanes
			}
			rows := slices.Concat(members, lanes)
			var interfaces, links, slots []compoundInterface
			var edges []*layoutgraph.Edge
			var linkOf []int
			collect := func() {
				interfaces, links, edges, linkOf = nil, nil, nil, nil
				for i, e := range boundary {
					if e.from.proxy.Hierarchy != h {
						continue
					}
					interfaces = append(interfaces, e)
					edges = append(edges, crossing[i])
					for _, l := range laneLinks(e, chains[i]) {
						links = append(links, l)
						linkOf = append(linkOf, len(interfaces)-1)
					}
				}
				slots = links
				if wide {
					slots = append(p.outsideInterfaces(parent, component, members), links...)
				}
			}
			collect()
			if err := orderCompoundSlots(rows, slots, dir.IsHorizontal(), p.guard, p.order); err != nil {
				return nil, err
			}
			compactNestedRows(rows, dir.IsHorizontal())
			for round := 0; ; round++ {
				held := make([]bool, len(interfaces))
				for i, e := range interfaces {
					held[i] = !straightBetweenMiddles(e, edges[i], dir.IsHorizontal())
				}
				linkHeld := make([]bool, len(links))
				for i, of := range linkOf {
					linkHeld[i] = held[of]
				}
				if p.align && offCenterPorts(interfaces, held, dir.IsHorizontal()) {
					// The ranked placement lines blocks up by their middles, so a
					// connection to a shape inside a frame runs off center or
					// bends. Move a block toward the shape it connects to, as the
					// directed pass does when it aligns endpoints, but only where
					// that connection can then run straight between the middles of
					// its two shapes, and only when at least one such connection
					// reaches a shape off the middle of its frame; otherwise the
					// ranked placement stays as it is. The blocks of any other
					// connection keep their places, and so does a block whose
					// connections on one side ask for different places: the mean
					// of several would cost the connections that run straight
					// there now. The bound placement may move such a block to
					// their median instead, where one of them runs straight
					// (WithMedianPlaces); the drawings decide whether it stays
					// there. A lone fork or join with no straight branch can
					// center between its two terminals after the rows settle.
					// Peers keep their order and the room for their loops and
					// outside labels.
					opts := pavaOptions{room: nestedRoom(dir.IsHorizontal()), keep: true, held: linkHeld}
					medians, _ := ctx.Value(medianPlacesKey{}).(medianPlaces)
					var pulled bool
					if medians.on && p.bound != nil {
						opts.median = &pulled
					}
					was := make([]geo.Point, len(members))
					for i, b := range members {
						was[i] = *b.proxy.TopLeft
					}
					if err := alignCompoundBlocksPAVA(rows, links, dir.IsHorizontal(), opts, p.guard); err != nil {
						return nil, err
					}
					if len(lanes) > 0 {
						keepStoppedBlocks(members, rows, links, was, dir.IsHorizontal())
					}
					for i, b := range members {
						p.aligned = p.aligned || *b.proxy.TopLeft != was[i]
					}
					if pulled && medians.pulled != nil {
						*medians.pulled = true
					}
				}
				turns, _ := ctx.Value(rowTurnsKey{}).(rowTurns)
				if round > 0 || turns.off {
					break
				}
				// With the blocks in place, the rows inside them can face the
				// shapes they connect to. Line the blocks up again by the
				// shapes' new places.
				turned, err := p.turnRows(members)
				if err != nil {
					return nil, err
				}
				if !turned {
					break
				}
				if turns.turned != nil {
					*turns.turned = true
				}
				for i := range boundary {
					e, c := &boundary[i], crossing[i]
					if e.from.proxy.Hierarchy == h {
						e.fromOffset = compoundEndpointOffset(c.From, e.from.original, c.FromTableColumnIndex)
						e.toOffset = compoundEndpointOffset(c.To, e.to.original, c.ToTableColumnIndex)
					}
				}
				collect()
			}
			ranks[h] = layoutgraph.NewHierarchy()
			ranks[h].LevelCount = h.LevelCount
		}
		if len(components) > 1 {
			// Line the groups up along the flow by their boxes. Across it,
			// keep each clear of the loops and outside labels of the last.
			// A lane keeps its way clear of the next group too.
			own := make([]*compoundBlock, len(component.Nodes))
			for i, n := range component.Nodes {
				own[i] = byNode[n]
			}
			tl, _ := layoutgraph.Nodes(component.Nodes).BoundingBox()
			otl, obr := blocksBoundingBoxWithLoops(slices.Concat(own, byLane[component]))
			dx, dy := -tl.X, offset-otl.Y
			size := obr.Y - otl.Y
			if !dir.IsHorizontal() {
				dx, dy = offset-otl.X, -tl.Y
				size = obr.X - otl.X
			}
			for _, n := range component.Nodes {
				n.Translate(dx, dy)
			}
			for _, lane := range byLane[component] {
				lane.proxy.Translate(dx, dy)
			}
			offset += size + layoutgraph.NodeGap
		}
		for _, n := range component.Nodes {
			placed = append(placed, byNode[n])
		}
	}
	if len(loose) > 0 {
		// A place of its own across the flow for each loose block would
		// stretch the scope into a long ribbon. Pack them in a compact grid,
		// as the directed pass does. In a vertical flow the packer puts rows
		// under groups wider than tall. A connection between their bottom
		// rank and a shape outside the scope would have to cross those rows,
		// so then the grid goes beside the groups: with no width to fill,
		// the packer makes columns there.
		tl, br := blocksBoundingBoxWithLoops(placed)
		w := br.X - tl.X
		if !dir.IsHorizontal() && leavesUnder(placed) {
			w = 0
		}
		packIsolatedDirectedBlocks(loose, dir, w, br.Y-tl.Y, offset)
	}
	return allLanes, nil
}

// keepStoppedBlocks puts back a block of members that the alignment moved
// without lining up any of its links, where the move cost one: fewer of its
// links can run straight, their ends no longer facing each other across the
// flow, or a lane, which holds the way of a connection through its row,
// stopped it short of the place its connection asked for. Either way the move
// straightens nothing: it bends a connection that ran straight, or leaves the
// one it was for bent. A block stopped by a lane stands against it on the side
// it moved toward. A block that moved for nothing else, as a lone fork that
// the alignment centers between its two ends when neither runs straight,
// keeps its move. A block goes back only where it keeps its order and room
// among the peers of its row. was holds the places of members before the
// alignment.
func keepStoppedBlocks(members, rows []*compoundBlock, links []compoundInterface, was []geo.Point, horizontal bool) {
	across := func(p geo.Point) float64 {
		if horizontal {
			return p.Y
		}
		return p.X
	}
	size := func(b *compoundBlock) float64 {
		if horizontal {
			return b.proxy.Height
		}
		return b.proxy.Width
	}
	lined := func(b *compoundBlock) bool {
		for _, l := range links {
			if (l.from == b || l.to == b) && math.Abs(across(*l.from.proxy.TopLeft)+across(l.fromOffset)-across(*l.to.proxy.TopLeft)-across(l.toOffset)) <= 0.5 {
				return true
			}
		}
		return false
	}
	index := make(map[*compoundBlock]int, len(members))
	for i, b := range members {
		index[b] = i
	}
	// straight counts the links of b whose ends face each other across the
	// flow, so that they can run straight, with members where they stood
	// before the alignment, or where they stand now. An end on a block of one
	// shape spans that shape; an end on a block of more is the point the link
	// leaves from. A lane is no member: it stays where the alignment put it,
	// so it counts where it stands now both times.
	straight := func(b *compoundBlock, before bool) int {
		at := func(x *compoundBlock) float64 {
			if i, ok := index[x]; ok && before {
				return across(was[i])
			}
			return across(*x.proxy.TopLeft)
		}
		reach := func(x *compoundBlock) float64 {
			if len(x.members) == 1 {
				return size(x) / 2
			}
			return 0.5
		}
		n := 0
		for _, l := range links {
			if (l.from == b || l.to == b) && math.Abs(at(l.from)+across(l.fromOffset)-at(l.to)-across(l.toOffset)) < reach(l.from)+reach(l.to) {
				n++
			}
		}
		return n
	}
	room := nestedRoom(horizontal)
	// stopped reports whether the peer next to b on the side it moved
	// toward, from at to now across the flow, is a lane that b stands
	// against.
	stopped := func(b *compoundBlock, at, now float64) bool {
		var next *compoundBlock
		gap := math.Inf(1)
		for _, peer := range rows {
			if peer == b || peer.proxy.HierarchyLevel() != b.proxy.HierarchyLevel() {
				continue
			}
			start := across(*peer.proxy.TopLeft)
			if (start > now) != (now > at) {
				continue
			}
			d := start - now - size(b) - room(b, peer)
			if now < at {
				d = now - start - size(peer) - room(peer, b)
			}
			if d < gap {
				next, gap = peer, d
			}
		}
		return next != nil && len(next.members) == 0 && gap <= 0.5
	}
	for changed := true; changed; {
		changed = false
		for i, b := range members {
			if *b.proxy.TopLeft == was[i] || lined(b) {
				continue
			}
			at, now := across(was[i]), across(*b.proxy.TopLeft)
			if straight(b, true) <= straight(b, false) && !stopped(b, at, now) {
				continue
			}
			clear := true
			for _, peer := range rows {
				if peer == b || peer.proxy.HierarchyLevel() != b.proxy.HierarchyLevel() {
					continue
				}
				start := across(*peer.proxy.TopLeft)
				if start < now {
					clear = clear && start+size(peer)+room(peer, b) <= at
				} else {
					clear = clear && at+size(b)+room(b, peer) <= start
				}
			}
			if clear {
				*b.proxy.TopLeft = was[i]
				changed = true
			}
		}
	}
}

// laneBeside is the room a lane keeps clear on each side across the flow on
// top of the gap between peers, so that its connection has a way between them.
const laneBeside = 10

// maxPartLanes is the most lanes a ranked part takes (laneLongLinks). A lane
// is a peer that the ordering of its rank swaps and a link that it scores at
// every swap, so where many connections skip the same ranks, lanes would cost
// the order far more work than the ranks alone.
const maxPartLanes = 64

// laneLongLinks gives each connection between members, the ranked blocks of
// h, that spans more than one rank a lane: a chain of thin blocks, one in each
// rank between its blocks, where the connection would pass that rank on a
// straight line between its ends, moved out of the blocks there to the nearer
// side. A lane is a peer of its rank while the blocks are ordered, spaced and
// aligned, so the connection keeps a way through each rank and the order
// counts what it crosses there. It returns the lanes and, by the index of
// each connection in boundary, its lanes from its from block to its to block,
// or none when the part would need more than maxPartLanes.
func laneLongLinks(members []*compoundBlock, h *layoutgraph.Hierarchy, boundary []compoundInterface, horizontal bool) ([]*compoundBlock, map[int][]*compoundBlock) {
	// along and across give a box's extent along the flow and across it.
	along := func(n *layoutgraph.Node) (float64, float64) {
		if horizontal {
			return n.TopLeft.X, n.TopLeft.X + n.Width
		}
		return n.TopLeft.Y, n.TopLeft.Y + n.Height
	}
	// across gives a block's extent across the flow with its margins.
	across := func(b *compoundBlock) (float64, float64) {
		left, top, right, bottom := b.margins()
		n := b.proxy
		if horizontal {
			return n.TopLeft.Y - top, n.TopLeft.Y + n.Height + bottom
		}
		return n.TopLeft.X - left, n.TopLeft.X + n.Width + right
	}
	type rank struct {
		start, end float64
		peers      []*compoundBlock
	}
	ranks := make(map[int]*rank)
	for _, b := range members {
		level := b.proxy.HierarchyLevel()
		lo, hi := along(b.proxy)
		r := ranks[level]
		if r == nil {
			r = &rank{start: lo, end: hi}
			ranks[level] = r
		}
		r.start, r.end = min(r.start, lo), max(r.end, hi)
		r.peers = append(r.peers, b)
	}
	need := 0
	for _, e := range boundary {
		if e.from.proxy.Hierarchy != h {
			continue
		}
		from, to := e.from.proxy.HierarchyLevel(), e.to.proxy.HierarchyLevel()
		for level := min(from, to) + 1; level < max(from, to); level++ {
			if ranks[level] != nil {
				need++
			}
		}
		if need > maxPartLanes {
			return nil, nil
		}
	}
	for _, r := range ranks {
		xsort.Func(r.peers, func(a, b *compoundBlock) int {
			a0, _ := across(a)
			b0, _ := across(b)
			return cmp.Compare(a0, b0)
		})
	}
	port := func(b *compoundBlock, offset geo.Point) float64 {
		if horizontal {
			return b.proxy.TopLeft.Y + offset.Y
		}
		return b.proxy.TopLeft.X + offset.X
	}
	var lanes []*compoundBlock
	chains := make(map[int][]*compoundBlock)
	for i, e := range boundary {
		if e.from.proxy.Hierarchy != h {
			continue
		}
		from, to := e.from.proxy.HierarchyLevel(), e.to.proxy.HierarchyLevel()
		if from-to <= 1 && to-from <= 1 {
			continue
		}
		a, b := port(e.from, e.fromOffset), port(e.to, e.toOffset)
		step := 1
		if to < from {
			step = -1
		}
		for level := from + step; level != to; level += step {
			r := ranks[level]
			if r == nil {
				continue
			}
			at := a + (b-a)*float64(level-from)/float64(to-from)
			for _, peer := range r.peers {
				lo, hi := across(peer)
				lo, hi = lo-layoutgraph.NodeGap, hi+layoutgraph.NodeGap
				if lo < at && at < hi {
					if at-lo < hi-at {
						at = lo
					} else {
						at = hi
					}
				}
			}
			n := layoutgraph.NewNode(-layoutgraph.EntityID(len(lanes)+1), 1, 1)
			middle := math.Round((r.start + r.end) / 2)
			n.TopLeft = geo.NewPoint(math.Round(at), middle)
			if horizontal {
				n.TopLeft = geo.NewPoint(middle, math.Round(at))
			}
			n.Hierarchy = h
			h.Levels()[n] = level
			lane := &compoundBlock{original: n, proxy: n, beside: laneBeside}
			if horizontal {
				lane = &compoundBlock{original: n, proxy: n, above: laneBeside}
			}
			lanes = append(lanes, lane)
			chains[i] = append(chains[i], lane)
		}
	}
	return lanes, chains
}

// laneLinks returns the interfaces that stand for e through its lanes: one
// from block to block when it has none, else one into each lane in turn.
func laneLinks(e compoundInterface, lanes []*compoundBlock) []compoundInterface {
	if len(lanes) == 0 {
		return []compoundInterface{e}
	}
	middle := geo.Point{X: 0.5, Y: 0.5}
	links := make([]compoundInterface, 0, len(lanes)+1)
	from, offset := e.from, e.fromOffset
	for _, lane := range lanes {
		links = append(links, compoundInterface{from: from, to: lane, fromOffset: offset, toOffset: middle})
		from, offset = lane, middle
	}
	return append(links, compoundInterface{from: from, to: e.to, fromOffset: offset, toOffset: e.toOffset})
}

// outsideInterfaces returns an interface for each connection that joins a
// shape of members, the blocks of one ranked component of parent, to a shape
// outside parent other than a container around it. Its far end is a fixed
// point where that shape lies now, taken into the component's coordinates with
// parent's inside starting where the component's box starts. Ordering the
// component's ranks with them counts where the connections that leave parent
// cross the ones inside it. Where the shapes outside end up is decided later,
// when the scope around parent is placed, so these connections do not count by
// their length (see compoundBlock.outside).
func (p *nestedPlacement) outsideInterfaces(parent *layoutgraph.Node, component *layoutgraph.Graph, members []*compoundBlock) []compoundInterface {
	if parent == nil || parent.TopLeft == nil {
		return nil
	}
	tl, _ := layoutgraph.Nodes(component.Nodes).BoundingBox()
	if tl == nil {
		return nil
	}
	padding := p.g.ContainerPadding(parent, true)
	dx := tl.X - parent.TopLeft.X - padding.Left()
	dy := tl.Y - parent.TopLeft.Y - padding.Top()
	var out []compoundInterface
	for _, b := range members {
		for _, m := range b.members {
			for _, e := range m.Edges {
				other := m.Adjacent(e)
				if other == nil || other.TopLeft == nil || other.IsDescendantOf(parent) || parent.IsDescendantOf(other) {
					continue
				}
				column := e.FromTableColumnIndex
				if e.To == m {
					column = e.ToTableColumnIndex
				}
				c := other.Center()
				anchor := layoutgraph.NewNode(other.ID, 0, 0)
				anchor.TopLeft = geo.NewPoint(c.X+dx, c.Y+dy)
				out = append(out, compoundInterface{
					from:       b,
					to:         &compoundBlock{original: other, proxy: anchor, outside: true},
					fromOffset: compoundEndpointOffset(m, b.original, column),
				})
			}
		}
	}
	return out
}

// offCenterPorts reports whether a connection that is not held reaches a shape
// inside a frame away from the frame's middle across the flow.
func offCenterPorts(interfaces []compoundInterface, held []bool, horizontal bool) bool {
	off := func(b *compoundBlock, at geo.Point) bool {
		if !b.original.IsContainer() {
			return false
		}
		if horizontal {
			return math.Abs(at.Y-b.proxy.Height/2) > 0.5
		}
		return math.Abs(at.X-b.proxy.Width/2) > 0.5
	}
	for i, e := range interfaces {
		if !held[i] && (off(e.from, e.fromOffset) || off(e.to, e.toOffset)) {
			return true
		}
	}
	return false
}

// straightBetweenMiddles reports whether connection edge, the interface e
// between two blocks, could run straight between the middles of its two
// shapes once they line up: the blocks are in neighboring ranks, it ends at
// no table column, and nothing stands between an end and the border of its
// block that faces the other block, neither the end's own label, outside it or
// on its border, nor its outside icon, nor another shape of the block with its
// loops, outside label and icon and decoration.
func straightBetweenMiddles(e compoundInterface, edge *layoutgraph.Edge, horizontal bool) bool {
	if d := e.from.proxy.HierarchyLevel() - e.to.proxy.HierarchyLevel(); d != 1 && d != -1 {
		return false
	}
	if edge.FromTableColumnIndex != nil || edge.ToTableColumnIndex != nil {
		return false
	}
	return clearToBorder(e.from, edge.From, e.to, horizontal) && clearToBorder(e.to, edge.To, e.from, horizontal)
}

// clearToBorder reports whether the way from the middle of end, a shape of
// block b, along the flow to the border of b that faces block peer is clear of
// end's own label, outside it or on its border, and outside icon, of b's other
// shapes and of what reaches past their boxes.
func clearToBorder(b *compoundBlock, end *layoutgraph.Node, peer *compoundBlock, horizontal bool) bool {
	pc, bc := peer.proxy.Center(), b.proxy.Center()
	after := (horizontal && pc.X > bc.X) || (!horizontal && pc.Y > bc.Y)
	clearance := layoutgraph.MinPortClearance / 2
	// The end's own label, outside it or on its border, or its outside icon,
	// on the side that faces the peer and across its middle, stands in the
	// way of a straight connection.
	inWay := func(position label.Position, width, height float64) bool {
		at := position.GetPointOnBox(geo.NewBox(geo.NewPoint(0, 0), end.Width, end.Height), float64(label.PADDING), width, height)
		f0, f1, c0, c1, size, mid := at.Y, at.Y+height, at.X, at.X+width, end.Height, end.Width/2
		if horizontal {
			f0, f1, c0, c1, size, mid = at.X, at.X+width, at.Y, at.Y+height, end.Width, end.Height/2
		}
		return ((after && f1 > size) || (!after && f0 < 0)) && c0-clearance < mid && mid < c1+clearance
	}
	if l := end.Label; l != nil && (l.Position.IsOutside() || l.Position.IsBorder()) && inWay(l.Position, l.Width, l.Height) {
		return false
	}
	if end.HasIconDecoration() && end.Icon.Position.IsOutside() {
		if size := end.IconSize(end.Icon.Position); inWay(end.Icon.Position, size, size) {
			return false
		}
	}
	if end == b.original {
		return true
	}
	// Each box as its start and end along the flow, then across it.
	extent := func(n *layoutgraph.Node, reach bool) (f0, f1, c0, c1 float64) {
		x0, y0 := n.TopLeft.X, n.TopLeft.Y
		x1, y1 := x0+n.Width, y0+n.Height
		if reach {
			left, top, right, bottom := shapeMargins(n)
			x0, y0, x1, y1 = x0-left, y0-top, x1+right, y1+bottom
		}
		if horizontal {
			return x0, x1, y0, y1
		}
		return y0, y1, x0, x1
	}
	ef0, ef1, ec0, ec1 := extent(end, false)
	bf0, bf1, _, _ := extent(b.original, false)
	mid := (ec0 + ec1) / 2
	from, to := bf0, ef0
	if after {
		from, to = ef1, bf1
	}
	for _, m := range b.members {
		if m == end || end.IsDescendantOf(m) || m.IsDescendantOf(end) {
			continue
		}
		mf0, mf1, mc0, mc1 := extent(m, true)
		if mf0 < to && mf1 > from && mc0-clearance < mid && mid < mc1+clearance {
			return false
		}
	}
	return true
}

// nestedRoom returns the room function of alignCompoundBlocksPAVA for the
// nested placement: the least gap across the flow between two peers of a rank,
// a before b, that keeps them clear of each other's loops, outside labels and
// decoration, as compactNestedRows spaces them.
func nestedRoom(horizontal bool) func(a, b *compoundBlock) float64 {
	return func(a, b *compoundBlock) float64 {
		_, _, right, bottom := a.margins()
		left, top, _, _ := b.margins()
		if horizontal {
			return bottom + layoutgraph.NodeGap + top
		}
		return right + layoutgraph.NodeGap + left
	}
}

// linkedOutside reports whether a connection joins one of b's shapes to a
// shape outside b. For a block that no connection joins to a sibling, such a
// connection leaves the scope.
func linkedOutside(b *compoundBlock) bool {
	for _, member := range b.members {
		for _, e := range member.Edges {
			if !member.Adjacent(e).IsDescendantOf(b.original) {
				return true
			}
		}
	}
	return false
}

// leavesUnder reports whether a connection joins a shape of the bottom rank of
// the placed blocks to a shape outside their scope.
func leavesUnder(placed []*compoundBlock) bool {
	if len(placed) == 0 || placed[0].original.Container == nil {
		return false
	}
	scope := placed[0].original.Container
	// The lowest box lies in the bottom rank, and so does every block that
	// reaches below its top.
	var lowest *layoutgraph.Node
	for _, b := range placed {
		if lowest == nil || b.proxy.TopLeft.Y+b.proxy.Height > lowest.TopLeft.Y+lowest.Height {
			lowest = b.proxy
		}
	}
	for _, b := range placed {
		if b.proxy.TopLeft.Y+b.proxy.Height <= lowest.TopLeft.Y {
			continue
		}
		for _, member := range b.members {
			for _, e := range member.Edges {
				if !member.Adjacent(e).IsDescendantOf(scope) {
					return true
				}
			}
		}
	}
	return false
}

// margins returns how far the loops, outside label and icon and 3D or
// multiple decoration of b's shape, and the room b keeps beside and above it,
// reach past its box on each side.
func (b *compoundBlock) margins() (left, top, right, bottom float64) {
	left, top, right, bottom = shapeMargins(b.original)
	return left + b.beside, top + b.above, right + b.beside, bottom + b.above
}

// outsideLabelMargins returns how far an outside label on n reaches past its box.
func outsideLabelMargins(n *layoutgraph.Node) (left, top, right, bottom float64) {
	if l := n.Label; l != nil && l.Position.IsOutside() && n.TopLeft != nil {
		return boxReach(n, n.LabelTopLeft(l.Position, l.Width, l.Height), l.Width, l.Height)
	}
	return 0, 0, 0, 0
}

// shapeMargins returns how far the loops, outside label and icon and 3D or
// multiple decoration of n reach past its box on each side.
func shapeMargins(n *layoutgraph.Node) (left, top, right, bottom float64) {
	dx, dy := n.ModifierElementAdjustments()
	left, top = n.LoopOffsets[geo.Left], dy+n.LoopOffsets[geo.Top]
	right, bottom = dx+n.LoopOffsets[geo.Right], n.LoopOffsets[geo.Bottom]
	ll, lt, lr, lb := outsideLabelMargins(n)
	left, top, right, bottom = max(left, ll), max(top, lt), max(right, lr), max(bottom, lb)
	il, it, ir, ib := iconMargins(n)
	return max(left, il), max(top, it), max(right, ir), max(bottom, ib)
}

// iconMargins returns how far the outside icon of n reaches past its box on
// each side. It keeps the room the bounding box keeps for the icon: that of
// the largest icon, unless the icon's place and size are settled.
func iconMargins(n *layoutgraph.Node) (left, top, right, bottom float64) {
	if n.TopLeft == nil || !n.HasIconDecoration() || !n.Icon.Position.IsOutside() {
		return 0, 0, 0, 0
	}
	size := n.OutsideIconReserve()
	return boxReach(n, n.IconTopLeft(n.Icon.Position, size, size), size, size)
}

// boxReach returns how far the box at, width by height, reaches past the box
// of n on each side. Twice the label padding, as in the bounding box, keeps an
// outside label or icon closer to its own shape than to the next one.
func boxReach(n *layoutgraph.Node, at *geo.Point, width, height float64) (left, top, right, bottom float64) {
	pad := 2 * float64(label.PADDING)
	x0, y0 := n.TopLeft.X, n.TopLeft.Y
	x1, y1 := x0+n.Width, y0+n.Height
	if at.X < x0 {
		left = x0 - at.X + pad
	}
	if at.Y < y0 {
		top = y0 - at.Y + pad
	}
	if at.X+width > x1 {
		right = at.X + width - x1 + pad
	}
	if at.Y+height > y1 {
		bottom = at.Y + height - y1 + pad
	}
	return left, top, right, bottom
}

// withAuthoredIcons grows the box tl, br of the blocks of a scope by their
// 3D/multiple modifier extrusions (stacking with any loop offsets, matching
// layoutgraph.Node.bounds) and the outside icons whose position is authored.
func withAuthoredIcons(blocks []*compoundBlock, tl, br *geo.Point) (*geo.Point, *geo.Point) {
	x0, y0, x1, y1 := tl.X, tl.Y, br.X, br.Y
	const defaultContainerGutter = layoutgraph.ContainerPadding - float64(label.PADDING)
	for _, b := range blocks {
		p := b.proxy
		if dx, dy := b.original.ModifierElementAdjustments(); dx != 0 || dy != 0 {
			y0 = min(y0, p.TopLeft.Y-dy-b.original.LoopOffsets[geo.Top])
			x1 = max(x1, p.TopLeft.X+p.Width+dx+b.original.LoopOffsets[geo.Right])
		}
		if ll, lt, lr, lb := outsideLabelMargins(b.original); ll > 0 || lt > 0 || lr > 0 || lb > 0 {
			if b.original.Label != nil && b.original.Label.PositionFixed() {
				x0, y0 = min(x0, p.TopLeft.X-ll), min(y0, p.TopLeft.Y-lt)
				x1, y1 = max(x1, p.TopLeft.X+p.Width+lr), max(y1, p.TopLeft.Y+p.Height+lb)
			} else {
				// Automatic outside labels fit inside the default container gutter unless they overhang it.
				x0 = min(x0, p.TopLeft.X-max(0, ll-defaultContainerGutter))
				y0 = min(y0, p.TopLeft.Y-max(0, lt-defaultContainerGutter))
				x1 = max(x1, p.TopLeft.X+p.Width+max(0, lr-defaultContainerGutter))
				y1 = max(y1, p.TopLeft.Y+p.Height+max(0, lb-defaultContainerGutter))
			}
		}
		if b.original.Icon == nil || !b.original.Icon.PositionFixed() {
			continue
		}
		left, top, right, bottom := iconMargins(b.original)
		x0, y0 = min(x0, p.TopLeft.X-left), min(y0, p.TopLeft.Y-top)
		x1, y1 = max(x1, p.TopLeft.X+p.Width+right), max(y1, p.TopLeft.Y+p.Height+bottom)
	}
	return geo.NewPoint(x0, y0), geo.NewPoint(x1, y1)
}

// clearIconRanks moves ranks apart along the flow so that the outside icons
// and 3D/multiple modifier extrusions on either side of the gap between two
// ranks keep clear of the other rank, as the loops of the proxies do. The
// ranked placement spaces ranks by their boxes, and between ranks with a single
// connection that gap is narrower than an icon or modifier extrusion.
func clearIconRanks(members []*compoundBlock, dir geo.Orientation) {
	levels := map[int][]*compoundBlock{}
	last := -1
	for _, b := range members {
		level := b.proxy.HierarchyLevel()
		levels[level] = append(levels[level], b)
		last = max(last, level)
	}
	horizontal, reverse := dir.IsHorizontal(), dir == geo.Left || dir == geo.Top
	// The extent of a block along the flow, counting loops, outside icons, and
	// 3D/multiple extrusions. hasExtra reports whether an outside icon or
	// 3D/multiple extrusion extends along the flow axis (so pure-loop ranks keep
	// ClearLoopRanks's spacing untouched while loop-vs-icon/modifier gaps get
	// full MinPortClearance).
	extent := func(b *compoundBlock) (from, to float64, hasExtra bool) {
		icL, icT, icR, icB := iconMargins(b.original)
		lblL, lblT, lblR, lblB := outsideLabelMargins(b.original)
		dx, dy := b.original.ModifierElementAdjustments()
		left := max(max(icL, lblL), b.original.LoopOffsets[geo.Left])
		top := max(max(icT, lblT), dy+b.original.LoopOffsets[geo.Top])
		right := max(max(icR, lblR), dx+b.original.LoopOffsets[geo.Right])
		bottom := max(max(icB, lblB), b.original.LoopOffsets[geo.Bottom])
		lo, hi, before, after := b.proxy.TopLeft.Y, b.proxy.TopLeft.Y+b.proxy.Height, top, bottom
		hasExtra = icT > 0 || icB > 0 || lblT > 0 || lblB > 0 || dy > 0
		if horizontal {
			lo, hi, before, after = b.proxy.TopLeft.X, b.proxy.TopLeft.X+b.proxy.Width, left, right
			hasExtra = icL > 0 || icR > 0 || lblL > 0 || lblR > 0 || dx > 0
		}
		if reverse {
			lo, hi, before, after = -hi, -lo, after, before
		}
		return lo - before, hi + after, hasExtra
	}
	shift := 0.0
	previous, previousIcons := math.Inf(-1), false
	for level := 0; level <= last; level++ {
		rank := levels[level]
		if len(rank) == 0 {
			continue
		}
		start, end, icons := math.Inf(1), math.Inf(-1), false
		for _, b := range rank {
			from, to, extra := extent(b)
			start, end = min(start, from), max(end, to)
			icons = icons || extra
		}
		if icons || previousIcons {
			shift = max(shift, previous+layoutgraph.MinPortClearance-start)
		}
		previous, previousIcons = end+shift, icons
		if shift == 0 {
			continue
		}
		dx, dy := 0.0, shift
		if reverse {
			dy = -dy
		}
		if horizontal {
			dx, dy = dy, 0
		}
		for _, b := range rank {
			b.proxy.Translate(dx, dy)
		}
	}
}

// Keep neighboring rank peers close once their actual frame sizes are known,
// but clear of each other's loops and outside labels. The ranked placement
// spaces peers by their boxes, so a row in which a peer comes closer to that
// room than the gap between peers is spread instead. Preserve the rank's
// transverse center, so tightening or spreading a fan leaves its hub aligned
// with the middle of the group.
func compactNestedRows(blocks []*compoundBlock, horizontal bool) {
	type peer struct {
		start               *float64
		size, before, after float64
	}
	crowded := func(row []peer) bool {
		for i := 1; i < len(row); i++ {
			a, b := row[i-1], row[i]
			room := a.after + b.before
			if room > 0 && *b.start-*a.start-a.size < room+layoutgraph.NodeGap {
				return true
			}
		}
		return false
	}
	rows := map[int][]peer{}
	// A lane (a block of no shapes) keeps its way through a row that has
	// peers to close up, but does not close up a lone block's row.
	shapes := map[int]int{}
	for _, b := range blocks {
		left, top, right, bottom := b.margins()
		p := peer{&b.proxy.TopLeft.X, b.proxy.Width, left, right}
		if horizontal {
			p = peer{&b.proxy.TopLeft.Y, b.proxy.Height, top, bottom}
		}
		level := b.proxy.HierarchyLevel()
		rows[level] = append(rows[level], p)
		if len(b.members) > 0 {
			shapes[level]++
		}
	}
	for level, row := range rows {
		if shapes[level] < 2 {
			continue
		}
		sort.Slice(row, func(i, j int) bool { return *row[i].start < *row[j].start })
		first, last := row[0], row[len(row)-1]
		lo, hi := *first.start-first.before, *last.start+last.size+last.after
		length := float64((len(row) - 1) * layoutgraph.NodeGap)
		for _, p := range row {
			length += p.before + p.size + p.after
		}
		if length >= hi-lo && !crowded(row) {
			continue
		}
		cursor := math.Round((lo + hi - length) / 2)
		for _, p := range row {
			*p.start = cursor + p.before
			cursor += p.before + p.size + p.after + layoutgraph.NodeGap
		}
	}
}
