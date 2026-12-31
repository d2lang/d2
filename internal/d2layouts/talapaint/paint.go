// Package talapaint shares paint predicates between TALA and layout reuse.
package talapaint

import (
	imagecolor "image/color"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
)

// AlphaRange treats unspecified and theme paints as opaque. A gradient with
// clear stops throughout paints no body; the least opaque stop limits how
// much of the whole face can cover for a neighboring annotation.
func AlphaRange(paint *d2graph.Scalar) (uint8, uint8) {
	if paint == nil {
		return 255, 255
	}
	alpha := func(value string) uint8 {
		if c, ok := color.ParseRGBA(value); ok {
			return c.A
		}
		return 255
	}
	if color.IsGradient(paint.Value) {
		g, err := color.ParseGradient(paint.Value)
		if err != nil {
			return 0, 255
		}
		low, high := uint8(255), uint8(0)
		for _, stop := range g.ColorStops {
			a := alpha(stop.Color)
			low, high = min(low, a), max(high, a)
		}
		return low, high
	}
	a := alpha(paint.Value)
	return a, a
}

// BodyOnly reports whether hiding the body would leave no visible content.
func BodyOnly(obj *d2graph.Object) bool {
	return invisibleLabel(obj) && !hasNonBodyVisuals(obj)
}

func invisibleLabel(obj *d2graph.Object) bool {
	if obj.Label.Value == "" {
		return true
	}
	if obj.Language != "" || obj.SQLTable != nil || obj.Class != nil || obj.LabelFill != nil {
		return false
	}
	_, high := AlphaRange(obj.Style.FontColor)
	return high == 0
}

func hasNonBodyVisuals(obj *d2graph.Object) bool {
	if obj.Icon != nil || obj.Annotation != nil || obj.LabelFill != nil {
		return true
	}
	if obj.Link != nil && obj.Link.Value != "" {
		return true
	}
	if obj.Tooltip != nil && obj.Tooltip.Value != "" {
		return true
	}
	if obj.SQLTable != nil || obj.Class != nil || obj.Language != "" {
		return true
	}
	switch strings.ToLower(obj.Shape.Value) {
	case d2target.ShapeImage, d2target.ShapeClass, d2target.ShapeSQLTable, d2target.ShapeCode:
		return true
	}
	return false
}

func solidOpaqueRGBA(paint *d2graph.Scalar) (imagecolor.NRGBA, bool) {
	if paint == nil || color.IsGradient(paint.Value) {
		return imagecolor.NRGBA{}, false
	}
	rgba, ok := color.ParseRGBA(paint.Value)
	if !ok || rgba.A != 255 {
		return imagecolor.NRGBA{}, false
	}
	return rgba, true
}

// InvisibleEdge matches the connections TALA treats as spacing constraints.
func InvisibleEdge(e *d2graph.Edge) bool {
	if e.Style.Opacity != nil {
		if opacity, err := strconv.ParseFloat(e.Style.Opacity.Value, 64); err == nil && opacity == 0 {
			return true
		}
	}
	return e.Style.Stroke != nil && strings.EqualFold(e.Style.Stroke.Value, "transparent")
}

// InvisibleOutline reports whether a stroke has zero width or no visible paint.
func InvisibleOutline(obj *d2graph.Object) bool {
	if obj.Style.StrokeWidth != nil {
		width, err := strconv.ParseFloat(obj.Style.StrokeWidth.Value, 64)
		if err == nil && width+obj.Style.StrokeWidth.TweenOffset <= 0 {
			return true
		}
	}
	_, high := AlphaRange(obj.Style.Stroke)
	return high == 0
}

// MatchingBackground finds the nearest nontransparent ancestor when the
// object's fill and outline match its solid paint. The projected layout
// decides whether patterns, layering or connected edges prevent camouflage.
func MatchingBackground(obj *d2graph.Object) *d2graph.Object {
	fill, ok := solidOpaqueRGBA(obj.Style.Fill)
	if !ok {
		return nil
	}
	if !InvisibleOutline(obj) {
		stroke, ok := solidOpaqueRGBA(obj.Style.Stroke)
		if !ok || stroke != fill {
			return nil
		}
	}
	for bg := obj.Parent; bg != nil; bg = bg.Parent {
		if _, high := AlphaRange(bg.Style.Fill); high == 0 {
			continue
		}
		if paint, ok := solidOpaqueRGBA(bg.Style.Fill); ok && paint == fill {
			return bg
		}
		break
	}
	return nil
}
