package hierarchy

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// CurveParallelLabelLanes keeps the room the ordinary router made for
// captions between the same pair of shapes. Spreading ports over their
// shared face again can pull the lines back through each other's captions.
// Only used in a trial that checks the resulting curves against obstacles.
func CurveParallelLabelLanes(g *layoutgraph.Graph) {
	pairs := make(map[densePairKey][]*layoutgraph.Edge)
	for _, e := range g.Edges {
		key := densePairKey{min(e.From.ID, e.To.ID), max(e.From.ID, e.To.ID)}
		pairs[key] = append(pairs[key], e)
	}
	for _, group := range pairs {
		if len(group) < 2 {
			continue
		}
		labeled := false
		for _, e := range group {
			labeled = labeled || e.Label != nil
		}
		if !labeled {
			continue
		}
		for _, e := range group {
			if pts := roundedRoute(e.Points, 48, func(a, c1, c2, b, p *geo.Point) bool { return true }); len(pts) >= 4 {
				e.Points, e.IsCurve = pts, true
			}
		}
	}
}

// CurveClearance counts the labels and shapes each curve passes through,
// and measures wire along the sampled curves. As in
// deconflictDenseEdgeLabels, labels stay at their rendered positions.
func CurveClearance(g *layoutgraph.Graph) (labels, boxes int, wire float64) {
	for _, e := range g.Edges {
		pts := sampleRoute(e.Points, e.IsCurve)
		for i := 1; i < len(pts); i++ {
			wire += math.Hypot(pts[i].X-pts[i-1].X, pts[i].Y-pts[i-1].Y)
		}
		hits := func(p *geo.Point, w, h float64) bool {
			for i := 1; i < len(pts); i++ {
				a, b := pts[i-1], pts[i]
				if segHitsBoxCU(cuPt{a.X, a.Y}, cuPt{b.X, b.Y}, p.X+0.01, p.X+w-0.01, p.Y+0.01, p.Y+h-0.01) {
					return true
				}
			}
			return false
		}
		for _, o := range g.Edges {
			if e != o && o.Label != nil && hits(o.RenderedLabelTopLeft(), o.Label.Width, o.Label.Height) {
				labels++
			}
		}
		for _, n := range g.Nodes {
			if n.IsInvisible || n == e.From || n == e.To {
				continue
			}
			if n.IsContainer() {
				if n.Label != nil && hits(n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height), n.Label.Width, n.Label.Height) {
					labels++
				}
				if e.From.IsDescendantOf(n) || e.To.IsDescendantOf(n) {
					continue
				}
			}
			if hits(n.TopLeft, n.Width, n.Height) {
				boxes++
			}
		}
	}
	return
}
