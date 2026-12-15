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

// Keep the surviving page's identity, references, order and local overrides.
// Copy the paint values so later theme and layout edits stay on this board.
func (c *compiler) inheritSequenceNote(dst, src *d2graph.Object) {
	if !c.hasExplicitLabel(&dst.Attributes) {
		dst.Label, dst.Language = src.Label, src.Language
	}
	inherit := func(local **d2graph.Scalar, from *d2graph.Scalar) {
		if *local == nil && from != nil {
			v := *from
			*local = &v
		}
	}
	if src.Link != nil || src.Tooltip != nil {
		var noLink, noTooltip bool
		if fields := c.sequenceNoteClears[dst]; fields != nil {
			var err error
			noLink, noTooltip, err = fields.ClearedSequenceInteractions(c.ctx)
			if err != nil {
				c.fatalErr = err
				return
			}
		}
		if !noLink && dst.Link == nil && src.Link != nil {
			inherit(&dst.Link, src.Link)
			c.markImplicitScalar(dst.Link, c.isImplicitScalar(src.Link))
			if source, ok := c.boardLinkSources[src.Link]; ok {
				c.boardLinkSources[dst.Link] = source
			}
		}
		if !noTooltip {
			inherit(&dst.Tooltip, src.Tooltip)
			inherit(&dst.TooltipPosition, src.TooltipPosition)
		}
	}
	// A local override can combine a URL label or tooltip with a link
	// for the first time, after the normal property checks.
	if dst.Link != nil {
		c.validateLinkText(&dst.Attributes, dst.Link.MapKey)
	}
	inherit(&dst.WidthAttr, src.WidthAttr)
	inherit(&dst.HeightAttr, src.HeightAttr)
	inherit(&dst.Attributes.LabelPosition, src.Attributes.LabelPosition)
	inherit(&dst.VerticalGap, src.VerticalGap)
	inherit(&dst.Style.Opacity, src.Style.Opacity)
	inherit(&dst.Style.Stroke, src.Style.Stroke)
	inherit(&dst.Style.Fill, src.Style.Fill)
	inherit(&dst.Style.FillPattern, src.Style.FillPattern)
	inherit(&dst.Style.FillPatternColor, src.Style.FillPatternColor)
	inherit(&dst.Style.StrokeWidth, src.Style.StrokeWidth)
	inherit(&dst.Style.StrokeDash, src.Style.StrokeDash)
	inherit(&dst.Style.BorderRadius, src.Style.BorderRadius)
	inherit(&dst.Style.Shadow, src.Style.Shadow)
	inherit(&dst.Style.ThreeDee, src.Style.ThreeDee)
	inherit(&dst.Style.Multiple, src.Style.Multiple)
	inherit(&dst.Style.Font, src.Style.Font)
	inherit(&dst.Style.FontSize, src.Style.FontSize)
	inherit(&dst.Style.FontColor, src.Style.FontColor)
	inherit(&dst.Style.Animated, src.Style.Animated)
	inherit(&dst.Style.Bold, src.Style.Bold)
	inherit(&dst.Style.Italic, src.Style.Italic)
	inherit(&dst.Style.Underline, src.Style.Underline)
	inherit(&dst.Style.Filled, src.Style.Filled)
	inherit(&dst.Style.DoubleBorder, src.Style.DoubleBorder)
	inherit(&dst.Style.TextTransform, src.Style.TextTransform)
}
