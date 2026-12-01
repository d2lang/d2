package svgtheme

import (
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/color"
)

// PaintVisibleIn returns a per-render predicate for ink visible in every active
// palette. A responsive SVG shares its crossing masks between light and dark.
func PaintVisibleIn(themes ...d2themes.Theme) func(string) bool {
	cache := make(map[string]bool)
	return func(raw string) bool {
		if visible, ok := cache[raw]; ok {
			return visible
		}
		visible := true
		if color.IsThemeColor(raw) {
			for _, theme := range themes {
				if !color.PaintVisibleThroughout(d2themes.ResolveThemeColor(theme, raw)) {
					visible = false
					break
				}
			}
		} else {
			visible = color.PaintVisibleThroughout(raw)
		}
		cache[raw] = visible
		return visible
	}
}

func ShapeTheme(shape d2target.Shape) (fill, stroke string) {
	if shape.Type == d2target.ShapeSQLTable || shape.Type == d2target.ShapeClass {
		// Fill is used for header fill in these types
		// This fill property is just background of rows
		fill = shape.Stroke
		// Stroke (border) of these shapes should match the header fill
		stroke = shape.Fill
	} else {
		fill = shape.Fill
		stroke = shape.Stroke
	}
	return fill, stroke
}

// OpaqueStrokeIn reports whether the stroke is fully opaque in every active palette.
func OpaqueStrokeIn(stroke string, themes ...d2themes.Theme) bool {
	if !color.IsThemeColor(stroke) {
		return color.IsOpaqueLiteral(stroke)
	}
	for _, theme := range themes {
		if !color.IsOpaqueLiteral(d2themes.ResolveThemeColor(theme, stroke)) {
			return false
		}
	}
	return len(themes) != 0
}

// BorderCoversDivider reports when a class or SQL row ends exactly on its own
// solid bottom border. Both primitives use the header fill as their stroke.
// Keep the divider if the header itself reaches the bottom and covers the frame.
func BorderCoversDivider(s *d2target.Shape, y, width float64, themes ...d2themes.Theme) bool {
	if len(themes) == 0 || y != float64(s.Pos.Y)+float64(s.Height) || width != s.RenderedStrokeWidth() ||
		s.StrokeDash != 0 || s.Opacity != 1 || s.RowReveal != nil ||
		s.Animated || s.MotionClip != nil || s.MotionScale != 0 || s.MotionOffset != nil ||
		(s.FillPattern != "" && s.FillPattern != "none") {
		return false
	}
	// SVG can clamp an oversized x radius independently of the y radius.
	// The inset divider can then extend beyond the flat part of the frame.
	if float64(s.BorderRadius) > float64(min(s.Width, s.Height))/2 {
		return false
	}
	if s.Type == d2target.ShapeClass && (len(s.Class.Fields) == 0 || len(s.Class.Methods) != 0) {
		return false
	}
	return OpaqueStrokeIn(s.Fill, themes...)
}
