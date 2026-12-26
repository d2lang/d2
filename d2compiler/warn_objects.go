package d2compiler

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

// These properties have no source key in the final graph. In particular,
// compileIcon discards image styles when an icon field has no image URL.
type objectWarningFields struct {
	radius, constraint *d2graph.Scalar
	widths, heights    *d2graph.Scalar
}

type gapSetting struct {
	name  string
	value *d2graph.Scalar
	used  bool
}

func objectGaps(obj *d2graph.Object) [3]gapSetting {
	container := obj.IsGridDiagram() || obj.IsSequenceDiagramV2()
	vertical := container
	if !vertical && obj.VerticalGap != nil && obj.SequenceTimelineOwner() != nil {
		vertical = obj.IsSequenceDiagramNote() || obj.IsSequenceDiagramEvent() ||
			obj.IsSequenceDiagramActorRepeat() || obj.IsSequenceDiagramCheckpoint() ||
			obj.IsSequenceDiagramGroup() || obj.IsSequenceDiagramBranch()
	}
	return [3]gapSetting{
		{"grid-gap", obj.GridGap, container},
		{"horizontal-gap", obj.HorizontalGap, container},
		{"vertical-gap", obj.VerticalGap, vertical},
	}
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

// Record the actual list, even when an explicit count owns the dimension.
func (c *compiler) recordGridLists(obj *d2graph.Object, widths, heights *d2ir.Field) {
	if c.objectWarningFields == nil {
		c.objectWarningFields = make(map[*d2graph.Attributes]objectWarningFields)
	}
	fields := c.objectWarningFields[&obj.Attributes]
	if widths != nil {
		fields.widths = &d2graph.Scalar{Value: widths.Primary().Value.ScalarString(), MapKey: widths.PrimarySourceKey()}
	}
	if heights != nil {
		fields.heights = &d2graph.Scalar{Value: heights.Primary().Value.ScalarString(), MapKey: heights.PrimarySourceKey()}
	}
	c.objectWarningFields[&obj.Attributes] = fields
}

// Empty cells at the end of the last line are normal. Only flag a whole
// weighted track left empty by automatic placement, never an explicit map.
func emptyWeightedTrack(obj *d2graph.Object, fields objectWarningFields) (*d2graph.Scalar, string, string) {
	if obj.GridSizing == nil || obj.GridMap != nil || fields.widths == nil && fields.heights == nil {
		return nil, "", ""
	}
	list, tracks, across := fields.heights, obj.GridSizing.Heights, obj.GridColumns
	axis, flow := "row", "column"
	if obj.GridRowsFirst != nil && !*obj.GridRowsFirst {
		list, tracks, across = fields.widths, obj.GridSizing.Widths, obj.GridRows
		axis, flow = flow, axis
	}
	if list == nil || len(tracks) < 2 || tracks[len(tracks)-1] == 0 {
		return nil, "", ""
	}
	cells := 0
	for _, child := range obj.ChildrenArray {
		if child.Port == nil && !child.IsConstantNear() {
			cells++
		}
	}
	if cells < len(tracks) {
		// Changing flow alone could not fill all these tracks.
		return nil, "", ""
	}
	line := (cells + len(tracks) - 1) / len(tracks)
	if across != nil {
		line, _ = strconv.Atoi(across.Value)
	}
	if cells <= (len(tracks)-1)*line {
		return list, axis, flow
	}
	return nil, "", ""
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
			for _, gap := range objectGaps(obj) {
				if gap.used {
					mark(gap.value)
				}
			}
			fields := c.objectWarningFields[&obj.Attributes]
			empty, _, _ := emptyWeightedTrack(obj, fields)
			for _, list := range []*d2graph.Scalar{fields.widths, fields.heights} {
				if list != empty {
					mark(list)
				}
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
	checkGrid := func(obj *d2graph.Object) {
		if list, axis, flow := emptyWeightedTrack(obj, c.objectWarningFields[&obj.Attributes]); list != nil && !c.usedSettings[list.MapKey] && c.directLiteralSetting(list) != nil {
			c.warnAt("empty-grid-track", list.MapKey.Range, fmt.Sprintf("The last weighted %s is empty. Use flow: %s to reach every %s, or place cells with a map.", axis, flow, axis))
		}
		for _, gap := range objectGaps(obj) {
			if !gap.used && c.unusedObjectSetting(gap.value) {
				c.warnAt("grid-gap-without-grid", gap.value.MapKey.Range, fmt.Sprintf(`%s has no effect here. Use %q inside "layout: grid" on this container, or remove %s.`, gap.name, strings.TrimPrefix(gap.name, "grid-"), gap.name))
			}
		}
	}
	checkGrid(g.Root)
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		checkGrid(obj)
		if len(obj.References) > 1 && obj.Shape.Value != "" && obj.SequenceTimelineOwner() != nil && (obj.IsSequenceDiagramNote() || obj.IsSequenceDiagramEvent()) {
			c.warnBranchItem(obj)
		}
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

type branchDeclaration struct {
	key            *d2ast.Key
	branch         *d2graph.Object
	shape, caption string
}

// Branches share actor children. A second full declaration updates a single
// item at its first position, just like a deliberate property override.
func (c *compiler) warnBranchItem(obj *d2graph.Object) {
	// Overlays can reorder references, and an earlier style may have
	// established the timeline position before either full declaration.
	page := obj.Shape.Value == d2target.ShapePage
	var first branchDeclaration
	for _, ref := range obj.References {
		d := c.branchDeclaration(ref, page)
		if d.branch != nil && (first.key == nil || d.key.Range.Before(first.key.Range)) {
			first = d
		}
	}
	if first.key == nil {
		return
	}
	for _, ref := range obj.References {
		d := c.branchDeclaration(ref, page)
		if d.branch == nil || d.branch == first.branch {
			continue
		}
		if page {
			c.warnAt("reused-branch-note", d.key.Range, fmt.Sprintf("Note %q was already declared in branch %q at %s. Only one note is drawn. Use a distinct note ID in each branch.", obj.AbsID(), first.branch.ID, first.key.Range))
		} else if d.caption != first.caption || d.shape != first.shape {
			c.warnAt("reused-branch-event", d.key.Range, fmt.Sprintf("Event %q was already declared in branch %q at %s. Only one event is drawn. Use a distinct event ID in each branch.", obj.AbsID(), first.branch.ID, first.key.Range))
		}
	}
}

func (c *compiler) branchDeclaration(ref d2graph.Reference, page bool) branchDeclaration {
	k := ref.MapKey
	if !c.directKey(k) || len(k.Edges) != 0 || k.Key == nil || k.Value.Map == nil || ref.KeyPathIndex != len(k.Key.Path)-1 {
		return branchDeclaration{}
	}
	// Require a caption and a shape declaration together. Editing the label,
	// shape or style on its own is a normal override.
	caption, shape := k.Primary.Unbox(), ""
	for _, n := range k.Value.Map.Nodes {
		field := n.MapKey
		if field == nil || field.Key == nil || len(field.Key.Path) != 1 {
			continue
		}
		value := field.Value.ScalarBox().Unbox()
		if value == nil {
			value = field.Primary.Unbox()
		}
		switch d2ast.Keyword(field.Key.Path[0].Unbox()) {
		case "label":
			if value != nil {
				caption = value
			}
		case "shape":
			if literalValue(value) != nil {
				shape = d2target.CanonicalShape(value.ScalarString())
			}
		case "class":
			if shape == "" && literalValue(value) != nil {
				shape = c.sequenceShape(c.getClassMap(c.boardRoot, value.ScalarString()))
			}
		}
	}
	if !page {
		caption = literalValue(caption)
	}
	if caption == nil || shape == "" || shape == d2target.ShapeSequenceDiagramActor || (shape == d2target.ShapePage) != page {
		return branchDeclaration{}
	}
	// A dotted declaration can name the branch inside the key itself.
	scope := ref.ScopeObj
	for _, id := range d2graph.Key(k.Key)[:ref.KeyPathIndex] {
		child, ok := scope.HasChild([]string{id})
		if !ok {
			break
		}
		scope = child
	}
	for scope != nil && !scope.IsSequenceDiagramBranch() {
		scope = scope.Parent
	}
	return branchDeclaration{key: k, branch: scope, shape: shape, caption: caption.ScalarString()}
}
