package hierarchy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func TestPanelOrdersFinishEveryOpenSubtree(t *testing.T) {
	const size = 12
	root := &layoutgraph.Node{}
	parent := root
	var leaves []*layoutgraph.Node
	for i := 0; i < size; i++ {
		leaves = append(leaves, &layoutgraph.Node{Container: parent})
		if i < size-2 {
			parent = &layoutgraph.Node{Container: parent}
		}
	}
	orders, err := panelOrders(t.Context(), leaves)
	if err != nil || len(orders) != 1<<(size-1) {
		t.Fatalf("binary panel generated %d orders: %v", len(orders), err)
	}
	seen := map[[size]int]bool{}
	for _, r := range orders {
		key := [size]int(r)
		if seen[key] {
			t.Fatal("duplicate", r)
		}
		seen[key] = true
		for i := 0; i < size; i++ {
			group := r[i:]
			if slices.Max(group)-slices.Min(group)+1 != len(group) {
				t.Fatalf("subtree beginning at %d split across %v", i, r)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := panelOrders(ctx, leaves); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}
