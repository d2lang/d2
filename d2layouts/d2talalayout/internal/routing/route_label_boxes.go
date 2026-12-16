package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// routeLabelBoxes holds the node-label and pre-existing edge-label obstacles of
// one router's searches. Route flavors search concurrently against a shared
// graph that no flavor mutates, so pre-existing label boxes are identical in
// every search of a router. Each search avoids the boxes of every labelled node
// except the edge's endpoints and every pre-existing edge except the edge being
// routed; the per-edge intersection lists below are computed once and filtered
// per search.
type routeLabelBoxes struct {
	includesLabels   bool
	nodes            []*layoutgraph.Node
	ownerEdges       []*layoutgraph.Edge
	isContainerTitle []bool
	boxes            []geo.Box
	bounds           []routeLabelBoxBounds
	blocks           []layoutgraph.RouteBounds
	edgeBoxStart     int
	// edges is the OVG's edge list; spans, indexed like it, locate each
	// edge's hit list (the indices of the boxes segmentIntersectsBox reports
	// for it, in insertion order) in pool once computed.
	edges []*OVGEdge
	spans []routeLabelHitSpan
	pool  []int32
	// other holds hit lists of edges outside the OVG's edge list.
	other map[*OVGEdge][]int32
}

type routeLabelHitSpan struct {
	start int32
	// count is negative until the span is computed.
	count int32
}

// routeLabelBoxBounds are the box extents exactly as segmentIntersectsBox
// computes them, so its first rejection test can run without calling it.
type routeLabelBoxBounds struct {
	left, right, top, bottom float64
	// valid is false for a box without a top-left point, which
	// segmentIntersectsBox never reports.
	valid bool
}

func (index *routeLabelBoxes) groupBounds(guard workBudget) error {
	var err error
	step := func() error { return nil }
	if guard != nil {
		step = guard.step
	}
	index.blocks, err = gridBlocks(len(index.bounds), step, func(i int, group *layoutgraph.RouteBounds) {
		b := index.bounds[i]
		if !b.valid {
			return
		}
		group.Left, group.Top = min(group.Left, b.left), min(group.Top, b.top)
		group.Right, group.Bottom = max(group.Right, b.right), max(group.Bottom, b.bottom)
	})
	return err
}

func makeRouteLabelBoxBounds(box geo.Box) routeLabelBoxBounds {
	if box.TopLeft == nil {
		return routeLabelBoxBounds{}
	}
	return routeLabelBoxBounds{
		left:   math.Min(box.TopLeft.X, box.TopLeft.X+box.Width),
		right:  math.Max(box.TopLeft.X, box.TopLeft.X+box.Width),
		top:    math.Min(box.TopLeft.Y, box.TopLeft.Y+box.Height),
		bottom: math.Max(box.TopLeft.Y, box.TopLeft.Y+box.Height),
		valid:  true,
	}
}

func hasPlacedContainerInsideTitle(n *layoutgraph.Node) bool {
	return n != nil && n.IsContainer() && !n.IsInvisible &&
		n.Label != nil && n.Label.Text != "" &&
		n.Label.Position != label.Unset && !n.Label.Position.IsOutside() && !n.Label.Position.IsBorder() &&
		n.Label.Width > 0 && n.Label.Height > 0
}

// nodeLabelObstacleBox returns the obstacle box for a placed visible node
// label. Inside container titles are padded horizontally by label.PADDING
// (matching labeling's inner-fit margin, clamped to the container's interior
// without shrinking overflowing text) so label-avoiding routes do not squeeze
// through a 5px hairline gap between the title and the rounded corner wall.
func nodeLabelObstacleBox(n *layoutgraph.Node) (geo.Box, bool) {
	if n == nil || n.IsInvisible || n.TopLeft == nil || n.Shape == nil ||
		n.Label == nil || n.Label.Text == "" || n.Label.Position == label.Unset ||
		n.Label.Width <= 0 || n.Label.Height <= 0 {
		return geo.Box{}, false
	}
	tl := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height)
	if tl == nil {
		return geo.Box{}, false
	}
	box := geo.Box{
		TopLeft: tl,
		Width:   n.Label.Width,
		Height:  n.Label.Height,
	}
	if n.IsContainer() && !n.Label.Position.IsOutside() && !n.Label.Position.IsBorder() {
		pad := float64(label.PADDING)
		left := math.Min(box.TopLeft.X, math.Max(n.TopLeft.X, box.TopLeft.X-pad))
		right := math.Max(box.TopLeft.X+box.Width, math.Min(n.TopLeft.X+n.Width, box.TopLeft.X+box.Width+pad))
		box.TopLeft = geo.NewPoint(left, box.TopLeft.Y)
		box.Width = right - left
	}
	return box, true
}

func newRouteLabelBoxes(nodes []*layoutgraph.Node, existingEdges []*layoutgraph.Edge, edges []*OVGEdge, guard workBudget) (*routeLabelBoxes, error) {
	return newRouteObstacleBoxes(nodes, existingEdges, edges, true, guard)
}

func newRouteObstacleBoxes(nodes []*layoutgraph.Node, existingEdges []*layoutgraph.Edge, edges []*OVGEdge, includeLabels bool, guard workBudget) (*routeLabelBoxes, error) {
	index := &routeLabelBoxes{includesLabels: includeLabels}
	grid := false
	addBox := func(n *layoutgraph.Node, ownerEdge *layoutgraph.Edge, containerTitle bool, box geo.Box) {
		index.nodes = append(index.nodes, n)
		index.ownerEdges = append(index.ownerEdges, ownerEdge)
		index.isContainerTitle = append(index.isContainerTitle, containerTitle)
		index.boxes = append(index.boxes, box)
		index.bounds = append(index.bounds, makeRouteLabelBoxBounds(box))
	}
	for _, n := range nodes {
		if guard != nil {
			if err := guard.step(); err != nil {
				return nil, err
			}
		}
		if n == nil || n.IsInvisible {
			continue
		}
		grid = grid || n.GridCell
		if includeLabels {
			if box, ok := nodeLabelObstacleBox(n); ok {
				addBox(n, nil, hasPlacedContainerInsideTitle(n), box)
			}
		}
		if n.HasIconDecoration() && n.Icon.Position.IsOutside() {
			size := n.IconSize(n.Icon.Position)
			addBox(n, nil, false, geo.Box{
				TopLeft: n.IconTopLeft(n.Icon.Position, size, size),
				Width:   size,
				Height:  size,
			})
		}
	}
	index.edgeBoxStart = len(index.boxes)
	if includeLabels {
		for _, e := range existingEdges {
			if guard != nil {
				if err := guard.step(); err != nil {
					return nil, err
				}
			}
			if e == nil || e.IsInvisible || !hasCompleteEdgeRoute(e) {
				continue
			}
			if l := e.Label; l != nil && l.Position != label.Unset && l.Width > 0 && l.Height > 0 &&
				(l.Text != "" || l.StaticIcon.Position != label.Unset) {
				if tl := e.RenderedLabelTopLeft(); tl != nil {
					addBox(nil, e, false, geo.Box{
						TopLeft: tl,
						Width:   e.Label.Width,
						Height:  e.Label.Height,
					})
				}
			}
			if e.SourceArrowheadLabel != nil {
				if pal := labeling.PositionArrowheadLabel(e, false, e.Points); pal != nil && pal.Box.TopLeft != nil {
					addBox(nil, e, false, pal.Box)
				}
			}
			if e.TargetArrowheadLabel != nil {
				if pal := labeling.PositionArrowheadLabel(e, true, e.Points); pal != nil && pal.Box.TopLeft != nil {
					addBox(nil, e, false, pal.Box)
				}
			}
		}
	}
	if grid && len(edges) > 0 && len(index.bounds) >= layoutgraph.MinIndexedGridNodes {
		if err := index.groupBounds(guard); err != nil {
			return nil, err
		}
	}
	if len(index.boxes) > 0 {
		index.edges = edges
		index.spans = make([]routeLabelHitSpan, len(edges))
		for i := range index.spans {
			index.spans[i].count = -1
		}
	}
	return index, nil
}

func (index *routeLabelBoxes) edgeLabelBoxes() []geo.Box {
	if index == nil || index.edgeBoxStart >= len(index.boxes) {
		return nil
	}
	return index.boxes[index.edgeBoxStart:]
}

func (index *routeLabelBoxes) isContainerInsideTitle(boxIndex int) bool {
	return index != nil && boxIndex >= 0 && boxIndex < len(index.isContainerTitle) && index.isContainerTitle[boxIndex]
}

func (index *routeLabelBoxes) appliesTo(boxIndex int, gEdge *layoutgraph.Edge) bool {
	if gEdge == nil {
		return true
	}
	if n := index.nodes[boxIndex]; n != nil && (n == gEdge.From || n == gEdge.To) {
		return false
	}
	if owner := index.ownerEdges[boxIndex]; owner != nil && owner == gEdge {
		return false
	}
	return true
}

func (index *routeLabelBoxes) segmentLabelHitCount(first, second *geo.Point, gEdge *layoutgraph.Edge, start int, includeContainerTitles bool, guard workBudget) (int, error) {
	if index == nil || first == nil || second == nil {
		return 0, nil
	}
	if includeContainerTitles && start > 0 {
		start = 0
	}
	if start >= len(index.boxes) {
		return 0, nil
	}
	// A nested grid can have thousands of titles. Use the same spatial
	// index as OVG steps for full-range queries on a chosen route. These
	// temporary segments must not go into the OVG edge cache.
	if start == 0 && len(index.blocks) > 0 {
		var local [4]int32
		hits, work := index.appendHits(local[:0], &OVGEdge{From: NewOVGNode(first), To: NewOVGNode(second)})
		if guard != nil {
			if err := guard.add(uint64(work + len(hits))); err != nil {
				return 0, err
			}
		}
		count := 0
		for _, hit := range hits {
			i := int(hit)
			if (!includeContainerTitles || i >= index.edgeBoxStart || index.isContainerInsideTitle(i)) && index.appliesTo(i, gEdge) {
				count++
			}
		}
		return count, nil
	}
	minX, maxX := math.Min(first.X, second.X), math.Max(first.X, second.X)
	minY, maxY := math.Min(first.Y, second.Y), math.Max(first.Y, second.Y)
	hits := 0
	for i := start; i < len(index.boxes); i++ {
		if guard != nil {
			if err := guard.step(); err != nil {
				return 0, err
			}
		}
		if includeContainerTitles && i < index.edgeBoxStart && !index.isContainerInsideTitle(i) {
			continue
		}
		bounds := &index.bounds[i]
		if !bounds.valid || !index.appliesTo(i, gEdge) {
			continue
		}
		if maxX < bounds.left || bounds.right < minX || maxY < bounds.top || bounds.bottom < minY {
			continue
		}
		if segmentIntersectsBox(first, second, &index.boxes[i]) {
			hits++
		}
	}
	return hits, nil
}

func (index *routeLabelBoxes) segmentEdgeLabelHitCount(first, second *geo.Point, gEdge *layoutgraph.Edge, guard workBudget) (int, error) {
	return index.segmentLabelHitCount(first, second, gEdge, index.edgeBoxStart, false, guard)
}

func (index *routeLabelBoxes) routeIntersectsLabels(ovgNodes []*OVGNode, gEdge *layoutgraph.Edge, start int, includeContainerTitles bool, guard workBudget) (bool, error) {
	if includeContainerTitles && start > 0 {
		start = 0
	}
	if index == nil || start >= len(index.boxes) || len(ovgNodes) < 4 {
		return false, nil
	}
	for i := 1; i+1 < len(ovgNodes)-1; i++ {
		if guard != nil {
			if err := guard.step(); err != nil {
				return false, err
			}
		}
		if ovgNodes[i] == nil || ovgNodes[i+1] == nil {
			continue
		}
		hits, err := index.segmentLabelHitCount(ovgNodes[i].Point, ovgNodes[i+1].Point, gEdge, start, includeContainerTitles, guard)
		if err != nil {
			return false, err
		}
		if hits > 0 {
			return true, nil
		}
	}
	return false, nil
}

// routeIntersectsEdgeLabel reports whether any drawn segment of an OVG route
// [sourceCenter, sourcePort, ..., targetPort, targetCenter] intersects a
// pre-existing edge-label box applicable to gEdge.
func (index *routeLabelBoxes) routeIntersectsEdgeLabel(ovgNodes []*OVGNode, gEdge *layoutgraph.Edge, guard workBudget) (bool, error) {
	return index.routeIntersectsLabels(ovgNodes, gEdge, index.edgeBoxStart, false, guard)
}

// routeIntersectsEdgeOrContainerTitle reports whether any drawn segment of an
// OVG route [sourceCenter, sourcePort, ..., targetPort, targetCenter]
// intersects a pre-existing edge-label box or a visible placed container inside
// title applicable to gEdge.
func (index *routeLabelBoxes) routeIntersectsEdgeOrContainerTitle(ovgNodes []*OVGNode, gEdge *layoutgraph.Edge, guard workBudget) (bool, error) {
	return index.routeIntersectsLabels(ovgNodes, gEdge, index.edgeBoxStart, true, guard)
}

// routeIntersectsAnyLabel reports whether any drawn segment of an OVG route
// intersects any placed node/container label or pre-existing edge-label box
// applicable to gEdge.
func (index *routeLabelBoxes) routeIntersectsAnyLabel(ovgNodes []*OVGNode, gEdge *layoutgraph.Edge, guard workBudget) (bool, error) {
	return index.routeIntersectsLabels(ovgNodes, gEdge, 0, false, guard)
}

func (index *routeLabelBoxes) pointsEdgeLabelHitCount(points []*geo.Point, gEdge *layoutgraph.Edge, guard workBudget) (int, error) {
	if index == nil || index.edgeBoxStart >= len(index.boxes) || len(points) < 2 {
		return 0, nil
	}
	total := 0
	for i := 0; i+1 < len(points); i++ {
		if guard != nil {
			if err := guard.step(); err != nil {
				return 0, err
			}
		}
		hits, err := index.segmentEdgeLabelHitCount(points[i], points[i+1], gEdge, guard)
		if err != nil {
			return 0, err
		}
		total += hits
	}
	return total, nil
}

// hitsFor returns box indices in insertion order and the number of
// comparisons made on a cache miss. A cache hit costs one lookup.
func (index *routeLabelBoxes) hitsFor(e *OVGEdge) ([]int32, int) {
	if i := int(e.index); i < len(index.edges) && index.edges[i] == e {
		span := &index.spans[i]
		if span.count >= 0 {
			end := span.start + span.count
			return index.pool[span.start:end:end], 1
		}
		start := len(index.pool)
		var work int
		index.pool, work = index.appendHits(index.pool, e)
		*span = routeLabelHitSpan{start: int32(start), count: int32(len(index.pool) - start)}
		return index.pool[start:len(index.pool):len(index.pool)], work
	}
	if hits, ok := index.other[e]; ok {
		return hits, 1
	}
	if index.other == nil {
		index.other = make(map[*OVGEdge][]int32)
	}
	hits, work := index.appendHits(nil, e)
	index.other[e] = hits
	return hits, work
}

func (index *routeLabelBoxes) appendHits(hits []int32, e *OVGEdge) ([]int32, int) {
	first, second := e.From.Point, e.To.Point
	if first == nil || second == nil {
		return hits, len(index.boxes)
	}
	minX, maxX := math.Min(first.X, second.X), math.Max(first.X, second.X)
	minY, maxY := math.Min(first.Y, second.Y), math.Max(first.Y, second.Y)
	misses := func(b *routeLabelBoxBounds) bool {
		return !b.valid || maxX < b.left || b.right < minX || maxY < b.top || b.bottom < minY
	}
	work := len(index.blocks)
	for i := 0; i < len(index.boxes); {
		end := len(index.boxes)
		if len(index.blocks) > 0 {
			end = min(end, i+gridBlockSize)
			b := &index.blocks[i/gridBlockSize]
			if maxX < b.Left || b.Right < minX || maxY < b.Top || b.Bottom < minY {
				i = end
				continue
			}
		}
		work += end - i
		for ; i < end; i++ {
			if !misses(&index.bounds[i]) && segmentIntersectsBox(first, second, &index.boxes[i]) {
				hits = append(hits, int32(i))
			}
		}
	}
	return hits, work
}
