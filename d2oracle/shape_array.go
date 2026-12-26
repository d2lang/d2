package d2oracle

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/internal/d2key"
)

// An array of keys shares its value across shapes. Before an edit, give the
// shape it affects a declaration of its own. The others stay in the array.
type arrayEdit int

const (
	// Setting a property only conflicts with an array that has a value.
	setsProperty arrayEdit = iota
	// A new name can be written in place, unless other shapes share it.
	renamesShape
	// Deleting or moving a shape takes it out of every array.
	removesShape
)

func isolateShapes(g *d2graph.Graph, boardPath []string, edit arrayEdit, keys ...*d2ast.KeyPath) (*d2graph.Graph, error) {
	// Split the outermost array first. Its block becomes a copy for one
	// shape, where an array inside can be split without affecting others.
	for {
		board := GetBoardGraph(g, boardPath)
		if board == nil {
			return g, nil // Report the missing board in the caller.
		}
		base := g.AST
		if board != g {
			base = board.BaseAST
		}
		targets := make(map[d2ast.Range]bool)
		for _, key := range keys {
			obj := board.Root
			for _, id := range d2graph.Key(key) {
				child, ok := obj.HasChild([]string{id})
				if !ok {
					if !reservedField(id, obj == board.Root) {
						obj = board.Root // The edit declares a new shape.
					}
					break
				}
				obj = child
			}
			for _, ref := range obj.References {
				if ref.ArrayItem == nil || ref.IsVar || ref.ScopeAST != base ||
					edit == setsProperty && !sharesValue(ref, base) || edit == renamesShape && !sharesName(ref) {
					continue
				}
				targets[outermostItem(ref.ArrayItem).Key.Path[0].Unbox().GetRange()] = true
			}
		}
		next, err := splitShapeArrays(g, targets)
		if err != nil || next == g {
			return g, err
		}
		g = next
	}
}

// overrideShape sets a property of a shape that shares a value through an
// array. The array stays as it is: update the declaration that wins if it
// belongs to this shape alone, or write a new one after the array.
func overrideShape(board *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, mk *d2ast.Key) (bool, error) {
	if len(mk.Edges) != 0 || mk.Key == nil || mk.Value.Unbox() == nil {
		return false, nil
	}
	obj, property := board.Root, 0
	for ; property < len(mk.Key.Path); property++ {
		id := mk.Key.Path[property].Unbox()
		if reservedField(d2ast.Keyword(id), obj == board.Root) {
			break
		}
		child, ok := obj.HasChild([]string{id.ScalarString()})
		if !ok {
			return false, nil
		}
		obj = child
	}
	if !slices.ContainsFunc(obj.References, func(ref d2graph.Reference) bool { return sharesValue(ref, baseAST) }) {
		return false, nil
	}
	root := board.RootBoard()
	ir, _, err := d2ir.Compile(root.AST, &d2ir.CompileOptions{FS: root.FS})
	if err != nil {
		return true, err
	}
	if boardIR := ir.FindBoardRoot(boardPath); boardIR != nil {
		var path []d2ast.String
		for _, part := range mk.Key.Path {
			path = append(path, part.Unbox())
		}
		label := d2ast.FlatUnquotedString("label")
		if property == len(path) && boardIR.GetField(append(slices.Clone(path), label)...) != nil {
			// A nested label takes precedence over the value of its shape.
			path = append(path, label)
			mk.Key.Path = append(mk.Key.Path, d2ast.MakeValueBox(label).StringBox())
		}
		if field := boardIR.GetField(path...); field != nil {
			if last := field.LastPrimaryKey(); isWriteableASTKey(baseAST, last) {
				last.SetScalar(mk.Value.ScalarBox())
				return true, nil
			}
		}
	}
	appendMapKey(baseAST, mk)
	return true, nil
}

func sharesValue(ref d2graph.Reference, base *d2ast.Map) bool {
	if ref.ArrayItem == nil || ref.IsVar || ref.ScopeAST != base {
		return false
	}
	item := outermostItem(ref.ArrayItem)
	return item.Primary.Unbox() != nil || item.Value.Unbox() != nil
}

func outermostItem(item *d2key.ArrayItem) *d2ast.Key {
	for item.Outer != nil {
		item = item.Outer
	}
	return item.Key
}

// sharesName reports whether the text naming this shape also names others,
// such as a child in the block of an array.
func sharesName(ref d2graph.Reference) bool {
	name := ref.Key.Path[ref.KeyPathIndex]
	item := ref.ArrayItem
	if k := ref.ArrayKey; k != nil && k.HasKeyArray() && slices.ContainsFunc(k.Key.Array.Nodes, func(n d2ast.ArrayNodeBox) bool {
		return n.KeyPath != nil && slices.Contains(n.KeyPath.Path, name)
	}) {
		item = item.Outer
	}
	return item != nil
}

// An item is identified by the range of its first name, in g's own file.
func splitShapeArrays(g *d2graph.Graph, targets map[d2ast.Range]bool) (*d2graph.Graph, error) {
	if len(targets) == 0 {
		return g, nil
	}
	ast := splitArrayItems(g.AST, targets)
	if ast == g.AST {
		return g, nil
	}
	return recompile(&d2graph.Graph{AST: ast, FS: g.FS})
}

// Copy only changed scopes. A failed edit must leave the source intact.
func splitArrayItems(m *d2ast.Map, targets map[d2ast.Range]bool) *d2ast.Map {
	var nodes []d2ast.MapNodeBox
	changed := false
	for _, n := range m.Nodes {
		if k := n.MapKey; k != nil && k.HasKeyArray() {
			if split := splitArrayKey(k, targets); len(split) != 0 {
				nodes, changed = append(nodes, split...), true
				continue
			}
		}
		if k := n.MapKey; k != nil && k.Value.Map != nil {
			if child := splitArrayItems(k.Value.Map, targets); child != k.Value.Map {
				n.MapKey, changed = k.Copy(), true
				n.MapKey.Value.Map = child
			}
		}
		nodes = append(nodes, n)
	}
	if !changed {
		return m
	}
	copy := *m
	copy.Nodes = nodes
	return &copy
}

// arrayGroup is a run of items with the comments that describe them.
type arrayGroup struct {
	nodes  []d2ast.ArrayNodeBox
	target bool
}

func splitArrayKey(k *d2ast.Key, targets map[d2ast.Range]bool) (out []d2ast.MapNodeBox) {
	var groups []arrayGroup
	var above []d2ast.ArrayNodeBox
	var item *d2ast.KeyPath
	split := false
	for _, n := range k.Key.Array.Nodes {
		if n.KeyPath == nil {
			if followsItem(n, item) {
				last := &groups[len(groups)-1]
				last.nodes = append(last.nodes, n)
			} else {
				above = append(above, n)
			}
			continue
		}
		item = n.KeyPath
		target := targets[item.Path[0].Unbox().GetRange()]
		split = split || target
		if len(groups) == 0 || target || groups[len(groups)-1].target {
			groups = append(groups, arrayGroup{target: target})
		}
		last := &groups[len(groups)-1]
		last.nodes = append(append(last.nodes, above...), n)
		above = nil
	}
	if !split {
		return nil
	}
	last := &groups[len(groups)-1]
	last.nodes = append(last.nodes, above...)
	if distinctItems(k) {
		groups = joinRest(groups)
	}
	for _, g := range groups {
		out = append(out, g.declare(k)...)
	}
	return out
}

func followsItem(n d2ast.ArrayNodeBox, item *d2ast.KeyPath) bool {
	return n.Comment != nil && item != nil && n.Comment.Range.Start.Line == item.Range.End.Line
}

// distinctItems reports whether the order of the items makes no difference.
// Otherwise a later item can override what an earlier one declares, as in
// [a; a.b] or in a block that reaches outside with an underscore.
func distinctItems(k *d2ast.Key) bool {
	if k.Value.Map != nil && strings.Contains(d2format.Format(k.Value.Map), "_.") {
		return false
	}
	seen := make(map[string]bool)
	for _, n := range k.Key.Array.Nodes {
		if n.KeyPath == nil {
			continue
		}
		name := strings.ToLower(n.KeyPath.Path[0].Unbox().ScalarString())
		if len(n.KeyPath.Path) != 1 || n.KeyPath.HasGlob() || name == "_" || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

func joinRest(groups []arrayGroup) []arrayGroup {
	var rest arrayGroup
	var targets []arrayGroup
	for _, g := range groups {
		if g.target {
			targets = append(targets, g)
		} else {
			rest.nodes = append(rest.nodes, g.nodes...)
		}
	}
	if len(rest.nodes) == 0 {
		return targets
	}
	return append([]arrayGroup{rest}, targets...)
}

// declare gives the group its own copy of the declaration k. The ranges only
// tell the formatter which comments share a line.
func (g arrayGroup) declare(k *d2ast.Key) (out []d2ast.MapNodeBox) {
	array := *k.Key.Array
	array.Nodes = g.nodes
	decl := k.Copy()
	decl.Key = &d2ast.KeyPath{Range: k.Key.Range, Array: &array}
	items := 0
	for _, n := range g.nodes {
		if n.KeyPath != nil {
			items++
		}
	}
	if items > 1 {
		return []d2ast.MapNodeBox{{MapKey: decl}}
	}
	decl = d2key.Shapes(decl)[0]
	var item *d2ast.KeyPath
	for _, n := range g.nodes {
		switch {
		case n.KeyPath != nil:
			item = n.KeyPath
			out = append(out, d2ast.MapNodeBox{MapKey: decl})
		case followsItem(n, item):
			comment := *n.Comment
			comment.Range = d2ast.Range{Path: k.Range.Path, Start: k.Range.End, End: k.Range.End}
			out = append(out, d2ast.MapNodeBox{Comment: &comment})
		default:
			out = append(out, d2ast.MapNodeBox{Comment: n.Comment, BlockComment: n.BlockComment})
		}
	}
	return out
}
