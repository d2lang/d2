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

// StationaryMarkerBounds reserves a fixed marker for the standard 1.5px and
// 2px strokes. The renderer sizes both markers at 2px. An outlined diamond
// uses up to 1.1 times its nominal width, and the shaft inset is at most 4px.
func StationaryMarkerBounds(arrow string, port *geo.Point) *geo.Box {
	return MarkerBounds(port, MarkerRadius(d2target.Arrowhead(arrow), 2, 4))
}

// MarkerSize uses the renderer's minimum stroke and the extra inset
// of a hollow diamond when checking the last turn before an arrow.
func MarkerSize(arrow string, stroke float64) (length, height float64) {
	head := d2target.Arrowhead(arrow)
	w, h := head.Dimensions(stroke)
	if head == d2target.DiamondArrowhead {
		w += stroke
	}
	return w, h
}

// MarkerRadius includes the painted marker and the renderer's shaft inset.
func MarkerRadius(arrow d2target.Arrowhead, stroke, inset float64) float64 {
	w, h := arrow.Dimensions(stroke)
	if w == 0 && h == 0 {
		return 0
	}
	return 1.1*max(w, h) + inset
}

func MarkerBounds(port *geo.Point, r float64) *geo.Box {
	if r == 0 {
		return nil
	}
	return geo.NewBox(geo.NewPoint(port.X-r, port.Y-r), 2*r, 2*r)
}

// RouteLabels supplies the caption and both ends in authored route order.
type RouteLabels struct {
	Source, Target              Endpoint
	Caption                     string
	CaptionWidth, CaptionHeight float64
	CaptionPosition             label.Position
	CaptionPercentage           float64
	IsCurve, Loop               bool
	BorderRadius                *int
	MovingIcon                  MovingIconGeometry
}

func (g RouteLabels) ArrowheadTopLeft(route geo.Route, isTarget bool, strokeWidth *float64) *geo.Point {
	c := d2target.BaseConnection()
	c.Route, c.IsCurve = route, g.IsCurve
	if g.Loop {
		c.Src, c.Dst = "loop", "loop"
	}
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
