package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func (l *cycleLayout) Route(ctx context.Context, g *d2graph.Graph) error {
	if r := l.rings[g.Root]; r != nil {
		if err := r.route(ctx); err != nil {
			return err
		}
	}
	for _, o := range g.Objects {
		if r := l.rings[o]; r != nil {
			if err := r.route(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

type cycleBundle struct {
	size, used int
	gap        float64
}

func (r *cycleRing) pair(e *d2graph.Edge) [2]*cycleMember {
	a, b := r.byNode[e.Src], r.byNode[e.Dst]
	if b == r.hub || a != r.hub && a.index > b.index {
		a, b = b, a
	}
	return [2]*cycleMember{a, b}
}

// Keep parallel edges in source order, regardless of the direction of
// their arrows. In particular two opposing edges have distinct shafts.
func (r *cycleRing) route(ctx context.Context) error {
	labeled := false
	var paths map[*d2graph.Edge]cyclePath
	if r.outsideLabels {
		paths = make(map[*d2graph.Edge]cyclePath)
	}
	outlines := make(map[*cycleMember]*cycleOutline)
	boundary := func(m *cycleMember) *cycleOutline {
		if outlines[m] == nil {
			b := newCycleOutline(m.node)
			b.minTip = m.minTip
			outlines[m] = &b
		}
		return outlines[m]
	}
	for _, e := range r.links {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Column positions, named ports and cross-scope wires keep their
		// ordinary obstacle-aware attachments.
		if e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
			continue
		}
		k := r.pair(e)
		group := r.lanes[k]
		idx := group.used
		group.used++
		a, b := r.byNode[e.Src], r.byNode[e.Dst]
		// Distribute constrained lanes instead of clamping several to the same point.
		available := min(a.node.Width, b.node.Width, a.node.Height, b.node.Height) * .75
		step := min(group.gap, available/float64(max(1, group.size-1)))
		offset := (float64(idx) - float64(group.size-1)/2) * step
		sign := 1.
		if a != k[0] {
			sign = -1
		}
		var p cyclePath
		var ok bool
		if a == b {
			angle := a.angle
			if a == r.hub {
				angle = cycleTop
				if len(r.rim) > 0 {
					angle = r.rim[0].angle + a.loopAngle
				}
			}
			p, ok = group.loop(boundary(a), angle, idx)
		} else {
			p, ok = r.connection(a, b, offset, sign, idx, group.size)
		}
		if !ok {
			continue
		}
		if a != b {
			src, dst := e.Arrowheads()
			_, sh := src.Dimensions(e.StrokeWidth())
			_, dh := dst.Dimensions(e.StrokeWidth())
			p, ok = r.avoid(p, a.node, b.node, max(sh, e.StrokeWidth())/2, max(dh, e.StrokeWidth())/2)
		}
		if !ok || !p.route(e, boundary(a), boundary(b)) {
			continue
		}
		if paths != nil {
			paths[e] = p
		}
		labeled = labeled || e.Label.Value != ""
	}
	if !labeled && !r.outsideLabels {
		return nil
	}
	// An undersized shape or image may have no free side for its
	// caption. In that case the caption becomes part of the outline.
	for _, pass := range []bool{true, false} {
		again := false
		if err := r.labels(ctx, pass, func(o *d2graph.Object, box *geo.Box) {
			b := boundary(r.byNode[o])
			b.reserveCaption(box)
			again = true
		}); err != nil {
			return err
		}
		if !again {
			break
		}
		for _, e := range r.links {
			if p, ok := paths[e]; ok {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !p.route(e, boundary(r.byNode[e.Src]), boundary(r.byNode[e.Dst])) {
					e.Route = nil
				}
			}
		}
	}
	return nil
}

func (g *cycleBundle) loopRadius(index int) float64 {
	return max(24, g.gap*.75) + float64(index)*g.gap
}

// Attach a small loop to the outward face. Locating that face first
// keeps a wide service box from producing a service-sized loop.
func (g *cycleBundle) loop(body *cycleOutline, angle float64, index int) (cyclePath, bool) {
	sn, cs := math.Sincos(angle)
	dir := geo.Point{X: cs, Y: sn}
	ray := cycleLine(body.center, cycleShift(body.center, dir, 2*math.Hypot(body.rx, body.ry)+48), 0)
	edge, ok := ray.trim(body, false, d2target.NoArrowhead, 0, 0)
	if !ok {
		return cyclePath{}, false
	}
	radius := g.loopRadius(index)
	inset := min(edge, 4.)
	if g.size > 1 {
		// Similar circular segments give nested loops distinct contact
		// points. A fixed inset would crowd their tips as the radii grow.
		inset = min(edge, radius/3)
	}
	center := cycleShift(body.center, dir, edge+radius-inset)
	return cycleArc(center, radius, angle+math.Pi, 2*math.Pi), true
}

func (r *cycleRing) connection(a, b *cycleMember, offset, sign float64, index, count int) (cyclePath, bool) {
	n := len(r.rim)
	if a != r.hub && b != r.hub {
		delta := (b.index - a.index + n) % n
		if delta == 1 || delta == n-1 {
			sweep := r.step
			if n == 2 {
				// The two halves of a two-node cycle are both available.
				if count == 2 {
					offset = 0
					sweep *= sign
					if index == 1 {
						sweep *= -1
					}
				}
			} else if delta != 1 {
				sweep *= -1
			}
			return cycleArc(r.center, r.radius+offset, a.angle, sweep), true
		}
	}
	p := cycleLine(*a.node.Center(), *b.node.Center(), sign*offset)
	if a == r.hub || b == r.hub {
		return p, true
	}
	// A chord can cut across the disk, but must not cut across the hub
	// or an unrelated child. Bend around the hub on the nearer side;
	// the standard wire router handles remaining obstructed chords.
	if r.hub != nil {
		c := r.hub.node.Center()
		d := (c.X-p.origin.X)*p.axis.Y - (c.Y-p.origin.Y)*p.axis.X
		if gap := r.hub.extent + 18 - math.Abs(d); gap > 0 {
			if math.Abs(d) < 1 {
				d = 1
			}
			p = p.bend(math.Copysign(gap+math.Abs(offset), d))
		}
	}
	for _, m := range r.rim {
		if m != a && m != b && p.distance(*m.node.Center()) < m.extent+8 {
			return cyclePath{}, false
		}
	}
	return p, true
}

// A named socket and an ordinary attachment on the same side must not
// look like the same endpoint. A pinned caption reserves its own slot too.
func (p cyclePath) obstruction(o *d2graph.Object, pad float64) *d2graph.Object {
	blocked := func(box *geo.Box) bool {
		// Project the box onto the path normal at the nearest point.
		c := box.Center()
		nx, ny := -p.axis.Y, p.axis.X
		if p.radius != 0 {
			x, y := c.X-p.origin.X, c.Y-p.origin.Y
			if d := math.Hypot(x, y); d > 0 {
				nx, ny = x/d, y/d
			}
		}
		return p.distance(*c) < (math.Abs(nx)*box.Width+math.Abs(ny)*box.Height)/2+pad+2
	}
	for _, pin := range o.ChildrenArray {
		if pin.Port != nil && blocked(pin.Box) {
			return pin
		}
	}
	if o.Attributes.LabelPosition != nil && o.LabelPosition != nil && o.HasLabel() && label.FromString(*o.LabelPosition).IsOutside() {
		if pt := o.GetLabelTopLeft(); pt != nil && blocked(geo.NewBox(pt, float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height))) {
			return o
		}
	}
	return nil
}

// Favor the half of a face opposite the turn the port's wires will
// take. Otherwise moving a spoke off its port can introduce a crossing.
func (r *cycleRing) freeSide(pin *d2graph.Object, axis geo.Point) float64 {
	var turn float64
	for _, peer := range r.pinPeers[pin] {
		if peer.Box == nil || peer.TopLeft == nil {
			continue
		}
		a, b := pin.Center(), peer.Center()
		turn += axis.X*(b.Y-a.Y) - axis.Y*(b.X-a.X)
	}
	if turn > 0 {
		return -1
	}
	return 1
}

// Shift only a blocked end within its own box. Reconstruct a single arc
// with the same sweep, or a single straight spoke. Leave tight cases to
// the obstacle router, which can use another face.
func (r *cycleRing) avoid(p cyclePath, a, b *d2graph.Object, from, to float64) (cyclePath, bool) {
	left, right := p.obstruction(a, from), p.obstruction(b, to)
	if left == nil && right == nil {
		return p, true
	}
	start, u := p.at(0)
	end, v := p.at(p.length)
	src, dst := r.freeSide(left, u), r.freeSide(right, v)
	offset := func(pt, axis geo.Point, d float64) geo.Point {
		return geo.Point{X: pt.X - axis.Y*d, Y: pt.Y + axis.X*d}
	}
	for _, d := range [...]float64{8, -8, 14, -14, 18, -18, 24, -24, 32, -32, 48, -48} {
		s, t := start, end
		if left != nil {
			s = offset(start, u, src*d)
		}
		if right != nil {
			t = offset(end, v, dst*d)
		}
		if !a.Box.Contains(&s) || !b.Box.Contains(&t) {
			continue
		}
		q := cycleLine(s, t, 0)
		if p.radius != 0 {
			q = q.bend(-q.length / 2 * math.Tan(p.sweep/4))
		}
		if q.obstruction(a, from) == nil && q.obstruction(b, to) == nil {
			return q, true
		}
	}
	// When a fixed caption covers the whole face, trim to its outside
	// edge. A port still needs the regular obstacle router.
	if (left == nil || left == a) && (right == nil || right == b) {
		return p, true
	}
	return cyclePath{}, false
}
