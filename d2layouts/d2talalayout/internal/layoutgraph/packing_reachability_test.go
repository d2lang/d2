package layoutgraph

import (
	"math/rand"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

func packingHierarchy(seed int64, n int) *Graph {
	rng := rand.New(rand.NewSource(seed))
	g := NewGraph()
	for i := 0; i < n; i++ {
		var parent *Node
		if i != 0 && i%6 != 0 {
			parent = g.Nodes[rng.Intn(i)]
		}
		g.AddNewNodeToContainer(parent, NewNode(EntityID(i+1), 10, 10))
	}
	for i, a := range g.Nodes {
		b := g.Nodes[rng.Intn(n)]
		if a != b {
			if i%3 == 0 {
				a.Nears[b] = struct{}{}
			} else {
				g.Connect(a, b)
			}
		}
	}
	// A traversal can reach members that are not in the graph's node list.
	extra := NewNode(EntityID(n+1), 10, 10)
	extra.Graph = g
	extra.Container = g.Nodes[0]
	g.Connect(g.Nodes[1], extra)
	rng.Shuffle(n, func(i, j int) { g.Nodes[i], g.Nodes[j] = g.Nodes[j], g.Nodes[i] })
	return g
}

func TestPackingReachability(t *testing.T) {
	for seed, size := range []int{16, 27, 38, 42, 49, 54, 63, 64, 65, 97, 128, 129} {
		g := packingHierarchy(int64(seed), size)
		idx := NewPackingReachability(g)
		if idx == nil {
			t.Fatal("missing packing index")
		}
		for i, n := range g.Nodes {
			root := n.Container
			if i%4 == 0 {
				root = nil
			}
			type result struct {
				nodes, checked []*Node
				work           int64
				err            error
			}
			run := func(useIndex bool, limit int64) result {
				var r result
				guard, err := limits.NewWorkGuard(t.Context(), "pack", limit)
				if err != nil {
					t.Fatal(err)
				}
				visit := func(node *Node) bool {
					r.checked = append(r.checked, node)
					return root == nil || node.isDescendantOf(root)
				}
				if useIndex {
					r.nodes, r.err = idx.Reachable(n, root, i%2 == 0, visit, guard)
				} else {
					r.nodes, r.err = n.ReachableNodesContext(visit, true, i%2 == 0, false, map[*Node]struct{}{root: {}}, guard)
				}
				r.work = guard.Used()
				return r
			}
			want, got := run(false, limits.MaxEngineWorkUnits), run(true, limits.MaxEngineWorkUnits)
			if want.err != nil || got.err != nil || !slices.Equal(got.nodes, want.nodes) || !slices.Equal(got.checked, want.checked) || got.work != want.work {
				t.Fatalf("seed %d node %d: visited %d vs %d, charged %d vs %d, errors %v %v", seed, i, len(got.nodes), len(want.nodes), got.work, want.work, got.err, want.err)
			}
			limited := run(true, want.work-1)
			if limited.err == nil || limited.work != want.work {
				t.Fatalf("seed %d node %d: missed limit at %d", seed, i, want.work)
			}
		}
	}
}

func TestPackingReachabilityLimits(t *testing.T) {
	g := NewGraph()
	var parent *Node
	for i := range 33 {
		node := NewNode(EntityID(i+1), 10, 10)
		g.AddNewNodeToContainer(parent, node)
		parent = node
	}
	if NewPackingReachability(g) != nil {
		t.Fatal("deep hierarchy must fall back to scanning")
	}
	g.Nodes[0].Container = g.Nodes[1]
	if NewPackingReachability(g) != nil {
		t.Fatal("cyclic ancestry must fall back to guarded walks")
	}
}

func BenchmarkPackingReachability(b *testing.B) {
	g := packingHierarchy(0, 160)
	b.Run("scan", func(b *testing.B) { benchPackingWalk(b, g, false) })
	b.Run("indexed", func(b *testing.B) { benchPackingWalk(b, g, true) })
}

func benchPackingWalk(b *testing.B, g *Graph, index bool) {
	b.ReportAllocs()
	for b.Loop() {
		guard, err := limits.NewWorkGuard(b.Context(), "pack", limits.MaxEngineWorkUnits)
		if err != nil {
			b.Fatal(err)
		}
		var idx *PackingReachability
		if index {
			idx = NewPackingReachability(g)
		}
		for _, n := range g.Nodes[:8] {
			if _, err := idx.Reachable(n, n.Container, true, nil, guard); err != nil {
				b.Fatal(err)
			}
		}
	}
}
