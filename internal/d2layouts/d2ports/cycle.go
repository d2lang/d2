package d2ports

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// Containers participating in a ring without port banks can use the
// whole interior rectangle, independent of the shape of their outline.
func (h *host) isCycleBody() bool {
	return h != nil && h.body != nil && len(h.sides) == 0 && (h.node.IsCycle() || h.node.Parent.IsCycle())
}

// A lone, uncaptioned socket needs no separate header or bank of slots.
// Keep a rim node (or a caller facing it) at its measured leaf size.
func (h *host) singleSocket() bool {
	if h.body != nil || len(h.sides) != 1 || h.node.HasIcon() {
		return false
	}
	for _, pins := range h.sides {
		return len(pins) == 1 && !pins[0].node.HasLabel() && pins[0].node.Port.Marker != "tab"
	}
	return false
}

// A projected connection is only a placement constraint. Give a fixed
// port's normal precedence over message direction, e.g. two readers
// pointing into opposite sides of the ring. The original wire retains
// its direction, markers and endpoint IDs.
func orientCycleContact(g *d2graph.Graph, projected, wire *d2graph.Edge) {
	side := ""
	if wire.Src.Port != nil {
		side = wire.Src.Port.Side
	}
	if (side == "" || side == "auto") && wire.Dst.Port != nil && wire.Dst.Port.Side != "auto" {
		side = opposite(wire.Dst.Port.Side)
	}
	if side == "" || side == "auto" {
		return
	}
	dir := g.Root.Direction.Value
	if dir == "" {
		dir = "down"
		if lateral(side) {
			dir = "right"
		}
		g.Root.Direction.Value = dir
	}
	if dir == "down" {
		dir = "bottom"
	} else if dir == "up" {
		dir = "top"
	}
	if lateral(dir) == lateral(side) {
		projected.SrcArrow, projected.DstArrow = dir != side, dir == side
	}
}

// A caption on a previously routed connection occupies real space. The wire
// between the contents of two peers on a ring must go around its backdrop.
// The box around a drawing has to fit the labels of arrowheads too.
func routedLabels(routed []*d2graph.Edge, heads bool) []*geo.Box {
	var labels []*geo.Box
	for _, e := range routed {
		if e.Label.Value == "" && !heads || len(e.Route) < 2 {
			continue
		}
		var c d2target.Connection
		d2exporter.ExportConnectionForLayout(&c, e, e.Src.Graph.Theme)
		if e.Label.Value != "" && e.LabelPosition != nil {
			pt := c.GetLabelTopLeft()
			x, y, w, h := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
			labels = append(labels, geo.NewBox(geo.NewPoint(x, y), w, h))
		}
		for i, end := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
			if heads && end != nil {
				labels = append(labels, geo.NewBox(c.GetArrowheadLabelPosition(i == 1), float64(end.LabelWidth), float64(end.LabelHeight)))
			}
		}
	}
	return labels
}

// Price crossings and place captions against the painted arc. The
// polygon of Bézier handles can be well outside that arc. Flatten once
// per curve, regardless of the number of wires crossing this scope.
func (p *plan) measureCurves(g *d2graph.Graph) {
	p.curves = make(map[*d2graph.Edge][]*geo.Point)
	for _, e := range g.Edges {
		if !e.IsCurve || len(e.Route) < 4 {
			continue
		}
		var c d2target.Connection
		d2exporter.ExportConnectionForLayout(&c, e, g.Theme)
		path := c.EndpointMotionPath(e.EndpointStrokeWidths())
		points := make([]*geo.Point, len(path.Points))
		for i := range path.Points {
			points[i] = &path.Points[i]
		}
		p.curves[e] = points
	}
}

func (p *plan) track(e *d2graph.Edge) []*geo.Point {
	if line := p.curves[e]; len(line) > 1 {
		return line
	}
	return e.Route
}

// A spoke or an outer layout can already own the middle of a face.
// Move the free end of a remaining wire to the nearest interval that
// clears the painted terminals. Port and column attachments stay fixed.
func (p *plan) clearCycleContact(o, peer *d2graph.Object, pt *geo.Point, side string, head d2target.Arrowhead, stroke float64, routed []*d2graph.Edge) string {
	if o.Port != nil || peer.IsDescendantOf(o) || p.fitCycleContact(o, peer, pt, side, head, stroke, routed) {
		return side
	}
	// An arc can leave too little room on the preferred face for all
	// incoming markers. Try a free neighboring face before sharing a tip.
	a, b := "top", "bottom"
	if !lateral(side) {
		a, b = "left", "right"
	}
	// Prefer the outside of the ring for external callers. Otherwise
	// start on the side facing the peer.
	_, along := axes(side)
	center := along.center(o.Box)
	delta := along.center(peer.Box) - center
	if o.Parent.IsCycle() && !peer.IsDescendantOf(o.Parent) {
		delta = center - along.center(o.Parent.Box)
	}
	if delta > 0 {
		a, b = b, a
	}
	for _, other := range []string{a, b, opposite(side)} {
		next, _ := p.attachment(o, peer, other, nil)
		if p.fitCycleContact(o, peer, next, other, head, stroke, routed) {
			*pt = *next
			return other
		}
	}
	return side
}

func (p *plan) fitCycleContact(o, peer *d2graph.Object, pt *geo.Point, side string, head d2target.Arrowhead, stroke float64, routed []*d2graph.Edge) bool {
	var slots [][2]float64
	w, h := head.Dimensions(stroke)
	pad := max(h, stroke)/2 + 1.5
	horizontal := !lateral(side)
	coord, near, lo, size := &pt.X, peer.Center().X, o.TopLeft.X, o.Width
	if !horizontal {
		coord, near, lo, size = &pt.Y, peer.Center().Y, o.TopLeft.Y, o.Height
	}
	// On a sloped outline, tracing the bounding-box attachment can
	// move a final tip as far as the centerline of the shape.
	normal, _ := axes(side)
	depth := w + pad
	if o.Shape.Value != "" && !o.ToShape().IsRectangular() {
		depth = max(depth, normal.size(o.Box)/2)
	}
	occupy := func(a, b geo.Point) {
		if math.Max(a.X-pt.X, pt.X-b.X) > depth && !horizontal ||
			math.Max(a.Y-pt.Y, pt.Y-b.Y) > depth && horizontal {
			return
		}
		if horizontal {
			slots = append(slots, [2]float64{a.X - pad, b.X + pad})
		} else {
			slots = append(slots, [2]float64{a.Y - pad, b.Y + pad})
		}
	}
	for _, e := range routed {
		if e.Src != o && e.Dst != o {
			continue
		}
		src, dst := e.Arrowheads()
		for i, obj := range [2]*d2graph.Object{e.Src, e.Dst} {
			if obj != o {
				continue
			}
			end, next, arrow := 0, 1, src
			if i == 1 {
				end, next, arrow = len(e.Route)-1, len(e.Route)-2, dst
			}
			x := e.Route[end]
			a, b, ok := arrow.ProjectedBounds(e.Route[next], x, e.StrokeWidth())
			if !ok {
				r := e.StrokeWidth() / 2
				a, b = geo.Point{X: x.X - r, Y: x.Y - r}, geo.Point{X: x.X + r, Y: x.Y + r}
			}
			occupy(a, b)
		}
	}
	if host := p.owners[o]; host != nil {
		for _, pin := range host.sides[side] {
			b := pin.node.Box
			occupy(*b.TopLeft, geo.Point{X: b.TopLeft.X + b.Width, Y: b.TopLeft.Y + b.Height})
		}
	}
	if len(slots) == 0 {
		return true
	}
	xsort.SharedStableFunc(slots, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	inset := min(6., size/4)
	hi := lo + size - inset
	lo += inset
	best, distance := *coord, math.Inf(1)
	consider := func(end float64) {
		if lo > end {
			return
		}
		v := max(lo, min(*coord, end))
		d := math.Abs(v - *coord)
		// Prefer the side facing the peer on a subpixel tie. This
		// avoids crossing an existing wire because of rounding.
		if d < distance-1 || math.Abs(d-distance) <= 1 && math.Abs(near-v) < math.Abs(near-best) {
			best, distance = v, d
		}
	}
	for _, s := range slots {
		consider(min(s[0], hi))
		lo = max(lo, s[1])
	}
	consider(hi)
	*coord = best
	return !math.IsInf(distance, 1)
}
