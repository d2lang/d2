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

// ConnectionsOver counts the connections that run, or have a label, over box.
func ConnectionsOver(g *layoutgraph.Graph, box geo.Box) int {
	n := 0
	for _, e := range g.Edges {
		if e.IsInvisible || !nearBox(e, box) {
			continue
		}
		hit := curveHitsBox(sampleRoute(e.Points, e.IsCurve), box.TopLeft, box.Width, box.Height)
		for i, l := range connectionLabels(e) {
			if l == nil || hit {
				continue
			}
			var tl *geo.Point
			if i == 0 {
				tl = e.RenderedLabelTopLeft()
			} else {
				tl = e.ArrowheadLabelTopLeft(e.Points, i == 2)
			}
			hit = box.Overlaps(geo.Box{TopLeft: tl, Width: l.Width, Height: l.Height})
		}
		if hit {
			n++
		}
	}
	return n
}

func connectionLabels(e *layoutgraph.Edge) [3]*layoutgraph.Label {
	return [...]*layoutgraph.Label{e.Label, e.SourceArrowheadLabel, e.TargetArrowheadLabel}
}

// nearBox is a quick check for whether e or a label of it may touch box. A
// curve stays within the bounds of its control points, and a label lies close
// to the line.
func nearBox(e *layoutgraph.Edge, box geo.Box) bool {
	pad := 0.
	for _, l := range connectionLabels(e) {
		if l != nil {
			pad = max(pad, l.Width+l.Height+20)
		}
	}
	var left, right, above, below bool
	for _, p := range e.Points {
		left = left || p.X <= box.TopLeft.X+box.Width+pad
		right = right || p.X >= box.TopLeft.X-pad
		above = above || p.Y <= box.TopLeft.Y+box.Height+pad
		below = below || p.Y >= box.TopLeft.Y-pad
	}
	return left && right && above && below
}

// TouchedConnections scores the connections that a routed self-loop or its
// label meets. An arrow that passes within 10 px of the loop, the width of an
// arrowhead, counts as two. The loop of another shape can still move, so it
// counts as one, and only where the two look joined.
func TouchedConnections(g *layoutgraph.Graph, loop *layoutgraph.Edge) int {
	n, pad := 0, 10.
	if loop.Label != nil {
		pad += loop.Label.Width + loop.Label.Height
	}
	tl, br := geo.Route(loop.Points).GetBoundingBox()
	around := geo.Box{TopLeft: geo.NewPoint(tl.X-pad, tl.Y-pad), Width: br.X - tl.X + 2*pad, Height: br.Y - tl.Y + 2*pad}
	for _, e := range g.Edges {
		if e.IsLoop() && e.From == loop.From || e.IsInvisible || !nearBox(e, around) {
			continue
		}
		gap, weight := 10., 2
		if e.IsLoop() {
			gap, weight = 2, 1
		}
		pts, path := sampleRoute(e.Points, e.IsCurve), sampleRoute(loop.Points, false)
		if loop.Label != nil && curveHitsBox(pts, loop.RenderedLabelTopLeft(), loop.Label.Width, loop.Label.Height) ||
			e.Label != nil && curveHitsBox(path, e.RenderedLabelTopLeft(), e.Label.Width, e.Label.Height) {
			n += weight
			continue
		}
		for i := 1; i < len(path); i++ {
			a, b := path[i-1], path[i]
			if curveHitsBox(pts, geo.NewPoint(min(a.X, b.X)-gap, min(a.Y, b.Y)-gap), math.Abs(a.X-b.X)+2*gap, math.Abs(a.Y-b.Y)+2*gap) {
				n += weight
				break
			}
		}
	}
	return n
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
