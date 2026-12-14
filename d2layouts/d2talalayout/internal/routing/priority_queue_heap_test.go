package routing

import (
	"context"
	"math"
	"math/rand"
	"testing"
)

// referenceHeap is the swap-based binary heap the queue replaced (entries
// referenced by pointer, keys read through them), kept as the reference for
// heap positions.
type referenceHeap struct {
	items []*referenceEntry
}

type referenceEntry struct {
	priority float64
	order    uint64
	index    int
}

func (h *referenceHeap) less(i, j int) bool {
	a, b := h.items[i], h.items[j]
	if a.priority != b.priority {
		return a.priority < b.priority
	}
	return a.order < b.order
}

func (h *referenceHeap) swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.items[i].index = i
	h.items[j].index = j
}

func (h *referenceHeap) siftUp(index int) {
	for index > 0 {
		parent := (index - 1) / 2
		if !h.less(index, parent) {
			return
		}
		h.swap(index, parent)
		index = parent
	}
}

func (h *referenceHeap) siftDown(index int) {
	for {
		left := index*2 + 1
		if left >= len(h.items) {
			return
		}
		smallest := left
		right := left + 1
		if right < len(h.items) && h.less(right, left) {
			smallest = right
		}
		if !h.less(smallest, index) {
			return
		}
		h.swap(index, smallest)
		index = smallest
	}
}

func (h *referenceHeap) push(priority float64, order uint64) *referenceEntry {
	entry := &referenceEntry{priority: priority, order: order, index: len(h.items)}
	h.items = append(h.items, entry)
	h.siftUp(entry.index)
	return entry
}

func (h *referenceHeap) pop() *referenceEntry {
	min := h.items[0]
	last := h.items[len(h.items)-1]
	h.items = h.items[:len(h.items)-1]
	min.index = -1
	if len(h.items) > 0 {
		h.items[0] = last
		last.index = 0
		h.siftDown(0)
	}
	return min
}

// The queue must keep exactly the reference heap's layout after every
// operation (decrease charges by heap position), with ties, NaN priorities
// (not a strict weak order) and infinities.
func TestPriorityQueueMatchesSwapHeap(t *testing.T) {
	random := rand.New(rand.NewSource(29))
	priority := func() float64 {
		switch random.Intn(20) {
		case 0:
			return math.NaN()
		case 1:
			return math.Inf(1)
		case 2:
			return math.Inf(-1)
		default:
			return float64(random.Intn(30))
		}
	}
	for trial := range 300 {
		var queue priorityQueue
		var ref referenceHeap
		var entries []*priorityQueueEntry
		var refs []*referenceEntry
		for op := range 400 {
			switch r := random.Intn(10); {
			case r < 5 || queue.empty():
				p := priority()
				entry, err := queue.push(p, nil, false, nil)
				if err != nil {
					t.Fatal(err)
				}
				entries = append(entries, entry)
				refs = append(refs, ref.push(p, uint64(len(refs))))
			case r < 7:
				k := random.Intn(len(entries))
				if entries[k].index < 0 {
					continue
				}
				p := entries[k].priority - float64(1+random.Intn(5))
				if math.IsNaN(entries[k].priority) || !(p < entries[k].priority) {
					continue
				}
				if err := queue.decrease(entries[k], p, nil); err != nil {
					t.Fatal(err)
				}
				refs[k].priority = p
				ref.siftUp(refs[k].index)
			default:
				got, err := queue.pop(nil)
				if err != nil {
					t.Fatal(err)
				}
				want := ref.pop()
				if got.order != want.order {
					t.Fatalf("trial %d op %d: popped order %d, want %d", trial, op, got.order, want.order)
				}
			}
			if len(queue.items) != len(ref.items) {
				t.Fatalf("trial %d op %d: %d items, want %d", trial, op, len(queue.items), len(ref.items))
			}
			for i := range ref.items {
				item := queue.items[i]
				if item.order != ref.items[i].order || int(item.entry.index) != i || item.entry.order != item.order ||
					math.Float64bits(item.priority) != math.Float64bits(item.entry.priority) {
					t.Fatalf("trial %d op %d: heap position %d differs from the swap heap", trial, op, i)
				}
			}
		}
	}
}

func TestSearchPriorityQueueMatchesSwapHeap(t *testing.T) {
	random := rand.New(rand.NewSource(47))
	for _, allowNaN := range []bool{false, true} {
		priority := func() float64 {
			switch random.Intn(20) {
			case 0:
				if allowNaN {
					return math.NaN()
				}
				return 0
			case 1:
				return math.Inf(1)
			case 2:
				return math.Inf(-1)
			default:
				return float64(random.Intn(30))
			}
		}
		for trial := range 200 {
			var sq searchPriorityQueue
			var pq priorityQueue
			var ref referenceHeap
			var sEntries []int32
			var pEntries []*priorityQueueEntry
			var refs []*referenceEntry
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sGuard, err := newRouteSearchWorkGuard(ctx, "", 1_000_000)
			if err != nil {
				t.Fatal(err)
			}
			pGuard, err := newRouteSearchWorkGuard(ctx, "", 1_000_000)
			if err != nil {
				t.Fatal(err)
			}
			for op := range 400 {
				switch r := random.Intn(10); {
				case r < 5 || sq.empty():
					p := priority()
					nodeIdx := int32(op)
					horiz := (op & 1) != 0
					se, err := sq.push(p, nodeIdx, horiz, sGuard)
					if err != nil {
						t.Fatal(err)
					}
					pe, err := pq.push(p, nil, horiz, pGuard)
					if err != nil {
						t.Fatal(err)
					}
					sEntries = append(sEntries, se)
					pEntries = append(pEntries, pe)
					refs = append(refs, ref.push(p, uint64(len(refs))))
				case r < 7:
					k := random.Intn(len(pEntries))
					if pEntries[k].index < 0 {
						continue
					}
					p := pEntries[k].priority - float64(1+random.Intn(5))
					if math.IsNaN(pEntries[k].priority) || !(p < pEntries[k].priority) {
						continue
					}
					if err := sq.decrease(sEntries[k], p, sGuard); err != nil {
						t.Fatal(err)
					}
					if err := pq.decrease(pEntries[k], p, pGuard); err != nil {
						t.Fatal(err)
					}
					refs[k].priority = p
					ref.siftUp(refs[k].index)
				default:
					sNode, sHoriz, sPrio, err := sq.pop(sGuard)
					if err != nil {
						t.Fatal(err)
					}
					pe, err := pq.pop(pGuard)
					if err != nil {
						t.Fatal(err)
					}
					want := ref.pop()
					if pe.order != want.order || sHoriz != pe.isHorizontal ||
						math.Float64bits(sPrio) != math.Float64bits(pe.priority) ||
						sNode < 0 {
						t.Fatalf("allowNaN=%v trial %d op %d: popped mismatch", allowNaN, trial, op)
					}
				}
				if sGuard.used != pGuard.used {
					t.Fatalf("allowNaN=%v trial %d op %d: guard.used=%d want %d", allowNaN, trial, op, sGuard.used, pGuard.used)
				}
				if len(sq.items)-1 != len(ref.items) && !(len(sq.items) == 0 && len(ref.items) == 0) {
					t.Fatalf("allowNaN=%v trial %d op %d: len=%d want %d", allowNaN, trial, op, len(sq.items)-1, len(ref.items))
				}
				for i := range ref.items {
					item := sq.items[i+1]
					if uint64(item.entryID) != ref.items[i].order || int(sq.heapIndex[item.entryID]) != i+1 ||
						math.Float64bits(item.priority) != math.Float64bits(ref.items[i].priority) {
						t.Fatalf("allowNaN=%v trial %d op %d: pos %d differs (got entryID=%d prio=%v idx=%d, want order=%d prio=%v)",
							allowNaN, trial, op, i, item.entryID, item.priority, sq.heapIndex[item.entryID], ref.items[i].order, ref.items[i].priority)
					}
				}
			}
		}
	}
}

// Every operation below would move an item up or down at least one level.
// The single remaining work unit cannot cover that extra movement.
func TestSearchPriorityQueueGuardFailureDoesNotMutate(t *testing.T) {
	var q searchPriorityQueue
	for i := range 3 {
		if _, err := q.push(float64(i+1), int32(i), false, nil); err != nil {
			t.Fatal(err)
		}
	}
	guard, err := newRouteSearchWorkGuard(context.Background(), Default, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = q.push(0, 3, false, guard)
	requireRouteSearchLimit(t, err)
	requireRouteSearchLimit(t, q.decrease(2, 0, guard))
	_, _, _, err = q.pop(guard)
	requireRouteSearchLimit(t, err)
	for i := range 3 {
		node, _, priority, err := q.pop(nil)
		if err != nil || node != int32(i) || priority != float64(i+1) {
			t.Fatalf("pop %d: node %d priority %v err %v", i, node, priority, err)
		}
	}
	if !q.empty() || guard.used != 0 {
		t.Fatalf("remaining items: %d, charged: %d", len(q.items)-1, guard.used)
	}
}

func TestSearchQueuePriorityBits(t *testing.T) {
	for _, special := range []float64{0, math.Copysign(0, -1), -1, math.Inf(-1), math.SmallestNonzeroFloat64, math.Inf(1)} {
		var q searchPriorityQueue
		var ref referenceHeap
		for i := range 96 {
			v := [...]float64{math.Inf(1), 0, math.SmallestNonzeroFloat64, 1, math.Nextafter(1, 2), math.MaxFloat64}[i%6]
			if i == 40 {
				v = special
			}
			if _, err := q.push(v, int32(i), false, nil); err != nil {
				t.Fatal(err)
			}
			ref.push(v, uint64(i))
		}
		if q.useFloatOrder != math.Signbit(special) {
			t.Fatalf("wrong comparison path for %v", special)
		}
		for !q.empty() {
			want := ref.pop()
			node, _, p, err := q.pop(nil)
			if err != nil || uint64(node) != want.order || math.Float64bits(p) != math.Float64bits(want.priority) {
				t.Fatalf("with %v, got node %d priority %v err %v, want node %d priority %v", special, node, p, err, want.order, want.priority)
			}
		}
		q.reset()
		if q.useFloatOrder {
			t.Fatal("leaked comparison mode")
		}
	}
}
