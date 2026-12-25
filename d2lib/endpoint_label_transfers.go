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
	beforeBottom, afterBottom   bool
	travelBottom, offsetCaption bool
}

type endpointLabelDocks struct {
	sourceBottom, targetBottom bool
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
		m := make(map[string]*d2target.Connection, len(edges))
		for i := range edges {
			m[edges[i].ID] = &edges[i]
		}
		return m
	}
	before, after := byID(prev.Connections), byID(next.Connections)
	oldIDs := opacityEdgeIDs(oldGraph)
	newIDs := opacityEdgeIDs(newGraph)

	// Record nodes where a resting endpoint label departed on this step so an
	// adjacent idle edge can launch a direct cross-node handoff without staging
	// the next hop prematurely on the preceding board. Empty string marks a
	// node where multiple distinct edges departed.
	departedByNode := make(map[string]string)
	recordDeparture := func(nodeID, edgeID string) {
		if prevEdge, ok := departedByNode[nodeID]; !ok {
			departedByNode[nodeID] = edgeID
		} else if prevEdge != edgeID {
			departedByNode[nodeID] = ""
		}
	}
	for origin, oldID := range oldIDs {
		old := before[oldID]
		if old == nil {
			continue
		}
		oldSource, oldTarget := endpointText(old.SrcLabel), endpointText(old.DstLabel)
		dest := after[newIDs[origin]]
		if dest == nil {
			if oldTarget != "" {
				recordDeparture(old.Dst, old.ID)
			}
			if oldSource != "" {
				recordDeparture(old.Src, old.ID)
			}
			continue
		}
		newSource, newTarget := endpointText(dest.SrcLabel), endpointText(dest.DstLabel)
		if oldTarget != "" && newTarget == "" && newSource != oldTarget {
			recordDeparture(old.Dst, old.ID)
		}
		if oldSource != "" && newSource == "" && newTarget != oldSource {
			recordDeparture(old.Src, old.ID)
		}
	}
	hasOtherDeparture := func(nodeID, edgeID string) bool {
		other, ok := departedByNode[nodeID]
		return ok && other != edgeID
	}

	var plan *endpointLabelTransfers
	for origin, id := range newIDs {
		old, dest := before[oldIDs[origin]], after[id]
		if old == nil || dest == nil {
			continue
		}
		oldSource, oldTarget := endpointText(old.SrcLabel), endpointText(old.DstLabel)
		newSource, newTarget := endpointText(dest.SrcLabel), endpointText(dest.DstLabel)
		var change endpointLabelTransfer
		handoff := false
		if newSource != "" && newSource == oldTarget && newSource != oldSource && newSource != newTarget {
			change.toSource = dest.SrcLabel
		}
		if newTarget != "" && newTarget == oldSource && newTarget != oldTarget && newTarget != newSource {
			change.toTarget = dest.DstLabel
		}
		if change.toSource == nil && change.toTarget == nil && oldSource == "" && oldTarget == "" {
			if newTarget != "" && newSource == "" && hasOtherDeparture(dest.Src, old.ID) {
				change.toTarget = dest.DstLabel
				handoff = true
			} else if newSource != "" && newTarget == "" && hasOtherDeparture(dest.Dst, old.ID) {
				change.toSource = dest.SrcLabel
				handoff = true
			}
		}
		if change.toSource == nil && change.toTarget == nil {
			continue
		}
		if plan == nil {
			plan = &endpointLabelTransfers{
				from: prev, before: make(map[string]endpointLabelTransfer), after: make(map[string]endpointLabelTransfer),
			}
		}
		beforeBottom, beforeOffset := old.EndpointLabelLane()
		afterBottom, afterOffset := dest.EndpointLabelLane()
		if handoff {
			change.beforeBottom, change.afterBottom = afterBottom, afterBottom
			change.travelBottom, change.offsetCaption = afterBottom, afterOffset
		} else {
			change.beforeBottom, change.afterBottom = beforeBottom, afterBottom
			change.travelBottom, change.offsetCaption = beforeBottom, beforeOffset
			if !old.HasLabel() && dest.HasLabel() {
				change.travelBottom, change.offsetCaption = afterBottom, afterOffset
			}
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
			bottom := change.travelBottom
			var inner *d2target.Text
			if change.toTarget != nil {
				if change.offsetCaption {
					// Both messages use the clear side, with outbound traffic nearer the wire.
					inner = change.toTarget
				} else {
					bottom = !bottom
				}
			}
			docks := endpointLabelDocks{sourceBottom: change.afterBottom, targetBottom: change.beforeBottom}
			edge.SrcLabel = travelingEndpointLabel(*edge, path, change.toSource, 1-t, docks, bottom, inner)
		}
		if change.toTarget != nil {
			docks := endpointLabelDocks{sourceBottom: change.beforeBottom, targetBottom: change.afterBottom}
			edge.DstLabel = travelingEndpointLabel(*edge, path, change.toTarget, t, docks, change.travelBottom, nil)
		}
		// A new label can take the departing message's place in the same
		// step. Show it once the moving text has cleared the dock.
		if edge.SrcLabel != nil && edge.DstLabel != nil && (change.toSource == nil || change.toTarget == nil) {
			src := tweenRouteTextBox(edge.GetArrowheadLabelPosition(false), edge.SrcLabel.LabelWidth, edge.SrcLabel.LabelHeight)
			dst := tweenRouteTextBox(edge.GetArrowheadLabelPosition(true), edge.DstLabel.LabelWidth, edge.DstLabel.LabelHeight)
			if src.Overlaps(dst) {
				if change.toTarget != nil {
					edge.SrcLabel = nil
				} else {
					edge.DstLabel = nil
				}
			}
		}
	}
}

func endpointLabelPath(edge *d2target.Connection, shapes map[string]*d2target.Shape) d2target.IconMotionPath {
	if len(edge.Route) < 2 || edge.IsCurve && (len(edge.Route)-1)%3 != 0 || slices.Contains(edge.Route, nil) {
		return d2target.IconMotionPath{}
	}
	width := func(id string) float64 {
		if s := shapes[id]; s != nil {
			return s.StrokeWidth
		}
		return 0
	}
	return edge.EndpointMotionPath(width(edge.Src), width(edge.Dst))
}

// Join the endpoint labels' resting positions to a path beside the painted wire.
// Text stays upright as it rounds a corner. At each point the gap accounts for
// the projected width and height of the lettering along the local normal.
func travelingEndpointLabel(edge d2target.Connection, path d2target.IconMotionPath, text *d2target.Text, t float64, docks endpointLabelDocks, travelBottom bool, inner *d2target.Text) *d2target.Text {
	w, h := float64(text.LabelWidth)/2, float64(text.LabelHeight)/2
	dock := func(dst, bottom bool) geo.Point {
		p := edge.ArrowheadLabelDock(dst, bottom, text)
		return geo.Point{X: p.X + w, Y: p.Y + h}
	}
	src, dst := dock(false, docks.sourceBottom), dock(true, docks.targetBottom)
	// On orthogonal wires the label follows its own rounded path. An inside
	// offset larger than the wire's bend radius would otherwise fold back.
	track := orthogonalLabelTrack(&edge, src, dst, w, h, travelBottom, inner)
	onTrack := track.Length() > 0
	if onTrack {
		path = track
	}
	length := path.Length()
	start, end := 0., length
	if !onTrack {
		first, last := path.Points[0], path.Points[len(path.Points)-1]
		start = min(length/2, math.Hypot(src.X-first.X, src.Y-first.Y))
		end -= min(length/2, math.Hypot(dst.X-last.X, dst.Y-last.Y))
	}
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
	if travelBottom {
		nx, ny = -nx, -ny
	}
	// The track already includes the ordinary clearance from the wire.
	// Measure any caption detour from the corresponding point on the wire,
	// so the same box-clearance calculation works for both kinds of path.
	wire := center
	builtIn := 0.
	if onTrack {
		builtIn = edge.ArrowheadLabelGap() + w*math.Abs(nx) + h*math.Abs(ny)
		if inner != nil {
			builtIn += float64(inner.LabelWidth)*math.Abs(nx) + float64(inner.LabelHeight)*math.Abs(ny) + label.PADDING
		}
		wire.X -= nx * builtIn
		wire.Y -= ny * builtIn
	}
	offset := endpointLabelClearance(&edge, wire, nx, ny, w, h, travelBottom)
	if inner != nil {
		iw, ih := float64(inner.LabelWidth)/2, float64(inner.LabelHeight)/2
		innerOffset := endpointLabelClearance(&edge, wire, nx, ny, iw, ih, travelBottom)
		separation := (iw+w)*math.Abs(nx) + (ih+h)*math.Abs(ny) + label.PADDING
		offset = max(offset, innerOffset+separation)
	}
	offset -= builtIn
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

// orthogonalLabelTrack constructs the route of the upright label center. On
// a horizontal leg its y is fixed, on a vertical leg its x is fixed. At their
// join those same coordinates locate the corner of the shifted route.
func orthogonalLabelTrack(edge *d2target.Connection, src, dst geo.Point, w, h float64, bottom bool, inner *d2target.Text) d2target.IconMotionPath {
	if edge.IsCurve || len(edge.Route) < 3 {
		return d2target.IconMotionPath{}
	}
	gap := edge.ArrowheadLabelGap()
	xOffset, yOffset := gap+w, gap+h
	if inner != nil {
		xOffset += float64(inner.LabelWidth) + label.PADDING
		yOffset += float64(inner.LabelHeight) + label.PADDING
	}
	if !bottom {
		xOffset, yOffset = -xOffset, -yOffset
	}
	points := make([]geo.Point, len(edge.Route))
	points[0], points[len(points)-1] = src, dst
	var horizontal, vertical bool
	for i := 1; i < len(points); i++ {
		a, b := edge.Route[i-1], edge.Route[i]
		if i < len(points)-1 {
			points[i] = *b
		}
		switch {
		case a.Y == b.Y && a.X != b.X:
			horizontal = true
			y := a.Y + yOffset*math.Copysign(1, b.X-a.X)
			points[i-1].Y, points[i].Y = y, y
		case a.X == b.X && a.Y != b.Y:
			vertical = true
			x := a.X - xOffset*math.Copysign(1, b.Y-a.Y)
			points[i-1].X, points[i].X = x, x
		default:
			return d2target.IconMotionPath{}
		}
	}
	if !horizontal || !vertical {
		return d2target.IconMotionPath{}
	}
	// If the letters cannot fit between consecutive bends, retain the wire
	// sampler instead of introducing a reversed or collapsed leg.
	for i := 1; i < len(points); i++ {
		a, b := edge.Route[i-1], edge.Route[i]
		p, q := points[i-1], points[i]
		if (b.X-a.X)*(q.X-p.X)+(b.Y-a.Y)*(q.Y-p.Y) <= 0 ||
			(a.X == b.X && p.X != q.X) || (a.Y == b.Y && p.Y != q.Y) {
			return d2target.IconMotionPath{}
		}
	}
	route := make([]*geo.Point, len(points))
	for i := range points {
		route[i] = &points[i]
	}
	track := d2target.Connection{Route: route, BorderRadius: edge.BorderRadius, MotionCorners: true, SrcArrow: d2target.NoArrowhead, DstArrow: d2target.NoArrowhead}
	return track.EndpointMotionPath(0, 0)
}

// As the message approaches the stationary caption, widen its lane far enough
// for the two upright text boxes to pass, including on diagonal segments.
func endpointLabelClearance(edge *d2target.Connection, center geo.Point, nx, ny, w, h float64, bottom bool) float64 {
	gap := edge.ArrowheadLabelGap()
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
	// At a bend the turning normal can point through the wire at a caption
	// on its other side. Text in the ordinary lane passes that one closely,
	// so detour only as the two are about to touch.
	if len(edge.Route) > 2 && !edge.IsCurve {
		if lane, beside := edge.EndpointLabelLane(); beside && (lane != edge.FlipEndpointLabels) == bottom {
			apart := max(math.Abs(dx-nx*offset)-w-cw, math.Abs(dy-ny*offset)-h-ch)
			near *= gridPhase((6-apart)/6, 0, 1)
		}
	}
	offset += max(0, across+normalRadius-offset) * animation.EaseInOut(near)
	return offset
}
