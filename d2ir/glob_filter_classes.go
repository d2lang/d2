package d2ir

import "github.com/d2lang/d2/d2ast"

// Skip the declaration pass when no shape or class could affect a filter.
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
				case "shape", "class", "classes":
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
	inherited := classProperty(class, classes, path...)
	if inherited == nil && key != "shape" {
		return live, nil
	}
	var shape *Field
	if key == "shape" && len(path) == 2 {
		shape = object.lookupField(path[0])
		if shape == nil || shape.primary == nil {
			shape = classProperty(class, classes, path[0])
		}
	}
	// A position-only label and an option-only shape do not supply a
	// primary value. Look through them to the class.
	if direct := object.getFieldIndexed(path...); direct != nil {
		if direct.primary != nil || direct.Composite != nil && direct.Map() == nil {
			return []*Field{direct}, shape
		}
	}
	if inherited == nil {
		return live, shape
	}
	if key == "label" && len(path) == 1 && object != nil {
		if s := object.Parent().Primary(); s != nil {
			return []*Field{{primary: s}}, shape
		}
	}
	if shape != nil {
		// Clearing an option or replacing its shape discards inherited options.
		if own := object.lookupField(path[0]); own.Map().HasClearedField(path[1].ScalarString()) {
			return live, shape
		}
		if prev := ParentField(inherited); prev != nil && prev.primary != nil && shape.primary != nil {
			if same, known := sameShapeScalar(prev.primary.Value, shape.primary.Value); known && !same {
				return live, shape
			}
		}
	}
	return []*Field{inherited}, shape
}
