package d2svg

import (
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/borderplan"
	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

func sharedShapeBorders(diagram *d2target.Diagram, effects map[int]crossingEffect, themes []d2themes.Theme) (map[string]borderplan.ShapeBorderPlan, map[int]bool) {
	eligibleShape := func(i int) bool {
		s := diagram.Shapes[i]
		if s.StrokeOpacity > 0 && s.StrokeOpacity < 1 {
			return false
		}
		_, stroke := svgtheme.ShapeTheme(s)
		// drawShape renders the normalized rectangle and oval primitives.
		// Raw target aliases do not paint a body that could cover a border.
		return s.Type != d2target.ShapeSquare && s.Type != d2target.ShapeCircle && shareableSVGStroke(stroke, s.Classes, themes)
	}
	covering, borderOwned := borderplan.SharedBorderConnections(diagram.Connections, diagram.Shapes, func(i int) bool {
		c := &diagram.Connections[i]
		return effects[i].id == "" && !hollowArrowhead(c.SrcArrow) && !hollowArrowhead(c.DstArrow) && shareableSVGStroke(c.Stroke, c.Classes, themes)
	}, eligibleShape)
	return borderplan.SharedShapeBorders(diagram.Shapes, eligibleShape, covering), borderOwned
}

// Keep the original body as the fill and hit target. Its remaining stroke and
// pattern stay in their original paint order, before the shape's contents.
func (w *objectWriter) borderedShape(body *svgtheme.ThemableElement, plan borderplan.ShapeBorder, rect *d2target.Shape, scope string, theme *d2themes.Theme) {
	if plan.Path == nil {
		w.element(body)
		return
	}
	// The custom-shape path loop reuses this element for subsequent contours.
	fill := body.Copy()
	overlay := fill.PatternOverlay()
	fill.FillPattern = ""
	fill.FillPatternColor = ""
	fill.AddAttributes(svg.Attr("stroke-opacity", "0"))
	w.element(fill)
	if len(plan.Path) != 0 {
		var border *svgtheme.ThemableElement
		// Leave room for the antialias fringe on both sides of the stroke.
		// On thin boxes the explicit path keeps the opposite border intact.
		if rect != nil && len(plan.RectCuts) != 0 && min(body.Width, body.Height) > rect.StrokeWidth+4 {
			// The browser rasterizes native rectangles differently from generic
			// paths, even at corners far from the shared side. Keep the primitive.
			border = body.Copy()
			border.FillPattern = ""
			border.FillPatternColor = ""
			w.cutRectBorder(border, rect, scope, plan.RectCuts)
		} else {
			border = svgtheme.NewThemableElement("path", theme)
			border.D = shapePathData(plan.Path)
			border.Stroke, border.Style = body.Stroke, body.Style
		}
		border.Fill = color.None
		border.AddAttributes(svg.Attr("pointer-events", "none"))
		w.element(border)
	}
	if overlay != nil {
		w.element(overlay)
	}
}

// The cells retain their individual fills and hit targets. Paint their full
// outside contour first so the sides remain continuous through each T-junction.
func (w *objectWriter) rectBorderRegion(region *borderplan.RectBorderRegion, stroke, style string, classes []string, theme *d2themes.Theme) {
	// Keep the geometry outside each cell's group and link. SVG includes even
	// pointer-inert descendants when sizing a link's keyboard focus outline.
	w.openGroup(append([]string{"shared-border"}, classes...), "", svg.Attr("pointer-events", "none"), svg.Attr("aria-hidden", "true"))
	x, y := float64(region.X), float64(region.Y)
	width, height := float64(region.Width), float64(region.Height)
	var frame *svgtheme.ThemableElement
	if len(region.Outline) == 0 {
		frame = svgtheme.NewThemableElement("rect", theme)
		frame.X, frame.Y, frame.Width, frame.Height = x, y, width, height
	} else {
		frame = svgtheme.NewThemableElement("path", theme)
		frame.D = shapePathData(region.Outline)
	}
	frame.Stroke, frame.Style, frame.Fill, frame.ClassName = stroke, style, color.None, "shape"
	w.element(frame)

	line := svgtheme.NewThemableElement("line", theme)
	line.Stroke, line.Style, line.ClassName = stroke, style, "shape"
	for _, divider := range region.Dividers {
		line.X1, line.Y1 = divider.From.X, divider.From.Y
		line.X2, line.Y2 = divider.To.X, divider.To.Y
		w.element(line)
	}
	w.buf.WriteString("</g>")
}

type borderBox struct{ x1, y1, x2, y2 float64 }

func (b borderBox) attrs() []svg.Attribute {
	return []svg.Attribute{svg.FloatAttr("x", b.x1), svg.FloatAttr("y", b.y1),
		svg.FloatAttr("width", b.x2-b.x1), svg.FloatAttr("height", b.y2-b.y1)}
}

func (w *objectWriter) cutRectBorder(body *svgtheme.ThemableElement, s *d2target.Shape, scope string, cuts []borderplan.BorderCut) {
	x, y := body.X, body.Y
	right, bottom := x+body.Width, y+body.Height
	half := s.StrokeWidth / 2
	pad := half + 2
	bounds := borderBox{x - pad, y - pad, right + pad, bottom + pad}
	id := svg.LiteralID(scope + "-border-" + svg.SVGID(s.ID))

	// A mask expresses the union of cuts even when two cuts meet at a corner.
	w.buf.WriteString(svg.OpenElement("mask", append(bounds.attrs(), svg.Attr("id", id.String()), svg.Attr("maskUnits", "userSpaceOnUse"))...))
	w.buf.WriteString(svg.EmptyElement("rect", append(bounds.attrs(), svg.Attr("fill", "white"))...))
	for _, cut := range cuts {
		a, b := cut.From, cut.To
		hole := borderBox{min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y)}
		if cut.Curved {
			// The tangents at the two ends bound the corner's quadrant.
			// Extending past them would remove the adjoining straight border.
			if hole.x1 == x {
				hole.x1 -= pad
			}
			if hole.x2 == right {
				hole.x2 += pad
			}
			if hole.y1 == y {
				hole.y1 -= pad
			}
			if hole.y2 == bottom {
				hole.y2 += pad
			}
			w.buf.WriteString(svg.EmptyElement("rect", append(hole.attrs(), svg.Attr("fill", "black"))...))
			continue
		}
		// At a square corner, assign each half of the join to the nearest
		// side. A rectangular hole would bite into the perpendicular stroke.
		horizontal := a.Y == b.Y
		lo, hi, axis, minSide, maxSide := hole.x1, hole.x2, a.Y, x, right
		if !horizontal {
			lo, hi, axis, minSide, maxSide = hole.y1, hole.y2, a.X, y, bottom
		}
		d := min(pad, (hi-lo)/2)
		start, end := lo, hi
		if lo == minSide {
			start += d
		}
		if hi == maxSide {
			end -= d
		}
		points := func(u, v float64) string {
			if !horizontal {
				u, v = v, u
			}
			return svg.FormatFloat(u) + "," + svg.FormatFloat(v)
		}
		polygon := strings.Join([]string{points(lo, axis), points(start, axis-pad), points(end, axis-pad),
			points(hi, axis), points(end, axis+pad), points(start, axis+pad)}, " ")
		w.buf.WriteString(svg.EmptyElement("polygon", svg.Attr("points", polygon), svg.Attr("fill", "black")))
	}
	w.buf.WriteString("</mask>")
	body.SetMaskID(id)
}

func shapePathData(commands []svg.PathCommand) string {
	var path strings.Builder
	pair := func(p geo.Point) {
		path.WriteByte(' ')
		path.WriteString(svg.FormatFloat(p.X))
		path.WriteByte(' ')
		path.WriteString(svg.FormatFloat(p.Y))
	}
	for i, cmd := range commands {
		if i > 0 {
			path.WriteByte(' ')
		}
		switch cmd.Kind {
		case svg.PathCommandMove:
			path.WriteByte('M')
		case svg.PathCommandLine:
			path.WriteByte('L')
		case svg.PathCommandCubic:
			path.WriteByte('C')
			pair(cmd.Control1)
			pair(cmd.Control2)
		case svg.PathCommandClose:
			path.WriteByte('Z')
			continue
		}
		pair(cmd.End)
	}
	return path.String()
}
