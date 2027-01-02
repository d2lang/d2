package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Adjacent through lanes only need clearance between shafts.
// Real boxes keep the full node gap on both sides.
func cellGap(a, b *cell) float64 {
	if a.node == nil && b.node == nil && a.w == throughLaneWidth && b.w == throughLaneWidth {
		return 8
	}
	if a.returnGap > 0 {
		return a.returnGap
	}
	return layoutgraph.NodeGap
}

// slideRange is the free interval between neighbors on the same rank.
// Through lanes occupy just a stroke and its clearance. Give an isolated
// lane some slack, but never let it enlarge its frame without a bound.
func (v *cell) slideRange() (float64, float64) {
	row := v.parent.rows[v.rank].cells
	lo, hi := v.x-512, v.x+512
	if v.node == nil && v.before[0].from.parent == v.parent {
		lo = min(lo, v.before[0].x1())
		hi = max(hi, v.before[0].x1())
	}
	if v.order > 0 {
		u := row[v.order-1]
		lo = u.x + u.w/2 + u.right + cellGap(u, v) + v.left + v.w/2
	}
	if v.order+1 < len(row) {
		u := row[v.order+1]
		hi = u.x - u.w/2 - u.left - cellGap(u, v) - v.right - v.w/2
	}
	return lo, hi
}

// A wire which skips several ranks often has one clear interval across
// the entire run. Align the waypoints in that interval before allocating
// tracks. If it closes, start a new run at the first obstructed row.
func (p *plan) straightenLanes(f *cell, reverse bool) {
	for _, r := range f.rows {
		for i := range r.cells {
			if reverse {
				i = len(r.cells) - 1 - i
			}
			v := r.cells[i]
			if v.node != nil {
				continue
			}
			entry := v.before[0]
			if entry.from.parent == f && entry.from.node == nil {
				continue
			}
			start := entry.x1()
			if entry.from.parent != f {
				start = v.x
			}
			for v != nil {
				low, high := v.slideRange()
				last := v
				var next *cell
				for {
					l := last.after[0]
					if l.from.parent != f || l.to.node != nil {
						next = nil
						break
					}
					u := l.to
					a, b := u.slideRange()
					if max(low, a) > min(high, b) {
						next = u
						break
					}
					low, high = max(low, a), min(high, b)
					last = u
				}
				out := last.after[0]
				end := last.x
				if out.from.parent == f {
					end = out.x2()
				}
				x := min(high, max(low, math.Round((start+end)/2)))
				if start >= low && start <= high {
					x = start
				} else if end >= low && end <= high {
					x = end
				}
				for {
					v.x = x
					if v == last {
						break
					}
					v = v.after[0].to
				}
				start, v = x, next
			}
		}
	}
}

// Snap unfixed rows to their closest neighboring column when the move
// gains a straight run. Keep symmetrical branch and join centers.
func (p *plan) snap(f *cell) {
	for pass := 0; pass < 3; pass++ {
		for i := range f.rows {
			j := i
			if pass%2 == 1 {
				j = len(f.rows) - 1 - i
			}
			for _, v := range f.rows[j].cells {
				if v.node == nil {
					continue
				}
				if len(v.before) > 1 && len(v.after) > 1 {
					continue
				}
				low, high := v.slideRange()
				best := math.Inf(1)
				x := v.x
				score := func(l *link, delta float64) {
					if v.x+delta < low-.001 || v.x+delta > high+.001 {
						return
					}
					cost := math.Abs(delta)
					if l.a.node == nil || l.b.node == nil {
						cost += 100
					}
					if cost < best {
						x = v.x + delta
						best = cost
					}
				}
				if len(v.before) == 1 && len(v.after) < 2 {
					l := v.before[0]
					if l.to == v {
						score(l, l.x1()-l.x2())
					}
				}
				if len(v.after) == 1 && len(v.before) < 2 {
					l := v.after[0]
					if l.from == v {
						score(l, l.x2()-l.x1())
					}
				}
				if len(v.after) == 0 || len(v.before) == 0 {
					if l, delta := v.preferredLane(p.crossings == 0); l != nil {
						score(l, delta)
					}
				}
				if len(v.children) > 0 && (len(v.before) == 2 && len(v.after) == 0 || len(v.after) == 2 && len(v.before) == 0) {
					v.snapFrame(low, high)
					continue
				}
				v.x = math.Round(x-v.w/2) + v.w/2
			}
		}
		p.straightenLanes(f, pass == 1)
	}
}

// A fan facing distinct peers can put the middle link on a straight
// line instead of carrying a short jog between two almost aligned ports.
func (v *cell) centeredFan(face []*link) bool {
	for i, l := range face {
		if l.a.node == nil || l.b.node == nil || l.wire.edge.HasTableColumn() {
			return false
		}
		if len(v.after) == 0 {
			if l.to != v || l.b != face[0].b || i > 0 && l.from == face[i-1].from {
				return false
			}
		} else if l.from != v || l.a != face[0].a || i > 0 && l.to == face[i-1].to {
			return false
		}
	}
	return true
}

// Prefer a straight bundle when most of a terminal's ports face one peer.
// A single extra link (for instance a branch projection) need not bend
// every parallel connection just to bring the centers closer.
func (v *cell) preferredLane(clear bool) (*link, float64) {
	face := v.before
	if len(face) == 0 {
		face = v.after
	}
	if len(face) < 3 {
		return nil, 0
	}
	if clear && len(face)%2 == 1 && v.centeredFan(face) {
		mid := face[len(face)/2]
		delta := mid.x1() - mid.x2()
		// The final endpoint snap already straightens a subpixel
		// offset. Moving the hub to a rounded position can break
		// the symmetry of the outer arms.
		if math.Abs(delta) > 1 && math.Abs(delta) <= min(layoutgraph.ConnectedNodeGap, v.w/2) {
			if mid.to == v {
				return mid, delta
			}
			if mid.from == v {
				return mid, -delta
			}
		}
	}
	start := 0
	for i, l := range face {
		if i == 0 || face[i-1].a != l.a || face[i-1].b != l.b {
			start = i
		}
		if (i-start+1)*2 <= len(face) || l.a != l.from || l.b != l.to || l.wire.pitch != 0 {
			continue
		}
		if l.b == v {
			return l, l.x1() - l.x2()
		}
		if l.a == v {
			return l, l.x2() - l.x1()
		}
	}
	return nil, 0
}

// Slide a terminal frame onto a through lane if its other connection
// goes directly to the preceding frame. That connection can still
// run straight anywhere the two flat sides overlap.
func (v *cell) snapFrame(lo, hi float64) {
	face := v.after
	incoming := len(v.before) == 2
	if incoming {
		face = v.before
	}
	if !v.node.Shape.IsRectangular() || face[0].wire.pitch > 0 || face[1].wire.pitch > 0 {
		return
	}
	for i, d := range face {
		l := face[1-i]
		u, offset, opposite := d.to, &d.dx, &d.ex
		lane, entry := l.x2(), l.x1()
		if incoming {
			if d.b != v || d.to != v || d.a != d.from || l.to != v || l.b == v || l.a.node != nil || len(d.a.after) != 1 {
				continue
			}
			u, offset, opposite = d.from, &d.ex, &d.dx
			lane, entry = entry, lane
		} else if d.a != v || d.from != v || d.b != d.to || l.from != v || l.a == v || l.b.node != nil || len(d.b.before) != 1 {
			continue
		}
		if len(u.children) == 0 || !u.node.Shape.IsRectangular() {
			return
		}
		x := v.x + math.Round(lane-entry)
		left := max(x-v.w/2, u.x-u.w/2) + layoutgraph.FanCornerInset
		right := min(x+v.w/2, u.x+u.w/2) - layoutgraph.FanCornerInset
		if x < lo || x > hi || left > right {
			return
		}
		through := (left + right) / 2
		if math.Abs(through-lane) < layoutgraph.MinArrowheadClearance {
			return
		}
		v.x = x
		*offset = through - v.x
		*opposite = through - u.x
		return
	}
}

// A fan entering a frame may have to pass an extra local rank.
// Extend an isolated hub to meet the approaching lanes on its
// front face, instead of turning them a second time inside.
func (p *plan) faceLanes(v *cell) {
	if !v.growBand(p.horizontal) || v.node.IsContainer() || len(v.parent.rows[v.rank].cells) != 1 {
		return
	}
	incoming := len(v.before) > len(v.after)
	face := v.before
	if !incoming {
		face = v.after
	}
	if len(face) < 2 {
		return
	}
	peer := func(l *link) float64 {
		if incoming {
			return l.x1()
		}
		return l.x2()
	}
	labeled := v.labeledBefore || v.labeledAfter
	lanes := 0
	first, last := peer(face[0]), peer(face[0])
	for i, l := range face {
		a, b := l.a, l.b
		if !incoming {
			a, b = b, a
		}
		if b != v || a.parent != v.parent || l.wire.edge.HasTableColumn() {
			return
		}
		if a.node == nil {
			lanes++
		}
		x := peer(l)
		if i > 0 && (x-last < layoutgraph.MinArrowheadClearance || labeled && x-last < portStep(face[i-1], l, incoming)) {
			return
		}
		last = x
	}
	width := math.Max(v.w, last-first+2*layoutgraph.FanCornerInset)
	center := (last + first) / 2
	if labeled {
		// Straighten a labeled fan only if all of its terminal
		// captions fit on the original face at the new pitch.
		if width > v.w+1 || lanes != 0 || len(v.node.LoopOffsets) > 0 {
			return
		}
	} else if len(v.node.LoopOffsets) > 0 {
		if cornerLoop(v.node) || last-first > float64(len(face))*130 || v.parent != p.root {
			return
		}
	} else if lanes == 0 || last-first > max(float64(len(face))*40, 2*v.w) {
		return
	}
	if len(v.node.LoopOffsets) > 0 {
		other := v.before
		if incoming {
			other = v.after
		}
		ok := true
		last := -math.MaxFloat64
		for _, l := range other {
			x := l.x1()
			if incoming {
				x = l.x2()
			}
			if math.Abs(x-center) > width/4-12 || x-last < layoutgraph.MinArrowheadClearance || l.wire.edge.HasTableColumn() {
				ok = false
				break
			}
			last = x
		}
		if ok {
			for _, l := range other {
				if incoming {
					l.dx = l.x2() - center
				} else {
					l.ex = l.x1() - center
				}
			}
		}
	}
	v.x = center
	v.w = width
	v.node.Width, v.node.Height = p.axes(v.w, v.h)
	for _, l := range face {
		if incoming {
			l.ex = peer(l) - v.x
		} else {
			l.dx = peer(l) - v.x
		}
	}
}

func (p *plan) straighten(f *cell) {
	for i := 0; i+1 < len(f.rows); i++ {
		r := &f.rows[i]
		for _, l := range r.links {
			// Integer box extents put the centers of odd and even faces a
			// half pixel apart. Absorb that rounding at the port, even
			// when a terminal label precludes wider movements.
			if d := l.x1() - l.x2(); math.Abs(d) <= .5 && !l.wire.edge.HasTableColumn() {
				if l.b.node != nil && l.b.w >= 2 {
					l.ex += d
					continue
				}
				if l.a.node != nil && l.a.w >= 2 {
					l.dx -= d
					continue
				}
			}
			if l.slotA < 0 || l.slotB < 0 || l.a.node != nil && len(l.a.node.LoopOffsets) > 0 || l.b.node != nil && len(l.b.node.LoopOffsets) > 0 || l.wire.pitch > 0 || l.wire.edge.HasTableColumn() || l.a.labeledAfter || l.b.labeledBefore {
				continue
			}
			x, y := l.x1(), l.x2()
			if math.Abs(x-y) < 1e-7 {
				continue
			}
			// Move a port on a shared face to line up with its peer.
			// Preserve a full slot for each terminal on either side.
			a, b := l.a, l.b
			lo, hi := a.reach(l.slotA, l.pitchA, a.after, false)
			lo += x - l.dx
			hi += x - l.dx
			u, v := b.reach(l.slotB, l.pitchB, b.before, true)
			lo = max(lo, y-l.ex+u)
			hi = min(hi, y-l.ex+v)
			if lo <= hi {
				z := max(lo, min(hi, math.Round((x+y)/2)))
				// The frame was sized around the original port. Keep its title
				// clear when straightening a path that comes through the top.
				if !p.horizontal && ((!p.reverse && b.clipsTitle(l.to, l.ex+z-y)) ||
					(p.reverse && a.clipsTitle(l.from, l.dx+z-x))) {
					continue
				}
				l.dx += z - x
				l.ex += z - y
				continue
			}
			if a == l.from && b == l.to && p.meetAcrossLanes(l) {
				continue
			}
			// With a clear side on the hub, take a single turn over
			// the branch. Its other end can keep a centered port.
			if a == l.from && a.sideOK() && a.openSide(y) {
				l.sideA = 1
			} else if b == l.to && b.sideOK() && b.openSide(x) {
				l.sideB = 1
			}
		}
	}
	// Opposite side exits can share a gap between siblings, but
	// their horizontal legs must not run back over one another.
	for _, v := range f.children {
		if !v.sideOK() || v.order == 0 || v.group < 0 {
			continue
		}
		u := f.rows[v.rank].cells[v.order-1]
		if !u.sideOK() {
			continue
		}
		stop := u.x
		for _, l := range u.before {
			if l.sideB != 0 {
				stop = max(stop, l.x1())
			}
		}
		for _, l := range u.after {
			if l.sideA != 0 {
				stop = max(stop, l.x2())
			}
		}
		for _, l := range v.before {
			if l.sideB != 0 && l.x1() < stop+6 {
				l.sideB = 0
			}
		}
		for _, l := range v.after {
			if l.sideA != 0 && l.x2() < stop+6 {
				l.sideA = 0
			}
		}
	}
	// A side run passes over every port further out on the flat
	// face. Only a contiguous prefix at either end can make that
	// turn without cutting across the other wires of the fan.
	for _, v := range f.children {
		if !v.sideOK() {
			continue
		}
		v.sidePorts(true)
		v.sidePorts(false)
		v.spaceFace(v.before, true)
		v.spaceFace(v.after, false)
	}
}

// When outer branches have moved to the side, the remaining ports
// can still be packed as tightly as the original fan. Spread them
// into the newly free space when their markers would collide.
func (v *cell) spaceFace(face []*link, incoming bool) {
	first, last := -1, -1
	prev := math.Inf(-1)
	crowded := false
	for i, l := range face {
		side, pos := l.sideA, l.dx
		if incoming {
			side, pos = l.sideB, l.ex
		}
		if side != 0 {
			continue
		}
		if l.wire.pitch > 0 || l.wire.edge.HasTableColumn() {
			return
		}
		if first < 0 {
			first = i
		}
		last = i
		crowded = crowded || pos-prev < 12
		prev = pos
	}
	if !crowded || first == 0 && last == len(face)-1 {
		return
	}
	pitch := min(layoutgraph.MinArrowheadClearance, (v.w-2*layoutgraph.FanCornerInset)/float64(last-first))
	if pitch < 12 {
		return
	}
	for j, l := range face[first : last+1] {
		x := (float64(j) - float64(last-first)/2) * pitch
		if incoming {
			l.ex = x
		} else {
			l.dx = x
		}
	}
}

// Two opposing turns can have the same coordinate on different
// ranks. Move one of the free through lanes before computing any
// track heights, including those for the preceding channel.
func (p *plan) splitLanes(f *cell) error {
	for _, r := range f.rows {
		if r.reserve || len(r.links) < 2 {
			continue
		}
		for _, l := range r.links {
			if l.sideA != 0 || l.sideB != 0 {
				continue
			}
			if l.to.node != nil && l.from.node != nil {
				continue
			}
			if err := p.guard.Add(int64(len(r.links))); err != nil {
				return err
			}
			x, y := l.x1(), l.x2()
			if math.Abs(x-y) < 1 {
				continue
			}
			for _, other := range r.links {
				if l == other || other.sideA != 0 || other.sideB != 0 {
					continue
				}
				q, z := other.x1(), other.x2()
				if (y-x)*(z-q) >= 0 {
					continue
				}
				if l.to.node == nil && math.Abs(y-q) < 6 {
					l.to.shiftLane(q)
					break
				}
				if l.from.node == nil && other.to.node != nil && math.Abs(x-z) < 6 {
					l.from.shiftLane(z)
					break
				}
			}
		}
	}
	return nil
}

func (v *cell) shiftLane(blocked float64) {
	lo, hi := v.slideRange()
	if v.order == 0 || v.x-lo > hi-v.x {
		v.x = max(lo-8, blocked-12)
	} else {
		v.x = min(hi+8, blocked+12)
	}
}

func (v *cell) clipsTitle(block *cell, off float64) bool {
	for v != block {
		off += v.x
		v = v.parent
		if a := v.node.Label; a != nil {
			if a.Position == label.InsideTopLeft && off < a.Width+10 || a.Position == label.InsideTopRight && v.w-off < a.Width+10 {
				return true
			}
		}
		off -= v.w / 2
	}
	return false
}

func (v *cell) reach(slot int, pitch float64, face []*link, incoming bool) (float64, float64) {
	if v.node == nil {
		return 0, 0
	}
	if len(face) < 2 {
		limit := min(v.w/2-layoutgraph.FanCornerInset, max(12., v.w/6))
		limit = max(.5, limit)
		return -limit, limit
	}
	inset := min(v.w/2, layoutgraph.FanCornerInset)
	if pitch < layoutgraph.MinArrowheadClearance+1e-6 {
		inset = min(inset, (v.w-pitch*float64(len(face)-1))/2)
	}
	limit := max(0, v.w/2-inset)
	if !v.node.Shape.IsRectangular() {
		limit = min(limit, v.w/4)
	}
	delta := min(layoutgraph.MinArrowheadClearance, pitch)
	pos := func(l *link) float64 {
		if incoming {
			return l.ex
		}
		return l.dx
	}
	lo, hi := -limit, limit
	if slot > 0 {
		lo = max(lo, pos(face[slot-1])+delta)
	}
	if slot+1 < len(face) {
		hi = min(hi, pos(face[slot+1])-delta)
	}
	return lo, hi
}

func (v *cell) openSide(x float64) bool {
	if v.parent.rows[v.rank].perimeter || math.Abs(x-v.x) <= v.w/2+8 {
		return false
	}
	row := v.parent.rows[v.rank].cells
	if x < v.x && v.order > 0 {
		u := row[v.order-1]
		return x > u.x+u.w/2+u.right+14
	}
	if x > v.x && v.order+1 < len(row) {
		u := row[v.order+1]
		return x < u.x-u.w/2-u.left-14
	}
	return true
}

func (v *cell) sideOK() bool {
	return v.node != nil && len(v.node.LoopOffsets) == 0 && !v.node.IsContainer() && v.node.Shape.IsRectangular() && v.left == 0 && v.right == 0
}

// Reserve separate positions for arriving and departing wires sharing
// a side. If the side fills, the inner wires keep their original ports.
func (v *cell) sidePorts(left bool) {
	count := [2]int{}
	for j, ls := range [][]*link{v.before, v.after} {
		open := true
		for i := range ls {
			if !left {
				i = len(ls) - 1 - i
			}
			l := ls[i]
			side, x := &l.sideA, l.x2()
			if j == 0 {
				side, x = &l.sideB, l.x1()
			}
			if (x < v.x) != left {
				continue
			}
			if !open {
				*side = 0
			}
			open = open && *side != 0
			if open {
				count[j]++
			}
		}
	}
	if count[0]+count[1] == 0 {
		return
	}
	room := max(0., v.h-2*layoutgraph.FanCornerInset)
	capacity := 1 + int(room/14)
	for count[0]+count[1] > capacity {
		if count[0] > count[1] {
			count[0]--
		} else {
			count[1]--
		}
	}
	// When the authored dimensions cannot accommodate all of the
	// terminals, preserve the shared stems of an overfull fan.
	crowded := max(len(v.before), len(v.after)) > 2*capacity+1+int(v.w/layoutgraph.MinPortClearance)
	n := count[0] + count[1]
	pitch := min(16., room/float64(max(1, n-1)))
	top := v.h/2 - float64(n-1)*pitch/2
	for j, ls := range [][]*link{v.before, v.after} {
		placed := 0
		for i := range ls {
			if !left {
				i = len(ls) - 1 - i
			}
			l := ls[i]
			side, x := &l.sideA, l.x2()
			if j == 0 {
				side, x = &l.sideB, l.x1()
			}
			if *side == 0 || (x < v.x) != left {
				continue
			}
			*side = 0
			if placed < count[j] || crowded && count[j] > 0 {
				index := count[j] - 1 - placed
				if j == 1 {
					index = count[0] + placed
				}
				*side = top + float64(index)*pitch
				if !crowded || placed+1 < count[j] {
					placed++
				}
			}
		}
	}
}

// Project fixed table rows into the interval used for ordering ranks.
// The header occupies the first row. Equal rows stay tied until the
// final per-row spacing pass.
func (w *wire) rowOffset(v *cell) float64 {
	if col := w.column(v); col != nil && v.node.IsTable() {
		return (float64(*col)+1.5)/float64(nodeshape.NumColumns(v.node.Shape)+1) - .5
	}
	return 0
}

func (w *wire) column(v *cell) *int {
	if v.node == w.edge.From {
		return w.edge.FromTableColumnIndex
	}
	if v.node == w.edge.To {
		return w.edge.ToTableColumnIndex
	}
	return nil
}

const tableInversion = 2048

// Choose how many row references approach on each side. Going
// around an upper port to reach a lower row (or the reverse on
// departure) can introduce a crossing even with ordered ranks.
// Enumerate the two cut points only on small faces.
func (p *plan) tableCuts(v *cell) ([2]int, int) {
	faces := [2][]*link{v.before, v.after}
	var preferred [2]int
	for i, face := range faces {
		n := len(face) / 2
		if len(face)%2 != 0 && face[n].wire.start.key+face[n].wire.end.key < 2*v.key {
			n++
		}
		preferred[i] = n
	}
	degree := len(v.before) + len(v.after)
	if p.horizontal || degree < 2 || degree > 12 {
		return preferred, 0
	}
	best, penalty := preferred, math.MaxInt
	for a := 0; a <= len(v.before); a++ {
		for b := 0; b <= len(v.after); b++ {
			cut := [2]int{a, b}
			cost := 0
			for k, face := range faces {
				for i, l := range face {
					c := l.wire.column(v)
					if c == nil {
						continue
					}
					left := i < cut[k]
					if left != (i < preferred[k]) {
						cost++
					}
					for h := 0; h <= k; h++ {
						peers := faces[h]
						if h == k {
							peers = face[:i]
						}
						for j, m := range peers {
							if left != (j < cut[h]) {
								continue
							}
							d := m.wire.column(v)
							if d == nil {
								continue
							}
							if *c == *d {
								cost += 16
								continue
							}
							below := (*c > *d) != p.reverse
							if h == k && below == (left != (k == 1)) || h != k && !below {
								cost += tableInversion
							}
						}
					}
				}
			}
			if cost < penalty {
				best, penalty = cut, cost
			}
		}
	}
	return best, penalty
}

// A SQL reference has a fixed port in its row. For horizontal flow
// the port itself participates in alignment. In vertical flow first
// turn alongside the table in a private lane outside the box.
func (p *plan) tablePorts(v *cell) {
	left, right := 0., 0.
	cuts, _ := p.tableCuts(v)
	faces := [2][]*link{v.before, v.after}
	// References to one field share the height of its row. Order the
	// tips by track, turning the outside track around the nearer ones.
	type uses struct {
		count, next [2]int
		caption     float64
	}
	lead := 24.
	ports := make(map[int]uses)
	key := func(col, i, j int) int {
		if p.horizontal {
			return 2*col + i
		}
		if j < cuts[i] {
			return 2 * col
		}
		return 2*col + 1
	}
	for i, face := range faces {
		for j, l := range face {
			if col := l.wire.column(v); col != nil {
				k := key(*col, i, j)
				c := ports[k]
				c.count[i]++
				e := l.wire.edge
				a := e.SourceArrowheadLabel
				if v.node == e.To {
					a = e.TargetArrowheadLabel
				}
				if a != nil {
					lead = max(lead, a.Width+12)
					c.caption = max(c.caption, a.Height)
				}
				ports[k] = c
			}
		}
	}
	for i, face := range faces {
		split := cuts[i]
		for j, l := range face {
			col := l.wire.column(v)
			if col == nil {
				continue
			}
			k := key(*col, i, j)
			c := ports[k]
			var shift float64
			if total := c.count[0] + c.count[1]; total > 1 {
				index := c.next[i]
				if !p.horizontal && (j < split) == (i == 0) {
					index = c.count[i] - 1 - index
				}
				if i == 1 {
					index += c.count[0]
				}
				size := v.node.Height / float64(nodeshape.NumColumns(v.node.Shape)+1)
				pitch := min(layoutgraph.MinArrowheadClearance, max(0., size-12)/float64(total-1))
				if c.caption > 0 {
					pitch = max(pitch, min(c.caption+8, max(0., size-6)/float64(total-1)))
				}
				shift = pitch * (float64(index) - float64(total-1)/2)
				if !p.horizontal && p.reverse {
					shift = -shift
				}
				c.next[i]++
				ports[k] = c
			}
			var off float64
			if p.horizontal {
				if q, ok := nodeshape.TableColumnPortValue(v.node.Shape, geo.Left, *col); ok {
					off = q.Y - v.w/2 + shift
				}
			} else if j < split {
				off = -v.w/2 - lead - left - float64(split-j-1)*16
			} else {
				off = v.w/2 + lead + right
				right += 16
			}
			if !p.horizontal {
				l.wire.sidePort[1-i] = shift
			}
			if i == 0 {
				l.ex = off
			} else {
				l.dx = off
			}
		}
		if !p.horizontal {
			left += float64(split) * 16
		}
	}
	if left > 0 {
		v.left += left + lead - 8
	}
	if right > 0 {
		v.right += right + lead - 8
	}
}

func (w *wire) tablePort(v *cell, x float64) *geo.Point {
	if col := w.column(v); col != nil {
		side := geo.Right
		if x < v.x {
			side = geo.Left
		}
		if pt, ok := nodeshape.TableColumnPortValue(v.node.Shape, side, *col); ok {
			if v == w.start {
				pt.Y += w.sidePort[0]
			} else {
				pt.Y += w.sidePort[1]
			}
			return &pt
		}
	}
	return nil
}

// Through lanes can push the outer ports of two siblings just out
// of alignment. Borrow at most one lane of unused space in total,
// keeping the node gap, all other ports and the frame extent fixed.
func (p *plan) meetAcrossLanes(l *link) bool {
	a, b := l.a, l.b
	if a.node == nil || b.node == nil || a.parent != b.parent || l.sideA != 0 || l.sideB != 0 || math.Abs(l.x1()-l.x2()) >= minShortcutSegment {
		return false
	}
	sign := math.Copysign(1, b.x-a.x)
	extra := math.Ceil(math.Abs(b.x-a.x) - (a.w+b.w)/2 + 2*laneInset)
	if extra <= 0 || extra > throughLaneWidth {
		return false
	}
	var room [2]float64
	lane := false
	for i, v := range []*cell{a, b} {
		if len(v.children) > 0 || !v.growBand(p.horizontal) || v.node.HasIconDecoration() || v.left != 0 || v.right != 0 {
			return false
		}
		face, toward := v.after, sign
		if v == b {
			face, toward = v.before, -sign
		}
		j := 0
		if toward > 0 {
			j = len(face) - 1
		}
		if len(face) < 2 || face[j] != l {
			return false
		}
		row := v.parent.rows[v.rank].cells
		k := v.order + int(toward)
		if k < 0 || k >= len(row) {
			continue
		}
		lo, hi := v.slideRange()
		space := hi - v.x
		if toward < 0 {
			space = v.x - lo
		}
		// A through lane contains just a shaft. Keep one full
		// marker width clear between that shaft and the box.
		if row[k].node == nil && row[k].w == throughLaneWidth {
			lane = true
			space += throughLaneWidth/2 + layoutgraph.NodeGap - layoutgraph.FanCornerInset
		}
		room[i] = max(0, math.Floor(space))
	}
	if !lane || room[0]+room[1] < extra {
		return false
	}
	growA := max(extra-room[1], min(room[0], math.Ceil(extra/2)))
	x := a.x + sign*(a.w/2+growA-laneInset)
	for _, v := range []*cell{a, b} {
		shift := sign * growA / 2
		if v == b {
			shift = -sign * (extra - growA) / 2
		}
		v.x += shift
		v.w += 2 * math.Abs(shift)
		v.node.Width, v.node.Height = p.axes(v.w, v.h)
		for _, u := range v.before {
			u.ex -= shift
		}
		for _, u := range v.after {
			u.dx -= shift
		}
	}
	l.dx, l.ex = x-a.x, x-b.x
	return true
}
