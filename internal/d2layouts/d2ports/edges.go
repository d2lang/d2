package d2ports

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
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

func attachment(o, peer *d2graph.Object, side string, column *int) (*geo.Point, string) {
	if column == nil || o.SQLTable == nil {
		return boundary(o.Box, side), side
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
	for i, e := range p.wires {
		if err := ctx.Err(); err != nil {
			return err
		}
		var obstacles []*geo.Box
		for _, o := range g.Objects {
			if o.Port != nil {
				continue
			}
			// A boundary port can be approached from either side. Its
			// owner is an obstacle only for wires coming from outside.
			inside := func(end *d2graph.Object) bool {
				return o != end && (end.Port == nil || end.Parent != o) && end.IsDescendantOf(o)
			}
			if inside(e.Src) || inside(e.Dst) || (o == e.Src.Parent && o == e.Dst.Parent && e.Src != e.Dst) {
				continue
			}
			obstacles = append(obstacles, o.Box)
		}
		var existing [][]*geo.Point
		for _, other := range p.wires[:i] {
			// Shared ports can share a trunk.
			if e.Src == other.Src || e.Dst == other.Dst || e.Src == other.Dst || e.Dst == other.Src {
				continue
			}
			existing = append(existing, other.Route)
		}
		from, to := p.face(e.Src, e.Dst), p.face(e.Dst, e.Src)
		start, from := attachment(e.Src, e.Dst, from, e.SrcTableColumnIndex)
		end, to := attachment(e.Dst, e.Src, to, e.DstTableColumnIndex)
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
		e.Route = route(start, end, from, to, obstacles, existing)
		e.IsCurve = false
		if e.Label.Value != "" {
			var longest, mid, total float64
			for j, b := range e.Route[1:] {
				a := e.Route[j]
				length := math.Abs(b.X-a.X) + math.Abs(b.Y-a.Y)
				if length > longest {
					longest, mid = length, total+length/2
				}
				total += length
			}
			if total > 0 {
				e.LabelPosition = new(label.UnlockedTop.String())
				e.LabelPercentage = new(mid / total)
			}
		}
	}
	return nil
}
