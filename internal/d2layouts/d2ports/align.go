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
	degree := map[*d2graph.Object]int{}
	for _, e := range g.Edges {
		degree[e.Src]++
		degree[e.Dst]++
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
					if peer.Parent != g.Root || degree[peer] != 1 || peer.Port != nil || len(peer.ChildrenArray) > 0 || peer.NearKey != nil || peer.Top != nil || peer.Left != nil {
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
