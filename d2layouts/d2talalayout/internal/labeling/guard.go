package labeling

import (
	"context"
	"fmt"
	"math"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

const (
	// Label placement is intentionally bounded independently of adapter input
	// validation. The engine is also called directly by route-only consumers and
	// tests, so its expensive overlap kernels must defend their own boundary.
	maxLabelPlacementWorkUnits       int64 = limits.MaxLabelPlacementWorkUnits
	maxLabelPlacementAncestryDepth         = layoutgraph.MaxTopologyDepth
	labelPlacementContextCheckStride       = 64
)

// labelPlacementWorkGuard makes every unit of quadratic/candidate work both
// cancellable and bounded. Its overflow check happens before addition, so the
// limit remains deterministic even on 32-bit platforms and hostile inputs.
type labelPlacementWorkGuard struct {
	ctx        context.Context
	done       <-chan struct{}
	location   string
	used       int64
	limit      int64
	exhaustion error // optional searches can keep the initial layout when their budget runs out
}

func newLabelPlacementWorkGuard(ctx context.Context, location string, limit int64) (*labelPlacementWorkGuard, error) {
	if ctx == nil {
		return nil, fmt.Errorf("TALA %s requires a context", location)
	}
	if limit < 0 {
		return nil, fmt.Errorf("TALA %s work limit must not be negative", location)
	}
	guard := &labelPlacementWorkGuard{
		ctx:      ctx,
		done:     ctx.Done(),
		location: location,
		limit:    limit,
	}
	if err := guard.check(); err != nil {
		return nil, err
	}
	return guard, nil
}

func (guard *labelPlacementWorkGuard) step() error {
	return guard.add(1)
}

func (guard *labelPlacementWorkGuard) add(units int64) error {
	if units < 0 {
		return fmt.Errorf("TALA %s received a negative work estimate", guard.location)
	}
	// Written this way rather than used+units > limit so the calculation cannot
	// wrap before the comparison.
	if guard.used < 0 || guard.used > guard.limit || units > guard.limit-guard.used {
		// Preserve cancellation as the primary failure when it races the budget
		// boundary; otherwise callers could receive a resource error after they
		// had already canceled the work.
		if err := guard.check(); err != nil {
			return err
		}
		if guard.exhaustion != nil {
			return guard.exhaustion
		}
		return fmt.Errorf("TALA %s work exceeds limit %d", guard.location, guard.limit)
	}
	previous := guard.used
	guard.used += units
	if units == 0 || previous/labelPlacementContextCheckStride != guard.used/labelPlacementContextCheckStride {
		return guard.check()
	}
	return nil
}

func (guard *labelPlacementWorkGuard) check() error {
	if guard.done != nil {
		select {
		case <-guard.done:
			if err := guard.ctx.Err(); err != nil {
				return fmt.Errorf("%s: %w", guard.location, err)
			}
		default:
			return nil
		}
	}
	if err := guard.ctx.Err(); err != nil {
		return fmt.Errorf("%s: %w", guard.location, err)
	}
	return nil
}

type labelPositionSnapshot struct {
	label    *layoutgraph.Label
	position label.Position
}

type iconPositionSnapshot struct {
	icon     *layoutgraph.Icon
	position label.Position
}

type edgePlacementSnapshot struct {
	points     []*geo.Point
	edge       *layoutgraph.Edge
	percentage float64
}

type labelPlacementSnapshot struct {
	labels []labelPositionSnapshot
	icons  []iconPositionSnapshot
	edges  []edgePlacementSnapshot
}

// Keep the original label and icon objects for callers that retain
// aliases. A caption detour replaces the point slice as a whole.
func captureLabelPlacement(g *layoutgraph.Graph, extraEdges []*layoutgraph.Edge) labelPlacementSnapshot {
	snapshot := labelPlacementSnapshot{}
	seenLabels := make(map[*layoutgraph.Label]struct{})
	seenIcons := make(map[*layoutgraph.Icon]struct{})
	seenEdges := make(map[*layoutgraph.Edge]struct{})

	captureLabel := func(value *layoutgraph.Label) {
		if value == nil {
			return
		}
		if _, seen := seenLabels[value]; seen {
			return
		}
		seenLabels[value] = struct{}{}
		snapshot.labels = append(snapshot.labels, labelPositionSnapshot{
			label:    value,
			position: value.Position,
		})
	}
	captureIcon := func(value *layoutgraph.Icon) {
		if value == nil {
			return
		}
		if _, seen := seenIcons[value]; seen {
			return
		}
		seenIcons[value] = struct{}{}
		snapshot.icons = append(snapshot.icons, iconPositionSnapshot{
			icon:     value,
			position: value.Position,
		})
	}
	captureEdge := func(edge *layoutgraph.Edge) {
		if edge == nil {
			return
		}
		captureLabel(edge.Label)
		if _, seen := seenEdges[edge]; seen {
			return
		}
		seenEdges[edge] = struct{}{}
		snapshot.edges = append(snapshot.edges, edgePlacementSnapshot{
			edge:       edge,
			percentage: edge.LabelPercentage,
			points:     edge.Points,
		})
	}

	if g != nil {
		for _, node := range g.Nodes {
			if node == nil {
				continue
			}
			captureLabel(node.Label)
			captureIcon(node.Icon)
		}
		for _, edge := range g.Edges {
			captureEdge(edge)
		}
	}
	for _, edge := range extraEdges {
		captureEdge(edge)
	}
	return snapshot
}

func (snapshot labelPlacementSnapshot) restore() {
	for _, state := range snapshot.labels {
		state.label.Position = state.position
	}
	for _, state := range snapshot.icons {
		state.icon.Position = state.position
	}
	for _, state := range snapshot.edges {
		state.edge.LabelPercentage = state.percentage
		state.edge.Points = state.points
	}
}

func nodeOverlapCount(node *layoutgraph.Node, nodes layoutgraph.Nodes, delta float64, guard *labelPlacementWorkGuard) (int, error) {
	padded, _, err := nodeOverlapCounts(node, nodes, delta, guard)
	return padded, err
}

func nodeOverlapCounts(node *layoutgraph.Node, nodes layoutgraph.Nodes, delta float64, guard *labelPlacementWorkGuard) (padded, exact int, err error) {
	for _, otherNode := range nodes {
		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		if node.LabelBoxesOverlap(otherNode, delta) {
			padded++
			if delta == 0 || node.LabelBoxesOverlap(otherNode, 0) {
				exact++
			}
		}
	}
	return padded, exact, nil
}

func partialNodeOverlapCount(node *layoutgraph.Node, nodes layoutgraph.Nodes, delta float64, guard *labelPlacementWorkGuard) (int, error) {
	padded, _, err := partialNodeOverlapCounts(node, nodes, delta, guard)
	return padded, err
}

func partialNodeOverlapCounts(node *layoutgraph.Node, nodes layoutgraph.Nodes, delta float64, guard *labelPlacementWorkGuard) (padded, exact int, err error) {
	for _, otherNode := range nodes {
		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		if node.LabelBoxesOverlap(otherNode, delta) && !otherNode.Covers(node) {
			padded++
			if delta == 0 || node.LabelBoxesOverlap(otherNode, 0) {
				exact++
			}
		}
	}
	return padded, exact, nil
}

type nodeOverlapStats struct {
	touches      bool
	frames       int // exact intersections with container frames
	area         float64
	count, exact int
}

// Count each obstacle once, recording the conflicting label for pair placement
// when there is exactly one intersection.
func edgeLabelObstacleOverlaps(box *layoutgraph.Node, obstacles layoutgraph.Nodes, guard *labelPlacementWorkGuard) (nodeOverlapStats, *layoutgraph.Node, error) {
	var overlaps nodeOverlapStats
	var blocker *layoutgraph.Node
	for _, obstacle := range obstacles {
		if err := guard.step(); err != nil {
			return overlaps, nil, err
		}
		if box.LabelBoxesOverlap(obstacle, label.PADDING) {
			overlaps.count++
			if box.DoesOverlapExact(obstacle) {
				overlaps.exact++
				blocker = obstacle
			} else if !overlaps.touches && box.LabelBoxesOverlap(obstacle, 1) {
				overlaps.touches = true
			}
		}
	}
	return overlaps, blocker, nil
}

func nodeOverlapArea(node *layoutgraph.Node, nodes layoutgraph.Nodes, delta float64, partial bool, guard *labelPlacementWorkGuard) (nodeOverlapStats, error) {
	var overlaps nodeOverlapStats
	for _, otherNode := range nodes {
		if err := guard.step(); err != nil {
			return nodeOverlapStats{}, err
		}
		// Ordinary strokes fit in the one pixel rounding allowance.
		// A thick outline can cover text outside the shape's box.
		border := otherNode.GridBorder
		if border <= 1 {
			border = 0
		}
		if !node.LabelBoxesOverlap(otherNode, delta+border) {
			continue
		}
		if partial && otherNode.Covers(node) {
			// A caption can fit inside its grid but still paint over the
			// border when rounded. Prefer a small gap if space permits.
			if otherNode.GridFrame {
				x, y := otherNode.TopLeft.X, otherNode.TopLeft.Y
				frame := layoutgraph.RouteBounds{Left: x, Top: y, Right: x + otherNode.Width, Bottom: y + otherNode.Height}
				if !frame.Contains(node.Box, 1+border) {
					overlaps.count++
				}
			}
			continue
		}
		if node.DoesOverlapExact(otherNode) {
			overlaps.exact++
			if otherNode.IsContainer() {
				overlaps.frames++
			}
			overlaps.area += node.LabelOverlapArea(otherNode)
			overlaps.count++
		} else if border > 0 && !otherNode.IsContainer() && node.LabelBoxesOverlap(otherNode, border) {
			overlaps.exact++
		}
		if !otherNode.IsContainer() {
			// A fractional translation can move a rounded caption by one
			// pixel relative to a shape touching its background.
			if !overlaps.touches && delta >= 1 && node.LabelBoxesOverlap(otherNode, 1+border) {
				overlaps.touches = true
			}
			overlaps.area += node.Area()
			overlaps.count++
		}
	}
	return overlaps, nil
}

func edgeOverlapCount(node *layoutgraph.Node, edges layoutgraph.Edges, delta float64, guard *labelPlacementWorkGuard) (int, error) {
	padded, _, err := edgeOverlapCounts(node, edges, delta, guard)
	return padded, err
}

func edgeOverlapCounts(node *layoutgraph.Node, edges layoutgraph.Edges, delta float64, guard *labelPlacementWorkGuard) (padded, exact int, err error) {
	for _, edge := range edges {
		if err := guard.step(); err != nil {
			return 0, 0, err
		}
		// Hidden layout constraints do not draw a wire through a title or icon.
		if edge.IsInvisible {
			continue
		}
		for pointIndex := 1; pointIndex < len(edge.Points); pointIndex++ {
			if err := guard.step(); err != nil {
				return 0, 0, err
			}
			if node.OverlapsLine(edge.Points[pointIndex-1], edge.Points[pointIndex], delta) {
				padded++
				if delta == 0 || node.OverlapsLine(edge.Points[pointIndex-1], edge.Points[pointIndex], 0) {
					exact++
				}
			}
		}
	}
	return padded, exact, nil
}

type edgeOverlapStats struct {
	brushesText     bool
	paddingOverlaps int
	exactOverlaps   int
	exactConflicts  int
}

// edgeLabelEdgeOverlaps computes padding-band segment overlaps and exact segment
// overlaps (doubling cluster-sibling edges on both counts to match
// ScoreEdgeLabelOverlaps), plus exactConflicts (distinct edges whose segments
// intersect node's exact box at delta == 0) in a single pass without copying
// edge slices. Invisible edges are ignored when ownerEdge is visible, while
// invisible owner edges still avoid other invisible edges (e.g. step diagrams).
// Callers must pass delta >= 0 so the exact check is a strict subset of the
// padding check.
func edgeLabelEdgeOverlaps(
	node *layoutgraph.Node,
	ownerEdge *layoutgraph.Edge,
	edges layoutgraph.Edges,
	delta float64,
	guard *labelPlacementWorkGuard,
) (edgeOverlapStats, error) {
	if delta < 0 {
		delta = 0
	}
	var stats edgeOverlapStats
	var cluster *layoutgraph.Cluster
	matchFrom := false
	if ownerEdge != nil {
		if ownerEdge.From != nil && ownerEdge.From.Cluster != nil {
			cluster = ownerEdge.From.Cluster
			matchFrom = true
		} else if ownerEdge.To != nil && ownerEdge.To.Cluster != nil {
			cluster = ownerEdge.To.Cluster
		}
	}
	for _, edge := range edges {
		if err := guard.step(); err != nil {
			return edgeOverlapStats{}, err
		}
		if edge == nil || (ownerEdge != nil && !ownerEdge.IsInvisible && edge.IsInvisible) {
			continue
		}
		weight := 1
		if cluster != nil && edge != ownerEdge {
			if (matchFrom && edge.From != nil && edge.From.Cluster == cluster) ||
				(!matchFrom && edge.To != nil && edge.To.Cluster == cluster) {
				weight = 2
			}
		}
		hitExact := false
		for pointIndex := 1; pointIndex < len(edge.Points); pointIndex++ {
			if err := guard.step(); err != nil {
				return edgeOverlapStats{}, err
			}
			p0, p1 := edge.Points[pointIndex-1], edge.Points[pointIndex]
			if !node.OverlapsLine(p0, p1, delta) {
				continue
			}
			stats.paddingOverlaps += weight
			// Keep a stroke and a rounding allowance off the text. A
			// near miss is still preferable to routing through a label.
			if !stats.brushesText && edge != ownerEdge && ownerEdge != nil && ownerEdge.From != nil && ownerEdge.To != nil &&
				ownerEdge.From.GridCell && ownerEdge.To.GridCell && node.OverlapsLine(p0, p1, min(delta, 1.5)) {
				stats.brushesText = true
			}
			if delta == 0 || node.OverlapsLine(p0, p1, 0) {
				stats.exactOverlaps += weight
				hitExact = true
			}
		}
		if hitExact {
			stats.exactConflicts++
		}
	}
	return stats, nil
}

func collectLabelPlacementAncestors(node *layoutgraph.Node, guard *labelPlacementWorkGuard) (layoutgraph.Nodes, error) {
	return collectLabelPlacementAncestorsInto(node, make(layoutgraph.Nodes, 0, 4), guard)
}

func collectLabelPlacementAncestorsInto(node *layoutgraph.Node, ancestors layoutgraph.Nodes, guard *labelPlacementWorkGuard) (layoutgraph.Nodes, error) {
	ancestors = ancestors[:0]
	for current, depth := node, 0; current != nil; depth++ {
		if depth >= maxLabelPlacementAncestryDepth {
			return nil, fmt.Errorf("TALA %s container depth exceeds limit %d", guard.location, maxLabelPlacementAncestryDepth)
		}
		if err := guard.step(); err != nil {
			return nil, err
		}
		ancestors = append(ancestors, current)
		current = current.EffectiveContainer()
	}
	return ancestors, nil
}

// Include the endpoint itself and follow the full ancestry relation,
// including group vessels. The same path is queried for every shape.
func labelPlacementPath(endpoint *layoutgraph.Node, guard *labelPlacementWorkGuard) (map[*layoutgraph.Node]bool, error) {
	path := make(map[*layoutgraph.Node]bool)
	for n, depth := endpoint, 0; n != nil; n, depth = n.AncestryParent(), depth+1 {
		if depth >= maxLabelPlacementAncestryDepth {
			return nil, fmt.Errorf("TALA %s ancestry depth exceeds limit %d", guard.location, maxLabelPlacementAncestryDepth)
		}
		if err := guard.step(); err != nil {
			return nil, err
		}
		path[n] = true
	}
	return path, nil
}

func isLabelPlacementDescendantOf(maybeDescendant, maybeAncestor *layoutgraph.Node, guard *labelPlacementWorkGuard) (bool, error) {
	for depth := 0; ; depth++ {
		if maybeAncestor == maybeDescendant {
			return true, nil
		}
		if maybeDescendant == nil {
			return false, nil
		}
		if depth >= maxLabelPlacementAncestryDepth {
			return false, fmt.Errorf("TALA %s ancestry depth exceeds limit %d", guard.location, maxLabelPlacementAncestryDepth)
		}
		if err := guard.step(); err != nil {
			return false, err
		}
		maybeDescendant = maybeDescendant.AncestryParent()
	}
}

func clusterBoundaryNodePlacement(node *layoutgraph.Node, nodes layoutgraph.Nodes, orientation geo.Orientation, guard *labelPlacementWorkGuard) (bool, error) {
	for _, other := range nodes {
		if err := guard.step(); err != nil {
			return false, err
		}
		if other == node || other.TopLeft == nil {
			continue
		}
		switch orientation {
		case geo.Left:
			if other.TopLeft.X < node.TopLeft.X {
				return false, nil
			}
		case geo.Top:
			if other.TopLeft.Y < node.TopLeft.Y {
				return false, nil
			}
		case geo.Right:
			if other.TopLeft.X+other.Width > node.TopLeft.X+node.Width {
				return false, nil
			}
		case geo.Bottom:
			if other.TopLeft.Y+other.Height > node.TopLeft.Y+node.Height {
				return false, nil
			}
		}
	}
	return true, nil
}

func clusterNodeBoundingBoxPlacement(node *layoutgraph.Node, nodes layoutgraph.Nodes, guard *labelPlacementWorkGuard) (*geo.Point, *geo.Point, error) {
	if node == nil || node.TopLeft == nil {
		return nil, nil, fmt.Errorf("TALA %s cluster contains an unplaced node", guard.location)
	}
	if err := guard.step(); err != nil {
		return nil, nil, err
	}
	tl := node.TopLeft.Copy()
	br := geo.NewPoint(math.Round(tl.X+node.Width), math.Round(tl.Y+node.Height))
	if dx, dy := node.ModifierElementAdjustments(); dx != 0 || dy != 0 {
		tl.Y -= dy
		br.X += dx
	}
	tl.X -= node.LoopOffsets[geo.Left]
	tl.Y -= node.LoopOffsets[geo.Top]
	br.X += node.LoopOffsets[geo.Right]
	br.Y += node.LoopOffsets[geo.Bottom]

	if node.Label != nil && node.Label.Position.IsOutside() {
		labelTopLeft := node.LabelTopLeft(node.Label.Position, node.Label.Width, node.Label.Height)
		boundaryPadding := float64(label.PADDING)
		outsidePadding := 2. * label.PADDING
		if labelTopLeft.X < tl.X {
			boundary, err := clusterBoundaryNodePlacement(node, nodes, geo.Left, guard)
			if err != nil {
				return nil, nil, err
			}
			padding := outsidePadding
			if boundary {
				padding = boundaryPadding
			}
			tl.X = math.Floor(labelTopLeft.X - padding)
		}
		if labelTopLeft.Y < tl.Y {
			boundary, err := clusterBoundaryNodePlacement(node, nodes, geo.Top, guard)
			if err != nil {
				return nil, nil, err
			}
			padding := outsidePadding
			if boundary {
				padding = boundaryPadding
			}
			tl.Y = math.Floor(labelTopLeft.Y - padding)
		}
		if labelTopLeft.X+node.Label.Width > br.X {
			boundary, err := clusterBoundaryNodePlacement(node, nodes, geo.Right, guard)
			if err != nil {
				return nil, nil, err
			}
			padding := outsidePadding
			if boundary {
				padding = boundaryPadding
			}
			br.X = math.Ceil(labelTopLeft.X + node.Label.Width + padding)
		}
		if labelTopLeft.Y+node.Label.Height > br.Y {
			boundary, err := clusterBoundaryNodePlacement(node, nodes, geo.Bottom, guard)
			if err != nil {
				return nil, nil, err
			}
			padding := outsidePadding
			if boundary {
				padding = boundaryPadding
			}
			br.Y = math.Ceil(labelTopLeft.Y + node.Label.Height + padding)
		}
	}
	if node.Icon != nil && !node.IsImage() && node.Icon.Position.IsOutside() {
		iconSize := node.OutsideIconReserve()
		iconTopLeft := node.IconTopLeft(node.Icon.Position, iconSize, iconSize)
		outsidePadding := 2. * label.PADDING
		tl.X = math.Min(tl.X, math.Floor(iconTopLeft.X-outsidePadding))
		tl.Y = math.Min(tl.Y, math.Floor(iconTopLeft.Y-outsidePadding))
		br.X = math.Max(br.X, math.Ceil(iconTopLeft.X+iconSize+outsidePadding))
		br.Y = math.Max(br.Y, math.Ceil(iconTopLeft.Y+iconSize+outsidePadding))
	}
	return tl, br, nil
}

func clusterLabelPlacementOrientation(node, member *layoutgraph.Node, cluster *layoutgraph.Cluster, guard *labelPlacementWorkGuard) (geo.Orientation, int, error) {
	clusterTopLeft := geo.NewPoint(math.Inf(-1), math.Inf(-1))
	clusterBottomRight := geo.NewPoint(math.Inf(1), math.Inf(1))
	if len(cluster.Nodes) > 0 {
		clusterTopLeft = geo.NewPoint(math.Inf(1), math.Inf(1))
		clusterBottomRight = geo.NewPoint(math.Inf(-1), math.Inf(-1))
		for _, clusterNode := range cluster.Nodes {
			topLeft, bottomRight, err := clusterNodeBoundingBoxPlacement(clusterNode, cluster.Nodes, guard)
			if err != nil {
				return geo.NONE, -1, err
			}
			clusterTopLeft.X = math.Min(clusterTopLeft.X, topLeft.X)
			clusterTopLeft.Y = math.Min(clusterTopLeft.Y, topLeft.Y)
			clusterBottomRight.X = math.Max(clusterBottomRight.X, bottomRight.X)
			clusterBottomRight.Y = math.Max(clusterBottomRight.Y, bottomRight.Y)
		}
	}
	shell := layoutgraph.NewNode(0, clusterBottomRight.X-clusterTopLeft.X, clusterBottomRight.Y-clusterTopLeft.Y)
	shell.TopLeft = clusterTopLeft
	orientation := node.Orientation(shell)
	index := -1
	for candidateIndex, candidate := range cluster.Nodes {
		if err := guard.step(); err != nil {
			return geo.NONE, -1, err
		}
		if candidate == member {
			index = candidateIndex
			break
		}
	}
	return orientation, index, nil
}

func routeLengthPlacement(edge *layoutgraph.Edge, guard *labelPlacementWorkGuard) (float64, error) {
	length := 0.0
	for index := 1; index < len(edge.Points); index++ {
		if err := guard.step(); err != nil {
			return 0, err
		}
		previous := edge.Points[index-1]
		current := edge.Points[index]
		length += geo.EuclideanDistance(previous.X, previous.Y, current.X, current.Y)
	}
	return length, nil
}

func edgeLabelTopLeft(edge *layoutgraph.Edge, position label.Position, width, height float64, guard *labelPlacementWorkGuard) (*geo.Point, error) {
	// d2's route label helper walks the route once for total length and once to
	// locate the requested distance. Reserve both passes before entering it,
	// then check again at the boundary.
	for pass := 0; pass < 2; pass++ {
		if err := guard.add(int64(len(edge.Points))); err != nil {
			return nil, err
		}
	}
	var workErr error
	point := edge.LabelTopLeftWithWork(position, width, height, func(units int64) bool {
		workErr = guard.add(units)
		return workErr == nil
	})
	if workErr != nil {
		return nil, workErr
	}
	if err := guard.check(); err != nil {
		return nil, err
	}
	return point, nil
}

func positionedArrowheadLabel(edge *layoutgraph.Edge, isTarget bool, guard *labelPlacementWorkGuard) (*PositionedArrowheadLabel, error) {
	// Arrowhead placement computes route length directly, then the label helper
	// performs its own length and distance passes.
	for pass := 0; pass < 3; pass++ {
		if err := guard.add(int64(len(edge.Points))); err != nil {
			return nil, err
		}
	}
	positioned := PositionArrowheadLabel(edge, isTarget, edge.Points)
	if err := guard.check(); err != nil {
		return nil, err
	}
	return positioned, nil
}

type labelEdgeSortItem struct {
	edge   *layoutgraph.Edge
	length float64
}

func sortLabelPlacementEdges(edges []*layoutgraph.Edge, guard *labelPlacementWorkGuard) ([]*layoutgraph.Edge, error) {
	items := make([]labelEdgeSortItem, len(edges))
	for index, edge := range edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		length, err := routeLengthPlacement(edge, guard)
		if err != nil {
			return nil, err
		}
		items[index] = labelEdgeSortItem{edge: edge, length: length}
	}
	buffer := make([]labelEdgeSortItem, len(items))
	less := func(left, right labelEdgeSortItem) bool {
		if len(right.edge.Points) == 2 && len(left.edge.Points) > 2 {
			return true
		}
		if len(left.edge.Points) == 2 && len(right.edge.Points) > 2 {
			return false
		}
		return left.length < right.length
	}
	for width := 1; width < len(items); {
		for start := 0; start < len(items); start += 2 * width {
			middle := min(start+width, len(items))
			end := min(start+2*width, len(items))
			left, right, output := start, middle, start
			for left < middle && right < end {
				if err := guard.step(); err != nil {
					return nil, err
				}
				// Choose the left item for ties, matching sort.SliceStable.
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
				if err := guard.step(); err != nil {
					return nil, err
				}
				buffer[output] = items[left]
				left++
				output++
			}
			for right < end {
				if err := guard.step(); err != nil {
					return nil, err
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
	sorted := make([]*layoutgraph.Edge, len(items))
	for index, item := range items {
		sorted[index] = item.edge
	}
	return sorted, guard.check()
}

func sortSharedSegmentGroup(segments []*geo.Segment, coordinate func(*geo.Point) float64, checkWork func() error) error {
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
				if checkWork != nil {
					if err := checkWork(); err != nil {
						return err
					}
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
				if checkWork != nil {
					if err := checkWork(); err != nil {
						return err
					}
				}
				buffer[output] = items[left]
				left++
				output++
			}
			for right < end {
				if checkWork != nil {
					if err := checkWork(); err != nil {
						return err
					}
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
