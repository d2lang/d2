package d2compiler

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/internal/d2key"
)

// A filter can observe the first value before the second is applied. An
// import or map substitution may introduce such a filter. In those cases
// removing an apparently redundant write could change the diagram.
func (c *compiler) warnOverwrittenStyles(ast *d2ast.Map) {
	observed := false
	d2ast.Walk(ast, func(node d2ast.Node) bool {
		if observed || c.stopped() {
			return false
		}
		switch n := node.(type) {
		case *d2ast.Key:
			observed = n.Ampersand || n.NotAmpersand
		case *d2ast.Import:
			observed = true
		case *d2ast.Substitution:
			observed = n.Spread
		}
		return !observed
	})
	if !observed {
		c.checkAdjacentStyles(ast, false)
	}
}

func (c *compiler) checkAdjacentStyles(m *d2ast.Map, inStyle bool) {
	var previous *d2ast.Key
	var previousName string
	for _, n := range m.Nodes {
		if c.stopped() {
			return
		}
		k := n.MapKey
		if k == nil || c.authored[k] == nil || k.HasGlob() {
			previous = nil
			continue
		}
		path := d2key.FieldPath(k)
		if k.Value.Map != nil {
			styleMap := path != nil && len(path.Path) > 0 && d2ast.Keyword(path.Path[len(path.Path)-1].Unbox()) == "style"
			c.checkAdjacentStyles(k.Value.Map, styleMap)
		}
		name := styleAssignment(k, path, inStyle)
		if previous != nil && name != "" && name == previousName {
			before, after := previous.Value.ScalarBox().Unbox(), k.Value.ScalarBox().Unbox()
			if before.ScalarString() != after.ScalarString() {
				if c.replacements == nil {
					c.replacements = make(map[d2ast.Range]d2ast.Range)
				}
				c.replacements[previous.Range] = k.Range
				c.warnAt("overwritten-style", previous.Range, fmt.Sprintf("The next assignment at %s replaces %s with %s. Remove the earlier assignment.", k.Range.Start, d2format.Format(before), d2format.Format(after)))
			}
		}
		previous, previousName = k, name
	}
}

func styleAssignment(k *d2ast.Key, path *d2ast.KeyPath, inStyle bool) string {
	if path == nil || len(path.Path) == 0 || k.Primary.Unbox() != nil || k.Value.Null != nil || k.Value.Suspension != nil {
		return ""
	}
	// An unindexed edge key creates a new connection on each declaration, so
	// adjacent lines configure distinct parallel edges rather than overwriting.
	if len(k.Edges) > 0 && (k.EdgeIndex == nil || k.EdgeIndex.Int == nil) {
		return ""
	}
	last := len(path.Path) - 1
	isFillPatternColor := last > 0 &&
		path.Path[last].Unbox().IsUnquoted() && strings.EqualFold(path.Path[last].Unbox().ScalarString(), "color") &&
		d2ast.Keyword(path.Path[last-1].Unbox()) == "fill-pattern" &&
		((last == 1 && inStyle) || (last > 1 && d2ast.Keyword(path.Path[last-2].Unbox()) == "style"))
	if !isFillPatternColor {
		if _, ok := d2ast.StyleKeywords[d2ast.Keyword(path.Path[last].Unbox())]; !ok {
			return ""
		}
		if !(last == 0 && inStyle) && !(last > 0 && d2ast.Keyword(path.Path[last-1].Unbox()) == "style") {
			return ""
		}
	}
	if k.Value.ScalarBox().Unbox() == nil {
		return ""
	}
	// Array/map values, interpolations, and remove/suspend semantics cannot
	// be diagnosed just by comparing two adjacent literals.
	for _, part := range k.Value.Unbox().Children() {
		if _, ok := part.(*d2ast.Substitution); ok {
			return ""
		}
	}
	address := *k
	address.Value = d2ast.ValueBox{}
	return d2format.Format(&address)
}
