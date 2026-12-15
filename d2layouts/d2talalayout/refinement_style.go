package d2talalayout

import (
	"strconv"
	"strings"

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
	stroke := 1.5
	if o.HasSequenceFrame() {
		stroke = 1
	} else if o.IsSequenceDiagram() || o.IsSequenceDiagramGroup() {
		stroke = 0
	} else if o.IsContainer() {
		stroke = 1
	}
	s.StrokeWidth = defaultNumber(s.StrokeWidth, stroke)
	radius := 0.
	if !o.IsSequenceDiagram() && o.OuterSequenceDiagram() == nil && (g.Theme == nil || !g.Theme.SpecialRules.NoCornerRadius) {
		// The exporter draws shape: hierarchy and shape: square as rectangles.
		rectangle := o.Shape.Value == "" ||
			strings.EqualFold(o.Shape.Value, d2target.ShapeRectangle) ||
			strings.EqualFold(o.Shape.Value, d2target.ShapeSquare) ||
			strings.EqualFold(o.Shape.Value, d2target.ShapeHierarchy)
		if o.IsContainer() {
			if rectangle {
				radius = 10
			}
		} else if rectangle {
			radius = 6
		}
	}
	s.BorderRadius = defaultNumber(s.BorderRadius, radius)
	s.Opacity = defaultNumber(s.Opacity, 1)
	s.Shadow, s.Multiple, s.ThreeDee = inactiveStyle(s.Shadow), inactiveStyle(s.Multiple), inactiveStyle(s.ThreeDee)
	if g.Theme == nil || !g.Theme.SpecialRules.OuterContainerDoubleBorder || len(o.ChildrenArray) == 0 || o.Level() != 1 {
		s.DoubleBorder = inactiveStyle(s.DoubleBorder)
	}
	return s
}

func refinementEdgeStyle(g *d2graph.Graph, s d2graph.Style) d2graph.Style {
	radius := 8.
	if g.Theme != nil && g.Theme.SpecialRules.NoCornerRadius {
		radius = 0
	}
	s.StrokeWidth = defaultNumber(s.StrokeWidth, 1.5)
	s.BorderRadius = defaultNumber(s.BorderRadius, radius)
	s.Opacity = defaultNumber(s.Opacity, 1)
	s.Shadow = inactiveStyle(s.Shadow)
	return s
}
