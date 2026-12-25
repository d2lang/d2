package d2ascii

import (
	"math"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciishapes"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

// Reflow only labels narrower than their natural size. A terminal line
// holds a different number of characters than a proportional SVG line.
// The shapes here are the renderer's private copy from expandTabs.
func (a *ASCIIartist) wrapMarkdownShapes(d *d2target.Diagram) error {
	for i := range d.Shapes {
		s := &d.Shapes[i]
		if !s.MarkdownWrapped || s.SequenceRole != "" || d.Root.SequenceRole == "container" {
			continue
		}
		visible, err := textmeasure.MarkdownText(s.Label)
		if err != nil {
			return err
		}
		pos := label.FromString(s.LabelPosition)
		if pos == label.Unset {
			s.LabelPosition = label.InsideMiddleCenter.String()
		}
		// Outside captions get their own viewport. Inside captions also
		// need to leave the terminal border clear on all four sides.
		cols := int(float64(s.LabelWidth) * a.scale / a.fw)
		height, border := s.LabelHeight, 0
		if !pos.IsOutside() {
			cols = min(cols, int(math.Round(float64(s.Width)*a.scale/a.fw))-asciishapes.MinLabelPadding)
			height, border = s.Height, 1
		}
		s.Label = wrapCaption(visible, "", max(1, cols))
		rows := strings.Count(s.Label, "\n") + 1 + border
		a.fh = min(a.fh, max(1, float64(height)*a.scale/float64(rows)))
	}
	return nil
}

// A Markdown link can have a much longer destination than its visible
// text. Use its caption and number for terminal layout, leaving the source
// and its graphical measurements intact.
func (a *ASCIIartist) markdownCaption(c *d2target.Connection) (string, error) {
	visible, err := textmeasure.MarkdownText(c.Label)
	if err != nil {
		return "", err
	}
	ordinal := c.SequenceOrdinal()
	label := d2target.SequenceCaption(ordinal, visible)
	// A narrow proportional glyph still needs one cell in a terminal.
	// Use the measured box plus one cell of slack on either side.
	cols := int(math.Ceil(float64(c.LabelWidth)*a.scale/a.fw)) + 2
	return wrapCaption(label, ordinal, min(cols, a.canvas.Width())), nil
}

func wrapCaption(label, ordinal string, cols int) string {
	var out strings.Builder
	for line := range strings.SplitSeq(label, "\n") {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		for {
			width, end, space := 0, 0, -1
			for state := -1; end < len(line); {
				g, _, cells, next := uniseg.FirstGraphemeClusterInString(line[end:], state)
				if g == " " {
					space = end
				}
				if width+cells > cols && end > 0 {
					break
				}
				end += len(g)
				width += cells
				state = next
			}
			if end == len(line) {
				out.WriteString(line)
				break
			}
			// Do not wrap immediately after the number. Split a long
			// first word at a grapheme boundary instead.
			if space > 0 && (ordinal == "" || out.Len() > 0 || space > len(ordinal)+1) {
				out.WriteString(line[:space])
				line = line[space+1:]
			} else {
				out.WriteString(line[:end])
				line = line[end:]
			}
			out.WriteByte('\n')
		}
	}
	return out.String()
}
