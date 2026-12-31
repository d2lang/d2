package routing

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// A shallow diagonal against a cell face can leave one wing of the
// marker behind the face, obscuring the cell or one of its neighbors.
func shallowGridArrow(e *layoutgraph.Edge, head layoutgraph.Arrowhead, n *layoutgraph.Node, port, next *geo.Point) bool {
	if !n.GridCell || n.TopLeft == nil {
		return false
	}
	dx, dy := math.Abs(port.X-next.X), math.Abs(port.Y-next.Y)
	length, height := e.MarkerSize(head)
	return dx*length < dy*height/2 && (port.X == n.TopLeft.X || port.X == n.TopLeft.X+n.Width) ||
		dy*length < dx*height/2 && (port.Y == n.TopLeft.Y || port.Y == n.TopLeft.Y+n.Height)
}

// A clear centerline is insufficient for a diagonal. Check the candidate
// only if it would otherwise win. The far corners of its marker may
// cross a neighboring service even with a clear approach to its face.
func gridLineMarkersClear(e *layoutgraph.Edge, a, b *geo.Point, nodes layoutgraph.Nodes, guard workBudget) (bool, error) {
	return gridMarkersClear(e, a, b, b, a, nodes, nil, nil, guard)
}

func gridBoundsMeet(a, b layoutgraph.RouteBounds) bool {
	return a.Left <= b.Right && b.Left <= a.Right && a.Top <= b.Bottom && b.Top <= a.Bottom
}

// Stretching a panel can flatten a diagonal. Include the wings
// perpendicular to its cell face as well as the original approach.
func gridApproachBounds(e *layoutgraph.Edge, n *layoutgraph.Node, head layoutgraph.Arrowhead, tip, next *geo.Point) layoutgraph.RouteBounds {
	b := e.MarkerBounds(n, head, tip, next)
	if !n.GridStretch || n.TopLeft == nil || b.Left > b.Right || tip.X == next.X || tip.Y == next.Y {
		return b
	}
	_, h := e.MarkerSize(head)
	if tip.X == n.TopLeft.X || tip.X == n.TopLeft.X+n.Width {
		b.Top, b.Bottom = min(b.Top, tip.Y-h/2), max(b.Bottom, tip.Y+h/2)
	} else if tip.Y == n.TopLeft.Y || tip.Y == n.TopLeft.Y+n.Height {
		b.Left, b.Right = min(b.Left, tip.X-h/2), max(b.Right, tip.X+h/2)
	}
	return b
}

// A centerline can fit in the seam between two cells even when the
// arrowhead cannot. Test the terminal segments independently.
func gridMarkersClear(e *layoutgraph.Edge, a, b, c, d *geo.Point, nodes layoutgraph.Nodes, blocks []layoutgraph.RouteBounds, labels *routeLabelBoxes, guard workBudget) (bool, error) {
	if !e.HasSourceArrow() && !e.HasTargetArrow() {
		return true, nil
	}
	if e.HasSourceArrow() && shallowGridArrow(e, e.SourceArrowhead, e.From, a, b) || e.HasTargetArrow() && shallowGridArrow(e, e.TargetArrowhead, e.To, c, d) {
		return false, nil
	}
	src := gridApproachBounds(e, e.From, e.SourceArrowhead, a, b)
	dst := gridApproachBounds(e, e.To, e.TargetArrowhead, c, d)
	for i := 0; i < len(nodes); i++ {
		if err := guard.step(); err != nil {
			return false, err
		}
		if len(blocks) > 0 && i%gridBlockSize == 0 {
			block := blocks[i/gridBlockSize]
			if !gridBoundsMeet(src, block) && !gridBoundsMeet(dst, block) {
				i += gridBlockSize - 1
				continue
			}
		}
		n := nodes[i]
		if n == e.From || n == e.To || n.IsInvisible || n.IsContainer() {
			continue
		}
		if src.Intersects(n.Box) || dst.Intersects(n.Box) {
			return false, nil
		}
	}
	// A loop or another fixed connection may already have a caption
	// before this route is chosen. Its mask must clear both arrowheads.
	if labels != nil {
		for i := labels.edgeBoxStart; i < len(labels.boxes); i++ {
			if err := guard.step(); err != nil {
				return false, err
			}
			if len(labels.blocks) > 0 && i%gridBlockSize == 0 {
				block := labels.blocks[i/gridBlockSize]
				if !gridBoundsMeet(src, block) && !gridBoundsMeet(dst, block) {
					i += gridBlockSize - 1
					continue
				}
			}
			if (len(labels.nodes) == 0 || labels.appliesTo(i, e)) && (src.Intersects(labels.boxes[i]) || dst.Intersects(labels.boxes[i])) {
				return false, nil
			}
		}
	}
	return true, nil
}

// A turn crossing the marker can be several visibility-graph steps
// away. Check the whole approach, including a crossing that will become
// the last bend when the router removes a loop.
func tightGridEnd(e *layoutgraph.Edge, head layoutgraph.Arrowhead, n *layoutgraph.Node, nodes []*OVGNode, i, step int) bool {
	if head == "" || head == layoutgraph.NoArrowhead || len(nodes) < 4 {
		return false
	}
	port, next := nodes[i], nodes[i+step]
	if len(nodes) == 4 {
		return port.X != next.X && port.Y != next.Y && shallowGridArrow(e, head, n, port.Point, next.Point)
	}
	length, _ := e.MarkerSize(head)
	for j := i + step; j > 1 && j < len(nodes)-2; j += step {
		a, b := nodes[j], nodes[j+step]
		if port.Y == next.Y {
			if a.X == b.X && math.Abs(a.X-port.X) < length+max(1, n.GridBorder) && min(a.Y, b.Y) <= port.Y && port.Y <= max(a.Y, b.Y) {
				return true
			}
		} else if a.Y == b.Y && math.Abs(a.Y-port.Y) < length+max(1, n.GridBorder) && min(a.X, b.X) <= port.X && port.X <= max(a.X, b.X) {
			return true
		}
	}
	return false
}

// The candidate is orthogonal. Keep the turn beyond the tip and
// the body of each marker, including custom arrowhead styles.
func gridEndsFit(e *layoutgraph.Edge, points []*geo.Point) bool {
	source, target, _ := e.GridLinkSize()
	if len(points) == 2 {
		return shortcutLength(points) >= source+target
	}
	return shortcutLength(points[:2]) >= source && shortcutLength(points[len(points)-2:]) >= target
}

func (router *ovgEdgeRouter) repairGridRoutes(ctx context.Context, routes []*Route, selected map[*layoutgraph.Edge]struct{}) error {
	// Parallel flavor workers share a temporary context that is canceled
	// when they join. Continue on the caller's context with the same meter.
	if err := router.work.bind(ctx); err != nil {
		return err
	}
	var blocks []layoutgraph.RouteBounds
	if len(selected) > 1 && len(router.graph.Nodes) >= layoutgraph.MinIndexedGridNodes {
		var err error
		blocks, err = gridBlocks(len(router.graph.Nodes), router.work.step, func(i int, b *layoutgraph.RouteBounds) {
			n := router.graph.Nodes[i]
			if !n.IsInvisible && !n.IsContainer() {
				b.IncludeBox(n.Box)
			}
		})
		if err != nil {
			return err
		}
	}
	var pending []*Route
	for _, r := range routes {
		if err := router.work.step(); err != nil {
			return err
		}
		// The normal route validator diagnoses incomplete candidates.
		if r == nil || r.GEdge == nil || len(r.OVGNodes) < 3 {
			continue
		}
		e := r.GEdge
		if _, ok := selected[e]; !ok || e.From == nil || e.To == nil {
			continue
		}
		var path []*OVGNode
		if e.From.GridCell && e.To.GridCell {
			// Touching faces can have a single common port between the
			// two centers. There is no visible shaft to keep in that case.
			var err error
			path, err = router.gridDetour(e, r.OVGNodes, r.blind || len(r.OVGNodes) == 3, blocks)
			if err != nil {
				return err
			}
		}
		if len(path) != 0 {
			// A wide cell directly above a title can often reach the
			// adjacent gutter in one bend. Give tryTitleApproach a chance
			// to use it before committing to a center-to-center detour.
			if !r.blind && len(r.OVGNodes) == 4 && r.OVGNodes[1].X == r.OVGNodes[2].X && len(path) > 5 {
				if router.ovg.gridFallback == nil {
					router.ovg.gridFallback = make(map[*layoutgraph.Edge][]*geo.Point)
				}
				router.ovg.gridFallback[e] = (&Route{OVGNodes: path}).createSegmentEndpoints()
				continue
			}
			r.OVGNodes = path
			r.FromPort, r.ToPort = *path[1].Point, *path[len(path)-2].Point
		} else if !r.blind && len(r.OVGNodes) >= 6 && canShortcutGridEdge(e, false) &&
			e.From.Container != nil && e.To.Container != nil && e.From.Container != e.To.Container {
			pending = append(pending, r)
		}
	}
	return router.findGridShortcuts(pending)
}

func canDetourGridEdge(e *layoutgraph.Edge) bool {
	return !e.KeepExplicit && gridDetourEndpoints(e, false)
}

func canShortcutGridEdge(e *layoutgraph.Edge, fixedPorts bool) bool {
	return (!e.KeepExplicit || e.GridStyleOnly) && gridDetourEndpoints(e, fixedPorts)
}

// A lane search can choose a different side. Only a shortcut that
// preserves the ports and their directions may end on a panel.
func gridDetourEndpoints(e *layoutgraph.Edge, fixedPorts bool) bool {
	a, b := e.From, e.To
	return !(a == b || !fixedPorts && (a.IsContainer() || b.IsContainer()) || a.Hierarchy != nil || b.Hierarchy != nil ||
		a.IsTable() || b.IsTable() || a.IsInvisible || b.IsInvisible ||
		e.IsInvisible || e.IsCurve || e.HasTableColumn() || e.IsNestedProxy || e.HasNestedAnchor())
}

// A grid can surround a cell with panels that have no connections of
// their own. The visibility graph omits their ports, so even the search
// through unrelated container whitespace can run out of turns. Look for
// a path along the open gaps before resorting to a blind straight line.
// Keep this local to the failed edge and charge the normal search budget.
func (router *ovgEdgeRouter) gridDetour(e *layoutgraph.Edge, nodes []*OVGNode, blind bool, blocks []layoutgraph.RouteBounds) ([]*OVGNode, error) {
	if !canDetourGridEdge(e) {
		return nil, nil
	}
	a, b := e.From, e.To
	var grid detourGrid
	guard := router.work
	if !blind {
		if err := guard.add(2 * uint64(len(nodes))); err != nil {
			return nil, err
		}
		last := len(nodes) - 2
		clear, err := gridMarkersClear(e, nodes[1].Point, nodes[2].Point, nodes[last].Point, nodes[last-1].Point, router.graph.Nodes, blocks, router.labelBoxes, guard)
		if err != nil {
			return nil, err
		}
		grid.cramped = crampedGridCaption(e, nodes)
		if clear && !grid.cramped && !tightGridEnd(e, e.SourceArrowhead, a, nodes, 1, 1) && !tightGridEnd(e, e.TargetArrowhead, b, nodes, len(nodes)-2, -1) {
			if router.labelBoxes == nil || a.Container == nil && b.Container == nil && len(router.labelBoxes.edgeLabelBoxes()) == 0 {
				return nil, nil
			}
			hit, err := router.labelBoxes.routeIntersectsEdgeOrContainerTitle(nodes, e, guard)
			if err != nil || !hit {
				return nil, err
			}
		}
	}
	return router.searchGridLanes(e, &grid, nil)
}

func (router *ovgEdgeRouter) searchGridLanes(e *layoutgraph.Edge, grid *detourGrid, original []*OVGNode) ([]*OVGNode, error) {
	guard := router.work
	if grid.avoidPanels {
		if err := grid.openFrames(e, guard); err != nil {
			return nil, err
		}
		// Extend the shortcut search to ordinary descendants only
		// when both ends belong to the same grid.
		if grid.within == nil && (!e.From.GridCell || !e.To.GridCell) {
			return nil, nil
		}
	}
	grid.walls = grid.walls[:0]
	grid.xs, grid.ys = grid.xs[:0], grid.ys[:0]
	if grid.walls == nil {
		n := len(router.graph.Nodes)
		grid.walls = make([]detourWall, 0, n)
		grid.xs, grid.ys = make([]float64, 0, 2*n+4), make([]float64, 0, 2*n+4)
	}
	for _, n := range router.graph.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if !n.IsInvisible {
			grid.add(n, n.Box)
		}
	}
	labels, err := router.ensureLabelBoxes(true)
	if err != nil {
		return nil, err
	}
	for i, box := range labels.boxes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if !labels.appliesTo(i, e) || box.TopLeft == nil {
			continue
		}
		// A label inside a solid obstacle cannot block another passage.
		// Including its sides would multiply the number of search points.
		if n := labels.nodes[i]; n != nil && !n.IsContainer() && !n.IsInvisible {
			bounds := layoutgraph.BoxRouteBounds(n.Box)
			if bounds.Contains(box, 0) {
				continue
			}
		}
		grid.add(nil, box)
	}
	for _, l := range router.positionedLabels {
		if err := guard.step(); err != nil {
			return nil, err
		}
		grid.add(nil, l.Box)
	}

	// Two routes leaving the same frame can both choose the same
	// gutter. Reserve earlier proposals while looking for another
	// way inside. Recheck against the actual wires after balancing.
	if n := grid.within; n != nil && len(router.ovg.gridShortcuts) > 0 && slices.ContainsFunc(original, func(p *OVGNode) bool {
		return !n.ContainsPointOnBox(p.Point)
	}) {
		for _, other := range router.ovg.gridShortcuts {
			if err := guard.add(uint64(len(other.points))); err != nil {
				return nil, err
			}
			if other.within == n {
				for i, q := range other.points[1:] {
					grid.add(nil, panelStrip(other.points[i], q))
				}
			}
		}
	}

	return grid.routeLane(e, router.ovg, router.turnCost, guard)
}

func (grid *detourGrid) routeLane(e *layoutgraph.Edge, ovg *OVG, turn float64, guard *routeSearchWorkGuard) ([]*OVGNode, error) {
	a, b := e.From, e.To
	var from, to *OVGNode
	if ovg == nil {
		// Routes between immediate neighbors bypass graph construction.
		// A caption retry needs only their centers.
		from, to = NewOVGNode(a.Center()), NewOVGNode(b.Center())
	} else {
		from, to = ovg.Centers[a], ovg.Centers[b]
	}
	if len(grid.xs) == 0 || from == nil || to == nil {
		return nil, nil
	}
	if err := guard.reserveSort(len(grid.xs) * 4); err != nil {
		return nil, err
	}
	grid.xs = detourLanes(grid.xs, from.X, to.X, grid.busyX)
	grid.ys = detourLanes(grid.ys, from.Y, to.Y, grid.busyY)
	// A perimeter retry must clear the painted caption as well as its
	// wire. The outer lanes already include the ordinary port clearance.
	if grid.cramped && a.Container == b.Container && e.Label != nil {
		expand := func(lanes []float64, half float64) {
			if d := half + 2*detourClearance - layoutgraph.MinPortClearance; d > 0 {
				lanes[0] -= d
				lanes[len(lanes)-1] += d
			}
		}
		expand(grid.xs, e.Label.Width/2+float64(e.Label.PadX))
		expand(grid.ys, e.Label.Height/2+float64(e.Label.PadY))
	}
	// Bound the Cartesian product even for 10,000 distinct cells. On
	// larger grids preserve the perimeter and the lanes local to each
	// endpoint. A long step still tests every intervening wall.
	const side = 64
	const maxPoints = side * side
	if len(grid.xs) > maxPoints/len(grid.ys) {
		grid.xs = localDetourLanes(grid.xs, from.X, to.X, max(side, maxPoints/len(grid.ys)))
		grid.ys = localDetourLanes(grid.ys, from.Y, to.Y, max(side, maxPoints/len(grid.xs)))
	}
	if n := grid.within; n != nil {
		grid.xs = innerGridLanes(grid.xs, n.TopLeft.X, n.Width, from.X, to.X)
		grid.ys = innerGridLanes(grid.ys, n.TopLeft.Y, n.Height, from.Y, to.Y)
		if len(grid.xs) == 0 || len(grid.ys) == 0 {
			return nil, nil
		}
	}
	if err := grid.mark(e, guard); err != nil {
		return nil, err
	}
	if err := grid.protectMarker(e, e.From, from, e.SourceArrowhead, guard); err != nil {
		return nil, err
	}
	if err := grid.protectMarker(e, e.To, to, e.TargetArrowhead, guard); err != nil {
		return nil, err
	}
	return grid.search(e, from, to, turn, guard)
}

// A two-turn route can pass through a narrower gap than the one
// reserved for its caption. Only reconsider it when neither short leg
// gives a centered caption enough room to clear the endpoint.
func crampedGridCaption(e *layoutgraph.Edge, nodes []*OVGNode) bool {
	if e.Label == nil || len(nodes) < 6 || e.From.Container != nil || e.To.Container != nil {
		return false
	}
	p := (&Route{OVGNodes: nodes}).createSegmentEndpoints()
	if len(p) != 4 {
		return false
	}
	l := e.Label
	if p[1].X == p[2].X {
		return max(math.Abs(p[0].X-p[1].X), math.Abs(p[2].X-p[3].X)) < l.Width/2+float64(l.PadX)+1
	}
	return max(math.Abs(p[0].Y-p[1].Y), math.Abs(p[2].Y-p[3].Y)) < l.Height/2+float64(l.PadY)+1
}

type detourWall struct {
	layoutgraph.RouteBounds
	owner *layoutgraph.Node
}

type detourGrid struct {
	busyX, busyY map[float64]bool // occupied midpoints during caption repair
	avoidPanels  bool             // Alternative routes stay outside unrelated panels.
	cramped      bool
	open         map[*layoutgraph.Node]bool // Grid frames containing an endpoint.
	within       *layoutgraph.Node          // Innermost shared grid for an optional shortcut.
	xs, ys       []float64
	walls        []detourWall
	// Cost per unit distance for the step to the right and down.
	steps [][2]float64
	seen  []detourVisit
	queue searchPriorityQueue
}

func (g *detourGrid) add(n *layoutgraph.Node, box geo.Box) {
	if box.TopLeft == nil {
		return
	}
	bounds := layoutgraph.BoxRouteBounds(box)
	g.xs = append(g.xs, bounds.Left, bounds.Right)
	g.ys = append(g.ys, bounds.Top, bounds.Bottom)
	// Retain the sides of enclosing grids to generate gutter midpoints.
	// Their headings are separate obstacles, even when the frame is open.
	if !g.open[n] {
		g.walls = append(g.walls, detourWall{bounds, n})
	}
}

func detourLanes(sides []float64, from, to float64, busy map[float64]bool) []float64 {
	xsort.Ordered(sides)
	const pad = layoutgraph.MinPortClearance
	lo, hi := sides[0]-pad, sides[len(sides)-1]+pad
	// At most one midpoint per adjacent pair. Reuse the prefix that
	// has already been consumed, including for the next link.
	lanes := sides[:0]
	var extra []float64 // additional lanes must not overwrite unread sides
	for i := 1; i < len(sides); i++ {
		if sides[i]-sides[i-1] > 2*detourClearance {
			mid := (sides[i] + sides[i-1]) / 2
			// If another wire occupies the center, try the two sides.
			if busy != nil && busy[mid] && sides[i]-sides[i-1] >= 4*detourClearance {
				shift := min(6, (sides[i]-sides[i-1])/2-detourClearance)
				extra = append(extra, mid-shift)
				mid += shift
			}
			lanes = append(lanes, mid)
		}
	}
	lanes = append(lanes, from, to, lo, hi)
	lanes = append(lanes, extra...)
	xsort.Ordered(lanes)
	return slices.Compact(lanes)
}

func localDetourLanes(lanes []float64, from, to float64, limit int) []float64 {
	if len(lanes) <= limit {
		return lanes
	}
	// Keep both endpoint coordinates even if their neighborhoods overlap.
	lo, _ := slices.BinarySearch(lanes, min(from, to))
	hi, _ := slices.BinarySearch(lanes, max(from, to))
	radius := (limit - 4) / 4
	last := len(lanes) - 1
	out := make([]float64, 0, limit)
	out = append(out, lanes[0])
	stop := min(last, lo+radius+1)
	out = append(out, lanes[max(1, lo-radius):stop]...)
	out = append(out, lanes[max(stop, hi-radius):min(last, hi+radius+1)]...)
	return append(out, lanes[last])
}

const (
	detourClearance = 2
	detourFrameCost = 50
)

// Visit only steps within a corner radius of an obstacle or close
// enough for the caption to overlap an intervening panel.
// A step can span a whole cell even when both ends are outside it.
func (g *detourGrid) mark(e *layoutgraph.Edge, guard *routeSearchWorkGuard) error {
	const near = fanMarkerPitch / 2
	var captionX, captionY float64
	if l := e.Label; l != nil {
		captionX, captionY = l.Width/2+float64(l.PadX), l.Height/2+float64(l.PadY)
	}
	w := len(g.xs)
	count := w * len(g.ys)
	if cap(g.steps) < count {
		g.steps = make([][2]float64, count)
	} else {
		g.steps = g.steps[:count]
		clear(g.steps)
	}
	for _, wall := range g.walls {
		// Four binary searches in arrays shorter than 4096.
		if err := guard.add(4 * 12); err != nil {
			return err
		}
		n := wall.owner
		if n != nil && (n == e.From.Container || n == e.To.Container) {
			continue
		}
		frame := n.IsContainer() && !g.avoidPanels
		dx, dy := float64(near), float64(near)
		cx, cy := captionX, captionY
		if frame || g.cramped {
			dx, dy = max(dx, cx), max(dy, cy)
		} else {
			cx, cy = 0, 0
		}
		left, _ := slices.BinarySearch(g.xs, wall.Left-dx)
		right, _ := slices.BinarySearch(g.xs, wall.Right+dx)
		top, _ := slices.BinarySearch(g.ys, wall.Top-dy)
		bottom, _ := slices.BinarySearch(g.ys, wall.Bottom+dy)
		var center *geo.Point
		if n == e.From || n == e.To {
			center = n.Center()
		}
		for j := max(0, top-1); j < bottom; j++ {
			if err := guard.add(uint64(2 * (right - left + 1))); err != nil {
				return err
			}
			for i := max(0, left-1); i < right; i++ {
				step := &g.steps[j*w+i]
				x, y := g.xs[i], g.ys[j]
				if i+1 < w && (center == nil || center.Y != y) {
					step[0] += detourCost(x, g.xs[i+1], y, wall.Left, wall.Right, wall.Top, wall.Bottom, frame, cy)
				}
				if j+1 < len(g.ys) && (center == nil || center.X != x) {
					step[1] += detourCost(y, g.ys[j+1], x, wall.Top, wall.Bottom, wall.Left, wall.Right, frame, cx)
				}
			}
		}
	}
	return guard.check()
}

func detourCost(start, end, at, lo, hi, top, bottom float64, frame bool, caption float64) float64 {
	distance := max(lo-end, start-hi, top-at, at-bottom)
	if distance < detourClearance {
		if frame {
			// Allow unrelated panel whitespace only as a last resort.
			return detourFrameCost
		}
		return math.Inf(1)
	}
	// Prefer a lane that also fits the caption alongside a skipped panel.
	// A wire can still pass through a narrow gap on its way there.
	if start < hi && end > lo && distance < caption {
		if frame {
			return 1
		}
		return 12
	}
	if !frame && distance < fanMarkerPitch/2 && (at < top || at > bottom) {
		return 20
	}
	return 0
}

// Only four center ports are used by the search. A neighboring cell
// that clips a marker rules out that port, even on a long final run.
// Block just the center step so the lane remains usable elsewhere.
func (g *detourGrid) protectMarker(e *layoutgraph.Edge, n *layoutgraph.Node, center *OVGNode, head layoutgraph.Arrowhead, guard *routeSearchWorkGuard) error {
	length, height := e.MarkerSize(head)
	if length == 0 {
		return nil
	}
	start, w := g.index(center), len(g.xs)
	for dir, delta := range [...]int{-1, 1, -w, w} {
		i := start + delta
		if i < 0 || i >= len(g.steps) || dir < 2 && start/w != i/w {
			continue
		}
		a, b := center.X, center.Y
		face, extent := n.Width/2, length+max(1, n.GridBorder)
		if dir >= 2 {
			a, b = b, a
			face = n.Height / 2
		}
		if delta < 0 {
			face, extent = -face, -extent
		}
		lo, hi := a+face, a+face+extent
		if lo > hi {
			lo, hi = hi, lo
		}
		for _, wall := range g.walls {
			if err := guard.step(); err != nil {
				return err
			}
			if wall.owner == n || wall.owner.IsContainer() && (!g.avoidPanels || wall.owner == e.From.Container || wall.owner == e.To.Container) {
				continue
			}
			left, right, top, bottom := wall.Left, wall.Right, wall.Top, wall.Bottom
			if dir >= 2 {
				left, right, top, bottom = top, bottom, left, right
			}
			if left < hi && right > lo && max(top-b, b-bottom) < height/2+1 {
				g.steps[min(start, i)][dir/2] = math.Inf(1)
				break
			}
		}
	}
	return nil
}

type detourVisit struct {
	parent int
	cost   float64
}

func (g *detourGrid) index(n *OVGNode) int {
	return slices.Index(g.ys, n.Y)*len(g.xs) + slices.Index(g.xs, n.X)
}

func (g *detourGrid) point(i int) geo.Point {
	return geo.Point{X: g.xs[i%len(g.xs)], Y: g.ys[i/len(g.xs)]}
}

// A vertical and horizontal arrival have different turn costs. Keep
// both, with the shared queue's insertion order breaking equal costs.
func (g *detourGrid) search(e *layoutgraph.Edge, from, to *OVGNode, turn float64, guard *routeSearchWorkGuard) ([]*OVGNode, error) {
	w := len(g.xs)
	start, goal := g.index(from), g.index(to)
	if start == goal {
		return nil, nil
	}
	sourceLength, _ := e.MarkerSize(e.SourceArrowhead)
	targetLength, _ := e.MarkerSize(e.TargetArrowhead)
	// Even a lap around the layout through other frames is better than a
	// turn through a marker. Still allow one if all exits are short.
	penalty := 2*detourFrameCost*(g.xs[w-1]-g.xs[0]+g.ys[len(g.ys)-1]-g.ys[0]) + 8*turn
	count := 2 * len(g.steps)
	if cap(g.seen) < count {
		g.seen = make([]detourVisit, count)
	} else {
		g.seen = g.seen[:count]
		clear(g.seen)
	}
	seen := g.seen
	q := &g.queue
	q.reset()
	q.ensureCap(len(g.steps))
	if _, err := q.push(0, int32(2*start), true, guard); err != nil {
		return nil, err
	}
	for !q.empty() {
		id, hor, cost, err := q.pop(guard)
		if err != nil {
			return nil, err
		}
		i := int(id) / 2
		if seen[id].cost < cost {
			continue
		}
		if i == goal {
			path := []*OVGNode{to}
			for k := int(id); k/2 != start; {
				if err := guard.step(); err != nil {
					return nil, err
				}
				prev := seen[k].parent
				if prev/2 != start && prev%2 != k%2 {
					p := g.point(prev / 2)
					path = append(path, NewOVGNode(&p))
				}
				k = prev
			}
			path = append(path, from)
			slices.Reverse(path)
			src := detourPort(e.From, from, path[1])
			dst := detourPort(e.To, to, path[len(path)-2])
			path = slices.Insert(path, len(path)-1, dst)
			return slices.Insert(path, 1, src), nil
		}
		p := g.point(i)
		if err := guard.add(4); err != nil {
			return nil, err
		}
		for dir, delta := range []int{-1, 1, -w, w} {
			j := i + delta
			horizontal := dir < 2
			if j < 0 || j >= len(g.steps) || horizontal && i/w != j/w || j == start {
				continue
			}
			k := 2*j + dir/2
			r := g.point(j)
			distance := math.Abs(p.X-r.X) + math.Abs(p.Y-r.Y)
			nd := cost + distance*(1+g.steps[min(i, j)][dir/2])
			if math.IsInf(nd, 1) {
				continue
			}
			if i != start && hor != horizontal {
				nd += turn
				if shortGridApproach(p, from, e.From, hor, sourceLength) || shortGridApproach(p, to, e.To, horizontal, targetLength) {
					nd += penalty
				}
			}
			if seen[k].cost > 0 && seen[k].cost <= nd {
				continue
			}
			seen[k] = detourVisit{int(id), nd}
			if _, err := q.push(nd, int32(k), horizontal, guard); err != nil {
				return nil, err
			}
		}
	}
	return nil, guard.check()
}

func shortGridApproach(p geo.Point, center *OVGNode, n *layoutgraph.Node, horizontal bool, length float64) bool {
	if length == 0 {
		return false
	}
	if horizontal {
		return p.Y == center.Y && math.Abs(p.X-center.X) < n.Width/2+length+max(1, n.GridBorder)
	}
	return p.X == center.X && math.Abs(p.Y-center.Y) < n.Height/2+length+max(1, n.GridBorder)
}

func detourPort(n *layoutgraph.Node, center, turn *OVGNode) *OVGNode {
	p := *center.Point
	if p.X == turn.X {
		p.Y += math.Copysign(n.Height/2, turn.Y-p.Y)
	} else {
		p.X += math.Copysign(n.Width/2, turn.X-p.X)
	}
	return NewOVGNode(&p)
}
