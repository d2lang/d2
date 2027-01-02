package channels

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func (p *plan) fit(f *cell) error {
	if err := p.guard.Add(int64(len(f.children) + len(f.before) + len(f.after) + 1)); err != nil {
		return err
	}
	n := f.node
	if n != nil {
		p.prepareShape(f)
	}
	// Port spacing depends on neighboring arrowheads and through
	// lanes. Size each face in the same order used for attachment.
	f.orderFace(f.before, true)
	f.orderFace(f.after, false)
	if len(f.children) > 0 {
		bank := p.fanColumns(f)
		for i := range f.rows {
			r := &f.rows[i]
			// On a wide rank even a few extra margins per frame can
			// force another row. Compact the simple chains first, before
			// allocating through lanes for a split.
			if len(r.cells) > spanLimit/(4*layoutgraph.ConnectedNodeGap) {
				for _, v := range r.cells {
					v.tight = len(v.children) > 0
				}
			}
		}
		for _, child := range f.children {
			if err := p.fit(child); err != nil {
				return err
			}
		}
		if bank.peers != nil && bank.pack(p) {
			return nil
		}
		if err := p.pack(f); err != nil {
			return err
		}
	}
	if n == nil {
		return nil
	}
	p.sizeFaces(f)
	n.UpdateSpacing()
	t, r, b, l := n.OuterVisualMargins()
	if p.space != nil && n.D2ID != nil {
		m := p.space[*n.D2ID]
		t, r, b, l = max(t, m.Y), max(r, m.X), max(b, m.Y), max(l, m.X)
	}
	if p.horizontal {
		l, r, t, b = t, b, l, r
	}
	if p.reverse {
		t, b = b, t
	}
	f.left, f.right, f.top, f.bottom = l, r, t, b
	p.ports(f, f.before, true)
	p.ports(f, f.after, false)
	if p.dock && n.IsContainer() && len(f.children) == 0 {
		if err := p.boundaryPorts(f, f.before, true); err != nil {
			return err
		}
		if err := p.boundaryPorts(f, f.after, false); err != nil {
			return err
		}
		if a := n.Label; !p.horizontal && a != nil && !a.PositionFixed() && !n.HasIconDecoration() {
			left, right, mid := f.w, f.w, f.w
			face := f.before
			if p.reverse {
				face = f.after
			}
			for _, l := range face {
				x := l.ex
				if p.reverse {
					x = l.dx
				}
				left, right, mid = min(left, x+f.w/2), min(right, f.w/2-x), min(mid, math.Abs(x))
			}
			if mid >= a.Width/2+10 {
				a.Position = label.InsideTopCenter
			} else if right > left {
				a.Position = label.InsideTopRight
			} else {
				a.Position = label.InsideTopLeft
			}
		}
	}
	if n.IsTable() {
		degree := int64(len(f.before) + len(f.after))
		work := degree * int64(nodeshape.NumColumns(n.Shape)+1)
		if !p.horizontal && degree >= 2 && degree <= 12 {
			work += degree * degree * degree * degree
		}
		if err := p.guard.Add(work); err != nil {
			return err
		}
		p.tablePorts(f)
	}
	return nil
}

// Top and bottom margins are in drawing coordinates, even for a
// reversed rank order. Keep automatic labels away from occupied faces.
func (p *plan) prepareShape(f *cell) {
	n := f.node
	top, bottom := len(f.before) > 0, len(f.after) > 0
	if p.reverse {
		top, bottom = bottom, top
	}
	if p.horizontal {
		top, bottom = false, false
	}

	n.TopLeft = &geo.Point{}
	if n.HasIconDecoration() && n.Icon.Position == label.Unset {
		n.Icon.Position = label.InsideMiddleCenter
		if n.IsContainer() {
			n.Icon.Position = label.InsideTopLeft
		}
	}
	if n.Label != nil && n.Label.Position == label.Unset {
		n.Label.Position = label.InsideMiddleCenter
		switch {
		case n.IsContainer():
			n.Label.Position = label.InsideTopCenter
			if top {
				n.Label.Position = label.InsideTopLeft
				if n.HasIconDecoration() {
					n.Label.Position = label.InsideTopRight
				}
			}
		case (n.DesiredWidth != nil && n.Width < n.Label.Width || n.DesiredHeight != nil && n.Height < n.Label.Height) && !n.IsImage() && !n.HasIconDecoration() && !n.IsClass() && !n.IsTable():
			n.Label.Position = label.OutsideTopCenter
			if !p.horizontal {
				n.Label.Position = label.OutsideRightMiddle
			}
		case n.IsImage() || n.HasIconDecoration() || n.ShapeType() == shape.PERSON_TYPE || n.ShapeType() == shape.C4_PERSON_TYPE:
			n.Label.Position = label.OutsideBottomCenter
			if bottom {
				if !top {
					n.Label.Position = label.OutsideTopCenter
				} else {
					n.Label.Position = label.OutsideRightMiddle
				}
			}
		}
	}
	f.w, f.h = p.axes(n.Width, n.Height)
}

// The reserved side of a simple loop is perpendicular to the flow.
// Corner loops have at least one port facing a channel.
func cornerLoop(n *layoutgraph.Node) bool {
	return (n.LoopOffsets[geo.Left] > 0 || n.LoopOffsets[geo.Right] > 0) && (n.LoopOffsets[geo.Top] > 0 || n.LoopOffsets[geo.Bottom] > 0)
}

// Reserve distinct terminals at a busy side. Only the transverse
// dimension can grow, and never on a fixed or aspect-constrained box.
func (p *plan) sizeFaces(v *cell) {
	n := v.node
	if len(v.children) > 0 || n.RigidSize || n.IsImage() || n.IsTable() || n.IsClass() {
		return
	}
	crossFixed, depthFixed := n.DesiredWidth != nil, n.DesiredHeight != nil
	if p.horizontal {
		crossFixed, depthFixed = depthFixed, crossFixed
	}
	// Curved shapes can have much less usable face than their
	// bounding box. Reserve the center of the face for each marker.
	if (!n.Shape.IsRectangular() || n.Shape.AspectRatio1()) && !crossFixed && !depthFixed && v.w > 0 {
		degree := max(len(v.before), len(v.after))
		need := min(360., float64(degree-1)*16+2*layoutgraph.FanCornerInset)
		if v.w*.6 >= float64(degree-1)*12 || degree < 3 {
			need = 0
		}
		for i, face := range [][]*link{v.before, v.after} {
			if span, variable := portSpan(face, i == 0); variable {
				need = max(need, span+2*layoutgraph.FanCornerInset)
			}
		}
		if v.w < need {
			if n.Shape.AspectRatio1() || n.ShapeType() == shape.PERSON_TYPE || n.ShapeType() == shape.C4_PERSON_TYPE {
				v.h = math.Ceil(v.h * need / v.w)
			}
			v.w = need
			n.Width, n.Height = p.axes(v.w, v.h)
		}
	}
	if crossFixed || n.Shape.AspectRatio1() || !n.Shape.IsRectangular() && n.ShapeType() != shape.PACKAGE_TYPE {
		return
	}
	degree := max(len(v.before), len(v.after))
	if degree < 2 {
		return
	}
	// Along a fork the shape can expose a longer face to meet the
	// neighboring centers. Keep the ordinary growth limit.
	need := float64(degree) * layoutgraph.MinArrowheadClearance
	// At a pure fork or join the side faces can serve the outer
	// terminals. Keep enough side length for individual markers.
	if degree >= 3 {
		if len(v.before) == degree && v.before[0].a != v.before[1].a || len(v.after) == degree && v.after[0].b != v.after[1].b {
			if !v.parent.tight {
				need += layoutgraph.MinArrowheadClearance
			}
		}
		// Only direct peers can turn onto a side face. An edge
		// leaving a nested frame needs its own slot on the front.
		sides := true
		for _, l := range v.before {
			sides = sides && l.to == v && l.a.node != nil
		}
		for _, l := range v.after {
			sides = sides && l.from == v && l.b.node != nil
		}
		if sides && len(v.parent.rows[v.rank].cells) == 1 {
			need = min(need, 100)
			if degree >= 7 && !depthFixed {
				// The two fans compete for the same flanks of a hub.
				// Allow each to use half of its terminals on either side.
				slots := len(v.before)/2 + len(v.after)/2
				v.h = max(v.h, 2*layoutgraph.FanCornerInset+float64(slots-1)*16)
			}
		}
	}
	// Corner loops use ports a quarter of the way along the face.
	// Keep all ordinary terminals between the two loop approaches.
	if cornerLoop(n) {
		need = max(need, 2*float64(degree-1)*24+4*layoutgraph.MinPortClearance)
	}
	// Preserve the regular parallel-bundle clearance when a bypass
	// has to clear intermediate ranks. On large drawings keep both
	// dimensions of the prescale, as in the ranked trim policy.
	if v.parent.bypass && len(n.Edges) >= 3 {
		need = max(need, 2*layoutgraph.ConnectedNodeGap)
		if len(p.cells)-1+len(p.wires) > 120 && !depthFixed {
			v.h = max(v.h, 2*layoutgraph.ConnectedNodeGap)
		}
	}
	for _, links := range [][]*link{v.before, v.after} {
		if len(links) != 2 {
			continue
		}
		a, b := links[0].b, links[1].b
		if a == v {
			a, b = links[0].a, links[1].a
		}
		if a == b || a.node == nil || b.node == nil || a.node.IsContainer() || b.node.IsContainer() || a.parent != v.parent || b.parent != v.parent {
			continue
		}
		x, _ := p.axes(a.node.Width, a.node.Height)
		y, _ := p.axes(b.node.Width, b.node.Height)
		span := (x+y)/2 + layoutgraph.NodeGap
		if span+layoutgraph.MinArrowheadClearance <= v.w+max(min(v.w, v.h), layoutgraph.MinFaceGrowthBudget) {
			need = max(need, min(v.w+max(min(v.w, v.h), layoutgraph.MinFaceGrowthBudget), math.Ceil(span)+2*layoutgraph.FanCornerInset))
		}
	}
	for i, ls := range [][]*link{v.before, v.after} {
		if len(ls) > 1 {
			// Only the gaps adjacent to an endpoint label need extra space.
			span, labeled := portSpan(ls, i == 0)
			if labeled {
				need = max(need, span+2*layoutgraph.FanCornerInset)
			}
		}
	}
	if p.returns.hub == v {
		need = max(need, p.returns.width())
	}
	v.w = max(v.w, need)
	n.Width, n.Height = p.axes(v.w, v.h)
}

func portStep(prev, l *link, incoming bool) float64 {
	space := l.frameA
	if incoming {
		space = l.frameB
	}
	return max(24., prev.wire.pitch, l.wire.pitch, 14*float64(space+1))
}

func portSpan(face []*link, incoming bool) (float64, bool) {
	span := 0.
	for i := 1; i < len(face); i++ {
		span += portStep(face[i-1], face[i], incoming)
	}
	return span, len(face) > 1 && span > 24*float64(len(face)-1)
}

func sortPorts(links []*link, incoming bool) {
	peer := func(l *link) float64 {
		if incoming {
			return l.startKey()
		}
		return l.endKey()
	}
	xsort.StableFunc(links, func(a, b *link) int { return cmp.Compare(peer(a), peer(b)) })
}

// If several paths enter the same child, leave room between them
// for connections that stop on its frame. The child's own face is
// fitted first, so the frame cannot spread these paths afterwards.
func (v *cell) orderFace(links []*link, incoming bool) {
	if len(links) < 2 {
		return
	}
	sortPorts(links, incoming)
	if len(v.children) == 0 || len(links) < 3 || len(v.node.Edges) == 0 {
		return
	}
	links = v.frameOrder(links, incoming, false)
	var prev *cell
	last := 0
	for i, l := range links {
		n, gap := l.a, &l.frameA
		if incoming {
			n, gap = l.b, &l.frameB
		}
		if n == v {
			continue
		}
		if prev == n && i > last+1 {
			*gap = max(*gap, uint16(i-last-1))
		}
		prev, last = n, i
	}
}

// A bent route puts both captions to the left of the written edge.
// Map that side into increasing or decreasing order across the rank.
func (p *plan) headExtent(l *link, incoming bool) float64 {
	w := l.wire
	head := w.head(incoming)
	if head == nil {
		return 0
	}
	across, _ := p.axes(head.Width, head.Height)
	if (p.horizontal == p.reverse) != (w.reversed != w.edge.ReversedForLayout) {
		return across + 16
	}
	return -across - 16
}

// The branches of a pure fan can trade places without changing a
// crossing. On a short face, put the leaves with outward-facing labels
// at the extremes so that the text is clear of the other shafts.
func (p *plan) fanLabels(v *cell, links []*link, incoming bool, room float64) bool {
	peer := func(l *link) *cell {
		if incoming {
			return l.a
		}
		return l.b
	}
	first := peer(links[0])
	leaves, caption := true, false
	for i, l := range links {
		u, e := peer(l), l.wire.edge
		if e.HasTableColumn() || e.MovingIcon.Footprint != 0 || e.Style.StrokeWidth != nil || len(l.wire.path) != 1 {
			return false
		}
		leaves = leaves && u.parent == v.parent && u.node != nil && !u.node.IsContainer() &&
			u.rank == first.rank && u.order == first.order+i && len(u.before)+len(u.after) == 1
		caption = caption || l.wire.head(incoming) != nil
	}
	if !caption {
		return false
	}
	extent := func(l *link) float64 { return p.headExtent(l, incoming) }
	if leaves {
		xsort.StableFunc(links, func(a, b *link) int { return cmp.Compare(extent(a), extent(b)) })
		r := &v.parent.rows[first.rank]
		for i, l := range links {
			r.cells[first.order+i] = peer(l)
		}
		r.index(v.parent)
	}
	// Share any slack after reserving the occupied side of each
	// terminal. Compress the gaps only if the face is too short.
	step := func(a, b *link) float64 { return max(12., extent(a), -extent(b)) }
	span := 0.
	for i := 1; i < len(links); i++ {
		span += step(links[i-1], links[i])
	}
	gaps := float64(len(links) - 1)
	pad := max(0., min(12., (room-span)/gaps))
	scale := min(1., room/span)
	offset := -(span*scale + gaps*pad) / 2
	for i, l := range links {
		if i > 0 {
			offset += step(links[i-1], l)*scale + pad
		}
		if incoming {
			l.ex, l.slotB, l.pitchB = offset, i, 12*scale+pad
		} else {
			l.dx, l.slotA, l.pitchA = offset, i, 12*scale+pad
		}
	}
	return true
}

func (p *plan) ports(v *cell, links []*link, incoming bool) {
	if len(links) == 1 && links[0].wire.edge.IsNestedProxy {
		l := links[0]
		e := l.wire.edge
		a := e.FromAnchor
		if e.To == v.node {
			a = e.ToAnchor
		}
		if a.Valid && (v.node == e.To || v.node == e.From) {
			x, _ := p.axes(a.X+a.Width/2, a.Y+a.Height/2)
			if incoming {
				l.ex = x - v.w/2
			} else {
				l.dx = x - v.w/2
			}
		}
	}
	if len(links) < 2 {
		return
	}
	count := 0
	for _, l := range links {
		if incoming && l.b == v || !incoming && l.a == v {
			count++
		}
	}
	if count == 0 {
		return
	}
	if count < len(links) {
		p.framePorts(v, links, incoming)
		return
	}
	span, labeled := portSpan(links, incoming)
	scale := 1.
	if labeled {
		room := max(0., v.w-2*min(layoutgraph.FanCornerInset, v.w/5))
		if span > room && (v.labeledBefore && incoming || v.labeledAfter && !incoming) && p.fanLabels(v, links, incoming, room) {
			return
		}
		scale = min(1., room/span)
	}
	pitch := min(24., (v.w-2*layoutgraph.FanCornerInset)/float64(max(1, count-1)))
	if count > 1 && pitch < layoutgraph.MinArrowheadClearance && v.w >= float64(count)*layoutgraph.MinArrowheadClearance {
		pitch = layoutgraph.MinArrowheadClearance
	}
	idx := 0
	if cornerLoop(v.node) {
		room := v.w/2 - 2*layoutgraph.MinPortClearance
		if v.node.IsTable() {
			room = v.w*0.75 - 2*layoutgraph.MinPortClearance
		}
		pitch = min(pitch, max(layoutgraph.MinPortClearance, room/float64(count-1)))
	} else if !v.node.Shape.IsRectangular() {
		// A small curved face can have less than one full inset
		// left after clipping. Keep its markers distinct.
		pitch = max(pitch, min(layoutgraph.MinPortClearance, v.w*.6/float64(count-1)))
	}
	pitch = max(0, pitch)
	returning := incoming && p.returns.hub == v && v.w >= p.returns.width()
	if returning {
		pitch = layoutgraph.MinArrowheadClearance
	}
	offset := -pitch * float64(count-1) / 2
	if returning {
		offset -= pitch * float64(p.returns.lanes)
	}
	if labeled {
		offset = -span * scale / 2
	}
	for i, l := range links {
		if returning && i == p.returns.split {
			offset += pitch * 2 * float64(p.returns.lanes)
		}
		if labeled && i > 0 {
			offset += scale * portStep(links[i-1], l, incoming)
		}
		if incoming && l.b == v {
			l.ex = offset
			l.slotB = idx
			l.pitchB = pitch
		} else if !incoming && l.a == v {
			l.dx = offset
			l.slotA = idx
			l.pitchA = pitch
		} else {
			continue
		}
		idx++
		if !labeled {
			offset += pitch
		}
	}
}

// Through paths can cross before reaching the frame. Keep the frame
// terminals in peer order, but open slots between the children in the
// order in which the paths actually pass through the boundary. Use
// rank keys before fitting the children and measured positions after.
func (v *cell) frameOrder(ls []*link, incoming, measured bool) []*link {
	host := func(l *link) *cell {
		if incoming {
			return l.b
		}
		return l.a
	}
	var through []*link
	for _, l := range ls {
		if host(l) != v {
			through = append(through, l)
		}
	}
	if len(through) < 2 || len(through) == len(ls) {
		return ls
	}
	at := func(l *link) float64 {
		if incoming {
			if measured {
				return l.b.port(v, l.ex)
			}
			return l.endKey()
		}
		if measured {
			return l.a.port(v, l.dx)
		}
		return l.startKey()
	}
	xsort.StableFunc(through, func(a, b *link) int { return cmp.Compare(at(a), at(b)) })
	order := append([]*link(nil), ls...)
	for i, l := range ls {
		if host(l) != v {
			order[i] = through[0]
			through = through[1:]
		}
	}
	return order
}

// Insert each run of frame terminals between the two neighboring
// child paths.
func (p *plan) framePorts(v *cell, ls []*link, incoming bool) {
	ls = v.frameOrder(ls, incoming, true)
	limit := max(0, v.w/2-layoutgraph.FanCornerInset)
	left := -limit - 24
	first := 0
	for i := 0; i <= len(ls); i++ {
		right := limit + 24
		if i < len(ls) {
			n, dx := ls[i].a, ls[i].dx
			if incoming {
				n, dx = ls[i].b, ls[i].ex
			}
			if n == v {
				continue
			}
			right = n.port(v, dx) - v.x
		}
		if first < i {
			pitch := min(24., max(0., right-left)/float64(i-first+1))
			start := max(left+pitch, min(-pitch*float64(i-first-1)/2, right-pitch*float64(i-first)))
			// On a mixed face there is no room to move the children's
			// ports. Share each gap with the caption that opens into it.
			// Use the same spacing at both ends of parallel connections.
			step := func(j int) float64 {
				if j == 0 || j == len(ls) {
					return 18
				}
				a, b := ls[j-1], ls[j]
				d := max(14., p.headExtent(a, incoming), -p.headExtent(b, incoming))
				if a.from == b.from && a.to == b.to {
					d = max(d, p.headExtent(a, !incoming), -p.headExtent(b, !incoming))
				}
				return d
			}
			reserve := false
			if v.labeledBefore && incoming || v.labeledAfter && !incoming {
				lo, hi := left+step(first), right-step(i)
				span := 0.
				for j := first + 1; j < i; j++ {
					span += step(j)
				}
				if span <= hi-lo {
					start = max(lo, min(-span/2, hi-span))
					reserve = true
				}
			}
			for j, l := range ls[first:i] {
				if incoming {
					l.ex = start
					l.slotB = -1
				} else {
					l.dx = start
					l.slotA = -1
				}
				if reserve {
					start += step(first + j + 1)
				} else {
					start += pitch
				}
			}
		}
		left = right
		first = i + 1
	}
}

// Once both frames have been fitted their boundary offsets are
// known. Terminals on the frame and paths to its children share one
// apparent peer, so order the other face by the physical ports.
func (v *cell) matchPorts(links []*link, incoming bool) {
	if len(links) < 2 {
		return
	}
	mixed := false
	for _, l := range links {
		if l.wire.pitch > 0 || l.wire.edge.HasTableColumn() || incoming && (l.b != v || l.to != v) || !incoming && (l.a != v || l.from != v) {
			return
		}
		if incoming && l.slotB < 0 || !incoming && l.slotA < 0 {
			return
		}
		if incoming && l.slotA < 0 || !incoming && l.slotB < 0 {
			mixed = true
		}
	}
	if !mixed {
		return
	}
	coord := func(l *link) float64 {
		if incoming {
			return l.x1()
		}
		return l.x2()
	}
	xsort.StableFunc(links, func(a, b *link) int { return cmp.Compare(coord(a), coord(b)) })
	for i, l := range links {
		if incoming {
			l.slotB = i
			l.ex = l.pitchB * (float64(i) - float64(len(links)-1)/2)
		} else {
			l.slotA = i
			l.dx = l.pitchA * (float64(i) - float64(len(links)-1)/2)
		}
	}
}

// Resolve a descendant port in the coordinate space of the channel.
func (v *cell) port(block *cell, off float64) float64 {
	for v != block {
		off += v.x - v.parent.w/2
		v = v.parent
	}
	return v.x + off
}

func (l *link) x1() float64 { return l.a.port(l.from, l.dx) }
func (l *link) x2() float64 { return l.b.port(l.to, l.ex) }

// Pool adjacent blocks whose desired positions violate the minimum gap.
// Each pool then moves as one, preserving its internal separations.
type alignmentPool struct {
	start, end int
	x          float64
}

func (p *plan) align(f *cell) {
	widest := 0
	for _, r := range f.rows {
		widest = max(widest, len(r.cells))
		x := 0.0
		for i, v := range r.cells {
			if i > 0 {
				x += cellGap(r.cells[i-1], v)
			}
			v.x = x + v.left + v.w/2
			x = v.x + v.w/2 + v.right
		}
		for _, v := range r.cells {
			v.x -= x / 2
		}
	}
	if len(f.rows) < 2 || p.wrapped {
		return
	}
	pools := make([]alignmentPool, widest)
	for pass := 0; pass < 6; pass++ {
		for k := range f.rows {
			i := k
			if pass%2 == 1 {
				i = len(f.rows) - 1 - k
			}
			row := f.rows[i].cells
			base, count := 0.0, 0
			for j, v := range row {
				total, num := 0.0, 0
				for _, l := range v.before {
					if l.to == v {
						total += l.x1() - (l.x2() - v.x)
						num++
					}
				}
				follows := len(v.after) > 1
				for _, l := range v.after {
					if l.from != v || len(l.to.before) != 1 {
						follows = false
						break
					}
				}
				if follows {
					total = 0
					num = 0
				}
				for _, l := range v.after {
					if l.from == v {
						total += l.x2() - (l.x1() - v.x)
						num++
					}
				}
				want := v.x
				if num > 0 {
					want = total / float64(num)
				}
				if j > 0 {
					base += cellGap(row[j-1], v)
				}
				base += v.left + v.w/2
				v.target = base
				pools[count] = alignmentPool{j, j + 1, want - base}
				count++
				for count > 1 && pools[count-2].x > pools[count-1].x {
					a, b := &pools[count-2], &pools[count-1]
					a.x += (b.x - a.x) * float64(b.end-b.start) / float64(b.end-a.start)
					a.end = b.end
					count--
				}
				base += v.w/2 + v.right
			}
			for _, pool := range pools[:count] {
				for _, v := range row[pool.start:pool.end] {
					v.x = math.Round(v.target+pool.x-v.w/2) + v.w/2
				}
			}
		}
	}
}

// Only a chain entered at its start and left at its end has no
// intervening terminals to route around. Keep the full gutter whenever
// external and internal wires can compete for the same side.
func (p *plan) compactStrip(f *cell) bool {
	if len(f.rows) == 0 || len(f.children) != len(f.rows) || len(f.loose) > 0 {
		return false
	}
	// A frame around a single terminal needs only title clearance.
	// Keep the ordinary margin for competing exits and captions.
	if len(f.rows) == 1 {
		if len(f.before)+len(f.after) != 1 {
			return false
		}
		var l *link
		if len(f.before) == 1 {
			l = f.before[0]
		} else {
			l = f.after[0]
		}
		// The link can span a parent boundary. Either projected
		// endpoint may have competing connections in that case.
		busySource := l.from != f && len(l.from.children) > 0 && len(l.from.after) > 1
		busyTarget := l.to != f && len(l.to.children) > 0 && len(l.to.before) > 1
		if busySource || busyTarget || l.wire.edge.Label != nil || l.wire.pitch != 0 {
			return false
		}
	}
	if len(f.node.Edges) > 0 && len(f.before)+len(f.after) <= len(f.node.Edges) {
		return false
	}
	for _, e := range f.node.Edges {
		if e.Label != nil || e.IsLoop() || e.To != f.node && e.To.IsDescendantOf(f.node) || e.From != f.node && e.From.IsDescendantOf(f.node) {
			return false
		}
	}
	for _, v := range f.children {
		if v.node.IsContainer() && len(f.rows) > 1 || len(f.rows[v.rank].cells) != 1 || len(v.node.LoopOffsets) > 0 || !p.stack && !f.tight && len(v.node.Edges) > 2 {
			return false
		}
		for _, e := range v.node.Edges {
			if e.From == v.node && e.To.Container != f.node && v.rank != len(f.rows)-1 ||
				e.To == v.node && e.From.Container != f.node && v.rank != 0 {
				return false
			}
		}
	}
	return true
}

func (p *plan) pack(f *cell) error {
	straight, err := p.columns(f)
	if err != nil {
		return err
	}
	if !straight {
		if len(f.spine) > 0 {
			f.alignSpine()
		} else if !p.sharedBands(f) {
			p.align(f)
			p.separate(f)
			p.snap(f)
		}
		if f == p.root && p.returns.hub != nil {
			p.returns.align()
		}
		if err := p.outerTracks(f); err != nil {
			return err
		}
		for _, v := range f.children {
			v.matchPorts(v.before, true)
			v.matchPorts(v.after, false)
			p.faceLanes(v)
		}
		p.straighten(f)
		if err := p.splitLanes(f); err != nil {
			return err
		}
	}
	compact := f.node != nil && p.compactStrip(f) && f.node.Shape.IsRectangular() && !f.node.HasIconDecoration() &&
		f.node.DesiredWidth == nil && f.node.DesiredHeight == nil && !f.node.RigidSize &&
		(f.node.Label == nil || !f.node.Label.PositionFixed())
	x0, x1 := math.Inf(1), math.Inf(-1)
	y := 0.0
	for i := range f.rows {
		r := &f.rows[i]
		r.y = y
		r.height = 0
		for _, v := range r.cells {
			x0 = min(x0, v.x-v.w/2-v.left)
			x1 = max(x1, v.x+v.w/2+v.right)
			r.height = max(r.height, v.h+v.top+v.bottom)
		}
		for _, v := range r.cells {
			v.y = y + v.top
			if v.group == 0 || len(v.in)+len(v.out) != 0 {
				v.y += math.Round((r.height - v.h - v.top - v.bottom) / 2)
			} else if p.reverse {
				v.y += r.height - v.h - v.top - v.bottom
			}
		}
		if r.stair {
			offset := 0.
			for j := range r.cells {
				if !p.outerReverse {
					j = len(r.cells) - 1 - j
				}
				v := r.cells[j]
				v.y += offset
				r.height = max(r.height, v.y+v.h+v.bottom-y)
				offset += v.h/2 + 14
			}
		}
		y += r.height
		if i < len(f.rows)-1 {
			if err := p.tracks(r, y, compact); err != nil {
				return err
			}
			if !r.reserve && f.node != nil {
				for _, l := range r.links {
					if a := l.wire.edge.Label; a != nil {
						w, _ := p.axes(a.Width, a.Height)
						if w > 0 && math.Abs(l.x1()-l.x2()) < 1 {
							x0 = min(x0, l.x1()-w-8)
							x1 = max(x1, l.x1()+w+8)
						}
					}
				}
			}
			if r.reserve {
				for _, l := range r.links {
					x0 = min(x0, l.via-l.lo, l.from.x-l.from.w/2-l.from.left)
					x1 = max(x1, l.via+l.hi, l.from.x+l.from.w/2+l.from.right)
				}
			}
			y += r.gap
		}
	}
	if len(f.loose) > 0 {
		if math.IsInf(x0, 1) {
			x0, x1 = 0, -layoutgraph.NodeGap
		}
		// Keep siblings with a common parent connector on one line.
		// A second loose row would block their path to the frame.
		oneRow := f.node != nil && (len(f.loose) == len(f.children) || len(f.rows) == 1 && len(f.node.Edges) > 0)
		w, h := packLoose(f.loose, x1+layoutgraph.NodeGap, oneRow, f == p.root && f.node != nil && f.connectedBranches() && p.stack)
		x1 += layoutgraph.NodeGap + w
		y = max(h, y)
	}
	f.w, f.h = math.Ceil(x1-x0), y
	dx, dy := -x0, 0.0
	if n := f.node; n != nil {
		width, height := p.axes(f.w, f.h)
		pad := n.Graph.ContainerPadding(n, false)
		// A chain in a frame already carries a full local rank gap
		// for each stage. Keep a title band above the content without
		// repeating that gap on all four sides of every such frame.
		header := 0.
		if compact {
			inset := 28.
			if f.tight {
				inset = 8
			}
			if len(n.Edges) > 0 || f == p.root && !p.stack {
				// A reversed chain also needs room for the return wire
				// between its children and the side of the frame.
				inset += 16
			}
			if n.Label != nil {
				header = max(0, n.Label.Height+20-inset)
			}
			pad = layoutgraph.UniformSpacing(inset)
		}
		n.Width, n.Height = n.FittedDimensions(width, height+header, pad)
		offset := n.InsidePlacement(width, height+header, pad)
		// A square can have a large surplus on one axis. Keep the
		// group centered inside the available area after padding.
		if n.Shape.AspectRatio1() && n.Shape.IsRectangular() {
			offset.X = math.Round((n.Width - width + pad.Left() - pad.Right()) / 2)
			offset.Y = math.Round((n.Height - height - header + pad.Top() - pad.Bottom()) / 2)
		}
		if compact && f.tight && !p.horizontal && n.Label != nil && n.Label.Position == label.InsideTopLeft {
			offset.X = n.Width - width - n.InsideOrigin(width, height+header, pad).X
		}
		offset.Y += header
		x, y := p.axes(offset.X, offset.Y)
		f.w, f.h = p.axes(n.Width, n.Height)
		if p.reverse {
			y = f.h - y - p.axesHeight(width, height)
		}
		dx += x
		dy += y
		if p.horizontal && !p.stack && f == p.root && n.Label != nil && n.DesiredHeight == nil && len(f.rows) > 1 {
			gap := 0.
			count := 0
			for _, c := range f.children {
				for _, e := range c.node.Edges {
					if e.To == c.node && !e.From.IsDescendantOf(n) {
						count++
					}
				}
				if count > 0 {
					gap = max(gap, n.Label.Height+34+22*float64(count-1)-x)
				}
			}
			dx += gap
			f.w += gap
			n.Height += gap
		}
		if !p.horizontal && (n.Label != nil || n.HasIconDecoration()) {
			left, right := 0., 0.
			if n.Label != nil {
				if n.Label.Position == label.InsideTopLeft {
					left = n.Label.Width + 14
					if f.tight {
						left -= 2
					}
				}
				if n.Label.Position == label.InsideTopRight {
					right = n.Label.Width + 14
				}
			}
			if n.HasIconDecoration() {
				if n.Icon.Position == label.InsideTopLeft {
					left = max(left, n.IconSize(n.Icon.Position)+14)
				}
				if n.Icon.Position == label.InsideTopRight {
					right = max(right, n.IconSize(n.Icon.Position)+14)
				}
			}
			face := f.before
			if p.reverse {
				face = f.after
			}
			for _, l := range face {
				a := l.b
				slot := l.ex
				if p.reverse {
					a = l.a
					slot = l.dx
				}
				if a == f {
					continue
				}
				off := a.port(f, slot) - f.x + f.w/2 + dx
				if left > 0 && off < left {
					grow := math.Ceil(left - off)
					f.w += grow
					dx += grow
				} else if right > 0 && f.w-off < right {
					f.w = math.Ceil(off + right)
				}
			}
			n.Width = f.w
		}
		// Keep a center-aligned outside icon clear of the child ports
		// crossing its border. Shift the header with the enclosing frame.
		if n.HasIconDecoration() {
			pos := n.Icon.Position
			near := p.horizontal && pos == label.OutsideLeftMiddle || !p.horizontal && pos == label.OutsideTopCenter
			far := p.horizontal && pos == label.OutsideRightMiddle || !p.horizontal && pos == label.OutsideBottomCenter
			if near || far {
				face := f.before
				if near == p.reverse {
					face = f.after
				}
				margin := n.IconSize(pos)/2 + 12
				lo, hi := math.Inf(1), math.Inf(-1)
				for _, l := range face {
					v, off := l.b, l.ex
					if near == p.reverse {
						v, off = l.a, l.dx
					}
					if v == f {
						continue
					}
					x := v.port(f, off) - f.x + dx
					lo, hi = min(lo, x), max(hi, x)
				}
				if lo < margin && hi > -margin {
					pad := math.Ceil(2 * min(margin-lo, margin+hi))
					if -lo < hi {
						dx += pad
					}
					f.w += pad
					n.Width, n.Height = p.axes(f.w, f.h)
				}
			}
		}
		// Making room for a title or icon can widen one side after
		// fitting. Grow the other side too for equal-aspect shapes.
		if n.Shape.AspectRatio1() && f.w > f.h {
			dy += math.Floor((f.w - f.h) / 2)
			f.h = f.w
			n.Width, n.Height = f.w, f.h
		}
	}
	for _, v := range f.loose {
		v.x += dx
		v.y += dy
	}
	for _, r := range f.rows {
		for _, v := range r.cells {
			v.x += dx
			v.y += dy
		}
		for _, l := range r.links {
			l.turn += dy
			if l.band {
				l.via += dx
				l.turn2 += dy
				l.mid += dy
			}
		}
	}
	return nil
}

func (p *plan) axesHeight(w, h float64) float64 {
	if p.horizontal {
		return w
	}
	return h
}

func (p *plan) place(f *cell, ox, oy float64) {
	place := func(v *cell) {
		v.x += ox
		v.y += oy
		if n := v.node; n != nil {
			top := v.y
			if p.reverse {
				top += v.h
			}
			n.TopLeft = p.point(v.x-v.w/2, top)
			p.place(v, v.x-v.w/2, v.y)
		}
	}
	for _, r := range f.rows {
		for _, l := range r.links {
			l.turn += oy
			if l.band {
				l.via += ox
				l.turn2 += oy
				l.mid += oy
			}
		}
		for _, v := range r.cells {
			place(v)
		}
	}
	for _, v := range f.loose {
		place(v)
	}
}

func packLoose(cells []*cell, origin float64, singleRow, stack bool) (float64, float64) {
	cols := int(math.Ceil(math.Sqrt(float64(len(cells)))))
	if singleRow && len(cells) <= 12 {
		cols = len(cells)
		if stack {
			cols = 1
		}
	}
	width, height := 0., 0.
	for len(cells) > 0 {
		row := cells[:min(cols, len(cells))]
		x, h := 0., 0.
		for _, v := range row {
			v.x = origin + x + v.left + v.w/2
			v.y = height + v.top
			x += v.left + v.w + v.right + layoutgraph.NodeGap
			h = max(h, v.top+v.h+v.bottom)
		}
		width = max(width, x-layoutgraph.NodeGap)
		height += h + layoutgraph.NodeGap
		cells = cells[len(row):]
	}
	return width, height - layoutgraph.NodeGap
}

// Separate disconnected components on the cross axis even when their
// widest nodes occupy different rows.
func (p *plan) separate(f *cell) {
	count := 0
	for _, v := range f.children {
		count = max(v.group, count)
	}
	if count < 2 {
		return
	}
	type interval struct{ lo, hi, dx float64 }
	bands := make([]interval, count+1)
	for i := range bands {
		bands[i].lo = math.Inf(1)
		bands[i].hi = math.Inf(-1)
	}
	for _, r := range f.rows {
		for _, v := range r.cells {
			b := &bands[v.group]
			b.lo = min(b.lo, v.x-v.w/2-v.left)
			b.hi = max(b.hi, v.x+v.w/2+v.right)
		}
	}
	for _, r := range f.rows {
		for _, l := range r.links {
			b := &bands[l.from.group]
			// Outermost components can put an endpoint caption on the
			// open side. In an interior component both sides face wires.
			if l.wire.pitch > 0 && l.from.group > 1 && l.from.group < count {
				for i, x := range [2]float64{l.x1(), l.x2()} {
					extent := p.headExtent(l, i == 1)
					b.lo = min(b.lo, x+extent)
					b.hi = max(b.hi, x+extent)
				}
			}
			if a := l.wire.edge.Label; a != nil {
				w, _ := p.axes(a.Width, a.Height)
				x := (l.x1() + l.x2()) / 2
				b.lo = min(b.lo, x-w/2)
				b.hi = max(b.hi, x+w/2)
			}
		}
	}
	x := 0.
	for i := 1; i <= count; i++ {
		b := &bands[i]
		b.dx = x - b.lo
		x += b.hi - b.lo + layoutgraph.NodeGap
	}
	for _, r := range f.rows {
		for _, v := range r.cells {
			v.x += bands[v.group].dx
		}
	}
}
