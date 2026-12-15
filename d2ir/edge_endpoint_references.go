package d2ir

import "github.com/d2lang/d2/d2ast"

// Branches are stored at the common ancestor of all their paths. Remember
// how to get back to the spelling's scope, relative to that ancestor. A
// ScopeMap pointer would point at the wrong board after a copy, and imports
// deliberately clear it.
type endpointScope struct {
	up   int
	down []d2ast.String
}

func relativeEndpointScope(owner, scope *Map) *endpointScope {
	if owner == scope {
		return nil
	}
	ancestors := make(map[*Map]int)
	for m := owner; m != nil; m = ParentMap(m) {
		ancestors[m] = len(ancestors)
	}
	for m := scope; m != nil; m = ParentMap(m) {
		if up, ok := ancestors[m]; ok {
			return &endpointScope{up: up, down: RelIDA(m, scope)}
		}
	}
	return nil
}

func (s *endpointScope) resolve(m *Map) *Map {
	if s == nil {
		return m
	}
	for i := 0; m != nil && i < s.up; i++ {
		m = ParentMap(m)
	}
	if m != nil && len(s.down) > 0 {
		m = m.getFieldIndexed(s.down...).Map()
	}
	return m
}

// IndexEndpointReferences resolves the names and arrows inside connection
// endpoints for editor navigation. These uses must never create fields,
// change declaration order, or act as overrides on the referenced edge.
// Call on a freshly compiled IR before sharing it, as this builds indexes.
func (m *Map) IndexEndpointReferences() map[Node][]d2ast.Node {
	var uses map[Node][]d2ast.Node
	seen := make(map[*Map]bool)
	var walk func(*Map)
	walk = func(m *Map) {
		if m == nil || seen[m] {
			return
		}
		seen[m] = true
		for _, e := range m.Edges {
			if !e.ID.HasEdgeEndpoint() {
				continue
			}
			if uses == nil {
				uses = make(map[Node][]d2ast.Node)
			}
			for _, ref := range e.References {
				scope := ref.endpointScope.resolve(m)
				if scope == nil {
					continue
				}
				edge := ref.context.Edge
				for _, end := range []*d2ast.KeyPath{edge.Src, edge.Dst} {
					if end.Edge == nil {
						// The literal shape in a [*] selector still needs
						// renaming even when the edge itself is generated.
						if ref.context.Key.EdgeIndex != nil {
							indexEndpointPath(uses, scope, end.IDA())
						}
						continue
					}
					id := edgeReference(end.Edge)
					if hosts := scope.getEdgesIndexed(id); len(hosts) == 1 {
						uses[hosts[0]] = append(uses[hosts[0]], end.Edge.Edges[0])
					}
					indexEndpointPath(uses, scope, id.SrcPath)
					indexEndpointPath(uses, scope, id.DstPath)
				}
			}
		}
		for _, f := range m.Fields {
			walk(f.Map())
		}
	}
	walk(m)
	return uses
}

func indexEndpointPath(uses map[Node][]d2ast.Node, scope *Map, path []d2ast.String) {
	for _, name := range path {
		if scope == nil {
			return
		}
		if isParentStep(name) {
			scope = ParentMap(scope)
			continue
		}
		f := scope.getFieldIndexed(name)
		if f == nil {
			return
		}
		uses[f] = append(uses[f], name)
		scope = f.Map()
	}
}
