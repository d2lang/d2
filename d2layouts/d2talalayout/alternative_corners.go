package d2talalayout

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Short faces still have a central opening for multiple ports. Once the
// desired inset is reached, more distance from the corner is immaterial.
func cornerInset(span float64) float64 {
	return min(pathInset, span/3)
}

func cornerShortfall(n *layoutgraph.Node, p *geo.Point) float64 {
	if !n.Shape.IsRectangular() {
		return 0
	}
	x, y := p.X-n.TopLeft.X, p.Y-n.TopLeft.Y
	if min(math.Abs(y), math.Abs(y-n.Height)) < .01 {
		return max(0, cornerInset(n.Width)-min(x, n.Width-x))
	}
	if min(math.Abs(x), math.Abs(x-n.Width)) < .01 {
		return max(0, cornerInset(n.Height)-min(y, n.Height-y))
	}
	return 0
}

// Compare the two ends of each authored edge separately. Improving one port
// cannot pay for crowding a different one. Allow for subpixel rounding.
func (m alternativeMeasure) preservesCorners(b alternativeMeasure) bool {
	for id, pair := range m.corners {
		old := b.corners[id]
		if pair[0] > old[0]+0.5 || pair[1] > old[1]+0.5 {
			return false
		}
	}
	return true
}

// Move a straight shaft to the nearest coordinate that gives both ends
// their inset. Preserve the selected route when its swept corridor is busy.
// Bent or decorated routes still go through the per-end clearance check.
func insetStraightAlternatives(g *layoutgraph.Graph, baseline alternativeMeasure) bool {
	var obstacles []finishRect
	changed := false
	for _, e := range g.Edges {
		if len(e.Points) != 2 || e.IsInvisible || e.IsCurve || e.KeepExplicit || e.Label != nil ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.FromTableColumnIndex != nil || e.ToTableColumnIndex != nil ||
			!resizeBoardFlatFace(e.From) || !resizeBoardFlatFace(e.To) {
			continue
		}
		p, q := e.Points[0], e.Points[1]
		old := baseline.corners[e.ID]
		if cornerShortfall(e.From, p) <= old[0]+0.5 && cornerShortfall(e.To, q) <= old[1]+0.5 {
			continue
		}
		axis := 0
		if p.X != q.X {
			if p.Y != q.Y {
				continue
			}
			axis = 1
		}
		a, b := finishBox(e.From.TopLeft, e.From.Width, e.From.Height), finishBox(e.To.TopLeft, e.To.Width, e.To.Height)
		at, start := runPoint(p, axis)
		_, end := runPoint(q, axis)
		if min(math.Abs(start-a[1-axis]), math.Abs(start-a[3-axis])) > .01 ||
			min(math.Abs(end-b[1-axis]), math.Abs(end-b[3-axis])) > .01 {
			continue
		}
		i, j := cornerInset(a[axis+2]-a[axis]), cornerInset(b[axis+2]-b[axis])
		lo, hi := max(a[axis]+i, b[axis]+j), min(a[axis+2]-i, b[axis+2]-j)
		if lo > hi {
			continue
		}
		next := max(lo, min(hi, at))
		sweep := laneSegment(e, 0)
		sweep[axis], sweep[axis+2] = min(at, next), max(at, next)
		if obstacles == nil {
			obstacles = finishObstacles(g)
		}
		if !clearPortSweep(g, e, obstacles, sweep) {
			continue
		}
		p, q = p.Copy(), q.Copy()
		if axis == 0 {
			p.X, q.X = next, next
		} else {
			p.Y, q.Y = next, next
		}
		e.Points = []*geo.Point{p, q}
		changed = true
	}
	return changed
}

func clearPortSweep(g *layoutgraph.Graph, edge *layoutgraph.Edge, obstacles []finishRect, sweep finishRect) bool {
	const gap = layoutgraph.MinRouteNodeClearance
	for _, o := range obstacles {
		if sweep.gap(o) < gap {
			return false
		}
	}
	for _, n := range g.Nodes {
		if n == edge.From || n == edge.To || n.IsInvisible {
			continue
		}
		box := finishBox(n.TopLeft, n.Width, n.Height)
		if n.IsContainer() && sweep[0] >= box[0]+gap && sweep[1] >= box[1]+gap && sweep[2] <= box[2]-gap && sweep[3] <= box[3]-gap {
			continue
		}
		if sweep.gap(box) < gap {
			return false
		}
	}
	for _, e := range g.Edges {
		if e == edge || e.IsInvisible {
			continue
		}
		for i := 0; i+1 < len(e.Points); i++ {
			if sweep.gap(laneSegment(e, i)) < gap {
				return false
			}
		}
	}
	return true
}
