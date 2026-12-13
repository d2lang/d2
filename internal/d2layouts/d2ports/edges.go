package d2ports

import (
	"context"
	"math"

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
			// Shared ports can share a trunk.
			if e.Src == other.Src || e.Dst == other.Dst || e.Src == other.Dst || e.Dst == other.Src {
				continue
			}
			existing = append(existing, other.Route)
		}
		from, to := p.face(e.Src, e.Dst), p.face(e.Dst, e.Src)
		start, from := p.attachment(e.Src, e.Dst, from, e.SrcTableColumnIndex)
		end, to := p.attachment(e.Dst, e.Src, to, e.DstTableColumnIndex)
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
