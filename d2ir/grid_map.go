package d2ir

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/internal/gridmap"
)

// Both grid-map and layout.map declare cells directly on the container.
// The latter's immediate parent only holds options, never child objects.
func gridAreaScope(f *Field) *Map {
	if d2ast.Keyword(f.Name) == "grid-map" {
		return ParentMap(f)
	}
	if f.Name != nil && strings.EqualFold(f.Name.ScalarString(), "map") {
		if layout := ParentField(f); layout != nil && d2ast.Keyword(layout.Name) == "layout" {
			return ParentMap(layout)
		}
	}
	return nil
}

// The first occurrence of each area is a bare key in the grid's scope.
// Compile it just like a written key so selectors, spreads and inherited
// boards see the same objects. Keep the source block intact for editing.
func (c *compiler) declareGridAreas(scope *Map, value *Scalar, ref *RefContext, deleted map[fieldIndexKey]bool, missingOnly bool) {
	// A key directly in vars names a variable. A grid inside a variable
	// template, on the other hand, declares children of that template.
	owner, ok := scope.parent.(*Field)
	if !ok {
		return
	}
	// Class definitions hold attributes, never child objects.
	parent := ParentField(owner)
	if parent != nil && d2ast.Keyword(parent.Name) == "classes" {
		return
	}
	// Board and variable names can themselves be keywords such as layout.
	if d2ast.Keyword(owner.Name) != "" && NodeBoardKind(scope) == "" && (parent == nil || d2ast.Keyword(parent.Name) != "vars") {
		return
	}

	block := value.Value.(*d2ast.BlockString)
	layout, cached := c.gridMaps[block]
	if !cached {
		// Invalid maps are diagnosed by the graph compiler, alongside the
		// other grid attributes. Do not introduce partially parsed children.
		layout, _ = gridmap.Parse(block)
		if len(c.globRefContextStack) != 0 {
			if c.gridMaps == nil {
				c.gridMaps = make(map[*d2ast.BlockString]*gridmap.Map)
			}
			c.gridMaps[block] = layout
		}
	}
	if layout == nil {
		return
	}

	if value.gridMapID == 0 {
		c.gridMapID++
		value.gridMapID = c.gridMapID
	}
	scope.gridMapID = value.gridMapID
	for _, area := range layout.Areas {
		if c.stopped() {
			return
		}
		if deleted != nil && deleted[makeFieldIndexKey(area.Name)] {
			continue
		}
		// Spreading a whole container already copied its declared cells.
		if missingOnly {
			if child := scope.lookupField(area.Name); child != nil && child.hasGridDeclaration(value.gridMapID) {
				continue
			}
		}
		r := area.Name.GetRange()
		key := &d2ast.KeyPath{Range: r, Path: []*d2ast.StringBox{d2ast.MakeValueBox(area.Name).StringBox()}}
		c.compileKey(&RefContext{
			ArrayItem: ref.ArrayItem,
			gridMapID: value.gridMapID,
			Key:       &d2ast.Key{Range: r, Key: key},
			Scope:     ref.Scope,
			ScopeMap:  scope,
			ScopeAST:  ref.ScopeAST,
		})
	}
}

// undeclaredGridMap returns the map option of a layout whose cells are not
// declared in the container yet. Cells deleted since then do not count.
func (f *Field) undeclaredGridMap() *Field {
	if f.Map() == nil || d2ast.Keyword(f.Name) != "layout" {
		return nil
	}
	area := f.Map().lookupField(d2ast.FlatUnquotedString("map"))
	if area == nil || area.primary == nil {
		return nil
	}
	if block, ok := area.primary.Value.(*d2ast.BlockString); !ok || hasSubstitution(block) {
		return nil
	}
	if id := area.primary.gridMapID; id != 0 && id == ParentMap(f).gridMapID {
		return nil
	}
	return area
}

// A variable may supply a whole layout, or spread just its options. In
// either case the original map is ordinary variable data, so its cells
// must be declared at the use site rather than under the variable.
func (c *compiler) resolveLayoutTemplate(layout *Field) {
	area := layout.undeclaredGridMap()
	if area == nil {
		return
	}
	source := area
	if layout.primary != nil {
		source = layout
	}
	block := area.primary.Value.(*d2ast.BlockString)
	if c.reserveVariableExpansion(block, int64(len(block.Value))) {
		c.resolveGridAreas(source, ParentMap(layout), area.primary, true)
	}
}

// A variable can supply the entire block or individual cell names after the
// initial walk. Respect later deletions and the declaration's lexical globs.
func (c *compiler) resolveGridAreas(f *Field, scope *Map, value *Scalar, missingOnly bool) {
	block := value.Value.(*d2ast.BlockString)
	if scope == nil || hasSubstitution(block) {
		return
	}
	ref := f.PrimarySourceRef()
	if ref == nil {
		return
	}
	var deleted map[fieldIndexKey]bool
	if scope.sequenceDeletes != nil {
		// The deletion log retained for sequence frames records all ordinary
		// field clears, including those in inherited boards and spreads.
		deleted = make(map[fieldIndexKey]bool)
		err := scope.sequenceDeletes.walk(c.ctx, c.variableExpansion, func(d *sequenceDeletion, order fieldOrder) {
			if len(d.path) == 1 && f.primary.order.before(order) {
				deleted[makeFieldIndexKey(d.path[0])] = true
			}
		})
		if !c.recordExpansionError(block, err) {
			return
		}
	}

	globs, written := scope.globs, f.primary.order
	origin, key := ref.Context().ScopeMap, ref.Context().Key
	if isTypedOptionMap(origin) {
		// Globs see the scope where the layout is written, not its options.
		// The container's own globs apply even if they precede it.
		written = fieldOrder{}
		for _, r := range ParentField(origin).References {
			if k := r.context.Key; k != nil && k.Value.Map == ref.Context().Scope {
				key, origin = k, r.context.ScopeMap
				break
			}
		}
	}
	if origin != nil && !isTypedOptionMap(origin) {
		board := enclosingBoardMap(scope)
		if NodeBoardKind(origin) != "" {
			// A scenario or step inherits the layout, but has its own globs.
			origin = board
		}
		if origin != scope && enclosingBoardMap(origin) == board {
			globs = slices.Clip(origin.globs)
			for _, g := range scope.globs {
				// Globs written later in the container apply to its cells too.
				if g.refctx.ScopeMap == scope && written.before(g.refctx.order) {
					globs = append(globs, g)
				}
			}
		}
	}
	for i := len(globs) - 1; i >= 0; i-- {
		if rule := globs[i].refctx; rule.Key.HasMultiGlob() && (key == rule.Key || f.primary.order.inside(rule.order)) {
			// A recursive glob that writes this layout skips its own cells.
			globs = append(globs[:i:i], globs[i+1:]...)
		}
	}
	c.globContextStack = append(c.globContextStack, globs)
	c.declareGridAreas(scope, value, ref.Context(), deleted, missingOnly)
	c.globContextStack = c.globContextStack[:len(c.globContextStack)-1]
}

// A malformed grid map may have no primary scalar. It is still a
// default if supplied only by a glob, even when written as an empty map.
func (f *Field) gridMapDefault() bool {
	if f == nil || len(f.References) == 0 || f.primary != nil && !f.primary.FromGlob() {
		return false
	}
	return !slices.ContainsFunc(f.References, func(r *FieldReference) bool { return !r.dueToGlob })
}

// Resolve both spellings of a grid map together. Two explicit maps still
// reach the graph compiler for its conflict diagnostic.
func (m *Map) resolveGridMapDefaults() uint32 {
	flat := m.lookupField(d2ast.FlatUnquotedString("grid-map"))
	key := d2ast.FlatUnquotedString("layout")
	layout := m.lookupField(key)
	scoped := layout.Map().lookupField(d2ast.FlatUnquotedString("map"))
	mode := layout
	if mode == nil || mode.primary == nil || mode.primary.FromGlob() {
		if board := ParentBoard(m); board != nil {
			classes := board.Map().lookupField(d2ast.FlatUnquotedString("classes")).Map()
			if inherited := inheritedProperty(m, classes, key); inherited != nil {
				mode = inherited
			}
		}
	}
	otherMode := mode != nil && mode.primary != nil && !strings.EqualFold(mode.primary.Value.ScalarString(), "grid")
	if flat.gridMapDefault() && (otherMode || scoped != nil) {
		m.deleteField(flat)
		flat = nil
	}
	if scoped.gridMapDefault() && (otherMode || flat != nil) && layout.Map().Parent() == layout {
		layout.Map().deleteField(scoped)
		scoped = nil
	}
	if !otherMode && scoped != nil && scoped.primary != nil {
		return scoped.primary.gridMapID
	}
	if flat != nil && flat.primary != nil {
		return flat.primary.gridMapID
	}
	return 0
}

func (f *Field) hasGridDeclaration(active uint32) bool {
	return f.firstGridDeclaration(active) != nil
}

func (f *Field) firstGridDeclaration(active uint32) *FieldReference {
	var first *FieldReference
	for _, ref := range f.References {
		if id := ref.context.gridMapID; id != 0 {
			if id != active {
				continue
			}
		} else if ref.dueToGlob && !(ref.InEdge() && !ref.KeyPath.HasGlob()) {
			// A literal endpoint can declare a cell even when the other
			// endpoint matches several cells.
			continue
		}
		if first == nil || ref.order.before(first.order) {
			first = ref
		}
	}
	return first
}

// A lazy glob can declare areas before a written layout replaces its map or
// switches mode. Keep independent declarations and endpoints, but don't let
// a matching style glob keep an otherwise discarded cell alive.
func (m *Map) removeOverriddenGridAreas() bool {
	active := m.resolveGridMapDefaults()
	// Compact once, then unlink discarded fields from the end. Repeatedly
	// shifting all the replacement cells would be quadratic for large maps.
	kept := 0
	reorder := false
	for i, f := range m.Fields {
		n := len(f.References)
		var origin uint32
		if n > 0 {
			origin = f.References[0].context.gridMapID
		}
		f.References = slices.DeleteFunc(f.References, func(r *FieldReference) bool {
			return r.context.gridMapID != 0 && r.context.gridMapID != active
		})
		if len(f.References) < n {
			first := f.firstGridDeclaration(active)
			if first == nil {
				continue
			}
			// An inactive map cannot set the spelling or declaration order
			// of a cell retained by another declaration.
			if origin != 0 && origin != active && first.String != nil {
				f.Name = first.String
				f.declaration = first.order
				reorder = true
			}
		}
		if i != kept {
			m.Fields[kept], m.Fields[i] = f, m.Fields[kept]
		}
		kept++
	}
	pruned := len(m.Fields) > kept
	for len(m.Fields) > kept {
		m.removeField(len(m.Fields) - 1)
	}
	if reorder {
		// A chain shares one occurrence. Compare its endpoints by literal
		// position, including endpoints that never belonged to the map.
		// Leave reference order intact for sequences and inherited boards.
		for _, f := range m.Fields {
			if ref := f.firstGridDeclaration(active); ref != nil && ref.InEdge() && ref.String != nil {
				at := ref.String.GetRange().Start
				f.declaration = fieldOrder{sequence: uint64(at.Line)<<32 | uint64(at.Column), outer: &ref.order}
			}
		}
		m.sortFieldsByDeclaration()
	}
	return pruned
}

// A wildcard endpoint has no reference on the matched cell, and all
// expansions share one source context. Drop only the concrete paths
// that no longer resolve, including links stored on an enclosing grid.
func (m *Map) removeDiscardedGridEdges() {
	n := len(m.Edges)
	m.Edges = slices.DeleteFunc(m.Edges, func(e *Edge) bool {
		if len(e.References) == 0 || !e.References[0].dueToGlob {
			return false
		}
		src := e.References[0].context.Edge
		return src != nil && (src.Src.HasGlob() && m.getFieldIndexed(e.ID.SrcPath...) == nil ||
			src.Dst.HasGlob() && m.getFieldIndexed(e.ID.DstPath...) == nil)
	})
	if len(m.Edges) != n {
		m.edgeIndex, m.edgeIndexSize = nil, 0
		m.markStructureChanged()
	}
}
