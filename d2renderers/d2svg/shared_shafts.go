package d2svg

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/borderplan"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/d2sketch"
	"github.com/d2lang/d2/internal/svg"
)

// A D2 class can also be a selector in the built-in SVG stylesheets. Keep
// paint on its authored object when that selector changes group compositing,
// animation, visibility, or the stroke/fill used by its descendants.
func shareableSVGClasses(classes []string) bool {
	for _, value := range classes {
		for class := range strings.FieldsSeq(value) {
			switch class {
			case "shape", "connection", "animated-shape", "animated-connection", "appendix-icon", "d2-moving-icons", "d2-still-icon":
				return false
			}
			if isThemeClass(class) || strings.HasPrefix(class, "sketch-overlay-") {
				return false
			}
		}
	}
	return true
}

func shareableSVGStroke(stroke string, classes []string, themes []d2themes.Theme) bool {
	return shareableSVGClasses(classes) && svgtheme.OpaqueStrokeIn(stroke, themes...)
}

type sharedShaft struct {
	path []d2target.ConnectionPathCommand // Only the first member paints the shared geometry.
	last bool
}

func sharedShaftPaths(connections []d2target.Connection, shapes map[string]d2target.Shape, crossings map[int]crossingEffect, themes []d2themes.Theme, borderOwned map[int]bool) map[int]sharedShaft {
	groups := borderplan.SharedShaftGroups(connections, shapes, func(i int) bool {
		// A hollow arrowhead masks its own connection's shaft.
		return !borderOwned[i] && crossings[i].id == "" && !hollowArrowhead(connections[i].SrcArrow) && !hollowArrowhead(connections[i].DstArrow) &&
			shareableSVGStroke(connections[i].Stroke, connections[i].Classes, themes)
	})
	if len(groups) == 0 {
		return nil
	}
	shafts := make(map[int]sharedShaft)
	for first, members := range groups {
		for _, i := range members[1:] {
			shafts[i] = sharedShaft{}
		}
		commands := borderplan.SharedShaftPath(connections, shapes, members)
		shafts[first] = sharedShaft{path: commands}
		shafts[members[len(members)-1]] = sharedShaft{last: true}
	}
	return shafts
}

// crowsFootCover is the shaft length hidden by a crow's foot. Sketch mode
// uses the rough arrow's rear stroke; the plain marker uses its own box.
func crowsFootCover(arrow d2target.Arrowhead, strokeWidth float64, sketch bool) float64 {
	if sketch {
		return d2sketch.SketchCrowsFootCover(arrow, strokeWidth)
	}
	return arrow.CrowsFootCover(strokeWidth)
}

// writeSolidShaft paints the portion of an animated crow's foot that the
// dashes no longer cover. It has no dash and no animation, so a marker
// attached to it stays solid.
func writeSolidShaft(writer *objectWriter, c *d2target.Connection, d string, theme *d2themes.Theme, attrs []svg.Attribute) {
	if d == "" {
		return
	}
	el := writer.connectionPath(c, d, theme)
	el.ClassName = "connection"
	el.Style = "stroke-width:" + svg.FormatFloat(c.StrokeWidth) + ";"
	el.AddAttributes(attrs...)
	writer.element(el)
}

// CSSStyle also serves callers outside SVG who have no document scope.
// Only qualify the renderer-generated animation declaration.
func (w *objectWriter) connectionStyle(c *d2target.Connection) string {
	style := c.CSSStyle()
	if c.Animated && w.scope != "" {
		style = strings.Replace(style, "animation: dashdraw ", "animation: dashdraw-"+w.scope+" ", 1)
	}
	return style
}

func (w *objectWriter) connectionPath(c *d2target.Connection, d string, theme *d2themes.Theme) *svgtheme.ThemableElement {
	el := svgtheme.NewThemableElement("path", theme)
	el.D = d
	el.Fill = color.None
	el.Stroke = c.Stroke
	el.ClassName = "connection"
	if c.Animated {
		el.ClassName += " animated-connection"
	}
	el.Style = w.connectionStyle(c)
	return el
}

func drawSharedShaft(writer *objectWriter, c *d2target.Connection, commands []d2target.ConnectionPathCommand, theme *d2themes.Theme) {
	// Preserve the authored parent classes and the standard stroke caps and
	// joins. Only the original interactive edges are exposed as path.connection.
	if len(c.Classes) != 0 {
		writer.openGroup(c.Classes, "")
	}
	group := svgtheme.NewThemableElement("g", theme)
	group.ClassName = "shared-shaft connection"
	group.Stroke, group.Fill, group.Style = c.Stroke, color.None, writer.connectionStyle(c)
	group.AddAttributes(svg.Attr("pointer-events", "none"))

	// Browsers can antialias an isolated straight line differently from
	// a compound path. Paint each remaining contour separately.
	var paths strings.Builder
	start := 0
	for i := 1; i <= len(commands); i++ {
		if i == len(commands) || commands[i].Kind == 'M' {
			d := serializePath(slices.Values(commands[start:i]))
			paths.WriteString(svg.EmptyElement("path", svg.Attr("d", d)))
			start = i
		}
	}
	group.SetInnerSVG(svg.TrustedFragment(paths.String()))
	writer.element(group)
	if len(c.Classes) != 0 {
		writer.buf.WriteString("</g>")
	}
}
