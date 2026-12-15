package d2ir

import (
	"maps"

	"github.com/d2lang/d2/d2ast"
)

// FromGlob reports whether this scalar was assigned by a glob. Importing or
// inheriting a value does not on its own make that value a glob default.
func (s *Scalar) FromGlob() bool {
	return s != nil && s.implicit&implicitGlob != 0
}

// WithoutClassOverrides returns the local fields still to apply after class.
// A class supplies only the properties it declares. Other glob defaults,
// including siblings in a style, shape option or arrowhead map, still apply.
// This read-only view shares unchanged IR nodes and their source references.
func (m *Map) WithoutClassOverrides(class *Map) *Map {
	if m == nil || class == nil {
		return m
	}
	out := m
	for key, clear := range m.clearedFields {
		if !clear.fromGlob || class.lookupField(d2ast.FlatUnquotedString(key)) == nil {
			continue
		}
		if out == m {
			copy := *m
			copy.clearedFields = maps.Clone(m.clearedFields)
			out = &copy
		}
		delete(out.clearedFields, key)
	}
	// A shape can have thousands of children. A style class should only
	// visit its own handful of property paths to discover conflicts.
	var replacements map[*Field]*Field
	for _, override := range class.Fields {
		field := m.lookupField(override.Name)
		if field == nil {
			continue
		}
		if remaining := field.withoutClassOverride(override); remaining != field {
			if replacements == nil {
				replacements = make(map[*Field]*Field)
			}
			replacements[field] = remaining
		}
	}
	if len(replacements) != 0 {
		copy := *out
		copy.Fields = make([]*Field, 0, len(m.Fields))
		for _, field := range m.Fields {
			if remaining, changed := replacements[field]; changed {
				if remaining == nil {
					continue
				}
				field = remaining
			}
			copy.Fields = append(copy.Fields, field)
		}
		copy.fieldIndex = nil
		out = &copy
	}
	return out
}

func (f *Field) withoutClassOverride(class *Field) *Field {
	primary := f.primary
	composite := f.Composite
	if primary.FromGlob() && (class.primary != nil || class.Composite != nil && class.Map() == nil) {
		primary = nil
	}
	if m := f.Map(); m != nil {
		if rest := m.WithoutClassOverrides(class.Map()); rest != m {
			if len(rest.Fields) == 0 && len(rest.Edges) == 0 && len(rest.clearedFields) == 0 {
				composite = nil
			} else {
				composite = rest
			}
		}
	} else if composite != nil && f.compositeImplicit&implicitGlob != 0 && (class.primary != nil || class.Composite != nil) {
		composite = nil
	}
	if primary == f.primary && composite == f.Composite {
		return f
	}
	if primary == nil && composite == nil {
		return nil
	}
	view := *f
	view.primary = primary
	view.Composite = composite
	if m := view.Map(); m != nil && f.Map().Parent() == f {
		// An owned shape-option map must remain distinct from a variable
		// alias. ShapeOptionsAfterPrimary uses its parent to tell them apart.
		copy := *m
		copy.parent = &view
		view.Composite = &copy
	}
	return &view
}

// Visit the applied classes in declaration order, including a scalar class.
func (class *Field) eachClassName(visit func(string)) {
	if class == nil {
		return
	}
	if class.Primary() != nil {
		visit(class.Primary().String())
	} else if names, ok := class.Composite.(*Array); ok {
		for _, value := range names.Values {
			if name, ok := value.(*Scalar); ok {
				visit(name.Value.ScalarString())
			}
		}
	}
}

// Later classes override earlier ones in a D2 class array.
func classProperty(class *Field, classes *Map, path ...d2ast.String) *Field {
	if class == nil || classes == nil {
		return nil
	}
	lookup := func(name string) *Field {
		f := classes.lookupField(d2ast.FlatUnquotedString(name)).Map().getFieldIndexed(path...)
		// A later class can add shape options or position a label
		// without replacing the value set by an earlier class.
		if f != nil && f.primary == nil && f.Map() != nil {
			return nil
		}
		return f
	}
	if class.Primary() != nil {
		return lookup(class.Primary().String())
	}
	if names, ok := class.Composite.(*Array); ok {
		for i := len(names.Values) - 1; i >= 0; i-- {
			if name, ok := names.Values[i].(*Scalar); ok {
				if field := lookup(name.Value.ScalarString()); field != nil {
					return field
				}
			}
		}
	}
	return nil
}
