package d2lsp

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2key"
)

// portCompletions finds explicitly declared ports without compiling an
// unfinished diagram or reading imports. Supports trailing dots, partial
// port prefixes, inherited base-board ports in scenarios/steps, and
// same-file classes and globs.
func portCompletions(root *d2ast.Map, line, column int) []CompletionItem {
	owner, filterPrefix := portOwnerAt(root, nil, line, column)
	if len(owner) == 0 {
		return nil
	}
	// Do not hijack keyword completions like svc.style. or svc.shape.
	if d2ast.Keyword(owner[len(owner)-1].Unbox()) != "" {
		return nil
	}

	// Build candidate owner paths: the exact scoped owner plus any inherited
	// base-board owner paths stripped of scenarios.<x> / steps.<x> segments.
	owners := [][]*d2ast.StringBox{owner}
	cur := owner
	for {
		idx := -1
		for i := len(cur) - 3; i >= 0; i-- {
			kw := d2ast.Keyword(cur[i].Unbox())
			if kw == "scenarios" || kw == "steps" {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		next := make([]*d2ast.StringBox, 0, len(cur)-2)
		next = append(next, cur[:idx]...)
		next = append(next, cur[idx+2:]...)
		owners = append(owners, next)
		cur = next
	}

	var classBoards [][]*d2ast.StringBox
	for _, ow := range owners {
		bp := boardPrefixOf(ow)
		dup := false
		for _, existing := range classBoards {
			if slices.EqualFunc(existing, bp, sameOwnerPart) {
				dup = true
				break
			}
		}
		if !dup {
			classBoards = append(classBoards, bp)
		}
	}
	portClasses := collectPortClasses(root, classBoards)

	var items []CompletionItem
	seen := make(map[string]bool)
	visitedClasses := make(map[string]bool)
	for _, ow := range owners {
		if collectPortsForOwner(root, ow, classBoards, portClasses, seen, visitedClasses, &items) {
			break
		}
	}
	if filterPrefix != "" {
		low := strings.ToLower(filterPrefix)
		filtered := items[:0]
		for _, it := range items {
			lowLabel := strings.ToLower(it.Label)
			if strings.HasPrefix(lowLabel, low) || strings.HasPrefix(strings.Trim(lowLabel, `"'`), low) {
				filtered = append(filtered, it)
			}
		}
		items = filtered
	}
	return items
}

func boardPrefixOf(owner []*d2ast.StringBox) []*d2ast.StringBox {
	for i := len(owner) - 2; i >= 0; i-- {
		kw := d2ast.Keyword(owner[i].Unbox())
		if kw == "layers" || kw == "scenarios" || kw == "steps" {
			return owner[:i+2]
		}
	}
	return nil
}

func classNamesFromKey(k *d2ast.Key) []string {
	if name := keyScalar(k); name != nil {
		return []string{name.ScalarString()}
	}
	var names []string
	if k.Value.Array != nil {
		for _, item := range k.Value.Array.Nodes {
			if sc, ok := item.Unbox().(d2ast.Scalar); ok {
				names = append(names, sc.ScalarString())
			}
		}
	}
	return names
}

// collectPortClasses finds class names whose own shape is port across the
// active board and any inherited base boards.
func collectPortClasses(root *d2ast.Map, classBoards [][]*d2ast.StringBox) map[string]bool {
	out := make(map[string]bool)
	seen := make(map[string]bool)
	classesKey := d2ast.MakeValueBox(d2ast.FlatUnquotedString("classes")).StringBox()
	for _, bp := range classBoards {
		clsPrefix := append(bp[:len(bp):len(bp)], classesKey)
		cleared := false
		var walk func(*d2ast.Map, []*d2ast.StringBox)
		walk = func(m *d2ast.Map, prefix []*d2ast.StringBox) {
			nodes := d2key.Nodes(m)
			for i := len(nodes) - 1; i >= 0 && !cleared; i-- {
				k := nodes[i].MapKey
				if k == nil || k.Key == nil || k.Key.HasGlob() || len(k.Edges) != 0 || k.Ampersand || k.NotAmpersand {
					continue
				}
				path := append(prefix[:len(prefix):len(prefix)], k.Key.Path...)
				n := min(len(path), len(clsPrefix))
				if !slices.EqualFunc(path[:n], clsPrefix[:n], sameOwnerPart) {
					continue
				}
				if len(path) < len(clsPrefix)+2 {
					if k.Value.Null != nil || k.Primary.Null != nil {
						if len(path) <= len(clsPrefix) {
							cleared = true
						} else {
							seen[strings.ToLower(path[len(clsPrefix)].ScalarString())] = true
						}
					}
					if k.Value.Map != nil {
						walk(k.Value.Map, path)
					}
					continue
				}
				if len(path) != len(clsPrefix)+2 || d2ast.Keyword(path[len(path)-1].Unbox()) != "shape" {
					continue
				}
				id := strings.ToLower(path[len(clsPrefix)].Unbox().ScalarString())
				shape := keyScalar(k)
				if shape == nil || seen[id] {
					continue
				}
				seen[id] = true
				if d2target.CanonicalShape(shape.ScalarString()) == d2target.ShapePort {
					out[id] = true
				}
			}
		}
		walk(root, nil)
	}
	return out
}

func collectPortsForOwner(root *d2ast.Map, owner []*d2ast.StringBox, classBoards [][]*d2ast.StringBox, portClasses, seen, visitedClasses map[string]bool, out *[]CompletionItem) bool {
	var localItems []CompletionItem
	cleared := false
	globSeen := false
	globPort := false
	var globCandidates []*d2ast.StringBox
	var ownerClasses []string

	var collect func(*d2ast.Map, []*d2ast.StringBox)
	collect = func(m *d2ast.Map, prefix []*d2ast.StringBox) {
		// Later shape assignments override earlier ones, including a
		// change from port back to an ordinary shape.
		nodes := d2key.Nodes(m)
		for i := len(nodes) - 1; i >= 0 && !cleared; i-- {
			k := nodes[i].MapKey
			if k == nil || k.Key == nil || len(k.Edges) != 0 || k.Ampersand || k.NotAmpersand {
				continue
			}
			path := append(prefix[:len(prefix):len(prefix)], k.Key.Path...)
			if k.Key.HasGlob() {
				// Check for owner.*: {shape: port} or owner.*.shape: port.
				// Since we walk in reverse, the first wildcard shape glob seen wins.
				if !globSeen && len(path) >= len(owner)+1 && slices.EqualFunc(path[:len(owner)], owner, sameOwnerPart) {
					if path[len(owner)].Unbox().ScalarString() == "*" {
						if len(path) == len(owner)+2 && d2ast.Keyword(path[len(path)-1].Unbox()) == "shape" {
							if s := keyScalar(k); s != nil {
								globSeen = true
								globPort = d2target.CanonicalShape(s.ScalarString()) == d2target.ShapePort
							}
						} else if len(path) == len(owner)+1 && k.Value.Map != nil {
							for j := len(k.Value.Map.Nodes) - 1; j >= 0; j-- {
								gn := k.Value.Map.Nodes[j]
								if gn.MapKey != nil && gn.MapKey.Key != nil && len(gn.MapKey.Key.Path) == 1 && d2ast.Keyword(gn.MapKey.Key.Path[0].Unbox()) == "shape" {
									if s := keyScalar(gn.MapKey); s != nil {
										globSeen = true
										globPort = d2target.CanonicalShape(s.ScalarString()) == d2target.ShapePort
										break
									}
								}
							}
						}
					}
				}
				continue
			}
			n := min(len(path), len(owner))
			if !slices.EqualFunc(path[:n], owner[:n], sameOwnerPart) {
				continue
			}
			if len(path) == len(owner)+1 && d2ast.Keyword(path[len(owner)].Unbox()) == "class" {
				ownerClasses = append(ownerClasses, classNamesFromKey(k)...)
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
				if len(path) == len(owner)+1 && d2ast.Keyword(path[len(owner)].Unbox()) == "" {
					globCandidates = append(globCandidates, path[len(owner)])
				}
				if k.Value.Map != nil {
					collect(k.Value.Map, path)
				}
				continue
			}
			if len(path) != len(owner)+2 {
				continue
			}
			port := path[len(owner)]
			id := strings.ToLower(port.Unbox().ScalarString())
			kw := d2ast.Keyword(path[len(path)-1].Unbox())
			if d2ast.Keyword(port.Unbox()) == "" {
				globCandidates = append(globCandidates, port)
			}
			if kw == "shape" {
				shape := keyScalar(k)
				if shape == nil || seen[id] {
					continue
				}
				seen[id] = true
				if d2target.CanonicalShape(shape.ScalarString()) == d2target.ShapePort {
					key := d2format.Format(&d2ast.KeyPath{Path: []*d2ast.StringBox{port}})
					localItems = append(localItems, CompletionItem{Label: key, Kind: ShapeCompletion, Detail: "port", InsertText: key})
				}
			} else if kw == "class" && !seen[id] {
				for _, cls := range classNamesFromKey(k) {
					if portClasses[strings.ToLower(cls)] {
						seen[id] = true
						key := d2format.Format(&d2ast.KeyPath{Path: []*d2ast.StringBox{port}})
						localItems = append(localItems, CompletionItem{Label: key, Kind: ShapeCompletion, Detail: "port", InsertText: key})
						break
					}
				}
			}
		}
	}
	collect(root, nil)
	if globPort {
		for _, cand := range globCandidates {
			id := strings.ToLower(cand.Unbox().ScalarString())
			if seen[id] {
				continue
			}
			seen[id] = true
			key := d2format.Format(&d2ast.KeyPath{Path: []*d2ast.StringBox{cand}})
			localItems = append(localItems, CompletionItem{Label: key, Kind: ShapeCompletion, Detail: "port", InsertText: key})
		}
	}
	slices.Reverse(localItems)
	*out = append(*out, localItems...)

	// Inherit ports declared on any same-file class applied to owner within its
	// active board and inherited base boards (never leaking across layers).
	classesKey := d2ast.MakeValueBox(d2ast.FlatUnquotedString("classes")).StringBox()
	for _, cls := range ownerClasses {
		clsKey := strings.ToLower(cls)
		if visitedClasses[clsKey] {
			continue
		}
		visitedClasses[clsKey] = true
		clsBox := d2ast.MakeValueBox(d2ast.FlatUnquotedString(cls)).StringBox()
		for _, bp := range classBoards {
			scopedCls := append(bp[:len(bp):len(bp)], classesKey, clsBox)
			if collectPortsForOwner(root, scopedCls, classBoards, portClasses, seen, visitedClasses, out) {
				break
			}
		}
	}
	return cleared
}

// A quoted "style" is a different owner from the reserved style key.
func sameOwnerPart(a, b *d2ast.StringBox) bool {
	return strings.EqualFold(a.ScalarString(), b.ScalarString()) && d2ast.Keyword(a.Unbox()) == d2ast.Keyword(b.Unbox())
}

// Match the segment immediately before a dot, OR a partial segment after a dot
// (e.g. svc.ch|), including either end of an edge chain.
func portOwnerAt(m *d2ast.Map, scope []*d2ast.StringBox, line, column int) ([]*d2ast.StringBox, string) {
	atDot := func(path *d2ast.KeyPath) bool {
		return path != nil && path.Range.End.Line == line && path.Range.End.Column+1 == column
	}
	atEndOfMulti := func(path *d2ast.KeyPath) bool {
		return path != nil && len(path.Path) >= 2 && path.Range.End.Line == line && path.Range.End.Column == column
	}
	for _, n := range m.Nodes {
		k := n.MapKey
		if k == nil || line < k.Range.Start.Line || line > k.Range.End.Line {
			continue
		}
		shapes := d2key.Shapes(k)
		if len(shapes) == 0 {
			continue
		}
		k = shapes[0] // Its fields are those of the others.
		if isPositionInMap(line, column, k.Value.Map) {
			if k.Key == nil || len(k.Edges) != 0 {
				return nil, ""
			}
			return portOwnerAt(k.Value.Map, append(scope[:len(scope):len(scope)], k.Key.Path...), line, column)
		}
		var owner *d2ast.KeyPath
		partial := false
		check := func(kp *d2ast.KeyPath) {
			if owner != nil || kp == nil {
				return
			}
			if atDot(kp) {
				owner = kp
			} else if atEndOfMulti(kp) {
				owner = kp
				partial = true
			}
		}
		check(k.Key)
		for _, e := range k.Edges {
			check(e.Src)
			check(e.Dst)
		}
		if owner == nil || owner.HasGlob() {
			continue
		}
		path := owner.Path
		var prefix string
		if partial {
			last := path[len(path)-1]
			if d2ast.Keyword(last.Unbox()) != "" {
				return nil, ""
			}
			prefix = last.Unbox().ScalarString()
			path = path[:len(path)-1]
		}
		for len(path) > 0 && path[0].Unbox().IsUnquoted() && path[0].ScalarString() == "_" {
			if len(scope) == 0 {
				return nil, ""
			}
			scope, path = scope[:len(scope)-1], path[1:]
		}
		return append(scope[:len(scope):len(scope)], path...), prefix
	}
	return nil, ""
}
