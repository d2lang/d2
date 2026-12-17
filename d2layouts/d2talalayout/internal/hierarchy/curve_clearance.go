package hierarchy

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labelgeom"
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

// LabelHits counts the labels of a drawing that something covers, by kind,
// with a margin of a few pixels so that what only meets a label does not
// count.
type LabelHits struct {
	// Text counts the connection labels whose text touches a shape, a
	// container it is not inside, another connection's label or another
	// connection's stroke, and Icons those whose icon touches one of the
	// first three, each label once; StruckIcons counts the strokes through
	// such an icon.
	Text, Icons, StruckIcons int
	// Titles counts the strokes through container labels.
	Titles int
	// Ends counts the curved strokes through other connections' arrowhead
	// labels; Outside those through the labels and icons that other shapes
	// than the connection's ends carry outside them or on their border, and
	// OwnOutside those through its ends' own. quality.Inspect counts the
	// straight strokes through them.
	Ends, Outside, OwnOutside int
}

// CurveLabelCollisions counts what covers the labels of g, as LabelHits says.
// CurveClearance also counts strokes through connection and container labels,
// but in one count, and the whole box of a label drawn with an icon.
func CurveLabelCollisions(g *layoutgraph.Graph) (hits LabelHits) {
	type box struct{ x0, y0, x1, y1 float64 }
	none := box{1, 1, 0, 0}
	empty := func(b box) bool { return b.x1 <= b.x0 || b.y1 <= b.y0 }
	inset := func(b box, m float64) box { return box{b.x0 + m, b.y0 + m, b.x1 - m, b.y1 - m} }
	meets := func(a, b box) bool { return a.x0 < b.x1 && b.x0 < a.x1 && a.y0 < b.y1 && b.y0 < a.y1 }
	struck := func(pts []geo.Point, b box) bool {
		return !empty(b) && curveHitsBox(pts, geo.NewPoint(b.x0, b.y0), b.x1-b.x0, b.y1-b.y0)
	}
	sized := func(p *geo.Point, w, h float64) box {
		if p == nil || w <= 0 || h <= 0 {
			return none
		}
		return box{p.X, p.Y, p.X + w, p.Y + h}
	}
	var edges []*layoutgraph.Edge
	var strokes [][]geo.Point
	var labelBoxes []box
	for _, e := range g.Edges {
		if e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		b := none
		if e.Label != nil && e.Label.Width > 0 && e.Label.Height > 0 {
			b = sized(e.RenderedLabelTopLeft(), e.Label.Width, e.Label.Height)
		}
		edges = append(edges, e)
		// Finely, so that a stroke a few pixels deep in a label is not
		// lost in the chords of a curve.
		strokes = append(strokes, sampleRouteSteps(e.Points, e.IsCurve, 32))
		labelBoxes = append(labelBoxes, b)
	}
	// boxed reports whether part of the label of edges[i] touches a shape, a
	// container that the part is not inside, or another label, and crossed
	// how many other connections' strokes run through it.
	boxed := func(i int, part box) bool {
		if empty(part) {
			return false
		}
		for _, n := range g.Nodes {
			if n.IsInvisible {
				continue
			}
			shape := box{n.TopLeft.X, n.TopLeft.Y, n.TopLeft.X + n.Width, n.TopLeft.Y + n.Height}
			inside := n.IsContainer() && part.x0 >= shape.x0-0.5 && part.y0 >= shape.y0-0.5 && part.x1 <= shape.x1+0.5 && part.y1 <= shape.y1+0.5
			if !inside && meets(inset(part, 2), inset(shape, 2)) {
				return true
			}
		}
		for j, o := range labelBoxes {
			if j != i && !empty(o) && meets(inset(part, 2), inset(o, 2)) {
				return true
			}
		}
		return false
	}
	crossed := func(i int, part box) (n int) {
		for j := range edges {
			if j != i && struck(strokes[j], inset(part, 3)) {
				n++
			}
		}
		return n
	}
	for i, e := range edges {
		for _, n := range g.Nodes {
			if n.IsInvisible || n == e.From || n == e.To || !n.IsContainer() || n.Label == nil {
				continue
			}
			if curveHitsBox(strokes[i], n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height), n.Label.Width, n.Label.Height) {
				hits.Titles++
			}
		}
		if lb := labelBoxes[i]; !empty(lb) {
			// A label drawn with an icon has the square icon at its left and
			// the text after a gap, both centered across its height, as
			// Connection.GetIconPosition draws them.
			text, icon := lb, none
			if s := e.Label.StaticIcon; s != (layoutgraph.StaticIcon{}) {
				if e.Label.Text == "" {
					text, icon = none, lb
				} else {
					left, extra := float64(s.Left), float64(s.ExtraHeight)/2
					size, mid := left-labelgeom.IconLabelGap, (lb.y0+lb.y1)/2
					text, icon = box{lb.x0 + left, lb.y0 + extra, lb.x1, lb.y1 - extra}, box{lb.x0, mid - size/2, lb.x0 + size, mid + size/2}
				}
			}
			if boxed(i, text) || crossed(i, text) > 0 {
				hits.Text++
			}
			if boxed(i, icon) {
				hits.Icons++
			}
			hits.StruckIcons += crossed(i, icon)
		}
		if !e.IsCurve {
			continue
		}
		for j, o := range edges {
			if j == i {
				continue
			}
			if l := o.SourceArrowheadLabel; l != nil && struck(strokes[i], inset(sized(o.ArrowheadLabelTopLeft(o.Points, false), l.Width, l.Height), 2)) {
				hits.Ends++
			}
			if l := o.TargetArrowheadLabel; l != nil && struck(strokes[i], inset(sized(o.ArrowheadLabelTopLeft(o.Points, true), l.Width, l.Height), 2)) {
				hits.Ends++
			}
		}
		for _, n := range g.Nodes {
			if n.IsInvisible || n.IsContainer() {
				continue
			}
			count := &hits.Outside
			if n == e.From || n == e.To {
				count = &hits.OwnOutside
			}
			if l := n.Label; l != nil && (l.Position.IsOutside() || l.Position.IsBorder()) &&
				struck(strokes[i], inset(sized(n.LabelTopLeft(l.Position, l.Width, l.Height), l.Width, l.Height), 2)) {
				*count++
			}
			if ic := n.Icon; ic != nil && !n.IsImage() && (ic.Position.IsOutside() || ic.Position.IsBorder()) {
				size := n.IconSize(ic.Position)
				if struck(strokes[i], inset(sized(n.IconTopLeft(ic.Position, size, size), size, size), 2)) {
					*count++
				}
			}
		}
	}
	return hits
}
