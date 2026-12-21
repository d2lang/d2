// Package appendix adds numbered footnotes to D2 SVGs and animation frames.
package appendix

import (
	"fmt"
	"image"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/appendixplan"
	"github.com/d2lang/d2/internal/d2renderers/svgassets"
	"github.com/d2lang/d2/internal/d2renderers/svgframe"
	"github.com/d2lang/d2/internal/d2renderers/svgstyle"
	svglib "github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

//        ┌──────────────┐
//        │              │
//        │   DIAGRAM    │
//        │              │
// PAD_   │              │
// SIDES  │              │
//    │   │              │
//    │   └──────────────┘
//    ▼                   ◄──────  PAD_TOP
//
//    ─────────────────────────
//
//
//         1. asdfasdf
//
//                        ◄──── SPACER
//         2. qwerqwer
//
//

const (
	PAD_TOP   = 50
	PAD_SIDES = 40
	SPACER    = 20

	FONT_SIZE   = appendixplan.FontSize
	ICON_RADIUS = d2target.AppendixIconRadius
)

var viewboxRegex = regexp.MustCompile(`viewBox=\"([0-9\- ]+)\"`)
var widthRegex = regexp.MustCompile(` width="[.0-9]+"`)
var heightRegex = regexp.MustCompile(` height="[.0-9]+"`)
var svgRegex = regexp.MustCompile(`<svg(.*?)>`)

func FindViewboxSlice(svg []byte) []string {
	viewboxMatches := viewboxRegex.FindAllStringSubmatch(string(svg), 2)
	viewboxMatch := viewboxMatches[1]
	viewboxRaw := viewboxMatch[1]
	return strings.Split(viewboxRaw, " ")
}

// Append adds footnotes to the SVG, returning nil if rendering fails.
func Append(diagram *d2target.Diagram, renderOpts *d2svg.RenderOpts, ruler *textmeasure.Ruler, in []byte) []byte {
	out, _ := AppendWithError(diagram, renderOpts, ruler, in)
	return out
}

// AppendRendered adds an appendix to output from d2svg.Render. Its scoped
// stylesheet already selects any faces embedded by the diagram, including
// for the new footnotes and numbered markers.
func AppendRendered(diagram *d2target.Diagram, renderOpts *d2svg.RenderOpts, ruler *textmeasure.Ruler, in []byte) ([]byte, error) {
	return appendWithError(diagram, renderOpts, ruler, in, true)
}

// AppendWithError adds footnotes and reports errors such as an appendix
// exceeding the scaled SVG dimension range.
func AppendWithError(diagram *d2target.Diagram, renderOpts *d2svg.RenderOpts, ruler *textmeasure.Ruler, in []byte) ([]byte, error) {
	return appendWithError(diagram, renderOpts, ruler, in, false)
}

func appendWithError(diagram *d2target.Diagram, renderOpts *d2svg.RenderOpts, ruler *textmeasure.Ruler, in []byte, rendered bool) ([]byte, error) {
	svg := string(in)
	tl, br := diagram.BoundingBox()
	isFrame := strings.HasPrefix(svg, "<g ")
	var frame svgframe.Frame
	if isFrame {
		var ok bool
		frame, ok = svgframe.Read(in)
		if !ok {
			return in, nil
		}
		// Keep the separator below rendered content, including a tall legend.
		br.Y = max(br.Y, frame.ViewBox.Max.Y-PAD_TOP)
	}

	pad := int64(d2svg.DEFAULT_PADDING)
	if renderOpts != nil && renderOpts.Pad != nil {
		pad = *renderOpts.Pad
	} else if diagram.Config != nil && diagram.Config.Pad != nil {
		pad = *diagram.Config.Pad
	}
	columns := appendixplan.ForDiagram(diagram, pad)
	// Sequence rows start inside the same margin as the drawing. Retain
	// the historical world origin for other diagrams unless an independent
	// board is pinned wholly outside that column.
	rowX, sides := 0, PAD_SIDES
	if columns.Inset > 0 {
		rowX, sides = tl.X+1, 0
	} else if isFrame && (frame.ViewBox.Min.X > 0 || frame.ViewBox.Max.X < 0) {
		rowX = tl.X
	}
	primary := diagram.ResolveFontFamily("default")
	plan := appendixplan.New(diagram.Shapes)
	appendix, w, h := generateAppendix(plan.Rows, ruler, tl, br, rowX, primary, columns)

	if h == 0 {
		return in, nil
	}

	separatorEl := svgtheme.NewThemableElement("line", nil)
	separatorEl.X1 = float64(tl.X - sides)
	separatorEl.Y1 = float64(br.Y + PAD_TOP)
	separatorEl.X2 = float64(go2.IntMax(rowX+w, br.X) + sides)
	separatorEl.Y2 = float64(br.Y + PAD_TOP)
	separatorEl.Stroke = color.B2 // same as --color-border-muted in markdown
	appendix = separatorEl.Render() + appendix

	// Animated boards are group fragments. Their enclosing SVG supplies fonts
	// and uses the shared animation ID when drawing tooltip and link icons.
	var diagramHash string
	if isFrame {
		diagramHash = frame.MasterID
		var ok bool
		svg, ok = appendToFrame(svg, appendix, frame.ViewBox, tl, br, rowX, w, h, columns.Inset)
		if !ok {
			return in, nil
		}
	} else {
		var salt *string
		if renderOpts != nil {
			salt = renderOpts.Salt
		}
		var err error
		diagramHash, err = diagram.HashID(salt)
		if err != nil {
			return nil, err
		}
		scale := 1.0
		var scaleOpt *float64
		if renderOpts != nil && renderOpts.Scale != nil {
			scaleOpt = renderOpts.Scale
		} else if diagram.Config != nil {
			scaleOpt = diagram.Config.Scale
		}
		if scaleOpt != nil && *scaleOpt != -1 {
			scale = *scaleOpt
		}
		fontScope := ""
		if rendered && d2svg.UsesDefaultStylesheet() {
			fontScope = diagramHash
		}
		svg, err = appendToStandaloneSVG(svg, appendix, w, h, columns.Inset, scale, fontScope, primary)
		if err != nil {
			return nil, err
		}
	}
	return []byte(numberIcons(diagram, plan.Markers, diagramHash, svg)), nil
}

func appendToStandaloneSVG(svg, appendix string, w, h, inset int, scale float64, fontScope string, primary d2fonts.FontFamily) (string, error) {
	// match 1st two viewboxes, 1st is outer fit-to-screen viewbox="0 0 innerWidth innerHeight"
	viewboxMatches := viewboxRegex.FindAllStringSubmatch(svg, 2)
	viewboxMatch := viewboxMatches[1]
	viewboxRaw := viewboxMatch[1]
	viewboxSlice := strings.Split(viewboxRaw, " ")
	viewboxPadLeft, _ := strconv.Atoi(viewboxSlice[0])
	viewboxWidth, _ := strconv.Atoi(viewboxSlice[2])
	viewboxHeight, _ := strconv.Atoi(viewboxSlice[3])

	if inset > 0 {
		w += 2 * inset
	} else {
		w -= viewboxPadLeft
		w += PAD_SIDES * 2
	}
	if viewboxWidth < w {
		viewboxWidth = w
	}

	viewboxHeight += h + PAD_TOP

	newOuterViewbox := fmt.Sprintf(`viewBox="0 0 %d %d"`, viewboxWidth, viewboxHeight)
	newViewbox := fmt.Sprintf(`viewBox="%s %s %s %s"`, viewboxSlice[0], viewboxSlice[1], strconv.Itoa(viewboxWidth), strconv.Itoa(viewboxHeight))

	// The outer SVG carries display dimensions. The inner SVG and its
	// background use unscaled diagram coordinates.
	outerEnd := svgRegex.FindStringIndex(svg)[1]
	outer, inner := svg[:outerEnd], svg[outerEnd:]
	outer = strings.Replace(outer, viewboxMatches[0][0], newOuterViewbox, 1)
	if widthRegex.MatchString(outer) {
		dimensions, err := svglib.ScaledDimensions(viewboxWidth, viewboxHeight, &scale)
		if err != nil {
			return "", err
		}
		outer = heightRegex.ReplaceAllString(outer, "")
		outer = widthRegex.ReplaceAllString(outer, dimensions)
	}
	inner = strings.Replace(inner, viewboxMatch[0], newViewbox, 1)
	newWidth := svglib.RenderAttributes(svglib.IntAttr("width", viewboxWidth))
	newHeight := svglib.RenderAttributes(svglib.IntAttr("height", viewboxHeight))
	for _, match := range widthRegex.FindAllString(inner, 2) {
		inner = strings.Replace(inner, match, newWidth, 1)
	}
	for _, match := range heightRegex.FindAllString(inner, 2) {
		inner = strings.Replace(inner, match, newHeight, 1)
	}
	svg = outer + inner

	var fontCSS strings.Builder
	for _, f := range []struct {
		class, face string
		style       d2fonts.FontStyle
	}{
		{"text", "regular", d2fonts.FONT_STYLE_REGULAR},
		{"text-bold", "bold", d2fonts.FONT_STYLE_BOLD},
	} {
		if !needsAppendixFont(svg, fontScope, f.class, f.face) {
			continue
		}
		family := "font-" + f.face
		var uri string
		if fontScope == "" {
			uri = primary.Font(0, f.style).GetEncodedFull()
			// Custom SVG may depend on the position of these stylesheets.
			appendix += `<style type="text/css"><![CDATA[` + fmt.Sprintf(`
.%s {
	font-family: "%s";
}
@font-face {
	font-family: %s;
	src: url("%s");
}
`, f.class, family, family, strings.ReplaceAll(uri, "]]>", "]]]]><![CDATA[>")) + `]]></style>`
		} else {
			// The generated appendix is the only user of this fallback face.
			// Numbered markers contain digits. Non-ASCII footnotes retain the
			// full regular face, including shaping for other scripts.
			if primary == d2fonts.SourceSansPro && (f.style == d2fonts.FONT_STYLE_BOLD || asciiFootnotes(appendix)) {
				uri = d2fonts.AppendixEncoding(f.style)
			} else {
				uri = primary.Font(0, f.style).GetEncodedFull()
			}
			fontCSS.WriteString(svgstyle.FontFace(fontScope, f.class, fontScope+"-"+family, uri))
		}
	}
	if fontCSS.Len() != 0 {
		// ImageIO resolves these fallback faces differently if they precede
		// the footnote text, even in a separate stylesheet.
		appendix += "<style>" + svgstyle.StyleText(fontCSS.String()) + "</style>"
	}

	closingIndex := strings.LastIndex(svg, "</svg></svg>")
	return svg[:closingIndex] + appendix + svg[closingIndex:], nil
}

// RenderText emits multiline footnotes as tspans. encoding/xml encodes other
// whitespace controls as hexadecimal character references. Leave their
// browser-specific whitespace and fallback behavior to the complete face.
func asciiFootnotes(markup string) bool {
	return !strings.Contains(markup, "&#x") && strings.IndexFunc(markup, func(r rune) bool { return r > '~' }) == -1
}

func needsAppendixFont(svg, scope, class, face string) bool {
	if strings.Contains(svg, `font-family: "font-`+face+`"`) || strings.Contains(svg, svgstyle.FontClassRule("", class, "font-"+face)) {
		return false
	}
	// Use the renderer's exact class selector. A face declaration alone can
	// select a different class, and unscoped styles on arbitrary input can
	// still refer to the legacy family.
	if scope == "" {
		return true
	}
	family := scope + "-font-" + face
	return !strings.Contains(svg, svgstyle.FontClassRule(scope, class, family)) &&
		!strings.Contains(svg, "."+scope+" ."+class+" {\n\tfont-family: \""+family+"\";")
}

func numberIcons(diagram *d2target.Diagram, markers map[int]appendixplan.Numbers, diagramHash, svg string) string {
	type appendixIcon struct {
		number    int
		isTooltip bool
		shape     d2target.Shape
	}
	var renderOrder []appendixIcon

	for i, s := range diagram.Shapes {
		n := markers[i]
		if n.Tooltip != 0 {
			renderOrder = append(renderOrder, appendixIcon{n.Tooltip, true, s})
		}
		if n.Link != 0 {
			renderOrder = append(renderOrder, appendixIcon{n.Link, false, s})
		}
	}
	// sort to match render order
	sort.SliceStable(renderOrder, func(i, j int) bool {
		iZIndex := renderOrder[i].shape.GetZIndex()
		jZIndex := renderOrder[j].shape.GetZIndex()
		if iZIndex != jZIndex {
			return iZIndex < jZIndex
		}
		return renderOrder[i].shape.Level < renderOrder[j].shape.Level
	})

	// replace each rendered svg icon
	for _, icon := range renderOrder {
		// Each badge includes the diagram and shape IDs to avoid replacing user icons.
		// In the existing SVG, the transform places it top-left, so we adjust
		var iconStr string
		if icon.isTooltip {
			iconStr = fmt.Sprintf(svgassets.TooltipIcon, diagramHash, svglib.SVGID(icon.shape.ID))
		} else {
			iconStr = fmt.Sprintf(svgassets.LinkIcon, diagramHash, svglib.SVGID(icon.shape.ID))
		}
		svg = strings.Replace(svg, iconStr, generateNumberedIcon(icon.number, 0, ICON_RADIUS), 1)
	}

	return svg
}

// D2 emits the frame group followed by its background rectangles (including
// double borders and pattern overlays). Resize only those opening elements.
var frameBackground = regexp.MustCompile(`^<g [^>]*>(?:<rect [^>]*/>)*`)
var frameDimension = regexp.MustCompile(` (x|width|height)="(-?[0-9]+)"`)

func appendToFrame(svg, appendix string, box image.Rectangle, tl, br d2target.Point, rowX, w, h, inset int) (string, bool) {
	left := min(box.Min.X, rowX, tl.X-PAD_SIDES)
	right := max(box.Max.X, rowX+w+PAD_SIDES*2, br.X+PAD_SIDES)
	if inset > 0 {
		left = box.Min.X
		right = max(box.Max.X, rowX+w+inset)
	}
	bottom := br.Y + 2*PAD_TOP + h
	width, height := right-left, bottom-box.Min.Y
	prefix := frameBackground.FindString(svg)
	end := strings.LastIndex(svg, "</g>")
	if len(prefix) == 0 || end < len(prefix) {
		return "", false
	}
	resized := frameDimension.ReplaceAllStringFunc(prefix, func(attr string) string {
		name, value, _ := strings.Cut(attr[1:], `="`)
		n, _ := strconv.Atoi(strings.TrimSuffix(value, `"`))
		switch name {
		case "x":
			n += left - box.Min.X
		case "width":
			n += width - box.Dx()
		case "height":
			n += height - box.Dy()
		}
		return svglib.RenderAttributes(svglib.IntAttr(name, n))
	})
	viewBox := svglib.Attr("viewBox", fmt.Sprintf("%d %d %d %d", left, box.Min.Y, width, height))
	resized = viewboxRegex.ReplaceAllString(resized, strings.TrimSpace(svglib.RenderAttributes(viewBox)))
	return resized + svg[len(prefix):end] + appendix + svg[end:], true
}

func generateAppendix(rows []appendixplan.Row, ruler *textmeasure.Ruler, tl, br d2target.Point, rowX int, primary d2fonts.FontFamily, columns appendixplan.Columns) (string, int, int) {
	maxWidth, totalHeight := 0, 0

	var lines []string
	for i, row := range rows {
		text, dims := columns.Measure(row.Text, ruler, &primary)
		line, w, h := generateLine(i+1, br.Y+PAD_TOP*2+totalHeight, text, dims)
		lines = append(lines, line)
		maxWidth = max(maxWidth, w)
		totalHeight += h + SPACER
	}
	if len(lines) == 0 {
		return "", 0, 0
	}
	totalHeight += SPACER

	attrs := []svglib.Attribute{svglib.Attr("class", "appendix")}
	if rowX != 0 {
		attrs = append(attrs, svglib.Attr("transform", fmt.Sprintf("translate(%d 0)", rowX)))
	}
	attrs = append(attrs, svglib.IntAttr("x", tl.X), svglib.IntAttr("y", br.Y),
		svglib.IntAttr("width", br.X-tl.X), svglib.Attr("height", "100%"))
	return svglib.OpenElement("g", attrs...) + strings.Join(lines, "\n") + "</g>\n", maxWidth, totalHeight
}

func generateNumberedIcon(i, x, y int) string {
	line := fmt.Sprintf(`<circle cx="%d" cy="%d" r="%d" fill="white" stroke="#DEE1EB" />`,
		x+ICON_RADIUS, y, ICON_RADIUS)

	line += fmt.Sprintf(`<text class="text-bold" x="%d" y="%d" style="font-size: %dpx;text-anchor:middle;">%d</text>`,
		x+ICON_RADIUS, y+5, FONT_SIZE, i)

	return line
}

func generateLine(i, y int, text string, dims *d2target.TextDimensions) (string, int, int) {

	line := fmt.Sprintf(`<g transform="translate(%d %d)" class="appendix-icon">%s</g>`,
		0, y, generateNumberedIcon(i, 0, 0))

	line += fmt.Sprintf(`<text class="text" x="%d" y="%d" style="font-size: %dpx;">%s</text>`,
		appendixplan.TextOffset, y+5, FONT_SIZE, svgassets.RenderText(text, appendixplan.TextOffset, float64(dims.Height)))

	return line, dims.Width + appendixplan.TextOffset, go2.IntMax(dims.Height, ICON_RADIUS*2)
}
