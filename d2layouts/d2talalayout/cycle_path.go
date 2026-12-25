package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A chord may need a different tangent where several links meet.
type cycleTip struct {
	axis geo.Point
	min  float64
}

// The reference line or arc is parameterized by distance. A crowded
// chord can use independent departure tangents within its free space.
type cyclePath struct {
	tips                         *[2]cycleTip
	room                         float64
	origin                       geo.Point
	axis                         geo.Point
	radius, start, sweep, length float64
}

func cycleArc(center geo.Point, radius, start, sweep float64) cyclePath {
	return cyclePath{origin: center, radius: radius, start: start, sweep: sweep, length: radius * math.Abs(sweep)}
}

func cycleLine(a, b geo.Point, offset float64) cyclePath {
	dx, dy := b.X-a.X, b.Y-a.Y
	length := math.Hypot(dx, dy)
	axis := geo.Point{X: dx / length, Y: dy / length}
	return cyclePath{origin: geo.Point{X: a.X - axis.Y*offset, Y: a.Y + axis.X*offset}, axis: axis, length: length}
}

// bend replaces the chord with the circular arc of signed sagitta h.
func (p cyclePath) bend(h float64) cyclePath {
	radius := h/2 + p.length*p.length/(8*h)
	mid, _ := p.at(p.length / 2)
	center := cycleShift(mid, geo.Point{X: -p.axis.Y, Y: p.axis.X}, h-radius)
	theta := math.Atan2(p.origin.Y-center.Y, p.origin.X-center.X)
	return cycleArc(center, math.Abs(radius), theta, -4*math.Atan(2*h/p.length))
}

func (p cyclePath) distance(pt geo.Point) float64 {
	end, _ := p.at(p.length)
	if p.radius == 0 {
		return math.Sqrt(cycleDistance2(p.origin, pt, end))
	}
	dx, dy := pt.X-p.origin.X, pt.Y-p.origin.Y
	angle := math.Atan2(dy, dx) - p.start
	if p.sweep < 0 {
		angle = -angle
	}
	if math.Mod(angle+2*math.Pi, 2*math.Pi) <= math.Abs(p.sweep) {
		return math.Abs(math.Hypot(dx, dy) - p.radius)
	}
	start, _ := p.at(0)
	return min(math.Hypot(pt.X-start.X, pt.Y-start.Y), math.Hypot(pt.X-end.X, pt.Y-end.Y))
}

func (p cyclePath) at(s float64) (geo.Point, geo.Point) {
	if p.radius == 0 {
		return cycleShift(p.origin, p.axis, s), p.axis
	}
	dir := math.Copysign(1, p.sweep)
	sn, cs := math.Sincos(p.start + dir*s/p.radius)
	return geo.Point{X: p.origin.X + p.radius*cs, Y: p.origin.Y + p.radius*sn}, geo.Point{X: -dir * sn, Y: dir * cs}
}

func cycleShift(p, direction geo.Point, length float64) geo.Point {
	return geo.Point{X: p.X + direction.X*length, Y: p.Y + direction.Y*length}
}

// Find the point at which the painted terminal clears the stroked outline,
// along the actual arc, rather than intersecting the chord with the node.
func (p cyclePath) trim(b *cycleOutline, end bool, head d2target.Arrowhead, stroke, border float64) (float64, bool) {
	clear := func(s float64) bool {
		if end {
			s = p.length - s
		}
		pt, out := p.at(s)
		if end {
			out.X, out.Y = -out.X, -out.Y
		}
		return b.clear(pt, out, head, stroke, border)
	}
	limit := p.length
	if math.Abs(p.sweep) > math.Pi {
		limit /= 2
	}
	extent := max(math.Hypot(b.rx, b.ry), b.minTip)
	for other := b.extra; other != nil; other = other.extra {
		extent = max(extent, math.Hypot(other.center.X-b.center.X, other.center.Y-b.center.Y)+math.Hypot(other.rx, other.ry))
	}
	low, high := 0., min(limit, 2*extent+6*stroke+border+12)
	if !clear(high) {
		return 0, false
	}
	for far := high; ; {
		for high-low > .005 {
			mid := (low + high) / 2
			if clear(mid) {
				high = mid
			} else {
				low = mid
			}
		}
		if len(b.path) == 0 && b.extra == nil {
			return high, true
		}
		// Beyond that point the wire may still meet a callout's tail or
		// another part of the shape. It starts after the last of them.
		s := far - 2
		for s > high && clear(s) {
			s -= 2
		}
		if s <= high {
			return high, true
		}
		low, high = s, s+2
	}
}

func (p cyclePath) terminal(i int, b *cycleOutline, head d2target.Arrowhead, sw, border float64) (float64, geo.Point, geo.Point, bool) {
	if p.tips != nil && p.tips[i].axis != (geo.Point{}) {
		tip := p.tips[i]
		ray := cyclePath{origin: b.center, axis: tip.axis, length: p.length}
		outline := *b
		outline.minTip = max(outline.minTip, tip.min)
		d, ok := ray.trim(&outline, false, head, sw, border)
		pt, dir := ray.at(d)
		if i == 1 {
			dir.X, dir.Y = -dir.X, -dir.Y
			d = p.length - d
		}
		return d, pt, dir, ok
	}
	d, ok := p.trim(b, i == 1, head, sw, border)
	if i == 1 {
		d = p.length - d
	}
	pt, axis := p.at(d)
	return d, pt, axis, ok
}

func (p cyclePath) route(e *d2graph.Edge, src, dst *cycleOutline) bool {
	sw := e.StrokeWidth()
	srcStroke, dstStroke := e.EndpointStrokeWidths()
	a, b := e.Arrowheads()
	first, start, from, ok := p.terminal(0, src, a, sw, srcStroke)
	if !ok {
		return false
	}
	last, finish, to, ok := p.terminal(1, dst, b, sw, dstStroke)
	if !ok {
		return false
	}
	if last-first < 2 {
		return false
	}

	c := d2target.Connection{StrokeWidth: sw, SrcArrow: a, DstArrow: b}
	insets := c.EndpointInsets(srcStroke, dstStroke)
	// The renderer trims the two endpoints along their tangents. Extend
	// just those points, so its final cubic endpoints and handles all
	// describe the same circle (also used for animation and branch taps).
	startRoute := cycleShift(start, from, -insets[0])
	endRoute := cycleShift(finish, to, insets[1])
	e.IsCurve = p.radius > 0 || p.tips != nil
	if !e.IsCurve {
		e.Route = []*geo.Point{&startRoute, &endRoute}
		return true
	}
	n, handle := 1, (last-first)/3
	if p.radius == 0 {
		// A single cubic lies in the convex hull of its control points.
		// If a handle leaves the clear strip, return to the chord at
		// its midpoint. The midpoint also anchors inline captions.
		if e.Label.Value != "" {
			n, handle = 8, handle/8
		} else if p.distance(cycleShift(start, from, handle)) > p.room || p.distance(cycleShift(finish, to, -handle)) > p.room {
			n, handle = 2, handle/2
		}
	} else {
		theta := (last - first) / p.radius
		// At most 30 degrees per cubic bounds the radial error to < 4e-7 R.
		n = int(math.Ceil(theta / (math.Pi / 6)))
		if e.Label.Value != "" {
			// Keep a join at the midpoint and at least two on either side
			// so cycleCaptionFractions can try alternatives near crossings.
			n = max(6, n+n%2)
			if p.tips != nil {
				n = max(8, n)
			}
		} else if p.tips != nil {
			n = max(2, n+n%2)
		}
		handle = 4 * p.radius / 3 * math.Tan(theta/(4*float64(n)))
	}
	e.Route = make([]*geo.Point, 3*n+1)
	e.Route[0] = &startRoute
	for i := 1; i <= n; i++ {
		next, tangent := finish, to
		if i < n {
			next, tangent = p.at(first + (last-first)*float64(i)/float64(n))
		}
		a, b := cycleShift(start, from, handle), cycleShift(next, tangent, -handle)
		e.Route[3*i-2], e.Route[3*i-1], e.Route[3*i] = &a, &b, &next
		start, from = next, tangent
	}
	e.Route[3*n] = &endRoute
	if p.tips == nil {
		return true
	}
	// A tip on the long face of a wide shape can turn back across the
	// shape. That end follows the chord instead.
	tips := *p.tips
	for i, b := range [2]*cycleOutline{src, dst} {
		if tips[i] != (cycleTip{}) && b.reentered(e.Route, i == 1) {
			tips[i] = cycleTip{}
		}
	}
	if tips == *p.tips {
		return true
	}
	p.tips = &tips
	if tips == ([2]cycleTip{}) {
		p.tips = nil
	}
	return p.route(e, src, dst)
}

// reentered reports whether a curve that starts at the outline, or ends there,
// leaves it and comes back.
func (b *cycleOutline) reentered(route []*geo.Point, end bool) bool {
	const steps = 12
	n := len(route) / 3 * steps
	far := 0.
	for i := 0; i <= n; i++ {
		k := i
		if end {
			k = n - i
		}
		s := min(k/steps, n/steps-1)
		pt := geo.NewBezierCurve(route[3*s : 3*s+4]).At(float64(k-s*steps) / steps)
		near := math.Inf(1)
		for o := b; o != nil; o = o.extra {
			d, _ := o.separation(*pt)
			near = min(near, d)
		}
		if near < min(2, far/2) {
			return true
		}
		far = max(far, near)
	}
	return false
}

// Outer and nested layouts attach ordinary wires to a measured proxy.
// Whole-pixel export can move a raised face or a package tab under the
// arrow tip. Check just the terminal segment in final board coordinates.
// Preserve all interior bends, port anchors and indexed junctions.
func clipProjectedArrows(ctx context.Context, g *d2graph.Graph) error {
	outlines := make(map[*d2graph.Object]*cycleOutline)
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(e.Route) < 2 || e.IsCurve {
			continue
		}
		// Straight chords and spokes were already trimmed. A blocked
		// chord can instead have an orthogonal detour via the wire router.
		if len(e.Route) == 2 && e.Src.Parent == e.Dst.Parent && e.Src.Parent.IsCycle() && e.Src.Port == nil && e.Dst.Port == nil {
			continue
		}
		if !e.Src.InCycle() && !e.Dst.InCycle() {
			continue
		}
		sw := e.StrokeWidth()
		src, dst := e.Arrowheads()
		a, b := e.EndpointStrokeWidths()
		insets := (&d2target.Connection{StrokeWidth: sw, SrcArrow: src, DstArrow: dst}).EndpointInsets(a, b)
		for j, node := range [2]*d2graph.Object{e.Src, e.Dst} {
			head, stroke := src, a
			end, next, peer := 0, 1, e.Dst
			if j == 1 {
				head, stroke = dst, b
				end, next, peer = len(e.Route)-1, len(e.Route)-2, e.Src
			}
			if head == d2target.NoArrowhead || node.Port != nil || node.OuterSequenceDiagram() != nil ||
				j == 0 && (e.SrcEdge != nil || e.SrcTableColumnIndex != nil) || j == 1 && (e.DstEdge != nil || e.DstTableColumnIndex != nil) ||
				peer.IsDescendantOf(node) {
				continue
			}
			p := cycleLine(*e.Route[end], *e.Route[next], 0)
			if p.length <= insets[j]+1 {
				continue
			}
			if outlines[node] == nil {
				face := newCycleOutline(node)
				outlines[node] = &face
			}
			boundary := outlines[node]
			pt, axis := p.at(insets[j])
			if boundary.clear(pt, axis, head, sw, stroke) {
				continue
			}
			if dist, ok := p.trim(boundary, false, head, sw, stroke); ok && dist > insets[j] && dist < p.length-1 {
				moved, _ := p.at(dist - insets[j])
				e.Route[end] = &moved
			}
		}
	}
	return nil
}
