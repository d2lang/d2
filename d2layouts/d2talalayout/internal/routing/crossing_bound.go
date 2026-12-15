package routing

// For long searches, refine the run bound with the wires that have
// already been laid. Count in half-turns. A bend costs at least two
// units. A crossing costs at least three, since the router charges at
// least 1.5 times the undiscounted turn cost and we use the discounted
// floor. Prohibited sharing can instead charge a fixed price in place
// of the length and crossing, so cap this whole bound at that price.
//
// The first few turns nearest the target are the most useful. Leave
// everything beyond the horizon at the horizon, including unreachable
// states. There is no need to build an exact reverse shortest-path tree.
const (
	barrierHorizon   = 5 * barrierUnit
	barrierUnit      = 2
	crossingUnit     = 3
	barrierThreshold = 1400
	minBarrierNodes  = 2000
)

type barrierPoint struct {
	marks    [2]uint8 // horizon minus cost for each arrival axis
	crossing uint8    // zero for unknown, otherwise 1 + cost
}

type barrierScratch struct {
	points  []barrierPoint
	buckets [barrierHorizon][]uint32 // vertex index, low bit is the arrival axis
}

func (s *barrierScratch) offer(i, axis uint32, cost uint8) bool {
	if cost >= barrierHorizon || s.points[i].marks[axis] >= barrierHorizon-cost {
		return false
	}
	s.points[i].marks[axis] = barrierHorizon - cost
	s.buckets[cost] = append(s.buckets[cost], i<<1|axis)
	return true
}

func (s *barrierScratch) build(g *ovgSearchGraph, target int32, blocked uint64, crossed []uint16, classSlot []int32, price func(uint32) uint8, occupied func(int32) (bool, error), work *routeSearchWorkGuard) error {
	n := &g.nodes[target]
	if err := work.add(uint64(len(g.nodes)) + uint64(n.adjEnd-n.adjStart)); err != nil {
		return err
	}
	if cap(s.points) < len(g.nodes) {
		s.points = make([]barrierPoint, len(g.nodes))
	} else {
		s.points = s.points[:len(g.nodes)]
		clear(s.points)
	}
	for i := range s.buckets {
		s.buckets[i] = s.buckets[i][:0]
	}
	for _, e := range g.adjEdges[n.adjStart:n.adjEnd] {
		i := e.toIdxFlags & ovgAdjIdxMask
		cost := price(i) / (turnUnit / barrierUnit)
		s.offer(i, verticalRun, cost)
		s.offer(i, horizontalRun, cost)
	}
	// Batch the charges for this bounded-degree reverse walk.
	var charge uint64
	for level := range s.buckets {
		// Straight spans can have zero cost and extend this bucket.
		for head := 0; head < len(s.buckets[level]); head++ {
			charge++
			state := s.buckets[level][head]
			i, axis := state>>1, state&1
			cost := uint8(level)
			if s.points[i].marks[axis] > barrierHorizon-cost {
				continue
			}
			v := &g.nodes[i]
			if v.flags&(ovgNodeFlagContainer|ovgNodeFlagPort) == ovgNodeFlagContainer && blocked&(1<<v.containerID) != 0 {
				continue
			}
			charge += uint64(v.adjEnd - v.adjStart)
			if charge >= 512 {
				if err := work.add(charge); err != nil {
					return err
				}
				charge = 0
			}
			mask := uint32(ovgAdjFlagVert)
			if axis == horizontalRun {
				mask = ovgAdjFlagHoriz
			}
			for _, e := range g.adjEdges[v.adjStart:v.adjEnd] {
				if e.toIdxFlags&mask == 0 || e.toIdxFlags&(uint32(ovgNodeFlagCenter)<<ovgAdjFlagShift) != 0 {
					continue
				}
				j := e.toIdxFlags & ovgAdjIdxMask
				prev := &s.points[j]
				if prev.marks[axis] >= barrierHorizon-cost {
					continue
				}
				if prev.crossing == 0 && classSlot[j] != 0 {
					hit, err := occupied(classSlot[j])
					if err != nil {
						return err
					}
					prev.crossing = 1
					if hit {
						prev.crossing += crossingUnit
					}
				}
				// Occupancy is charged at j, the departure point.
				next := cost
				if prev.crossing > 1 {
					next += crossingUnit
				}
				// A span may also cross a wire strictly between its endpoints.
				if next == cost && uint(e.edgeIdx) < uint(len(crossed)) && crossed[e.edgeIdx] != 0 {
					next += crossingUnit
				}
				// Both target axes start at equal cost. Each later offer
				// also reaches the other axis one bend later. If
				// the straight offer cannot improve, neither can the bend.
				if s.offer(j, axis, next) {
					s.offer(j, axis^1, next+barrierUnit)
				}
			}
		}
	}
	if err := work.add(charge); err != nil {
		return err
	}
	return work.check()
}

func (b *portBounds) refine(priority, distance float64, n *ovgSearchNode, i int32, horizontal, source bool, floor float64) float64 {
	v := b.barriers[i].marks[verticalRun]
	if source {
		v = max(v, b.barriers[i].marks[horizontalRun])
	} else if horizontal {
		v = b.barriers[i].marks[horizontalRun]
	}
	return max(priority, distance+min(b.limit, b.distance(n)+float64(barrierHorizon-v)*(floor/barrierUnit)))
}

// Increase queued lower bounds without changing any path cost, hop or
// insertion ID. Bottom-up heap construction is linear. A fresh queue
// would assign different IDs on ties.
func (q *searchPriorityQueue) reprice(states []searchNodeState, g *ovgSearchGraph, source, target int32, b *portBounds, floor float64, work *routeSearchWorkGuard) error {
	n := len(q.items) - 1
	// One scan plus at most n sift levels, with at most two comparisons
	// per level. Reserve in advance so a limit error leaves the heap alone.
	if err := work.add(uint64(n) * 4); err != nil {
		return err
	}
	for i := 1; i <= n; i++ {
		it := &q.items[i]
		code := q.entryNode[it.entryID]
		j, h := int32(code>>1), code&1 != 0
		if j == target {
			continue
		}
		state := &states[j]
		cost, hop := state.verticalDistance, state.verticalHop
		if h {
			cost, hop = state.horizontalDistance, state.horizontalHop
		}
		it.priority = b.refine(it.priority, cost, &g.nodes[j], j, h, hop&hopIndex == source, floor)
	}
	for parent := n / 2; parent >= 1; parent-- {
		x := q.items[parent]
		i := parent
		for j := i * 2; j <= n; j = i * 2 {
			a := q.items[j]
			if j < n {
				b := q.items[j+1]
				if b.priority < a.priority || b.priority == a.priority && b.entryID < a.entryID {
					a = b
					j++
				}
			}
			if x.priority < a.priority || x.priority == a.priority && x.entryID < a.entryID {
				break
			}
			q.items[i] = a
			q.heapIndex[a.entryID] = int32(i)
			i = j
		}
		q.items[i] = x
		q.heapIndex[x.entryID] = int32(i)
	}
	return work.check()
}
