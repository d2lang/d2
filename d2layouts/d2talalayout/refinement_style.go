package d2talalayout

import (
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

// Layout eligibility depends on painted geometry. Drop a declaration only
// when it gives the same value as the renderer's default, on a local copy.
func defaultNumber(s *d2graph.Scalar, value float64) *d2graph.Scalar {
	if s != nil && s.TweenOffset == 0 {
		if n, err := strconv.ParseFloat(s.Value, 64); err == nil && n == value {
			return nil
		}
	}
	return s
}

func inactiveStyle(s *d2graph.Scalar) *d2graph.Scalar {
	if s != nil && s.TweenOffset == 0 {
		if on, err := strconv.ParseBool(s.Value); err == nil && !on {
			return nil
		}
	}
	return s
}

func refinementShapeStyle(g *d2graph.Graph, o *d2graph.Object) d2graph.Style {
	s := o.Style
	stroke := d2target.DEFAULT_SHAPE_STROKE_WIDTH
	if s.StrokeWidth != nil && (o.IsSequenceDiagram() || o.IsSequenceDiagramGroup()) {
		stroke = 0
	}
	s.StrokeWidth = defaultNumber(s.StrokeWidth, float64(stroke))
	s.BorderRadius = defaultNumber(s.BorderRadius, 0)
	s.Opacity = defaultNumber(s.Opacity, 1)
	s.Shadow, s.Multiple, s.ThreeDee = inactiveStyle(s.Shadow), inactiveStyle(s.Multiple), inactiveStyle(s.ThreeDee)
	if g.Theme == nil || !g.Theme.SpecialRules.OuterContainerDoubleBorder || len(o.ChildrenArray) == 0 || o.Level() != 1 {
		s.DoubleBorder = inactiveStyle(s.DoubleBorder)
	}
	return s
}

func refinementEdgeStyle(g *d2graph.Graph, s d2graph.Style) d2graph.Style {
	radius := 10.
	if g.Theme != nil && g.Theme.SpecialRules.NoCornerRadius {
		radius = 0
	}
	s.StrokeWidth = defaultNumber(s.StrokeWidth, 2)
	s.BorderRadius = defaultNumber(s.BorderRadius, radius)
	s.Opacity = defaultNumber(s.Opacity, 1)
	s.Shadow = inactiveStyle(s.Shadow)
	return s
}
