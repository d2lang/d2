package hierarchy

import (
	"context"
	"errors"
	"math/rand"
	"slices"
	"sync"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func orderFixture(seed int64, width int) map[int][]*placementNode {
	levels := crossingFixture(rand.New(rand.NewSource(seed)), width, 3, true)
	var id layoutgraph.EntityID
	for level := 0; level < len(levels); level++ {
		iterAllDescendants(levels[level], func(n *placementNode) {
			id++
			n.graphNode = layoutgraph.NewNode(id, 40, 50)
		})
	}
	return levels
}

func orderIDs(levels map[int][]*placementNode) []layoutgraph.EntityID {
	var ids []layoutgraph.EntityID
	for level := 0; level < len(levels); level++ {
		iterAllDescendants(levels[level], func(n *placementNode) {
			ids = append(ids, n.graphNode.ID, layoutgraph.EntityID(n.rank))
		})
	}
	return ids
}

func TestOrderMemoSharedSearch(t *testing.T) {
	ctx := WithOrderMemo(t.Context())
	for _, multi := range []bool{true, false} {
		levels := orderFixture(4, 6)
		if err := solveDirectedCrossings(ctx, levels, multi); err != nil {
			t.Fatal(err)
		}
		want := orderIDs(levels)
		var wg sync.WaitGroup
		for worker := range 8 {
			wg.Go(func() {
				fresh := orderFixture(4, 6)
				fresh[1][0].graphNode.Width += float64(worker)
				if err := optimizeDirectedCrossings(ctx, fresh, multi); err != nil {
					t.Error(err)
					return
				}
				if !slices.Equal(orderIDs(fresh), want) {
					t.Error("replayed ranks differ from independent solve")
				}
				// Hit and miss both leave the caller in exclusive ownership of its nodes.
				fresh[1][0].rank = -1
				fresh[1][0].graphNode.ID = -1
			})
		}
		wg.Wait()
	}
	entries := ctx.Value(orderMemoKey{}).(*orderMemo).entries
	if len(entries) != 2 {
		t.Fatalf("got %d searches for two modes", len(entries))
	}
	for _, r := range entries {
		if len(r.permutation) == 0 {
			t.Fatal("missing result")
		}
	}
}

func TestOrderMemoKey(t *testing.T) {
	key := func(rows map[int][]*placementNode) string { return new(orderInput).key(rows, true) }
	base := key(orderFixture(3, 4))
	if base == "" {
		t.Fatal("empty key")
	}
	for name, edit := range map[string]func(*placementNode){
		"rank":    func(n *placementNode) { n.rank++ },
		"columns": func(n *placementNode) { n.optimizeChildrenCrossings = false },
		"links":   func(n *placementNode) { clear(n.aboves); clear(n.belows) },
		"degree": func(n *placementNode) {
			g := layoutgraph.NewGraph()
			g.AddNode(n.graphNode)
			g.Connect(n.graphNode, g.AddNode(layoutgraph.NewNode(100, 50, 40)))
		},
		"children": func(n *placementNode) { n.children = n.children[:1] },
	} {
		nodes := orderFixture(3, 4)
		edit(nodes[1][1])
		if key(nodes) == base {
			t.Errorf("%s change reused key", name)
		}
	}
	broken := orderFixture(3, 4)
	broken[0][0].belows[newPlacementNode(1, nil)] = struct{}{}
	if key(broken) != "" || key(orderFixture(3, 90)) != "" {
		t.Fatal("unexpected memo eligibility")
	}
}

func TestOrderMemoCancellation(t *testing.T) {
	ctx := WithOrderMemo(t.Context())
	memo := ctx.Value(orderMemoKey{}).(*orderMemo)
	levels := orderFixture(1, 3)
	key := new(orderInput).key(levels, false)
	pending, _ := memo.acquire(key)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := optimizeDirectedCrossings(canceled, levels, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup: %v", err)
	}
	// A canceled owner leaves a closed entry with no usable order.
	close(pending.done)
	ref := orderFixture(1, 3)
	if err := solveDirectedCrossings(ctx, ref, false); err != nil {
		t.Fatal(err)
	}
	if err := optimizeDirectedCrossings(ctx, levels, false); err != nil || !slices.Equal(orderIDs(ref), orderIDs(levels)) {
		t.Fatalf("failed solve not retried: %v", err)
	}
}
