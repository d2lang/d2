package d2compiler

import (
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

type shapeOptionEntry struct {
	field     *d2ir.Field
	fromClass bool
}

func (c *compiler) inClass() bool {
	return len(c.activeClassMaps) > 0
}

func (c *compiler) isImplicitField(f *d2ir.Field) bool {
	return c.inClass() || f.Implicit()
}

func (c *compiler) isImplicitPrimary(f *d2ir.Field) bool {
	return c.inClass() || f.PrimaryImplicit()
}

func (c *compiler) markImplicitScalar(s *d2graph.Scalar, implicit bool) {
	if s == nil || !implicit {
		return
	}
	if c.implicitScalars == nil {
		c.implicitScalars = make(map[*d2graph.Scalar]bool)
	}
	c.implicitScalars[s] = true
}

func (c *compiler) isImplicitScalar(s *d2graph.Scalar) bool {
	return s != nil && c.implicitScalars[s]
}

func (c *compiler) setImplicitNear(attrs *d2graph.Attributes, implicit bool) {
	if !implicit {
		delete(c.implicitNears, attrs)
		return
	}
	if c.implicitNears == nil {
		c.implicitNears = make(map[*d2graph.Attributes]bool)
	}
	c.implicitNears[attrs] = true
}

func (c *compiler) isImplicitNear(attrs *d2graph.Attributes) bool {
	return c.implicitNears[attrs]
}

func (c *compiler) setImplicitLabel(attrs *d2graph.Attributes, implicit bool) {
	if !implicit {
		delete(c.implicitLabels, attrs)
		return
	}
	if c.implicitLabels == nil {
		c.implicitLabels = make(map[*d2graph.Attributes]bool)
	}
	c.implicitLabels[attrs] = true
}

func (c *compiler) isImplicitLabel(attrs *d2graph.Attributes) bool {
	return c.implicitLabels[attrs]
}

func (c *compiler) recordExplicitLabelValue(attrs *d2graph.Attributes, val string) {
	if c.explicitLabelVals == nil {
		c.explicitLabelVals = make(map[*d2graph.Attributes]string)
	}
	c.explicitLabelVals[attrs] = val
}

func (c *compiler) setImplicitDirection(attrs *d2graph.Attributes, implicit bool) {
	if !implicit {
		delete(c.implicitDirections, attrs)
		return
	}
	if c.implicitDirections == nil {
		c.implicitDirections = make(map[*d2graph.Attributes]bool)
	}
	c.implicitDirections[attrs] = true
}

func (c *compiler) isImplicitDirection(attrs *d2graph.Attributes) bool {
	return c.implicitDirections[attrs]
}

func (c *compiler) setImplicitShape(attrs *d2graph.Attributes, implicit bool) {
	if !implicit {
		delete(c.implicitShapes, attrs)
		return
	}
	if c.implicitShapes == nil {
		c.implicitShapes = make(map[*d2graph.Attributes]bool)
	}
	c.implicitShapes[attrs] = true
}

func (c *compiler) isImplicitShape(attrs *d2graph.Attributes) bool {
	return c.implicitShapes[attrs]
}

func (c *compiler) setImplicitConstraint(attrs *d2graph.Attributes, implicit bool) {
	if !implicit {
		delete(c.implicitConstraints, attrs)
		return
	}
	if c.implicitConstraints == nil {
		c.implicitConstraints = make(map[*d2graph.Attributes]bool)
	}
	c.implicitConstraints[attrs] = true
}

func (c *compiler) isImplicitConstraint(attrs *d2graph.Attributes) bool {
	return c.implicitConstraints[attrs]
}

func shapeAcceptsOptions(shape string) bool {
	canonical := d2target.CanonicalShape(shape)
	return canonical == d2target.ShapeImage || canonical == d2target.ShapeSQLTable || len(d2target.ShapeOptions(canonical)) != 0
}

func isKnownShapeOption(name d2ast.String) bool {
	if name == nil || !name.IsUnquoted() {
		return false
	}
	switch strings.ToLower(name.ScalarString()) {
	case "src", "fit", "position", "primary-key":
		return true
	}
	return d2target.UnqualifiedShapeOptionValues(name.ScalarString()) != nil
}

func isKnownShapeOptionMap(m *d2ir.Map) bool {
	if m == nil || len(m.Edges) > 0 || len(m.Fields) == 0 {
		return false
	}
	for _, f := range m.Fields {
		if !isKnownShapeOption(f.Name) {
			return false
		}
	}
	return true
}

func isImplicitShapeOption(entry shapeOptionEntry, option *d2ir.Field) bool {
	if !isKnownShapeOption(option.Name) {
		return false
	}
	if option.Implicit() {
		return true
	}
	if entry.fromClass && (entry.field.Primary() == nil || entry.field.PrimaryImplicit()) {
		return true
	}
	return false
}

func canIgnoreImplicitShapeOptions(entry shapeOptionEntry) bool {
	shape := entry.field
	if shape == nil {
		return false
	}
	m := shape.Map()
	if m == nil || len(m.Edges) > 0 || len(m.Fields) == 0 {
		return false
	}
	if entry.fromClass {
		if shape.Primary() != nil && !shape.PrimaryImplicit() {
			return false
		}
	} else if shape.HasExplicitMapLiteral() {
		return false
	}
	for _, f := range m.Fields {
		if !isImplicitShapeOption(entry, f) {
			return false
		}
	}
	return true
}

func cannotHaveChildren(obj *d2graph.Object) bool {
	if strings.EqualFold(obj.Shape.Value, d2target.ShapeImage) && obj.OuterSequenceDiagram() == nil {
		return true
	}
	if obj.Shape.Value == d2target.ShapeSequenceDiagramCheckpoint || obj.Shape.Value == d2target.ShapePort {
		return true
	}
	if (obj.IsSequenceDiagramNote() || obj.IsSequenceDiagramEvent() || obj.IsSequenceDiagramActorRepeat()) &&
		obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
		return true
	}
	return false
}
