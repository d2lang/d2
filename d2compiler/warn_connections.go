package d2compiler

import (
	"cmp"
	"fmt"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// Compare endpoints by object identity. As in Edge.IsEquivalent, reversing the
// path reverses the arrowheads too.
type warningEdgePair struct {
	src, dst           *d2graph.Object
	srcArrow, dstArrow bool
}

func edgePair(e *d2graph.Edge) warningEdgePair {
	return warningEdgePair{e.Src, e.Dst, e.SrcArrow, e.DstArrow}
}

func (p warningEdgePair) reverse() warningEdgePair {
	return warningEdgePair{p.dst, p.src, p.dstArrow, p.srcArrow}
}

type previousConnections struct {
	count, labeled int
}

type connectionDeclaration struct {
	created []*d2graph.Edge
	labeled []*d2graph.Edge
}

func (c *compiler) warnConnectionDeclarations(g *d2graph.Graph, _ *d2ir.Map) {
	if g.Root.IsSequenceDiagram() {
		return
	}

	declarations := make(map[*d2ast.Key]*connectionDeclaration)
	get := func(k *d2ast.Key) *connectionDeclaration {
		d := declarations[k]
		if d == nil {
			d = &connectionDeclaration{}
			declarations[k] = d
		}
		return d
	}
	scopes := make(map[*d2ast.Map]bool)
	// Creation globs omit self-loops, whereas indexed globs can select them.
	hasSelfLoop := false
	for _, e := range g.Edges {
		if c.stopped() {
			return
		}
		hasSelfLoop = hasSelfLoop || e.Src == e.Dst
		if len(e.References) == 0 {
			continue
		}
		first := e.References[0]
		// Count every pair under its one authored declaration.
		start := cmp.Or(first.ArrayKey, first.MapKey)
		if first.Scope == nil || !c.authoredKey(start) || start.EdgeIndex != nil {
			continue
		}
		d := get(start)
		d.created = append(d.created, e)
		if len(d.created) == 1 && textOnlyConnectionKey(start) {
			scopes[first.Scope] = true
		}
		// Only use a label we can trace back to its own source declaration.
		// An indexed assignment can add a label after the connection exists.
		last := e.References[len(e.References)-1]
		end := cmp.Or(last.ArrayKey, last.MapKey)
		if last.Scope == first.Scope && e.Label.Value != "" && c.directKey(end) && writesConnectionLabel(end) {
			event := get(end)
			event.labeled = append(event.labeled, e)
		}
	}

	for scope := range scopes {
		// Deletions discard their references along with the removed edges.
		// The surviving graph cannot establish what the declaration created.
		if scopeHasDeletion(scope) {
			continue
		}
		seen := make(map[warningEdgePair]previousConnections)
		for _, n := range scope.Nodes {
			if c.stopped() {
				return
			}
			k := n.MapKey
			d := declarations[k]
			if d == nil {
				continue
			}
			if len(d.created) > 0 && textOnlyConnectionKey(k) {
				c.warnCreatedConnections(k, d.created, seen, hasSelfLoop)
			}
			for _, e := range d.created {
				p := edgePair(e)
				h := seen[p]
				h.count++
				seen[p], seen[p.reverse()] = h, h
			}
			for _, e := range d.labeled {
				if e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
					continue
				}
				p := edgePair(e)
				h := seen[p]
				h.labeled++
				seen[p], seen[p.reverse()] = h, h
			}
		}
	}
}

func scopeHasDeletion(m *d2ast.Map) bool {
	for _, n := range m.Nodes {
		if k := n.MapKey; k != nil && (k.Value.Null != nil || k.Value.Suspension != nil) {
			return true
		}
	}
	return false
}

func writesConnectionLabel(k *d2ast.Key) bool {
	if k.EdgeKey != nil {
		return len(k.EdgeKey.Path) == 1 && d2ast.Keyword(k.EdgeKey.Path[0].Unbox()) == "label" &&
			(k.Value.ScalarBox().Unbox() != nil || k.Primary.Unbox() != nil)
	}
	if k.Primary.Unbox() != nil || k.Value.ScalarBox().Unbox() != nil {
		return true
	}
	if m := k.Value.Map; m != nil {
		for _, n := range m.Nodes {
			field := n.MapKey
			if field != nil && field.Key != nil && len(field.Key.Path) == 1 && d2ast.Keyword(field.Key.Path[0].Unbox()) == "label" &&
				(field.Primary.Unbox() != nil || field.Value.ScalarBox().Unbox() != nil) {
				return true
			}
		}
	}
	return false
}

func textOnlyConnectionKey(k *d2ast.Key) bool {
	return len(k.Edges) == 1 && k.EdgeIndex == nil && k.EdgeKey == nil &&
		k.Primary.Unbox() == nil && k.Value.Map != nil && onlyConnectionTextStyles(k.Value.Map, false)
}

// Read the written keys so a class, variable spread or glob providing these
// styles never turns into a warning on an ordinary connection declaration.
func onlyConnectionTextStyles(m *d2ast.Map, inStyle bool) bool {
	hasStyle := false
	for _, n := range m.Nodes {
		if n.Comment != nil || n.BlockComment != nil {
			continue
		}
		k := n.MapKey
		if k == nil || k.Key == nil || len(k.Edges) != 0 || k.Ampersand || k.NotAmpersand || k.Primary.Unbox() != nil {
			return false
		}
		path := k.Key.Path
		if !inStyle {
			if len(path) == 0 || d2ast.Keyword(path[0].Unbox()) != "style" {
				return false
			}
			path = path[1:]
			if len(path) == 0 {
				if k.Value.Map == nil || !onlyConnectionTextStyles(k.Value.Map, true) {
					return false
				}
				hasStyle = true
				continue
			}
		}
		if len(path) != 1 || k.Value.ScalarBox().Unbox() == nil || k.Value.Null != nil || k.Value.Suspension != nil {
			return false
		}
		switch d2ast.Keyword(path[0].Unbox()) {
		case "font-size", "font-color":
			hasStyle = true
		default:
			return false
		}
	}
	return hasStyle
}

func (c *compiler) warnCreatedConnections(k *d2ast.Key, created []*d2graph.Edge, seen map[warningEdgePair]previousConnections, hasSelfLoop bool) {
	var matched int
	verified := true
	for _, e := range created {
		if c.stopped() || len(e.References) != 1 || e.Label.Value != "" || e.SrcArrowhead != nil || e.DstArrowhead != nil ||
			e.Src.IsSequenceDiagram() || e.Dst.IsSequenceDiagram() || e.Src.OuterSequenceDiagram() != nil || e.Dst.OuterSequenceDiagram() != nil ||
			e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
			return
		}
		h := seen[edgePair(e)]
		matched += h.labeled
		// Index counts include equivalent edges declared using other scopes,
		// imports and board inheritance. Avoid guessing which they select.
		verified = verified && h.count == e.Index && h.count == h.labeled
	}
	if matched == 0 {
		return
	}
	msg := "This declaration creates an unlabeled connection."
	if len(created) > 1 {
		msg = fmt.Sprintf("This declaration creates %d unlabeled connections.", len(created))
	}

	index := &d2ast.EdgeIndex{}
	if k.HasGlob() {
		// Recursive globs have different selection and creation semantics.
		// Only recommend the shallow wildcard whose endpoint pairs we counted.
		a := k.Edges[0]
		verified = verified && !hasSelfLoop && k.Key == nil && singleWildcard(a.Src) && singleWildcard(a.Dst)
		index.Glob = true
	} else {
		verified = verified && len(created) == 1 && created[0].Index == 1
		index.Int = new(int)
	}
	if verified {
		selector := d2format.Format(&d2ast.Key{Key: k.Key, Edges: k.Edges, EdgeIndex: index})
		target := "connection"
		if matched > 1 {
			target = "connections"
		}
		msg += fmt.Sprintf(" To apply the text style to the existing labeled %s, use %s.", target, selector)
	} else {
		msg += " The text style does not apply to the existing connection labels."
	}
	c.warnAt("text-style-creates-connections", k.Edges[0].Range, msg)
}

func singleWildcard(k *d2ast.KeyPath) bool {
	return k != nil && len(k.Path) == 1 && k.HasGlob() && k.Path[0].ScalarString() == "*"
}
