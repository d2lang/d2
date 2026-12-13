package routing

import (
	"fmt"
	"math/bits"
)

// searchPriorityQueue is a 1-indexed, pointer-free indexed binary min-heap
// tailored for ovgEdgeRouter.searchWithOptions.
//
// Storing the root at items[1] (with a dummy sentinel at items[0]) aligns
// every sibling pair (2*i, 2*i+1) to the same 32-byte half of a 64-byte cache
// line — zero cache-line splits during siftDown. Items (16B), heapIndex (4B),
// and entryNode (4B) contain zero pointers so Go allocates them in noscan
// spans with zero GC scanning and zero write barriers.
//
// Every heap comparison, resulting heap layout, and work guard charge matches
// priorityQueue / referenceHeap bit-for-bit.
type searchPriorityQueue struct {
	items     []searchQueueItem // 1-indexed: items[0] is sentinel, items[1..len-1] are active
	heapIndex []int32           // entryID -> current 1-based position in items, or -1 once popped
	entryNode []uint32          // entryID -> (uint32(nodeIdx) << 1) | horizontalBit
	hasNaN    bool
}

// searchQueueItem holds one heap element. entryID is assigned strictly
// monotonically on push (0, 1, 2, ...) and never changes on decrease, so
// entryID itself is the exact FIFO tie-break order.
type searchQueueItem struct {
	priority float64
	entryID  int32
}

func (q *searchPriorityQueue) reset() {
	q.items = q.items[:0]
	q.heapIndex = q.heapIndex[:0]
	q.entryNode = q.entryNode[:0]
	q.hasNaN = false
}

func (q *searchPriorityQueue) ensureCap(hint int) {
	if cap(q.items) < hint+1 {
		q.items = make([]searchQueueItem, 0, hint+1)
	}
	if cap(q.heapIndex) < hint {
		q.heapIndex = make([]int32, 0, hint)
		q.entryNode = make([]uint32, 0, hint)
	}
}

func (q *searchPriorityQueue) storage() int {
	return max(cap(q.items), cap(q.heapIndex), cap(q.entryNode))
}

func (q *searchPriorityQueue) empty() bool {
	return len(q.items) <= 1
}

func boolToUint(b bool) uint {
	if b {
		return 1
	}
	return 0
}

func (q *searchPriorityQueue) push(priority float64, nodeIdx int32, isHorizontal bool, guard *routeSearchWorkGuard) (int32, error) {
	if priority != priority {
		q.hasNaN = true
	}
	pos := max(1, len(q.items))
	entryID := int32(len(q.heapIndex))
	item := searchQueueItem{priority: priority, entryID: entryID}
	if guard != nil && guard.used >= guard.fastHeapCap && !guard.canFastAdd(uint64(bits.Len(uint(pos))+2)) {
		if err := guard.add(q.siftUpSteps(pos, item)); err != nil {
			return -1, err
		}
		guard = nil // already charged before mutating the heap
	}
	if len(q.items) == 0 {
		q.items = append(q.items, searchQueueItem{})
	}
	packed := uint32(nodeIdx) << 1
	if isHorizontal {
		packed |= 1
	}
	q.heapIndex = append(q.heapIndex, int32(pos))
	q.entryNode = append(q.entryNode, packed)
	q.items = append(q.items, item)
	q.siftUp(pos, item, guard)
	return entryID, nil
}

func (q *searchPriorityQueue) pop(guard *routeSearchWorkGuard) (nodeIdx int32, isHorizontal bool, priority float64, err error) {
	n := len(q.items) - 1
	if n <= 0 {
		return 0, false, 0, fmt.Errorf("cannot dequeue minimum of empty priority queue")
	}
	// NaN makes the order partial, so use the guarded top-down path.
	if q.hasNaN || guard != nil && guard.used >= guard.fastHeapCap && !guard.canFastAdd(uint64(bits.Len(uint(n))+2)) {
		return q.popSlow(guard)
	}
	items := q.items
	heapIdx := q.heapIndex
	minItem := items[1]
	last := items[n]
	remaining := uint(n - 1)
	q.items = items[:n]
	packed := q.entryNode[minItem.entryID]
	heapIdx[minItem.entryID] = -1
	var steps uint64 = 1
	if remaining >= 1 {
		items = items[:n]
		_ = items[remaining]
		idx := uint(1)
		// Floyd's bottom-up siftDown: since !hasNaN, (priority, entryID) is a
		// strict total order, so descending along the smaller child to a leaf
		// (1 branchless selection per level) and sifting last back up produces
		// the exact same heap array and step count as top-down siftDown with
		// zero 50/50 child-direction branch mispredictions.
		for {
			left := idx << 1
			if left >= remaining {
				if left == remaining {
					cItem := items[left]
					items[idx] = cItem
					heapIdx[cItem.entryID] = int32(idx)
					idx = left
					steps++
				}
				break
			}
			lItem := items[left]
			rItem := items[left+1]
			takeRight := (boolToUint(rItem.priority < lItem.priority) |
				(boolToUint(rItem.priority == lItem.priority) & boolToUint(rItem.entryID < lItem.entryID))) & 1
			smallest := left + takeRight
			cItem := items[smallest]
			items[idx] = cItem
			heapIdx[cItem.entryID] = int32(idx)
			idx = smallest
			steps++
		}
		for idx > 1 {
			parent := idx >> 1
			pItem := items[parent]
			if !(last.priority < pItem.priority || (last.priority == pItem.priority && last.entryID < pItem.entryID)) {
				break
			}
			items[idx] = pItem
			heapIdx[pItem.entryID] = int32(idx)
			idx = parent
			steps--
		}
		items[idx] = last
		heapIdx[last.entryID] = int32(idx)
	}
	if guard != nil {
		guard.used += steps
	}
	return int32(packed >> 1), (packed & 1) != 0, minItem.priority, nil
}

func (q *searchPriorityQueue) popSlow(guard *routeSearchWorkGuard) (int32, bool, float64, error) {
	n := len(q.items) - 1
	last := q.items[n]
	remaining := n - 1
	target, steps := q.siftDownTarget(remaining, last)
	if guard != nil {
		if err := guard.add(steps); err != nil {
			return 0, false, 0, err
		}
	}
	items := q.items
	heapIdx := q.heapIndex
	minItem := items[1]
	q.items = items[:n]
	packed := q.entryNode[minItem.entryID]
	heapIdx[minItem.entryID] = -1
	if remaining >= 1 {
		idx := 1
		for level := int(steps) - 2; level >= 0; level-- {
			child := target >> level
			moved := items[child]
			items[idx] = moved
			heapIdx[moved.entryID] = int32(idx)
			idx = child
		}
		items[target] = last
		heapIdx[last.entryID] = int32(target)
	}
	return int32(packed >> 1), (packed & 1) != 0, minItem.priority, nil
}

func (q *searchPriorityQueue) decrease(entryID int32, priority float64, guard *routeSearchWorkGuard) error {
	if len(q.items) <= 1 {
		return fmt.Errorf("cannot decrease priority in an empty priority queue")
	}
	if entryID < 0 || int(entryID) >= len(q.heapIndex) {
		return fmt.Errorf("cannot decrease priority: entry is nil")
	}
	idx := int(q.heapIndex[entryID])
	if idx < 1 || idx >= len(q.items) || q.items[idx].entryID != entryID {
		return fmt.Errorf("cannot decrease priority: entry is not in the priority queue")
	}
	oldItem := q.items[idx]
	if priority >= oldItem.priority {
		return fmt.Errorf("new priority %v is not less than old priority %v", priority, oldItem.priority)
	}
	if priority != priority {
		q.hasNaN = true
	}
	item := searchQueueItem{priority: priority, entryID: entryID}
	if guard != nil && guard.used >= guard.fastHeapCap && !guard.canFastAdd(uint64(bits.Len(uint(idx))+2)) {
		if err := guard.add(q.siftUpSteps(idx, item)); err != nil {
			return err
		}
		guard = nil
	}
	q.siftUp(idx, item, guard)
	return nil
}

func (q *searchPriorityQueue) siftUp(idx int, item searchQueueItem, guard *routeSearchWorkGuard) {
	items := q.items
	heapIdx := q.heapIndex
	var steps uint64 = 1
	for idx > 1 {
		parent := idx >> 1
		pItem := items[parent]
		if !(item.priority < pItem.priority || (item.priority == pItem.priority && item.entryID < pItem.entryID)) {
			break
		}
		items[idx] = pItem
		heapIdx[pItem.entryID] = int32(idx)
		idx = parent
		steps++
	}
	items[idx] = item
	heapIdx[item.entryID] = int32(idx)
	if guard != nil {
		guard.used += steps
	}
}

// Near a work or cancellation boundary, count first so failure leaves the
// heap unchanged. Away from the boundary siftUp charges as it goes.
func (q *searchPriorityQueue) siftUpSteps(index int, item searchQueueItem) uint64 {
	items := q.items
	var steps uint64 = 1
	for index > 1 {
		parent := index >> 1
		pItem := items[parent]
		if !(item.priority < pItem.priority || (item.priority == pItem.priority && item.entryID < pItem.entryID)) {
			break
		}
		steps++
		index = parent
	}
	return steps
}

func (q *searchPriorityQueue) siftDownTarget(remaining int, item searchQueueItem) (int, uint64) {
	items := q.items
	var steps uint64 = 1
	index := 1
	for {
		left := index << 1
		if left > remaining {
			break
		}
		smallest := left
		sItem := items[left]
		right := left | 1
		if right <= remaining {
			rItem := items[right]
			if rItem.priority < sItem.priority || (rItem.priority == sItem.priority && rItem.entryID < sItem.entryID) {
				smallest = right
				sItem = rItem
			}
		}
		if !(sItem.priority < item.priority || (sItem.priority == item.priority && sItem.entryID < item.entryID)) {
			break
		}
		steps++
		index = smallest
	}
	return index, steps
}
