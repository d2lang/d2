package d2lib

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/animation"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type endpointLabelTransfers struct {
	from *d2target.Diagram
	// A surviving parallel edge may have a different index on the two boards.
	before, after map[string]endpointLabelTransfer
}

type endpointLabelTransfer struct {
	toSource, toTarget *d2target.Text
	// Relative to the written source-to-target route. Pin it for the trip
	// so a bend, moving caption, or newly visible label cannot flip lanes.
	captionSide int
}

func endpointText(t *d2target.Text) string {
	if t == nil {
		return ""
	}
	return t.Label
}

func planEndpointLabelTransfers(prev, next *d2target.Diagram, oldGraph, newGraph *d2graph.Graph) *endpointLabelTransfers {
	hasLabel := func(c d2target.Connection) bool {
		return endpointText(c.SrcLabel) != "" || endpointText(c.DstLabel) != ""
	}
	if oldGraph == nil || newGraph == nil || !slices.ContainsFunc(prev.Connections, hasLabel) || !slices.ContainsFunc(next.Connections, hasLabel) {
		return nil
	}
	byID := func(edges []d2target.Connection) map[string]*d2target.Connection {
		m := make(map[string]*d2target.Connection)
		for i := range edges {
			if hasLabel(edges[i]) {
				m[edges[i].ID] = &edges[i]
			}
		}
		return m
	}
	before, after := byID(prev.Connections), byID(next.Connections)
	oldIDs := opacityEdgeIDs(oldGraph)
	var plan *endpointLabelTransfers
	var oldShapes, newShapes map[string]*d2target.Shape
	for origin, id := range opacityEdgeIDs(newGraph) {
		old, dest := before[oldIDs[origin]], after[id]
		if old == nil || dest == nil {
			continue
		}
		oldSource, oldTarget := endpointText(old.SrcLabel), endpointText(old.DstLabel)
		newSource, newTarget := endpointText(dest.SrcLabel), endpointText(dest.DstLabel)
		var change endpointLabelTransfer
		if newSource != "" && newSource == oldTarget && newSource != oldSource && newSource != newTarget {
			change.toSource = dest.SrcLabel
		}
		if newTarget != "" && newTarget == oldSource && newTarget != oldTarget && newTarget != newSource {
			change.toTarget = dest.DstLabel
		}
		if change.toSource == nil && change.toTarget == nil {
			continue
		}
		if plan == nil {
			plan = &endpointLabelTransfers{
				from: prev, before: make(map[string]endpointLabelTransfer), after: make(map[string]endpointLabelTransfer),
			}
		}
		caption, board, shapes := old, prev, &oldShapes
		if !old.HasLabel() {
			caption, board, shapes = dest, next, &newShapes
		}
		if caption.HasLabel() {
			if *shapes == nil {
				*shapes = gridEdgeShapeMap(board.Shapes)
			}
			change.captionSide = change.occupiedCaptionSide(caption, endpointLabelPath(caption, *shapes))
		}
		plan.before[old.ID], plan.after[dest.ID] = change, change
	}
	return plan
}

func (p *endpointLabelTransfers) apply(frame *d2target.Diagram, progress float64, outgoing bool) {
	matches := p.after
	if outgoing {
		matches = p.before
	}
	shapes := gridEdgeShapeMap(frame.Shapes)
	frame.Connections = slices.Clone(frame.Connections)
	for i := range frame.Connections {
		edge := &frame.Connections[i]
		change, ok := matches[edge.ID]
		if !ok {
			continue
		}
		path := endpointLabelPath(edge, shapes)
		if path.Length() == 0 {
			continue
		}
		// Numeric paint samples already measured the label at this frame's
		// font size. Keep its measured box and color whichever end holds it.
		currentText := func(arrival, atArrival, atDeparture *d2target.Text) *d2target.Text {
			if arrival == nil {
				return nil
			}
			if endpointText(atArrival) == arrival.Label {
				return atArrival
			}
			if endpointText(atDeparture) == arrival.Label {
				return atDeparture
			}
			return arrival
		}
		change.toSource = currentText(change.toSource, edge.SrcLabel, edge.DstLabel)
		change.toTarget = currentText(change.toTarget, edge.DstLabel, edge.SrcLabel)
		// A paint or structural sample may still carry the departing text.
		// Remove only its traveling copy, leaving unrelated captions in place.
		if change.toSource != nil && endpointText(edge.DstLabel) == change.toSource.Label {
			edge.DstLabel = nil
		}
		if change.toTarget != nil && endpointText(edge.SrcLabel) == change.toTarget.Label {
			edge.SrcLabel = nil
		}
		t := animation.EaseInOut(progress)
		if change.toSource != nil {
			opposite := change.captionSide > 0
			var inner *d2target.Text
			if change.captionSide == 0 {
				opposite = change.toTarget != nil
			} else {
				// Two messages passing an off-wire caption share the clear side.
				// Leave the lane nearest the wire to the outgoing message.
				inner = change.toTarget
			}
			edge.SrcLabel = travelingEndpointLabel(*edge, path, change.toSource, 1-t, opposite, inner)
		}
		if change.toTarget != nil {
			edge.DstLabel = travelingEndpointLabel(*edge, path, change.toTarget, t, change.captionSide > 0, nil)
		}
	}
}

func endpointLabelPath(edge *d2target.Connection, shapes map[string]*d2target.Shape) d2target.IconMotionPath {
	if len(edge.Route) < 2 || edge.IsCurve && (len(edge.Route)-1)%3 != 0 || slices.Contains(edge.Route, nil) {
		return d2target.IconMotionPath{}
	}
	width := func(id string) float64 {
		if s := shapes[id]; s != nil {
			return s.RenderedStrokeWidth()
		}
		return 0
	}
	return edge.EndpointMotionPath(width(edge.Src), width(edge.Dst))
}

// An offset caption occupies one of the two ordinary lanes. Measure it against
// the nearest segment of the painted route, including curves and rounded bends.
// An inline caption or a caption well away from either lane leaves both usable.
func (change *endpointLabelTransfer) occupiedCaptionSide(edge *d2target.Connection, path d2target.IconMotionPath) int {
	if path.Length() == 0 {
		return 0
	}
	topLeft := edge.GetLabelTopLeft()
	if topLeft == nil {
		return 0
	}
	center := geo.Point{X: topLeft.X + float64(edge.LabelWidth)/2, Y: topLeft.Y + float64(edge.LabelHeight)/2}
	closest, distance := 1, math.Inf(1)
	for i := 1; i < len(path.Points); i++ {
		if d := center.DistanceToLine(&path.Points[i-1], &path.Points[i]); d < distance {
			distance, closest = d, i
		}
	}
	a, b := path.Points[closest-1], path.Points[closest]
	nx, ny := geo.GetUnitNormalVector(b.X, b.Y, a.X, a.Y)
	signed := (center.X-a.X)*nx + (center.Y-a.Y)*ny
	extent := func(w, h int) float64 {
		return float64(w)*math.Abs(nx) + float64(h)*math.Abs(ny)
	}
	// Centered captions are rounded to whole pixels by the labeler.
	if math.Abs(signed) <= 1 {
		return 0
	}
	var messageDepth float64
	for _, text := range [...]*d2target.Text{change.toSource, change.toTarget} {
		if text != nil {
			messageDepth = max(messageDepth, extent(text.LabelWidth, text.LabelHeight))
		}
	}
	captionRadius := extent(edge.LabelWidth, edge.LabelHeight) / 2
	laneDepth := edge.RenderedStrokeWidth()/2 + 2*label.PADDING + messageDepth
	if math.Abs(signed)-captionRadius > laneDepth || distance > math.Hypot(float64(edge.LabelWidth), float64(edge.LabelHeight))/2+laneDepth {
		return 0
	}
	if signed > 0 {
		return 1
	}
	return -1
}

// Join the endpoint labels' resting positions to a path beside the painted wire.
// Text stays upright as it rounds a corner. At each point the gap accounts for
// the projected width and height of the lettering along the local normal.
func travelingEndpointLabel(edge d2target.Connection, path d2target.IconMotionPath, text *d2target.Text, t float64, opposite bool, inner *d2target.Text) *d2target.Text {
	edge.SrcLabel, edge.DstLabel = text, text
	w, h := float64(text.LabelWidth)/2, float64(text.LabelHeight)/2
	dock := func(dst bool) geo.Point {
		p := edge.GetArrowheadLabelPosition(dst)
		return geo.Point{X: p.X + w, Y: p.Y + h}
	}
	src, dst := dock(false), dock(true)
	length := path.Length()
	first, last := path.Points[0], path.Points[len(path.Points)-1]
	// Advance along the wire between the two inset label anchors. A very short
	// wire can put both at its midpoint; their resting offsets still interpolate.
	start := min(length/2, math.Hypot(src.X-first.X, src.Y-first.Y))
	end := length - min(length/2, math.Hypot(dst.X-last.X, dst.Y-last.Y))
	d := (1-t)*start + t*end
	center := path.PointAt(d)
	// A short secant rotates smoothly through sharp elbows. On a route that
	// doubles back exactly, use the local segment when the secant vanishes.
	span := min(12., length/4)
	a, b := path.PointAt(d-span), path.PointAt(d+span)
	if a == b {
		i := max(1, sort.SearchFloat64s(path.Distances, d))
		a, b = path.Points[i-1], path.Points[i]
	}
	nx, ny := geo.GetUnitNormalVector(b.X, b.Y, a.X, a.Y)
	if opposite {
		nx, ny = -nx, -ny
	}
	offset := endpointLabelClearance(&edge, center, nx, ny, w, h)
	if inner != nil {
		iw, ih := float64(inner.LabelWidth)/2, float64(inner.LabelHeight)/2
		innerOffset := endpointLabelClearance(&edge, center, nx, ny, iw, ih)
		separation := (iw+w)*math.Abs(nx) + (ih+h)*math.Abs(ny) + label.PADDING
		offset = max(offset, innerOffset+separation)
	}
	// Blend the lateral displacement near the two docks. This also lets
	// opposite-side traffic depart and arrive in the ordinary resting position.
	lead, tail := path.PointAt(start), path.PointAt(end)
	shoulder := min(.25, max(1, w, h)/length)
	departure := 1 - animation.EaseInOut(gridPhase(t, 0, shoulder))
	arrival := 1 - animation.EaseInOut(gridPhase(1-t, 0, shoulder))
	lane := 1 - departure - arrival
	copy := *text
	copy.MotionTopLeft = geo.NewPoint(center.X-w+lane*nx*offset+departure*(src.X-lead.X)+arrival*(dst.X-tail.X),
		center.Y-h+lane*ny*offset+departure*(src.Y-lead.Y)+arrival*(dst.Y-tail.Y))
	return &copy
}

// As the message approaches the stationary caption, widen its lane far enough
// for the two upright text boxes to pass, including on diagonal segments.
func endpointLabelClearance(edge *d2target.Connection, center geo.Point, nx, ny, w, h float64) float64 {
	gap := edge.RenderedStrokeWidth()/2 + label.PADDING
	halfNormal := w*math.Abs(nx) + h*math.Abs(ny)
	offset := gap + halfNormal
	if !edge.HasLabel() {
		return offset
	}
	caption := edge.GetLabelTopLeft()
	if caption == nil {
		return offset
	}
	cw, ch := float64(edge.LabelWidth)/2, float64(edge.LabelHeight)/2
	dx, dy := caption.X+cw-center.X, caption.Y+ch-center.Y
	along := math.Abs(dx*ny - dy*nx)
	across := dx*nx + dy*ny
	normalRadius := halfNormal + cw*math.Abs(nx) + ch*math.Abs(ny) + label.PADDING
	tangentRadius := (w+cw)*math.Abs(ny) + (h+ch)*math.Abs(nx) + label.PADDING
	// Ease into the detour before the bounds touch, and avoid faraway
	// captions on a different leg of a winding connection.
	ramp := max(12., h*2)
	near := gridPhase((tangentRadius+ramp-along)/ramp, 0, 1) * gridPhase((offset+normalRadius+ramp-across)/ramp, 0, 1)
	offset += max(0, across+normalRadius-offset) * animation.EaseInOut(near)
	return offset
}
