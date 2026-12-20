package d2compiler

import (
	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

// Ports remain graph objects, so their IDs, references, styles and edges
// use exactly the same rules as other children of a shape.
func (c *compiler) compilePort(obj *d2graph.Object, m *d2ir.Map, entries []shapeOptionEntry) {
	marker := "square"
	if obj.Label.Value == "" && c.hasExplicitLabel(&obj.Attributes) {
		marker = "none"
	}
	obj.Port = &d2graph.PortOptions{Side: "auto", Marker: marker}
	for _, entry := range entries {
		options := entry.field.Map()
		if options.HasClearedField("side") {
			obj.Port.Side = "auto"
		}
		if options.HasClearedField("icon") {
			obj.Port.Marker = marker
		}
		c.compileShapeOptions(obj, entry)
	}
	parent := obj.Parent
	if parent == nil || parent.Parent == nil {
		c.errorf(obj.Shape.MapKey, "a port must be declared inside a shape")
		return
	}
	if obj.OuterSequenceDiagram() != nil {
		c.errorf(obj.Shape.MapKey, "ports are not supported inside sequence diagrams")
		return
	}
	if !d2target.CanHavePorts(parent.Shape.Value) {
		c.errorf(obj.Shape.MapKey, "shape %q cannot have ports", parent.Shape.Value)
	}
	if len(obj.ChildrenArray) != 0 {
		c.errorf(obj.Shape.MapKey, "ports cannot have children")
	}
	if obj.IsGridDiagram() {
		for _, key := range []string{"grid-rows", "grid-columns", "grid-map"} {
			if field := m.GetField(d2ast.FlatUnquotedString(key)); field != nil && !c.isImplicitPrimary(field) {
				c.errorf(fieldErrorNode(field), "a port cannot be a grid")
				break
			}
		}
		obj.GridRows, obj.GridColumns, obj.GridRowsFirst, obj.GridMap = nil, nil, nil, nil
	}
	if obj.NearKey != nil {
		if !c.isImplicitNear(&obj.Attributes) {
			c.errorf(obj.NearKey, "a port cannot use near. Use shape.side to select its side")
		}
		obj.NearKey = nil
	}
	// A broad glob or a shared class can style both ports and ordinary
	// shapes. Ignore inherited settings that only apply to the latter.
	reject := func(field **d2graph.Scalar, name string) {
		if s := *field; s != nil && !c.isImplicitScalar(s) {
			c.errorf(s.MapKey, "a port cannot use %s", name)
		}
		*field = nil
	}
	reject(&obj.Top, "top. Use shape.side to select its side")
	reject(&obj.Left, "left. Use shape.side to select its side")
	reject(&obj.WidthAttr, "width")
	reject(&obj.HeightAttr, "height")
	reject(&obj.Attributes.LabelPosition, "label.near")
	if icon := m.GetField(d2ast.FlatUnquotedString("icon")); icon != nil && !c.isImplicitField(icon) && (obj.Icon != nil || icon.Composite != nil) {
		c.errorf(fieldErrorNode(icon), "a port cannot use icon directly. Use shape.icon to choose square, tab or none")
	}
	obj.Icon = nil
	obj.Attributes.IconPosition = nil
	obj.IconStyle = d2graph.Style{}
}
