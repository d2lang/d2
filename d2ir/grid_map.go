package d2ir

import (
	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/internal/gridmap"
)

// The first occurrence of each area is a bare key in the grid's scope.
// Compile it just like a written key so selectors, spreads and inherited
// boards see the same objects. Keep the source block intact for editing.
func (c *compiler) declareGridAreas(scope *Map, block *d2ast.BlockString, ref *RefContext, deleted map[fieldIndexKey]bool) {
	// A key directly in vars names a variable. A grid inside a variable
	// template, on the other hand, declares children of that template.
	owner, ok := scope.parent.(*Field)
	if !ok || d2ast.Keyword(owner.Name) != "" {
		return
	}
	// Class definitions hold attributes, never child objects.
	if parent := ParentField(owner); parent != nil && d2ast.Keyword(parent.Name) == "classes" {
		return
	}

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

	for _, area := range layout.Areas {
		if c.stopped() {
			return
		}
		if deleted != nil && deleted[makeFieldIndexKey(area.Name)] {
			continue
		}
		r := area.Name.GetRange()
		key := &d2ast.KeyPath{Range: r, Path: []*d2ast.StringBox{d2ast.MakeValueBox(area.Name).StringBox()}}
		c.compileKey(&RefContext{
			Key:      &d2ast.Key{Range: r, Key: key},
			Scope:    ref.Scope,
			ScopeMap: scope,
			ScopeAST: ref.ScopeAST,
		})
	}
}

// A variable can supply the entire block or individual cell names after the
// initial walk. Respect later deletions and the declaration's lexical globs.
func (c *compiler) resolveGridAreas(f *Field) {
	block, ok := f.primary.Value.(*d2ast.BlockString)
	if !ok || hasSubstitution(block) {
		return
	}
	ref := f.PrimarySourceRef()
	if ref == nil {
		return
	}
	scope := ParentMap(f)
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

	globs := scope.globs
	if origin := ref.Context().ScopeMap; origin != nil && enclosingBoardMap(origin) == enclosingBoardMap(scope) {
		globs = origin.globs
	}
	c.globContextStack = append(c.globContextStack, globs)
	c.declareGridAreas(scope, block, ref.Context(), deleted)
	c.globContextStack = c.globContextStack[:len(c.globContextStack)-1]
}
