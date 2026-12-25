package d2oracle

import (
	"fmt"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2parser"
)

// A prior null may sit between the surviving declarations. Erasing a
// declaration can then make that null remove a different edge, or
// restart the family's indices at zero. Append a null in this case so
// later selectors continue to address the same connections.
func sparseEdgeFamily(obj *d2graph.Object, key *d2ast.Key) bool {
	family, _ := obj.FindEdges(key)
	for _, sibling := range family {
		if sibling.SourceIndex() >= len(family) {
			return true
		}
	}
	if len(family) == 0 {
		return false
	}

	// A null or suspension at the tail leaves no visible gap. References
	// on the endpoint still include that declaration. Erasing an earlier
	// line would bring the hidden edge back or break the suspension.
	first := family[0]
	live := make(map[*d2ast.Edge]bool)
	for _, edge := range obj.Graph.Edges {
		for _, ref := range edge.References {
			live[ref.Edge] = true
		}
	}
	for _, ref := range first.Src.References {
		if ref.MapKey == nil || ref.MapKey.EdgeIndex != nil || !ref.InEdge() || ref.ScopeObj == nil || ref.MapKeyEdgeIndex < 0 || ref.MapKeyEdgeIndex >= len(ref.MapKey.Edges) {
			continue
		}
		decl := ref.MapKey.Edges[ref.MapKeyEdgeIndex]
		if live[decl] {
			continue
		}
		k := &d2ast.Key{Edges: []*d2ast.Edge{decl}, EdgeIndex: &d2ast.EdgeIndex{Int: new(first.SourceIndex())}}
		if found, _ := ref.ScopeObj.HasEdge(k); found == first {
			return true
		}
	}
	return false
}

// Removing an earlier parallel connection can silently redirect a numeric
// endpoint. Do this check before changing any part of the caller's AST.
func checkConnectionEdit(g *d2graph.Graph, old, next *d2graph.Edge) error {
	if !g.HasEdgeEndpoints() || old.IsBranch() {
		return nil
	}
	for _, branch := range g.Edges {
		for _, host := range []*d2graph.Edge{branch.SrcEdge, branch.DstEdge} {
			if host == nil {
				continue
			}
			if old.Index <= host.Index && old.IsEquivalent(host.Src, host.SrcArrow, host.Dst, host.DstArrow) ||
				next != nil && next.IsEquivalent(host.Src, host.SrcArrow, host.Dst, host.DstArrow) {
				return fmt.Errorf("edit would change the connection referenced by %s; remove the branch first", branch.AbsID())
			}
		}
	}
	return nil
}

func referencesHostShape(branch *d2graph.Edge, obj *d2graph.Object) bool {
	for _, host := range []*d2graph.Edge{branch.SrcEdge, branch.DstEdge} {
		if host != nil && (host.Src.IsDescendantOf(obj) || host.Dst.IsDescendantOf(obj)) {
			return true
		}
	}
	return false
}

// Find references inside a connection endpoint. These do not declare
// objects, so the compiler deliberately omits them from Object.References.
// Resolve each part before rewriting, including parent steps and the scope
// in e.g. rack.(a -> b)[0].
func branchShapeParts(scope *d2graph.Object, key *d2ast.Key, obj *d2graph.Object) (parts []*d2ast.StringBox) {
	walk := func(scope *d2graph.Object, path *d2ast.KeyPath) *d2graph.Object {
		if path == nil {
			return scope
		}
		for i, id := range d2graph.Key(path) {
			if scope == nil {
				return nil
			}
			if id == "_" && path.Path[i].Unbox().IsUnquoted() {
				scope = scope.Parent
				continue
			}
			scope, _ = scope.HasChild([]string{id})
			if scope == obj {
				parts = append(parts, path.Path[i])
			}
		}
		return scope
	}
	scope = walk(scope, key.Key)
	for _, e := range key.Edges {
		for _, end := range []*d2ast.KeyPath{e.Src, e.Dst} {
			if k := end.Edge; k != nil {
				s := walk(scope, k.Key)
				walk(s, k.Edges[0].Src)
				walk(s, k.Edges[0].Dst)
			} else {
				walk(scope, end)
			}
		}
	}
	return parts
}

func editHostShape(g *d2graph.Graph, base *d2ast.Map, obj *d2graph.Object, rename *d2ast.StringBox) error {
	if !g.HasEdgeEndpoints() {
		return nil
	}
	var edits []*d2ast.StringBox
	for _, branch := range g.Edges {
		if !branch.IsBranch() {
			continue
		}
		if !referencesHostShape(branch, obj) {
			// Moving a container can also change the meaning of a parent
			// step in an inner reference, e.g. child -> _.(a -> b)[0].
			if rename != nil || !obj.IsContainer() || (!branch.Src.IsDescendantOf(obj) && !branch.Dst.IsDescendantOf(obj)) {
				continue
			}
		}
		if rename == nil {
			return fmt.Errorf("cannot remove or reparent %s while %s references its connection", obj.AbsID(), branch.AbsID())
		}
		for _, r := range branch.References {
			// ScopeObj includes the prefix written in the key, such as net in
			// net.((a -> b)[0] -> c). The prefix is an ordinary reference.
			parts := branchShapeParts(r.ScopeObj, &d2ast.Key{Edges: r.MapKey.Edges}, obj)
			if len(parts) == 0 {
				continue
			}
			if r.IsVar || r.ScopeAST != base || r.MapKey.Range.Path != base.Range.Path || r.MapKey.HasGlob() {
				return OutsideScopeError{}
			}
			edits = append(edits, parts...)
		}
	}
	for _, part := range edits {
		*part = *rename
	}
	return nil
}

func renamedBranchDeltas(g *d2graph.Graph, obj *d2graph.Object, rename *d2ast.StringBox, deltas map[string]string) {
	if !g.HasEdgeEndpoints() {
		return
	}
	// Spell the name as in the IDs of the graph.
	rename = d2ast.MakeValueBox(d2ast.RawString(rename.Unbox().ScalarString(), true)).StringBox()
	for _, branch := range g.Edges {
		if !referencesHostShape(branch, obj) {
			continue
		}
		id := branch.SourceID()
		if id == "" {
			continue
		}
		key, err := d2parser.ParseMapKey(id)
		if err != nil {
			continue
		}
		for _, part := range branchShapeParts(g.Root, key, obj) {
			*part = *rename
		}
		if next := d2format.Format(key); next != id {
			deltas[id] = next
		}
	}
}
