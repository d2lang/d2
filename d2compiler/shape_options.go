package d2compiler

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

func (c *compiler) invalidShapeOptions(shape *d2ir.Field) {
	// Keep the original diagnostic and token for ordinary dotted shape keys.
	for _, ref := range shape.References {
		if ref.String != nil && ref.KeyPath != nil && ref.String != ref.KeyPath.Path[len(ref.KeyPath.Path)-1].Unbox() {
			c.errorf(ref.AST(), `"shape" must be the last part of the key`)
			return
		}
	}
	c.errorf(shape.LastRef().Context().Key, "reserved field shape does not accept composite")
}

func (c *compiler) compileShapeOptions(obj *d2graph.Object, entry shapeOptionEntry) {
	shape := entry.field
	schema := d2target.ShapeOptions(obj.Shape.Value)
	m := shape.Map()
	if len(schema) == 0 || m == nil {
		if canIgnoreImplicitShapeOptions(entry) {
			return
		}
		c.invalidShapeOptions(shape)
		return
	}
	owner := obj.Shape.Value
	if owner == d2target.ShapeSequenceDiagramV2 {
		owner = "sequence diagram"
	}
	if len(m.Edges) > 0 {
		c.errorf(m.Edges[0].LastRef().AST(), "%s shape options cannot contain connections", owner)
		return
	}
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		spec := d2target.FindShapeOption(obj.Shape.Value, f.Name.ScalarString())
		if spec == nil {
			if isImplicitShapeOption(entry, f) {
				continue
			}
			names := make([]string, len(schema))
			for i, option := range schema {
				names[i] = option.Name
			}
			c.errorf(f.LastRef().AST(), "unknown %s shape option %q (available: %s)", owner, f.Name.ScalarString(), strings.Join(names, ", "))
			continue
		}
		var value string
		if f.Primary() != nil {
			value = f.Primary().Value.ScalarString()
			if obj.Shape.Value == d2target.ShapePort || obj.IsCycle() && spec.Name == "start" {
				value = strings.ToLower(value)
			}
		}
		if obj.IsCycle() && spec.Name == "center" {
			if f.Composite != nil || value == "" {
				c.errorf(f.LastRef().AST(), "cycle shape.center must name a direct child")
			} else {
				obj.Cycle.Center = value
			}
			continue
		}
		if f.Primary() == nil || f.Composite != nil || !slices.Contains(spec.Values.Allowed, value) {
			// A glob that sets a diagram style can also reach its frames.
			// Keep ignoring that style on shapes that do not support it.
			if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && spec.Name == "numbered" && isImplicitShapeOption(entry, f) {
				continue
			}
			values := spec.Values.Allowed
			c.errorf(f.LastRef().AST(), "%s shape.%s must be %s or %s", owner, spec.Name, strings.Join(values[:len(values)-1], ", "), values[len(values)-1])
			continue
		}
		if obj.IsCycle() {
			obj.Cycle.Start = value
			continue
		}
		if spec.Name == "numbered" && obj.IsSequenceDiagramV2() {
			style := d2target.CanonicalSequenceNumbering(value)
			obj.Sequence.Numbered = style != "false"
			obj.Sequence.NumberStyle = ""
			if obj.Sequence.Numbered {
				obj.Sequence.NumberStyle = style
			}
			continue
		}
		if obj.Shape.Value == d2target.ShapePort {
			switch spec.Name {
			case "side":
				obj.Port.Side = value
			case "marker":
				obj.Port.Marker = value
			}
			continue
		}
		flag := obj.ShapeOptionFlag(spec.Name)
		if flag == nil {
			c.errorf(f.LastRef().AST(), "unsupported %s shape option %q", owner, spec.Name)
			continue
		}
		*flag = value == "true"
	}
}
