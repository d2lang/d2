package d2oracle

import (
	"fmt"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// An indexed setter can temporarily refer to the wrong sibling, or to a
// missing slot, after changing endpoints. Match each declaration by its AST
// edge (even within a chain), then retarget its setters before recompiling.
// The final compilation still has to succeed, as for any other edit.
func reindexConnections(g, board *d2graph.Graph, base *d2ast.Map, old, next *d2graph.Edge, deltas map[string]string) error {
	decls := make(map[*d2ast.Edge]*d2graph.Edge)
	for _, edge := range board.Edges {
		if !edge.IsEquivalent(old.Src, old.SrcArrow, old.Dst, old.DstArrow) &&
			!edge.IsEquivalent(next.Src, next.SrcArrow, next.Dst, next.DstArrow) {
			continue
		}
		for _, r := range edge.References {
			if r.ScopeAST == base && !r.IsVar && !r.MapKey.HasGlob() && r.MapKey.EdgeIndex == nil {
				decls[r.Edge] = edge
				break
			}
		}
	}

	ir, _, err := d2ir.Compile(g.AST, &d2ir.CompileOptions{FS: g.FS, Partial: true, AnimateTweens: new(false)})
	if ir == nil {
		return err
	}
	var visit func(*d2ir.Map)
	visit = func(m *d2ir.Map) {
		if m == nil || len(decls) == 0 {
			return
		}
		for _, e := range m.Edges {
			for _, ref := range e.References {
				decl := ref.Context().Edge
				edge := decls[decl]
				if edge == nil || e.ID.Index == nil {
					continue
				}
				delete(decls, decl)
				index := *e.ID.Index
				if index == edge.SourceIndex() && edge != old {
					continue
				}
				for _, r := range edge.References {
					if r.ScopeAST == base && !r.IsVar && !r.MapKey.HasGlob() && r.MapKey.EdgeIndex != nil && r.MapKey.EdgeIndex.Int != nil {
						*r.MapKey.EdgeIndex.Int = index
					}
				}
				if deltas != nil {
					key := &d2ast.Key{Edges: []*d2ast.Edge{e.ID.AST()}, EdgeIndex: &d2ast.EdgeIndex{Int: e.ID.Index}}
					if scope := d2ir.BoardIDA(m); len(scope) != 0 {
						key.Key = &d2ast.KeyPath{}
						for _, part := range scope {
							key.Key.Path = append(key.Key.Path, d2ast.MakeValueBox(part).StringBox())
						}
					}
					deltas[edge.SourceID()] = d2format.Format(key)
				}
			}
		}
		for _, f := range m.Fields {
			if d2ir.NodeBoardKind(f) == "" {
				visit(f.Map())
			}
		}
	}
	visit(ir.FindBoardRoot(board.BoardPath()))
	if len(decls) != 0 {
		if err != nil {
			return err
		}
		return fmt.Errorf("reconnecting %s would remove another connection", old.SourceID())
	}
	return nil
}
