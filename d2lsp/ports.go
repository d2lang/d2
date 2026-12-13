package d2lsp

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2target"
)

// portCompletions finds explicitly declared ports without compiling an
// unfinished diagram or reading imports. A declaration can span several maps.
func portCompletions(root *d2ast.Map, line, column int) []CompletionItem {
	owner := portOwnerAt(root, nil, line, column)
	if len(owner) == 0 {
		return nil
	}

	var items []CompletionItem
	seen := make(map[string]bool)
	cleared := false
	var collect func(*d2ast.Map, []*d2ast.StringBox)
	collect = func(m *d2ast.Map, prefix []*d2ast.StringBox) {
		// Later shape assignments override earlier ones, including a
		// change from port back to an ordinary shape.
		for i := len(m.Nodes) - 1; i >= 0 && !cleared; i-- {
			k := m.Nodes[i].MapKey
			if k == nil || k.Key == nil || k.Key.HasGlob() || len(k.Edges) != 0 || k.Ampersand || k.NotAmpersand {
				continue
			}
			path := append(prefix, k.Key.Path...)
			n := min(len(path), len(owner))
			if !slices.EqualFunc(path[:n], owner[:n], sameOwnerPart) {
				continue
			}
			if len(path) < len(owner)+2 {
				if k.Value.Null != nil || k.Primary.Null != nil {
					if len(path) <= len(owner) {
						cleared = true
					} else {
						seen[strings.ToLower(path[len(owner)].ScalarString())] = true
					}
				}
				if k.Value.Map != nil {
					collect(k.Value.Map, path)
				}
				continue
			}
			if len(path) != len(owner)+2 || d2ast.Keyword(path[len(path)-1].Unbox()) != "shape" {
				continue
			}
			port := path[len(owner)]
			id := strings.ToLower(port.Unbox().ScalarString())
			shape := shapeScalar(k)
			if shape == nil || seen[id] {
				continue
			}
			seen[id] = true
			if d2target.CanonicalShape(shape.ScalarString()) == d2target.ShapePort {
				key := d2format.Format(&d2ast.KeyPath{Path: []*d2ast.StringBox{port}})
				items = append(items, CompletionItem{Label: key, Kind: ShapeCompletion, Detail: "port", InsertText: key})
			}
		}
	}
	collect(root, nil)
	slices.Reverse(items)
	return items
}

// A quoted "style" is a different owner from the reserved style key.
func sameOwnerPart(a, b *d2ast.StringBox) bool {
	return strings.EqualFold(a.ScalarString(), b.ScalarString()) && d2ast.Keyword(a.Unbox()) == d2ast.Keyword(b.Unbox())
}

// Match the segment immediately before the dot, including either end of an
// edge chain. Never interpret a dot in a value, label or comment as a key.
func portOwnerAt(m *d2ast.Map, scope []*d2ast.StringBox, line, column int) []*d2ast.StringBox {
	atDot := func(path *d2ast.KeyPath) bool {
		return path != nil && path.Range.End.Line == line && path.Range.End.Column+1 == column
	}
	for _, n := range m.Nodes {
		k := n.MapKey
		if k == nil || line < k.Range.Start.Line || line > k.Range.End.Line {
			continue
		}
		if isPositionInMap(line, column, k.Value.Map) {
			if k.Key == nil || len(k.Edges) != 0 {
				return nil
			}
			return portOwnerAt(k.Value.Map, append(scope, k.Key.Path...), line, column)
		}
		var owner *d2ast.KeyPath
		if atDot(k.Key) {
			owner = k.Key
		}
		for _, e := range k.Edges {
			if atDot(e.Src) {
				owner = e.Src
			} else if atDot(e.Dst) {
				owner = e.Dst
			}
		}
		if owner == nil || owner.HasGlob() {
			continue
		}
		path := owner.Path
		for len(path) > 0 && path[0].Unbox().IsUnquoted() && path[0].ScalarString() == "_" {
			if len(scope) == 0 {
				return nil
			}
			scope, path = scope[:len(scope)-1], path[1:]
		}
		return append(scope, path...)
	}
	return nil
}
