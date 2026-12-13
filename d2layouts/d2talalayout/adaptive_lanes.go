package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

const linkedNodeGap = 72

// A bound a -> b with cost c means shift[a] - shift[b] <= c.
// The two outside tracks anchor the drawing. Shortest paths from the
// leading track give the leftmost feasible placement (negated distances).
// Reversing the arcs gives the rightmost placement. Both have minimum
// width, so their midpoint packs the drawing without biasing loose tracks
// to one side. Integer costs let us round consistently without losing room.
type laneBound struct {
	to   int
	cost float64
}

func laneDistances(arcs [][]laneBound, start int) []float64 {
	d := make([]float64, len(arcs))
	done := make([]bool, len(arcs))
	for i := range d {
		d[i] = math.Inf(1)
	}
	d[start] = 0
	for range d {
		v := -1
		for i, x := range d {
			if !done[i] && (v < 0 || x < d[v]) {
				v = i
			}
		}
		done[v] = true
		for _, b := range arcs[v] {
			d[b.to] = min(d[b.to], d[v]+b.cost)
		}
	}
	return d
}

// Unlike a cut through the entire drawing, lanes separated on the other
// axis can compact independently. Coincident tracks stay aligned, and
// both endpoints of a segment can constrain neighboring obstacles.
func compactLaneAxis(ctx context.Context, g *layoutgraph.Graph, axis int, ranked map[layoutgraph.EntityID]bool) error {
	type span struct {
		rect   finishRect
		lo, hi int
		node   *layoutgraph.Node
	}
	var ss []span
	var coords []*float64
	var forward, reverse [][]laneBound
	variable := func(p *float64) int {
		coords = append(coords, p)
		forward = append(forward, nil)
		reverse = append(reverse, nil)
		return len(coords) - 1
	}
	first, last := variable(nil), variable(nil)
	bound := func(a, b int, room float64) {
		if a == b {
			return
		}
		c := max(0, math.Floor(room))
		forward[a] = append(forward[a], laneBound{b, c})
		reverse[b] = append(reverse[b], laneBound{a, c})
	}
	join := func(a, b int) { bound(a, b, 0); bound(b, a, 0) }
	marks := map[float64]int{}
	mark := func(v int, x float64) {
		if u, ok := marks[x]; ok {
			join(u, v)
		} else {
			marks[x] = v
		}
	}
	nodes := map[*layoutgraph.Node]int{}
	for i, n := range g.Nodes {
		p := &n.TopLeft.X
		size := n.Width
		if axis == 1 {
			p = &n.TopLeft.Y
			size = n.Height
		}
		v := variable(p)
		nodes[n] = v
		mark(v, *p)
		mark(v, *p+size/2)
		mark(v, *p+size)
		// Odd and even box dimensions put visually aligned centers up to
		// a pixel apart after rounding. Keep the row or column together.
		for _, m := range g.Nodes[:i] {
			if math.Abs(groupCenter(n, axis)-groupCenter(m, axis)) <= 1 {
				join(nodes[m], v)
			}
		}
		a, b := n.BoundingBox(nil)
		ss = append(ss, span{finishRect{a.X, a.Y, b.X, b.Y}, v, v, n})
	}
	for _, n := range g.Nodes {
		if n.Container != nil {
			join(nodes[n], nodes[n.Container])
		}
	}
	// Shapes far apart across the flow get no bound from each other below, so
	// this pass could slide a target beside or behind its source.
	for _, p := range forwardRankedPairs(g, axis, ranked) {
		bound(nodes[p.first], nodes[p.second], p.gap(axis))
	}
	var turns [][3]int
	connected := map[[2]int]bool{}
	for _, e := range g.Edges {
		u, v := nodes[e.From], nodes[e.To]
		connected[[2]int{min(u, v), max(u, v)}] = true
		rigid := u == v || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil
		start := len(coords)
		for i, p := range e.Points {
			t := &p.X
			if axis == 1 {
				t = &p.Y
			}
			k := variable(t)
			mark(k, *t)
			if i == 0 || rigid {
				join(u, k)
			}
			if i == len(e.Points)-1 {
				join(v, k)
			}
			if i == 0 {
				continue
			}
			q := e.Points[i-1]
			r := finishRect{min(q.X, p.X), min(q.Y, p.Y), max(q.X, p.X), max(q.Y, p.Y)}
			a, b := k-1, k
			if *coords[a] > *coords[b] {
				a, b = b, a
			}
			ss = append(ss, span{r, a, b, nil})
			length := r[axis+2] - r[axis]
			if length > 0 {
				need := finishMinSegment(e, i) + 5
				if i == 1 || i == len(e.Points)-1 {
					need = max(39, need)
				}
				bound(a, b, length-need)
				bound(b, a, 0) // No leg may grow to pay for a shorter one.
			} else if i > 1 && i < len(e.Points)-1 {
				turns = append(turns, [3]int{start + i - 2, k, k + 1})
			}
		}
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range ss {
		lo = min(lo, s.rect[axis])
		hi = max(hi, s.rect[axis+2])
	}
	for i, s := range ss {
		if err := ctx.Err(); err != nil {
			return err
		}
		a := s.rect
		bound(first, s.lo, a[axis]-lo)
		bound(s.hi, last, hi-a[axis+2])
		for _, t := range ss[:i] {
			b := t.rect
			gap := max(a[1-axis]-b[3-axis], b[1-axis]-a[3-axis])
			margin := 34.
			if s.node != nil && t.node != nil {
				margin = 52
				if connected[[2]int{t.lo, s.lo}] {
					margin = linkedNodeGap
				}
			} else if s.node == nil && t.node == nil {
				margin = 24
			}
			if gap >= margin {
				continue
			}
			if a[axis] >= b[axis+2] {
				bound(t.hi, s.lo, a[axis]-b[axis+2]-margin)
			} else if b[axis] >= a[axis+2] {
				bound(s.hi, t.lo, b[axis]-a[axis+2]-margin)
			} else if s.node == nil && t.node == nil {
				// A crossing should not drift into a rounded bend.
				bound(s.lo, t.hi, b[axis+2]-a[axis]-15)
				bound(t.lo, s.hi, a[axis+2]-b[axis]-15)
			}
		}
	}
	left, right := laneDistances(forward, first), laneDistances(reverse, last)
	shift := make([]float64, len(coords))
	for i := range shift {
		shift[i] = math.Floor((right[i] - left[i]) / 2)
	}
	for _, t := range turns {
		a, b, c := t[0], t[1], t[2]
		if math.Abs(*coords[a]+*coords[c]-2*(*coords[b])) < 3 && math.Abs(shift[a]+shift[c]-2*shift[b]) > 1 {
			return nil
		}
	}
	for i, p := range coords {
		if p != nil {
			*p += shift[i]
		}
	}
	return nil
}

func compactLocalLanes(ctx context.Context, g *layoutgraph.Graph, ranked map[layoutgraph.EntityID]bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// A box containing many leaves still moves as a block. Allow more
	// nodes on compound drawings while retaining the total point budget.
	maxNodes := 110
	if len(g.Containers) > 1 {
		maxNodes = 200
	}
	if len(g.Nodes) < 3 || len(g.Edges) == 0 || len(g.Nodes) > maxNodes || len(g.Edges) > 130 {
		return false, nil
	}
	var points []*geo.Point
	for _, n := range g.Nodes {
		points = append(points, n.TopLeft)
	}
	for _, e := range g.Edges {
		points = append(points, e.Points...)
	}
	// A dense drawing can produce two bounds per pair in each direction.
	// Count actual points as well as nodes to bound adjacency storage.
	if len(points) > 450 {
		return false, nil
	}
	old := make([]geo.Point, len(points))
	for i, p := range points {
		old[i] = *p
	}
	before, k := frameGeometry(g)
	area := g.Area()
	for axis := range 2 {
		if err := compactLaneAxis(ctx, g, axis, ranked); err != nil {
			return false, err
		}
	}
	if g.Area() <= .94*area && frameClear(g, before, k) {
		return true, nil
	}
	for i, p := range points {
		*p = old[i]
	}
	return false, nil
}
