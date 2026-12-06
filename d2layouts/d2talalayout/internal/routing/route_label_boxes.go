package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// routeLabelBoxes holds the node-label obstacles of one router's searches.
// Route flavors search concurrently against a shared graph that no flavor
// mutates, so a node's label box is the same in every search of a router.
// Each search avoids the boxes of every labelled node except the edge's
// endpoints; the per-edge intersection lists below are computed once for all
// labelled nodes and filtered per search.
type routeLabelBoxes struct {
	includesLabels bool
	nodes          []*layoutgraph.Node
	boxes          []geo.Box
	bounds         []routeLabelBoxBounds
	// edges is the OVG's edge list; spans, indexed like it, locate each
	// edge's hit list (the indices of the boxes segmentIntersectsBox reports
	// for it, in node order) in pool once computed.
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

func newRouteLabelBoxes(nodes []*layoutgraph.Node, edges []*OVGEdge, includeLabels bool) *routeLabelBoxes {
	index := &routeLabelBoxes{includesLabels: includeLabels}
	addBox := func(n *layoutgraph.Node, box geo.Box) {
		var bounds routeLabelBoxBounds
		if box.TopLeft != nil {
			bounds = routeLabelBoxBounds{
				left:   math.Min(box.TopLeft.X, box.TopLeft.X+box.Width),
				right:  math.Max(box.TopLeft.X, box.TopLeft.X+box.Width),
				top:    math.Min(box.TopLeft.Y, box.TopLeft.Y+box.Height),
				bottom: math.Max(box.TopLeft.Y, box.TopLeft.Y+box.Height),
				valid:  true,
			}
		}
		index.nodes = append(index.nodes, n)
		index.boxes = append(index.boxes, box)
		index.bounds = append(index.bounds, bounds)
	}
	for _, n := range nodes {
		if includeLabels && n.Label != nil && n.Label.Text != "" {
			addBox(n, geo.Box{
				TopLeft: n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height),
				Width:   n.Label.Width,
				Height:  n.Label.Height,
			})
		}
		if n.HasIconDecoration() && n.Icon.Position.IsOutside() {
			size := n.IconSize(n.Icon.Position)
			addBox(n, geo.Box{
				TopLeft: n.IconTopLeft(n.Icon.Position, size, size),
				Width:   size,
				Height:  size,
			})
		}
	}
	if len(index.boxes) > 0 {
		index.edges = edges
		index.spans = make([]routeLabelHitSpan, len(edges))
		for i := range index.spans {
			index.spans[i].count = -1
		}
	}
	return index
}

// hitsFor returns the indices of the boxes e intersects according to
// segmentIntersectsBox, along with whether the list had to be computed on this
// call (cache miss) versus served from the per-edge cache. A box failing
// segmentIntersectsBox's own bounding-box rejection, computed from the same
// values, is skipped without the call.
func (index *routeLabelBoxes) hitsFor(e *OVGEdge) ([]int32, bool) {
	if i := int(e.index); i < len(index.edges) && index.edges[i] == e {
		span := &index.spans[i]
		if span.count >= 0 {
			end := span.start + span.count
			return index.pool[span.start:end:end], false
		}
		start := len(index.pool)
		index.pool = index.appendHits(index.pool, e)
		*span = routeLabelHitSpan{start: int32(start), count: int32(len(index.pool) - start)}
		return index.pool[start:len(index.pool):len(index.pool)], true
	}
	if hits, ok := index.other[e]; ok {
		return hits, false
	}
	if index.other == nil {
		index.other = make(map[*OVGEdge][]int32)
	}
	hits := index.appendHits(nil, e)
	index.other[e] = hits
	return hits, true
}

func (index *routeLabelBoxes) appendHits(hits []int32, e *OVGEdge) []int32 {
	first, second := e.From.Point, e.To.Point
	if first == nil || second == nil {
		return hits
	}
	minX, maxX := math.Min(first.X, second.X), math.Max(first.X, second.X)
	minY, maxY := math.Min(first.Y, second.Y), math.Max(first.Y, second.Y)
	for i := range index.boxes {
		bounds := &index.bounds[i]
		if !bounds.valid {
			continue
		}
		if maxX < bounds.left || bounds.right < minX || maxY < bounds.top || bounds.bottom < minY {
			continue
		}
		if segmentIntersectsBox(first, second, &index.boxes[i]) {
			hits = append(hits, int32(i))
		}
	}
	return hits
}
