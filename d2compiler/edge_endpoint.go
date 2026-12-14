package d2compiler

import (
	"slices"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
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

// A sparse family can arise after deleting or suspending an earlier edge.
// Preserve authored indices on a referenced family, including siblings that
// would otherwise acquire the same graph ID when the first one is restored.
type connectionFamily map[int]*d2graph.Edge

// Class members and table columns can collapse to the same pair of
// graph objects. Those edges need the graph's shared numbering.
func needsGraphIndex(edge *d2graph.Edge) bool {
	for _, o := range []*d2graph.Object{edge.Src, edge.Dst} {
		if o.Shape.Value == d2target.ShapeClass || o.Shape.Value == d2target.ShapeSQLTable {
			return true
		}
	}
	return false
}

func keepMemberAddress(scope *d2graph.Object, id *d2ir.EdgeID, edge *d2graph.Edge) {
	if id.Index == nil || !needsGraphIndex(edge) {
		return
	}
	suffix := func(obj *d2graph.Object, path []d2ast.String) string {
		if obj.Shape.Value != d2target.ShapeClass && obj.Shape.Value != d2target.ShapeSQLTable {
			return ""
		}
		n := len(obj.AbsIDArray()) - len(scope.AbsIDArray())
		if n < 0 || n >= len(path) {
			return ""
		}
		return "." + d2format.FormatKeyPath(path[n:])
	}
	edge.MemberAddress = &d2graph.MemberAddress{
		Src: suffix(edge.Src, id.SrcPath), Dst: suffix(edge.Dst, id.DstPath), Index: *id.Index,
	}
}

// During resolution we need every potential host's source address. After
// binding, keep those addresses only for the graph families that a branch
// actually uses. All siblings of a host must switch together, or a column
// and its owning table can acquire the same ID. Match both spellings of
// an arrow just as Edge.IsEquivalent does.
func restoreUnreferencedMembers(edges []*d2graph.Edge) {
	type family struct {
		src, dst           *d2graph.Object
		srcArrow, dstArrow bool
	}
	used := make(map[family]bool)
	for _, e := range edges {
		for _, h := range []*d2graph.Edge{e.SrcEdge, e.DstEdge} {
			if h == nil || h.MemberAddress == nil {
				continue
			}
			used[family{h.Src, h.Dst, h.SrcArrow, h.DstArrow}] = true
			used[family{h.Dst, h.Src, h.DstArrow, h.SrcArrow}] = true
		}
	}
	for _, e := range edges {
		if e.MemberAddress != nil && !e.IsBranch() && !used[family{e.Src, e.Dst, e.SrcArrow, e.DstArrow}] {
			e.MemberAddress = nil
		}
	}
}

func (f connectionFamily) restoreIndices() bool {
	for _, edge := range f {
		if edge == nil {
			return false
		}
	}
	for index, edge := range f {
		edge.Index = index
	}
	return true
}

func familyKey(scope []d2ast.String, id *d2ir.EdgeID) string {
	family := *id
	family.Index = nil
	return family.ReferenceKey(scope)
}

func (c *compiler) registerConnection(obj *d2graph.Object, id *d2ir.EdgeID, edge *d2graph.Edge) {
	key := familyKey(edgeScope(obj), id)
	family := c.connections[key]
	if family == nil {
		family = make(connectionFamily)
		c.connections[key] = family
	}
	index := edge.Index
	if id.Index != nil {
		index = *id.Index
	}
	if _, exists := family[index]; exists {
		// Deletion followed by a declaration can leave two surviving
		// connections with the same source index. Neither wins by order.
		family[index] = nil
	} else {
		family[index] = edge
	}
}

const sequenceBranchError = "connection endpoints are not supported in sequence diagrams"

func (c *compiler) endpointConnection(scope []d2ast.String, key *d2ast.KeyPath, host *d2ir.EdgeID) *d2graph.Edge {
	if host == nil {
		return nil
	}
	family := c.connections[familyKey(scope, host)]
	edge, exists := family[*host.Index]
	if !exists {
		c.errorf(key, "connection endpoint %s does not exist on this board", d2format.Format(key))
		return nil
	}
	if edge == nil || (edge.Index != *host.Index && !needsGraphIndex(edge) && !family.restoreIndices()) {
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
	edge, err := obj.ConnectEndpoints(e.ID.SrcPath, e.ID.DstPath, src, dst, e.ID.SrcArrow, e.ID.DstArrow, "")
	if err == nil && e.ID.Index != nil && !needsGraphIndex(edge) {
		edge.Index = *e.ID.Index
	}
	return edge, err
}
