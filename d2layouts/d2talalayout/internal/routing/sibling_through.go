package routing

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A one-in, one-out sibling of two ranked fans can read as one continuous
// line through its box. Two independently placed straight edges need the
// intersection of all three usable faces to agree on that line.
func (env fanObstacles) alignStraightFanBranches(eligible map[*layoutgraph.Edge]bool, compact map[*layoutgraph.Edge][]*geo.Point) error {
	if len(eligible) < 2 {
		return nil
	}
	for _, middle := range env.g.Nodes {
		if err := env.guard.step(); err != nil {
			return err
		}
		if len(middle.Edges) != 2 {
			continue
		}
		a, b := middle.Edges[0], middle.Edges[1]
		if !eligible[a] || !eligible[b] || len(a.Points) != 2 || len(b.Points) != 2 || a.KeepExplicit || b.KeepExplicit {
			continue
		}
		// Only repair a discontinuity when the corner-clearance trial moved
		// an attachment. Roomy ports can already have intentional alignments.
		if unchangedStraightFanEdge(a, compact[a]) && unchangedStraightFanEdge(b, compact[b]) {
			continue
		}
		_, toA, _ := fanTraversal(a, a.From, a.To)
		_, toB, _ := fanTraversal(b, b.From, b.To)
		if (toA == middle) == (toB == middle) {
			continue
		}
		ap, aq := fanEndpoint(a, middle)
		bp, bq := fanEndpoint(b, middle)
		face := fanFace(middle, ap, aq)
		if face == geo.NONE || fanFace(middle, bp, bq) != face.GetOpposite() {
			continue
		}
		if channelCoordinate(ap, face.IsVertical()) == channelCoordinate(bp, face.IsVertical()) {
			continue
		}
		if err := env.alignThroughLane(middle, face, a, b); err != nil {
			return err
		}
	}
	return nil
}

func unchangedStraightFanEdge(e *layoutgraph.Edge, points []*geo.Point) bool {
	return len(points) == 2 && *points[0] == *e.Points[0] && *points[1] == *e.Points[1]
}

func (env fanObstacles) alignThroughLane(middle *layoutgraph.Node, face geo.Orientation, a, b *layoutgraph.Edge) error {
	left, right := fanFaceSpan(middle, face)
	lo, hi := siblingPortInterior(left, right)
	edges := [2]*layoutgraph.Edge{a, b}
	for _, e := range edges {
		hub := middle.Adjacent(e)
		p, q := fanEndpoint(e, hub)
		side := fanFace(hub, p, q)
		if side == geo.NONE || side.IsVertical() != face.IsVertical() {
			return nil
		}
		s, t := siblingPortInterior(fanFaceSpan(hub, side))
		lo, hi = max(lo, s), min(hi, t)
		lane := channelCoordinate(p, side.IsVertical())
		if err := env.guard.add(uint64(len(hub.Edges))); err != nil {
			return err
		}
		for _, other := range hub.Edges {
			if other == e || len(other.Points) < 2 {
				continue
			}
			last := len(other.Points) - 1
			for _, ep := range [2]struct {
				match  bool
				op, oq *geo.Point
			}{
				{other.From == hub, other.Points[0], other.Points[1]},
				{other.To == hub, other.Points[last], other.Points[last-1]},
			} {
				if !ep.match || fanFace(hub, ep.op, ep.oq) != side {
					continue
				}
				pinned := channelCoordinate(ep.op, side.IsVertical())
				if pinned < lane {
					lo = max(lo, pinned+fanMarkerPitch)
				} else if pinned > lane {
					hi = min(hi, pinned-fanMarkerPitch)
				} else {
					return nil
				}
			}
		}
	}
	if lo > hi {
		return nil
	}

	lane := max(lo, min((left+right)/2, hi))
	var proposals [2][]*geo.Point
	for i, e := range edges {
		p, q := *e.Points[0], *e.Points[1]
		if face.IsVertical() {
			p.X, q.X = lane, lane
		} else {
			p.Y, q.Y = lane, lane
		}
		proposals[i] = []*geo.Point{&p, &q}
		ok, err := clearHierarchyCorridor(&env, e, proposals[i])
		if err != nil || !ok {
			return err
		}
	}
	// The two segments stop on opposite sides of the middle box, so cannot
	// collide with one another. Both checks use the unchanged surrounding graph.
	a.Points, b.Points = proposals[0], proposals[1]
	return nil
}
