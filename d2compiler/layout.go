package d2compiler

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2syntax"
	"github.com/d2lang/util-go/go2"
)

// Resolve the mode before checking options. As with shape, classes may
// contribute a mode and local declarations may supply just its options.
func (c *compiler) resolveLayout(obj *d2graph.Object, entries []shapeOptionEntry) []shapeOptionEntry {
	var mode string
	var layout *d2graph.Scalar
	var implicit bool
	start := 0
	for i, entry := range entries {
		f := entry.field
		if f.Composite != nil && f.Map() == nil {
			c.errorf(fieldErrorNode(f), "layout expects a mode and optional settings")
			return nil
		}
		if f.Primary() == nil {
			if f.Map() == nil {
				c.errorf(fieldErrorNode(f), `layout is reserved. Quote "layout" to use it as an object name`)
				return nil
			}
			continue
		}
		value := strings.ToLower(f.Primary().Value.ScalarString())
		if !slices.Contains(d2target.Layouts, value) {
			c.errorf(f.Primary().Value, `unknown layout %q (expected auto, hierarchical, orthogonal, grid, cycle or sequence). Quote "layout" to use it as an object name`, value)
			return nil
		}
		if mode != "" && mode != value {
			// A change of mode discards the old mode's settings, including
			// local options written before this assignment.
			if filtered := f.ShapeOptionsAfterPrimary(); filtered != nil {
				entries[i].field = filtered
				start = i
			} else {
				start = i + 1
			}
		}
		mode = value
		layout = &d2graph.Scalar{Value: mode, MapKey: f.PrimarySourceKey()}
		implicit = entry.fromClass || f.PrimaryImplicit()
		c.gridDefaults[layout] = gridSource(entry.fromClass, f.Primary().FromGlob())
	}
	if mode == "" {
		// Keys such as grid-rows, compiled later, tell whether these matter.
		return entries
	}
	sequence := obj.OuterSequenceDiagram()
	inSequence := sequence != nil
	if mode == d2target.LayoutGrid && sequence.IsSequenceDiagramV2() && obj.SequenceTimelineOwner() == nil {
		inSequence = false
	}
	if inSequence || cannotHaveChildren(obj) ||
		obj.Shape.Value == d2target.ShapeSQLTable || obj.Shape.Value == d2target.ShapeClass {
		if !implicit && mode != d2target.LayoutAuto {
			if inSequence {
				c.errorf(layout.MapKey, "layout cannot be set inside a sequence diagram")
			} else {
				c.errorf(layout.MapKey, "layout cannot be set on shape %q", obj.Shape.Value)
			}
		}
		return nil
	}
	if obj.Shape.Value == d2target.ShapeSequenceDiagram || obj.Shape.Value == d2target.ShapeSequenceDiagramV2 {
		c.errorf(layout.MapKey, "layout cannot be set alongside shape %q. Use layout: sequence on its own", obj.Shape.Value)
		return nil
	}
	obj.Layout = layout
	return entries[start:]
}

// isLayoutOption reports whether f names an option of any layout mode.
func isLayoutOption(f *d2ir.Field) bool {
	for _, mode := range d2target.Layouts {
		if d2target.FindLayoutOption(mode, f.Name.ScalarString()) != nil {
			return true
		}
	}
	return false
}

// checkLayoutOptions reports options for a container without a mode. A class or
// glob can set one on every container. It is ignored where it has no effect,
// just as with another mode, but not where an older key or shape selects its mode.
func (c *compiler) checkLayoutOptions(obj *d2graph.Object, entries []shapeOptionEntry) {
	var mode string
	switch {
	case obj.IsGridDiagram():
		mode = d2target.LayoutGrid
	case obj.IsSequenceDiagram():
		mode = d2target.LayoutSequence
	case obj.IsHierarchical():
		mode = d2target.LayoutHierarchical
	}
	var options, ignored int
	for _, entry := range entries {
		fields := entry.field.Map().Fields
		options += len(fields)
		for _, f := range fields {
			// Cells of a map are children, which need their grid.
			if name := f.Name.ScalarString(); (entry.fromClass || f.Primary().FromGlob()) && isLayoutOption(f) &&
				!strings.EqualFold(name, "map") && d2target.FindLayoutOption(mode, name) == nil {
				ignored++
			}
		}
	}
	if options == 0 || options != ignored {
		c.errorf(fieldErrorNode(entries[0].field), "specify a layout mode before using layout options (auto, hierarchical, orthogonal, grid, cycle or sequence)")
	}
}

func (c *compiler) compileLayoutOptions(obj *d2graph.Object, entries []shapeOptionEntry) {
	mode := obj.Layout.Value
	if obj.Shape.Value == d2target.ShapeHierarchy && mode != d2target.LayoutHierarchical ||
		mode != d2target.LayoutGrid && (obj.GridMap != nil || c.conflictsWithCounts(obj, c.gridDefaults[obj.Layout])) {
		c.errorf(obj.Layout.MapKey, "layout %q conflicts with an existing grid or hierarchy declaration", mode)
		return
	}
	if mode != d2target.LayoutGrid {
		// A class or glob may have declared a grid with flat keys.
		obj.GridRows, obj.GridColumns, obj.GridRowsFirst = nil, nil, nil
	}

	var cellMap, flow, widths, heights, padding *d2ir.Field
	var flowSource gridPriority
	for _, entry := range entries {
		m := entry.field.Map()
		if m == nil {
			continue
		}
		if len(m.Edges) > 0 {
			c.errorf(m.Edges[0].LastRef().AST(), "layout options cannot contain connections")
			continue
		}
		if m.HasClearedField("orthogonal") {
			obj.Hierarchy = nil
		}
		if mode == d2target.LayoutSequence {
			if m.HasClearedField("numbered") {
				obj.Sequence.Numbered = true
				obj.Sequence.NumberStyle = d2target.SequenceNumberPaired
			}
			if m.HasClearedField("mirrored") {
				obj.Sequence.Mirrored = false
			}
		}
		if mode == d2target.LayoutCycle {
			if m.HasClearedField("center") {
				obj.Cycle.Center = ""
			}
			if m.HasClearedField("start") {
				obj.Cycle.Start = ""
			}
		}
		if mode == d2target.LayoutGrid {
			if m.HasClearedField("flow") {
				flow = nil
			}
			if m.HasClearedField("widths") {
				widths = nil
			}
			if m.HasClearedField("heights") {
				heights = nil
			}
			if m.HasClearedField("padding") {
				padding = nil
			}
		}
		for _, option := range d2target.LayoutOptions(mode) {
			if obj.GridMap != nil && (option.Name == "rows" || option.Name == "columns") {
				continue
			}
			if dst := gridSetting(&obj.Attributes, option.Name); dst != nil && *dst != nil && m.HasClearedField(option.Name) &&
				gridSource(entry.fromClass, m.ClearedFieldFromGlob(option.Name)) <= c.gridDefaults[*dst] {
				*dst = nil
			}
		}
		for _, f := range m.Fields {
			if c.stopped() {
				return
			}
			name := f.Name.ScalarString()
			spec := d2target.FindLayoutOption(mode, name)
			if spec == nil {
				if (entry.fromClass && entry.field.Primary() == nil || f.Implicit()) && isLayoutOption(f) {
					continue
				}
				c.errorf(f.LastRef().AST(), "unknown %s layout option %q", mode, name)
				continue
			}
			if spec.Name == "map" {
				cellMap = f
				continue
			}
			if obj.GridMap != nil && (spec.Name == "rows" || spec.Name == "columns") {
				if gridSource(entry.fromClass, f.Primary().FromGlob()) > c.gridDefaults[obj.GridRows] {
					continue
				}
				c.errorf(fieldErrorNode(f), mixedGridPlacement)
				continue
			}
			if spec.Name == "center" {
				if f.Primary() == nil || f.Composite != nil || f.Primary().Value.ScalarString() == "" {
					c.errorf(fieldErrorNode(f), "cycle layout.center must name a direct child")
				} else {
					// Child IDs retain their spelling, including quoted dots.
					obj.Cycle.Center = f.Primary().Value.ScalarString()
				}
				continue
			}
			if f.Primary() == nil || f.Composite != nil {
				c.errorf(fieldErrorNode(f), "layout.%s expects a single value", spec.Name)
				continue
			}
			value := strings.ToLower(f.Primary().Value.ScalarString())
			if allowed := spec.Values.Allowed; len(allowed) > 0 && !slices.Contains(allowed, value) {
				c.errorf(f.Primary().Value, "layout.%s must be %s", spec.Name, strings.Join(allowed, " or "))
				continue
			}
			switch spec.Name {
			case "start":
				obj.Cycle.Start = value
			case "numbered":
				setSequenceNumbering(obj, value)
			case "mirrored":
				obj.Sequence.Mirrored = value == "true"
			case "flow":
				flow = f
				flowSource = gridSource(entry.fromClass, f.Primary().FromGlob())
			case "widths":
				widths = f
			case "heights":
				heights = f
			case "padding":
				padding = f
			case "orthogonal":
				obj.Hierarchy = &d2graph.HierarchyOptions{Orthogonal: value == "true"}
			default:
				c.compileGridAttribute(&obj.Attributes, f, spec.Name, entry.fromClass)
			}
		}
	}
	if mode != d2target.LayoutGrid {
		return
	}
	if cellMap != nil {
		if obj.GridMap != nil || c.conflictsWithCounts(obj, gridSource(false, cellMap.Primary().FromGlob())) {
			c.errorf(fieldErrorNode(cellMap), "layout.map cannot be combined with another map, rows or columns")
			return
		}
		c.compileGridMap(obj, cellMap)
	}
	if obj.GridMap != nil && flow != nil && flowSource > c.gridDefaults[obj.GridRows] {
		flow = nil
	}
	if obj.GridMap != nil && flow != nil {
		c.errorf(fieldErrorNode(flow), "layout.flow cannot be combined with a grid map. The map determines placement.")
		return
	}
	obj.GridRowsFirst = go2.Pointer(flow == nil || strings.EqualFold(flow.Primary().Value.ScalarString(), "row"))
	c.compileGridSizing(obj, widths, heights, padding)
}

// Check the flat keys after resolving classes and the layout mode, but before
// layout options write to the same fields. Sequences also use the gap keys.
func (c *compiler) checkLegacyGrid(obj *d2graph.Object) {
	if !obj.IsGridDiagram() && obj.GridRows == nil && obj.GridColumns == nil {
		return
	}
	for _, setting := range []*d2graph.Scalar{obj.GridRows, obj.GridColumns, obj.GridGap, obj.HorizontalGap, obj.VerticalGap} {
		if setting == nil || setting.MapKey == nil {
			continue
		}
		k := setting.MapKey
		path := k.Key
		if k.HasKeyArray() {
			path = k.EdgeKey
		}
		if path == nil || len(path.Path) == 0 {
			continue
		}
		key := path.Last().Unbox()
		name := d2ast.Keyword(key)
		switch name {
		case "grid-rows", "grid-columns", "grid-map", "grid-gap", "horizontal-gap", "vertical-gap":
		default:
			continue
		}
		c.rejectGridKey(key, obj.Layout == nil && (obj.GridRows == nil || obj.GridRowsFirst != nil && !*obj.GridRowsFirst))
	}
}

func (c *compiler) rejectGridKey(key d2ast.String, columnsFirst bool) {
	name := d2ast.Keyword(key)
	msg := fmt.Sprintf(`D2 1.0 removed %q. Use %q inside "layout: grid" instead.`, key.ScalarString(), strings.TrimPrefix(name, "grid-"))
	if name == "grid-columns" && columnsFirst {
		msg += ` If columns came first or were the only dimension, start with "flow: column" and check cell order.`
	}
	c.errorCount++
	d2syntax.Reject(c.err, key, "removed-grid-key", msg)
}

func gridSetting(attrs *d2graph.Attributes, name string) **d2graph.Scalar {
	switch name {
	case "rows", "grid-rows":
		return &attrs.GridRows
	case "columns", "grid-columns":
		return &attrs.GridColumns
	case "gap", "grid-gap":
		return &attrs.GridGap
	case "horizontal-gap":
		return &attrs.HorizontalGap
	case "vertical-gap":
		return &attrs.VerticalGap
	}
	return nil
}

// Flat keys and layout options are compiled in separate passes. Preserve
// D2's normal precedence across spellings, e.g. grid-columns vs layout.columns.
// The zero value lets us track only defaults, never ordinary explicit keys.
type gridPriority uint8

const (
	gridExplicit gridPriority = iota
	gridClass
	gridGlob
)

func gridSource(fromClass, fromGlob bool) gridPriority {
	if fromClass {
		return gridClass
	}
	if fromGlob {
		return gridGlob
	}
	return gridExplicit
}

func (c *compiler) compileGridAttribute(attrs *d2graph.Attributes, f *d2ir.Field, name string, fromClass bool) {
	dst := gridSetting(attrs, name)
	priority := gridSource(fromClass, f.Primary().FromGlob())
	if *dst != nil && priority > c.gridDefaults[*dst] {
		return
	}
	scalar := f.Primary().Value
	value := scalar.ScalarString()
	v, err := strconv.Atoi(value)
	if err != nil {
		c.errorf(scalar, "non-integer %s %#v: %s", name, value, err)
		return
	}
	switch dst {
	case &attrs.GridRows, &attrs.GridColumns:
		if v <= 0 {
			c.errorf(scalar, "%s must be a positive integer: %#v", name, value)
			return
		}
		if v > d2graph.MaxGridDimension {
			c.errorf(scalar, "%s %d exceeds the maximum of %d", name, v, d2graph.MaxGridDimension)
			return
		}
		if *dst == nil && (attrs.GridRows != nil || attrs.GridColumns != nil) {
			attrs.GridRowsFirst = go2.Pointer(attrs.GridRows != nil)
		}
	default:
		if v < 0 {
			c.errorf(scalar, "%s must be a non-negative integer: %#v", name, value)
			return
		}
	}
	*dst = &d2graph.Scalar{Value: value, MapKey: f.PrimarySourceKey()}
	c.gridDefaults[*dst] = priority
}
