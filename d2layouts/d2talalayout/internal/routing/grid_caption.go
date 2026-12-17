package routing

import (
	"errors"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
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
	return func(e *layoutgraph.Edge, obstacles layoutgraph.Nodes, wireOnly bool) ([]*geo.Point, error) {
		if work.used >= work.limit || parent.used >= parent.limit/2 || len(e.Points) < 2 ||
			!canDetourGridEdge(e) || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return nil, nil
		}
		straight := false // A direct line to a sloping or curved face.
		if e.From.Container == e.To.Container {
			// A span can seal the only lane between siblings, including
			// at the root. Only move ordinary automatic connections.
			if !automaticGridLink(e) {
				return nil, nil
			}
			if !parallelFace(e.From) || !parallelFace(e.To) {
				// A move along a sloped face changes the port as well.
				// Reserve that change for a blocked caption or arrow.
				if wireOnly || !canDetourFace(e.From) || !canDetourFace(e.To) {
					return nil, nil
				}
				straight = len(e.Points) == 2
				// Let the grid widen a short horizontal gap before
				// replacing a direct connection with an outside turn.
				if straight && e.Label != nil {
					if dx, dy := panelSeparation(e.From, e.To); dy <= 0 && dx > 0 && dx < e.Label.Width+2*layoutgraph.FanCornerInset {
						return nil, nil
					}
				}
			}
		} else if e.From.Container == nil || e.To.Container == nil || isSpecialEdgeForBalancing(g, e) {
			return nil, nil
		}
		path, err := captionDetour(g, e, obstacles, ovg, &work, straight)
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
		// Avoid recentering two ports onto the same point, or
		// introducing a jog too small to survive a panel resize.
		if straight {
			if len(tmp.Points) == 2 {
				return nil, nil
			}
			for i := 1; i < len(tmp.Points)-2; i++ {
				if shortcutLength(tmp.Points[i:i+2]) < layoutgraph.FanCornerInset {
					return nil, nil
				}
			}
		}
		return tmp.Points, nil
	}
}

func canDetourFace(n *layoutgraph.Node) bool {
	if n.Icon != nil || n.Is3D || n.IsMultiple {
		return false
	}
	switch n.ShapeType() {
	case shape.DIAMOND_TYPE, shape.HEXAGON_TYPE, shape.OVAL_TYPE, shape.CIRCLE_TYPE:
		return true
	}
	return parallelFace(n)
}

func captionDetour(g *layoutgraph.Graph, e *layoutgraph.Edge, obstacles layoutgraph.Nodes, ovg *OVG, guard *routeSearchWorkGuard, straight bool) ([]*OVGNode, error) {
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
		// A one-way bypass already occupies two turns. A second
		// bypass with arrows at both ends can hide its arrival.
		if straight && e.IsBidirectional() && other.IsDirected() && len(other.Points) >= 4 && e.IsDuplicateOf(other) {
			return nil, nil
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
