package hierarchy

import (
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

// The routines below implement ideas described in:
// - "Fast and Simple Horizontal Coordinate Assignment" by Ulrik Brandes and Boris Kopf
// - the 2020 erratum by Brandes, Walter and Zink (https://arxiv.org/abs/2008.01252)
// - "Node and Label Placement in a Layered Layout Algorithm" by John Julian Carstens
// 	- The code is based on the pseudo-code available in (page 28, section 3.2.1 The approach of Brandes and Kopf)
//
// The idea is to align nodes vertically so that we make the tallest vertical chain possible because straight edges are better/easier to read.
// To achieve this, the hierarchy is aligned 4 times chaging directions:
// * Top Left: the hierarchy is traversed from top to bottom, left to right.
// * Bottom Right: the hierarchy is traversed from bottom to top, right to left.
// * Top Right: just follow the same as above
// * Bottom left: just follow the same as above
//
// On each iteration the nodes are aligned to the median node above/below (depending on the direction) if possible.
// At the end, get the alignment that resulted in the narrowest layout to balance all alignments within its bounding box.
// Then, align all nodes to the median computed from the 4 alignments above.
//
// Attention: We only perform leaf descendants alignment, no containers are considered during the routine.
// The container edges are copied to the middle descendant and this node is aligned.
// At the end, we just wrap the containers around the descendants back again.

// Just a `tuple` to index the results of a given vertical/horizontal alignment
type alignmentDirection struct {
	vertical   geo.Orientation
	horizontal geo.Orientation
}

func (p Placement) alignHierarchy(ctx context.Context, byLevel map[int][]*placementNode) error {
	guard, err := limits.NewWorkGuard(ctx, "AlignHierarchy", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	var free []freeInterior
	if p.compactFree {
		free = recordFreeInteriors(byLevel)
	}
	TL := &alignmentDirection{geo.Top, geo.Left}
	TR := &alignmentDirection{geo.Top, geo.Right}
	BR := &alignmentDirection{geo.Bottom, geo.Right}
	BL := &alignmentDirection{geo.Bottom, geo.Left}

	alignments := []*alignmentDirection{TL, TR, BL, BR}

	var conflicts map[*placementNode]map[*placementNode]struct{}
	minX := map[*alignmentDirection]float64{}
	maxX := map[*alignmentDirection]float64{}
	minWidth := math.Inf(1)
	var minWidthAlignment *alignmentDirection
	xs := map[*placementNode][]float64{}
	for _, d := range alignments {
		if err := guard.Step(); err != nil {
			return err
		}
		minX[d] = math.Inf(1)
		maxX[d] = math.Inf(-1)
		alignmentNodes, err := p.createAlignmentNodes(ctx, byLevel, d.vertical, d.horizontal)
		if err != nil {
			return err
		}
		if d == TL {
			conflicts, err = markConflicts(ctx, alignmentNodes)
			if err != nil {
				return err
			}
		}
		if err := verticalAlignment(ctx, alignmentNodes, conflicts, d.horizontal); err != nil {
			return err
		}
		if err := horizontalCompactionWithWidths(ctx, alignmentNodes, d.horizontal, p.DirectedMode); err != nil {
			return err
		}
		for _, n := range alignmentNodes {
			if err := guard.Step(); err != nil {
				return err
			}
			x := n.x + (n.root.blockSize / 2.0) - (n.graphNode.Width / 2.0)
			xs[n.placementNode] = append(xs[n.placementNode], x)
			if p.DirectedMode {
				minX[d] = math.Min(minX[d], x)
				maxX[d] = math.Max(maxX[d], x+n.graphNode.Width)
			} else {
				minX[d] = math.Min(minX[d], n.x)
				maxX[d] = math.Max(maxX[d], n.x+n.blockSize)
			}
		}
		width := maxX[d] - minX[d]
		if width < minWidth {
			minWidth = width
			minWidthAlignment = d
		}
	}

	// balance
	shift := map[*alignmentDirection]float64{}
	for _, d := range alignments {
		if err := guard.Step(); err != nil {
			return err
		}
		if d.horizontal == geo.Left {
			shift[d] = minX[minWidthAlignment] - minX[d]
		} else {
			shift[d] = maxX[minWidthAlignment] - maxX[d]
		}
	}

	// final placement
	type placementUpdate struct {
		node *layoutgraph.Node
		x    float64
	}
	updates := make([]placementUpdate, 0, len(xs))
	for pn, x := range xs {
		if err := guard.Step(); err != nil {
			return err
		}
		for i := 0; i < len(xs[pn]); i++ {
			if err := guard.Step(); err != nil {
				return err
			}
			x[i] += shift[alignments[i]]
		}
		updates = append(updates, placementUpdate{node: pn.graphNode, x: math.Round(median(xs[pn]))})
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	for _, update := range updates {
		update.node.TopLeft.X = update.x
	}
	for _, interior := range free {
		interior.compact()
	}
	before := levelExtents(byLevel)
	for level := 0; level < len(byLevel); level++ {
		if err := fitSiblingContainers(byLevel[level], guard); err != nil {
			return err
		}
	}
	if err := separateGrownLevels(byLevel, before, guard); err != nil {
		return err
	}
	return guard.Finish()
}

// levelExtent is the span a level's shapes cover along the rank axis.
type levelExtent struct {
	top, bottom float64
	ok          bool
}

func levelExtents(byLevel map[int][]*placementNode) []levelExtent {
	extents := make([]levelExtent, len(byLevel))
	for level := range extents {
		e := &extents[level]
		for _, pn := range byLevel[level] {
			if pn.graphNode == nil || pn.graphNode.TopLeft == nil {
				continue
			}
			top := pn.graphNode.TopLeft.Y
			bottom := top + pn.graphNode.Height
			if !e.ok {
				e.top, e.bottom, e.ok = top, bottom, true
				continue
			}
			e.top = math.Min(e.top, top)
			e.bottom = math.Max(e.bottom, bottom)
		}
	}
	return extents
}

// Refitting a container around its aligned children can make it taller than
// the rank band placed for it, for example when a round shape widens. Move
// later levels down so each keeps the gap it had to the level above.
func separateGrownLevels(byLevel map[int][]*placementNode, before []levelExtent, guard *limits.WorkGuard) error {
	after := levelExtents(byLevel)
	shift := 0.0
	prev := -1
	for level := range after {
		if err := guard.Step(); err != nil {
			return err
		}
		if !after[level].ok || !before[level].ok {
			continue
		}
		if prev >= 0 {
			gap := math.Max(0, before[level].top-before[prev].bottom)
			need := math.Ceil(after[prev].bottom + gap - after[level].top)
			shift = math.Max(shift, need)
		}
		if shift > 0 {
			for _, pn := range byLevel[level] {
				if err := translatePlacementSubtreeY(pn, shift, guard); err != nil {
					return err
				}
			}
			after[level].top += shift
			after[level].bottom += shift
		}
		prev = level
	}
	return nil
}

func translatePlacementSubtreeY(node *placementNode, dy float64, guard *limits.WorkGuard) error {
	if err := guard.Step(); err != nil {
		return err
	}
	if node.graphNode != nil {
		node.graphNode.Translate(0, dy)
	}
	for _, child := range node.children {
		if err := translatePlacementSubtreeY(child, dy, guard); err != nil {
			return err
		}
	}
	return nil
}

// A wrapped container can extend past the space reserved for its leaves, for
// example because of its label or minimum width. Fit from the inside out and
// open only the gaps whose final rectangles need more space.
func fitSiblingContainers(row []*placementNode, guard *limits.WorkGuard) error {
	hasContainer := false
	for _, node := range row {
		if err := guard.Step(); err != nil {
			return err
		}
		if node.isContainer {
			hasContainer = true
			if err := fitSiblingContainers(node.children, guard); err != nil {
				return err
			}
			node.graphNode.WrapChildren()
		}
	}
	if !hasContainer || len(row) < 2 {
		return nil
	}

	shifts := make([]float64, len(row))
	for i := 1; i < len(row); i++ {
		if err := guard.Step(); err != nil {
			return err
		}
		prev, curr := row[i-1], row[i]
		gap := siblingSpacing
		if prev.isDummy || curr.isDummy {
			gap = siblingDummySpacing
		}
		var prevRightOver, currLeftOver float64
		if !prev.isDummy {
			_, prevRightOver = nodeLateralDecorationOverhang(prev.graphNode)
			if len(prev.graphNode.LoopOffsets) > 0 {
				prevRightOver = math.Max(prevRightOver, math.Ceil(prev.graphNode.LoopOffsets[geo.Right]))
			}
		}
		if !curr.isDummy {
			currLeftOver, _ = nodeLateralDecorationOverhang(curr.graphNode)
			if len(curr.graphNode.LoopOffsets) > 0 {
				currLeftOver = math.Max(currLeftOver, math.Ceil(curr.graphNode.LoopOffsets[geo.Left]))
			}
		}
		minX := prev.graphNode.TopLeft.X + shifts[i-1] + prev.graphNode.Width + prevRightOver + currLeftOver + gap
		shifts[i] = math.Max(0, math.Ceil(minX-curr.graphNode.TopLeft.X))
	}
	// The first sibling stayed in place. When the last moved too, share
	// that expansion between the sides so the row keeps its center.
	centerShift := math.Round(shifts[len(row)-1] / 2)
	for i, node := range row {
		dx := shifts[i] - centerShift
		if dx != 0 {
			if err := translatePlacementSubtree(node, dx, guard); err != nil {
				return err
			}
		}
	}
	return nil
}

func translatePlacementSubtree(node *placementNode, dx float64, guard *limits.WorkGuard) error {
	if err := guard.Step(); err != nil {
		return err
	}
	node.graphNode.Translate(dx, 0)
	for _, child := range node.children {
		if err := translatePlacementSubtree(child, dx, guard); err != nil {
			return err
		}
	}
	return nil
}

func median(numbers []float64) float64 {
	if len(numbers) == 0 {
		return 0
	} else if len(numbers) == 1 {
		return numbers[0]
	}

	ordered := make([]float64, len(numbers))
	copy(ordered, numbers)

	xsort.Ordered(ordered)

	if len(ordered)%2 == 1 {
		return ordered[(len(ordered) / 2)]
	}

	middle := len(ordered) / 2
	return ordered[middle-1]/2 + ordered[middle]/2
}

type alignmentNode struct {
	compact    bool
	extraGap   float64
	diamondGap float64
	*placementNode

	prevSibling     *alignmentNode
	root            *alignmentNode
	alignedWith     *alignmentNode
	sink            *alignmentNode
	medianNeighbors []*alignmentNode
	shift           float64
	x               float64
	blockSize       float64
	rightPad        float64
	leftPad         float64
}

func newAlignmentNode(pn *placementNode) *alignmentNode {
	blockSize := pn.graphNode.Width
	var leftPad, rightPad float64
	if !pn.isDummy {
		leftPad, rightPad = nodeLateralDecorationOverhang(pn.graphNode)
	}

	node := &alignmentNode{
		placementNode:   pn,
		root:            nil,
		sink:            nil,
		alignedWith:     nil,
		shift:           0,
		x:               0,
		blockSize:       blockSize,
		prevSibling:     nil,
		medianNeighbors: nil,
		rightPad:        rightPad,
		leftPad:         leftPad,
	}

	node.root = node
	node.alignedWith = node
	node.sink = node

	return node
}

// Given layered nodes, creates a slice of alignment nodes sorted in the desired direction
func (p Placement) createAlignmentNodes(ctx context.Context, byLevel map[int][]*placementNode, vertical, horizontal geo.Orientation) ([]*alignmentNode, error) {
	guard, err := limits.NewWorkGuard(ctx, "CreateAlignmentNodes", limits.MaxEngineWorkUnits)
	if err != nil {
		return nil, err
	}
	levelPositions, err := computeNormalizedLevelPositions(byLevel, guard)
	if err != nil {
		return nil, err
	}
	placementToAlignment := make(map[*placementNode]*alignmentNode)
	var nodes []*alignmentNode
	for l := 0; l < len(byLevel); l++ {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		leaves, err := leafNodesContext(byLevel[l], !p.CompactSpacing, levelPositions, guard)
		if err != nil {
			return nil, err
		}
		for _, node := range leaves {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			nodes = append(nodes, node)
			placementToAlignment[node.placementNode] = node
		}
	}

	sortAlignmentNodes(nodes, vertical, horizontal)
	if err := guard.Finish(); err != nil {
		return nil, err
	}

	x := math.Inf(-1)
	shift := math.Inf(1)
	if horizontal == geo.Right {
		x = math.Inf(1)
		shift = math.Inf(-1)
	}
	downDepth := newForwardDepthMemo()
	var previous *alignmentNode
	for _, node := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if previous != nil && node.level != previous.level {
			previous = nil
		}
		medianNeighbors, err := medianNeighborsContext(node, vertical, horizontal, placementToAlignment, downDepth, guard)
		if err != nil {
			return nil, err
		}
		node.medianNeighbors = medianNeighbors
		node.compact = p.CompactChannels
		node.extraGap = p.ExtraSiblingGap
		node.diamondGap = diamondSiblingMinGap(previous, node, downDepth)
		node.prevSibling = previous
		node.x = x
		node.shift = shift
		previous = node
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return nodes, nil
}

// computeNormalizedLevelPositions maps every placementNode on each level to its
// normalized horizontal center in [0, 1] across the level's flattened leaves.
// Single-node and single-container levels map to 0.5, so rewiring container
// edges across levels of different widths targets a container's horizontal
// center instead of biasing toward its leftmost child.
func computeNormalizedLevelPositions(byLevel map[int][]*placementNode, guard *limits.WorkGuard) (map[*placementNode]float64, error) {
	positions := make(map[*placementNode]float64)
	for l := 0; l < len(byLevel); l++ {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		var countLeaves func(nodes []*placementNode) (int, error)
		countLeaves = func(nodes []*placementNode) (int, error) {
			total := 0
			for _, n := range nodes {
				if err := guard.Step(); err != nil {
					return 0, err
				}
				if !n.isContainer {
					total++
					continue
				}
				sub, err := countLeaves(n.children)
				if err != nil {
					return 0, err
				}
				total += sub
			}
			return total, nil
		}
		totalLeaves, err := countLeaves(byLevel[l])
		if err != nil {
			return nil, err
		}
		if totalLeaves == 0 {
			continue
		}
		leafIdx := 0
		var assign func(nodes []*placementNode) (int, int, error)
		assign = func(nodes []*placementNode) (int, int, error) {
			first, last := -1, -1
			for _, n := range nodes {
				if err := guard.Step(); err != nil {
					return 0, 0, err
				}
				var nFirst, nLast int
				if !n.isContainer {
					nFirst, nLast = leafIdx, leafIdx
					leafIdx++
					positions[n] = (float64(nFirst) + 0.5) / float64(totalLeaves)
				} else {
					var err error
					nFirst, nLast, err = assign(n.children)
					if err != nil {
						return 0, 0, err
					}
					if nFirst >= 0 {
						positions[n] = ((float64(nFirst)+float64(nLast))/2.0 + 0.5) / float64(totalLeaves)
					} else {
						positions[n] = 0.5
					}
				}
				if nFirst >= 0 {
					if first < 0 {
						first = nFirst
					}
					last = nLast
				}
			}
			return first, last, nil
		}
		if _, _, err := assign(byLevel[l]); err != nil {
			return nil, err
		}
	}
	return positions, nil
}

func leafNodesContext(nodes []*placementNode, padOutside bool, levelPositions map[*placementNode]float64, guard *limits.WorkGuard) ([]*alignmentNode, error) {
	var leaves []*alignmentNode
	for i := 0; i < len(nodes); i++ {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		node := nodes[i]
		if !node.isContainer {
			leaves = append(leaves, newAlignmentNode(node))
			continue
		}
		// Distribute container edges among children whose normalized level
		// position is closest to the other endpoint's normalized level center.
		descendants, err := leafNodesContext(node.children, true, levelPositions, guard)
		if err != nil {
			return nil, err
		}
		if len(descendants) > 0 {
			contLeftOver, contRightOver := nodeLateralDecorationOverhang(node.graphNode)
			descendants[0].leftPad += contLeftOver
			descendants[len(descendants)-1].rightPad += contRightOver
		}

		pickChildForEdge := func(edgeEndpoint *placementNode, possible []*alignmentNode) (*alignmentNode, error) {
			if len(possible) == 0 {
				return nil, nil
			}
			targetPos, ok := levelPositions[edgeEndpoint]
			if !ok {
				targetPos = 0.5
			}
			best := possible[0]
			bestPos, ok := levelPositions[best.placementNode]
			if !ok {
				bestPos = 0.5
			}
			minDiff := math.Abs(targetPos - bestPos)
			for _, cand := range possible[1:] {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				candPos, ok := levelPositions[cand.placementNode]
				if !ok {
					candPos = 0.5
				}
				diff := math.Abs(targetPos - candPos)
				if diff+1e-9 < minDiff {
					minDiff = diff
					best = cand
				}
			}
			return best, nil
		}

		// rewire "aboves" from container to children
		for above := range node.aboves {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			delete(node.aboves, above)
			delete(above.belows, node)
			bestChild, err := pickChildForEdge(above, descendants)
			if err != nil {
				return nil, err
			}
			if bestChild == nil {
				continue
			}
			above.belows[bestChild.placementNode] = struct{}{}
			bestChild.aboves[above] = struct{}{}
		}

		// rewire "belows" from container to children
		for below := range node.belows {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			delete(node.belows, below)
			delete(below.aboves, node)
			bestChild, err := pickChildForEdge(below, descendants)
			if err != nil {
				return nil, err
			}
			if bestChild == nil {
				continue
			}
			below.aboves[bestChild.placementNode] = struct{}{}
			bestChild.belows[below] = struct{}{}
		}

		// Add the descendants to the final leaves
		leaves = append(leaves, descendants...)
	}
	// we need to consider the container padding to properly align the nodes
	// the first container child has the left pad and the last one has the right pad
	// this applied recursively (as this function is recursive) because we can have containers inside containers
	if !padOutside || len(leaves) == 0 {
		return leaves, nil
	}
	leftNode, rightNode := leaves[0], leaves[len(leaves)-1]
	leftNode.leftPad += leftNode.containerPadding().Left()
	rightNode.rightPad += rightNode.containerPadding().Right()
	return leaves, nil
}

func (pn *placementNode) containerPadding() layoutgraph.Spacing {
	if pn == nil || pn.isDummy {
		return layoutgraph.UniformSpacing(layoutgraph.ContainerPadding)
	}
	var container *layoutgraph.Node
	if pn.container != nil {
		container = pn.container.graphNode
	}
	return pn.graphNode.Graph.ContainerPadding(container, true)
}

func sortAlignmentNodes(nodes []*alignmentNode, vertical, horizontal geo.Orientation) {
	if vertical == geo.Top && horizontal == geo.Left {
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].level == nodes[j].level {
				return nodes[i].rank < nodes[j].rank
			}
			return nodes[i].level < nodes[j].level
		})
	} else if vertical == geo.Top && horizontal == geo.Right {
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].level == nodes[j].level {
				return nodes[j].rank < nodes[i].rank
			}
			return nodes[i].level < nodes[j].level
		})
	} else if vertical == geo.Bottom && horizontal == geo.Left {
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].level == nodes[j].level {
				return nodes[i].rank < nodes[j].rank
			}
			return nodes[j].level < nodes[i].level
		})
	} else if vertical == geo.Bottom && horizontal == geo.Right {
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].level == nodes[j].level {
				return nodes[j].rank < nodes[i].rank
			}
			return nodes[j].level < nodes[i].level
		})
	}
}

func isDiamondPlacementNode(pn *placementNode) bool {
	return pn != nil && !pn.isDummy && !pn.isContainer && pn.graphNode.IsDiamond()
}

type forwardDepthMemo struct {
	cache map[*placementNode]int
}

func newForwardDepthMemo() *forwardDepthMemo {
	return &forwardDepthMemo{cache: make(map[*placementNode]int)}
}

// realBranchWeight returns the longest count of real (non-dummy) nodes on a
// downward path starting at pn along the strictly-increasing level DAG.
func (m *forwardDepthMemo) realBranchWeight(pn *placementNode) int {
	if pn == nil {
		return 0
	}
	if w, ok := m.cache[pn]; ok {
		return w
	}
	bestChild := 0
	for below := range pn.belows {
		if below.level <= pn.level {
			continue
		}
		if w := m.realBranchWeight(below); w > bestChild {
			bestChild = w
		}
	}
	w := bestChild
	if !pn.isDummy {
		w++
	}
	m.cache[pn] = w
	return w
}

// diamondPrimaryContinuation returns the strictly deeper direct next-level
// child of a 2-way decision diamond so the main flowchart spine aligns straight
// through the diamond's Top/Bottom (or Left/Right) corners while shorter side
// branches exit perpendicular corners. Equal-depth forks return nil to preserve
// bilateral symmetry.
func diamondPrimaryContinuation(d *placementNode, downDepth *forwardDepthMemo) *placementNode {
	if !isDiamondPlacementNode(d) {
		return nil
	}
	var c0, c1 *placementNode
	count := 0
	for below := range d.belows {
		if below.level != d.level+1 || below.isDummy {
			continue
		}
		count++
		if count == 1 {
			c0 = below
		} else if count == 2 {
			c1 = below
		} else {
			return nil
		}
	}
	if count != 2 {
		return nil
	}
	w0 := downDepth.realBranchWeight(c0)
	w1 := downDepth.realBranchWeight(c1)
	if w0 > w1 {
		return c0
	}
	if w1 > w0 {
		return c1
	}
	return nil
}

func countRealLevelNeighbors(pn *placementNode, levelDelta int) int {
	count := 0
	targetLevel := pn.level + levelDelta
	if levelDelta < 0 {
		for above := range pn.aboves {
			if above.level == targetLevel && !above.isDummy {
				count++
			}
		}
	} else {
		for below := range pn.belows {
			if below.level == targetLevel && !below.isDummy {
				count++
			}
		}
	}
	return count
}

// diamondSiblingMinGap computes the minimum spacing between two adjacent
// siblings that share a diamond parent on the preceding level so side-branch
// edges can clear the diamond's lateral corners by at least MinPortClearance
// before dropping straight into the child's center face.
func diamondSiblingMinGap(previous, current *alignmentNode, downDepth *forwardDepthMemo) float64 {
	if previous == nil || current == nil || previous.isDummy || current.isDummy ||
		previous.container != nil || current.container != nil {
		return 0
	}
	prevPN, currPN := previous.placementNode, current.placementNode
	wSum := (previous.graphNode.Width + current.graphNode.Width) / 2.0
	minClear := layoutgraph.MinPortClearance
	needed := 0.0
	for parent := range currPN.aboves {
		if parent.level != currPN.level-1 || !isDiamondPlacementNode(parent) {
			continue
		}
		if _, shared := prevPN.aboves[parent]; !shared {
			continue
		}
		realChildren := countRealLevelNeighbors(parent, 1)
		var gap float64
		if realChildren == 2 && diamondPrimaryContinuation(parent, downDepth) == nil {
			// Symmetric 2-way straddling fork: diamond sits centered between the
			// two children, so each child's center clears the diamond's side corner.
			gap = math.Ceil(parent.graphNode.Width + 2*minClear - wSum)
		} else {
			// Spine + side branch (or 3-way fan): one child sits under the diamond,
			// so the adjacent side child's center clears half the diamond width.
			gap = math.Ceil(parent.graphNode.Width/2.0 + minClear - wSum)
		}
		if gap > needed {
			needed = gap
		}
	}
	return needed
}

func medianNeighborsContext(
	n *alignmentNode,
	vertical, horizontal geo.Orientation,
	placementToAlignment map[*placementNode]*alignmentNode,
	downDepth *forwardDepthMemo,
	guard *limits.WorkGuard,
) ([]*alignmentNode, error) {
	var neighbors []*alignmentNode

	if vertical == geo.Top {
		for above := range n.aboves {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if above.level == n.level-1 {
				neighbors = append(neighbors, placementToAlignment[above])
			}
		}
	} else {
		for below := range n.belows {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if below.level == n.level+1 {
				neighbors = append(neighbors, placementToAlignment[below])
			}
		}
	}

	if len(neighbors) == 0 {
		return neighbors, nil
	}

	if n.isDummy {
		// Mirror the real-over-dummy preference below: a dummy node must not
		// steal a real neighbor in the opposite sweep when that neighbor feeds
		// a single-entry diamond vertex on this level.
		delta := 1
		if vertical == geo.Bottom {
			delta = -1
		}
		filtered := neighbors[:0]
		for _, nb := range neighbors {
			if !nb.isDummy {
				stolen := false
				if delta == 1 {
					for peer := range nb.belows {
						if peer.level == n.level && isDiamondPlacementNode(peer) && countRealLevelNeighbors(peer, -1) == 1 {
							stolen = true
							break
						}
					}
				} else {
					for peer := range nb.aboves {
						if peer.level == n.level && isDiamondPlacementNode(peer) && countRealLevelNeighbors(peer, 1) == 1 {
							stolen = true
							break
						}
					}
				}
				if stolen {
					continue
				}
			}
			filtered = append(filtered, nb)
		}
		neighbors = filtered
		if len(neighbors) == 0 {
			return nil, nil
		}
	}

	if !n.isDummy {
		// Prevent shorter side branches of an asymmetric decision diamond from
		// stealing the diamond's alignment slot away from the main spine.
		if vertical == geo.Top {
			filtered := neighbors[:0]
			for _, nb := range neighbors {
				if primary := diamondPrimaryContinuation(nb.placementNode, downDepth); primary != nil && primary != n.placementNode {
					continue
				}
				filtered = append(filtered, nb)
			}
			neighbors = filtered
			if len(neighbors) == 0 {
				return nil, nil
			}
		} else if primary := diamondPrimaryContinuation(n.placementNode, downDepth); primary != nil {
			if pa := placementToAlignment[primary]; pa != nil {
				return []*alignmentNode{pa}, nil
			}
		}

		// When a real node aligns across a diamond's single-point vertex,
		// prefer real direct neighbors over back-edge / skip-edge dummies so
		// the diamond tip aligns straight with its parent or continuation.
		hasReal, hasDummy := false, false
		preferRealOverDummy := isDiamondPlacementNode(n.placementNode)
		oppositeDelta := -1
		if vertical == geo.Top {
			oppositeDelta = 1
		}
		for _, nb := range neighbors {
			if nb.isDummy {
				hasDummy = true
			} else {
				hasReal = true
				if !preferRealOverDummy && isDiamondPlacementNode(nb.placementNode) && countRealLevelNeighbors(nb.placementNode, oppositeDelta) == 1 {
					preferRealOverDummy = true
				}
			}
		}
		if hasReal && hasDummy && preferRealOverDummy {
			realOnly := neighbors[:0]
			for _, nb := range neighbors {
				if !nb.isDummy {
					realOnly = append(realOnly, nb)
				}
			}
			neighbors = realOnly
		}
	}

	sort.Slice(neighbors, func(i, j int) bool {
		return neighbors[i].rank < neighbors[j].rank
	})

	mid := float64(len(neighbors)+1) / 2.0
	if len(neighbors)%2 == 1 {
		// exact median
		medianIndex := int(mid) - 1
		return []*alignmentNode{neighbors[medianIndex]}, nil
	} else {
		// consider left and right median
		leftMedian := int(math.Floor(mid)) - 1
		rightMedian := int(math.Ceil(mid)) - 1
		if horizontal == geo.Right {
			leftMedian, rightMedian = rightMedian, leftMedian
		}
		return []*alignmentNode{neighbors[leftMedian], neighbors[rightMedian]}, nil
	}
}

// An inner segment joins the two dummy nodes of a long edge. A non-inner
// segment conflicts if its upper endpoint is on the wrong side of any inner
// segment. Inspect the same flattened, rewired leaves used by alignment.
func markConflicts(ctx context.Context, topLeft []*alignmentNode) (map[*placementNode]map[*placementNode]struct{}, error) {
	guard, err := limits.NewWorkGuard(ctx, "MarkHierarchyConflicts", limits.MaxEngineWorkUnits)
	if err != nil {
		return nil, err
	}
	conflicts := make(map[*placementNode]map[*placementNode]struct{})
	add := func(a, b *placementNode) {
		if conflicts[a] == nil {
			conflicts[a] = make(map[*placementNode]struct{})
		}
		conflicts[a][b] = struct{}{}
	}
	// The forward sweep tracks the rightmost upper endpoint to our left.
	// The reverse sweep tracks the leftmost upper endpoint to our right.
	for _, forward := range []bool{true, false} {
		level := -1
		var bound int
		for i := range topLeft {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			j := i
			if !forward {
				j = len(topLeft) - 1 - i
			}
			n := topLeft[j].placementNode
			if n.level != level {
				level = n.level
				bound = math.MaxInt
				if forward {
					bound = math.MinInt
				}
			}
			for above := range n.aboves {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				if n.isDummy && above.isDummy {
					if forward {
						bound = max(bound, above.rank)
					} else {
						bound = min(bound, above.rank)
					}
				} else if (forward && above.rank < bound) || (!forward && above.rank > bound) {
					add(n, above)
					add(above, n)
				}
			}
		}
	}
	return conflicts, guard.Finish()
}

func verticalAlignment(ctx context.Context, nodes []*alignmentNode, conflicts map[*placementNode]map[*placementNode]struct{}, horizontal geo.Orientation) error {
	guard, err := limits.NewWorkGuard(ctx, "VerticalAlignment", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	hasConflict := func(n1, n2 *alignmentNode) bool {
		if c, n1Exists := conflicts[n1.placementNode]; n1Exists {
			_, n2Exists := c[n2.placementNode]
			return n2Exists
		}
		return false
	}

	lastAlignedRank := math.MaxInt
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		// given a level with nodes
		// a b c
		// when horizontal = Left
		// a.previousSibling = nil
		// b.previousSibling = a
		// c.previousSibling = b
		// when horizontal = Right
		// a.previousSibling = b
		// b.previousSibling = c
		// c.previousSibling = nil
		// This is how `createAlignmentNodes` creates the slice
		if n.prevSibling == nil {
			if horizontal == geo.Left {
				lastAlignedRank = math.MinInt
			} else {
				lastAlignedRank = math.MaxInt
			}
		}

		for _, m := range n.medianNeighbors {
			if err := guard.Step(); err != nil {
				return err
			}
			if hasConflict(n, m) {
				continue
			} else if n.alignedWith != n {
				// already aligned
				continue
			} else if horizontal == geo.Left && lastAlignedRank >= m.rank {
				// this would align crossing edges, skip
				continue
			} else if horizontal == geo.Right && lastAlignedRank <= m.rank {
				// this would align crossing edges, skip
				continue
			}
			m.alignedWith = n
			n.root = m.root
			n.alignedWith = n.root
			m.root.blockSize = math.Max(m.root.blockSize, n.blockSize)
			m.root.leftPad = math.Max(m.root.leftPad, n.leftPad)
			m.root.rightPad = math.Max(m.root.rightPad, n.rightPad)
			lastAlignedRank = m.rank
		}
	}
	return guard.Finish()
}

func horizontalCompaction(ctx context.Context, nodes []*alignmentNode, horizontalDirection geo.Orientation) error {
	return horizontalCompactionWithWidths(ctx, nodes, horizontalDirection, false)
}

func horizontalCompactionWithWidths(ctx context.Context, nodes []*alignmentNode, horizontalDirection geo.Orientation, exactWidths bool) error {
	guard, err := limits.NewWorkGuard(ctx, "HorizontalCompaction", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if n.root == n {
			if err := placeBlockWithWidths(n, horizontalDirection, exactWidths, guard); err != nil {
				return err
			}
		}
	}
	// Neighboring blocks in different classes constrain the shift of one
	// class relative to the other. Propagate only after block positions are
	// final, in sink traversal order (Brandes et al., 2020, Alg. 3b).
	boundaries := make(map[*alignmentNode][]*alignmentNode)
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		n.x = n.root.x
		if n.prevSibling != nil && n.root.sink != n.prevSibling.root.sink {
			boundaries[n.root.sink] = append(boundaries[n.root.sink], n)
		}
	}
	for _, sink := range nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if sink.root.sink != sink {
			continue
		}
		if math.IsInf(sink.shift, 0) {
			sink.shift = 0
		}
		for _, n := range boundaries[sink] {
			if err := guard.Step(); err != nil {
				return err
			}
			prev, current := n.prevSibling.root, n.root
			gap := alignmentGap(n.prevSibling, n, horizontalDirection)
			offset := sink.shift + current.x - prev.x
			sep := alignmentSeparation(n.prevSibling, n, gap, horizontalDirection, exactWidths)
			if horizontalDirection == geo.Left {
				prev.sink.shift = math.Min(prev.sink.shift, offset-sep)
			} else {
				prev.sink.shift = math.Max(prev.sink.shift, offset+sep)
			}
		}
	}
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		n.x += n.root.sink.shift
	}
	return guard.Finish()
}

// alignmentSeparation returns the exact minimum distance between prev.root.x
// and curr.root.x along the compaction sweep direction. When exactWidths is
// enabled, it uses the actual widths of the two adjacent nodes on this level
// (centered inside their respective blocks) rather than the full block width,
// so a 1px dummy node aligned with a wide container does not act as a
// container-wide phantom barrier on intermediate levels.
func alignmentSeparation(prev, curr *alignmentNode, gap float64, horizontal geo.Orientation, exactWidths bool) float64 {
	if !exactWidths {
		if horizontal == geo.Left {
			return prev.root.blockSize + gap
		}
		return curr.root.blockSize + gap
	}
	halfSum := (prev.graphNode.Width + curr.graphNode.Width) / 2.0
	if horizontal == geo.Left {
		return (prev.root.blockSize-curr.root.blockSize)/2.0 + halfSum + gap
	}
	return (curr.root.blockSize-prev.root.blockSize)/2.0 + halfSum + gap
}

func placeBlock(root *alignmentNode, horizontal geo.Orientation, guard *limits.WorkGuard) error {
	return placeBlockWithWidths(root, horizontal, false, guard)
}

func placeBlockWithWidths(root *alignmentNode, horizontal geo.Orientation, exactWidths bool, guard *limits.WorkGuard) error {
	if err := guard.Step(); err != nil {
		return err
	}
	if !math.IsInf(root.x, 0) {
		return nil
	}
	root.x = 0
	n := root
	for {
		if err := guard.Step(); err != nil {
			return err
		}
		if n.prevSibling != nil {
			prevRoot := n.prevSibling.root
			if err := placeBlockWithWidths(prevRoot, horizontal, exactWidths, guard); err != nil {
				return err
			}
			if root.sink == root {
				root.sink = prevRoot.sink
			}
			if root.sink == prevRoot.sink {
				delta := alignmentGap(n.prevSibling, n, horizontal)
				sep := alignmentSeparation(n.prevSibling, n, delta, horizontal, exactWidths)
				if horizontal == geo.Left {
					root.x = math.Max(root.x, prevRoot.x+sep)
				} else {
					root.x = math.Min(root.x, prevRoot.x-sep)
				}
			}
		}
		n = n.alignedWith
		if n == root {
			break
		}
	}
	return nil
}

/*
By default, nodes in hierarchies are siblingSpacing from their siblings.
Though, when a node is inside a container, this distance must be increased by the container padding.
For the first node of a container, this pad is added to the left.
For the last node of a container, the pad is added to the right.
The recursiveness of the pad (containers inside containers) is considered when creating the node.
This function only combines poadding in the given direction.
*/
func alignmentGap(previous, current *alignmentNode, horizontal geo.Orientation) float64 {
	pad := siblingSpacing
	if current.isDummy || previous.isDummy {
		pad = siblingDummySpacing
	} else if current.compact && current.container == nil && previous.container == nil {
		// With no through-lane between these neighbors, reserve the normal
		// clearance between boxes. A dummy retains its routing corridor.
		pad = layoutgraph.NodeGap
	}
	if !current.compact && current.extraGap > 0 && !current.isDummy && !previous.isDummy {
		pad += current.extraGap
	}
	if current.diamondGap > pad {
		pad = current.diamondGap
	}
	if horizontal == geo.Left {
		pad += previous.root.rightPad + current.root.leftPad
		if !previous.isDummy && previous.graphNode != nil {
			pad += math.Ceil(previous.graphNode.LoopOffsets[geo.Right])
		}
		if !current.isDummy && current.graphNode != nil {
			pad += math.Ceil(current.graphNode.LoopOffsets[geo.Left])
		}
	} else {
		pad += previous.root.leftPad + current.root.rightPad
		if !previous.isDummy && previous.graphNode != nil {
			pad += math.Ceil(previous.graphNode.LoopOffsets[geo.Left])
		}
		if !current.isDummy && current.graphNode != nil {
			pad += math.Ceil(current.graphNode.LoopOffsets[geo.Right])
		}
	}
	return pad
}
