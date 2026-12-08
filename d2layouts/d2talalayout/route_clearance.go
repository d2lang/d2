package d2talalayout

import (
	"cmp"
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

type runPart struct {
	edge *layoutgraph.Edge
	i    int // segment between points i and i+1
}

type routeRun struct {
	runPart
	axis           int // coordinate that can change, 0 for X and 1 for Y
	at, start, end float64
}

func runPoint(p *geo.Point, axis int) (float64, float64) {
	if axis == 0 {
		return p.X, p.Y
	}
	return p.Y, p.X
}

// centerRouteRuns slides the middle of a Z-shaped path within the free
// space between obstacles. One leg grows by exactly what the other loses.
// Overlapping pieces of a shared trunk must travel together.
func centerRouteRuns(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var runs []routeRun
	for _, e := range g.Edges {
		p := e.Points
		for i := 1; i+2 < len(p); i++ {
			a, b := p[i], p[i+1]
			axis := 0
			if a.Y == b.Y {
				axis = 1
			} else if a.X != b.X {
				continue
			}
			x, y := runPoint(a, axis)
			_, z := runPoint(b, axis)
			prev, u := runPoint(p[i-1], axis)
			next, v := runPoint(p[i+2], axis)
			if y == z || u != y || z != v || x <= min(prev, next) || x >= max(prev, next) {
				continue
			}
			runs = append(runs, routeRun{runPart{e, i}, axis, x, min(y, z), max(y, z)})
		}
	}
	if len(runs) == 0 {
		return false, nil
	}
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runs[i], runs[j]
		return cmp.Or(cmp.Compare(a.axis, b.axis), cmp.Compare(a.at, b.at), cmp.Compare(a.start, b.start)) < 0
	})
	obstacles := finishObstacles(g)
	changed := false
	for len(runs) > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		first := runs[0]
		end := first.end
		n := 1
		for n < len(runs) && runs[n].axis == first.axis && runs[n].at == first.at && runs[n].start <= end {
			end = max(end, runs[n].end)
			n++
		}
		if centerRouteGroup(g, obstacles, runs[:n], end) {
			changed = true
		}
		runs = runs[n:]
	}
	return changed, nil
}

// Work in coordinates where the run is vertical and slides along X.
func centerRouteGroup(g *layoutgraph.Graph, obstacles []finishRect, group []routeRun, end float64) bool {
	axis, x, start := group[0].axis, group[0].at, group[0].start
	// lo and hi are the physical walls of the free interval. left and
	// right further restrict the destination without shifting its midpoint.
	lo, hi := math.Inf(-1), math.Inf(1)
	local := make(map[runPart]bool, 3*len(group))
	// Approaches extending from the left grow when we slide right, and vice versa.
	var fromLeft, fromRight []float64
	left, right := lo, hi
	closeTo := func(ys []float64, y float64) bool {
		for _, v := range ys {
			if d := math.Abs(v - y); d > 0 && d < 14 {
				return true
			}
		}
		return false
	}
	for _, r := range group {
		e, i := r.edge, r.i
		if e.From == e.To || e.IsCurve || e.IsInvisible || e.KeepExplicit || e.Label != nil ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.MovingIcon.Footprint != 0 || e.Style.Animated != nil {
			return false
		}
		p := e.Points
		_, y := runPoint(p[i], axis)
		_, z := runPoint(p[i+1], axis)
		// An earlier perpendicular move may have changed the shared span.
		if min(y, z) != r.start || max(y, z) != r.end {
			return false
		}
		a, _ := runPoint(p[i-1], axis)
		b, _ := runPoint(p[i+2], axis)
		before, after := finishMinSegment(e, i), finishMinSegment(e, i+2)
		if a > b {
			a, b = b, a
			y, z = z, y
			before, after = after, before
		}
		lo = max(lo, a)
		hi = min(hi, b)
		left = max(left, a+max(30, before))
		right = min(right, b-max(30, after))
		if closeTo(fromLeft, y) {
			right = min(right, x)
		}
		if closeTo(fromRight, z) {
			left = max(left, x)
		}
		fromLeft = append(fromLeft, y)
		fromRight = append(fromRight, z)
		for j := i - 1; j <= i+1; j++ {
			local[runPart{e, j}] = true
		}
	}
	block := func(a, b float64) {
		switch {
		case b < x:
			lo = max(lo, b)
		case a > x:
			hi = min(hi, a)
		default:
			lo, hi = x, x
		}
	}
	for _, n := range g.Nodes {
		a, b := runPoint(n.TopLeft, axis)
		w, h := n.Width, n.Height
		if axis == 1 {
			w, h = h, w
		}
		if b > end+15 || b+h < start-15 {
			continue
		}
		// A corner beyond the end of the run can constrain a move, but
		// should not pull an otherwise centered line toward the opposite wall.
		// Keep at least the existing clearance up to the search margin.
		if b > end || b+h < start {
			switch {
			case a+w < x:
				left = max(left, min(x, a+w+15))
			case a > x:
				right = min(right, max(x, a-15))
			default:
				return false
			}
			continue
		}
		if n.IsContainer() && a < x && x < a+w && b <= start && end <= b+h {
			block(a, a)
			block(a+w, a+w)
		} else {
			block(a, a+w)
		}
	}
	for _, o := range obstacles {
		if o[1-axis] <= end+12 && o[3-axis] >= start-12 {
			block(o[axis], o[axis+2])
		}
	}
	if hi-lo < 48 {
		return false
	}
	for _, e := range g.Edges {
		for i := 0; i+1 < len(e.Points); i++ {
			if local[runPart{e, i}] {
				continue
			}
			a, y := runPoint(e.Points[i], axis)
			b, z := runPoint(e.Points[i+1], axis)
			if min(y, z) > end+15 || max(y, z) < start-15 {
				continue
			}
			u, v := min(a, b), max(a, b)
			if y == z && u < x && x < v && !e.IsCurve {
				// A crossing or straight stem can stay in place. Never pass its ends.
				block(u, u)
				block(v, v)
				// Exact coincidences already shared an approach before this move.
				// Block growth of any nearby, distinct parallel lines.
				if closeTo(fromLeft, y) {
					right = min(right, x)
				}
				if closeTo(fromRight, y) {
					left = max(left, x)
				}
			} else {
				block(u, v)
			}
		}
	}
	// Avoid churn in narrow or already balanced lanes. Both sides must
	// have at least 24 px after centering and the tighter side must gain 12.
	mid := (lo + hi) / 2
	if hi-lo < 48 || mid < left || mid > right || math.Abs(mid-x) < 12 || max(x-lo, hi-x) < 1.6*min(x-lo, hi-x) {
		return false
	}
	for _, r := range group {
		for j := r.i; j <= r.i+1; j++ {
			p := r.edge.Points[j].Copy()
			if axis == 0 {
				p.X = mid
			} else {
				p.Y = mid
			}
			r.edge.Points[j] = p
		}
	}
	return true
}
