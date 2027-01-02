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
	"github.com/d2lang/d2/internal/d2layouts/gridspacing"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

const branchSpacing = 24

// A branch has one or two endpoints on other connections. Keep the host
// intact: a split would change its label, arrowheads, dash phase and animation.
// Work in arc length on the painted path, not on the polyline of control points.
type branchWire struct {
	path       d2target.IconMotionPath
	start, end float64 // space needed by the two arrowheads
	tight      bool
	stroke     float64
	ends       []*branchEnd
}

type branchEnd struct {
	wire      *branchWire
	node      *d2graph.Object
	column    *int
	arrow     d2target.Arrowhead
	run       float64
	low, high float64
	preferred float64 // desired distance from the written source
}

type branchBoard struct {
	lines [][]*geo.Point
	boxes []*geo.Box
	used  []geo.Point
}

type branchTapsKey struct{}

// WithBranchTaps lets a retry reuse a tap on a stretch that stayed in
// place. Sampling the new wire by length alone would move every tap.
func WithBranchTaps(ctx context.Context, g *d2graph.Graph) context.Context {
	prev := make(map[*d2graph.Edge]geo.Route)
	for _, e := range g.Edges {
		if e.IsBranch() {
			prev[e] = e.Route
		}
	}
	return context.WithValue(ctx, branchTapsKey{}, prev)
}

func (p *plan) routeBranches(ctx context.Context, g *d2graph.Graph) error {
	if len(p.branches) == 0 {
		return nil
	}
	var board branchBoard
	ranked := p.ranked
	taps, _ := ctx.Value(branchTapsKey{}).(map[*d2graph.Edge]geo.Route)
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
		var start, end float64
		if p.junctions {
			start, _ = c.SrcArrow.InkDimensions(c.StrokeWidth)
			end, _ = c.DstArrow.InkDimensions(c.StrokeWidth)
		} else {
			start, _ = c.SrcArrow.Dimensions(c.StrokeWidth)
			end, _ = c.DstArrow.Dimensions(c.StrokeWidth)
		}
		hosts[e] = &branchWire{path: path, start: start, end: end, stroke: c.StrokeWidth}
		line := make([]*geo.Point, len(path.Points))
		for i := range path.Points {
			line[i] = &path.Points[i]
		}
		board.lines = append(board.lines, line)
		board.reserveLabels(&c)
	}
	if ranked && len(p.branches) == 1 && len(g.Root.ChildrenArray) == 2 {
		p.alignGridTap(g, p.branches[0], hosts)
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
		if p.junctions {
			runs := MarkerRuns(e)
			ends[i][0].run, ends[i][1].run = runs[0], runs[1]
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
	for e, host := range hosts {
		host.assignSlots(p.junctions, ranked && len(e.Route) <= 3)
	}
	for i, e := range p.branches {
		if err := ctx.Err(); err != nil {
			return err
		}
		a, b := &ends[i][0], &ends[i][1]
		if prev := taps[e]; len(prev) >= 2 {
			// A shorter host changes distances along it. Prefer the
			// original attachment if it still lies on the painted line,
			// clear of the ends. Keep the slot order on crowded hosts.
			for j, end := range [2]*branchEnd{a, b} {
				w := end.wire
				if w == nil || w.tight {
					continue
				}
				pt := prev[j*(len(prev)-1)]
				d := w.project(*pt)
				q := w.path.PointAt(d)
				if d > w.start+10 && d < w.path.Length()-w.end-10 && math.Hypot(pt.X-q.X, pt.Y-q.Y) <= JunctionGap(end.arrow, w.stroke)+.001 {
					end.preferred = d
				}
			}
		}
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
		from, to := board.chooseBranchPair(g, left, right, [2]float64{a.run, b.run}, ranked && guide == nil)
		// Projection on the rendered path can round a straight run to
		// two coordinates a few ulps apart. Don't add two bends for that,
		// or a turn from one to the other.
		if lateral(from.side) && lateral(to.side) && math.Abs(from.point.Y-to.point.Y) < .01 {
			from.point.Y = to.point.Y
		} else if !lateral(from.side) && !lateral(to.side) && math.Abs(from.point.X-to.point.X) < .01 {
			from.point.X = to.point.X
		} else if guide == nil && from.side == opposite(to.side) && !b.wire.slide(&to, from.point) {
			a.wire.slide(&from, to.point)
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
			// The estimate of a side ignores the wires in the way. If the
			// route has to turn back, try the other sides of the hosts.
			for flip := range 4 {
				from, to := from, to
				if flip&1 != 0 && !board.flip(&from, a) || flip&2 != 0 && !board.flip(&to, b) {
					continue
				}
				var route []*geo.Point
				if ranked {
					route = branchElbow(&from, &to, boxes, board.lines, a.run, b.run)
				}
				if route == nil {
					route = routeWithMarkers(&from.point, &to.point, from.side, to.side, boxes, nil, board.lines, nil, nil, [2]float64{a.run, b.run})
				}
				direct := !doublesBack(route)
				if direct || flip == 0 {
					e.Route = route
				}
				if direct {
					break
				}
			}
		}
		if p.junctions && len(e.Route) >= 5 && e.StrokeWidth() <= shapeGap/2 {
			tracks := branchBoard{boxes: boxes, lines: board.lines}
			e.Route = tracks.shortenBranch(e.Route, a.run, b.run)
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
	// Wait for all branches before moving any tap. A shorter first
	// branch must not displace a neighboring one onto a longer route.
	if p.junctions && p.guide == nil {
		for i, e := range p.branches {
			if err := ctx.Err(); err != nil {
				return err
			}
			if e.SrcEdge != nil && e.DstEdge != nil || len(e.Route) > 32 ||
				e.HasIcon() || e.SrcArrowhead != nil || e.DstArrowhead != nil || e.StrokeWidth() > shapeGap/2 {
				continue
			}
			// Exclude this branch from its own clearance check.
			k := len(board.lines) - len(p.branches) + i
			board.lines[k] = nil
			if e.SrcEdge != nil {
				slices.Reverse(e.Route)
				e.Route = board.trimToHost(e.Route, &ends[i][0], &ends[i][1], &e.SrcEdgePosition)
				slices.Reverse(e.Route)
			} else {
				e.Route = board.trimToHost(e.Route, &ends[i][1], &ends[i][0], &e.DstEdgePosition)
			}
			board.lines[k] = e.Route
		}
	}
	return (&plan{wires: p.branches, junctions: p.junctions}).placeWireLabels(ctx, g)
}

// Prefer equal intervals. On a short straight run, distribute all the
// taps together in the space left between the two painted markers.
func (host *branchWire) assignSlots(markers, ranked bool) {
	xsort.StableFunc(host.ends, func(a, b *branchEnd) int { return cmp.Compare(a.preferred, b.preferred) })
	n := len(host.ends)
	length := host.path.Length()
	lo, hi := host.start+10, length-host.end-10
	host.tight = markers && n > 1 && len(host.path.Points) == 2 && hi-lo < branchSpacing*float64(n-1)
	if host.tight {
		// A tight run shares the remaining space between markers.
		// Honor the actual stroke inset before reducing separation.
		if hi-lo < 14*float64(n-1) {
			offset := func(width float64) float64 {
				if width == 0 {
					return max(1, 6-host.stroke/2)
				}
				return width + 6 - 1.5*host.stroke
			}
			lo, hi = offset(host.start), length-offset(host.end)
		}
		host.tight = lo > 0 && hi < length && hi > lo
	}
	// Two peers with the same projection have no preferred order.
	// Leave the choice of side to the router in that case.
	ordered := markers && n >= 3 && len(host.path.Points) == 2 && hi-lo >= branchSpacing*float64(n-1)
	for i := 1; i < n && ordered; i++ {
		ordered = host.ends[i].preferred > host.ends[i-1].preferred
	}
	// Two peers opposite the same point must not collapse onto a
	// single tap. Let each choose a site in its own half of the host.
	paired := ranked && n == 2 && host.ends[0].preferred == host.ends[1].preferred && hi-lo >= branchSpacing
	for i, end := range host.ends {
		end.preferred = length * (float64(i) + .5) / float64(n)
		if host.tight {
			end.preferred = lo + (hi-lo)*float64(i)/float64(n-1)
		} else if paired {
			if i == 0 {
				end.low, end.high = lo, (lo+hi-branchSpacing)/2
			} else {
				end.low, end.high = (lo+hi+branchSpacing)/2, hi
			}
		} else if ordered {
			// Don't consume the last available slot for a later tap.
			end.low, end.high = lo+branchSpacing*float64(i), hi-branchSpacing*float64(n-1-i)
		}
	}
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

// The nearest point may be a bend or an endpoint. Also try the
// nearest intersection along a cardinal normal, even on straight
// runs farther away that project didn't pick.
// Return a distance on the painted path so the junction moves with it.
func (w *branchWire) alignedProjection(point geo.Point) float64 {
	best, distance := 0., math.Inf(1)
	for i, b := range w.path.Points[1:] {
		a := w.path.Points[i]
		dx, dy := b.X-a.X, b.Y-a.Y
		if dx == 0 && dy == 0 {
			continue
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

// slide moves a tap that is almost level with the opposite end along a
// straight run of its host, which saves the route two bends.
func (w *branchWire) slide(site *branchSite, level geo.Point) bool {
	if lateral(site.side) {
		level.X = site.point.X
	} else {
		level.Y = site.point.Y
	}
	dx, dy := level.X-site.point.X, level.Y-site.point.Y
	if w == nil || math.Abs(dx+dy) >= 8 {
		return false
	}
	length := w.path.Length()
	at := site.fraction * length
	tap := w.path.PointAt(at)
	for _, d := range [2]float64{at - dx - dy, at + dx + dy} {
		p := w.path.PointAt(d)
		if d >= w.start+10 && d <= length-w.end-10 && math.Abs(p.X-tap.X-dx)+math.Abs(p.Y-tap.Y-dy) < .01 {
			site.point, site.fraction = level, d/length
			return true
		}
	}
	return false
}

type branchSite struct {
	point          geo.Point
	side           string
	fraction, cost float64
}

func alignedTap(point geo.Point, side string, center geo.Point) bool {
	if lateral(side) {
		return math.Abs(point.Y-center.Y) < .001
	}
	return math.Abs(point.X-center.X) < .001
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
	// For a bridge, either host can provide the aligned tap.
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
				if p.junctions {
					start := branchOffset(*pt, side, .001)
					site.cost += board.obstructions(start, branchOffset(*pt, side, max(16, end.run+2)), 0)
				}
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
		if w.tight {
			// Outweigh the proximity penalty for neighboring taps. A
			// blocked face still costs more than moving the attachment.
			cost += 2000 * math.Abs(d-end.preferred)
		} else {
			cost += 100 * max(0, w.start+10-d, w.end+10-(length-d))
		}
		if end.high > 0 {
			cost += 16 * max(0, end.low-d, d-end.high)
		}
		cost += board.proximity(w, &pt)
		gap := JunctionGap(end.arrow, w.stroke)
		for _, side := range faces {
			point := branchOffset(pt, side, gap)
			lead := branchOffset(point, side, max(20, end.run))
			// A short straight branch can end on its peer before the
			// preferred lead has run out. Still reserve the entire marker.
			padded := branchOffset(lead, side, 2)
			if peer.wire == nil && (peer.node.Contains(&lead) ||
				p.junctions && peer.node.Contains(&padded) && alignedTap(point, side, peer.center())) {
				lead = branchOffset(point, side, end.run)
			}
			c := cost
			c += board.obstructions(pt, lead, 2)
			choices = append(choices, branchSite{point: point, side: side, fraction: d / length, cost: c})
		}
	}
	return choices
}

// A branch from a ranked host to the next stage often has one
// possible elbow. If both legs are clear and long enough to fit the
// markers, it already minimizes length, turns and crossings. Avoid
// constructing the visibility grid just to rediscover this route.
func branchElbow(from, to *branchSite, boxes []*geo.Box, lines [][]*geo.Point, head, tail float64) []*geo.Point {
	a, b := routeDirection(from.side), routeDirection(to.side)^1
	if a/2 == b/2 {
		return nil
	}
	start, end := &from.point, &to.point
	bend := geo.NewPoint(end.X, start.Y)
	if a >= 2 {
		bend.X, bend.Y = start.X, end.Y
	}
	// Use the grid router's port and marker penalties and the same
	// small inset as a guided tap to exclude the host contact.
	if math.Abs(start.X-bend.X)+math.Abs(start.Y-bend.Y) < max(16, head) ||
		math.Abs(end.X-bend.X)+math.Abs(end.Y-bend.Y) < max(16, tail) ||
		straightRoute(start, bend, a, a, .001, boxes, nil, lines) == nil ||
		straightRoute(bend, end, b, b, .001, boxes, nil, lines) == nil {
		return nil
	}
	return []*geo.Point{start, bend, end}
}

// A* prefers a full lane of clearance beside every shape. In a narrow
// gutter that preference can outweigh the cost of going around a whole
// panel. Keep a shorter elbow if the added track is clear of obstacles,
// the rest of the route and every other wire, including the host.
func (board *branchBoard) shortenBranch(route geo.Route, head, tail float64) geo.Route {
	for {
		best, _ := gridspacing.ShorterTurn(route, gridspacing.Simplify, func(trial geo.Route, i, j int) (bool, error) {
			a, b, c := route[i], route[j], trial[i+1]
			if c == b || !board.branchLegClear(a, route[i+1], c, i == 0, head) || !board.branchLegClear(b, route[j-1], c, j == len(route)-1, tail) {
				return false, nil
			}
			for k, p := range route[1:] {
				if i <= k && k < j {
					continue
				}
				other := geo.Segment{Start: route[k], End: p}
				if k != i-1 && other.Intersects(geo.Segment{Start: a, End: c}) || k != j && other.Intersects(geo.Segment{Start: b, End: c}) {
					return false, nil
				}
			}
			return true, nil
		})
		if best == nil {
			return route
		}
		route = best
	}
}

// The retained part of an old leg may already cross a wire. Check only
// the extension, keeping the direction and marker depth at both ends.
func (board *branchBoard) branchLegClear(a, old, c *geo.Point, terminal bool, run float64) bool {
	dx, dy := c.X-a.X, c.Y-a.Y
	length := math.Abs(dx) + math.Abs(dy)
	if length < shapeGap/2 || terminal && length < run {
		return false
	}
	if dx*(old.X-a.X)+dy*(old.Y-a.Y) > 0 {
		if length <= math.Abs(old.X-a.X)+math.Abs(old.Y-a.Y) {
			return true
		}
		a = old
	} else if terminal {
		return false
	}
	if board.obstructions(*a, *c, shapeGap/2) != 0 {
		return false
	}
	if dx == 0 {
		return clearTrack(a.Y, c.Y, a.X, true, nil, nil, board.lines)
	}
	return clearTrack(a.X, c.X, a.Y, false, nil, nil, board.lines)
}

// flip moves a tap to the other side of its host if there is room.
func (board *branchBoard) flip(site *branchSite, end *branchEnd) bool {
	if end.wire == nil {
		return false
	}
	site.side = opposite(site.side)
	site.point = branchOffset(site.point, site.side, 2*JunctionGap(end.arrow, end.wire.stroke))
	return board.obstructions(site.point, branchOffset(site.point, site.side, max(20, end.run)), 2) == 0
}

// doublesBack reports whether a route turns by 180 degrees in a narrow hook.
func doublesBack(route []*geo.Point) bool {
	for i := 3; i < len(route); i++ {
		a, b, c, d := route[i-3], route[i-2], route[i-1], route[i]
		if math.Abs(c.X-b.X)+math.Abs(c.Y-b.Y) < 2*wireGap+8 && (b.X-a.X)*(d.X-c.X)+(b.Y-a.Y)*(d.Y-c.Y) < 0 {
			return true
		}
	}
	return false
}

// A face needs a clear initial run for the entire marker before a turn.
func (board *branchBoard) obstructions(a, b geo.Point, pad float64) float64 {
	cost := 0.
	for _, box := range board.boxes {
		if min(a.X, b.X) < box.TopLeft.X+box.Width+pad && max(a.X, b.X) > box.TopLeft.X-pad &&
			min(a.Y, b.Y) < box.TopLeft.Y+box.Height+pad && max(a.Y, b.Y) > box.TopLeft.Y-pad {
			cost += 1e5
		}
	}
	return cost
}

// Share the four side offsets across site scoring and routing.
//
//go:noinline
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
		cost += max(0, branchSpacing-math.Hypot(pt.X-other.X, pt.Y-other.Y)) * 500
	}
	// A mark at an ordinary crossing or on a run shared by several wires
	// would imply a join with all of them.
	for _, line := range b.lines {
		if len(line) == 0 || w != nil && line[0] == &w.path.Points[0] {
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

// detour estimates what obstacles add to the straight run from a to b. One
// that blocks two aligned, opposing faces needs four bends to get off
// the line, go around it and return to the original line of travel.
// Prefer a clear path over one that needs a slight kink beside a wall.
func (board *branchBoard) detour(g *d2graph.Graph, a, b branchSite) float64 {
	from, to, boxes := a.point, b.point, board.boxes
	if lateral(a.side) {
		from.Y = to.Y
	} else {
		from.X = to.X
	}
	for _, o := range g.Objects {
		if o.IsContainer() && !o.Contains(&from) && !o.Contains(&to) {
			boxes = append(boxes, o.Box)
		}
	}
	if straightRoute(&from, &to, routeDirection(a.side), routeDirection(b.side)^1, 0, boxes, nil, nil) != nil {
		return 0
	}
	if (&branchBoard{boxes: boxes}).obstructions(from, to, 0) > 0 {
		return 4 * bendCost
	}
	return .01
}

// Choose both ends together so parallel hosts can connect in a single
// perpendicular run. Estimate bends before invoking the obstacle router.
func (board *branchBoard) chooseBranchPair(g *d2graph.Graph, left, right []branchSite, runs [2]float64, ranked bool) (from, to branchSite) {
	best := math.Inf(1)
	for _, a := range left {
		for _, b := range right {
			dx, dy := b.point.X-a.point.X, b.point.Y-a.point.Y
			bends := 0.
			if lateral(a.side) != lateral(b.side) {
				bends = bendCost
			} else if lateral(a.side) && math.Abs(dy) > .001 || !lateral(a.side) && math.Abs(dx) > .001 {
				bends = 2 * bendCost
			}
			cost := a.cost + b.cost + math.Abs(dx) + math.Abs(dy) + bends
			// A face closer than the marker depth forces an immediate
			// detour, even with no obstacles between the two endpoints.
			for i, end := range [2]branchSite{a, b} {
				step := branchOffset(geo.Point{}, end.side, 1)
				forward := step.X*dx + step.Y*dy
				minimum := max(16, runs[i])
				// A straight tap needs room for the two markers, with no
				// lead for a turn. MarkerRuns includes two pixels at
				// each end. Keep one pixel between the painted markers
				// and the full lead for either marker on its own.
				if span := runs[0] + runs[1]; bends == 0 && span > 0 {
					minimum = max(runs[0], runs[1], span-3)
				}
				if forward < minimum {
					cost += 150 + max(0, -forward)
				}
				dx, dy = -dx, -dy
			}
			// Every straight run between the two preferred taps costs the same.
			// The last bit of a float must not choose among them. Look for
			// obstacles only where they can change the choice.
			if bends == 0 && cost < best-1e-6 {
				cost += board.detour(g, a, b)
			} else if ranked && bends == bendCost && cost < best-1e-6 && branchElbow(&a, &b, board.boxes, board.lines, runs[0], runs[1]) == nil {
				cost += 2 * bendCost
			}
			if cost < best-1e-6 {
				best = cost
				from, to = a, b
			}
		}
	}
	return from, to
}

// If a branch crosses its own host, end it at the first usable contact.
// Only discard track. The new tap must be on the painted straight run,
// clear of bends, arrowheads, other wires and labels.
func (board *branchBoard) trimToHost(route geo.Route, end, peer *branchEnd, fraction *float64) geo.Route {
	w := end.wire
	if w == nil || w.tight || len(route) < 2 {
		return route
	}
	length := w.path.Length()
	gap := JunctionGap(end.arrow, w.stroke)
	for i, b := range route[1:] {
		a := route[i]
		need := max(wireGap, end.run) + gap
		if i == 0 {
			need += peer.run
		}
		best := math.Inf(1)
		for j, q := range w.path.Points[1:] {
			p := w.path.Points[j]
			var c geo.Point
			switch {
			case a.Y == b.Y && p.X == q.X && (a.X-p.X)*(b.X-p.X) < 0 && (p.Y-a.Y)*(q.Y-a.Y) < 0:
				c.X, c.Y = p.X, a.Y
			case a.X == b.X && p.Y == q.Y && (a.Y-p.Y)*(b.Y-p.Y) < 0 && (p.X-a.X)*(q.X-a.X) < 0:
				c.X, c.Y = a.X, p.Y
			default:
				continue
			}
			run := math.Hypot(c.X-a.X, c.Y-a.Y)
			d := w.path.Distances[j] + math.Hypot(c.X-p.X, c.Y-p.Y)
			if run < need || run >= best || math.Hypot(c.X-b.X, c.Y-b.Y) < 1 ||
				d < max(w.start, w.path.Distances[j])+10 || d > min(length-w.end, w.path.Distances[j+1])-10 ||
				board.obstructions(c, c, 10) != 0 || board.proximity(w, &c) != 0 {
				continue
			}
			best, *fraction = run, d/length
			c.X += (a.X - c.X) * gap / run
			c.Y += (a.Y - c.Y) * gap / run
			route[i+1] = &c
		}
		if best < math.Inf(1) {
			board.used = append(board.used, w.path.PointAt(*fraction*length))
			return route[:i+2]
		}
	}
	return route
}
