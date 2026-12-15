package routing

import (
	"math"
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A slingshot tries many axis-aligned segments against the same stationary
// boxes. A vertical segment can only hit boxes in its X band, and likewise
// for a horizontal segment and its Y band. Bits follow the original scan
// order so an early hit still costs exactly the same number of work units.
type obstacleMask [4]uint64

type obstacleAxis struct {
	start, scale float64
	bands        [64]obstacleMask
}

func (a *obstacleAxis) bin(v float64) int {
	return int(max(0, min(float64(len(a.bands)-1), (v-a.start)*a.scale)))
}

func (a *obstacleAxis) add(i int, lo, hi float64) {
	first, last := a.bin(lo), a.bin(hi)
	bit := uint64(1) << (i & 63)
	a.bands[first][i/64] ^= bit
	if last+1 < len(a.bands) {
		a.bands[last+1][i/64] ^= bit
	}
}

func (a *obstacleAxis) accumulate() {
	for i := 1; i < len(a.bands); i++ {
		for word := range a.bands[i] {
			a.bands[i][word] ^= a.bands[i-1][word]
		}
	}
}

type flightObstacles struct {
	x, y      obstacleAxis
	visible   obstacleMask
	positions map[*layoutgraph.Node]obstacleMask
}

func indexFlightObstacles(nodes layoutgraph.Nodes) *flightObstacles {
	left, top := math.Inf(1), math.Inf(1)
	right, bottom := -left, -top
	for _, n := range nodes {
		if n == nil {
			return nil
		}
		if n.IsInvisible || n.TopLeft == nil {
			continue
		}
		if n.Width < 0 || n.Height < 0 {
			return nil
		}
		left, top = min(left, n.TopLeft.X), min(top, n.TopLeft.Y)
		right, bottom = max(right, n.TopLeft.X+n.Width), max(bottom, n.TopLeft.Y+n.Height)
	}
	o := &flightObstacles{}
	o.x = obstacleAxis{start: left, scale: float64(len(o.x.bands)-1) / (right - left)}
	o.y = obstacleAxis{start: top, scale: float64(len(o.y.bands)-1) / (bottom - top)}
	for _, a := range []*obstacleAxis{&o.x, &o.y} {
		if !(a.scale > 0) || math.IsInf(a.scale, 0) {
			return nil
		}
	}
	o.positions = make(map[*layoutgraph.Node]obstacleMask, len(nodes))
	for i, n := range nodes {
		if n.IsInvisible {
			continue
		}
		bit := uint64(1) << (i & 63)
		o.visible[i/64] |= bit
		m := o.positions[n]
		m[i/64] |= bit
		o.positions[n] = m
		if n.TopLeft != nil {
			o.x.add(i, n.TopLeft.X, n.TopLeft.X+n.Width)
			o.y.add(i, n.TopLeft.Y, n.TopLeft.Y+n.Height)
		}
	}
	o.x.accumulate()
	o.y.accumulate()
	return o
}

type flightScan struct {
	nodes    layoutgraph.Nodes
	edge     *layoutgraph.Edge
	work     *routeSearchWorkGuard
	index    *flightObstacles
	eligible obstacleMask
	pair     []*geo.Point
}

func (r *ovgEdgeRouter) flightScan(e *layoutgraph.Edge) flightScan {
	g := r.ovg
	s := flightScan{nodes: g.NodesInsideBoundingBox, edge: e, work: r.work}
	if !g.immutable || len(s.nodes) < 5 || len(s.nodes) > 64*len(s.eligible) {
		return s
	}
	var skip [16]*layoutgraph.Node
	n, overflow := routeAncestors(e, &skip)
	if overflow {
		return s
	}
	g.obstaclesOnce.Do(func() { g.obstacles = indexFlightObstacles(g.NodesInsideBoundingBox) })
	if g.obstacles == nil {
		return s
	}
	s.index = g.obstacles
	s.eligible = s.index.visible
	for _, node := range skip[:n] {
		for i, v := range s.index.positions[node] {
			s.eligible[i] &^= v
		}
	}
	return s
}

func (s *flightScan) intersects(a, b *geo.Point) (bool, error) {
	var band *obstacleMask
	if s.index != nil && a != nil && b != nil {
		switch {
		case a.X == b.X:
			band = &s.index.x.bands[s.index.x.bin(a.X)]
		case a.Y == b.Y:
			band = &s.index.y.bands[s.index.y.bin(a.Y)]
		}
	}
	if band == nil {
		if s.pair == nil {
			s.pair = make([]*geo.Point, 2)
		}
		s.pair[0], s.pair[1] = a, b
		e := layoutgraph.Edge{From: s.edge.From, To: s.edge.To, Points: s.pair}
		return routeIntersectsNodeGuarded(s.nodes, &e, s.work)
	}
	// Each node costs one step. Visible non-ancestors cost one more,
	// including those ruled out by the band.
	tests := 0
	for word := 0; word*64 < len(s.nodes); word++ {
		eligible := s.eligible[word]
		for hits := band[word] & eligible; hits != 0; hits &= hits - 1 {
			i := word*64 + bits.TrailingZeros64(hits)
			if s.nodes[i].PassesThroughCoords(a.X, a.Y, b.X, b.Y) {
				through := hits ^ (hits - 1)
				tests += bits.OnesCount64(eligible & through)
				if err := s.work.stepN(i + 1 + tests); err != nil {
					return false, err
				}
				return true, nil
			}
		}
		tests += bits.OnesCount64(eligible)
	}
	return false, s.work.stepN(len(s.nodes) + tests)
}
