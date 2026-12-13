package d2ports

import (
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A host with freely placed leaves can occupy a single block in a chain.
// Sending one placement constraint per leaf to the
// host's source or destination would stretch that box to fit all the leaves
// and put every branch in the same rank as the host instead of alongside it.
type branchGroup struct {
	host   *d2graph.Edge
	box    *geo.Box
	offset map[*d2graph.Object]*geo.Point
	side   string
}

func (p *plan) groupBranches(g *d2graph.Graph) {
	if !g.HasEdgeEndpoints() || g.Root.IsGridDiagram() {
		return
	}
	adjacent := make(map[*d2graph.Object][]*d2graph.Edge)
	leaves := make(map[*d2graph.Edge][]*d2graph.Edge)
	for _, o := range g.Objects {
		if target, ok := o.NearTarget(); ok {
			adjacent[target] = append(adjacent[target], nil)
		}
	}
	for _, e := range g.Edges {
		adjacent[e.Src] = append(adjacent[e.Src], e)
		adjacent[e.Dst] = append(adjacent[e.Dst], e)
		if e.SrcEdge != nil {
			leaves[e.SrcEdge] = append(leaves[e.SrcEdge], e)
		}
		if e.DstEdge != nil {
			leaves[e.DstEdge] = append(leaves[e.DstEdge], e)
		}
	}
	free := func(o *d2graph.Object) bool {
		return o.Parent == g.Root && len(o.ChildrenArray) == 0 && o.Port == nil &&
			o.Left == nil && o.Top == nil && o.NearKey == nil && o.ELKLayerConstraint == "" &&
			!o.HasIcon() && !o.HasOutsideBottomLabel() && o.Attributes.LabelPosition == nil
	}
	// At either end, allow one through connection. Leave parallel
	// edges, forks, near targets and bridged wires to the full layout.
	neighbor := func(o *d2graph.Object, host *d2graph.Edge) (*d2graph.Object, bool) {
		if !free(o) || len(adjacent[o]) > 2 {
			return nil, false
		}
		for _, other := range adjacent[o] {
			if other == host {
				continue
			}
			if other == nil || other.IsBranch() || len(leaves[other]) > 0 || (other.Src == o) == (host.Src == o) {
				return nil, false
			}
			peer := other.Src
			if peer == o {
				peer = other.Dst
			}
			return peer, peer != host.Src && peer != host.Dst
		}
		return nil, true
	}
	for host, branches := range leaves {
		prev, ok1 := neighbor(host.Src, host)
		next, ok2 := neighbor(host.Dst, host)
		if !ok1 || !ok2 || host.Src == host.Dst || prev != nil && prev == next ||
			host.SrcTableColumnIndex != nil || host.DstTableColumnIndex != nil {
			continue
		}
		var peers []*d2graph.Object
		for _, e := range branches {
			o := e.Dst
			if e.DstEdge != nil {
				o = e.Src
			}
			if e.SrcEdge != nil && e.DstEdge != nil || !free(o) || len(adjacent[o]) != 1 ||
				e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
				break
			}
			peers = append(peers, o)
		}
		if len(peers) != len(branches) {
			continue
		}
		group := &branchGroup{host: host, offset: make(map[*d2graph.Object]*geo.Point)}
		group.measure(g.Root.Direction.Value, peers, branches, prev != nil || next != nil)
		if p.groups == nil {
			p.groups = make(map[*d2graph.Object]*branchGroup)
		}
		for o := range group.offset {
			p.groups[o] = group
		}
	}
}

func (b *branchGroup) measure(direction string, peers []*d2graph.Object, branches []*d2graph.Edge, through bool) {
	// Work along and across the wire. Only transpose at the boundary.
	horizontal := lateral(direction)
	axes := func(x, y float64) (float64, float64) {
		if horizontal {
			return x, y
		}
		return y, x
	}
	point := func(u, v float64) *geo.Point { return geo.NewPoint(axes(u, v)) }
	src, dst := b.host.Src, b.host.Dst
	switch direction {
	case "left", "right":
		b.side = direction
	case "up":
		b.side = "top"
	default:
		b.side = "bottom"
	}
	if b.host.SrcArrow && !b.host.DstArrow {
		b.side = opposite(b.side)
	}
	if b.side == "left" || b.side == "top" {
		src, dst = dst, src
	}
	a, ha := axes(src.Width, src.Height)
	z, hz := axes(dst.Width, dst.Height)
	caption, depth := axes(float64(b.host.LabelDimensions.Width), float64(b.host.LabelDimensions.Height))
	cross := max(ha/2, hz/2, depth+12)
	pitch, height, stem := 0., 0., max(84, ha/2+32, hz/2+32)
	for i, o := range peers {
		length, h := axes(o.Width, o.Height)
		l := branches[i].LabelDimensions
		span, reach := axes(float64(l.Width), float64(l.Height))
		pitch = max(pitch, length+30, span+32)
		height = max(height, h)
		stem = max(stem, reach+56)
	}
	if through {
		// Keep predecessor and successor on the projected centerline.
		cross = max(cross, stem+height)
	}
	span := max(104, caption+52, pitch*float64(len(peers)))
	b.offset[src] = point(0, cross-ha/2)
	b.offset[dst] = point(a+span, cross-hz/2)
	for i, o := range peers {
		length, _ := axes(o.Width, o.Height)
		b.offset[o] = point(a+span*(float64(i)+.5)/float64(len(peers))-length/2, cross+stem)
	}
	width, height := axes(a+span+z, cross+stem+height)
	b.box = &geo.Box{Width: width, Height: height}
}

func (b *branchGroup) place(x, y float64) {
	for o, offset := range b.offset {
		o.TopLeft = geo.NewPoint(x+offset.X, y+offset.Y)
		if o.HasLabel() {
			o.LabelPosition = new(label.InsideMiddleCenter.String())
		}
	}
	h := b.host
	a, z := boundary(h.Src.Box, b.side), boundary(h.Dst.Box, opposite(b.side))
	traceEndpoint(h.Src, a, z)
	traceEndpoint(h.Dst, z, a)
	h.Route = []*geo.Point{a, z}
	h.IsCurve = false
	if h.Label.Value != "" {
		pos := label.OutsideTopCenter
		if b.side == "bottom" || b.side == "left" {
			pos = label.OutsideBottomCenter
		}
		h.LabelPosition = new(pos.String())
	}
}
