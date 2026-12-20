package placementcost

import (
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
)

// Two words cover the common flat graphs without making scratch space
// proportional to the number of edges. Bit i denotes box i in root order.
type obstacleBits struct{ low, high uint64 }

func (m *obstacleBits) include(b obstacleBits) {
	m.low |= b.low
	m.high |= b.high
}

func (m *obstacleBits) next() int {
	if m.low != 0 {
		i := bits.TrailingZeros64(m.low)
		m.low &= m.low - 1
		return i
	}
	if m.high != 0 {
		i := 64 + bits.TrailingZeros64(m.high)
		m.high &= m.high - 1
		return i
	}
	return -1
}

// For root endpoints the only obstruction set is graph.Containers[nil].
// Descendants can move with an endpoint, or need ancestry checks, so
// keep those sets on the ordinary path.
func flatObstacle(n *layoutgraph.Node) bool {
	return n != nil && n.Container == nil && n.Cluster == nil && n.Sequence == nil
}

func collectObstacles(graph *layoutgraph.Graph, mover *layoutgraph.Node, boxes []sweepObstacle) ([]sweepObstacle, bool) {
	for _, n := range graph.Containers[nil] {
		if n == nil || n == mover || n.Graph != graph {
			continue
		}
		if !flatObstacle(n) {
			return boxes, false
		}
		if n.TopLeft == nil {
			continue
		}
		b := scoringNodeBounds(n)
		if !b.usable {
			return boxes, false
		}
		boxes = append(boxes, sweepObstacle{node: n, bLeft: b.left, bRight: b.right, bTop: b.top, bBottom: b.bottom, finite: true})
	}
	return boxes, len(boxes) > 0
}

// A bin includes all boxes that could intersect it. A query can include
// extra boxes, but cannot exclude a touching one. Both ends are mapped
// with the same monotone function, even outside the indexed range.
const obstacleBins = 32

type obstacleAxis struct {
	origin, scale float64
	starts, ends  [obstacleBins]obstacleBits
}

func (a *obstacleAxis) bin(x float64) int {
	return int(min(float64(obstacleBins-1), max(0.0, (x-a.origin)*a.scale)))
}

func (a *obstacleAxis) insert(lo, hi float64, bit obstacleBits) {
	a.starts[a.bin(lo)].include(bit)
	a.ends[a.bin(hi)].include(bit)
}

func (a *obstacleAxis) finish() {
	for i := 1; i < obstacleBins; i++ {
		a.starts[i].include(a.starts[i-1])
		j := obstacleBins - 1 - i
		a.ends[j].include(a.ends[j+1])
	}
}

type obstacleIndex struct {
	graph *layoutgraph.Graph
	boxes [128]sweepObstacle
	x, y  obstacleAxis
}

var obstacleIndexPool = typedpool.New(func() *obstacleIndex { return new(obstacleIndex) })

func (index *obstacleIndex) release() {
	*index = obstacleIndex{}
	obstacleIndexPool.Put(index)
}

func indexObstacles(graph *layoutgraph.Graph) *obstacleIndex {
	// Small or sparse graphs are faster to scan directly.
	if n := len(graph.Containers[nil]); n < 32 || n > 128 || len(graph.Edges) < 16 {
		return nil
	}
	index := obstacleIndexPool.Get()
	boxes, ok := collectObstacles(graph, nil, index.boxes[:0])
	if !ok {
		index.release()
		return nil
	}
	index.graph = graph
	left, right, top, bottom := boxes[0].bLeft, boxes[0].bRight, boxes[0].bTop, boxes[0].bBottom
	for i := range boxes {
		b := &boxes[i]
		left, right = min(left, b.bLeft), max(right, b.bRight)
		top, bottom = min(top, b.bTop), max(bottom, b.bBottom)
	}
	index.x.origin, index.x.scale = left, (obstacleBins-1)/max(1.0, right-left)
	index.y.origin, index.y.scale = top, (obstacleBins-1)/max(1.0, bottom-top)
	for i := range boxes {
		b := &boxes[i]
		var bit obstacleBits
		if i < 64 {
			bit.low = 1 << i
		} else {
			bit.high = 1 << (i - 64)
		}
		index.x.insert(b.bLeft, b.bRight, bit)
		index.y.insert(b.bTop, b.bBottom, bit)
	}
	index.x.finish()
	index.y.finish()
	return index
}

func (index *obstacleIndex) query(b obstructionBounds) obstacleBits {
	xl, xr := index.x.ends[index.x.bin(b.left)], index.x.starts[index.x.bin(b.right)]
	yt, yb := index.y.ends[index.y.bin(b.top)], index.y.starts[index.y.bin(b.bottom)]
	return obstacleBits{xl.low & xr.low & yt.low & yb.low, xl.high & xr.high & yt.high & yb.high}
}

// A sweep moves one endpoint at a time. Compare the opposite endpoints
// to the stationary boxes once, and the moving center once per position.
// The masks only shortlist boxes. The usual clip test decides every hit.
type sweepProjection struct {
	boxes      []sweepObstacle
	checked    bool
	all, ready uint64
	fixed      [64]pointProjection
	moving     pointProjection
	positioned bool
}

type pointProjection struct {
	left, right, above, below uint64
}

func (s *sweepProjection) reset() {
	clear(s.boxes)
	s.boxes = s.boxes[:0]
	s.checked = false
	s.all, s.ready = 0, 0
}

func (s *sweepProjection) prepare(mover *layoutgraph.Node) {
	s.checked = true
	n := len(mover.Graph.Containers[nil])
	if n < 4 || n > 64 {
		return
	}
	if cap(s.boxes) < n {
		s.boxes = make([]sweepObstacle, 0, n)
	}
	var ok bool
	s.boxes, ok = collectObstacles(mover.Graph, mover, s.boxes[:0])
	if ok {
		s.all = (1 << len(s.boxes)) - 1
	}
}

func (s *sweepProjection) project(x, y float64) (p pointProjection) {
	bit := uint64(1)
	for i := range s.boxes {
		b := &s.boxes[i]
		if x < b.bLeft {
			p.left |= bit
		}
		if x > b.bRight {
			p.right |= bit
		}
		if y < b.bTop {
			p.above |= bit
		}
		if y > b.bBottom {
			p.below |= bit
		}
		bit <<= 1
	}
	return p
}

func (s *sweepProjection) candidates(i int, mover *layoutgraph.Node, x, y, ax, ay float64) ([]sweepObstacle, uint64) {
	if i >= len(s.fixed) || len(mover.Edges) < 3 {
		return nil, 0
	}
	if !s.checked {
		s.prepare(mover)
	}
	if s.all == 0 {
		return nil, 0
	}
	if !s.positioned {
		s.moving = s.project(x, y)
		s.positioned = true
	}
	m := &s.moving
	if s.ready&(1<<i) == 0 {
		s.fixed[i] = s.project(ax, ay)
		s.ready |= 1 << i
	}
	a := &s.fixed[i]
	// A box outside the rectangle spanned by the centers misses both
	// elbows. The other boxes still need to line up with at least one
	// of the two vertical or two horizontal legs.
	overlap := s.all &^ (m.left&a.left | m.right&a.right | m.above&a.above | m.below&a.below)
	return s.boxes, overlap &^ ((m.left | m.right) & (a.left | a.right) & (m.above | m.below) & (a.above | a.below))
}
