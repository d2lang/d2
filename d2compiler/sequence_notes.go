package d2compiler

import (
	"slices"

	"github.com/d2lang/d2/d2graph"
)

// A shared note can move between pages as actors or individual pages are
// suspended. Restoring the original page resumes normal inference.
type sequenceNoteSource struct {
	origin, page *d2graph.Object
}

func (c *compiler) inheritedSequenceNote(base *d2graph.Graph, note *d2graph.Object) sequenceNoteSource {
	if base == nil || len(c.sequenceNoteSources) == 0 {
		return sequenceNoteSource{}
	}
	old, ok := base.Root.HasChild(note.AbsIDArray())
	if !ok || !slices.Equal(old.SequenceOrder, note.SequenceOrder) {
		return sequenceNoteSource{} // A new note can reuse a removed note's ID.
	}
	source := c.sequenceNoteSources[old]
	if source.page != nil {
		current, present := note.Graph.Root.HasChild(source.origin.AbsIDArray())
		if !present || !current.IsSequenceDiagramNote() || !slices.Equal(current.SequenceOrder, source.origin.SequenceOrder) {
			return source
		}
	}
	return sequenceNoteSource{}
}

// A note can inherit many style fields. Share the scalar copy across
// all of them instead of inlining it for every individual property.
//
//go:noinline
func inheritNoteScalar(local **d2graph.Scalar, from *d2graph.Scalar) {
	if *local == nil && from != nil {
		v := *from
		*local = &v
	}
}

// Keep the surviving page's identity, references, order and local overrides.
// Copy the paint values so later theme and layout edits stay on this board.
func (c *compiler) inheritSequenceNote(dst, src *d2graph.Object) {
	if !c.hasExplicitLabel(&dst.Attributes) {
		dst.Label, dst.Language = src.Label, src.Language
	}
	if src.Link != nil || src.Tooltip != nil || src.Icon != nil {
		var noLink, noTooltip, noIcon bool
		if fields := c.sequenceNoteClears[dst]; fields != nil {
			var err error
			noLink, noTooltip, noIcon, err = fields.ClearedSequenceNoteFields(c.ctx)
			if err != nil {
				c.fatalErr = err
				return
			}
		}
		if !noLink && dst.Link == nil && src.Link != nil {
			inheritNoteScalar(&dst.Link, src.Link)
			c.markImplicitScalar(dst.Link, c.isImplicitScalar(src.Link))
			if source, ok := c.boardLinkSources[src.Link]; ok {
				c.boardLinkSources[dst.Link] = source
			}
		}
		if !noIcon && dst.Icon == nil && src.Icon != nil {
			icon := *src.Icon
			dst.Icon = &icon
			inheritNoteScalar(&dst.Attributes.IconPosition, src.Attributes.IconPosition)
			inheritNoteScalar(&dst.IconStyle.BorderRadius, src.IconStyle.BorderRadius)
		}
		if !noTooltip {
			if dst.Tooltip == nil && src.Tooltip != nil {
				inheritNoteScalar(&dst.Tooltip, src.Tooltip)
				if c.tooltipBreaks[src.Tooltip] {
					c.tooltipBreaks[dst.Tooltip] = true
				}
			}
			inheritNoteScalar(&dst.TooltipPosition, src.TooltipPosition)
		}
	}
	// A local override can combine a URL label or tooltip with a link
	// for the first time, after the normal property checks.
	if dst.Link != nil {
		c.validateLinkText(&dst.Attributes, dst.Link.MapKey)
	}
	inheritNoteScalar(&dst.WidthAttr, src.WidthAttr)
	inheritNoteScalar(&dst.HeightAttr, src.HeightAttr)
	inheritNoteScalar(&dst.Attributes.LabelPosition, src.Attributes.LabelPosition)
	inheritNoteScalar(&dst.VerticalGap, src.VerticalGap)
	inheritNoteScalar(&dst.Style.Opacity, src.Style.Opacity)
	inheritNoteScalar(&dst.Style.Stroke, src.Style.Stroke)
	inheritNoteScalar(&dst.Style.Fill, src.Style.Fill)
	inheritNoteScalar(&dst.Style.FillPattern, src.Style.FillPattern)
	inheritNoteScalar(&dst.Style.FillPatternColor, src.Style.FillPatternColor)
	inheritNoteScalar(&dst.Style.StrokeWidth, src.Style.StrokeWidth)
	inheritNoteScalar(&dst.Style.StrokeDash, src.Style.StrokeDash)
	inheritNoteScalar(&dst.Style.BorderRadius, src.Style.BorderRadius)
	inheritNoteScalar(&dst.Style.Shadow, src.Style.Shadow)
	inheritNoteScalar(&dst.Style.ThreeDee, src.Style.ThreeDee)
	inheritNoteScalar(&dst.Style.Multiple, src.Style.Multiple)
	inheritNoteScalar(&dst.Style.Font, src.Style.Font)
	inheritNoteScalar(&dst.Style.FontSize, src.Style.FontSize)
	inheritNoteScalar(&dst.Style.FontColor, src.Style.FontColor)
	inheritNoteScalar(&dst.Style.Animated, src.Style.Animated)
	inheritNoteScalar(&dst.Style.Bold, src.Style.Bold)
	inheritNoteScalar(&dst.Style.Italic, src.Style.Italic)
	inheritNoteScalar(&dst.Style.Underline, src.Style.Underline)
	inheritNoteScalar(&dst.Style.Filled, src.Style.Filled)
	inheritNoteScalar(&dst.Style.DoubleBorder, src.Style.DoubleBorder)
	inheritNoteScalar(&dst.Style.TextTransform, src.Style.TextTransform)
}
