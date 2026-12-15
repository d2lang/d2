package d2ir

import (
	"context"
	"slices"

	"github.com/d2lang/d2/d2ast"
)

// Graph compilation unifies actor declarations from separate sequence frames
// after ordinary IR deletes have already taken effect in each local map.
// Entries are immutable so board copies can share the same list. Including a
// template or an import adds one link with the order of that occurrence.
type sequenceDeletion struct {
	previous *sequenceDeletion
	included *sequenceDeletion
	path     []d2ast.String
	order    fieldOrder
	// Retain only the shape selectors of a removed object. A nested frame
	// may have the same ID as an actor on the enclosing diagram.
	selectors  []*Field
	imported   bool
	hasImports bool // Includes earlier clears and nested import histories.
}

func combineSequenceDeletions(previous, included *sequenceDeletion, site *fieldOrder) *sequenceDeletion {
	if included == nil {
		return previous
	}
	if site == nil && previous == nil {
		return included
	}
	d := &sequenceDeletion{previous: previous, included: included}
	d.hasImports = included.hasImports || previous != nil && previous.hasImports
	if site != nil {
		d.order = *site
	}
	return d
}

func (m *Map) rememberSequenceDeletion(f *Field, order fieldOrder) {
	path := []d2ast.String{f.Name}
	// An empty style holder disappears along with its last property. Anchor
	// property deletions at the object where all of its declarations meet.
	for p := ParentField(m); p != nil && p.Name != nil && p.Name.IsUnquoted(); p = ParentField(m) {
		switch d2ast.Keyword(p.Name) {
		case "style", "label", "shape", "layout", "icon", "fill-pattern":
			path = append(path, p.Name)
			m = ParentMap(p)
		default:
			p = nil
		}
		if p == nil {
			break
		}
	}
	slices.Reverse(path)
	deletion := sequenceDeletion{path: path, order: order}
	if len(path) == 1 && f.Map() != nil {
		deletion.imported = f.ImportAST() != nil
		for _, name := range []string{"shape", "layout", "class"} {
			if attr := f.Map().GetField(d2ast.FlatUnquotedString(name)); attr != nil {
				selector := &Field{Name: attr.Name}
				if scalar := attr.Primary(); scalar != nil {
					selector.primary = scalar.Copy(selector).(*Scalar)
				}
				if arr, ok := attr.Composite.(*Array); name == "class" && ok {
					selector.Composite = arr.Copy(selector).(*Array)
				}
				deletion.selectors = append(deletion.selectors, selector)
			}
		}
	}
	previous := m.sequenceDeletes
	// Repeated clears of an unchanged name have only one effect. Keep shape-
	// dependent entries separate because a frame can share an actor's name.
	if previous != nil && len(deletion.selectors) == 0 && len(previous.selectors) == 0 &&
		slices.EqualFunc(previous.path, path, func(a, b d2ast.String) bool {
			return makeFieldIndexKey(a) == makeFieldIndexKey(b)
		}) {
		if !previous.order.before(order) {
			return
		}
		previous = previous.previous
	}
	deletion.previous = previous
	deletion.hasImports = deletion.imported || previous != nil && previous.hasImports
	m.sequenceDeletes = &deletion
}

// HasSequenceDeletions reports whether this occurrence has field deletions to
// reconcile with declarations from other frames.
func (m *Map) HasSequenceDeletions() bool { return m.sequenceDeletes != nil }

// Charge only repeated visits during sequence normalization. Ordinary boards
// share these records without expanding them, even when they use many nulls.
func (d *sequenceDeletion) walk(ctx context.Context, budget *variableExpansionBudget, visit func(*sequenceDeletion, fieldOrder)) error {
	if d == nil {
		return nil
	}
	if budget.sequenceDeletesSeen == nil {
		budget.sequenceDeletesSeen = make(map[*sequenceDeletion]struct{})
	}
	type occurrence struct {
		deletions *sequenceDeletion
		outer     *fieldOrder
	}
	stack := []occurrence{{deletions: d}}
	for len(stack) != 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for entry := next.deletions; entry != nil; entry = entry.previous {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, seen := budget.sequenceDeletesSeen[entry]; seen {
				if err := budget.reserve(1); err != nil {
					return err
				}
			} else {
				budget.sequenceDeletesSeen[entry] = struct{}{}
			}
			order := entry.order
			if next.outer != nil && order.sequence != 0 {
				order = order.within(next.outer)
			}
			if entry.included == nil {
				visit(entry, order)
				continue
			}
			outer := next.outer
			if order.sequence != 0 {
				outer = &order
			}
			stack = append(stack, occurrence{entry.included, outer})
		}
	}
	return nil
}

// ClearedSequenceInteractions distinguishes an omitted link or tooltip on a
// continuation page from an explicit null. Live values take precedence over
// this history if the author later sets the property again.
func (m *Map) ClearedSequenceInteractions(ctx context.Context) (link, tooltip bool, err error) {
	link, tooltip, _, err = m.ClearedSequenceNoteFields(ctx)
	return
}

// ClearedSequenceNoteFields includes the icon alongside link and tooltip
// overrides so that a promoted continuation can explicitly omit any of them.
func (m *Map) ClearedSequenceNoteFields(ctx context.Context) (link, tooltip, icon bool, err error) {
	err = m.sequenceDeletes.walk(ctx, ensureVariableExpansionBudget(m), func(d *sequenceDeletion, _ fieldOrder) {
		if len(d.path) == 1 {
			switch d2ast.Keyword(d.path[0]) {
			case "link":
				link = true
			case "tooltip":
				tooltip = true
			case "icon":
				icon = true
			}
		}
	})
	return
}

// VisitDeletedSequenceImports recovers the shape of a removed import before
// deciding whether its name is shared across participant declarations.
func (m *Map) VisitDeletedSequenceImports(ctx context.Context, visit func(*Field)) error {
	if m.sequenceDeletes == nil || !m.sequenceDeletes.hasImports {
		return nil
	}
	return m.sequenceDeletes.walk(ctx, ensureVariableExpansionBudget(m), func(d *sequenceDeletion, _ fieldOrder) {
		if d.imported && len(d.selectors) != 0 {
			original := &Field{Name: d.path[0], parent: m}
			original.Composite = &Map{parent: original, Fields: d.selectors}
			visit(original)
		}
	})
}

// ApplySequenceDeletions shares null assignments among maps that declare the
// same participant or timeline item. The maps still have their original edges,
// which lets removal of an endpoint also remove its earlier messages.
// Additional targets receive deletions without contributing their own.
func ApplySequenceDeletions(ctx context.Context, scopes []*Map, accepts func(*Field) bool, targets ...*Map) error {
	if len(scopes) == 0 {
		return nil
	}
	type deletionTree struct {
		order    fieldOrder
		children map[fieldIndexKey]*deletionTree
	}
	root := new(deletionTree)
	budget := ensureVariableExpansionBudget(scopes[0])
	for _, m := range scopes {
		err := m.sequenceDeletes.walk(ctx, budget, func(deletion *sequenceDeletion, order fieldOrder) {
			if accepts != nil && (len(deletion.selectors) != 0 || m.sequenceDeletes.hasImports && len(deletion.path) == 1) {
				original := &Field{Name: deletion.path[0], parent: m}
				original.Composite = &Map{parent: original, Fields: deletion.selectors}
				if !accepts(original) {
					return
				}
			}
			node := root
			for _, name := range deletion.path {
				key := makeFieldIndexKey(name)
				if node.children == nil {
					node.children = make(map[fieldIndexKey]*deletionTree)
				}
				if node.children[key] == nil {
					node.children[key] = new(deletionTree)
				}
				node = node.children[key]
			}
			if node.order.before(order) {
				node.order = order
			}
		})
		if err != nil {
			return err
		}
	}
	var apply func(*Map, *deletionTree)
	apply = func(m *Map, node *deletionTree) {
		for i := len(m.Fields) - 1; i >= 0; i-- {
			f := m.Fields[i]
			deletion := node.children[makeFieldIndexKey(f.Name)]
			if deletion == nil || node == root && accepts != nil && !accepts(f) {
				continue
			}
			if deletion.order.sequence != 0 {
				m.deleteEdgesForReferences(f.References, &deletion.order)
				if !f.retainAfter(deletion.order) {
					m.deleteField(f)
					continue
				}
			}
			if f.Map() != nil && len(deletion.children) > 0 {
				apply(f.Map(), deletion)
			}
		}
	}
	if len(root.children) != 0 {
		for _, m := range append(scopes, targets...) {
			apply(m, root)
		}
	}
	return nil
}

// A path escaping vars writes to the enclosing diagram at definition time.
// It has no template occurrence to remove, even if the variable is unused.
func (ctx *RefContext) escapesVariables() bool {
	if ctx.ScopeMap == nil {
		return ctx.importedVarsEscape
	}
	depth := ctx.parentDepth()
	if depth == 0 || !IsVar(ctx.ScopeMap) {
		return false
	}
	target := ctx.ScopeMap
	for ; depth > 0 && target != nil; depth-- {
		target = ParentMap(target)
	}
	return !IsVar(target)
}

func parentDepth(k *d2ast.KeyPath) int {
	if k != nil {
		for i, part := range k.Path {
			s := part.Unbox()
			if !s.IsUnquoted() || s.ScalarString() != "_" {
				return i
			}
		}
	}
	return 0
}

func (ctx *RefContext) parentDepth() int {
	if ctx.Key == nil {
		return 0
	}
	if n := parentDepth(ctx.Key.Key); n > 0 {
		return n
	}
	if ctx.Edge != nil {
		return max(parentDepth(ctx.Edge.Src), parentDepth(ctx.Edge.Dst))
	}
	return 0
}

// PruneSequenceFrameReferences drops timeline entries whose lexical frame
// was removed. Parent-relative keys can live outside that frame in the IR,
// even in the root map. A board copy has its own map pointers, so compare
// the declaring path and order in the current board.
func (m *Map) PruneSequenceFrameReferences(diagram *Map, base []d2ast.String, frame func(*Map) bool, removedInstance func(Reference) bool) {
	removed := func(r Reference) bool {
		ctx := r.Context()
		if ctx == nil || ctx.parentDepth() == 0 {
			return false
		}
		scope := ctx.ScopeMap
		if scope == nil || IsVar(scope) {
			return ctx.Scope != nil && (ctx.Key.Key == nil || parentDepth(ctx.Key.Key) > 0) &&
				!ctx.escapesVariables() && removedInstance(r)
		}
		path := BoardIDA(scope)
		if len(path) <= len(base) || !edgePathEqual(path[:len(base)], base) {
			return false
		}
		for len(path) > len(base) {
			if frame(scope) {
				f := diagram.getFieldIndexed(path[len(base):]...)
				return f == nil || ParentField(scope).declaration.before(f.declaration)
			}
			scope = ParentMap(scope)
			path = path[:len(path)-1]
		}
		return false
	}
	for i := len(m.Edges) - 1; i >= 0; i-- {
		e := m.Edges[i]
		if len(e.References) == 0 {
			continue
		}
		matches := func(r *EdgeReference) bool { return removed(r) }
		if slices.ContainsFunc(e.References, matches) {
			_, decl := DeclarationOrder(e)
			if removed(e.References[decl]) {
				m.removeEdge(i)
				continue
			}
			e.References = slices.DeleteFunc(e.References, matches)
		}
	}
	for i := len(m.Fields) - 1; i >= 0; i-- {
		f := m.Fields[i]
		if len(f.References) == 0 || f.Name == nil || d2ast.Keyword(f.Name) != "" {
			continue
		}
		f.References = slices.DeleteFunc(f.References, func(r *FieldReference) bool { return removed(r) })
		if len(f.References) == 0 {
			m.removeField(i)
		}
	}
}
