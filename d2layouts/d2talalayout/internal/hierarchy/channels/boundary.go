package channels

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// When the inner ranks run against the enclosing flow, an inner
// neighbor can hide the terminal. Reserve a side of the inner frame
// for each direction of travel.
func (p *plan) portal(n *layoutgraph.Node, frame *cell, incoming bool) (float64, bool) {
	x, y := p.axes(n.TopLeft.X, n.TopLeft.Y)
	w, d := p.axes(n.Width, n.Height)
	if len(n.Edges) > 1 {
		for _, e := range n.Edges {
			other := e.From
			if other == n {
				other = e.To
			}
			if other == n || other.Container != n.Container || other.TopLeft == nil {
				continue
			}
			a, b := p.axes(other.TopLeft.X, other.TopLeft.Y)
			span, depth := p.axes(other.Width, other.Height)
			if (incoming != p.reverse && b+depth <= y || incoming == p.reverse && b >= y+d) && a-6 < x+w/2 && a+span+6 > x+w/2 {
				// Give the furthest terminal the outer track, so that the
				// nearer ones can peel off without crossing it.
				offset := 20.
				if !p.horizontal && incoming && len(frame.before) == 1 && len(frame.after) > 1 {
					for _, l := range frame.after {
						if l.wire.leave == other && (l.wire.reconnect || l.wire.around != nil) {
							if peer := frame.before[0].a.node; peer != nil {
								span, _ := p.axes(peer.Width, peer.Height)
								offset = min(60, span/2+30)
							}
							break
						}
					}
				}
				if n.Container == frame.node {
					links := frame.after
					if incoming {
						links = frame.before
					}
					for _, l := range links {
						end := l.wire.leave
						if incoming {
							end = l.wire.enter
						}
						if end == nil || end == n || end.Container != n.Container {
							continue
						}
						u, v := p.axes(end.TopLeft.X, end.TopLeft.Y)
						width, _ := p.axes(end.Width, end.Height)
						if u < x+w && u+width > x && (v < y) == (incoming != p.reverse) {
							offset += 22
						}
					}
				}
				if incoming != frame.mirror {
					return min(a, x) - offset, true
				}
				return max(a+span, x+w) + offset, true
			}
		}
	}
	return x + w/2, false
}

func (p *plan) fraction(n *layoutgraph.Node, f *cell, incoming bool) float64 {
	x, _ := p.portal(n, f, incoming)
	width, _ := p.axes(f.node.Width, f.node.Height)
	return x/max(1., width) - .5
}

func (l *link) startKey() float64 { return l.a.key + l.insetA*l.a.scale }
func (l *link) endKey() float64   { return l.b.key + l.insetB*l.b.scale }

// Two adjacent senders may feed a row of branches that all lead to
// the same sink. A sender behind its peer can use both sides. Split
// those lanes between the two flanks, keeping the peer in the middle.
// Each half then has only one unavoidable crossing per pair of branches.
func (p *plan) orderBranches(parent *cell, r *row) {
	if len(r.cells) < 2 {
		return
	}
	type branch struct {
		v    *cell
		a, b *link
		key  float64
	}
	var source *cell
	var a, b, single, sink *layoutgraph.Node
	var both []branch
	var rest []*cell
	for _, v := range r.cells {
		if v.node == nil || len(v.after) != 1 || v.after[0].wire.reversed || len(v.before) == 0 || len(v.before) > 2 {
			return
		}
		if sink == nil {
			sink = v.after[0].wire.edge.To
		} else if sink != v.after[0].wire.edge.To {
			return
		}
		for _, l := range v.before {
			if l.wire.reversed || l.from.node == nil || source != nil && l.from != source {
				return
			}
			source = l.from
		}
		x := v.before[0]
		if len(v.before) == 1 {
			if single != nil && single != x.wire.edge.From {
				return
			}
			single = x.wire.edge.From
			rest = append(rest, v)
			continue
		}
		y := v.before[1]
		if a == nil {
			a, b = x.wire.edge.From, y.wire.edge.From
			if a == b || a.Container != source.node || b.Container != source.node {
				return
			}
			// The earlier sender has the free face behind the other.
			if x.wire.leave != nil {
				u, v := p.axes(a.TopLeft.X, a.TopLeft.Y)
				z, t := p.axes(b.TopLeft.X, b.TopLeft.Y)
				w, d := p.axes(a.Width, a.Height)
				h, s := p.axes(b.Width, b.Height)
				if z+h <= u || u+w <= z {
					for _, e := range b.Edges {
						if e.To == b && e.From != a && !e.From.IsDescendantOf(source.node) {
							a, b = b, a
							break
						}
					}
				} else if (v+d/2 > t+s/2) != p.reverse {
					a, b = b, a
				}
			} else if x.a.node != nil {
				a, b = b, a
			}
		}
		if x.wire.edge.From != a {
			x, y = y, x
		}
		if x.wire.edge.From != a || y.wire.edge.From != b {
			return
		}
		item := branch{v: v, a: x, b: y, key: x.endKey() - y.endKey()}
		if x.b != y.b {
			if len(v.rows) == 0 || len(v.rows[0].cells) != 2 || !slices.Contains(v.rows[0].cells, x.b) || !slices.Contains(v.rows[0].cells, y.b) {
				return
			}
			item.key = 0
		} else {
			u, t := x.wire.enter, y.wire.enter
			if u == nil || t == nil || u == t || u.Container != v.node || t.Container != v.node {
				return
			}
			_, cy := p.axes(u.TopLeft.X, u.TopLeft.Y)
			_, dy := p.axes(t.TopLeft.X, t.TopLeft.Y)
			_, h := p.axes(u.Width, u.Height)
			_, k := p.axes(t.Width, t.Height)
			if cy+h <= dy || dy+k <= cy {
				item.key = 0
			}
		}
		both = append(both, item)
	}
	if len(both) < 2 || single != nil && single != a && single != b {
		return
	}
	projected := both[0].a.wire.leave != nil
	if !projected {
		n := len(both) + 1
		if single == a {
			n += len(rest)
		}
		if len(source.rows) != 2 || len(source.rows[1].cells) != n || len(source.after) != 2*len(both)+len(rest) {
			return
		}
		for _, c := range source.rows[1].cells {
			if c.node != nil && c.node != b || c.node == nil && (len(c.after) != 1 || c.after[0].wire.edge.From != a) {
				return
			}
		}
		for _, l := range source.after {
			if l.wire.edge.From == a && (l.a.node != nil || l.a.parent != source) || l.wire.edge.From == b && l.a.node != b {
				return
			}
		}
	}
	// Reverse assignment costs only a lane swap in an aligned
	// frame. Give the fixed, perpendicular terminals first choice.
	xsort.StableFunc(both, func(l, r branch) int { return cmp.Compare(l.key, r.key) })
	left := len(both) / 2
	first := both[0].a.insetA < both[0].b.insetA
	if first {
		left = len(both) - left
	}
	seq := r.cells[:0]
	if single == a && first {
		seq = append(seq, rest...)
	}
	cut := 0
	for i, pair := range both {
		if i == left {
			cut = len(seq)
			if single == b {
				seq = append(seq, rest...)
			}
		}
		v, x, y := pair.v, pair.a, pair.b
		seq = append(seq, v)
		if i >= left {
			x, y = y, x
		}
		if x.b != y.b {
			v.rows[0].cells[0], v.rows[0].cells[1] = x.b, y.b
		} else if x.insetB > y.insetB {
			if pair.key == 0 {
				v.mirror = true
			} else {
				p.reversePair(v, pair.a, pair.b)
			}
		}
		if projected && first != (i < left) && pair.a.wire.around == nil {
			pair.a.wire.reconnect = true
		}
	}
	if single == a && !first {
		seq = append(seq, rest...)
	}
	r.index(parent)
	if !projected {
		s := &source.rows[1]
		xsort.StableFunc(s.cells, func(l, h *cell) int {
			order := func(c *cell) int {
				if c.node != nil {
					return 2*cut - 1
				}
				return 2 * c.after[0].to.order
			}
			return order(l) - order(h)
		})
		s.index(source)
	}
}

func (p *plan) reversePair(v *cell, a, b *link) {
	u, t := a.wire.enter, b.wire.enter
	for _, e := range t.Edges {
		if e.From == t && e.To == u {
			a, b = b, a
			u, t = t, u
			break
		}
	}
	x, _ := p.axes(u.TopLeft.X, u.TopLeft.Y)
	rx, _ := p.axes(t.TopLeft.X, t.TopLeft.Y)
	w, _ := p.axes(u.Width, u.Height)
	span, _ := p.axes(t.Width, t.Height)
	if span < 38 {
		return
	}
	track := x - 11
	if rx < x {
		track = x + w + 11
	}
	width, _ := p.axes(v.node.Width, v.node.Height)
	b.insetB = track/width - .5
	b.wire.around = u
}

func (c *cell) connectedBranches() bool {
	if len(c.loose) < 2 {
		return false
	}
	for _, s := range c.loose {
		if len(s.children) == 0 || len(s.edges) == 0 {
			return false
		}
	}
	// Group branches with the same incoming and outgoing bundles
	// before placing their containing frame.
	for _, s := range c.loose {
		s.seen = 0
		for _, v := range s.children {
			s.seen += len(v.node.Edges)
		}
		s.seen -= len(s.edges) * 2
	}
	xsort.StableFunc(c.loose, func(a, b *cell) int { return a.seen - b.seen })
	return true
}

func projectPorts(edges []*layoutgraph.Edge, split map[*layoutgraph.Node]*scope) bool {
	for _, e := range edges {
		a, b := split[e.From], split[e.To]
		if a == nil && b == nil {
			continue
		}
		if e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.HasTableColumn() || e.From.IsContainer() || e.To.IsContainer() {
			return false
		}
	}
	return true
}

func (s *scope) spacePorts(nodes []*layoutgraph.Node) {
	if s.frame == nil {
		return
	}
	for _, n := range nodes {
		if n.IsContainer() || !n.Shape.IsRectangular() || n.RigidSize || n.IsImage() || n.IsClass() || n.IsTable() || n.Shape.AspectRatio1() {
			continue
		}
		incoming, outgoing := 0, 0
		for _, e := range n.Edges {
			if e.From == n && !e.To.IsDescendantOf(s.frame) {
				outgoing++
			}
			if e.To == n && !e.From.IsDescendantOf(s.frame) {
				incoming++
			}
		}
		count := max(incoming, outgoing)
		if count < 2 {
			continue
		}
		// A connection to a hidden terminal turns onto the side.
		// Give these arrivals room for distinct arrowheads too.
		if !s.stack && count > 2 {
			depth := 16 + float64(count-1)*14
			if s.dir.IsHorizontal() {
				if n.DesiredWidth == nil {
					n.Width = max(n.Width, depth)
				}
			} else if n.DesiredHeight == nil {
				n.Height = max(n.Height, depth)
			}
		}
		need := float64(count)*layoutgraph.MinArrowheadClearance + 12
		if s.dir.IsHorizontal() == s.stack {
			if n.DesiredWidth == nil {
				n.Width = max(n.Width, need)
			}
		} else if n.DesiredHeight == nil {
			n.Height = max(n.Height, need)
		}
	}
}

func (p *plan) boundaryPorts(frame *cell, ls []*link, incoming bool) error {
	for i, l := range ls {
		child := l.wire.leave
		if incoming {
			child = l.wire.enter
		}
		if child == nil {
			continue
		}
		if err := p.guard.Add(int64(len(ls) + len(child.Edges))); err != nil {
			return err
		}
		x, side := p.portal(child, frame, incoming)
		w, d := p.axes(child.Width, child.Height)
		center := x - frame.w/2
		total, before := 0, 0
		for j, k := range ls {
			if incoming && k.wire.enter == child || !incoming && k.wire.leave == child {
				total++
				if j < i {
					before++
				}
			}
		}
		pitch := min(24., max(0., w-20)/float64(max(1, total-1)))
		relative := float64(before) - float64(total-1)/2
		if side && child.Container == frame.node {
			offset := relative * min(16., max(0., d-16)/float64(max(1, total-1)))
			if p.reverse == frame.mirror {
				offset = -offset
			}
			if incoming != frame.mirror {
				center -= 12 * float64(total-before-1)
			} else {
				center += 12 * float64(before)
			}
			if incoming {
				l.wire.sidePort[1] = offset
			} else {
				l.wire.sidePort[0] = offset
			}
		} else {
			center += pitch * relative
		}
		if incoming {
			if l.wire.around != nil {
				center = l.insetB * frame.w
			}
			l.ex, l.slotB = center, -1
		} else {
			l.dx, l.slotA = center, -1
		}
	}
	if incoming && len(ls) >= 4 {
		sorted := slices.Clone(ls)
		xsort.StableFunc(sorted, func(a, b *link) int { return cmp.Compare(a.ex, b.ex) })
		for j := 3; j < len(sorted); j++ {
			a, b, c, d := sorted[j-3], sorted[j-2], sorted[j-1], sorted[j]
			u, v := c.wire.enter, d.wire.enter
			if u == nil || v == nil || u == v || u.Container == frame.node || u.Container != v.Container || a.wire.edge.From != c.wire.edge.From || b.wire.edge.From != d.wire.edge.From || c.wire.edge.From == d.wire.edge.From || c.wire.reversed || d.wire.reversed {
				continue
			}
			x, y := p.axes(u.TopLeft.X, u.TopLeft.Y)
			t, z := p.axes(v.TopLeft.X, v.TopLeft.Y)
			w, h := p.axes(u.Width, u.Height)
			span, depth := p.axes(v.Width, v.Height)
			if t < x+w+24 || y+h < z || z+depth < y || span < 38 {
				continue
			}
			d.ex = x - 18 - frame.w/2
			d.wire.around = u
			if c.wire.leave != nil {
				c.wire.reconnect = true
			}
		}
	}
	return nil
}

// A projected port can often continue from the frame to its real
// endpoint with one straight segment. Only retain an extension if no
// intervening member of that scope occupies the corridor.
func (p *plan) extend(w *wire, split map[*layoutgraph.Node]*scope) {
	e := w.edge
	pts := e.Points
	if !p.dock || w.reconnect {
		e.Points = nil
		return
	}
	if len(pts) < 2 {
		return
	}
	length := geo.Route(pts).Length()
	lead := 0.
	for i, n := range []*layoutgraph.Node{w.leave, w.enter} {
		if n == nil {
			continue
		}
		start := (i == 0) != w.reversed
		j, k := 0, 1
		if !start {
			j, k = len(pts)-1, len(pts)-2
		}
		x, y := p.axes(n.TopLeft.X, n.TopLeft.Y)
		span, d := p.axes(n.Width, n.Height)
		if (i == 0) != p.reverse {
			y += d
		}
		f, _ := p.axes(pts[j].X, pts[j].Y)
		q, _ := p.axes(pts[k].X, pts[k].Y)
		if math.Abs(f-q) > .01 {
			e.Points = nil
			return
		}
		var bend, back *geo.Point
		px, py := p.axes(f, y)
		if i == 1 && w.around != nil {
			_, z := p.axes(w.around.TopLeft.X, w.around.TopLeft.Y)
			_, depth := p.axes(w.around.Width, w.around.Height)
			v := y + d
			if p.reverse {
				v = y - d
			}
			track := max(v, z+depth) + 20
			if p.reverse {
				track = min(v, z) - 11
			}
			tip := x + 8
			if f > x+span {
				tip = x + span - 8
			}
			px, py = p.axes(tip, v)
			a, b := p.axes(f, track)
			bend = geo.NewPoint(a, b)
			a, b = p.axes(tip, track)
			back = geo.NewPoint(a, b)
		} else if f <= x-12 || f >= x+span+12 {
			_, v := p.axes(n.TopLeft.X, n.TopLeft.Y)
			v += d / 2
			v += w.sidePort[i]
			u := x
			if f > x {
				u += span
			}
			px, py = p.axes(u, v)
			a, b := p.axes(f, v)
			bend = geo.NewPoint(a, b)
		} else if math.Abs(f-x-span/2) > span/2-4 {
			e.Points = nil
			return
		}
		pt := geo.NewPoint(px, py)
		outer := pt
		if bend != nil {
			outer = bend
		}
		box := segmentBox(*outer, *pts[j])
		hits := func(o rect) bool {
			if back != nil {
				return box.hits(o, 6) || segmentBox(*bend, *back).hits(o, 6) || segmentBox(*back, *pt).hits(o, 6)
			}
			return box.hits(o, 6) || bend != nil && segmentBox(*pt, *bend).hits(o, 6)
		}
		child := split[n]
		if child == nil {
			e.Points = nil
			return
		}
		for _, o := range child.nodes {
			if o == n || o.IsInvisible || o.IsContainer() && n.IsDescendantOf(o) {
				continue
			}
			if hits(captionBox(o.TopLeft, o.Width, o.Height)) {
				e.Points = nil
				return
			}
		}
		for _, b := range child.ink {
			if hits(b) {
				e.Points = nil
				return
			}
		}
		adjacent := pts[k]
		if bend != nil {
			adjacent = bend
		}
		if back != nil {
			adjacent = back
		}
		tip := hierarchy.ClipToNodeShape(n, pt, adjacent)
		if start {
			lead = math.Abs(pts[j].X-tip.X) + math.Abs(pts[j].Y-tip.Y)
		}
		if bend != nil {
			pts[j] = bend
			if start {
				pts = append([]*geo.Point{tip}, pts...)
			} else {
				if back != nil {
					pts = append(pts, back)
				}
				pts = append(pts, tip)
			}
		} else {
			pts[j] = tip
		}
	}
	e.Points = pts
	if e.Label != nil && !e.Label.PositionFixed() {
		e.LabelPercentage = (lead + length*e.LabelPercentage) / geo.Route(pts).Length()
	}
}

// In a perpendicular frame, the members of a final fan can hide
// each other's exits. Step them along the flow until the center of
// each shape has a clear path to the next rank outside the frame.
func (p *plan) exposeSinks() {
	f := p.root
	if !p.stack || f.node == nil || len(f.rows) < 2 || len(f.loose) > 0 {
		return
	}
	r := &f.rows[len(f.rows)-1]
	if len(r.cells) < 2 || len(r.cells) > 12 {
		return
	}
	var source *cell
	for _, v := range r.cells {
		if v.node == nil || len(v.children) > 0 || len(v.before) == 0 || len(v.after) > 0 {
			return
		}
		for _, l := range v.before {
			if source == nil {
				source = l.a
			}
			if source != l.a || l.a.node == nil {
				return
			}
		}
		exit := false
		for _, e := range v.node.Edges {
			if e.From == v.node && !e.To.IsDescendantOf(f.node) {
				exit = true
			}
		}
		if !exit {
			return
		}
	}
	r.stair = true
	// Keep the return leg of a two-way terminal on the outside.
	xsort.StableFunc(r.cells, func(a, b *cell) int {
		if p.outerReverse {
			return len(a.before) - len(b.before)
		}
		return len(b.before) - len(a.before)
	})
	r.index(f)
}
