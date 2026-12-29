package routing

import (
	"errors"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

type gridShortcut struct {
	points []*geo.Point
	within *layoutgraph.Node
}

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
		e := r.GEdge
		path, err := router.searchGridLanes(e, &grid)
		if err == nil && len(path) != 0 && e.Label != nil {
			var fits bool
			fits, err = grid.captionFits(e, path, guard)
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
			router.ovg.gridShortcuts = make(map[*layoutgraph.Edge]gridShortcut)
		}
		router.ovg.gridShortcuts[e] = gridShortcut{
			points: (&Route{OVGNodes: path}).createSegmentEndpoints(),
			within: grid.within,
		}
	}
	return guard.check()
}

// Compare with the final balanced paths in stable edge order. A short
// route must save length without touching another wire. Keep the old
// route for small shifts that can disappear when tracing the ends to
// the shape borders.
func applyGridShortcuts(g *layoutgraph.Graph, edges []*layoutgraph.Edge, paths map[*layoutgraph.Edge]gridShortcut, guard *routeWorkGuard) error {
	if len(paths) == 0 || guard.used >= guard.limit/2 {
		return nil
	}
	stop := guard.used + guard.limit/16
next:
	for _, e := range edges {
		shortcut := paths[e]
		before, after := e.Points, shortcut.points
		units := uint64(len(before) + len(after) + 1)
		if units > stop-guard.used {
			break
		}
		if err := guard.add(units); err != nil {
			return err
		}
		// Ports one pixel out of alignment are exempt from balancing,
		// but can still take a shortcut. Keep tree and fixed ports locked.
		if len(after) < 2 || len(before) < 3 || hasFixedBalancingPorts(e) ||
			g.NodeToTree[e.From] != nil || g.NodeToTree[e.To] != nil ||
			!shortcutOrthogonal(before) || !shortcutOrthogonal(after) ||
			shortcutLength(after)+12 >= .99*shortcutLength(before) || !gridEndsFit(e, after) {
			continue
		}
		// A single extra turn is worthwhile if it keeps a shorter
		// connection inside the grid instead of crossing its border twice.
		if extra := shortcutBends(after) - shortcutBends(before); extra > 0 {
			frame := shortcut.within
			if extra > 1 || frame == nil || !slices.ContainsFunc(before, func(p *geo.Point) bool {
				return !frame.ContainsPointOnBox(p)
			}) {
				continue
			}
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
		setGridShortcut(e, after)
	}
	return guard.check()
}

func setGridShortcut(e *layoutgraph.Edge, points []*geo.Point) {
	e.Points = points
	// A fraction chosen during grid measurement refers to the old route.
	// Let label placement search the new segments after grid fill.
	if e.Label != nil && !e.Label.PositionFixed() {
		e.LabelPercentage = 0
	}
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

// During grid fill, the enclosing grid itself becomes a node in the
// graph. A shortcut may cross its own frames, but must stay inside the
// innermost shared grid. Other panels remain solid.
func (g *detourGrid) openFrames(e *layoutgraph.Edge, guard *routeSearchWorkGuard) error {
	if g.open == nil {
		g.open = make(map[*layoutgraph.Node]bool)
	}
	clear(g.open)
	g.within = nil
	for _, end := range [...]*layoutgraph.Node{e.From, e.To} {
		for n := end.Container; n != nil; n = n.Container {
			if err := guard.step(); err != nil {
				return err
			}
			if !n.GridFrame {
				continue
			}
			if g.open[n] {
				g.within = n
				return nil
			}
			g.open[n] = true
		}
	}
	return nil
}

func innerGridLanes(lanes []float64, start, size float64) []float64 {
	inside := lanes[:0]
	for _, x := range lanes {
		if x >= start+detourClearance && x <= start+size-detourClearance {
			inside = append(inside, x)
		}
	}
	return inside
}

// Perimeter lanes are added after the visibility graph intersects the
// port coordinates. Two clear lanes can therefore cross without a turn.
// Remove backtracking before balancing spreads the extra bends apart.
func shortenGridTurns(g *layoutgraph.Graph, edges []*layoutgraph.Edge, obstacles []geo.Box, guard *routeWorkGuard) (err error) {
	if guard.used >= guard.limit/2 {
		return nil
	}
	// Give this optional pass a fraction of the post-routing budget.
	// Retain completed shortcuts if it runs out during another trial.
	limit := guard.limit
	guard.limit = guard.used + limit/16
	defer func() {
		guard.limit = limit
		if errors.Is(err, errRouteStageWorkLimit) {
			err = guard.check()
		}
	}()

	var env *fanObstacles
	for _, e := range edges {
		if err := guard.step(); err != nil {
			return err
		}
		if len(e.Points) < 5 || len(e.Points) > maxShortcutRoute || !canDetourGridEdge(e) ||
			!e.From.GridCell && !e.To.GridCell || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			continue
		}
		for i := 0; i+4 < len(e.Points); i++ {
			p := e.Points[i : i+5]
			if err := guard.add(uint64(len(e.Points))); err != nil {
				return err
			}
			if !oppositeRouteDirection(p[0], p[1], p[2], p[3]) && !oppositeRouteDirection(p[1], p[2], p[3], p[4]) {
				continue
			}
			candidate := shortcutCandidate(e.Points, i, i+4, p[0].Y == p[1].Y)
			if len(candidate) < 2 || shortcutLength(candidate) >= shortcutLength(e.Points) || !gridEndsFit(e, candidate) {
				continue
			}
			if env == nil {
				env, err = collectFanObstacles(g, guard, true)
				if err != nil || env == nil {
					return err
				}
				env.labels = append(env.labels, obstacles...)
			}
			clear, err := shortcutCandidateSafe(g, e, candidate, env.labels, guard)
			if err != nil {
				return err
			}
			if clear {
				setGridShortcut(e, candidate)
				i = -1
			}
		}
	}
	return guard.check()
}
