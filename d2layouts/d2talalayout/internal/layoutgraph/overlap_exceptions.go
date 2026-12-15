package layoutgraph

// StableStructure fixes ancestry and the positions of nodes in g.Nodes.
// UpdateState moves the rollback point but preserves the initial pairwise
// exceptions. A row can therefore answer every trial of the same node,
// even as overlap candidates, node geometry and snapshot slots change.
// Limit the table to 32 bytes of bits per row on small and medium graphs.
// Larger graphs keep the generation marks and sparse exception sets.
type exceptionRow struct {
	skip  [maxExceptionNodes / 64]uint64
	units int64
	ready bool
}

const maxExceptionNodes = 256

func (r *exceptionRow) has(index int) bool {
	return r.skip[index>>6]&(uint64(1)<<(uint(index)&63)) != 0
}

// For a graph too large to retain rows, query the marks from the
// existing walks directly, one candidate at a time.
type containerExclusions struct {
	row        *exceptionRow
	generation uint32
	near       nearExceptions
}

func (e containerExclusions) has(index int, other *Node, t *Transaction) bool {
	if e.row != nil {
		return e.row.has(index)
	}
	return e.near.set != nil && e.near.contains(other) || e.generation != 0 && t.marks.has(&t.PriorGraphState.slots, other, e.generation)
}

func (t *Transaction) walkExceptions(node *Node) (containerExclusions, int64, error) {
	counter := &t.memo.walks
	counter.units = 0
	generation, count, err := t.markContainerExceptions(node, counter)
	if err != nil {
		return containerExclusions{}, 0, err
	}
	if count == 0 {
		generation = 0
	}
	pairs, _ := t.PriorGraphState.existingOverlaps.nearExceptionsOf(node)
	return containerExclusions{generation: generation, near: pairs}, counter.units + count, nil
}

// Count the original walk and one unit per marked relative. Slot marks
// are scratch, so translate them to graph indices before another walk.
func (t *Transaction) fillExceptions(row *exceptionRow, node *Node) error {
	if row.ready {
		return nil
	}
	e, units, err := t.walkExceptions(node)
	if err != nil {
		return err
	}
	if e.generation != 0 || e.near.set != nil {
		for i, other := range t.Graph.Nodes {
			if other != nil && other != node && e.has(i, other, t) {
				row.skip[i>>6] |= uint64(1) << (uint(i) & 63)
			}
		}
	}
	row.units = units
	row.ready = true
	return nil
}

func (t *Transaction) containerExceptions(node *Node, entry *containerMemoEntry, counter *unitCounter) (containerExclusions, error) {
	if len(t.Graph.Nodes) > maxExceptionNodes {
		e, units, err := t.walkExceptions(node)
		counter.units += units
		return e, err
	}
	row := &entry.skips
	if err := t.fillExceptions(row, node); err != nil {
		return containerExclusions{}, err
	}
	counter.units += row.units
	return containerExclusions{row: row}, nil
}

func (t *Transaction) postExceptions(index int, node *Node) *exceptionRow {
	m, n := t.memo, len(t.Graph.Nodes)
	if n > maxExceptionNodes {
		return nil
	}
	// The container pass often just built this row.
	if i := node.memoSlot; i >= 0 && int(i) < len(m.entries) {
		entry := &m.entries[i]
		if entry.node == node && entry.skips.ready {
			return &entry.skips
		}
	}
	if cap(m.post) < n {
		m.post = make([]exceptionRow, n)
	}
	m.post = m.post[:n]
	row := &m.post[index]
	if row.ready {
		return row
	}
	if err := t.fillExceptions(row, node); err != nil {
		// Step the original walk so limit and malformed-graph errors retain
		// their precedence.
		return nil
	}
	return row
}
