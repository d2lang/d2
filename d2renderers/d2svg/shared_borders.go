package d2svg

import (
	"strings"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/lib/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/svg"
)

func sharedShapeBorders(diagram *d2target.Diagram, effects map[int]crossingEffect, themes []d2themes.Theme) map[string]d2target.ShapeBorderPlan {
	covering := d2target.SharedBorderConnections(diagram.Connections, diagram.Shapes, func(i int) bool {
		return effects[i].id == "" && d2themes.OpaqueStrokeIn(diagram.Connections[i].Stroke, themes...)
	})
	return d2target.SharedShapeBorders(diagram.Shapes, func(i int) bool {
		s := diagram.Shapes[i]
		_, stroke := d2themes.ShapeTheme(s)
		// Source squares are normalized to rectangles. An unnormalized square
		// in a target has no SVG body.
		return s.Type != d2target.ShapeSquare && d2themes.OpaqueStrokeIn(stroke, themes...)
	}, covering)
}

// Keep the original body as the fill and hit target. Its remaining stroke and
// pattern stay in their original paint order, before the shape's contents.
func (w *objectWriter) borderedShape(body *d2themes.ThemableElement, plan d2target.ShapeBorder, rect *d2target.Shape, scope string, theme *d2themes.Theme) {
	if plan.Path == nil {
		w.element(body)
		return
	}
	// The custom-shape path loop reuses this element for subsequent contours.
	fill := body.Copy()
	overlay := fill.PatternOverlay()
	fill.FillPattern = ""
	fill.AddAttributes(svg.Attr("stroke-opacity", "0"))
	w.element(fill)
	if plan.Strip != nil {
		w.rectBorderStrip(body, plan.Strip, theme)
	} else if len(plan.Path) != 0 {
		var border *d2themes.ThemableElement
		// Leave room for the antialias fringe on both sides of the stroke.
		// On thin boxes the explicit path keeps the opposite border intact.
		if rect != nil && len(plan.RectCuts) != 0 && min(body.Width, body.Height) > rect.RenderedStrokeWidth()+4 {
			// The browser rasterizes native rectangles differently from generic
			// paths, even at corners far from the shared side. Keep the primitive.
			border = body.Copy()
			border.FillPattern = ""
			w.cutRectBorder(border, rect, scope, plan.RectCuts)
		} else {
			border = d2themes.NewThemableElement("path", theme)
			border.D = remainingBorderPath(plan.Path)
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
func (w *objectWriter) rectBorderStrip(body *d2themes.ThemableElement, strip *d2target.RectBorderStrip, theme *d2themes.Theme) {
	frame := d2themes.NewThemableElement("rect", theme)
	frame.X, frame.Y = float64(strip.X), float64(strip.Y)
	frame.Width, frame.Height = float64(strip.Width), float64(strip.Height)
	frame.Stroke, frame.Style, frame.Fill = body.Stroke, body.Style, color.None
	frame.AddAttributes(svg.Attr("pointer-events", "none"))
	w.element(frame)

	line := d2themes.NewThemableElement("line", theme)
	line.Stroke, line.Style = body.Stroke, body.Style
	line.AddAttributes(svg.Attr("pointer-events", "none"))
	for _, y := range strip.Horizontal {
		line.X1, line.X2 = frame.X, frame.X+frame.Width
		line.Y1, line.Y2 = float64(y), float64(y)
		w.element(line)
	}
	for _, x := range strip.Vertical {
		line.X1, line.X2 = float64(x), float64(x)
		line.Y1, line.Y2 = frame.Y, frame.Y+frame.Height
		w.element(line)
	}
}

type borderBox struct{ x1, y1, x2, y2 float64 }

func (b borderBox) attrs() []svg.Attribute {
	return []svg.Attribute{svg.FloatAttr("x", b.x1), svg.FloatAttr("y", b.y1),
		svg.FloatAttr("width", b.x2-b.x1), svg.FloatAttr("height", b.y2-b.y1)}
}

func (w *objectWriter) cutRectBorder(body *d2themes.ThemableElement, s *d2target.Shape, scope string, cuts []d2target.BorderCut) {
	x, y := body.X, body.Y
	right, bottom := x+body.Width, y+body.Height
	half := s.RenderedStrokeWidth() / 2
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

func remainingBorderPath(commands []svg.PathCommand) string {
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
