package d2oracle

import (
	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// An edge's numeric selectors include assignments, null and suspend. Bind
// them to their declaration before editing. The final graph alone misses
// hidden connections and cannot tell when a deleted index was reused.
type connectionIndices map[*d2ast.Edge][]*d2ast.EdgeIndex

func hasIndexedConnections(m *d2ast.Map) bool {
	for _, n := range m.Nodes {
		if k := n.MapKey; k != nil {
			if k.EdgeIndex != nil && k.EdgeIndex.Int != nil || k.Value.Map != nil && hasIndexedConnections(k.Value.Map) {
				return true
			}
		}
	}
	return false
}

func traceConnections(g *d2graph.Graph, visit func(*d2ir.RefContext, *d2ir.Edge)) error {
	_, _, err := d2ir.Compile(g.AST, &d2ir.CompileOptions{
		FS:            g.FS,
		AnimateTweens: new(false),
		ReportEdge:    visit,
	})
	return err
}

func bindConnectionIndices(g *d2graph.Graph, base *d2ast.Map) (connectionIndices, error) {
	if !hasIndexedConnections(base) {
		return nil, nil
	}
	bindings := make(connectionIndices)
	err := traceConnections(g, func(ref *d2ir.RefContext, e *d2ir.Edge) {
		i := ref.Key.EdgeIndex
		if i == nil || i.Int == nil || ref.ScopeAST != base || ref.Key.HasGlob() || len(e.References) == 0 {
			return
		}
		decl := e.References[0].Context()
		if decl.ScopeAST == base && !decl.Key.HasGlob() {
			bindings[decl.Edge] = append(bindings[decl.Edge], i)
		}
	})
	return bindings, err
}

// A declaration precedes its indexed operations. Replaying it after the
// edit gives us its exact new index in time to retarget those operations,
// including selectors written in reverse and links in the same chain.
func (bindings connectionIndices) reindex(g, board *d2graph.Graph, base *d2ast.Map, old *d2graph.Edge, deltas map[string]string) error {
	decls := make(map[*d2ast.Edge]*d2graph.Edge)
	if deltas != nil {
		for _, edge := range board.Edges {
			for _, r := range edge.References {
				if r.ScopeAST == base && !r.IsVar && !r.MapKey.HasGlob() && r.MapKey.EdgeIndex == nil {
					decls[r.Edge] = edge
					break
				}
			}
		}
	} else if len(bindings) == 0 {
		return nil
	}
	return traceConnections(g, func(ref *d2ir.RefContext, e *d2ir.Edge) {
		// The block of a shape array makes a connection in each shape from the
		// same declaration. The caller has split the arrays whose connections
		// this edit renumbers, so the indexes in the other blocks stay.
		if ref.ScopeAST != base || ref.ArrayItem != nil || ref.Key.EdgeIndex != nil || ref.Key.HasGlob() || e.ID.Index == nil {
			return
		}
		for _, idx := range bindings[ref.Edge] {
			*idx.Int = *e.ID.Index
		}
		edge := decls[ref.Edge]
		if edge == nil || edge != old && edge.SourceIndex() == *e.ID.Index {
			return
		}
		deltas[edge.SourceID()] = d2format.Format(resolvedConnectionKey(e))
	})
}

func resolvedConnectionKey(e *d2ir.Edge) *d2ast.Key {
	key := &d2ast.Key{Edges: []*d2ast.Edge{e.ID.AST()}, EdgeIndex: &d2ast.EdgeIndex{Int: e.ID.Index}}
	if scope := d2ir.BoardIDA(d2ir.ParentMap(e)); len(scope) != 0 {
		key.Key = &d2ast.KeyPath{}
		for _, part := range scope {
			key.Key.Path = append(key.Key.Path, d2ast.MakeValueBox(part).StringBox())
		}
	}
	return key
}
