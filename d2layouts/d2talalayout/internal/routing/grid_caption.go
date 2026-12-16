package routing

import (
	"errors"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A channel that passes a wire can be too narrow for its caption,
// especially after parallel wires have been spread out. Only look for
// another channel if label placement could not find a clear position.
func gridCaptionRoute(g *layoutgraph.Graph, ovg *OVG, parent *routeWorkGuard) labeling.GridLabelDetour {
	// All retries share this allowance, charged to the post-routing stage.
	work := routeSearchWorkGuard{
		ctx: parent.ctx, done: parent.done, aggregate: parent,
		limit: parent.limit / 16, metricID: -1,
	}
	return func(e *layoutgraph.Edge, obstacles layoutgraph.Nodes) ([]*geo.Point, error) {
		if work.used >= work.limit || parent.used >= parent.limit/2 || len(e.Points) < 2 ||
			!canDetourGridEdge(e) || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return nil, nil
		}
		if e.From.Container == e.To.Container {
			// A span can seal the only lane between siblings, including
			// at the root. Only move ordinary automatic connections.
			if !automaticGridLink(e) || !parallelFace(e.From) || !parallelFace(e.To) {
				return nil, nil
			}
		} else if e.From.Container == nil || e.To.Container == nil || isSpecialEdgeForBalancing(g, e) {
			return nil, nil
		}
		path, err := captionDetour(g, e, obstacles, ovg, &work)
		if errors.Is(err, errRouteSearchWorkLimit) {
			work.limit = work.used
			return nil, work.check()
		}
		if err != nil || len(path) == 0 {
			return nil, err
		}
		tmp := *e
		tmp.Points = (&Route{OVGNodes: path}).createSegmentEndpoints()
		if !gridEndsFit(e, tmp.Points) {
			return nil, nil
		}
		if err := traceToShapeBorderGuarded(&tmp, parent); err != nil {
			return nil, err
		}
		return tmp.Points, nil
	}
}

func captionDetour(g *layoutgraph.Graph, e *layoutgraph.Edge, obstacles layoutgraph.Nodes, ovg *OVG, guard *routeSearchWorkGuard) ([]*OVGNode, error) {
	grid := detourGrid{avoidPanels: true, cramped: true}
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if !n.IsInvisible {
			grid.add(n, n.Box)
		}
	}
	// Label placement also supplies fixed icons and captions. An
	// endpoint's own interior label must not seal off its center.
	for _, o := range obstacles {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if !e.From.Covers(o) && !e.To.Covers(o) {
			grid.add(nil, o.Box)
		}
	}
	grid.busyX, grid.busyY = make(map[float64]bool), make(map[float64]bool)
	for _, other := range g.Edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if other == e || other.IsInvisible || len(other.Points) < 2 {
			continue
		}
		for j, p := range other.Points[1:] {
			if err := guard.step(); err != nil {
				return nil, err
			}
			q := other.Points[j]
			if p.X == q.X {
				grid.busyX[p.X] = true
			}
			if p.Y == q.Y {
				grid.busyY[p.Y] = true
			}
		}
	}
	return grid.routeLane(e, ovg, g.TurnCost(), guard)
}
