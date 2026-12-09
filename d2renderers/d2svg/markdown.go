package d2svg

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/textmeasure"
)

// markdownRenderer owns the shared measurement state used while rendering a
// diagram. LayoutMarkdown returns both the dimensions used by graph layout and
// the primitives painted here, so native SVG output cannot drift onto a
// separate browser layout path.
type markdownRenderer struct {
	ruler          *textmeasure.Ruler
	rulerErr       error
	fontFamily     *d2fonts.FontFamily
	monoFontFamily *d2fonts.FontFamily
	inlineTheme    *d2themes.Theme
	corpus         strings.Builder
	defined        map[string]struct{}
}

func newMarkdownRenderer(fontFamily, monoFontFamily *d2fonts.FontFamily, inlineTheme *d2themes.Theme) *markdownRenderer {
	if fontFamily == nil || *fontFamily == "" {
		family := d2fonts.SourceSansPro
		fontFamily = &family
	}
	if monoFontFamily == nil || *monoFontFamily == "" {
		family := d2fonts.SourceCodePro
		monoFontFamily = &family
	}
	return &markdownRenderer{
		fontFamily:     fontFamily,
		monoFontFamily: monoFontFamily,
		inlineTheme:    inlineTheme,
		defined:        make(map[string]struct{}),
	}
}

func (r *markdownRenderer) layout(markdown, fontName string, fontSize int, strike *d2target.MarkdownStrikeTransition) (*textmeasure.MarkdownLayout, error) {
	fontFamily := r.fontFamily
	if strings.EqualFold(fontName, "mono") {
		fontFamily = r.monoFontFamily
	} else if fontName != "" && !strings.EqualFold(fontName, "default") {
		if family := fontToFamily(strings.ToLower(fontName)); family != nil {
			fontFamily = family
		}
	}

	return r.layoutWithFont(markdown, fontFamily, r.monoFontFamily, fontSize, strike)
}

func (r *markdownRenderer) layoutWithFont(markdown string, fontFamily, monoFontFamily *d2fonts.FontFamily, fontSize int, strike *d2target.MarkdownStrikeTransition) (*textmeasure.MarkdownLayout, error) {
	if r.ruler == nil && r.rulerErr == nil {
		r.ruler, r.rulerErr = textmeasure.NewRuler()
	}
	if r.rulerErr != nil {
		return nil, r.rulerErr
	}
	var layout *textmeasure.MarkdownLayout
	var err error
	if strike != nil {
		layout, err = textmeasure.LayoutMarkdownStrikeFrame(strike.From, markdown, strike.Progress, r.ruler, fontFamily, monoFontFamily, fontSize)
	} else {
		layout, err = textmeasure.LayoutMarkdown(markdown, r.ruler, fontFamily, monoFontFamily, fontSize)
	}
	if err != nil {
		return nil, err
	}
	r.corpus.WriteString(layout.Corpus)
	return layout, nil
}

// A viewer that substitutes its own font may paint wider glyphs. Let those
// glyphs overflow when a naturally sized label contains only text that fits.
// Keep the clip for explicitly sized viewports and structured Markdown (such as
// tables and code blocks), whose paint can intentionally exceed its bounds.
func markdownTextFitsViewport(layout *textmeasure.MarkdownLayout, width, height int) bool {
	if width <= 0 || height <= 0 || width != layout.Width || height != layout.Height || len(layout.Primitives) == 0 {
		return false
	}
	for _, p := range layout.Primitives {
		if p.Kind != textmeasure.MarkdownTextPrimitive || p.X < 0 || p.X+p.Width > float64(width) || p.Y < 0 || p.Y >= float64(height) {
			return false
		}
	}
	return true
}

func (r *markdownRenderer) render(
	layout *textmeasure.MarkdownLayout,
	x, y float64,
	width, height int,
	foreground, background string,
	disableLinks bool,
	underline bool,
	underlineProgress *float64,
) string {
	var out strings.Builder
	fitText := markdownTextFitsViewport(layout, width, height)
	overflow := "hidden"
	if fitText {
		overflow = "visible"
	}
	out.WriteString(svg.OpenElement("svg",
		svg.FloatAttr("x", x), svg.FloatAttr("y", y),
		svg.IntAttr("width", width), svg.IntAttr("height", height),
		svg.Attr("viewBox", fmt.Sprintf("0 0 %d %d", width, height)), svg.Attr("overflow", overflow),
	))

	if background != "" && background != color.None && background != "transparent" {
		backgroundEl := svgtheme.NewThemableElement("rect", r.inlineTheme)
		backgroundEl.Width = float64(width)
		backgroundEl.Height = float64(height)
		backgroundEl.Fill = background
		out.WriteString(backgroundEl.Render())
	}

	foreground = paintInBox(&out, r.defined, foreground, 0, 0, width, height)
	rolePaint := map[textmeasure.MarkdownColorRole]textmeasure.MarkdownSVGPaint{
		textmeasure.MarkdownColorForeground:       r.fillPaint(foreground),
		textmeasure.MarkdownColorForegroundStroke: r.strokePaint(foreground),
		textmeasure.MarkdownColorMuted:            r.fillPaint(color.N2),
		textmeasure.MarkdownColorMutedStroke:      r.strokePaint(color.N2),
		textmeasure.MarkdownColorAccent:           r.fillPaint(color.B2),
		textmeasure.MarkdownColorBorder:           r.fillPaint(color.B1),
		textmeasure.MarkdownColorBorderMuted:      r.fillPaint(color.B2),
		textmeasure.MarkdownColorCanvas:           r.fillPaint(color.N7),
		textmeasure.MarkdownColorCanvasSubtle:     r.fillPaint(color.N6),
		textmeasure.MarkdownColorNeutralMuted:     r.fillPaint(color.N6),
	}
	out.WriteString(layout.SVG(textmeasure.MarkdownSVGOptions{
		CompactNumbers:    UsesDefaultStylesheet(),
		FitText:           fitText,
		Class:             "md md-native",
		RolePaint:         rolePaint,
		DisableLinks:      disableLinks,
		Underline:         underline,
		UnderlineProgress: underlineProgress,
	}))
	out.WriteString(`</svg>`)
	return out.String()
}

func (r *markdownRenderer) fillPaint(value string) textmeasure.MarkdownSVGPaint {
	return r.paint(value, "fill")
}

func (r *markdownRenderer) strokePaint(value string) textmeasure.MarkdownSVGPaint {
	return r.paint(value, "stroke")
}

func (r *markdownRenderer) paint(value, property string) textmeasure.MarkdownSVGPaint {
	if value == "" {
		value = color.N1
	}
	if color.IsThemeColor(value) {
		paint := textmeasure.MarkdownSVGPaint{Class: property + "-" + value}
		if r.inlineTheme != nil {
			paint.Color = d2themes.ResolveThemeColor(*r.inlineTheme, value)
		}
		return paint
	}
	if color.IsGradient(value) {
		value = fmt.Sprintf("url('#%s')", color.UniqueGradientID(value))
	}
	return textmeasure.MarkdownSVGPaint{Color: value}
}

func (r *markdownRenderer) generatedCorpus() string {
	return r.corpus.String()
}
