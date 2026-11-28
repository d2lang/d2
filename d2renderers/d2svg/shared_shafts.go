package d2svg

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/lib/color"
	"github.com/d2lang/d2/lib/svg"
)

type sharedShaft struct {
	path []d2target.ConnectionPathCommand // Only the first member paints the shared geometry.
	last bool
}

func sharedShaftPaths(connections []d2target.Connection, shapes map[string]d2target.Shape, crossings map[int]crossingEffect, themes []d2themes.Theme) map[int]sharedShaft {
	groups := d2target.SharedShaftGroups(connections, shapes, func(i int) bool {
		if crossings[i].id != "" {
			return false
		}
		stroke := connections[i].Stroke
		if color.IsThemeColor(stroke) {
			for _, theme := range themes {
				if !color.IsOpaqueLiteral(d2themes.ResolveThemeColor(theme, stroke)) {
					return false
				}
			}
		}
		return true
	})
	if len(groups) == 0 {
		return nil
	}
	shafts := make(map[int]sharedShaft)
	for first, members := range groups {
		for _, i := range members[1:] {
			shafts[i] = sharedShaft{}
		}
		commands := d2target.SharedShaftPath(connections, shapes, members)
		shafts[first] = sharedShaft{path: commands}
		shafts[members[len(members)-1]] = sharedShaft{last: true}
	}
	return shafts
}

func connectionPath(c d2target.Connection, d string, theme *d2themes.Theme) *d2themes.ThemableElement {
	el := d2themes.NewThemableElement("path", theme)
	el.D = d
	el.Fill = color.None
	el.Stroke = c.Stroke
	el.ClassName = "connection"
	if c.Animated {
		el.ClassName += " animated-connection"
	}
	el.Style = c.CSSStyle()
	return el
}

func drawSharedShaft(writer *objectWriter, c d2target.Connection, commands []d2target.ConnectionPathCommand, theme *d2themes.Theme) {
	// Preserve the authored parent classes and the standard stroke caps and
	// joins. Only the original interactive edges are exposed as path.connection.
	if len(c.Classes) != 0 {
		writer.openGroup(c.Classes, "")
	}
	group := d2themes.NewThemableElement("g", theme)
	group.ClassName = "shared-shaft connection"
	group.Stroke, group.Fill, group.Style = c.Stroke, color.None, c.CSSStyle()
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
