package d2compiler

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// The class name can have a primary and a map, but only the name is applied.
func (c *compiler) warnClassApplicationMap(obj *d2graph.Object, class *d2ir.Field, name string) {
	if obj.Parent == nil || len(c.activeClassMaps) != 0 {
		return
	}
	ref := class.LastPrimaryRef()
	if ref == nil || ref.DueToGlob() {
		return
	}
	key := class.LastPrimaryKey()
	if !c.directKey(key) || key.Value.Map == nil || key.Primary.Unbox() == nil || key.Primary.ScalarString() != name {
		return
	}
	for _, node := range key.Value.Map.Nodes {
		f := node.MapKey
		if f == nil || !c.directKey(f) {
			continue
		}
		var discarded string
		switch {
		case len(f.Edges) != 0 && len(class.Map().Edges) != 0:
			discarded = "a connection"
		case f.Key != nil && class.Map().GetField(f.Key.IDA()...) != nil:
			discarded = fmt.Sprintf("%q", d2format.Format(f.Key))
		default:
			continue
		}
		r := key.Value.Map.Range
		r.End = r.Start.Advance('{', false)
		c.warnAt("map-on-class-application", r, fmt.Sprintf("D2 applies class %q but ignores the block containing %s. Place instance fields in the object's own block alongside class.", name, discarded))
		return
	}
}

// Keep the existing shape error and the connection warning in agreement about
// which names would resolve if the author used array separators.
func (c *compiler) commaSeparatedClasses(m *d2ir.Map, name string) []string {
	if !strings.Contains(name, ",") {
		return nil
	}
	parts := strings.Split(name, ",")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
		if c.stopped() || c.getClassMap(m, parts[i]) == nil {
			return nil
		}
	}
	return parts
}

func (c *compiler) warnCommaInEdgeClassList(m *d2ir.Map, class *d2ir.Field) {
	if len(c.activeClassMaps) != 0 || class.Primary() != nil {
		return
	}
	ref := class.LastPrimaryRef()
	if ref == nil || ref.DueToGlob() {
		return
	}
	key := class.LastPrimaryKey()
	if !c.directKey(key) || key.Value.Array == nil {
		return
	}
	for _, item := range key.Value.Array.Nodes {
		s := item.UnquotedString
		if s == nil || len(s.Value) != 1 || s.Value[0].StringRaw == nil {
			continue
		}
		name := s.ScalarString()
		comma := strings.IndexByte(name, ',')
		if comma < 0 || *s.Value[0].StringRaw != name || c.getClassMap(m, name) != nil {
			continue
		}
		parts := c.commaSeparatedClasses(m, name)
		if parts == nil {
			continue
		}
		r := s.Range
		// AST positions use either UTF-8 or UTF-16 code units. The two
		// widths differ only if the unescaped literal contains non-ASCII.
		utf16 := r.End.Byte-r.Start.Byte != len(name)
		for _, ch := range name[:comma] {
			r.Start = r.Start.Advance(ch, utf16)
		}
		r.End = r.Start.Advance(',', utf16)
		c.warnAt("comma-in-edge-class-list", r, fmt.Sprintf("Connection class %q is undefined. Use a semicolon between the defined class names: [%s].", name, strings.Join(parts, "; ")))
	}
}
