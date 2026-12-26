package d2exporter

import (
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// LabelAdjustment maps a layout's label fraction to the painted path.
// Its zero value leaves the fraction unchanged.
type LabelAdjustment struct {
	start, span, length float64
}

// Project applies the same rounded-corner correction to each trial.
func (a LabelAdjustment) Project(fraction float64) float64 {
	if a.length == 0 {
		return fraction
	}
	return min(1, max(0, (a.start+float64(fraction*a.span))/a.length))
}

// Match the exported terminal geometry without changing the layout
// graph. A junction stays on its host wire.
func roundConnectionPorts(c *d2target.Connection, edge *d2graph.Edge, theme *d2themes.Theme) LabelAdjustment {
	r := c.Route
	last := len(r) - 1
	if last < 1 || c.SequenceRole != "" {
		return LabelAdjustment{}
	}
	a, b := *r[0], *r[last]
	if edge.SrcEdge == nil {
		roundPort(edge.Src, theme, r[0], r[1], c.SrcArrow, c.StrokeWidth, edge.IsCurve)
	}
	if edge.DstEdge == nil {
		roundPort(edge.Dst, theme, r[last], r[last-1], c.DstArrow, c.StrokeWidth, edge.IsCurve)
	}
	if a == *r[0] && b == *r[last] || c.Label == "" || edge.Attributes.LabelPosition != nil {
		return LabelAdjustment{}
	}

	// Extending a terminal run changes the fraction selected by the
	// router. Keep its caption at the same distance from the first bend
	// so a nearby elbow cannot switch the caption's side.
	side, fraction := label.FromString(c.LabelPosition).RouteFraction(c.LabelPercentage)
	length := geo.Route(r).Length()
	if !side.IsUnlocked() || length == 0 {
		return LabelAdjustment{}
	}
	// On a direct lane use the old endpoints as the fixed references.
	delta := func(p *geo.Point, old geo.Point, next *geo.Point) float64 {
		return geo.Hypot(p.X-next.X, p.Y-next.Y) - geo.Hypot(old.X-next.X, old.Y-next.Y)
	}
	srcNext, dstNext := r[1], r[last-1]
	if last == 1 {
		srcNext, dstNext = &b, &a
	}
	left, right := delta(r[0], a, srcNext), delta(r[last], b, dstNext)
	adjust := LabelAdjustment{start: left, span: length - left - right, length: length}
	c.LabelPercentage = adjust.Project(fraction)
	c.LabelPosition = side.String()
	return adjust
}

func roundPort(obj *d2graph.Object, theme *d2themes.Theme, point, outer *geo.Point, arrow d2target.Arrowhead, stroke float64, curve bool) {
	switch obj.Shape.Value {
	case "", d2target.ShapeRectangle, d2target.ShapeSquare, d2target.ShapeHierarchy:
	default:
		return
	}
	if obj.Box == nil || obj.TopLeft == nil || obj.Is3D() || obj.IsMultiple() {
		return
	}
	// Sequence diagrams and their parts export square corners.
	if obj.IsSequenceDiagram() || obj.OuterSequenceDiagram() != nil {
		return
	}

	// Only adjust actual box ports. A layout can attach to a label,
	// an icon or a custom point away from the object's body.
	x, y := point.X-obj.TopLeft.X, point.Y-obj.TopLeft.Y
	if off := obj.MotionOffset; off != nil {
		x -= off.X
		y -= off.Y
	}
	if math.Abs(min(x, obj.Width-x, y, obj.Height-y)) > 1 {
		return
	}
	// Hierarchy splines can approach even a flat face at a shallow
	// angle. The renderer trims the stroke along the tangent rather
	// than the normal, so fit these markers to the painted outline.
	fit := false
	if curve && arrow != d2target.NoArrowhead {
		for p := obj.Parent; p != nil; p = p.Parent {
			if p.IsNonOrthogonalHierarchy() {
				fit = true
				break
			}
		}
	}
	near := max(min(x, obj.Width-x), min(y, obj.Height-y))
	if !fit && obj.Style.BorderRadius == nil && near > defaultContainerRadius+1 {
		return
	}
	radius := defaultLeafRadius
	if obj.Style.BorderRadius != nil {
		radius, _ = strconv.Atoi(obj.Style.BorderRadius.Value)
	} else if theme != nil && theme.SpecialRules.NoCornerRadius {
		radius = 0
	} else if obj.IsContainer() {
		radius = defaultContainerRadius
	}
	// Cycle routes already meet the painted outline along their arc.
	if (!fit && (radius <= 0 || obj.Style.BorderRadius == nil && near >= float64(radius)+1)) || obj.InCycle() {
		return
	}
	// Shapes export integer boxes, then apply fractional animation offsets.
	pos := geo.Point{X: float64(int(obj.TopLeft.X)), Y: float64(int(obj.TopLeft.Y))}
	if off := obj.MotionOffset; off != nil {
		pos.X += off.X
		pos.Y += off.Y
	}
	box := geo.Box{TopLeft: &pos, Width: float64(int(obj.Width)), Height: float64(int(obj.Height))}
	if !box.Contains(outer) {
		border := obj.StrokeWidth()
		if fit {
			// The stroke inset must not move the endpoint past its handle.
			// Otherwise the renderer flips the arrowhead by half a turn.
			// Allow the full border at a slant and two pixels for rounding.
			dx, dy := outer.X-point.X, outer.Y-point.Y
			length := geo.Hypot(dx, dy)
			if d := float64(1.5*stroke) + border + 2; length > 0 && length < d {
				// Extend the normal, leaving the handle's position
				// along the face unchanged. A thick head then stays
				// inside its lane instead of reaching into the next box.
				if min(x, obj.Width-x) < min(y, obj.Height-y) {
					outer.X = point.X + math.Copysign(math.Sqrt(float64(d*d)-float64(dy*dy)), dx)
				} else {
					outer.Y = point.Y + math.Copysign(math.Sqrt(float64(d*d)-float64(dx*dx)), dy)
				}
			}
		}
		arrow.FitToRoundedBox(point, outer, &box, float64(radius), border, stroke)
	}
}
