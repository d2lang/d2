package d2compiler

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
)

// These two properties have no source key in the final graph. In particular,
// compileIcon discards image styles when an icon field has no image URL.
type objectWarningFields struct {
	radius, constraint *d2graph.Scalar
}

func (c *compiler) recordObjectWarningFields(obj *d2graph.Object, m *d2ir.Map) {
	fieldScalar := func(f *d2ir.Field) *d2graph.Scalar {
		if f == nil || f.Primary() == nil {
			return nil
		}
		return &d2graph.Scalar{Value: f.Primary().Value.ScalarString(), MapKey: f.LastPrimaryKey()}
	}
	fields := objectWarningFields{
		radius:     fieldScalar(m.GetField(d2ast.FlatUnquotedString("icon"), d2ast.FlatUnquotedString("style"), d2ast.FlatUnquotedString("border-radius"))),
		constraint: fieldScalar(m.GetField(d2ast.FlatUnquotedString("elk-layer-constraint"))),
	}
	if fields.radius == nil && fields.constraint == nil {
		return
	}
	if c.objectWarningFields == nil {
		c.objectWarningFields = make(map[*d2graph.Attributes]objectWarningFields)
	}
	c.objectWarningFields[&obj.Attributes] = fields
}

// A step or scenario may use a setting that had no effect on its base board.
// Track the source key so unrelated settings on the same ID stay independent.
func (c *compiler) indexUsedSettings() {
	if len(c.warningBoards) < 2 {
		return
	}
	c.usedSettings = make(map[*d2ast.Key]bool)
	mark := func(settings ...*d2graph.Scalar) {
		for _, s := range settings {
			if s != nil && s.MapKey != nil {
				c.usedSettings[s.MapKey] = true
			}
		}
	}
	for g := range c.warningBoards {
		visit := func(obj *d2graph.Object) {
			if obj.IsGridDiagram() {
				mark(obj.GridGap, obj.HorizontalGap, obj.VerticalGap)
			}
			if obj.Icon != nil {
				mark(obj.Attributes.IconPosition, c.objectWarningFields[&obj.Attributes].radius)
			}
			if obj.TooltipPosition != nil {
				mark(obj.Tooltip)
			}
			if hasTooltipContent(obj) {
				mark(obj.TooltipPosition)
			}
		}
		visit(g.Root)
		for _, obj := range g.Objects {
			if c.stopped() {
				return
			}
			visit(obj)
		}
		for _, edge := range g.Edges {
			if c.stopped() {
				return
			}
			if edge.Label.Value != "" && (edge.Language != "" || edge.Link == nil || edge.Link.Value == "") {
				mark(edge.Style.FontColor)
			}
		}
	}
}

func hasTooltipContent(obj *d2graph.Object) bool {
	return (obj.Tooltip != nil && obj.Tooltip.Value != "") || (obj.Link != nil && obj.Link.Value != "")
}

func (c *compiler) unusedObjectSetting(s *d2graph.Scalar) bool {
	return s != nil && !c.usedSettings[s.MapKey] && c.directKey(s.MapKey)
}

func (c *compiler) warnObjectSettings(g *d2graph.Graph, _ *d2ir.Map) {
	checkGaps := func(obj *d2graph.Object) {
		if obj.IsGridDiagram() {
			return
		}
		for _, gap := range []struct {
			name string
			s    *d2graph.Scalar
		}{
			{"grid-gap", obj.GridGap},
			{"horizontal-gap", obj.HorizontalGap},
			{"vertical-gap", obj.VerticalGap},
		} {
			if c.unusedObjectSetting(gap.s) {
				c.warnAt("grid-gap-without-grid", gap.s.MapKey.Range, fmt.Sprintf("%s has no effect here. Set grid-columns or grid-rows on this container, or remove %s.", gap.name, gap.name))
			}
		}
	}
	checkGaps(g.Root)
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		checkGaps(obj)
		fields := c.objectWarningFields[&obj.Attributes]
		if strings.EqualFold(c.warningLayout, "dagre") && (obj.ELKLayerConstraint == "FIRST" || obj.ELKLayerConstraint == "LAST") && c.directLiteralSetting(fields.constraint) != nil {
			c.warnAt("elk-constraint-with-dagre", fields.constraint.MapKey.Range, fmt.Sprintf("Dagre ignores elk-layer-constraint on %q. Select the ELK layout engine to use the constraint, or remove it.", obj.AbsID()))
		}
		if obj.Icon == nil {
			if near := obj.Attributes.IconPosition; c.unusedObjectSetting(near) {
				c.warnAt("icon-option-without-icon", near.MapKey.Range, fmt.Sprintf("%q has no icon to position. Supply an icon or remove icon.near.", obj.AbsID()))
			}
			if c.unusedObjectSetting(fields.radius) {
				if v, _ := strconv.Atoi(fields.radius.Value); v > 0 {
					c.warnAt("icon-option-without-icon", fields.radius.MapKey.Range, fmt.Sprintf("%q has no icon to round. Supply an icon or remove icon.style.border-radius.", obj.AbsID()))
				}
			}
		}
		if near := obj.TooltipPosition; c.unusedObjectSetting(near) && !hasTooltipContent(obj) {
			c.warnAt("tooltip-position-without-text", near.MapKey.Range, fmt.Sprintf("%q has no tooltip text to position. Add a tooltip or remove tooltip.near.", obj.AbsID()))
		}
	}
}
