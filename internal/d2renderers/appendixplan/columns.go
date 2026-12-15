package appendixplan

import (
	"math"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/sequencewrap"
	"github.com/d2lang/d2/lib/textmeasure"
)

const (
	FontSize   = 16
	TextOffset = d2target.AppendixIconRadius * 3
)

// Columns reserves equal margins for printed sequence footnotes. Other
// diagrams retain the historical origin and side padding.
type Columns struct {
	Inset int
	limit int
}

// ForDiagram uses the same root border and padding as the drawing. One
// extra pixel on each side keeps the marker stroke inside a zero-pad export.
func ForDiagram(d *d2target.Diagram, pad int64) Columns {
	if d.Root.SequenceRole != "container" {
		return Columns{}
	}
	border := 2 * int(math.Ceil(d.Root.StrokeWidth/2))
	if d.Root.DoubleBorder {
		border = 2*border + d2target.INNER_BORDER_OFFSET
	}
	c := Columns{Inset: max(1, int(pad)+border+1)}
	if d.SequenceWidth > 0 {
		c.limit = max(1, int(min(d.SequenceWidth, math.MaxInt))-2*c.Inset-TextOffset)
	}
	return c
}

// Measure wraps the displayed text only. Keep the authored line breaks,
// link destinations and tooltip values intact in the compiled diagram.
func (c Columns) Measure(text string, ruler *textmeasure.Ruler, primary *d2fonts.FontFamily) (string, *d2target.TextDimensions) {
	return c.measure(text, false, ruler, primary)
}

func (c Columns) MeasureHeading(heading Heading, ruler *textmeasure.Ruler, primary *d2fonts.FontFamily) (string, *d2target.TextDimensions) {
	return c.measure(heading.Text, true, ruler, primary)
}

func (c Columns) measure(text string, bold bool, ruler *textmeasure.Ruler, primary *d2fonts.FontFamily) (string, *d2target.TextDimensions) {
	measure := func(s string) *d2target.TextDimensions {
		return d2graph.GetTextDimensions(nil, ruler, &d2target.MText{Text: s, FontSize: FontSize, IsBold: bold}, primary)
	}
	dims := measure(text)
	if c.limit == 0 || dims == nil || dims.Width <= c.limit {
		return text, dims
	}
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		ends := sequencewrap.Breakpoints(line)
		lines = append(lines, sequencewrap.Split(line, ends, c.limit, func(start, end int) int {
			return measure(strings.TrimRight(line[start:end], " \t")).Width
		})...)
	}
	wrapped := strings.Join(lines, "\n")
	if wrapped == text {
		return text, dims
	}
	return wrapped, measure(wrapped)
}

// FitSequence retains the target for exports that add footnotes after
// compilation. Only count them toward the width warning when requested.
func FitSequence(d *d2target.Diagram, width, pad int64, enabled, native bool, ruler *textmeasure.Ruler) (int64, error) {
	rows := New(d.Shapes).Rows
	// Native exports also print connection metadata and Markdown link
	// titles. A link on the object itself disables links inside its label.
	type richLabel struct {
		text  *d2target.Text
		owner *d2target.Connection
	}
	var rich []richLabel
	var owners []*d2target.Connection
	collect := func(t *d2target.Text, link string, owner *d2target.Connection) {
		if t.Language == "markdown" && link == "" && strings.Contains(t.Label, "[") {
			rich = append(rich, richLabel{t, owner})
		}
	}
	for i := range d.Shapes {
		s := &d.Shapes[i]
		if s.SequenceRole == "" || s.Opacity != 0 {
			collect(&s.Text, s.Link, nil)
		}
	}
	for i := range d.Connections {
		c := &d.Connections[i]
		if c.SequenceRole != "" && c.Opacity == 0 {
			continue
		}
		collect(&c.Text, c.Link, c)
		if enabled && native && (c.Tooltip != "" || c.PrettyLink != "") {
			owners = append(owners, c)
		}
		for _, text := range []string{c.Tooltip, c.PrettyLink} {
			if text != "" {
				d.SequenceWidth = width
				if enabled && native {
					rows = append(rows, Row{Text: text})
				}
			}
		}
	}
	if len(rows) == 0 && len(rich) == 0 {
		return 0, nil
	}
	d.SequenceWidth = width
	if !enabled || len(rows) == 0 && !native {
		return 0, nil
	}
	if ruler == nil {
		var err error
		ruler, err = textmeasure.NewRuler()
		if err != nil {
			return 0, err
		}
	}
	layout := ForDiagram(d, pad)
	primary := d.ResolveFontFamily("default")
	maxWidth := 0
	measure := func(text string) {
		_, dims := layout.Measure(text, ruler, &primary)
		maxWidth = max(maxWidth, dims.Width)
	}
	for _, row := range rows {
		measure(row.Text)
	}
	if native {
		mono := d.ResolveFontFamily("mono")
		for _, label := range rich {
			t := label.text
			family := d.ResolveFontFamily(t.FontFamily)
			md, err := textmeasure.LayoutMarkdown(t.Label, ruler, &family, &mono, t.FontSize)
			if err != nil {
				return 0, err
			}
			for _, p := range md.Primitives {
				if p.LinkTitle != "" && textmeasure.SafeMarkdownLink(p.Link) != "" {
					measure(p.LinkTitle)
					if label.owner != nil {
						owners = append(owners, label.owner)
						label.owner = nil
					}
				}
			}
		}
	}
	var index MessageIndex
	for _, c := range owners {
		if heading := index.Heading(d, c); heading.Text != "" {
			_, dims := layout.MeasureHeading(heading, ruler, &primary)
			maxWidth = max(maxWidth, dims.Width)
		}
	}
	if maxWidth == 0 {
		return 0, nil
	}
	return int64(maxWidth + TextOffset + 2*layout.Inset), nil
}
