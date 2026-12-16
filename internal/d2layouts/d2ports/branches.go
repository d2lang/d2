package d2ports

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// A branch has one or two endpoints on other connections. Keep the host
// intact: a split would change its label, arrowheads, dash phase and animation.
// Work in arc length on the painted path, not on the polyline of control points.
type branchWire struct {
	path       d2target.IconMotionPath
	start, end float64 // space needed by the two arrowheads
	stroke     float64
	ends       []*branchEnd
}

type branchEnd struct {
	wire      *branchWire
	node      *d2graph.Object
	column    *int
	arrow     d2target.Arrowhead
	preferred float64 // desired distance from the written source
}

type branchBoard struct {
	lines [][]*geo.Point
	boxes []*geo.Box
	used  []geo.Point
}

func (p *plan) routeBranches(ctx context.Context, g *d2graph.Graph) error {
	if len(p.branches) == 0 {
		return nil
	}
	var board branchBoard
	hosts := make(map[*d2graph.Edge]*branchWire)
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.IsBranch() || len(e.Route) < 2 || e.IsCurve && (len(e.Route)-1)%3 != 0 {
			continue
		}
		// Tween translations are applied during export, after routing.
		// Measure the static host in the same space as the obstacles.
		edge := e
		if e.Src.MotionOffset != nil || e.Dst.MotionOffset != nil {
			copy, a, b := *e, *e.Src, *e.Dst
			a.MotionOffset, b.MotionOffset = nil, nil
			copy.Src, copy.Dst = &a, &b
			edge = &copy
		}
		c := d2exporter.ToConnection(edge, g.Theme)
		path := c.EndpointMotionPath(edge.EndpointStrokeWidths())
		if path.Length() == 0 {
			continue
		}
		start, _ := c.SrcArrow.Dimensions(c.StrokeWidth)
		end, _ := c.DstArrow.Dimensions(c.StrokeWidth)
		hosts[e] = &branchWire{path: path, start: start, end: end, stroke: c.StrokeWidth}
		line := make([]*geo.Point, len(path.Points))
		for i := range path.Points {
			line[i] = &path.Points[i]
		}
		board.lines = append(board.lines, line)
		board.reserveLabels(&c)
	}
	for _, o := range g.Objects {
		if !o.IsContainer() {
			board.boxes = append(board.boxes, o.Box)
		}
		if o.HasLabel() {
			if pt := o.GetLabelTopLeft(); pt != nil {
				board.boxes = append(board.boxes, geo.NewBox(pt, float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)))
			}
		}
	}

	// Reserve a slot for each use, ordered along the host by the location
	// of the opposite endpoint. A lone reference starts in the middle.
	ends := make([][2]branchEnd, len(p.branches))
	for i, e := range p.branches {
		src, dst := e.Arrowheads()
		ends[i] = [2]branchEnd{
			{wire: hosts[e.SrcEdge], node: e.Src, column: e.SrcTableColumnIndex, arrow: src},
			{wire: hosts[e.DstEdge], node: e.Dst, column: e.DstTableColumnIndex, arrow: dst},
		}
		for j, host := range [2]*d2graph.Edge{e.SrcEdge, e.DstEdge} {
			if host == nil {
				continue
			}
			end := &ends[i][j]
			if end.wire == nil {
				return fmt.Errorf("cannot attach %s to connection %s without a visible path", e.AbsID(), host.AbsID())
			}
			end.wire.ends = append(end.wire.ends, end)
		}
		for j := range ends[i] {
			if end := &ends[i][j]; end.wire != nil {
				end.preferred = end.wire.project(ends[i][1-j].center())
			}
		}
	}
	for _, host := range hosts {
		xsort.StableFunc(host.ends, func(a, b *branchEnd) int { return cmp.Compare(a.preferred, b.preferred) })
		for i, end := range host.ends {
			end.preferred = host.path.Length() * (float64(i) + .5) / float64(len(host.ends))
		}
	}
	for i, e := range p.branches {
		if err := ctx.Err(); err != nil {
			return err
		}
		a, b := &ends[i][0], &ends[i][1]
		var guide *geo.Point
		if p.guide != nil {
			view := BranchGeometry{Edge: e, Obstacles: board.boxes, Lines: board.lines}
			if a.wire != nil {
				view.Source = a.wire.path
			}
			if b.wire != nil {
				view.Target = b.wire.path
			}
			if a.wire != nil && b.wire != nil {
				view.From, view.To = a.wire.path.PointAt(a.preferred), b.wire.path.PointAt(b.preferred)
			}
			guide = p.guide(view)
			if guide == nil {
				return ErrBranchDetour
			}
		}
		left, right := board.sites(p, a, b, guide), board.sites(p, b, a, guide)
		if guide != nil && (len(left) == 0 || len(right) == 0) {
			return ErrBranchDetour
		}
		from, to := chooseBranchPair(left, right)
		// Projection on the rendered path can round a straight run to
		// two coordinates a few ulps apart. Don't add two bends for that.
		if from.side == opposite(to.side) {
			if lateral(from.side) && math.Abs(from.point.Y-to.point.Y) < .001 {
				from.point.Y = to.point.Y
			} else if !lateral(from.side) && math.Abs(from.point.X-to.point.X) < .001 {
				from.point.X = to.point.X
			}
		}
		e.SrcEdgePosition, e.DstEdgePosition = from.fraction, to.fraction
		boxes := board.boxes
		for _, o := range g.Objects {
			if o.IsContainer() && !o.Contains(&from.point) && !o.Contains(&to.point) {
				boxes = append(boxes, o.Box)
			}
		}
		if guide != nil {
			// A guided trial would reject any detour. Skip the grid
			// search and allow the exact contacts at both taps.
			a, b := routeDirection(from.side), routeDirection(to.side)^1
			e.Route = straightRoute(&from.point, &to.point, a, b, .001, boxes, nil, board.lines)
			if e.Route == nil {
				return ErrBranchDetour
			}
		} else {
			e.Route = route(&from.point, &to.point, from.side, to.side, boxes, nil, board.lines)
		}
		e.IsCurve = false
		for j, site := range [2]branchSite{from, to} {
			if end := &ends[i][j]; end.wire == nil {
				k := j * (len(e.Route) - 1)
				traceEndpoint(end.node, e.Route[k], e.Route[k+1-2*j])
			} else {
				board.used = append(board.used, end.wire.path.PointAt(site.fraction*end.wire.path.Length()))
			}
		}
		board.lines = append(board.lines, e.Route)
	}
	return (&plan{wires: p.branches}).placeWireLabels(ctx, g)
}

// Include the actual fill areas, static icons and endpoint pills, all of
// which can obscure a junction even though the path continues underneath.
func (b *branchBoard) reserveLabels(c *d2target.Connection) {
	if c.HasLabel() {
		if pt := c.GetLabelTopLeft(); pt != nil {
			x, y, w, h := c.LabelFillBounds(pt.X, pt.Y)
			b.boxes = append(b.boxes, geo.NewBox(geo.NewPoint(x, y), w, h))
		}
	}
	if pt := c.GetIconPosition(); pt != nil {
		size := float64(c.IconSize())
		b.boxes = append(b.boxes, geo.NewBox(pt, size, size))
	}
	for j, l := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
		if l != nil {
			b.boxes = append(b.boxes, geo.NewBox(c.GetArrowheadLabelPosition(j == 1), float64(l.LabelWidth), float64(l.LabelHeight)))
		}
	}
}

func (end *branchEnd) center() geo.Point {
	if end.wire != nil {
		return end.wire.path.PointAt(end.wire.path.Length() / 2)
	}
	pt := *end.node.Center()
	if end.column != nil && end.node.SQLTable != nil {
		pt.Y = sqlRowY(end.node, *end.column)
	}
	return pt
}

// project returns the nearest location along the painted path. A projection
// on a straight run permits exact perpendicular routes even between samples.
func (w *branchWire) project(point geo.Point) float64 {
	best, distance := 0., math.Inf(1)
	for i, b := range w.path.Points[1:] {
		a := w.path.Points[i]
		dx, dy := b.X-a.X, b.Y-a.Y
		t := max(0., min(1., ((point.X-a.X)*dx+(point.Y-a.Y)*dy)/(dx*dx+dy*dy)))
		if d := math.Hypot(point.X-(a.X+dx*t), point.Y-(a.Y+dy*t)); d < distance {
			distance = d
			best = w.path.Distances[i] + t*(w.path.Distances[i+1]-w.path.Distances[i])
		}
	}
	return best
}

// The closest point on a curve need not line up with the opposite
// endpoint. Also try the nearest intersection along a cardinal normal.
// Return a distance on the painted path so the junction moves with it.
func (w *branchWire) alignedProjection(point geo.Point) float64 {
	best, distance := 0., math.Inf(1)
	for i, b := range w.path.Points[1:] {
		a := w.path.Points[i]
		dx, dy := b.X-a.X, b.Y-a.Y
		if dx == 0 || dy == 0 {
			continue // project already handles axis-aligned runs
		}
		// Intersect along the same dominant axis used to choose the tap's faces.
		x, y := point.X-a.X, point.Y-a.Y
		if math.Abs(dy) > math.Abs(dx) {
			dx, dy, x, y = dy, dx, y, x
		}
		t := x / dx
		if t < 0 || t > 1 {
			continue
		}
		if d := math.Abs(y - t*dy); d < distance {
			distance = d
			best = w.path.Distances[i] + t*(w.path.Distances[i+1]-w.path.Distances[i])
		}
	}
	return best
}

// Keep a projection on the usable part of a wire when its peer lies
// beyond either end. Reserve space for the marker and the approach.
func (w *branchWire) approach(p geo.Point) float64 {
	const clearance = 24
	if w.path.Length() <= w.start+w.end+2*clearance {
		return w.path.Length() / 2
	}
	return max(w.start+clearance, min(w.project(p), w.path.Length()-w.end-clearance))
}

type branchSite struct {
	point          geo.Point
	side           string
	fraction, cost float64
}

// A guided trial needs a projection strictly inside a straight run.
func (end *branchEnd) distances(peer *branchEnd, guide *geo.Point) []float64 {
	w := end.wire
	length := w.path.Length()
	if guide != nil {
		if d := w.project(*guide); d > 0 && d < length {
			return []float64{d}
		}
		return nil
	}
	anchor := peer.center()
	distances := []float64{end.preferred, w.project(anchor), length / 2}
	if peer.wire != nil {
		// On partially overlapping runs the two midpoints may both
		// project outside the opposite wire. Include matching coordinates
		// near both ends of their overlap to admit a straight bridge.
		other := peer.wire
		distances = append(distances, w.project(other.path.PointAt(peer.preferred)),
			w.approach(anchor), w.project(other.path.PointAt(other.approach(end.center()))))
	}
	// For a bridge, either curved host can provide the aligned tap.
	if d := w.alignedProjection(anchor); d > 0 {
		distances = append(distances, d)
	}
	// Bound the number of pairs considered even on very long routes.
	for i := 1; i < 24; i++ {
		distances = append(distances, length*float64(i)/24)
	}
	xsort.Ordered(distances)
	return slices.Compact(distances)
}

// A port fixes its own side. For other shapes try all faces, keeping the
// usual port and SQL-row clearances before tracing to the shape outline.
func (board *branchBoard) sites(p *plan, end, peer *branchEnd, guide *geo.Point) []branchSite {
	if end.wire == nil {
		var choices []branchSite
		faces := sides[:]
		if pin := p.pins[end.node]; pin != nil {
			side := pin.side
			center := peer.center()
			if end.node.Parent.Contains(&center) {
				side = opposite(side)
			}
			faces = []string{side}
		}
		for _, side := range faces {
			if end.column != nil && !lateral(side) {
				continue
			}
			pt, _ := p.attachment(end.node, nil, side, end.column)
			site := branchSite{point: *pt, side: side}
			// A shape can already be an endpoint of the tapped wire.
			// Prefer an unused face to doubling back along its shaft.
			if end.node.Port == nil {
				site.cost = board.proximity(nil, pt)
				// On a short face the socket bank can leave no room for
				// a separate attachment. Prefer another face of the owner.
				if h := p.owners[end.node]; h != nil {
					for _, pin := range h.sides[side] {
						if pin.node.Contains(pt) {
							site.cost += 1e5
							break
						}
					}
				}
			}
			choices = append(choices, site)
		}
		return choices
	}
	w := end.wire
	length := w.path.Length()
	distances := end.distances(peer, guide)
	choices := make([]branchSite, 0, 2*len(distances))
	for _, d := range distances {
		if d <= 0 || d >= length {
			continue
		}
		pt := w.path.PointAt(d)
		// Interpolating a constant coordinate can undershoot by one ulp.
		// Decimal truncation at export would turn that into a false crossing.
		if guide != nil {
			k := sort.SearchFloat64s(w.path.Distances, d)
			if d-w.path.Distances[k-1] < 10 || w.path.Distances[k]-d < 10 {
				continue
			}
			a, b := w.path.Points[k-1], w.path.Points[k]
			if a.X == b.X {
				pt.X = a.X
			} else if a.Y == b.Y {
				pt.Y = a.Y
			} else {
				continue
			}
		}
		lo, hi := w.path.PointAt(d-10), w.path.PointAt(d+10)
		dx, dy := math.Abs(hi.X-lo.X), math.Abs(hi.Y-lo.Y)
		// Leave a bend clear when a straight stretch exists. On a curve
		// take the cardinal normal closest to the local perpendicular.
		faces := sides[:2]
		if dx >= dy {
			faces = sides[2:]
		}
		cost := .5*math.Abs(d-end.preferred) + 8*min(dx, dy)
		cost += 100 * max(0, w.start+10-d, w.end+10-(length-d))
		cost += board.proximity(w, &pt)
		gap := 0.
		switch end.arrow {
		case d2target.NoArrowhead, d2target.CircleArrowhead, d2target.FilledCircleArrowhead:
		default:
			gap = 5 + w.stroke/2
		}
		for _, side := range faces {
			point := branchOffset(pt, side, gap)
			lead := branchOffset(point, side, 20)
			c := cost
			for _, box := range board.boxes {
				if min(pt.X, lead.X) < box.TopLeft.X+box.Width+2 && max(pt.X, lead.X) > box.TopLeft.X-2 &&
					min(pt.Y, lead.Y) < box.TopLeft.Y+box.Height+2 && max(pt.Y, lead.Y) > box.TopLeft.Y-2 {
					c += 1e5
				}
			}
			choices = append(choices, branchSite{point: point, side: side, fraction: d / length, cost: c})
		}
	}
	return choices
}

func branchOffset(p geo.Point, side string, gap float64) geo.Point {
	switch side {
	case "left":
		p.X -= gap
	case "right":
		p.X += gap
	case "top":
		p.Y -= gap
	case "bottom":
		p.Y += gap
	}
	return p
}

func (b *branchBoard) proximity(w *branchWire, pt *geo.Point) float64 {
	cost := 0.
	for _, other := range b.used {
		cost += max(0, 24-math.Hypot(pt.X-other.X, pt.Y-other.Y)) * 500
	}
	// A mark at an ordinary crossing or on a run shared by several wires
	// would imply a join with all of them.
	for _, line := range b.lines {
		if w != nil && line[0] == &w.path.Points[0] {
			continue
		}
		for i, v := range line[1:] {
			a := line[i]
			if pt.X < min(a.X, v.X)-10 || pt.X > max(a.X, v.X)+10 || pt.Y < min(a.Y, v.Y)-10 || pt.Y > max(a.Y, v.Y)+10 {
				continue
			}
			if gap := pt.DistanceToLine(a, v); gap < 10 {
				cost += (10 - gap) * 1e4
				break
			}
		}
	}
	return cost
}

// Choose both ends together so parallel hosts can connect in a single
// perpendicular run. Estimate bends before invoking the obstacle router.
func chooseBranchPair(left, right []branchSite) (from, to branchSite) {
	best := math.Inf(1)
	for _, a := range left {
		for _, b := range right {
			dx, dy := b.point.X-a.point.X, b.point.Y-a.point.Y
			cost := a.cost + b.cost + math.Abs(dx) + math.Abs(dy)
			if lateral(a.side) != lateral(b.side) {
				cost += 36
			} else if lateral(a.side) && math.Abs(dy) > .001 || !lateral(a.side) && math.Abs(dx) > .001 {
				cost += 72
			}
			for _, end := range [2]branchSite{a, b} {
				step := branchOffset(geo.Point{}, end.side, 1)
				forward := step.X*dx + step.Y*dy
				if forward < 16 {
					cost += 150 + max(0, -forward)
				}
				dx, dy = -dx, -dy
			}
			if cost < best {
				best = cost
				from, to = a, b
			}
		}
	}
	return from, to
}
