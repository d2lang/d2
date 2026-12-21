package d2sketch

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/patternassets"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	rough "github.com/d2lang/rough-go"
	"github.com/d2lang/util-go/go2"
)

var (
	floatRE = regexp.MustCompile(`\d+\.\d+`)
	// Rough emits only M, L and C commands, with comma-space separators
	// between control points. A sign or a command already delimits a number.
	pathSeparators = strings.NewReplacer(", -", "-", ", ", " ", " -", "-", " M", "M", " L", "L", " C", "C")
)

const (
	BG_COLOR = color.N7
	FG_COLOR = color.N1
)

func newGenerator() *rough.Generator {
	return rough.NewGenerator(&rough.Config{Options: &rough.Options{Seed: rough.Float64(1)}})
}

func baseOptions(strokeWidth float64) *rough.Options {
	return &rough.Options{
		Fill:        rough.String("#000"),
		Stroke:      rough.String("#000"),
		StrokeWidth: rough.Float64(strokeWidth),
		FillWeight:  rough.Float64(2),
		HachureGap:  rough.Float64(16),
		FillStyle:   rough.String("solid"),
		Bowing:      rough.Float64(2),
		Seed:        rough.Float64(1),
	}
}

// DefineFillPatterns adds reusable patterns that are overlayed on shapes with
// fill. This gives it a subtle streaky effect that subtly looks hand-drawn but
// not distractingly so.
func DefineFillPatterns(buf *bytes.Buffer, diagramHash string) {
	defineFillPatterns(buf, diagramHash, false)
}

// DefineSharedFillPatterns reuses the path between inks. Use DefineFillPatterns
// when a custom stylesheet can target the path inside each pattern.
func DefineSharedFillPatterns(buf *bytes.Buffer, diagramHash string) {
	defineFillPatterns(buf, diagramHash, true)
}

func defineFillPatterns(buf *bytes.Buffer, diagramHash string, share bool) {
	// All four inks use the same geometry. Keep the geometry in defs so a
	// theme switch can select a different ink without storing another path.
	type shade struct{ id, ink string }
	var used []shade
	for _, p := range [...]shade{
		{"bright", "rgba(0, 0, 0, 0.1)"},
		{"normal", "rgba(0, 0, 0, 0.16)"},
		{"dark", "rgba(0, 0, 0, 0.32)"},
		{"darker", "rgba(255, 255, 255, 0.24)"},
	} {
		p.id = "streaks-" + p.id + "-" + diagramHash
		if bytes.Contains(buf.Bytes(), []byte("url(#"+p.id+")")) {
			used = append(used, p)
		}
	}
	if len(used) == 0 {
		return
	}
	buf.WriteString("<defs>")
	pathID := "streak-path-" + diagramHash
	share = share && len(used) > 1
	if share {
		buf.WriteString(svg.EmptyElement("path", svg.Attr("id", pathID), svg.Attr("d", patternassets.StreakPathData()), svg.Attr("fill-rule", "evenodd"), svg.Attr("clip-rule", "evenodd")))
	}
	for _, pattern := range used {
		buf.WriteString(svg.OpenElement("pattern", svg.Attr("id", pattern.id), svg.Attr("patternUnits", "userSpaceOnUse"), svg.IntAttr("width", 100), svg.IntAttr("height", 100)))
		if !share {
			buf.WriteString(svg.EmptyElement("path", svg.Attr("d", patternassets.StreakPathData()), svg.Attr("fill", pattern.ink), svg.Attr("fill-rule", "evenodd"), svg.Attr("clip-rule", "evenodd")))
		} else {
			buf.WriteString(svg.EmptyElement("use", append(svg.HrefAttributes("#"+pathID), svg.Attr("fill", pattern.ink))...))
		}
		buf.WriteString("</pattern>")
	}
	buf.WriteString("</defs>")
}

// roundedRectPath returns SVG path data for a rectangle at the origin whose
// corners have the given radius, clamped like SVG's rx so it never exceeds half
// of the shorter side.
func roundedRectPath(width, height, radius float64) string {
	r := svgtheme.ClampBorderRadius(radius, width, height)
	f := svg.FormatFloat
	return fmt.Sprintf("M %s 0 H %s A %s %s 0 0 1 %s %s V %s A %s %s 0 0 1 %s %s H %s A %s %s 0 0 1 0 %s V %s A %s %s 0 0 1 %s 0 Z",
		f(r), f(width-r),
		f(r), f(r), f(width), f(r),
		f(height-r),
		f(r), f(r), f(width-r), f(height),
		f(r),
		f(r), f(r), f(height-r),
		f(r),
		f(r), f(r), f(r))
}

// Rectangle draws a hand-drawn rectangle. Without a border radius it is
// the plain rough.js rectangle, and with one the corners are rounded.
func Rectangle(g *rough.Generator, width, height float64, borderRadius int, options *rough.Options) rough.Drawable {
	if borderRadius <= 0 {
		return g.Rectangle(0, 0, width, height, options)
	}
	return g.Path(roundedRectPath(width, height, float64(borderRadius)), options)
}

func Rect(shape d2target.Shape, diagramHash string) (string, error) {
	g := newGenerator()
	paths, err := computeRoughPathData(g, Rectangle(g, float64(shape.Width), float64(shape.Height), shape.BorderRadius, baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}
	output, paint, stroke := pencilSVGPaint(shape, diagramHash, 0, 0)
	pathEl := svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = paint, stroke
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		pathEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	sketchOEl := svgtheme.NewThemableElement("rect", nil)
	sketchOEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	sketchOEl.Width = float64(shape.Width)
	sketchOEl.Height = float64(shape.Height)
	if shape.BorderRadius > 0 {
		sketchOEl.Rx = float64(shape.BorderRadius)
	}

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		sketchOEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	renderedSO, err := svgtheme.NewThemableSketchOverlay(sketchOEl, TexturePaint(shape, pathEl.Fill)).Render()
	if err != nil {
		return "", err
	}
	output += renderedSO

	return output, nil
}

func DoubleRect(shape d2target.Shape, diagramHash string) (string, error) {
	g := newGenerator()
	pathsBigRect, err := computeRoughPathData(g, Rectangle(g, float64(shape.Width), float64(shape.Height), shape.BorderRadius, baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}
	pathsSmallRect, err := computeRoughPathData(g, Rectangle(g,
		float64(shape.Width-d2target.INNER_BORDER_OFFSET*2),
		float64(shape.Height-d2target.INNER_BORDER_OFFSET*2),
		shape.BorderRadius,
		baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}

	output, paint, stroke := pencilSVGPaint(shape, diagramHash, 0, 0)

	pathEl := svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = paint, stroke
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		pathEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	for _, p := range pathsBigRect {
		pathEl.D = p
		output += pathEl.Render()
	}

	pathEl = svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X+d2target.INNER_BORDER_OFFSET), float64(shape.Pos.Y+d2target.INNER_BORDER_OFFSET))
	pathEl.Fill, pathEl.Stroke = svgtheme.ShapeTheme(shape)
	// No need for inner to double paint
	pathEl.Fill = "transparent"
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		pathEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	for _, p := range pathsSmallRect {
		pathEl.D = p
		output += pathEl.Render()
	}

	sketchOEl := svgtheme.NewThemableElement("rect", nil)
	sketchOEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	sketchOEl.Width = float64(shape.Width)
	sketchOEl.Height = float64(shape.Height)
	if shape.BorderRadius > 0 {
		sketchOEl.Rx = float64(shape.BorderRadius)
	}

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		sketchOEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	renderedSO, err := svgtheme.NewThemableSketchOverlay(sketchOEl, TexturePaint(shape, shape.Fill)).Render()
	if err != nil {
		return "", err
	}
	output += renderedSO

	return output, nil
}

func Oval(shape d2target.Shape, diagramHash string) (string, error) {
	g := newGenerator()
	paths, err := computeRoughPathData(g, g.Ellipse(
		float64(shape.Width/2), float64(shape.Height/2),
		float64(shape.Width), float64(shape.Height), baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}
	output, paint, stroke := pencilSVGPaint(shape, diagramHash, 0, 0)
	pathEl := svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = paint, stroke
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		pathEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	soElement := svgtheme.NewThemableElement("ellipse", nil)
	soElement.SetTranslate(float64(shape.Pos.X+shape.Width/2), float64(shape.Pos.Y+shape.Height/2))
	soElement.Rx = float64(shape.Width / 2)
	soElement.Ry = float64(shape.Height / 2)

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		soElement.SetMaskID(svg.LiteralID(diagramHash))
	}

	renderedSO, err := svgtheme.NewThemableSketchOverlay(
		soElement,
		TexturePaint(shape, pathEl.Fill),
	).Render()
	if err != nil {
		return "", err
	}
	output += renderedSO

	return output, nil
}

func DoubleOval(shape d2target.Shape, diagramHash string) (string, error) {
	g := newGenerator()
	pathsBigCircle, err := computeRoughPathData(g, g.Ellipse(
		float64(shape.Width/2), float64(shape.Height/2),
		float64(shape.Width), float64(shape.Height), baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}
	pathsSmallCircle, err := computeRoughPathData(g, g.Ellipse(
		float64(shape.Width/2), float64(shape.Height/2),
		float64(shape.Width-d2target.INNER_BORDER_OFFSET*2),
		float64(shape.Height-d2target.INNER_BORDER_OFFSET*2),
		baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}

	output, paint, stroke := pencilSVGPaint(shape, diagramHash, 0, 0)

	pathEl := svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = paint, stroke
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		pathEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	for _, p := range pathsBigCircle {
		pathEl.D = p
		output += pathEl.Render()
	}

	pathEl = svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = svgtheme.ShapeTheme(shape)
	// No need for inner to double paint
	pathEl.Fill = "transparent"
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		pathEl.SetMaskID(svg.LiteralID(diagramHash))
	}

	for _, p := range pathsSmallCircle {
		pathEl.D = p
		output += pathEl.Render()
	}
	soElement := svgtheme.NewThemableElement("ellipse", nil)
	soElement.SetTranslate(float64(shape.Pos.X+shape.Width/2), float64(shape.Pos.Y+shape.Height/2))
	soElement.Rx = float64(shape.Width / 2)
	soElement.Ry = float64(shape.Height / 2)

	if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
		soElement.SetMaskID(svg.LiteralID(diagramHash))
	}

	renderedSO, err := svgtheme.NewThemableSketchOverlay(
		soElement,
		TexturePaint(shape, shape.Fill),
	).Render()
	if err != nil {
		return "", err
	}
	output += renderedSO

	return output, nil
}

// TODO need to personalize this per shape like we do in Terrastruct app
func Paths(shape d2target.Shape, diagramHash string, paths []string) (string, error) {
	output, paint, stroke := pencilSVGPaint(shape, diagramHash, shape.Pos.X, shape.Pos.Y)
	for _, path := range paths {
		g := newGenerator()
		sketchPaths, err := computeRoughPathData(g, g.Path(path, baseOptions(shape.StrokeWidth)))
		if err != nil {
			return "", err
		}
		pathEl := svgtheme.NewThemableElement("path", nil)
		pathEl.Fill, pathEl.Stroke = paint, stroke
		pathEl.FillPattern = shape.FillPattern
		pathEl.FillPatternColor = shape.FillPatternColor
		pathEl.ClassName = "shape"
		pathEl.Style = shape.CSSStyle()

		if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
			pathEl.SetMaskID(svg.LiteralID(diagramHash))
		}

		for _, p := range sketchPaths {
			pathEl.D = p
			output += pathEl.Render()
		}

		soElement := svgtheme.NewThemableElement("path", nil)

		if shape.Label != "" && label.FromString(shape.LabelPosition).IsBorder() {
			soElement.SetMaskID(svg.LiteralID(diagramHash))
		}

		for _, p := range sketchPaths {
			soElement.D = p
			renderedSO, err := svgtheme.NewThemableSketchOverlay(
				soElement,
				TexturePaint(shape, pathEl.Fill),
			).Render()
			if err != nil {
				return "", err
			}
			output += renderedSO
		}
	}
	return output, nil
}

// Connection is retained for source compatibility. Its legacy textual
// attribute list is parsed and re-serialized before use.
// Deprecated: use ConnectionWithAttributes.
func Connection(connection d2target.Connection, path, attributes string) (string, error) {
	parsed, err := svg.ParseAttributes(attributes)
	if err != nil {
		return "", err
	}
	return ConnectionWithAttributes(connection, path, parsed)
}

func ConnectionWithAttributes(connection d2target.Connection, path string, attributes []svg.Attribute) (string, error) {
	return ConnectionWithStyle(connection, path, attributes, connection.CSSStyle())
}

// ConnectionWithStyle lets the SVG writer supply its scoped dash animation.
func ConnectionWithStyle(connection d2target.Connection, path string, attributes []svg.Attribute, style string) (string, error) {
	seenAttributes := map[string]struct{}{
		"class":  {},
		"d":      {},
		"fill":   {},
		"stroke": {},
		"style":  {},
	}
	for _, attribute := range attributes {
		name, err := attribute.Name()
		if err != nil {
			return "", err
		}
		if _, exists := seenAttributes[name]; exists {
			return "", fmt.Errorf("connection attribute %q conflicts with a renderer-controlled attribute", name)
		}
		seenAttributes[name] = struct{}{}
	}

	animatedClass := ""
	if connection.Animated {
		animatedClass = " animated-connection"
	}

	if connection.Animated {
		// If connection is animated and bidirectional
		if (connection.DstArrow == d2target.NoArrowhead && connection.SrcArrow == d2target.NoArrowhead) || (connection.DstArrow != d2target.NoArrowhead && connection.SrcArrow != d2target.NoArrowhead) {
			// There is no pure CSS way to animate bidirectional connections in two directions, so we split it up
			path1, path2, err := svg.SplitPath(path, 0.5)

			if err != nil {
				return "", err
			}

			pathEl1 := svgtheme.NewThemableElement("path", nil)
			pathEl1.D = path1
			pathEl1.Fill = color.None
			pathEl1.Stroke = connection.Stroke
			pathEl1.ClassName = fmt.Sprintf("connection%s", animatedClass)
			pathEl1.Style = style
			pathEl1.Style += "animation-direction: reverse;"
			pathEl1.AddAttributes(attributes...)

			pathEl2 := svgtheme.NewThemableElement("path", nil)
			pathEl2.D = path2
			pathEl2.Fill = color.None
			pathEl2.Stroke = connection.Stroke
			pathEl2.ClassName = fmt.Sprintf("connection%s", animatedClass)
			pathEl2.Style = style
			pathEl2.AddAttributes(attributes...)
			return pathEl1.Render() + " " + pathEl2.Render(), nil
		} else {
			pathEl := svgtheme.NewThemableElement("path", nil)
			pathEl.D = path
			pathEl.Fill = color.None
			pathEl.Stroke = connection.Stroke
			pathEl.ClassName = fmt.Sprintf("connection%s", animatedClass)
			pathEl.Style = style
			pathEl.AddAttributes(attributes...)
			return pathEl.Render(), nil
		}
	} else {
		roughness := 0.5
		g := newGenerator()
		paths, err := computeRoughPathData(g, g.Path(path, &rough.Options{
			Roughness: rough.Float64(roughness),
			Seed:      rough.Float64(1),
		}))
		if err != nil {
			return "", err
		}

		output := ""

		pathEl := svgtheme.NewThemableElement("path", nil)
		pathEl.Fill = color.None
		pathEl.Stroke = connection.Stroke
		pathEl.ClassName = fmt.Sprintf("connection%s", animatedClass)
		pathEl.Style = style
		pathEl.AddAttributes(attributes...)
		for _, p := range paths {
			pathEl.D = p
			output += pathEl.Render()
		}
		return output, nil
	}
}

// TODO cleanup
func Table(shape d2target.Shape) (string, error) {
	output := ""
	g := newGenerator()
	paths, err := computeRoughPathData(g, g.Rectangle(0, 0, float64(shape.Width), float64(shape.Height), baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}
	pathEl := svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = svgtheme.ShapeTheme(shape)
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()
	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	box := geo.NewBox(
		geo.NewPoint(float64(shape.Pos.X), float64(shape.Pos.Y)),
		float64(shape.Width),
		float64(shape.Height),
	)
	rowHeight := shape.SQLRowHeight()
	headerBox := geo.NewBox(box.TopLeft, box.Width, rowHeight)

	paths, err = computeRoughPathData(g, g.Rectangle(0, 0, float64(shape.Width), rowHeight, baseOptions(1)))
	if err != nil {
		return "", err
	}
	pathEl = svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill = shape.Fill
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "class_header"
	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	if shape.Label != "" {
		tl := label.InsideMiddleLeft.GetPointOnBox(
			headerBox,
			20,
			float64(shape.LabelWidth),
			float64(shape.LabelHeight),
		)

		textEl := svgtheme.NewThemableElement("text", nil)
		textEl.X = tl.X
		textEl.Y = tl.Y + float64(shape.LabelHeight)*3/4
		textEl.Fill = shape.GetFontColor()
		textEl.ClassName = "text"
		textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx",
			"start", 4+shape.FontSize,
		)
		textEl.SetText(shape.Label)
		output += textEl.Render()
	}

	var longestNameWidth int
	for _, f := range shape.Columns {
		longestNameWidth = go2.Max(longestNameWidth, f.Name.LabelWidth)
	}

	rowBox := geo.NewBox(box.TopLeft.Copy(), box.Width, rowHeight)
	rowBox.TopLeft.Y += headerBox.Height
	keyLayout := shape.PrimaryKeyLayout()
	for index, f := range shape.Columns {
		visible := shape.SQLRowVisibleHeight(rowBox.TopLeft.Y, rowHeight)
		if shape.RowReveal != nil && visible <= 0 {
			break
		}
		if visible < rowHeight {
			output += svg.OpenClippedViewport(rowBox.TopLeft.X, rowBox.TopLeft.Y, rowBox.Width, visible, rowBox.TopLeft.Y+(rowHeight-visible))
		}
		nameTL := label.InsideMiddleLeft.GetPointOnBox(
			rowBox,
			d2target.NamePadding,
			rowBox.Width,
			float64(shape.FontSize),
		)
		constraintTR := label.InsideMiddleRight.GetPointOnBox(
			rowBox,
			d2target.TypePadding,
			0,
			float64(shape.FontSize),
		)

		textEl := svgtheme.NewThemableElement("text", nil)
		textEl.X = nameTL.X
		textEl.Y = nameTL.Y + float64(shape.FontSize)*3/4
		textEl.Fill = shape.PrimaryAccentColor
		textEl.ClassName = "text"
		textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx", "start", float64(shape.FontSize))
		textEl.SetText(f.Name.Label)
		output += textEl.Render()

		textEl.X = nameTL.X + float64(longestNameWidth) + 2*d2target.NamePadding
		textEl.Fill = shape.NeutralAccentColor
		textEl.SetText(f.Type.Label)
		output += textEl.Render()

		textEl.X = constraintTR.X
		constraint, span := keyLayout.Constraint(index, f.ConstraintAbbr())
		constraintOffset := rowHeight * float64(max(0, span-1)) / 2
		textEl.Y = constraintTR.Y + float64(shape.FontSize)*3/4 + constraintOffset
		textEl.Fill = shape.SecondaryAccentColor
		textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx;letter-spacing:2px", "end", float64(shape.FontSize))
		textEl.SetText(constraint)
		output += textEl.Render()
		if visible < rowHeight {
			output += "</svg>"
		}
		y, _, last := shape.SQLRowDivider(index, rowBox.TopLeft.Y+rowHeight, 0)
		rowBox.TopLeft.Y = y

		lineEnd := rowBox.TopLeft.X + rowBox.Width
		if inset := keyLayout.DividerInset(index, shape.FontSize); !last && inset > 0 {
			// Sketch constraints use additional letter spacing and right padding.
			lineEnd = max(rowBox.TopLeft.X, lineEnd-inset-(d2target.TypePadding-d2target.NamePadding)-4)
		}
		paths, err = computeRoughPathData(g, g.Line(
			rowBox.TopLeft.X, rowBox.TopLeft.Y,
			lineEnd, rowBox.TopLeft.Y,
			baseOptions(1)))
		if err != nil {
			return "", err
		}
		pathEl := svgtheme.NewThemableElement("path", nil)
		pathEl.Fill = shape.Fill
		pathEl.FillPattern = shape.FillPattern
		pathEl.FillPatternColor = shape.FillPatternColor
		for _, p := range paths {
			pathEl.D = p
			output += pathEl.Render()
		}
		if last {
			break
		}
	}

	sketchOEl := svgtheme.NewThemableElement("rect", nil)
	sketchOEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	sketchOEl.Width = float64(shape.Width)
	sketchOEl.Height = float64(shape.Height)
	renderedSO, err := svgtheme.NewThemableSketchOverlay(sketchOEl, pathEl.Fill).Render()
	if err != nil {
		return "", err
	}
	output += renderedSO

	return output, nil
}

func Class(shape d2target.Shape) (string, error) {
	output := ""
	g := newGenerator()
	paths, err := computeRoughPathData(g, g.Rectangle(0, 0, float64(shape.Width), float64(shape.Height), baseOptions(shape.StrokeWidth)))
	if err != nil {
		return "", err
	}
	pathEl := svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill, pathEl.Stroke = svgtheme.ShapeTheme(shape)
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "shape"
	pathEl.Style = shape.CSSStyle()
	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	box := geo.NewBox(
		geo.NewPoint(float64(shape.Pos.X), float64(shape.Pos.Y)),
		float64(shape.Width),
		float64(shape.Height),
	)

	rowHeight := box.Height / float64(2+len(shape.Class.Fields)+len(shape.Class.Methods))
	headerBox := geo.NewBox(box.TopLeft, box.Width, 2*rowHeight)

	paths, err = computeRoughPathData(g, g.Rectangle(0, 0, float64(shape.Width), headerBox.Height, baseOptions(1)))
	if err != nil {
		return "", err
	}
	pathEl = svgtheme.NewThemableElement("path", nil)
	pathEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	pathEl.Fill = shape.Fill
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "class_header"
	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	sketchOEl := svgtheme.NewThemableElement("rect", nil)
	sketchOEl.SetTranslate(float64(shape.Pos.X), float64(shape.Pos.Y))
	sketchOEl.Width = float64(shape.Width)
	sketchOEl.Height = headerBox.Height
	renderedSO, err := svgtheme.NewThemableSketchOverlay(sketchOEl, pathEl.Fill).Render()
	if err != nil {
		return "", err
	}
	output += renderedSO

	if shape.Label != "" {
		tl := label.InsideMiddleCenter.GetPointOnBox(
			headerBox,
			0,
			float64(shape.LabelWidth),
			float64(shape.LabelHeight),
		)

		textEl := svgtheme.NewThemableElement("text", nil)
		textEl.X = tl.X + float64(shape.LabelWidth)/2
		textEl.Y = tl.Y + float64(shape.LabelHeight)*3/4
		textEl.Fill = shape.GetFontColor()
		textEl.ClassName = "text-mono"
		textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx",
			"middle",
			4+shape.FontSize,
		)
		textEl.SetText(shape.Label)
		output += textEl.Render()
	}

	rowBox := geo.NewBox(box.TopLeft.Copy(), box.Width, rowHeight)
	rowBox.TopLeft.Y += headerBox.Height
	for _, f := range shape.Fields {
		output += classRow(shape, rowBox, f.VisibilityToken(), f.Name, f.Type, float64(shape.FontSize))
		rowBox.TopLeft.Y += rowHeight
	}

	paths, err = computeRoughPathData(g, g.Line(
		rowBox.TopLeft.X, rowBox.TopLeft.Y,
		rowBox.TopLeft.X+rowBox.Width, rowBox.TopLeft.Y,
		baseOptions(1)))
	if err != nil {
		return "", err
	}
	pathEl = svgtheme.NewThemableElement("path", nil)
	pathEl.Fill = shape.Fill
	pathEl.FillPattern = shape.FillPattern
	pathEl.FillPatternColor = shape.FillPatternColor
	pathEl.ClassName = "class_header"
	for _, p := range paths {
		pathEl.D = p
		output += pathEl.Render()
	}

	for _, m := range shape.Methods {
		output += classRow(shape, rowBox, m.VisibilityToken(), m.Name, m.Return, float64(shape.FontSize))
		rowBox.TopLeft.Y += rowHeight
	}

	return output, nil
}

func classRow(shape d2target.Shape, box *geo.Box, prefix, nameText, typeText string, fontSize float64) string {
	output := ""
	prefixTL := label.InsideMiddleLeft.GetPointOnBox(
		box,
		d2target.PrefixPadding,
		box.Width,
		fontSize,
	)
	typeTR := label.InsideMiddleRight.GetPointOnBox(
		box,
		d2target.TypePadding,
		0,
		fontSize,
	)

	textEl := svgtheme.NewThemableElement("text", nil)
	textEl.X = prefixTL.X
	textEl.Y = prefixTL.Y + fontSize*3/4
	textEl.Fill = shape.PrimaryAccentColor
	textEl.ClassName = "text-mono"
	textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx", "start", fontSize)
	textEl.SetText(prefix)
	output += textEl.Render()

	textEl.X = prefixTL.X + d2target.PrefixWidth
	textEl.Fill = shape.Fill
	textEl.SetText(nameText)
	output += textEl.Render()

	textEl.X = typeTR.X
	textEl.Y = typeTR.Y + fontSize*3/4
	textEl.Fill = shape.SecondaryAccentColor
	textEl.Style = fmt.Sprintf("text-anchor:%s;font-size:%vpx", "end", fontSize)
	textEl.SetText(typeText)
	output += textEl.Render()

	return output
}

func computeRoughPathData(g *rough.Generator, drawable rough.Drawable) ([]string, error) {
	return extractPathData(computeRoughPaths(g, drawable))
}

func computeRoughPaths(g *rough.Generator, drawable rough.Drawable) []roughPath {
	pathInfos := g.ToPaths(drawable)
	paths := make([]roughPath, 0, len(pathInfos))
	for _, path := range pathInfos {
		paths = append(paths, roughPath{
			Attrs: attrs{D: compactPathData(path.D)},
			Style: style{
				Stroke:      path.Stroke,
				StrokeWidth: rough.NumberString(path.StrokeWidth),
				Fill:        path.Fill,
			},
		})
	}
	return paths
}

type attrs struct {
	D string `json:"d"`
}

type style struct {
	Stroke      string `json:"stroke,omitempty"`
	StrokeWidth string `json:"strokeWidth,omitempty"`
	Fill        string `json:"fill,omitempty"`
}

type roughPath struct {
	Attrs attrs `json:"attrs"`
	Style style `json:"style"`
}

func (rp roughPath) StyleCSS() string {
	style := ""
	if rp.Style.StrokeWidth != "" {
		style += fmt.Sprintf("stroke-width:%s;", rp.Style.StrokeWidth)
	}
	return style
}

func compactPathData(pathData string) string {
	data := floatRE.ReplaceAllStringFunc(pathData, func(number string) string {
		// Preserve the six fractional digits historically emitted by D2.
		end := min(len(number), strings.IndexByte(number, '.')+7)
		number = strings.TrimSuffix(strings.TrimRight(number[:end], "0"), ".")
		if strings.HasPrefix(number, "0.") {
			return number[1:]
		}
		return number
	})
	return pathSeparators.Replace(data)
}

func extractPathData(roughPaths []roughPath) ([]string, error) {
	var paths []string
	for _, rp := range roughPaths {
		paths = append(paths, rp.Attrs.D)
	}
	return paths, nil
}

func arrowOptions(stroke string, strokeWidth, seed float64) *rough.Options {
	return &rough.Options{
		StrokeWidth: rough.Float64(strokeWidth),
		Stroke:      rough.String(stroke),
		Seed:        rough.Float64(seed),
	}
}

func solidArrowOptions(stroke, fill string, strokeWidth, fillWeight, seed float64) *rough.Options {
	o := arrowOptions(stroke, strokeWidth, seed)
	o.Fill = rough.String(fill)
	o.FillStyle = rough.String("solid")
	if fillWeight >= 0 {
		o.FillWeight = rough.Float64(fillWeight)
	}
	return o
}

func arrowheadDrawable(g *rough.Generator, arrowhead d2target.Arrowhead, stroke string, strokeWidth float64) (arrow rough.Drawable, extra *rough.Drawable, ok bool) {
	// Note: selected each seed that looks the good for consistent renders
	switch arrowhead {
	case d2target.ArrowArrowhead, d2target.LineArrowhead:
		arrow = g.LinearPath([]rough.Point{{-10, -4}, {0, 0}, {-10, 4}}, arrowOptions(stroke, strokeWidth, 3))
	case d2target.TriangleArrowhead:
		arrow = g.Polygon([]rough.Point{{-10, -4}, {0, 0}, {-10, 4}}, solidArrowOptions(stroke, stroke, strokeWidth, -1, 2))
	case d2target.UnfilledTriangleArrowhead:
		arrow = g.Polygon([]rough.Point{{-10, -4}, {0, 0}, {-10, 4}}, solidArrowOptions(stroke, BG_COLOR, strokeWidth, -1, 2))
	case d2target.DiamondArrowhead:
		arrow = g.Polygon([]rough.Point{{-20, 0}, {-10, 5}, {0, 0}, {-10, -5}, {-20, 0}}, solidArrowOptions(stroke, BG_COLOR, strokeWidth, -1, 1))
	case d2target.FilledDiamondArrowhead:
		o := solidArrowOptions(stroke, stroke, strokeWidth, 4, 1)
		o.FillStyle = rough.String("zigzag")
		arrow = g.Polygon([]rough.Point{{-20, 0}, {-10, 5}, {0, 0}, {-10, -5}, {-20, 0}}, o)
	case d2target.CrossArrowhead:
		arrow = g.LinearPath([]rough.Point{{-6, -6}, {6, 6}, {0, 0}, {-6, 6}, {0, 0}, {6, -6}}, arrowOptions(stroke, strokeWidth, 3))
	case d2target.CfManyRequired:
		arrow = g.Path("M-15,-10 -15,10 M0,10 -15,0 M0,-10 -15,0", solidArrowOptions(stroke, stroke, strokeWidth, 4, 2))
	case d2target.CfMany:
		arrow = g.Path("M0,10 -15,0 M0,-10 -15,0", solidArrowOptions(stroke, stroke, strokeWidth, 4, 8))
		d := g.Circle(-20, 0, 8, solidArrowOptions(stroke, BG_COLOR, strokeWidth, 1, 4))
		extra = &d
	case d2target.CfOneRequired:
		arrow = g.Path("M-15,-10 -15,10 M-10,-10 -10,10", solidArrowOptions(stroke, stroke, strokeWidth, 4, 2))
	case d2target.CfOne:
		arrow = g.Path("M-10,-10 -10,10", solidArrowOptions(stroke, stroke, strokeWidth, 4, 3))
		d := g.Circle(-20, 0, 8, solidArrowOptions(stroke, BG_COLOR, strokeWidth, 1, 5))
		extra = &d
	case d2target.CircleArrowhead:
		arrow = g.Circle(-2, -1, 8, solidArrowOptions(stroke, BG_COLOR, strokeWidth, 1, 5))
	case d2target.BoxArrowhead:
		arrow = g.Polygon([]rough.Point{{0, -10}, {0, 10}, {-20, 10}, {-20, -10}}, solidArrowOptions(stroke, BG_COLOR, strokeWidth, -1, 1))
	case d2target.FilledBoxArrowhead:
		arrow = g.Polygon([]rough.Point{{0, -10}, {0, 10}, {-20, 10}, {-20, -10}}, solidArrowOptions(stroke, stroke, strokeWidth, -1, 1))
	default:
		return rough.Drawable{}, nil, false
	}
	return arrow, extra, true
}

// ArrowheadPlacement positions a sketch arrowhead's local geometry in diagram
// coordinates. Gradient paints use the same placement as the rendered paths.
func ArrowheadPlacement(connection d2target.Connection, isTarget bool, adjustment *geo.Point) (anchor geo.Point, degrees float64) {
	if isTarget {
		last := len(connection.Route) - 1
		segment := geo.NewSegment(connection.Route[last-1], connection.Route[last])
		return geo.Point{X: segment.End.X + adjustment.X, Y: segment.End.Y + adjustment.Y}, segment.ToVector().Degrees()
	}
	segment := geo.NewSegment(connection.Route[0], connection.Route[1])
	return geo.Point{X: segment.Start.X + adjustment.X, Y: segment.Start.Y + adjustment.Y}, segment.ToVector().Reverse().Degrees()
}

func Arrowheads(connection d2target.Connection, srcAdj, dstAdj *geo.Point) (string, error) {
	return ArrowheadsWithPaint(connection, srcAdj, dstAdj, connection.Stroke, connection.Stroke)
}

// ArrowheadsWithPaint accepts a paint for each endpoint in its local coordinates.
func ArrowheadsWithPaint(connection d2target.Connection, srcAdj, dstAdj *geo.Point, srcStroke, dstStroke string) (string, error) {
	var arrowPaths []string
	for _, end := range []struct {
		arrow      d2target.Arrowhead
		adjustment *geo.Point
		stroke     string
		isTarget   bool
	}{
		{connection.SrcArrow, srcAdj, srcStroke, false},
		{connection.DstArrow, dstAdj, dstStroke, true},
	} {
		if end.arrow == d2target.NoArrowhead {
			continue
		}
		g := newGenerator()
		arrow, extra, ok := arrowheadDrawable(g, end.arrow, end.stroke, connection.StrokeWidth)
		if !ok {
			return "", nil
		}
		anchor, angle := ArrowheadPlacement(connection, end.isTarget, end.adjustment)
		transform := fmt.Sprintf("translate(%s %s) rotate(%v)", svg.FormatFloat(anchor.X), svg.FormatFloat(anchor.Y), angle)
		roughPaths := computeRoughPaths(g, arrow)
		if extra != nil {
			roughPaths = append(roughPaths, computeRoughPaths(g, *extra)...)
		}
		pathEl := svgtheme.NewThemableElement("path", nil)
		pathEl.ClassName = "connection"
		pathEl.AddAttributes(svg.Attr("transform", transform))
		for _, rp := range roughPaths {
			pathEl.D = rp.Attrs.D
			pathEl.Fill = rp.Style.Fill
			pathEl.Stroke = rp.Style.Stroke
			pathEl.Style = rp.StyleCSS()
			arrowPaths = append(arrowPaths, pathEl.Render())
		}
	}
	return strings.Join(arrowPaths, " "), nil
}
