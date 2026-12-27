package engine

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestClearStaleDirectedGroupingsPreservesUndirectedClustersAndTrees(t *testing.T) {
	t.Run("sentinel_keyed_directed_root_and_undirected_inner_container", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Bottom

		// Directed root nodes belonging to a stale root cluster and sentinel-keyed tree.
		rSentinel := layoutgraph.NewNode(1, 80, 50)
		rChild := layoutgraph.NewNode(2, 80, 50)
		rGrand := layoutgraph.NewNode(6, 80, 50)
		undir := layoutgraph.NewNode(3, 240, 160)
		for _, n := range []*layoutgraph.Node{rSentinel, rChild, rGrand, undir} {
			n.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, n)
		}
		eRootChild := g.Connect(rSentinel, rChild)
		eChildGrand := g.Connect(rChild, rGrand)

		// Inner undirected container (no direction entry -> geo.NONE) with its own
		// intact cluster and sentinel-keyed tree metadata.
		uSentinel := layoutgraph.NewNode(4, 60, 40)
		uChild := layoutgraph.NewNode(5, 60, 40)
		for _, n := range []*layoutgraph.Node{uSentinel, uChild} {
			n.TopLeft = geo.NewPoint(10, 10)
			g.AddNewNodeToContainer(undir, n)
		}
		eUndirTree := g.Connect(uSentinel, uChild)

		rootVessel := layoutgraph.NewNode(100, 180, 60)
		rootVessel.SetClusterVessel(true)
		rootCluster := &layoutgraph.Cluster{Vessel: rootVessel, Nodes: []*layoutgraph.Node{rSentinel, rChild}, Graph: g}
		g.Clusters[rootVessel] = rootCluster
		rSentinel.Cluster, rChild.Cluster = rootCluster, rootCluster

		undirVessel := layoutgraph.NewNode(101, 140, 50)
		undirVessel.SetClusterVessel(true)
		undirCluster := &layoutgraph.Cluster{Vessel: undirVessel, Nodes: []*layoutgraph.Node{uSentinel, uChild}, Graph: g}
		g.Clusters[undirVessel] = undirCluster
		uSentinel.Cluster, uChild.Cluster = undirCluster, undirCluster

		rootTree := layoutgraph.NewTree(rChild)
		rootTree.SentinelEdge = eRootChild
		grandTree := layoutgraph.NewTree(rGrand)
		grandTree.Parent = rootTree
		grandTree.SentinelEdge = eChildGrand
		rootTree.Children = []*layoutgraph.Tree{grandTree}

		undirTree := layoutgraph.NewTree(uChild)
		undirTree.SentinelEdge = eUndirTree

		g.Trees[rSentinel] = []*layoutgraph.Tree{rootTree}
		g.Trees[uSentinel] = []*layoutgraph.Tree{undirTree}
		g.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{
			rChild: rootTree,
			rGrand: grandTree,
			uChild: undirTree,
		}

		if err := layoutgraph.Validate(t.Context(), "before", g); err != nil {
			t.Fatalf("fixture failed pre-validation: %v", err)
		}

		clearStaleDirectedGroupings(g)

		if err := layoutgraph.Validate(t.Context(), "after", g); err != nil {
			t.Fatalf("layoutgraph.Validate failed after clearStaleDirectedGroupings: %v", err)
		}
		if _, exists := g.Trees[rSentinel]; exists {
			t.Fatalf("expected stale directed-root sentinel tree to be cleared")
		}
		if _, exists := g.NodeToTree[rChild]; exists {
			t.Fatalf("expected directed root node rChild to be removed from NodeToTree")
		}
		if _, exists := g.NodeToTree[rGrand]; exists {
			t.Fatalf("expected directed root grandchild rGrand to be removed from NodeToTree")
		}
		if rSentinel.Cluster != nil || rChild.Cluster != nil {
			t.Fatalf("expected directed root cluster pointers to be cleared")
		}
		if _, exists := g.Clusters[rootVessel]; exists {
			t.Fatalf("expected empty directed root cluster to be removed from g.Clusters")
		}
		if rootVessel.IsClusterVessel() {
			t.Fatalf("expected cleared root cluster vessel flag to be unmarked")
		}

		// Undirected inner container metadata must remain completely intact.
		if len(g.Trees[uSentinel]) != 1 || g.Trees[uSentinel][0] != undirTree {
			t.Fatalf("undirected container sentinel tree list was modified: %v", g.Trees[uSentinel])
		}
		if g.NodeToTree[uChild] != undirTree {
			t.Fatalf("undirected child NodeToTree entry was cleared")
		}
		if uSentinel.Cluster != undirCluster || uChild.Cluster != undirCluster {
			t.Fatalf("undirected child cluster pointers were cleared")
		}
		if got := g.Clusters[undirVessel]; got != undirCluster || len(got.Nodes) != 2 {
			t.Fatalf("undirected container cluster record was corrupted: %+v", got)
		}
		if !undirVessel.IsClusterVessel() {
			t.Fatalf("undirected cluster vessel flag was erroneously cleared")
		}
	})

	t.Run("directed_container_as_sentinel_of_undirected_outer_tree", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		// Root is undirected (geo.NONE); dirBox sets direction: right internally,
		// AND acts as the sentinel of an outer undirected tree in root.
		dirBox := layoutgraph.NewNode(1, 200, 120)
		outerLeaf := layoutgraph.NewNode(2, 80, 50)
		for _, n := range []*layoutgraph.Node{dirBox, outerLeaf} {
			n.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, n)
		}
		g.Directions[dirBox] = geo.Right
		d1 := layoutgraph.NewNode(3, 60, 40)
		d2 := layoutgraph.NewNode(4, 60, 40)
		for _, n := range []*layoutgraph.Node{d1, d2} {
			n.TopLeft = geo.NewPoint(10, 10)
			g.AddNewNodeToContainer(dirBox, n)
		}
		eOuter := g.Connect(dirBox, outerLeaf)
		eInner := g.Connect(d1, d2)

		outerTree := layoutgraph.NewTree(outerLeaf)
		outerTree.SentinelEdge = eOuter
		innerTree := layoutgraph.NewTree(d2)
		innerTree.SentinelEdge = eInner

		g.Trees[dirBox] = []*layoutgraph.Tree{outerTree}
		g.Trees[d1] = []*layoutgraph.Tree{innerTree}
		g.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{
			outerLeaf: outerTree,
			d2:        innerTree,
		}

		if err := layoutgraph.Validate(t.Context(), "before", g); err != nil {
			t.Fatalf("fixture failed pre-validation: %v", err)
		}

		clearStaleDirectedGroupings(g)

		if err := layoutgraph.Validate(t.Context(), "after", g); err != nil {
			t.Fatalf("layoutgraph.Validate failed after clearStaleDirectedGroupings: %v", err)
		}
		if len(g.Trees[dirBox]) != 1 || g.Trees[dirBox][0] != outerTree {
			t.Fatalf("undirected outer tree with directed container sentinel was destroyed: %v", g.Trees[dirBox])
		}
		if g.NodeToTree[outerLeaf] != outerTree {
			t.Fatalf("undirected outer tree leaf lost NodeToTree entry")
		}
		if _, exists := g.Trees[d1]; exists {
			t.Fatalf("expected stale inner directed tree to be removed")
		}
		if _, exists := g.NodeToTree[d2]; exists {
			t.Fatalf("expected inner directed tree node d2 to be removed from NodeToTree")
		}
	})

	t.Run("shared_nil_sentinel_filters_only_directed_scope", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Bottom

		rRoot := layoutgraph.NewNode(1, 80, 50)
		undir := layoutgraph.NewNode(2, 200, 140)
		for _, n := range []*layoutgraph.Node{rRoot, undir} {
			n.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, n)
		}
		uRoot := layoutgraph.NewNode(3, 60, 40)
		uRoot.TopLeft = geo.NewPoint(10, 10)
		g.AddNewNodeToContainer(undir, uRoot)

		tDir := layoutgraph.NewTree(rRoot)
		tUndir := layoutgraph.NewTree(uRoot)
		g.Trees[nil] = []*layoutgraph.Tree{tDir, tUndir}
		g.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{
			rRoot: tDir,
			uRoot: tUndir,
		}

		if err := layoutgraph.Validate(t.Context(), "before", g); err != nil {
			t.Fatalf("fixture failed pre-validation: %v", err)
		}

		clearStaleDirectedGroupings(g)

		if err := layoutgraph.Validate(t.Context(), "after", g); err != nil {
			t.Fatalf("layoutgraph.Validate failed after clearStaleDirectedGroupings: %v", err)
		}
		if len(g.Trees[nil]) != 1 || g.Trees[nil][0] != tUndir {
			t.Fatalf("expected only undirected isolated tree to remain under nil sentinel, got %v", g.Trees[nil])
		}
		if _, exists := g.NodeToTree[rRoot]; exists {
			t.Fatalf("expected directed isolated root to be removed from NodeToTree")
		}
		if g.NodeToTree[uRoot] != tUndir {
			t.Fatalf("expected undirected isolated root to stay in NodeToTree")
		}
	})
}

func TestEnableDirectedFacePortsSupportsSymmetricFanDiamonds(t *testing.T) {
	// Symmetric 1 -> k -> 1 fan-out / fan-in diamond with k=25 (N=27, E=50,
	// E/N=1.85) must enable dynamic face ports while dense meshes (E > 2*N)
	// remain disabled.
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	src := layoutgraph.NewNode(1, 100, 60)
	sink := layoutgraph.NewNode(2, 100, 60)
	src.TopLeft = geo.NewPoint(0, 0)
	sink.TopLeft = geo.NewPoint(0, 200)
	g.AddNewNodeToContainer(nil, src)
	g.AddNewNodeToContainer(nil, sink)
	for i := 0; i < 25; i++ {
		mid := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 60, 40)
		mid.TopLeft = geo.NewPoint(float64(i)*80, 100)
		g.AddNewNodeToContainer(nil, mid)
		g.Connect(src, mid).TargetArrowhead = layoutgraph.TriangleArrowhead
		g.Connect(mid, sink).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	if !enableDirectedFacePorts(g) {
		t.Fatalf("expected symmetric 25-way fan-out/fan-in diamond (N=%d, E=%d) to enable directed face ports", len(g.Nodes), len(g.Edges))
	}

	// Dense mesh (N=20, E=80, E/N=4.0 > 2.0) must stay disabled.
	dense := layoutgraph.NewGraph()
	dense.Directions[nil] = geo.Bottom
	dnodes := make([]*layoutgraph.Node, 20)
	for i := range dnodes {
		dnodes[i] = layoutgraph.NewNode(layoutgraph.EntityID(i+1), 60, 40)
		dnodes[i].TopLeft = geo.NewPoint(0, 0)
		dense.AddNewNodeToContainer(nil, dnodes[i])
	}
	for i := 0; i < 20; i++ {
		for step := 1; step <= 4; step++ {
			dense.Connect(dnodes[i], dnodes[(i+step)%20]).TargetArrowhead = layoutgraph.TriangleArrowhead
		}
	}
	if enableDirectedFacePorts(dense) {
		t.Fatalf("expected dense mesh (N=%d, E=%d) to keep directed face ports disabled", len(dense.Nodes), len(dense.Edges))
	}
}

func TestCloneGraphForPlacementPreservesLoopOffsetsAndCorners(t *testing.T) {
	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 80, 50)
	n.TopLeft = geo.NewPoint(10, 20)
	n.SeparateLoopCorners = true
	n.LoopOffsets = map[geo.Orientation]float64{
		geo.Top:   42,
		geo.Right: 28,
	}
	g.AddNewNodeToContainer(nil, n)

	cloned, err := cloneGraphForPlacement(t.Context(), g)
	if err != nil {
		t.Fatalf("cloneGraphForPlacement error: %v", err)
	}
	cn := cloned.Nodes[0]
	if !cn.SeparateLoopCorners {
		t.Fatalf("cloneGraphForPlacement dropped SeparateLoopCorners")
	}
	if cn.LoopOffsets[geo.Top] != 42 || cn.LoopOffsets[geo.Right] != 28 {
		t.Fatalf("cloneGraphForPlacement dropped LoopOffsets: got %v", cn.LoopOffsets)
	}
	// Mutating the clone's LoopOffsets map must not alias the original graph.
	cn.LoopOffsets[geo.Top] = 999
	if n.LoopOffsets[geo.Top] != 42 {
		t.Fatalf("cloneGraphForPlacement aliased LoopOffsets map: orig mutated to %.0f", n.LoopOffsets[geo.Top])
	}
}

// The direction rescue's sideways retry concerns only a scope that runs up or
// down because its source writes that direction without `layout: hierarchical`:
// only such a scope's tables turn, and a keyworded scope keeps its direction.
func TestSidewaysTablesTurnOnlyScopesWithADirectionAlone(t *testing.T) {
	type scope struct {
		dir     geo.Orientation
		keyword bool
		table   bool
		// trial ranks the scope as a layout trial does: ForceHierarchy
		// without the keyword.
		trial bool
	}
	// build sets up a diagram and one container in it as the adapter would
	// for the given sources, and returns the children of each.
	build := func(root, inner scope) (g *layoutgraph.Graph, rootKids, innerKids []*layoutgraph.Node) {
		g = layoutgraph.NewGraph()
		id := layoutgraph.EntityID(0)
		add := func(container *layoutgraph.Node, table bool) *layoutgraph.Node {
			id++
			n := layoutgraph.NewNode(id, 80, 50)
			n.TopLeft = geo.NewPoint(float64(id)*100, 0)
			if table {
				n.SetShape(shape.TABLE_TYPE)
			}
			g.AddNewNodeToContainer(container, n)
			return n
		}
		if root.dir != geo.NONE {
			g.Directions[nil] = root.dir
		}
		g.IsRootHierarchy = root.keyword || root.trial
		g.RootHierarchyKeyword = root.keyword
		g.RootKeepsDirection = root.keyword || root.dir != geo.NONE
		box := add(nil, false)
		if inner.dir != geo.NONE {
			g.Directions[box] = inner.dir
		}
		box.ForceHierarchy = inner.keyword || inner.trial
		box.HierarchyKeyword = inner.keyword
		box.KeepsDirection = inner.keyword || inner.dir != geo.NONE
		rootKids = []*layoutgraph.Node{add(nil, root.table), add(nil, false), box}
		innerKids = []*layoutgraph.Node{add(box, inner.table), add(box, false)}
		return g, rootKids, innerKids
	}
	plain := scope{dir: geo.NONE}
	for _, tc := range []struct {
		name                        string
		root, inner                 scope
		turns                       bool
		rootSideways, innerSideways bool
	}{
		{"diagram writes down", scope{dir: geo.Bottom, table: true}, plain, true, true, false},
		{"diagram writes up and the keyword", scope{dir: geo.Top, keyword: true, table: true}, plain, false, false, false},
		{"diagram writes right", scope{dir: geo.Right, table: true}, plain, false, true, false},
		{"diagram writes nothing", scope{dir: geo.NONE, table: true}, plain, false, true, false},
		{"diagram writes down and holds no table", scope{dir: geo.Bottom}, plain, false, false, false},
		{"container writes up", plain, scope{dir: geo.Top, table: true}, true, false, true},
		{"container writes down and the keyword", plain, scope{dir: geo.Bottom, keyword: true, table: true}, false, false, false},
		{"container writes up and a trial ranks it", plain, scope{dir: geo.Top, table: true, trial: true}, true, false, true},
		{"diagram writes down and a trial ranks it", scope{dir: geo.Bottom, table: true, trial: true}, plain, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, rootKids, innerKids := build(tc.root, tc.inner)
			if got := TablesTurnSideways(g); got != tc.turns {
				t.Fatalf("TablesTurnSideways = %v, want %v", got, tc.turns)
			}
			routeTablesSideways(g)
			if got := hierarchy.IsHorizontal(rootKids); got != tc.rootSideways {
				t.Errorf("diagram runs sideways = %v after routing tables sideways, want %v", got, tc.rootSideways)
			}
			if got := hierarchy.IsHorizontal(innerKids); got != tc.innerSideways {
				t.Errorf("container runs sideways = %v after routing tables sideways, want %v", got, tc.innerSideways)
			}
		})
	}
}

func TestDirectedCandidateSkipsOnlyDuplicateRetries(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	add := func() *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 80, 50)
		n.TopLeft = geo.NewPoint(float64(len(g.Nodes))*120, 0)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	connect := func(a, b *layoutgraph.Node) {
		e := g.Connect(a, b)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	src := add()
	dst := src
	for range 5 {
		next := add()
		connect(dst, next)
		dst = next
	}
	// A chain has a unique ranking and no splittable containers.
	for _, opts := range []DirectedCandidateOptions{{LatestRanks: true}, {SplitCyclicContainers: true}} {
		full, err := DirectedScopeCandidate(t.Context(), g, g, nil, nil, opts)
		if err != nil || full == g {
			t.Fatalf("missing first trial for %+v: %v", opts, err)
		}
		opts.SkipDuplicate = true
		retry, err := DirectedScopeCandidate(t.Context(), g, g, nil, nil, opts)
		if err != nil || retry != g {
			t.Fatalf("expected duplicate for %+v: %v", opts, err)
		}
		ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(t.Context(), "retry")
		if err != nil {
			t.Fatal(err)
		}
		guarded, err := DirectedScopeCandidate(ctx, g, g, nil, nil, opts)
		if err != nil || guarded == g {
			t.Fatalf("skipped guarded retry for %+v: %v", opts, err)
		}
	}

	// The shorter side path has slack. Its middle node can rank later,
	// so the trial must still be routed and scored.
	branch := add()
	connect(src, branch)
	connect(branch, dst)
	latest, err := DirectedScopeCandidate(t.Context(), g, g, nil, nil, DirectedCandidateOptions{LatestRanks: true, SkipDuplicate: true})
	if err != nil || latest == g {
		t.Fatalf("missing distinct latest-rank placement: %v", err)
	}
}
