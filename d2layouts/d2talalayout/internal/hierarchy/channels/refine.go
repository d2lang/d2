package channels

import "github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"

// refineRanks spends additional work only where ordering alone left
// crossings. Try alternate orientations before moving individual fans.
// Defer physical coordinates, ports and routes until the order is final.
func (p *plan) refineRanks(nodes []*layoutgraph.Node, edges []*layoutgraph.Edge) error {
	if p.regularRanks() {
		if err := p.stageOrder(); err != nil || p.crossings == 0 {
			return err
		}
	}
	initial, initialSlots := p.crossings, p.slots
	size := len(p.cells) + len(p.wires)
	small := size <= 32
	flexible := p.hasBidirectionalEdges()
	nested := len(p.cells) > len(p.root.children)+1
	if len(p.wires) <= fanWidth && len(p.cells) <= fanCells && (p.hasNeutralBranches() || flexible && nested) {
		for _, order := range []weakOrder{byDeclaration, reverseLinks, balanceArrows} {
			if order == balanceArrows && !flexible {
				break
			}
			q := p.alternative(order)
			if flexible {
				q.threshold = p.crossings
			}
			ok, err := q.build(p.root.node, nodes, edges, nil, order == reverseLinks)
			if err != nil {
				return err
			}
			// A long detour through several ranks rarely pays for a
			// single crossing. Allow more slack for a planar order.
			gain := p.crossings - q.crossings
			if !ok || gain <= 0 || q.feedback() > p.feedback() || q.slots > p.slots+len(p.wires) {
				continue
			}
			if q.crossings == 0 || q.slots <= p.slots+3*gain {
				*p = q
				if p.crossings == 0 {
					return nil
				}
			}
		}
	}
	var search fanSearch
	if !flexible || size > 48 {
		if err := p.refitFans(&search, false); err != nil {
			return err
		}
		if p.crossings == 0 {
			return nil
		}
	}

	// Once fan moves have opened enough ranks that most of them
	// contain just one real node, splitting or sweeping again
	// mostly adds waypoints to long edges. Keep the narrow order
	// if only a few crossings remain. Small graphs can try both.
	if !small && !nested && 2*p.crossings <= initial && p.crossings <= 4 && len(p.root.rows)*3 > len(p.root.children)*2 {
		return nil
	}
	before := p.crossings
	// For a single scope the fan search can already move any one
	// vertex. Try additional ranks for a cycle or a nearly planar
	// result, or if the graph spans several scopes.
	trySplit := small && p.feedback() > 0 || size <= 40 && p.crossings <= 4 && p.crossings < initial
	if flexible || trySplit || !p.canRefitFans() {
		if p.crossings > 1 && size <= 48 && (flexible && !nested || !small && p.earlySink()) && !p.regularRanks() {
			q := p.alternative(balanceArrows)
			ok, err := q.build(p.root.node, nodes, edges, nil, false)
			if err != nil {
				return err
			}
			better := q.crossings < p.crossings || q.crossings == p.crossings && q.slots+2 < p.slots
			if ok && better && q.feedback() <= p.feedback() && q.slots <= p.slots+12 {
				*p = q
			}
		}
		// A second split can free a terminal on the opposite side.
		// Only repeat after a gain, and cap the search on large inputs.
		for range 2 {
			if p.crossings == 0 {
				return nil
			}
			old := p.crossings
			if err := p.splitRank(&search); err != nil {
				return err
			}
			// A large gain on a single scope can leave just one
			// crossing and more waypoints than wires. Only a planar
			// drawing could repay stretching those paths further.
			if !nested && old >= 4 && p.crossings == 1 && p.slots > len(p.wires) {
				return nil
			}
			if p.crossings == old || !small && !p.denseEnds() {
				break
			}
		}
		if small && p.crossings > 0 && p.feedback() > 0 {
			q := p.alternative(asWritten)
			ok, err := q.build(p.root.node, nodes, edges, nil, true)
			if err != nil {
				return err
			}
			if ok && q.crossings < p.crossings && q.feedback() <= p.feedback()+1 && q.slots <= p.slots+6 {
				*p = q
			}
		}
	}
	if p.parallelBranches() {
		return nil
	}
	if err := p.refitFrames(&search, false); err != nil {
		return err
	}
	if err := p.refitFrames(&search, true); err != nil {
		return err
	}
	if p.crossings == 0 || flexible && p.crossings >= before {
		return nil
	}

	// Refit from the other end when the new ranks opened a gap.
	if p.crossings < initial {
		if err := p.refitFans(&search, true); err != nil {
			return err
		}
	}
	if p.singleScope() {
		// When every link originally connected adjacent ranks, a
		// sweep mostly stretches the drawing. Keep it for nearly
		// planar graphs and for branches with long detours.
		if p.crossings > 3 && (initialSlots == 0 || p.crossings > 16 || p.crossings*2 < initial || len(p.cells) > 24 && p.slots < len(p.wires)) {
			return nil
		}
	} else if flexible || p.crossings > 16 || len(p.root.rows) < 4 || !p.sharedFanIn() && p.crossings > 4 {
		return nil
	}
	return p.sweepRanks(&search)
}

// Repeated branches with the same outside connections should
// remain side by side. A move can save crossings by turning a bank
// of peers into a staircase, at the cost of a bend on every arm.
func (p *plan) parallelBranches() bool {
	if len(p.cells) == len(p.root.children)+1 || len(p.root.edges) > fanWidth {
		return false
	}
	for _, r := range p.root.rows {
		var peer *cell
		count := 0
		in, out := true, true
		oneEntrance, oneExit := true, true
		for _, v := range r.cells {
			if v.node == nil {
				continue
			}
			if len(v.children) == 0 {
				count = 0
				break
			}
			for _, l := range v.before {
				oneEntrance = oneEntrance && l.wire.end == v.before[0].wire.end
			}
			for _, l := range v.after {
				oneExit = oneExit && l.wire.start == v.after[0].wire.start
			}
			if peer != nil {
				in = in && sameTerminals(peer.before, v.before, true)
				out = out && sameTerminals(peer.after, v.after, false)
			}
			count++
			peer = v
		}
		if count < 3 && count*2 < len(p.root.children) {
			continue
		}
		if count > 1 && in && out {
			return true
		}
		// Three or more frames can also form a bank when one
		// shared terminal fans out to distinct downstream peers
		// through a single exit in each frame (or vice versa).
		if count >= 3 {
			fanOut := in && len(peer.before) == 1 && oneExit
			fanIn := out && len(peer.after) == 1 && oneEntrance
			if fanIn || fanOut {
				return true
			}
		}
	}
	return false
}

func sameTerminals(a, b []*link, in bool) bool {
	if len(a) != len(b) {
		return false
	}
	var matched uint64
	for _, l := range a {
		found := false
		for i, r := range b {
			if matched&(1<<i) != 0 {
				continue
			}
			if in && l.wire.start == r.wire.start || !in && l.wire.end == r.wire.end {
				matched |= 1 << i
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Three or more sinks can compete for the central rank.
// A single split already tests both alternatives for a pair.
func (p *plan) sharedFanIn() bool {
	sinks := 0
	for _, v := range p.root.children {
		if len(v.after) == 0 && len(v.before) > 0 {
			sinks++
		}
	}
	return sinks > 2
}

func (p *plan) alternative(order weakOrder) plan {
	return plan{horizontal: p.horizontal, reverse: p.reverse, stack: p.stack, outerReverse: p.outerReverse, guard: p.guard, work: p.work, weak: order}
}

func (p *plan) earlySink() bool {
	for i := range p.cells {
		v := &p.cells[i]
		if len(v.out) == 0 && len(v.in) > 1 && v.exits == 0 && v.rank < len(v.parent.rows)-2 {
			return true
		}
	}
	return false
}

// Two endpoints of an undirected link may be declared in the
// opposite order to their containers. Neither ordering is mandatory.
func (p *plan) hasNeutralBranches() bool {
	var directed, neutral bool
	for i := range p.wires {
		w := &p.wires[i]
		directed = directed || w.edge.IsDirected()
		neutral = neutral || (w.from != w.start || w.to != w.end) && !w.edge.HasSourceArrow() && !w.edge.HasTargetArrow()
	}
	return directed && neutral
}

func (p *plan) hasBidirectionalEdges() bool {
	for i := range p.wires {
		w := &p.wires[i]
		if w.edge.HasTargetArrow() && w.edge.HasSourceArrow() {
			return true
		}
	}
	return false
}

func (p *plan) feedback() int {
	n := 0
	for i := range p.wires {
		w := &p.wires[i]
		if w.edge.IsDirected() && w.edge.From != w.start.node {
			n++
		}
	}
	return n
}
