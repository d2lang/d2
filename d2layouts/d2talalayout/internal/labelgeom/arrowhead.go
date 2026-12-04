// Package labelgeom contains renderer-compatible label geometry that is
// shared by the mutable graph bounds and label-placement domains.
package labelgeom

import (
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Endpoint describes an arrowhead and the size of its text, if any.
type Endpoint struct {
	Arrow         string
	Width, Height float64
}

// RouteLabels supplies the caption and both ends in authored route order.
type RouteLabels struct {
	Source, Target              Endpoint
	Caption                     string
	CaptionWidth, CaptionHeight float64
	CaptionPosition             label.Position
	CaptionPercentage           float64
	IsCurve                     bool
	BorderRadius                *int
	MovingIcon                  MovingIconGeometry
}

func (g RouteLabels) ArrowheadTopLeft(route geo.Route, isTarget bool, strokeWidth *float64) *geo.Point {
	c := d2target.BaseConnection()
	c.Route, c.IsCurve = route, g.IsCurve
	if strokeWidth != nil {
		c.StrokeWidth = *strokeWidth
	} else {
		c.StrokeWidth = 1.5
	}
	if g.BorderRadius != nil {
		c.BorderRadius = float64(*g.BorderRadius)
	}
	c.IconLabelInsets = g.MovingIcon.Insets
	c.SrcArrow, c.DstArrow = d2target.Arrowhead(g.Source.Arrow), d2target.Arrowhead(g.Target.Arrow)
	// The exported diagram truncates measured text dimensions to integers.
	c.SrcLabel = &d2target.Text{LabelWidth: int(g.Source.Width), LabelHeight: int(g.Source.Height)}
	c.DstLabel = &d2target.Text{LabelWidth: int(g.Target.Width), LabelHeight: int(g.Target.Height)}
	c.Label, c.LabelWidth, c.LabelHeight = g.Caption, int(g.CaptionWidth), int(g.CaptionHeight)
	c.LabelPosition, c.LabelPercentage = g.CaptionPosition.String(), g.CaptionPercentage
	bottom, _ := g.MovingIcon.Footprint.EndpointLabelLane(c)
	text := c.SrcLabel
	if isTarget {
		text = c.DstLabel
	}
	return c.ArrowheadLabelDock(isTarget, bottom, text)
}
