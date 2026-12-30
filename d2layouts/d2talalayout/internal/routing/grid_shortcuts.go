package routing

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync/atomic"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/d2layouts/gridspacing"
	"github.com/d2lang/d2/lib/geo"
)

type gridShortcutKind uint8

const (
	gridLaneShortcut gridShortcutKind = iota
	gridLocalTurn
	gridSettledTurn
	gridMovedPorts
)

type gridShortcut struct {
	edge         *layoutgraph.Edge
	points       []*geo.Point
	within       *layoutgraph.Node
	kind         gridShortcutKind
	markerMargin float64 // Space for a repositioned endpoint label, if verified.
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
		// Measure the route and allow one more scan for a frame exit.
		units := 2 * uint64(len(nodes))
		if units > guard.limit-guard.used {
			break
		}
		if err := guard.add(units); err != nil {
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
		path, err := router.searchGridLanes(e, &grid, nodes)
		var shortcut gridShortcut
		if err == nil && len(path) != 0 {
			shortcut, err = grid.shortcut(e, path, guard)
		}
		if errors.Is(err, errRouteSearchWorkLimit) {
			break
		}
		if err != nil {
			return err
		}
		if len(shortcut.points) == 0 {
			continue
		}
		router.ovg.gridShortcuts = append(router.ovg.gridShortcuts, shortcut)
	}
	return guard.check()
}

func (g *detourGrid) shortcut(e *layoutgraph.Edge, path []*OVGNode, guard *routeSearchWorkGuard) (gridShortcut, error) {
	if e.Label != nil {
		if ok, err := g.captionFits(e, path, guard); err != nil || !ok {
			return gridShortcut{}, err
		}
	}
	s := gridShortcut{kind: gridLaneShortcut, edge: e, points: (&Route{OVGNodes: path}).createSegmentEndpoints(), within: g.within}
	if g.within == nil {
		return s, nil
	}
	// The shorter gutter may be on the opposite side of both endpoints.
	// Check the rendered text against the same walls as the route.
	var margin float64
	for end, l := range [...]*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
		if l == nil {
			continue
		}
		p := e.ArrowheadLabelTopLeft(s.points, end == 1)
		w, h := l.Width/2, l.Height/2
		if ok, err := g.captionClear(e, p.X+w, p.Y+h, w+detourClearance, h+detourClearance, guard); err != nil || !ok {
			return s, err // Still usable if the label stays put.
		}
		margin = max(margin, l.Width, l.Height)
	}
	s.markerMargin = margin
	return s, nil
}

// Visit only the candidates in the selected routing order. A short
// route must save length without touching another wire. Keep the old
// route for small shifts that can disappear when tracing the ends to
// the shape borders.
func applyGridShortcuts(g *layoutgraph.Graph, paths []gridShortcut, guard *routeWorkGuard) error {
	if len(paths) == 0 || guard.used >= guard.limit/2 {
		return nil
	}
	stop := guard.used + guard.limit/16
	for _, shortcut := range paths {
		e := shortcut.edge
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
		clear, err := gridShortcutClear(g, shortcut, stop, guard)
		if err != nil {
			return err
		}
		if !clear {
			continue
		}
		setGridShortcut(e, after)
	}
	return guard.check()
}

// Check other wires at their actual marker sizes. A custom stroke or
// corner radius elsewhere in the drawing need not veto a clear turn.
func gridShortcutClear(g *layoutgraph.Graph, shortcut gridShortcut, stop uint64, guard *routeWorkGuard) (bool, error) {
	e, points := shortcut.edge, shortcut.points
	// Only the shared-grid search checked new marker label positions
	// against the panels. Reserve room for moved text on nearby wires.
	var margin float64
	for end, l := range [...]*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
		if l == nil {
			continue
		}
		if e.Label != nil {
			return false, nil
		}
		if *e.ArrowheadLabelTopLeft(e.Points, end == 1) != *e.ArrowheadLabelTopLeft(points, end == 1) {
			if shortcut.markerMargin == 0 {
				return false, nil
			}
			margin = shortcut.markerMargin
		}
	}
	_, _, pitch := e.GridLinkSize()
	for _, other := range g.Edges {
		units := uint64(len(points)) * uint64(1+len(other.Points))
		if units > stop-guard.used {
			return false, guard.check()
		}
		if err := guard.add(units); err != nil {
			return false, err
		}
		if other == e || other.IsInvisible || len(other.Points) < 2 {
			continue
		}
		if other.IsCurve {
			return false, nil
		}
		// GridLinkSize includes four pixels between marker wings.
		// Keep at least the usual six pixels between centerlines.
		src, dst, otherPitch := other.GridLinkSize()
		gap := (max(pitch, otherPitch)-4)/2 + margin
		// A local turn can keep existing contacts. Check the full
		// bounds for diagonal routes and new lanes.
		if (shortcut.kind == gridLocalTurn || shortcut.kind == gridSettledTurn) && shortcutOrthogonal(other.Points) {
			// The fan planner still needs the shared approach
			// to split coincident ports. Do not peel one arm off its lane.
			a, b := points[0], points[len(points)-1]
			c, d := other.Points[0], other.Points[len(other.Points)-1]
			if shortcut.kind == gridSettledTurn && (*a == *c || *a == *d || *b == *c || *b == *d) {
				// The caption may depend on the unshared part of the route.
				if e.Label != nil {
					return false, nil
				}
				if !e.From.GridCell || !e.To.GridCell {
					if ok, err := shortcutContactsPreserved(points, e.Points, other.Points, guard); err != nil || !ok {
						return false, err
					}
				}
			}
			if ok, err := shortcutContacts(e.Points, points, other.Points, gap, max(gap, src, dst), guard); err != nil || !ok {
				return false, err
			}
			continue
		}
		for i, b := range points[1:] {
			for j, d := range other.Points[1:] {
				space := gap
				// The caption may be placed after the route changes.
				// Leave space on either side of its prospective track.
				if shortcut.kind == gridMovedPorts {
					space += gridCaptionExtent(other, d.Y == other.Points[j].Y) - shortcutEpsilon
				}
				if shortcutSegmentsWithin(points[i], b, other.Points[j], d, space) {
					return false, nil
				}
			}
		}
	}
	return true, nil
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
	for i := 2; i < len(path)-1; i++ {
		a, b := path[i-1], path[i]
		if math.Abs(b.X-a.X) < 2*w && math.Abs(b.Y-a.Y) < 2*h {
			continue
		}
		x, y := (a.X+b.X)/2, (a.Y+b.Y)/2
		if ok, err := g.captionClear(e, x, y, w, h, guard); err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func (g *detourGrid) captionClear(e *layoutgraph.Edge, x, y, w, h float64, guard *routeSearchWorkGuard) (bool, error) {
	if n := g.within; n != nil && (x-w < n.TopLeft.X || x+w > n.TopLeft.X+n.Width || y-h < n.TopLeft.Y || y+h > n.TopLeft.Y+n.Height) {
		return false, nil
	}
	for _, wall := range g.walls {
		if err := guard.step(); err != nil {
			return false, err
		}
		if wall.owner == e.From.Container || wall.owner == e.To.Container {
			continue
		}
		if x+w > wall.Left && x-w < wall.Right && y+h > wall.Top && y-h < wall.Bottom {
			return false, nil
		}
	}
	return true, nil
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

// Both centers must survive because the lane search indexes them
// directly. Keep the backing array for the next connection.
func innerGridLanes(lanes []float64, start, size, from, to float64) []float64 {
	lo, hi := start+detourClearance, start+size-detourClearance
	if min(from, to) < lo || max(from, to) > hi {
		return lanes[:0]
	}
	i, _ := slices.BinarySearch(lanes, lo)
	j, match := slices.BinarySearch(lanes, hi)
	if match {
		j++
	}
	n := copy(lanes, lanes[i:j])
	return lanes[:n]
}

// A GridTurnTrial lets the junction planner compare a complete drawing with
// and without grid shortcuts. The first layout records opportunities from
// potentially concurrent routing jobs. Only the second layout applies them.
type GridTurnTrial struct {
	Available atomic.Bool
	Apply     bool
}

type turnTrialKey struct{}

func WithGridTurnTrial(ctx context.Context, trial *GridTurnTrial) context.Context {
	return context.WithValue(ctx, turnTrialKey{}, trial)
}

// Perimeter lanes are added after the visibility graph intersects the
// port coordinates. Two clear lanes can therefore cross without a turn.
// Remove backtracking before balancing spreads the extra bends apart,
// then check the settled tracks for reversals introduced by spacing.
func shortenGridTurns(g *layoutgraph.Graph, edges []*layoutgraph.Edge, obstacles []geo.Box, settled bool, guard *routeWorkGuard) (err error) {
	if guard.used >= guard.limit/2 {
		return guard.check()
	}
	// Give this optional pass a fraction of the post-routing budget.
	// Retain completed shortcuts if it runs out during another trial.
	limit := guard.limit
	guard.limit = guard.used + limit/32
	defer func() {
		guard.limit = limit
		if errors.Is(err, errRouteStageWorkLimit) {
			err = guard.check()
		}
	}()

	trial, _ := guard.ctx.Value(turnTrialKey{}).(*GridTurnTrial)
	deferred := settled && trial != nil && !trial.Apply
	if deferred && trial.Available.Load() {
		return nil
	}
	movePorts := settled && !shortcutInputTooLarge(g)
	var labels []geo.Box
	ready := false
	for _, e := range edges {
		if err := guard.step(); err != nil {
			return err
		}
		if len(e.Points) < 5 || len(e.Points) > maxShortcutRoute || !canShortcutGridEdge(e, settled) ||
			!e.From.GridCell && !e.To.GridCell || !shortcutOrthogonal(e.Points) {
			continue
		}
		first, last := e.Points[0], e.Points[len(e.Points)-1]
		if shortcutLength(e.Points) <= math.Abs(first.X-last.X)+math.Abs(first.Y-last.Y)+shortcutEpsilon {
			continue
		}
		if !ready {
			closed, err := shortcutInventoryClosed(g, guard)
			if err != nil || !closed {
				return err
			}
			labels, err = shortcutLabelBoxes(g, guard, true, nil)
			if err != nil {
				return err
			}
			// Reserve the stroke around the painted text. The obstacle
			// inventory below includes separately padded container titles.
			if settled {
				const pad = detourClearance + .001
				for i := range labels {
					box := &labels[i]
					box.TopLeft = geo.NewPoint(box.TopLeft.X-pad, box.TopLeft.Y-pad)
					box.Width += 2 * pad
					box.Height += 2 * pad
				}
			}
			labels = append(labels, obstacles...)
			ready = true
		}

		mode, kind := gridspacing.FirstLocal, gridLocalTurn
		if settled {
			mode, kind = gridspacing.Shortest, gridSettledTurn
		}
		trimmed := false
		for {
			if err := guard.add(uint64(len(e.Points) * len(e.Points))); err != nil {
				return err
			}
			best, err := gridspacing.ShorterTurn(e.Points, mode, func(candidate geo.Route, _, _ int) (bool, error) {
				if err := guard.add(uint64(len(e.Points))); err != nil {
					return false, err
				}
				// A marker can already reach past its first bend. Keep both
				// terminal legs intact in that case. The ports are fixed below.
				if !gridEndsFit(e, candidate) && (len(candidate) < 4 || *candidate[1] != *e.Points[1] ||
					*candidate[len(candidate)-2] != *e.Points[len(e.Points)-2]) {
					return false, nil
				}

				shortcut := gridShortcut{edge: e, points: candidate, kind: kind}
				if ok, err := gridShortcutClear(g, shortcut, guard.limit, guard); err != nil || !ok {
					return false, err
				}
				return shortcutPathClear(g, e, candidate, labels, true, settled, guard)
			})
			// On a projected layout, keep a successful fixed-port
			// change. Trying new ports as well can cost the host a
			// usable tap and cause the entire trial to be discarded.
			moved := best == nil && movePorts && (!trimmed || trial == nil)
			if err == nil && moved {
				best, err = gridReturn(g, e, labels, guard)
			}
			if err != nil {
				return err
			}
			if best == nil {
				break
			}
			if deferred {
				trial.Available.Store(true)
				return nil
			}
			setGridShortcut(e, best)
			if moved {
				break
			}
			trimmed = true
		}
	}
	return guard.check()
}
