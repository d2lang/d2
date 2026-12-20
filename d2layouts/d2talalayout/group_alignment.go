package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A shift has at most two moving components. Splitting the offset between
// both ends can straighten a link when neither side has room to move alone.
type linkedShift struct {
	axis   int
	group  map[*layoutgraph.Node]int
	a, b   int
	da, db float64
}

func (s linkedShift) delta(n *layoutgraph.Node) float64 {
	switch s.group[n] {
	case s.a:
		return s.da
	case s.b:
		return s.db
	}
	return 0
}

func (s linkedShift) shift(p *geo.Point, delta float64) *geo.Point {
	if delta == 0 {
		return p
	}
	if s.axis == 0 {
		return geo.NewPoint(p.X+delta, p.Y)
	}
	return geo.NewPoint(p.X, p.Y+delta)
}

// A straight wire perpendicular to the slide axis ties its ends together.
// A label also binds its whole path, including any apparently free legs.
func linkedComponents(g *layoutgraph.Graph, axis int) map[*layoutgraph.Node]int {
	groups := make(map[*layoutgraph.Node]int, len(g.Nodes))
	for i, n := range g.Nodes {
		// Group zero is fixed. Never resize or independently move a boundary.
		if !n.IsContainer() && !n.IsInvisible && !n.IsSequenceStep() {
			groups[n] = i + 1
		}
	}
	for _, e := range g.Edges {
		a, b := groups[e.From], groups[e.To]
		if a == b {
			continue
		}
		start, _ := runPoint(e.Points[0], axis)
		end, _ := runPoint(e.Points[len(e.Points)-1], axis)
		if e.Label == nil && e.SourceArrowheadLabel == nil && e.TargetArrowheadLabel == nil && !e.IsInvisible && (len(e.Points) != 2 || start != end) {
			continue
		}
		if a > b {
			a, b = b, a
		}
		for _, n := range g.Nodes {
			if groups[n] == b {
				groups[n] = a
			}
		}
	}
	return groups
}

// Don't trade a centered fork for one straight branch. Compare the two
// outermost destinations of each shared port, in coordinates relative to it.
func (s linkedShift) preservesForks(g *layoutgraph.Graph) bool {
	for _, n := range g.Nodes {
		if len(n.Edges) < 2 {
			continue
		}
		type ends struct{ lo, hi, nextLo, nextHi float64 }
		forks := make(map[geo.Point]ends)
		for _, e := range n.Edges {
			if e.IsInvisible || e.From == e.To || len(e.Points) > 4 {
				continue
			}
			p := e.Points
			from, to, other := p[0], p[len(p)-1], e.To
			if n == e.To {
				from, to, other = to, from, e.From
			}
			x, _ := runPoint(from, s.axis)
			y, _ := runPoint(to, s.axis)
			u, _ := runPoint(p[1], s.axis)
			v, _ := runPoint(p[len(p)-2], s.axis)
			if (e.From == n && (x != u || y != v)) || (e.From != n && (x != v || y != u)) {
				continue
			}
			a, b := y-x, y-x+s.delta(other)-s.delta(n)
			f, ok := forks[*from]
			if !ok {
				f = ends{a, a, b, b}
			} else {
				f = ends{min(f.lo, a), max(f.hi, a), min(f.nextLo, b), max(f.nextHi, b)}
			}
			forks[*from] = f
		}
		for _, f := range forks {
			if f.lo < 0 && f.hi > 0 && math.Abs(f.nextLo+f.nextHi) > math.Abs(f.lo+f.hi)+2 {
				return false
			}
		}
	}
	return true
}

// Shift the terminal legs along with their ports. Only collapse a Z when
// the new straight run has the same direction at both ends.
func (s linkedShift) route(e *layoutgraph.Edge, stems map[[2]geo.Point]int) ([]*geo.Point, bool) {
	a, b := s.delta(e.From), s.delta(e.To)
	p := e.Points
	if a == 0 && b == 0 {
		return p, true
	}
	q := make([]*geo.Point, len(p))
	x, _ := runPoint(p[0], s.axis)
	y, _ := runPoint(p[len(p)-1], s.axis)
	for i, pt := range p {
		v, _ := runPoint(pt, s.axis)
		switch {
		case a == b || i == 0 || i == 1 && v == x:
			q[i] = s.shift(pt, a)
		case i == len(p)-1 || i == len(p)-2 && v == y:
			q[i] = s.shift(pt, b)
		default:
			q[i] = pt
		}
	}
	if a == b {
		return q, true
	}
	if len(q) == 4 && *q[1] == *q[2] {
		u, l := runPoint(q[0], s.axis)
		v, h := runPoint(q[3], s.axis)
		w, t := runPoint(q[1], s.axis)
		if u != v || u != w || t <= min(l, h) || t >= max(l, h) {
			return nil, false
		}
		copyEdge := *e
		// Keep the original branch point explicit on a shared stem. Otherwise
		// the middle wire goes through a sibling's bend as an unsplit segment.
		if stems[[2]geo.Point{*p[0], *p[1]}] > 1 || stems[[2]geo.Point{*p[3], *p[2]}] > 1 {
			copyEdge.Points = []*geo.Point{q[0], q[1], q[3]}
			return copyEdge.Points, math.Abs(t-l) >= finishMinSegment(&copyEdge, 1) && math.Abs(h-t) >= finishMinSegment(&copyEdge, 2)
		}
		copyEdge.Points = []*geo.Point{q[0], q[3]}
		return copyEdge.Points, math.Abs(h-l) >= finishMinSegment(&copyEdge, 1)
	}
	for i := 1; i < len(p); i++ {
		u, _ := runPoint(p[i-1], s.axis)
		v, _ := runPoint(p[i], s.axis)
		r, _ := runPoint(q[i-1], s.axis)
		t, _ := runPoint(q[i], s.axis)
		if u-v == r-t {
			continue
		}
		room := max(36, finishMinSegment(e, i))
		// A straight wire must span the same connected-node gap that
		// local compaction reserves. A slide must not spend it again.
		if len(p) == 2 {
			room = max(room, linkedNodeGap)
		}
		if (u-v)*(r-t) <= 0 || math.Abs(r-t) < min(math.Abs(u-v), room) {
			return nil, false
		}
	}
	return q, true
}

func groupCenter(n *layoutgraph.Node, axis int) float64 {
	if axis == 0 {
		return n.TopLeft.X + n.Width/2
	}
	return n.TopLeft.Y + n.Height/2
}

// Count pairs newly sharing a centerline, net of any alignments lost.
// Never pull apart a close pair of equal-size siblings in the same box.
func (s linkedShift) gain(g *layoutgraph.Graph) (int, float64) {
	gain, travel := 0, 0.
	lost := make(map[*layoutgraph.Node]int)
	for i, n := range g.Nodes {
		a := s.delta(n)
		travel += math.Abs(a)
		for _, m := range g.Nodes[:i] {
			b := s.delta(m)
			if a == b || m.IsInvisible || n.IsInvisible {
				continue
			}
			d := groupCenter(n, s.axis) - groupCenter(m, s.axis)
			if math.Abs(d) <= 1 {
				// Do not pull a shape out of an established row or column.
				if math.Abs(d+a-b) > 1 && !n.IsContainer() && !m.IsContainer() {
					lost[n]++
					lost[m]++
					if lost[n] > 1 || lost[m] > 1 {
						return -1, travel
					}
				}
				gain--
			}
			if math.Abs(d+a-b) <= 1 {
				gain++
			}
			if n.Container != nil && n.Container == m.Container && n.Width == m.Width && n.Height == m.Height && n.SameShape(m) &&
				groupCenter(n, 1-s.axis) == groupCenter(m, 1-s.axis) && math.Abs(d+a-b) > math.Abs(d)+12 {
				size := n.Width
				if s.axis == 1 {
					size = n.Height
				}
				if math.Abs(d)-size <= 30 {
					return -1, travel
				}
			}
		}
	}
	return gain, travel
}

// Even when two paths already touch at a shared port, a slide must not
// extend an overlap or introduce a long, almost coincident pair of lines.
func closeParallelLength(a, b []finishRect) float64 {
	var length float64
	for _, p := range a {
		axis := 0
		if p[0] == p[2] {
			axis = 1
		}
		for _, q := range b {
			if q[1-axis] != q[3-axis] || math.Abs(p[1-axis]-q[1-axis]) >= 14 {
				continue
			}
			length += max(0, min(p[axis+2], q[axis+2])-max(p[axis], q[axis]))
		}
	}
	return length
}

func linkedGap(box finishRect, segments []finishRect) float64 {
	d := math.Inf(1)
	for _, r := range segments {
		d = min(d, r.gap(box))
	}
	return d
}

// Compare each box, decoration and route by identity, even when two bends
// disappeared. Keep inside margins as well as the gaps between siblings.
func linkedClear(g *layoutgraph.Graph, before []finishRect, labels int, paths [][]*geo.Point) bool {
	after, k := bandGeometry(g)
	if k != labels {
		return false
	}
	m := labels + len(g.Nodes)
	type wire struct {
		old, next []finishRect
		moved     bool
	}
	wires := make([]wire, len(paths))
	u, v := m, m
	for i, e := range g.Edges {
		p, q := before[u:u+len(paths[i])-1], after[v:v+len(e.Points)-1]
		u += len(p)
		v += len(q)
		wires[i] = wire{p, q, paths[i][0] != e.Points[0] || paths[i][len(paths[i])-1] != e.Points[len(e.Points)-1]}
		for _, other := range wires[:i] {
			if (wires[i].moved || other.moved) && closeParallelLength(q, other.next) > closeParallelLength(p, other.old)+.01 {
				return false
			}
		}
	}
	// A route inside a frame overlaps its filled rectangle. Measure against
	// the four walls instead, including return legs and outside captions.
	for _, n := range g.Nodes {
		if !n.IsContainer() {
			continue
		}
		for side := range 4 {
			wall := finishBox(n.TopLeft, n.Width, n.Height)
			wall[(side+2)%4] = wall[side]
			for j, a := range before[:m] {
				if a != after[j] && wall.gap(after[j])+.01 < min(30, wall.gap(a)) {
					return false
				}
			}
			for _, w := range wires {
				if !w.moved {
					continue
				}
				if len(w.old) != len(w.next) {
					if linkedGap(wall, w.next)+.01 < min(30, linkedGap(wall, w.old)) {
						return false
					}
					continue
				}
				for j, r := range w.old {
					if wall.gap(w.next[j])+.01 < min(30, wall.gap(r)) {
						return false
					}
				}
			}
		}
	}
	for i, a := range before[:m] {
		b := after[i]
		for j := i + 1; j < m; j++ {
			if a == b && before[j] == after[j] {
				continue
			}
			margin := 18.
			if i >= labels {
				margin = 35
			}
			old := a.gap(before[j])
			if old >= 0 && b.gap(after[j])+.01 < min(old, margin) {
				return false
			}
		}
		for _, w := range wires {
			if a == b && !w.moved {
				continue
			}
			margin := 16.
			if i >= labels {
				margin = 30
			}
			if old := linkedGap(a, w.old); old >= 0 && linkedGap(b, w.next)+.01 < min(margin, old) {
				return false
			}
		}
	}
	return true
}

// alignLinkedGroups considers just one simultaneous slide per drawing.
// An orthogonal jog suggests a target position, as do nearby sibling
// centers. A pure alignment move must improve several pairs or save wire.
func alignLinkedGroups(ctx context.Context, g *layoutgraph.Graph, ranked map[layoutgraph.EntityID]bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(g.Edges) == 0 || len(g.Nodes) < 2 {
		return false, nil
	}
	for _, e := range g.Edges {
		if len(e.Points) < 2 || e.IsCurve {
			return false, nil
		}
		for i, p := range e.Points[1:] {
			if p.X != e.Points[i].X && p.Y != e.Points[i].Y {
				return false, nil
			}
		}
	}
	original := make([]*geo.Point, len(g.Nodes))
	paths := make([][]*geo.Point, len(g.Edges))
	stems := make(map[[2]geo.Point]int)
	for i, n := range g.Nodes {
		original[i] = n.TopLeft
	}
	for i, e := range g.Edges {
		paths[i] = e.Points
		p := e.Points
		if len(p) >= 3 && !e.IsInvisible {
			stems[[2]geo.Point{*p[0], *p[1]}]++
			stems[[2]geo.Point{*p[len(p)-1], *p[len(p)-2]}]++
		}
	}
	before, labels := bandGeometry(g)
	area := g.Area()
	var best linkedShift
	score := 0.
	for axis := range 2 {
		groups := linkedComponents(g, axis)
		pairs := forwardRankedPairs(g, axis, ranked)
		budget := 48
		try := func(a, b int, da, db float64) {
			if budget <= 0 || a == b || a == 0 && da != 0 || b == 0 && db != 0 || ctx.Err() != nil {
				return
			}
			budget--
			s := linkedShift{axis, groups, a, b, da, db}
			gain, travel := s.gain(g)
			if gain < 0 || !s.preservesForks(g) {
				return
			}
			defer func() {
				for i, n := range g.Nodes {
					n.TopLeft = original[i]
				}
				for i, e := range g.Edges {
					e.Points = paths[i]
				}
			}()
			saved, removed := 0., 0
			for _, e := range g.Edges {
				q, ok := s.route(e, stems)
				if !ok {
					return
				}
				removed += len(e.Points) - len(q)
				saved += e.Length() - geo.Route(q).Length()
				e.Points = q
			}
			if saved < -0.01 || removed == 0 && (gain < 1 || gain == 1 && saved < 8) || removed > 0 && saved < 8 {
				return
			}
			// Prefer deleting a pair of turns to small centerline improvements.
			quality := float64(removed)*150 + float64(gain)*20 + saved - travel*.2
			if quality <= score {
				return
			}
			for _, n := range g.Nodes {
				n.TopLeft = s.shift(n.TopLeft, s.delta(n))
				if c := n.Container; c != nil && s.delta(n) != 0 {
					k := s.delta(n)
					x, _ := runPoint(n.TopLeft, axis)
					y, _ := runPoint(c.TopLeft, axis)
					w, h := n.Width, c.Width
					if axis == 1 {
						w, h = n.Height, c.Height
					}
					if min(x-y, y+h-x-w) < min(36, x-k-y, y+h-x+k-w) {
						return
					}
				}
			}
			// Straightening a jog is not worth reversing a ranked connection.
			for _, p := range pairs {
				if p.gap(axis) < 0 {
					return
				}
			}
			if g.Area() <= area+.01 && linkedClear(g, before, labels, paths) {
				best, score = s, quality
			}
		}
		for _, e := range g.Edges {
			if e.IsInvisible || len(e.Points) != 4 {
				continue
			}
			x, _ := runPoint(e.Points[0], axis)
			y, _ := runPoint(e.Points[3], axis)
			u, _ := runPoint(e.Points[1], axis)
			v, _ := runPoint(e.Points[2], axis)
			if u != x || v != y {
				continue
			}
			d := y - x
			if d != math.Round(d) || math.Abs(d) < 8 || math.Abs(d) > 200 {
				continue
			}
			a, b := groups[e.From], groups[e.To]
			try(a, b, d, 0)
			try(a, b, 0, -d)
			h := math.Round(d / 2)
			try(a, b, h, h-d)
		}
		for i, n := range g.Nodes {
			if budget <= 0 {
				break
			}
			for _, m := range g.Nodes[:i] {
				if n.Container != m.Container || !n.SameShape(m) || groups[n] == groups[m] || len(n.Edges)+len(m.Edges) == 0 {
					continue
				}
				d := math.Round(groupCenter(m, axis) - groupCenter(n, axis))
				if math.Abs(d) < 8 || math.Abs(d) > 40 || math.Abs(groupCenter(n, 1-axis)-groupCenter(m, 1-axis)) > 450 {
					continue
				}
				try(groups[n], groups[m], d, 0)
				try(groups[n], groups[m], 0, -d)
			}
		}
	}
	if err := ctx.Err(); err != nil || score == 0 {
		return false, err
	}
	for _, n := range g.Nodes {
		n.TopLeft = best.shift(n.TopLeft, best.delta(n))
	}
	for _, e := range g.Edges {
		e.Points, _ = best.route(e, stems)
	}
	return true, nil
}
