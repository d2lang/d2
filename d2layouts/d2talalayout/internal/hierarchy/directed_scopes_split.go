package hierarchy

import (
	"cmp"
	"maps"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

const maxSplitContainersPerScope = 2

type splitContainerPiece struct {
	group          *splitContainerGroup
	block          *compoundBlock
	origTL         geo.Point
	members        []*layoutgraph.Node
	relToContainer geo.Point
}

type splitContainerGroup struct {
	container  *layoutgraph.Node
	pieces     []*splitContainerPiece
	outerProxy *layoutgraph.Node
	outerBlock *compoundBlock
}

type splitProxyPlan struct {
	blocks     []*compoundBlock
	proxy      *layoutgraph.Graph
	edgeRefs   []scopedEdgeRef
	interfaces []compoundInterface
	pairWeight map[directedNodePair]int
	groups     []*splitContainerGroup
	byPiece    map[*compoundBlock]*splitContainerPiece
	byOuter    map[*compoundBlock]*splitContainerGroup
}

// findDirectedSCCs computes strongly connected components of the visible
// directed subgraph of proxy using iterative Tarjan's algorithm.
func findDirectedSCCs(
	nodes []*layoutgraph.Node,
	edges []*layoutgraph.Edge,
	guard *limits.WorkGuard,
) (map[*layoutgraph.Node]int, []int, error) {
	adj := make(map[*layoutgraph.Node][]*layoutgraph.Node, len(nodes))
	seen := make(map[directedNodePair]bool, len(edges))
	for _, e := range edges {
		if err := guard.Step(); err != nil {
			return nil, nil, err
		}
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to {
			continue
		}
		dp := directedNodePair{from, to}
		if seen[dp] {
			continue
		}
		seen[dp] = true
		adj[from] = append(adj[from], to)
	}

	index := 0
	disc := make(map[*layoutgraph.Node]int, len(nodes))
	low := make(map[*layoutgraph.Node]int, len(nodes))
	onStack := make(map[*layoutgraph.Node]bool, len(nodes))
	var stack []*layoutgraph.Node
	sccID := make(map[*layoutgraph.Node]int, len(nodes))
	var sccSizes []int

	type frame struct {
		v *layoutgraph.Node
		i int
	}
	var callStack []frame

	for _, start := range nodes {
		if _, visited := disc[start]; visited {
			continue
		}
		index++
		disc[start] = index
		low[start] = index
		stack = append(stack, start)
		onStack[start] = true
		callStack = append(callStack, frame{v: start, i: 0})

		for len(callStack) > 0 {
			if err := guard.Step(); err != nil {
				return nil, nil, err
			}
			top := &callStack[len(callStack)-1]
			v := top.v
			nbrs := adj[v]
			if top.i < len(nbrs) {
				w := nbrs[top.i]
				top.i++
				if _, visited := disc[w]; !visited {
					index++
					disc[w] = index
					low[w] = index
					stack = append(stack, w)
					onStack[w] = true
					callStack = append(callStack, frame{v: w, i: 0})
				} else if onStack[w] && disc[w] < low[v] {
					low[v] = disc[w]
				}
				continue
			}
			callStack = callStack[:len(callStack)-1]
			if len(callStack) > 0 {
				parent := callStack[len(callStack)-1].v
				if low[v] < low[parent] {
					low[parent] = low[v]
				}
			}
			if low[v] == disc[v] {
				cid := len(sccSizes)
				size := 0
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					sccID[w] = cid
					size++
					if w == v {
						break
					}
				}
				sccSizes = append(sccSizes, size)
			}
		}
	}
	return sccID, sccSizes, nil
}

func weightedSCCEdgeCount(
	edges []*layoutgraph.Edge,
	sccID map[*layoutgraph.Node]int,
	sccSizes []int,
	pairWeights map[directedNodePair]int,
) int {
	total := 0
	seen := make(map[directedNodePair]bool, len(edges))
	for _, e := range edges {
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to {
			continue
		}
		dp := directedNodePair{from, to}
		if seen[dp] {
			continue
		}
		seen[dp] = true
		cid, okF := sccID[from]
		cidT, okT := sccID[to]
		if okF && okT && cid == cidT && cid < len(sccSizes) && sccSizes[cid] >= 2 {
			total += directedPairWeight(pairWeights, from, to)
		}
	}
	return total
}

func pieceBoundingBoxWithMargins(members []*layoutgraph.Node) (*geo.Point, *geo.Point) {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	any := false
	for _, m := range members {
		if m == nil || m.TopLeft == nil {
			continue
		}
		any = true
		ml, mt, mr, mb := shapeMargins(m)
		minX = math.Min(minX, m.TopLeft.X-ml)
		minY = math.Min(minY, m.TopLeft.Y-mt)
		maxX = math.Max(maxX, m.TopLeft.X+m.Width+mr)
		maxY = math.Max(maxY, m.TopLeft.Y+m.Height+mb)
	}
	if !any {
		return nil, nil
	}
	return geo.NewPoint(minX, minY), geo.NewPoint(maxX, maxY)
}

func treeRootOf(g *layoutgraph.Graph, n *layoutgraph.Node) *layoutgraph.Node {
	if t := g.NodeToTree[n]; t != nil {
		for t.Parent != nil {
			t = t.Parent
		}
		return t.Node
	}
	if ts := g.Trees[n]; len(ts) > 0 {
		return n
	}
	return nil
}

// partitionContainerForSplit partitions an unconstrained container's direct
// children into disconnected interior subcomponents. Returns nil if the
// container is ineligible or cannot be partitioned into >= 2 subcomponents that
// each have external directed edges in scope.
func (p *directedScopePlacer) partitionContainerForSplit(
	c *layoutgraph.Node,
	dir geo.Orientation,
	scopeMembers map[*layoutgraph.Node]bool,
) ([][]*layoutgraph.Node, error) {
	g := p.g
	if c == nil || !c.IsContainer() || c.TopLeft == nil {
		return nil, nil
	}
	directKids := g.Containers[c]
	if len(directKids) < 2 {
		return nil, nil
	}
	cDir := g.Direction(c)
	if c.FixedTopLeft != nil || p.opts.FixedSize[c.ID] || p.authoredNears[c.ID] ||
		c.DesiredWidth != nil || c.DesiredHeight != nil ||
		c.Sequence != nil || g.IsSequenceVessel(c) || c.IsClusterVessel() || c.IsTable() ||
		(cDir != geo.NONE && cDir != dir) || c.Shape.AspectRatio1() {
		return nil, nil
	}

	// Map every descendant of each direct child to its direct-child index and
	// verify no fixed/authored-near descendant prevents rigid piece translation.
	kidMembers := make([][]*layoutgraph.Node, len(directKids))
	descToKid := make(map[*layoutgraph.Node]int, len(directKids)*2)
	for i, k := range directKids {
		if err := p.guard.Step(); err != nil {
			return nil, err
		}
		if k == nil || k.TopLeft == nil || k.FixedTopLeft != nil || p.authoredNears[k.ID] {
			return nil, nil
		}
		desc := g.AllDescendantNodes(k, false)
		members := make([]*layoutgraph.Node, 0, 1+len(desc))
		members = append(members, k)
		descToKid[k] = i
		for _, d := range desc {
			if err := p.guard.Step(); err != nil {
				return nil, err
			}
			if d.TopLeft == nil || d.FixedTopLeft != nil || p.authoredNears[d.ID] {
				return nil, nil
			}
			members = append(members, d)
			descToKid[d] = i
		}
		kidMembers[i] = members
	}

	// Union-find over direct children of c.
	uf := make([]int, len(directKids))
	for i := range uf {
		uf[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for uf[x] != x {
			uf[x] = uf[uf[x]]
			x = uf[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if ra < rb {
				uf[rb] = ra
			} else {
				uf[ra] = rb
			}
		}
	}

	// Keep direct children sharing a Sequence, Cluster, or Tree together.
	seqOwner := make(map[*layoutgraph.Sequence]int)
	clusterOwner := make(map[*layoutgraph.Cluster]int)
	treeOwner := make(map[*layoutgraph.Node]int)
	for i, k := range directKids {
		if k.Sequence != nil {
			if prev, ok := seqOwner[k.Sequence]; ok {
				union(prev, i)
			} else {
				seqOwner[k.Sequence] = i
			}
		}
		if k.Cluster != nil {
			if prev, ok := clusterOwner[k.Cluster]; ok {
				union(prev, i)
			} else {
				clusterOwner[k.Cluster] = i
			}
		}
		if tr := treeRootOf(g, k); tr != nil {
			if prev, ok := treeOwner[tr]; ok {
				union(prev, i)
			} else {
				treeOwner[tr] = i
			}
		}
	}

	// Union direct children connected by any internal edge (visible or invisible),
	// and check for external directed edges touching c or its pieces.
	kidHasExt := make([]bool, len(directKids))
	for _, e := range g.Edges {
		if err := p.guard.Step(); err != nil {
			return nil, err
		}
		if e == nil || e.IsLoop() || e.From == nil || e.To == nil || e.From == e.To {
			continue
		}
		if !e.IsInvisible && (e.From == c || e.To == c) {
			// An external edge terminating directly on container c's boundary
			// cannot be unambiguously assigned to an interior subcomponent.
			if scopeMembers[e.From] && scopeMembers[e.To] {
				return nil, nil
			}
		}
		iu, inU := descToKid[e.From]
		iv, inV := descToKid[e.To]
		if inU && inV {
			union(iu, iv)
			continue
		}
		if e.IsInvisible || (!inU && !inV) {
			continue
		}
		if !scopeMembers[e.From] || !scopeMembers[e.To] {
			continue
		}
		if _, _, directed := e.DirectedEndpoints(); !directed {
			continue
		}
		if inU {
			kidHasExt[iu] = true
		} else {
			kidHasExt[iv] = true
		}
	}

	// Collect raw connected components in deterministic direct-child order.
	rootToComp := make(map[int]int)
	var rawPieces [][]*layoutgraph.Node
	var rawActive []bool
	for i := range directKids {
		r := find(i)
		ci, ok := rootToComp[r]
		if !ok {
			ci = len(rawPieces)
			rootToComp[r] = ci
			rawPieces = append(rawPieces, nil)
			rawActive = append(rawActive, false)
		}
		rawPieces[ci] = append(rawPieces[ci], kidMembers[i]...)
		if kidHasExt[i] {
			rawActive[ci] = true
		}
	}

	activeIndices := make([]int, 0, len(rawPieces))
	for i, act := range rawActive {
		if act {
			activeIndices = append(activeIndices, i)
		}
	}
	if len(activeIndices) < 2 {
		return nil, nil
	}

	// Merge any inactive subcomponent (no external directed edges) into the
	// nearest active subcomponent so every piece has external edges and no
	// descendant of c is dropped.
	activeCenters := make([]geo.Point, len(activeIndices))
	for ai, idx := range activeIndices {
		tl, br := pieceBoundingBoxWithMargins(rawPieces[idx])
		if tl != nil && br != nil {
			activeCenters[ai] = geo.Point{X: (tl.X + br.X) / 2, Y: (tl.Y + br.Y) / 2}
		}
	}
	result := make([][]*layoutgraph.Node, len(activeIndices))
	for ai, idx := range activeIndices {
		result[ai] = append(result[ai], rawPieces[idx]...)
	}
	for i, act := range rawActive {
		if act {
			continue
		}
		tl, br := pieceBoundingBoxWithMargins(rawPieces[i])
		var ctr geo.Point
		if tl != nil && br != nil {
			ctr = geo.Point{X: (tl.X + br.X) / 2, Y: (tl.Y + br.Y) / 2}
		}
		bestAI := 0
		bestDist := math.Inf(1)
		for ai, ac := range activeCenters {
			dx, dy := ctr.X-ac.X, ctr.Y-ac.Y
			d := dx*dx + dy*dy
			if d < bestDist {
				bestDist = d
				bestAI = ai
			}
		}
		result[bestAI] = append(result[bestAI], rawPieces[i]...)
	}
	return result, nil
}

// buildSplitProxyPlan checks whether any container in the rigid proxy graph
// participates in a directed cycle that strictly shrinks when its disconnected
// interior subcomponents are split across ranks. Returns nil if no beneficial
// split exists.
func (p *directedScopePlacer) buildSplitProxyPlan(
	children []*layoutgraph.Node,
	childMembers [][]*layoutgraph.Node,
	rigidBlocks []*compoundBlock,
	rigidProxy *layoutgraph.Graph,
	rigidPairWeights map[directedNodePair]int,
	dir geo.Orientation,
) (*splitProxyPlan, error) {
	sccID, sccSizes, err := findDirectedSCCs(rigidProxy.Nodes, rigidProxy.Edges, p.guard)
	if err != nil {
		return nil, err
	}
	inCycle := make(map[*layoutgraph.Node]bool)
	for n, cid := range sccID {
		// Require a multi-rank external cycle (>= 3 blocks, e.g. A -> B -> C -> A).
		// A 2-node feedback pair A <-> B is better kept side-by-side so primary
		// ports between A and B remain directly aligned across the flow gap.
		if cid < len(sccSizes) && sccSizes[cid] >= 3 {
			inCycle[n] = true
		}
	}
	if len(inCycle) == 0 {
		return nil, nil
	}

	rigidCycleWeight := weightedSCCEdgeCount(rigidProxy.Edges, sccID, sccSizes, rigidPairWeights)
	if rigidCycleWeight == 0 {
		return nil, nil
	}

	scopeMembers := make(map[*layoutgraph.Node]bool, len(children)*2)
	for _, ms := range childMembers {
		for _, m := range ms {
			scopeMembers[m] = true
		}
	}

	type candidateSplit struct {
		childIdx int
		child    *layoutgraph.Node
		pieces   [][]*layoutgraph.Node
	}
	var candidates []candidateSplit
	for i, blk := range rigidBlocks {
		if !inCycle[blk.proxy] {
			continue
		}
		pieces, err := p.partitionContainerForSplit(blk.original, dir, scopeMembers)
		if err != nil {
			return nil, err
		}
		if len(pieces) >= 2 {
			candidates = append(candidates, candidateSplit{
				childIdx: i,
				child:    blk.original,
				pieces:   pieces,
			})
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	xsort.SharedFunc(candidates, func(a, b candidateSplit) int {
		if d := cmp.Compare(p.orderOf(a.child.ID), p.orderOf(b.child.ID)); d != 0 {
			return d
		}
		return cmp.Compare(a.child.ID, b.child.ID)
	})
	if len(candidates) > maxSplitContainersPerScope {
		candidates = candidates[:maxSplitContainersPerScope]
	}

	splitByChildIdx := make(map[int]candidateSplit, len(candidates))
	for _, cand := range candidates {
		splitByChildIdx[cand.childIdx] = cand
	}

	plan := &splitProxyPlan{
		proxy:   layoutgraph.NewGraph(),
		byPiece: make(map[*compoundBlock]*splitContainerPiece),
		byOuter: make(map[*compoundBlock]*splitContainerGroup),
	}
	plan.proxy.Directions[nil] = dir
	owners := make(map[*layoutgraph.Node]*compoundBlock, len(scopeMembers))

	for i, child := range children {
		if err := p.guard.Step(); err != nil {
			return nil, err
		}
		cand, isSplit := splitByChildIdx[i]
		if !isSplit {
			n := layoutgraph.NewNode(child.ID, child.Width, child.Height)
			n.D2ID = rigidBlocks[i].proxy.D2ID
			if child.ShapeType() == shape.DIAMOND_TYPE {
				n.SetShape(shape.DIAMOND_TYPE)
			}
			n.TopLeft = child.TopLeft.Copy()
			n.LoopOffsets = maps.Clone(child.LoopOffsets)
			plan.proxy.AddNewNodeToContainer(nil, n)
			blk := &compoundBlock{original: child, proxy: n, members: childMembers[i]}
			plan.blocks = append(plan.blocks, blk)
			for _, m := range childMembers[i] {
				owners[m] = blk
			}
			continue
		}

		group := &splitContainerGroup{container: child}
		for _, members := range cand.pieces {
			tl, br := pieceBoundingBoxWithMargins(members)
			if tl == nil || br == nil {
				return nil, nil
			}
			w, h := br.X-tl.X, br.Y-tl.Y
			pieceID := members[0].ID
			synthOrig := layoutgraph.NewNode(pieceID, w, h)
			synthOrig.TopLeft = tl.Copy()
			pn := layoutgraph.NewNode(pieceID, w, h)
			pn.TopLeft = tl.Copy()
			plan.proxy.AddNewNodeToContainer(nil, pn)
			blk := &compoundBlock{original: synthOrig, proxy: pn, members: members}
			piece := &splitContainerPiece{
				group:   group,
				block:   blk,
				origTL:  *tl,
				members: members,
			}
			group.pieces = append(group.pieces, piece)
			plan.blocks = append(plan.blocks, blk)
			plan.byPiece[blk] = piece
			for _, m := range members {
				owners[m] = blk
			}
		}
		plan.groups = append(plan.groups, group)
	}

	pairOrigEndpoints := make(map[directedNodePair]map[[2]layoutgraph.EntityID]struct{})
	for _, edge := range p.g.Edges {
		if err := p.guard.Step(); err != nil {
			return nil, err
		}
		if edge.IsInvisible || edge.IsLoop() {
			continue
		}
		a, b := owners[edge.From], owners[edge.To]
		if a == nil || b == nil || a == b {
			continue
		}
		pe := plan.proxy.Connect(a.proxy, b.proxy)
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
		plan.edgeRefs = append(plan.edgeRefs, scopedEdgeRef{edge: edge, from: a, to: b})
		plan.interfaces = append(plan.interfaces, compoundInterface{
			from:       a,
			to:         b,
			fromOffset: compoundEndpointOffset(edge.From, a.original, edge.FromTableColumnIndex),
			toOffset:   compoundEndpointOffset(edge.To, b.original, edge.ToTableColumnIndex),
		})
	}
	if len(plan.interfaces) == 0 {
		return nil, nil
	}
	plan.pairWeight = buildDirectedPairWeights(pairOrigEndpoints)

	splitSCCID, splitSCCSizes, err := findDirectedSCCs(plan.proxy.Nodes, plan.proxy.Edges, p.guard)
	if err != nil {
		return nil, err
	}
	splitCycleWeight := weightedSCCEdgeCount(plan.proxy.Edges, splitSCCID, splitSCCSizes, plan.pairWeight)
	if splitCycleWeight >= rigidCycleWeight {
		return nil, nil
	}
	return plan, nil
}

type rect2D struct {
	x0, y0, x1, y1 float64
}

func rectsOverlapWithGap(a, b rect2D, gap float64) bool {
	return a.x0 < b.x1+gap-1e-6 && b.x0 < a.x1+gap-1e-6 &&
		a.y0 < b.y1+gap-1e-6 && b.y0 < a.y1+gap-1e-6
}

func blockRectWithMargins(b *compoundBlock) rect2D {
	l, t, r, bot := b.margins()
	return rect2D{
		x0: b.proxy.TopLeft.X - l,
		y0: b.proxy.TopLeft.Y - t,
		x1: b.proxy.TopLeft.X + b.proxy.Width + r,
		y1: b.proxy.TopLeft.Y + b.proxy.Height + bot,
	}
}

// reconcileSplitContainersInComp moves each split container's pieces onto an
// isolated cross-axis lane preserving their exact flow-axis ranks, refits the
// container box around its pieces, verifies zero overlap against every other
// block in comp, and replaces the piece proxies in comp.Nodes with a single
// refitted outer proxy for component packing and final commit.
func (p *directedScopePlacer) reconcileSplitContainersInComp(
	comp *layoutgraph.Graph,
	byProxy map[*layoutgraph.Node]*compoundBlock,
	compIfaces []compoundInterface,
	plan *splitProxyPlan,
	dir geo.Orientation,
) (bool, error) {
	inComp := make(map[*layoutgraph.Node]bool, len(comp.Nodes))
	for _, n := range comp.Nodes {
		inComp[n] = true
	}

	var activeGroups []*splitContainerGroup
	groupPiecesSet := make(map[*compoundBlock]*splitContainerGroup)
	for _, sg := range plan.groups {
		count := 0
		for _, pi := range sg.pieces {
			if inComp[pi.block.proxy] {
				count++
			}
		}
		if count == 0 {
			continue
		}
		if count != len(sg.pieces) {
			// Pieces landed in different weak components -> fall back to rigid.
			return false, nil
		}
		minLvl, maxLvl := math.MaxInt, math.MinInt
		for _, pi := range sg.pieces {
			lvl := pi.block.proxy.HierarchyLevel()
			if lvl < minLvl {
				minLvl = lvl
			}
			if lvl > maxLvl {
				maxLvl = lvl
			}
			groupPiecesSet[pi.block] = sg
		}
		if minLvl >= maxLvl {
			// Splitting did not separate pieces across ranks -> no benefit.
			return false, nil
		}
		activeGroups = append(activeGroups, sg)
	}
	if len(activeGroups) == 0 {
		return true, nil
	}

	horizontal := dir.IsHorizontal()
	// Collect fixed external obstacles in comp (all non-split blocks).
	var obstacles []rect2D
	for _, n := range comp.Nodes {
		blk := byProxy[n]
		if blk == nil || groupPiecesSet[blk] != nil {
			continue
		}
		obstacles = append(obstacles, blockRectWithMargins(blk))
	}

	for _, sg := range activeGroups {
		if err := p.guard.Step(); err != nil {
			return false, err
		}
		// Arrange pieces within sg's local band while keeping exact flow-axis
		// coordinates from Placement.Place. Pieces with overlapping flow
		// intervals stack on sub-rows separated by NodeGap.
		orderedPieces := append([]*splitContainerPiece(nil), sg.pieces...)
		xsort.Func(orderedPieces, func(a, b *splitContainerPiece) int {
			af, bf := a.block.proxy.TopLeft.Y, b.block.proxy.TopLeft.Y
			if horizontal {
				af, bf = a.block.proxy.TopLeft.X, b.block.proxy.TopLeft.X
			}
			if d := cmp.Compare(af, bf); d != 0 {
				return d
			}
			return cmp.Compare(a.block.proxy.ID, b.block.proxy.ID)
		})

		type pieceRow struct {
			pieces   []*splitContainerPiece
			maxCross float64
		}
		var rows []pieceRow
		for _, pi := range orderedPieces {
			if err := p.guard.Step(); err != nil {
				return false, err
			}
			pStart, pEnd, pCross := pi.block.proxy.TopLeft.Y, pi.block.proxy.TopLeft.Y+pi.block.proxy.Height, pi.block.proxy.Width
			if horizontal {
				pStart, pEnd, pCross = pi.block.proxy.TopLeft.X, pi.block.proxy.TopLeft.X+pi.block.proxy.Width, pi.block.proxy.Height
			}
			placedRow := -1
			for r := range rows {
				conflict := false
				for _, other := range rows[r].pieces {
					if err := p.guard.Step(); err != nil {
						return false, err
					}
					oStart, oEnd := other.block.proxy.TopLeft.Y, other.block.proxy.TopLeft.Y+other.block.proxy.Height
					if horizontal {
						oStart, oEnd = other.block.proxy.TopLeft.X, other.block.proxy.TopLeft.X+other.block.proxy.Width
					}
					if pStart < oEnd+layoutgraph.NodeGap-1e-6 && oStart < pEnd+layoutgraph.NodeGap-1e-6 {
						conflict = true
						break
					}
				}
				if !conflict {
					placedRow = r
					break
				}
			}
			if placedRow == -1 {
				rows = append(rows, pieceRow{pieces: []*splitContainerPiece{pi}, maxCross: pCross})
			} else {
				rows[placedRow].pieces = append(rows[placedRow].pieces, pi)
				rows[placedRow].maxCross = math.Max(rows[placedRow].maxCross, pCross)
			}
		}

		// Compute local cross offsets relative to inner origin 0.
		localCross := make(map[*splitContainerPiece]float64, len(orderedPieces))
		crossCursor := 0.0
		for _, row := range rows {
			for _, pi := range row.pieces {
				pCross := pi.block.proxy.Width
				if horizontal {
					pCross = pi.block.proxy.Height
				}
				localCross[pi] = crossCursor + math.Round((row.maxCross-pCross)/2)
			}
			crossCursor += row.maxCross + layoutgraph.NodeGap
		}
		innerCrossSpan := math.Max(0, crossCursor-layoutgraph.NodeGap)

		minFlow, maxFlow := math.Inf(1), math.Inf(-1)
		origCrossCenterSum := 0.0
		for _, pi := range orderedPieces {
			if horizontal {
				minFlow = math.Min(minFlow, pi.block.proxy.TopLeft.X)
				maxFlow = math.Max(maxFlow, pi.block.proxy.TopLeft.X+pi.block.proxy.Width)
				origCrossCenterSum += pi.block.proxy.TopLeft.Y + pi.block.proxy.Height/2
			} else {
				minFlow = math.Min(minFlow, pi.block.proxy.TopLeft.Y)
				maxFlow = math.Max(maxFlow, pi.block.proxy.TopLeft.Y+pi.block.proxy.Height)
				origCrossCenterSum += pi.block.proxy.TopLeft.X + pi.block.proxy.Width/2
			}
		}
		innerFlowSpan := maxFlow - minFlow

		// Fit a fresh scratch node whose Shape binds to its own Box (not
		// sg.container.Box) so FitToBoundingBox, InsidePlacement, and
		// shapeMargins all operate on the refitted dimensions at (0, 0).
		pad := p.g.ContainerPadding(sg.container, false)
		scratch := layoutgraph.NewNode(sg.container.ID, sg.container.Width, sg.container.Height)
		if st := sg.container.ShapeType(); st != "" {
			scratch.SetShape(st)
		}
		scratch.TopLeft = geo.NewPoint(0, 0)
		scratch.Label = sg.container.Label
		scratch.Icon = sg.container.Icon
		scratch.Is3D = sg.container.Is3D
		scratch.IsMultiple = sg.container.IsMultiple
		scratch.LoopOffsets = sg.container.LoopOffsets
		scratch.DesiredWidth = sg.container.DesiredWidth
		scratch.DesiredHeight = sg.container.DesiredHeight
		var innerW, innerH float64
		if horizontal {
			innerW, innerH = innerFlowSpan, innerCrossSpan
		} else {
			innerW, innerH = innerCrossSpan, innerFlowSpan
		}
		scratch.FitToBoundingBox(geo.NewPoint(0, 0), geo.NewPoint(innerW, innerH), pad)
		cW, cH := scratch.Width, scratch.Height
		if cW > limits.MaxGraphSize || cH > limits.MaxGraphSize {
			return false, nil
		}
		insideOff := scratch.InsidePlacement(innerW, innerH, pad)

		cL, cT, cR, cB := shapeMargins(scratch)
		var cFlowStart, cFlowSize, cCrossSize float64
		var cMarginFlowStart, cMarginFlowEnd, cMarginCrossStart, cMarginCrossEnd float64
		if horizontal {
			cFlowStart = math.Round(minFlow - insideOff.X)
			cFlowSize = cW
			cCrossSize = cH
			cMarginFlowStart, cMarginFlowEnd = cL, cR
			cMarginCrossStart, cMarginCrossEnd = cT, cB
		} else {
			cFlowStart = math.Round(minFlow - insideOff.Y)
			cFlowSize = cH
			cCrossSize = cW
			cMarginFlowStart, cMarginFlowEnd = cT, cB
			cMarginCrossStart, cMarginCrossEnd = cL, cR
		}
		cFlowEnd := cFlowStart + cFlowSize

		// Find obstacles overlapping sg's flow interval.
		obsCrossMin, obsCrossMax := math.Inf(1), math.Inf(-1)
		hasOverlapObs := false
		for _, obs := range obstacles {
			if err := p.guard.Step(); err != nil {
				return false, err
			}
			var oFlow0, oFlow1, oCross0, oCross1 float64
			if horizontal {
				oFlow0, oFlow1, oCross0, oCross1 = obs.x0, obs.x1, obs.y0, obs.y1
			} else {
				oFlow0, oFlow1, oCross0, oCross1 = obs.y0, obs.y1, obs.x0, obs.x1
			}
			if cFlowStart-cMarginFlowStart < oFlow1+layoutgraph.NodeGap-1e-6 &&
				oFlow0 < cFlowEnd+cMarginFlowEnd+layoutgraph.NodeGap-1e-6 {
				hasOverlapObs = true
				obsCrossMin = math.Min(obsCrossMin, oCross0)
				obsCrossMax = math.Max(obsCrossMax, oCross1)
			}
		}

		// Score candidate cross-axis positions by wire distance to external peers.
		scoreLane := func(cCrossStart float64) float64 {
			cost := 0.0
			for _, iface := range compIfaces {
				fromSG := groupPiecesSet[iface.from] == sg
				toSG := groupPiecesSet[iface.to] == sg
				if fromSG == toSG {
					continue
				}
				var pi *splitContainerPiece
				var piOff geo.Point
				var peer *compoundBlock
				var peerOff geo.Point
				if fromSG {
					pi = plan.byPiece[iface.from]
					piOff = iface.fromOffset
					peer = iface.to
					peerOff = iface.toOffset
				} else {
					pi = plan.byPiece[iface.to]
					piOff = iface.toOffset
					peer = iface.from
					peerOff = iface.fromOffset
				}
				if pi == nil || peer == nil || peer.proxy.TopLeft == nil {
					continue
				}
				var piPos, peerPos float64
				if horizontal {
					piPos = cCrossStart + insideOff.Y + localCross[pi] + piOff.Y
					peerPos = peer.proxy.TopLeft.Y + peerOff.Y
				} else {
					piPos = cCrossStart + insideOff.X + localCross[pi] + piOff.X
					peerPos = peer.proxy.TopLeft.X + peerOff.X
				}
				cost += math.Abs(piPos - peerPos)
			}
			return cost
		}

		var chosenCross float64
		if !hasOverlapObs {
			avgCross := origCrossCenterSum / float64(len(orderedPieces))
			chosenCross = math.Round(avgCross - cCrossSize/2)
		} else {
			laneBefore := math.Floor(obsCrossMin - layoutgraph.NodeGap - cMarginCrossEnd - cCrossSize)
			laneAfter := math.Ceil(obsCrossMax + layoutgraph.NodeGap + cMarginCrossStart)
			if scoreLane(laneAfter)+1e-6 < scoreLane(laneBefore) {
				chosenCross = laneAfter
			} else {
				chosenCross = laneBefore
			}
		}

		var cTopLeft geo.Point
		if horizontal {
			cTopLeft = geo.Point{X: cFlowStart, Y: chosenCross}
		} else {
			cTopLeft = geo.Point{X: chosenCross, Y: cFlowStart}
		}
		outerRect := rect2D{
			x0: cTopLeft.X - cL,
			y0: cTopLeft.Y - cT,
			x1: cTopLeft.X + cW + cR,
			y1: cTopLeft.Y + cH + cB,
		}

		// Strictly verify zero overlap against every other block in comp.
		for _, obs := range obstacles {
			if err := p.guard.Step(); err != nil {
				return false, err
			}
			if rectsOverlapWithGap(outerRect, obs, layoutgraph.NodeGap) {
				return false, nil
			}
		}
		obstacles = append(obstacles, outerRect)

		// Position every piece inside sg's refitted box and record its local offset.
		for _, pi := range orderedPieces {
			var px, py float64
			if horizontal {
				px = pi.block.proxy.TopLeft.X
				py = cTopLeft.Y + insideOff.Y + localCross[pi]
			} else {
				px = cTopLeft.X + insideOff.X + localCross[pi]
				py = pi.block.proxy.TopLeft.Y
			}
			pi.block.proxy.TopLeft = geo.NewPoint(math.Round(px), math.Round(py))
			pi.relToContainer = geo.Point{
				X: pi.block.proxy.TopLeft.X - cTopLeft.X,
				Y: pi.block.proxy.TopLeft.Y - cTopLeft.Y,
			}
		}

		outerProxy := layoutgraph.NewNode(sg.container.ID, cW, cH)
		outerProxy.TopLeft = cTopLeft.Copy()
		outerProxy.LoopOffsets = maps.Clone(sg.container.LoopOffsets)
		outerBlock := &compoundBlock{
			original: sg.container,
			proxy:    outerProxy,
			members:  nil,
		}
		sg.outerProxy = outerProxy
		sg.outerBlock = outerBlock
		plan.byOuter[outerBlock] = sg
		byProxy[outerProxy] = outerBlock
	}

	// Replace piece proxies in comp.Nodes with their single refitted outer proxy.
	replaced := make(map[*splitContainerGroup]bool, len(activeGroups))
	newNodes := make([]*layoutgraph.Node, 0, len(comp.Nodes))
	for _, n := range comp.Nodes {
		blk := byProxy[n]
		if sg := groupPiecesSet[blk]; sg != nil {
			if !replaced[sg] {
				replaced[sg] = true
				newNodes = append(newNodes, sg.outerProxy)
			}
			continue
		}
		newNodes = append(newNodes, n)
	}
	comp.Nodes = newNodes
	return true, nil
}
