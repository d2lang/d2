package hierarchy

import (
	"context"
	"encoding/binary"
	"sync"

	"github.com/d2lang/d2/internal/xsort"
)

type orderMemoKey struct{}
type orderMemo struct {
	mu      sync.Mutex
	entries map[string]*orderResult
}
type orderResult struct {
	done        chan struct{}
	permutation []byte
}

// WithOrderMemo shares the results of the deterministic crossing solver among
// independent placement attempts within one layout. Only permutations survive
// a call. The graph and its nodes always belong to the caller.
func WithOrderMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, orderMemoKey{}, new(orderMemo))
}

type orderInput struct {
	nodes   []*placementNode
	slots   []**placementNode
	indices map[*placementNode]byte
}

// Identify each node by its position in the original rows, followed by
// children in breadth-first order. Slot addresses stay fixed through all
// the sweeps, even for children of reordered parents.
func (in *orderInput) collect(nodes []*placementNode, parent *placementNode) bool {
	if len(nodes) > 256-len(in.nodes) {
		return false
	}
	for i, n := range nodes {
		if n == nil || n.container != parent || !n.isDummy && n.graphNode == nil {
			return false
		}
		in.slots = append(in.slots, &nodes[i])
		in.nodes = append(in.nodes, n)
	}
	return true
}

// key is an exact encoding, not a hash. The crossing solver sees ranks,
// level and child boundaries, topology and the structural degree used to
// order sifting. It runs before coordinate assignment and ignores dimensions.
func (in *orderInput) key(levels map[int][]*placementNode, multi bool) string {
	if len(levels) > 256 {
		return ""
	}
	var k []byte
	if multi {
		k = append(k, 1)
	} else {
		k = append(k, 0)
	}
	k = binary.AppendUvarint(k, uint64(len(levels)))
	for level := 0; level < len(levels); level++ {
		nodes, ok := levels[level]
		if !ok || !in.collect(nodes, nil) {
			return ""
		}
		k = binary.AppendUvarint(k, uint64(len(nodes)))
	}
	in.indices = make(map[*placementNode]byte, len(in.nodes))
	links := 0
	for i := 0; i < len(in.nodes); i++ {
		n := in.nodes[i]
		// Long-edge chains are linear. An ambiguous next dummy could
		// depend on map iteration order, so leave that case uncached.
		links += len(n.aboves) + len(n.belows)
		if links > 2048 || !in.collect(n.children, n) || n.isChainningConnection && len(n.belows) > 1 {
			return ""
		}
		in.indices[n] = byte(i)
	}
	if len(in.indices) != len(in.nodes) {
		return ""
	}
	for _, n := range in.nodes {
		var flags byte
		if n.isDummy {
			flags |= 1
		}
		if n.isChainningConnection {
			flags |= 2
		}
		if n.optimizeChildrenCrossings {
			flags |= 4
		}
		if n.isContainer {
			flags |= 8
		}
		k = append(k, flags)
		k = binary.AppendUvarint(k, uint64(len(n.children)))
		k = binary.AppendVarint(k, int64(n.level))
		k = binary.AppendVarint(k, int64(n.rank))
		k = binary.AppendUvarint(k, uint64(n.degree()))
		for _, neighbors := range [2]map[*placementNode]struct{}{n.aboves, n.belows} {
			k = binary.AppendUvarint(k, uint64(len(neighbors)))
			start := len(k)
			for e := range neighbors {
				id, ok := in.indices[e]
				if !ok {
					return ""
				}
				k = append(k, id)
			}
			if len(neighbors) > 1 {
				xsort.Ordered(k[start:])
			}
		}
	}
	return string(k)
}

func (memo *orderMemo) acquire(key string) (*orderResult, bool) {
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if hit := memo.entries[key]; hit != nil {
		return hit, false
	}
	if len(memo.entries) >= 128 {
		return nil, false
	}
	if memo.entries == nil {
		memo.entries = make(map[string]*orderResult)
	}
	pending := &orderResult{done: make(chan struct{})}
	memo.entries[key] = pending
	return pending, true
}

// optimizeDirectedCrossings coalesces identical searches, including an
// ordinary seed checking the keyword order and a subsequent spacing trial.
// The solver creates its own local work guard. A hit skips that entire
// operation without changing any charges to the graph transaction guard.
func optimizeDirectedCrossings(ctx context.Context, levels map[int][]*placementNode, multi bool) error {
	if ctx == nil || ctx.Done() == nil || len(levels) < 2 {
		return solveDirectedCrossings(ctx, levels, multi)
	}
	memo, _ := ctx.Value(orderMemoKey{}).(*orderMemo)
	if memo == nil {
		return solveDirectedCrossings(ctx, levels, multi)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var input orderInput
	key := input.key(levels, multi)
	if key == "" {
		return solveDirectedCrossings(ctx, levels, multi)
	}
	r, owner := memo.acquire(key)
	if r == nil {
		return solveDirectedCrossings(ctx, levels, multi)
	}
	if owner {
		// Wake waiters even after a panic. A nil permutation means retry.
		defer close(r.done)
		if err := solveDirectedCrossings(ctx, levels, multi); err != nil {
			return err
		}
		// The solver can return early for a trivial group. A hit always
		// renumbers ranks, so cache only results that have canonical ranks.
		for level, nodes := range levels {
			if contiguousRanks(nodes, level, 0) < 0 {
				return nil
			}
		}
		order := make([]byte, len(input.nodes))
		for i, slot := range input.slots {
			order[i] = input.indices[*slot]
		}
		r.permutation = order
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.done:
	}
	if r.permutation == nil {
		return solveDirectedCrossings(ctx, levels, multi)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, id := range r.permutation {
		*input.slots[i] = input.nodes[id]
	}
	initializeRanks(levels)
	return ctx.Err()
}
