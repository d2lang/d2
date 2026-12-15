package d2compiler

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
)

func (c *compiler) compileCycle(obj *d2graph.Object, fields *d2ir.Map, entries []shapeOptionEntry) {
	obj.Cycle = &d2graph.CycleOptions{}
	var center d2ast.Node
	for _, entry := range entries {
		m := entry.field.Map()
		if m.HasClearedField("center") {
			obj.Cycle.Center = ""
		}
		if m.HasClearedField("start") {
			obj.Cycle.Start = ""
		}
		if m != nil {
			if f := m.GetField(d2ast.FlatUnquotedString("center")); f != nil {
				center = fieldErrorNode(f)
			}
		}
		c.compileShapeOptions(obj, entry)
	}
	if obj.IsGridDiagram() {
		c.errorf(obj.Shape.MapKey, `shape "cycle" cannot also be a grid`)
	}
	if obj.OuterSequenceDiagram() != nil {
		c.errorf(obj.Shape.MapKey, `shape "cycle" cannot be used inside a sequence diagram`)
	}
	// ChildrenArray survives graph serialization and is part of layout
	// reuse. Resolve order here while the full IR is still available.
	order := make(map[*d2graph.Object][]uint64, len(obj.ChildrenArray))
	for _, f := range fields.Fields {
		if d2ast.Keyword(f.Name) != "" {
			continue
		}
		id := d2format.FormatKeyPath([]d2ast.String{f.Name})
		if child := obj.Children[strings.ToLower(id)]; child != nil {
			order[child] = d2ir.CycleChildOrder(f)
		}
	}
	xsort.StableFunc(obj.ChildrenArray, func(a, b *d2graph.Object) int {
		return slices.Compare(order[a], order[b])
	})
	if obj.Cycle.Center == "" {
		return
	}
	// All child fields, including those introduced by a connection or a
	// spread, have been compiled. Do not create a node for a dangling ID.
	for _, child := range obj.ChildrenArray {
		if child.Shape.Value != d2target.ShapePort && strings.EqualFold(child.IDVal, obj.Cycle.Center) {
			return
		}
	}
	if center == nil {
		center = obj.Shape.MapKey
	}
	c.errorf(center, "cycle shape.center %q must name a direct child other than a port", obj.Cycle.Center)
}
