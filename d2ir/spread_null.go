package d2ir

import (
	"slices"

	"github.com/d2lang/d2/d2ast"
)

type spreadNull struct {
	fromGlob bool
	field    *Field
	order    fieldOrder
	source   d2ast.Node
}

// These properties can be inherited from a class at graph compilation.
// Keep their explicit null so the class value does not reappear.
func retainsAttributeNull(f *Field) bool {
	if key := d2ast.Keyword(f.Name); key == "width" || key == "height" {
		return isObjectAttribute(f)
	}
	for _, name := range [...]string{"fill", "style", "label"} {
		if f == nil || f.Name == nil || !f.Name.IsUnquoted() || f.Name.ScalarString() != name {
			return false
		}
		f = ParentField(f)
	}
	return true
}

func (c *compiler) setFieldPrimary(f *Field, value d2ast.Scalar) {
	old := f.primary
	// A class scalar and a list select the same property. Other D2 fields
	// can intentionally have both a primary and a composite value.
	if _, list := f.Composite.(*Array); list && d2ast.Keyword(f.Name) == "class" {
		f.setComposite(nil)
	}
	order := c.assignmentOrder()
	f.primary = &Scalar{parent: f, Value: value, order: order, implicit: c.currentImplicit(ParentMap(f))}
	if _, null := value.(*d2ast.Null); null && IsVar(ParentMap(f)) {
		// Ordinary nulls delete their field during compilation. A null inside
		// vars remains a value so it can shadow a variable from an outer scope.
		c.hasTemplateNull = true
		f.templateNull = &order
	} else if isTypedOptionField(f) {
		if old == nil {
			f.shapeStart = order
		} else if same, known := f.sameOptionScalar(old.Value, value); known {
			if !same && !order.before(old.order) {
				f.shapeStart = order
				f.resetShapeOptionsBefore(order)
			}
		} else {
			f.recordShapeChange(old, f.primary, order)
		}
	}
}

// A literal null in a map variable becomes a deletion where the map is spread.
// Delay removal until the walk is done: a deletion can precede its own spread
// placeholder in the field slice, and another spread can recreate the field.
func (c *compiler) collectSpreadNulls(dst, src *Map, site *spreadSite) {
	for _, from := range src.Fields {
		if from.Name == nil || d2ast.Keyword(from.Name) == "vars" {
			continue
		}
		to := dst.getFieldIndexed(from.Name)
		if to == nil {
			continue
		}
		if from.templateNull != nil {
			order := site.place(*from.templateNull)
			c.spreadNulls = append(c.spreadNulls, spreadNull{fromGlob: from.primary != nil && from.primary.implicit&implicitGlob != 0, field: to, order: order, source: site.source.LastRef().AST()})
		}
		if from.Map() != nil && to.Map() != nil {
			c.collectSpreadNulls(to.Map(), from.Map(), site)
		}
	}
	for _, from := range src.Edges {
		if from.Map() == nil {
			continue
		}
		matches := dst.getEdgesIndexed(from.ID)
		if len(matches) > 0 && matches[0].Map() != nil {
			c.collectSpreadNulls(matches[0].Map(), from.Map(), site)
		}
	}
}

func (c *compiler) finishSpreadNulls() {
	if len(c.spreadNulls) == 0 || c.stopped() {
		return
	}
	reorder := make(map[*Map]bool)
	for _, deletion := range c.spreadNulls {
		f, order := deletion.field, deletion.order
		if f.templateNull == nil || order.before(*f.templateNull) {
			continue
		}
		m := ParentMap(f)
		if _, option := clearedOptionKey(f.Name); option && isTypedOptionMap(m) && f.primary != nil {
			// An explicit value and a glob clear (or vice versa) have a
			// definite winner even if the later declaration was expanded first.
			if deletion.fromGlob != (f.primary.implicit&implicitGlob != 0) {
				f.templateNull = nil
				if !deletion.fromGlob {
					m.recordClearedField(f.Name, order, false)
					m.deleteField(f)
				}
				continue
			}
			if _, null := f.primary.Value.(*d2ast.Null); null {
				m.recordClearedField(f.Name, order, deletion.fromGlob)
				m.deleteField(f)
				f.templateNull = nil
				continue
			}
		}
		m.rememberSequenceDeletion(f, order)
		f.templateNull = nil
		// Resolve reserved properties at the use site. A variable named
		// label can supply an ordinary style map as well as a frame caption.
		if retainsAttributeNull(f) {
			continue
		}
		// Imports may still contain an earlier spread supplied by the caller.
		c.recordSpreadDeletionBefore(m, &spreadMember{field: f.Name}, deletion.source, &order)
		if !c.reserveVariableCopy(deletion.source, f) {
			return
		}
		if f.Map() != nil && f.Map().Parent() != f {
			f.setComposite(f.copyAliasMap(f))
		}
		// A later reference can recreate an endpoint. Its earlier incident
		// edges still belonged to the deleted occurrence.
		m.deleteEdgesForReferences(f.References, &order)
		if f.retainAfter(order) {
			reorder[m] = true
		} else {
			m.recordClearedField(f.Name, order, deletion.fromGlob)
			m.deleteField(f)
		}
	}
	for m := range reorder {
		m.sortFieldsByDeclaration()
	}
}

// Several uses of an edge template can share an edge ID and source context.
// Retain only the creation and edits after its endpoint was recreated.
func (e *Edge) recreatedAfter(cutoff fieldOrder) bool {
	recreated := slices.ContainsFunc(e.References, func(ref *EdgeReference) bool {
		return cutoff.before(ref.order) && ref.context.Key.EdgeIndex == nil
	})
	if !recreated {
		return false
	}
	e.References = slices.DeleteFunc(e.References, func(ref *EdgeReference) bool {
		return !cutoff.before(ref.order)
	})
	if e.primary != nil && !cutoff.before(e.primary.order) {
		e.primary = nil
	}
	if m := e.Map(); m != nil {
		m.discardBefore(cutoff)
		if len(m.Fields)+len(m.Edges) == 0 && !slices.ContainsFunc(e.References, func(ref *EdgeReference) bool { return ref.context.Key.Value.Map != nil }) {
			e.map_ = nil
		}
	}
	return true
}
