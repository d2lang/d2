package d2ir

import (
	"slices"

	"github.com/d2lang/d2/d2ast"
)

// A deferred spread has to distinguish children declared before and after it,
// even inside an existing map or across files. Ordinary fields have one
// sequence number. Moving a template into a spread or reusing a cached import
// puts its declarations under that occurrence, preserving their internal order.
type fieldOrder struct {
	sequence uint64
	outer    *fieldOrder
}

func (c *compiler) nextFieldOrder() fieldOrder {
	c.fieldOrder++
	return fieldOrder{sequence: c.fieldOrder}
}

func (o fieldOrder) within(outer *fieldOrder) fieldOrder {
	if o.outer == nil {
		o.outer = outer
	} else {
		parent := o.outer.within(outer)
		o.outer = &parent
	}
	return o
}

func (o fieldOrder) before(other fieldOrder) bool {
	if o.outer == other.outer {
		return o.sequence < other.sequence
	}
	// Nested declarations compare lexicographically, starting at the
	// outermost spread/import. Short paths fit on the stack.
	var a, b [4]uint64
	return slices.Compare(o.path(a[:0], false), other.path(b[:0], false)) < 0
}

// inside reports whether o is nested in outer, such as in a glob that wrote it.
func (o fieldOrder) inside(outer fieldOrder) bool {
	for curr := o.outer; curr != nil; curr = curr.outer {
		if curr.sequence == outer.sequence {
			return true
		}
	}
	return false
}

func (o fieldOrder) path(buf []uint64, timeline bool) []uint64 {
	for curr := &o; curr != nil; curr = curr.outer {
		// Non-spread imports nest under zero to give imported defaults
		// lower precedence. The timeline uses only occurrence numbers.
		if !timeline || curr.sequence != 0 {
			buf = append(buf, curr.sequence)
		}
	}
	slices.Reverse(buf)
	return buf
}

// LatestPrimary returns whichever of a and b has the later primary value
// assignment. If only one has a primary value, that field is returned.
func LatestPrimary(a, b *Field) *Field {
	switch {
	case a == nil || a.primary == nil:
		if b != nil && b.primary != nil {
			return b
		}
		return nil
	case b == nil || b.primary == nil:
		return a
	case a.primary.order.before(b.primary.order):
		return b
	default:
		return a
	}
}

// Lazy globs run again when new fields appear. Their assignments still occur
// at the rule, even when the compiler materializes a field after a spread.
func (c *compiler) assignmentOrder() fieldOrder {
	order := c.nextFieldOrder()
	if len(c.globRefContextStack) != 0 {
		order.outer = &c.globRefContextStack[0].order
	}
	return order
}

// Copying an alias materializes this occurrence of its variable. Establish
// its use-site order whether the copy is for an import, a board, or an edit.
func (f *Field) copyAliasMap(parent *Field) *Map {
	order := f.compositeOrder
	m := f.Map().Copy(parent).(*Map)
	m.nestDeclarationOrder(&order)
	return m
}

func (f *Field) nestDeclarationOrder(site *fieldOrder) {
	if f.templateNull != nil {
		order := f.templateNull.within(site)
		f.templateNull = &order
	}
	f.declaration = f.declaration.within(site)
	f.References = fieldRefsWithin(f.References, site)
	if f.primary != nil {
		f.primary.order = f.primary.order.within(site)
	}
	if f.Composite != nil {
		f.compositeOrder = f.compositeOrder.within(site)
	}
	if f.mapReset.sequence != 0 {
		f.mapReset = f.mapReset.within(site)
	}
	if f.shapeStart.sequence != 0 {
		f.shapeStart = f.shapeStart.within(site)
	}
	for i := range f.shapeChanges {
		f.shapeChanges[i].order = f.shapeChanges[i].order.within(site)
	}
	if m := f.Map(); m != nil && m.Parent() == f {
		m.nestDeclarationOrder(site)
	}
}

func (e *Edge) nestDeclarationOrder(site *fieldOrder) {
	e.References = edgeRefsWithin(e.References, site)
	if e.primary != nil {
		e.primary.order = e.primary.order.within(site)
	}
	e.Map().nestDeclarationOrder(site)
}

func (m *Map) nestDeclarationOrder(site *fieldOrder) {
	if m == nil {
		return
	}
	if len(m.clearedFields) > 0 {
		nested := make(map[string]clearedField, len(m.clearedFields))
		for key, order := range m.clearedFields {
			nested[key] = clearedField{order.within(site), order.fromGlob}
		}
		m.clearedFields = nested
	}
	m.sequenceDeletes = combineSequenceDeletions(nil, m.sequenceDeletes, site)
	m.edgePropertyRules = m.edgePropertyRules.clone(func(g *globContext) *globContext { return edgeRuleWithin(g, site) })
	for _, field := range m.Fields {
		field.nestDeclarationOrder(site)
	}
	for _, edge := range m.Edges {
		edge.nestDeclarationOrder(site)
	}
}

// References stay attached to their original source keys. A moved template
// gets its own occurrence positions without changing those of its siblings.
func fieldRefsWithin(refs []*FieldReference, site *fieldOrder) []*FieldReference {
	moved := make([]*FieldReference, len(refs))
	copies := make([]FieldReference, len(refs))
	for i, ref := range refs {
		copies[i] = *ref
		copies[i].order = ref.order.within(site)
		moved[i] = &copies[i]
	}
	return moved
}

func edgeRefsWithin(refs []*EdgeReference, site *fieldOrder) []*EdgeReference {
	moved := make([]*EdgeReference, len(refs))
	copies := make([]EdgeReference, len(refs))
	for i, ref := range refs {
		copies[i] = *ref
		copies[i].order = ref.order.within(site)
		moved[i] = &copies[i]
	}
	return moved
}

// DeclarationOrder gives the first authored occurrence of an object or connection
// after expanding imports and spreads, and its index in the reference list.
// Multiple endpoints of the same key use
// their literal position as a tiebreaker. Later style overrides do not move them.
func DeclarationOrder(n Node) ([]uint64, int) {
	return declarationOrder(n, nil)
}

// CycleChildOrder puts declarations before implicit members. Within
// either group, prefer occurrences inside the cycle over a dotted
// reference from a caller. Import and spread sites remain significant.
func CycleChildOrder(f *Field) []uint64 {
	priority := func(ref *FieldReference) uint64 {
		if ref.DueToGlob() || ref.KeyPath == nil || ref.Context().Key == nil || ref.Context().Key.EdgeIndex != nil {
			return 3
		}
		if ref.Primary() && !ref.InEdge() {
			return 0
		}
		if ref.KeyPathIndex() == 0 {
			return 1
		}
		return 2
	}
	rank := uint64(3)
	for _, ref := range f.References {
		rank = min(rank, priority(ref))
	}
	path, _ := declarationOrder(f, func(ref *FieldReference) bool { return priority(ref) == rank })
	return append([]uint64{rank}, path...)
}

// BranchDeclarationOrder prefers the branch declaration over property
// references so an early style cannot move an empty branch on the timeline.
func BranchDeclarationOrder(f *Field) ([]uint64, int) {
	return declarationOrder(f, (*FieldReference).Primary)
}

// TimelineItemOrder prefers the item or a key that names or shapes it.
// Other properties, such as a tooltip, do not place it on the timeline.
func TimelineItemOrder(f *Field) ([]uint64, int) {
	return declarationOrder(f, func(ref *FieldReference) bool {
		if ref.KeyPath == nil {
			return false
		}
		path := ref.KeyPath.Path
		j := ref.KeyPathIndex() + 1
		if j == len(path) {
			return true
		}
		switch d2ast.Keyword(path[j].Unbox()) {
		case "":
			return true
		case "class", "shape", "label":
			// Both label.near and label: {near: ...} only set options.
			key := ref.Context().Key
			return j+1 == len(path) && key != nil && (key.Value.Map == nil || key.Primary.Unbox() != nil)
		default:
			return false
		}
	})
}

func declarationOrder(n Node, prefer func(*FieldReference) bool) ([]uint64, int) {
	best := make([]uint64, 0, 4)
	var pos d2ast.Position
	priority, index := -1, 0
	consider := func(i int, r Reference, order fieldOrder, direct bool) {
		if r.AST() == nil || r.Context().Key == nil {
			return
		}
		rank := 0
		if !r.DueToGlob() && r.Context().Key.EdgeIndex == nil {
			rank = 1
			if direct {
				rank = 2
			}
		}
		var buf [4]uint64
		path := order.path(buf[:0], true)
		cmp := slices.Compare(path, best)
		at := r.AST().GetRange().Start
		if rank > priority || rank == priority && (cmp < 0 || cmp == 0 && at.Before(pos)) {
			best = append(best[:0], path...)
			pos, priority, index = at, rank, i
		}
	}
	switch n := n.(type) {
	case *Field:
		for i, ref := range n.References {
			consider(i, ref, ref.order, prefer != nil && prefer(ref))
		}
	case *Edge:
		for i, ref := range n.References {
			consider(i, ref, ref.order, false)
		}
	}
	if priority < 0 {
		return nil, 0
	}
	// Positive order components keep a parent declaration ahead of children
	// expanded within that occurrence.
	return append(best, 0, uint64(pos.Line), uint64(pos.Column)), index
}
