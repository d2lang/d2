package d2ir

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
)

// An edge endpoint names a single indexed connection. Keep both paths
// relative to the owning map just like a regular edge. A scoped reference
// (net.(a -> b)[0]) and a pair of qualified paths must compare equally.
func edgeReference(k *d2ast.Key) *EdgeID {
	if k == nil {
		return nil
	}
	e := NewEdgeIDs(k)[0]
	if k.Key != nil {
		scope := k.Key.IDA()
		qualify := func(path []d2ast.String) []d2ast.String {
			n := len(scope)
			for n > 0 && len(path) > 0 && isParentStep(path[0]) && !isParentStep(scope[n-1]) {
				n--
				path = path[1:]
			}
			return slices.Concat(scope[:n], path)
		}
		e.SrcPath = qualify(e.SrcPath)
		e.DstPath = qualify(e.DstPath)
	}
	return e
}

func isParentStep(s d2ast.String) bool {
	return s.IsUnquoted() && s.ScalarString() == "_"
}

func (id *EdgeID) HasEdgeEndpoint() bool {
	return id.SrcEdge != nil || id.DstEdge != nil
}

// ReferenceKey identifies one connection in a board, before graph compilation
// can collapse members into their class or table or reindex sparse edges.
// makeEdgeIndexKey normalizes reversed spellings and case.
func (id *EdgeID) ReferenceKey(scope []d2ast.String) string {
	if len(scope) != 0 {
		qualified := *id
		qualified.SrcPath = slices.Concat(scope, id.SrcPath)
		qualified.DstPath = slices.Concat(scope, id.DstPath)
		id = &qualified
	}
	key := makeEdgeIndexKey(id)
	if id.Index != nil {
		key += "[" + strconv.Itoa(*id.Index) + "]"
	}
	return key
}

func appendEndpointKey(b *strings.Builder, path []d2ast.String, ref *EdgeID) {
	if ref != nil {
		b.WriteByte('(')
		b.WriteString(ref.ReferenceKey(nil))
		b.WriteByte(')')
		return
	}
	appendEdgePathKey(b, path)
}

func sameEndpoint(path []d2ast.String, ref *EdgeID, path2 []d2ast.String, ref2 *EdgeID) bool {
	if ref == nil || ref2 == nil {
		return ref == ref2 && edgePathEqual(path, path2)
	}
	return ref.Match(ref2)
}

func endpointAST(path []d2ast.String, ref *EdgeID) *d2ast.KeyPath {
	if ref == nil {
		return edgeEndpointAST(path)
	}
	return &d2ast.KeyPath{Edge: &d2ast.Key{
		Edges:     []*d2ast.Edge{ref.AST()},
		EdgeIndex: &d2ast.EdgeIndex{Int: ref.Index},
	}}
}

// resolveBranch is resolve over all three or four paths, so parent steps
// on any endpoint lift the complete branch, including its referenced edges.
func (id *EdgeID) resolveBranch(m *Map) (*EdgeID, *Map, []d2ast.String, error) {
	var paths []*[]d2ast.String
	for _, end := range []struct {
		path *[]d2ast.String
		ref  *EdgeID
	}{{&id.SrcPath, id.SrcEdge}, {&id.DstPath, id.DstEdge}} {
		if end.ref == nil {
			paths = append(paths, end.path)
		} else {
			paths = append(paths, &end.ref.SrcPath, &end.ref.DstPath)
		}
	}
	levels := 0
	for _, p := range paths {
		if len(*p) == 0 || isParentStep((*p)[len(*p)-1]) {
			return nil, nil, nil, errors.New("field key must contain more than underscores")
		}
		levels = max(levels, countUnderscores(*p))
	}
	for i := 0; i < levels; i++ {
		parent := ParentMap(m)
		if parent == nil || NodeBoardKind(ParentField(m)) != "" {
			return nil, nil, nil, errors.New("invalid underscore")
		}
		for _, p := range paths {
			if isParentStep((*p)[0]) {
				*p = (*p)[1:]
			} else {
				*p = append([]d2ast.String{ParentField(m).Name}, (*p)...)
			}
		}
		m = parent
	}
	var common []d2ast.String
	for {
		name := (*paths[0])[0]
		for _, p := range paths {
			if len(*p) <= 1 || !canTrimEdgeScope(name) || !strings.EqualFold(name.ScalarString(), (*p)[0].ScalarString()) {
				return id, m, common, nil
			}
		}
		for _, p := range paths {
			*p = (*p)[1:]
		}
		common = append(common, name)
	}
}

func (id *EdgeID) checkBranch(edge *d2ast.Edge) error {
	for _, end := range []*d2ast.KeyPath{edge.Src, edge.Dst} {
		if end.HasGlob() {
			return d2parser.Errorf(end, "connection endpoints require explicit paths")
		}
	}
	for _, host := range []*EdgeID{id.SrcEdge, id.DstEdge} {
		if host == nil {
			continue
		}
		ref := edge.Src
		if host == id.DstEdge {
			ref = edge.Dst
		}
		for _, path := range [][]d2ast.String{host.SrcPath, host.DstPath} {
			if err := checkEdgeKeyword(ref, path); err != nil {
				return err
			}
			for _, part := range path[countUnderscores(path):] {
				if isParentStep(part) {
					return d2parser.Errorf(part, `parent "_" can only be used in the beginning of paths, e.g. "_.x"`)
				}
			}
		}
	}
	return nil
}

// Only the shape endpoint of a branch can declare a field. In particular,
// an unresolved reference must never create its host or either of its shapes.
func (m *Map) createBranch(id *EdgeID, ref *RefContext, gctx *globContext, c *compiler, indexed bool, ea *[]*Edge) error {
	for _, end := range []*d2ast.KeyPath{ref.Edge.Src, ref.Edge.Dst} {
		if end.Edge != nil {
			continue
		}
		fields, err := ref.ScopeMap.ensureFieldMode(end, ref, true, c, indexed)
		if err != nil {
			return err
		}
		if len(fields) == 0 {
			return nil
		}
		if NodeBoardKind(fields[0]) != "" || enclosingBoardMap(ParentMap(fields[0])) != enclosingBoardMap(m) {
			return d2parser.Errorf(end, "cannot create edges between boards")
		}
	}
	edges, err := m.insertEdge(id, ref, gctx, c, indexed)
	*ea = append(*ea, edges...)
	return err
}

// A flattened map contains just its surviving declarations. For example,
// deleting [0] leaves [1] addressable in the source, but the emitted AST
// declares that connection first. Rewrite only the new AST, never the
// authored selector, and count reversed spellings in the same family.
type flattenedOrdinals map[*Map]map[string]int

func (ordinals flattenedOrdinals) rewrite(m *Map, host *EdgeID, endpoint *d2ast.KeyPath) {
	if host == nil {
		return
	}
	id, owner, common, err := host.resolve(m)
	if err != nil {
		return
	}
	if len(common) > 0 {
		field := owner.GetField(common...)
		if field == nil || field.Map() == nil {
			return
		}
		owner = field.Map()
	}
	if ordinals[owner] == nil {
		seen := make(map[string]int)
		indexes := make(map[string]int)
		for _, e := range owner.Edges {
			if e.ID.HasEdgeEndpoint() {
				continue
			}
			family := makeEdgeIndexKey(e.ID)
			if e.ID.Index != nil && *e.ID.Index != seen[family] {
				indexes[e.ID.ReferenceKey(nil)] = seen[family]
			}
			seen[family]++
		}
		ordinals[owner] = indexes
	}
	if index, ok := ordinals[owner][id.ReferenceKey(nil)]; ok {
		endpoint.Edge.EdgeIndex.Int = &index
	}
}
