package d2talalayout

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// rankedPair is a ranked connection (hierarchy.RankedConnections), given as
// its two ends in the order the scope's direction puts them.
type rankedPair struct{ first, second *layoutgraph.Node }

// gap is how far along axis the second shape starts past the end of the first.
func (p rankedPair) gap(axis int) float64 {
	if axis == 0 {
		return p.second.TopLeft.X - p.first.TopLeft.X - p.first.Width
	}
	return p.second.TopLeft.Y - p.first.TopLeft.Y - p.first.Height
}

// forwardRankedPairs lists the ranked connections whose flow runs along axis
// and that already run forward. Later passes may change the gap between such
// shapes, but in a scope the author ranked they must not reverse the order.
// Only the ends are held: the frames around them may still slide beside each
// other, since the connection runs forward all the same.
func forwardRankedPairs(g *layoutgraph.Graph, axis int) []rankedPair {
	var pairs []rankedPair
	for _, c := range hierarchy.RankedConnections(g) {
		if c.Direction.IsHorizontal() != (axis == 0) {
			continue
		}
		p := rankedPair{c.From, c.To}
		if c.Direction == geo.Left || c.Direction == geo.Top {
			p = rankedPair{c.To, c.From}
		}
		if p.gap(axis) >= 0 {
			pairs = append(pairs, p)
		}
	}
	return pairs
}
