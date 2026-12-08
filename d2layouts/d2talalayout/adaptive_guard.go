package d2talalayout

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
)

// The line-clearance model does not include the full silhouette of an
// oversize marker. Do not move nearby runs or boxes into its wings.
func hasWideMarkers(e *layoutgraph.Edge) bool {
	_, stroke := finishMarkers(e, 1)
	for _, m := range []layoutgraph.Arrowhead{e.SourceArrowhead, e.TargetArrowhead} {
		w, h := d2target.Arrowhead(m).Dimensions(stroke)
		if max(w, h) > 32 {
			return true
		}
	}
	return false
}

// Equal offsets at a single elbow do not ensure that the two branches
// of a fan are still reflections. Check the complete paths including the
// far ends, which may belong to different nested frames.
func preservesMirroredBranches(before, after *layoutgraph.Graph) bool {
	index := make(map[*layoutgraph.Edge]int, len(before.Edges))
	for i, e := range before.Edges {
		index[e] = i
	}
	mirrored := func(n *layoutgraph.Node, a, b *layoutgraph.Edge, axis int) bool {
		if len(a.Points) != len(b.Points) {
			return false
		}
		center := groupCenter(n, axis)
		for j, p := range a.Points {
			x, y := runPoint(p, axis)
			u, v := runPoint(b.Points[j], axis)
			if math.Abs(x+u-2*center) > 1.001 || math.Abs(y-v) > 1.001 {
				return false
			}
		}
		return true
	}
	for i, n := range before.Nodes {
		for j, a := range n.Edges {
			if a.IsInvisible || a.From == a.To {
				continue
			}
			for _, b := range n.Edges[:j] {
				if b.IsInvisible || b.From == b.To || (a.From == n) != (b.From == n) {
					continue
				}
				for axis := range 2 {
					if mirrored(n, a, b, axis) && !mirrored(after.Nodes[i], after.Edges[index[a]], after.Edges[index[b]], axis) {
						return false
					}
				}
			}
		}
	}
	return true
}
