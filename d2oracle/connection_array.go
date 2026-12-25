package d2oracle

import (
	"errors"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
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
	if err == nil && mk.HasKeyArray() {
		return nil, errors.New("edit one shape at a time using its key")
	}
	return mk, err
}

// A connection can be hidden by a later null or suspension. Use the
// same trace as index binding, so those declarations and selectors split
// along with the visible ones, even in the destination family of a move.
func splitArrayFamilies(g *d2graph.Graph, boardPath []string, key, destination *d2ast.Key) (*d2graph.Graph, error) {
	for {
		board := GetBoardGraph(g, boardPath)
		base := g.AST
		if board != g {
			base = board.BaseAST
		}
		blocks, targets := make(map[d2ast.Range]bool), make(map[d2ast.Range]bool)
		err := traceConnections(g, func(ref *d2ir.RefContext, e *d2ir.Edge) {
			if ref.ArrayKey == nil && ref.ArrayItem == nil || ref.ScopeAST != base || ref.Key.Range.Path != base.Range.Path {
				return
			}
			resolved := resolvedConnectionKey(e)
			edgeTrimCommon(resolved)
			if !key.SameEdgeFamily(resolved) && (destination == nil || !destination.SameEdgeFamily(resolved)) {
				return
			}
			if ref.ArrayItem != nil {
				blocks[outermostItem(ref.ArrayItem).Key.Path[0].Unbox().GetRange()] = true
			} else {
				targets[ref.Key.Range] = true
			}
		})
		if err != nil {
			return nil, err
		}
		// Separate the shapes around a connection before the connection.
		next, err := splitShapeArrays(g, blocks)
		if err != nil {
			return nil, err
		}
		if next == g {
			return splitArrayTargets(g, targets)
		}
		g = next
	}
}

func hasArrays(m *d2ast.Map) bool {
	for _, n := range m.Nodes {
		if k := n.MapKey; k != nil {
			if k.HasEndpointArray() || k.HasKeyArray() || k.Value.Map != nil && hasArrays(k.Value.Map) {
				return true
			}
		}
	}
	return false
}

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
	if len(mk.Edges) > 0 {
		if mk.EdgeIndex == nil || mk.EdgeIndex.Int == nil || !hasArrays(base) {
			return g, nil
		}
		return splitArrayFamilies(g, boardPath, mk, nil)
	}
	if mk.Key == nil || !hasArrays(base) {
		return g, nil
	}
	if obj, found := board.Root.HasChild(d2graph.Key(mk.Key)); !found || obj == board.Root {
		return isolateShapes(g, boardPath, setsProperty, mk.Key)
	}
	g, err := isolateShapes(g, boardPath, removesShape, mk.Key)
	if err != nil {
		return nil, err
	}
	board, base = GetBoardGraph(g, boardPath), g.AST
	if board != g {
		base = board.BaseAST
	}
	targets := make(map[d2ast.Range]bool)
	if obj, found := board.Root.HasChild(d2graph.Key(mk.Key)); found && mk.Key != nil {
		// A container can own a scoped connection (x.(a -> b)) or
		// contain declarations that the edit will move to another scope.
		for _, ref := range obj.References {
			if ref.MapKey != nil && !ref.IsVar && ref.ScopeAST == base {
				targets[ref.MapKey.Range] = true
			}
		}
	}
	return splitArrayTargets(g, targets)
}

// Clearing the value of a shape can't be written as an override.
func prepareArrayReset(g *d2graph.Graph, boardPath []string, key string) (*d2graph.Graph, error) {
	mk, err := parseEditKey(key)
	if err != nil {
		return nil, err
	}
	if len(mk.Edges) != 0 || mk.Key == nil {
		return g, nil
	}
	return isolateShapes(g, boardPath, setsProperty, mk.Key)
}

func splitArrayTargets(g *d2graph.Graph, targets map[d2ast.Range]bool) (*d2graph.Graph, error) {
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
		if affected && k.HasKeyArray() {
			nodes = append(nodes, m.Nodes[start:i]...)
			start = i + 1
			for _, item := range k.Key.Array.Nodes {
				if item.Comment != nil || item.BlockComment != nil {
					nodes = append(nodes, d2ast.MapNodeBox{Comment: item.Comment, BlockComment: item.BlockComment})
				}
			}
			if k.Value.Map != nil {
				k = k.Copy()
				k.Value.Map = splitArrayDeclarations(k.Value.Map, targets, true)
			}
			for _, shape := range d2key.Shapes(k) {
				nodes = append(nodes, d2ast.MakeMapNodeBox(shape))
			}
		} else if affected && k.HasEndpointArray() {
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
