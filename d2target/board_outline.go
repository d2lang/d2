package d2target

import (
	"math"

	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// CanDrawOutline reports whether a plain rectangular body (sharp or rounded) has
// one visible solid contour. Double and decorated contours keep their own paint.
func (s *Shape) CanDrawOutline() bool {
	if c, ok := color.ParseRGBA(s.Stroke); ok && c.A == 0 {
		return false
	}
	return (s.Type == ShapeRectangle || s.Type == "") && s.Width > 0 && s.Height > 0 &&
		s.Opacity > 0 && s.RenderedStrokeWidth() > 0 && s.Stroke != "" && !color.IsGradient(s.Stroke) &&
		s.StrokeDash == 0 && s.Link == "" && s.Icon == nil && s.Tooltip == "" && !s.Blend && !s.ThreeDee && !s.Multiple && !s.DoubleBorder && !s.Shadow && !s.Animated &&
		(s.FillPattern == "" || s.FillPattern == "none") && (s.Label == "" || !label.FromString(s.LabelPosition).IsBorder())
}

// DrawingOutline selects partial geometry for intermediate frames. A complete
// frame goes through the ordinary closed-stroke renderer, including its joins.
func (s *Shape) DrawingOutline() bool {
	return s.OutlineProgress != nil && *s.OutlineProgress < 1 && s.CanDrawOutline()
}

// DrawnOutline follows two equal-length strokes from the top center down the
// sides. Joining them through the common origin yields one open polyline in
// both SVG and raster, and keeps the stroke width constant as the frame grows.
func (s *Shape) DrawnOutline() []geo.Point {
	if !s.DrawingOutline() || *s.OutlineProgress <= 0 {
		return nil
	}
	x, y, w, h := float64(s.Pos.X), float64(s.Pos.Y), float64(s.Width), float64(s.Height)
	top := geo.Point{X: x + w/2, Y: y}
	r := min(float64(s.BorderRadius), w/2, h/2)
	if r <= 0 {
		travel := *s.OutlineProgress * (w + h)
		span := min(travel, w/2)
		drop := min(max(0, travel-w/2), h)
		closeDistance := max(0, travel-w/2-h)
		left, right := top.X-span, top.X+span
		out := make([]geo.Point, 0, 7)
		if closeDistance > 0 {
			out = append(out, geo.Point{X: left + closeDistance, Y: y + h})
		}
		if drop > 0 {
			out = append(out, geo.Point{X: left, Y: y + drop})
		}
		out = append(out, geo.Point{X: left, Y: y}, top, geo.Point{X: right, Y: y})
		if drop > 0 {
			out = append(out, geo.Point{X: right, Y: y + drop})
		}
		if closeDistance > 0 {
			out = append(out, geo.Point{X: right - closeDistance, Y: y + h})
		}
		return out
	}

	const arcSteps = 8
	topSeg := w/2 - r
	arcLen := (math.Pi / 2) * r
	sideSeg := h - 2*r
	halfPerim := w + h - (4-math.Pi)*r
	rem := *s.OutlineProgress * halfPerim

	rightHalf := make([]geo.Point, 0, 2*arcSteps+5)
	rightHalf = append(rightHalf, top)
	appendArc := func(cx, cy, startAngle, d float64) {
		frac := min(d/arcLen, 1)
		n := max(1, int(math.Ceil(frac*arcSteps)))
		sweep := (math.Pi / 2) * frac
		for i := 1; i <= n; i++ {
			ang := startAngle + sweep*float64(i)/float64(n)
			rightHalf = append(rightHalf, geo.Point{
				X: cx + r*math.Cos(ang),
				Y: cy + r*math.Sin(ang),
			})
		}
	}

	// 1. Top right straight half-segment
	if rem > 0 {
		step := min(rem, topSeg)
		if step > 0 {
			rightHalf = append(rightHalf, geo.Point{X: top.X + step, Y: y})
		}
		rem -= step
	}
	// 2. Top-right quarter arc (-pi/2 -> 0)
	if rem > 0 {
		step := min(rem, arcLen)
		appendArc(x+w-r, y+r, -math.Pi/2, step)
		rem -= step
	}
	// 3. Right vertical segment
	if rem > 0 {
		step := min(rem, sideSeg)
		if step > 0 {
			rightHalf = append(rightHalf, geo.Point{X: x + w, Y: y + r + step})
		}
		rem -= step
	}
	// 4. Bottom-right quarter arc (0 -> pi/2)
	if rem > 0 {
		step := min(rem, arcLen)
		appendArc(x+w-r, y+h-r, 0, step)
		rem -= step
	}
	// 5. Bottom right straight half-segment
	if rem > 0 {
		step := min(rem, topSeg)
		if step > 0 {
			rightHalf = append(rightHalf, geo.Point{X: x + w - r - step, Y: y + h})
		}
	}

	cx := top.X
	out := make([]geo.Point, 0, 2*len(rightHalf)-1)
	for i := len(rightHalf) - 1; i >= 1; i-- {
		out = append(out, geo.Point{X: 2*cx - rightHalf[i].X, Y: rightHalf[i].Y})
	}
	out = append(out, rightHalf...)
	return out
}
