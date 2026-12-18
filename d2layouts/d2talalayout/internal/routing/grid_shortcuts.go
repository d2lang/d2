package routing

import (
	"errors"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A valid link may follow the outside of a whole stack because the
// visibility graph has no ports in the gap between two idle panels.
// Try those gaps only after all mandatory repairs have finished.
func (router *ovgEdgeRouter) findGridShortcuts(routes []*Route) error {
	guard := router.work
	limit := guard.limit
	if len(routes) == 0 || guard.used >= limit/2 {
		return nil
	}

	// Charge the original search meter, but stop this optional pass at
	// 1/16 of its budget. An exhausted shortcut search keeps the valid
	// routes. Cancellation and aggregate errors must still propagate.
	guard.limit = guard.used + limit/16
	guard.refreshFastCap()
	defer func() {
		guard.limit = limit
		guard.refreshFastCap()
	}()
	grid := detourGrid{avoidPanels: true}
	for _, r := range routes {
		nodes := r.OVGNodes
		if uint64(len(nodes)) > guard.limit-guard.used {
			break
		}
		if err := guard.add(uint64(len(nodes))); err != nil {
			return err
		}
		// Two turns are needed to leave the rectangle between the
		// centers and return. Ignore small deviations for port clearance.
		a, b := nodes[0], nodes[len(nodes)-1]
		direct := math.Abs(a.X-b.X) + math.Abs(a.Y-b.Y)
		length := 0.0
		for i, p := range nodes[1:] {
			length += math.Abs(p.X-nodes[i].X) + math.Abs(p.Y-nodes[i].Y)
		}
		if length <= direct*1.1+layoutgraph.MinPortClearance {
			continue
		}
		path, err := router.searchGridLanes(r.GEdge, &grid)
		if err == nil && len(path) != 0 && r.GEdge.Label != nil {
			var fits bool
			fits, err = grid.captionFits(r.GEdge, path, guard)
			if !fits {
				path = nil
			}
		}
		if errors.Is(err, errRouteSearchWorkLimit) {
			break
		}
		if err != nil {
			return err
		}
		if len(path) == 0 {
			continue
		}
		if router.ovg.gridShortcuts == nil {
			router.ovg.gridShortcuts = make(map[*layoutgraph.Edge][]*geo.Point)
		}
		router.ovg.gridShortcuts[r.GEdge] = (&Route{OVGNodes: path}).createSegmentEndpoints()
	}
	return guard.check()
}

// Compare with the final balanced paths in stable edge order. A short
// route must save length without adding a turn or touching another
// wire. Keep the old route for subpixel improvements and small shifts
// that can disappear when tracing the ends to the shape borders.
func applyGridShortcuts(g *layoutgraph.Graph, edges []*layoutgraph.Edge, paths map[*layoutgraph.Edge][]*geo.Point, guard *routeWorkGuard) error {
	if len(paths) == 0 || guard.used >= guard.limit/2 {
		return nil
	}
	stop := guard.used + guard.limit/16
next:
	for _, e := range edges {
		before, after := e.Points, paths[e]
		units := uint64(len(before) + len(after) + 1)
		if units > stop-guard.used {
			break
		}
		if err := guard.add(units); err != nil {
			return err
		}
		if len(after) < 2 || len(before) < 3 || len(after) > len(before) ||
			!shortcutOrthogonal(before) || !shortcutOrthogonal(after) ||
			shortcutBends(after) > shortcutBends(before) || shortcutLength(after)+12 >= .99*shortcutLength(before) ||
			!gridEndsFit(e, after) {
			continue
		}
		for _, other := range g.Edges {
			units := uint64(len(after)) * uint64(1+len(other.Points))
			if units > stop-guard.used {
				return guard.check()
			}
			if err := guard.add(units); err != nil {
				return err
			}
			if other == e || other.IsInvisible || len(other.Points) < 2 {
				continue
			}
			// Keep a visible gap between parallel runs. Expanded segment
			// bounds also reject crossings and give a conservative
			// answer for diagonals.
			const gap = 6
			for i, b := range after[1:] {
				for j, d := range other.Points[1:] {
					a, c := after[i], other.Points[j]
					if min(a.X, b.X)-gap <= max(c.X, d.X) && min(c.X, d.X)-gap <= max(a.X, b.X) &&
						min(a.Y, b.Y)-gap <= max(c.Y, d.Y) && min(c.Y, d.Y)-gap <= max(a.Y, b.Y) {
						continue next
					}
				}
			}
		}
		e.Points = after
	}
	return guard.check()
}

// Require at least one clear segment midpoint for the full painted
// caption. Label placement can still choose a better position later.
func (g *detourGrid) captionFits(e *layoutgraph.Edge, path []*OVGNode, guard *routeSearchWorkGuard) (bool, error) {
	l := e.Label
	w := l.Width/2 + float64(l.PadX) + detourClearance
	h := l.Height/2 + float64(l.PadY) + detourClearance
next:
	for i := 2; i < len(path)-1; i++ {
		a, b := path[i-1], path[i]
		if math.Abs(b.X-a.X) < 2*w && math.Abs(b.Y-a.Y) < 2*h {
			continue
		}
		x, y := (a.X+b.X)/2, (a.Y+b.Y)/2
		for _, wall := range g.walls {
			if err := guard.step(); err != nil {
				return false, err
			}
			if wall.owner == e.From.Container || wall.owner == e.To.Container {
				continue
			}
			if x+w > wall.Left && x-w < wall.Right && y+h > wall.Top && y-h < wall.Bottom {
				continue next
			}
		}
		return true, nil
	}
	return false, nil
}
