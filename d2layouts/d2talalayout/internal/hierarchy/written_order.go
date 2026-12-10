package hierarchy

import (
	"cmp"
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
)

type writtenOrderKey struct{}

// WithWrittenOrder ranks the undirected connections of g, a -- b, as a -> b
// would be ranked when the scope that holds both ends has the hierarchy
// keyword. The arrows keep their priority: such a connection never turns an
// arrow, and when it closes a cycle with the arrows it is the one turned.
// Among themselves, the connection written first wins. The keyword is the
// one the source writes (HasHierarchyKeyword), so a trial that forces ranks
// on other scopes does not change which connections qualify. The ranking
// finds the connections again by ID in the graphs it is given, nested and
// compound proxies included.
func WithWrittenOrder(ctx context.Context, g *layoutgraph.Graph) context.Context {
	var order map[layoutgraph.EntityID]int
	for i, e := range g.Edges {
		if e.HasSourceArrow() || e.HasTargetArrow() || e.IsLoop() {
			continue
		}
		if scope, ok := sharedScope(e.From, e.To); ok && g.HasHierarchyKeyword(scope) {
			if order == nil {
				order = make(map[layoutgraph.EntityID]int)
			}
			order[e.ID] = i
		}
	}
	if order == nil {
		return ctx
	}
	return context.WithValue(ctx, writtenOrderKey{}, order)
}

// writtenOrders maps each connection ranked in written order to its place in
// the source.
func writtenOrders(ctx context.Context) map[layoutgraph.EntityID]int {
	order, _ := ctx.Value(writtenOrderKey{}).(map[layoutgraph.EntityID]int)
	return order
}

// HasWrittenOrder reports whether ctx ranks any connection in written order.
func HasWrittenOrder(ctx context.Context) bool {
	return len(writtenOrders(ctx)) > 0
}

// sharedScope returns the innermost container that holds both a and b, nil
// for the diagram, and false when one of them holds the other.
func sharedScope(a, b *layoutgraph.Node) (*layoutgraph.Node, bool) {
	above := make(map[*layoutgraph.Node]bool)
	for c := a.Container; c != nil; c = c.Container {
		above[c] = true
	}
	if above[b] {
		return nil, false
	}
	for c := b.Container; c != nil; c = c.Container {
		if c == a {
			return nil, false
		}
		if above[c] {
			return c, true
		}
	}
	return nil, true
}

// orientWritten adds the connections that rank in written order to dag,
// which holds the arrows of the same graph with their cycles broken: each
// runs from its first end to its second unless dag already leads from the
// second to the first, and then that connection alone is turned. nodes maps
// graph nodes to dag nodes, and order holds the place of each connection in
// the source.
//
// It keeps a topological order of dag and searches only when a connection
// runs against it, and then only the nodes between its ends in that order
// (the dynamic topological sort of Pearce and Kelly), so a source written in
// the direction it flows costs no search.
func orientWritten(dag *layoutgraph.Graph, nodes map[*layoutgraph.Node]*layoutgraph.Node, edges []*layoutgraph.Edge, order map[layoutgraph.EntityID]int, guard *limits.WorkGuard) error {
	if err := chargeHierarchySort(guard, len(edges)); err != nil {
		return err
	}
	xsort.Func(edges, func(a, b *layoutgraph.Edge) int {
		return cmp.Compare(order[a.ID], order[b.ID])
	})
	place, err := topologicalOrder(dag, guard)
	if err != nil {
		return err
	}
	w := writtenSearch{place: place, seen: make(map[*layoutgraph.Node]bool), guard: guard}
	byPlace := func(a, b *layoutgraph.Node) int {
		return cmp.Compare(place[a], place[b])
	}
	var ahead, behind []*layoutgraph.Node
	var slots []int
	for _, e := range edges {
		from, to := nodes[e.From], nodes[e.To]
		if place[from] > place[to] {
			// The nodes that to leads to before from's place. Reaching from
			// means the connection closes a cycle.
			clear(w.seen)
			var cycle bool
			if ahead, cycle, err = w.reach(to, from, true, place[to], place[from], ahead); err != nil {
				return err
			}
			if cycle {
				connectRanked(dag, to, from)
				continue
			}
			// The nodes that lead to from after to's place move, in their
			// order, before the nodes that to leads to.
			if behind, _, err = w.reach(from, nil, false, place[to], place[from], behind); err != nil {
				return err
			}
			if err := chargeHierarchySort(guard, 2*(len(ahead)+len(behind))); err != nil {
				return err
			}
			xsort.Func(ahead, byPlace)
			xsort.Func(behind, byPlace)
			moved := append(behind, ahead...)
			slots = slots[:0]
			for _, n := range moved {
				slots = append(slots, place[n])
			}
			xsort.Ordered(slots)
			for i, n := range moved {
				place[n] = slots[i]
			}
		}
		connectRanked(dag, from, to)
	}
	return nil
}

// connectRanked adds the ranking edge from -> to to dag.
func connectRanked(dag *layoutgraph.Graph, from, to *layoutgraph.Node) {
	e := dag.Connect(from, to)
	e.SourceArrowhead = layoutgraph.NoArrowhead
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
}

type writtenSearch struct {
	place map[*layoutgraph.Node]int
	seen  map[*layoutgraph.Node]bool
	stack []*layoutgraph.Node
	guard *limits.WorkGuard
}

// reach replaces found with start and the nodes reached from it, along the
// edges of the DAG when forward and against them otherwise, through nodes
// placed from lo to hi. It stops and reports true on reaching stop.
func (w *writtenSearch) reach(start, stop *layoutgraph.Node, forward bool, lo, hi int, found []*layoutgraph.Node) ([]*layoutgraph.Node, bool, error) {
	w.seen[start] = true
	w.stack = append(w.stack[:0], start)
	found = append(found[:0], start)
	for len(w.stack) > 0 {
		n := w.stack[len(w.stack)-1]
		w.stack = w.stack[:len(w.stack)-1]
		for _, e := range n.Edges {
			if err := w.guard.Step(); err != nil {
				return found, false, err
			}
			next := e.To
			if !forward {
				next = e.From
			}
			if next == n || w.seen[next] || w.place[next] < lo || w.place[next] > hi {
				continue
			}
			if next == stop {
				return found, true, nil
			}
			w.seen[next] = true
			w.stack = append(w.stack, next)
			found = append(found, next)
		}
	}
	return found, false, nil
}
