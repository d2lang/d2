package d2compiler

import (
	"fmt"
	"regexp"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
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

// A single kind of unquoted generic is particularly easy to mistake for an
// edge. Leave complicated or ambiguous expressions alone.
var genericMethod = regexp.MustCompile(`^[+#-]?[ \t]*[[:alpha:]_][[:alnum:]_]*\([^()<>]*[[:alpha:]_][[:alnum:]_]*<[[:alpha:]_][[:alnum:]_]*(?:[ \t]*,[ \t]*[[:alpha:]_][[:alnum:]_]*)*>[^()<>]*\)$`)

func (c *compiler) warnGenericMethodEdge(e *d2ir.Edge) {
	if len(e.References) == 0 || len(c.activeClassMaps) != 0 {
		return
	}
	ref := e.References[0]
	k, edge := ref.Context().Key, ref.Context().Edge
	if ref.DueToGlob() || !c.directKey(k) || edge == nil || len(k.Edges) != 1 || k.EdgeIndex != nil || k.EdgeKey != nil || k.Key != nil ||
		edge.SrcArrow != "<" || edge.DstArrow != "" || len(edge.Src.Path) != 1 || len(edge.Dst.Path) != 1 {
		return
	}
	left, right := edge.Src.Path[0].UnquotedString, edge.Dst.Path[0].UnquotedString
	if left == nil || right == nil || left.Range.End.Line != right.Range.Start.Line || right.Range.Start.Byte-left.Range.End.Byte != 1 {
		return
	}
	result := k.Value.ScalarBox().Unbox()
	if result == nil {
		return
	}
	member := left.ScalarString() + "<" + right.ScalarString()
	if !genericMethod.MatchString(member) {
		return
	}
	quoted := d2format.Format(d2ast.RawString(member, true))
	reparsed, err := d2parser.ParseMapKey(quoted + ": " + d2format.Format(result))
	if err != nil || len(reparsed.Edges) != 0 || reparsed.Key == nil || len(reparsed.Key.Path) != 1 || reparsed.Key.Path[0].Unbox().ScalarString() != member {
		return
	}
	scalar := reparsed.Value.ScalarBox().Unbox()
	if scalar == nil || scalar.ScalarString() != result.ScalarString() {
		return
	}
	c.warnAt("generic-method-parsed-as-edge", edge.Range, fmt.Sprintf("D2 reads %q as a connection. Quote the whole method signature, %s, and leave the return type after the colon.", member, quoted))
}
