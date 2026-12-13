package codestyle

import (
	"math"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/textmeasure"
)

// Keep these semantic roles separate from ordinary Markdown. SVG resolves
// them through its theme classes, while raster exports use the active palette.
const (
	MessageInk    textmeasure.MarkdownColorRole = "message-ink"
	MessageAccent textmeasure.MarkdownColorRole = "message-accent"
	MessageBorder textmeasure.MarkdownColorRole = "message-border"
)

// IsMessageLabel excludes LaTeX, which has its own typesetter and positioning.
func IsMessageLabel(c *d2target.Connection) bool {
	return c.SequenceRole == "message" && c.Language != "" && c.Language != "latex"
}

// StyleMessage lays out the ordinal and code together inside the measured
// label. Source text, including an author's Markdown and indentation, remains
// untouched. Both SVG and native scene rendering consume the same runs.
func StyleMessage(c *d2target.Connection, layout *textmeasure.MarkdownLayout, mono *d2fonts.FontFamily, ruler *textmeasure.Ruler) *d2target.SequenceBadge {
	layout.FitCodeBlocks()
	in := layout.Primitives
	gap := float64(c.SequenceNumberWidth)
	custom := c.CodeFontColor || (c.Color != "" && c.Color != color.N2)
	number := textmeasure.MarkdownPrimitive{
		Kind: textmeasure.MarkdownTextPrimitive, Text: c.RichNumber(), Font: textmeasure.MarkdownFontRegular,
		FontSize: float64(c.FontSize), Y: float64(c.FontSize), FillRole: textmeasure.MarkdownColorForeground,
	}
	if strings.EqualFold(c.FontFamily, "mono") {
		number.Font = textmeasure.MarkdownFontMono
		if c.Bold {
			number.Font = textmeasure.MarkdownFontMonoBold
		} else if c.Italic {
			number.Font = textmeasure.MarkdownFontMonoItalic
		}
	} else if c.Bold {
		number.Font = textmeasure.MarkdownFontBold
	} else if c.Italic {
		number.Font = textmeasure.MarkdownFontItalic
	}

	// A single title followed by a block reads as one centered caption. Keep
	// lists, multi-line prose and other complex Markdown in their normal flow.
	center := len(in) > 1 && in[0].Kind == textmeasure.MarkdownTextPrimitive &&
		in[1].Kind == textmeasure.MarkdownRectPrimitive && in[1].CodeLanguage != "" && in[1].X == 0
	firstBlock := len(in) > 0 && in[0].CodeLanguage != "" && in[0].X == 0
	if center {
		title := &in[0]
		number.X = math.Max(0, (float64(layout.Width)-title.Width)/2)
		title.X = number.X
		// Share the existing paragraph gap between the header and the panel.
		title.Y += textmeasure.MarginBottom_p / 2
		number.Y = title.Y
		if !custom && title.FillRole == textmeasure.MarkdownColorForeground {
			title.FillRole = MessageInk
		}
	} else if firstBlock {
		number.X = textmeasure.Padding_pre
		if len(in) > 1 && in[1].Kind == textmeasure.MarkdownTextPrimitive && in[1].CodeLanguage != "" {
			number.Y = in[1].Y
		}
	} else {
		for _, p := range in {
			if p.Kind == textmeasure.MarkdownTextPrimitive {
				number.Y = p.Y
				break
			}
		}
	}
	if (center || firstBlock) && !custom {
		number.FillRole = MessageAccent
	}
	out := make([]textmeasure.MarkdownPrimitive, 0, len(in)+1)
	if number.Text != "" && !firstBlock {
		out = append(out, number)
	}
	for i := 0; i < len(in); {
		p := in[i]
		if p.CodeLanguage == "" || p.Kind != textmeasure.MarkdownRectPrimitive {
			p.X += gap
			p.X2 += gap
			out = append(out, p)
			i++
			continue
		}
		// Top-level panels span the number's column. Nested panels keep
		// their indentation relative to list markers and quote rules.
		indent := gap
		if p.X == 0 {
			p.Width += gap
			if i != 0 {
				indent /= 2
			}
		} else {
			p.X += gap
		}
		if c.BorderRadius == 0 {
			p.Radius = 0
		}
		if c.Fill != "" {
			// The author supplied a background for the label as a whole.
			p.FillRole = textmeasure.MarkdownColorNone
		} else {
			p.X += .5
			p.Y += .5
			p.Width = max(0, p.Width-1)
			p.Height = max(0, p.Height-1)
			p.StrokeWidth = 1
			p.StrokeRole = MessageBorder
		}
		out = append(out, p)
		if firstBlock && i == 0 && number.Text != "" {
			out = append(out, number)
		}
		i++
		start := i
		for i < len(in) && in[i].Kind == textmeasure.MarkdownTextPrimitive && in[i].CodeLanguage != "" {
			in[i].X += indent
			i++
		}
		lines := in[start:i]
		if !custom {
			lines = highlight(lines, p.CodeLanguage, mono, ruler)
		}
		out = append(out, lines...)
	}
	layout.Primitives = out
	layout.Width += c.SequenceNumberWidth
	badge := c.SequenceBadge()
	if badge != nil {
		badge.Align(number.X, number.Y, c.LabelHeight)
		if firstBlock && c.SequenceNumberStyle == d2target.SequenceNumberTinted && c.Fill == "" {
			// B5 nearly disappears on a code panel's N6 background.
			badge.Fill = color.B4
		}
	}
	return badge
}

// Highlight complete blocks so strings and comments can span lines. A lexer
// may normalize or reject its input. In either case the measured source wins.
func highlight(lines []textmeasure.MarkdownPrimitive, language string, mono *d2fonts.FontFamily, ruler *textmeasure.Ruler) []textmeasure.MarkdownPrimitive {
	if len(lines) == 0 {
		return lines
	}
	var source strings.Builder
	for i := range lines {
		if i != 0 {
			source.WriteByte('\n')
		}
		source.WriteString(lines[i].Text)
		lines[i].FillRole = MessageInk
	}
	tokens := codeLines(language, source.String())
	out := make([]textmeasure.MarkdownPrimitive, 0, len(lines))
	if len(tokens) != len(lines) {
		return lines
	}
	for i, line := range lines {
		rest := line.Text
		font := mono.Font(max(1, int(math.Round(line.FontSize))), d2fonts.FONT_STYLE_REGULAR)
		for _, t := range tokens[i] {
			v := strings.TrimSuffix(t.Value, "\n")
			if v == "" {
				continue
			}
			if !strings.HasPrefix(rest, v) {
				return lines
			}
			rest = rest[len(v):]
			p := line
			p.Text = v
			if t.Type.Category() == chroma.Keyword || t.Type.Category() == chroma.Literal ||
				t.Type == chroma.NameTag || t.Type == chroma.NameAttribute || t.Type == chroma.NameFunction || t.Type == chroma.NameProperty {
				p.FillRole = MessageAccent
			}
			// The advance includes spaces on either side of the token.
			advance, ok := ruler.MarkdownAdvance(font, v)
			if !ok {
				return lines
			}
			p.Width = advance * line.FontSize / float64(font.Size)
			out = append(out, p)
			line.X += p.Width
		}
		if rest != "" {
			return lines
		}
	}
	return out
}

// Syntax colors are optional. Preserve unhighlighted text for unknown
// languages, lexer failures and large generated payloads.
func codeLines(language, source string) (lines [][]chroma.Token) {
	const limit = 100_000
	if language == "text" || len(source) > limit {
		return nil
	}
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	lexer := lexers.Get(language)
	if lexer == nil {
		return nil
	}
	it, err := lexer.Tokenise(nil, source)
	if err != nil {
		return nil
	}
	var tokens []chroma.Token
	for t := it(); t != chroma.EOF; t = it() {
		if len(tokens) >= limit {
			return nil
		}
		tokens = append(tokens, t)
	}
	return chroma.SplitTokensIntoLines(tokens)
}
