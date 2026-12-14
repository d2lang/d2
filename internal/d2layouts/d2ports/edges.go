package d2ports

import (
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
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
				pt.Y = max(o.TopLeft.Y+16, min(o.TopLeft.Y+o.Height-16, pc.Y))
			} else {
				pt.X = max(o.TopLeft.X+16, min(o.TopLeft.X+o.Width-16, pc.X))
			}
			return pt, opposite(side)
		}
		if h := p.owners[o]; h != nil {
			// Keep an ordinary attachment off any sockets on the same face.
			coord, lo, hi := &pt.X, o.TopLeft.X, o.TopLeft.X+o.Width
			if lateral(side) {
				coord, lo, hi = &pt.Y, o.TopLeft.Y, o.TopLeft.Y+o.Height
			}
			best, distance := *coord, math.Inf(1)
			consider := func(a, b float64) {
				if a > b {
					return
				}
				v := max(a, min(b, *coord))
				if d := math.Abs(v - *coord); d < distance {
					best, distance = v, d
				}
			}
			lo += 8
			for _, pin := range h.sides[side] {
				box := pin.node.Box
				start, size := box.TopLeft.X, box.Width
				if lateral(side) {
					start, size = box.TopLeft.Y, box.Height
				}
				consider(lo, start-10)
				lo = start + size + 10
			}
			consider(lo, hi-8)
			*coord = best
		}
		return pt, side
	}
	// Match the renderer's header row and one row per SQL column.
	if !lateral(side) {
		side = "left"
		if peer.Center().X > o.Center().X {
			side = "right"
		}
	}
	pt := boundary(o.Box, side)
	pt.Y = o.TopLeft.Y + o.Height*(float64(*column)+1.5)/float64(1+len(o.SQLTable.Columns))
	return pt, side
}

func (p *plan) routeEdges(ctx context.Context, g *d2graph.Graph) error {
	// The layout engine has already routed the ordinary connections.
	// Include those tracks alongside the port connections as they are laid.
	routed := make([]*d2graph.Edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		if len(e.Route) >= 2 {
			routed = append(routed, e)
		}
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
	type edgePair struct{ a, b *d2graph.Object }
	canonPair := func(a, b *d2graph.Object) edgePair {
		if a.AbsID() > b.AbsID() {
			return edgePair{b, a}
		}
		return edgePair{a, b}
	}
	pairMembers := map[edgePair][]*d2graph.Edge{}
	type faceKey struct {
		obj  *d2graph.Object
		side string
	}
	fanoutGroups := map[faceKey][]*d2graph.Edge{}
	canFanout := func(obj, peer *d2graph.Object, col *int, side string) bool {
		if obj.Port != nil || col != nil || peer.IsDescendantOf(obj) {
			return false
		}
		if h := p.owners[obj]; h != nil && len(h.sides[side]) > 0 {
			return false
		}
		return true
	}
	for _, e := range p.wires {
		pk := canonPair(e.Src, e.Dst)
		pairMembers[pk] = append(pairMembers[pk], e)
		srcSide := p.face(e.Src, e.Dst)
		if canFanout(e.Src, e.Dst, e.SrcTableColumnIndex, srcSide) {
			fk := faceKey{e.Src, srcSide}
			fanoutGroups[fk] = append(fanoutGroups[fk], e)
		}
		dstSide := p.face(e.Dst, e.Src)
		if canFanout(e.Dst, e.Src, e.DstTableColumnIndex, dstSide) {
			fk := faceKey{e.Dst, dstSide}
			fanoutGroups[fk] = append(fanoutGroups[fk], e)
		}
	}
	for fk, grp := range fanoutGroups {
		if len(grp) <= 1 {
			continue
		}
		sort.SliceStable(grp, func(i, j int) bool {
			peerOf := func(e *d2graph.Edge) *d2graph.Object {
				if e.Src == fk.obj {
					return e.Dst
				}
				return e.Src
			}
			ci, cj := peerOf(grp[i]).Center(), peerOf(grp[j]).Center()
			if lateral(fk.side) {
				return ci.Y < cj.Y
			}
			return ci.X < cj.X
		})
	}
	fanoutOffset := func(o *d2graph.Object, side string, e *d2graph.Edge) float64 {
		grp := fanoutGroups[faceKey{o, side}]
		if len(grp) <= 1 {
			return 0
		}
		idx := 0
		for i, ge := range grp {
			if ge == e {
				idx = i
				break
			}
		}
		span := o.Width
		if lateral(side) {
			span = o.Height
		}
		step := min(18.0, max(10.0, (span-16)/float64(len(grp))))
		return (float64(idx) - float64(len(grp)-1)/2) * step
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
	pairSeen := map[edgePair]int{}
	for _, e := range p.wires {
		if err := ctx.Err(); err != nil {
			return err
		}
		var obstacles []*geo.Box
		for _, o := range g.Objects {
			if o.Port != nil {
				// A tab straddles its owner's border. The exposed half can
				// extend well past the clearance around the owner itself.
				if o.Port.Marker == "tab" {
					obstacles = append(obstacles, o.Box)
				}
				continue
			}
			// A boundary port can be approached from either side. Its
			// owner is an obstacle only for wires coming from outside.
			inside := func(end *d2graph.Object) bool {
				return o != end && (end.Port == nil || end.Parent != o) && end.IsDescendantOf(o)
			}
			if inside(e.Src) || inside(e.Dst) || (o == e.Src.Parent && o == e.Dst.Parent && e.Src != e.Dst) {
				if o.HasLabel() {
					if pt := o.GetLabelTopLeft(); pt != nil {
						obstacles = append(obstacles, geo.NewBox(pt, float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)))
					}
				}
				continue
			}
			obstacles = append(obstacles, o.Box)
		}
		var existing [][]*geo.Point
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
			existing = append(existing, other.Route)
		}
		from, to := p.face(e.Src, e.Dst), p.face(e.Dst, e.Src)
		start, from := p.attachment(e.Src, e.Dst, from, e.SrcTableColumnIndex)
		end, to := p.attachment(e.Dst, e.Src, to, e.DstTableColumnIndex)
		if off := fanoutOffset(e.Src, from, e); off != 0 {
			if lateral(from) {
				start.Y = max(e.Src.TopLeft.Y+8, min(e.Src.TopLeft.Y+e.Src.Height-8, start.Y+off))
			} else {
				start.X = max(e.Src.TopLeft.X+8, min(e.Src.TopLeft.X+e.Src.Width-8, start.X+off))
			}
		}
		if off := fanoutOffset(e.Dst, to, e); off != 0 {
			if lateral(to) {
				end.Y = max(e.Dst.TopLeft.Y+8, min(e.Dst.TopLeft.Y+e.Dst.Height-8, end.Y+off))
			} else {
				end.X = max(e.Dst.TopLeft.X+8, min(e.Dst.TopLeft.X+e.Dst.Width-8, end.X+off))
			}
		}
		// Spread parallel/bidirectional wires between the same pair of ports onto
		// clean parallel channels instead of stacking them on the same pixel line.
		pk := canonPair(e.Src, e.Dst)
		pCount := len(pairMembers[pk])
		pIdx := pairSeen[pk]
		pairSeen[pk] = pIdx + 1
		if pCount > 1 && from == opposite(to) && ((lateral(from) && math.Abs(start.Y-end.Y) <= 1) || (!lateral(from) && math.Abs(start.X-end.X) <= 1)) {
			if cand := parallelLaneRoute(start, end, from, pIdx, pCount); cand != nil && routeClearOfBoxes(cand, obstacles) && routeClearOfBoxes(cand, sockets) {
				e.Route = cand
				traceEndpoint(e.Src, e.Route[0], e.Route[1])
				n := len(e.Route)
				traceEndpoint(e.Dst, e.Route[n-1], e.Route[n-2])
				e.IsCurve = false
				routed = append(routed, e)
				continue
			}
		}
		// Exported markers use integer coordinates. Absorb their rounding
		// at a free endpoint rather than drawing a subpixel dogleg.
		if from == opposite(to) && e.SrcTableColumnIndex == nil && e.DstTableColumnIndex == nil {
			fixed, free := start, end
			if e.Dst.Port != nil {
				fixed, free = end, start
			}
			if (e.Src.Port == nil) != (e.Dst.Port == nil) {
				if lateral(from) && math.Abs(fixed.Y-free.Y) <= 1 {
					free.Y = fixed.Y
				}
				if !lateral(from) && math.Abs(fixed.X-free.X) <= 1 {
					free.X = fixed.X
				}
			}
		}
		e.Route = route(start, end, from, to, obstacles, sockets, existing)
		// The visibility grid works on bounding boxes. Extend the final
		// run to the actual outline of e.g. a hexagon or parallelogram.
		traceEndpoint(e.Src, e.Route[0], e.Route[1])
		n := len(e.Route)
		traceEndpoint(e.Dst, e.Route[n-1], e.Route[n-2])
		e.IsCurve = false
		routed = append(routed, e)
	}
	return p.placeWireLabels(ctx, g)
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
			return []*geo.Point{start, end}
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
		return []*geo.Point{start, end}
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

func routeClearOfBoxes(pts []*geo.Point, boxes []*geo.Box) bool {
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		minX, maxX := min(a.X, b.X), max(a.X, b.X)
		minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
		for _, box := range boxes {
			bx1, bx2 := box.TopLeft.X, box.TopLeft.X+box.Width
			by1, by2 := box.TopLeft.Y, box.TopLeft.Y+box.Height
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
	}
	return true
}
