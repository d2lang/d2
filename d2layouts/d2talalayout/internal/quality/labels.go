package quality

import (
	"fmt"
	"math"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

func scoreExistingLabelPlacements(g *layoutgraph.Graph, guard *limits.WorkGuard) (float64, error) {
	if err := guard.Step(); err != nil {
		return 0, err
	}

	var placedBoxes []geo.Box
	exactPenalty := 0.0
	paddingScore := 0.0

	visibleEdges := make([]*layoutgraph.Edge, 0, len(g.Edges))
	for _, edge := range g.Edges {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if edge.IsInvisible {
			continue
		}
		visibleEdges = append(visibleEdges, edge)
	}

	scoreFixedEdgeCaption := func(edge *layoutgraph.Edge, box geo.Box) (float64, error) {
		if box.TopLeft == nil || box.Width <= 0 || box.Height <= 0 {
			return 0, nil
		}
		exactNodes := 0
		for _, node := range g.Nodes {
			if node.IsInvisible || node.TopLeft == nil {
				continue
			}
			if !boxesOverlapWithPadding(box, node.Box, 0) {
				continue
			}
			isAncestor := false
			if node != edge.From && node != edge.To {
				fromDesc, err := evaluationIsDescendantOf(edge.From, node, guard)
				if err != nil {
					return 0, err
				}
				if fromDesc {
					isAncestor = true
				} else if edge.To != edge.From {
					toDesc, err := evaluationIsDescendantOf(edge.To, node, guard)
					if err != nil {
						return 0, err
					}
					isAncestor = toDesc
				}
			}
			if isAncestor && boxCovers(node.Box, box) {
				continue
			}
			exactNodes++
		}
		exactEdges := 0
		for _, other := range visibleEdges {
			if other == edge || other.IsCurve {
				continue
			}
			for j := 1; j < len(other.Points); j++ {
				if segmentEntersBox(box, other.Points[j-1], other.Points[j]) {
					exactEdges++
					break
				}
			}
		}
		labelOverlaps := 0
		for _, prev := range placedBoxes {
			if boxesOverlapWithPadding(box, prev, 0) {
				labelOverlaps++
			}
		}
		return scoreExactLabelOverlaps(exactNodes, exactEdges, labelOverlaps), nil
	}

	// Arrowhead labels and loop labels reserve space before ordinary node and
	// edge labels are scored, and also pay exact collision penalties when they
	// overlap nodes, crossing wires, or other captions.
	for _, edge := range visibleEdges {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if edge.SourceArrowheadLabel != nil {
			if err := chargeEvaluationWork(guard, len(edge.Points)); err != nil {
				return 0, err
			}
			if pal := labeling.PositionArrowheadLabel(edge, false, edge.Points); pal != nil && pal.Box.TopLeft != nil {
				p, err := scoreFixedEdgeCaption(edge, pal.Box)
				if err != nil {
					return 0, err
				}
				exactPenalty += p
				placedBoxes = append(placedBoxes, pal.Box)
			}
		}
		if edge.TargetArrowheadLabel != nil {
			if err := chargeEvaluationWork(guard, len(edge.Points)); err != nil {
				return 0, err
			}
			if pal := labeling.PositionArrowheadLabel(edge, true, edge.Points); pal != nil && pal.Box.TopLeft != nil {
				p, err := scoreFixedEdgeCaption(edge, pal.Box)
				if err != nil {
					return 0, err
				}
				exactPenalty += p
				placedBoxes = append(placedBoxes, pal.Box)
			}
		}
	}

	for _, edge := range visibleEdges {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if edge.IsLoop() && edge.Label != nil && edge.Label.Position != label.Unset && len(edge.Points) >= 2 {
			if err := chargeEvaluationWork(guard, len(edge.Points)); err != nil {
				return 0, err
			}
			if box := labelBox(edge); box.TopLeft != nil {
				p, err := scoreFixedEdgeCaption(edge, box)
				if err != nil {
					return 0, err
				}
				exactPenalty += p
				placedBoxes = append(placedBoxes, box)
			}
		}
	}

	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if node.IsInvisible {
			continue
		}
		hasIcon := node.Icon != nil && !node.IsImage() && node.Icon.Position != label.Unset
		hasLabel := node.Label != nil && node.Label.Position != label.Unset
		if !hasIcon && !hasLabel {
			continue
		}

		var siblingsAndChildren []*layoutgraph.Node
		for _, sibling := range g.Containers[node.Container] {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if sibling != node && !sibling.IsInvisible {
				siblingsAndChildren = append(siblingsAndChildren, sibling)
			}
		}
		if node.IsContainer() {
			for _, child := range g.Containers[node] {
				if err := guard.Step(); err != nil {
					return 0, err
				}
				if !child.IsInvisible {
					siblingsAndChildren = append(siblingsAndChildren, child)
				}
			}
		}

		var ancestors []*layoutgraph.Node
		var parentAncestors []*layoutgraph.Node
		for current, depth := node, 0; current != nil; current, depth = current.EffectiveContainer(), depth+1 {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if depth >= layoutgraph.MaxTopologyDepth {
				return 0, fmt.Errorf("TALA Evaluate container depth exceeds limit %d", layoutgraph.MaxTopologyDepth)
			}
			if !current.IsInvisible {
				ancestors = append(ancestors, current)
				if current != node {
					parentAncestors = append(parentAncestors, current)
				}
			}
		}

		if hasIcon {
			iconSize := node.IconSize(node.Icon.Position)
			iconBox := geo.Box{
				TopLeft: node.IconTopLeft(node.Icon.Position, iconSize, iconSize),
				Width:   iconSize,
				Height:  iconSize,
			}
			if iconBox.TopLeft != nil {
				siblingOverlaps, err := nodeOverlapCount(iconBox, siblingsAndChildren, 0, guard)
				if err != nil {
					return 0, err
				}
				// Border icons intentionally straddle node's own border; other
				// icon positions are checked against node as well as ancestors.
				iconAncestors := ancestors
				if node.Icon.Position.IsBorder() {
					iconAncestors = parentAncestors
				}
				ancestorOverlaps, err := partialNodeOverlapCount(iconBox, iconAncestors, 0, guard)
				if err != nil {
					return 0, err
				}
				edgeOverlaps, err := edgeInteriorOverlapCount(iconBox, visibleEdges, guard)
				if err != nil {
					return 0, err
				}
				labelOverlaps, err := boxOverlapCount(iconBox, placedBoxes, 0, guard)
				if err != nil {
					return 0, err
				}
				exactPenalty += scoreExactLabelOverlaps(siblingOverlaps+ancestorOverlaps, edgeOverlaps, labelOverlaps)
				placedBoxes = append(placedBoxes, iconBox)
			}
		}

		if !hasLabel || node.Label.Position == label.Unset {
			continue
		}
		nodeLabelBox := geo.Box{
			TopLeft: node.LabelTopLeft(node.Label.Position, node.Label.Width, node.Label.Height),
			Width:   node.Label.Width,
			Height:  node.Label.Height,
		}
		if nodeLabelBox.TopLeft == nil {
			continue
		}

		labelAncestors := ancestors
		if node.Label.Position.IsBorder() {
			labelAncestors = parentAncestors
		}
		exactSiblings, err := nodeOverlapCount(nodeLabelBox, siblingsAndChildren, 0, guard)
		if err != nil {
			return 0, err
		}
		exactAncestors, err := partialNodeOverlapCount(nodeLabelBox, labelAncestors, 0, guard)
		if err != nil {
			return 0, err
		}
		exactEdges, err := edgeInteriorOverlapCount(nodeLabelBox, visibleEdges, guard)
		if err != nil {
			return 0, err
		}
		exactLabels, err := boxOverlapCount(nodeLabelBox, placedBoxes, 0, guard)
		if err != nil {
			return 0, err
		}
		exactPenalty += scoreExactLabelOverlaps(exactSiblings+exactAncestors, exactEdges, exactLabels)

		siblingOverlaps, err := nodeOverlapCount(nodeLabelBox, siblingsAndChildren, label.PADDING, guard)
		if err != nil {
			return 0, err
		}
		ancestorOverlaps, err := partialNodeOverlapCount(nodeLabelBox, labelAncestors, label.PADDING, guard)
		if err != nil {
			return 0, err
		}
		edgeOverlaps, err := edgeOverlapCount(nodeLabelBox, visibleEdges, label.PADDING-1, guard)
		if err != nil {
			return 0, err
		}
		labelOverlaps, err := boxOverlapCount(nodeLabelBox, placedBoxes, label.PADDING, guard)
		if err != nil {
			return 0, err
		}
		paddingScore += scoreNodeLabelOverlaps(siblingOverlaps+ancestorOverlaps, edgeOverlaps, labelOverlaps)
		placedBoxes = append(placedBoxes, nodeLabelBox)
	}

	sharedSegments, err := findSharedSegments(visibleEdges, guard)
	if err != nil {
		return 0, err
	}
	sharedSegmentBoxes := make([]geo.Box, 0, len(sharedSegments))
	for _, segment := range sharedSegments {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		topLeft := segment.Start.Copy()
		width := segment.End.X - segment.Start.X
		height := segment.End.Y - segment.Start.Y
		if segment.End.X == segment.Start.X {
			width = 2 * labeling.SharedSegmentClearance
			topLeft.X -= labeling.SharedSegmentClearance
		} else {
			height = 2 * labeling.SharedSegmentClearance
			topLeft.Y -= labeling.SharedSegmentClearance
		}
		sharedSegmentBoxes = append(sharedSegmentBoxes, geo.Box{TopLeft: topLeft, Width: width, Height: height})
	}

	for _, edge := range visibleEdges {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if edge.Label == nil || edge.IsLoop() || edge.Label.Position == label.Unset || len(edge.Points) < 2 {
			continue
		}
		if err := chargeEvaluationWork(guard, len(edge.Points)); err != nil {
			return 0, err
		}
		edgeLabelBox := labelBox(edge)
		if edgeLabelBox.TopLeft == nil {
			continue
		}

		otherEdges := make([]*layoutgraph.Edge, 0, max(0, len(visibleEdges)-1))
		for _, other := range visibleEdges {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if other != edge {
				otherEdges = append(otherEdges, other)
			}
		}

		var ancestors, nonAncestors []*layoutgraph.Node
		for _, node := range g.Nodes {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if node.IsInvisible {
				continue
			}
			fromDescendant, err := evaluationIsDescendantOf(edge.From, node, guard)
			if err != nil {
				return 0, err
			}
			toDescendant, err := evaluationIsDescendantOf(edge.To, node, guard)
			if err != nil {
				return 0, err
			}
			if node != edge.From && node != edge.To && (fromDescendant || toDescendant) {
				ancestors = append(ancestors, node)
			} else {
				nonAncestors = append(nonAncestors, node)
			}
		}

		exactAncestors, err := partialNodeOverlapCount(edgeLabelBox, ancestors, 0, guard)
		if err != nil {
			return 0, err
		}
		exactNonAncestors, err := nodeOverlapCount(edgeLabelBox, nonAncestors, 0, guard)
		if err != nil {
			return 0, err
		}
		exactEdgeOverlaps, err := edgeInteriorOverlapCount(edgeLabelBox, otherEdges, guard)
		if err != nil {
			return 0, err
		}
		ancestorOverlapArea, err := nodeOverlapArea(edgeLabelBox, ancestors, label.PADDING, true, guard)
		if err != nil {
			return 0, err
		}
		nonAncestorOverlapArea, err := nodeOverlapArea(edgeLabelBox, nonAncestors, label.PADDING, false, guard)
		if err != nil {
			return 0, err
		}
		edgeOverlaps, err := edgeOverlapCount(edgeLabelBox, otherEdges, label.PADDING, guard)
		if err != nil {
			return 0, err
		}
		labelOverlaps, err := boxOverlapCount(edgeLabelBox, placedBoxes, 0, guard)
		if err != nil {
			return 0, err
		}
		almostLabelOverlaps, err := boxOverlapCount(edgeLabelBox, placedBoxes, label.PADDING, guard)
		if err != nil {
			return 0, err
		}
		sharedSegmentOverlaps, err := boxOverlapCount(edgeLabelBox, sharedSegmentBoxes, label.PADDING, guard)
		if err != nil {
			return 0, err
		}

		exactPenalty += scoreExactLabelOverlaps(exactAncestors+exactNonAncestors, exactEdgeOverlaps, labelOverlaps)
		paddingScore += labeling.ScoreEdgeLabelOverlaps(
			edgeLabelBox.Width*edgeLabelBox.Height,
			ancestorOverlapArea+nonAncestorOverlapArea,
			0,
			edgeOverlaps,
			almostLabelOverlaps,
			labelOverlaps,
			sharedSegmentOverlaps,
		)
		placedBoxes = append(placedBoxes, edgeLabelBox)
	}

	// Exact visual collisions (padding == 0) accumulate linearly without cap so
	// multiple collisions cannot hide beneath a single crossing or two bends,
	// while near-miss padding clearance remains a bounded [0, 1) tie-breaker.
	return exactPenalty + (1 - 1/(1+paddingScore)), nil
}

func labelBox(edge *layoutgraph.Edge) geo.Box {
	return geo.Box{
		TopLeft: edge.LabelTopLeft(edge.Label.Position, edge.Label.Width, edge.Label.Height),
		Width:   edge.Label.Width,
		Height:  edge.Label.Height,
	}
}

func nodeOverlapCount(box geo.Box, nodes []*layoutgraph.Node, padding float64, guard *limits.WorkGuard) (int, error) {
	count := 0
	for _, node := range nodes {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if boxesOverlapWithPadding(box, node.Box, padding) {
			count++
		}
	}
	return count, nil
}

func partialNodeOverlapCount(box geo.Box, nodes []*layoutgraph.Node, padding float64, guard *limits.WorkGuard) (int, error) {
	count := 0
	for _, node := range nodes {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if boxesOverlapWithPadding(box, node.Box, padding) && !boxCovers(node.Box, box) {
			count++
		}
	}
	return count, nil
}

func boxOverlapCount(box geo.Box, others []geo.Box, padding float64, guard *limits.WorkGuard) (int, error) {
	count := 0
	for _, other := range others {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if boxesOverlapWithPadding(box, other, padding) {
			count++
		}
	}
	return count, nil
}

func nodeOverlapArea(box geo.Box, nodes []*layoutgraph.Node, padding float64, partial bool, guard *limits.WorkGuard) (float64, error) {
	area := 0.0
	for _, node := range nodes {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if !boxesOverlapWithPadding(box, node.Box, padding) || partial && boxCovers(node.Box, box) {
			continue
		}
		if padding == 0 || boxesOverlapWithPadding(box, node.Box, 0) {
			area += boxOverlapArea(box, node.Box)
		}
		if !node.IsContainer() {
			area += box.Width * box.Height
		}
	}
	return area, nil
}

func edgeOverlapCount(box geo.Box, edges []*layoutgraph.Edge, padding float64, guard *limits.WorkGuard) (int, error) {
	count := 0
	for _, edge := range edges {
		for pointIndex := 1; pointIndex < len(edge.Points); pointIndex++ {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if boxOverlapsLine(box, edge.Points[pointIndex-1], edge.Points[pointIndex], padding) {
				count++
			}
		}
	}
	return count, nil
}

func boxesOverlapWithPadding(first, second geo.Box, padding float64) bool {
	firstRight := first.TopLeft.X + first.Width
	secondRight := second.TopLeft.X + second.Width
	if first.TopLeft.X >= secondRight+padding || second.TopLeft.X >= firstRight+padding {
		return false
	}
	firstBottom := first.TopLeft.Y + first.Height
	secondBottom := second.TopLeft.Y + second.Height
	return first.TopLeft.Y < secondBottom+padding && second.TopLeft.Y < firstBottom+padding
}

func boxCovers(outer, inner geo.Box) bool {
	return inner.TopLeft.X >= outer.TopLeft.X &&
		inner.TopLeft.Y >= outer.TopLeft.Y &&
		inner.TopLeft.X+inner.Width <= outer.TopLeft.X+outer.Width &&
		inner.TopLeft.Y+inner.Height <= outer.TopLeft.Y+outer.Height
}

func boxOverlapArea(first, second geo.Box) float64 {
	xs := []float64{first.TopLeft.X, first.TopLeft.X + first.Width, second.TopLeft.X, second.TopLeft.X + second.Width}
	ys := []float64{first.TopLeft.Y, first.TopLeft.Y + first.Height, second.TopLeft.Y, second.TopLeft.Y + second.Height}
	xsort.Ordered(xs)
	xsort.Ordered(ys)
	return (xs[2] - xs[1]) * (ys[2] - ys[1])
}

func boxOverlapsLine(box geo.Box, first, second *geo.Point, padding float64) bool {
	contains := func(point *geo.Point) bool {
		return box.TopLeft.X-padding <= point.X &&
			box.TopLeft.X+box.Width+padding >= point.X &&
			box.TopLeft.Y-padding <= point.Y &&
			box.TopLeft.Y+box.Height+padding >= point.Y
	}
	if contains(first) || contains(second) {
		return true
	}

	left := box.TopLeft.X - padding
	right := box.TopLeft.X + box.Width + padding
	top := box.TopLeft.Y - padding
	bottom := box.TopLeft.Y + box.Height + padding
	topLeft := geo.NewPoint(left, top)
	topRight := geo.NewPoint(right, top)
	bottomRight := geo.NewPoint(right, bottom)
	bottomLeft := geo.NewPoint(left, bottom)
	return segmentsIntersect(topLeft, topRight, first, second) ||
		segmentsIntersect(topRight, bottomRight, first, second) ||
		segmentsIntersect(bottomRight, bottomLeft, first, second) ||
		segmentsIntersect(bottomLeft, topLeft, first, second)
}

func segmentsIntersect(firstStart, firstEnd, secondStart, secondEnd *geo.Point) bool {
	secondStartSide := orientation(firstStart, firstEnd, secondStart)
	secondEndSide := orientation(firstStart, firstEnd, secondEnd)
	firstStartSide := orientation(secondStart, secondEnd, firstStart)
	firstEndSide := orientation(secondStart, secondEnd, firstEnd)
	if secondStartSide == 0 && secondEndSide == 0 && firstStartSide == 0 && firstEndSide == 0 {
		return closedIntervalsOverlap(firstStart.X, firstEnd.X, secondStart.X, secondEnd.X) &&
			closedIntervalsOverlap(firstStart.Y, firstEnd.Y, secondStart.Y, secondEnd.Y)
	}
	return straddlesLine(secondStartSide, secondEndSide) && straddlesLine(firstStartSide, firstEndSide)
}

func straddlesLine(first, second float64) bool {
	return first == 0 || second == 0 || (first < 0) != (second < 0)
}

func closedIntervalsOverlap(firstStart, firstEnd, secondStart, secondEnd float64) bool {
	firstMin, firstMax := math.Min(firstStart, firstEnd), math.Max(firstStart, firstEnd)
	secondMin, secondMax := math.Min(secondStart, secondEnd), math.Max(secondStart, secondEnd)
	return firstMin <= secondMax && secondMin <= firstMax
}

func edgeInteriorOverlapCount(box geo.Box, edges []*layoutgraph.Edge, guard *limits.WorkGuard) (int, error) {
	count := 0
	for _, edge := range edges {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if edge.IsCurve {
			continue
		}
		for pointIndex := 1; pointIndex < len(edge.Points); pointIndex++ {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if segmentEntersBox(box, edge.Points[pointIndex-1], edge.Points[pointIndex]) {
				count++
				break
			}
		}
	}
	return count, nil
}

func scoreExactLabelOverlaps(nodeOverlaps, edgeOverlaps, labelOverlaps int) float64 {
	return float64(nodeOverlaps) + 0.5*float64(edgeOverlaps) + 2*float64(labelOverlaps)
}

func scoreNodeLabelOverlaps(nodeOverlaps, edgeOverlaps, labelOverlaps int) float64 {
	return float64(nodeOverlaps + edgeOverlaps + 2*labelOverlaps)
}

func findSharedSegments(edges []*layoutgraph.Edge, guard *limits.WorkGuard) ([]*geo.Segment, error) {
	if err := guard.Step(); err != nil {
		return nil, err
	}
	vertical := make(map[float64][]*geo.Segment)
	horizontal := make(map[float64][]*geo.Segment)
	for _, edge := range edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		for i := 0; i < len(edge.Points)-1; i++ {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			segment := geo.NewSegment(edge.Points[i].Copy(), edge.Points[i+1].Copy())
			if segment.Start.X == segment.End.X && segment.Start.Y == segment.End.Y {
				continue
			}
			if segment.Start.X == segment.End.X {
				if segment.End.Y < segment.Start.Y {
					segment.End.Y, segment.Start.Y = segment.Start.Y, segment.End.Y
				}
				vertical[segment.Start.X] = append(vertical[segment.Start.X], segment)
			} else if segment.Start.Y == segment.End.Y {
				if segment.End.X < segment.Start.X {
					segment.End.X, segment.Start.X = segment.Start.X, segment.End.X
				}
				horizontal[segment.Start.Y] = append(horizontal[segment.Start.Y], segment)
			}
		}
	}

	shared := make([]*geo.Segment, 0, max(len(vertical), len(horizontal)))
	addGroups := func(groups map[float64][]*geo.Segment, horizontal bool) error {
		coordinate := func(point *geo.Point) float64 {
			if horizontal {
				return point.X
			}
			return point.Y
		}
		setCoordinate := func(point *geo.Point, value float64) {
			if horizontal {
				point.X = value
			} else {
				point.Y = value
			}
		}

		for _, segments := range groups {
			if err := guard.Step(); err != nil {
				return err
			}
			if len(segments) == 1 {
				continue
			}
			if err := sortSharedSegments(segments, coordinate, guard); err != nil {
				return err
			}

			previous := segments[0]
			var overlap *geo.Segment
			for i := 1; i < len(segments); i++ {
				if err := guard.Step(); err != nil {
					return err
				}
				current := segments[i]
				if coordinate(previous.End) > coordinate(current.Start) {
					minimumOverlap := math.Min(coordinate(previous.End), coordinate(current.End))
					if overlap != nil && coordinate(current.Start) > coordinate(overlap.End) {
						shared = append(shared, overlap)
						overlap = nil
					}
					if overlap == nil {
						overlap = geo.NewSegment(current.Start.Copy(), current.Start.Copy())
						setCoordinate(overlap.End, minimumOverlap)
					} else {
						setCoordinate(overlap.End, math.Max(coordinate(overlap.End), minimumOverlap))
					}
				} else if overlap != nil {
					shared = append(shared, overlap)
					overlap = nil
				}
				if coordinate(current.End) > coordinate(previous.End) {
					previous = current
				}
			}
			if overlap != nil {
				shared = append(shared, overlap)
			}
		}
		return nil
	}
	if err := addGroups(vertical, false); err != nil {
		return nil, err
	}
	if err := addGroups(horizontal, true); err != nil {
		return nil, err
	}
	return shared, nil
}

func sortSharedSegments(segments []*geo.Segment, coordinate func(*geo.Point) float64, guard *limits.WorkGuard) error {
	if len(segments) < 2 {
		return nil
	}
	buffer := make([]*geo.Segment, len(segments))
	less := func(left, right *geo.Segment) bool {
		if coordinate(left.Start) == coordinate(right.Start) {
			return coordinate(left.End) < coordinate(right.End)
		}
		return coordinate(left.Start) < coordinate(right.Start)
	}
	items := segments
	for width := 1; width < len(items); {
		for start := 0; start < len(items); start += 2 * width {
			middle := min(start+width, len(items))
			end := min(start+2*width, len(items))
			left, right, output := start, middle, start
			for left < middle && right < end {
				if err := guard.Step(); err != nil {
					return err
				}
				if less(items[right], items[left]) {
					buffer[output] = items[right]
					right++
				} else {
					buffer[output] = items[left]
					left++
				}
				output++
			}
			for left < middle {
				if err := guard.Step(); err != nil {
					return err
				}
				buffer[output] = items[left]
				left++
				output++
			}
			for right < end {
				if err := guard.Step(); err != nil {
					return err
				}
				buffer[output] = items[right]
				right++
				output++
			}
		}
		items, buffer = buffer, items
		if width > len(items)/2 {
			break
		}
		width *= 2
	}
	if len(items) > 0 && &items[0] != &segments[0] {
		copy(segments, items)
	}
	return nil
}
