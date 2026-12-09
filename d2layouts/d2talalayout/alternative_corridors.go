package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

type boxWall struct {
	edge, box layoutgraph.EntityID
	side      int // left, top, right, bottom
}

type parallelRun struct {
	boxWall
	track, wall float64
}

// A line briefly passing a corner need not read as a parallel route. Measure
// only segments running along the wall for at least two routing clearances.
func closeParallelRuns(ctx context.Context, g *layoutgraph.Graph) ([]parallelRun, bool) {
	const room = layoutgraph.MinRouteNodeClearance
	var runs []parallelRun
	points := 0
	for _, e := range g.Edges {
		// Use the same point budget as finishSpacing. The caller also limits
		// alternative placements to 100 nodes.
		points += len(e.Points)
		if points > 1000 || ctx.Err() != nil {
			return nil, false
		}

		if e.IsInvisible || e.IsCurve {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			a, b := e.Points[i-1], e.Points[i]
			axis := 0
			if a.Y == b.Y {
				axis = 1
			} else if a.X != b.X {
				continue
			}
			track, start := runPoint(a, axis)
			_, end := runPoint(b, axis)
			if math.Abs(end-start) < 2*room {
				continue
			}
			for _, n := range g.Nodes {
				if n == e.From || n == e.To || n.IsInvisible || !n.Shape.IsRectangular() {
					continue
				}
				box := finishBox(n.TopLeft, n.Width, n.Height)
				if min(max(start, end), box[3-axis])-max(min(start, end), box[1-axis]) < 2*room {
					continue
				}
				for _, side := range [2]int{axis, axis + 2} {
					wall := box[side]
					if math.Abs(track-wall) < room {
						runs = append(runs, parallelRun{boxWall{e.ID, n.ID, side}, track, wall})
					}
				}
			}
		}
	}
	return runs, true
}

// Open an empty strip between a crowded wall and a parallel track. Only a
// private candidate is changed. A monotone shift carries every port, bend and
// box on the far side together. If a cut would divide a box, keep the winner.
func protectAlternativeCorridors(ctx context.Context, input seedInput, original, winner, candidate seedResult) (seedResult, error) {
	runs, ok := closeParallelRuns(ctx, candidate.graph)
	if !ok {
		return winner, ctx.Err()
	}
	if len(runs) == 0 {
		return candidate, nil
	}
	prev, ok := closeParallelRuns(ctx, original.graph)
	if !ok {
		return winner, ctx.Err()
	}
	before := map[boxWall]float64{}
	for _, p := range prev {
		k := p.boxWall
		gap := math.Abs(p.track - p.wall)
		if d, ok := before[k]; !ok || gap < d {
			before[k] = gap
		}
	}
	var cuts [2]map[float64]float64
	for _, p := range runs {
		target, ok := before[p.boxWall]
		if !ok {
			target = layoutgraph.MinRouteNodeClearance
		}
		gap := math.Abs(p.track - p.wall)
		if gap+1 >= target {
			continue
		}
		if gap == 0 {
			return winner, nil
		}
		axis := p.side % 2
		if cuts[axis] == nil {
			cuts[axis] = make(map[float64]float64)
		}
		at := (p.track + p.wall) / 2
		cuts[axis][at] = max(cuts[axis][at], math.Ceil(target-gap))
	}
	if len(cuts[0])+len(cuts[1]) == 0 {
		return candidate, nil
	}
	g := candidate.graph
	if g.HasFixedNode() {
		return winner, nil
	}
	for _, n := range g.Nodes {
		lo, hi := n.BoundingBox(nil)
		for axis, strips := range cuts {
			start, _ := runPoint(lo, axis)
			end, _ := runPoint(hi, axis)
			for at := range strips {
				if start <= at && at <= end {
					return winner, nil
				}
			}
		}
	}
	for _, e := range g.Edges {
		for i := 1; i < len(e.Points); i++ {
			p, q := e.Points[i-1], e.Points[i]
			if p.X != q.X && p.Y != q.Y {
				return winner, nil
			}
		}
	}
	shift := func(p *geo.Point) *geo.Point {
		q := *p
		for at, delta := range cuts[0] {
			if p.X > at {
				q.X += delta
			}
		}
		for at, delta := range cuts[1] {
			if p.Y > at {
				q.Y += delta
			}
		}
		return &q
	}
	obstacles, labels := bandGeometry(g)
	for _, n := range g.Nodes {
		n.TopLeft = shift(n.TopLeft)
	}
	for _, e := range g.Edges {
		points := make([]*geo.Point, len(e.Points))
		for i, p := range e.Points {
			points[i] = shift(p)
		}
		e.Points = points
	}
	if !bandClear(g, obstacles, labels) {
		return winner, nil
	}
	result, err := evaluateSeedResult(ctx, input, g)
	result.seed = candidate.seed
	return result, err
}
