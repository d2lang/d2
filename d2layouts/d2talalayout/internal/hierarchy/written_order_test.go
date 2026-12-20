package hierarchy

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func connectWritten(g *layoutgraph.Graph, from, to *layoutgraph.Node, sourceArrow, targetArrow bool) *layoutgraph.Edge {
	e := g.Connect(from, to)
	e.ID = layoutgraph.EntityID(len(g.Edges))
	if sourceArrow {
		e.SourceArrowhead = layoutgraph.TriangleArrowhead
	}
	if targetArrow {
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	return e
}

func TestWithWrittenOrderFollowsTheKeywordScope(t *testing.T) {
	g := layoutgraph.NewGraph()
	node := func(id layoutgraph.EntityID, container *layoutgraph.Node) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, 10, 10)
		g.AddNewNodeToContainer(container, n)
		return n
	}
	a, b := node(1, nil), node(2, nil)
	plain, ranked := node(3, nil), node(4, nil)
	ranked.HierarchyKeyword = true
	ranked.ForceHierarchy = true
	// A trial that ranks a scope without the keyword does not make its
	// connections follow the written order.
	plain.ForceHierarchy = true
	p1, p2 := node(5, plain), node(6, plain)
	r1, r2 := node(7, ranked), node(8, ranked)

	inRoot := connectWritten(g, a, b, false, false)
	connectWritten(g, p1, p2, false, false)
	inRanked := connectWritten(g, r1, r2, false, false)
	across := connectWritten(g, p1, r1, false, false)
	connectWritten(g, a, b, false, true)
	connectWritten(g, a, b, true, false)
	connectWritten(g, a, b, true, true)
	connectWritten(g, ranked, r1, false, false)
	connectWritten(g, a, a, false, false)

	for _, root := range []bool{false, true} {
		g.RootHierarchyKeyword = root
		// Only the keyword counts, whatever ranks the root is given.
		g.IsRootHierarchy = !root
		want := map[layoutgraph.EntityID]int{inRanked.ID: 2}
		if root {
			want[inRoot.ID] = 0
			want[across.ID] = 3
		}
		got := writtenOrders(WithWrittenOrder(t.Context(), g))
		if len(got) != len(want) {
			t.Fatalf("root keyword %v: written order %v, want %v", root, got, want)
		}
		for id, place := range want {
			if got[id] != place {
				t.Fatalf("root keyword %v: written order %v, want %v", root, got, want)
			}
		}
	}
	g.RootHierarchyKeyword = false
	g.IsRootHierarchy = true
	ranked.HierarchyKeyword = false
	if ctx := t.Context(); WithWrittenOrder(ctx, g) != ctx {
		t.Fatal("a graph without the keyword must leave the context as it is, whatever its scopes rank")
	}
}

// The arrows keep the directions the ranking gives them without the
// undirected connections. Each undirected connection then runs from its first
// end to its second unless the arrows and the connections written before it
// lead from the second end to the first.
func TestMakeSimpleDAGRanksUndirectedInWrittenOrder(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	for trial := range 2000 {
		g := layoutgraph.NewGraph()
		g.IsRootHierarchy = true
		g.RootHierarchyKeyword = true
		nodes := make([]*layoutgraph.Node, 2+random.Intn(14))
		for i := range nodes {
			nodes[i] = layoutgraph.NewNode(layoutgraph.EntityID(i+1), 10, 10)
			g.AddNewNodeToContainer(nil, nodes[i])
		}
		for range random.Intn(4 * len(nodes)) {
			from, to := nodes[random.Intn(len(nodes))], nodes[random.Intn(len(nodes))]
			if from == to {
				continue
			}
			arrow := random.Intn(3) == 0
			connectWritten(g, from, to, false, arrow)
		}
		// IDs in another order than the source.
		for i, place := range random.Perm(len(g.Edges)) {
			g.Edges[i].ID = layoutgraph.EntityID(place + 1)
		}

		// The arrows as the ranking orients them on their own.
		without := mustMakeSimpleDAG(t, context.Background(), g)
		type pair struct{ from, to layoutgraph.EntityID }
		oriented := make(map[pair]bool)
		for _, e := range without.Edges {
			oriented[pair{e.From.ID, e.To.ID}] = true
		}
		next := make(map[layoutgraph.EntityID][]layoutgraph.EntityID)
		want := make(map[pair]bool)
		add := func(p pair) {
			if !want[p] {
				want[p] = true
				next[p.from] = append(next[p.from], p.to)
			}
		}
		for _, e := range g.Edges {
			if e.IsDirected() {
				p := pair{e.From.ID, e.To.ID}
				if !oriented[p] {
					p = pair{p.to, p.from}
				}
				add(p)
			}
		}
		leads := func(from, to layoutgraph.EntityID) bool {
			seen := map[layoutgraph.EntityID]bool{from: true}
			stack := []layoutgraph.EntityID{from}
			for len(stack) > 0 {
				n := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if n == to {
					return true
				}
				for _, m := range next[n] {
					if !seen[m] {
						seen[m] = true
						stack = append(stack, m)
					}
				}
			}
			return false
		}
		for _, e := range g.Edges {
			if !e.IsDirected() {
				if leads(e.To.ID, e.From.ID) {
					add(pair{e.To.ID, e.From.ID})
				} else {
					add(pair{e.From.ID, e.To.ID})
				}
			}
		}

		dag := mustMakeSimpleDAG(t, WithWrittenOrder(context.Background(), g), g)
		got := make(map[pair]bool)
		for _, e := range dag.Edges {
			got[pair{e.From.ID, e.To.ID}] = true
		}
		if len(got) != len(want) {
			t.Fatalf("trial %d: DAG has %d pairs, want %d", trial, len(got), len(want))
		}
		for p := range want {
			if !got[p] {
				t.Fatalf("trial %d: DAG lacks %d -> %d", trial, p.from, p.to)
			}
		}
	}
}

func TestDirectedScopeDAGsRankUndirectedInWrittenOrder(t *testing.T) {
	// a -> b, b -- c, c -- a, c -- d: the arrow stays, c -- a closes a cycle
	// with it and the line before it, and is turned.
	g := layoutgraph.NewGraph()
	g.IsRootHierarchy = true
	g.RootHierarchyKeyword = true
	nodes := make([]*layoutgraph.Node, 4)
	for i := range nodes {
		nodes[i] = layoutgraph.NewNode(layoutgraph.EntityID(i+1), 10, 10)
		g.AddNewNodeToContainer(nil, nodes[i])
	}
	a, b, c, d := nodes[0], nodes[1], nodes[2], nodes[3]
	connectWritten(g, a, b, false, true)
	connectWritten(g, b, c, false, false)
	connectWritten(g, c, a, false, false)
	connectWritten(g, c, d, false, false)
	want := [][2]*layoutgraph.Node{{a, b}, {b, c}, {a, c}, {c, d}}

	ctx := WithWrittenOrder(t.Context(), g)
	guard, err := limits.NewWorkGuard(ctx, "TestDirectedScopeDAGsRankUndirectedInWrittenOrder", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	p := &directedScopePlacer{g: g, guard: guard}
	authored, _, _, _, err := p.makeAuthoringOrderDAGWeighted(ctx, g, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	minimal, _, _, err := p.makeMinFASDAGWeighted(ctx, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, dag := range map[string]*layoutgraph.Graph{"authoring order": authored, "minimum feedback": minimal} {
		has := make(map[[2]layoutgraph.EntityID]bool)
		for _, e := range dag.Edges {
			has[[2]layoutgraph.EntityID{e.From.ID, e.To.ID}] = true
		}
		for _, w := range want {
			if !has[[2]layoutgraph.EntityID{w[0].ID, w[1].ID}] {
				t.Errorf("%s DAG lacks %d -> %d: %v", name, w[0].ID, w[1].ID, has)
			}
		}
	}
}

// Nested placement ranks the children of a keyworded scope on a proxy graph
// that keeps the connections' IDs, so they rank in written order there too.
// It is the route for a diagram that holds a container with connections of
// its own, which the flat ranking leaves unranked.
func TestPlaceNestedRanksUndirectedInWrittenOrder(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy = true
			g.RootHierarchyKeyword = true
			g.Directions[nil] = dir
			a, b, c := add(nil, 60, 40), add(nil, 60, 40), add(nil, 60, 40)
			frame := add(nil, 400, 400)
			first, last := add(frame, 60, 60), add(frame, 60, 60)
			connectWritten(g, first, last, false, true)
			// Written against the order of the IDs.
			lines := [][2]*layoutgraph.Node{{last, c}, {c, b}, {b, a}}
			for _, l := range lines {
				connectWritten(g, l[0], l[1], false, false)
			}
			changed, _, err := PlaceNested(WithWrittenOrder(t.Context(), g), g, order, map[*layoutgraph.Node]bool{}, true)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			for _, l := range lines {
				from, to := l[0], l[1]
				if from == last {
					from = frame
				}
				gap := map[geo.Orientation]float64{
					geo.Right:  to.TopLeft.X - from.TopLeft.X - from.Width,
					geo.Left:   from.TopLeft.X - to.TopLeft.X - to.Width,
					geo.Bottom: to.TopLeft.Y - from.TopLeft.Y - from.Height,
					geo.Top:    from.TopLeft.Y - to.TopLeft.Y - to.Height,
				}[dir]
				if gap < 0 {
					t.Errorf("%d -- %d runs against the written order: gap %v", l[0].ID, l[1].ID, gap)
				}
			}
		})
	}
}
