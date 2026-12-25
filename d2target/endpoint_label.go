package d2target

import (
	"math"
	"slices"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// EndpointLabelLane chooses a side of the written route for both resting and
// traveling arrowhead labels. Bottom is relative to the source-to-target tangent.
// With no offset caption, horizontal routes default to the visual bottom.
// Bent and vertical routes keep their route-relative side.
func (c *Connection) EndpointLabelLane() (bottom, offsetCaption bool) {
	bottom, offsetCaption = c.MovingIconFootprint().EndpointLabelLane(c)
	return bottom != c.FlipEndpointLabels, offsetCaption
}

// EndpointLabelLane also serves layout, where the icon footprint is available
// before a render target for the entire connection has been assembled.
func (icon MovingIconFootprint) EndpointLabelLane(c *Connection) (bottom, offsetCaption bool) {
	if len(c.Route) < 2 || slices.Contains(c.Route, nil) {
		return true, false
	}
	src, dst := c.Route[0], c.Route[len(c.Route)-1]
	// The open side of a turn is a page direction. Convert to the
	// written route before docking the two endpoint captions.
	if c.SequenceEndpointSide != "" && c.isInterLaneMessage() {
		return (dst.X > src.X) == (c.SequenceEndpointSide == "bottom"), c.HasLabel()
	}
	// Sequence self-calls reserve room for both labels between their two
	// legs. The written arrow direction determines which side faces inward.
	if c.SequenceRole == "message" && len(c.Route) == 4 {
		pos := label.FromString(c.LabelPosition)
		right := c.Route[1].X > src.X
		return (src.Y < dst.Y) == right, c.HasLabel() && (pos == label.UnlockedTop || pos == label.UnlockedBottom)
	}
	// The other connections that return to their own shape need the inner
	// side for the loop itself. The turning direction gives the outer side.
	if c.Src != "" && c.Src == c.Dst && c.SequenceRole == "" && len(c.Route) > 3 {
		area, p := 0., dst
		for _, q := range c.Route {
			area += p.X*q.Y - q.X*p.Y
			p = q
		}
		return area < 0, false
	}
	bottom = dst.X > src.X && !slices.ContainsFunc(c.Route[1:], func(p *geo.Point) bool {
		return p.Y != src.Y
	})
	if c.IsSlantedMessage() {
		bottom = dst.X > src.X
	}
	if !c.HasLabel() {
		return bottom, false
	}

	// On a straight wire, the normal label positions already describe the
	// caption's side. A moving caption can have an independent position.
	if len(c.Route) == 2 && c.MotionLabel == nil && icon == noMovingIcon {
		switch label.FromString(c.LabelPosition) {
		case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight, label.UnlockedTop:
			return true, true
		case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight, label.UnlockedBottom:
			return false, true
		default:
			return bottom, false
		}
	}

	// On bends, use the painted segment nearest the actual caption. An inline
	// caption or one well away from either lane leaves both sides available.
	if c.IsCurve && (len(c.Route)-1)%3 != 0 {
		return bottom, false
	}
	topLeft := icon.connectionLabelTopLeft(c)
	if topLeft == nil {
		return bottom, false
	}
	center := geo.Point{X: topLeft.X + float64(c.LabelWidth)/2, Y: topLeft.Y + float64(c.LabelHeight)/2}
	a, b, distance, found := c.nearestPaintedSegment(center)
	if !found {
		return bottom, false
	}
	nx, ny := geo.GetUnitNormalVector(a.X, a.Y, b.X, b.Y)
	signed := (center.X-a.X)*nx + (center.Y-a.Y)*ny
	extent := func(w, h int) float64 {
		return float64(w)*math.Abs(nx) + float64(h)*math.Abs(ny)
	}
	// Centered captions are rounded to whole pixels by the labeler.
	if math.Abs(signed) <= 1 {
		return bottom, false
	}
	var messageDepth float64
	for _, text := range [...]*Text{c.SrcLabel, c.DstLabel} {
		if text != nil {
			messageDepth = max(messageDepth, extent(text.LabelWidth, text.LabelHeight))
		}
	}
	captionRadius := extent(c.LabelWidth, c.LabelHeight) / 2
	laneDepth := c.ArrowheadLabelGap() + label.PADDING + messageDepth
	if math.Abs(signed)-captionRadius > laneDepth || distance > math.Hypot(float64(c.LabelWidth), float64(c.LabelHeight))/2+laneDepth {
		return bottom, false
	}
	return signed < 0, true
}

// nearestPaintedSegment visits the same segments as EndpointMotionPath without
// saving the whole polyline and its cumulative distances for each trial route.
func (c *Connection) nearestPaintedSegment(center geo.Point) (a, b geo.Point, distance float64, found bool) {
	src, dst := c.ArrowheadAdjustmentsForWidths(0, 0)
	distance = math.Inf(1)
	var prev geo.Point
	havePrev := false
	for p := range c.iconMotionPoints(src, dst) {
		if !havePrev {
			prev, havePrev = p, true
			continue
		}
		// Match IconMotionPath.appendPoint, including at repeated corners.
		if math.Hypot(p.X-prev.X, p.Y-prev.Y) == 0 {
			continue
		}
		if !found {
			a, b, found = prev, p, true
		}
		// A tie keeps the earlier segment and therefore its tangent.
		if d := center.DistanceToLine(&prev, &p); d < distance {
			a, b, distance = prev, p, d
		}
		prev = p
	}
	return a, b, distance, found
}

// ArrowheadLabelGap clears the wider arrowhead along the whole lane so a
// message on a straight connection can reach either endpoint at the same height.
func (c *Connection) ArrowheadLabelGap() float64 {
	stroke := c.StrokeWidth
	_, src := c.SrcArrow.Dimensions(stroke)
	_, dst := c.DstArrow.Dimensions(stroke)
	return max(stroke/2+label.PADDING, max(src, dst)/2+ARROWHEAD_PADDING)
}

func (c *Connection) GetArrowheadLabelPosition(dst bool) *geo.Point {
	text := c.SrcLabel
	if dst {
		text = c.DstLabel
	}
	if text.MotionTopLeft != nil {
		return text.MotionTopLeft.Copy()
	}
	bottom, _ := c.EndpointLabelLane()
	if c.SequenceEndpointSide == "split" && c.IsSlantedMessage() {
		a, b := c.Route[0], c.Route[1]
		bottom = (b.X > a.X) == ((a.Y < b.Y) != dst)
	}
	return c.ArrowheadLabelDock(dst, bottom, text)
}

// ArrowheadLabelDock locates resting text on a chosen side. A transfer can use
// its settled lane choice throughout without measuring the caption on each frame.
func (c *Connection) ArrowheadLabelDock(dst, bottom bool, text *Text) *geo.Point {
	w, h := float64(text.LabelWidth)/2, float64(text.LabelHeight)/2
	if c.IsSlantedMessage() {
		p, q := c.Route[0], c.Route[1]
		if dst {
			p, q = q, p
		}
		gap := c.ArrowheadLabelGap()
		x := p.X + math.Copysign(w+gap, q.X-p.X)
		return c.slantCaption(x, 2*w, 2*h, gap, bottom)
	}
	route := geo.Route(c.Route)
	seg := 0
	if dst {
		seg = len(route) - 2
	}
	normal := func(i int) (float64, float64) {
		a, b := route[i], route[i+1]
		return geo.GetUnitNormalVector(a.X, a.Y, b.X, b.Y)
	}
	nx, ny := normal(seg)
	length := route.Length()
	d := math.Abs(nx)*(h+label.PADDING) + math.Abs(ny)*(w+label.PADDING)
	if dst {
		d = length - d
	}
	p, i := route.GetPointAtDistance(d)
	nx, ny = normal(i)
	if !bottom {
		nx, ny = -nx, -ny
	}
	offset := c.ArrowheadLabelGap() + math.Abs(nx)*w + math.Abs(ny)*h
	return geo.NewPoint(p.X+nx*offset-w, p.Y+ny*offset-h)
}
