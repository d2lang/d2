package d2ascii

import (
	"math"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
)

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
	cols = min(cols, a.canvas.Width())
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
	return out.String(), nil
}
