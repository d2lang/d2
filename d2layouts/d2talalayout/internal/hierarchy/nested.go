package hierarchy

import (
	"context"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// PlaceNested contracts each child frame to its measured box. Each real
// connection appears in the sibling graph of its lowest common ancestor. Thus
// internal precedence survives contraction and an external edge still pulls
// its two enclosing blocks into successive ranks. It drops the nears and
// clusters of every shape in a scope it lays out again, so the caller must
// refuse authored nears first.
func PlaceNested(ctx context.Context, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int, headers map[*layoutgraph.Node]bool) (bool, error) {
	guard, err := limits.NewWorkGuard(ctx, "Nested hierarchy", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, err
	}
	p := nestedPlacement{g: g, guard: guard, random: rand.New(rand.NewSource(0)), order: order, headers: headers}
	// Rebuild an outer hierarchy when all its siblings already belong to it,
	// or when the scope is forced. A separately forced nested scope can be
	// laid out in place if its revised contents fit the established frame.
	changed := false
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
		if hasFrame && (g.ForcesHierarchy(parent) || inferred) {
			var w, h float64
			if parent != nil {
				w, h = parent.Width, parent.Height
			}
			for _, child := range children {
				for _, member := range append([]*layoutgraph.Node{child}, g.AllDescendantNodes(child, false)...) {
					if prev := member.Hierarchy; prev != nil {
						delete(prev.Levels(), member)
						member.Hierarchy = nil
					}
					forgetDerivedNearsAndCluster(g, member)
				}
			}
			ok, err := p.scope(ctx, parent, dir)
			if !ok || err != nil {
				return false, err
			}
			if parent != nil && (parent.Container != nil || len(g.Containers[nil]) > 1) {
				if parent.Width > w || parent.Height > h {
					return false, nil
				}
				// Keep the exterior geometry that the surrounding layout reserved.
				parent.Width, parent.Height = w, h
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
	return changed && ok, err
}

// forgetDerivedNearsAndCluster drops every near of n, on both sides, and n's
// cluster. It does not check where they came from: the caller has refused
// authored nears, so all of them are hints that the ordinary placement derived
// for the arrangement being replaced, and a cluster would also bundle its
// members' routes. Derived nears and clusters only join siblings, so a scope
// that is laid out again loses its own and the rest of the drawing keeps the
// others.
func forgetDerivedNearsAndCluster(g *layoutgraph.Graph, n *layoutgraph.Node) {
	for near := range n.Nears {
		delete(near.Nears, n)
	}
	clear(n.Nears)
	if c := n.Cluster; c != nil {
		delete(g.Clusters, c.Vessel)
		c.Vessel.UnmarkClusterVessel()
		n.Cluster = nil
	}
}

type nestedPlacement struct {
	g       *layoutgraph.Graph
	guard   *limits.WorkGuard
	random  *rand.Rand
	order   map[layoutgraph.EntityID]int
	headers map[*layoutgraph.Node]bool
}

func (p *nestedPlacement) scope(ctx context.Context, parent *layoutgraph.Node, dir geo.Orientation) (bool, error) {
	g := p.g
	if own := g.Direction(parent); own != geo.NONE {
		dir = own
	}
	children := g.Containers[parent]
	blocks := make([]*compoundBlock, 0, len(children))
	owners := make(map[*layoutgraph.Node]*compoundBlock)
	proxy := layoutgraph.NewGraph()
	proxy.Directions[nil] = dir

	for _, child := range children {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		if child.IsContainer() {
			ok, err := p.scope(ctx, child, dir)
			if err != nil || !ok {
				return false, err
			}
		}
		n := layoutgraph.NewNode(child.ID, child.Width, child.Height)
		// The proxy keeps the room of the child's own loops, so the ranks and
		// the frame keep clear of them.
		n.LoopOffsets = maps.Clone(child.LoopOffsets)
		proxy.AddNewNodeToContainer(nil, n)
		block := &compoundBlock{original: child, proxy: n, members: append([]*layoutgraph.Node{child}, g.AllDescendantNodes(child, false)...)}
		blocks = append(blocks, block)
		for _, member := range block.members {
			owners[member] = block
		}
	}
	var boundary []compoundInterface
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
	}
	ranks := make(map[*layoutgraph.Hierarchy]*layoutgraph.Hierarchy)
	if len(boundary) > 0 {
		if err := p.placeConnectedScopes(ctx, proxy, blocks, boundary, dir, ranks); err != nil {
			return false, err
		}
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
	tl, br := layoutgraph.Nodes(proxy.Nodes).BoundingBox()
	if tl == nil || br == nil {
		return false, nil
	}
	start := geo.Point{}
	if parent != nil {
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
	return true, p.guard.Finish()
}

// Rank weak components independently. A disconnected note or a parallel
// workflow must not force the connected children back to ordinary placement.
func (p *nestedPlacement) placeConnectedScopes(ctx context.Context, proxy *layoutgraph.Graph, blocks []*compoundBlock, boundary []compoundInterface, dir geo.Orientation, ranks map[*layoutgraph.Hierarchy]*layoutgraph.Hierarchy) error {
	components, journal, err := proxy.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, p.guard)
	if err != nil {
		return err
	}
	defer journal.Restore()
	byNode := make(map[*layoutgraph.Node]*compoundBlock, len(blocks))
	for _, b := range blocks {
		byNode[b.proxy] = b
	}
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
				return err
			}
			if h == nil {
				return fmt.Errorf("connected nested component has no ranks")
			}
			var members []*compoundBlock
			for _, n := range component.Nodes {
				n.Hierarchy = h
				members = append(members, byNode[n])
			}
			if err := (Placement{Random: p.random, CompactSpacing: true, CompactChannels: true, ClearLoopRanks: true}).Place(ctx, component, nil); err != nil {
				return err
			}
			var interfaces []compoundInterface
			for _, e := range boundary {
				if e.from.proxy.Hierarchy == h {
					interfaces = append(interfaces, e)
				}
			}
			if err := orderCompoundSlots(members, interfaces, dir.IsHorizontal(), p.guard, p.order); err != nil {
				return err
			}
			compactNestedRows(members, dir.IsHorizontal())
			ranks[h] = layoutgraph.NewHierarchy()
			ranks[h].LevelCount = h.LevelCount
		}
		if len(components) > 1 {
			// Line the groups up along the flow by their boxes. Across it,
			// keep each clear of the loops and outside labels of the last.
			own := make([]*compoundBlock, len(component.Nodes))
			for i, n := range component.Nodes {
				own[i] = byNode[n]
			}
			tl, _ := layoutgraph.Nodes(component.Nodes).BoundingBox()
			otl, obr := blocksBoundingBoxWithLoops(own)
			dx, dy := -tl.X, offset-otl.Y
			size := obr.Y - otl.Y
			if !dir.IsHorizontal() {
				dx, dy = offset-otl.X, -tl.Y
				size = obr.X - otl.X
			}
			for _, n := range component.Nodes {
				n.Translate(dx, dy)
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
		packIsolatedDirectedBlocks(loose, dir.IsHorizontal(), w, br.Y-tl.Y, offset)
	}
	return nil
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

// margins returns how far the loops, outside label and 3D or multiple
// decoration of b's shape reach past its box on each side.
func (b *compoundBlock) margins() (left, top, right, bottom float64) {
	n := b.original
	dx, dy := n.ModifierElementAdjustments()
	left, top = n.LoopOffsets[geo.Left], dy+n.LoopOffsets[geo.Top]
	right, bottom = dx+n.LoopOffsets[geo.Right], n.LoopOffsets[geo.Bottom]
	if l := n.Label; l != nil && l.Position.IsOutside() && n.TopLeft != nil {
		// Twice the label's padding, as in the bounding box, keeps the label
		// closer to its own shape than to the next one.
		at := n.LabelTopLeft(l.Position, l.Width, l.Height)
		pad := 2 * float64(label.PADDING)
		x0, y0 := n.TopLeft.X, n.TopLeft.Y
		x1, y1 := x0+n.Width, y0+n.Height
		if at.X < x0 {
			left = max(left, x0-at.X+pad)
		}
		if at.Y < y0 {
			top = max(top, y0-at.Y+pad)
		}
		if at.X+l.Width > x1 {
			right = max(right, at.X+l.Width-x1+pad)
		}
		if at.Y+l.Height > y1 {
			bottom = max(bottom, at.Y+l.Height-y1+pad)
		}
	}
	return left, top, right, bottom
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
	for _, b := range blocks {
		left, top, right, bottom := b.margins()
		p := peer{&b.proxy.TopLeft.X, b.proxy.Width, left, right}
		if horizontal {
			p = peer{&b.proxy.TopLeft.Y, b.proxy.Height, top, bottom}
		}
		level := b.proxy.HierarchyLevel()
		rows[level] = append(rows[level], p)
	}
	for _, row := range rows {
		if len(row) < 2 {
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
