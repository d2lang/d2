package d2graph

import (
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
)

// MText returns the note as measurable Markdown at the given size.
func (a *Annotation) MText(fontSize int) *d2target.MText {
	return &d2target.MText{
		Text:     a.Markdown(),
		FontSize: fontSize,
		Language: "markdown",
		Shape:    d2target.ShapeText,
	}
}

// setAnnotationDimensions measures every note and caption on the board.
// Annotations take no part in layout, so a note that is not pre-measured when
// no ruler is available is estimated rather than failing the diagram.
func (g *Graph) setAnnotationDimensions(mtexts []*d2target.MText, ruler *textmeasure.Ruler, fontFamily, monoFontFamily *d2fonts.FontFamily) error {
	measure := func(a *Annotation, fontSize int) error {
		if a == nil || a.Markdown() == "" {
			return nil
		}
		dims := findMeasured(mtexts, a.MText(fontSize))
		if dims == nil && ruler != nil {
			layout, err := textmeasure.LayoutMarkdownCallout(a.Markdown(), ruler, fontFamily, monoFontFamily, fontSize)
			if err != nil {
				return err
			}
			dims = d2target.NewTextDimensions(layout.Width, layout.Height)
		}
		if dims == nil {
			lines, longest := 1, 0
			run := 0
			for _, r := range a.Markdown() {
				if r == '\n' {
					lines++
					run = 0
					continue
				}
				run++
				longest = max(longest, run)
			}
			dims = d2target.NewTextDimensions(longest*fontSize/2, lines*fontSize*3/2)
		}
		a.LabelDimensions = *dims
		return nil
	}
	if err := measure(g.Root.Annotation, d2target.CaptionFontSize); err != nil {
		return err
	}
	for _, obj := range g.Objects {
		if err := measure(obj.Annotation, d2target.AnnotationFontSize); err != nil {
			return err
		}
	}
	for _, edge := range g.Edges {
		if err := measure(edge.Annotation, d2target.AnnotationFontSize); err != nil {
			return err
		}
	}
	return nil
}
