// Package talapaint identifies the visibility decisions that affect both
// the TALA graph and its reuse across edits.
package talapaint

import (
	imagecolor "image/color"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
)

// Visibility reads paint in the context of one measured graph.
type Visibility struct {
	graph    *d2graph.Graph
	hasEdges map[*d2graph.Object]bool
}

func New(g *d2graph.Graph) *Visibility {
	hasEdges := make(map[*d2graph.Object]bool, len(g.Edges)*2)
	for _, edge := range g.Edges {
		hasEdges[edge.Src] = true
		hasEdges[edge.Dst] = true
	}

	return &Visibility{graph: g, hasEdges: hasEdges}
}

// Spacer reports whether TALA may ignore the body of an unpainted
// object or an isolated box matching its background.
func (v *Visibility) Spacer(obj *d2graph.Object) bool {
	return invisibleLabel(obj) && !hasNonBodyVisuals(obj) && (UnpaintedBody(obj, v.graph) || camouflagedSpacer(obj, v.graph, v.hasEdges))
}

// Step reports whether a wedge can cover adjacent decorations and
// whether it needs an explicit connector because the body is invisible.
func (v *Visibility) Step(obj *d2graph.Object) (opaque, unpainted bool) {
	low, high := AlphaRange(obj.Style.Fill)
	opacity := 1.
	if obj.Style.Opacity != nil {
		opacity, _ = strconv.ParseFloat(obj.Style.Opacity.Value, 64)
	}
	// Even black and white underneath this fill can differ by at most
	// three sRGB channel levels, including a 99% opaque face.
	covers := 255-float64(low)*opacity <= 3
	return covers, high == 0 && invisibleOutline(obj) && !hasFillPattern(obj, v.graph)
}

// AlphaRange returns the minimum and maximum alpha of a paint.
// Unspecified and theme paints take their opaque defaults. A gradient with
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

func invisibleOutline(obj *d2graph.Object) bool {
	if obj.Style.StrokeWidth != nil {
		width, err := strconv.ParseFloat(obj.Style.StrokeWidth.Value, 64)
		if err == nil && width+obj.Style.StrokeWidth.TweenOffset <= 0 {
			return true
		}
	}
	_, high := AlphaRange(obj.Style.Stroke)
	return high == 0
}

func hasFillPattern(obj *d2graph.Object, g *d2graph.Graph) bool {
	if pattern := obj.Style.FillPattern; pattern != nil {
		return pattern.Value != "" && !strings.EqualFold(pattern.Value, "none")
	}
	if theme := g.Theme; theme != nil {
		if theme.SpecialRules.ContainerDots {
			return len(obj.ChildrenArray) != 0
		}
		return theme.SpecialRules.AllPaper
	}
	return false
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

// Enabled reports whether a boolean style was explicitly enabled.
func Enabled(scalar *d2graph.Scalar) bool {
	if scalar == nil {
		return false
	}
	v, err := strconv.ParseBool(scalar.Value)
	return err == nil && v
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

// camouflagedSpacer reports whether an edgeless, unlabelled leaf has an opaque
// fill and outline indistinguishable from its enclosing painted background.
// Grid diagrams frequently insert such cells as layout spacers between columns;
// treating them as invisible prevents orthogonal routing from detouring around
// the entire container perimeter.
func camouflagedSpacer(obj *d2graph.Object, g *d2graph.Graph, hasEdges map[*d2graph.Object]bool) bool {
	if obj.IsContainer() || hasEdges[obj] {
		return false
	}
	if obj.NearKey != nil || obj.OuterSequenceDiagram() != nil || obj.IsSequenceDiagram() {
		return false
	}
	if hasFillPattern(obj, g) || obj.Is3D() || obj.IsMultiple() || Enabled(obj.Style.Shadow) || Enabled(obj.Style.DoubleBorder) {
		return false
	}
	if obj.Style.Opacity != nil {
		f, err := strconv.ParseFloat(obj.Style.Opacity.Value, 64)
		if err != nil || !(f >= 1) {
			return false
		}
	}
	fillRGBA, ok := solidOpaqueRGBA(obj.Style.Fill)
	if !ok {
		return false
	}
	bg := obj.Parent
	for bg != nil {
		if bg.ZIndex != 0 {
			return false
		}
		if bg.Style.Fill != nil {
			_, high := AlphaRange(bg.Style.Fill)
			if high == 0 && !hasFillPattern(bg, g) {
				bg = bg.Parent
				continue
			}
		}
		break
	}
	if bg == nil || hasFillPattern(bg, g) || obj.ZIndex != 0 {
		return false
	}
	if bg.Style.Opacity != nil {
		f, err := strconv.ParseFloat(bg.Style.Opacity.Value, 64)
		if err != nil || !(f >= 1) {
			return false
		}
	}
	bgRGBA, ok := solidOpaqueRGBA(bg.Style.Fill)
	if !ok || fillRGBA != bgRGBA {
		return false
	}
	if invisibleOutline(obj) {
		return true
	}
	strokeRGBA, ok := solidOpaqueRGBA(obj.Style.Stroke)
	return ok && strokeRGBA == bgRGBA
}

// UnpaintedBody reports whether neither fill nor outline paints the body.
func UnpaintedBody(obj *d2graph.Object, g *d2graph.Graph) bool {
	_, high := AlphaRange(obj.Style.Fill)
	return high == 0 && invisibleOutline(obj) && !hasFillPattern(obj, g)
}
