package channels

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type rect struct{ x, y, r, b float64 }

func captionBox(tl *geo.Point, w, h float64) rect {
	return rect{tl.X, tl.Y, tl.X + w, tl.Y + h}
}

func (a rect) hits(b rect, gap float64) bool {
	return a.x < b.r+gap && b.x < a.r+gap && a.y < b.b+gap && b.y < a.b+gap
}

func (a rect) contains(b rect, gap float64) bool {
	return a.x+gap <= b.x && a.y+gap <= b.y && a.r >= b.r+gap && a.b >= b.b+gap
}

// A container is hollow. Its title and icon are still obstacles, as
// are outside labels and icons on an otherwise solid object.
func decorations(n *layoutgraph.Node, visit func(rect)) {
	if a := n.Label; a != nil && (n.IsContainer() || a.Position.IsOutside()) {
		visit(captionBox(n.LabelTopLeft(a.Position, a.Width, a.Height), a.Width, a.Height))
	}
	if n.HasIconDecoration() && (n.IsContainer() || n.Icon.Position.IsOutside()) {
		size := n.IconSize(n.Icon.Position)
		visit(captionBox(n.IconTopLeft(n.Icon.Position, size, size), size, size))
	}
}

func wireBox(a, b *geo.Point, e *layoutgraph.Edge) rect {
	s := segmentBox(*a, *b)
	if e.MovingIcon.Footprint != 0 {
		const pad = layoutgraph.MinRouteNodeClearance
		s = rect{s.x - pad, s.y - pad, s.r + pad, s.b + pad}
	}
	return s
}

type inkBox struct {
	rect
	edge *layoutgraph.Edge
}

// The strip router and the router for pre-placed boxes share caption
// placement. Only the former needs to construct ranks and through lanes.
type captionScene struct {
	boxes, frames []rect
	ink           []inkBox
}

func (s *captionScene) addNode(n *layoutgraph.Node, sealed bool) {
	if n.IsInvisible {
		return
	}
	b := captionBox(n.TopLeft, n.Width, n.Height)
	if !n.IsContainer() || sealed {
		if len(n.LoopOffsets) > 0 {
			b.x -= n.LoopOffsets[geo.Left]
			b.r += n.LoopOffsets[geo.Right]
			b.y -= n.LoopOffsets[geo.Top]
			b.b += n.LoopOffsets[geo.Bottom]
		}
		s.boxes = append(s.boxes, b)
	} else {
		s.frames = append(s.frames, b)
	}
	decorations(n, func(b rect) { s.boxes = append(s.boxes, b) })
}

func (s *captionScene) addEdge(e *layoutgraph.Edge) {
	if e.IsInvisible || len(e.Points) < 2 {
		return
	}
	s.addHeads(e)
	for j, b := range e.Points[1:] {
		a := e.Points[j]
		s.ink = append(s.ink, inkBox{wireBox(a, b, e), e})
	}
}

func (s *captionScene) addHeads(e *layoutgraph.Edge) {
	for j, h := range []*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
		if h != nil {
			if tl := e.ArrowheadLabelTopLeft(e.Points, j == 1); tl != nil {
				s.boxes = append(s.boxes, captionBox(tl, h.Width, h.Height))
			}
		}
	}
}

// Compare each caption with all visible shafts, including unlabeled ones.
// A frame is hollow, but neither its border nor its title may be covered.
func (p *plan) captions(wires []*wire, scene *captionScene) error {
	// Place the least flexible captions first. Stable ties preserve
	// the order of a parallel bundle.
	xsort.StableFunc(wires, func(a, b *wire) int {
		x, y := a.edge.Label, b.edge.Label
		if x.PositionFixed() != y.PositionFixed() {
			if x.PositionFixed() {
				return -1
			}
			return 1
		}
		if a.needsStrip != b.needsStrip {
			if a.needsStrip {
				return -1
			}
			return 1
		}
		return cmp.Compare(y.Width*y.Height, x.Width*x.Height)
	})
	for _, w := range wires {
		w.boxIndex = -1
		if err := p.placeCaption(w, scene); err != nil {
			return err
		}
	}
	return nil
}

// On a retry, exclude this connection's old caption from the obstacles.
// Keep its slot intact unless a replacement fits.
func (p *plan) placeCaption(w *wire, scene *captionScene) error {
	boxes, frames, ink := scene.boxes, scene.frames, scene.ink
	e := w.edge
	a := e.Label
	route := geo.Route(e.Points)
	length := route.Length()
	if length == 0 {
		return nil
	}
	pos, pct := a.Position, e.LabelPercentage
	best := math.Inf(1)
	var chosen rect
	var err error
	try := func(side label.Position, fraction float64, cost float64) {
		if err != nil || cost >= best {
			return
		}
		err = p.guard.Add(int64(len(boxes) + len(frames) + len(ink) + len(route)))
		if err != nil {
			return
		}
		a.Position = side
		e.LabelPercentage = float64(float32(fraction))
		var tl *geo.Point
		if e.MovingIcon.Footprint != 0 {
			tl = e.LabelTopLeftWithWork(side, a.Width, a.Height, func(n int64) bool {
				err = p.guard.Add(n)
				return err == nil
			})
		} else {
			tl = e.RenderedLabelTopLeft()
		}
		if tl == nil {
			return
		}
		b := captionBox(tl, a.Width, a.Height)
		b.x -= float64(a.PadX)
		b.r += float64(a.PadX)
		b.y -= float64(a.PadY)
		b.b += float64(a.PadY)
		if owner := e.From.NearestSharedAncestor(e.To); owner != nil && !captionBox(owner.TopLeft, owner.Width, owner.Height).contains(b, 4) {
			cost += 1000
		}
		for i, o := range boxes {
			if i != w.boxIndex && b.hits(o, 4) {
				cost += 2000
				if cost >= best {
					return
				}
			}
		}
		for _, o := range frames {
			if b.hits(o, 3) && !o.contains(b, 3) {
				cost += 800
				if cost >= best {
					return
				}
			}
		}
		for _, o := range ink {
			if o.edge != nil && o.edge != e && b.hits(o.rect, 3) {
				cost += 100
				if cost >= best {
					return
				}
			}
		}
		if cost < best {
			best = cost
			pos, pct = side, e.LabelPercentage
			chosen = b
		}
	}
	if a.PositionFixed() {
		try(pos, pct, 0)
	} else {
		sample := func(t float64, penalty float64) {
			cost := 10*math.Abs(t-.5) + penalty
			try(label.UnlockedTop, t, cost)
			try(label.UnlockedBottom, t, cost)
			try(label.UnlockedMiddle, t, cost+.5)
		}
		for _, l := range w.path {
			if c := w.caption; c != nil && l.a == c {
				at := 0.
				for j, q := range route[1:] {
					u, v := p.local(route[j]), p.local(q)
					cy := c.y + c.h/2
					if math.Abs(u.X-c.x) < .1 && math.Abs(v.X-c.x) < .1 && min(u.Y, v.Y) <= cy && max(u.Y, v.Y) >= cy {
						try(label.UnlockedMiddle, (at+math.Abs(cy-u.Y))/length, 0)
						break
					}
					at += math.Abs(u.X-v.X) + math.Abs(u.Y-v.Y)
				}
			}
			if !l.band || l.from.parent != w.from.parent || !w.needsStrip {
				continue
			}
			// Use the actual middle of the reserved strip even when
			// the shaft extends well beyond one of its boundaries.
			at := 0.
			for j, q := range route[1:] {
				u, v := p.local(route[j]), p.local(q)
				if math.Abs(u.X-l.via) < .1 && math.Abs(v.X-l.via) < .1 && min(u.Y, v.Y) <= l.mid && l.mid <= max(u.Y, v.Y) {
					t := (at + math.Abs(u.Y-l.mid)) / length
					side := label.UnlockedMiddle
					if l.lo != l.hi {
						side = label.UnlockedTop
						if (l.lo > l.hi) != (p.horizontal != p.reverse) != w.reversed {
							side = label.UnlockedBottom
						}
					}
					try(side, t, 0)
					break
				}
				at += math.Abs(u.X-v.X) + math.Abs(u.Y-v.Y)
			}
		}
		sample(.5, 0)
		if best > 0 {
			at := 0.
			for j, q := range route[1:] {
				h := route[j]
				d := math.Abs(h.X-q.X) + math.Abs(h.Y-q.Y)
				if d > 12 {
					sample((at+d/2)/length, .1)
				}
				at += d
			}
		}
		if best >= 100 {
			for _, s := range [...]float64{.33, .67, .22, .78, .12, .88, .42, .58} {
				sample(s, 1)
				if best < 100 {
					break
				}
			}
		}
	}
	if err != nil {
		return err
	}
	a.Position, e.LabelPercentage = pos, pct
	w.crowded = best >= 100
	if w.boxIndex < 0 {
		w.boxIndex = len(boxes)
		scene.boxes = append(boxes, chosen)
	} else if !w.crowded {
		boxes[w.boxIndex] = chosen
	}
	return nil
}

// If a caption cannot be placed on any segment, set aside a strip
// between the two ranks and refit once. This also lets an enclosing
// frame grow with the text. Most layouts only need the initial fit.
func (p *plan) reserveCaptions(full bool) bool {
	changed := false
	for i := range p.wires {
		w := &p.wires[i]
		if w.crowded && !w.edge.Label.PositionFixed() {
			if !full && w.caption == nil && w.to.rank > w.from.rank+1 {
				mid := (w.from.rank + w.to.rank) / 2
				for _, l := range w.path[1:] {
					v := l.a
					if v.parent != w.from.parent || v.rank != mid {
						continue
					}
					a := w.edge.Label
					w.caption = v
					width, depth := p.axes(a.Width+2*float64(a.PadX), a.Height+2*float64(a.PadY))
					v.w, v.h = max(12, width+12), depth+10
					changed = true
					break
				}
				if w.caption != nil {
					continue
				}
			}
			r := &w.from.parent.rows[w.from.rank]
			full = full || w.needsStrip
			w.needsStrip = true
			r.reserve = true
			changed = true
		}
	}
	if !changed {
		return false
	}
	for i := range p.wires {
		if full {
			w := &p.wires[i]
			w.needsStrip = true
		}
		for _, l := range p.wires[i].path {
			l.turn, l.sideA, l.sideB = 0, 0, 0
			l.dx, l.ex = 0, 0
			if l.outerTrack < 0 {
				l.slotA = 0
			} else if l.outerTrack > 0 {
				l.slotB = 0
			}
			l.outerTrack = 0
		}
	}
	for i := range p.cells {
		for j := range p.cells[i].rows {
			p.cells[i].rows[j].height = 0
		}
	}
	return true
}

// Follow the destination order across the strip. A vertical section
// runs through each reserved interval, so the text stays with its wire
// even if the connections need to cross in the channel above it.
func (p *plan) captionBand(r *row) float64 {
	xsort.StableFunc(r.links, func(a, b *link) int { return cmp.Compare(a.x2(), b.x2()) })
	depth := 0.
	for i, l := range r.links {
		l.sideA, l.sideB = 0, 0
		l.band = true
		l.lo, l.hi = 8, 8
		w := l.wire
		if a := w.edge.Label; a != nil && w.from.parent == l.from.parent && w.needsStrip {
			width, h := p.axes(a.Width+2*float64(a.PadX), a.Height+2*float64(a.PadY))
			switch {
			case i == 0:
				l.lo = width + 14
			case i == len(r.links)-1:
				l.hi = width + 14
			default:
				l.lo = width/2 + 8
				l.hi = l.lo
			}
			depth = max(depth, h+18)
		}
		l.via = l.x2()
	}
	// After subtracting the required spacing, each retained port
	// coordinate must be at least the previous one. Choose the longest
	// such subsequence. Matching both ends saves two turns per end.
	type anchor struct {
		x           float64
		score, prev int
	}
	choices := make([]anchor, len(r.links)*2)
	offset := 0.
	best := -1
	for i, l := range r.links {
		offset += l.lo
		a, b := l.x1(), l.x2()
		l.via = offset
		for side, x := range [2]float64{a, b} {
			j := 2*i + side
			c := &choices[j]
			c.x = x - offset
			c.prev = -1
			for k, o := range choices[:2*i] {
				if o.x <= c.x && o.score > c.score {
					c.prev, c.score = k, o.score
				}
			}
			c.score++
			if a == b {
				c.score++
			}
			if best < 0 || c.score > choices[best].score || c.score == choices[best].score && math.Abs(float64(j-len(r.links))) < math.Abs(float64(best-len(r.links))) {
				best = j
			}
		}
		offset += l.hi
	}
	// Unmatched lanes sit at the closest free coordinate to their
	// destination, subject to the two nearest retained anchors.
	upper := math.Inf(1)
	for i := len(r.links) - 1; i >= 0; i-- {
		l := r.links[i]
		lower := math.Inf(-1)
		if best >= 0 {
			lower = choices[best].x
		}
		if best >= 0 && i == best/2 {
			upper = lower
			best = choices[best].prev
		} else {
			upper = min(upper, max(lower, l.x2()-l.via))
		}
		l.via += upper
	}
	// Align a terminal with its own caption. A free leaf in the next
	// rank can slide towards the lane before that rank is measured.
	for _, l := range r.links {
		if l.wire.pitch != 0 || l.wire.edge.HasTableColumn() {
			continue
		}
		for _, incoming := range []bool{false, true} {
			v, block, slot, pitch, offset, face := l.a, l.from, l.slotA, l.pitchA, &l.dx, l.a.after
			if incoming {
				v, block, slot, pitch, offset, face = l.b, l.to, l.slotB, l.pitchB, &l.ex, l.b.before
			}
			if v != block || v.node == nil || v.node.IsContainer() || slot < 0 || len(v.node.LoopOffsets) > 0 || !v.node.Shape.IsRectangular() || v.labeledBefore || v.labeledAfter {
				continue
			}
			if slot == 0 && (incoming && len(v.after) == 0 || !incoming && len(v.before) == 0) {
				p.followCaptions(v, face, incoming)
			}
			lo, hi := v.reach(slot, pitch, face, incoming)
			if x := l.via - v.x; lo <= x && x <= hi {
				*offset = x
			}
		}
	}
	return depth
}

// If this is the only side in use, a short shift of the whole face
// can put the terminals on their reserved lanes.
func (p *plan) followCaptions(v *cell, face []*link, incoming bool) {
	if v.parent.rows[v.rank].perimeter {
		return
	}
	low, high := v.slideRange()
	if len(face) == 1 {
		v.x = min(high, max(low, face[0].via))
		return
	}
	if len(face) > 16 {
		return
	}
	var targets [17]float64
	consecutive := true
	for i, l := range face {
		if !l.band || l.wire.edge.HasTableColumn() || incoming && l.to != v || !incoming && l.from != v {
			return
		}
		x := l.dx
		if incoming {
			x = l.ex
		}
		targets[i] = l.via - x
		if i > 0 && l.via-face[i-1].via < layoutgraph.MinArrowheadClearance {
			consecutive = false
		}
	}
	if consecutive {
		a, b := face[0].via, face[len(face)-1].via
		span := math.Max(v.w, b-a+2*layoutgraph.FanCornerInset)
		grow := (span - v.w) / 2
		x := (a + b) / 2
		if x >= low+grow && x <= high-grow && (grow == 0 || v.growBand(p.horizontal) && grow*2 <= layoutgraph.MinFaceGrowthBudget) {
			v.x, v.w = x, span
			v.node.Width, v.node.Height = p.axes(v.w, v.h)
			for _, l := range face {
				if incoming {
					l.ex = l.via - x
				} else {
					l.dx = l.via - x
				}
			}
			return
		}
	}
	best, x := math.Inf(1), v.x
	targets[len(face)] = v.x
	for _, c := range targets[:len(face)+1] {
		c = min(high, max(low, c))
		cost := math.Abs(c-v.x) * .1
		for _, t := range targets[:len(face)] {
			d := math.Abs(t - c)
			if d > .01 {
				cost += d + 72
			}
		}
		if cost < best {
			best, x = cost, c
		}
	}
	v.x = x
}
