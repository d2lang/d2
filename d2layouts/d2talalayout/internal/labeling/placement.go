package labeling

import (
	"context"
	"fmt"
	"math"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labelgeom"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// SharedSegmentClearance reserves space around shared route segments where
// an edge label would otherwise be ambiguous.
const SharedSegmentClearance = 2.5 * label.PADDING

// Place chooses positions for every movable node label, icon, and routed edge
// label in graph.
func Place(ctx context.Context, graph *layoutgraph.Graph) error {
	return place(ctx, graph, maxLabelPlacementWorkUnits)
}

func place(ctx context.Context, g *layoutgraph.Graph, workLimit int64) (err error) {
	const location = "PlaceLabels"
	if err := layoutgraph.ValidatePositionedGraphSelection(ctx, location, g, nil); err != nil {
		return err
	}
	snapshot := captureLabelPlacement(g, nil)
	defer func() {
		if recovered := recover(); recovered != nil {
			snapshot.restore()
			panic(recovered)
		}
		if err != nil {
			snapshot.restore()
		}
	}()

	guard, err := newLabelPlacementWorkGuard(ctx, location, workLimit)
	if err != nil {
		return err
	}
	checkCanceled := guard.step

	var placedFakeNodes []*layoutgraph.Node

	// Reserve fixed captions up front so a movable label can see them
	// independently of the order in which their owners are visited.
	for _, node := range g.Nodes {
		if err := checkCanceled(); err != nil {
			return err
		}
		if !node.IsInvisible && node.Label != nil && node.Label.PositionFixed() {
			placedFakeNodes = append(placedFakeNodes, nodeCaptionObstacle(g, node))
		}
	}

	fixedCaptionCount := len(placedFakeNodes)

	// Reserve fixed node icons up front (after fixedCaptionCount so fixed
	// captions keep their zero-padding tiebreak slice) so earlier movable
	// labels and icons avoid them independently of g.Nodes visitation order.
	for _, node := range g.Nodes {
		if err := checkCanceled(); err != nil {
			return err
		}
		if !node.IsInvisible && node.Icon != nil && !node.IsImage() && node.Icon.PositionFixed() {
			iconSize := node.IconSize(node.Icon.Position)
			if iconTL := node.IconTopLeft(node.Icon.Position, iconSize, iconSize); iconTL != nil {
				tlCopy := *iconTL
				fakeIconNode := &layoutgraph.Node{
					Box: geo.Box{
						TopLeft: &tlCopy,
						Width:   iconSize,
						Height:  iconSize,
					},
					Graph: g,
				}
				fakeIconNode.SetShape(shape.SQUARE_TYPE)
				placedFakeNodes = append(placedFakeNodes, fakeIconNode)
			}
		}
	}

	// add all arrowhead labels to placedFakeNodes and index them per edge so
	// placing an edge's main caption can co-evaluate and sync its arrowhead boxes.
	arrowheadNodes := make(map[*layoutgraph.Edge][2]*layoutgraph.Node)
	for _, e := range g.Edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		if label := e.SourceArrowheadLabel; label != nil {
			pal, err := positionedArrowheadLabel(e, false, guard)
			if err != nil {
				return err
			}
			fakeLabelNode := &layoutgraph.Node{
				Box:   pal.Box,
				D2ID:  new(label.Text),
				Graph: g,
			}
			fakeLabelNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
			pair := arrowheadNodes[e]
			pair[0] = fakeLabelNode
			arrowheadNodes[e] = pair
		}
		if label := e.TargetArrowheadLabel; label != nil {
			pal, err := positionedArrowheadLabel(e, true, guard)
			if err != nil {
				return err
			}
			fakeLabelNode := &layoutgraph.Node{
				Box:   pal.Box,
				D2ID:  new(label.Text),
				Graph: g,
			}
			fakeLabelNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
			pair := arrowheadNodes[e]
			pair[1] = fakeLabelNode
			arrowheadNodes[e] = pair
		}
	}
	for _, e := range g.Edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		if e.Label != nil && (e.IsLoop() || e.Label.PositionFixed()) {
			topLeft, err := edgeLabelTopLeft(e, e.Label.Position, e.Label.Width, e.Label.Height, guard)
			if err != nil {
				return err
			}
			fakeLabelNode := &layoutgraph.Node{
				Box: geo.Box{
					TopLeft: topLeft,
					Width:   e.Label.Width,
					Height:  e.Label.Height,
				},
				D2ID:  new(e.Label.Text),
				Graph: g,
			}
			fakeLabelNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
		}
	}

	// Reuse one temporary square candidate node + scratch slices across all
	// node icon/label candidates; only winning obstacles allocate on the heap.
	var candNode layoutgraph.Node
	candNode.Graph = g
	candNode.SetShape(shape.SQUARE_TYPE)
	var iconScratchNode layoutgraph.Node
	iconScratchNode.Graph = g
	iconScratchNode.SetShape(shape.SQUARE_TYPE)
	var siblingsAndChildren []*layoutgraph.Node
	var ancestors layoutgraph.Nodes
	type tiedLabelCandidate struct {
		pos     label.Position
		topLeft geo.Point
		solid   float64
	}
	var tiedBest []tiedLabelCandidate

	// reposition node labels if label is on the same side as a used port or if there is an edge that passes nearby
	for _, node := range g.Nodes {
		if err := checkCanceled(); err != nil {
			return err
		}
		siblingsAndChildren = siblingsAndChildren[:0]
		for _, n := range g.Containers[node.Container] {
			if err := checkCanceled(); err != nil {
				return err
			}
			if n != node && !n.IsInvisible {
				siblingsAndChildren = append(siblingsAndChildren, n)
			}
		}
		if node.IsContainer() {
			for _, child := range g.Containers[node] {
				if err := checkCanceled(); err != nil {
					return err
				}
				if !child.IsInvisible {
					siblingsAndChildren = append(siblingsAndChildren, child)
				}
			}
		}

		ancestors, err = collectLabelPlacementAncestorsInto(node, ancestors, guard)
		if err != nil {
			return err
		}

		var bestIconPosition label.Position
		var bestIconBox geo.Box
		var bestIconTL geo.Point
		hasBestIcon := false
		bestScore := math.Inf(1)
		if node.Icon != nil && !node.IsImage() {
			if !node.Icon.PositionFixed() {
				iconPositions := iconPositionPreferences(node)
				for _, iconPosition := range iconPositions {
					if err := checkCanceled(); err != nil {
						return err
					}
					iconSize := node.IconSize(iconPosition)
					candNode.Box = geo.Box{
						TopLeft: node.IconTopLeft(iconPosition, iconSize, iconSize),
						Width:   iconSize,
						Height:  iconSize,
					}

					nodeOverlaps, err := nodeOverlapCount(&candNode, siblingsAndChildren, 0, guard)
					if err != nil {
						return err
					}
					ancestorOverlaps, err := partialNodeOverlapCount(&candNode, ancestors, 0, guard)
					if err != nil {
						return err
					}
					edgeOverlaps, err := edgeOverlapCount(&candNode, g.Edges, 0, guard)
					if err != nil {
						return err
					}
					labelOverlaps, err := nodeOverlapCount(&candNode, placedFakeNodes, 0, guard)
					if err != nil {
						return err
					}
					score := scoreNodeLabelOverlaps(nodeOverlaps+ancestorOverlaps, edgeOverlaps, labelOverlaps)
					if score < bestScore {
						bestIconPosition = iconPosition
						bestIconTL = *candNode.Box.TopLeft
						bestIconBox = geo.Box{TopLeft: &bestIconTL, Width: iconSize, Height: iconSize}
						hasBestIcon = true
						bestScore = score
						if score == 0 {
							break
						}
					}
				}
			} else {
				iconSize := node.IconSize(node.Icon.Position)
				bestIconTL = *node.IconTopLeft(node.Icon.Position, iconSize, iconSize)
				bestIconBox = geo.Box{TopLeft: &bestIconTL, Width: iconSize, Height: iconSize}
				hasBestIcon = true
				bestIconPosition = node.Icon.Position
			}
			if err := checkCanceled(); err != nil {
				return err
			}
			if !node.IsInvisible && !node.Icon.PositionFixed() {
				var bestFakeNode *layoutgraph.Node
				if hasBestIcon {
					tlCopy := bestIconTL
					bestFakeNode = &layoutgraph.Node{
						Box: geo.Box{
							TopLeft: &tlCopy,
							Width:   bestIconBox.Width,
							Height:  bestIconBox.Height,
						},
						Graph: g,
					}
					bestFakeNode.SetShape(shape.SQUARE_TYPE)
				}
				placedFakeNodes = append(placedFakeNodes, bestFakeNode)
			}
			node.Icon.Position = bestIconPosition
		}

		if node.Label == nil || node.Label.PositionFixed() {
			continue
		}

		if node.Icon != nil && !node.IsImage() {
			iconSize := node.IconSize(node.Icon.Position)
			iconScratchNode.Box = geo.Box{
				TopLeft: node.IconTopLeft(node.Icon.Position, iconSize, iconSize),
				Width:   iconSize,
				Height:  iconSize,
			}
			siblingsAndChildren = append(siblingsAndChildren, &iconScratchNode)
		}

		bestExactScore := math.Inf(1)
		bestPaddedScore := math.Inf(1)
		bestSolidOverlaps := math.Inf(1)
		var bestLabelPosition label.Position
		var bestLabelTL geo.Point
		hasBestLabel := false
		var innerTL geo.Point
		tranches := labelPositionPreferenceTranches(node)
		for _, tranch := range tranches {
			if err := checkCanceled(); err != nil {
				return err
			}
			// For each tranch, if there's multiple positions equally good, break ties with
			// slightly larger fake label box, so that the label goes on the side with the most empty space
			tiedBest = tiedBest[:0]
			for _, labelPosition := range tranch {
				if err := checkCanceled(); err != nil {
					return err
				}
				if labelPosition == bestIconPosition {
					continue
				}
				// Keep wide unfixed container titles on their top/bottom faces rather than
				// ejecting a title spanning most of the container's width to
				// OutsideLeft*/OutsideRight* solely to dodge a crossing wire (which would
				// leave a label-widened container empty at the top while ballooning canvas
				// width). Side-outside fallback remains available when every top/bottom
				// candidate collides with a solid shape or label.
				if node.IsContainer() && isSideOutsideLabel(labelPosition) && bestSolidOverlaps == 0 &&
					node.Width > 0 && node.Label.Width >= 0.5*node.Width {
					continue
				}
				topLeft, innerBox, hasInner := node.LabelTopLeftAndInnerBox(labelPosition, node.Label.Width, node.Label.Height, &innerTL)
				candNode.Box = geo.Box{
					TopLeft: topLeft,
					Width:   node.Label.Width,
					Height:  node.Label.Height,
				}
				// if an inside label escapes the node it is a bad placement
				if !labelPosition.IsOutside() {
					// inside labels must fit inside node with label.PADDING on each side
					candNode.PadLabelCandidate(label.PADDING)
					if !hasInner {
						innerBox = node.LabelInnerBoxValue(labelPosition, node.Label.Width, node.Label.Height, &innerTL)
					}
					if !layoutgraph.LabelBoxFits(&innerBox, &candNode.Box) {
						continue
					}
					candNode.PadLabelCandidate(-label.PADDING)
				}

				// it must be label.PADDING-1 so that it does not overlap with edges at the node border
				//      │
				// ┌────▼─────┐
				// │  label   │
				// │          │
				// └──────────┘
				siblingOverlaps, exactSiblings, err := nodeOverlapCounts(&candNode, siblingsAndChildren, label.PADDING, guard)
				if err != nil {
					return err
				}
				ancestorOverlaps, exactAncestors, err := partialNodeOverlapCounts(&candNode, ancestors, label.PADDING, guard)
				if err != nil {
					return err
				}
				edgeOverlaps, exactEdges, err := edgeOverlapCounts(&candNode, g.Edges, label.PADDING-1, guard)
				if err != nil {
					return err
				}
				// A fixed caption's preferred padding can touch another caption
				// without covering it. Within a frame, compare their actual text
				// before the tiebreaker evaluates the space around each caption.
				fixed := 0
				if node.Container != nil && node.HasWideCaptionWithFixedIcon() {
					fixed = fixedCaptionCount
				}
				fixedOverlaps, err := nodeOverlapCount(&candNode, placedFakeNodes[:fixed], 0, guard)
				if err != nil {
					return err
				}
				unfixedLabelOverlaps, exactUnfixedLabels, err := nodeOverlapCounts(&candNode, placedFakeNodes[fixed:], label.PADDING, guard)
				if err != nil {
					return err
				}
				labelOverlaps := fixedOverlaps + unfixedLabelOverlaps
				exactLabels := fixedOverlaps + exactUnfixedLabels
				paddedScore := scoreNodeLabelOverlaps(siblingOverlaps+ancestorOverlaps, edgeOverlaps, labelOverlaps)
				// Distinguish true zero-padding overlaps from 5px padding
				// near-misses lexicographically so an unoccluded snug slot
				// always beats an exact text/shape/wire collision.
				exactScore := 0.0
				if paddedScore > 0 {
					exactScore = scoreNodeLabelOverlaps(exactSiblings+exactAncestors, exactEdges, exactLabels)
				}
				exactSolid := float64(exactSiblings + exactAncestors + exactLabels)
				if exactScore < bestExactScore || (exactScore == bestExactScore && paddedScore < bestPaddedScore) {
					bestLabelPosition = labelPosition
					bestLabelTL = *candNode.Box.TopLeft
					hasBestLabel = true
					bestExactScore = exactScore
					bestPaddedScore = paddedScore
					bestSolidOverlaps = exactSolid
					tiedBest = tiedBest[:0]
					if labelPosition.IsOutside() && bestLabelPosition.IsOutside() {
						tiedBest = append(tiedBest, tiedLabelCandidate{pos: labelPosition, topLeft: bestLabelTL, solid: exactSolid})
					}
				} else if exactScore == bestExactScore && paddedScore == bestPaddedScore && compareLabelPositions(node, labelPosition, bestLabelPosition) == 0 && bestLabelPosition.IsOutside() && labelPosition.IsOutside() {
					tiedBest = append(tiedBest, tiedLabelCandidate{pos: labelPosition, topLeft: *candNode.Box.TopLeft, solid: exactSolid})
				}
			}
			if len(tiedBest) > 1 {
				bestTiebreakScore := math.Inf(1)
				var bestTieBreakLabelPosition label.Position
				var bestTieBreakTL geo.Point
				hasTieBreak := false
				bestTieBreakSolidOverlaps := bestSolidOverlaps
				for i := range tiedBest {
					labelPosition := tiedBest[i].pos
					if err := checkCanceled(); err != nil {
						return err
					}
					topLeft, innerBox, hasInner := node.LabelTopLeftAndInnerBox(labelPosition, node.Label.Width*2, node.Label.Height*2, &innerTL)
					candNode.Box = geo.Box{
						TopLeft: topLeft,
						Width:   node.Label.Width * 2,
						Height:  node.Label.Height * 2,
					}
					// if an inside label escapes the node it is a bad placement
					if !labelPosition.IsOutside() {
						// inside labels must fit inside node with label.PADDING on each side
						candNode.PadLabelCandidate(label.PADDING)
						if !hasInner {
							innerBox = node.LabelInnerBoxValue(labelPosition, node.Label.Width*2, node.Label.Height*2, &innerTL)
						}
						if !layoutgraph.LabelBoxFits(&innerBox, &candNode.Box) {
							continue
						}
						candNode.PadLabelCandidate(-label.PADDING)
					}

					siblingOverlaps, err := nodeOverlapCount(&candNode, siblingsAndChildren, label.PADDING, guard)
					if err != nil {
						return err
					}
					ancestorOverlaps, err := partialNodeOverlapCount(&candNode, ancestors, label.PADDING, guard)
					if err != nil {
						return err
					}
					edgeOverlaps, err := edgeOverlapCount(&candNode, g.Edges, label.PADDING-1, guard)
					if err != nil {
						return err
					}
					labelOverlaps, err := nodeOverlapCount(&candNode, placedFakeNodes, label.PADDING, guard)
					if err != nil {
						return err
					}
					score := scoreNodeLabelOverlaps(siblingOverlaps+ancestorOverlaps, edgeOverlaps, labelOverlaps)
					if score < bestTiebreakScore {
						bestTiebreakScore = score
						bestTieBreakLabelPosition = labelPosition
						bestTieBreakTL = tiedBest[i].topLeft
						hasTieBreak = true
						bestTieBreakSolidOverlaps = tiedBest[i].solid
					}
				}
				bestLabelPosition = bestTieBreakLabelPosition
				bestLabelTL = bestTieBreakTL
				hasBestLabel = hasTieBreak
				bestSolidOverlaps = bestTieBreakSolidOverlaps
			}
		}
		if err := checkCanceled(); err != nil {
			return err
		}
		if !node.IsInvisible {
			var bestFakeNode *layoutgraph.Node
			if hasBestLabel {
				tlCopy := bestLabelTL
				bestFakeNode = &layoutgraph.Node{
					Box: geo.Box{
						TopLeft: &tlCopy,
						Width:   node.Label.Width,
						Height:  node.Label.Height,
					},
					D2ID:  new(node.Label.Text),
					Graph: g,
				}
				bestFakeNode.SetShape(shape.SQUARE_TYPE)
			}
			placedFakeNodes = append(placedFakeNodes, bestFakeNode)
		}

		node.Label.Position = bestLabelPosition
	}

	// we want to find the best edge label position, avoiding overlapping with other nodes, edges, labels and shared edge segments
	// create fake nodes around shared segments to avoid having labels placed in these positions
	sharedSegments, err := findSharedSegmentsChecked(g.Edges, guard.step)
	if err != nil {
		return err
	}
	sharedSegmentFakeNodes := make([]*layoutgraph.Node, 0, len(sharedSegments))
	for i, seg := range sharedSegments {
		if err := checkCanceled(); err != nil {
			return err
		}
		tl := seg.Start.Copy()
		width := seg.End.X - seg.Start.X
		height := seg.End.Y - seg.Start.Y
		// generate a box around the shared segments
		// │  │  │
		// shared│
		// segment
		// │  │  │
		// │  │  │
		// │  │  │
		// │  │  │
		// └──┴──┘
		// |-----| fake box
		// |--| SharedSegmentClearance
		if seg.End.X == seg.Start.X {
			// vertical
			width = 2 * SharedSegmentClearance
			tl.X -= SharedSegmentClearance
		} else {
			// horizontal
			height = 2 * SharedSegmentClearance
			tl.Y -= SharedSegmentClearance
		}
		fakeSharedNode := &layoutgraph.Node{
			Box: geo.Box{
				TopLeft: tl,
				Width:   width,
				Height:  height,
			},
			D2ID:  new(fmt.Sprintf("fake_shared_segment_%d", i)),
			Graph: g,
		}
		fakeSharedNode.SetShape(shape.SQUARE_TYPE)
		sharedSegmentFakeNodes = append(sharedSegmentFakeNodes, fakeSharedNode)
	}

	sortedEdges := make([]*layoutgraph.Edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		if e.Label == nil || e.IsLoop() || e.Label.PositionFixed() {
			continue
		}
		sortedEdges = append(sortedEdges, e)
	}

	return placeMovableEdgeLabels(g, sortedEdges, placedFakeNodes, sharedSegmentFakeNodes, arrowheadNodes, guard, nil)
}

// PlaceNewEdges chooses label positions only for edges, preserving all
// existing label placements in graph as obstacles.
func PlaceNewEdges(ctx context.Context, graph *layoutgraph.Graph, edges []*layoutgraph.Edge) error {
	return placeNewEdges(ctx, graph, edges, maxLabelPlacementWorkUnits, nil)
}

// GridLabelDetour proposes a replacement if all positions for a movable
// caption obscure content. The callback leaves the original route untouched.
// wireOnly indicates a wire behind the text with no marker or cell hidden.
type GridLabelDetour func(e *layoutgraph.Edge, obstacles layoutgraph.Nodes, wireOnly bool) ([]*geo.Point, error)

// PlaceNewEdgesWithDetour can try one alternate route per obstructed
// grid caption. A failed request restores both placement and routes.
func PlaceNewEdgesWithDetour(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge, detour GridLabelDetour) error {
	return placeNewEdges(ctx, g, edges, maxLabelPlacementWorkUnits, detour)
}

func placeNewEdges(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge, workLimit int64, detour GridLabelDetour) (err error) {
	const location = "PlaceNewEdgeLabels"
	if err := layoutgraph.ValidatePositionedGraphSelection(ctx, location, g, edges); err != nil {
		return err
	}
	snapshot := captureLabelPlacement(g, edges)
	defer func() {
		if recovered := recover(); recovered != nil {
			snapshot.restore()
			panic(recovered)
		}
		if err != nil {
			snapshot.restore()
		}
	}()

	guard, err := newLabelPlacementWorkGuard(ctx, location, workLimit)
	if err != nil {
		return err
	}
	checkCanceled := guard.step

	var placedFakeNodes []*layoutgraph.Node

	newEdges := make(map[*layoutgraph.Edge]struct{})
	for _, e := range edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		newEdges[e] = struct{}{}
	}

	// Reserve existing and caller-fixed edge labels, plus all arrowhead labels.
	arrowheadNodes := make(map[*layoutgraph.Edge][2]*layoutgraph.Node)
	for _, e := range g.Edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		if label := e.SourceArrowheadLabel; label != nil {
			pal, err := positionedArrowheadLabel(e, false, guard)
			if err != nil {
				return err
			}
			fakeLabelNode := &layoutgraph.Node{
				Box:   pal.Box,
				D2ID:  new(label.Text),
				Graph: g,
			}
			fakeLabelNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
			pair := arrowheadNodes[e]
			pair[0] = fakeLabelNode
			arrowheadNodes[e] = pair
		}
		if label := e.TargetArrowheadLabel; label != nil {
			pal, err := positionedArrowheadLabel(e, true, guard)
			if err != nil {
				return err
			}
			fakeLabelNode := &layoutgraph.Node{
				Box:   pal.Box,
				D2ID:  new(label.Text),
				Graph: g,
			}
			fakeLabelNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
			pair := arrowheadNodes[e]
			pair[1] = fakeLabelNode
			arrowheadNodes[e] = pair
		}

		if e.Label == nil || e.IsLoop() {
			continue
		}
		if _, in := newEdges[e]; in && !e.Label.PositionFixed() {
			continue
		}

		topLeft, err := edgeLabelTopLeft(e, e.Label.Position, e.Label.Width, e.Label.Height, guard)
		if err != nil {
			return err
		}
		fakeLabelNode := &layoutgraph.Node{
			Box:   e.Label.CaptionBox(topLeft),
			D2ID:  new(e.Label.Text),
			Graph: g,
		}
		fakeLabelNode.SetShape(shape.SQUARE_TYPE)
		placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
	}

	for _, e := range g.Edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		if e.IsLoop() && e.Label != nil {
			topLeft, err := edgeLabelTopLeft(e, e.Label.Position, e.Label.Width, e.Label.Height, guard)
			if err != nil {
				return err
			}
			fakeLabelNode := &layoutgraph.Node{
				Box:   e.Label.CaptionBox(topLeft),
				D2ID:  new(e.Label.Text),
				Graph: g,
			}
			fakeLabelNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeLabelNode)
		}
	}

	// reposition node labels if label is on the same side as a used port or if there is an edge that passes nearby
	for _, node := range g.Nodes {
		if err := checkCanceled(); err != nil {
			return err
		}
		if node.IsInvisible {
			continue
		}
		if node.Icon != nil && !node.IsImage() {
			iconSize := node.IconSize(node.Icon.Position)
			fakeIconNode := &layoutgraph.Node{
				Box: geo.Box{
					TopLeft: node.IconTopLeft(node.Icon.Position, iconSize, iconSize),
					Width:   iconSize,
					Height:  iconSize,
				},
				Graph: g,
			}
			fakeIconNode.SetShape(shape.SQUARE_TYPE)
			placedFakeNodes = append(placedFakeNodes, fakeIconNode)
		}

		if node.Label != nil {
			placedFakeNodes = append(placedFakeNodes, nodeCaptionObstacle(g, node))
		}
	}

	// we want to find the best edge label position, avoiding overlapping with other nodes, edges, labels and shared edge segments
	// create fake nodes around shared segments to avoid having labels placed in these positions
	sharedSegments, err := findSharedSegmentsChecked(g.Edges, guard.step)
	if err != nil {
		return err
	}
	sharedSegmentFakeNodes := make([]*layoutgraph.Node, 0, len(sharedSegments))
	for i, seg := range sharedSegments {
		if err := checkCanceled(); err != nil {
			return err
		}
		tl := seg.Start.Copy()
		width := seg.End.X - seg.Start.X
		height := seg.End.Y - seg.Start.Y
		// generate a box around the shared segments
		// │  │  │
		// shared│
		// segment
		// │  │  │
		// │  │  │
		// │  │  │
		// │  │  │
		// └──┴──┘
		// |-----| fake box
		// |--| SharedSegmentClearance
		if seg.End.X == seg.Start.X {
			// vertical
			width = 2 * SharedSegmentClearance
			tl.X -= SharedSegmentClearance
		} else {
			// horizontal
			height = 2 * SharedSegmentClearance
			tl.Y -= SharedSegmentClearance
		}
		fakeSharedNode := &layoutgraph.Node{
			Box: geo.Box{
				TopLeft: tl,
				Width:   width,
				Height:  height,
			},
			D2ID:  new(fmt.Sprintf("fake_shared_segment_%d", i)),
			Graph: g,
		}
		fakeSharedNode.SetShape(shape.SQUARE_TYPE)
		sharedSegmentFakeNodes = append(sharedSegmentFakeNodes, fakeSharedNode)
	}

	sortedEdges := make([]*layoutgraph.Edge, 0, len(edges))
	for _, e := range edges {
		if err := checkCanceled(); err != nil {
			return err
		}
		if e.Label == nil || e.IsLoop() || e.Label.PositionFixed() {
			continue
		}
		sortedEdges = append(sortedEdges, e)
	}

	return placeMovableEdgeLabels(g, sortedEdges, placedFakeNodes, sharedSegmentFakeNodes, arrowheadNodes, guard, detour)
}

// The route midpoint often falls inside one panel. For direct links
// and short orthogonal detours, try the center of the widest gap crossed
// by a straight segment. Measure from the source along the whole route.
// A single diagonal has the same fraction on either projected axis.
func gridGapFraction(edge *layoutgraph.Edge, fromCell, toCell *layoutgraph.Node) float64 {
	if fromCell == nil || toCell == nil || fromCell.Container != toCell.Container ||
		fromCell == edge.From && toCell == edge.To || edge.LabelPercentage != 0 || edge.IsCurve || len(edge.Points) > 6 {
		return 0
	}
	var length, widest, at float64
	gap := func(start, end, lo, hi, extent float64) {
		if hi-lo <= widest || hi-lo < extent+2*label.PADDING || min(start, end) > lo || max(start, end) < hi {
			return
		}
		widest = hi - lo
		at = length + math.Abs((lo+hi)/2-start)
	}
	for i := 1; i < len(edge.Points); i++ {
		a, b := edge.Points[i-1], edge.Points[i]
		first, last := fromCell, toCell
		switch {
		case a.Y == b.Y || len(edge.Points) == 2 && math.Abs(a.X-b.X) > math.Abs(a.Y-b.Y):
			if a.X > b.X {
				first, last = last, first
			}
			gap(a.X, b.X, first.TopLeft.X+first.Width, last.TopLeft.X, edge.Label.Width)
			length += math.Abs(a.X - b.X)
		case a.X == b.X || len(edge.Points) == 2:
			if a.Y > b.Y {
				first, last = last, first
			}
			gap(a.Y, b.Y, first.TopLeft.Y+first.Height, last.TopLeft.Y, edge.Label.Height)
			length += math.Abs(a.Y - b.Y)
		default:
			return 0
		}
	}
	if widest == 0 {
		return 0
	}
	return at / length
}

func findBestEdgeLabelPosition(edge *layoutgraph.Edge, g *layoutgraph.Graph, placedFakeNodes, sharedSegmentFakeNodes []*layoutgraph.Node, arrowheadNodes map[*layoutgraph.Edge][2]*layoutgraph.Node, alternatives *edgeLabelAlternatives, grid *gridLabelIndex, guard *labelPlacementWorkGuard) (edgeLabelPlacement, error) {
	positions := make([]label.Position, 0, len(edgeLabelPreferenceOrder)+3)
	if edge.Label.Position.IsUnlocked() {
		// prefer the unlocked positions before trying other positions
		if edge.Label.Position == label.UnlockedMiddle {
			positions = append(positions, label.UnlockedMiddle)
			positions = append(positions, label.UnlockedTop)
			positions = append(positions, label.UnlockedBottom)
		} else {
			positions = append(positions, edge.Label.Position)
			positions = append(positions, edge.Label.Position.Mirrored())
			positions = append(positions, label.UnlockedMiddle)
		}
		positions = append(positions, edgeLabelPreferenceOrder...)
	} else if edge.IsClusterEdge() {
		pathShared, err := isClusterPathSharedPlacement(edge, guard)
		if err != nil {
			return edgeLabelPlacement{}, err
		}
		if !pathShared {
			positions = append(positions, edgeLabelPreferenceOrder...)
			positions = append(positions, label.UnlockedTop)
			positions = append(positions, label.UnlockedBottom)
			positions = append(positions, label.UnlockedMiddle)
		} else {
			// Give preference for symmetrical placements for clustered nodes
			// .         label     ┌──────────┐
			// .        ┌──────────┤          │
			// .        │          │          │
			// .        │          └──────────┘
			// . ───────┤
			// .        │          ┌──────────┐
			// .        │          │          │
			// .        └──────────┤          │
			// .          label    └──────────┘
			if edge.From.Cluster != nil {
				orientation, clusterIndex, err := clusterLabelPlacementOrientation(edge.To, edge.From, edge.From.Cluster, guard)
				if err != nil {
					return edgeLabelPlacement{}, err
				}
				switch orientation {
				case geo.Right, geo.Top:
					if float64(clusterIndex) < float64(len(edge.From.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedTop)
					} else if float64(clusterIndex) > float64(len(edge.From.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedBottom)
					}
				case geo.Left, geo.Bottom:
					if float64(clusterIndex) < float64(len(edge.From.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedBottom)
					} else if float64(clusterIndex) > float64(len(edge.From.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedTop)
					}
				}
			} else {
				orientation, clusterIndex, err := clusterLabelPlacementOrientation(edge.From, edge.To, edge.To.Cluster, guard)
				if err != nil {
					return edgeLabelPlacement{}, err
				}
				switch orientation {
				case geo.Left, geo.Bottom:
					if float64(clusterIndex) < float64(len(edge.To.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedTop)
					} else if float64(clusterIndex) > float64(len(edge.To.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedBottom)
					}
				case geo.Right, geo.Top:
					if float64(clusterIndex) < float64(len(edge.To.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedBottom)
					} else if float64(clusterIndex) > float64(len(edge.To.Cluster.Nodes)-1)/2. {
						positions = append(positions, label.UnlockedTop)
					}
				}
			}
			positions = append(positions, label.UnlockedMiddle)
			positions = append(positions, edgeLabelPreferenceOrder...)
		}
	} else {
		positions = append(positions, edgeLabelPreferenceOrder...)
		positions = append(positions, label.UnlockedTop)
		positions = append(positions, label.UnlockedBottom)
		positions = append(positions, label.UnlockedMiddle)
	}

	// On a large grid each endpoint's ancestry would otherwise be walked
	// once per node per caption. Small diagrams can avoid the maps.
	var fromPath, toPath map[*layoutgraph.Node]bool
	if len(g.Nodes) >= layoutgraph.MinIndexedGridNodes && (edge.From.GridCell || edge.To.GridCell) {
		var err error
		fromPath, err = labelPlacementPath(edge.From, guard)
		if err != nil {
			return edgeLabelPlacement{}, err
		}
		toPath, err = labelPlacementPath(edge.To, guard)
		if err != nil {
			return edgeLabelPlacement{}, err
		}
	}
	hasArrowheadLabels := edge.SourceArrowheadLabel != nil || edge.TargetArrowheadLabel != nil
	indexed := grid != nil && fromPath != nil && !hasArrowheadLabels && len(edge.Points) > 1
	var window layoutgraph.RouteBounds
	all := edgeLabelObstacles{nodes: g.Nodes, edges: g.Edges, labels: placedFakeNodes}
	if indexed {
		// Filter before partitioning nodes by ancestry. Require every ancestor
		// to survive, including group vessels with independent bounds.
		var err error
		window, all, err = all.nearRoute(edge, grid, guard)
		if err != nil {
			return edgeLabelPlacement{}, err
		}
		for _, path := range []map[*layoutgraph.Node]bool{fromPath, toPath} {
			if err := guard.add(int64(len(path))); err != nil {
				return edgeLabelPlacement{}, err
			}
			for n := range path {
				if !window.Intersects(n.Box) {
					return edgeLabelPlacement{}, errOutsideGridWindow
				}
			}
		}
	} else if err := all.excludeOwner(edge, guard); err != nil {
		return edgeLabelPlacement{}, err
	}
	var fromCell, toCell *layoutgraph.Node
	var ancestors, nonAncestors layoutgraph.Nodes
	for _, n := range all.nodes {
		if err := guard.step(); err != nil {
			return edgeLabelPlacement{}, err
		}
		fromDescendant, toDescendant := fromPath[n], toPath[n]
		if fromPath == nil {
			var err error
			fromDescendant, err = isLabelPlacementDescendantOf(edge.From, n, guard)
			if err != nil {
				return edgeLabelPlacement{}, err
			}
			toDescendant, err = isLabelPlacementDescendantOf(edge.To, n, guard)
			if err != nil {
				return edgeLabelPlacement{}, err
			}
		}
		if n != edge.From && n != edge.To && n.IsInvisible {
			continue
		}
		// For nested links keep the outermost distinct cell at each end.
		// Only their common gap is available for a caption.
		if n.GridCell && fromDescendant != toDescendant {
			cell := &fromCell
			if toDescendant {
				cell = &toCell
			}
			if *cell == nil || n.Area() > (*cell).Area() {
				*cell = n
			}
		}
		// An endpoint that contains the other endpoint encloses the whole route,
		// so its label belongs inside it like inside any other ancestor.
		if (n != edge.From && fromDescendant) || (n != edge.To && toDescendant) {
			ancestors = append(ancestors, n)
		} else {
			nonAncestors = append(nonAncestors, n)
		}
	}

	all.nodes = nonAncestors
	var ahNonAncestors layoutgraph.Nodes
	if hasArrowheadLabels {
		var ownAH [2]*layoutgraph.Node
		if arrowheadNodes != nil {
			ownAH = arrowheadNodes[edge]
		}
		if ownAH[0] != nil || ownAH[1] != nil {
			all.labels = make([]*layoutgraph.Node, 0, len(placedFakeNodes))
			for _, obs := range placedFakeNodes {
				if err := guard.step(); err != nil {
					return edgeLabelPlacement{}, err
				}
				if obs == ownAH[0] || obs == ownAH[1] {
					continue
				}
				all.labels = append(all.labels, obs)
			}
		}
		// Arrowhead labels intentionally dock beside edge.From / edge.To, so
		// exclude those two endpoints when checking arrowhead-vs-node collisions.
		ahNonAncestors = make(layoutgraph.Nodes, 0, len(nonAncestors))
		for _, n := range nonAncestors {
			if err := guard.step(); err != nil {
				return edgeLabelPlacement{}, err
			}
			if n == edge.From || n == edge.To {
				continue
			}
			ahNonAncestors = append(ahNonAncestors, n)
		}
	}

	var near edgeLabelObstacles
	local := !indexed && len(g.Nodes) >= layoutgraph.MinIndexedGridNodes && (fromCell != nil || toCell != nil) && !hasArrowheadLabels && len(edge.Points) > 1
	if local {
		var err error
		window, near, err = all.nearRoute(edge, nil, guard)
		if err != nil {
			return edgeLabelPlacement{}, err
		}
	}

	// The mask for the entire icon-caption box can also hide a marker
	// when the wire turns immediately before a node.
	var markers [2]*geo.Box
	if edge.Label.StaticIcon.Left > 0 && len(edge.Points) >= 2 {
		markers[0] = labelgeom.MarkerBounds(edge.SourcePort(), edge.Label.StaticIcon.MarkerRadii[0])
		markers[1] = labelgeom.MarkerBounds(edge.TargetPort(), edge.Label.StaticIcon.MarkerRadii[1])
	}
	best := edgeLabelPlacement{conflicts: math.MaxInt, score: math.Inf(1)}

	var candNode layoutgraph.Node
	candNode.Graph = g
	candNode.SetShape(shape.SQUARE_TYPE)
	var candAHStorage [2]layoutgraph.Node
	if hasArrowheadLabels {
		candAHStorage[0].Graph = g
		candAHStorage[0].SetShape(shape.SQUARE_TYPE)
		candAHStorage[1].Graph = g
		candAHStorage[1].SetShape(shape.SQUARE_TYPE)
	}
	cloneSquareNode := func(src *layoutgraph.Node, text string) *layoutgraph.Node {
		tlCopy := *src.Box.TopLeft
		n := &layoutgraph.Node{
			Box: geo.Box{
				TopLeft: &tlCopy,
				Width:   src.Box.Width,
				Height:  src.Box.Height,
			},
			D2ID:  new(text),
			Graph: g,
		}
		n.SetShape(shape.SQUARE_TYPE)
		return n
	}

	checkPosition := func(labelPosition label.Position) error {
		if err := guard.step(); err != nil {
			return err
		}
		topLeft, err := edgeLabelTopLeft(edge, labelPosition, edge.Label.Width, edge.Label.Height, guard)
		if err != nil {
			return err
		}
		paint := edge.Label.CaptionBox(topLeft)
		candNode.Box = paint
		fakeLabelNode := &candNode

		if indexed && !window.Contains(candNode.Box, label.PADDING) {
			return errOutsideGridWindow
		}
		obstacles := &all
		if local && window.Contains(candNode.Box, label.PADDING) {
			obstacles = &near
		}
		baseEdges := obstacles.edges
		if labelPosition.IsOnEdge() {
			baseEdges = obstacles.otherEdges
		}

		// it only counts as overlapping an ancestor if it is partially overlapping
		ancestorOverlaps, err := nodeOverlapArea(fakeLabelNode, ancestors, label.PADDING, true, guard)
		if err != nil {
			return err
		}
		nodeOverlaps, err := nodeOverlapArea(fakeLabelNode, obstacles.nodes, label.PADDING, false, guard)
		if err != nil {
			return err
		}
		// The paint must clear cells and other labels. A wire can run
		// through its outer margin without obscuring the actual text.
		candNode.Box = geo.Box{TopLeft: topLeft, Width: edge.Label.Width, Height: edge.Label.Height}
		edgeStats, err := edgeLabelEdgeOverlaps(fakeLabelNode, edge, baseEdges, label.PADDING, guard)
		candNode.Box = paint
		if err != nil {
			return err
		}
		edgeOverlaps := edgeStats.paddingOverlaps + int(math.Ceil(float64(edgeStats.exactOverlaps)*0.5))
		edgeExactConflicts := edgeStats.exactConflicts
		for _, marker := range markers {
			if marker != nil && marker.Overlaps(fakeLabelNode.Box) {
				edgeExactConflicts++
			}
		}
		overlaps, blocker, err := edgeLabelObstacleOverlaps(fakeLabelNode, obstacles.labels, guard)
		if err != nil {
			return err
		}

		var candAH [2]*layoutgraph.Node
		ahExactConflicts := 0
		ahExtraScore := 0.0
		if hasArrowheadLabels {
			// EndpointLabelLane depends on the edge's main caption placement;
			// co-evaluate the resulting rendered arrowhead box(es) so choosing
			// a caption side never flips an arrowhead onto an adjacent wire or box.
			prevPos := edge.Label.Position
			edge.Label.Position = labelPosition
			if edge.SourceArrowheadLabel != nil {
				pal, ahErr := positionedArrowheadLabel(edge, false, guard)
				if ahErr != nil {
					edge.Label.Position = prevPos
					return ahErr
				}
				candAHStorage[0].Box = pal.Box
				candAH[0] = &candAHStorage[0]
			}
			if edge.TargetArrowheadLabel != nil {
				pal, ahErr := positionedArrowheadLabel(edge, true, guard)
				if ahErr != nil {
					edge.Label.Position = prevPos
					return ahErr
				}
				candAHStorage[1].Box = pal.Box
				candAH[1] = &candAHStorage[1]
			}
			edge.Label.Position = prevPos

			for _, ahNode := range candAH {
				if ahNode == nil {
					continue
				}
				if fakeLabelNode.LabelBoxesOverlap(ahNode, label.PADDING) {
					ahExtraScore += 1
					if fakeLabelNode.DoesOverlapExact(ahNode) {
						ahExactConflicts++
						ahExtraScore += 11
					}
				}
				ahAnc, err := nodeOverlapArea(ahNode, ancestors, label.PADDING, true, guard)
				if err != nil {
					return err
				}
				ahNodes, err := nodeOverlapArea(ahNode, ahNonAncestors, label.PADDING, false, guard)
				if err != nil {
					return err
				}
				ahEdgeStats, err := edgeLabelEdgeOverlaps(ahNode, edge, all.otherEdges, label.PADDING, guard)
				if err != nil {
					return err
				}
				ahObs, _, err := edgeLabelObstacleOverlaps(ahNode, all.labels, guard)
				if err != nil {
					return err
				}
				ahEdgeOverlaps := ahEdgeStats.paddingOverlaps + int(math.Ceil(float64(ahEdgeStats.exactOverlaps)*0.5))
				ahAlmostLabels := ahObs.count + int(math.Ceil(float64(ahObs.exact)*0.5))
				ahExtraScore += ScoreEdgeLabelOverlaps(
					ahNode.Area(),
					ahAnc.area+ahNodes.area,
					ahAnc.count+ahNodes.count,
					ahEdgeOverlaps,
					ahAlmostLabels,
					ahObs.exact,
					0,
				)
				ahExactConflicts += ahAnc.exact + ahNodes.exact + ahEdgeStats.exactConflicts + ahObs.exact
			}
			if candAH[0] != nil && candAH[1] != nil && candAH[0].LabelBoxesOverlap(candAH[1], label.PADDING) {
				ahExtraScore += 1
				if candAH[0].DoesOverlapExact(candAH[1]) {
					ahExactConflicts++
					ahExtraScore += 10
				}
			}
		}

		almostLabelOverlaps := overlaps.count + int(math.Ceil(float64(overlaps.exact)*0.5))
		sharedSegmentOverlap, err := nodeOverlapCount(fakeLabelNode, sharedSegmentFakeNodes, label.PADDING, guard)
		if err != nil {
			return err
		}
		score := ScoreEdgeLabelOverlaps(
			fakeLabelNode.Area(),
			ancestorOverlaps.area+nodeOverlaps.area,
			ancestorOverlaps.count+nodeOverlaps.count,
			edgeOverlaps,
			almostLabelOverlaps,
			overlaps.exact,
			sharedSegmentOverlap,
		) + ahExtraScore

		conflicts := ancestorOverlaps.exact + nodeOverlaps.exact + overlaps.exact + edgeExactConflicts + ahExactConflicts
		// Prefer a wire behind text to an unreadable arrow. Solid cells
		// and other captions take priority over every softer conflict.
		markerHit := 0
		if edge.From.GridCell && edge.To.GridCell {
			if err := guard.add(int64(len(obstacles.markers))); err != nil {
				return err
			}
			for _, b := range obstacles.markers {
				if b.Intersects(paint) {
					markerHit = gridMarkerConflict
					break
				}
			}
			solid := nodeOverlaps.exact - nodeOverlaps.frames
			conflicts = gridContentConflict*(solid+overlaps.exact+ahExactConflicts) +
				gridFrameConflict*min(1, nodeOverlaps.frames) + gridAncestorConflict*min(1, ancestorOverlaps.exact) +
				markerHit + min(gridWireConflict, edgeExactConflicts)
			// A fractional translation can round touching captions
			// onto the same pixel. Favor a gap between close alternatives.
			if overlaps.touches {
				score += 0.25
			}
			// Prefer a full pixel at the border, then space for the
			// stroke. Neither can outweigh an actual intersection.
			if nodeOverlaps.touches {
				score += 30
			}
			if edgeStats.brushesText {
				score += 20
			}
		}
		beatsBest := conflicts < best.conflicts || (conflicts == best.conflicts && score < best.score)
		// A grid wire can run behind the caption as a last resort.
		// Never allow this exception for a marker or fixed content.
		wantAlt := alternatives != nil && markerHit == 0 && ancestorOverlaps.exact+nodeOverlaps.exact+ahExactConflicts == 0 &&
			overlaps.exact == alternatives.conflicts && (edgeExactConflicts == 0 ||
			edge.From.GridCell && edge.To.GridCell && edgeExactConflicts == edgeStats.exactConflicts)
		if beatsBest || wantAlt {
			var ahCopies [2]*layoutgraph.Node
			if candAH[0] != nil {
				ahCopies[0] = cloneSquareNode(candAH[0], edge.SourceArrowheadLabel.Text)
			}
			if candAH[1] != nil {
				ahCopies[1] = cloneSquareNode(candAH[1], edge.TargetArrowheadLabel.Text)
			}
			candidate := edgeLabelPlacement{
				edgeLabelLocation: edgeLabelLocation{labelPosition, edge.LabelPercentage},
				box:               cloneSquareNode(fakeLabelNode, edge.Label.Text),
				ahBoxes:           ahCopies,
				score:             score,
				conflicts:         conflicts,
			}
			// Shape, edge, and text intersections obscure content. Use the ordinary routing
			// and clearance penalties to choose between equally clear positions.
			if beatsBest {
				best = candidate
			}
			if wantAlt {
				candidate.blocker = blocker
				// For a pair, compare the conflicts that would remain
				// after moving its one permitted blocker out of the way.
				candidate.conflicts = min(1, edgeExactConflicts)
				alternatives.choices = append(alternatives.choices, candidate)
			}
		}
		return nil
	}

	if pos, at, err := parallelCaption(edge, guard); err != nil {
		return edgeLabelPlacement{}, err
	} else if pos != label.Unset {
		prev := edge.LabelPercentage
		edge.LabelPercentage = at
		err := checkPosition(pos)
		edge.LabelPercentage = prev
		if err != nil {
			return edgeLabelPlacement{}, err
		}
	}
	if fraction := gridGapFraction(edge, fromCell, toCell); fraction > 0 && fraction < 1 && fraction != .5 {
		edge.LabelPercentage = fraction
		for _, pos := range []label.Position{label.UnlockedTop, label.UnlockedBottom, label.UnlockedMiddle} {
			if err := checkPosition(pos); err != nil {
				edge.LabelPercentage = 0
				return edgeLabelPlacement{}, err
			}
			if alternatives == nil && best.conflicts == 0 && best.score == 0 {
				break
			}
		}
		edge.LabelPercentage = 0
	}

	// On a horizontal wire the renderer anchors the text, not the combined
	// caption. Try the fraction that centers the icon and text together.
	if left := edge.Label.StaticIcon.Left; left > 0 && len(edge.Points) == 2 && edge.Points[0].Y == edge.Points[1].Y {
		dx := edge.Points[1].X - edge.Points[0].X
		if math.Abs(dx) >= edge.Label.Width+2*label.PADDING {
			prev := edge.LabelPercentage
			edge.LabelPercentage = .5 + float64(left)/(2*dx)
			err := checkPosition(label.UnlockedMiddle)
			edge.LabelPercentage = prev
			if err != nil {
				return edgeLabelPlacement{}, err
			}
		}
	}

	routeLength := 0.0
	routeLengthCalculated := false
	// pick the label position based on how many nodes, edges and already placed labels overlap
	for _, labelPosition := range positions {
		if err := guard.step(); err != nil {
			return edgeLabelPlacement{}, err
		}
		if alternatives == nil && best.score == 0 && best.conflicts == 0 {
			break
		}
		if labelPosition.IsUnlocked() {
			if edge.LabelPercentage != 0 {
				// if label percentage was set on the edge during layout, use it
				if err := checkPosition(labelPosition); err != nil {
					return edgeLabelPlacement{}, err
				}
			} else {
				if !routeLengthCalculated {
					var err error
					routeLength, err = routeLengthPlacement(edge, guard)
					if err != nil {
						return edgeLabelPlacement{}, err
					}
					routeLengthCalculated = true
				}
				r := labelPercentageSearchRange(edge, routeLength)
				for i := r.start; i < r.end; i += layoutgraph.LabelSearchInterval {
					if err := guard.step(); err != nil {
						return edgeLabelPlacement{}, err
					}
					edge.LabelPercentage = i
					if err := checkPosition(labelPosition); err != nil {
						return edgeLabelPlacement{}, err
					}
					if alternatives == nil && best.score == 0 && best.conflicts == 0 {
						break
					}
				}
				edge.LabelPercentage = 0
			}
		} else {
			if err := checkPosition(labelPosition); err != nil {
				return edgeLabelPlacement{}, err
			}
		}
	}

	return best, guard.check()
}

func labelPercentageSearchRange(edge *layoutgraph.Edge, length float64) searchRange {
	halfHeight := edge.Label.Height / 2.
	halfWidth := edge.Label.Width / 2.
	if edge.From.Cluster != nil {
		// if the edge is coming from a cluster node
		// use only the first segment extension to find the placement
		// .          range.end    range.start
		// .               ├──────────┤
		// .                          ┌──────────┐
		// .               ┌──────────┤          │
		// .               │          │          │
		// . ┌─────┐       │          └──────────┘
		// . │     ◄───────┤
		// . │     │       │          ┌──────────┐
		// . └─────┘       │          │          │
		// .               └──────────┤          │
		// .                          └──────────┘
		p1 := edge.Points[0]
		p2 := edge.Points[1]
		if p1.X == p2.X && math.Abs(p1.Y-p2.Y) > halfHeight {
			end := (math.Abs(p1.Y-p2.Y) - halfHeight) / length
			return searchRange{start: 0, end: math.Min(1, end)}
		} else if math.Abs(p1.X-p2.X) > halfWidth {
			end := (math.Abs(p1.X-p2.X) - halfWidth) / length
			return searchRange{start: 0, end: math.Min(1, end)}
		}
	} else if edge.To.Cluster != nil {
		// if the edge is going to a cluster node
		// use only the last segment extension to find the placement
		// .        range.start    range.end
		// .               ├──────────┤
		// .                          ┌──────────┐
		// .               ┌──────────►          │
		// .               │          │          │
		// . ┌─────┐       │          └──────────┘
		// . │     ├───────┤
		// . │     │       │          ┌──────────┐
		// . └─────┘       │          │          │
		// .               └──────────►          │
		// .                          └──────────┘
		p1 := edge.Points[len(edge.Points)-1]
		p2 := edge.Points[len(edge.Points)-2]
		if p1.X == p2.X && math.Abs(p1.Y-p2.Y) > halfHeight {
			start := (length - math.Abs(p1.Y-p2.Y) + halfHeight) / length
			return searchRange{start: math.Max(0, start), end: 1}
		} else if math.Abs(p1.X-p2.X) > halfWidth {
			start := (length - math.Abs(p1.X-p2.X) + halfWidth) / length
			return searchRange{start: math.Max(0, start), end: 1}
		}
	}
	return searchRange{start: 0, end: 1}
}

// findSharedSegmentsChecked finds the longest shared vertical/horizontal segments
// Below is an example for horizontal segments, but the same applies for vertical ones
// Note that the segments are shown in different rows to make it easier to understand (in reality, they must be on the same Y)
// Input segments:
// .                                         ───────────
// .      ───────                      ─────────
// . ──────       ────────  ──────   ─────
// . Result:
// .      ─                            ─────────
// just the small             shared segment among the 3 segments above
// shared segment
func findSharedSegmentsChecked(edges []*layoutgraph.Edge, checkCanceled func() error) ([]*geo.Segment, error) {
	if checkCanceled != nil {
		if err := checkCanceled(); err != nil {
			return nil, err
		}
	}
	verticalSegments := make(map[float64][]*geo.Segment)
	horizontalSegments := make(map[float64][]*geo.Segment)

	// group vertical/horizontal segments by Y/X
	for _, edge := range edges {
		if checkCanceled != nil {
			if err := checkCanceled(); err != nil {
				return nil, err
			}
		}
		for i := 0; i < len(edge.Points)-1; i++ {
			if checkCanceled != nil {
				if err := checkCanceled(); err != nil {
					return nil, err
				}
			}
			segment := geo.NewSegment(edge.Points[i].Copy(), edge.Points[i+1].Copy())
			if segment.Start.X == segment.End.X && segment.Start.Y == segment.End.Y {
				continue
			}
			if segment.Start.X == segment.End.X {
				if segment.End.Y < segment.Start.Y {
					// swap so segments are always top to bottom
					segment.End.Y, segment.Start.Y = segment.Start.Y, segment.End.Y
				}
				verticalSegments[segment.Start.X] = append(verticalSegments[segment.Start.X], segment)
			} else if segment.Start.Y == segment.End.Y {
				if segment.End.X < segment.Start.X {
					// swap so segments are always left to right
					segment.End.X, segment.Start.X = segment.Start.X, segment.End.X
				}
				horizontalSegments[segment.Start.Y] = append(horizontalSegments[segment.Start.Y], segment)
			}
		}
	}

	sharedSegments := make([]*geo.Segment, 0, max(len(verticalSegments), len(horizontalSegments)))
	addSharedSegments := func(segmentsByCoord map[float64][]*geo.Segment, isHorizontalSegment bool) error {
		coordinate := func(p *geo.Point) float64 {
			if isHorizontalSegment {
				return p.X
			}
			return p.Y
		}
		setCoordinate := func(p *geo.Point, v float64) {
			if isHorizontalSegment {
				p.X = v
			} else {
				p.Y = v
			}
		}

		for _, segments := range segmentsByCoord {
			if checkCanceled != nil {
				if err := checkCanceled(); err != nil {
					return err
				}
			}
			if len(segments) == 1 {
				continue
			}
			// Sort segments from starting positions (assumes segments are top to
			// bottom and left to right). The merge sort can stop between every
			// comparison; sort.Slice cannot propagate cancellation.
			if err := sortSharedSegmentGroup(segments, coordinate, checkCanceled); err != nil {
				return err
			}

			prev := segments[0]
			var shared *geo.Segment
			for i := 1; i < len(segments); i++ {
				if checkCanceled != nil {
					if err := checkCanceled(); err != nil {
						return err
					}
				}
				curr := segments[i]
				// segments overlap
				if coordinate(prev.End) > coordinate(curr.Start) {
					// A long trunk can contain disjoint shared intervals.
					// Keep its exclusive label corridor between them available.
					if shared != nil && coordinate(curr.Start) > coordinate(shared.End) {
						sharedSegments = append(sharedSegments, shared)
						shared = nil
					}
					if shared == nil {
						shared = geo.NewSegment(
							curr.Start.Copy(),
							curr.Start.Copy(),
						)
						// update the appropriate coordinate
						// curr  :   ─────────
						// prev  : ─────
						// shared:   ───
						setCoordinate(shared.End, math.Min(coordinate(prev.End), coordinate(curr.End)))
					} else {
						// extend the current ongoing overlap
						// shared before: ───
						// prev         : ─────────
						// curr         :         ───────────
						// shared now   : ─────────
						minOverlap := math.Min(coordinate(prev.End), coordinate(curr.End))
						setCoordinate(shared.End, math.Max(coordinate(shared.End), minOverlap))
					}
				} else if shared != nil {
					// there's no need to extend the segment, so close it
					sharedSegments = append(sharedSegments, shared)
					shared = nil
				}
				// keep prev as the longest segment
				if coordinate(curr.End) > coordinate(prev.End) {
					prev = curr
				}
			}
			if shared != nil {
				// just in case the last segment had an overlap
				sharedSegments = append(sharedSegments, shared)
			}
		}
		return nil
	}

	if err := addSharedSegments(verticalSegments, false); err != nil {
		return nil, err
	}
	if err := addSharedSegments(horizontalSegments, true); err != nil {
		return nil, err
	}

	return sharedSegments, nil
}

// ScoreEdgeLabelOverlaps evaluates the same painted area during placement and seed selection.
func ScoreEdgeLabelOverlaps(
	labelArea, nodeOverlapArea float64,
	nodeOverlapCount, edgeOverlapCount,
	almostLabelOverlapCount, labelOverlapCount, sharedSegmentOverlapCount int,
) float64 {
	score := 0.0
	if labelArea > 0 {
		score = nodeOverlapArea / labelArea * 2
	}
	// avoid as much as possible overlapping with other labels
	score += float64(labelOverlapCount) * 10
	score += float64(almostLabelOverlapCount)
	// overlapping with other edges is worse than placing the label on a shared segment
	score += float64(nodeOverlapCount) * 2
	score += float64(edgeOverlapCount) * 2
	score += float64(sharedSegmentOverlapCount)
	return score
}

// scoreNodeLabelOverlaps ranks a node-label candidate. A label-label overlap
// is deliberately twice as costly as a node or edge overlap.
func scoreNodeLabelOverlaps(nodeOverlapCount, edgeOverlapCount, labelOverlapCount int) float64 {
	return float64(nodeOverlapCount + edgeOverlapCount + 2*labelOverlapCount)
}

func isClusterPathSharedPlacement(e *layoutgraph.Edge, guard *labelPlacementWorkGuard) (bool, error) {
	return isClusterPathSharedChecked(e, guard.step)
}

// isClusterPathSharedChecked checks if a given cluster edge has a shared path with the other cluster edges.
func isClusterPathSharedChecked(e *layoutgraph.Edge, checkWork func() error) (bool, error) {
	if checkWork != nil {
		if err := checkWork(); err != nil {
			return false, err
		}
	}
	var clusterNodes []*layoutgraph.Node
	var adjacentNode *layoutgraph.Node
	fromCluster := false
	if e.From.Cluster != nil {
		clusterNodes = e.From.Cluster.Nodes
		adjacentNode = e.To
		fromCluster = true
	} else if e.To.Cluster != nil {
		clusterNodes = e.To.Cluster.Nodes
		adjacentNode = e.From
	} else {
		return false, nil
	}

	var p1, p2 *geo.Point
	if fromCluster {
		// if the edge is coming from a cluster, only the last segment can be shared
		p1 = e.Points[len(e.Points)-1]
		p2 = e.Points[len(e.Points)-2]
	} else {
		// if the edge is going to a cluster, only the first segment can be shared
		p1 = e.Points[0]
		p2 = e.Points[1]
	}
	for _, n := range clusterNodes {
		if checkWork != nil {
			if err := checkWork(); err != nil {
				return false, err
			}
		}
		for _, ce := range n.Edges {
			if checkWork != nil {
				if err := checkWork(); err != nil {
					return false, err
				}
			}
			if ce == e {
				continue
			}
			if n.Adjacent(ce) != adjacentNode {
				// only checks edges to the same connected node
				continue
			}
			var op1, op2 *geo.Point
			if fromCluster {
				op1 = ce.Points[len(ce.Points)-1]
				op2 = ce.Points[len(ce.Points)-2]
			} else {
				op1 = ce.Points[0]
				op2 = ce.Points[1]
			}
			if p1.X == p2.X && op1.X == op2.X && p1.X == op1.X {
				// both vertical and at same X
				if math.Max(p1.Y, p2.Y) >= math.Min(op1.Y, op2.Y) &&
					math.Max(op1.Y, op2.Y) >= math.Min(p1.Y, p2.Y) {
					// The closed intervals overlap.
					return true, nil
				}
			} else if p1.Y == p2.Y && op1.Y == op2.Y && p1.Y == op1.Y {
				// both horizontal and at same Y
				if math.Max(p1.X, p2.X) >= math.Min(op1.X, op2.X) &&
					math.Max(op1.X, op2.X) >= math.Min(p1.X, p2.X) {
					// The closed intervals overlap.
					return true, nil
				}
			}
		}
	}

	return false, nil
}

func nodeCaptionObstacle(g *layoutgraph.Graph, node *layoutgraph.Node) *layoutgraph.Node {
	l := node.Label
	obstacle := &layoutgraph.Node{
		Graph: g,
		Box:   geo.Box{TopLeft: node.LabelTopLeft(l.Position, l.Width, l.Height), Width: l.Width, Height: l.Height},
		D2ID:  new(l.Text),
	}
	obstacle.SetShape(shape.SQUARE_TYPE)
	return obstacle
}
