package hierarchy

import (
	"context"
	"sync/atomic"
)

// WithKeywordOrderCheck checks whether each keyword scope would have
// exactly the same order under WithKeywordOrder. Inspect the result only
// after joining all trial workers.
func WithKeywordOrderCheck(ctx context.Context) (context.Context, func() bool) {
	var pending atomic.Int64
	return context.WithValue(ctx, orderCheckKey{}, &pending), func() bool { return pending.Load() == 0 }
}

type orderCheckKey struct{}

type rankSlot struct {
	slot **placementNode
	node *placementNode
	rank int
}

func saveRankSlots(slots []rankSlot, nodes []*placementNode) []rankSlot {
	for i, n := range nodes {
		slots = append(slots, rankSlot{&nodes[i], n, n.rank})
		if len(n.children) > 0 {
			slots = saveRankSlots(slots, n.children)
		}
	}
	return slots
}

// The ordinary order may depend on the initial ranks of long-link dummies,
// even when those ranks are not canonical. Restore the ranks as well as the
// sibling lists. No coordinates have been assigned yet.
func restoreRankSlots(slots []rankSlot) {
	for _, s := range slots {
		*s.slot = s.node
		s.node.rank = s.rank
	}
}

func beginOrderCheck(ctx context.Context, levels map[int][]*placementNode) func() {
	pending, _ := ctx.Value(orderCheckKey{}).(*atomic.Int64)
	if pending == nil {
		return nil
	}
	// An unfinished or failed trial can never certify reuse.
	pending.Add(1)
	var initial []rankSlot
	for level := 0; level < len(levels); level++ {
		row, ok := levels[level]
		if !ok {
			return nil
		}
		initial = saveRankSlots(initial, row)
	}
	return func() {
		ordinary := make([]rankSlot, len(initial))
		for i, s := range initial {
			n := *s.slot
			ordinary[i] = rankSlot{s.slot, n, n.rank}
		}
		restoreRankSlots(initial)
		defer func() {
			// A failed optional check falls back to trying both layouts.
			_ = recover()
			restoreRankSlots(ordinary)
		}()
		if err := sweepBothWays(ctx, levels, true); err != nil || ctx.Err() != nil {
			return
		}
		for _, s := range ordinary {
			if *s.slot != s.node || s.node.rank != s.rank {
				return
			}
		}
		pending.Add(-1)
	}
}
