// d2svg implements an SVG renderer for d2 diagrams.
// The input is d2exporter's output
package d2svg

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"iter"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/d2lang/d2/internal/d2renderers/borderplan"
	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"math"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/codestyle"
	"github.com/d2lang/d2/internal/d2renderers/d2latex"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2sketch"
	"github.com/d2lang/d2/internal/d2renderers/patternassets"
	"github.com/d2lang/d2/internal/d2renderers/svgassets"
	"github.com/d2lang/d2/internal/d2renderers/svgstyle"
	"github.com/d2lang/d2/internal/htmlentity"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/internal/svgposter"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/d2/lib/version"
)

const (
	DEFAULT_PADDING = 100

	appendixIconRadius = d2target.AppendixIconRadius

	// Legend constants
	legendPadding       = 20
	legendItemSpacing   = 15
	legendIconSize      = 24
	legendFontSize      = 14
	legendCornerPadding = 10
)

var multipleOffset = geo.NewVector(d2target.MULTIPLE_OFFSET, -d2target.MULTIPLE_OFFSET)

//go:embed style.css
var defaultBaseStylesheet string

// BaseStylesheet supplies the shared CSS for rendered SVG diagrams.
var BaseStylesheet = defaultBaseStylesheet

// UsesDefaultStylesheet reports whether generated markup can be optimized
// without affecting selectors supplied by the caller.
func UsesDefaultStylesheet() bool { return BaseStylesheet == defaultBaseStylesheet }

//go:embed dots.txt
var dots string

//go:embed lines.txt
var lines string

type RenderOpts struct {
	Pad                *int64
	Sketch             *bool
	Center             *bool
	ThemeID            *int64
	DarkThemeID        *int64
	ThemeOverrides     *d2target.ThemeOverrides
	DarkThemeOverrides *d2target.ThemeOverrides
	// AnimateProgress overrides the elapsed-time line on animated exports.
	// By default the line is shown when a positive playback interval is configured.
	AnimateProgress *bool
	// AnimateProgressColor overrides the color of an enabled progress line.
	AnimateProgressColor string
	// Title sets the root SVG <title> and enables role="img" with aria-labelledby.
	// When empty, Render inherits diagram.Config.Title.
	Title string
	// Description sets the root SVG <desc> and enables role="img" with aria-labelledby.
	// When empty, Render inherits diagram.Config.Description, then diagram.Description.
	Description string
	Font        string
	// ImageSize supplies metadata for fitted images before SVG drawing.
	ImageSize ImageSize `json:"-"`
	// Scale multiplies the outer SVG dimensions by this factor. When nil, Render
	// inherits diagram.Config.Scale (fitting to screen if unset). Use -1 to
	// force fit-to-screen even when diagram.Config.Scale is set.
	Scale *float64

	// MasterID is passed when the diagram should use something other than its own hash for unique targeting
	// Currently, that's when multi-boards are collapsed
	MasterID    string
	NoXMLTag    *bool
	Salt        *string
	OmitVersion *bool
}

func invalidPaddingError(pad int64) error {
	return fmt.Errorf("padding %d produces invalid SVG dimensions", pad)
}

func checkedIntAdd(a, b, minInt, maxInt int64) (int64, bool) {
	if b > 0 && a > maxInt-b || b < 0 && a < minInt-b {
		return 0, false
	}
	return a + b, true
}

func checkedIntSub(a, b, minInt, maxInt int64) (int64, bool) {
	if b > 0 && a < minInt+b || b < 0 && a > maxInt+b {
		return 0, false
	}
	return a - b, true
}

func validatePadding(tl, br d2target.Point, pad int64) (int, error) {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	if pad < minInt || pad > maxInt {
		return 0, invalidPaddingError(pad)
	}

	doublePad, ok := checkedIntAdd(pad, pad, minInt, maxInt)
	if !ok {
		return 0, invalidPaddingError(pad)
	}
	for _, bounds := range [][2]int64{
		{int64(tl.X), int64(br.X)},
		{int64(tl.Y), int64(br.Y)},
	} {
		if _, ok := checkedIntSub(bounds[0], pad, minInt, maxInt); !ok {
			return 0, invalidPaddingError(pad)
		}
		size, ok := checkedIntSub(bounds[1], bounds[0], minInt, maxInt)
		if !ok {
			return 0, invalidPaddingError(pad)
		}
		if _, ok := checkedIntAdd(size, doublePad, minInt, maxInt); !ok {
			return 0, invalidPaddingError(pad)
		}
	}
	return int(pad), nil
}

func expandDimensions(left, top, width, height, amount int) (int, int, int, int, bool) {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	amount64 := int64(amount)
	doubleAmount, ok := checkedIntAdd(amount64, amount64, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	left64, ok := checkedIntSub(int64(left), amount64, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	top64, ok := checkedIntSub(int64(top), amount64, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	width64, ok := checkedIntAdd(int64(width), doubleAmount, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	height64, ok := checkedIntAdd(int64(height), doubleAmount, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	return int(left64), int(top64), int(width64), int(height64), true
}

// CanvasWidth returns the unscaled width of a diagram including the requested
// margin, legend and root borders, so layout can fit the actual viewport.
func CanvasWidth(diagram *d2target.Diagram, padding int64) (int64, error) {
	tl, br := diagram.BoundingBox()
	pad, err := validatePadding(tl, br, padding)
	if err != nil {
		return 0, err
	}
	left, top, width, height := dimensions(diagram, pad, tl, br)
	// Each border expands the background and then the enclosing viewBox.
	border := 2 * int(math.Ceil(diagram.Root.StrokeWidth/2))
	if diagram.Root.DoubleBorder {
		border = 2*border + d2target.INNER_BORDER_OFFSET
	}
	_, _, width, _, ok := expandDimensions(left, top, width, height, border)
	if !ok {
		return 0, invalidPaddingError(padding)
	}
	return int64(width), nil
}

func dimensions(diagram *d2target.Diagram, pad int, tl, br d2target.Point) (left, top, width, height int) {
	left = tl.X - pad
	top = tl.Y - pad
	width = br.X - tl.X + pad*2
	height = br.Y - tl.Y + pad*2
	// Account for legend dimensions if present
	if hasLegend(diagram) {
		ruler, err := textmeasure.NewRuler()
		if err == nil && ruler != nil {
			legendHeight, contentWidth, rows := measureLegend(diagram, ruler)
			left, top, width, height = fitLegend(left, top, width, height, pad, tl, br, legendBoxHeight(diagram.Legend, legendHeight, rows), contentWidth)
		}
	}
	return left, top, width, height
}

func hasLegend(diagram *d2target.Diagram) bool {
	return diagram.Legend != nil && (len(diagram.Legend.Shapes) > 0 || len(diagram.Legend.Connections) > 0)
}

// legendLabelSize measures one legend label.
func legendLabelSize(diagram *d2target.Diagram, ruler *textmeasure.Ruler, label d2target.MText, role string) *d2target.TextDimensions {
	family := diagram.ResolveFontFamily(role)
	return d2graph.GetTextDimensions(nil, ruler, &label, &family)
}

func legendTitle(legend *d2target.Legend) string {
	if legend.Label != "" {
		return legend.Label
	}
	return "Legend"
}

// measureLegend returns the height of a legend's title and labeled rows
// (without bottom padding), its content width and its number of labeled rows.
func measureLegend(diagram *d2target.Diagram, ruler *textmeasure.Ruler) (height, contentWidth, rows int) {
	legend := diagram.Legend
	height = legendPadding + legendFontSize + legendItemSpacing
	row := func(text, fontFamily string) {
		if text == "" {
			return
		}
		dims := legendLabelSize(diagram, ruler, d2target.MText{Text: text, FontSize: legendFontSize}, fontFamily)
		contentWidth = max(contentWidth, legendIconSize+legendPadding+dims.Width)
		height += max(dims.Height, legendIconSize) + legendItemSpacing
		rows++
	}
	for _, s := range legend.Shapes {
		row(s.Label, s.FontFamily)
	}
	for _, c := range legend.Connections {
		row(c.Label, c.FontFamily)
	}
	if rows > 0 {
		height -= legendItemSpacing / 2
		title := d2target.MText{Text: legendTitle(legend), FontSize: legendFontSize + 2, IsBold: true}
		contentWidth = max(contentWidth, legendLabelSize(diagram, ruler, title, diagram.Root.FontFamily).Width)
	}
	return height, contentWidth, rows
}

// legendBoxHeight adds the bottom padding renderLegend draws below the rows.
func legendBoxHeight(legend *d2target.Legend, height, rows int) int {
	if rows > 0 && len(legend.Connections) > 0 {
		return height + legendPadding*1.5
	}
	return height + legendPadding*1.2
}

func legendWidth(contentWidth int) int {
	return legendPadding*2 + max(legendIconSize+legendPadding, contentWidth)
}

// legendY is the top of a legend of the given height, bottom-aligned with the
// diagram but never above it.
func legendY(tl, br d2target.Point, legendHeight int) int {
	return max(br.Y-legendHeight, tl.Y)
}

// fitLegend grows the viewport to include a legend right of the diagram.
func fitLegend(left, top, width, height, pad int, tl, br d2target.Point, legendHeight, contentWidth int) (int, int, int, int) {
	if legendHeight <= 0 || contentWidth <= 0 {
		return left, top, width, height
	}
	y := legendY(tl, br, legendHeight)
	if legendRight := br.X + legendCornerPadding + legendWidth(contentWidth); left+width < legendRight {
		width = legendRight - left + pad/2
	}
	if y < top {
		height += top - y
		top = y
	}
	if legendBottom := y + legendHeight; top+height < legendBottom {
		height = legendBottom - top + pad/2
	}
	return left, top, width, height
}

func renderLegend(buf *bytes.Buffer, diagram *d2target.Diagram, diagramHash string, theme *d2themes.Theme, shareThemes []d2themes.Theme, defined map[string]struct{}, imageSize imageSizeLookup) error {
	if !hasLegend(diagram) {
		return nil
	}
	for _, targetShape := range diagram.Legend.Shapes {
		if textmeasure.IsDangerousLink(targetShape.Link) {
			return fmt.Errorf("legend shape %q uses an unsafe link URL scheme", targetShape.ID)
		}
	}

	tl, br := diagram.BoundingBox()

	ruler, err := textmeasure.NewRuler()
	if err != nil {
		return err
	}

	totalHeight, contentWidth, rows := measureLegend(diagram, ruler)
	totalHeight = legendBoxHeight(diagram.Legend, totalHeight, rows)
	legendWidth := legendWidth(contentWidth)
	legendX := br.X + legendCornerPadding
	legendY := legendY(tl, br, totalHeight)

	legendEl := svgtheme.NewThemableElement("rect", theme)
	legendEl.Fill = "#ffffff"
	legendEl.Stroke = "#DEE1EB"
	legendEl.Style = "stroke-width: 1px; filter: drop-shadow(0px 2px 3px rgba(0, 0, 0, 0.1))"
	legendEl.X = float64(legendX)
	legendEl.Y = float64(legendY)
	legendEl.Width = float64(legendWidth)
	legendEl.Height = float64(totalHeight)
	legendEl.Rx = 4
	// Custom stylesheets can select the separate shadow and foreground panels.
	if !UsesDefaultStylesheet() {
		legendEl.Fill = "#F7F7FA"
		fmt.Fprint(buf, legendEl.Render())
		legendEl.Fill = "#ffffff"
		legendEl.Style = "stroke-width: 1px"
	}
	fmt.Fprint(buf, legendEl.Render())

	writeLabel := func(label, role string, x, y, size int, bold bool) {
		class := textClass(d2target.Text{FontFamily: role, Bold: bold})
		fmt.Fprint(buf, svg.OpenElement("text", svg.Attr("class", class), svg.IntAttr("x", x), svg.IntAttr("y", y),
			svg.Attr("style", fmt.Sprintf("font-size: %dpx;", size))), svg.EscapeText(label), svg.CloseElement("text"))
	}
	writeLabel(legendTitle(diagram.Legend), diagram.Root.FontFamily, legendX+legendPadding, legendY+legendPadding+legendFontSize, legendFontSize+2, true)

	currentY := legendY + legendPadding*2 + legendFontSize
	iconX := legendX + legendPadding
	// row writes one labeled legend row; baseline places the text below the
	// row's middle by that fraction of the text height.
	row := func(text, fontFamily, icon string, baseline float64) {
		fmt.Fprint(buf, icon)
		dims := legendLabelSize(diagram, ruler, d2target.MText{Text: text, FontSize: legendFontSize}, fontFamily)
		rowHeight := max(dims.Height, legendIconSize)
		textY := currentY + rowHeight/2 + int(float64(dims.Height)*baseline)
		writeLabel(text, fontFamily, iconX+legendIconSize+legendPadding, textY, legendFontSize, false)
		currentY += rowHeight + legendItemSpacing
	}

	shapeCount := 0
	for _, s := range diagram.Legend.Shapes {
		if s.Label == "" {
			continue
		}
		shapeIcon, err := renderLegendShapeIcon(s, iconX, currentY, diagramHash, theme, shareThemes, defined, imageSize)
		if err != nil {
			return err
		}
		row(s.Label, s.FontFamily, shapeIcon, 0.3)
		shapeCount++
	}

	if shapeCount > 0 && len(diagram.Legend.Connections) > 0 {
		currentY += legendItemSpacing / 2

		separatorEl := svgtheme.NewThemableElement("line", theme)
		separatorEl.X1 = float64(legendX + legendPadding)
		separatorEl.Y1 = float64(currentY)
		separatorEl.X2 = float64(legendX + legendWidth - legendPadding)
		separatorEl.Y2 = float64(currentY)
		separatorEl.Stroke = "#DEE1EB"
		separatorEl.StrokeDashArray = "2,2"
		fmt.Fprint(buf, separatorEl.Render())

		currentY += legendItemSpacing
	}

	for _, c := range diagram.Legend.Connections {
		if c.Label == "" {
			continue
		}
		connIcon, err := renderLegendConnectionIcon(c, iconX, currentY+legendIconSize/2, theme, defined)
		if err != nil {
			return err
		}
		row(c.Label, c.FontFamily, connIcon, 0.2)
	}

	return nil
}

func renderLegendShapeIcon(s d2target.Shape, x, y int, diagramHash string, theme *d2themes.Theme, shareThemes []d2themes.Theme, defined map[string]struct{}, imageSize imageSizeLookup) (string, error) {
	iconShape := s
	iconShape.MotionOffset = nil
	const sizeFactor = 5
	iconShape.Pos.X = 0
	iconShape.Pos.Y = 0
	iconShape.Width = legendIconSize * sizeFactor
	iconShape.Height = legendIconSize * sizeFactor
	iconShape.Label = ""
	buf := &bytes.Buffer{}
	appendixBuf := &bytes.Buffer{}
	finalBuf := &bytes.Buffer{}
	fmt.Fprintf(finalBuf, `<g transform="translate(%d, %d) scale(%s)">`,
		x, y, svg.FormatFloat(1.0/sizeFactor))
	var border borderplan.ShapeBorderPlan
	if len(shareThemes) != 0 {
		_, stroke := svgtheme.ShapeTheme(iconShape)
		if shareableSVGStroke(stroke, iconShape.Classes, shareThemes) {
			border = borderplan.SharedShapeBorders([]d2target.Shape{iconShape}, nil, nil)[iconShape.ID]
		}
	}
	writer := &objectWriter{buf: buf, sharedStrokeThemes: shareThemes, imageSize: imageSize}
	// A legend icon is square, even if a diagram shape uses the same gradient on a rectangle.
	defineShapeGradients(writer, &iconShape, defined)
	markdown := newMarkdownRenderer(nil, nil, theme)
	markdown.defined = defined
	_, err := drawShape(writer, appendixBuf, nil, diagramHash, diagramHash, &iconShape, border, false, theme, markdown)
	if err != nil {
		return "", err
	}

	fmt.Fprint(finalBuf, buf.String())

	fmt.Fprint(finalBuf, `</g>`)

	return finalBuf.String(), nil
}

func renderLegendConnectionIcon(c d2target.Connection, x, y int, theme *d2themes.Theme, defined map[string]struct{}) (string, error) {
	finalBuf := &bytes.Buffer{}

	buf := &bytes.Buffer{}

	const sizeFactor = 2

	legendConn := *d2target.BaseConnection()

	legendConn.ID = c.ID
	legendConn.SrcArrow = c.SrcArrow
	legendConn.DstArrow = c.DstArrow
	legendConn.StrokeDash = c.StrokeDash
	legendConn.StrokeWidth = c.StrokeWidth
	legendConn.Stroke = c.Stroke
	legendConn.Fill = c.Fill
	legendConn.BorderRadius = c.BorderRadius
	legendConn.Opacity = c.Opacity
	legendConn.Animated = c.Animated

	startX := 0.0
	midY := 0.0
	width := float64(legendIconSize * sizeFactor)

	legendConn.Route = []*geo.Point{
		{X: startX, Y: midY},
		{X: startX + width, Y: midY},
	}

	legendHash := fmt.Sprintf("legend-%s", hash(fmt.Sprintf("%s-%d-%d", c.ID, x, y), 10))

	idToShape := make(map[string]d2target.Shape)

	fmt.Fprintf(finalBuf, `<g transform="translate(%d, %d) scale(%s)">`,
		x, y, svg.FormatFloat(1.0/sizeFactor))

	_, err := drawConnection(&objectWriter{buf: buf}, legendHash, connectionEffects{}, &legendConn, defined, idToShape, false, theme, newMarkdownRenderer(nil, nil, theme))
	if err != nil {
		return "", err
	}

	fmt.Fprint(finalBuf, buf.String())

	fmt.Fprint(finalBuf, `</g>`)

	return finalBuf.String(), nil
}

func arrowheadMarkerID(diagramHash string, isTarget bool, connection *d2target.Connection, placement string, compact bool) string {
	var arrowhead d2target.Arrowhead
	if isTarget {
		arrowhead = connection.DstArrow
	} else {
		arrowhead = connection.SrcArrow
	}

	// Keep every bit of both hashes and the board namespace. A trailing delimiter keeps whole-ID string replacement (e.g. Obsidian)
	// from matching a shorter paint hash inside another marker's ID.
	scope, base, end := diagramHash, 10, ""
	if compact {
		scope, base, end = strings.TrimPrefix(diagramHash, "d2-"), 36, "_"
	}
	paint := fmt.Sprintf("%s,%t,%s,%s", arrowhead, isTarget, strconv.FormatFloat(connection.StrokeWidth, 'f', -1, 64), connection.Stroke)
	id := "mk-" + scope + "-" + hash(paint, base)
	if placement != "" {
		id += "-" + hash(placement, base)
	}
	return id + end
}

// markerPoints formats coordinate pairs as an SVG points list ("x,y x,y ...").
func markerPoints(xy ...float64) string {
	pairs := make([]string, 0, len(xy)/2)
	for i := 0; i+1 < len(xy); i += 2 {
		pairs = append(pairs, svg.FormatFloat(xy[i])+","+svg.FormatFloat(xy[i+1]))
	}
	return strings.Join(pairs, " ")
}

// hollowArrowhead reports whether the arrowhead outlines an area that the
// connection's own stroke would otherwise run through.
func hollowArrowhead(arrowhead d2target.Arrowhead) bool {
	switch arrowhead {
	case d2target.UnfilledTriangleArrowhead, d2target.DiamondArrowhead, d2target.CircleArrowhead,
		d2target.BoxArrowhead, d2target.CfOne, d2target.CfMany:
		return true
	}
	return false
}

func arrowheadMarker(isTarget bool, id string, connection *d2target.Connection, inlineTheme *d2themes.Theme, gradient *connectionGradient, worldToMarker d2scene.Matrix, transparent bool) string {
	art := newArrowheadArt(isTarget, connection, inlineTheme, gradient, worldToMarker, transparent)
	if art.el == nil {
		return ""
	}
	widthText, heightText := svg.FormatFloat(art.width), svg.FormatFloat(art.height)
	return `<marker id="` + svg.EscapeAttribute(id) + `" markerWidth="` + widthText +
		`" markerHeight="` + heightText + `" refX="` + svg.FormatFloat(art.refX) + `" refY="` + svg.FormatFloat(art.refY) +
		`" viewBox="0 0 ` + widthText + " " + heightText + `" orient="auto" markerUnits="userSpaceOnUse">` +
		art.el.Render() + "</marker>"
}

// arrowheadArt is an arrowhead drawn in its marker's coordinates.
type arrowheadArt struct {
	el *svgtheme.ThemableElement
	// hollow lists the outlines, inside el, whose interior shows what is behind the arrowhead.
	hollow []*svgtheme.ThemableElement
	// width and height are the marker viewport. (refX, refY) sits on the end of the path.
	width, height, refX, refY float64
}

func newArrowheadArt(isTarget bool, connection *d2target.Connection, inlineTheme *d2themes.Theme, gradient *connectionGradient, worldToMarker d2scene.Matrix, transparent bool) (art arrowheadArt) {
	arrowhead := connection.DstArrow
	if !isTarget {
		arrowhead = connection.SrcArrow
	}
	strokeWidth := connection.StrokeWidth
	stroke := connection.Stroke
	width, height := arrowhead.Dimensions(strokeWidth)

	markerWidth := width
	var refX float64
	refY := height / 2
	switch arrowhead {
	case d2target.DiamondArrowhead:
		if isTarget {
			refX = width - 0.6*strokeWidth
		} else {
			refX = width/8 + 0.6*strokeWidth
		}
		markerWidth *= 1.1
	default:
		if isTarget {
			refX = width - 1.5*strokeWidth
		} else {
			refX = 1.5 * strokeWidth
		}
	}

	if gradient != nil {
		worldToMarker = d2scene.Translate(refX, refY).Mul(worldToMarker)
		if !isTarget && (arrowhead == d2target.CfOne || arrowhead == d2target.CfOneRequired || arrowhead == d2target.CfMany || arrowhead == d2target.CfManyRequired) {
			// The source crow's foot is flipped inside the marker viewport.
			worldToMarker = d2scene.Translate(width, height).Mul(d2scene.Scale(-1, -1)).Mul(worldToMarker)
		}
		stroke = gradient.paint(worldToMarker)
	}

	// stroked creates an element drawn in the connection's stroke width. Solid
	// elements are filled with the stroke paint; outlined ones are stroked with
	// it over the background color. A transparent hollow arrowhead has no fill:
	// the caller masks the connection's own stroke out of its outlines instead.
	transparent = transparent && hollowArrowhead(arrowhead)
	stroked := func(tag string, solid bool) *svgtheme.ThemableElement {
		el := svgtheme.NewThemableElement(tag, inlineTheme)
		el.ClassName = "connection"
		if solid {
			el.Fill = stroke
		} else {
			el.Fill = d2target.BG_COLOR
			el.Stroke = stroke
			if transparent {
				el.Fill = color.None
				if tag != "g" {
					art.hollow = append(art.hollow, el)
				}
			}
		}
		el.AddAttributes(svg.FloatAttr("stroke-width", strokeWidth))
		return el
	}

	var el *svgtheme.ThemableElement
	switch arrowhead {
	case d2target.ArrowArrowhead:
		el = stroked("polygon", true)
		if isTarget {
			el.Points = markerPoints(0, 0, width, height/2, 0, height, width/4, height/2)
		} else {
			el.Points = markerPoints(0, height/2, width, 0, width*3/4, height/2, width, height)
		}
	case d2target.TriangleArrowhead, d2target.UnfilledTriangleArrowhead, d2target.LineArrowhead:
		// Outlined triangles and lines are inset by half the stroke to stay inside the marker.
		tag, inset := "polygon", 0.
		if arrowhead != d2target.TriangleArrowhead {
			inset = strokeWidth / 2
		}
		if arrowhead == d2target.LineArrowhead {
			tag = "polyline"
		}
		el = stroked(tag, arrowhead == d2target.TriangleArrowhead)
		if arrowhead == d2target.LineArrowhead {
			el.Fill = color.None
		}
		if isTarget {
			el.Points = markerPoints(inset, inset, width-inset, height/2, inset, height-inset)
		} else {
			el.Points = markerPoints(width-inset, inset, inset, height/2, width-inset, height-inset)
		}
	case d2target.FilledDiamondArrowhead:
		el = stroked("polygon", true)
		el.Points = markerPoints(0, height/2, width/2, 0, width, height/2, width/2, height)
	case d2target.DiamondArrowhead:
		el = stroked("polygon", false)
		if isTarget {
			el.Points = markerPoints(0, height/2, width/2, height/8, width, height/2, width/2, height*0.9)
		} else {
			el.Points = markerPoints(width/8, height/2, width*0.6, height/8, width*1.1, height/2, width*0.6, height*7/8)
		}
	case d2target.FilledCircleArrowhead, d2target.CircleArrowhead:
		radius := width / 2
		el = stroked("circle", arrowhead == d2target.FilledCircleArrowhead)
		el.Cy = radius
		el.R = radius - strokeWidth/2
		if arrowhead == d2target.CircleArrowhead {
			el.ClassName = ""
			el.R = radius - strokeWidth
		}
		if isTarget {
			el.Cx = radius + strokeWidth/2
		} else {
			el.Cx = radius - strokeWidth/2
		}
	case d2target.FilledBoxArrowhead, d2target.BoxArrowhead:
		inset := 0.
		el = stroked("polygon", arrowhead == d2target.FilledBoxArrowhead)
		if arrowhead == d2target.BoxArrowhead {
			el.Style = "stroke-linejoin:miter;"
			inset = strokeWidth / 2
		}
		el.Points = markerPoints(inset, inset, inset, height-inset, width-inset, height-inset, width-inset, inset)
	case d2target.CrossArrowhead:
		inset := strokeWidth / 8
		rotationAngle := math.Pi / 4
		origin := geo.NewPoint(width/2, height/2)
		newOrigin := geo.NewPoint(math.Cos(rotationAngle)*origin.X-math.Sin(rotationAngle)*origin.Y, math.Sin(rotationAngle)*origin.X+math.Cos(rotationAngle)*origin.Y)
		crossEl := svgtheme.NewThemableElement("polygon", inlineTheme)
		// The comma after the fourth point is historical output.
		crossEl.Points = markerPoints(
			0, height/2+inset,
			width/2-inset, height/2+inset,
			width/2-inset, height,
			width/2+inset, height,
		) + ", " + markerPoints(
			width/2+inset, height/2+inset,
			width, height/2+inset,
			width, height/2-inset,
			width/2+inset, height/2-inset,
			width/2+inset, 0,
			width/2-inset, 0,
			width/2-inset, height/2-inset,
			0, height/2-inset,
		)
		crossEl.Transform = fmt.Sprintf("translate(%s, %s) rotate(45)", svg.FormatFloat(-newOrigin.X+width/2), svg.FormatFloat(-newOrigin.Y+height/2))
		if gradient != nil {
			crossEl.Stroke = gradient.paint(d2scene.RotateAround(-rotationAngle, width/2, height/2).Mul(worldToMarker))
		}
		tailX := 0.
		if isTarget {
			tailX = width
		}
		childPathEl := svgtheme.NewThemableElement("path", inlineTheme)
		childPathEl.D = "M" + markerPoints(width/2, height/2, tailX, height/2)
		el = stroked("g", false)
		el.SetInnerSVG(svg.Join(svg.TrustedFragment(crossEl.Render()), svg.TrustedFragment(childPathEl.Render())))
	case d2target.CfOne, d2target.CfMany, d2target.CfOneRequired, d2target.CfManyRequired:
		offset := 3.0 + strokeWidth*1.8
		var modifierEl *svgtheme.ThemableElement
		if arrowhead == d2target.CfOneRequired || arrowhead == d2target.CfManyRequired {
			modifierEl = stroked("path", false)
			modifierEl.D = "M" + markerPoints(offset, 0, offset, height)
		} else {
			modifierEl = stroked("circle", false)
			modifierEl.Cx = offset/2.0 + 2.0
			modifierEl.Cy = height / 2.0
			modifierEl.R = offset / 2.0
		}
		childPathEl := svgtheme.NewThemableElement("path", inlineTheme)
		childPathEl.D = "M" + markerPoints(width-3.0, height/2.0, width+offset, height/2.0)
		if arrowhead == d2target.CfMany || arrowhead == d2target.CfManyRequired {
			childPathEl.D += " M" + markerPoints(offset+3.0, height/2.0, width+offset, 0) +
				" M" + markerPoints(offset+3.0, height/2.0, width+offset, height)
		} else {
			childPathEl.D += " M" + markerPoints(offset*2.0, 0, offset*2.0, height)
		}
		el = stroked("g", false)
		if !isTarget {
			el.Transform = fmt.Sprintf("scale(-1) translate(-%s, -%s)", svg.FormatFloat(width), svg.FormatFloat(height))
		}
		el.SetInnerSVG(svg.Join(svg.TrustedFragment(modifierEl.Render()), svg.TrustedFragment(childPathEl.Render())))
	default:
		return arrowheadArt{}
	}
	art.el, art.width, art.height, art.refX, art.refY = el, markerWidth, height, refX, refY
	return art
}

// hollowArrowheadsMask is a mask for one connection's stroke and markers. It
// keeps the stroke out of the connection's own transparent hollow arrowheads
// and leaves every other object alone. It is empty without such an arrowhead.
func hollowArrowheadsMask(id string, connection *d2target.Connection, srcAdj, dstAdj *geo.Point) string {
	if !hollowArrowhead(connection.SrcArrow) && !hollowArrowhead(connection.DstArrow) {
		return ""
	}
	first, startAngle, last, endAngle := markerPlacements(connection, srcAdj, dstAdj)
	var holes strings.Builder
	reach := connection.StrokeWidth
	for _, end := range []struct {
		target  bool
		arrow   d2target.Arrowhead
		origin  geo.Point
		radians float64
	}{{false, connection.SrcArrow, first, startAngle}, {true, connection.DstArrow, last, endAngle}} {
		if !hollowArrowhead(end.arrow) {
			continue
		}
		holes.WriteString(hollowArrowheadHole(end.target, connection, end.origin, end.radians))
		width, height := end.arrow.Dimensions(connection.StrokeWidth)
		reach = max(reach, math.Hypot(width, height))
	}
	// Nothing outside a mask's region is painted. Cover the route and its
	// markers at any angle, with room for the stroke.
	reach = math.Ceil(reach + connection.StrokeWidth)
	tl, br := *connection.Route[0], *connection.Route[0]
	for _, p := range connection.Route {
		tl.X, tl.Y = min(tl.X, p.X), min(tl.Y, p.Y)
		br.X, br.Y = max(br.X, p.X), max(br.Y, p.Y)
	}
	region := []svg.Attribute{
		svg.FloatAttr("x", math.Floor(tl.X-reach)), svg.FloatAttr("y", math.Floor(tl.Y-reach)),
		svg.FloatAttr("width", math.Ceil(br.X-tl.X+2*reach)+1), svg.FloatAttr("height", math.Ceil(br.Y-tl.Y+2*reach)+1),
	}
	return svg.OpenElement("mask", append([]svg.Attribute{svg.Attr("id", id), svg.Attr("maskUnits", "userSpaceOnUse")}, region...)...) +
		svg.EmptyElement("rect", append(region, svg.Attr("fill", "white"))...) +
		holes.String() + svg.CloseElement("mask")
}

// hollowArrowheadHole is the inside of one hollow arrowhead. origin and
// radians place the marker as the path does. The white stroke leaves the
// arrowhead's own outline at full width.
func hollowArrowheadHole(isTarget bool, connection *d2target.Connection, origin geo.Point, radians float64) string {
	art := newArrowheadArt(isTarget, connection, nil, nil, d2scene.Identity(), true)
	if len(art.hollow) == 0 {
		return ""
	}
	transform := fmt.Sprintf("translate(%s %s) rotate(%s) translate(%s %s)",
		svg.FormatFloat(origin.X), svg.FormatFloat(origin.Y), svg.FormatFloat(radians*180/math.Pi),
		svg.FormatFloat(-art.refX), svg.FormatFloat(-art.refY))
	if art.el.Transform != "" {
		transform += " " + art.el.Transform
	}
	paint := []svg.Attribute{svg.Attr("fill", "black"), svg.Attr("stroke", "white"), svg.FloatAttr("stroke-width", connection.StrokeWidth)}
	var holes strings.Builder
	for _, el := range art.hollow {
		attrs := paint
		if el.Points != "" {
			join := "round"
			if el.Style != "" {
				join = "miter"
			}
			attrs = append([]svg.Attribute{svg.Attr("points", el.Points), svg.Attr("stroke-linejoin", join)}, paint...)
			holes.WriteString(svg.EmptyElement("polygon", attrs...))
			continue
		}
		attrs = append([]svg.Attribute{svg.FloatAttr("cx", el.Cx), svg.FloatAttr("cy", el.Cy), svg.FloatAttr("r", el.R)}, paint...)
		holes.WriteString(svg.EmptyElement("circle", attrs...))
	}
	return svg.OpenElement("g", svg.Attr("transform", transform)) + holes.String() + svg.CloseElement("g")
}

// pathData serializes the same centerline used to find connection crossings.
func pathData(connection *d2target.Connection, srcAdj, dstAdj *geo.Point) string {
	return serializePath(connection.PathCommands(srcAdj, dstAdj))
}

func serializePath(commands iter.Seq[d2target.ConnectionPathCommand]) string {
	var path strings.Builder
	writePoint := func(p geo.Point) {
		path.WriteByte(' ')
		path.WriteString(svg.FormatFloat(p.X))
		path.WriteByte(' ')
		path.WriteString(svg.FormatFloat(p.Y))
	}
	for cmd := range commands {
		if path.Len() > 0 {
			path.WriteByte(' ')
		}
		path.WriteByte(cmd.Kind)
		if cmd.Kind == 'C' {
			writePoint(cmd.Control1)
		}
		if cmd.Kind == 'C' || cmd.Kind == 'S' {
			writePoint(cmd.Control2)
		}
		writePoint(cmd.End)
	}
	return path.String()
}

func makeLabelMask(labelTL *geo.Point, width, height int, opacity float64) string {
	return makeLabelMaskWithTransform(labelTL, width, height, opacity, nil)
}

func makeLabelMaskWithTransform(labelTL *geo.Point, width, height int, opacity float64, shapePos *geo.Point) string {
	fill := "black"
	if opacity != 1 {
		fill = fmt.Sprintf("rgba(0,0,0,%.2f)", opacity)
	}

	x := labelTL.X - 2
	y := labelTL.Y

	// In sketch mode, shapes use transform="translate(shapePos.X, shapePos.Y)"
	// so we need to adjust mask coordinates to account for this transform
	if shapePos != nil {
		x -= shapePos.X
		y -= shapePos.Y
	}

	return svg.EmptyElement("rect", svg.FloatAttr("x", x), svg.FloatAttr("y", y),
		svg.IntAttr("width", width+4), svg.IntAttr("height", height), svg.Attr("fill", fill))
}

func hasBorderLabel(s *d2target.Shape) bool {
	return s.Label != "" && label.FromString(s.LabelPosition).IsBorder()
}

// border label mask is minimal, intending to only cover the portion of the border that passes through the label
// otherwise, when the inside background and outside background colors don't match, there's a bigger discrepancy
func makeBorderLabelMask(labelPosition label.Position, labelTL *geo.Point, labelWidth, labelHeight int, shapeBox *geo.Box, strokeWidth, opacity float64, shapePos *geo.Point) string {
	fill := "black"
	if opacity != 1 {
		fill = fmt.Sprintf("rgba(0,0,0,%.2f)", opacity)
	}

	// In sketch mode, multiply stroke width by 3 for mask calculations to account for
	// the hand-drawn style that can be wider and more irregular
	effectiveStrokeWidth := strokeWidth
	if shapePos != nil {
		effectiveStrokeWidth *= 3
	}

	var maskX, maskY, maskWidth, maskHeight float64

	switch labelPosition {
	case label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight:
		maskX = labelTL.X - 2
		maskY = shapeBox.TopLeft.Y - effectiveStrokeWidth/2
		maskWidth = float64(labelWidth + 4)
		maskHeight = effectiveStrokeWidth

	case label.BorderBottomLeft, label.BorderBottomCenter, label.BorderBottomRight:
		maskX = labelTL.X - 2
		maskY = shapeBox.TopLeft.Y + shapeBox.Height - effectiveStrokeWidth/2
		maskWidth = float64(labelWidth + 4)
		maskHeight = effectiveStrokeWidth

	case label.BorderLeftTop, label.BorderLeftMiddle, label.BorderLeftBottom:
		maskX = shapeBox.TopLeft.X - effectiveStrokeWidth/2
		maskY = labelTL.Y - 2
		maskWidth = effectiveStrokeWidth
		maskHeight = float64(labelHeight + 4)

	case label.BorderRightTop, label.BorderRightMiddle, label.BorderRightBottom:
		maskX = shapeBox.TopLeft.X + shapeBox.Width - effectiveStrokeWidth/2
		maskY = labelTL.Y - 2
		maskWidth = effectiveStrokeWidth
		maskHeight = float64(labelHeight + 4)

	default:
		// never gets here
		return ""
	}

	// In sketch mode, adjust coordinates to account for shape transform
	if shapePos != nil {
		maskX -= shapePos.X
		maskY -= shapePos.Y
	}

	return svg.EmptyElement("rect", svg.FloatAttr("x", maskX), svg.FloatAttr("y", maskY),
		svg.FloatAttr("width", maskWidth), svg.FloatAttr("height", maskHeight), svg.Attr("fill", fill))
}

func openMotionViewport(writer io.Writer, c *d2target.MotionClip) {
	// Identical viewBox and viewport coordinates clip without translating
	// the child. This also avoids document-wide clip IDs in animated SVGs.
	fmt.Fprint(writer, svg.OpenElement("svg",
		svg.IntAttr("x", c.X), svg.IntAttr("y", c.Y), svg.IntAttr("width", c.Width), svg.IntAttr("height", c.Height),
		svg.Attr("viewBox", fmt.Sprintf("%d %d %d %d", c.X, c.Y, c.Width, c.Height)), svg.Attr("overflow", "hidden")))
}

type connectionEffects struct {
	bands         *sequenceMaskBands
	labelID       string
	crossing      crossingEffect
	hideShaft     bool
	skipLabelMask bool
}

func drawJunction(w *objectWriter, c *d2target.Connection, pt *geo.Point, arrow d2target.Arrowhead, theme *d2themes.Theme) {
	if c.StrokeWidth <= 0 {
		return
	}
	el := svgtheme.NewThemableElement("circle", theme)
	el.Cx, el.Cy = pt.X, pt.Y
	el.ClassName = "connection-junction"
	el.Fill = c.Stroke
	el.R = arrow.JunctionRadius(c.StrokeWidth)
	if arrow == d2target.CircleArrowhead {
		el.Fill, el.Stroke = d2target.BG_COLOR, c.Stroke
		el.R -= c.StrokeWidth / 2
		el.AddAttributes(svg.FloatAttr("stroke-width", c.StrokeWidth))
	}
	w.element(el)
}

func drawConnection(writer *objectWriter, markerScope string, effects connectionEffects, source *d2target.Connection, defined map[string]struct{}, idToShape map[string]d2target.Shape, sketch bool, inlineTheme *d2themes.Theme, markdown *markdownRenderer) (labelMask string, _ error) {
	connection := *source
	if connection.IsHiddenSequenceConnection() {
		return "", nil
	}
	connection.ResolveGradientAngles()
	if c := connection.MotionClip; c != nil {
		openMotionViewport(writer, c)
		defer writer.buf.WriteString("</svg>")
	}
	if connection.SequenceRole == "message" && connection.Link != "" && !connection.HasLabel() {
		// With no caption or ordinal, only the painted mark carries the link.
		fmt.Fprint(writer, svg.OpenElement("a", svg.HrefAttributes(connection.Link)...))
		defer writer.buf.WriteString("</a>")
	}
	classes := []string{base64.URLEncoding.EncodeToString([]byte(svg.EscapeText(connection.ID)))}
	classes = append(classes, connection.Classes...)
	opacityStyle := ""
	if connection.Opacity != 1.0 {
		opacityStyle = fmt.Sprintf(" style='opacity:%s'", svg.FormatFloat(connection.Opacity))
	}
	writer.openGroup(classes, opacityStyle)
	srcAdj, dstAdj := connection.ArrowheadAdjustments(idToShape)
	// A round junction straddles the host, even for sketch strokes and
	// dashed lines. Suppress the ordinary end marker for this stroke.
	joinSrc, joinDst := connection.CenteredJunction(false), connection.CenteredJunction(true)
	srcArrow, dstArrow := connection.SrcArrow, connection.DstArrow
	if joinSrc {
		connection.SrcArrow = d2target.NoArrowhead
	}
	if joinDst {
		connection.DstArrow = d2target.NoArrowhead
	}
	iconFill := connection.Stroke
	var gradient *connectionGradient
	var srcMarker, dstMarker d2scene.Matrix
	if color.IsGradient(connection.Stroke) {
		var err error
		gradient, err = newConnectionGradient(writer, &connection, defined)
		if err != nil {
			return "", err
		}
		connection.Stroke = gradient.paint(d2scene.Identity())
		iconFill = svg.LocalIRI(svg.LiteralID(gradient.base.ID))
		if !sketch {
			srcMarker, dstMarker = markerEndpoints(&connection, srcAdj, dstAdj)
		}
	}
	// Sketch arrowheads are drawn as separate paths over the background color.
	transparent := !sketch
	marker := func(arrow d2target.Arrowhead, target bool, placement d2scene.Matrix) []svg.Attribute {
		if arrow == d2target.NoArrowhead || (sketch && gradient != nil) {
			return nil
		}
		position := ""
		if gradient != nil {
			position = fmt.Sprint(placement)
		}
		id := arrowheadMarkerID(markerScope, target, &connection, position, writer.compactMarkerIDs)
		if _, exists := defined[id]; !exists {
			markup := arrowheadMarker(target, id, &connection, inlineTheme, gradient, placement, transparent)
			if markup == "" {
				panic(fmt.Sprintf("received empty arrow head marker for: %#v", connection))
			}
			fmt.Fprint(writer, markup)
			defined[id] = struct{}{}
		}
		attr := "marker-start"
		if target {
			attr = "marker-end"
		}
		return []svg.Attribute{svg.Attr(attr, svg.LocalIRI(svg.LiteralID(id)))}
	}
	markerStart := marker(connection.SrcArrow, false, srcMarker)
	markerEnd := marker(connection.DstArrow, true, dstMarker)

	if pos := connection.GetIconPosition(); pos != nil {
		size := float64(connection.IconSize())
		drawConnectionIcon(writer, &connection, geo.Point{X: pos.X + size/2, Y: pos.Y + size/2}, iconFill, inlineTheme)
	}

	if connection.Language == "" {
		connection.Label = connection.VisualCaption()
	}
	var labelTL, maskTL *geo.Point
	maskWidth, maskHeight := connection.IconSize(), connection.IconSize()
	maskPosition := connection.IconPosition
	if connection.HasLabel() {
		labelTL = connection.GetLabelTopLeft()
		labelTL.X = math.Round(labelTL.X)
		labelTL.Y = math.Round(labelTL.Y)

	}
	if labelTL != nil && !effects.skipLabelMask {
		maskTL = labelTL.Copy()
		maskWidth, maskHeight = connection.LabelWidth, connection.LabelHeight
		if connection.FillOpacity > 0 && connection.FillOpacity < 1 {
			maskTL.X -= 2
			maskWidth += 4
			maskTL.Y -= 1
			maskHeight += 2
		}
		maskPosition = connection.LabelPosition
		if connection.HasStaticIcon() {
			maskWidth += d2target.CONNECTION_ICON_LABEL_GAP + connection.IconSize()
			maskTL.X -= float64(d2target.CONNECTION_ICON_LABEL_GAP + connection.IconSize())
		}
	} else if iconPos := connection.GetIconPosition(); iconPos != nil {
		maskTL = &geo.Point{X: iconPos.X, Y: iconPos.Y}
	}
	if maskTL != nil {
		opacity := 0.75
		if label.FromString(maskPosition).IsOnEdge() {
			opacity = 1
		}
		if p := connection.MotionLabel; p != nil && connection.HasLabel() {
			opacity *= p.Opacity
		}
		labelMask = makeLabelMask(maskTL, maskWidth, maskHeight, opacity)
	}

	// An invisible caption or icon must not erase an unrelated stroke. A
	// visible caption keeps its usual contrast even on a translucent wire.
	if connection.Opacity == 0 {
		labelMask = ""
	} else if effects.bands != nil && maskTL != nil {
		effects.bands.add(maskTL.Y, maskHeight, labelMask)
	}
	path := pathData(&connection, srcAdj, dstAdj)
	// Animated crow's feet keep the moving dashes on the shaft. A solid stub
	// under the arrowhead holds the marker, so the circle and claws stay solid
	// and the dashes stop at the back of the arrowhead instead of running
	// through it to the endpoint.
	var srcStub, dstStub string
	if connection.Animated {
		srcCover := crowsFootCover(connection.SrcArrow, connection.StrokeWidth, sketch)
		dstCover := crowsFootCover(connection.DstArrow, connection.StrokeWidth, sketch)
		if srcCover > 0 || dstCover > 0 {
			cmds := make([]d2target.ConnectionPathCommand, 0, len(connection.Route))
			for cmd := range connection.PathCommands(srcAdj, dstAdj) {
				cmds = append(cmds, cmd)
			}
			middle, srcCmds, dstCmds := d2target.TrimPathEnds(cmds, srcCover, dstCover)
			if len(srcCmds) > 0 || len(dstCmds) > 0 {
				path = serializePath(slices.Values(middle))
				srcStub = serializePath(slices.Values(srcCmds))
				dstStub = serializePath(slices.Values(dstCmds))
			}
		}
	}
	crossing := effects.crossing
	var pathAttrs []svg.Attribute
	if effects.labelID != "" && !crossing.replacesEmptyMask {
		effects.labelID = effects.bands.mask(effects.labelID, &connection)
		pathAttrs = []svg.Attribute{svg.Attr("mask", svg.LocalIRI(svg.LiteralID(effects.labelID)))}
	}
	wrapCrossing := crossing.id != "" && (sketch || (crossing.mask && !crossing.replacesEmptyMask))
	if wrapCrossing {
		fmt.Fprint(writer, svg.OpenElement("g", crossing.attribute()))
	} else if crossing.id != "" {
		pathAttrs = append(pathAttrs, crossing.attribute())
	}

	if sketch {
		out, err := d2sketch.ConnectionWithAttributes(connection, path, pathAttrs)
		if err != nil {
			return "", err
		}
		fmt.Fprint(writer, out)
		writeSolidShaft(writer, &connection, srcStub, inlineTheme, pathAttrs)
		writeSolidShaft(writer, &connection, dstStub, inlineTheme, pathAttrs)

		// render sketch arrowheads separately
		sketchPaint := func(arrow d2target.Arrowhead, target bool, adjustment *geo.Point) string {
			if gradient == nil || arrow == d2target.NoArrowhead {
				return connection.Stroke
			}
			p, degrees := d2sketch.ArrowheadPlacement(connection, target, adjustment)
			return gradient.paint(worldToEndpoint(p, degrees*math.Pi/180))
		}
		arrowPaths, err := d2sketch.ArrowheadsWithPaint(connection, srcAdj, dstAdj,
			sketchPaint(connection.SrcArrow, false, srcAdj), sketchPaint(connection.DstArrow, true, dstAdj))
		if err != nil {
			return "", err
		}
		fmt.Fprint(writer, arrowPaths)
	} else {
		if effects.hideShaft {
			// SVG markers have their own paint. A transparent stroke keeps
			// both the markers and the full per-connection hit target.
			pathAttrs = append(pathAttrs, svg.Attr("stroke-opacity", "0"))
		}
		stroke := func(d, extraStyle string, attrs ...svg.Attribute) {
			pathEl := connectionPath(&connection, d, inlineTheme)
			pathEl.Style += extraStyle
			pathEl.AddAttributes(append(attrs, pathAttrs...)...)
			writer.element(pathEl)
		}
		// Only this connection's own stroke is cut out of its hollow arrowheads.
		hollowID := markerScope + "-ha" + hash(connection.ID, 36)
		hollowMask := hollowArrowheadsMask(hollowID, &connection, srcAdj, dstAdj)
		if hollowMask != "" {
			fmt.Fprint(writer, hollowMask, svg.OpenElement("g", svg.Attr("mask", svg.LocalIRI(svg.LiteralID(hollowID)))))
		}
		dashStart, dashEnd := markerStart, markerEnd
		if srcStub != "" {
			dashStart = nil
		}
		if dstStub != "" {
			dashEnd = nil
		}
		// If connection is animated and bidirectional
		if connection.Animated && (connection.DstArrow == d2target.NoArrowhead) == (connection.SrcArrow == d2target.NoArrowhead) {
			// There is no pure CSS way to animate bidirectional connections in two directions, so we split it up
			path1, path2, err := svg.SplitPath(path, 0.5)
			if err != nil {
				return "", err
			}
			stroke(path1, "animation-direction: reverse;", dashStart...)
			stroke(path2, "", dashEnd...)
		} else {
			stroke(path, "", append(dashStart, dashEnd...)...)
		}
		// Stubs follow the dashes so the marker covers any cap that would
		// otherwise enter the arrowhead. The marker references this solid
		// stroke, so the crow's foot does not inherit the dash pattern.
		writeSolidShaft(writer, &connection, srcStub, inlineTheme, append(markerStart, pathAttrs...))
		writeSolidShaft(writer, &connection, dstStub, inlineTheme, append(markerEnd, pathAttrs...))
		if hollowMask != "" {
			fmt.Fprint(writer, svg.CloseElement("g"))
		}
	}

	if wrapCrossing {
		fmt.Fprint(writer, svg.CloseElement("g"))
	}

	if joinSrc || joinDst {
		connection.SrcArrow, connection.DstArrow = srcArrow, dstArrow
		if joinSrc {
			drawJunction(writer, &connection, connection.Route[0], srcArrow, inlineTheme)
		}
		if joinDst {
			drawJunction(writer, &connection, connection.Route[len(connection.Route)-1], dstArrow, inlineTheme)
		}
	}

	if connection.IconAnimation != nil {
		// Keep moving artwork behind labels on this wire and neighboring wires.
		// The mask stays in board coordinates while each icon follows its path.
		if effects.labelID != "" {
			fmt.Fprint(writer, svg.OpenElement("g", svg.Attr("mask", svg.LocalIRI(svg.LiteralID(effects.labelID)))))
		}
		drawMovingConnectionIcons(writer, markerScope, &connection, idToShape, iconFill, inlineTheme)
		if effects.labelID != "" {
			fmt.Fprint(writer, svg.CloseElement("g"))
		}
	}

	if connection.HasLabel() {
		if p := connection.MotionLabel; p != nil {
			fmt.Fprint(writer, svg.OpenElement("g", svg.FloatAttr("opacity", p.Opacity)))
		}
		richLabelLink := connection.Link != "" && connection.Language != ""
		if richLabelLink {
			fmt.Fprint(writer, svg.OpenElement("a", svg.HrefAttributes(connection.Link)...))
		}
		if (connection.Language == "" || connection.Language == "latex" && connection.SequenceRole == "message") && connection.Fill != color.Empty && connection.Opacity != 0 {
			rectEl := svgtheme.NewThemableElement("rect", inlineTheme)
			if connection.BorderRadius != 0 {
				rectEl.Rx = d2target.DEFAULT_LABEL_FILL_RADIUS
			}
			rectEl.X, rectEl.Y, rectEl.Width, rectEl.Height = connection.LabelFillBounds(labelTL.X, labelTL.Y)
			rectEl.Fill = connection.Fill
			if connection.FillOpacity == d2target.DEFAULT_LABEL_FILL_OPACITY {
				rectEl.ClassName = "edge-label-wash"
			} else if connection.FillOpacity > 0 && connection.FillOpacity < 1 {
				rectEl.Style = "fill-opacity:" + svg.FormatFloat(connection.FillOpacity) + ";"
			}
			writer.element(rectEl)
		}
		if ordinal := connection.RichNumber(); ordinal != "" && !codestyle.IsMessageLabel(&connection) {
			number := svgtheme.NewThemableElement("text", inlineTheme)
			number.X, number.Y = labelTL.X, labelTL.Y+float64(connection.FontSize)
			number.ClassName = "text"
			if strings.EqualFold(connection.FontFamily, "mono") {
				number.ClassName = "text-mono"
			}
			if connection.Bold {
				number.ClassName += "-bold"
			} else if connection.Italic {
				number.ClassName += "-italic"
			}
			number.Style = fmt.Sprintf("font-size:%dpx", connection.FontSize)
			number.Fill = connection.GetFontColor()
			writer.label(number, ordinal, float64(connection.LabelHeight))
			labelTL.X += float64(connection.SequenceNumberWidth)
		}
		if connection.Language == "latex" {
			if d2target.IsSequenceBadge(connection.SequenceNumberStyle) {
				drawSequenceBadge(writer, connection.SequenceBadge(), labelTL, connection.FontFamily, inlineTheme)
				labelTL.X += float64(connection.SequenceNumberWidth)
			}
			gEl, err := latexLabel(connection.Label, labelTL, connection.Color, inlineTheme)
			if err != nil {
				return labelMask, err
			}
			fmt.Fprint(writer, gEl.Render())
		} else if connection.Language == "markdown" || codestyle.IsMessageLabel(&connection) {
			layout, badge, err := markdown.connectionLayout(&connection)
			if err != nil {
				return labelMask, err
			}
			fmt.Fprint(writer, markdown.render(
				layout,
				labelTL.X,
				labelTL.Y,
				connection.LabelWidth,
				connection.LabelHeight,
				connection.GetFontColor(),
				connection.Fill,
				connection.Link != "",
				connection.Underline, connection.UnderlineProgress,
			))
			drawSequenceBadge(writer, badge, labelTL, connection.FontFamily, inlineTheme)
		} else if connection.Language != "" {
			if err := writeCode(writer, connection.Text, labelTL, nil, inlineTheme, markdown); err != nil {
				return labelMask, err
			}
		} else {
			fontClass := textClass(connection.Text)
			if connection.Link != "" {
				fmt.Fprint(writer, svg.OpenElement("a", svg.HrefAttributes(connection.Link)...))
			}
			text := connection.Text
			if d2target.IsSequenceBadge(connection.SequenceNumberStyle) {
				drawSequenceBadge(writer, connection.SequenceBadge(), labelTL, connection.FontFamily, inlineTheme)
				labelTL.X += float64(connection.SequenceNumberWidth)
				text.LabelWidth -= connection.SequenceNumberWidth
			}
			if connection.Label != "" {
				textEl := svgtheme.NewThemableElement("text", inlineTheme)
				textEl.X = labelTL.X + float64(text.LabelWidth)/2
				textEl.Y = labelTL.Y + float64(connection.FontSize)
				textEl.ClassName = fontClass
				textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx", "middle", connection.FontSize)

				if connection.Link != "" {
					textEl.ClassName += " text-underline"
				}
				if connection.UsesLinkColor() {
					textEl.ClassName += " text-link"
				} else {
					textEl.Fill = connection.GetFontColor()
					if strings.Contains(connection.Label, "\n") {
						textEl.Fill = paintInBox(writer, markdown.defined, textEl.Fill, labelTL.X, labelTL.Y, text.LabelWidth, text.LabelHeight)
					}
				}

				if connection.Link != "" {
					// Links have a permanent underline regardless of the authored style.
					writer.label(textEl, connection.Label, float64(connection.LabelHeight))
				} else {
					writer.animatedUnderline(textEl, connection.Label, float64(connection.LabelHeight), connection.UnderlineProgress)
				}
				writer.plainStrike(textEl, text, inlineTheme, connection.UsesLinkColor())
			}

			if connection.Link != "" {
				fmt.Fprintf(writer, "</a>")
			}
		}
		if richLabelLink {
			fmt.Fprint(writer, "</a>")
		}
		if connection.MotionLabel != nil {
			fmt.Fprint(writer, "</g>")
		}
	}

	if connection.SrcLabel != nil && connection.SrcLabel.Label != "" {
		renderArrowheadLabel(writer, &connection, false, inlineTheme, markdown.defined)
	}
	if connection.DstLabel != nil && connection.DstLabel.Label != "" {
		renderArrowheadLabel(writer, &connection, true, inlineTheme, markdown.defined)
	}
	if connection.Tooltip != "" {
		writer.buf.WriteString(`<title>`)
		writer.buf.WriteString(svg.EscapeText(connection.Tooltip))
		writer.buf.WriteString(`</title>`)
	}
	writer.buf.WriteString(`</g>`)
	return
}

func drawSequenceBadge(w *objectWriter, badge *d2target.SequenceBadge, tl *geo.Point, font string, theme *d2themes.Theme) {
	if badge == nil {
		return
	}
	inset := badge.StrokeWidth / 2
	rect := svgtheme.NewThemableElement("rect", theme)
	rect.ClassName = "sequence-number"
	rect.X, rect.Y = tl.X+badge.X+inset, tl.Y+badge.Y+inset
	rect.Width, rect.Height = badge.Width-2*inset, badge.Height-2*inset
	rect.Rx = rect.Height / 2
	rect.Fill = badge.Fill
	if badge.StrokeWidth > 0 {
		rect.Stroke = badge.Ink
		rect.Style = "stroke-width:" + svg.FormatFloat(badge.StrokeWidth)
	}
	w.element(rect)
	if badge.TintOpacity > 0 {
		rect.ClassName, rect.Fill = "", badge.Ink
		rect.Style = "fill-opacity:" + svg.FormatFloat(badge.TintOpacity)
		w.element(rect)
	}
	digit := svgtheme.NewThemableElement("text", theme)
	digit.X, digit.Y = tl.X+badge.X+badge.Width/2, tl.Y+badge.Baseline
	digit.Fill = badge.Ink
	digit.ClassName = "text-bold"
	if strings.EqualFold(font, "mono") {
		digit.ClassName = "text-mono-bold"
	}
	digit.Style = fmt.Sprintf("text-anchor:middle;font-size:%dpx", badge.FontSize)
	w.label(digit, badge.Text, badge.Height)
}

// textClass is the font class of a plain text label.
func textClass(t d2target.Text) string {
	class := "text"
	if strings.EqualFold(t.FontFamily, "mono") {
		class = "text-mono"
	}
	if t.Bold {
		class += "-bold"
	} else if t.Italic {
		class += "-italic"
	}
	if t.Underline {
		class += " text-underline"
	}
	return class
}

// latexLabel renders a LaTeX label as a group translated to tl, without the
// XML declaration and DOCTYPE of the LaTeX renderer's SVG document.
func latexLabel(src string, tl *geo.Point, fontColor string, inlineTheme *d2themes.Theme) (*svgtheme.ThemableElement, error) {
	render, err := d2latex.Render(src)
	if err != nil {
		return nil, err
	}
	render = strings.ReplaceAll(render, `<?xml version="1.0" encoding="UTF-8"?>`, "")
	render = strings.ReplaceAll(render, `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.0//EN" "http://www.w3.org/TR/2001/REC-SVG-20010904/DTD/svg10.dtd">`, "")
	if UsesDefaultStylesheet() {
		render = compactMathJaxGlyphs(render)
	}
	gEl := svgtheme.NewThemableElement("g", inlineTheme)
	gEl.SetTranslate(tl.X, tl.Y)
	gEl.Color = fontColor
	gEl.SetInnerSVG(svg.TrustedFragment(render))
	return gEl, nil
}

// writeCode writes syntax-highlighted code at tl, once for the light and once
// for the dark code theme. A code shape (frame) also gets a background rect
// and padding of half its font size.
func writeCode(writer *objectWriter, text d2target.Text, tl *geo.Point, frame *d2target.Shape, inlineTheme *d2themes.Theme, markdown *markdownRenderer) error {
	lexer := lexers.Get(text.Language)
	if lexer == nil {
		lexer = lexers.Fallback
	}
	textClass := "text-mono"
	var fill string
	if text.CodeFontColor {
		paint := markdown.fillPaint(paintInBox(writer, markdown.defined, text.Color, 0, 0, text.LabelWidth, text.LabelHeight))
		if paint.Class != "" {
			textClass += " " + paint.Class
		}
		fill = paint.Color
	}
	for _, isLight := range []bool{true, false} {
		theme := codestyle.Light
		if !isLight {
			theme = codestyle.Dark
		}
		style := codestyle.Get(theme)
		if style == nil {
			return errors.New(`code snippet style "github" not found`)
		}
		iterator, err := lexer.Tokenise(nil, text.Label)
		if err != nil {
			return err
		}

		svgStyles := styleToSVG(style, text.CodeFontColor)
		class := "light-code"
		if !isLight {
			class = "dark-code"
		}
		var fontSizeStyle string
		if text.FontSize != d2fonts.FONT_SIZE_M {
			fontSizeStyle = fmt.Sprintf(` style="font-size:%v"`, text.FontSize)
		}
		fmt.Fprintf(writer, `<g transform="translate(%s %s)" class="%s"%s>`,
			svg.FormatFloat(tl.X), svg.FormatFloat(tl.Y), class, fontSizeStyle,
		)
		closing := "</g>"
		if frame != nil {
			rectEl := svgtheme.NewThemableElement("rect", inlineTheme)
			box := frame.CodeBlockBounds()
			rectEl.Width, rectEl.Height = box.Width, box.Height
			if frame.SequenceRole != "note" {
				rectEl.Stroke = frame.Stroke
			}
			rectEl.ClassName = "shape"
			rectEl.Style = fmt.Sprintf(`fill:%s;stroke-width:%s;`,
				style.Get(chroma.Background).Background.String(),
				svg.FormatFloat(frame.StrokeWidth),
			)
			writer.element(rectEl)
			// Padding = 0.5em
			padding := float64(frame.FontSize) / 2.
			fmt.Fprintf(writer, `<g transform="translate(%s %s)">`, svg.FormatFloat(padding), svg.FormatFloat(padding))
			closing = "</g></g>"
		}

		lineHeight := textmeasure.CODE_LINE_HEIGHT
		for index, tokens := range chroma.SplitTokensIntoLines(iterator.Tokens()) {
			attrs := []svg.Attribute{svg.Attr("class", textClass), svg.IntAttr("x", 0), svg.Attr("y", svg.FormatFloat(1+float64(index)*lineHeight)+"em")}
			if fill != "" {
				attrs = append(attrs, svg.Attr("fill", fill))
			}
			fmt.Fprint(writer, svg.OpenElement("text", attrs...))
			for _, token := range tokens {
				text := escapeCodeText(token.String())
				attr := styleAttr(svgStyles, token.Type)
				if attr != "" {
					text = fmt.Sprintf("<tspan %s>%s</tspan>", attr, text)
				}
				fmt.Fprint(writer, text)
			}
			fmt.Fprint(writer, "</text>")
		}
		fmt.Fprint(writer, closing)
	}
	return nil
}

func renderArrowheadLabel(writer *objectWriter, connection *d2target.Connection, isDst bool, inlineTheme *d2themes.Theme, defined map[string]struct{}) {
	labelText := connection.SrcLabel
	if isDst {
		labelText = connection.DstLabel
	}
	width := float64(labelText.LabelWidth)
	height := float64(labelText.LabelHeight)
	fontSize := labelText.FontSize
	if fontSize <= 0 {
		fontSize = connection.FontSize
	}

	labelTL := connection.GetArrowheadLabelPosition(isDst)
	opacityOpen := labelText.LabelOpacity != nil && *labelText.LabelOpacity != 1
	if opacityOpen {
		writer.buf.WriteString(svg.OpenElement("g", svg.Attr("style", "opacity:"+svg.FormatFloat(*labelText.LabelOpacity))))
	}

	if labelText.HasEndpointLabelPill() {
		pillEl := svgtheme.NewThemableElement("rect", inlineTheme)
		pillEl.X = labelTL.X
		pillEl.Y = labelTL.Y
		pillEl.Width = width
		pillEl.Height = height
		pillEl.Rx = labelText.EndpointLabelPillRadius(fontSize)
		pillEl.ClassName = "shape"
		if labelText.LabelFill != "" && !strings.EqualFold(labelText.LabelFill, color.None) && !strings.EqualFold(labelText.LabelFill, "transparent") {
			pillEl.Fill = labelText.LabelFill
		} else {
			pillEl.Fill = color.None
		}
		if labelText.HasEndpointLabelStroke() {
			pillEl.Stroke = labelText.LabelStroke
			pillEl.Style = fmt.Sprintf("stroke-width:%s", svg.FormatFloat(labelText.LabelStrokeWidth))
		}
		writer.element(pillEl)
	}

	padX, padY := labelText.EndpointLabelPadding()
	textWidth := labelText.LabelWidth - 2*padX
	textHeight := height - float64(2*padY)

	// svg text is positioned with the center of its baseline
	baselineCenter := geo.Point{
		X: labelTL.X + width/2.,
		Y: labelTL.Y + float64(padY) + float64(fontSize),
	}

	textEl := svgtheme.NewThemableElement("text", inlineTheme)
	textEl.X = baselineCenter.X
	textEl.Y = baselineCenter.Y
	textEl.Fill = d2target.FG_COLOR
	if labelText.Color != "" {
		textEl.Fill = labelText.Color
	}
	if strings.Contains(labelText.Label, "\n") {
		textEl.Fill = paintInBox(writer, defined, textEl.Fill, labelTL.X+float64(padX), labelTL.Y+float64(padY), textWidth, labelText.LabelHeight-2*padY)
	}
	styleText := *labelText
	if styleText.FontFamily == "" {
		styleText.FontFamily = "default"
	}
	textEl.ClassName = textClass(styleText)
	textEl.Style = fmt.Sprintf("text-anchor:middle;font-size:%vpx", fontSize)
	writer.label(textEl, labelText.Label, textHeight)

	if opacityOpen {
		writer.buf.WriteString(`</g>`)
	}
}

func drawOval(writer *objectWriter, tl *geo.Point, width, height float64, fill, fillPattern, fillPatternColor, stroke, style string, double bool, border borderplan.ShapeBorder, theme *d2themes.Theme) {
	el := svgtheme.NewThemableElement("ellipse", theme)
	el.Rx, el.Ry = width/2, height/2
	el.Cx, el.Cy = tl.X+el.Rx, tl.Y+el.Ry
	el.Fill, el.Stroke, el.FillPattern, el.FillPatternColor = fill, stroke, fillPattern, fillPatternColor
	el.ClassName, el.Style = "shape", style
	writer.borderedShape(el, border, nil, "", theme)
	if double {
		el.Rx -= d2target.INNER_BORDER_OFFSET
		el.Ry -= d2target.INNER_BORDER_OFFSET
		el.FillPattern = ""
		el.FillPatternColor = ""
		writer.element(el)
	}
}

func defineShapeGradients(writer io.Writer, source *d2target.Shape, defined map[string]struct{}) {
	shape := *source
	shape.ResolveGradientAngles()
	defineGradientPaint(writer, shape.Fill, defined)
	defineGradientPaint(writer, shape.FillPatternColor, defined)
	defineGradientPaint(writer, shape.Stroke, defined)
	defineGradientPaint(writer, shape.Color, defined)
	defineGradientPaint(writer, shape.LabelFill, defined)
}

func defineGradientPaint(writer io.Writer, paint string, defined map[string]struct{}) {
	if color.IsGradient(paint) {
		if gradient, err := color.ParseGradient(paint); err == nil {
			defineGradient(writer, gradient, defined)
		}
	}
}

func defineGradient(writer io.Writer, gradient color.Gradient, defined map[string]struct{}) {
	if _, ok := defined[gradient.ID]; ok {
		return
	}
	fmt.Fprint(writer, svg.OpenElement("defs"), color.GradientToSVG(gradient), svg.CloseElement("defs"))
	defined[gradient.ID] = struct{}{}
}

func defineShadowFilter(writer io.Writer) {
	fmt.Fprint(writer, `<defs>
	<filter id="shadow-filter" width="200%" height="200%" x="-50%" y="-50%">
		<feGaussianBlur stdDeviation="1.7 " in="SourceGraphic"></feGaussianBlur>
		<feFlood flood-color="#3d4574" flood-opacity="0.4" result="ShadowFeFlood" in="SourceGraphic"></feFlood>
		<feComposite in="ShadowFeFlood" in2="SourceAlpha" operator="in" result="ShadowFeComposite"></feComposite>
		<feOffset dx="3" dy="5" result="ShadowFeOffset" in="ShadowFeComposite"></feOffset>
		<feBlend in="SourceGraphic" in2="ShadowFeOffset" mode="normal" result="ShadowFeBlend"></feBlend>
	</filter>
</defs>`)
}

// pathPoints formats points relative to the shape at pos, each prefixed with cmd.
func pathPoints(cmd string, pos d2target.Point, points ...d2target.Point) []string {
	out := make([]string, len(points))
	for i, p := range points {
		out[i] = fmt.Sprintf("%s%d,%d", cmd, p.X+pos.X, p.Y+pos.Y)
	}
	return out
}

func render3DRect(diagramHash string, targetShape d2target.Shape, inlineTheme *d2themes.Theme) string {
	w, h, o := targetShape.Width, targetShape.Height, d2target.THREE_DEE_OFFSET
	pos := targetShape.Pos
	// draw border all in one path to prevent overlapping sections
	border := pathPoints("M", pos, d2target.Point{X: 0, Y: 0})
	border = append(border, pathPoints("L", pos,
		d2target.Point{X: o, Y: -o},
		d2target.Point{X: w + o, Y: -o},
		d2target.Point{X: w + o, Y: h - o},
		d2target.Point{X: w, Y: h},
		d2target.Point{X: 0, Y: h},
		d2target.Point{X: 0, Y: 0},
		d2target.Point{X: w, Y: 0},
		d2target.Point{X: w, Y: h},
	)...)
	// move to top right to draw last segment without overlapping
	border = append(border, pathPoints("M", pos, d2target.Point{X: w, Y: 0})...)
	border = append(border, pathPoints("L", pos, d2target.Point{X: w + o, Y: -o})...)

	// the main rectangle
	face := svgtheme.NewThemableElement("rect", inlineTheme)
	face.X = float64(pos.X)
	face.Y = float64(pos.Y)
	face.Width = float64(w)
	face.Height = float64(h)

	return render3D(diagramHash, targetShape, inlineTheme, face, border, []d2target.Point{
		{X: 0, Y: 0},
		{X: o, Y: -o},
		{X: w + o, Y: -o},
		{X: w + o, Y: h - o},
		{X: w, Y: h},
		{X: w, Y: 0},
	})
}

func render3DHexagon(diagramHash string, targetShape d2target.Shape, inlineTheme *d2themes.Theme) string {
	scale := func(n int, f float64) int {
		return int(float64(n) * f)
	}
	halfYFactor := 43.6 / 87.3
	w, h, o := targetShape.Width, targetShape.Height, d2target.THREE_DEE_OFFSET
	yo := d2target.THREE_DEE_OFFSET / 2
	pos := targetShape.Pos
	left, right, midY := scale(w, 0.25), scale(w, 0.75), scale(h, halfYFactor)

	// draw border all in one path to prevent overlapping sections
	// start from the top-left
	border := pathPoints("M", pos, d2target.Point{X: left, Y: 0})
	// The following iterates through the sidepoints in clockwise order from top-left, then the main points in clockwise order from bottom-right
	border = append(border, pathPoints("L", pos,
		d2target.Point{X: left + o, Y: -yo},
		d2target.Point{X: right + o, Y: -yo},
		d2target.Point{X: w + o, Y: midY - yo},
		d2target.Point{X: right + o, Y: h - yo},
		d2target.Point{X: right, Y: h},
		d2target.Point{X: left, Y: h},
		d2target.Point{X: 0, Y: midY},
		d2target.Point{X: left, Y: 0},
		d2target.Point{X: right, Y: 0},
		d2target.Point{X: w, Y: midY},
		d2target.Point{X: right, Y: h},
	)...)
	for _, v := range []d2target.Point{{X: right, Y: 0}, {X: w, Y: midY}, {X: right, Y: h}} {
		border = append(border, pathPoints("M", pos, v)...)
		border = append(border, pathPoints("L", pos, d2target.Point{X: v.X + o, Y: v.Y - yo})...)
	}

	// the main hexagon
	face := svgtheme.NewThemableElement("polygon", inlineTheme)
	face.X = float64(pos.X)
	face.Y = float64(pos.Y)
	face.Points = strings.Join(pathPoints("", pos,
		d2target.Point{X: left, Y: 0},
		d2target.Point{X: right, Y: 0},
		d2target.Point{X: w, Y: midY},
		d2target.Point{X: right, Y: h},
		d2target.Point{X: left, Y: h},
		d2target.Point{X: 0, Y: midY},
	), " ")

	return render3D(diagramHash, targetShape, inlineTheme, face, border, []d2target.Point{
		{X: left + o, Y: -yo},
		{X: right + o, Y: -yo},
		{X: w + o, Y: midY - yo},
		{X: right + o, Y: h - yo},
		{X: right, Y: h},
		{X: w, Y: midY},
		{X: right, Y: 0},
		{X: left, Y: 0},
	})
}

// render3D draws a 3D shape: its face and its sides in a darker color, both
// without stroke and cut by a mask of the border, which is drawn on top in
// one path. border holds path commands; sides holds polygon points relative
// to the shape.
func render3D(diagramHash string, targetShape d2target.Shape, inlineTheme *d2themes.Theme, face *svgtheme.ThemableElement, border []string, sides []d2target.Point) string {
	fill, stroke := svgtheme.ShapeTheme(targetShape)
	style := targetShape.CSSStyle()

	borderEl := svgtheme.NewThemableElement("path", inlineTheme)
	borderEl.D = strings.Join(border, " ")
	borderEl.Fill = color.None
	borderEl.Stroke = stroke
	borderEl.Style = style

	// create mask from border stroke, to cut away from the shape fills
	maskID := svg.ScopedID("border-mask-"+diagramHash+"-", targetShape.ID, "")
	borderMask := strings.Join([]string{
		svg.OpenElement("defs") + svg.OpenElement("mask",
			svg.Attr("id", maskID.String()),
			svg.Attr("maskUnits", "userSpaceOnUse"),
			svg.IntAttr("x", targetShape.Pos.X),
			svg.IntAttr("y", targetShape.Pos.Y-d2target.THREE_DEE_OFFSET),
			svg.IntAttr("width", targetShape.Width+d2target.THREE_DEE_OFFSET),
			svg.IntAttr("height", targetShape.Height+d2target.THREE_DEE_OFFSET),
		),
		svg.OpenElement("rect",
			svg.IntAttr("x", targetShape.Pos.X),
			svg.IntAttr("y", targetShape.Pos.Y-d2target.THREE_DEE_OFFSET),
			svg.IntAttr("width", targetShape.Width+d2target.THREE_DEE_OFFSET),
			svg.IntAttr("height", targetShape.Height+d2target.THREE_DEE_OFFSET),
			svg.Attr("fill", "white"),
		) + svg.CloseElement("rect"),
		svg.EmptyElement("path",
			svg.Attr("d", strings.Join(border, "")),
			svg.Attr("style", style+";stroke:#000;fill:none;opacity:1;"),
		) + svg.CloseElement("mask") + svg.CloseElement("defs"),
	}, "\n")
	face.SetMaskID(maskID)
	face.Fill = fill
	face.FillPattern = targetShape.FillPattern
	face.FillPatternColor = targetShape.FillPatternColor
	face.Stroke = color.None
	face.Style = style

	// TODO make darker color part of the theme? or just keep this bypass
	darkerColor, err := color.Darken(targetShape.Fill)
	if err != nil {
		darkerColor = targetShape.Fill
	}
	sideEl := svgtheme.NewThemableElement("polygon", inlineTheme)
	sideEl.Fill = darkerColor
	sideEl.Points = strings.Join(pathPoints("", targetShape.Pos, sides...), " ")
	sideEl.SetMaskID(maskID)
	sideEl.Style = style

	return borderMask + face.Render() + sideEl.Render() + borderEl.Render()
}

func motionTranslation(p *geo.Point) svg.Attribute {
	return svg.Attr("transform", "translate("+svg.FormatFloat(p.X)+" "+svg.FormatFloat(p.Y)+")")
}

// The shared mask is in world coordinates. A moving group needs the same
// holes mapped into its own coordinates before the group translation applies.
func borderMaskID(shape *d2target.Shape, hash string) string {
	if p := shape.MotionOffset; p != nil && (p.X != 0 || p.Y != 0) && hasBorderLabel(shape) {
		return hash + "-moving-border-" + svg.SVGID(shape.ID)
	}
	return hash
}

func openShapeLink(writer *objectWriter, targetShape *d2target.Shape, extra ...svg.Attribute) string {
	if targetShape.Link == "" {
		return ""
	}
	attrs := svg.HrefAttributes(targetShape.Link)
	fmt.Fprint(writer, svg.OpenElement("a", append(attrs, extra...)...))
	return "</a>"
}

func openShapeGroup(writer *objectWriter, targetShape *d2target.Shape) string {
	closingTag := "</g>"
	classes := []string{base64.URLEncoding.EncodeToString([]byte(svg.EscapeText(targetShape.ID)))}
	if targetShape.Animated {
		classes = append(classes, "animated-shape")
	}
	classes = append(classes, targetShape.Classes...)
	opacityStyle := ""
	if targetShape.Opacity != 1.0 {
		opacityStyle = fmt.Sprintf(" style='opacity:%s'", svg.FormatFloat(targetShape.Opacity))
	}
	if p := targetShape.MotionOffset; p != nil && (p.X != 0 || p.Y != 0) {
		if targetShape.Animated || len(targetShape.Classes) > 0 {
			// A class can supply its own CSS transform, including shapeappear.
			// Compose the position outside that independently animated group.
			fmt.Fprint(writer, svg.OpenElement("g", motionTranslation(p)))
			closingTag = "</g>" + closingTag
			writer.openGroup(classes, opacityStyle)
		} else {
			writer.openGroup(classes, opacityStyle, motionTranslation(p))
		}
	} else {
		writer.openGroup(classes, opacityStyle)
	}
	return closingTag
}

func drawShape(writer *objectWriter, appendixWriter io.Writer, captions *bytes.Buffer, diagramHash, resourceHash string, source *d2target.Shape, borders borderplan.ShapeBorderPlan, sketch bool, inlineTheme *d2themes.Theme, markdown *markdownRenderer) (labelMask string, err error) {
	targetShape := *source
	if targetShape.IsHiddenSequenceShape() {
		return "", nil
	}
	targetShape.ResolveSequenceFrameFill()
	targetShape.ResolveGradientAngles()
	if c := targetShape.MotionClip; c != nil {
		openMotionViewport(writer, c)
		defer writer.buf.WriteString("</svg>")
	}
	var linkAttrs []svg.Attribute
	if captions != nil && targetShape.Link != "" {
		// The frame remains the single accessible link when its visible label
		// is painted in a separate, pointer-clickable foreground layer.
		linkAttrs = []svg.Attribute{svg.Attr("aria-label", targetShape.Label)}
	}
	closeLink := openShapeLink(writer, &targetShape, linkAttrs...)
	targetShape.Label = targetShape.VisualLabel()
	// this clipPath must be defined outside `g` element
	if targetShape.BorderRadius != 0 && (targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable) {
		fmt.Fprint(writer, clipPathForBorderRadius(resourceHash, targetShape))
	}
	var iconClipPathID svg.ID
	if targetShape.IconBorderRadius != 0 && (targetShape.Type == d2target.ShapeImage) {
		// Set the icon's border-radius to half of it's smaller dimension in case it exceeds that
		// https://www.w3.org/Style/CSS/Tracker/issues/29?changelog
		targetShape.IconBorderRadius = min(targetShape.IconBorderRadius, min(targetShape.Width, targetShape.Height)/2)
		iconClipPathID = svg.LiteralID(fmt.Sprintf("%v-%v-icon", resourceHash, svg.SVGID(targetShape.ID)))
		fmt.Fprint(writer, applyIconBorderRadius(iconClipPathID, &targetShape))
	}
	closingTag := openShapeGroup(writer, &targetShape) + closeLink
	tl := geo.NewPoint(float64(targetShape.Pos.X), float64(targetShape.Pos.Y))
	width := float64(targetShape.Width)
	height := float64(targetShape.Height)
	fill, stroke := svgtheme.ShapeTheme(targetShape)
	style := targetShape.CSSStyle()
	s := targetShape.Geometry()

	writer.buf.WriteString(`<g class="shape`)
	if targetShape.Blend {
		writer.classes("blend")
		writer.buf.WriteString(" blend")
	}
	writer.buf.WriteByte('"')
	if targetShape.Shadow {
		switch targetShape.Type {
		case d2target.ShapeText, d2target.ShapeCode, d2target.ShapeClass, d2target.ShapeSQLTable:
		default:
			writer.buf.WriteString(` filter="url(#shadow-filter)"`)
		}
	}
	writer.buf.WriteByte('>')

	var multipleTL *geo.Point
	if targetShape.Multiple {
		multipleTL = tl.AddVector(multipleOffset)
	}

	borderLabelMask := hasBorderLabel(&targetShape)
	maskHash := borderMaskID(&targetShape, resourceHash)
	if targetShape.HasSequenceFrameTitle() {
		maskHash = resourceHash + "-frame-" + svg.SVGID(targetShape.ID)
		backing, gap := targetShape.SequenceFrameMask(sketch)
		writer.buf.WriteString(svg.OpenElement("mask", svg.Attr("id", maskHash)))
		writeRect := func(r geo.Box, fill string) {
			if sketch {
				// Sketch rectangle paths are translated to the frame origin.
				r.TopLeft.X -= tl.X
				r.TopLeft.Y -= tl.Y
			}
			writer.buf.WriteString(svg.EmptyElement("rect", svg.FloatAttr("x", r.TopLeft.X), svg.FloatAttr("y", r.TopLeft.Y),
				svg.FloatAttr("width", r.Width), svg.FloatAttr("height", r.Height), svg.Attr("fill", fill)))
		}
		writeRect(backing, "white")
		writeRect(gap.Box, "black")
		writer.buf.WriteString(svg.CloseElement("mask"))
	}
	switch targetShape.Type {
	case d2target.ShapeClass, d2target.ShapeSQLTable:
		isClass := targetShape.Type == d2target.ShapeClass
		if sketch {
			sketchTable := d2sketch.Table
			if isClass {
				sketchTable = d2sketch.Class
			}
			if err := writer.sketch(sketchTable(targetShape)); err != nil {
				return "", err
			}
		} else if isClass {
			drawClass(writer, resourceHash, targetShape, borders[0], inlineTheme, markdown.defined)
		} else {
			drawTable(writer, resourceHash, targetShape, borders[0], inlineTheme, markdown.defined)
		}
		err := addAppendixItems(appendixWriter, diagramHash, &targetShape, s, markdown)
		if err != nil {
			return "", err
		}
		writer.buf.WriteString(`</g>`)
		writer.buf.WriteString(closingTag)
		return labelMask, nil
	case d2target.ShapeOval:
		sketchOval := d2sketch.Oval
		if targetShape.DoubleBorder {
			sketchOval = d2sketch.DoubleOval
		}
		if targetShape.Multiple {
			drawOval(writer, multipleTL, width, height, fill, "", "", stroke, style, targetShape.DoubleBorder, borderplan.ShapeBorder{}, inlineTheme)
		}
		if sketch {
			if err := writer.sketch(sketchOval(targetShape, maskHash)); err != nil {
				return "", err
			}
		} else {
			drawOval(writer, tl, width, height, fill, targetShape.FillPattern, targetShape.FillPatternColor, stroke, style, targetShape.DoubleBorder, borders[0], inlineTheme)
		}

	case d2target.ShapeImage:
		el := svgtheme.NewThemableElement("image", inlineTheme)
		el.X = float64(targetShape.Pos.X)
		el.Y = float64(targetShape.Pos.Y)
		el.Width = float64(targetShape.Width)
		el.Height = float64(targetShape.Height)
		el.Href = targetShape.Icon.String()
		el.Fill = fill
		el.Stroke = stroke
		el.Style = style
		if targetShape.ImageFit != "" || targetShape.ImagePosition != "" {
			if err := appendFittedShapeImage(writer, el, targetShape, iconClipPathID); err != nil {
				return "", err
			}
		} else {
			if targetShape.IconBorderRadius != 0 {
				el.SetClipPathID(iconClipPathID)
			}
			fmt.Fprint(writer, el.Render())
		}

	// TODO should standardize "" to rectangle
	case d2target.ShapeRectangle, d2target.ShapeSequenceDiagram, d2target.ShapeSequenceDiagramV2, d2target.ShapeSequenceDiagramEdgeGroup, d2target.ShapeSequenceDiagramActorGroup, d2target.ShapeSequenceDiagramActor, d2target.ShapeHierarchy, "":
		if !sketch && targetShape.DrawingOutline() {
			body := svgtheme.NewThemableElement("rect", inlineTheme)
			body.X, body.Y, body.Width, body.Height = tl.X, tl.Y, width, height
			body.Fill, body.Stroke = fill, "none"
			if targetShape.BorderRadius != 0 {
				body.Rx = float64(targetShape.BorderRadius)
			}
			writer.element(body)
			points := targetShape.DrawnOutline()
			if len(points) > 0 {
				var d strings.Builder
				for i, p := range points {
					if i == 0 {
						d.WriteString("M ")
					} else {
						d.WriteString(" L ")
					}
					d.WriteString(svg.FormatFloat(p.X))
					d.WriteByte(' ')
					d.WriteString(svg.FormatFloat(p.Y))
				}
				line := svgtheme.NewThemableElement("path", inlineTheme)
				line.D, line.Fill, line.Stroke, line.Style = d.String(), "none", stroke, style
				writer.element(line)
			}
			break
		}
		if targetShape.ThreeDee {
			fmt.Fprint(writer, render3DRect(resourceHash, targetShape, inlineTheme))
			break
		}
		borderRadius := math.MaxFloat64
		if targetShape.BorderRadius != 0 {
			borderRadius = float64(targetShape.BorderRadius)
		}
		// rect is the shape's rectangle moved by (dx, dy) and shrunk by inset on every side.
		rect := func(dx, dy, inset int, fill, fillPattern, fillPatternColor string) *svgtheme.ThemableElement {
			el := svgtheme.NewThemableElement("rect", inlineTheme)
			el.X = float64(targetShape.Pos.X + dx + inset)
			el.Y = float64(targetShape.Pos.Y + dy + inset)
			el.Width = float64(targetShape.Width - 2*inset)
			el.Height = float64(targetShape.Height - 2*inset)
			el.Fill, el.FillPattern, el.FillPatternColor, el.Stroke, el.Style, el.Rx = fill, fillPattern, fillPatternColor, stroke, style, borderRadius
			return el
		}
		double := targetShape.DoubleBorder
		if targetShape.Multiple {
			// Only a double-bordered copy repeats the fill pattern.
			pattern, patternColor := "", ""
			if double {
				pattern, patternColor = targetShape.FillPattern, targetShape.FillPatternColor
			}
			writer.element(rect(10, -10, 0, fill, pattern, patternColor))
			if double {
				writer.element(rect(10, -10, d2target.INNER_BORDER_OFFSET, fill, "", ""))
			}
		}
		if sketch {
			sketchRect := d2sketch.Rect
			if double {
				sketchRect = d2sketch.DoubleRect
			}
			if err := writer.sketch(sketchRect(targetShape, maskHash)); err != nil {
				return "", err
			}
			break
		}
		el := rect(0, 0, 0, fill, targetShape.FillPattern, targetShape.FillPatternColor)
		if !double && borderLabelMask {
			el.SetMaskID(svg.LiteralID(maskHash))
		}
		writer.borderedShape(el, borders[0], &targetShape, resourceHash, inlineTheme)
		if double {
			writer.element(rect(0, 0, d2target.INNER_BORDER_OFFSET, "transparent", "", ""))
		}
	case d2target.ShapeText:
		if targetShape.SequenceRole == "delete" {
			el := svgtheme.NewThemableElement("path", inlineTheme)
			el.D = shapePathData(targetShape.SequenceDeletePath())
			el.Fill, el.Stroke = color.None, stroke
			el.Style = style + "stroke-linecap:round"
			writer.element(el)
		}
	case d2target.ShapeCode:
	case d2target.ShapeHexagon:
		if targetShape.ThreeDee {
			fmt.Fprint(writer, render3DHexagon(resourceHash, targetShape, inlineTheme))
			break
		}
		// Hexagons do not mask border labels.
		borderLabelMask = false
		fallthrough
	default:
		el := svgtheme.NewThemableElement("path", inlineTheme)
		el.Fill = fill
		el.Stroke = stroke
		el.Style = style
		if targetShape.Multiple {
			writer.paths(el, shape.NewShape(s.GetType(), geo.NewBox(multipleTL, width, height)).GetSVGPathData())
		}
		if sketch {
			if err := writer.sketch(d2sketch.Paths(targetShape, maskHash, s.GetSVGPathData())); err != nil {
				return "", err
			}
			break
		}
		el.FillPattern = targetShape.FillPattern
		el.FillPatternColor = targetShape.FillPatternColor
		if borderLabelMask {
			el.SetMaskID(svg.LiteralID(maskHash))
		}
		for i, d := range s.GetSVGPathData() {
			// Each contour keeps its own fill and overlay in the original order.
			el.D = d
			writer.borderedShape(el, borders[i], nil, "", inlineTheme)
		}
	}

	// // to examine shape's innerBox
	// innerBox := s.GetInnerBox()
	// el := svgtheme.NewThemableElement("rect", inlineTheme)
	// el.X = float64(innerBox.TopLeft.X)
	// el.Y = float64(innerBox.TopLeft.Y)
	// el.Width = float64(innerBox.Width)
	// el.Height = float64(innerBox.Height)
	// el.Style = "fill:rgba(255,0,0,0.5);"
	// fmt.Fprint(writer, el.Render())

	// Closes the class=shape
	writer.buf.WriteString(`</g>`)

	var titleIcon string
	if targetShape.Icon != nil && targetShape.Type != d2target.ShapeImage && targetShape.Opacity != 0 {
		icon := targetShape.IconBounds(s)
		tl := icon.TopLeft
		iconSize := int(icon.Width)

		attributes := []svg.Attribute{
			svg.Attr("href", targetShape.Icon.String()),
			svg.FloatAttr("x", tl.X),
			svg.FloatAttr("y", tl.Y),
			svg.IntAttr("width", iconSize),
			svg.IntAttr("height", iconSize),
		}
		if targetShape.IconBorderRadius != 0 {
			attributes = append(attributes, svg.Attr("clip-path", fmt.Sprintf("inset(0 round %dpx)", targetShape.IconBorderRadius)))
		}
		image := svg.EmptyElement("image", attributes...)
		if targetShape.HasSequenceTitleIcon() && targetShape.Label != "" && targetShape.LabelFill != "" {
			titleIcon = image // Paint above the tab fill on the caption layer.
		} else {
			fmt.Fprint(writer, image)
		}
	}

	if targetShape.Label != "" && targetShape.Opacity != 0 {
		bodyWriter := writer
		var closeCaption string
		if captions != nil {
			writer = &objectWriter{buf: captions}
			if c := targetShape.MotionClip; c != nil {
				openMotionViewport(writer, c)
				closeCaption = "</svg>"
			}
			closeCaption = openShapeLink(writer, &targetShape, svg.Attr("tabindex", "-1"), svg.Attr("aria-hidden", "true")) + closeCaption
			closeCaption = openShapeGroup(writer, &targetShape) + closeCaption
		}
		labelPosition := label.FromString(targetShape.LabelPosition)
		// The foreignObject Markdown renderer historically defaulted an unset
		// label position to the middle of the shape. Keep that behavior when the
		// native label viewport is smaller than an explicitly sized shape.
		if targetShape.Language == "markdown" && labelPosition == label.Unset {
			labelPosition = label.InsideMiddleCenter
		}
		box := targetShape.LabelBox(labelPosition, s)
		labelTL := targetShape.LabelTopLeft(labelPosition, box)
		if targetShape.LabelFill != "" && (targetShape.Language == "" || targetShape.SequenceRole == "group") {
			tab := targetShape.LabelFillBox(labelTL)
			rect := svgtheme.NewThemableElement("rect", inlineTheme)
			rect.X, rect.Y = tab.TopLeft.X, tab.TopLeft.Y
			rect.Width, rect.Height = tab.Width, tab.Height
			rect.Fill = targetShape.LabelFill
			writer.element(rect)
		}
		if titleIcon != "" {
			fmt.Fprint(writer, titleIcon)
		}
		if labelPosition.IsBorder() && !targetShape.HasSequenceFrameTitle() {
			if sketch {
				labelMask = makeBorderLabelMask(labelPosition, labelTL, targetShape.LabelWidth, targetShape.LabelHeight, box, targetShape.StrokeWidth, 1.0, tl)
			} else {
				labelMask = makeBorderLabelMask(labelPosition, labelTL, targetShape.LabelWidth, targetShape.LabelHeight, box, targetShape.StrokeWidth, 1.0, nil)
			}
		}

		fontClass := textClass(targetShape.Text)

		if targetShape.Language == "latex" {
			// LaTeX labels default to the middle of the shape.
			labelPosition := label.FromString(targetShape.LabelPosition)
			if labelPosition == label.Unset {
				labelPosition = label.InsideMiddleCenter
			}
			var box *geo.Box
			if labelPosition.IsOutside() {
				box = s.GetBox()
			} else {
				box = targetShape.InsideLabelBox(s, labelPosition)
			}
			latexTL := targetShape.LabelTopLeft(labelPosition, box)
			gEl, err := latexLabel(targetShape.Label, latexTL, targetShape.GetFontColor(), inlineTheme)
			if err != nil {
				return labelMask, err
			}
			if targetShape.MotionScale != 0 {
				gEl.Transform += fmt.Sprintf(" scale(%s)", svg.FormatFloat(targetShape.MotionScale))
			}
			fmt.Fprint(writer, gEl.Render())
		} else if targetShape.Language == "markdown" {
			layout, err := markdown.layout(targetShape.Label, targetShape.FontFamily, targetShape.FontSize, targetShape.MarkdownStrike)
			if err != nil {
				return labelMask, err
			}
			fmt.Fprint(writer, markdown.render(
				layout,
				labelTL.X,
				labelTL.Y,
				targetShape.LabelWidth,
				targetShape.LabelHeight,
				targetShape.GetFontColor(),
				d2sketch.MarkdownBackground(targetShape, sketch),
				targetShape.Link != "",
				targetShape.Underline, targetShape.UnderlineProgress,
			))
		} else if targetShape.Language != "" {
			if targetShape.PortMarker != "" {
				if err := writeCode(writer, targetShape.Text, labelTL, nil, inlineTheme, markdown); err != nil {
					return labelMask, err
				}
			} else {
				origin := targetShape.CodeBlockBounds().TopLeft
				if err := writeCode(writer, targetShape.Text, origin, &targetShape, inlineTheme, markdown); err != nil {
					return labelMask, err
				}
			}
		} else {
			textEl := svgtheme.NewThemableElement("text", inlineTheme)
			textEl.X = labelTL.X + float64(targetShape.LabelWidth)/2
			// text is vertically positioned at its baseline which is at labelTL+FontSize
			textEl.Y = labelTL.Y + float64(targetShape.FontSize)
			textEl.Fill = targetShape.GetFontColor()
			if strings.Contains(targetShape.Label, "\n") {
				textEl.Fill = paintInBox(writer, markdown.defined, textEl.Fill, labelTL.X, labelTL.Y, targetShape.LabelWidth, targetShape.LabelHeight)
			}
			textEl.ClassName = fontClass
			textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx", "middle", targetShape.FontSize)
			writer.animatedUnderline(textEl, targetShape.Label, float64(targetShape.LabelHeight), targetShape.UnderlineProgress)
			writer.plainStrike(textEl, targetShape.Text, inlineTheme, false)
		}
		if captions != nil {
			writer.buf.WriteString(closeCaption)
			writer = bodyWriter
		}
	}
	if targetShape.Tooltip != "" && targetShape.TooltipPosition == "" {
		fmt.Fprintf(writer, `<title>%s</title>`,
			svg.EscapeText(targetShape.Tooltip),
		)
	}
	err = addAppendixItems(appendixWriter, diagramHash, &targetShape, s, markdown)
	if err != nil {
		return "", err
	}

	writer.buf.WriteString(closingTag)
	if strip := borders[0].Region; strip != nil {
		writer.rectBorderRegion(strip, stroke, style, targetShape.Classes, inlineTheme)
	}
	return labelMask, nil
}

func applyIconBorderRadius(clipPathID svg.ID, shape *d2target.Shape) string {
	box := geo.NewBox(
		geo.NewPoint(float64(shape.Pos.X), float64(shape.Pos.Y)),
		float64(shape.Width),
		float64(shape.Height),
	)
	topX, topY := box.TopLeft.X+box.Width, box.TopLeft.Y

	out := svg.OpenElement("clipPath", svg.Attr("id", clipPathID.String()))
	out += fmt.Sprintf(`<path d="M %s %s L %s %s S %s %s %s %s `, svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y+float64(shape.IconBorderRadius)), svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y+float64(shape.IconBorderRadius)), svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y), svg.FormatFloat(box.TopLeft.X+float64(shape.IconBorderRadius)), svg.FormatFloat(box.TopLeft.Y))
	out += fmt.Sprintf(`L %s %s L %s %s `, svg.FormatFloat(box.TopLeft.X+box.Width-float64(shape.IconBorderRadius)), svg.FormatFloat(box.TopLeft.Y), svg.FormatFloat(topX-float64(shape.IconBorderRadius)), svg.FormatFloat(topY))

	out += fmt.Sprintf(`S %s %s %s %s `, svg.FormatFloat(topX), svg.FormatFloat(topY), svg.FormatFloat(topX), svg.FormatFloat(topY+float64(shape.IconBorderRadius)))
	out += fmt.Sprintf(`L %s %s `, svg.FormatFloat(topX), svg.FormatFloat(topY+box.Height-float64(shape.IconBorderRadius)))
	out += fmt.Sprintf(`S %s  %s %s %s `, svg.FormatFloat(topX), svg.FormatFloat(topY+box.Height), svg.FormatFloat(topX-float64(shape.IconBorderRadius)), svg.FormatFloat(topY+box.Height))
	out += fmt.Sprintf(`L %s %s `, svg.FormatFloat(box.TopLeft.X+float64(shape.IconBorderRadius)), svg.FormatFloat(box.TopLeft.Y+box.Height))
	out += fmt.Sprintf(`S %s %s %s %s`, svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y+box.Height), svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y+box.Height-float64(shape.IconBorderRadius)))
	out += fmt.Sprintf(`L %s %s`, svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y+float64(shape.IconBorderRadius)))
	out += fmt.Sprintf(`Z %s %s" `, svg.FormatFloat(box.TopLeft.X), svg.FormatFloat(box.TopLeft.Y))
	return out + `fill="none" /> </clipPath>`
}

func addAppendixItems(writer io.Writer, diagramHash string, targetShape *d2target.Shape, s shape.Shape, markdown *markdownRenderer) error {
	var p1, p2 *geo.Point
	if targetShape.Tooltip != "" || targetShape.Link != "" {
		if c := targetShape.MotionClip; c != nil {
			openMotionViewport(writer, c)
			defer fmt.Fprint(writer, "</svg>")
		}
		if p := targetShape.MotionOffset; p != nil && (p.X != 0 || p.Y != 0) {
			fmt.Fprint(writer, svg.OpenElement("g", motionTranslation(p)))
			defer fmt.Fprint(writer, "</g>")
		}
		if targetShape.Opacity != 1 {
			fmt.Fprint(writer, svg.OpenElement("g", svg.Attr("opacity", svg.FormatFloat(targetShape.Opacity))))
			defer fmt.Fprint(writer, "</g>")
		}
		if tip, link, ok := targetShape.SequenceAppendixCenters(); ok {
			p1 = geo.NewPoint(float64(tip.X), float64(tip.Y))
			p2 = geo.NewPoint(float64(link.X), float64(link.Y))
		} else {
			bothIcons := targetShape.Tooltip != "" && targetShape.Link != ""
			corner := geo.NewPoint(float64(targetShape.Pos.X+targetShape.Width), float64(targetShape.Pos.Y))
			center := geo.NewPoint(
				float64(targetShape.Pos.X)+float64(targetShape.Width)/2.,
				float64(targetShape.Pos.Y)+float64(targetShape.Height)/2.,
			)
			offset := geo.Vector{-2 * appendixIconRadius, 0}
			var leftOnShape bool
			switch s.GetType() {
			case shape.STEP_TYPE, shape.HEXAGON_TYPE, shape.QUEUE_TYPE, shape.PAGE_TYPE:
				// trace straight left for these
				center.Y = float64(targetShape.Pos.Y)
			case shape.PACKAGE_TYPE:
				// trace straight down
				center.X = float64(targetShape.Pos.X + targetShape.Width)
			case shape.CIRCLE_TYPE, shape.OVAL_TYPE, shape.DIAMOND_TYPE,
				shape.PERSON_TYPE, shape.CLOUD_TYPE, shape.CYLINDER_TYPE:
				if bothIcons {
					leftOnShape = true
					corner = corner.AddVector(offset)
				}
			}
			v1 := center.VectorTo(corner)
			p1 = shape.TraceToShapeBorder(s, corner, corner.AddVector(v1))
			if bothIcons {
				if leftOnShape {
					// these shapes should have p1 on shape border
					p2 = p1.AddVector(offset.Reverse())
					p1, p2 = p2, p1
				} else {
					p2 = p1.AddVector(offset)
				}
			}
		}
	}

	if targetShape.Tooltip != "" {
		if targetShape.TooltipPosition != "" {
			tt, err := renderPositionedTooltip(targetShape, targetShape.TooltipPosition, markdown)
			if err != nil {
				return err
			}
			fmt.Fprint(writer, tt)
		} else {
			x := int(math.Ceil(p1.X))
			y := int(math.Ceil(p1.Y))

			fmt.Fprintf(writer, `<g transform="translate(%d %d)" class="appendix-icon"><title>%s</title>%s</g>`,
				x-appendixIconRadius,
				y-appendixIconRadius,
				svg.EscapeText(targetShape.Tooltip),
				fmt.Sprintf(svgassets.TooltipIcon, diagramHash, svg.SVGID(targetShape.ID)),
			)
			if err := addFocusTooltip(targetShape, x, y, markdown); err != nil {
				return err
			}
		}
	}
	if targetShape.Link != "" {
		if targetShape.SequenceRole != "" {
			// The badge is painted separately, outside the shape's link.
			// Let it follow the same destination without a second tab stop.
			attrs := append(svg.HrefAttributes(targetShape.Link), svg.Attr("tabindex", "-1"), svg.Attr("aria-hidden", "true"))
			fmt.Fprint(writer, svg.OpenElement("a", attrs...))
			defer fmt.Fprint(writer, "</a>")
		}
		if p2 == nil {
			p2 = p1
		}
		x := int(math.Ceil(p2.X))
		y := int(math.Ceil(p2.Y))
		fmt.Fprintf(writer, `<g transform="translate(%d %d)" class="appendix-icon">%s</g>`,
			x-appendixIconRadius,
			y-appendixIconRadius,
			fmt.Sprintf(svgassets.LinkIcon, diagramHash, svg.SVGID(targetShape.ID)),
		)
	}
	return nil
}

func calculateTooltipPosition(targetShape *d2target.Shape, tooltipPosition string, tooltipWidth, tooltipHeight int) (x, y float64, tailDirection string, tailX, tailY float64) {
	shapeX := float64(targetShape.Pos.X)
	shapeY := float64(targetShape.Pos.Y)
	shapeWidth := float64(targetShape.Width)
	shapeHeight := float64(targetShape.Height)

	x, y = d2target.CalculateTooltipPosition(shapeX, shapeY, shapeWidth, shapeHeight, tooltipWidth, tooltipHeight, tooltipPosition)

	switch tooltipPosition {
	case "top-left":
		tailDirection = "bottom"
		tailX = 20
		tailY = float64(tooltipHeight)
	case "top-center":
		tailDirection = "bottom"
		tailX = float64(tooltipWidth) / 2
		tailY = float64(tooltipHeight)
	case "top-right":
		tailDirection = "bottom"
		tailX = float64(tooltipWidth) - 20
		tailY = float64(tooltipHeight)
	case "center-left":
		tailDirection = "right"
		tailX = float64(tooltipWidth)
		tailY = float64(tooltipHeight) / 2
	case "center-right":
		tailDirection = "left"
		tailX = 0
		tailY = float64(tooltipHeight) / 2
	case "bottom-left":
		tailDirection = "top"
		tailX = 20
		tailY = 0
	case "bottom-center":
		tailDirection = "top"
		tailX = float64(tooltipWidth) / 2
		tailY = 0
	case "bottom-right":
		tailDirection = "top"
		tailX = float64(tooltipWidth) - 20
		tailY = 0
	default:
		tailDirection = "bottom"
		tailX = float64(tooltipWidth) / 2
		tailY = float64(tooltipHeight)
	}

	return x, y, tailDirection, tailX, tailY
}

func renderTooltipTail(tailDirection string, tailX, tailY float64, inlineTheme *d2themes.Theme) string {
	tailSize := 8.0
	var path string

	switch tailDirection {
	case "top":
		path = fmt.Sprintf(`M %s %s L %s %s L %s %s Z`,
			svg.FormatFloat(tailX-tailSize/2), svg.FormatFloat(tailY),
			svg.FormatFloat(tailX+tailSize/2), svg.FormatFloat(tailY),
			svg.FormatFloat(tailX), svg.FormatFloat(tailY-tailSize))
	case "bottom":
		path = fmt.Sprintf(`M %s %s L %s %s L %s %s Z`,
			svg.FormatFloat(tailX-tailSize/2), svg.FormatFloat(tailY),
			svg.FormatFloat(tailX+tailSize/2), svg.FormatFloat(tailY),
			svg.FormatFloat(tailX), svg.FormatFloat(tailY+tailSize))
	case "left":
		path = fmt.Sprintf(`M %s %s L %s %s L %s %s Z`,
			svg.FormatFloat(tailX), svg.FormatFloat(tailY-tailSize/2),
			svg.FormatFloat(tailX), svg.FormatFloat(tailY+tailSize/2),
			svg.FormatFloat(tailX-tailSize), svg.FormatFloat(tailY))
	case "right":
		path = fmt.Sprintf(`M %s %s L %s %s L %s %s Z`,
			svg.FormatFloat(tailX), svg.FormatFloat(tailY-tailSize/2),
			svg.FormatFloat(tailX), svg.FormatFloat(tailY+tailSize/2),
			svg.FormatFloat(tailX+tailSize), svg.FormatFloat(tailY))
	default:
		return ""
	}
	tail := svgtheme.NewThemableElement("path", inlineTheme)
	tail.D = path
	tail.Fill = color.N7
	tail.Stroke = color.N5
	tail.AddAttributes(svg.IntAttr("stroke-width", 1))
	return tail.Render()
}

// addFocusTooltip adds a focusable target over a tooltip icon, followed by
// the box that CSS shows while the target has focus. The pairs are collected
// and painted after everything else by writeFocusTooltips, so an open box is
// never covered by another icon. The target is transparent: the icon below it
// stays as drawn.
func addFocusTooltip(targetShape *d2target.Shape, iconX, iconY int, markdown *markdownRenderer) error {
	box, rect, err := renderFocusTooltip(targetShape, iconX, iconY, markdown)
	if err != nil {
		return err
	}
	tip := focusTip{
		label: targetShape.Tooltip,
		box:   box,
		iconX: iconX,
		iconY: iconY,
		rect:  rect,
	}
	var open strings.Builder
	if c := targetShape.MotionClip; c != nil {
		openMotionViewport(&open, c)
		tip.close = "</svg>" + tip.close
	}
	if p := targetShape.MotionOffset; p != nil && (p.X != 0 || p.Y != 0) {
		open.WriteString(svg.OpenElement("g", motionTranslation(p)))
		tip.close = "</g>" + tip.close
		tip.dx, tip.dy = p.X, p.Y
	}
	if targetShape.Opacity != 1 {
		open.WriteString(svg.OpenElement("g", svg.Attr("opacity", svg.FormatFloat(targetShape.Opacity))))
		tip.close = "</g>" + tip.close
	}
	tip.open = open.String()
	markdown.focusTips = append(markdown.focusTips, tip)
	return nil
}

var tooltipUnderRE = regexp.MustCompile(`tooltip-under-(\d+)`)

// focusTip is one tooltip's focus target and box, waiting to be painted.
type focusTip struct {
	label        string
	box          string
	open, close  string
	iconX, iconY int
	dx, dy       float64
	rect         tooltipArea
}

// writeFocusTooltips paints the collected targets and boxes above the rest of
// the diagram. Each pair is a sibling of the others. Where an open box covers a
// later target, that target gets a tooltip-under-<i> class, and the
// stylesheet stops it from taking taps meant for the box while box i is open.
func writeFocusTooltips(w io.Writer, tips []focusTip) {
	if len(tips) == 0 {
		return
	}
	under := make([][]string, len(tips))
	for i, tip := range tips {
		r := tip.rect
		left, top := r.left+tip.dx, r.top+tip.dy
		right, bottom := r.right+tip.dx, r.bottom+tip.dy
		for j := i + 1; j < len(tips); j++ {
			cx := float64(tips[j].iconX) + tips[j].dx
			cy := float64(tips[j].iconY) + tips[j].dy
			nearX := math.Max(left, math.Min(cx, right))
			nearY := math.Max(top, math.Min(cy, bottom))
			if math.Hypot(cx-nearX, cy-nearY) < appendixIconRadius {
				under[j] = append(under[j], "tooltip-under-"+strconv.Itoa(i))
			}
		}
	}
	fmt.Fprint(w, svg.OpenElement("g", svg.Attr("class", "focus-tooltips")))
	for i, tip := range tips {
		fmt.Fprint(w, svg.OpenElement("g", svg.Attr("class", "tooltip-pair tooltip-pair-"+strconv.Itoa(i))))
		fmt.Fprint(w, tip.open)
		fmt.Fprint(w, svg.OpenElement("g",
			svg.Attr("class", strings.Join(append([]string{"tooltip-trigger"}, under[i]...), " ")),
			svg.Attr("tabindex", "0"),
			svg.Attr("role", "button"),
			svg.Attr("aria-label", tip.label),
			svg.Attr("transform", fmt.Sprintf("translate(%d %d)", tip.iconX-appendixIconRadius, tip.iconY-appendixIconRadius)),
		))
		fmt.Fprint(w, "<title>"+svg.EscapeText(tip.label)+"</title>")
		fmt.Fprint(w, svg.EmptyElement("circle",
			svg.IntAttr("cx", appendixIconRadius),
			svg.IntAttr("cy", appendixIconRadius),
			svg.IntAttr("r", appendixIconRadius),
			svg.Attr("fill", "transparent"),
		))
		fmt.Fprint(w, svg.CloseElement("g"))
		fmt.Fprint(w, tip.box)
		fmt.Fprint(w, tip.close)
		fmt.Fprint(w, svg.CloseElement("g"))
	}
	fmt.Fprint(w, svg.CloseElement("g"))
}

// tooltipArea is a rectangle in diagram coordinates.
type tooltipArea struct {
	left, top, right, bottom float64
}

// focusTooltipGap separates a focus tooltip from its icon.
const focusTooltipGap = 6

// renderFocusTooltip renders the box shown while a tooltip icon has focus. It
// sits below the icon, or above it if there is no room below, and is kept
// inside the diagram's viewport. Like the hover <title>, it shows the tooltip
// as plain text in the system font, one line per line of the tooltip. Each
// line is fitted to its measured width, so the box fits without embedding
// another font face.
func renderFocusTooltip(targetShape *d2target.Shape, iconX, iconY int, markdown *markdownRenderer) (string, tooltipArea, error) {
	if err := markdown.ensureRuler(); err != nil {
		return "", tooltipArea{}, err
	}
	fontSize := d2fonts.FONT_SIZE_M
	family := d2fonts.SourceSansPro
	if markdown.fontFamily != nil {
		family = *markdown.fontFamily
	}
	font := family.Font(fontSize, d2fonts.FONT_STYLE_REGULAR)
	lines := strings.Split(targetShape.Tooltip, "\n")
	measure := func(s string) int {
		width, _ := markdown.ruler.Measure(font, s)
		return width
	}
	_, lineHeight := markdown.ruler.Measure(font, "Mg")
	lineHeight = max(lineHeight, fontSize)
	if area := markdown.tooltipArea; area != nil {
		lines = wrapTooltipLines(lines, int(area.right-area.left)-20, measure)
		maxLines := max(1, (int(area.bottom-area.top)-20)/lineHeight)
		if len(lines) > maxLines {
			// The full text stays in the <title> and the aria-label.
			lines = lines[:maxLines]
			lines[maxLines-1] = ellipsize(lines[maxLines-1], int(area.right-area.left)-20, measure)
		}
	}
	textWidth := 0
	for _, line := range lines {
		textWidth = max(textWidth, measure(line))
	}
	tooltipWidth := float64(textWidth + 20)
	tooltipHeight := float64(lineHeight*len(lines) + 20)
	x := float64(iconX) - tooltipWidth/2
	y := float64(iconY + appendixIconRadius + focusTooltipGap)
	if area := markdown.tooltipArea; area != nil {
		if y+tooltipHeight > area.bottom {
			y = float64(iconY-appendixIconRadius-focusTooltipGap) - tooltipHeight
		}
		// Prefer the top-left corner when the box is larger than the area.
		x = math.Max(area.left, math.Min(x, area.right-tooltipWidth))
		y = math.Max(area.top, math.Min(y, area.bottom-tooltipHeight))
	}

	tooltipBox := svgtheme.NewThemableElement("rect", markdown.inlineTheme)
	tooltipBox.X = x
	tooltipBox.Y = y
	tooltipBox.Width = tooltipWidth
	tooltipBox.Height = tooltipHeight
	tooltipBox.Rx = 4
	tooltipBox.Ry = 4
	tooltipBox.Fill = color.N7
	tooltipBox.Stroke = color.N5
	tooltipBox.AddAttributes(svg.IntAttr("stroke-width", 1))

	var out strings.Builder
	out.WriteString(svg.OpenElement("g", svg.Attr("class", "focus-tooltip"), svg.Attr("aria-hidden", "true")))
	out.WriteString(tooltipBox.Render())
	for i, line := range lines {
		text := svgtheme.NewThemableElement("text", markdown.inlineTheme)
		text.X = x + 10
		// Text is positioned at its baseline.
		text.Y = y + 10 + float64(i*lineHeight+fontSize)
		text.Fill = color.N1
		text.Style = "font-family:system-ui,sans-serif;font-size:" + strconv.Itoa(fontSize) + "px"
		if width, _ := markdown.ruler.Measure(font, line); width > 0 {
			text.AddAttributes(svg.IntAttr("textLength", width), svg.Attr("lengthAdjust", "spacingAndGlyphs"))
		}
		text.SetText(line)
		out.WriteString(text.Render())
	}
	out.WriteString(svg.CloseElement("g"))
	return out.String(), tooltipArea{x, y, x + tooltipWidth, y + tooltipHeight}, nil
}

// wrapTooltipLines breaks lines at spaces so each fits in maxWidth. A word
// wider than maxWidth, such as a URL, is broken between characters.
func wrapTooltipLines(lines []string, maxWidth int, measure func(string) int) []string {
	var wrapped []string
	for _, line := range lines {
		if measure(line) <= maxWidth {
			wrapped = append(wrapped, line)
			continue
		}
		current := ""
		for _, word := range strings.Split(line, " ") {
			candidate := word
			if current != "" {
				candidate = current + " " + word
			}
			if measure(candidate) <= maxWidth {
				current = candidate
				continue
			}
			if current != "" {
				wrapped = append(wrapped, current)
			}
			current = word
			for measure(current) > maxWidth {
				head := fitPrefix(current, maxWidth, measure)
				wrapped = append(wrapped, head)
				current = current[len(head):]
			}
		}
		wrapped = append(wrapped, current)
	}
	return wrapped
}

// fitPrefix returns the longest prefix of s that fits in maxWidth, and at
// least one character.
func fitPrefix(s string, maxWidth int, measure func(string) int) string {
	end := 0
	for i, r := range s {
		next := i + utf8.RuneLen(r)
		if end > 0 && measure(s[:next]) > maxWidth {
			break
		}
		end = next
	}
	return s[:end]
}

// ellipsize shortens s until it fits in maxWidth with a trailing ellipsis.
func ellipsize(s string, maxWidth int, measure func(string) int) string {
	const ellipsis = "…"
	for s != "" && measure(s+ellipsis) > maxWidth {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s + ellipsis
}

func renderPositionedTooltip(targetShape *d2target.Shape, tooltipPosition string, markdown *markdownRenderer) (string, error) {
	if targetShape.Tooltip == "" || tooltipPosition == "" {
		return "", nil
	}

	layout, err := markdown.layout(targetShape.Tooltip, targetShape.FontFamily, d2fonts.FONT_SIZE_M, nil)
	if err != nil {
		return "", err
	}
	tooltipWidth := layout.Width + 20
	tooltipHeight := layout.Height + 20
	x, y, tailDirection, tailX, tailY := calculateTooltipPosition(targetShape, tooltipPosition, tooltipWidth, tooltipHeight)

	tooltipContent := markdown.render(
		layout,
		x+10,
		y+10,
		layout.Width,
		layout.Height,
		color.N1,
		"",
		false,
		false, nil,
	)

	tooltipBox := svgtheme.NewThemableElement("rect", markdown.inlineTheme)
	tooltipBox.X = x
	tooltipBox.Y = y
	tooltipBox.Width = float64(tooltipWidth)
	tooltipBox.Height = float64(tooltipHeight)
	tooltipBox.Rx = 4
	tooltipBox.Ry = 4
	tooltipBox.Fill = color.N7
	tooltipBox.Stroke = color.N5
	tooltipBox.AddAttributes(svg.IntAttr("stroke-width", 1))

	tail := renderTooltipTail(tailDirection, tailX+x, tailY+y, markdown.inlineTheme)

	return fmt.Sprintf(`<g class="positioned-tooltip">%s%s%s</g>`, tooltipBox.Render(), tail, tooltipContent), nil
}

func renderText(text string, x, height float64, visit func(string)) string {
	return svgassets.RenderTextVisit(text, x, height, visit)
}

func embedFonts(buf *bytes.Buffer, diagramHash, source string, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily, corpus string, corpora fontCorpora) {
	start := buf.Len()
	buf.WriteString(legacyStyleOpen)
	contentStart := buf.Len()
	writeFontCSS(buf, diagramHash, source, fontFamily, monoFontFamily, corpus, corpora, false)
	if buf.Len() == contentStart {
		buf.Truncate(start)
		return
	}
	if css := buf.Bytes()[contentStart:]; bytes.Contains(css, []byte("]]>")) {
		text := string(css)
		buf.Truncate(contentStart)
		writeCDATA(buf, text)
	}
	buf.WriteString(legacyStyleClose)
}

func writeFontCSS(buf *bytes.Buffer, diagramHash, source string, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily, corpus string, corpora fontCorpora, compact bool) {
	if fontFamily == nil || *fontFamily == "" {
		family := d2fonts.SourceSansPro
		fontFamily = &family
	}
	if monoFontFamily == nil || *monoFontFamily == "" {
		family := d2fonts.SourceCodePro
		monoFontFamily = &family
	}

	// Markdown generates text that may not exist literally in the D2 source,
	// such as list markers and decoded entities. Include those rendered runs in
	// every font subset, including multi-board animations where render-local
	// Markdown layout state is not available here.
	// The pattern can only match where the class name occurs, which most
	// diagrams never contain; skip scanning the whole document for those.
	if strings.Contains(source, "md-text") {
		for _, match := range nativeMarkdownTextPattern.FindAllStringSubmatch(source, -1) {
			corpus += htmlentity.Unescape(match[1])
		}
	}
	corpora = restrictFontCorpora(corpora, corpus)
	appendFace := func(class, face string, font *d2fonts.FontFamily, style d2fonts.FontStyle, triggers ...string) {
		appendFontOnTrigger(buf, source, triggers, corpora, class, corpus, func(corpus string) string {
			subsetFont := font.Font(0, style)
			family := diagramHash + "-font-" + face
			if compact {
				return svgstyle.FontFace(diagramHash, class, family, subsetFont.GetSVGEncodedSubset(corpus))
			}
			return fmt.Sprintf(`
.%s .%s {
	font-family: "%s";
}
@font-face {
	font-family: %s;
	src: url("%s");
}`, diagramHash, class, family, family, subsetFont.GetEncodedSubset(corpus))
		})
	}
	appendRule := func(trigger, css string) {
		if !strings.Contains(source, trigger) {
			return
		}
		if compact {
			css = compactCSS(css)
		}
		buf.WriteString(css)
	}
	appendFace("text", "regular", fontFamily, d2fonts.FONT_STYLE_REGULAR, `class="text"`, `class="text `, `class="md"`, `class="md `)

	appendFace("text-semibold", "semibold", fontFamily, d2fonts.FONT_STYLE_SEMIBOLD, `text-semibold`)

	appendRule("text-underline", `
.text-underline {
	text-decoration: underline;
}`)

	appendRule("text-link", `
.text-link {
	fill: blue;
}

.text-link:visited {
	fill: purple;
}`)

	appendRule("animated-connection", fmt.Sprintf(`
@keyframes dashdraw {
	from {
		stroke-dashoffset: 0;
	}
}
@media (prefers-reduced-motion: reduce) {
	.%s .animated-connection {
		animation: none !important;
	}
}
`, diagramHash))

	appendRule("d2-moving-icons", fmt.Sprintf(`
.%[1]s .d2-still-icon { display: none; }
@media (prefers-reduced-motion: reduce) {
	.%[1]s .d2-moving-icons { display: none; }
	.%[1]s .d2-still-icon { display: inline; }
}
`, diagramHash))

	appendRule("animated-shape", fmt.Sprintf(`
@keyframes shapeappear {
    0%%, 100%% { transform: translateY(0); filter: drop-shadow(0px 0px 0px rgba(0,0,0,0)); }
    50%% { transform: translateY(-4px); filter: drop-shadow(0px 12.6px 25.2px rgba(50,50,93,0.25)) drop-shadow(0px 7.56px 15.12px rgba(0,0,0,0.1)); }
}
.animated-shape {
	animation: shapeappear 1s linear infinite;
}
@media (prefers-reduced-motion: reduce) {
	.%s .animated-shape { animation: none; }
}
`, diagramHash))

	appendRule("appendix-icon", `
.appendix-icon {
	filter: drop-shadow(0px 0px 32px rgba(31, 36, 58, 0.1));
}`)

	// Tooltips are otherwise hover-only. Focusing the target over the icon, by
	// tapping it or with the keyboard, shows its box. Moving focus away, or
	// tapping elsewhere in the diagram, hides it.
	appendRule("focus-tooltip", fmt.Sprintf(`
.%[1]s .tooltip-trigger {
	cursor: pointer;
}
.%[1]s .focus-tooltip {
	display: none;
}
.%[1]s .tooltip-trigger:focus-within + .focus-tooltip {
	display: inline;
}`, diagramHash))
	// An open box stays above the targets that come after it, so a tap on the
	// box is not taken by a target it covers.
	seen := map[string]bool{}
	for _, m := range tooltipUnderRE.FindAllStringSubmatch(source, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		css := fmt.Sprintf(`
.%[1]s .tooltip-pair-%[2]s:focus-within ~ .tooltip-pair .tooltip-under-%[2]s {
	pointer-events: none;
}`, diagramHash, m[1])
		if compact {
			css = compactCSS(css)
		}
		buf.WriteString(css)
	}

	appendFace("text-bold", "bold", fontFamily, d2fonts.FONT_STYLE_BOLD, `text-bold`, `<b>`, `<strong>`)

	appendFace("text-italic", "italic", fontFamily, d2fonts.FONT_STYLE_ITALIC, `text-italic`, `<em>`, `<dfn>`)

	appendFace("text-mono", "mono", monoFontFamily, d2fonts.FONT_STYLE_REGULAR, `text-mono`, `<pre>`, `<code>`, `<kbd>`, `<samp>`)

	appendFace("text-mono-semibold", "mono-semibold", monoFontFamily, d2fonts.FONT_STYLE_SEMIBOLD, `text-mono-semibold`)

	appendFace("text-mono-bold", "mono-bold", monoFontFamily, d2fonts.FONT_STYLE_BOLD, `text-mono-bold`)

	appendFace("text-mono-italic", "mono-italic", monoFontFamily, d2fonts.FONT_STYLE_ITALIC, `text-mono-italic`)

	appendRule("sketch-overlay-bright", fmt.Sprintf(`
.sketch-overlay-bright {
	fill: url(#streaks-bright-%s);
	mix-blend-mode: darken;
}`, diagramHash))

	appendRule("sketch-overlay-normal", fmt.Sprintf(`
.sketch-overlay-normal {
	fill: url(#streaks-normal-%s);
	mix-blend-mode: color-burn;
}`, diagramHash))

	appendRule("sketch-overlay-dark", fmt.Sprintf(`
.sketch-overlay-dark {
	fill: url(#streaks-dark-%s);
	mix-blend-mode: overlay;
}`, diagramHash))

	appendRule("sketch-overlay-darker", fmt.Sprintf(`
.sketch-overlay-darker {
	fill: url(#streaks-darker-%s);
	mix-blend-mode: lighten;
}`, diagramHash))

}

var nativeMarkdownTextPattern = regexp.MustCompile(`<(?:text|tspan)\b[^>]*\bclass="[^"]*\bmd-text\b[^"]*"[^>]*>([^<]*)</(?:text|tspan)>`)

// appendOnTriggerLazy avoids constructing a font subset unless its CSS is used.
func appendOnTriggerLazy(buf *bytes.Buffer, source string, triggers []string, newContent func() string) {
	for _, trigger := range triggers {
		if strings.Contains(source, trigger) {
			fmt.Fprint(buf, newContent())
			break
		}
	}
}

var defaultDarkTheme *int64 = nil // no theme selected

// mergeRenderOpts fills unset fields of opts from cfg (such as vars.d2-config).
// Explicit fields in opts always take precedence.
func mergeRenderOpts(opts *RenderOpts, cfg *d2target.Config) *RenderOpts {
	var merged RenderOpts
	if opts != nil {
		merged = *opts
	}
	if cfg != nil {
		if merged.Pad == nil {
			merged.Pad = cfg.Pad
		}
		if merged.Sketch == nil {
			merged.Sketch = cfg.Sketch
		}
		if merged.Center == nil {
			merged.Center = cfg.Center
		}
		if merged.ThemeID == nil {
			merged.ThemeID = cfg.ThemeID
		}
		if merged.DarkThemeID == nil {
			merged.DarkThemeID = cfg.DarkThemeID
		}
		if merged.ThemeOverrides == nil {
			merged.ThemeOverrides = cfg.ThemeOverrides
		}
		if merged.DarkThemeOverrides == nil {
			merged.DarkThemeOverrides = cfg.DarkThemeOverrides
		}
		if merged.Scale == nil {
			merged.Scale = cfg.Scale
		}
		if merged.AnimateProgress == nil {
			merged.AnimateProgress = cfg.AnimateProgress
		}
		merged.AnimateProgressColor = cfg.ResolveAnimateProgressColor(merged.AnimateProgressColor)
		merged.Title = cfg.ResolveTitle(merged.Title)
		merged.Description = cfg.ResolveDescription(merged.Description)
	}
	if merged.Scale != nil && *merged.Scale == -1 {
		merged.Scale = nil
	}
	return &merged
}

func Render(diagram *d2target.Diagram, opts *RenderOpts) ([]byte, error) {
	return RenderContext(context.Background(), diagram, opts)
}

// RenderContext renders a single board and observes cancellation between
// render stages and individual objects.
func RenderContext(ctx context.Context, diagram *d2target.Diagram, opts *RenderOpts) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if diagram == nil {
		return nil, fmt.Errorf("render target is nil")
	}
	opts = mergeRenderOpts(opts, diagram.Config)
	if err := d2target.ValidateAnimateProgressColor(opts.AnimateProgressColor); err != nil {
		return nil, fmt.Errorf("animateProgressColor: %w", err)
	}
	if err := validateRenderLinks(diagram); err != nil {
		return nil, err
	}
	if err := d2target.ValidateRenderTarget(diagram); err != nil {
		return nil, err
	}
	return renderValidated(ctx, diagram, opts)
}

func validateRenderLinks(diagram *d2target.Diagram) error {
	for _, targetShape := range diagram.Shapes {
		if textmeasure.IsDangerousLink(targetShape.Link) {
			return fmt.Errorf("shape %q uses an unsafe link URL scheme", targetShape.ID)
		}
	}
	for _, connection := range diagram.Connections {
		if textmeasure.IsDangerousLink(connection.Link) {
			return fmt.Errorf("connection %q uses an unsafe link URL scheme", connection.ID)
		}
	}
	return nil
}

// renderValidated renders one board after its complete target tree has been
// validated. Keeping this internal lets RenderMultiboard avoid repeatedly
// walking every descendant subtree.
func renderValidated(ctx context.Context, diagram *d2target.Diagram, opts *RenderOpts) ([]byte, error) {
	diagram = diagram.WithIconLabelInsets()
	if err := validateRenderPaints(diagram, opts); err != nil {
		return nil, err
	}

	sketch := false
	pad := DEFAULT_PADDING
	tl, br := diagram.BoundingBox()
	themeID := d2themescatalog.NeutralDefault.ID
	darkThemeID := defaultDarkTheme
	var scale *float64
	if opts != nil {
		if opts.Pad != nil {
			var err error
			pad, err = validatePadding(tl, br, *opts.Pad)
			if err != nil {
				return nil, err
			}
		}
		if opts.Sketch != nil && *opts.Sketch {
			sketch = true
		}
		if opts.ThemeID != nil {
			themeID = *opts.ThemeID
		}
		darkThemeID = opts.DarkThemeID
		scale = opts.Scale
	} else {
		opts = &RenderOpts{}
	}

	buf := &bytes.Buffer{}
	writer := &objectWriter{ctx: ctx, buf: buf, compactMarkerIDs: opts.MasterID == "" && UsesDefaultStylesheet()}
	if opts.ImageSize != nil {
		writer.imageSize = func(source string) (float64, float64, bool) {
			return opts.ImageSize(ctx, source)
		}
	}
	if opts.MasterID == "" && !sketch && UsesDefaultStylesheet() {
		writer.usage = &svgUsage{classes: make(map[string]bool)}
	}

	// only define shadow filter if a shape uses it
	for i := range diagram.Shapes {
		if diagram.Shapes[i].Shadow {
			defineShadowFilter(writer)
			break
		}
	}

	defined := make(map[string]struct{})
	definePaint := func(paint string) { defineGradientPaint(writer, paint, defined) }
	definePaint(diagram.Root.Fill)
	definePaint(diagram.Root.FillPatternColor)
	definePaint(diagram.Root.Stroke)
	for _, shape := range diagram.Shapes {
		defineShapeGradients(writer, &shape, defined)
	}
	for _, connection := range diagram.Connections {
		connection.ResolveGradientAngles()
		definePaint(connection.Color)
		definePaint(connection.Fill)
		for _, end := range []*d2target.Text{connection.SrcLabel, connection.DstLabel} {
			if end == nil {
				continue
			}
			definePaint(end.Color)
			definePaint(end.LabelFill)
			definePaint(end.LabelStroke)
		}
	}
	if diagram.Legend != nil {
		for _, shape := range diagram.Legend.Shapes {
			definePaint(shape.Fill)
			definePaint(shape.FillPatternColor)
			definePaint(shape.Stroke)
			definePaint(shape.Color)
		}
		for _, connection := range diagram.Legend.Connections {
			definePaint(connection.Fill)
		}
	}

	writer.finish()

	// Apply hash on IDs for targeting, to be specific for this diagram
	diagramHash, err := diagram.HashID(opts.Salt)
	if err != nil {
		return nil, err
	}
	// Shape and connection geometry can change per frame. Keep its clips and
	// masks local while sharing theme, font and icon resources across boards.
	isolatedDiagramHash := diagramHash
	if opts != nil && opts.MasterID != "" {
		diagramHash = opts.MasterID
	}

	// SVG has no notion of z-index. The z-index is effectively the order it's drawn.
	// So draw from the least nested to most nested
	idToShape := make(map[string]d2target.Shape, len(diagram.Shapes))
	allObjects := make([]DiagramObject, 0, len(diagram.Shapes)+len(diagram.Connections))
	// Keep the paint order as references. A shape carries its complete
	// style and label, neither of which is needed to sort by depth.
	for i := range diagram.Shapes {
		s := &diagram.Shapes[i]
		idToShape[s.ID] = *s
		allObjects = append(allObjects, s)
	}
	for i := range diagram.Connections {
		allObjects = append(allObjects, indexedConnection{&diagram.Connections[i], i})
	}
	lightTheme := d2themescatalog.Find(themeID)
	lightTheme.ApplyOverrides(opts.ThemeOverrides)
	inlineTheme := &lightTheme
	themes := []d2themes.Theme{lightTheme}
	if darkThemeID != nil {
		darkTheme := d2themescatalog.Find(*darkThemeID)
		darkTheme.ApplyOverrides(opts.DarkThemeOverrides)
		themes = append(themes, darkTheme)
		// Let the responsive stylesheet select the user's palette.
		inlineTheme = nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	paintVisible := svgtheme.PaintVisibleIn(themes...)
	crossings := d2target.ConnectionCrossings(diagram.Connections, idToShape, sketch, paintVisible)
	lifelineGaps, activationGaps := diagram.SequenceLabelGaps(sketch, paintVisible)

	left, top, w, h := dimensions(diagram, pad, tl, br)

	if hasLegend(diagram) {
		// The viewport also fits the legend without its bottom padding.
		ruler, _ := textmeasure.NewRuler()
		if ruler != nil {
			legendHeight, contentWidth, _ := measureLegend(diagram, ruler)
			left, top, w, h = fitLegend(left, top, w, h, pad, tl, br, legendHeight+legendPadding, contentWidth)
		}
	}
	if w < 0 || h < 0 {
		return nil, invalidPaddingError(int64(pad))
	}

	viewport := crossingViewport{left, top, w, h}
	effects := viewport.planCrossings(isolatedDiagramHash, crossings, diagram, opts.MasterID != "", lifelineGaps)
	var shafts map[int]sharedShaft
	var borderOwned map[int]bool
	var borders map[string]borderplan.ShapeBorderPlan
	var bands *sequenceMaskBands
	if !sketch && opts.MasterID == "" && UsesDefaultStylesheet() {
		bands = viewport.sequenceMasks(diagram)
		writer.sharedStrokeThemes = themes
		borders, borderOwned = sharedShapeBorders(diagram, effects, themes)
		shafts = sharedShaftPaths(diagram.Connections, idToShape, effects, themes, borderOwned)
	}

	sortObjects(allObjects)

	appendixItemBuf := &bytes.Buffer{}

	var labelMasks []string
	var captions bytes.Buffer
	hasActivations := diagram.HasSequenceActivations()
	var movingMasks []d2target.Shape
	markdown := newMarkdownRenderer(diagram.FontFamily, diagram.MonoFontFamily, inlineTheme)
	markdown.defined = defined
	markdown.tooltipArea = &tooltipArea{
		left:   float64(left),
		top:    float64(top),
		right:  float64(left + w),
		bottom: float64(top + h),
	}
	for _, obj := range allObjects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if obj.GetZIndex() > d2target.SequenceActivationZIndex && captions.Len() > 0 {
			_, _ = captions.WriteTo(writer)
			writer.finish()
		}
		if c, is := obj.(indexedConnection); is {
			shaft, shared := shafts[c.index]
			paint := connectionEffects{bands: bands, labelID: isolatedDiagramHash, crossing: effects[c.index], hideShaft: shared || borderOwned[c.index]}
			paint.skipLabelMask = !c.LabelMasksStroke(paintVisible)
			if shared {
				// Mask the shaft and its markers together, as SVG does when a
				// single path owns both. Separate masks can darken their edges.
				paint.labelID = ""
				if len(shaft.path) != 0 {
					writer.buf.WriteString(svg.OpenElement("g", svg.Attr("mask", svg.LocalIRI(svg.LiteralID(isolatedDiagramHash)))))
					drawSharedShaft(writer, c.Connection, shaft.path, inlineTheme)
				}
			}
			labelMask, err := drawConnection(writer, isolatedDiagramHash, paint, c.Connection, defined, idToShape, sketch, inlineTheme, markdown)
			if err != nil {
				return nil, err
			}
			if labelMask != "" {
				labelMasks = append(labelMasks, labelMask)
			}
			if shared {
				if !shaft.last {
					continue // Finish the writer with the complete masked group.
				}
				writer.buf.WriteString("</g>")
			}
		} else if s, is := obj.(*d2target.Shape); is {
			var overlay *bytes.Buffer
			if hasActivations && s.OverlaySequenceCaption(diagram.Shapes, sketch) {
				overlay = &captions
			}
			gaps := activationGaps[s.ID]
			if len(gaps) > 0 {
				id := isolatedDiagramHash + "-activation-" + svg.SVGID(s.ID)
				bounds, backdrop := viewport.maskBounds()
				writeStrokeMask(writer.buf, bounds, backdrop, id, nil, gaps)
				writer.buf.WriteString(svg.OpenElement("g", svg.Attr("mask", svg.LocalIRI(svg.LiteralID(id)))))
			}
			labelMask, err := drawShape(writer, appendixItemBuf, overlay, diagramHash, isolatedDiagramHash, s, borders[s.ID], sketch, inlineTheme, markdown)
			if len(gaps) > 0 {
				writer.buf.WriteString("</g>")
			}
			if err != nil {
				return nil, err
			} else if labelMask != "" {
				if p := s.MotionOffset; p != nil && (p.X != 0 || p.Y != 0) {
					labelMask = svg.OpenElement("g", motionTranslation(p)) + labelMask + "</g>"
					movingMasks = append(movingMasks, *s)
				}
				labelMasks = append(labelMasks, labelMask)
			}
		} else {
			return nil, fmt.Errorf("unknown object of type %T", obj)
		}
		writer.finish()
	}
	if captions.Len() > 0 {
		_, _ = captions.WriteTo(writer)
		writer.finish()
	}
	// add all appendix items afterwards so they are always on top
	fmt.Fprint(writer, appendixItemBuf)

	inkTL, inkBR := diagram.InkBoundingBox()
	if err := drawAnnotations(writer, diagram, inkTL, inkBR, inlineTheme, markdown); err != nil {
		return nil, err
	}
	writer.finish()

	if hasLegend(diagram) {
		legendBuf := &bytes.Buffer{}
		err := renderLegend(legendBuf, diagram, diagramHash, inlineTheme, writer.sharedStrokeThemes, defined, writer.imageSize)
		if err != nil {
			return nil, err
		}
		fmt.Fprint(writer, legendBuf)
	}
	// Focus tooltips go above everything, including later icons.
	writeFocusTooltips(writer, markdown.focusTips)
	writer.finish()

	// Label masks contain only fixed-color geometry and contribute no font or palette classes.
	// A connection can reference this mask even without a label. A shape or a
	// legend can also reference it without a connection on the board.
	if !UsesDefaultStylesheet() || len(diagram.Connections) != 0 || len(movingMasks) != 0 || bytes.Contains(buf.Bytes(), []byte(svg.LocalIRI(svg.LiteralID(isolatedDiagramHash)))) {
		bounds := viewport.writeLabelMask(buf, isolatedDiagramHash, labelMasks)
		if bands != nil {
			viewport.writeSequenceMasks(buf, bands)
		}
		for i := range movingMasks {
			s := &movingMasks[i]
			p := s.MotionOffset
			id := borderMaskID(s, isolatedDiagramHash)
			attrs := []svg.Attribute{svg.Attr("id", id), svg.Attr("maskUnits", "userSpaceOnUse")}
			buf.WriteString(svg.OpenElement("mask", append(attrs, bounds...)...))
			buf.WriteString(svg.EmptyElement("rect", append(bounds, svg.Attr("fill", "white"),
				motionTranslation(&geo.Point{X: -p.X, Y: -p.Y}), svg.Attr("mask", svg.LocalIRI(svg.LiteralID(isolatedDiagramHash))))...))
			buf.WriteString(svg.CloseElement("mask"))
		}
	}

	viewport.writeCrossings(buf, effects, crossings)

	// Validate the theme before expanding the background, preserving error order.
	var themeStylesheet string
	if opts.MasterID == "" {
		var err error
		themeStylesheet, err = themeCSS(diagramHash, &themeID, darkThemeID, opts.ThemeOverrides, opts.DarkThemeOverrides)
		if err != nil {
			return nil, err
		}
	}

	// This shift is for background el to envelop the diagram
	strokeWidth := diagram.Root.StrokeWidth
	strokePadding := int(math.Ceil(strokeWidth / 2.))
	left, top, w, h, ok := expandDimensions(left, top, w, h, strokePadding)
	if !ok {
		return nil, invalidPaddingError(int64(pad))
	}
	backgroundEl := svgtheme.NewThemableElement("rect", inlineTheme)
	// We don't want to change the document viewbox, only the background el
	backgroundEl.X = float64(left)
	backgroundEl.Y = float64(top)
	backgroundEl.Width = float64(w)
	backgroundEl.Height = float64(h)
	backgroundEl.Fill = color.GradientForBox(diagram.Root.Fill, float64(w), float64(h))
	backgroundEl.Stroke = color.GradientForBox(diagram.Root.Stroke, float64(w), float64(h))
	if backgroundEl.Fill != diagram.Root.Fill {
		definePaint(backgroundEl.Fill)
	}
	if backgroundEl.Stroke != diagram.Root.Stroke {
		definePaint(backgroundEl.Stroke)
	}
	backgroundEl.FillPattern = diagram.Root.FillPattern
	backgroundEl.FillPatternColor = diagram.Root.FillPatternColor
	if diagram.Root.BorderRadius != 0 || !UsesDefaultStylesheet() {
		backgroundEl.Rx = float64(diagram.Root.BorderRadius)
	}
	if diagram.Root.StrokeDash != 0 {
		dashSize, gapSize := svg.GetStrokeDashAttributes(strokeWidth, diagram.Root.StrokeDash)
		backgroundEl.StrokeDashArray = fmt.Sprintf("%s, %s", svg.FormatFloat(dashSize), svg.FormatFloat(gapSize))
	}
	backgroundEl.AddAttributes(svg.FloatAttr("stroke-width", strokeWidth))

	// This shift is for viewbox to envelop the background el
	left, top, w, h, ok = expandDimensions(left, top, w, h, strokePadding)
	if !ok {
		return nil, invalidPaddingError(int64(pad))
	}

	doubleBorderElStr := ""
	if diagram.Root.DoubleBorder {
		offset := d2target.INNER_BORDER_OFFSET

		left, top, w, h, ok = expandDimensions(left, top, w, h, strokePadding+offset)
		if !ok {
			return nil, invalidPaddingError(int64(pad))
		}

		backgroundEl2 := backgroundEl.Copy()
		// No need to double-paint
		backgroundEl.Fill = "transparent"

		backgroundEl2.X = float64(left)
		backgroundEl2.Y = float64(top)
		backgroundEl2.Width = float64(w)
		backgroundEl2.Height = float64(h)
		doubleBorderElStr = backgroundEl2.Render()

		left, top, w, h, ok = expandDimensions(left, top, w, h, strokePadding)
		if !ok {
			return nil, invalidPaddingError(int64(pad))
		}
	}

	backgroundStr := backgroundEl.Render()

	customPatterns := collectCustomFillPatterns(diagram)

	// generate style elements that will be appended to the SVG tag
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bufStr := buf.String()
	upperBuf := &bytes.Buffer{}
	compact := UsesDefaultStylesheet()
	styleStart := 0
	var classes map[string]bool
	if opts.MasterID == "" {
		var corpora fontCorpora
		if sketch {
			corpora, classes, _ = collectFontCorporaAndClasses(bufStr)
		} else {
			corpora, classes = writer.metadata(bufStr)
		}
		// Appendix postprocessing can add footnotes and numbered icons after
		// Render. Preserve both the old face selection and its whole corpus
		// whenever the diagram can receive that additional text.
		for _, shape := range diagram.Shapes {
			if shape.Tooltip != "" || shape.Link != "" || shape.PrettyLink != "" {
				corpora = nil
				break
			}
		}

		if classes == nil {
			extraSources := []string{bufStr, backgroundStr, doubleBorderElStr}
			for _, spec := range customPatterns {
				if color.IsThemeColor(spec.color) {
					extraSources = append(extraSources, svg.CompactEmptyElement("rect", svg.Attr("class", "fill-"+spec.color)))
				}
			}
			themeStylesheet = pruneThemeCSS(themeStylesheet, extraSources...)
		} else {
			for _, spec := range customPatterns {
				if color.IsThemeColor(spec.color) {
					classes["fill-"+spec.color] = true
				}
			}
			themeStylesheet = pruneThemeCSSWithClasses(themeStylesheet, classes, backgroundStr, doubleBorderElStr)
		}
		styleStart = writeDiagramCSS(upperBuf, diagramHash, bufStr, diagram.FontFamily, diagram.MonoFontFamily,
			diagram.GetCorpus()+markdown.generatedCorpus(), corpora, classes, themeStylesheet, compact)

		if sketch && !compact {
			writeSketchPatterns(upperBuf, diagramHash)
		}
	}

	patternDefs := ""
	patternStyleOpen := false
	openPatternStyle := func() {
		if patternStyleOpen {
			return
		}
		patternStyleOpen = true
		if !compact {
			upperBuf.WriteString(legacyStyleOpen)
		} else if opts.MasterID != "" {
			// A standalone frame supplies its own pattern rules.
			upperBuf.WriteString("<style>")
			styleStart = upperBuf.Len()
		}
	}
	usedPatterns := usedFillPatterns(bufStr, diagramHash, classes)
	for _, pattern := range d2ast.FillPatterns {
		if pattern == "none" {
			continue
		}
		rootUsesDefault := strings.EqualFold(diagram.Root.FillPattern, pattern) &&
			(diagram.Root.FillPatternColor == "" || !svgtheme.FillPatternSupportsColor(pattern))
		if usedPatterns[pattern] || rootUsesDefault {
			openPatternStyle()
			switch pattern {
			case "dots":
				patternDefs += fmt.Sprintf(dots, diagramHash)
			case "lines":
				patternDefs += fmt.Sprintf(lines, diagramHash)
			case "grain":
				patternDefs += fmt.Sprintf(patternassets.GrainSVG(), diagramHash)
			case "paper":
				patternDefs += fmt.Sprintf(patternassets.PaperSVG(), diagramHash)
			}
			if compact {
				fmt.Fprintf(upperBuf, ".%s-overlay{fill:url(#%s-%s);mix-blend-mode:multiply}", pattern, pattern, diagramHash)
			} else {
				fmt.Fprintf(upperBuf, `
.%s-overlay {
	fill: url(#%s-%s);
	mix-blend-mode: multiply;
}`, pattern, pattern, diagramHash)
			}
		}
	}
	for _, spec := range customPatterns {
		openPatternStyle()
		cssRule, def := buildCustomFillPattern(spec, diagramHash, inlineTheme)
		fmt.Fprint(upperBuf, cssRule)
		patternDefs += def
	}
	if compact && styleStart != 0 {
		closeStyle(upperBuf, styleStart)
	} else if !compact && patternStyleOpen {
		upperBuf.WriteString(legacyStyleClose)
	}
	if compact && sketch && opts.MasterID == "" {
		writeSketchPatterns(upperBuf, diagramHash)
	}
	if patternDefs != "" {
		fmt.Fprint(upperBuf, "<defs>")
		fmt.Fprint(upperBuf, patternDefs)
		fmt.Fprint(upperBuf, "</defs>")
	}

	dimensions, err := svg.ScaledDimensions(w, h, scale)
	if err != nil {
		return nil, err
	}

	alignment := "xMinYMin"
	if opts.Center != nil && *opts.Center {
		alignment = "xMidYMid"
	}
	fitToScreenWrapperOpening := ""
	xmlTag := ""
	fitToScreenWrapperClosing := ""
	idAttr := ""
	tag := "g"
	// Many things change when this is rendering for animation
	if opts.MasterID == "" {
		xlink := ""
		// Links and pattern definitions can each introduce an XLink attribute.
		// Animated frames get their namespace from the animation wrapper.
		if !UsesDefaultStylesheet() || strings.Contains(bufStr, "xlink:") || bytes.Contains(upperBuf.Bytes(), []byte("xlink:")) {
			xlink = ` xmlns:xlink="http://www.w3.org/1999/xlink"`
		}
		versionAttr := ""
		if opts.OmitVersion == nil || !*opts.OmitVersion {
			versionAttr = ` data-d2-version="` + svg.EscapeAttribute(version.Version) + `"`
		}
		desc := opts.Description
		if strings.TrimSpace(desc) == "" {
			desc = diagram.Description
		}
		a11yAttrs, a11yElements := svg.AccessibleFigure(diagramHash, opts.Title, desc, diagram.SequenceDescription)
		if len(markdown.focusTips) > 0 {
			// Touch browsers move focus only to focusable elements. A tap
			// anywhere else in the diagram focuses the root instead, which
			// closes an open focus tooltip. -1 adds no tab stop.
			a11yAttrs = append(a11yAttrs, svg.Attr("tabindex", "-1"))
		}
		fitToScreenWrapperOpening = `<svg xmlns="http://www.w3.org/2000/svg"` + xlink + versionAttr +
			svg.RenderAttributes(a11yAttrs...) +
			` preserveAspectRatio="` + alignment + ` meet" viewBox="0 0 ` + strconv.Itoa(w) + " " + strconv.Itoa(h) + `"` + dimensions + ">" +
			a11yElements
		if opts.NoXMLTag == nil || !*opts.NoXMLTag {
			xmlTag = `<?xml version="1.0" encoding="utf-8"?>`
		}
		fitToScreenWrapperClosing = "</svg>"
		idAttr = `d2-svg`
		tag = "svg"
	}

	docRendered := fmt.Sprintf(`%s%s<%s class="%s" width="%d" height="%d" viewBox="%d %d %d %d">%s%s%s%s</%s>%s`,
		xmlTag,
		fitToScreenWrapperOpening,
		tag,
		strings.Join([]string{diagramHash, idAttr}, " "),
		w, h, left, top, w, h,
		doubleBorderElStr,
		backgroundStr,
		upperBuf.String(),
		bufStr,
		tag,
		fitToScreenWrapperClosing,
	)
	return svgposter.Images(ctx, []byte(docRendered), 512<<20)
}

// WriteAnimationStyles embeds the font faces and theme rules used by a complete
// animation. Source includes the shared definitions and all rendered frames.
func WriteAnimationStyles(buf *bytes.Buffer, diagramHash, source string, diagram *d2target.Diagram, opts RenderOpts) error {
	return WriteAnimationStylesWithTransitions(buf, diagramHash, source, diagram, opts, nil)
}

// WriteAnimationStylesWithTransitions adds the animation clock's CSS to the
// generated stylesheet. Custom base styles retain their own stylesheet so CSS
// imports and namespace declarations stay in their original positions.
func WriteAnimationStylesWithTransitions(buf *bytes.Buffer, diagramHash, source string, diagram *d2target.Diagram, opts RenderOpts, transitions []byte) error {
	if diagram != nil {
		opts = *mergeRenderOpts(&opts, diagram.Config)
	}
	stylesheet, err := themeCSS(diagramHash, opts.ThemeID, opts.DarkThemeID, opts.ThemeOverrides, opts.DarkThemeOverrides)
	if err != nil {
		return err
	}
	corpora, classes, _ := collectFontCorporaAndClasses(source)
	compact := UsesDefaultStylesheet()
	if compact {
		if classes == nil {
			stylesheet = pruneThemeCSS(stylesheet, source)
		} else {
			stylesheet = pruneThemeCSSWithClasses(stylesheet, classes)
		}
	}
	start := writeDiagramCSS(buf, diagramHash, source, diagram.FontFamily, diagram.MonoFontFamily, diagram.GetNestedCorpus(), corpora, classes, stylesheet, compact)
	if compact {
		buf.Write(transitions)
		closeStyle(buf, start)
	}
	if opts.Sketch != nil && *opts.Sketch {
		writeSketchPatterns(buf, diagramHash)
	}
	if !compact && transitions != nil {
		buf.WriteString(legacyStyleOpen)
		writeCDATA(buf, string(transitions))
		buf.WriteString(legacyStyleClose)
	}
	return nil
}

func writeSketchPatterns(buf *bytes.Buffer, diagramHash string) {
	if UsesDefaultStylesheet() {
		d2sketch.DefineSharedFillPatterns(buf, diagramHash)
	} else {
		d2sketch.DefineFillPatterns(buf, diagramHash)
	}
}

// writeDiagramCSS leaves the compact stylesheet open for pattern or animation
// rules. Custom styles keep the original font and theme elements and ordering.
func writeDiagramCSS(buf *bytes.Buffer, hash, source string, fontFamily, monoFamily *d2fonts.FontFamily, corpus string, corpora fontCorpora, classes map[string]bool, theme string, compact bool) int {
	if !compact {
		embedFonts(buf, hash, source, fontFamily, monoFamily, corpus, corpora)
		buf.WriteString(legacyStyleOpen)
		writeCDATA(buf, BaseStylesheet)
		writeCDATA(buf, theme)
		buf.WriteString(legacyStyleClose)
		return 0
	}

	buf.WriteString("<style>")
	start := buf.Len()
	writeFontCSS(buf, hash, source, fontFamily, monoFamily, corpus, corpora, true)
	// Unknown classes (e.g. scripted SVG or external references) can introduce
	// a blend or edge-label-wash at runtime, including a user-defined D2 class.
	buf.WriteString(compactBaseStyle(classes))
	buf.WriteString(compactCSS(theme))
	return start
}

func themeCSS(diagramHash string, themeID *int64, darkThemeID *int64, overrides, darkOverrides *d2target.ThemeOverrides) (stylesheet string, err error) {
	if err := validateThemeOverrides(overrides, "theme override"); err != nil {
		return "", err
	}
	if err := validateThemeOverrides(darkOverrides, "dark theme override"); err != nil {
		return "", err
	}
	if themeID == nil {
		themeID = &d2themescatalog.NeutralDefault.ID
	}
	out, err := singleThemeRulesets(diagramHash, *themeID, overrides)
	if err != nil {
		return "", err
	}

	if darkThemeID != nil {
		darkOut, err := singleThemeRulesets(diagramHash, *darkThemeID, darkOverrides)
		if err != nil {
			return "", err
		}
		out += fmt.Sprintf("@media screen and (prefers-color-scheme:dark){%s}", darkOut)
	}

	return out, nil
}

func singleThemeRulesets(diagramHash string, themeID int64, overrides *d2target.ThemeOverrides) (rulesets string, err error) {
	out := ""
	theme := d2themescatalog.Find(themeID)
	theme.ApplyOverrides(overrides)

	// Global theme colors
	for _, property := range []string{"fill", "stroke", "background-color", "color"} {
		out += fmt.Sprintf(`
		.%s .%s-N1{%s:%s;}
		.%s .%s-N2{%s:%s;}
		.%s .%s-N3{%s:%s;}
		.%s .%s-N4{%s:%s;}
		.%s .%s-N5{%s:%s;}
		.%s .%s-N6{%s:%s;}
		.%s .%s-N7{%s:%s;}
		.%s .%s-B1{%s:%s;}
		.%s .%s-B2{%s:%s;}
		.%s .%s-B3{%s:%s;}
		.%s .%s-B4{%s:%s;}
		.%s .%s-B5{%s:%s;}
		.%s .%s-B6{%s:%s;}
		.%s .%s-AA2{%s:%s;}
		.%s .%s-AA4{%s:%s;}
		.%s .%s-AA5{%s:%s;}
		.%s .%s-AB4{%s:%s;}
		.%s .%s-AB5{%s:%s;}`,
			diagramHash,
			property, property, theme.Colors.Neutrals.N1,
			diagramHash,
			property, property, theme.Colors.Neutrals.N2,
			diagramHash,
			property, property, theme.Colors.Neutrals.N3,
			diagramHash,
			property, property, theme.Colors.Neutrals.N4,
			diagramHash,
			property, property, theme.Colors.Neutrals.N5,
			diagramHash,
			property, property, theme.Colors.Neutrals.N6,
			diagramHash,
			property, property, theme.Colors.Neutrals.N7,
			diagramHash,
			property, property, theme.Colors.B1,
			diagramHash,
			property, property, theme.Colors.B2,
			diagramHash,
			property, property, theme.Colors.B3,
			diagramHash,
			property, property, theme.Colors.B4,
			diagramHash,
			property, property, theme.Colors.B5,
			diagramHash,
			property, property, theme.Colors.B6,
			diagramHash,
			property, property, theme.Colors.AA2,
			diagramHash,
			property, property, theme.Colors.AA4,
			diagramHash,
			property, property, theme.Colors.AA5,
			diagramHash,
			property, property, theme.Colors.AB4,
			diagramHash,
			property, property, theme.Colors.AB5,
		)
	}

	nestedFrameFill := d2themes.ResolveThemeColor(theme, color.NestedFrameFill)
	out += fmt.Sprintf(".%s .fill-%s{fill:%s}", diagramHash, color.NestedFrameFill, nestedFrameFill)
	// Appendix
	out += fmt.Sprintf(".appendix text.text{fill:%s}", theme.Colors.Neutrals.N1)

	// Retain the Markdown custom properties for output compatibility and for
	// consumers that style the native .md group. Native D2 primitives use the
	// corresponding fill/stroke theme classes directly.
	out += fmt.Sprintf(".md{--color-fg-default:%s;--color-fg-muted:%s;--color-fg-subtle:%s;--color-canvas-default:%s;--color-canvas-subtle:%s;--color-border-default:%s;--color-border-muted:%s;--color-neutral-muted:%s;--color-accent-fg:%s;--color-accent-emphasis:%s;--color-attention-subtle:%s;--color-danger-fg:%s;}",
		theme.Colors.Neutrals.N1, theme.Colors.Neutrals.N2, theme.Colors.Neutrals.N3,
		theme.Colors.Neutrals.N7, theme.Colors.Neutrals.N6,
		theme.Colors.B1, theme.Colors.B2,
		theme.Colors.Neutrals.N6,
		theme.Colors.B2, theme.Colors.B2,
		theme.Colors.Neutrals.N2,
		"red",
	)

	// Sketch style specific rulesets
	// B
	lc, err := color.LuminanceCategory(theme.Colors.B1)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.B1, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.B2)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.B2, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.B3)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.B3, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.B4)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.B4, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.B5)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.B5, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.B6)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.B6, lc, diagramHash, blendMode(lc))

	// AA
	lc, err = color.LuminanceCategory(theme.Colors.AA2)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.AA2, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.AA4)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.AA4, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.AA5)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.AA5, lc, diagramHash, blendMode(lc))

	// AB
	lc, err = color.LuminanceCategory(theme.Colors.AB4)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.AB4, lc, diagramHash, blendMode(lc))
	lc, err = color.LuminanceCategory(theme.Colors.AB5)
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", color.AB5, lc, diagramHash, blendMode(lc))

	// Neutrals
	for _, code := range []string{color.N1, color.N2, color.N3, color.N4, color.N5, color.N6, color.N7, color.NestedFrameFill} {
		lc, err = color.LuminanceCategory(d2themes.ResolveThemeColor(theme, code))
		if err != nil {
			return "", err
		}
		out += fmt.Sprintf(".sketch-overlay-%s{fill:url(#streaks-%s-%s);mix-blend-mode:%s}", code, lc, diagramHash, blendMode(lc))
	}

	if theme.IsDark() {
		out += ".light-code{display: none}"
		out += ".dark-code{display: block}"
	} else {
		out += ".light-code{display: block}"
		out += ".dark-code{display: none}"
	}

	return out, nil
}

func blendMode(lc string) string {
	switch lc {
	case "bright":
		return "darken"
	case "normal":
		return "color-burn"
	case "dark":
		return "overlay"
	case "darker":
		return "lighten"
	}
	panic("invalid luminance category")
}

type indexedConnection struct {
	*d2target.Connection
	index int
}

type DiagramObject interface {
	GetID() string
	GetZIndex() int
}

// Within each z-index, paint shapes before connections and visible
// port markers last. Sort shapes by depth to keep parents below children.
func paintOrder(obj DiagramObject) (z, rank, level int) {
	var shape *d2target.Shape
	switch v := obj.(type) {
	case *d2target.Shape:
		shape = v
	case d2target.Shape:
		shape = &v
	case indexedConnection:
		return v.ZIndex, 1, 0
	default:
		return obj.GetZIndex(), 1, 0
	}
	if shape.PortMarker != "" && shape.PortMarker != "none" {
		rank = 2
	}
	return shape.ZIndex, rank, shape.Level
}

func sortObjects(allObjects []DiagramObject) {
	sort.SliceStable(allObjects, func(i, j int) bool {
		iz, ir, il := paintOrder(allObjects[i])
		jz, jr, jl := paintOrder(allObjects[j])
		if iz != jz {
			return iz < jz
		}
		if ir != jr {
			return ir < jr
		}
		return il < jl
	})
}

func fontToFamily(fontFamily string) *d2fonts.FontFamily {
	ff, ok := d2fonts.LookupFamily(fontFamily)
	if !ok {
		return nil
	}
	return &ff
}

func hash(s string, base int) string {
	const secret = "lalalas"
	h := fnv.New32a()
	h.Write([]byte(s))
	h.Write([]byte(secret))
	return strconv.FormatUint(uint64(h.Sum32()), base)
}

func RenderMultiboard(diagram *d2target.Diagram, opts *RenderOpts) ([][]byte, error) {
	if err := d2target.ValidateRenderTarget(diagram); err != nil {
		return nil, err
	}
	return renderMultiboard(diagram, opts)
}

func renderMultiboard(diagram *d2target.Diagram, opts *RenderOpts) ([][]byte, error) {
	var boards [][]byte
	for _, dl := range diagram.Layers {
		childrenBoards, err := renderMultiboard(dl, opts)
		if err != nil {
			return nil, err
		}
		boards = append(boards, childrenBoards...)
	}
	for _, dl := range diagram.Scenarios {
		childrenBoards, err := renderMultiboard(dl, opts)
		if err != nil {
			return nil, err
		}
		boards = append(boards, childrenBoards...)
	}
	for _, dl := range diagram.Steps {
		childrenBoards, err := renderMultiboard(dl, opts)
		if err != nil {
			return nil, err
		}
		boards = append(boards, childrenBoards...)
	}

	if !diagram.IsFolderOnly {
		if err := validateRenderLinks(diagram); err != nil {
			return boards, err
		}
		out, err := renderValidated(context.Background(), diagram, opts)
		if err != nil {
			return boards, err
		}
		boards = append([][]byte{out}, boards...)
		return boards, nil
	}
	return boards, nil
}

type customFillPatternSpec struct {
	pattern string
	color   string
}

func collectCustomFillPatterns(diagram *d2target.Diagram) []customFillPatternSpec {
	var specs []customFillPatternSpec
	seen := make(map[customFillPatternSpec]struct{})
	add := func(pattern, colorValue string) {
		p := strings.ToLower(pattern)
		if colorValue == "" || !svgtheme.FillPatternSupportsColor(p) {
			return
		}
		spec := customFillPatternSpec{pattern: p, color: colorValue}
		if _, ok := seen[spec]; ok {
			return
		}
		seen[spec] = struct{}{}
		specs = append(specs, spec)
	}
	add(diagram.Root.FillPattern, diagram.Root.FillPatternColor)
	for _, s := range diagram.Shapes {
		add(s.FillPattern, s.FillPatternColor)
	}
	if diagram.Legend != nil {
		for _, s := range diagram.Legend.Shapes {
			add(s.FillPattern, s.FillPatternColor)
		}
	}
	return specs
}

func buildCustomFillPattern(spec customFillPatternSpec, diagramHash string, inlineTheme *d2themes.Theme) (string, string) {
	key := svgtheme.FillPatternColorKey(spec.color)
	patternID := fmt.Sprintf("%s-%s-%s", spec.pattern, diagramHash, key)
	className := fmt.Sprintf("%s-overlay-%s", spec.pattern, key)
	cssRule := fmt.Sprintf("\n.%s .%s {\n\tfill: url(#%s);\n}", diagramHash, className, patternID)

	var paintAttr svg.Attribute
	if color.IsThemeColor(spec.color) {
		if inlineTheme != nil {
			paintAttr = svg.Attr("fill", d2themes.ResolveThemeColor(*inlineTheme, spec.color))
		} else {
			paintAttr = svg.Attr("class", "fill-"+spec.color)
		}
	} else if color.IsGradient(spec.color) {
		paintAttr = svg.Attr("fill", fmt.Sprintf("url('#%s')", color.UniqueGradientID(spec.color)))
	} else {
		paintAttr = svg.Attr("fill", spec.color)
	}

	var b strings.Builder
	b.WriteString(svg.OpenElement("pattern",
		svg.Attr("id", patternID),
		svg.Attr("x", "0"),
		svg.Attr("y", "0"),
		svg.Attr("width", "15"),
		svg.Attr("height", "15"),
		svg.Attr("patternUnits", "userSpaceOnUse"),
	))
	b.WriteByte('\n')
	switch spec.pattern {
	case "dots":
		for _, pt := range [][2]int{
			{2, 2}, {12, 2}, {12, 12}, {2, 12}, {2, 7}, {12, 7}, {7, 2}, {7, 12}, {7, 7},
		} {
			b.WriteString(svg.CompactEmptyElement("rect",
				svg.IntAttr("x", pt[0]),
				svg.IntAttr("y", pt[1]),
				svg.Attr("width", "1"),
				svg.Attr("height", "1"),
				paintAttr,
			))
			b.WriteByte('\n')
		}
	case "lines":
		for _, y := range []int{2, 7, 12} {
			b.WriteString(svg.CompactEmptyElement("rect",
				svg.IntAttr("y", y),
				svg.Attr("width", "15"),
				svg.Attr("height", "1"),
				paintAttr,
			))
			b.WriteByte('\n')
		}
	}
	b.WriteString(svg.CloseElement("pattern"))
	return cssRule, b.String()
}
