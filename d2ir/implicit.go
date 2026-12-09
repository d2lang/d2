package d2ir

import "github.com/d2lang/d2/d2ast"

// implicitKind records how a field, scalar, or edge was supplied without being
// authored directly on its destination object.
type implicitKind uint8

const (
	implicitGlob implicitKind = 1 << iota
	implicitVar
	implicitInherited
	implicitSpreadImport
)

func (c *compiler) currentImplicit(m *Map) implicitKind {
	var kind implicitKind
	if c != nil && len(c.globRefContextStack) > 0 {
		kind |= implicitGlob
	}
	if m != nil && m.inVariableData() {
		kind |= implicitVar
	}
	return kind
}

// Implicit reports whether this scalar value was supplied through an implicit
// mechanism (glob, variable map/spread, board inheritance, or non-board import).
func (s *Scalar) Implicit() bool {
	return s != nil && s.implicit != 0
}

// PrimaryImplicit reports whether f's primary value was supplied implicitly.
func (f *Field) PrimaryImplicit() bool {
	return f != nil && f.primary != nil && f.primary.implicit != 0
}

// Implicit reports whether every reference to f came from an implicit mechanism.
func (f *Field) Implicit() bool {
	if f == nil || len(f.References) == 0 {
		return false
	}
	for _, ref := range f.References {
		if ref.implicit == 0 {
			return false
		}
	}
	return true
}

// ImplicitNonInherited reports whether every reference to f came from an
// implicit expansion (glob, variable map/spread, or non-board import) rather
// than being explicitly authored or inherited from a parent board.
func (f *Field) ImplicitNonInherited() bool {
	if f == nil || len(f.References) == 0 {
		return false
	}
	for _, ref := range f.References {
		if ref.implicit&^implicitInherited == 0 {
			return false
		}
	}
	return true
}

// CompositeImplicit reports whether f's composite value was supplied implicitly.
func (f *Field) CompositeImplicit() bool {
	return f != nil && f.compositeImplicit != 0
}

// HasExplicitMapLiteral reports whether f has an explicit map literal reference
// at or after the assignment that established its current shape type.
func (f *Field) HasExplicitMapLiteral() bool {
	if f == nil {
		return false
	}
	cutoff := f.shapeStartOrder()
	for _, ref := range f.References {
		if ref.implicit != 0 || !ref.Primary() {
			continue
		}
		if ref.context == nil || ref.context.Key == nil || ref.context.Key.Value.Map == nil {
			continue
		}
		if cutoff.sequence != 0 && ref.order.before(cutoff) {
			continue
		}
		return true
	}
	return false
}

// PrimaryImplicit reports whether e's primary value was supplied implicitly.
func (e *Edge) PrimaryImplicit() bool {
	return e != nil && e.primary != nil && e.primary.implicit != 0
}

func (m *Map) markImplicit(kind implicitKind) {
	if m == nil || kind == 0 {
		return
	}
	if kind&implicitGlob != 0 {
		for name, clear := range m.clearedFields {
			clear.fromGlob = true
			m.clearedFields[name] = clear
		}
	}
	for _, f := range m.Fields {
		f.markImplicit(kind)
	}
	for _, e := range m.Edges {
		e.markImplicit(kind)
	}
}

func (m *Map) markTopLevelAttributesImplicit(kind implicitKind) {
	if m == nil || kind == 0 {
		return
	}
	for _, f := range m.Fields {
		if f == nil || f.Name == nil || NodeBoardKind(f) != "" {
			continue
		}
		if d2ast.Keyword(f.Name) != "" {
			f.markImplicit(kind)
		}
	}
}

func (f *Field) markImplicit(kind implicitKind) {
	if f == nil || kind == 0 {
		return
	}
	if f.primary != nil {
		f.primary.implicit |= kind
	}
	if f.Composite != nil {
		f.compositeImplicit |= kind
	}
	if len(f.References) > 0 {
		refs := make([]*FieldReference, len(f.References))
		copies := make([]FieldReference, len(f.References))
		for i, ref := range f.References {
			copies[i] = *ref
			copies[i].implicit |= kind
			refs[i] = &copies[i]
		}
		f.References = refs
	}
	if m := f.Map(); m != nil && m.Parent() == f {
		m.markImplicit(kind)
	}
}

func (e *Edge) markImplicit(kind implicitKind) {
	if e == nil || kind == 0 {
		return
	}
	if e.primary != nil {
		e.primary.implicit |= kind
	}
	// Preserve EdgeReference pointers so inherited edges keep their
	// declaration identity across scenarios and steps (see boardChanges).
	if e.map_ != nil && e.map_.Parent() == e {
		e.map_.markImplicit(kind)
	}
}
