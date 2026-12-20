package d2target

import (
	"iter"
	"math"

	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

// ConnectionPathCommand is an absolute M, L, C, or S command on the rendered
// centerline. Cubics include both control points, including the implicit first
// control of an S command.
type ConnectionPathCommand struct {
	Kind                    byte
	Control1, Control2, End geo.Point
}

// ArrowheadAdjustments inset the centerline's endpoints for the strokes and markers.
func (c Connection) ArrowheadAdjustments(shapes map[string]Shape) (src, dst *geo.Point) {
	return c.ArrowheadAdjustmentsForWidths(shapes[c.Src].StrokeWidth, shapes[c.Dst].StrokeWidth)
}

// ArrowheadAdjustmentsForWidths uses the current stroke widths of the two endpoint shapes.
func (c Connection) ArrowheadAdjustmentsForWidths(srcWidth, dstWidth float64) (src, dst *geo.Point) {
	return c.arrowheadAdjustments(c.EndpointInsets(srcWidth, dstWidth))
}

// EndpointInsets gives the two distances that trim the painted centerline.
func (c *Connection) EndpointInsets(srcWidth, dstWidth float64) [2]float64 {
	width := c.StrokeWidth
	src, dst := (width+srcWidth)/2, (width+dstWidth)/2
	if c.SrcArrow != NoArrowhead {
		src += width
	}
	if c.DstArrow != NoArrowhead {
		dst += width
	}
	if c.SequenceReplyInset > 0 && c.SequenceRole == "message" {
		if c.SrcArrow == NoArrowhead && c.DstArrow != NoArrowhead {
			src = max(src, c.SequenceReplyInset)
		} else if c.DstArrow == NoArrowhead && c.SrcArrow != NoArrowhead {
			dst = max(dst, c.SequenceReplyInset)
		}
	}
	if c.SrcIsConnection && c.CenteredJunction(false) {
		src = 0
	}
	if c.DstIsConnection && c.CenteredJunction(true) {
		dst = 0
	}
	return [2]float64{src, dst}
}

// CenteredJunction distinguishes a join painted on the wire from a
// directional marker aimed at it. Don't put a dot on a moving trace tip.
func (c *Connection) CenteredJunction(target bool) bool {
	attached, arrow, tip := c.SrcIsConnection, c.SrcArrow, TraceSource
	if target {
		attached, arrow, tip = c.DstIsConnection, c.DstArrow, TraceDestination
	}
	return attached && c.MotionTip != tip && (arrow == NoArrowhead || arrow == CircleArrowhead || arrow == FilledCircleArrowhead)
}

// JunctionRadius is the outer radius of the dot or circle painted at a
// centered connection endpoint. Directional markers return zero.
func (head Arrowhead) JunctionRadius(stroke float64) float64 {
	switch head {
	case NoArrowhead:
		return max(3.5, stroke*1.65)
	case CircleArrowhead, FilledCircleArrowhead:
		width, _ := head.Dimensions(stroke)
		return (width - stroke) / 2 // includes the outline of an open circle
	}
	return 0
}

func (c *Connection) arrowheadAdjustments(insets [2]float64) (src, dst *geo.Point) {
	// Both ends of a straight route share the same segment. If their
	// insets meet or cross, keep a forward tangent for the markers.
	if len(c.Route) == 2 && (c.SrcArrow != NoArrowhead || c.DstArrow != NoArrowhead) {
		length := c.Route[0].VectorTo(c.Route[1]).Length()
		if total := insets[0] + insets[1]; total > 0 && total >= length {
			scale := length / (2 * total)
			insets[0] *= scale
			insets[1] *= scale
		}
	}
	inset := func(start, end *geo.Point, distance float64, tip TraceEndpoint) *geo.Point {
		v := start.VectorTo(end)
		if v.Length() == 0 {
			return geo.NewPoint(0, 0)
		}
		// A short approach to the first or last corner can be shorter than
		// the stroke inset. Leave some shaft on its authored side of the bend.
		if c.MotionTip == tip || c.MotionCorners && !c.IsCurve && len(c.Route) > 2 && distance >= v.Length() {
			distance = min(distance, v.Length()/2)
		}
		return v.Unit().Multiply(-distance).ToPoint()
	}
	last := len(c.Route) - 1
	return inset(c.Route[1], c.Route[0], insets[0], TraceSource),
		inset(c.Route[last-1], c.Route[last], insets[1], TraceDestination)
}

// NeedsMotionCorners reports whether rounding can consume a terminal
// segment once the shaft has been inset for the stroke and markers.
// During a tween the tested route may differ from the stored route.
func (c *Connection) NeedsMotionCorners(route []*geo.Point, srcWidth, dstWidth float64) bool {
	if c.IsCurve || len(route) < 3 {
		return false
	}
	insets := c.EndpointInsets(srcWidth, dstWidth)
	last := len(route) - 1
	return route[0].VectorTo(route[1]).Length() <= c.BorderRadius+insets[0] ||
		route[last].VectorTo(route[last-1]).Length() <= c.BorderRadius+insets[1]
}

// PathCommands walks the final routed path, including arrowhead insets and
// rounded polyline corners. Consumers must first validate the render target.
func (c Connection) PathCommands(srcAdj, dstAdj *geo.Point) iter.Seq[ConnectionPathCommand] {
	return func(yield func(ConnectionPathCommand) bool) {
		c.walkPathCommands(srcAdj, dstAdj, yield)
	}
}

// Keep the route walker shared by all consumers of the iterator.
func (c *Connection) walkPathCommands(srcAdj, dstAdj *geo.Point, yield func(ConnectionPathCommand) bool) {
	route := c.Route
	last := len(route) - 1
	end := geo.Point{X: route[last].X + dstAdj.X, Y: route[last].Y + dstAdj.Y}
	start := geo.Point{X: route[0].X + srcAdj.X, Y: route[0].Y + srcAdj.Y}
	if !yield(ConnectionPathCommand{Kind: 'M', End: start}) {
		return
	}
	if c.IsCurve {
		for i := 1; i < len(route); i += 3 {
			p := *route[i+2]
			if i+2 == last {
				p = end
			}
			if !yield(ConnectionPathCommand{Kind: 'C', Control1: *route[i], Control2: *route[i+1], End: p}) {
				return
			}
		}
		return
	}
	// A rounded corner must stay between the two drawn endpoints, even
	// when a resizing shape leaves a first or last run shorter than its
	// corner radius. A moving trace tip also needs a forward tangent.
	radiusAtTip := func(units float64, terminal bool, endpoint TraceEndpoint, corner, tip *geo.Point) float64 {
		if terminal && (c.MotionCorners || c.MotionTip == endpoint) {
			length := geo.EuclideanDistance(corner.X, corner.Y, tip.X, tip.Y)
			if c.MotionTip == endpoint || length <= units {
				length /= 2
			}
			return min(units, length)
		}
		return units
	}
	for i := 1; i < last; i++ {
		prev, corner, next := route[i-1], route[i], route[i+1]
		if *prev == *corner || *corner == *next {
			if !yield(ConnectionPathCommand{Kind: 'L', End: *corner}) {
				return
			}
			continue
		}
		units := math.Min(c.BorderRadius, geo.EuclideanDistance(corner.X, corner.Y, next.X, next.Y)/2)
		approach := prev.VectorTo(corner).Unit().Multiply(radiusAtTip(units, i == 1, TraceSource, corner, &start)).ToPoint()
		leave := corner.VectorTo(next).Unit().Multiply(radiusAtTip(units, i == last-1, TraceDestination, corner, &end)).ToPoint()
		lineEnd := geo.Point{X: corner.X - approach.X, Y: corner.Y - approach.Y}
		if !yield(ConnectionPathCommand{Kind: 'L', End: lineEnd}) {
			return
		}
		if units < c.BorderRadius && i < last-1 {
			// A short intermediate segment joins two bends in one cubic.
			if *next == *route[i+2] {
				continue
			}
			i++
			leave = next.VectorTo(route[i+1]).Unit().Multiply(radiusAtTip(units, i == last-1, TraceDestination, next, &end)).ToPoint()
			if !yield(ConnectionPathCommand{Kind: 'C',
				Control1: geo.Point{X: corner.X + approach.X, Y: corner.Y + approach.Y},
				Control2: geo.Point{X: next.X - leave.X, Y: next.Y - leave.Y},
				End:      geo.Point{X: next.X + leave.X, Y: next.Y + leave.Y},
			}) {
				return
			}
		} else if !yield(ConnectionPathCommand{Kind: 'S', Control1: lineEnd, Control2: *corner,
			End: geo.Point{X: corner.X + leave.X, Y: corner.Y + leave.Y},
		}) {
			return
		}
	}
	yield(ConnectionPathCommand{Kind: 'L', End: end})
}

// TrimPathEnds cuts src and dst distances off a painted centerline.
// middle is what remains and always starts with M. srcPiece and dstPiece are
// the removed ends, also starting with M, or nil when that distance is zero.
// Curve distances follow the stroke, not the chord, so a crow's foot trims
// the same number of pixels the marker occupies. Cuts that would consume the
// whole stroke are scaled down until a remainder is left. An unrecognized
// command returns the original centerline uncut.
func TrimPathEnds(commands []ConnectionPathCommand, src, dst float64) (middle, srcPiece, dstPiece []ConnectionPathCommand) {
	spans, ok := centerlineSpans(commands)
	if !ok {
		return commands, nil, nil
	}
	var length float64
	for _, span := range spans {
		length += span.length
	}
	src, dst = fitEndCuts(length, src, dst)
	if src == 0 && dst == 0 {
		return commands, nil, nil
	}
	var head, body, tail []ConnectionPathCommand
	cursor := 0.0
	for _, span := range spans {
		spanEnd := cursor + span.length
		clipSpan(span, cursor, spanEnd, 0, src, length, &head)
		clipSpan(span, cursor, spanEnd, src, length-dst, length, &body)
		clipSpan(span, cursor, spanEnd, length-dst, length, length, &tail)
		cursor = spanEnd
	}
	body = nonemptyPath(body)
	if body == nil {
		return commands, nil, nil
	}
	return body, nonemptyPath(head), nonemptyPath(tail)
}

// fitEndCuts drops non-positive distances and keeps a visible remainder when
// the requested cuts are longer than the stroke.
func fitEndCuts(length, src, dst float64) (float64, float64) {
	if !(src > 0) {
		src = 0
	}
	if !(dst > 0) {
		dst = 0
	}
	if src+dst < length {
		return src, dst
	}
	keep := math.Min(1, length/2)
	if !(length > keep) || src+dst == 0 {
		return 0, 0
	}
	scale := (length - keep) / (src + dst)
	return src * scale, dst * scale
}

type centerlineSpan struct {
	cmd      ConnectionPathCommand
	start    geo.Point
	c1, c2   geo.Point
	length   float64
	straight bool
}

func centerlineSpans(commands []ConnectionPathCommand) ([]centerlineSpan, bool) {
	if len(commands) == 0 || commands[0].Kind != 'M' {
		return nil, false
	}
	spans := make([]centerlineSpan, 0, len(commands)-1)
	prev := commands[0].End
	var prevSecond geo.Point
	hasPrevSecond := false
	for _, cmd := range commands[1:] {
		span := centerlineSpan{cmd: cmd, start: prev}
		switch cmd.Kind {
		case 'L':
			span.straight = true
			span.length = hypotPoint(prev, cmd.End)
			hasPrevSecond = false
		case 'C':
			span.c1, span.c2 = cmd.Control1, cmd.Control2
			span.length = curveLength(prev, span.c1, span.c2, cmd.End)
			prevSecond = span.c2
			hasPrevSecond = true
		case 'S':
			if hasPrevSecond {
				span.c1 = geo.Point{X: 2*prev.X - prevSecond.X, Y: 2*prev.Y - prevSecond.Y}
			} else {
				span.c1 = prev
			}
			span.c2 = cmd.Control2
			span.length = curveLength(prev, span.c1, span.c2, cmd.End)
			prevSecond = span.c2
			hasPrevSecond = true
		default:
			return nil, false
		}
		spans = append(spans, span)
		prev = cmd.End
	}
	return spans, true
}

func clipSpan(span centerlineSpan, spanStart, spanEnd, winStart, winEnd, pathLength float64, out *[]ConnectionPathCommand) {
	// A zero-length L between rounded corners resets SVG smooth-curve
	// reflection. The following S is wrong without it, while the scene
	// renderer keeps using the stored control point.
	if span.length == 0 {
		if spanStart >= winStart && (spanStart < winEnd || (spanStart == winEnd && winEnd == pathLength)) {
			if len(*out) == 0 {
				*out = append(*out, ConnectionPathCommand{Kind: 'M', End: span.start})
			}
			*out = append(*out, span.cmd)
		}
		return
	}
	from := math.Max(spanStart, winStart)
	to := math.Min(spanEnd, winEnd)
	if !(to > from) {
		return
	}
	appendSubpath(out, span, from-spanStart, to-spanStart)
}

func appendSubpath(out *[]ConnectionPathCommand, span centerlineSpan, from, to float64) {
	if !(to > from) {
		return
	}
	sub := subcommand(span, from, to)
	if len(*out) == 0 {
		start := span.start
		if from > 0 {
			start = pointOnSpan(span, from)
		}
		*out = append(*out, ConnectionPathCommand{Kind: 'M', End: start})
	}
	*out = append(*out, sub)
}

func subcommand(span centerlineSpan, from, to float64) ConnectionPathCommand {
	if from == 0 && to == span.length {
		return span.cmd
	}
	if span.straight || span.length == 0 {
		return ConnectionPathCommand{Kind: 'L', End: lerpPoint(span.start, span.cmd.End, to/span.length)}
	}
	t0, t1 := curveT(span, from), curveT(span, to)
	_, c1, c2, end := svg.BezierCurveSegment(&span.start, &span.c1, &span.c2, &span.cmd.End, t0, t1)
	return ConnectionPathCommand{Kind: 'C', Control1: c1, Control2: c2, End: end}
}

func pointOnSpan(span centerlineSpan, distance float64) geo.Point {
	if span.straight || span.length == 0 {
		return lerpPoint(span.start, span.cmd.End, distance/span.length)
	}
	return cubicAt(span.start, span.c1, span.c2, span.cmd.End, curveT(span, distance))
}

// curveT maps a distance along the sampled stroke back to a bezier parameter.
func curveT(span centerlineSpan, distance float64) float64 {
	if distance <= 0 {
		return 0
	}
	if distance >= span.length {
		return 1
	}
	lo, hi := 0.0, 1.0
	for i := 0; i < 24; i++ {
		mid := (lo + hi) / 2
		if sampledLength(span.start, span.c1, span.c2, span.cmd.End, mid) < distance {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

const curveSamples = 32

func curveLength(p0, p1, p2, p3 geo.Point) float64 {
	return sampledLength(p0, p1, p2, p3, 1)
}

// sampledLength measures a prefix of one fixed polyline, so a partial distance
// uses the same samples as the full curve. A monotone straight cubic then has
// length equal to its endpoint distance.
func sampledLength(p0, p1, p2, p3 geo.Point, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t > 1 {
		t = 1
	}
	var length float64
	prev := p0
	for i := 1; i <= curveSamples; i++ {
		ti := float64(i) / curveSamples
		pt := cubicAt(p0, p1, p2, p3, ti)
		if ti > t {
			prevT := float64(i-1) / curveSamples
			length += hypotPoint(prev, lerpPoint(prev, pt, (t-prevT)/(ti-prevT)))
			break
		}
		length += hypotPoint(prev, pt)
		prev = pt
	}
	return length
}

func cubicAt(p0, p1, p2, p3 geo.Point, t float64) geo.Point {
	u := 1 - t
	return geo.Point{
		X: u*u*u*p0.X + 3*t*u*u*p1.X + 3*t*t*u*p2.X + t*t*t*p3.X,
		Y: u*u*u*p0.Y + 3*t*u*u*p1.Y + 3*t*t*u*p2.Y + t*t*t*p3.Y,
	}
}

func lerpPoint(a, b geo.Point, t float64) geo.Point {
	return geo.Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
}

func hypotPoint(a, b geo.Point) float64 {
	return math.Hypot(b.X-a.X, b.Y-a.Y)
}

func nonemptyPath(commands []ConnectionPathCommand) []ConnectionPathCommand {
	if len(commands) < 2 {
		return nil
	}
	return commands
}

// GradientBounds anchors a connection's stroke paint to its full route, before
// the shaft is shortened for arrowheads. Even a straight horizontal or vertical
// connection needs a paintable cross section for its stroke and markers.
func (c Connection) GradientBounds() *geo.Box {
	tl, br := geo.Route(c.Route).GetBoundingBox()
	stroke := c.StrokeWidth
	_, srcHeight := c.SrcArrow.Dimensions(stroke)
	_, dstHeight := c.DstArrow.Dimensions(stroke)
	minSize := max(1, stroke, srcHeight, dstHeight)
	w, h := br.X-tl.X, br.Y-tl.Y
	width, height := max(w, minSize), max(h, minSize)
	return geo.NewBox(geo.NewPoint(tl.X-(width-w)/2, tl.Y-(height-h)/2), width, height)
}
