package d2ports

import (
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A junction has its own placement search. A near constraint can bind a
// whole cluster to a terminal. Leave both with their original placements.
func (p *plan) canRefine(g *d2graph.Graph) bool {
	if len(p.wires) == 0 || len(p.branches) > 0 {
		return false
	}
	for _, o := range g.Root.ChildrenArray {
		if o.NearKey != nil {
			return false
		}
	}
	// A parallel pair needs its original escape lanes. Mixed face groups
	// can contain a wraparound route that passes the neighboring sockets.
	for _, e := range p.wires {
		a, b := p.pins[e.Src], p.pins[e.Dst]
		if a == nil || b == nil || a.node.Parent.Parent != b.node.Parent.Parent {
			continue
		}
		if len(a.outside) > 1 && len(b.outside) > 1 {
			return false
		}
		if a.side != opposite(b.side) && len(p.owners[a.node.Parent].sides[a.side]) > 1 && len(p.owners[b.node.Parent].sides[b.side]) > 1 {
			return false
		}
	}
	return true
}

// A contact can slide along the face. A wire leaves it along the normal.
// Work in these two axes so rotated and mirrored diagrams use the same rules.
type axis int

const (
	xAxis axis = iota
	yAxis
)

func axes(side string) (normal, along axis) {
	if lateral(side) {
		return xAxis, yAxis
	}
	return yAxis, xAxis
}

func (a axis) get(p *geo.Point) float64 {
	if a == yAxis {
		return p.Y
	}
	return p.X
}

func (a axis) set(p *geo.Point, v float64) {
	if a == yAxis {
		p.Y = v
	} else {
		p.X = v
	}
}

func (a axis) size(b *geo.Box) float64 {
	if a == yAxis {
		return b.Height
	}
	return b.Width
}

func (a axis) center(b *geo.Box) float64 { return a.get(b.TopLeft) + a.size(b)/2 }

// A single chain of opposing, explicit ports determines the stage order
// even with undirected links and return signals. Honor the requested axis,
// authored coordinates and other placement constraints.
func (p *plan) pipeline(g, part *d2graph.Graph) ([]*host, string) {
	if !g.IsWholeLayout() || g.Root.IsGridDiagram() || g.Root.Shape.Value != "" ||
		g.Root.WidthAttr != nil || g.Root.HeightAttr != nil || len(g.Edges) != len(p.wires) || len(part.Edges)+1 != len(part.Objects) {
		return nil, ""
	}
	for _, o := range g.Root.ChildrenArray {
		h := p.owners[o]
		if h == nil || h.body != nil || o.Shape.Value == d2target.ShapeDiamond ||
			o.Top != nil || o.Left != nil || o.IsGridDiagram() || o.HasIcon() || o.Attributes.LabelPosition != nil {
			return nil, ""
		}
	}
	next := make(map[*host]*host)
	prev := make(map[*host]*host)
	face := ""
	for _, e := range p.wires {
		a, b := p.pins[e.Src], p.pins[e.Dst]
		if a == nil || b == nil || len(a.outside) != 1 || len(b.outside) != 1 ||
			e.Src.Port.Side != a.side || e.Dst.Port.Side != b.side || a.side != opposite(b.side) {
			return nil, ""
		}
		if a.side == "left" || a.side == "top" {
			a, b = b, a
		}
		if face != "" && face != a.side {
			return nil, ""
		}
		face = a.side
		u, v := p.owners[a.node.Parent], p.owners[b.node.Parent]
		if u == v || next[u] != nil && next[u] != v || prev[v] != nil && prev[v] != u {
			return nil, ""
		}
		next[u], prev[v] = v, u
	}
	if dir := g.Root.Direction.Value; dir != "" && lateral(dir) != lateral(face) {
		return nil, ""
	}
	// Following the head must reach every stage, ruling out disconnected cycles.
	for _, o := range g.Root.ChildrenArray {
		if prev[p.owners[o]] != nil {
			continue
		}
		stages := make([]*host, 0, len(part.Objects))
		for stage := p.owners[o]; stage != nil; stage = next[stage] {
			// A spare on the perpendicular axis changes the usable interval.
			for side := range stage.sides {
				if lateral(side) != lateral(face) {
					return nil, ""
				}
			}
			// A permutation needs space for crossings and detours.
			prevIndex := -1
			for _, a := range stage.sides[face] {
				if len(a.outside) == 0 {
					continue
				}
				b := p.pins[a.outside[0]]
				if b == nil || b.index <= prevIndex {
					return nil, ""
				}
				prevIndex = b.index
			}
			stages = append(stages, stage)
		}
		if len(stages) == len(part.Objects) {
			for _, h := range stages {
				h.sharedSpan = make(map[string]float64, 2)
			}
			return stages, face
		}
		break
	}
	return nil, ""
}

// Pin the temporary proxies on a common centerline. Each gap includes
// the protruding markers, one routing channel and the widest caption.
func (p *plan) placePipeline(part *d2graph.Graph, stages []*host, face string) {
	normal, along := axes(face)

	// Center the usable part of each face. A title above one row should
	// not offset every connection coming out of it.
	var header, span, offset float64
	usable := func(h *host) float64 { return along.size(p.proxy[h.node].Box) - h.header }
	for _, h := range stages {
		header = max(header, h.header)
		span = max(span, usable(h))
	}
	for i, h := range stages {
		box := p.proxy[h.node]
		var pos geo.Point
		normal.set(&pos, offset)
		along.set(&pos, header-h.header+(span-usable(h))/2)
		box.Left = &d2graph.Scalar{Value: strconv.Itoa(int(math.Round(pos.X)))}
		box.Top = &d2graph.Scalar{Value: strconv.Itoa(int(math.Round(pos.Y)))}
		if i+1 == len(stages) {
			break
		}

		next := stages[i+1]
		row := h.sides[face]
		back := opposite(face)
		// A matched bank can share a pitch even when its two boxes differ
		// in size. Let larger markers and captions set the minimum pitch.
		common := min(usable(h), usable(next))
		need, _ := h.measureSide(face)
		peerNeed, _ := next.measureSide(back)
		aligned := len(row) == len(next.sides[back]) && common >= max(need, peerNeed)
		if aligned {
			// Spares in different slots are not matched rows.
			for _, a := range row {
				if len(a.outside) > 0 && p.pins[a.outside[0]].index != a.index {
					aligned = false
					break
				}
			}
		}
		if aligned {
			h.sharedSpan[face] = common
			next.sharedSpan[back] = common
		}

		gap := max(88, min(192, 40+wireGap*float64(len(row)-1)))
		for _, a := range row {
			if !lateral(face) {
				gap = max(gap, a.labelH+32)
			} else if aligned {
				gap = max(gap, a.labelW+32)
			} else {
				// A bent run needs space for the caption on one half.
				gap = max(gap, 2*(a.labelW+16))
			}
		}
		offset += normal.size(box.Box) + gap + max(5, h.tabProtrusion(face)) + max(5, next.tabProtrusion(back))
	}
	// As on a fixed port board, these proxy edges no longer constrain
	// placement. The real wires remain in p.wires for routing.
	part.Edges = nil
}
