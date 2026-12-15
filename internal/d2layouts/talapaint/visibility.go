package talapaint

import (
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2graph"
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
	return BodyOnly(obj) && (UnpaintedBody(obj, v.graph) || camouflagedSpacer(obj, v.graph, v.hasEdges))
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
	return covers, high == 0 && InvisibleOutline(obj) && !hasFillPattern(obj, v.graph)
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

// Enabled reports whether a boolean style was explicitly enabled.
func Enabled(scalar *d2graph.Scalar) bool {
	if scalar == nil {
		return false
	}
	v, err := strconv.ParseBool(scalar.Value)
	return err == nil && v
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
	bg := MatchingBackground(obj)
	if bg == nil || obj.ZIndex != 0 {
		return false
	}
	for p := obj.Parent; ; p = p.Parent {
		if p.ZIndex != 0 || hasFillPattern(p, g) {
			return false
		}
		if p == bg {
			break
		}
	}
	if bg.Style.Opacity != nil {
		f, err := strconv.ParseFloat(bg.Style.Opacity.Value, 64)
		if err != nil || !(f >= 1) {
			return false
		}
	}
	return true
}

// UnpaintedBody reports whether neither fill nor outline paints the body.
func UnpaintedBody(obj *d2graph.Object, g *d2graph.Graph) bool {
	_, high := AlphaRange(obj.Style.Fill)
	return high == 0 && InvisibleOutline(obj) && !hasFillPattern(obj, g)
}
