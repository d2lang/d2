package d2ports

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/lib/geo"
)

const (
	shapeGap = 12
	wireGap  = 12
	bendCost = 36
)

// straightRoute avoids building a visibility grid when both endpoints
// face one another across clear space. An inset can exclude the exact
// contacts with a pair of host wires from the crossing test.
func straightRoute(start, end *geo.Point, from, to int, inset float64, obstacles, sockets []*geo.Box, existing [][]*geo.Point) []*geo.Point {
	if from != to {
		return nil
	}
	a, b, u, v := start.X, end.X, start.Y, end.Y
	if from >= 2 {
		a, b, u, v = u, v, a, b
	}
	if from%2 == 1 {
		a, b = b, a
	}
	if a+inset >= b-inset || u != v {
		return nil
	}
	if !clearTrack(a+inset, b-inset, u, from >= 2, obstacles, sockets, existing) {
		return nil
	}
	return []*geo.Point{start, end}
}

// Use the same clearance and crossing costs as a grid edge.
func clearTrack(a, b, at float64, vertical bool, boxes, sockets []*geo.Box, existing [][]*geo.Point) bool {
	var penalty [2]float64
	tracks := []float64{at}
	routeCosts(penalty[:], []float64{min(a, b), max(a, b)}, tracks, vertical, boxes, sockets, existing, nil, tracks)
	return penalty[0] == 0
}

// route keeps the two attachment points fixed. The sides face out from the
// endpoints, so the last segment travels opposite to endSide.
func route(start, end *geo.Point, startSide, endSide string, obstacles, sockets []*geo.Box, existing [][]*geo.Point) []*geo.Point {
	return routeWithMarkers(start, end, startSide, endSide, obstacles, sockets, existing, nil, nil, [2]float64{})
}

// Nil gaps keep the usual distance from every existing connection. Of several
// equal routes, take the one that turns closest to the middle or to turn.
func routeWithMarkers(start, end *geo.Point, startSide, endSide string, obstacles, sockets []*geo.Box, existing [][]*geo.Point, gaps []float64, turn *geo.Point, runs [2]float64) []*geo.Point {
	from, to := routeDirection(startSide), routeDirection(endSide)^1
	if direct := straightRoute(start, end, from, to, 0, obstacles, sockets, existing); direct != nil {
		return direct
	}
	path, cost := searchRoute(start, end, from, to, obstacles, sockets, existing, gaps, turn, runs, 4)
	if cost >= 1e7 {
		// No way, or only through a box. Try the lanes right beside the ends.
		if tight, c := searchRoute(start, end, from, to, obstacles, sockets, existing, gaps, turn, runs, 0); path == nil || c < 1e7 {
			path = tight
		}
	}
	if path != nil {
		return path
	}
	// Degenerate coordinates can leave no grid segment in the required
	// direction. Prefer an orthogonal fallback to a missing connection.
	if start.X != end.X && start.Y != end.Y {
		return []*geo.Point{start, geo.NewPoint(start.X, end.Y), end}
	}
	return []*geo.Point{start, end}
}

// searchRoute leaves out lanes that are less than beside away from an end.
// Without a route it returns nil and an infinite cost.
func searchRoute(start, end *geo.Point, from, to int, obstacles, sockets []*geo.Box, existing [][]*geo.Point, gaps []float64, turn *geo.Point, runs [2]float64, beside float64) ([]*geo.Point, float64) {
	head, tail := runs[0], runs[1]
	// A rectilinear visibility grid. Include the center line for balanced
	// doglegs, tracks clear of each obstacle and a lane beside each wire.
	xs, ys := make([]float64, 0, len(obstacles)*2), make([]float64, 0, len(obstacles)*2)
	for _, b := range obstacles {
		xs = append(xs, b.TopLeft.X-shapeGap, b.TopLeft.X+b.Width+shapeGap)
		ys = append(ys, b.TopLeft.Y-shapeGap, b.TopLeft.Y+b.Height+shapeGap)
	}
	for k, line := range existing {
		gap := float64(wireGap)
		if gaps != nil {
			gap = gaps[k]
		}
		for i := 1; i < len(line); i++ {
			a, b := line[i-1], line[i]
			if a.X == b.X {
				xs = append(xs, a.X-gap, a.X+gap)
			}
			if a.Y == b.Y {
				ys = append(ys, a.Y-gap, a.Y+gap)
			}
		}
	}
	source := routeLead(start, from, obstacles, head)
	target := routeLead(end, to^1, obstacles, tail)
	if turn == nil {
		turn = geo.NewPoint((start.X+end.X)/2, (start.Y+end.Y)/2)
	}
	xs = routeTracks(xs, start.X, end.X, source.X, target.X, turn.X, beside)
	ys = routeTracks(ys, start.Y, end.Y, source.Y, target.Y, turn.Y, beside)
	w, h := len(xs), len(ys)
	index := func(p *geo.Point) int { return sort.SearchFloat64s(ys, p.Y)*w + sort.SearchFloat64s(xs, p.X) }
	point := func(i int) geo.Point { return geo.Point{X: xs[i%w], Y: ys[i/w]} }
	origin, goal := index(start), index(end)
	deltas := [...]int{1, -1, w, -w}

	// A* distinguishes arrival directions because each turn has a cost.
	// Only price a grid segment once, in either direction.
	dist := make([]float64, 4*w*h+1)
	prev := make([]int, len(dist))
	prices := make([]float64, 2*w*h)
	routeCosts(prices[:w*h], xs, ys, false, obstacles, sockets, existing, gaps, []float64{start.Y, end.Y})
	routeCosts(prices[w*h:], ys, xs, true, obstacles, sockets, existing, gaps, []float64{start.X, end.X})
	first := len(dist) - 1
	q := routeQueue{{state: first}}
	for len(q) > 0 {
		item := q.pop()
		if dist[item.state] != item.cost {
			continue
		}
		cur, dir := item.state/4, item.state%4
		if item.state == first {
			cur, dir = origin, from
		}
		if cur == goal && item.state != first {
			path := []*geo.Point{end}
			for s := item.state; prev[s] != first; s = prev[s] {
				if s%4 != prev[s]%4 {
					p := point(prev[s] / 4)
					path = append(path, &p)
				}
			}
			path = append(path, start)
			slices.Reverse(path)
			return path, item.cost
		}
		a := point(cur)
		for d, step := range deltas {
			if d == dir^1 || (item.state == first && d != from) {
				continue
			}
			next := cur + step
			if next < 0 || next >= w*h || (d < 2 && cur/w != next/w) || (next == goal && d != to) || (next == origin && origin != goal) {
				continue
			}
			b := point(next)
			k := min(cur, next)
			if d >= 2 {
				k = w*h + (k%w)*h + k/w
			}
			cost := item.cost + math.Abs(b.X-a.X) + math.Abs(b.Y-a.Y) + prices[k]
			if d != dir {
				cost += bendCost
				if head > 0 && dir == from && (dir < 2 && a.Y == start.Y || dir >= 2 && a.X == start.X) {
					cost += 1e5 * max(0, head-math.Abs(a.X-start.X)-math.Abs(a.Y-start.Y))
				}
				if tail > 0 && d == to && (d < 2 && a.Y == end.Y || d >= 2 && a.X == end.X) {
					cost += 1e5 * max(0, tail-math.Abs(a.X-end.X)-math.Abs(a.Y-end.Y))
				}
				// Leave room at the two ports for markers and arrowheads.
				for _, p := range [2]*geo.Point{start, end} {
					cost += max(0, 16-math.Abs(a.X-p.X)-math.Abs(a.Y-p.Y)) * 6
				}
				cost += 0.001 * (math.Abs(a.X-turn.X) + math.Abs(a.Y-turn.Y))
			}
			state := 4*next + d
			if dist[state] != 0 && dist[state] <= cost {
				continue
			}
			dist[state], prev[state] = cost, item.state
			q.push(routeItem{state, cost, cost + math.Abs(b.X-end.X) + math.Abs(b.Y-end.Y)})
		}
	}
	return nil, math.Inf(1)
}

// The low bit selects the direction on the axis, so d^1 reverses it.
// These indices match the order of deltas in route.
func routeDirection(side string) int {
	switch side {
	case "right":
		return 0
	case "left":
		return 1
	case "bottom":
		return 2
	default:
		return 3
	}
}

// Include a track midway through a tight exit where the usual obstacle
// padding would leave no usable turn before the next shape.
func routeLead(p *geo.Point, dir int, boxes []*geo.Box, run float64) geo.Point {
	lead := max(20, run)
	for _, box := range boxes {
		x, y := box.TopLeft.X, box.TopLeft.Y
		q := math.Inf(1)
		if dir < 2 && y <= p.Y && p.Y <= y+box.Height {
			q = x - p.X
			if dir == 1 {
				q = p.X - (x + box.Width)
			}
		} else if dir >= 2 && x <= p.X && p.X <= x+box.Width {
			q = y - p.Y
			if dir == 3 {
				q = p.Y - (y + box.Height)
			}
		}
		if q > 0 {
			lead = min(lead, q/2)
		}
	}
	off := [4]geo.Point{{X: lead}, {X: -lead}, {Y: lead}, {Y: -lead}}[dir]
	return geo.Point{X: p.X + off.X, Y: p.Y + off.Y}
}

func routeTracks(tracks []float64, a, b, source, target, turn, beside float64) []float64 {
	sort.Float64s(tracks)
	tracks = slices.Compact(tracks)
	// Bound grid size. Prioritize local escape lanes at both ends and
	// sample the remaining span, including its outermost escape lanes.
	const limit = 48
	if len(tracks) > limit {
		keep := make([]float64, 0, limit+11)
		const batch = limit / 3
		for _, v := range []float64{a, b} {
			start := max(0, min(len(tracks)-batch, sort.SearchFloat64s(tracks, v)-batch/2))
			keep = append(keep, tracks[start:start+batch]...)
		}
		for i := range batch {
			keep = append(keep, tracks[i*(len(tracks)-1)/(batch-1)])
		}
		tracks = keep
	}
	tracks = append(tracks, a, b, turn, a-20, a+20, b-20, b+20, source, target)
	if a == b {
		tracks = append(tracks, a-40, a+40)
	}
	// A track right beside an end is no lane of its own. It would only let
	// the path turn back on itself, or bend for a pixel or two. The lead of
	// a tight exit can be that close to its own end, and two ends beside
	// each other can need the lane between them.
	n, apart := 0, math.Abs(a-b)
	for _, v := range tracks {
		if v == a || v == b || v == turn && apart >= 1 && apart < 2*beside || (v == source || math.Abs(v-a) >= beside) && (v == target || math.Abs(v-b) >= beside) {
			tracks[n] = v
			n++
		}
	}
	tracks = tracks[:n]
	sort.Float64s(tracks)
	return slices.Compact(tracks)
}

// Project obstacles and previous connections onto the grid one axis at a
// time. Only enumerate grid segments within each feature's footprint instead
// of scanning the entire board for every step in the search. A straight run
// from one of the ends may pass a feature a little closer than others.
func routeCosts(costs, xs, ys []float64, vertical bool, boxes, sockets []*geo.Box, existing [][]*geo.Point, gaps, ends []float64) {
	project := func(p *geo.Point) (float64, float64) {
		if vertical {
			return p.Y, p.X
		}
		return p.X, p.Y
	}
	// A box collision should dominate all wire costs, but remains traversable
	// as a last resort when a shape physically blocks a required exit.
	charge := func(left, right, top, bottom, margin float64, solid bool) {
		lo := max(0, sort.SearchFloat64s(xs, left)-1)
		for j := sort.SearchFloat64s(ys, top-margin); j < len(ys) && ys[j] < bottom+margin; j++ {
			gap := max(top-ys[j], ys[j]-bottom)
			rate := margin - gap
			// routeTracks leaves no lane this close to an end.
			if rate < margin/3 && slices.Contains(ends, ys[j]) {
				continue
			}
			if !solid {
				// Keep unrelated wires distinct even when a short overlap
				// would cost less than the bends to get around it.
				if gap < 1 {
					rate = 1e4
				} else {
					rate *= 2
				}
			} else if gap <= 0 {
				rate = 1e7
			}
			for i := lo; i+1 < len(xs) && xs[i] < right; i++ {
				overlap := min(xs[i+1], right) - max(xs[i], left)
				if overlap > 1e-7 {
					costs[j*len(xs)+i] += rate * overlap
				}
			}
		}
	}
	for _, box := range boxes {
		x, y := project(box.TopLeft)
		w, h := box.Width, box.Height
		if vertical {
			w, h = h, w
		}
		charge(x, x+w, y, y+h, shapeGap, true)
	}
	// Use the existing grid. Adding two tracks per socket would crowd
	// out the lanes between boxes on large boards. A square projects
	// the same distance along either axis.
	for _, box := range sockets {
		x, y := project(box.TopLeft)
		charge(x, x+box.Width, y, y+box.Height, box.Width, true)
	}
	for k, line := range existing {
		gap := float64(wireGap)
		if gaps != nil {
			gap = gaps[k]
		}
		for i := 1; i < len(line); i++ {
			x1, y1 := project(line[i-1])
			x2, y2 := project(line[i])
			if y1 == y2 {
				charge(min(x1, x2), max(x1, x2), y1, y1, gap, false)
				continue
			}
			// Count each crossing once symmetrically, including crossings on grid tracks.
			for j := sort.SearchFloat64s(ys, min(y1, y2)); j < len(ys) && ys[j] <= max(y1, y2); j++ {
				x := x1 + (x2-x1)*(ys[j]-y1)/(y2-y1)
				k := sort.SearchFloat64s(xs, x)
				if k < len(xs) && xs[k] == x {
					if k > 0 {
						costs[j*len(xs)+k-1] += 44
					}
					if k+1 < len(xs) {
						costs[j*len(xs)+k] += 44
					}
				} else if k > 0 && k < len(xs) {
					costs[j*len(xs)+k-1] += 88
				}
			}
		}
	}
}

type routeItem struct {
	state          int
	cost, estimate float64
}
type routeQueue []routeItem

func (q routeQueue) less(i, j int) bool {
	if q[i].estimate == q[j].estimate {
		return q[i].cost > q[j].cost
	}
	return q[i].estimate < q[j].estimate
}

// A typed heap keeps the many grid visits out of interface allocations.
func (q *routeQueue) push(item routeItem) {
	h := append(*q, item)
	for i := len(h) - 1; i > 0; {
		p := (i - 1) / 2
		if !h.less(i, p) {
			break
		}
		h[p], h[i] = h[i], h[p]
		i = p
	}
	*q = h
}

func (q *routeQueue) pop() routeItem {
	h := *q
	result := h[0]
	h[0] = h[len(h)-1]
	h = h[:len(h)-1]
	for i := 0; 2*i+1 < len(h); {
		child := 2*i + 1
		if child+1 < len(h) && h.less(child+1, child) {
			child++
		}
		if !h.less(child, i) {
			break
		}
		h[i], h[child] = h[child], h[i]
		i = child
	}
	*q = h
	return result
}
