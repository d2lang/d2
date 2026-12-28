package routing

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A cell and the children of its neighbor are laid out separately.
// Collect their links in declaration order, in either arrow direction.
type gridFan struct {
	hub, frame *layoutgraph.Node
	edges      layoutgraph.Edges
}

func gridFans(selected []*layoutgraph.Edge) []gridFan {
	var groups []gridFan
	index := make(map[[2]*layoutgraph.Node]int)
	for _, e := range selected {
		if e == nil || e.From == nil || e.To == nil || e.From.Container == e.To.Container || !e.From.GridCell && !e.To.GridCell {
			continue
		}
		for _, hub := range [2]*layoutgraph.Node{e.From, e.To} {
			frame := hub.Adjacent(e).Container
			if !hub.GridCell || frame == nil || !frame.GridCell || hub == frame || hub.Container != frame.Container {
				continue
			}
			key := [2]*layoutgraph.Node{hub, frame}
			i, found := index[key]
			if !found {
				i = len(groups)
				index[key] = i
				groups = append(groups, gridFan{hub: hub, frame: frame})
			}
			groups[i].edges = append(groups[i].edges, e)
			break
		}
	}
	return slices.DeleteFunc(groups, func(f gridFan) bool {
		return len(f.edges) == 1 && (len(f.edges[0].Points) < 4 || !hasPlacedContainerInsideTitle(f.frame))
	})
}

func (f gridFan) route(g *layoutgraph.Graph, guard *routeWorkGuard) error {
	hub, frame, edges := f.hub, f.frame, f.edges
	if !plainPanelBox(hub) || !plainPanelBox(frame) {
		return nil
	}
	// Grid cells may share a wall when the gap is zero.
	var t nestedTrack
	switch {
	case hub.TopLeft.Y+hub.Height <= frame.TopLeft.Y:
		t.dir = geo.Bottom
	case frame.TopLeft.Y+frame.Height <= hub.TopLeft.Y:
		t.dir = geo.Top
	case hub.TopLeft.X+hub.Width <= frame.TopLeft.X:
		t.dir = geo.Right
	case frame.TopLeft.X+frame.Width <= hub.TopLeft.X:
		t.dir = geo.Left
	default:
		return nil
	}
	// In flow coordinates the trunk leaves the hub along +X and
	// splits halfway between the frame wall and the row of children.
	start := t.face(hub, true, .5)
	wall := t.face(frame, false, .5).X
	row := t.face(hub.Adjacent(edges[0]), false, .5).X
	turn := (wall + row) / 2
	lo, hi := math.Inf(1), math.Inf(-1)
	shared, bent := true, false
	for _, e := range edges {
		peer := hub.Adjacent(e)
		if !canDetourGridEdge(e) || !plainPanelBox(peer) || len(peer.Edges) != 1 || len(e.Points) < 2 ||
			e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.MovingIcon.Footprint != 0 || e.JunctionSpan != 0 ||
			!standardConnectionRadius(e.Style.BorderRadius) || !standardConnectionStroke(e.Style.StrokeWidth) ||
			!movableFanMarker(e.SourceArrowhead) || !movableFanMarker(e.TargetArrowhead) {
			return nil
		}
		end := t.face(peer, false, .5)
		if end.X != row || t.face(peer, false, 1).Y-t.face(peer, false, 0).Y < fanMarkerPitch {
			return nil
		}
		lo, hi = min(lo, end.Y), max(hi, end.Y)
		shared = shared && !e.HasArrowTo(hub) && treeEdgesShareParentStem(hub, edges[0], e)
		bent = bent || len(e.Points) > 2 || !shortcutOrthogonal(e.Points)
	}
	offCenter := start.Y < lo-1 || start.Y > hi+1
	if !bent || offCenter && len(edges) != 1 {
		return nil
	}
	// A side title can cover one arm without blocking the stem.
	// Leave room below the text to turn toward the outer children.
	title, placed := nodeLabelObstacleBox(frame)
	top := placed && t.dir == geo.Bottom && (frame.Label.Position == label.InsideTopCenter ||
		frame.Label.Position == label.InsideTopLeft || frame.Label.Position == label.InsideTopRight)
	if top && lo < title.TopLeft.X+title.Width && hi > title.TopLeft.X {
		turn = max(turn, min(title.TopLeft.Y+title.Height+label.PADDING, row-fanMarkerPitch))
	}
	if top && (offCenter || !shared && len(edges) > 1) {
		// Assigning side ports compares each lane with its neighbors.
		if err := guard.add(uint64(len(edges) * len(edges))); err != nil {
			return err
		}
		return f.install(g, guard, f.separateEntries(title, lo, hi, turn), false)
	}
	if top && start.Y >= title.TopLeft.X-fanCornerRadius && start.Y <= title.TopLeft.X+title.Width+fanCornerRadius {
		// Leave the rounded bend clear of a fixed or wide title.
		// Prefer a lane through an outer child so it stays straight.
		left, right := title.TopLeft.X-fanCornerRadius, title.TopLeft.X+title.Width+fanCornerRadius
		shared = true
		switch {
		case lo <= left:
			start.Y = lo
		case hi >= right:
			start.Y = hi
		case frame.Label.Position == label.InsideTopLeft:
			start.Y = max(right, hi+fanMarkerPitch)
		default:
			start.Y = min(left, lo-fanMarkerPitch)
		}
	} else if len(edges) == 1 {
		return nil
	}
	if row-turn < fanMarkerPitch || turn-start.X < fanMarkerPitch {
		return nil
	}
	paths := make([][]*geo.Point, len(edges))
	for i, e := range edges {
		end := t.face(hub.Adjacent(e), false, .5)
		from := start
		// Different paint or arrivals with arrows at the hub need
		// distinct lanes. Never merge them into a common shaft.
		if !shared {
			from.Y = end.Y
		}
		path := f.branch(&t, from, end, wall, turn, shared)
		if path == nil {
			return nil
		}
		if e.From != hub {
			slices.Reverse(path)
		}
		paths[i] = path
	}
	return f.install(g, guard, paths, shared)
}

// Build a branch in flow order. Reverse it only after the approach and
// the arm have been joined so either endpoint can be the source.
func (f gridFan) branch(t *nestedTrack, from, end geo.Point, wall, turn float64, shared bool) []*geo.Point {
	if from.Y < t.face(f.frame, false, 0).Y+fanMarkerPitch || from.Y > t.face(f.frame, false, 1).Y-fanMarkerPitch {
		return nil
	}
	if math.Abs(end.Y-from.Y) <= 1 {
		end.Y = from.Y
	} else if math.Abs(end.Y-from.Y) < fanMarkerPitch {
		return nil
	}
	lo, hi := t.face(f.hub, true, 0).Y, t.face(f.hub, true, 1).Y
	if from.Y >= lo+fanMarkerPitch && from.Y <= hi-fanMarkerPitch {
		return t.branchRoute(from, end, turn, false)
	}
	// A fitted hub may end before the open lane. Reach it in the gap
	// above the title, or from the side when the cells touch.
	port := t.face(f.hub, true, .5)
	if !shared || math.Abs(from.Y-port.Y) < fanMarkerPitch {
		return nil
	}
	if wall-port.X >= fanMarkerPitch+fanCornerRadius {
		cross := max((port.X+wall)/2, port.X+fanMarkerPitch)
		approach := t.branchRoute(port, geo.Point{X: wall, Y: from.Y}, cross, false)
		return append(approach[:3], t.branchRoute(from, end, turn, false)[1:]...)
	}
	// Leave the middle of the side available for adjacent cells.
	from.X = port.X - fanMarkerPitch
	side := geo.Point{X: from.X, Y: lo}
	if from.Y > port.Y {
		side.Y = hi
	}
	if math.Abs(side.Y-from.Y) < fanMarkerPitch {
		if from.Y < port.Y {
			from.Y = min(from.Y, lo) - fanMarkerPitch
		} else {
			from.Y = max(from.Y, hi) + fanMarkerPitch
		}
	}
	if from.Y < t.face(f.frame, false, 0).Y+fanMarkerPitch || from.Y > t.face(f.frame, false, 1).Y-fanMarkerPitch ||
		side.X-t.face(f.hub, false, .5).X < fanMarkerPitch {
		return nil
	}
	return append(fromFlowCoordinates([]geo.Point{side}, t.dir, false), t.branchRoute(from, end, turn, false)...)
}

func (f gridFan) install(g *layoutgraph.Graph, guard *routeWorkGuard, paths [][]*geo.Point, shared bool) error {
	if paths == nil {
		return nil
	}
	// Each branch crosses the frame wall once. Keep the heading, the
	// children and every wire outside this set in the paint checks.
	edges := f.edges
	if err := guard.add(uint64(len(g.Nodes) + len(edges)*len(g.Edges))); err != nil {
		return err
	}
	other := &layoutgraph.Graph{}
	for _, n := range g.Nodes {
		if n != f.frame {
			other.Nodes = append(other.Nodes, n)
		}
	}
	for _, e := range g.Edges {
		if !slices.Contains(edges, e) {
			other.Edges = append(other.Edges, e)
		}
	}
	env, err := stationaryFanObstacles(g, other, guard, true)
	if env == nil || err != nil {
		return err
	}
	for i, e := range edges {
		clear, err := clearHierarchyCorridor(env, e, paths[i])
		if err != nil || !clear {
			return err
		}
		// Reserve each independent lane for the remaining trials.
		if !shared {
			trial := *e
			trial.Points = paths[i]
			other.Edges = append(other.Edges, &trial)
		}
	}
	for i, e := range edges {
		e.Points = paths[i]
	}
	return nil
}

// Incoming arrowheads and different strokes need independent lanes. Run
// straight where possible. An outer child under the title can use its
// side, leaving space under the text for a middle child to turn.
func (f gridFan) separateEntries(title geo.Box, lo, hi, turn float64) [][]*geo.Point {
	paths := make([][]*geo.Point, len(f.edges))
	left, right := title.TopLeft.X, title.TopLeft.X+title.Width
	hubL, hubR := f.hub.TopLeft.X, f.hub.TopLeft.X+f.hub.Width
	for i, e := range f.edges {
		peer := f.hub.Adjacent(e)
		tip := geo.NewPoint(peer.Center().X, peer.TopLeft.Y)
		x := tip.X
		side := false
		if left <= x && x <= right {
			switch {
			case x == lo && (lo != hi || x <= f.frame.Center().X):
				tip.X, tip.Y = peer.TopLeft.X, peer.Center().Y
				x, side = (tip.X+f.frame.TopLeft.X)/2, true
				if x > left-fanCornerRadius {
					x = f.frame.TopLeft.X - fanMarkerPitch
				}
			case x == hi:
				tip.X, tip.Y = peer.TopLeft.X+peer.Width, peer.Center().Y
				wall := f.frame.TopLeft.X + f.frame.Width
				x, side = (tip.X+wall)/2, true
				if x < right+fanCornerRadius {
					x = wall + fanMarkerPitch
				}
			case x-left <= right-x:
				x = left - fanCornerRadius
			default:
				x = right + fanCornerRadius
			}
		}
		// In the overlap of the two faces, prefer a straight wire.
		// Leave space beside the heading for an inner lane to turn.
		if !side {
			a := max(hubL, peer.TopLeft.X) + fanMarkerPitch/2
			b := min(hubR, peer.TopLeft.X+peer.Width) - fanMarkerPitch/2
			if len(f.edges) > 2 && x == lo && x < left {
				b = min(b, left-fanCornerRadius-fanMarkerPitch)
			}
			if len(f.edges) > 2 && x == hi && x > right {
				a = max(a, right+fanCornerRadius+fanMarkerPitch)
			}
			if port := max(a, min(x, b)); a <= b && (port < left || port > right) {
				x, tip.X = port, port
			}
		}
		if x < hubL+fanMarkerPitch/2 {
			x = min(x, hubL-fanMarkerPitch)
		} else if x > hubR-fanMarkerPitch/2 {
			x = max(x, hubR+fanMarkerPitch)
		}
		start := geo.NewPoint(x, f.hub.TopLeft.Y+f.hub.Height)
		switch {
		case x == tip.X:
			paths[i] = []*geo.Point{start, tip}
		case math.Abs(x-tip.X) < fanMarkerPitch:
			return nil
		case side:
			paths[i] = []*geo.Point{start, geo.NewPoint(x, tip.Y), tip}
		default:
			if tip.Y-turn < fanMarkerPitch {
				return nil
			}
			paths[i] = []*geo.Point{start, geo.NewPoint(x, turn), geo.NewPoint(tip.X, turn), tip}
		}
	}
	// Nest side ports in the same order as their vertical lanes.
	for _, path := range paths {
		x := path[0].X
		if x < hubL || x > hubR {
			count, rank := 0, 0
			for _, p := range paths {
				other := p[0].X
				if x < hubL && other < hubL || x > hubR && other > hubR {
					count++
					if x < hubL && other < x || x > hubR && other > x {
						rank++
					}
				}
			}
			if float64(count)*fanMarkerPitch > f.hub.Height {
				return nil
			}
			path[0].Y = f.hub.Center().Y + (float64(rank)-float64(count-1)/2)*fanMarkerPitch
		}
	}
	for i, path := range paths {
		if x := path[0].X; x < hubL || x > hubR {
			path = append([]*geo.Point{geo.NewPoint(max(hubL, min(x, hubR)), path[0].Y)}, path...)
		}
		if f.edges[i].From != f.hub {
			slices.Reverse(path)
		}
		paths[i] = path
	}
	return paths
}
