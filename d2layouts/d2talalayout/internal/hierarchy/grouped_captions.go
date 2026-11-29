package hierarchy

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const handoffCaptionInset = 2 * label.PADDING

// Captions belong in the open channel between the panels. Try its center
// first, then sample towards the sides on the caption's own straight wire.
// The panel boundaries protect all descendants, including their titles.
func placeHandoffCaptions(g *layoutgraph.Graph, panels [2]*layoutgraph.Node) bool {
	left, right := panels[0], panels[1]
	if left.TopLeft.X > right.TopLeft.X {
		left, right = right, left
	}
	lo, hi := left.TopLeft.X+left.Width+handoffCaptionInset, right.TopLeft.X-handoffCaptionInset
	var placed []geo.Box
	clear := func(e *layoutgraph.Edge) bool {
		p := e.LabelTopLeft(e.Label.Position, e.Label.Width, e.Label.Height)
		if p == nil || p.X < lo || p.X+e.Label.Width > hi {
			return false
		}
		box := geo.NewBox(p, e.Label.Width, e.Label.Height)
		for _, other := range g.Edges {
			if other != e && box.Intersects(*geo.NewSegment(other.Points[0], other.Points[1]), label.PADDING) {
				return false
			}
		}
		padded := geo.NewBox(geo.NewPoint(p.X-label.PADDING, p.Y-label.PADDING), box.Width+2*label.PADDING, box.Height+2*label.PADDING)
		for _, prev := range placed {
			if padded.Overlaps(prev) {
				return false
			}
		}
		placed = append(placed, *box)
		return true
	}
	for _, e := range g.Edges {
		if e.Label != nil && e.Label.PositionFixed() && !clear(e) {
			return false
		}
	}
	for _, e := range g.Edges {
		if e.Label == nil || e.Label.PositionFixed() {
			continue
		}
		start, end := lo+e.Label.Width/2, hi-e.Label.Width/2
		if start > end {
			return false
		}
		positioned := false
		for _, pos := range [...]label.Position{label.UnlockedMiddle, label.UnlockedTop, label.UnlockedBottom} {
			e.Label.Position, e.LabelPercentage = pos, .5
			p := e.LabelTopLeft(pos, e.Label.Width, e.Label.Height)
			center := p.X + e.Label.Width/2
			for _, fraction := range [...]float64{.5, .375, .625, .25, .75, .125, .875, 0, 1} {
				x := start + fraction*(end-start)
				e.LabelPercentage = .5 + (x-center)/(e.Points[1].X-e.Points[0].X)
				if e.LabelPercentage > 0 && e.LabelPercentage < 1 && clear(e) {
					positioned = true
					break
				}
			}
			if positioned {
				break
			}
		}
		if !positioned {
			return false
		}
	}
	return true
}
