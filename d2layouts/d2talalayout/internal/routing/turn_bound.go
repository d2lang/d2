package routing

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

// Travel along a straight run of the visibility graph need not cost a
// bend. Changing runs at their intersection does. Collapse each run into
// one vertex, with a unit edge between the horizontal and vertical runs
// at each intersection. Ports may be traversed and obstacles, wire lengths
// and crossing penalties ignored. Shortest paths in this relaxed graph
// therefore give a lower bound on the number of paid turns.
//
// Build once per OVG, shared read-only by all searches and route orders.
// Zero is reserved for centers. Small grids and grids which cannot be
// indexed in 16 bits keep the ordinary distance-ordered search.
type turnGraph struct {
	ends  []int32 // neighbors of i are turns[ends[i-1]:ends[i]]
	turns []uint16
}

const (
	verticalRun = iota
	horizontalRun
)

const minTurnGraphNodes = 256

func (g *ovgSearchGraph) buildRuns() {
	g.ends = g.ends[:0]
	if len(g.nodes) < minTurnGraphNodes {
		return
	}
	ends := append(g.ends, 0)
	var queue []uint32
	for axis, flag := range [2]uint32{ovgAdjFlagVert, ovgAdjFlagHoriz} {
		for i := range g.nodes {
			s := &g.nodes[i]
			if s.flags&ovgNodeFlagCenter != 0 || s.run[axis] != 0 {
				continue
			}
			if len(ends) > math.MaxUint16 {
				return
			}
			id := uint16(len(ends))
			s.run[axis] = id
			queue = append(queue[:0], uint32(i))
			for head := 0; head < len(queue); head++ {
				n := &g.nodes[queue[head]]
				for _, edge := range g.adjEdges[n.adjStart:n.adjEnd] {
					f := edge.toIdxFlags
					if f&flag == 0 {
						continue
					}
					j := f & ovgAdjIdxMask
					other := &g.nodes[j]
					if other.flags&ovgNodeFlagCenter != 0 {
						continue
					}
					// Coincident endpoints can change axis for free.
					if f&(ovgAdjFlagHoriz|ovgAdjFlagVert) == ovgAdjFlagHoriz|ovgAdjFlagVert {
						return
					}
					if other.run[axis] == 0 {
						other.run[axis] = id
						queue = append(queue, j)
					}
				}
			}
			ends = append(ends, int32(len(queue)))
		}
	}

	// Counted once from each axis. Use the offsets as insertion cursors,
	// leaving the exclusive end of each adjacency list in place.
	var count int32
	for i, n := range ends {
		ends[i] = count
		count += n
	}
	if cap(g.turns) < int(count) {
		g.turns = make([]uint16, count)
	}
	g.turns = g.turns[:count]
	for i := range g.nodes {
		v, h := g.nodes[i].run[verticalRun], g.nodes[i].run[horizontalRun]
		if v != 0 {
			g.turns[ends[v]] = h
			ends[v]++
			g.turns[ends[h]] = v
			ends[h]++
		}
	}
	g.ends = ends
}

// Express the final port charge in eighths of the cheapest bend.
// Zero in the marks array means the remaining cost is at least three
// bends, even for a run that cannot reach the target at all.
const (
	turnUnit    = 8
	turnHorizon = 3 * turnUnit
)

func turnUnits(cost, floor float64) uint8 {
	if !(floor > 0 && cost > 0) {
		return 0
	}
	n := uint8(min(turnHorizon, cost*turnUnit/floor))
	// Division can round up to an integer just above the actual bound.
	if n > 0 && float64(n)*(floor/turnUnit) > cost {
		n--
	}
	return n
}

// Every interior arc is horizontal or vertical. Even if the final
// segment to the center is almost free, the route must first reach
// one of the center's neighbors. Enclose all of them, including ports
// protruding beyond the shape. A prohibited shared span can replace its
// length by a fixed charge, so that charge caps the length bound.
type portBounds struct {
	barriers                        []barrierPoint
	left, right, top, bottom, limit float64
}

func (b *portBounds) include(p *ovgSearchNode) {
	b.left, b.right = min(b.left, p.x), max(b.right, p.x)
	b.top, b.bottom = min(b.top, p.y), max(b.bottom, p.y)
}

func (b *portBounds) distance(p *ovgSearchNode) float64 {
	dx, dy := max(0, b.left-p.x, p.x-b.right), max(0, b.top-p.y, p.y-b.bottom)
	// Round toward a lower bound, leaving room for accumulated
	// floating-point error across the whole visibility graph.
	return min(b.limit, (dx+dy)*0.999999)
}

type turnScratch struct {
	marks []uint8
	queue []uint16
}

func (g *ovgSearchGraph) turnsTo(target int32, buf *turnScratch, work *routeSearchWorkGuard, price func(uint32) uint8) ([]uint8, error) {
	if len(g.ends) == 0 {
		return nil, nil
	}
	n := &g.nodes[target]
	if err := work.add(uint64(len(g.ends)) + uint64(n.adjEnd-n.adjStart)); err != nil {
		return nil, err
	}
	if cap(buf.marks) < len(g.ends) {
		buf.marks = make([]uint8, len(g.ends))
		buf.queue = make([]uint16, 0, len(g.ends))
	}
	marks := buf.marks[:len(g.ends)]
	clear(marks)
	q := buf.queue[:0]
	for _, edge := range g.adjEdges[n.adjStart:n.adjEnd] {
		idx := edge.toIdxFlags & ovgAdjIdxMask
		mark := uint8(turnHorizon) - price(idx)
		for _, id := range g.nodes[idx].run {
			if id == 0 {
				return nil, nil
			}
			if mark > marks[id] {
				if marks[id] == 0 {
					q = append(q, id)
				}
				marks[id] = mark
			}
		}
	}
	// A cheaper port may reach a run after an expensive one.
	// Propagate each strict improvement. Marks are bounded integers.
	for head := 0; head < len(q); head++ {
		id := q[head]
		if marks[id] <= turnUnit {
			continue
		}
		next := marks[id] - turnUnit
		neighbors := g.turns[g.ends[id-1]:g.ends[id]]
		if err := work.add(uint64(len(neighbors))); err != nil {
			return nil, err
		}
		for _, adj := range neighbors {
			if next > marks[adj] {
				marks[adj] = next
				q = append(q, adj)
			}
		}
	}
	if cap(q) <= 4*len(g.ends) {
		buf.queue = q[:0]
	}
	return marks, nil
}

func turnPriority(distance, cost float64, marks []uint8, node *ovgSearchNode, horizontal, fromSource bool) float64 {
	v, h := marks[node.run[verticalRun]], marks[node.run[horizontalRun]]
	// The first span out of a source port can use either axis for free.
	if fromSource {
		v = max(v, h)
	} else if horizontal {
		v = h
	}
	return distance + float64(turnHorizon-v)*(cost/turnUnit)
}

// After A* reaches the target, the remaining queue bounds the cost of
// every unexpanded arrival. Traceback can consult either incoming axis,
// even one that was not used to reach the target. Keep the frontier so
// it can check the decision at each intersection before using that path.
type turnFrontier struct {
	nodes                []ovgSearchNode
	marks                []uint8
	positions            []int32
	goal, minimum, floor float64
	bounds               portBounds
}

func (f *turnFrontier) settled(id int32) bool {
	return id >= 0 && f.positions[id] < 1
}

// The forward search can discount a turn at the next point. Traceback
// prices it at the intersection itself. An unexplored straight arrival
// can therefore beat a discounted bend without improving the total cost
// of reaching the target. Retry in distance order if it could do so.
func (f *turnFrontier) uncertain(at, toward *OVGNode, state *searchNodeState, horizontal, fromSource bool, turn float64) bool {
	cost, chosen, other := state.verticalDistance, state.verticalEntry, state.horizontalEntry
	if horizontal {
		cost, chosen, other = state.horizontalDistance, state.horizontalEntry, state.verticalEntry
	}
	// A delayed target can settle extra states. Distance order would
	// stop at the target, so never rely on one of those extra arrivals.
	if cost >= f.goal || !f.settled(chosen) {
		return true
	}
	if f.settled(other) {
		return false
	}

	// Bound how expensive the other arrival can be and still win. A
	// direct arrival from the source is already known, so any new arrival
	// must pay at least floor if it turns. Allow for traceback's tolerance.
	verticalExit := toward.Point.X == at.Point.X
	horizontalExit := toward.Point.Y == at.Point.Y
	// Traceback switches to a more expensive straight arrival to
	// avoid a turn only if its cost is below basicallyInfinity. At or
	// above that threshold, the raw costs alone decide the comparison.
	if cost < basicallyInfinity {
		if horizontal && verticalExit || !horizontal && horizontalExit {
			if !fromSource {
				cost = min(cost+turn, basicallyInfinity)
			}
		} else if horizontal && horizontalExit || !horizontal && verticalExit {
			cost -= f.floor
		}
	}
	n := &f.nodes[at.Index]
	priority := turnPriority(cost, f.floor, f.marks, n, !horizontal, false) + f.bounds.distance(n)
	if f.bounds.barriers != nil {
		priority = f.bounds.refine(priority, cost, n, int32(at.Index), !horizontal, false, f.floor)
	}
	return priority+geo.PRECISION >= f.minimum
}
