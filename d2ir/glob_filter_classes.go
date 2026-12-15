package d2ir

import (
	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2target"
)

// Skip the declaration pass when no shape, layout or class could affect a filter.
func mayHaveFilterClasses(source *d2ast.Map) bool {
	found := false
	d2ast.Walk(source, func(n d2ast.Node) bool {
		switch n := n.(type) {
		case *d2ast.Key:
			return !found && !n.Ampersand && !n.NotAmpersand && !n.HasGlob()
		case *d2ast.Import:
			found = true
		case *d2ast.KeyPath:
			for _, part := range n.Path {
				switch d2ast.Keyword(part.Unbox()) {
				case "shape", "layout", "grid-rows", "grid-columns", "grid-map", "class", "classes":
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// An imported object's class, variables and direct overrides can all come
// from its caller. Follow the selected export to its final attachment.
func (g *globFilter) declaredObject(owner Node) *Map {
	if len(g.filterImports) != 0 {
		g.filterReads++
		local := owner
		edge, isEdge := owner.(*Edge)
		if isEdge {
			local = ParentMap(owner)
		}
		path := importFilterPath(local)
		for i := len(g.filterImports) - 1; i >= 0; i-- {
			entry := g.filterImports[i]
			selected := entry.source.IDA()
			if len(selected) > len(path) || !sameFilterPath(selected, path[:len(selected)]) {
				return nil // outside this export
			}
			path = append(importFilterPath(entry.site), path[len(selected):]...)
			local = entry.site
		}
		root, ok := local.(*Map)
		if !ok {
			root = ParentMap(local)
		}
		m := g.snapshotScope(RootMap(root), true)
		for _, name := range path {
			if name == nil {
				return nil
			}
			m = m.lookupField(name).Map()
		}
		if isEdge && m != nil {
			if matches := m.getEdgesIndexed(edge.ID); len(matches) != 0 {
				return matches[0].Map()
			}
			return nil
		}
		return m
	}
	if m := owner.Map(); m != nil {
		return g.snapshotScope(m, true)
	}
	// A bare endpoint need not have a map in the live graph yet.
	if f, ok := owner.(*Field); ok {
		return g.snapshotScope(ParentMap(f), true).lookupField(f.Name).Map()
	}
	return nil
}

// A prior glob can provide a class when the declarations don't. Its
// variable references still belong to the live scope.
func (g *globFilter) globClass(f *Field) *Field {
	if f == nil {
		return nil
	}
	if f.primary.FromGlob() {
		if !hasSubstitution(f.primary.Value) {
			return f
		}
		value, names := g.value(f.primary, false)
		if value != nil {
			return &Field{primary: &Scalar{Value: value}}
		}
		if names != nil {
			return &Field{Composite: names}
		}
	} else if names, ok := f.Composite.(*Array); ok && f.compositeImplicit&implicitGlob != 0 {
		var resolved *Array
		for i, v := range names.Values {
			s, ok := v.(*Scalar)
			if !ok || !hasSubstitution(s.Value) {
				continue
			}
			if resolved == nil {
				if !g.reserveVariableCopy(s.Value, names) {
					return nil
				}
				resolved = names.Copy(f).(*Array)
			}
			value := g.scalar(s, false)
			if value == nil {
				return nil
			}
			resolved.Values[i] = &Scalar{Value: value}
		}
		if resolved != nil {
			return &Field{Composite: resolved}
		}
		return f
	}
	return nil
}

// A rule can run as soon as an endpoint exists, before either its class
// or its explicit overrides have been written. Read those declarations
// without copying class fields into the live object. Keep the live value
// for properties left to other rules.
func (g *globFilter) classProperties(owner Node, kp *d2ast.KeyPath, live []*Field) ([]*Field, *Field) {
	object := g.declaredObject(owner)
	path := kp.IDA()
	key := d2ast.Keyword(path[0])
	classKey := d2ast.FlatUnquotedString("class")
	class := object.lookupField(classKey)
	if class == nil {
		class = g.globClass(owner.Map().lookupField(classKey))
	}

	var classes *Map
	if class != nil {
		if arr, ok := class.Composite.(*Array); ok && !g.reserveGlobWork(kp, int64(len(arr.Values))) {
			return nil, nil
		}
		var board *Map
		if object != nil {
			if parent := ParentBoard(object); parent != nil {
				board = parent.Map()
			}
		} else if parent := ParentBoard(owner); parent != nil {
			board = g.snapshotScope(parent.Map(), true)
		}
		classes = board.lookupField(d2ast.FlatUnquotedString("classes")).Map()
	}
	if key == "layout" && len(path) == 2 {
		return layoutFilterOption(object, class, classes, path, live)
	}
	inherited := classProperty(class, classes, path...)
	typed := key == "shape" || key == "layout"
	if inherited == nil && !typed {
		return live, nil
	}
	var attribute *Field
	if typed && len(path) == 2 {
		attribute = object.lookupField(path[0])
		if attribute == nil || attribute.primary == nil {
			attribute = classProperty(class, classes, path[0])
		}
	}
	// A position-only label and an option-only attribute do not supply a
	// primary value. Look through them to the class.
	if direct := object.getFieldIndexed(path...); direct != nil {
		if direct.primary != nil || direct.Composite != nil && direct.Map() == nil {
			return []*Field{direct}, attribute
		}
	}
	if inherited == nil {
		if key == "layout" && len(path) == 1 && (len(live) == 0 || live[0].primary == nil) {
			if mode := g.legacyLayout(object, class, classes, owner.Map()); mode != "" {
				return []*Field{{primary: &Scalar{Value: d2ast.FlatUnquotedString(mode)}}}, nil
			}
		}
		return live, attribute
	}
	if key == "label" && len(path) == 1 && object != nil {
		if s := object.Parent().Primary(); s != nil {
			return []*Field{{primary: s}}, attribute
		}
	}
	if attribute != nil {
		// Clearing an option or replacing its type discards inherited options.
		if own := object.lookupField(path[0]); own.Map().HasClearedField(path[1].ScalarString()) {
			return live, attribute
		}
		if prev := ParentField(inherited); prev != nil && prev.primary != nil && attribute.primary != nil {
			if same, known := attribute.sameOptionScalar(prev.primary.Value, attribute.primary.Value); known && !same {
				return live, attribute
			}
		}
	}
	return []*Field{inherited}, attribute
}

// Resolve layout options in class order. A mode change discards earlier
// options even if a later class or the object restores the original mode.
func layoutFilterOption(object *Map, class *Field, classes *Map, path []d2ast.String, live []*Field) ([]*Field, *Field) {
	var mode, option *Field
	var cleared bool
	apply := func(scope *Map) {
		f := scope.lookupField(path[0])
		if f == nil {
			return
		}
		options := f.Map()
		if f.primary != nil {
			if mode != nil && !f.sameOptionType(mode.primary.Value.ScalarString(), f.primary.Value.ScalarString()) {
				option, cleared = nil, false
				options = f.ShapeOptionsAfterPrimary().Map()
			}
			mode = f
		}
		if value := options.lookupField(path[1]); value != nil {
			option = value
		} else if options.HasClearedField(path[1].ScalarString()) {
			option, cleared = nil, true
		}
	}
	if classes != nil {
		class.eachClassName(func(name string) {
			apply(classes.lookupField(d2ast.FlatUnquotedString(name)).Map())
		})
	}
	apply(object)
	if option != nil {
		return []*Field{option}, mode
	}
	// A glob may supply an undeclared option. An explicit value still
	// live before a later mode change or null must not match.
	if cleared || mode != nil && len(live) == 1 && !live[0].primary.FromGlob() {
		return nil, mode
	}
	return live, mode
}

// Legacy declarations identify the same layout for &layout filters. Check
// later explicit declarations and classes before falling back to earlier rules.
func (g *globFilter) legacyLayout(object *Map, class *Field, classes, live *Map) string {
	for _, name := range []string{"grid-rows", "grid-columns", "grid-map", "shape"} {
		key := d2ast.FlatUnquotedString(name)
		f := object.lookupField(key)
		if f == nil {
			f = classProperty(class, classes, key)
		}
		if f == nil {
			f = live.lookupField(key)
		}
		if f == nil || f.primary == nil {
			continue
		}
		if name != "shape" {
			return d2target.LayoutGrid
		}
		if value := g.scalar(f.primary, false); value != nil {
			if mode, ok := d2target.DeprecatedLayoutShape(value.ScalarString()); ok {
				return mode
			}
		}
	}
	return ""
}
