package hierarchy

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// CurveClearance counts crossings and hits on labels and shapes,
// and measures wire along the sampled curves. As in
// deconflictDenseEdgeLabels, labels stay at their rendered positions.
func CurveClearance(g *layoutgraph.Graph) (crossings int64, labels, boxes int, wire float64) {
	previous := make([][]geo.Point, 0, len(g.Edges))
	for _, e := range g.Edges {
		pts := sampleRoute(e.Points, e.IsCurve)
		for i := 1; i < len(pts); i++ {
			wire += math.Hypot(pts[i].X-pts[i-1].X, pts[i].Y-pts[i-1].Y)
		}
		for _, o := range g.Edges {
			if e != o && o.Label != nil && curveHitsBox(pts, o.RenderedLabelTopLeft(), o.Label.Width, o.Label.Height) {
				labels++
			}
		}
		for _, n := range g.Nodes {
			if n.IsInvisible || n == e.From || n == e.To {
				continue
			}
			if n.IsContainer() {
				if n.Label != nil && curveHitsBox(pts, n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height), n.Label.Width, n.Label.Height) {
					labels++
				}
				if e.From.IsDescendantOf(n) || e.To.IsDescendantOf(n) {
					continue
				}
			}
			if curveHitsBox(pts, n.TopLeft, n.Width, n.Height) {
				boxes++
			}
		}
		for i := range previous {
			if curvePairIntersects(pts, previous[i]) {
				crossings++
			}
		}
		previous = append(previous, pts)
	}
	return
}

// Count each pair once, including a contact on a sampled vertex. A strict
// segment intersection there would discard both halves of a real crossing.
// Two connections meeting at their common port do not cross.
func curvePairIntersects(a, b []geo.Point) bool {
	for i := 1; i < len(a); i++ {
		for j := 1; j < len(b); j++ {
			if !layoutgraph.SegmentsCross(&a[i-1], &a[i], &b[j-1], &b[j]) {
				continue
			}
			if i == 1 && (j == 1 && a[0] == b[0] || j == len(b)-1 && a[0] == b[j]) ||
				i == len(a)-1 && (j == 1 && a[i] == b[0] || j == len(b)-1 && a[i] == b[j]) {
				continue
			}
			return true
		}
	}
	return false
}

func curveHitsBox(pts []geo.Point, p *geo.Point, w, h float64) bool {
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if segHitsBoxCU(cuPt{a.X, a.Y}, cuPt{b.X, b.Y}, p.X+0.01, p.X+w-0.01, p.Y+0.01, p.Y+h-0.01) {
			return true
		}
	}
	return false
}
