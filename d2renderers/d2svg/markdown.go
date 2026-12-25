package d2svg

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/codestyle"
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
	lastShape      markdownShapeLayout
	fontFamily     *d2fonts.FontFamily
	monoFontFamily *d2fonts.FontFamily
	inlineTheme    *d2themes.Theme
	corpus         strings.Builder
	defined        map[string]struct{}
	// tooltipArea is the diagram's viewport. Focus tooltips stay inside it
	// so they are not clipped. Nil means no limit.
	tooltipArea *tooltipArea
	// focusTips collects focus tooltips, painted after the rest of the diagram.
	focusTips []focusTip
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

// Repeated cells frequently carry the same note. Retain just the last
// shaped label so unique captions do not accumulate for the whole render.
type markdownShapeLayout struct {
	source, family string
	size, width    int
	layout         *textmeasure.MarkdownLayout
}

func (r *markdownRenderer) layoutShape(s *d2target.Shape) (*textmeasure.MarkdownLayout, error) {
	if s.MarkdownStrike != nil || !s.MarkdownWrapped {
		return r.layoutText(s.Label, s.FontFamily, s.FontSize, s.LabelWidth, s.MarkdownStrike, false)
	}
	last := &r.lastShape
	if last.layout != nil && last.source == s.Label && last.family == s.FontFamily && last.size == s.FontSize && last.width == s.LabelWidth {
		r.corpus.WriteString(last.layout.Corpus)
		return last.layout, nil
	}
	l, err := r.layoutText(s.Label, s.FontFamily, s.FontSize, s.LabelWidth, nil, false)
	if err == nil {
		*last = markdownShapeLayout{s.Label, s.FontFamily, s.FontSize, s.LabelWidth, l}
	}
	return l, err
}

func (r *markdownRenderer) layout(markdown, fontName string, fontSize int, strike *d2target.MarkdownStrikeTransition) (*textmeasure.MarkdownLayout, error) {
	return r.layoutText(markdown, fontName, fontSize, 0, strike, false)
}

func (r *markdownRenderer) layoutCallout(markdown, fontName string, fontSize int) (*textmeasure.MarkdownLayout, error) {
	return r.layoutText(markdown, fontName, fontSize, 0, nil, true)
}

func (r *markdownRenderer) layoutText(markdown, fontName string, fontSize, maxWidth int, strike *d2target.MarkdownStrikeTransition, callout bool) (*textmeasure.MarkdownLayout, error) {
	fontFamily := r.fontFamily
	if strings.EqualFold(fontName, "mono") {
		fontFamily = r.monoFontFamily
	} else if fontName != "" && !strings.EqualFold(fontName, "default") {
		if family := fontToFamily(strings.ToLower(fontName)); family != nil {
			fontFamily = family
		}
	}

	if err := r.ensureRuler(); err != nil {
		return nil, err
	}
	var layout *textmeasure.MarkdownLayout
	var err error
	if strike != nil {
		layout, err = textmeasure.LayoutMarkdownStrikeFrameWithWidth(strike.From, markdown, strike.Progress, r.ruler, fontFamily, r.monoFontFamily, fontSize, maxWidth)
	} else if callout {
		layout, err = textmeasure.LayoutMarkdownCallout(markdown, r.ruler, fontFamily, r.monoFontFamily, fontSize)
	} else {
		layout, err = textmeasure.LayoutMarkdownWithWidth(markdown, r.ruler, fontFamily, r.monoFontFamily, fontSize, maxWidth)
	}
	if err != nil {
		return nil, err
	}
	r.corpus.WriteString(layout.Corpus)
	return layout, nil
}

func (r *markdownRenderer) connectionLayout(c *d2target.Connection) (*textmeasure.MarkdownLayout, *d2target.SequenceBadge, error) {
	var layout *textmeasure.MarkdownLayout
	if c.Language == "markdown" {
		var err error
		layout, err = r.layout(c.Label, c.FontFamily, c.FontSize, c.MarkdownStrike)
		if err != nil {
			return nil, nil, err
		}
	} else {
		if err := r.ensureRuler(); err != nil {
			return nil, nil, err
		}
		layout = textmeasure.LayoutCodeBlock(c.Label, c.Language, c.LabelWidth-c.SequenceNumberWidth, c.FontSize, r.monoFontFamily, r.ruler)
		r.corpus.WriteString(layout.Corpus)
	}
	var badge *d2target.SequenceBadge
	if codestyle.IsMessageLabel(c) {
		badge = codestyle.StyleMessage(c, layout, r.monoFontFamily, r.ruler)
		r.corpus.WriteString(c.RichNumber())
	}
	return layout, badge, nil
}

func (r *markdownRenderer) ensureRuler() error {
	if r.ruler == nil && r.rulerErr == nil {
		r.ruler, r.rulerErr = textmeasure.NewRuler()
	}
	return r.rulerErr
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
	preserveTextElements := !UsesDefaultStylesheet()
	text := layout.FitSVGText(width, height, preserveTextElements)
	overflow := "hidden"
	if text != nil {
		// A viewer that substitutes its own font may paint wider glyphs.
		layout = text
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
		codestyle.MessageInk:                      r.fillPaint(color.N1),
		codestyle.MessageAccent:                   r.fillPaint(color.B1),
		codestyle.MessageBorder:                   r.strokePaint(color.N4),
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
		CompactNumbers:       !preserveTextElements,
		PreserveTextElements: preserveTextElements,
		FitText:              text != nil,
		Class:                "md md-native",
		RolePaint:            rolePaint,
		DisableLinks:         disableLinks,
		Underline:            underline,
		UnderlineProgress:    underlineProgress,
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
