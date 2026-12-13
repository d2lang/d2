package d2compiler

import (
	"slices"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// Use the owning object rather than the IR parent. Two uses of a variable
// can share the very same IR map but must bind to distinct connections.
func edgeScope(obj *d2graph.Object) []d2ast.String {
	var scope []d2ast.String
	for ; obj.Parent != nil; obj = obj.Parent {
		scope = append(scope, d2ast.FlatUnquotedString(obj.IDVal))
	}
	slices.Reverse(scope)
	return scope
}

func (c *compiler) registerConnection(obj *d2graph.Object, id *d2ir.EdgeID, edge *d2graph.Edge) {
	key := id.ReferenceKey(edgeScope(obj))
	if _, exists := c.connections[key]; exists {
		// Deletion followed by a declaration can leave two surviving
		// connections with the same source index. Neither wins by order.
		c.connections[key] = nil
	} else {
		c.connections[key] = edge
	}
}

const sequenceBranchError = "connection endpoints are not supported in sequence diagrams"

func (c *compiler) endpointConnection(scope []d2ast.String, key *d2ast.KeyPath, host *d2ir.EdgeID) *d2graph.Edge {
	if host == nil {
		return nil
	}
	edge, exists := c.connections[host.ReferenceKey(scope)]
	if !exists {
		c.errorf(key, "connection endpoint %s does not exist on this board", d2format.Format(key))
		return nil
	}
	if edge == nil {
		c.errorf(key, "connection endpoint %s is ambiguous", d2format.Format(key))
		return nil
	}
	if edge.Src.OuterSequenceDiagram() != nil || edge.Dst.OuterSequenceDiagram() != nil {
		c.errorf(key, sequenceBranchError)
		return nil
	}
	return edge
}

func (c *compiler) connectBranch(obj *d2graph.Object, e *d2ir.Edge) (*d2graph.Edge, error) {
	decl := e.References[0].Context().Edge
	if obj.IsSequenceDiagram() || obj.OuterSequenceDiagram() != nil {
		c.errorf(decl, sequenceBranchError)
		return nil, nil
	}
	scope := edgeScope(obj)
	src := c.endpointConnection(scope, decl.Src, e.ID.SrcEdge)
	dst := c.endpointConnection(scope, decl.Dst, e.ID.DstEdge)
	if src == nil && e.ID.SrcEdge != nil || dst == nil && e.ID.DstEdge != nil {
		return nil, nil
	}
	if src == dst {
		c.errorf(decl, "a branch must reference two different connections")
		return nil, nil
	}
	return obj.ConnectEndpoints(e.ID.SrcPath, e.ID.DstPath, src, dst, e.ID.SrcArrow, e.ID.DstArrow, "")
}
