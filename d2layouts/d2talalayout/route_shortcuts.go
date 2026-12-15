package d2talalayout

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A selected route may spend most of its length walking away from its destination
// because an early port assignment committed it to the wrong side of a box.
func shortcutWorthTrying(e *layoutgraph.Edge) bool {
	if len(e.Points) < 3 || e.From == e.To || e.From.IsInvisible || e.To.IsInvisible || e.From.RigidSize || e.To.RigidSize || e.FromAnchor.Valid || e.ToAnchor.Valid || e.IsInvisible || e.IsNestedProxy || e.KeepExplicit || e.IsCurve || e.HasTableColumn() ||
		!resizeBoardFlatFace(e.From) || !resizeBoardFlatFace(e.To) ||
		e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.MovingIcon.Footprint != 0 || e.Label != nil && e.Label.PositionFixed() {
		return false
	}
	if e.From.IsContainer() || e.To.IsContainer() {
		return e.Label == nil && e.Style.Animated == nil &&
			(e.To.Container == e.From && !e.HasSourceArrow() || e.From.Container == e.To && !e.HasTargetArrow())
	}
	a, b := finishBox(e.From.TopLeft, e.From.Width, e.From.Height), finishBox(e.To.TopLeft, e.To.Width, e.To.Height)
	gap := max(0, a[0]-b[2], b[0]-a[2]) + max(0, a[1]-b[3], b[1]-a[3])
	return e.Length() > gap+12 && !sharesShortcutPort(e, e.From) && !sharesShortcutPort(e, e.To)
}

// A connection to a child may leave its own frame, turn outside, and
// cross the wall again on its way to the child. Keep just the portion of
// that final straight run inside the frame. The child port stays put.
func (env shortcutEnvironment) clipFrameDetour(e *layoutgraph.Edge) bool {
	frame := e.From
	last := len(e.Points) - 1
	end, bend := e.Points[last], e.Points[last-1]
	if e.From.Container == e.To {
		frame = e.To
		end, bend = e.Points[0], e.Points[1]
	}
	axis := 0
	if end.X == bend.X {
		axis = 1
	} else if end.Y != bend.Y {
		return false
	}
	box := finishBox(frame.TopLeft, frame.Width, frame.Height)
	inside, at := runPoint(end, axis)
	outside, _ := runPoint(bend, axis)
	inset := max(layoutgraph.FanCornerInset, layoutgraph.SidePortMarginFraction*(box[3-axis]-box[1-axis]))
	if at < box[1-axis]+inset || at > box[3-axis]-inset || inside <= box[axis] || inside >= box[axis+2] {
		return false
	}
	wall := box[axis]
	if outside > box[axis+2] {
		wall = box[axis+2]
	} else if outside >= wall {
		return false
	}
	tip := geo.NewPoint(wall, at)
	if axis == 1 {
		tip.X, tip.Y = at, wall
	}
	points := geo.Route{tip, end}
	if frame == e.To {
		points[0], points[1] = end, tip
	}
	if !env.clear(e, points) {
		return false
	}
	e.Points = points
	return true
}

// Keep a common shaft intact: changing the port of just one incident edge
// would silently undo the fan chosen by the routing or hierarchy stage.
func sharesShortcutPort(e *layoutgraph.Edge, n *layoutgraph.Node) bool {
	route := e.Points
	last := len(route) - 1
	p, next := route[0], route[1]
	if e.To == n {
		p, next = route[last], route[last-1]
	}
	direction := p.GetOrientation(next)
	sameRay := func(tip, adjacent *geo.Point) bool {
		return *p == *tip && direction == tip.GetOrientation(adjacent)
	}
	for _, other := range n.Edges {
		if other == e || other.IsInvisible || len(other.Points) < 2 {
			continue
		}
		points := other.Points
		end := len(points) - 1
		if other.From == n && sameRay(points[0], points[1]) ||
			other.To == n && sameRay(points[end], points[end-1]) {
			return true
		}
	}
	return false
}

type shortcutPort struct {
	p            *geo.Point
	axis         int
	sign         float64
	straightOnly bool
}

// A mirrored pair of branches expresses symmetry all the way to the targets.
// Unrelated wires can share a bend coordinate simply because they use the same lane.
func mirroredShortcutBranch(e *layoutgraph.Edge, n *layoutgraph.Node, peer []*geo.Point, start, step, axis int) bool {
	if len(e.Points) != len(peer) {
		return false
	}
	_, center := runPoint(n.Center(), axis)
	for j := range e.Points {
		k := j
		if e.To == n {
			k = len(e.Points) - 1 - j
		}
		a, crossA := runPoint(e.Points[k], axis)
		b, crossB := runPoint(peer[start+j*step], axis)
		if math.Abs(a-b) > 1 || math.Abs(crossA+crossB-2*center) > 1 {
			return false
		}
	}
	return true
}

// Test candidate ports against the other connections at this endpoint before
// comparing route lengths. A single-edge refinement cannot redistribute a fan.
func shortcutPorts(e *layoutgraph.Edge, n, other *layoutgraph.Node, old, next *geo.Point) []shortcutPort {
	box := finishBox(n.TopLeft, n.Width, n.Height)
	oldSide, oldAt := classifyEndpointFace(n, old, next)
	var neighbors [4][]float64
	mirrored := false
	record := func(points []*geo.Point, i, step int) {
		side, at := classifyEndpointFace(n, points[i], points[i+step])
		neighbors[side] = append(neighbors[side], at)
		if side == oldSide && mirroredShortcutBranch(e, n, points, i, step, 1-side/2) {
			mirrored = true
		}
	}
	for _, peer := range n.Edges {
		if peer == e || peer.IsInvisible || len(peer.Points) < 2 {
			continue
		}
		if peer.From == n {
			record(peer.Points, 0, 1)
		}
		if peer.To == n {
			record(peer.Points, len(peer.Points)-1, -1)
		}
	}
	if mirrored {
		return nil
	}
	axis := 1 - oldSide/2
	sign := float64(2*(oldSide%2) - 1)
	ports := []shortcutPort{{p: old, axis: axis, sign: sign}}
	// A pair of collinear wires on opposite sides reads straight through
	// a node. Reattaching either end independently breaks that alignment.
	for _, at := range neighbors[oldSide^1] {
		if math.Abs(oldAt-at) <= 1 {
			return ports
		}
	}
	for side := range neighbors {
		slots := neighbors[side]
		if side != oldSide && (len(slots) != 0 || len(neighbors[oldSide]) != 0) {
			continue
		}
		xsort.Ordered(slots)
		slots = slices.Compact(slots)
		axis := 1 - side/2
		lo, hi := box[1-axis], box[3-axis]
		center := (lo + hi) / 2
		_, peerCenter := runPoint(other.Center(), axis)
		for _, at := range []float64{math.Floor(center), math.Floor(peerCenter)} {
			if side == oldSide && at == oldAt || math.Abs(at-center) > (hi-lo)/4 || min(at-lo, hi-at) < 12 {
				continue
			}
			if len(slots) == 0 {
				// Favor centered single connections. A new face is free to
				// use its midpoint, and an existing port may move closer to it.
				tolerance := 0.5
				if side == oldSide {
					tolerance = math.Abs(oldAt-center) + 1
				}
				if math.Abs(at-center) > tolerance {
					continue
				}
			} else {
				// A direct wire can move between its neighbors as long as
				// all three remain distinct and in their original order.
				index, _ := slices.BinarySearch(slots, oldAt)
				newIndex, _ := slices.BinarySearch(slots, at)
				if index != newIndex || index > 0 && at-slots[index-1] < 16 || index < len(slots) && slots[index]-at < 16 {
					continue
				}
			}
			p := geo.NewPoint(box[axis+2*(side%2)], at)
			if axis == 1 {
				p.X, p.Y = p.Y, p.X
			}
			if *ports[len(ports)-1].p == *p {
				continue
			}
			ports = append(ports, shortcutPort{p: p, axis: axis, sign: float64(2*(side%2) - 1), straightOnly: len(slots) > 0})
		}
	}
	return ports
}

// The SVG painter rounds route corners and clips rectangular ports at rounded
// shape corners. Reserve their painted reach. Link and tooltip badges have no
// layoutgraph obstacle, so paths on those boards stay with the selected router.
type shortcutPaint struct {
	insets map[layoutgraph.EntityID]float64
	margin float64
}

func shortcutPaintFor(input seedInput) (shortcutPaint, bool) {
	p := shortcutPaint{insets: make(map[layoutgraph.EntityID]float64), margin: 12}
	var maxBody, maxShaft, maxCurve float64
	for o, id := range input.bindings.objectIDs {
		if o.Tooltip != nil || o.Link != nil {
			return p, false
		}
		body := o.StrokeWidth() / 2
		// Allow for the offset and blur of a painted shadow.
		if talapaint.Enabled(o.Style.Shadow) {
			body += 10
		}
		maxBody = max(maxBody, body)
		if radius := o.Style.BorderRadius; radius != nil {
			v, err := strconv.ParseFloat(radius.Value, 64)
			if err != nil {
				return p, false
			}
			p.insets[id] = v + o.StrokeWidth()/2
		}
	}
	for e := range input.bindings.edgeIDs {
		if e.Link != nil || e.Tooltip != nil || talapaint.Enabled(e.Style.Shadow) {
			return p, false
		}
		width := 1.5
		if e.Style.StrokeWidth != nil {
			width = d2graph.ParseStrokeWidth(e.Style.StrokeWidth)
		}
		radius := 8.
		if r := e.Style.BorderRadius; r != nil {
			v, err := strconv.ParseFloat(r.Value, 64)
			if err != nil {
				return p, false
			}
			radius = v + r.TweenOffset
		}
		maxShaft = max(maxShaft, width/2)
		maxCurve = max(maxCurve, radius/4) // A rounded quadratic turn deviates by at most r/4 on both axes.
	}
	p.margin = max(p.margin, math.Ceil(max(maxBody+maxShaft, 2*maxShaft+2*maxCurve)))
	return p, true
}

type shortcutEnvironment struct {
	shortcutPaint
	solid, walls, paint []finishRect
}

func (p shortcutPaint) obstacles(g *layoutgraph.Graph, e *layoutgraph.Edge) shortcutEnvironment {
	env := shortcutEnvironment{shortcutPaint: p, paint: fixedFinishObstacles(g)}
	for _, n := range g.Nodes {
		r := finishBox(n.TopLeft, n.Width, n.Height)
		if n == e.From || n == e.To {
			continue
		}
		if n.IsContainer() && (e.From.IsDescendantOf(n) || e.To.IsDescendantOf(n)) {
			env.walls = append(env.walls, r)
		} else {
			env.solid = append(env.solid, r)
		}
	}
	for _, other := range g.Edges {
		if other == e || other.IsInvisible {
			continue
		}
		if l := other.Label; l != nil && l.Position != label.Unset {
			env.paint = append(env.paint, finishBox(other.RenderedLabelTopLeft(), l.Width, l.Height))
		}
		for _, j := range []int{0, len(other.Points) - 1} {
			if j < 0 || len(other.Points) < 2 {
				continue
			}
			size, _ := finishMarkers(other, max(1, j))
			if size > 15 {
				tip := other.Points[j]
				env.paint = append(env.paint, finishRect{tip.X - size/2, tip.Y - size/2, tip.X + size/2, tip.Y + size/2})
			}
		}
		for j := range len(other.Points) - 1 {
			env.paint = append(env.paint, laneSegment(other, j))
		}
	}
	return env
}

func (env shortcutEnvironment) clear(e *layoutgraph.Edge, points []*geo.Point) bool {
	proposed := *e
	proposed.Points = points
	// Check the new port against the true corner radius of its endpoint.
	for _, terminal := range []struct {
		n          *layoutgraph.Node
		port, next *geo.Point
	}{{e.From, points[0], points[1]}, {e.To, points[len(points)-1], points[len(points)-2]}} {
		axis := 0
		if terminal.port.X == terminal.next.X {
			axis = 1
		}
		_, cross := runPoint(terminal.port, axis)
		box := finishBox(terminal.n.TopLeft, terminal.n.Width, terminal.n.Height)
		if min(cross-box[1-axis], box[3-axis]-cross) < env.insets[terminal.n.ID] {
			return false
		}
	}
	// A simple detour crosses an endpoint's ancestor wall exactly once when
	// leaving or arriving, and never leaves and re-enters a common ancestor.
	for _, wall := range env.walls {
		inside := func(p *geo.Point) bool { return wall[0] < p.X && p.X < wall[2] && wall[1] < p.Y && p.Y < wall[3] }
		left, right := inside(points[0]), inside(points[len(points)-1])
		transitions := 0
		for i := range len(points) - 1 {
			seg := laneSegment(&proposed, i)
			axis := 0
			if seg[0] == seg[2] {
				axis = 1
			}
			if seg[1-axis] <= wall[1-axis] || seg[1-axis] >= wall[3-axis] {
				continue
			}
			for _, face := range []float64{wall[axis], wall[axis+2]} {
				if seg[axis] == face || seg[axis+2] == face {
					return false
				}
				if seg[axis] < face && face < seg[axis+2] {
					transitions++
				}
			}
		}
		if transitions > 1 || (transitions == 1) != (left != right) {
			return false
		}
	}
	for i := range len(points) - 1 {
		seg := laneSegment(&proposed, i)
		for j := 0; j < i-1; j++ {
			if seg.gap(laneSegment(&proposed, j)) <= 0 {
				return false
			}
		}
		if seg[2]-seg[0]+seg[3]-seg[1] < finishMinSegment(&proposed, i+1) {
			return false
		}
		// A returning segment may not cut through either endpoint behind its port.
		if i != 0 && seg.gap(finishBox(e.From.TopLeft, e.From.Width, e.From.Height)) < 12 ||
			i != len(points)-2 && seg.gap(finishBox(e.To.TopLeft, e.To.Width, e.To.Height)) < 12 {
			return false
		}
		for _, boxes := range [][]finishRect{env.solid, env.paint} {
			for _, r := range boxes {
				if seg.gap(r) < env.margin {
					return false
				}
			}
		}
		for _, wall := range env.walls {
			axis := 0
			if seg[0] == seg[2] {
				axis = 1
			}
			if seg[axis+2] < wall[axis] || seg[axis] > wall[axis+2] {
				continue
			}
			if math.Abs(seg[1-axis]-wall[1-axis]) < 12 || math.Abs(seg[1-axis]-wall[3-axis]) < 12 {
				return false
			}
		}
	}
	if e.Label != nil && e.Label.Position != label.Unset {
		r := finishBox(proposed.RenderedLabelTopLeft(), e.Label.Width, e.Label.Height)
		for _, boxes := range [][]finishRect{env.solid, env.paint} {
			for _, box := range boxes {
				if r.gap(box) < env.margin-4 {
					return false
				}
			}
		}
		for _, n := range []*layoutgraph.Node{e.From, e.To} {
			if r.gap(finishBox(n.TopLeft, n.Width, n.Height)) < 8 {
				return false
			}
		}
		for _, box := range env.walls {
			if r.gap(box) < 8 && !(r[0] > box[0]+8 && r[1] > box[1]+8 && r[2] < box[2]-8 && r[3] < box[3]-8) {
				return false
			}
		}
	}
	return true
}

// Project obstacle faces onto each axis. Every adjacent pair contributes the
// middle of a free corridor. Existing bend coordinates preserve assigned lanes.
func (env shortcutEnvironment) tracks(e *layoutgraph.Edge) [2][]float64 {
	var result [2][]float64
	for axis := range 2 {
		var coords []float64
		for _, boxes := range [][]finishRect{env.solid, env.walls, env.paint} {
			for _, box := range boxes {
				coords = append(coords, box[axis], box[axis+2])
			}
		}
		xsort.Ordered(coords)
		coords = slices.Compact(coords)
		for i := 1; i < len(coords); i++ {
			if coords[i]-coords[i-1] >= 24 {
				result[axis] = append(result[axis], math.Round((coords[i]+coords[i-1])/2))
			}
		}
		for _, p := range e.Points[1 : len(e.Points)-1] {
			v, _ := runPoint(p, axis)
			result[axis] = append(result[axis], v)
		}
		xsort.Ordered(result[axis])
		result[axis] = slices.Compact(result[axis])
	}
	return result
}

func (paint shortcutPaint) shortenRoutes(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	changed := false
	budget := 3_000_000
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		if budget <= 0 {
			break
		}
		if !shortcutWorthTrying(e) {
			continue
		}
		env := paint.obstacles(g, e)
		if e.From.IsContainer() || e.To.IsContainer() {
			changed = env.clipFrameDetour(e) || changed
			continue
		}
		tracks := env.tracks(e)
		old := e.Length()
		var best []*geo.Point
		bestCost := old + 24*float64(len(e.Points)-2)
		// Preserve the original route unless a saving is visible at drawing scale.
		limit := old - 12
		starts := shortcutPorts(e, e.From, e.To, e.Points[0], e.Points[1])
		last := len(e.Points) - 1
		ends := shortcutPorts(e, e.To, e.From, e.Points[last], e.Points[last-1])
	ports:
		for _, s := range starts {
			for _, t := range ends {
				if budget <= 0 {
					break ports
				}
				if err := ctx.Err(); err != nil {
					return changed, err
				}
				u, v := runPoint(s.p, s.axis)
				x, y := runPoint(t.p, s.axis)
				if (s.straightOnly || t.straightOnly) && (s.axis != t.axis || v != y) {
					continue
				}
				if math.Abs(u-x)+math.Abs(v-y) > limit {
					continue
				}
				point := func(a, b float64) *geo.Point {
					if s.axis == 0 {
						return geo.NewPoint(a, b)
					}
					return geo.NewPoint(b, a)
				}
				try := func(points ...*geo.Point) {
					budget--
					if budget <= 0 || len(points) > len(e.Points) {
						return
					}
					start, _ := runPoint(points[1], s.axis)
					end, _ := runPoint(points[len(points)-2], t.axis)
					tip, _ := runPoint(t.p, t.axis)
					if (start-u)*s.sign <= 0 || (end-tip)*t.sign <= 0 {
						return
					}
					length := 0.
					for i, q := range points[1:] {
						p := points[i]
						length += math.Abs(p.X-q.X) + math.Abs(p.Y-q.Y)
					}
					cost := length + 24*float64(len(points)-2)
					if length > limit || (len(points) > len(e.Points)-2 && length > old-max(48, old*.08)) || cost >= bestCost {
						return
					}
					budget -= len(points) * (len(env.solid) + len(env.walls) + len(env.paint))
					if env.clear(e, points) {
						best = points
						bestCost = cost
					}
				}
				if s.axis == t.axis {
					if v == y {
						try(s.p, t.p)
						continue
					}
					for _, a := range tracks[s.axis] {
						if budget <= 0 {
							break ports
						}
						length := math.Abs(a-u) + math.Abs(v-y) + math.Abs(a-x)
						if (a-u)*s.sign > 0 && (a-x)*t.sign > 0 && length <= limit && length+48 < bestCost {
							try(s.p, point(a, v), point(a, y), t.p)
						} else {
							budget--
						}
					}
				} else {
					try(s.p, point(x, v), t.p)
					if len(e.Points) < 5 {
						continue
					}
					for _, a := range tracks[s.axis] {
						if budget <= 0 {
							break ports
						}
						if err := ctx.Err(); err != nil {
							return changed, err
						}
						budget--
						if (a-u)*s.sign <= 0 || math.Abs(u-a)+math.Abs(x-a)+math.Abs(y-v) > limit {
							continue
						}
						for _, b := range tracks[1-s.axis] {
							budget--
							if budget <= 0 {
								break ports
							}
							length := math.Abs(u-a) + math.Abs(v-b) + math.Abs(a-x) + math.Abs(b-y)
							if (b-y)*t.sign > 0 && length <= limit && length+72 < bestCost {
								try(s.p, point(a, v), point(a, b), point(x, b), t.p)
							}
						}
					}
				}
			}
		}
		if best != nil {
			e.Points = best
			changed = true
		}
	}
	return changed, ctx.Err()
}
