package layoutgraph

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// memoGraphGeometry lists every node's geometry bits in a deterministic
// order (g.Nodes, then container keys' children in g.Nodes order).
func memoGraphGeometry(g *Graph) []uint64 {
	var out []uint64
	add := func(node *Node) {
		if node == nil || node.TopLeft == nil {
			out = append(out, 1<<63)
			return
		}
		out = append(out, math.Float64bits(node.TopLeft.X), math.Float64bits(node.TopLeft.Y),
			math.Float64bits(node.Width), math.Float64bits(node.Height))
	}
	for _, node := range g.Nodes {
		add(node)
		for _, child := range g.Containers[node] {
			add(child)
		}
	}
	return out
}

// spreadContainerGraph builds well-separated nested containers (wrapped
// around their children) and free nodes, so that small moves are mostly
// accepted, with some neighbours inside the 500-unit broad phase.
func spreadContainerGraph(rng *rand.Rand) *Graph {
	g := NewGraph()
	id := EntityID(1)
	newNode := func(parent *Node, x, y float64) *Node {
		node := NewNode(id, float64(30+rng.Intn(40)), float64(30+rng.Intn(40)))
		id++
		node.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(parent, node)
		return node
	}
	var all, containers []*Node
	groups := 2 + rng.Intn(4)
	for group := 0; group < groups; group++ {
		baseX := float64(group*(400+rng.Intn(500))) + 0.5*float64(rng.Intn(2))
		baseY := float64(rng.Intn(300))
		container := newNode(nil, baseX, baseY)
		container.isContainer = true
		containers = append(containers, container)
		all = append(all, container)
		var inner *Node
		if rng.Intn(2) == 0 {
			inner = newNode(container, baseX+40, baseY+200)
			inner.isContainer = true
			containers = append(containers, inner)
			all = append(all, inner)
			for i := 0; i < 1+rng.Intn(2); i++ {
				all = append(all, newNode(inner, baseX+60+float64(i*120), baseY+220))
			}
		}
		for i := 0; i < 2+rng.Intn(3); i++ {
			all = append(all, newNode(container, baseX+40+float64(i*120), baseY+40))
		}
	}
	for i := 0; i < 1+rng.Intn(3); i++ {
		all = append(all, newNode(nil, float64(rng.Intn(groups*700)), 900+float64(rng.Intn(300))))
	}
	// Wrap innermost first.
	for i := len(containers) - 1; i >= 0; i-- {
		containers[i].wrapChildren()
	}
	for i := 0; i < len(all); i++ {
		from, to := all[rng.Intn(len(all))], all[rng.Intn(len(all))]
		if from != to && rng.Intn(2) == 0 {
			g.Connect(from, to)
		}
	}
	return g
}

// TestStableStructureCommitsMatchLegacy runs the same random sequence of
// moves, commits, rollbacks and state updates on two copies of a random
// nested layout, one transaction with StableStructure (container memo) and
// one without, and compares every commit's error and the resulting geometry,
// and the units of every commit, including the prefix of a rejected move.
func TestStableStructureCommitsMatchLegacy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commits, rejected := 0, 0
	var clean, rescan, full, wraps int
	for seed := int64(0); seed < 250; seed++ {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			type side struct {
				g     *Graph
				guard *limits.WorkGuard
				txn   *Transaction
			}
			sides := make([]side, 2)
			for i := range sides {
				var g *Graph
				if seed%2 == 0 {
					g = randomContainerGraph(rand.New(rand.NewSource(seed)))
				} else {
					g = spreadContainerGraph(rand.New(rand.NewSource(seed)))
				}
				guard, err := limits.NewWorkGuard(ctx, "MemoTest", maxTransactionWorkUnits)
				require.NoError(t, err)
				options := TransactionOptions{AffectContainers: true, StableStructure: i == 1}
				txn, err := g.newTransactionWithOptionsContext(ctx, options, guard)
				require.NoError(t, err)
				sides[i] = side{g: g, guard: guard, txn: txn}
			}
			require.NotNil(t, sides[1].txn.memo)
			rng := rand.New(rand.NewSource(seed * 7919))
			for step := 0; step < 40; step++ {
				index := rng.Intn(len(sides[0].g.Nodes))
				dx := float64(rng.Intn(300) - 150)
				dy := float64(rng.Intn(300) - 150)
				if seed%2 == 1 {
					dx, dy = float64(rng.Intn(41)-20), float64(rng.Intn(41)-20)
				}
				if rng.Intn(4) == 0 {
					dx, dy = 0, 0
				}
				action := rng.Intn(3)
				var errs [2]error
				var used [2]int64
				for i := range sides {
					s := sides[i]
					guard, err := limits.NewWorkGuard(ctx, "MemoTest", maxTransactionWorkUnits)
					require.NoError(t, err)
					s.txn.guard = guard
					node := s.g.Nodes[index]
					s.txn.AddOp(func() error {
						node.MoveWithChildren(dx, dy)
						return nil
					})
					errs[i] = s.txn.Commit(ctx)
					used[i] = guard.Used()
					s.txn.Clear()
					if errs[i] == nil {
						switch action {
						case 0:
							require.NoError(t, s.txn.UpdateState())
						default:
							s.txn.Rollback()
						}
					}
				}
				if errs[0] == nil || errs[1] == nil {
					require.Equal(t, errs[0], errs[1])
				} else {
					require.Equal(t, errs[0].Error(), errs[1].Error())
				}
				require.Equal(t, used[0], used[1], "units of step %d", step)
				require.Equal(t, memoGraphGeometry(sides[0].g), memoGraphGeometry(sides[1].g), "geometry after step %d", step)
				commits++
				if errs[0] != nil {
					rejected++
				}
			}
			hits := sides[1].txn.memo.hits
			clean, rescan, full, wraps = clean+hits.clean, rescan+hits.rescan, full+hits.full, wraps+hits.wrap
			sides[1].txn.Release()
		})
	}
	require.Positive(t, rejected)
	require.Positive(t, clean, "memo never reused a check")
	require.Positive(t, rescan, "memo never rescanned a check")
	require.Positive(t, full)
	require.Positive(t, wraps, "memo never reused a wrap")
	t.Logf("commits %d rejected %d; checks clean %d rescan %d full %d; wraps reused %d", commits, rejected, clean, rescan, full, wraps)
	require.Greater(t, commits-rejected, commits/5, "too few accepted commits to exercise the memo")
}

// TestCommitFastPathsMatchDoneLessContext runs the same random transaction
// sequences under a context with a Done channel (fused dirty/box pass,
// container memo) and under context.Background (whose nil Done channel keeps
// every legacy loop), comparing errors, geometry and the units of accepted
// commits, for BinPack-like (IgnoreContainerEscape) and container-affecting
// transactions.
func TestCommitFastPathsMatchDoneLessContext(t *testing.T) {
	doneCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	accepted := 0
	for seed := int64(0); seed < 300; seed++ {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			options := TransactionOptions{IgnoreContainerEscape: true}
			switch seed % 3 {
			case 1:
				options = TransactionOptions{AffectContainers: true, StableStructure: true}
			case 2:
				options = TransactionOptions{AffectContainers: true}
			}
			contexts := []context.Context{doneCtx, context.Background()}
			type side struct {
				g   *Graph
				txn *Transaction
			}
			sides := make([]side, 2)
			for i := range sides {
				var g *Graph
				if seed%2 == 0 {
					g = randomContainerGraph(rand.New(rand.NewSource(seed)))
				} else {
					g = spreadContainerGraph(rand.New(rand.NewSource(seed)))
				}
				guard, err := limits.NewWorkGuard(contexts[i], "FastPathTest", maxTransactionWorkUnits)
				require.NoError(t, err)
				txn, err := g.newTransactionWithOptionsContext(contexts[i], options, guard)
				require.NoError(t, err)
				sides[i] = side{g: g, txn: txn}
			}
			rng := rand.New(rand.NewSource(seed * 104729))
			for step := 0; step < 30; step++ {
				index := rng.Intn(len(sides[0].g.Nodes))
				dx, dy := float64(rng.Intn(41)-20), float64(rng.Intn(41)-20)
				if seed%2 == 0 {
					dx, dy = float64(rng.Intn(300)-150), float64(rng.Intn(300)-150)
				}
				action := rng.Intn(3)
				var errs [2]error
				var used [2]int64
				for i := range sides {
					s := sides[i]
					guard, err := limits.NewWorkGuard(contexts[i], "FastPathTest", maxTransactionWorkUnits)
					require.NoError(t, err)
					s.txn.guard = guard
					node := s.g.Nodes[index]
					s.txn.AddOp(func() error {
						node.MoveWithChildren(dx, dy)
						return nil
					})
					errs[i] = s.txn.Commit(contexts[i])
					used[i] = guard.Used()
					s.txn.Clear()
					if errs[i] == nil {
						if action == 0 {
							require.NoError(t, s.txn.UpdateState())
						} else {
							s.txn.Rollback()
						}
					}
				}
				if errs[0] == nil || errs[1] == nil {
					require.Equal(t, errs[0], errs[1], "step %d", step)
				} else {
					require.Equal(t, errs[0].Error(), errs[1].Error(), "step %d", step)
				}
				if errs[0] == nil {
					accepted++
					require.Equal(t, used[0], used[1], "units of step %d", step)
				}
				require.Equal(t, memoGraphGeometry(sides[0].g), memoGraphGeometry(sides[1].g), "geometry after step %d", step)
			}
		})
	}
	require.Greater(t, accepted, 1000)
}

// TestReleasedCloneKeepsSourceOverlapSet checks that releasing a geometry
// clone that detached from its source (UpdateState) recycles only its own
// states: the existing-overlap set stays with the source.
func TestReleasedCloneKeepsSourceOverlapSet(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := spreadContainerGraph(rand.New(rand.NewSource(3)))
	txn, err := g.newRequestTransaction(ctx, TransactionOptions{AffectContainers: true})
	require.NoError(t, err)
	set := txn.PriorGraphState.existingOverlaps
	require.NotNil(t, set)
	clone, err := txn.CloneGeometryContext()
	require.NoError(t, err)
	require.NoError(t, clone.UpdateState())
	require.NoError(t, clone.UpdateState())
	require.Same(t, set, clone.PriorGraphState.existingOverlaps)
	clone.Release()
	for _, spare := range g.spareOverlapSets {
		require.NotSame(t, set, spare)
	}
	require.NotEmpty(t, g.spareGraphStates)
	other, err := g.newRequestTransaction(ctx, TransactionOptions{})
	require.NoError(t, err)
	require.NotSame(t, set, other.PriorGraphState.existingOverlaps)
	require.Same(t, set, txn.PriorGraphState.existingOverlaps)
}

func TestBorrowedGeometryLeavesParentRecyclable(t *testing.T) {
	g := spreadContainerGraph(rand.New(rand.NewSource(3)))
	parent, err := g.newRequestTransaction(t.Context(), TransactionOptions{AffectContainers: true})
	require.NoError(t, err)
	defer parent.Release()
	initial := parent.PriorGraphState
	set := initial.existingOverlaps
	n := g.Nodes[0]
	old := *n.TopLeft
	child, err := parent.BorrowGeometryContext()
	require.NoError(t, err)
	require.Same(t, initial, child.PriorGraphState)
	n.TopLeft.X += 10
	require.NoError(t, child.UpdateState())
	n.TopLeft.Y += 20
	child.Rollback()
	require.Equal(t, old.X+10, n.TopLeft.X)
	require.Equal(t, old.Y, n.TopLeft.Y)
	child.Release()
	parent.Rollback()
	require.Equal(t, old, *n.TopLeft)
	require.NoError(t, parent.UpdateState())
	require.NoError(t, parent.UpdateState())
	require.Same(t, initial, parent.PriorGraphState)
	require.Same(t, set, parent.PriorGraphState.existingOverlaps)
	for _, s := range g.spareOverlapSets {
		require.NotSame(t, set, s)
	}
}

func TestBorrowedGeometryDoesNotUnpinRetainedState(t *testing.T) {
	g := spreadContainerGraph(rand.New(rand.NewSource(3)))
	parent, err := g.newRequestTransaction(t.Context(), TransactionOptions{})
	require.NoError(t, err)
	defer parent.Release()
	retained := parent.PreservePriorGraphState()
	child, err := parent.BorrowGeometryContext()
	require.NoError(t, err)
	child.Release()
	require.NoError(t, parent.UpdateState())
	require.NoError(t, parent.UpdateState())
	require.NotSame(t, retained, parent.PriorGraphState)
}

func TestBorrowedContainerChecksStayWithParent(t *testing.T) {
	ctx := t.Context()
	g := spreadContainerGraph(rand.New(rand.NewSource(3)))
	parent, err := g.newRequestTransaction(ctx, TransactionOptions{AffectContainers: true, StableStructure: true})
	require.NoError(t, err)
	owned := parent.memo
	child, err := parent.BorrowGeometryContext()
	require.NoError(t, err)
	require.Same(t, owned, child.memo)
	child.AddOp(func() error { return nil })
	require.NoError(t, child.Commit(ctx))
	require.NotEmpty(t, owned.ordered)
	require.NoError(t, child.UpdateState())
	child.Release()
	require.Empty(t, g.spareContainerMemos)
	parent.Rollback()
	parent.AddOp(func() error { return nil })
	require.NoError(t, parent.Commit(ctx))
	require.Positive(t, owned.hits.clean)
	independent, err := parent.CloneGeometryContext()
	require.NoError(t, err)
	require.Nil(t, independent.memo)
	require.NoError(t, parent.UpdateState())
	parent.Release()
	require.Len(t, g.spareContainerMemos, 1)
	require.Empty(t, owned.ordered)
	require.NoError(t, independent.Commit(ctx))
}

func TestClusterSyncReplaysNestedVisits(t *testing.T) {
	g := NewGraph()
	frame := NewNode(1, 200, 200)
	frame.TopLeft = geo.NewPoint(0, 0)
	frame.isContainer = true
	g.AddNewNodeToContainer(nil, frame)
	v := NewNode(2, 40, 40)
	g.AddNewNodeToContainer(frame, v)
	v.TopLeft = geo.NewPoint(30, 30)
	v.isClusterVessel = true
	c := &Cluster{Vessel: v, Graph: g, Padding: 10, Arrangement: Row, DesiredArrangement: Row}
	for i := range 2 {
		n := NewNode(EntityID(3+i), 30, 20)
		n.TopLeft = geo.NewPoint(0, 0)
		n.Graph, n.Cluster = g, c
		c.Nodes = append(c.Nodes, n)
	}
	g.Clusters[v] = c
	txn := &Transaction{Graph: g, memo: &containerMemo{}}
	txn.syncClusters()
	require.Len(t, txn.memo.syncOrder, 2)
	for _, cluster := range txn.memo.syncOrder {
		require.Same(t, c, cluster)
	}
	v.TopLeft.X += 25
	txn.syncClusters()
	want := *c.Nodes[0].TopLeft
	c.Nodes[0].TopLeft.X = -1
	g.SyncClusters()
	require.Equal(t, want, *c.Nodes[0].TopLeft)
	txn.memo.reset()
	require.Empty(t, txn.memo.syncOrder)
	require.False(t, txn.memo.syncReady)
}

// Cross the machine-word and table boundaries with a nested container, a
// pre-existing pair and a new collision. The final move tests the index
// at the end of each row after a successful state update.
func TestStableOverlapExceptionsAtLimits(t *testing.T) {
	for _, n := range []int{63, 64, 65, 128, 255, maxExceptionNodes, maxExceptionNodes + 1} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			makeTxn := func(stable bool) *Transaction {
				g := NewGraph()
				add := func(parent *Node, x, y float64) *Node {
					node := NewNode(EntityID(len(g.Nodes)+1), 30, 30)
					node.TopLeft = geo.NewPoint(x, y)
					g.AddNewNodeToContainer(parent, node)
					return node
				}
				frame := add(nil, 0, 0)
				frame.isContainer = true
				inner := add(frame, 100, 100)
				inner.isContainer = true
				add(inner, 250, 200)
				add(nil, 800, 150)
				add(nil, 810, 150)
				for len(g.Nodes) < n-1 {
					add(nil, float64(len(g.Nodes))*600, 0)
				}
				add(inner, 400, 200)
				inner.wrapChildren()
				frame.wrapChildren()
				txn, err := g.newRequestTransaction(t.Context(), TransactionOptions{AffectContainers: true, StableStructure: stable})
				require.NoError(t, err)
				return txn
			}
			run := func(txn *Transaction, limit int64, dx float64) (int64, error) {
				guard, err := limits.NewWorkGuard(t.Context(), "TestExceptions", limit)
				require.NoError(t, err)
				txn.guard = guard
				txn.AddOp(func() error { txn.Graph.Nodes[n-1].Translate(dx, 0); return nil })
				err = txn.Commit(t.Context())
				txn.Clear()
				return guard.Used(), err
			}
			ref, fast := makeTxn(false), makeTxn(true)
			defer ref.Release()
			defer fast.Release()
			for _, dx := range []float64{10, -160, 10, 400, -20} {
				want, refErr := run(ref, maxTransactionWorkUnits, dx)
				used, err := run(fast, maxTransactionWorkUnits, dx)
				require.Equal(t, fmt.Sprint(refErr), fmt.Sprint(err))
				require.Equal(t, want, used)
				require.Equal(t, memoGraphGeometry(ref.Graph), memoGraphGeometry(fast.Graph))
				if err == nil {
					ref.Rollback()
					fast.Rollback()
					for _, lim := range []int64{want / 2, want - 1, want} {
						u, a := run(ref, lim, dx)
						v, b := run(fast, lim, dx)
						require.Equal(t, fmt.Sprint(a), fmt.Sprint(b))
						require.Equal(t, u, v)
						require.Equal(t, memoGraphGeometry(ref.Graph), memoGraphGeometry(fast.Graph))
						if lim < want {
							require.Error(t, b)
						} else {
							require.NoError(t, b)
						}
					}
					for _, txn := range []*Transaction{ref, fast} {
						txn.guard, err = limits.NewWorkGuard(t.Context(), "TestExceptions", maxTransactionWorkUnits)
						require.NoError(t, err)
						require.NoError(t, txn.UpdateState())
					}
				}
			}
			if n <= maxExceptionNodes {
				require.NotEmpty(t, fast.memo.post)
			} else {
				require.Empty(t, fast.memo.post)
			}
		})
	}
}
