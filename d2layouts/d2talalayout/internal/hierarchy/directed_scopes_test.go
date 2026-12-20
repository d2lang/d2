package hierarchy

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestMakeMinFASDAGNeutralEdgesInCycle(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 80, 50)
	b := layoutgraph.NewNode(2, 80, 50)
	c := layoutgraph.NewNode(3, 80, 50)
	for i, n := range []*layoutgraph.Node{a, b, c} {
		n.TopLeft = geo.NewPoint(float64(i)*120, 0)
		g.AddNewNodeToContainer(nil, n)
	}
	eAB := g.Connect(a, b)
	eAB.TargetArrowhead = layoutgraph.TriangleArrowhead
	eBC := g.Connect(b, c)
	eBC.TargetArrowhead = layoutgraph.TriangleArrowhead
	eCA := g.Connect(c, a)
	eCA.TargetArrowhead = layoutgraph.TriangleArrowhead
	// Undirected and bidirectional neutral edges in the same cycle must also be
	// added to the FAS DAG instead of being silently dropped by a dead branch.
	eUndir := g.Connect(a, c)
	eUndir.SourceArrowhead = layoutgraph.NoArrowhead
	eUndir.TargetArrowhead = layoutgraph.NoArrowhead
	eBidir := g.Connect(b, a)
	eBidir.SourceArrowhead = layoutgraph.TriangleArrowhead
	eBidir.TargetArrowhead = layoutgraph.TriangleArrowhead

	guard, err := limits.NewWorkGuard(t.Context(), "TestMinFAS", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	placer := &directedScopePlacer{
		g:         g,
		declOrder: map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2},
		guard:     guard,
	}
	dag, backEdges, err := placer.makeMinFASDAG(t.Context(), g)
	if err != nil {
		t.Fatalf("makeMinFASDAG returned error: %v", err)
	}
	if backEdges != 1 {
		t.Fatalf("backEdges = %d, want 1 for a 3-cycle", backEdges)
	}
	if len(dag.Edges) == 0 {
		t.Fatalf("expected non-empty DAG edges")
	}
	// Verify the returned graph is strictly acyclic by checking all edges point
	// strictly forward in some topological order.
	inDeg := make(map[*layoutgraph.Node]int, len(dag.Nodes))
	for _, e := range dag.Edges {
		inDeg[e.To]++
	}
	queue := make([]*layoutgraph.Node, 0, len(dag.Nodes))
	for _, n := range dag.Nodes {
		if inDeg[n] == 0 {
			queue = append(queue, n)
		}
	}
	visited := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visited++
		for _, e := range u.Edges {
			if e.From != u {
				continue
			}
			inDeg[e.To]--
			if inDeg[e.To] == 0 {
				queue = append(queue, e.To)
			}
		}
	}
	if visited != len(dag.Nodes) {
		t.Fatalf("makeMinFASDAG produced a cycle: topo visited %d/%d nodes", visited, len(dag.Nodes))
	}
}

func TestMakeMinFASDAGWeightedPrefersHeavyForwardBundle(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	server := g.AddNode(layoutgraph.NewNode(1, 100, 60))
	client := g.AddNode(layoutgraph.NewNode(2, 100, 60))
	hooks := g.AddNode(layoutgraph.NewNode(3, 100, 60))
	ui := g.AddNode(layoutgraph.NewNode(4, 100, 60))

	addDir := func(u, v *layoutgraph.Node) {
		e := g.Connect(u, v)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	// Modeled after lion_reader_frontend where client is declared before hooks,
	// yet hooks->client carries 3 distinct leaf edges vs ui->hooks carrying 2.
	addDir(server, client)
	addDir(server, hooks)
	addDir(hooks, server)
	addDir(hooks, client)
	addDir(client, ui)
	addDir(ui, hooks)

	pairWeights := map[directedNodePair]int{
		{server, client}: 1,
		{server, hooks}:  2,
		{hooks, server}:  1,
		{hooks, client}:  3,
		{client, ui}:     3,
		{ui, hooks}:      2,
	}

	guard, err := limits.NewWorkGuard(t.Context(), "TestWeightedFAS", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	placer := &directedScopePlacer{
		g:         g,
		declOrder: map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3},
		guard:     guard,
	}

	h, ok, err := placer.rankDirectedComponentWeighted(t.Context(), g, pairWeights)
	if err != nil {
		t.Fatalf("rankDirectedComponentWeighted error: %v", err)
	}
	if !ok || h == nil {
		t.Fatal("expected valid hierarchy from weighted FAS")
	}
	lvl := h.Levels()
	if !(lvl[server] < lvl[hooks] && lvl[hooks] < lvl[client] && lvl[client] < lvl[ui]) {
		t.Fatalf("expected server < hooks < client < ui, got levels server=%d hooks=%d client=%d ui=%d",
			lvl[server], lvl[hooks], lvl[client], lvl[ui])
	}
}

func TestBuildDirectedPairWeightsDeduplicatesIdenticalLeafPairsAndCaps(t *testing.T) {
	t.Parallel()

	a := layoutgraph.NewNode(1, 50, 50)
	b := layoutgraph.NewNode(2, 50, 50)
	c := layoutgraph.NewNode(3, 50, 50)
	orig := map[directedNodePair]map[[2]layoutgraph.EntityID]struct{}{
		// 5 duplicate arrows between the same two leaves collapse to 1 pair.
		{b, a}: {
			{20, 10}: {},
		},
		// 6 distinct leaf pairs between a and b are capped at maxDirectedPairWeight (4).
		{a, b}: {
			{10, 20}: {}, {10, 21}: {}, {11, 20}: {}, {11, 21}: {}, {12, 20}: {}, {12, 21}: {},
		},
		// 2 distinct leaf pairs between b and c stay 2.
		{b, c}: {
			{20, 30}: {}, {21, 31}: {},
		},
	}
	w := buildDirectedPairWeights(orig)
	if w[directedNodePair{b, a}] != 1 {
		t.Fatalf("duplicate return arc weight = %d, want 1", w[directedNodePair{b, a}])
	}
	if w[directedNodePair{a, b}] != maxDirectedPairWeight {
		t.Fatalf("capped forward bundle weight = %d, want %d", w[directedNodePair{a, b}], maxDirectedPairWeight)
	}
	if w[directedNodePair{b, c}] != 2 {
		t.Fatalf("2-pair bundle weight = %d, want 2", w[directedNodePair{b, c}])
	}
}

func TestMakeMinFASDAGWeighted1OptMutualTwoCycle(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	// Decl order [n2, n0, n1, n3, n4] causes greedy ELS to tie-break on n2 and
	// produce [n2, n3, n4, n1, n0] (backWeight=5), forcing weighted 1-opt to move
	// n0 across the mutual 2-cycle n0<->n1 to [n0, n2, n3, n4, n1] (backWeight=4).
	n2 := g.AddNode(layoutgraph.NewNode(2, 60, 40))
	n0 := g.AddNode(layoutgraph.NewNode(0, 60, 40))
	n1 := g.AddNode(layoutgraph.NewNode(1, 60, 40))
	n3 := g.AddNode(layoutgraph.NewNode(3, 60, 40))
	n4 := g.AddNode(layoutgraph.NewNode(4, 60, 40))

	weights := make(map[directedNodePair]int)
	addDir := func(u, v *layoutgraph.Node, w int) {
		e := g.Connect(u, v)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		weights[directedNodePair{u, v}] = w
	}
	addDir(n0, n1, 1)
	addDir(n1, n0, 3)
	addDir(n0, n2, 4)
	addDir(n2, n1, 1)
	addDir(n2, n3, 4)
	addDir(n3, n1, 1)
	addDir(n3, n4, 4)
	addDir(n4, n0, 1)
	addDir(n4, n1, 1)

	guard, err := limits.NewWorkGuard(t.Context(), "TestWeighted1Opt", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	placer := &directedScopePlacer{
		g:         g,
		declOrder: map[layoutgraph.EntityID]int{2: 0, 0: 1, 1: 2, 3: 3, 4: 4},
		guard:     guard,
	}

	dag, backCount, backWeight, err := placer.makeMinFASDAGWeighted(t.Context(), g, weights)
	if err != nil {
		t.Fatalf("makeMinFASDAGWeighted error: %v", err)
	}
	if backCount != 2 || backWeight != 4 {
		t.Fatalf("got backCount=%d backWeight=%d, want 2 and 4 after 1-opt move", backCount, backWeight)
	}
	topo, err := topologicalOrder(dag, guard)
	if err != nil {
		t.Fatalf("topologicalOrder error: %v", err)
	}
	if len(topo) != len(dag.Nodes) {
		t.Fatalf("expected acyclic DAG with %d nodes, got %d", len(dag.Nodes), len(topo))
	}
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(dag.Nodes))
	for _, n := range dag.Nodes {
		byID[n.ID] = n
	}
	if !(topo[byID[0]] < topo[byID[2]] && topo[byID[2]] < topo[byID[3]] && topo[byID[3]] < topo[byID[4]] && topo[byID[4]] < topo[byID[1]]) {
		t.Fatalf("expected topo order n0 < n2 < n3 < n4 < n1, got %v", topo)
	}
}

func TestRankDirectedComponentWeightedWithSourcesGuard(t *testing.T) {
	t.Parallel()

	addDir := func(g *layoutgraph.Graph, weights map[directedNodePair]int, u, v *layoutgraph.Node, w int) {
		e := g.Connect(u, v)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		weights[directedNodePair{u, v}] = w
	}

	t.Run("adopts FAS when true source feeds cycle with heavy back-bundle", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		s := g.AddNode(layoutgraph.NewNode(1, 60, 40))
		b := g.AddNode(layoutgraph.NewNode(2, 60, 40))
		a := g.AddNode(layoutgraph.NewNode(3, 60, 40))
		w := make(map[directedNodePair]int)
		// Authoring DFS visits s -> b -> a, reversing a->b (weight 4).
		// FAS orders s -> a -> b, reversing b->a (weight 1): saves 3 weight with same backPairs=1.
		addDir(g, w, s, b, 1)
		addDir(g, w, s, a, 1)
		addDir(g, w, b, a, 1)
		addDir(g, w, a, b, 4)

		guard, err := limits.NewWorkGuard(t.Context(), "TestSourcesAdopt", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		placer := &directedScopePlacer{g: g, declOrder: map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2}, guard: guard}
		h, ok, err := placer.rankDirectedComponentWeighted(t.Context(), g, w)
		if err != nil || !ok {
			t.Fatalf("rankDirectedComponentWeighted failed: ok=%v err=%v", ok, err)
		}
		lvl := h.Levels()
		if !(lvl[s] < lvl[a] && lvl[a] < lvl[b]) {
			t.Fatalf("expected FAS order s < a < b, got s=%d a=%d b=%d", lvl[s], lvl[a], lvl[b])
		}
	})

	t.Run("keeps authoring DFS when FAS would increase unique back-pairs", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		s := g.AddNode(layoutgraph.NewNode(1, 60, 40))
		a := g.AddNode(layoutgraph.NewNode(2, 60, 40))
		b := g.AddNode(layoutgraph.NewNode(3, 60, 40))
		c := g.AddNode(layoutgraph.NewNode(4, 60, 40))
		w := make(map[directedNodePair]int)
		// Authoring DFS: s -> a -> b -> c with c -> a (weight 4, backPairs=1).
		// Putting c before a saves weight (4 -> 2) only by turning BOTH a->c (1)
		// and b->c (1) backward (backPairs=2 > 1), so source-anchored DFS is kept.
		addDir(g, w, s, a, 1)
		addDir(g, w, a, b, 1)
		addDir(g, w, a, c, 1)
		addDir(g, w, b, c, 1)
		addDir(g, w, c, a, 4)

		guard, err := limits.NewWorkGuard(t.Context(), "TestSourcesKeepDFS", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		placer := &directedScopePlacer{g: g, declOrder: map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3}, guard: guard}
		h, ok, err := placer.rankDirectedComponentWeighted(t.Context(), g, w)
		if err != nil || !ok {
			t.Fatalf("rankDirectedComponentWeighted failed: ok=%v err=%v", ok, err)
		}
		lvl := h.Levels()
		if !(lvl[s] < lvl[a] && lvl[a] < lvl[b] && lvl[b] < lvl[c]) {
			t.Fatalf("expected DFS order s < a < b < c, got s=%d a=%d b=%d c=%d", lvl[s], lvl[a], lvl[b], lvl[c])
		}
	})
}

func TestRankScopeChildrenWeightedAndDeclOrder(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	cMid := g.AddNode(layoutgraph.NewNode(1, 120, 80))
	cMid.SetContainer(true)
	cSink := g.AddNode(layoutgraph.NewNode(2, 120, 80))
	cSink.SetContainer(true)
	cSrc := g.AddNode(layoutgraph.NewNode(3, 120, 80))
	cSrc.SetContainer(true)

	m1, m2 := g.AddNode(layoutgraph.NewNode(11, 40, 30)), g.AddNode(layoutgraph.NewNode(12, 40, 30))
	k1, k2 := g.AddNode(layoutgraph.NewNode(21, 40, 30)), g.AddNode(layoutgraph.NewNode(22, 40, 30))
	s1, s2 := g.AddNode(layoutgraph.NewNode(31, 40, 30)), g.AddNode(layoutgraph.NewNode(32, 40, 30))
	g.AddNodeToContainer(nil, cMid)
	g.AddNodeToContainer(nil, cSink)
	g.AddNodeToContainer(nil, cSrc)
	g.AddNodeToContainer(cMid, m1)
	g.AddNodeToContainer(cMid, m2)
	g.AddNodeToContainer(cSink, k1)
	g.AddNodeToContainer(cSink, k2)
	g.AddNodeToContainer(cSrc, s1)
	g.AddNodeToContainer(cSrc, s2)

	var scopeEdges []*layoutgraph.Edge
	addRev := func(to, from *layoutgraph.Node) {
		// Reverse arrow: to <- from (logical from -> to)
		e := g.Connect(to, from)
		e.SourceArrowhead = layoutgraph.TriangleArrowhead
		e.TargetArrowhead = layoutgraph.NoArrowhead
		scopeEdges = append(scopeEdges, e)
	}
	addFwd := func(from, to *layoutgraph.Node) {
		e := g.Connect(from, to)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		scopeEdges = append(scopeEdges, e)
	}
	// 2 distinct leaf edges src -> mid (using <- syntax), 2 distinct mid -> sink,
	// and 4 duplicate parallel feedback arrows between the SAME two leaves k1 -> s1.
	addRev(m1, s1)
	addRev(m2, s2)
	addFwd(m1, k1)
	addFwd(m2, k2)
	for range 4 {
		addFwd(k1, s1)
	}

	guard, err := limits.NewWorkGuard(t.Context(), "TestRankScopeChildren", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	decl := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2}
	ranks, err := rankScopeChildren(t.Context(), []*layoutgraph.Node{cMid, cSink, cSrc}, scopeEdges, func(n, scope *layoutgraph.Node) *layoutgraph.Node {
		for cur := n; cur != nil; cur = cur.Container {
			if cur.Container == scope {
				return cur
			}
		}
		return nil
	}, nil, decl, guard)
	if err != nil {
		t.Fatalf("rankScopeChildren error: %v", err)
	}
	if !(ranks[cSrc] < ranks[cMid] && ranks[cMid] < ranks[cSink]) {
		t.Fatalf("expected weighted ranks src < mid < sink, got src=%d mid=%d sink=%d",
			ranks[cSrc], ranks[cMid], ranks[cSink])
	}
}

func TestCanSafelyReflectContainerGuards(t *testing.T) {
	makeBase := func() (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		c := layoutgraph.NewNode(1, 300, 200)
		c.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, c)
		a := layoutgraph.NewNode(2, 80, 50)
		a.TopLeft = geo.NewPoint(20, 40)
		g.AddNewNodeToContainer(c, a)
		b := layoutgraph.NewNode(3, 80, 50)
		b.TopLeft = geo.NewPoint(160, 40)
		g.AddNewNodeToContainer(c, b)
		return g, c, a, b
	}

	t.Run("plain_symmetric_allowed", func(t *testing.T) {
		g, c, _, _ := makeBase()
		if !canSafelyReflectContainer(g, c, nil) {
			t.Fatalf("expected plain symmetric undirected container to be reflectable")
		}
	})

	t.Run("nested_directed_container_rejected", func(t *testing.T) {
		g, c, a, _ := makeBase()
		inner := layoutgraph.NewNode(4, 40, 30)
		inner.TopLeft = geo.NewPoint(30, 45)
		g.AddNewNodeToContainer(a, inner)
		g.Directions[a] = geo.Bottom
		if canSafelyReflectContainer(g, c, nil) {
			t.Fatalf("container with nested directed sub-container must not be reflected")
		}
	})

	t.Run("authored_near_rejected", func(t *testing.T) {
		g, c, a, _ := makeBase()
		if canSafelyReflectContainer(g, c, map[layoutgraph.EntityID]bool{a.ID: true}) {
			t.Fatalf("container with authored near child must not be reflected")
		}
	})

	t.Run("3d_multiple_or_loop_rejected", func(t *testing.T) {
		g1, c1, a1, _ := makeBase()
		a1.Is3D = true
		if canSafelyReflectContainer(g1, c1, nil) {
			t.Fatalf("container with 3D child must not be reflected")
		}
		g2, c2, a2, _ := makeBase()
		a2.IsMultiple = true
		if canSafelyReflectContainer(g2, c2, nil) {
			t.Fatalf("container with multiple child must not be reflected")
		}
		g3, c3, a3, _ := makeBase()
		a3.LoopOffsets = map[geo.Orientation]float64{geo.Top: 20}
		if canSafelyReflectContainer(g3, c3, nil) {
			t.Fatalf("container with self-loop offsets must not be reflected")
		}
	})

	t.Run("outside_label_rejected", func(t *testing.T) {
		g, c, a, _ := makeBase()
		a.Label = &layoutgraph.Label{Text: "lbl", Position: label.OutsideBottomCenter, Width: 40, Height: 16}
		if canSafelyReflectContainer(g, c, nil) {
			t.Fatalf("container with outside label must not be reflected")
		}
	})

	t.Run("cluster_tree_or_icon_rejected", func(t *testing.T) {
		g1, c1, a1, _ := makeBase()
		a1.Cluster = &layoutgraph.Cluster{Nodes: []*layoutgraph.Node{a1}, Graph: g1}
		if canSafelyReflectContainer(g1, c1, nil) {
			t.Fatalf("container with clustered child must not be reflected")
		}
		g2, c2, a2, _ := makeBase()
		g2.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{a2: layoutgraph.NewTree(a2)}
		if canSafelyReflectContainer(g2, c2, nil) {
			t.Fatalf("container with tree member must not be reflected")
		}
		g3, c3, a3, _ := makeBase()
		g3.Trees = map[*layoutgraph.Node][]*layoutgraph.Tree{a3: {layoutgraph.NewTree(a3)}}
		if canSafelyReflectContainer(g3, c3, nil) {
			t.Fatalf("container with tree sentinel child must not be reflected")
		}
		g4, c4, _, _ := makeBase()
		g4.Trees = map[*layoutgraph.Node][]*layoutgraph.Tree{c4: {layoutgraph.NewTree(c4)}}
		if canSafelyReflectContainer(g4, c4, nil) {
			t.Fatalf("tree sentinel container must not be reflected")
		}
		g5, c5, a5, _ := makeBase()
		a5.Icon = &layoutgraph.Icon{Position: label.InsideTopLeft}
		if canSafelyReflectContainer(g5, c5, nil) {
			t.Fatalf("container with icon child must not be reflected")
		}
	})
}

func TestPlaceScopeAtomicRollbackPreservesPortBanks(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Right

	// Port-bank container with 2 edge-less children.
	bank := layoutgraph.NewNode(1, 220, 120)
	bank.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, bank)
	p1 := layoutgraph.NewNode(2, 60, 40)
	p1.TopLeft = geo.NewPoint(15, 25)
	g.AddNewNodeToContainer(bank, p1)
	p2 := layoutgraph.NewNode(3, 60, 40)
	p2.TopLeft = geo.NewPoint(125, 55)
	g.AddNewNodeToContainer(bank, p2)

	// Sibling with FixedTopLeft forces placeScope to bail out.
	fixed := layoutgraph.NewNode(4, 80, 50)
	fixed.TopLeft = geo.NewPoint(300, 10)
	fixed.FixedTopLeft = geo.NewPoint(300, 10)
	g.AddNewNodeToContainer(nil, fixed)
	e := g.Connect(p1, fixed)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead

	origP1 := *p1.TopLeft
	origP2 := *p2.TopLeft
	origBankW, origBankH := bank.Width, bank.Height

	changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatalf("PlaceDirectedScopes returned error: %v", err)
	}
	if changed {
		t.Fatalf("expected PlaceDirectedScopes to skip scope with FixedTopLeft sibling")
	}
	if *p1.TopLeft != origP1 || *p2.TopLeft != origP2 || bank.Width != origBankW || bank.Height != origBankH {
		t.Fatalf("aborted placeScope leaked port-bank mutation: p1=%v (want %v), p2=%v (want %v), bank=(%.0f,%.0f) (want %.0f,%.0f)",
			*p1.TopLeft, origP1, *p2.TopLeft, origP2, bank.Width, bank.Height, origBankW, origBankH)
	}
}

func TestDirectedBrandesKopfExactWidths(t *testing.T) {
	buildGraph := func() (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Bottom
		top := layoutgraph.NewNode(1, 80, 50)
		mid := layoutgraph.NewNode(2, 80, 50)
		wide := layoutgraph.NewNode(3, 500, 50)
		for _, n := range []*layoutgraph.Node{top, mid, wide} {
			n.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, n)
		}
		h := newHierarchyWithLevels(map[*layoutgraph.Node]int{top: 0, mid: 1, wide: 2})
		h.LevelCount = 3
		top.Hierarchy, mid.Hierarchy, wide.Hierarchy = h, h, h

		// Skip edge top -> wide inserts a narrow dummy at rank 1 aligned with wide.
		eSkip := g.Connect(top, wide)
		eSkip.TargetArrowhead = layoutgraph.TriangleArrowhead
		e1 := g.Connect(top, mid)
		e1.TargetArrowhead = layoutgraph.TriangleArrowhead
		e2 := g.Connect(mid, wide)
		e2.TargetArrowhead = layoutgraph.TriangleArrowhead
		return g, top, mid, wide
	}

	gDirected, topD, midD, wideD := buildGraph()
	if err := (Placement{DirectedMode: true}).Place(t.Context(), gDirected, nil); err != nil {
		t.Fatalf("directed Placement.Place failed: %v", err)
	}
	// Verify no overlaps and compact horizontal width (mid must not be pushed
	// half of wide's width away from the skip dummy).
	if math.Abs(midD.Center().X-topD.Center().X) > 220 {
		t.Fatalf("exact-width directed compaction pushed mid too far from top: topX=%.0f midX=%.0f wideW=%.0f",
			topD.Center().X, midD.Center().X, wideD.Width)
	}
	if midD.TopLeft.Y <= topD.TopLeft.Y+topD.Height || wideD.TopLeft.Y <= midD.TopLeft.Y+midD.Height {
		t.Fatalf("ranks out of order: top=%.0f mid=%.0f wide=%.0f", topD.TopLeft.Y, midD.TopLeft.Y, wideD.TopLeft.Y)
	}
}

func TestDirectedCrossingCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	g := layoutgraph.NewGraph()
	byLevel := map[int][]*placementNode{}
	for lvl := 0; lvl < 3; lvl++ {
		for j := 0; j < 4; j++ {
			id := layoutgraph.EntityID(lvl*10 + j + 1)
			n := layoutgraph.NewNode(id, 60, 40)
			g.AddNewNodeToContainer(nil, n)
			pn := newPlacementNode(lvl, n)
			byLevel[lvl] = append(byLevel[lvl], pn)
		}
	}
	initializeRanks(byLevel)
	for j := 0; j < 4; j++ {
		byLevel[1][j].connect(byLevel[0][(j+1)%4])
		byLevel[2][j].connect(byLevel[1][(j+2)%4])
	}
	err := optimizeDirectedCrossings(ctx, byLevel, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("optimizeDirectedCrossings with canceled ctx = %v, want context.Canceled", err)
	}
}

func TestPortBankClearsStaleLeafClustersAndRejectsLoops(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Right

	bank := layoutgraph.NewNode(1, 220, 120)
	bank.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, bank)
	p1 := layoutgraph.NewNode(2, 60, 40)
	p1.TopLeft = geo.NewPoint(15, 25)
	g.AddNewNodeToContainer(bank, p1)
	p2 := layoutgraph.NewNode(3, 60, 40)
	p2.TopLeft = geo.NewPoint(125, 25)
	g.AddNewNodeToContainer(bank, p2)

	dst := layoutgraph.NewNode(4, 80, 50)
	dst.TopLeft = geo.NewPoint(300, 30)
	g.AddNewNodeToContainer(nil, dst)
	e1 := g.Connect(p1, dst)
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := g.Connect(p2, dst)
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead

	vessel := layoutgraph.NewNode(100, 180, 50)
	vessel.SetClusterVessel(true)
	cl := &layoutgraph.Cluster{Vessel: vessel, Nodes: []*layoutgraph.Node{p1, p2}, Graph: g}
	g.Clusters[vessel] = cl
	p1.Cluster, p2.Cluster = cl, cl

	changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatalf("PlaceDirectedScopes returned error: %v", err)
	}
	if !changed {
		t.Fatalf("expected directed root scope with port bank to commit")
	}
	if p1.Cluster != nil || p2.Cluster != nil {
		t.Fatalf("expected repacked port-bank leaves to clear stale Cluster pointers")
	}
	if _, exists := g.Clusters[vessel]; exists {
		t.Fatalf("expected stale port-bank cluster record to be removed from g.Clusters")
	}

	// Verify leaves with self-loop offsets are rejected by isPortBankContainer.
	g2 := layoutgraph.NewGraph()
	g2.Directions[nil] = geo.Right
	bank2 := layoutgraph.NewNode(1, 220, 120)
	bank2.TopLeft = geo.NewPoint(0, 0)
	g2.AddNewNodeToContainer(nil, bank2)
	l1 := layoutgraph.NewNode(2, 60, 40)
	l1.TopLeft = geo.NewPoint(15, 25)
	l1.LoopOffsets = map[geo.Orientation]float64{geo.Top: 24}
	g2.AddNewNodeToContainer(bank2, l1)
	l2 := layoutgraph.NewNode(3, 60, 40)
	l2.TopLeft = geo.NewPoint(125, 25)
	g2.AddNewNodeToContainer(bank2, l2)
	dst2 := layoutgraph.NewNode(4, 80, 50)
	dst2.TopLeft = geo.NewPoint(300, 30)
	g2.AddNewNodeToContainer(nil, dst2)
	g2.Connect(l1, dst2).TargetArrowhead = layoutgraph.TriangleArrowhead
	g2.Connect(l2, dst2).TargetArrowhead = layoutgraph.TriangleArrowhead

	guard, err := limits.NewWorkGuard(t.Context(), "TestPortBankLoop", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	p := &directedScopePlacer{g: g2, guard: guard}
	isBank, err := p.isPortBankContainer(bank2, map[*layoutgraph.Node]bool{bank2: true, dst2: true})
	if err != nil {
		t.Fatalf("isPortBankContainer returned error: %v", err)
	}
	if isBank {
		t.Fatalf("isPortBankContainer must reject port-bank leaves with LoopOffsets")
	}
}

func TestVisitRefitSkipsFixedAndClearsChangedOnFullRollback(t *testing.T) {
	// Undirected outer container holds a FixedTopLeft sibling alongside an inner
	// directed container that wants to grow. Refitting must not move the fixed
	// sibling, and rolling back the only grown child must return changed == false.
	g := layoutgraph.NewGraph()
	outer := layoutgraph.NewNode(1, 400, 260)
	outer.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, outer)

	fixed := layoutgraph.NewNode(2, 80, 50)
	fixed.TopLeft = geo.NewPoint(20, 20)
	fixed.FixedTopLeft = geo.NewPoint(20, 20)
	g.AddNewNodeToContainer(outer, fixed)

	inner := layoutgraph.NewNode(3, 120, 90)
	inner.TopLeft = geo.NewPoint(130, 20)
	g.AddNewNodeToContainer(outer, inner)
	g.Directions[inner] = geo.Right

	a := layoutgraph.NewNode(4, 60, 40)
	a.TopLeft = geo.NewPoint(140, 30)
	b := layoutgraph.NewNode(5, 60, 40)
	b.TopLeft = geo.NewPoint(140, 75)
	c := layoutgraph.NewNode(6, 60, 40)
	c.TopLeft = geo.NewPoint(140, 120)
	for _, n := range []*layoutgraph.Node{a, b, c} {
		g.AddNewNodeToContainer(inner, n)
	}
	g.Connect(a, b).TargetArrowhead = layoutgraph.TriangleArrowhead
	g.Connect(b, c).TargetArrowhead = layoutgraph.TriangleArrowhead

	origFixed := *fixed.TopLeft
	changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatalf("PlaceDirectedScopes returned error: %v", err)
	}
	if *fixed.TopLeft != origFixed {
		t.Fatalf("FixedTopLeft sibling moved from %v to %v", origFixed, *fixed.TopLeft)
	}
	if changed {
		t.Fatalf("expected changed == false when the only grown directed child rolled back")
	}

	// Verify snapshotSubtree / restoreSubtree tolerates nil TopLeft without panicking.
	nilNode := layoutgraph.NewNode(7, 50, 30)
	g.AddNewNodeToContainer(inner, nilNode)
	snap := snapshotSubtree(g, inner)
	nilNode.TopLeft = geo.NewPoint(99, 99)
	restoreSubtree(snap)
	if nilNode.TopLeft != nil {
		t.Fatalf("expected restoreSubtree to restore nil TopLeft, got %v", nilNode.TopLeft)
	}
}

func TestPackPlacedDirectedComponents2DShelf(t *testing.T) {
	// 3 disconnected wide stars (1 hub -> 10 leaves each) in direction: down must
	// pack into a balanced 2D shelf rather than a single ultra-wide 1D strip.
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	id := layoutgraph.EntityID(1)
	for s := 0; s < 3; s++ {
		hub := layoutgraph.NewNode(id, 100, 60)
		hub.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, hub)
		id++
		for k := 0; k < 10; k++ {
			leaf := layoutgraph.NewNode(id, 90, 50)
			leaf.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, leaf)
			id++
			g.Connect(hub, leaf).TargetArrowhead = layoutgraph.TriangleArrowhead
		}
	}

	changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{EnableFacePorts: true})
	if err != nil {
		t.Fatalf("PlaceDirectedScopes returned error: %v", err)
	}
	if !changed {
		t.Fatalf("expected multi-component directed scope to commit")
	}
	tl, br := g.BoundingBox()
	w, h := br.X-tl.X, br.Y-tl.Y
	ar := math.Max(w/math.Max(1, h), h/math.Max(1, w))
	if ar > 3.5 {
		t.Fatalf("3 disconnected stars packed into overly wide/tall ribbon: %.0fx%.0f (AR=%.2f, want <= 3.5)", w, h, ar)
	}
}

func TestPrepareDirectedLeafSizesIgnoresParallelAndBackEdges(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	hub := layoutgraph.NewNode(1, 80, 50)
	p1 := layoutgraph.NewNode(2, 80, 50)
	p2 := layoutgraph.NewNode(3, 80, 50)
	up := layoutgraph.NewNode(4, 80, 50)
	for _, n := range []*layoutgraph.Node{hub, p1, p2, up} {
		n.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, n)
	}
	h := newHierarchyWithLevels(map[*layoutgraph.Node]int{up: 0, hub: 1, p1: 2, p2: 2})
	h.LevelCount = 3
	for _, n := range []*layoutgraph.Node{hub, p1, p2, up} {
		n.Hierarchy = h
	}
	// 6 parallel forward edges hub -> p1, 1 forward edge hub -> p2, and 3 back-edges p1 -> hub.
	for i := 0; i < 6; i++ {
		g.Connect(hub, p1).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	g.Connect(hub, p2).TargetArrowhead = layoutgraph.TriangleArrowhead
	for i := 0; i < 3; i++ {
		g.Connect(p1, hub).TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	measured := map[layoutgraph.EntityID]*layoutgraph.Node{
		1: layoutgraph.NewNode(1, 80, 50),
		2: layoutgraph.NewNode(2, 80, 50),
		3: layoutgraph.NewNode(3, 80, 50),
		4: layoutgraph.NewNode(4, 80, 50),
	}
	byProxy := map[*layoutgraph.Node]*compoundBlock{
		hub: {original: hub, proxy: hub},
		p1:  {original: p1, proxy: p1},
		p2:  {original: p2, proxy: p2},
		up:  {original: up, proxy: up},
	}

	placer := &directedScopePlacer{
		g:        g,
		measured: measured,
		opts:     DirectedScopeOptions{EnableFacePorts: true},
	}
	// When distinct forward peers < 3 (even with 6 parallel edges + prescaler bloat),
	// prepareDirectedLeafSizes must neither stretch nor strip prescaler bloat.
	hub.Width, hub.Height = 200, 140
	sized := make(map[*compoundBlock]*directedLeafSize)
	placer.prepareDirectedLeafSizes(g, nil, byProxy, geo.Bottom, sized)
	if info := sized[byProxy[hub]]; info != nil {
		t.Fatalf("parallel edges and back-edges on <3 distinct peers unexpectedly sized hub: %+v", info)
	}
	if hub.Width != 200 || hub.Height != 140 {
		t.Fatalf("prescaler bloat was stripped for <3 distinct peers: got %.0fx%.0f, want 200x140", hub.Width, hub.Height)
	}

	// Add a 3rd distinct forward peer: hub now qualifies as a multi-peer hub
	// (maxFace=3), sheds bloat, and sizes maxFaceLoad for all 8 forward edges
	// (6 + 1 + 1, excluding the 3 back-edges) so addDirectedFacePorts can fit them.
	p3 := layoutgraph.NewNode(5, 80, 50)
	p3.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, p3)
	p3.Hierarchy = h
	h.Levels()[p3] = 2
	g.Connect(hub, p3).TargetArrowhead = layoutgraph.TriangleArrowhead
	measured[5] = layoutgraph.NewNode(5, 80, 50)
	byProxy[p3] = &compoundBlock{original: p3, proxy: p3}

	sizedEnabled := make(map[*compoundBlock]*directedLeafSize)
	placer.prepareDirectedLeafSizes(g, nil, byProxy, geo.Bottom, sizedEnabled)
	if info := sizedEnabled[byProxy[hub]]; info == nil || info.maxFaceLoad != 8 {
		t.Fatalf("with EnableFacePorts=true, 3 distinct peers and 8 forward edges, got %+v (want maxFaceLoad=8)", info)
	}
	if hub.Width != 80 || hub.Height != 50 {
		t.Fatalf("expected multi-peer bloated hub to reset to natural 80x50 before stretching, got %.0fx%.0f", hub.Width, hub.Height)
	}

	placer.opts.EnableFacePorts = false
	// Also verify EnableFacePorts=false does not strip TALA prescaler bloat on
	// high-degree hubs when no replacement dynamic face ports will be generated.
	hub.Width, hub.Height = 320, 320
	sizedDisabled := make(map[*compoundBlock]*directedLeafSize)
	placer.prepareDirectedLeafSizes(g, nil, byProxy, geo.Bottom, sizedDisabled)
	if info := sizedDisabled[byProxy[hub]]; info != nil {
		t.Fatalf("with EnableFacePorts=false, prepareDirectedLeafSizes must leave prescaled hub untouched: got %+v", info)
	}
	if hub.Width != 320 || hub.Height != 320 {
		t.Fatalf("with EnableFacePorts=false, prescaled hub dimensions changed to %.0fx%.0f", hub.Width, hub.Height)
	}
}

func TestAlignStretchedLeavesPropagatesWorkGuardError(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	hub := layoutgraph.NewNode(1, 80, 50)
	hub.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, hub)
	c1 := layoutgraph.NewNode(2, 80, 50)
	c1.TopLeft = geo.NewPoint(0, 120)
	g.AddNewNodeToContainer(nil, c1)
	h := newHierarchyWithLevels(map[*layoutgraph.Node]int{hub: 0, c1: 1})
	h.LevelCount = 2
	hub.Hierarchy, c1.Hierarchy = h, h

	guard, err := limits.NewWorkGuard(t.Context(), "TestStretchCancel", 1)
	if err != nil {
		t.Fatal(err)
	}
	// Exhaust guard before calling alignStretchedLeaves to verify error propagation.
	_ = guard.Step()
	blkHub := &compoundBlock{original: hub, proxy: hub}
	byProxy := map[*layoutgraph.Node]*compoundBlock{
		hub: blkHub,
		c1:  {original: c1, proxy: c1},
	}
	sized := map[*compoundBlock]*directedLeafSize{
		blkHub: {width: 80, height: 50, maxFaceLoad: 4},
	}
	placer := &directedScopePlacer{g: g, guard: guard}
	if err := placer.alignStretchedLeaves(g, byProxy, geo.Bottom, sized); err == nil {
		t.Fatalf("expected alignStretchedLeaves to propagate exhausted work-guard error")
	}
}

func TestPackIsolatedDirectedBlocksRespectsLoopsAndOutsideLabels(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Right
	var blocks []*compoundBlock
	for i := 0; i < 4; i++ {
		orig := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 80, 60)
		orig.TopLeft = geo.NewPoint(0, 0)
		orig.Label = &layoutgraph.Label{Text: "Outside", Position: label.OutsideBottomCenter, Width: 80, Height: 24}
		orig.LoopOffsets = map[geo.Orientation]float64{geo.Top: 40, geo.Left: 30}
		proxy := layoutgraph.NewNode(orig.ID, orig.Width, orig.Height)
		proxy.TopLeft = geo.NewPoint(0, 0)
		blocks = append(blocks, &compoundBlock{original: orig, proxy: proxy})
	}
	packIsolatedDirectedBlocks(blocks, geo.Right, 300, 100, 140)
	for i, b := range blocks {
		tl, br := blocksBoundingBoxWithLoops([]*compoundBlock{b})
		if tl.Y < 140-0.5 {
			t.Fatalf("isolated block %d outer top %.1f encroached above crossOffset=140", i, tl.Y)
		}
		for j := i + 1; j < len(blocks); j++ {
			tl2, br2 := blocksBoundingBoxWithLoops([]*compoundBlock{blocks[j]})
			if tl.X < br2.X && tl2.X < br.X && tl.Y < br2.Y && tl2.Y < br.Y {
				t.Fatalf("isolated blocks %d [%v..%v] and %d [%v..%v] collided with loop/outside-label footprints", i, tl, br, j, tl2, br2)
			}
		}
	}
}

func TestPortBankRejectsOutsideLabels3DMultipleAndIcons(t *testing.T) {
	makeBank := func(mutate func(*layoutgraph.Node)) (*layoutgraph.Graph, *layoutgraph.Node, map[*layoutgraph.Node]bool) {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Right
		bank := layoutgraph.NewNode(1, 220, 140)
		bank.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, bank)
		k1 := layoutgraph.NewNode(2, 60, 40)
		k1.TopLeft = geo.NewPoint(10, 10)
		g.AddNewNodeToContainer(bank, k1)
		k2 := layoutgraph.NewNode(3, 60, 40)
		k2.TopLeft = geo.NewPoint(10, 70)
		g.AddNewNodeToContainer(bank, k2)
		dst := layoutgraph.NewNode(4, 80, 50)
		dst.TopLeft = geo.NewPoint(300, 30)
		g.AddNewNodeToContainer(nil, dst)
		g.Connect(k1, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
		g.Connect(k2, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
		mutate(k1)
		return g, bank, map[*layoutgraph.Node]bool{bank: true, dst: true}
	}
	cases := []struct {
		name   string
		mutate func(*layoutgraph.Node)
	}{
		{"outside_label", func(n *layoutgraph.Node) {
			n.Label = &layoutgraph.Label{Text: "lbl", Position: label.OutsideBottomCenter, Width: 60, Height: 20}
		}},
		{"is_3d", func(n *layoutgraph.Node) { n.Is3D = true }},
		{"is_multiple", func(n *layoutgraph.Node) { n.IsMultiple = true }},
		{"has_icon", func(n *layoutgraph.Node) { n.Icon = &layoutgraph.Icon{Position: label.OutsideTopCenter} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, bank, sibs := makeBank(tc.mutate)
			guard, err := limits.NewWorkGuard(t.Context(), tc.name, limits.MaxEngineWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			p := &directedScopePlacer{g: g, guard: guard}
			ok, err := p.isPortBankContainer(bank, sibs)
			if err != nil {
				t.Fatalf("isPortBankContainer error: %v", err)
			}
			if ok {
				t.Fatalf("isPortBankContainer must reject leaf with %s", tc.name)
			}
		})
	}
}

func TestRollbackGrownFixedPointEliminatesCascadingOverlap(t *testing.T) {
	// Undirected root holds 3 siblings c1, c2, c3. c1 (directed vertical) grows
	// downward into c2's original wide footprint, while c2 (directed vertical)
	// temporarily narrows in X and grows downward into c3. When c2 rolls back
	// to its original wide footprint due to c3, fixed-point rollback must also
	// roll back c1 so c1 and c2 do not overlap.
	g := layoutgraph.NewGraph()

	c1 := layoutgraph.NewNode(1, 100, 100)
	c1.TopLeft = geo.NewPoint(150, 0)
	g.AddNewNodeToContainer(nil, c1)
	g.Directions[c1] = geo.Bottom
	c1a := layoutgraph.NewNode(11, 60, 40)
	c1a.TopLeft = geo.NewPoint(160, 10)
	c1b := layoutgraph.NewNode(12, 60, 40)
	c1b.TopLeft = geo.NewPoint(190, 10)
	c1c := layoutgraph.NewNode(13, 60, 40)
	c1c.TopLeft = geo.NewPoint(160, 50)
	for _, n := range []*layoutgraph.Node{c1a, c1b, c1c} {
		g.AddNewNodeToContainer(c1, n)
	}
	g.Connect(c1a, c1b).TargetArrowhead = layoutgraph.TriangleArrowhead
	g.Connect(c1b, c1c).TargetArrowhead = layoutgraph.TriangleArrowhead

	c2 := layoutgraph.NewNode(2, 300, 80)
	c2.TopLeft = geo.NewPoint(0, 140)
	g.AddNewNodeToContainer(nil, c2)
	g.Directions[c2] = geo.Bottom
	c2a := layoutgraph.NewNode(21, 60, 40)
	c2a.TopLeft = geo.NewPoint(10, 150)
	c2b := layoutgraph.NewNode(22, 60, 40)
	c2b.TopLeft = geo.NewPoint(110, 150)
	c2c := layoutgraph.NewNode(23, 60, 40)
	c2c.TopLeft = geo.NewPoint(210, 150)
	for _, n := range []*layoutgraph.Node{c2a, c2b, c2c} {
		g.AddNewNodeToContainer(c2, n)
	}
	g.Connect(c2a, c2b).TargetArrowhead = layoutgraph.TriangleArrowhead
	g.Connect(c2b, c2c).TargetArrowhead = layoutgraph.TriangleArrowhead

	c3 := layoutgraph.NewNode(3, 100, 80)
	c3.TopLeft = geo.NewPoint(0, 260)
	g.AddNewNodeToContainer(nil, c3)

	if _, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{}); err != nil {
		t.Fatalf("PlaceDirectedScopes returned error: %v", err)
	}
	sibs := []*layoutgraph.Node{c1, c2, c3}
	for i := 0; i < len(sibs); i++ {
		for j := i + 1; j < len(sibs); j++ {
			if nodesOverlapWithGap(sibs[i], sibs[j], 0) {
				t.Fatalf("cascading rollback left overlapping siblings %d (%v %.0fx%.0f) and %d (%v %.0fx%.0f)",
					sibs[i].ID, sibs[i].TopLeft, sibs[i].Width, sibs[i].Height,
					sibs[j].ID, sibs[j].TopLeft, sibs[j].Width, sibs[j].Height)
			}
		}
	}

	// Verify translateSubtree tolerates nil TopLeft without panicking.
	nilChild := layoutgraph.NewNode(99, 40, 30)
	g.AddNewNodeToContainer(c3, nilChild)
	translateSubtree(g, c3, 10, 10)
}

func TestMakeAuthoringOrderDAGIterativeHandlesDeepChain(t *testing.T) {
	g := layoutgraph.NewGraph()
	const n = 250
	nodes := make([]*layoutgraph.Node, n)
	for i := 0; i < n; i++ {
		node := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 60, 40)
		node.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, node)
		nodes[i] = node
	}
	for i := 0; i+1 < n; i++ {
		g.Connect(nodes[i], nodes[i+1]).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	g.Connect(nodes[n-1], nodes[0]).TargetArrowhead = layoutgraph.TriangleArrowhead

	guard, err := limits.NewWorkGuard(t.Context(), "TestDeepChain", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	placer := &directedScopePlacer{g: g, guard: guard}
	dag, back, _, err := placer.makeAuthoringOrderDAG(t.Context(), g, false)
	if err != nil {
		t.Fatalf("makeAuthoringOrderDAG failed on deep chain: %v", err)
	}
	if back != 1 || len(dag.Edges) != n {
		t.Fatalf("got back=%d edges=%d, want back=1 edges=%d", back, len(dag.Edges), n)
	}
}

func TestBlocksBoundingBoxWithLoopsUsesProxyDimensionsNotPrescaledOriginal(t *testing.T) {
	// Original still holds TALA's prescaled 320x320 box (plus a top loop offset)
	// while proxy has already been stretched to 414x66. blocksBoundingBoxWithLoops
	// must reflect proxy's 414x66 box plus overhangs, not leak +254px of phantom
	// prescaled height.
	orig := layoutgraph.NewNode(1, 320, 320)
	orig.TopLeft = geo.NewPoint(50, 50)
	orig.LoopOffsets = map[geo.Orientation]float64{geo.Top: 25}
	orig.Label = &layoutgraph.Label{Text: "Outside", Position: label.OutsideBottomCenter, Width: 100, Height: 20}

	proxy := layoutgraph.NewNode(1, 414, 66)
	proxy.TopLeft = geo.NewPoint(100, 200)

	tl, br := blocksBoundingBoxWithLoops([]*compoundBlock{{original: orig, proxy: proxy}})
	if tl == nil || br == nil {
		t.Fatalf("blocksBoundingBoxWithLoops returned nil")
	}
	if tl.X != 100 || br.X != 514 {
		t.Fatalf("got X=[%.0f..%.0f], want [100..514]", tl.X, br.X)
	}
	if tl.Y != 175 {
		t.Fatalf("got top Y=%.0f, want 175 (proxy.Y=200 - topLoop=25)", tl.Y)
	}
	// Proxy bottom is 266 plus outside-bottom label (~20 + padding); must be
	// nowhere near 200 + 320 = 520.
	if br.Y > 310 {
		t.Fatalf("stale prescaled original height leaked into blocksBoundingBoxWithLoops: br.Y=%.0f (want <= 310)", br.Y)
	}
}

func TestIsStretchableDirectedLeafCrossContainerScopeBounds(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	gateway := layoutgraph.NewNode(1, 200, 200)
	gateway.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, gateway)

	svc := layoutgraph.NewNode(2, 160, 120)
	svc.TopLeft = geo.NewPoint(0, 260)
	g.AddNewNodeToContainer(nil, svc)
	api := layoutgraph.NewNode(3, 80, 50)
	api.TopLeft = geo.NewPoint(20, 280)
	g.AddNewNodeToContainer(svc, api)

	g.Connect(gateway, api).TargetArrowhead = layoutgraph.TriangleArrowhead

	// Cross-container edges into a sibling container's descendant stay inside
	// the same directed scope (supported by directed_face_ports.go and
	// countCrowdedDirectedHubs) and remain stretchable.
	measured := layoutgraph.NewNode(1, 80, 50)
	if !IsStretchableDirectedLeaf(gateway, measured, nil, false, nil, nil) {
		t.Fatalf("expected root leaf with edge into sibling container's child to be stretchable")
	}

	// Same check inside a directed container scope.
	outer := layoutgraph.NewNode(10, 400, 300)
	outer.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, outer)
	innerHub := layoutgraph.NewNode(11, 200, 200)
	innerHub.TopLeft = geo.NewPoint(10, 10)
	g.AddNewNodeToContainer(outer, innerHub)
	sub := layoutgraph.NewNode(12, 120, 100)
	sub.TopLeft = geo.NewPoint(10, 120)
	g.AddNewNodeToContainer(outer, sub)
	subLeaf := layoutgraph.NewNode(13, 60, 40)
	subLeaf.TopLeft = geo.NewPoint(20, 140)
	g.AddNewNodeToContainer(sub, subLeaf)
	g.Connect(innerHub, subLeaf).TargetArrowhead = layoutgraph.TriangleArrowhead

	if !IsStretchableDirectedLeaf(innerHub, layoutgraph.NewNode(11, 80, 50), outer, false, nil, nil) {
		t.Fatalf("expected container leaf with edge into sibling sub-container's child to be stretchable")
	}

	// Edges escaping upward out of parent remain non-stretchable.
	external := layoutgraph.NewNode(15, 80, 50)
	external.TopLeft = geo.NewPoint(500, 10)
	g.AddNewNodeToContainer(nil, external)
	escapingHub := layoutgraph.NewNode(16, 200, 200)
	escapingHub.TopLeft = geo.NewPoint(150, 10)
	g.AddNewNodeToContainer(outer, escapingHub)
	g.Connect(escapingHub, external).TargetArrowhead = layoutgraph.TriangleArrowhead
	if IsStretchableDirectedLeaf(escapingHub, layoutgraph.NewNode(16, 80, 50), outer, false, nil, nil) {
		t.Fatalf("expected container leaf with edge escaping upward out of parent to be non-stretchable")
	}

	// Connecting directly to the sibling container itself (same Container == outer) stays stretchable.
	directHub := layoutgraph.NewNode(14, 200, 200)
	directHub.TopLeft = geo.NewPoint(150, 10)
	g.AddNewNodeToContainer(outer, directHub)
	g.Connect(directHub, sub).TargetArrowhead = layoutgraph.TriangleArrowhead
	if !IsStretchableDirectedLeaf(directHub, layoutgraph.NewNode(14, 80, 50), outer, false, nil, nil) {
		t.Fatalf("expected leaf connected only to same-container siblings to remain stretchable")
	}
}

func TestPlaceDirectedScopesUsesProxyOffsetsForPrescaledHubToContainers(t *testing.T) {
	// Prescaled 320x320 root leaf hub (natural 80x50) fans directly into 6
	// sibling containers. With EnableFacePorts=true and AlignEndpoints=true,
	// compIfaces/recomputeOffsets must use proxy's post-prepareDirectedLeafSizes
	// center rather than stale 320/2=160, keeping hub centered over svc0..svc5.
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	hub := layoutgraph.NewNode(1, 320, 320)
	hub.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, hub)

	measured := map[layoutgraph.EntityID]*layoutgraph.Node{
		1: layoutgraph.NewNode(1, 80, 50),
	}
	var svcs []*layoutgraph.Node
	for i := 0; i < 6; i++ {
		cid := layoutgraph.EntityID(10 + i*2)
		lid := layoutgraph.EntityID(11 + i*2)
		c := layoutgraph.NewNode(cid, 120, 90)
		c.TopLeft = geo.NewPoint(float64(i)*160, 400)
		g.AddNewNodeToContainer(nil, c)
		leaf := layoutgraph.NewNode(lid, 60, 40)
		leaf.TopLeft = geo.NewPoint(float64(i)*160+30, 425)
		g.AddNewNodeToContainer(c, leaf)
		g.Connect(hub, c).TargetArrowhead = layoutgraph.TriangleArrowhead
		measured[cid] = layoutgraph.NewNode(cid, 120, 90)
		measured[lid] = layoutgraph.NewNode(lid, 60, 40)
		svcs = append(svcs, c)
	}

	changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{
		AlignEndpoints:  true,
		EnableFacePorts: true,
		Measured:        measured,
	})
	if err != nil {
		t.Fatalf("PlaceDirectedScopes error: %v", err)
	}
	if !changed {
		t.Fatalf("expected PlaceDirectedScopes to place prescaled hub -> containers")
	}
	minX, maxX := math.Inf(1), math.Inf(-1)
	for _, c := range svcs {
		minX = math.Min(minX, c.TopLeft.X)
		maxX = math.Max(maxX, c.TopLeft.X+c.Width)
	}
	svcMidX := (minX + maxX) / 2
	hubMidX := hub.TopLeft.X + hub.Width/2
	if math.Abs(hubMidX-svcMidX) > 25 {
		t.Fatalf("hub center X=%.1f shifted off sibling container midpoint %.1f (stale prescaled offset leaked into PAVA)",
			hubMidX, svcMidX)
	}

	// Defensive nil original guard in blocksBoundingBoxWithLoops.
	if tl, br := blocksBoundingBoxWithLoops([]*compoundBlock{{proxy: layoutgraph.NewNode(99, 40, 40)}}); tl != nil || br != nil {
		t.Fatalf("expected nil bounds for block with nil original, got %v..%v", tl, br)
	}
}

func TestPlaceDirectedScopesRootAnchorsAtOrigin(t *testing.T) {
	build := func(offsetX, offsetY float64) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Bottom
		a := layoutgraph.NewNode(1, 100, 60)
		b := layoutgraph.NewNode(2, 100, 60)
		c := layoutgraph.NewNode(3, 100, 60)
		a.TopLeft = geo.NewPoint(offsetX, offsetY)
		b.TopLeft = geo.NewPoint(offsetX+140, offsetY)
		c.TopLeft = geo.NewPoint(offsetX+70, offsetY+120)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(nil, n)
		}
		g.Connect(a, c).TargetArrowhead = layoutgraph.TriangleArrowhead
		g.Connect(b, c).TargetArrowhead = layoutgraph.TriangleArrowhead
		return g
	}

	g0 := build(0, 0)
	gShifted := build(70, 35)
	for _, g := range []*layoutgraph.Graph{g0, gShifted} {
		changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{})
		if err != nil {
			t.Fatalf("PlaceDirectedScopes error: %v", err)
		}
		if !changed {
			t.Fatal("expected PlaceDirectedScopes to place root directed scope")
		}
	}
	tl0, _ := layoutgraph.Nodes(g0.Nodes).BoundingBox()
	tlS, _ := layoutgraph.Nodes(gShifted.Nodes).BoundingBox()
	if tl0 == nil || tlS == nil || *tl0 != *tlS || tlS.X != 0 || tlS.Y != 0 {
		t.Fatalf("root directed scope leaked incumbent offset: origin=%v shifted=%v (want both (0,0))", tl0, tlS)
	}
}

// The nested placement's options to the PAVA alignment: a held link keeps both
// its blocks where they are in every pass that aligns them by a link, and with
// keep a block whose links in a pass ask for different positions, or for one
// within half a pixel, stays where it is. A block that stays is not pushed by
// its neighbors. A block that a pass aligns by no link gives way, held or not.
// Without options, as in the directed pass, the blocks move.
func TestAlignCompoundBlocksPAVAOptions(t *testing.T) {
	type spec struct {
		x, width float64
		level    int
	}
	type link struct {
		from, to       int
		fromOff, toOff float64
		held           bool
	}
	for _, tc := range []struct {
		name   string
		blocks []spec
		links  []link
		// nested gives the options of the nested placement.
		nested bool
		want   []float64
	}{
		{
			// A frame with two ports: B's link is held, C's is not.
			name:   "held",
			blocks: []spec{{0, 400, 0}, {0, 60, 1}, {250, 60, 1}},
			links:  []link{{0, 1, 100, 30, true}, {0, 2, 330, 30, false}},
			nested: true,
			want:   []float64{0, 0, 300},
		},
		{
			name:   "not held",
			blocks: []spec{{0, 400, 0}, {0, 60, 1}, {250, 60, 1}},
			links:  []link{{0, 1, 100, 30, false}, {0, 2, 330, 30, false}},
			nested: true,
			want:   []float64{0, 70, 300},
		},
		{
			name:   "held without options",
			blocks: []spec{{0, 400, 0}, {0, 60, 1}, {250, 60, 1}},
			links:  []link{{0, 1, 100, 30, true}, {0, 2, 330, 30, false}},
			want:   []float64{0, 70, 300},
		},
		{
			// P and Q, joined only by a held link: neither moves.
			name:   "held alone",
			blocks: []spec{{0, 60, 0}, {100, 60, 1}},
			links:  []link{{0, 1, 30, 30, true}},
			nested: true,
			want:   []float64{0, 100},
		},
		{
			// D under two parents, P and Q.
			name:   "split",
			blocks: []spec{{0, 60, 0}, {200, 60, 0}, {40, 60, 1}},
			links:  []link{{0, 2, 30, 30, false}, {1, 2, 30, 30, false}},
			nested: true,
			want:   []float64{-20, 100, 40},
		},
		{
			name:   "split without options",
			blocks: []spec{{0, 60, 0}, {200, 60, 0}, {40, 60, 1}},
			links:  []link{{0, 2, 30, 30, false}, {1, 2, 30, 30, false}},
			want:   []float64{40, 160, 100},
		},
		{
			// A, B, F and C: B's link to A is held, so B stays even in the
			// passes that align it by C. C stays, as B and F pull it to
			// different places, and F lines up with C.
			name:   "held in every pass",
			blocks: []spec{{0, 400, 0}, {0, 60, 1}, {400, 60, 1}, {250, 60, 2}},
			links:  []link{{0, 1, 30, 30, true}, {1, 3, 30, 30, false}, {2, 3, 30, 30, false}},
			nested: true,
			want:   []float64{0, 0, 250, 250},
		},
		{
			// A, B, X, E and F: B's link to A is held, and so is E's to F.
			// The passes toward the rank after align B by no link, so there
			// B gives way to X, which lines up under E.
			name:   "held without a link on that side",
			blocks: []spec{{0, 400, 0}, {0, 60, 1}, {100, 60, 1}, {0, 60, 2}, {0, 60, 3}},
			links:  []link{{0, 1, 30, 30, true}, {2, 3, 30, 30, false}, {3, 4, 30, 30, true}},
			nested: true,
			want:   []float64{0, -80, 0, 0, 0},
		},
		{
			// H, U, E and L: L stays, as H and U pull it to different places.
			// H pulls E toward L, and E gives way rather than push L.
			name:   "not pushed",
			blocks: []spec{{0, 100, 0}, {300, 60, 0}, {0, 100, 1}, {120, 200, 1}},
			links:  []link{{0, 2, 80, 50, false}, {0, 3, 20, 100, false}, {1, 3, 30, 100, false}},
			nested: true,
			want:   []float64{0, 190, 0, 120},
		},
		{
			// The middles of U and W are half a pixel apart wherever the two
			// stand. Neither moves, where rounding would move both each pass.
			name:   "half a pixel",
			blocks: []spec{{222, 48, 0}, {91, 310, 1}},
			links:  []link{{0, 1, 24, 155.5, false}},
			nested: true,
			want:   []float64{222, 91},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := layoutgraph.NewHierarchy()
			var blocks []*compoundBlock
			for i, s := range tc.blocks {
				proxy := layoutgraph.NewNode(layoutgraph.EntityID(i+1), s.width, 60)
				proxy.TopLeft = geo.NewPoint(s.x, float64(s.level)*120)
				proxy.Hierarchy = h
				h.Levels()[proxy] = s.level
				blocks = append(blocks, &compoundBlock{original: proxy, proxy: proxy})
			}
			var interfaces []compoundInterface
			var held []bool
			for _, l := range tc.links {
				interfaces = append(interfaces, compoundInterface{blocks[l.from], blocks[l.to], geo.Point{X: l.fromOff, Y: 60}, geo.Point{X: l.toOff}})
				held = append(held, l.held)
			}
			opts := pavaOptions{}
			if tc.nested {
				opts = pavaOptions{keep: true, held: held}
			}
			guard, err := limits.NewWorkGuard(t.Context(), "TestAlignCompoundBlocksPAVAOptions", limits.MaxEngineWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			if err := alignCompoundBlocksPAVA(blocks, interfaces, false, opts, guard); err != nil {
				t.Fatal(err)
			}
			for i, b := range blocks {
				if b.proxy.TopLeft.X != tc.want[i] {
					t.Errorf("block %d at x=%v, want %v", i, b.proxy.TopLeft.X, tc.want[i])
				}
			}
		})
	}
}
