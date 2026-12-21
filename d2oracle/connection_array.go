package d2oracle

import (
	"errors"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/d2key"
)

// Oracle edit operations take a single ID. A declaration with an array
// does not identify which of the generated connections to edit.
func parseEditKey(key string) (*d2ast.Key, error) {
	mk, err := d2parser.ParseMapKey(key)
	if err == nil && mk.HasEndpointArray() {
		return nil, errors.New("edit one connection at a time using its endpoints and index")
	}
	return mk, err
}

// A structural edit can remove one pair from a product or reconnect it to
// a different endpoint. Split just the declarations that reference the
// target. Recompiling gives each pair its own writable label, map and index.
func prepareArrayEdit(g *d2graph.Graph, boardPath []string, mk *d2ast.Key) (*d2graph.Graph, error) {
	board := GetBoardGraph(g, boardPath)
	if board == nil {
		return g, nil // Report the missing board in the caller.
	}
	base := g.AST
	if board != g {
		base = board.BaseAST
		if base == nil {
			return g, nil
		}
	}
	targets := make(map[d2ast.Range]bool)
	obj, found := board.Root.HasChild(d2graph.Key(mk.Key))
	if len(mk.Edges) > 0 {
		if mk.EdgeIndex == nil || mk.EdgeIndex.Int == nil {
			return g, nil
		}
		var family []*d2graph.Edge
		if found {
			family, _ = obj.FindEdges(mk)
		} else if edge := sequenceEditEdge(board, mk); edge != nil {
			family = []*d2graph.Edge{edge}
		}
		for _, e := range family {
			// Removing a parallel edge renumbers the selectors after it.
			// Their indices must not be shared with an unrelated pair.
			index := e.SourceIndex()
			for _, ref := range e.References {
				if ref.MapKey == nil || ref.IsVar || ref.ScopeAST != base {
					continue
				}
				if index == *mk.EdgeIndex.Int || (index > *mk.EdgeIndex.Int && ref.MapKey.EdgeIndex != nil && ref.MapKey.EdgeIndex.Int != nil) {
					targets[ref.MapKey.Range] = true
				}
			}
		}
	} else if found && mk.Key != nil {
		// A container can own a scoped connection (x.(a -> b)) or
		// contain declarations that the edit will move to another scope.
		for _, ref := range obj.References {
			if ref.MapKey != nil && !ref.IsVar && ref.ScopeAST == base {
				targets[ref.MapKey.Range] = true
			}
		}
	}
	if len(targets) == 0 {
		return g, nil
	}
	ast := splitArrayDeclarations(g.AST, targets, false)
	if ast == g.AST {
		return g, nil
	}
	return recompile(&d2graph.Graph{AST: ast, FS: g.FS})
}

// Copy only changed scopes. A failed edit must leave the source intact.
func splitArrayDeclarations(m *d2ast.Map, targets map[d2ast.Range]bool, inTarget bool) *d2ast.Map {
	var nodes []d2ast.MapNodeBox
	start := 0
	for i, n := range m.Nodes {
		k := n.MapKey
		if k == nil {
			continue
		}
		affected := inTarget || targets[k.Range]
		if affected && k.HasEndpointArray() {
			nodes = append(nodes, m.Nodes[start:i]...)
			start = i + 1
			// Keep comments once, before the expanded declaration.
			for j, e := range k.Edges {
				for _, kp := range []*d2ast.KeyPath{e.Src, e.Dst} {
					if kp.Array == nil || j > 0 && kp == e.Src {
						continue
					}
					for _, item := range kp.Array.Nodes {
						if item.Comment != nil || item.BlockComment != nil {
							nodes = append(nodes, d2ast.MapNodeBox{Comment: item.Comment, BlockComment: item.BlockComment})
						}
					}
				}
			}
			for _, edge := range d2key.EdgePairs(k) {
				pair := k.Copy()
				pair.Edges = []*d2ast.Edge{edge}
				nodes = append(nodes, d2ast.MakeMapNodeBox(pair))
			}
		} else if k.Value.Map != nil {
			child := splitArrayDeclarations(k.Value.Map, targets, affected)
			if child != k.Value.Map {
				nodes = append(nodes, m.Nodes[start:i]...)
				start = i + 1
				n.MapKey = k.Copy()
				n.MapKey.Value.Map = child
				nodes = append(nodes, n)
			}
		}
	}
	if start == 0 {
		return m
	}
	copy := *m
	copy.Nodes = append(nodes, m.Nodes[start:]...)
	return &copy
}
