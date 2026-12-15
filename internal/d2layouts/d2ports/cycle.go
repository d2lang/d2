package d2ports

import (
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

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
