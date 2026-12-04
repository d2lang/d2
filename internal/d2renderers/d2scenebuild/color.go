package d2scenebuild

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"github.com/mazznoer/csscolorparser"

	"github.com/d2lang/d2/d2themes"
	libcolor "github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/scenepaint"
)

func (b *builder) paint(raw, description string) (d2scene.Paint, error) {
	if raw == "" || strings.EqualFold(raw, libcolor.None) {
		return nil, nil
	}
	if libcolor.IsGradient(raw) {
		paint, err := gradientPaint(raw)
		if err != nil {
			return nil, fmt.Errorf("scene: parse %s gradient %q: %w", description, raw, err)
		}
		return paint, nil
	}
	if strings.EqualFold(raw, "currentColor") {
		// SVG currentColor defaults to opaque black when no ancestor sets color.
		return d2scene.SolidPaint{Color: color.NRGBA{A: 0xff}}, nil
	}
	resolved := d2themes.ResolveThemeColor(b.theme, raw)
	if resolved == "" {
		return nil, fmt.Errorf("scene: %s has unknown theme color %q", description, raw)
	}
	parsed, err := csscolorparser.Parse(resolved)
	if err != nil {
		return nil, fmt.Errorf("scene: parse %s color %q: %w", description, resolved, err)
	}
	r, g, blue, a := parsed.RGBA255()
	return d2scene.SolidPaint{Color: color.NRGBA{R: r, G: g, B: blue, A: a}}, nil
}

func gradientPaint(raw string) (d2scene.Paint, error) { return scenepaint.Gradient(raw) }

func scalePaintOpacity(paint d2scene.Paint, opacity float64) d2scene.Paint {
	if paint == nil || opacity <= 0 || opacity >= 1 {
		return paint
	}
	scaleColor := func(c color.NRGBA) color.NRGBA {
		c.A = uint8(math.Round(float64(c.A) * opacity))
		return c
	}
	switch p := paint.(type) {
	case d2scene.SolidPaint:
		p.Color = scaleColor(p.Color)
		return p
	case d2scene.LinearGradient:
		stops := make([]d2scene.GradientStop, len(p.Stops))
		for i, s := range p.Stops {
			s.Color = scaleColor(s.Color)
			stops[i] = s
		}
		p.Stops = stops
		return p
	case d2scene.RadialGradient:
		stops := make([]d2scene.GradientStop, len(p.Stops))
		for i, s := range p.Stops {
			s.Color = scaleColor(s.Color)
			stops[i] = s
		}
		p.Stops = stops
		return p
	default:
		return paint
	}
}
