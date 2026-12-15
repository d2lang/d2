package placement

import (
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestAlignmentGroupsMatchFreshWalks(t *testing.T) {
	type result struct {
		positions [20]geo.Point
		rounds    int
		work      int64
	}
	run := func(seed int64, cache bool) result {
		g := swapChain(true)
		r := rand.New(rand.NewSource(seed))
		for i, slot := range r.Perm(len(g.Nodes)) {
			n := g.Nodes[i]
			n.TopLeft = geo.NewPoint(float64((slot%5)*240+r.Intn(32)), float64(slot/5*240+r.Intn(32)))
			if i%9 == 0 {
				n.FixedTopLeft = n.TopLeft.Copy()
			}
			if i > 2 && i%4 == 0 {
				g.Connect(n, g.Nodes[i-2])
			}
		}
		ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(t.Context(), "alignment test")
		if err != nil {
			t.Fatal(err)
		}
		txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: cache})
		if err != nil {
			t.Fatal(err)
		}
		defer txn.Release()
		var groups *alignmentGroups
		if cache {
			groups = new(alignmentGroups)
		}
		var out result
		for range 6 {
			out.rounds++
			changed, err := alignAxes(ctx, g, txn, groups)
			if err != nil {
				t.Fatal(err)
			}
			if !changed {
				break
			}
		}
		for i, n := range g.Nodes {
			out.positions[i] = *n.TopLeft
		}
		out.work = guard.Used()
		return out
	}
	repeated := 0
	for seed := range int64(10) {
		got, want := run(seed, true), run(seed, false)
		if got != want {
			t.Fatalf("seed %d: cached %+v, fresh %+v", seed, got, want)
		}
		if got.rounds > 1 {
			repeated++
		}
	}
	if repeated == 0 {
		t.Fatal("no graph needed a second alignment pass")
	}
}
