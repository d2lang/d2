package d2ports

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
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
	nearDeps := map[*d2graph.Object][]*d2graph.Object{}
	for _, child := range g.Root.ChildrenArray {
		if child.NearKey == nil {
			continue
		}
		if target, ok := g.Root.HasChild(d2graph.Key(child.NearKey)); ok && target != nil && target.Parent == g.Root {
			nearDeps[target] = append(nearDeps[target], child)
		}
	}
	collectNearDeps := func(root *d2graph.Object) ([]*d2graph.Object, bool) {
		var deps []*d2graph.Object
		seen := map[*d2graph.Object]bool{root: true}
		for q := append([]*d2graph.Object(nil), nearDeps[root]...); len(q) > 0; q = q[1:] {
			dep := q[0]
			if seen[dep] {
				continue
			}
			seen[dep] = true
			if _, connected := solePeer[dep]; connected || dep.Top != nil || dep.Left != nil || len(dep.ChildrenArray) > 0 {
				return nil, false
			}
			deps = append(deps, dep)
			q = append(q, nearDeps[dep]...)
		}
		return deps, true
	}
	for _, o := range g.Root.ChildrenArray {
		h := p.owners[o]
		if h == nil {
			continue
		}
		moves := map[*d2graph.Object]*geo.Box{}
		for _, side := range sides {
			prev := math.Inf(-1)
			for _, pin := range h.sides[side] {
				var peers []*d2graph.Object
				var span float64
				const gap = 28
				for _, peer := range pin.outside {
					if peer.Parent != g.Root || solePeer[peer] != pin.node || peer.Port != nil || len(peer.ChildrenArray) > 0 || peer.NearKey != nil || peer.Top != nil || peer.Left != nil {
						continue
					}
					if _, ok := collectNearDeps(peer); !ok {
						continue
					}
					peers = append(peers, peer)
					if lateral(side) {
						span += peer.Height + gap
					} else {
						span += peer.Width + gap
					}
				}
				if len(peers) == 0 {
					continue
				}
				pt := boundary(pin.node.Box, side)
				next := pt.X - (span-gap)/2
				if lateral(side) {
					next = pt.Y - (span-gap)/2
				}
				next = max(next, prev)
				for _, peer := range peers {
					box := peer.Box.Copy()
					switch side {
					case "left":
						box.TopLeft = geo.NewPoint(pt.X-96-box.Width, next)
					case "right":
						box.TopLeft = geo.NewPoint(pt.X+96, next)
					case "top":
						box.TopLeft = geo.NewPoint(next, pt.Y-76-box.Height)
					case "bottom":
						box.TopLeft = geo.NewPoint(next, pt.Y+76)
					}
					if lateral(side) {
						next += box.Height + gap
					} else {
						next += box.Width + gap
					}
					moves[peer] = box
					dx := box.TopLeft.X - peer.TopLeft.X
					dy := box.TopLeft.Y - peer.TopLeft.Y
					if deps, ok := collectNearDeps(peer); ok {
						for _, dep := range deps {
							depBox := dep.Box.Copy()
							depBox.TopLeft.X += dx
							depBox.TopLeft.Y += dy
							moves[dep] = depBox
						}
					}
				}
				prev = next
			}
		}
		if clearOfNeighbors(moves, g.Root.ChildrenArray) {
			for peer, b := range moves {
				peer.Box = b
			}
		}
	}
}

func clearOfNeighbors(moves map[*d2graph.Object]*geo.Box, others []*d2graph.Object) bool {
	const margin = 12
	for peer, b := range moves {
		for _, other := range others {
			if peer == other {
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
