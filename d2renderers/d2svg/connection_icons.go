package d2svg

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

// drawConnectionIcon paints upright artwork around a center in local coordinates.
func drawConnectionIcon(w *objectWriter, c *d2target.Connection, center geo.Point, fill string, theme *d2themes.Theme) {
	size := c.IconSize()
	radius := float64(size) / 2
	if c.Icon == nil {
		labeled := c.IconLabel != ""
		shapeFill := fill
		shapeStroke := ""
		strokeWidth := 0.0
		if labeled {
			shapeFill = color.B6
			shapeStroke = color.B1
			strokeWidth = c.IconBadgeStrokeWidth()
		}
		if c.IconFill != "" {
			shapeFill = c.IconFill
		}
		if c.IconStroke != "" {
			shapeStroke = c.IconStroke
			if strokeWidth == 0 {
				strokeWidth = 1.5
			}
		}
		shapeStyle := ""
		if strokeWidth > 0 && shapeStroke != "" {
			shapeStyle = "stroke-width:" + svg.FormatFloat(strokeWidth) + ";stroke-linejoin:round"
		}
		if vertices := c.IconPolygon(center); len(vertices) != 0 {
			polygon := svgtheme.NewThemableElement("polygon", theme)
			points := make([]string, len(vertices))
			for i, pt := range vertices {
				points[i] = svg.FormatFloat(pt.X) + "," + svg.FormatFloat(pt.Y)
			}
			polygon.Points, polygon.Fill = strings.Join(points, " "), shapeFill
			if shapeStroke != "" {
				polygon.Stroke = shapeStroke
			}
			if shapeStyle != "" {
				polygon.Style = shapeStyle
			}
			w.element(polygon)
		} else {
			dot := svgtheme.NewThemableElement("circle", theme)
			dot.Cx, dot.Cy, dot.R, dot.Fill = center.X, center.Y, c.IconCircleRadius(), shapeFill
			if shapeStroke != "" {
				dot.Stroke = shapeStroke
			}
			if shapeStyle != "" {
				dot.Style = shapeStyle
			}
			w.element(dot)
		}
		if labeled {
			fontColor := color.N1
			if c.IconFontColor != "" {
				fontColor = c.IconFontColor
			}
			labelEl := svgtheme.NewThemableElement("text", theme)
			labelEl.X = c.IconLabelCenter(center).X
			labelEl.Y = c.IconLabelBaseline(center)
			labelEl.Fill = fontColor
			labelEl.ClassName = "text-semibold"
			labelEl.Style = fmt.Sprintf("text-anchor:middle;font-size:%dpx", c.IconLabelFontSize())
			w.label(labelEl, c.IconLabel, float64(c.IconLabelFontSize()))
		}
		return
	}
	attrs := []svg.Attribute{
		svg.Attr("href", c.Icon.String()),
		svg.FloatAttr("x", center.X-radius), svg.FloatAttr("y", center.Y-radius),
		svg.IntAttr("width", size), svg.IntAttr("height", size),
	}
	if c.IconBorderRadius != 0 {
		attrs = append(attrs, svg.Attr("clip-path", "inset(0 round "+svg.FormatFloat(c.IconBorderRadius)+"px)"))
	}
	fmt.Fprint(w, svg.EmptyElement("image", attrs...))
}

func drawMovingConnectionIcons(w *objectWriter, scope string, c *d2target.Connection, shapes map[string]d2target.Shape, fill string, theme *d2themes.Theme) {
	if c.IconPositions != nil && len(c.IconPositions) == 0 {
		return
	}
	if s := c.IconSchedule; s != nil {
		if len(s.Carried) == 0 && (math.IsInf(s.Period, 1) || !s.FixedLayer && s.First >= float64(s.DurationMS)/1000) {
			return
		}
		scope += "-t" + strconv.Itoa(s.StartMS)
	}
	path := c.IconMotionPath(shapes[c.Src].StrokeWidth, shapes[c.Dst].StrokeWidth)
	period := path.LaunchPeriod(c.IconAnimation)
	if path.Length() <= 0 || c.IconSchedule == nil && c.IconPositions == nil && (math.IsInf(period, 1) || !(period > 0)) {
		return
	}
	// Define the image only once, including when the CLI bundles it as a data URI.
	id := svg.ScopedID(scope+"-flow-", c.ID, "-icon")
	fmt.Fprint(w, "<defs>", svg.OpenElement("g", svg.Attr("id", id.String())))
	drawConnectionIcon(w, c, geo.Point{}, fill, theme)
	fmt.Fprint(w, "</g>")
	routeID := svg.ScopedID(scope+"-flow-", c.ID, "-path")
	var line, cssShape strings.Builder
	if c.IconPositions == nil {
		for i, pt := range path.Points {
			x, y := svg.FormatFloat(pt.X), svg.FormatFloat(pt.Y)
			if i == 0 {
				line.WriteByte('M')
			} else {
				line.WriteByte('L')
			}
			line.WriteString(x)
			line.WriteByte(' ')
			line.WriteString(y)
			if c.IconSchedule != nil {
				if i == 0 {
					cssShape.WriteString("from ")
				} else {
					cssShape.WriteString(",line to ")
				}
				cssShape.WriteString(x)
				cssShape.WriteString("px ")
				cssShape.WriteString(y)
				cssShape.WriteString("px")
			}
		}
		if c.IconSchedule == nil {
			fmt.Fprint(w, svg.EmptyElement("path", svg.Attr("id", routeID.String()), svg.Attr("d", line.String())))
		}
	}
	fmt.Fprint(w, "</defs>")
	href := svg.Attr("href", "#"+id.String())
	use := func(pt geo.Point) {
		fmt.Fprint(w, svg.EmptyElement("use", href, svg.FloatAttr("x", pt.X), svg.FloatAttr("y", pt.Y)))
	}

	fmt.Fprint(w, svg.OpenElement("g", svg.Attr("class", "d2-moving-icons"), svg.Attr("pointer-events", "none")))
	if s := c.IconSchedule; s != nil {
		drawScheduledIcons(w, s, href, line.String(), cssShape.String())
	} else if c.IconPositions != nil {
		for _, pt := range c.IconPositions {
			use(pt)
		}
	} else {
		drawLoopingIcons(w, path.TransitDuration(c.IconAnimation), period, href, routeID.String())
	}
	fmt.Fprint(w, "</g>", svg.OpenElement("g", svg.Attr("class", "d2-still-icon"), svg.Attr("pointer-events", "none")))
	use(path.PointAt(path.Length() / 2))
	fmt.Fprint(w, "</g>")
}

func drawLoopingIcons(w *objectWriter, travel, period float64, href svg.Attribute, routeID string) {
	slots := min(d2target.MaxMovingIconsPerConnection, max(1, int(math.Ceil(travel/period))))
	loop := period * float64(slots)
	active := min(1., travel/loop)
	// The clock has more precision than pixel coordinates: small rate values
	// can place a subsecond journey inside a very long repeating period.
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for i := 0; i < slots; i++ {
		clock := []svg.Attribute{svg.Attr("dur", number(loop)+"s"), svg.Attr("repeatCount", "indefinite")}
		if i > 0 {
			clock = append(clock, svg.Attr("begin", number(-float64(i)*period)+"s"))
		}
		motion := append([]svg.Attribute{}, clock...)
		if active < 1 {
			motion = append(motion, svg.Attr("calcMode", "linear"), svg.Attr("keyPoints", "0;1;1"), svg.Attr("keyTimes", "0;"+number(active)+";1"))
		}
		fmt.Fprint(w, "<g>", svg.EmptyElement("use", href), svg.OpenElement("animateMotion", motion...), svg.EmptyElement("mpath", svg.Attr("href", "#"+routeID)), "</animateMotion>")
		if active < 1 {
			fade := append(clock, svg.Attr("attributeName", "opacity"), svg.Attr("calcMode", "discrete"), svg.Attr("values", "1;0"), svg.Attr("keyTimes", "0;"+number(active)))
			fmt.Fprint(w, svg.EmptyElement("animate", fade...))
		}
		fmt.Fprint(w, "</g>")
	}
}
