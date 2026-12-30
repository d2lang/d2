package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/geomath"
	"github.com/d2lang/d2/lib/geo"
)

// Nested grid cells often have a clear path through the same opening
// in each panel. Try the whole set together. If any link would cross
// another wire, cell, or heading, let the ordinary router plan them all.
func tryGridPanelRoutes(g *layoutgraph.Graph, edges []*layoutgraph.Edge, guard *routeWorkGuard) (bool, error) {
	if len(edges) == 0 || len(edges) != len(g.Edges) || !panelLink(edges[0]) {
		return false, nil
	}
	p := panelPlan{guard: guard, remaining: min(guard.limit-guard.used, guard.limit/10, maxRouteStageWorkUnits/10)}
	for _, e := range edges {
		if !p.check(1) || !panelLink(e) {
			return false, p.err
		}
	}
	p.cells = make(map[*layoutgraph.Node]layoutgraph.Nodes)
	for _, n := range g.Nodes {
		if !p.check(1) || !plainPanelBox(n) {
			return false, p.err
		}
		p.add(n.Box, n)
		if n.IsContainer() {
			if n.Container != nil || !n.GridFrame {
				return false, nil
			}
			if title, ok := nodeLabelObstacleBox(n); ok {
				p.add(title, nil)
			}
		} else {
			p.cells[n.Container] = append(p.cells[n.Container], n)
			if !interiorGridLabel(n) {
				return false, nil
			}
		}
	}

	paths := make([][]*geo.Point, len(edges))
	// Reserve aligned links before wrapping from one row or column to
	// the next. This leaves both ends of a shared face available even
	// if the source lists the wrapping connection first.
	hasSharedGap := false
	for _, wrap := range []bool{false, true} {
		if !p.check(len(edges)) {
			return false, p.err
		}
		for i, e := range edges {
			left, right := e.From.Container, e.To.Container
			dx, dy := panelSeparation(left, right)
			if wrap != (min(dx, dy) >= 0) {
				continue
			}
			// At most four choices of side at the two endpoints.
			if !p.check(1 + 4*(len(p.cells[left])+len(p.cells[right]))) {
				return false, p.err
			}
			path := p.link(e, dx, dy)
			if len(path) == 0 || p.err != nil {
				return false, p.err
			}
			hasSharedGap = hasSharedGap || len(path) == 4
			paths[i] = path
			for j := 1; j < len(path); j++ {
				p.add(panelStrip(path[j-1], path[j]), nil)
			}
		}
		// Straight links alone and isolated diagonals already have
		// simpler options in the ordinary router.
		if !hasSharedGap {
			return false, nil
		}
	}
	if !p.check(len(edges)) {
		return false, p.err
	}
	for i, e := range edges {
		e.Points = paths[i]
	}
	return true, nil
}

func plainPanelBox(n *layoutgraph.Node) bool {
	return n.Icon == nil && n.Shape != nil && ordinaryRectangle(n) && n.Width > 0 && n.Height > 0
}

func interiorGridLabel(n *layoutgraph.Node) bool {
	l := n.Label
	return l == nil || !l.Position.IsOutside() && !l.Position.IsBorder() && l.Width <= n.Width && l.Height <= n.Height
}

func panelLink(e *layoutgraph.Edge) bool {
	a, b := e.From.Container, e.To.Container
	return a != nil && b != nil && a != b && a.GridCell && b.GridCell && a.GridFrame && b.GridFrame &&
		automaticGridLink(e)
}

func automaticGridLink(e *layoutgraph.Edge) bool {
	return !e.KeepExplicit && movableGridLink(e) && standardConnectionStroke(e.Style.StrokeWidth) &&
		movableFanMarker(e.SourceArrowhead) && movableFanMarker(e.TargetArrowhead)
}

// A straight line between facing ports can accommodate custom paint.
// Turns and fan transitions still need the standard marker geometry.
func straightGridLink(e *layoutgraph.Edge) bool {
	a, b := e.From, e.To
	return a != b && !a.IsInvisible && !b.IsInvisible && a.Hierarchy == nil && b.Hierarchy == nil &&
		(!e.KeepExplicit || e.GridStyleOnly) && movableGridLink(e)
}

func movableGridLink(e *layoutgraph.Edge) bool {
	return e.From.GridCell && e.To.GridCell && !e.From.IsContainer() && !e.To.IsContainer() &&
		!e.IsInvisible && !e.IsCurve && !e.HasTableColumn() && !e.IsNestedProxy && !e.HasNestedAnchor() &&
		e.MovingIcon.Footprint == 0 && e.JunctionSpan == 0 &&
		e.SourceArrowheadLabel == nil && e.TargetArrowheadLabel == nil &&
		(e.Label == nil || !e.Label.PositionFixed() && e.LabelPercentage == 0 && e.Label.StaticIcon.Left == 0) &&
		standardConnectionRadius(e.Style.BorderRadius)
}

type panelPlan struct {
	guard     *routeWorkGuard
	remaining uint64
	err       error

	cells     map[*layoutgraph.Node]layoutgraph.Nodes
	obstacles []panelObstacle
	blocks    []layoutgraph.RouteBounds
	routes    layoutgraph.Edges // current paths that a moved set must not join
}

const panelBlockSize = 64

type panelObstacle struct {
	box  geo.Box
	body *layoutgraph.Node // only the endpoint bodies and their frames can be touched
}

// Charge trials to the same guard as the general router. Stop trying
// shortcuts before they can consume the rest of a large graph's budget.
func (p *panelPlan) check(units int) bool {
	if p.err != nil || uint64(units) > p.remaining {
		p.remaining = 0
		return false
	}
	p.remaining -= uint64(units)
	p.err = p.guard.add(uint64(units))
	return p.err == nil
}

// Keep the obstacle blocks in graph order and append selected paths as
// they are accepted. Each segment can skip whole rows of distant panels.
func (p *panelPlan) add(box geo.Box, n *layoutgraph.Node) {
	if len(p.obstacles)%panelBlockSize == 0 {
		p.blocks = append(p.blocks, layoutgraph.NewRouteBounds())
	}
	last := &p.blocks[len(p.blocks)-1]
	last.IncludeBox(box)
	p.obstacles = append(p.obstacles, panelObstacle{box, n})
}

func panelStrip(a, b *geo.Point) geo.Box {
	return gridStrip(a, b, fanMarkerPitch)
}

func gridStrip(a, b *geo.Point, pitch float64) geo.Box {
	x, y, w, h := geomath.SegmentBounds(a, b, pitch/2)
	return geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
}

func (p *panelPlan) clear(e *layoutgraph.Edge, path []*geo.Point) bool {
	return p.clearLanes(e, path, fanMarkerPitch)
}

func (p *panelPlan) clearLanes(e *layoutgraph.Edge, path []*geo.Point, pitch float64) bool {
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		if math.Abs(a.X-b.X)+math.Abs(a.Y-b.Y) < min(fanMarkerPitch, pitch) || !p.check(len(p.blocks)) {
			return false
		}
		box := gridStrip(a, b, pitch)
		for j, r := range p.blocks {
			if !r.Intersects(box) {
				continue
			}
			start := j * panelBlockSize
			obstacles := p.obstacles[start:min(start+panelBlockSize, len(p.obstacles))]
			if !p.check(len(obstacles)) {
				return false
			}
			for _, ob := range obstacles {
				n := ob.body
				if n != nil && (n == e.From.Container || n == e.To.Container || i == 1 && n == e.From || i == len(path)-1 && n == e.To) {
					continue
				}
				// A diagonal can pass a box inside its bounding rectangle.
				if box.Overlaps(ob.box) && (a.X == b.X || a.Y == b.Y || layoutgraph.BoxOverlapsLine(ob.box, a, b, pitch/2)) {
					return false
				}
			}
		}
	}
	return true
}

// Share point construction across the grid track searches.
//
//go:noinline
func panelXY(along, across float64, horizontal bool) *geo.Point {
	if horizontal {
		return geo.NewPoint(along, across)
	}
	return geo.NewPoint(across, along)
}

// Find a straight run in the padding or between adjacent tracks. Project
// all siblings so the opening is available along the entire panel.
func (p *panelPlan) gap(n *layoutgraph.Node, x, positive bool) (float64, float64) {
	lo, hi := corridorSideRange(n, x)
	l, r := corridorSideRange(n.Container, x)
	for _, s := range p.cells[n.Container] {
		start, end := corridorSideRange(s, x)
		if start >= hi {
			r = min(r, start)
		}
		if end <= lo {
			l = max(l, end)
		}
	}
	if positive {
		return hi, (hi + r) / 2
	}
	return lo, (lo + l) / 2
}

func panelFaces(a, b *layoutgraph.Node, x, forward bool) (float64, float64) {
	lo, hi := corridorSideRange(a, x)
	start, end := corridorSideRange(b, x)
	if forward {
		return hi, start
	}
	return lo, end
}

// Use the nearer third of the face to leave separate ports for
// neighbors on opposite sides and stay away from centered headings.
func panelPort(center, face float64) float64 {
	return center + math.Copysign(max(fanMarkerPitch/2, math.Abs(face-center)/3), face-center)
}

func panelSeparation(left, right *layoutgraph.Node) (float64, float64) {
	dx := max(left.TopLeft.X, right.TopLeft.X) - min(left.TopLeft.X+left.Width, right.TopLeft.X+right.Width)
	dy := max(left.TopLeft.Y, right.TopLeft.Y) - min(left.TopLeft.Y+left.Height, right.TopLeft.Y+right.Height)
	return dx, dy
}

// Leave title-only detours and duplicate straight links to the general
// router. They can often use a different point on the same face.
func (p *panelPlan) crossesSibling(n *layoutgraph.Node, route geo.Box) bool {
	for _, s := range p.cells[n.Container] {
		if s != n && route.Overlaps(s.Box) {
			return true
		}
	}
	return false
}

func (p *panelPlan) link(e *layoutgraph.Edge, dx, dy float64) []*geo.Point {
	a, b := e.From, e.To
	horizontal := dx > dy
	ac, bc := a.Center(), b.Center()
	u, v := channelCoordinate(ac, horizontal), channelCoordinate(bc, horizontal)
	m, n := channelCoordinate(ac, !horizontal), channelCoordinate(bc, !horizontal)
	xy := func(x, y float64) *geo.Point { return panelXY(x, y, horizontal) }
	if min(dx, dy) < 0 {
		if m != n || max(dx, dy) < 0 {
			return nil
		}
		start, end := panelFaces(a, b, horizontal, u < v)
		path := gridStraight(start, end, m, horizontal, false)
		if math.Abs(end-start) >= 2*fanMarkerPitch && p.clear(e, path) {
			return path
		}
		strip := panelStrip(path[0], path[1])
		if !p.crossesSibling(a, strip) && !p.crossesSibling(b, strip) {
			return nil
		}
		if min(math.Abs(start-u), math.Abs(v-end)) < fanMarkerPitch {
			return nil
		}
		x, y := panelPort(u, start), panelPort(v, end)
		for _, side := range []bool{true, false} {
			exit, lane := p.gap(a, !horizontal, side)
			entry, peer := p.gap(b, !horizontal, side)
			if exit != entry || lane != peer {
				continue
			}
			path := gridTurn(a, e, horizontal, x, exit, y, entry, lane)
			if p.clear(e, path) {
				return path
			}
		}
		return nil
	}

	// Wrap in the gap between panels. Try facing the gap
	// directly before turning through a free lane in each panel.
	if min(dx, dy) < 2*fanMarkerPitch {
		return nil
	}
	left, right := a.Container, b.Container
	lo, hi := panelFaces(left, right, !horizontal, m < n)
	lane := (lo + hi) / 2
	start, end := panelFaces(a, b, !horizontal, m < n)
	path := gridTurn(a, e, horizontal, u, start, v, end, lane)
	if p.clear(e, path) {
		return path
	}
	// For a diagonal across one corner, prefer the ordinary router
	// over committing to a four-turn detour through both frames.
	if dx < min(left.Width, right.Width) && dy < min(left.Height, right.Height) {
		return nil
	}
	// At the end of a row or column one side can often reach the
	// gap directly, leaving only the other panel to turn through.
	ways := func(cell *layoutgraph.Node, along, across, face float64, positive bool) [][]*geo.Point {
		lo, hi := corridorSideRange(cell, horizontal)
		outer := lo
		if !positive {
			outer = hi
		}
		var legs [][]*geo.Point
		if hi-lo >= 2*fanMarkerPitch {
			port := panelPort(along, outer)
			legs = append(legs, gridStraight(face, lane, port, !horizontal, false))
		}
		if math.Abs(face-across) >= fanMarkerPitch {
			across = panelPort(across, face)
		}
		for _, side := range []bool{positive, !positive} {
			exit, turn := p.gap(cell, horizontal, side)
			legs = append(legs, []*geo.Point{xy(exit, across), xy(turn, across), xy(turn, lane)})
		}
		return legs
	}
	sources := ways(a, u, m, start, u < v)
	targets := ways(b, v, n, end, v < u)
	for _, src := range sources {
		for _, dst := range targets {
			path := make([]*geo.Point, 0, len(src)+len(dst))
			path = append(path, src...)
			for i := len(dst) - 1; i >= 0; i-- {
				path = append(path, dst[i])
			}
			if p.clear(e, path) {
				return path
			}
		}
	}
	return nil
}
