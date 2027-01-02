package d2ports

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts/d2grid"
	"github.com/d2lang/d2/lib/geo"
)

const (
	terminalGap        = 28
	terminalHorizontal = 96
	terminalVertical   = 76
)

// Placement engines see only the owning boxes. Realign freely movable
// neighbors with their actual sockets, preserving order for shared ports.
// Commit the group together so two neighbors can exchange places.
func (p *plan) align(g *d2graph.Graph) {
	if g.Root.IsGridDiagram() {
		return
	}
	// A branch contributes a host endpoint to pin.outside to estimate
	// the side. Moving that endpoint would detach its already routed
	// host. Only move a node whose sole connection runs to this pin.
	solePeer := map[*d2graph.Object]*d2graph.Object{}
	record := func(node, peer *d2graph.Object) {
		if _, seen := solePeer[node]; seen {
			peer = nil
		}
		solePeer[node] = peer
	}
	for _, e := range g.Edges {
		record(e.Src, e.Dst)
		record(e.Dst, e.Src)
	}
	if p.refine || p.ranked && len(p.branches) == 1 {
		p.solePeer = solePeer
	}
	nearTarget := map[*d2graph.Object]*d2graph.Object{}
	for _, child := range g.Root.ChildrenArray {
		if child.NearKey == nil {
			continue
		}
		if target, ok := g.Root.HasChild(d2graph.Key(child.NearKey)); ok && target != nil && target.Parent == g.Root {
			nearTarget[child] = target
		}
	}
	collectNearDeps := func(root *d2graph.Object) ([]*d2graph.Object, bool) {
		if len(nearTarget) == 0 {
			return nil, true
		}
		var deps []*d2graph.Object
		inSet := map[*d2graph.Object]bool{root: true}
		for changed := true; changed; {
			changed = false
			for _, child := range g.Root.ChildrenArray {
				if inSet[child] || !inSet[nearTarget[child]] {
					continue
				}
				if _, connected := solePeer[child]; connected || child.Top != nil || child.Left != nil || len(child.ChildrenArray) > 0 {
					return nil, false
				}
				inSet[child] = true
				deps = append(deps, child)
				changed = true
			}
		}
		return deps, true
	}
	for _, o := range g.Root.ChildrenArray {
		h := p.owners[o]
		if h == nil {
			continue
		}
		moves := map[*d2graph.Object]*geo.Box{}
		rigidGroup := map[*d2graph.Object]*d2graph.Object{}
		for _, side := range sides {
			prev := math.Inf(-1)
			for _, pin := range h.sides[side] {
				var peers []*d2graph.Object
				var span float64
				for _, peer := range pin.outside {
					if peer.Parent != g.Root || solePeer[peer] != pin.node || peer.Port != nil || len(peer.ChildrenArray) > 0 || peer.NearKey != nil || peer.Top != nil || peer.Left != nil {
						continue
					}
					if _, ok := collectNearDeps(peer); !ok {
						continue
					}
					peers = append(peers, peer)
					if lateral(side) {
						span += peer.Height + terminalGap
					} else {
						span += peer.Width + terminalGap
					}
				}
				if len(peers) == 0 {
					continue
				}
				pt := boundary(pin.node.Box, side)
				next := pt.X - (span-terminalGap)/2
				if lateral(side) {
					next = pt.Y - (span-terminalGap)/2
				}
				next = max(next, prev)
				for _, peer := range peers {
					box := peer.Box.Copy()
					switch side {
					case "left":
						box.TopLeft = geo.NewPoint(pt.X-terminalHorizontal-box.Width, next)
					case "right":
						box.TopLeft = geo.NewPoint(pt.X+terminalHorizontal, next)
					case "top":
						box.TopLeft = geo.NewPoint(next, pt.Y-terminalVertical-box.Height)
					case "bottom":
						box.TopLeft = geo.NewPoint(next, pt.Y+terminalVertical)
					}
					if lateral(side) {
						next += box.Height + terminalGap
					} else {
						next += box.Width + terminalGap
					}
					moves[peer] = box
					dx := box.TopLeft.X - peer.TopLeft.X
					dy := box.TopLeft.Y - peer.TopLeft.Y
					if dx != 0 || dy != 0 {
						if deps, ok := collectNearDeps(peer); ok && len(deps) > 0 {
							rigidGroup[peer] = peer
							for _, dep := range deps {
								depBox := dep.Box.Copy()
								depBox.TopLeft.X += dx
								depBox.TopLeft.Y += dy
								moves[dep] = depBox
								rigidGroup[dep] = peer
							}
						}
					}
				}
				prev = next
			}
		}
		if p.refine && len(moves) > 0 && h.balanceTerminals(moves, g) {
			continue
		}
		if clearOfNeighbors(moves, rigidGroup, g) {
			for peer, b := range moves {
				peer.Box = b
			}
		}
	}
}

// A projected branch to a grid stands in for one endpoint of a
// wire. Once the grid has been laid out, an isolated neighbor can
// instead face the actual tap, across the gap between two cells.
func (p *plan) alignGridTap(g *d2graph.Graph, e *d2graph.Edge, hosts map[*d2graph.Edge]*branchWire) {
	h, o := e.SrcEdge, e.Dst
	if h == nil {
		h, o = e.DstEdge, e.Src
	}
	w := hosts[h]
	if w == nil || e.SrcEdge != nil && e.DstEdge != nil || h.IsCurve || len(h.Route) != 2 || p.solePeer[o] == nil || o.Parent != g.Root || o.Port != nil || o.IsContainer() || o.Top != nil || o.Left != nil || o.NearKey != nil || o.HasIcon() || o.Attributes.LabelPosition != nil {
		return
	}
	grid := h.Src.Parent
	if grid != h.Dst.Parent || grid.Parent != g.Root || !grid.IsGridDiagram() {
		return
	}
	a, b := h.Route[0], h.Route[1]
	q := w.path.PointAt((w.path.Length() + w.start - w.end) / 2)
	center := grid.Center()
	vertical := a.X == b.X
	if !vertical && a.Y != b.Y {
		return
	}
	x, y := q.X, q.Y
	flow := g.Root.Direction.Value
	if flow != "" {
		// Keep the chosen side of the grid. Parallel flows need
		// a turn in the aisle adjoining the tapped cells.
		dst := o.Center()
		if flow == "up" || flow == "down" {
			y = dst.Y
			if vertical {
				x += math.Copysign(max(h.Src.Width, h.Dst.Width)/2+18, x-center.X)
			}
		} else {
			x = dst.X
			if !vertical {
				room := max(h.Src.Height, h.Dst.Height)/2 + 18
				if grid.HasLabel() && y-room < grid.TopLeft.Y+float64(grid.LabelDimensions.Height)+16 {
					y += room
				} else {
					y += math.Copysign(room, y-center.Y)
				}
			}
		}
	} else if vertical {
		x = center.X + math.Copysign(grid.Width/2+terminalGap+o.Width/2, x-center.X)
	} else {
		d := grid.Height/2 + terminalGap + o.Height/2
		y = center.Y + math.Copysign(d, y-center.Y)
	}
	if y < grid.TopLeft.Y && len(g.Edges) == 2 {
		d2grid.ClearTapEntry(grid, x)
	}
	o.TopLeft = geo.NewPoint(x-o.Width/2, y-o.Height/2)
}

func clearOfNeighbors(moves map[*d2graph.Object]*geo.Box, rigidGroup map[*d2graph.Object]*d2graph.Object, g *d2graph.Graph) bool {
	const margin = 12
	for peer, b := range moves {
		// The engine has already routed the connections without a port. They
		// can pass closer than another shape.
		for _, e := range g.Edges {
			if e.Src.Port != nil || e.Dst.Port != nil || e.IsBranch() {
				continue
			}
			for i := 1; i < len(e.Route); i++ {
				if b.Intersects(geo.Segment{Start: e.Route[i-1], End: e.Route[i]}, 6) {
					return false
				}
			}
		}
		for _, other := range g.Root.ChildrenArray {
			if peer == other {
				continue
			}
			if g := rigidGroup[peer]; g != nil && g == rigidGroup[other] {
				continue
			}
			c := other.Box
			if moves[other] != nil {
				c = moves[other]
			}
			if b.TopLeft.X < c.TopLeft.X+c.Width+margin && c.TopLeft.X < b.TopLeft.X+b.Width+margin &&
				b.TopLeft.Y < c.TopLeft.Y+c.Height+margin && c.TopLeft.Y < b.TopLeft.Y+b.Height+margin {
				return false
			}
		}
	}
	return true
}
