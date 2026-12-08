package d2talalayout

import (
	"context"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
)

// searchRouteLanes tries the free intervals beyond the current lane. This can
// remove crossings that a local centering pass cannot escape, or fold back an
// unnecessarily long return. All three segments at a pair of bends must clear
// the final drawing. The caller discards the private copy on cancellation.
func searchRouteLanes(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Keep the number of segment/obstacle tests bounded even if every path
	// crosses every other path. Charge each candidate before testing it.
	budget := 2_000_000
	var fixed []laneObstacle
	for _, r := range finishObstacles(g) {
		fixed = append(fixed, laneObstacle{r, 16, false})
	}
	for _, n := range g.Nodes {
		b := finishBox(n.TopLeft, n.Width, n.Height)
		if !n.IsContainer() {
			fixed = append(fixed, laneObstacle{b, 32, false})
			continue
		}
		for side := 0; side < 4; side++ {
			wall := b
			wall[(side+2)%4] = wall[side]
			fixed = append(fixed, laneObstacle{wall, 34, true})
		}
	}
	// The anchor of a large marker on a stationary wire can be well
	// outside its shaft. Reserve the larger glyphs around each terminal.
	for _, e := range g.Edges {
		for _, i := range []int{0, len(e.Points) - 1} {
			size, _ := finishMarkers(e, max(1, i))
			if size <= 15 {
				continue
			}
			p := e.Points[i]
			fixed = append(fixed, laneObstacle{finishRect{p.X - size, p.Y - size, p.X + size, p.Y + size}, 8, false})
		}
	}
	changed := false
	for axis := 0; axis < 2; axis++ {
		// Rebuild on the second axis because the first sweep changes run lengths.
		var runs []routeRun
		for _, e := range g.Edges {
			for i, b := range e.Points[1:] {
				x, y := runPoint(e.Points[i], axis)
				u, v := runPoint(b, axis)
				if x == u && y != v {
					runs = append(runs, routeRun{runPart{e, i}, axis, x, min(y, v), max(y, v)})
				}
			}
		}
		sort.SliceStable(runs, func(i, j int) bool {
			if runs[i].at != runs[j].at {
				return runs[i].at < runs[j].at
			}
			return runs[i].start < runs[j].start
		})
		for len(runs) > 0 && budget > 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			// Include terminal and labeled runs: they pin the whole shared trunk.
			n, end := 1, runs[0].end
			for n < len(runs) && runs[n].at == runs[0].at && runs[n].start <= end {
				end = max(end, runs[n].end)
				n++
			}
			if searchLaneGroup(g, fixed, runs[:n], end, &budget) {
				changed = true
			}
			runs = runs[n:]
		}
	}
	return changed, ctx.Err()
}

type laneObstacle struct {
	rect   finishRect
	margin float64
	wall   bool
}

type laneWire struct {
	edge *layoutgraph.Edge
	rect finishRect
}

func laneSegment(e *layoutgraph.Edge, i int) finishRect {
	a, b := e.Points[i], e.Points[i+1]
	return finishRect{min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y)}
}

func searchLaneGroup(g *layoutgraph.Graph, fixed []laneObstacle, group []routeRun, end float64, budget *int) bool {
	ax, x, start := group[0].axis, group[0].at, group[0].start
	lo, hi := math.Inf(-1), math.Inf(1)
	local := make(map[runPart]bool, 3*len(group))
	var left, right []float64
	// Each return contributes ±2 px of wire per pixel moved. A Z contributes
	// zero. Opposing returns in one group pin each other.
	slope := 0
	for _, r := range group {
		e, i := r.edge, r.i
		if i == 0 || i+2 >= len(e.Points) || e.IsInvisible || e.From == e.To || e.KeepExplicit ||
			e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.Style.Animated != nil || e.IsCurve || e.MovingIcon.Footprint != 0 {
			return false
		}
		a, y := runPoint(e.Points[i-1], ax)
		b, z := runPoint(e.Points[i+2], ax)
		_, u := runPoint(e.Points[i], ax)
		_, v := runPoint(e.Points[i+1], ax)
		if a == x || b == x || y != u || z != v {
			return false
		}
		for j, at := range [2]float64{a, b} {
			pad := max(38, finishMinSegment(e, i+2*j))
			// Closely spaced parallel approaches within a moving group
			// can shrink, but must not extend side by side.
			along := []float64{y, z}[j]
			if at < x {
				lo = max(lo, at+pad)
				for _, other := range left {
					if d := math.Abs(other - along); d > 0 && d < 15 {
						hi = min(hi, x)
					}
				}
				left = append(left, along)
			} else {
				hi = min(hi, at-pad)
				for _, other := range right {
					if d := math.Abs(other - along); d > 0 && d < 15 {
						lo = max(lo, x)
					}
				}
				right = append(right, along)
			}
		}
		if max(a, b) < x {
			hi = min(hi, x)
			slope += 2
		}
		if min(a, b) > x {
			lo = max(lo, x)
			slope -= 2
		}
		for k := i - 1; k <= i+1; k++ {
			part := runPart{e, k}
			if local[part] {
				return false
			}
			local[part] = true
		}
	}
	if hi <= lo {
		return false
	}
	// Collect the boundaries of free intervals from the projection of the
	// drawing onto the movement axis. Only the moved segments are omitted.
	stops := []float64{lo - 34, hi + 34}
	back, front := math.Inf(-1), math.Inf(1)
	project := func(b finishRect, solid bool) {
		if b[1-ax] > end+16 || b[3-ax] < start-16 {
			return
		}
		for _, s := range [2]float64{b[ax], b[ax+2]} {
			if s >= lo-34 && s <= hi+34 {
				stops = append(stops, s)
			}
			if solid && b[1-ax] < end && b[3-ax] > start {
				if s < x {
					back = max(back, s)
				} else if s > x {
					front = min(front, s)
				}
			}
		}
	}
	for _, o := range fixed {
		project(o.rect, true)
	}
	var wires []laneWire
	for _, e := range g.Edges {
		for i := range len(e.Points) - 1 {
			if local[runPart{e, i}] {
				continue
			}
			seg := laneSegment(e, i)
			wires = append(wires, laneWire{e, seg})
			project(seg, false)
		}
	}
	// Do not pull an already centered return closer to one wall to save wire.
	centered := math.Abs((front-x)-(x-back)) <= 12
	cost := max(1, 3*len(group)*(len(fixed)+len(wires)))
	// A Z-shaped run cannot save length. Avoid a lane search when
	// none of its segments crosses a stationary wire.
	if centered || max((x-lo)*float64(slope), (x-hi)*float64(slope)) < 48 {
		*budget -= cost
		if *budget <= 0 || !laneHasCrossing(group, wires) {
			return false
		}
	}
	xsort.Ordered(stops)
	stops = slices.Compact(stops)
	best, removed, gain := x, 0, 0.
	try := func(at float64) {
		if at < lo || at > hi || math.Abs(at-x) < 12 || *budget < cost {
			return
		}
		*budget -= cost
		cut, clear := laneClearance(group, fixed, wires, at)
		saved := (x - at) * float64(slope)
		if cut < 0 || cut == 0 && (centered || saved < 48) {
			return
		}
		// Prefer more clearance when two lanes save comparable lengths.
		score := saved + 2*clear
		if cut > removed || cut == removed && score > gain {
			best, removed, gain = at, cut, score
		}
	}
	try(lo)
	try(hi)
	for i, b := range stops[1:] {
		if b-stops[i] >= 40 {
			try((stops[i] + b) / 2)
		}
	}
	if best == x {
		return false
	}
	for _, r := range group {
		for i := r.i; i <= r.i+1; i++ {
			p := r.edge.Points[i].Copy()
			if ax == 0 {
				p.X = best
			} else {
				p.Y = best
			}
			r.edge.Points[i] = p
		}
	}
	return true
}

func laneHasCrossing(group []routeRun, wires []laneWire) bool {
	for _, r := range group {
		for i := r.i - 1; i <= r.i+1; i++ {
			a := laneSegment(r.edge, i)
			for _, w := range wires {
				if a.gap(w.rect) < 0 {
					return true
				}
			}
		}
	}
	return false
}

// For perpendicular segments, a negative gap is a proper crossing and its
// magnitude is the distance to the nearest end. Preserve the wall crossings
// and compare crossings per pair of edges. A crossing can slide around a bend
// when the same wires still cross well away from their ends.
func laneClearance(group []routeRun, fixed []laneObstacle, wires []laneWire, at float64) (int, float64) {
	cut, clear := 0, 42.
	for _, r := range group {
		removed := make(map[*layoutgraph.Edge]int)
		for i := r.i - 1; i <= r.i+1; i++ {
			a := laneSegment(r.edge, i)
			b := a
			if b[r.axis] == r.at {
				b[r.axis] = at
			}
			if b[r.axis+2] == r.at {
				b[r.axis+2] = at
			}
			for _, o := range fixed {
				d := b.gap(o.rect)
				if o.wall && d < 0 {
					if a.gap(o.rect) >= 0 || -d < min(25, -a.gap(o.rect)) {
						return -1, 0
					}
					continue
				}
				if (o.wall && a.gap(o.rect) < 0) || d < min(o.margin, a.gap(o.rect)) {
					return -1, 0
				}
				if i == r.i {
					clear = min(clear, d)
				}
			}
			for _, wire := range wires {
				w := wire.rect
				before, after := a.gap(w), b.gap(w)
				if before < 0 {
					if after >= 15 {
						removed[wire.edge]++
						continue
					}
					if after > max(before, -15) {
						return -1, 0
					}
					continue
				}
				if after <= -15 && before >= 15 && wire.edge != r.edge {
					removed[wire.edge]--
					continue
				}
				// A long parallel run needs more room than a passing corner.
				// Use the same lane spacing as local compaction.
				if after < min(24, before) {
					along := 0
					if b[0] == b[2] {
						along = 1
					}
					if w[1-along] == w[3-along] && min(b[along+2], w[along+2])-max(b[along], w[along]) > 48 {
						return -1, 0
					}
				}
				if after < min(15, before) {
					return -1, 0
				}
				if after < 15 {
					// An approach may be shared with a stationary branch. Do not
					// extend that coincidence or any close parallel section.
					m := 1 - r.axis
					if b[m] == b[m+2] && w[m] == w[m+2] {
						overlap := func(s finishRect) float64 { return max(0, min(s[r.axis+2], w[r.axis+2])-max(s[r.axis], w[r.axis])) }
						if overlap(b) > overlap(a) {
							return -1, 0
						}
					}
				}
				if i == r.i {
					clear = min(clear, after)
				}
			}
		}
		for _, n := range removed {
			if n < 0 {
				return -1, 0
			}
			cut += n
		}
	}
	return cut, clear
}
