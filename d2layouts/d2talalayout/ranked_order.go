package d2talalayout

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// rankedPair is a one-way connection in a scope the source ranks with
// shape: hierarchy, given as its two ends in the order the scope's direction
// puts them.
type rankedPair struct{ first, second *layoutgraph.Node }

// gap is how far along axis the second shape starts past the end of the first.
func (p rankedPair) gap(axis int) float64 {
	if axis == 0 {
		return p.second.TopLeft.X - p.first.TopLeft.X - p.first.Width
	}
	return p.second.TopLeft.Y - p.first.TopLeft.Y - p.first.Height
}

// rankedScopes lists the scopes whose source writes shape: hierarchy, with 0
// for the root. It reads the keyword, not the ranks: a layout trial ranks
// other scopes of its own copy for a while, and those promise nothing.
func rankedScopes(g *layoutgraph.Graph) map[layoutgraph.EntityID]bool {
	ranked := make(map[layoutgraph.EntityID]bool)
	if g.HasHierarchyKeyword(nil) {
		ranked[0] = true
	}
	for _, n := range g.Nodes {
		if g.HasHierarchyKeyword(n) {
			ranked[n.ID] = true
		}
	}
	return ranked
}

// forwardRankedPairs lists the pairs in the ranked scopes whose flow runs
// along axis and that already run forward. Later passes may change the gap
// between such shapes, but in a scope the author ranked they must not reverse
// the order. Only the ends are held: the frames around them may still slide
// beside each other, since the connection runs forward all the same.
func forwardRankedPairs(g *layoutgraph.Graph, axis int, ranked map[layoutgraph.EntityID]bool) []rankedPair {
	if len(ranked) == 0 {
		return nil
	}
	var pairs []rankedPair
	for _, e := range g.Edges {
		from, to, ok := e.DirectedEndpoints()
		if !ok {
			continue
		}
		scope := from.NearestSharedAncestor(to)
		direction := g.Direction(scope)
		if !ranked[scope.IDValue()] || direction.IsHorizontal() != (axis == 0) {
			continue
		}
		if direction == geo.Left || direction == geo.Top {
			from, to = to, from
		}
		// A loop, or a connection to a shape inside the other end, has a
		// negative gap.
		if p := (rankedPair{from, to}); p.gap(axis) >= 0 {
			pairs = append(pairs, p)
		}
	}
	return pairs
}
