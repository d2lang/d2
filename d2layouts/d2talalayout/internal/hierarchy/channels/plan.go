package channels

import (
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// weakOrder chooses an initial orientation for unconstrained connections.
// Only one-way arrows require a specific direction.
type weakOrder uint8

const (
	asWritten weakOrder = iota
	balanceArrows
	byDeclaration
	reverseLinks
)

// A channel is the strip of free space between two consecutive ranks. Each
// connection crosses one or more channels, even if its endpoints are several
// containers apart. Routing in these strips avoids a visibility graph search
// and reserves space for turns before placing the next rank.
type plan struct {
	space map[string]geo.Point
	*buffers
	work                        *workspace
	horizontal, reverse         bool
	stack, dock, chain, wrapped bool
	columnFan                   bool
	weak                        weakOrder
	rowPorts, outerReverse      bool
	guard                       *limits.WorkGuard
	root                        *cell
	returns                     returnFan
	slots                       int
	crossings, threshold        int
}

// A cell is a single ordered position in a rank. A real node owns
// one cell. Long wires occupy a temporary cell on every skipped rank.
// Containers use the same representation recursively.
type cell struct {
	spine                       []spineArc
	node                        *layoutgraph.Node // nil on the root and on a through lane
	parent                      *cell
	depth, rank, order          int
	exits                       int
	group, seen                 int
	first, last                 int
	loose                       []*cell
	labeledBefore, labeledAfter bool
	bypass, mirror, tight       bool
	returnGap                   float64
	key, scale, target          float64
	children                    []*cell
	rows                        []row
	edges                       []*wire // connections whose two ends first meet in this scope
	in, out                     []*wire // as projected onto the children of this cell's parent
	// links at a boundary also belong to every child enclosing the port.
	before, after []*link

	// Geometry local to the enclosing frame. x is the center across the
	// flow, y the leading edge along it. The final transform orients both
	// boxes and paths, without reflecting the text.
	x, y, w, h               float64
	left, right, top, bottom float64
}

type row struct {
	cells                     []*cell
	links                     []*link // in the channel just after this row
	y, height, gap            float64
	reserve, stair, perimeter bool
}

// A wire represents one non-loop edge. Its path has one link for
// each strip used, including the strips inside its endpoint frames.
type wire struct {
	enter, leave *layoutgraph.Node
	around       *layoutgraph.Node
	sidePort     [2]float64
	reconnect    bool
	reversed     bool
	duplicate    bool // counts with its parallel peer when breaking a frame cycle
	track        int
	caption      *cell
	edge         *layoutgraph.Edge
	// First and last endpoints, and the blocks containing them under the
	// nearest shared parent. The layout may run against the written arrow.
	start, end, from, to *cell
	path                 []*link
	crowded, needsStrip  bool
	boxIndex, inkIndex   int // placed caption and first shaft in the scene
	pitch, minGap        float64
}

// A link joins two consecutive ranks. Roles a and b are the ports
// themselves. The containing siblings from and to can be much larger.
type link struct {
	channel         *row
	peerKey         float64 // key at the far end, fixed during a sift
	insetA, insetB  float64
	wire            *wire
	band            bool
	outerTrack      int8   // negative at first rank, positive at last rank
	frameA, frameB  uint16 // intervening terminals on an enclosing frame
	via, turn2, mid float64
	lo, hi          float64
	// Port owners (possibly through lanes) and immediate children.
	a, b, from, to *cell
	// x offsets from the respective endpoints, and y from the frame.
	dx, ex, turn   float64
	sideA, sideB   float64
	slotA, slotB   int
	pitchA, pitchB float64
}

func (p *plan) axes(w, h float64) (float64, float64) {
	if p.horizontal {
		return h, w
	}
	return w, h
}

func (p *plan) point(x, y float64) *geo.Point {
	if p.reverse {
		y = p.root.h - y
	}
	a, b := p.axes(x, y)
	return geo.NewPoint(a, b)
}

func (p *plan) build(frame *layoutgraph.Node, nodes []*layoutgraph.Node, edges []*layoutgraph.Edge, split map[*layoutgraph.Node]*scope, alternate bool) (bool, error) {
	p.allocate(len(nodes)+1, len(edges))
	p.root = &p.cells[0]
	byNode := make(map[*layoutgraph.Node]*cell, len(nodes)+1)
	p.root.node = frame
	byNode[frame] = p.root
	for i, n := range nodes {
		c := &p.cells[i+1]
		byNode[n] = c
		c.node = n
		if n.FixedTopLeft != nil || len(n.Nears) != 0 || n.ForceOrthogonal {
			return false, nil
		}
	}
	for i := 1; i < len(p.cells); i++ {
		c := &p.cells[i]
		c.parent = byNode[c.node.Container]
		c.parent.children = append(c.parent.children, c)
	}
	p.root.setDepth(0, 0)
	p.wires = p.wires[:0]
	for _, e := range edges {
		if e.IsLoop() {
			continue
		}
		if e.Label != nil && e.Label.Position != label.Unset {
			e.Label.FixPosition()
		}
		a, b := byNode[e.From], byNode[e.To]
		if child := split[e.From]; child != nil {
			a = byNode[child.frame]
		}
		if child := split[e.To]; child != nil {
			b = byNode[child.frame]
		}
		from, to := a, b
		for from.depth > to.depth {
			from = from.parent
		}
		for to.depth > from.depth {
			to = to.parent
		}
		if from == to {
			e.Points = nil
			continue
		}
		for from.parent != to.parent {
			from, to = from.parent, to.parent
		}
		p.wires = append(p.wires, wire{})
		w := &p.wires[len(p.wires)-1]
		w.edge, w.start, w.end, w.from, w.to = e, a, b, from, to
		w.measure(p)
		from.parent.edges = append(from.parent.edges, w)
	}
	if err := p.rank(p.root, alternate); err != nil {
		return false, err
	}
	if split == nil && frame == nil {
		if ok, err := p.tryPrimaryPath(); ok || err != nil {
			return ok, err
		}
	}
	return p.arrange(false)
}

// Reserve the transverse pitch at the face and the minimum gap
// along the flow before assigning tracks.
func (w *wire) measure(p *plan) {
	e := w.edge
	w.minGap = max(36, float64(e.JunctionSpan))
	for _, head := range []*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
		if head != nil {
			across, _ := p.axes(head.Width, head.Height)
			w.pitch = max(w.pitch, across*2+24)
		}
	}
	// The default gap fits two ordinary markers. Large arrowheads
	// need room for their full silhouettes and a visible shaft.
	if e.Style.StrokeWidth != nil || e.HasSourceArrow() && e.HasTargetArrow() {
		from, to, pitch := e.GridLinkSize()
		w.minGap = max(w.minGap, from+to+layoutgraph.MinArrowheadClearance)
		if pitch > 24 {
			w.pitch = max(w.pitch, pitch)
		}
	}
	if e.MovingIcon.Footprint != 0 {
		// Leave room even for a full-size moving image between two
		// adjacent terminals. The moving caption itself is measured
		// by the same geometry used when painting the connection.
		w.pitch = max(w.pitch, 2*layoutgraph.MinRouteNodeClearance)
	}
}

func (p *plan) buildLanes() (bool, error) {
	// Count intermediate waypoints before expanding any routes. This
	// bounds storage even for a sparse graph with many long edges.
	slots := 0
	var ancestry int64
	for i := range p.wires {
		w := &p.wires[i]
		ancestry += int64(w.start.depth + w.end.depth)
		slots += max(w.from.rank, w.to.rank) - min(w.from.rank, w.to.rank) - 1
		a, b, f, t := w.start, w.end, w.from, w.to
		if f.rank > t.rank {
			a, b, f, t = b, a, t, f
		}
		for v := a; v != f; v = v.parent {
			slots += len(v.parent.rows) - 1 - v.rank
		}
		for v := b; v != t; v = v.parent {
			slots += v.rank
		}
		if slots > limits.MaxEngineEdges || slots < 0 {
			return false, nil
		}
	}
	if err := p.guard.Add(ancestry + int64(slots+len(p.wires))); err != nil {
		return false, err
	}
	p.lanes = storage(p.lanes, slots)
	p.links = storage(p.links, slots+len(p.wires))
	p.paths = storage(p.paths, len(p.links))
	start := 0
	for i := range p.wires {
		w := &p.wires[i]
		if w.from.rank > w.to.rank {
			w.from, w.to = w.to, w.from
			w.start, w.end = w.end, w.start
		}
		a, b := w.edge.From, w.edge.To
		if a != w.start.node && !a.IsDescendantOf(w.start.node) {
			a, b = b, a
			w.reversed = true
		}
		if a != w.start.node {
			w.leave = a
		}
		if b != w.end.node {
			w.enter = b
		}
		if w.pitch > 0 {
			w.start.labeledAfter = true
			w.end.labeledBefore = true
		}
		if w.to.rank-w.from.rank >= 3 || w.edge.From != w.start.node && len(w.from.parent.rows) > 2 && len(w.from.parent.edges) > len(w.from.parent.children) {
			w.from.parent.bypass = true
		}
		if !p.thread(w, start) {
			return false, nil
		}
		start += len(w.path)
		if p.horizontal && w.edge.HasTableColumn() {
			p.rowPorts = true
			w.path[0].insetA = w.rowOffset(w.start)
			w.path[len(w.path)-1].insetB = w.rowOffset(w.end)
		}
	}
	if p.dock {
		p.rowPorts = true
		for i := range p.wires {
			w := &p.wires[i]
			if w.leave != nil {
				if err := p.guard.Add(int64(len(w.leave.Edges) + len(w.start.after))); err != nil {
					return false, err
				}
				w.path[0].insetA = p.fraction(w.leave, w.start, false)
			}
			if w.enter != nil {
				if err := p.guard.Add(int64(len(w.enter.Edges) + len(w.end.before))); err != nil {
					return false, err
				}
				w.path[len(w.path)-1].insetB = p.fraction(w.enter, w.end, true)
			}
		}
	}
	for i := range p.cells {
		c := &p.cells[i]
		if len(c.children) > 0 {
			c.components()
		}
	}
	return true, nil
}

func (p *plan) arrange(short bool) (bool, error) {
	if ok, err := p.buildLanes(); !ok || err != nil {
		return false, err
	}
	if err := p.order(short); err != nil {
		return false, err
	}
	if p.dock {
		for i := range p.cells {
			c := &p.cells[i]
			for j := range c.rows {
				p.orderBranches(c, &c.rows[j])
			}
		}
		for i := range p.cells {
			v := &p.cells[i]
			if v.mirror || len(v.before) != 2 || v.before[0].insetA*v.before[1].insetA < 0 && len(v.parent.rows[v.rank].cells) > 2 {
				continue
			}
			a, b := v.before[0], v.before[1]
			if a.wire.reconnect || b.wire.reconnect || a.wire.enter == nil || b.wire.enter == nil || a.b != v || b.b != v || (a.startKey()-b.startKey())*(a.insetB-b.insetB) >= 0 {
				continue
			}
			if err := p.guard.Add(int64(len(a.wire.enter.Edges) + len(v.before))); err != nil {
				return false, err
			}
			if _, side := p.portal(a.wire.enter, v, true); !side {
				continue
			}
			v.mirror = true
			for _, l := range v.before {
				if l.wire.enter != nil {
					if err := p.guard.Add(int64(len(l.wire.enter.Edges) + len(v.before))); err != nil {
						return false, err
					}
					l.insetB = p.fraction(l.wire.enter, v, true)
				}
			}
			for _, l := range v.after {
				if l.wire.leave != nil {
					if err := p.guard.Add(int64(len(l.wire.leave.Edges) + len(v.after))); err != nil {
						return false, err
					}
					l.insetA = p.fraction(l.wire.leave, v, false)
				}
			}
		}
	}
	return true, nil
}

func (c *cell) setDepth(d, i int) int {
	c.depth, c.first = d, i
	i++
	for _, child := range c.children {
		i = child.setDepth(d+1, i)
	}
	c.last = i
	return i
}

func (c *cell) encloses(v *cell) bool { return c.first <= v.first && v.first < c.last }

// A disconnected component owns a contiguous band across the flow.
// Isolated shapes share a separate grid. Where wires leave the frame,
// let the outside order influence the placement of their local endpoints.
func (c *cell) components() {
	var buf [96]*cell
	todo := buf[:0]
	group := 0
	for _, v := range c.children {
		if len(v.before)+len(v.after) == 0 {
			c.loose = append(c.loose, v)
			v.group = -1
			continue
		}
		if v.group > 0 {
			continue
		}
		group++
		if len(c.before)+len(c.after) > 0 {
			group = 1
		}
		todo = append(todo[:0], v)
		v.group = group
		for i := 0; i < len(todo); i++ {
			u := todo[i]
			add := func(z *cell) {
				if z.parent == c && z.group == 0 {
					z.group = group
					todo = append(todo, z)
				}
			}
			for _, l := range u.after {
				add(l.to)
			}
			for _, l := range u.before {
				add(l.from)
			}
		}
	}
	if len(c.loose) > 0 {
		for i := range c.rows {
			c.rows[i].cells = slices.DeleteFunc(c.rows[i].cells, func(v *cell) bool { return v.group < 0 })
		}
	}
}

func (r *row) add(v *cell) {
	v.order = len(r.cells)
	r.cells = append(r.cells, v)
}

// storage reserves a slice for a planning pass. Small changes in rank
// often add just one or two lanes. Leave a little spare capacity when
// growing a previous trial to avoid copying the entire arena each time.
func storage[T any](prev []T, n int) []T {
	if cap(prev) < n {
		return make([]T, n, max(n, cap(prev)+cap(prev)/2))
	}
	return prev[:n]
}

const throughLaneWidth = 12

func (p *plan) lane(frame *cell, rank int) *cell {
	v := &p.lanes[p.slots]
	*v = cell{parent: frame, rank: rank, depth: frame.depth + 1, w: throughLaneWidth}
	if p.wrapped {
		// A single shaft and a real box can share the ordinary node gap.
		// This still gives both a full 20px clearance from the next item.
		v.w = 0
	}
	frame.rows[rank].add(v)
	p.slots++
	return v
}

// Thread a wire through skipped ranks on the way out of its source,
// through the common scope and down into its destination. Only a turn in
// the free strip between rows is needed to reach the next reserved slot.
func (p *plan) thread(w *wire, start int) bool {
	var buf [12]*cell
	path := buf[:0]
	path = append(path, w.start)
	for v := w.start; v != w.from; v = v.parent {
		for i := v.rank + 1; i < len(v.parent.rows); i++ {
			path = append(path, p.lane(v.parent, i))
		}
	}
	for i := w.from.rank + 1; i < w.to.rank; i++ {
		path = append(path, p.lane(w.from.parent, i))
	}
	mid := len(path)
	path = append(path, w.end)
	for v := w.end; v != w.to; v = v.parent {
		for i := v.rank - 1; i >= 0; i-- {
			path = append(path, p.lane(v.parent, i))
		}
	}
	slices.Reverse(path[mid:])
	links := p.links[start : start+len(path)-1]
	w.path = p.paths[start : start+len(links) : start+len(links)]
	for i := range links {
		l := &links[i]
		a, b := path[i], path[i+1]
		if a.node == nil && w.edge.MovingIcon.Footprint != 0 {
			a.w = max(a.w, 2*layoutgraph.MinRouteNodeClearance)
		}
		*l = link{wire: w, a: a, b: b}
		w.path[i] = l
		// A through lane has exactly one link on each face. Use the
		// path itself for those two one-element adjacency lists.
		if a.node == nil {
			a.after = w.path[i : i : i+1]
		}
		if b.node == nil {
			b.before = w.path[i : i : i+1]
		}
		// Each intermediate frame owns the order of its boundary ports.
		for a.depth > b.depth {
			a.after = append(a.after, l)
			a = a.parent
		}
		for b.depth > a.depth {
			b.before = append(b.before, l)
			b = b.parent
		}
		for a.parent != b.parent {
			a.after = append(a.after, l)
			b.before = append(b.before, l)
			a, b = a.parent, b.parent
		}
		a.after = append(a.after, l)
		b.before = append(b.before, l)
		l.from, l.to = a, b
		if a.parent == nil || a.rank+1 != b.rank {
			return false
		}
		r := &a.parent.rows[a.rank]
		l.channel = r
		r.links = append(r.links, l)
	}
	return true
}
