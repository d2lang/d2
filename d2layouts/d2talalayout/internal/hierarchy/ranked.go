package hierarchy

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// RankedConnection is a connection that a scope with shape: hierarchy ranks:
// a one-way connection whose ends lie in two different children of the
// lowest scope that holds them both, where the source writes the keyword on
// that scope (Graph.HasHierarchyKeyword). A loop, and a connection between a
// container and what it holds, rank in no scope. The bound placement's ranks
// (BoundRanks) and the final spacing passes, which keep such connections
// forward, read this one list.
type RankedConnection struct {
	From, To           *layoutgraph.Node // the tail and the head
	FromBlock, ToBlock *layoutgraph.Node // the children of Scope that hold them
	Scope              *layoutgraph.Node // nil for the diagram
	// Direction is the scope's written direction, or down when it has none.
	Direction geo.Orientation
}

// RankedConnections lists the ranked connections of g in the order of its
// connections. It reads the keyword, not the ranks: a layout trial ranks
// other scopes of its own copy for a while, and those promise nothing.
func RankedConnections(g *layoutgraph.Graph) []RankedConnection {
	written := g.HasHierarchyKeyword(nil)
	for _, n := range g.Nodes {
		written = written || g.HasHierarchyKeyword(n)
	}
	if !written {
		return nil
	}
	var ranked []RankedConnection
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok {
			continue
		}
		scope, from, to, ok := blockEnds(a, b)
		if !ok || !g.HasHierarchyKeyword(scope) {
			continue
		}
		dir := g.Direction(scope)
		if dir == geo.NONE {
			dir = geo.Bottom
		}
		ranked = append(ranked, RankedConnection{From: a, To: b, FromBlock: from, ToBlock: to, Scope: scope, Direction: dir})
	}
	return ranked
}

// blockEnds returns the lowest scope that holds both a and b and the two
// children of that scope that hold them. It fails when a and b are one shape
// or one holds the other.
func blockEnds(a, b *layoutgraph.Node) (scope, from, to *layoutgraph.Node, ok bool) {
	if a == b || a.IsDescendantOf(b) || b.IsDescendantOf(a) {
		return nil, nil, nil, false
	}
	scope = a.NearestSharedAncestor(b)
	from, to = childOf(a, scope), childOf(b, scope)
	return scope, from, to, from != nil && to != nil && from != to
}

// childOf returns the child of scope that is n or holds n.
func childOf(n, scope *layoutgraph.Node) *layoutgraph.Node {
	for depth := 0; n != nil && n.Container != scope; depth++ {
		if depth >= layoutgraph.MaxTopologyDepth {
			return nil
		}
		n = n.Container
	}
	return n
}
