package d2ports

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func boundary(b *geo.Box, side string) *geo.Point {
	c := b.Center()
	switch side {
	case "right":
		c.X += b.Width / 2
	case "left":
		c.X -= b.Width / 2
	case "bottom":
		c.Y += b.Height / 2
	case "top":
		c.Y -= b.Height / 2
	}
	return c
}

func (p *plan) face(o, peer *d2graph.Object) string {
	if pin := p.pins[o]; pin != nil {
		if peer != o && peer.IsDescendantOf(o.Parent) {
			return opposite(pin.side)
		}
		return pin.side
	}
	if peer != nil && peer != o && peer.IsDescendantOf(o) {
		// Container-to-descendant edge: pick the nearest interior wall to peer.
		pc := peer.Center()
		dTop := math.Abs(pc.Y - o.TopLeft.Y)
		dBot := math.Abs(o.TopLeft.Y + o.Height - pc.Y)
		dLeft := math.Abs(pc.X - o.TopLeft.X)
		dRight := math.Abs(o.TopLeft.X + o.Width - pc.X)
		bestSide, bestDist := "top", dTop
		if dRight < bestDist {
			bestSide, bestDist = "right", dRight
		}
		if dBot < bestDist {
			bestSide, bestDist = "bottom", dBot
		}
		if dLeft < bestDist {
			bestSide = "left"
		}
		return bestSide
	}
	if peer != nil && peer != o && o.IsDescendantOf(peer) {
		// Child end of a container-to-descendant edge faces the container's chosen wall.
		return p.face(peer, o)
	}
	a, b := o.Center(), peer.Center()
	dx, dy := b.X-a.X, b.Y-a.Y
	if pin := p.pins[peer]; pin != nil {
		// Prefer parallel normals when there is room for a dogleg.
		side := opposite(p.face(peer, o))
		if side == "left" && dx < -o.Width/2 || side == "right" && dx > o.Width/2 || side == "top" && dy < -o.Height/2 || side == "bottom" && dy > o.Height/2 {
			return side
		}
	}
	if math.Abs(dx)-o.Width/2 > math.Abs(dy)-o.Height/2 {
		if dx < 0 {
			return "left"
		}
		return "right"
	}
	if dy < 0 {
		return "top"
	}
	return "bottom"
}

func (p *plan) attachment(o, peer *d2graph.Object, side string, column *int) (*geo.Point, string) {
	if column == nil || o.SQLTable == nil {
		pt := boundary(o.Box, side)
		if peer != nil && peer != o && peer.IsDescendantOf(o) {
			// Align container-to-child attachment with the child along the chosen wall
			// and emit an inward departure normal so the route stays inside.
			pc := peer.Center()
			if lateral(side) {
				pad := min(16.0, o.Height/4)
				pt.Y = max(o.TopLeft.Y+pad, min(o.TopLeft.Y+o.Height-pad, pc.Y))
			} else {
				pad := min(16.0, o.Width/4)
				pt.X = max(o.TopLeft.X+pad, min(o.TopLeft.X+o.Width-pad, pc.X))
			}
			return pt, opposite(side)
		}
		_, along := axes(side)
		at, gap := along.get(pt), 0.0
		toward := at
		if peer != nil {
			toward = along.center(peer.Box)
			if peer.Port == nil {
				gap = wireGap
			}
		}
		at, _ = p.freeContact(o, side, at, toward, gap)
		along.set(pt, at)
		return pt, side
	}
	if !lateral(side) {
		side = "left"
		if peer.Center().X > o.Center().X {
			side = "right"
		}
	}
	pt := boundary(o.Box, side)
	pt.Y = sqlRowY(o, *column)
	return pt, side
}

// A port caption inside its owner cannot meet a connection leaving the
// owner's face. Reserve space only when the caption projects outside.
func (p *plan) outsidePortCaption(pin *pin) *geo.Box {
	if !p.ranked || !pin.node.HasLabel() {
		return nil
	}
	q := pin.node.GetLabelTopLeft()
	if q == nil {
		return nil
	}
	w, h := float64(pin.node.LabelDimensions.Width), float64(pin.node.LabelDimensions.Height)
	if pin.node.Parent.Contains(q) && pin.node.Parent.Contains(geo.NewPoint(q.X+w, q.Y+h)) {
		return nil
	}
	return geo.NewBox(q, w, h)
}

// freeContact returns the place on a face nearest to at which is off its
// ports and keeps a gap to the connections that the engine has routed. Of
// two that are as near it takes the one closer to toward. Without such a
// place it returns false and one that is only off the ports.
func (p *plan) freeContact(o *d2graph.Object, side string, at, toward, gap float64) (float64, bool) {
	normal, along := axes(side)
	lo := along.get(o.TopLeft) + 8
	hi := lo + along.size(o.Box) - 16
	places := []float64{at, lo, hi}
	if h := p.owners[o]; h != nil {
		for _, pin := range h.sides[side] {
			start := along.get(pin.node.TopLeft)
			a, b := start-10, start+along.size(pin.node.Box)+10
			if caption := p.outsidePortCaption(pin); caption != nil {
				a = min(a, along.get(caption.TopLeft)-8)
				b = max(b, along.get(caption.TopLeft)+along.size(caption)+8)
			}
			places = append(places, a, b)
		}
	}
	if gap > 0 {
		face := normal.get(boundary(o.Box, side))
		for _, e := range o.Graph.Edges {
			n := len(e.Route)
			if n < 2 || e.Src != o && e.Dst != o || e.Src.Port != nil || e.Dst.Port != nil || slices.Contains(p.wires, e) {
				continue
			}
			for i, pt := range [2]*geo.Point{e.Route[0], e.Route[n-1]} {
				if o == [2]*d2graph.Object{e.Src, e.Dst}[i] && math.Abs(normal.get(pt)-face) < 4 {
					places = append(places, along.get(pt)-gap, along.get(pt)+gap)
				}
			}
		}
	}
	best, distance := at, math.Inf(1)
	for _, v := range places {
		free := v >= lo && v <= hi
		for i := 3; i < len(places); i += 2 {
			free = free && (v <= places[i] || v >= places[i+1])
		}
		if d := math.Abs(v-at) + math.Abs(v-toward)/1000; free && d < distance {
			best, distance = v, d
		}
	}
	if math.IsInf(distance, 1) {
		if gap > 0 {
			best, _ = p.freeContact(o, side, at, toward, 0)
		}
		return best, false
	}
	return best, true
}

// slideContact moves an end of a routed connection off a port. If the route
// leaves the face at a right angle, give or take the pixel that an engine
// rounds off, its first turn moves along.
func (p *plan) slideContact(o *d2graph.Object, end, next, then *geo.Point) {
	side := p.socketSide(o, end, next)
	if side == "" {
		return
	}
	normal, along := axes(side)
	was := along.get(end)
	at, _ := p.freeContact(o, side, was, along.get(then), wireGap)
	along.set(end, at)
	if math.Abs(along.get(next)-was) <= 1 {
		along.set(next, at)
	}
	// Trace a diamond straight from outside, whatever the route does next.
	outside := *end
	normal.set(&outside, 2*normal.get(boundary(o.Box, side))-normal.center(o.Box))
	traceEndpoint(o, end, &outside)
}

// shapesCrossed counts the runs of a route that go through a shape.
func shapesCrossed(g *d2graph.Graph, e *d2graph.Edge) int {
	count, last := 0, len(e.Route)-1
	for _, o := range g.Objects {
		if o.Port != nil || o.IsContainer() || e.IsCurve {
			continue
		}
		for i := 1; i <= last; i++ {
			if (i > 1 || o != e.Src) && (i < last || o != e.Dst) && o.Intersects(geo.Segment{Start: e.Route[i-1], End: e.Route[i]}, -3) {
				count++
			}
		}
	}
	return count
}

// Match the renderer's header row and one row per SQL column.
func sqlRowY(o *d2graph.Object, column int) float64 {
	return o.TopLeft.Y + o.Height*(float64(column)+1.5)/float64(1+len(o.SQLTable.Columns))
}

// The wires that attach to one face of a shape, in the order of their peers.
type faceGroup struct {
	obj    *d2graph.Object
	side   string
	edges  []*d2graph.Edge
	pitch  float64 // Between two contacts. Can be less than wireGap.
	labelW float64 // The widest label of a group with such a pitch.
}

// offset is the distance of a contact from the middle of the face.
func (fg *faceGroup) offset(e *d2graph.Edge) float64 {
	return (float64(slices.Index(fg.edges, e)) - float64(len(fg.edges)-1)/2) * fg.pitch
}

// spread moves the contact of a wire from the middle of the face.
func (fg *faceGroup) spread(pt *geo.Point, e *d2graph.Edge) {
	if off := fg.offset(e); off != 0 {
		_, along := axes(fg.side)
		lo, size := along.get(fg.obj.TopLeft), along.size(fg.obj.Box)
		pad := min(8.0, size/4)
		along.set(pt, max(lo+pad, min(lo+size-pad, along.get(pt)+off)))
	}
}

// hasRoom reports whether a wire can leave its place among the contacts of a
// face for another one.
func (fg *faceGroup) hasRoom(at float64, e *d2graph.Edge) bool {
	_, along := axes(fg.side)
	return !slices.ContainsFunc(fg.edges, func(other *d2graph.Edge) bool {
		return other != e && math.Abs(along.center(fg.obj.Box)+fg.offset(other)-at) < min(fg.pitch, wireGap)
	})
}

// gap lets the wires of a crowded face stay as close to each other as their
// contacts are. Charging them for that would only make them bend and cross
// each other to get apart.
func (fg *faceGroup) gap(e, other *d2graph.Edge) float64 {
	if fg.pitch >= wireGap || !slices.Contains(fg.edges, other) {
		return wireGap
	}
	// Allow for rounding.
	return max(1, min(wireGap, math.Abs(fg.offset(e)-fg.offset(other))-.5))
}

// turn returns a point for the wires of a crowded face to turn at if the
// middle would leave too little room for their labels next to the ports.
// The outer wires turn closer to the shape, clear of the inner ones.
func (fg *faceGroup) turn(near, far *geo.Point, side string, e *d2graph.Edge) *geo.Point {
	half := float64(len(fg.edges)-1) / 2 * fg.pitch
	if fg.labelW == 0 || !lateral(side) || math.Abs(far.X-near.X)/2 > half+fg.labelW+20 {
		return nil
	}
	lead := half + 20
	if far.Y < near.Y {
		lead += fg.offset(e)
	} else {
		lead -= fg.offset(e)
	}
	if side == "left" {
		lead = -lead
	}
	return geo.NewPoint(near.X+lead, (near.Y+far.Y)/2)
}

func (p *plan) routeEdges(ctx context.Context, g *d2graph.Graph, cycles bool) error {
	if p.refine {
		for _, h := range p.owners {
			p.planLanes(h.sides["right"], g.Objects)
			p.planLanes(h.sides["bottom"], g.Objects)
		}
	}
	// The layout engine has already routed the ordinary connections.
	// Include those tracks alongside the port connections as they are laid.
	routed := make([]*d2graph.Edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		if len(e.Route) >= 2 {
			routed = append(routed, e)
		}
	}
	var fixedLabels []*geo.Box
	if cycles && len(p.wires) > 0 {
		fixedLabels = routedLabels(routed, false)
	}
	// A square straddles its owner. Price the whole marker, including
	// the half inside the box when routing between its children.
	var sockets []*geo.Box
	for _, o := range g.Objects {
		if o.Port != nil && o.Port.Marker == "square" {
			sockets = append(sockets, o.Box)
		}
	}
	// Precompute parallel/bidirectional port pairs and non-port fan-out groups
	// so multi-edges and fan-outs split onto distinct lanes instead of overlapping.
	canonPair := func(a, b *d2graph.Object) [2]*d2graph.Object {
		if a.AbsID() > b.AbsID() {
			return [2]*d2graph.Object{b, a}
		}
		return [2]*d2graph.Object{a, b}
	}
	pairCount := map[[2]*d2graph.Object]int{}
	var fanouts []*faceGroup
	addFanout := func(obj, peer *d2graph.Object, col *int, side string, e *d2graph.Edge) {
		if obj.Port != nil || col != nil || peer.IsDescendantOf(obj) || obj.IsDescendantOf(peer) {
			return
		}
		if h := p.owners[obj]; h != nil && len(h.sides[side]) > 0 {
			return
		}
		for _, fg := range fanouts {
			if fg.obj == obj && fg.side == side {
				fg.edges = append(fg.edges, e)
				return
			}
		}
		fanouts = append(fanouts, &faceGroup{obj: obj, side: side, edges: []*d2graph.Edge{e}})
	}
	for _, e := range p.wires {
		pairCount[canonPair(e.Src, e.Dst)]++
		addFanout(e.Src, e.Dst, e.SrcTableColumnIndex, p.face(e.Src, e.Dst), e)
		addFanout(e.Dst, e.Src, e.DstTableColumnIndex, p.face(e.Dst, e.Src), e)
	}
	for _, fg := range fanouts {
		if len(fg.edges) <= 1 {
			continue
		}
		xsort.StableFunc(fg.edges, func(a, b *d2graph.Edge) int {
			pa, pb := a.Dst, b.Dst
			if a.Src != fg.obj {
				pa = a.Src
			}
			if b.Src != fg.obj {
				pb = b.Src
			}
			ca, cb := pa.Center(), pb.Center()
			if lateral(fg.side) {
				return cmp.Compare(ca.Y, cb.Y)
			}
			return cmp.Compare(ca.X, cb.X)
		})
		_, along := axes(fg.side)
		span := along.size(fg.obj.Box)
		count := len(fg.edges)
		if cycles && count > 2 {
			// N contacts need N-1 intervals across the usable face.
			count--
		}
		// Many contacts on a narrow face have to share its usable
		// part. Beyond it they would end up on the same pixel.
		fg.pitch = min(18.0, max(10.0, (span-16)/float64(count)), (span-2*min(8.0, span/4))/float64(len(fg.edges)-1))
		if fg.pitch < wireGap {
			for _, e := range fg.edges {
				fg.labelW = max(fg.labelW, float64(e.LabelDimensions.Width))
			}
		}
	}
	fanOf := func(o *d2graph.Object, side string, e *d2graph.Edge) *faceGroup {
		for _, fg := range fanouts {
			if fg.obj == o && fg.side == side && slices.Contains(fg.edges, e) {
				return fg
			}
		}
		return new(faceGroup)
	}
	sameWireStyle := func(a, b *d2graph.Edge) bool {
		val := func(s *d2graph.Scalar) string {
			if s == nil {
				return ""
			}
			return s.Value
		}
		return val(a.Style.Stroke) == val(b.Style.Stroke) &&
			val(a.Style.StrokeDash) == val(b.Style.StrokeDash) &&
			val(a.Style.StrokeWidth) == val(b.Style.StrokeWidth)
	}
	pairSeen := map[[2]*d2graph.Object]int{}
	for i, e := range p.wires {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Give the next parallel wire room to clear this wire's text.
		// Choose all final label positions together after routing.
		if cycles && i > 0 {
			prev := p.wires[i-1]
			if prev.Label.Value != "" {
				if b := p.placeWireLabel(prev, fixedLabels, nil, nil); b != nil {
					box := paintedCaption(prev, b.TopLeft)
					fixedLabels = append(fixedLabels, &box)
				}
			}
		}
		obstacles := slices.Clone(fixedLabels)
		addName := func(o *d2graph.Object, inset float64) {
			if !o.HasLabel() {
				return
			}
			if pt := o.GetLabelTopLeft(); pt != nil {
				pt.X, pt.Y = pt.X+inset, pt.Y+inset
				obstacles = append(obstacles, geo.NewBox(pt, max(1, float64(o.LabelDimensions.Width)-2*inset), max(1, float64(o.LabelDimensions.Height)-2*inset)))
			}
		}
		// A boundary port can be approached from either side. Its
		// owner is an obstacle only for wires coming from outside.
		runsInside := func(o *d2graph.Object) bool {
			inside := func(end *d2graph.Object) bool {
				return o != end && (end.Port == nil || end.Parent != o) && end.IsDescendantOf(o)
			}
			return inside(e.Src) || inside(e.Dst) || o == e.Src.Parent && o == e.Dst.Parent && e.Src != e.Dst
		}
		for _, o := range g.Objects {
			if o.Port != nil {
				// A tab straddles its owner's border. The exposed half can
				// extend well past the clearance around the owner itself.
				if o.Port.Marker == "tab" {
					obstacles = append(obstacles, o.Box)
				} else if runsInside(o.Parent) {
					// The wire of the port itself passes closer to its name
					// than the clearance around an obstacle.
					addName(o, shapeGap-label.PADDING-o.Width/2)
				}
				continue
			}
			if runsInside(o) {
				addName(o, 0)
				continue
			}
			obstacles = append(obstacles, o.Box)
			// A person or an image has its name next to it.
			if o != ownerOf(e.Src) && o != ownerOf(e.Dst) && o.LabelPosition != nil && label.FromString(*o.LabelPosition).IsOutside() {
				addName(o, 0)
			}
		}
		from, to := p.face(e.Src, e.Dst), p.face(e.Dst, e.Src)
		start, from := p.attachment(e.Src, e.Dst, from, e.SrcTableColumnIndex)
		end, to := p.attachment(e.Dst, e.Src, to, e.DstTableColumnIndex)
		srcFan, dstFan := fanOf(e.Src, from, e), fanOf(e.Dst, to, e)
		var existing [][]*geo.Point
		var gaps []float64
		for _, other := range routed {
			samePair := (e.Src == other.Src && e.Dst == other.Dst) || (e.Src == other.Dst && e.Dst == other.Src)
			if !samePair {
				sharedPort := (e.Src == other.Src && e.Src.Port != nil) ||
					(e.Dst == other.Dst && e.Dst.Port != nil) ||
					(e.Src == other.Dst && e.Src.Port != nil) ||
					(e.Dst == other.Src && e.Dst.Port != nil)
				if sharedPort && sameWireStyle(e, other) {
					continue
				}
			}
			existing = append(existing, p.track(other))
			gaps = append(gaps, min(srcFan.gap(e, other), dstFan.gap(e, other)))
		}
		srcFan.spread(start, e)
		dstFan.spread(end, e)
		if cycles {
			a, b := e.Arrowheads()
			if e.SrcTableColumnIndex == nil {
				from = p.clearCycleContact(e.Src, e.Dst, start, from, a, e.StrokeWidth(), routed)
			}
			if e.DstTableColumnIndex == nil {
				to = p.clearCycleContact(e.Dst, e.Src, end, to, b, e.StrokeWidth(), routed)
			}
		}
		// Exported markers use integer coordinates. Absorb their rounding
		// at a free endpoint rather than drawing a subpixel dogleg.
		if from == opposite(to) && e.SrcTableColumnIndex == nil && e.DstTableColumnIndex == nil {
			fixed, free := start, end
			// The two ends of a cycle entry can also be off by half a
			// pixel when an odd-width node faces an even-width caller.
			freePair := cycles && e.Src.Port == nil && e.Dst.Port == nil
			if e.Dst.Port != nil || freePair && e.Dst.Parent.IsCycle() {
				fixed, free = end, start
			}
			if freePair || (e.Src.Port == nil) != (e.Dst.Port == nil) {
				if lateral(from) && math.Abs(fixed.Y-free.Y) <= 1 {
					free.Y = fixed.Y
				}
				if !lateral(from) && math.Abs(fixed.X-free.X) <= 1 {
					free.X = fixed.X
				}
			}
		}
		// An end that makes way for a port takes the other end along. A line
		// that stays straight can come a little closer to the others. Between
		// a box and a shape inside, from and to are not the sides of the box.
		inner := e.Src.IsDescendantOf(e.Dst) || e.Dst.IsDescendantOf(e.Src)
		ring := e.Src.Parent.IsCycle() || e.Dst.Parent.IsCycle()
		if !ring && !inner && from == opposite(to) && e.Src.Port == nil && e.Dst.Port == nil && e.SrcTableColumnIndex == nil && e.DstTableColumnIndex == nil {
			_, along := axes(from)
			o, face, at := [2]*d2graph.Object{e.Src, e.Dst}, [2]string{from, to}, along.get(start)
			if p.owners[e.Src] != nil {
				o, face, at = [2]*d2graph.Object{e.Dst, e.Src}, [2]string{to, from}, along.get(end)
			}
			for _, gap := range [2]float64{wireGap, 8} {
				at, ok := p.freeContact(o[1], face[1], at, at, gap)
				if v, free := p.freeContact(o[0], face[0], at, at, gap); ok && free && v == at && srcFan.hasRoom(at, e) && dstFan.hasRoom(at, e) {
					along.set(start, at)
					along.set(end, at)
					break
				}
			}
		}
		// Spread parallel/bidirectional wires between the same pair of ports onto
		// clean parallel channels instead of stacking them on the same pixel line.
		pk := canonPair(e.Src, e.Dst)
		pCount := pairCount[pk]
		pIdx := pairSeen[pk]
		pairSeen[pk] = pIdx + 1
		if pCount > 1 && from == opposite(to) && ((lateral(from) && math.Abs(start.Y-end.Y) <= 1) || (!lateral(from) && math.Abs(start.X-end.X) <= 1)) {
			if cand := parallelLaneRoute(start, end, from, pIdx, pCount); cand != nil && parallelLaneClear(cand, obstacles, sockets, existing) {
				e.Route = cand
				traceEndpoint(e.Src, e.Route[0], e.Route[1])
				n := len(e.Route)
				traceEndpoint(e.Dst, e.Route[n-1], e.Route[n-2])
				e.IsCurve = false
				routed = append(routed, e)
				continue
			}
		}
		e.Route = nil
		if p.refine && from == opposite(to) && pCount == 1 {
			e.Route = p.directWire(e, from, start, end, obstacles, sockets, existing)
			if e.Route == nil {
				e.Route = p.bentWire(e, from, start, end, obstacles, sockets, existing)
			}
		}
		if e.Route == nil {
			var markers [2]float64
			if p.junctions {
				markers = MarkerRuns(e)
			}
			turn := srcFan.turn(start, end, from, e)
			if turn == nil {
				turn = dstFan.turn(end, start, to, e)
			}
			e.Route = routeWithMarkers(start, end, from, to, obstacles, sockets, existing, gaps, turn, markers)
		}
		// The visibility grid works on bounding boxes. Extend the final
		// run to the actual outline of e.g. a hexagon or parallelogram.
		traceEndpoint(e.Src, e.Route[0], e.Route[1])
		n := len(e.Route)
		traceEndpoint(e.Dst, e.Route[n-1], e.Route[n-2])
		e.IsCurve = false
		routed = append(routed, e)
	}
	if cycles {
		// Recheck the painted backdrops after all wires have been routed.
		p.refine = true
	}
	if err := p.placeWireLabels(ctx, g); err != nil {
		return err
	}
	p.clearPortNames(g)
	return nil
}

// socketSide returns the side of the port that an ordinary contact of a shape
// covers, if any.
func (p *plan) socketSide(o *d2graph.Object, pt, next *geo.Point) string {
	if h := p.owners[o]; h != nil {
		for _, side := range sides {
			for _, pin := range h.sides[side] {
				b := pin.node.Box
				if math.Abs(pt.X-xAxis.center(b)) < b.Width/2+4 && math.Abs(pt.Y-yAxis.center(b)) < b.Height/2+4 {
					return side
				}
				if area := p.outsidePortCaption(pin); area != nil && !pt.Equals(next) && lateral(side) == (pt.Y == next.Y) &&
					area.Intersects(geo.Segment{Start: pt, End: next}, 2) {
					return side
				}
			}
		}
	}
	return ""
}

// Preserve the coordinate along the face. TraceToShapeBorder rounds both
// coordinates, which could otherwise turn a straight run into a diagonal.
func traceEndpoint(o *d2graph.Object, end, prev *geo.Point) {
	if o.Port != nil || end.Equals(prev) {
		return
	}
	if end.X == prev.X {
		end.Y = shape.TraceToShapeBorder(o.ToShape(), end.Copy(), prev).Y
	} else {
		end.X = shape.TraceToShapeBorder(o.ToShape(), end.Copy(), prev).X
	}
}

func parallelLaneRoute(start, end *geo.Point, from string, idx, count int) []*geo.Point {
	laneIdx := float64(idx) - float64(count-1)/2
	const laneGap = 28.0
	if lateral(from) {
		dx := end.X - start.X
		if (from == "right" && dx <= 16) || (from == "left" && dx >= -16) {
			return nil
		}
		if laneIdx == 0 {
			if start.Y == end.Y {
				return []*geo.Point{start, end}
			}
			midX := (start.X + end.X) / 2
			return []*geo.Point{start, geo.NewPoint(midX, start.Y), geo.NewPoint(midX, end.Y), end}
		}
		lead := min(22.0, math.Abs(dx)/4)
		if from == "left" {
			lead = -lead
		}
		yLane := start.Y + laneIdx*laneGap
		return []*geo.Point{
			start,
			geo.NewPoint(start.X+lead, start.Y),
			geo.NewPoint(start.X+lead, yLane),
			geo.NewPoint(end.X-lead, yLane),
			geo.NewPoint(end.X-lead, end.Y),
			end,
		}
	}
	dy := end.Y - start.Y
	if (from == "bottom" && dy <= 16) || (from == "top" && dy >= -16) {
		return nil
	}
	if laneIdx == 0 {
		if start.X == end.X {
			return []*geo.Point{start, end}
		}
		midY := (start.Y + end.Y) / 2
		return []*geo.Point{start, geo.NewPoint(start.X, midY), geo.NewPoint(end.X, midY), end}
	}
	lead := min(22.0, math.Abs(dy)/4)
	if from == "top" {
		lead = -lead
	}
	xLane := start.X + laneIdx*laneGap
	return []*geo.Point{
		start,
		geo.NewPoint(start.X, start.Y+lead),
		geo.NewPoint(xLane, start.Y+lead),
		geo.NewPoint(xLane, end.Y-lead),
		geo.NewPoint(end.X, end.Y-lead),
		end,
	}
}

// parallelLaneClear checks that a candidate parallel channel does not pierce
// obstacles or sockets, maintains clearance on interior segments, and does not
// overlap collinearly with previously routed wires on interior segments.
func parallelLaneClear(pts []*geo.Point, obstacles, sockets []*geo.Box, existing [][]*geo.Point) bool {
	checkBoxes := func(a, b *geo.Point, boxes []*geo.Box, margin float64) bool {
		minX, maxX := min(a.X, b.X), max(a.X, b.X)
		minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
		for _, box := range boxes {
			bx1, bx2 := box.TopLeft.X-margin, box.TopLeft.X+box.Width+margin
			by1, by2 := box.TopLeft.Y-margin, box.TopLeft.Y+box.Height+margin
			if a.Y == b.Y {
				if a.Y > by1 && a.Y < by2 && maxX > bx1 && minX < bx2 {
					return false
				}
			} else if a.X == b.X {
				if a.X > bx1 && a.X < bx2 && maxY > by1 && minY < by2 {
					return false
				}
			}
		}
		return true
	}
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		interior := i > 1 && i < len(pts)-1
		margin := 0.0
		if interior {
			margin = 6.0
		}
		if !checkBoxes(a, b, obstacles, margin) || !checkBoxes(a, b, sockets, margin) {
			return false
		}
		if !interior && len(pts) > 2 {
			continue
		}
		minX, maxX := min(a.X, b.X), max(a.X, b.X)
		minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
		for _, line := range existing {
			for j := 1; j < len(line); j++ {
				p1, p2 := line[j-1], line[j]
				if a.Y == b.Y && p1.Y == p2.Y && math.Abs(a.Y-p1.Y) < 1 {
					if min(maxX, max(p1.X, p2.X))-max(minX, min(p1.X, p2.X)) > 1 {
						return false
					}
				} else if a.X == b.X && p1.X == p2.X && math.Abs(a.X-p1.X) < 1 {
					if min(maxY, max(p1.Y, p2.Y))-max(minY, min(p1.Y, p2.Y)) > 1 {
						return false
					}
				}
			}
		}
	}
	return true
}
