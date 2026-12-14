package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// Keep each private path from a split to a join on one row. Without
// feedback, mirror the fan at the far end. With feedback, put the join
// below the paths and reverse the order of arrival so the elbows nest.
type pathLanes struct {
	split, join     *layoutgraph.Node
	entry, feedback *layoutgraph.Edge
	paths           [][]*layoutgraph.Edge
}

func findPathLanes(g *layoutgraph.Graph) *pathLanes {
	var p pathLanes
	out := make(map[*layoutgraph.Node][]*layoutgraph.Edge)
	in := make(map[*layoutgraph.Node]int)
	for _, e := range g.Edges {
		if e.From == e.To || e.KeepExplicit || !e.HasTargetArrow() || e.IsNestedProxy || e.IsInvisible || e.IsCurve || e.MovingIcon.Footprint != 0 ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || hasWideMarkers(e) || e.Label != nil && e.Label.PositionFixed() {
			return nil
		}
		out[e.From] = append(out[e.From], e)
		in[e.To]++
	}
	for _, s := range g.Nodes {
		if s.RigidSize || s.ForceHierarchy || s.IsInvisible || s.Sequence != nil {
			return nil
		}
		if s.IsContainer() {
			if len(g.Containers[s]) == 0 || len(s.Edges) != 0 || s.DesiredWidth != nil || s.DesiredHeight != nil || s.ShapeType() != shape.SQUARE_TYPE || s.Label != nil && s.Label.PositionFixed() {
				return nil
			}
			continue
		}
		if min(s.Width, s.Height) < 32 || len(s.Edges) == 0 || s.ShapeType() != shape.SQUARE_TYPE && s.ShapeType() != shape.QUEUE_TYPE ||
			s.Label != nil && (s.Label.Position.IsOutside() || s.Label.Position.IsBorder()) {
			return nil
		}
		if in[s] > 1 && len(out[s]) <= 1 {
			if p.join != nil {
				return nil
			}
			p.join = s
		}
		if len(out[s]) > 1 {
			if p.split != nil {
				return nil
			}
			p.split = s
		}
	}
	if p.split == nil || p.join == nil || in[p.join] != len(out[p.split]) || p.split.ShapeType() != shape.SQUARE_TYPE {
		return nil
	}
	// Follow the drawing's edge order, never map iteration order. A leaf
	// feeding the split may have a two-way link (a client requesting work).
	for _, e := range g.Edges {
		if e.To != p.split {
			continue
		}
		if e.From == p.join {
			if p.feedback != nil || e.HasSourceArrow() || e.Label != nil {
				return nil
			}
			p.feedback = e
		} else if in[e.From] == 0 && p.entry == nil {
			p.entry = e
		} else {
			return nil
		}
	}
	if p.feedback == nil && (p.join.ShapeType() != shape.SQUARE_TYPE || len(out[p.join]) != 0) {
		return nil
	}
	remaining := len(g.Edges)
	if p.entry != nil {
		remaining--
	}
	if p.feedback != nil {
		remaining--
	}
	for _, start := range out[p.split] {
		var path []*layoutgraph.Edge
		for e := start; ; {
			if e.HasSourceArrow() || remaining == 0 {
				return nil
			}
			remaining--
			path = append(path, e)
			if e.To == p.join {
				break
			}
			if in[e.To] != 1 || len(out[e.To]) != 1 {
				return nil
			}
			e = out[e.To][0]
		}
		if len(path) < 2 || p.feedback != nil && path[len(path)-1].Label != nil {
			return nil
		}
		p.paths = append(p.paths, path)
	}
	if remaining != 0 {
		return nil
	}
	return &p
}

func considerPathLanes(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	g := best.graph
	if len(g.Nodes) > 64 || len(g.Edges) > 80 || len(g.Edges) < 4 || g.IsRootHierarchy || g.IsTweenSample || g.HasFixedNode() ||
		source.Root.GridRows != nil || source.Root.GridColumns != nil || source.Root.WidthAttr != nil || source.Root.HeightAttr != nil ||
		source.Root.Direction.Value != "" && source.Root.Direction.Value != "right" || !canFinishSpacing(source) || !supportsRouteRefinements(source) {
		return best, nil
	}
	for _, n := range source.Objects {
		if n.NearKey != nil || n.Top != nil || n.Left != nil || n.GridRows != nil || n.GridColumns != nil || n.Direction.Value != "" {
			return best, nil
		}
	}
	if findPathLanes(g) == nil {
		return best, nil
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		before, err := quality.Inspect(ctx, g)
		if err != nil {
			return best, err
		}
		trial, err := engine.CloneForPlacement(ctx, g)
		if err != nil {
			return best, err
		}
		plan := findPathLanes(trial)
		if plan == nil {
			return best, nil
		}
		// Elastic stretching may have expanded 1-in/1-out intermediate lane
		// leaves to work around crossings in the incumbent layout. Restore
		// their natural dimensions before placing straight private lanes so
		// stale stretch bloat does not inflate row pitch or canvas area.
		origByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(input.graph.Nodes))
		for _, orig := range input.graph.Nodes {
			if orig != nil {
				origByID[orig.ID] = orig
			}
		}
		restoreLaneLeaf := func(n *layoutgraph.Node) {
			if n == nil || n == plan.split || n == plan.join {
				return
			}
			orig := origByID[n.ID]
			if orig == nil || orig.Width <= 0 || orig.Height <= 0 {
				return
			}
			if n.Width > orig.Width+0.5 || n.Height > orig.Height+0.5 {
				n.Width = orig.Width
				n.Height = orig.Height
				if n.FontSize != nil && orig.FontSize != nil {
					fs := *orig.FontSize
					n.FontSize = &fs
				}
				if n.Label != nil && orig.Label != nil {
					n.Label.Width = orig.Label.Width
					n.Label.Height = orig.Label.Height
				}
			}
		}
		if plan.entry != nil {
			restoreLaneLeaf(plan.entry.From)
		}
		for _, path := range plan.paths {
			for _, e := range path[:len(path)-1] {
				restoreLaneLeaf(e.To)
			}
		}
		if !plan.place(trial) {
			return best, nil
		}
		after, err := quality.Inspect(ctx, trial)
		if err != nil || after.NodeOverlaps != 0 || after.RouteObstructions != 0 || after.TextOcclusions != 0 || after.HiddenTerminals != 0 ||
			after.Crossings != 0 || after.InteriorCrossings != 0 || after.RouteLength > 1.25*before.RouteLength {
			return best, err
		}
		// Nesting the replies may cost wire and local bends. Allow that trade
		// only to eliminate crossings. Otherwise demand a shorter, simpler path.
		// A matched pair of frames can already have straight branches on
		// the other axis. At equal bends, keep the shorter compact layout.
		turns, oldTurns := countRouteBends(trial), countRouteBends(g)
		if before.InteriorCrossings == 0 && (after.RouteLength >= before.RouteLength || turns > oldTurns ||
			turns == oldTurns && !hierarchy.HasMatchedBranches(g)) {
			return best, nil
		}
		candidate, err := evaluateSeedResult(ctx, input, trial)
		if err != nil || candidate.score.area > best.score.area {
			return best, err
		}
		candidate.seed = best.seed
		return candidate, nil
	})
}

const (
	pathPadding = 34
	pathInset   = 20 // Minimum distance from a port to a corner.
	pathStep    = 24 // Separation of consecutive elbows.
)

func (p *pathLanes) measure(g *layoutgraph.Graph) (pitch, right, joinGap float64, columns []float64) {
	// Center each stage on its column and reserve a gap for any caption
	// plus the walls crossed between this stage and the preceding one.
	widths := make([]float64, len(g.Nodes))
	gaps := make([]float64, len(g.Nodes))
	previous := 0.0
	for _, path := range p.paths {
		height := 0.0
		exit := path[len(path)-1]
		joinGap = max(joinGap, pathGap(exit, false))
		for k, e := range path[:len(path)-1] {
			widths[k] = max(widths[k], e.To.Width)
			height = max(height, e.To.Height)
			gap := pathGap(e, false)
			if l := e.Label; l != nil {
				pitch = max(pitch, 2*l.Height+48)
			}
			gaps[k] = max(gaps[k], gap)
		}
		pitch = max(pitch, math.Ceil((height+previous)/2)+30)
		previous = height
	}
	split, join := p.split, p.join
	n := len(p.paths)
	// For an even split fan with feedback, a compact split hub can be just
	// shy of hosting the two innermost lanes straight off its right face,
	// which would otherwise nearly double the row pitch to clear the top and
	// bottom corners. Grow a flexible split hub modestly so those inner lanes
	// exit straight.
	if p.feedback != nil && n >= 4 && n%2 == 0 && split.DesiredHeight == nil && !split.RigidSize && !split.Shape.AspectRatio1() {
		wantH := math.Ceil(pitch + 2*pathInset)
		if wantH > split.Height && wantH <= split.Height+36 {
			split.Height = wantH
		}
	}
	// A row just outside a hub would need a tiny stub at its first
	// elbow. Open the pitch until the turn can clear the box instead.
	minHeight, maxHeight := split.Height, split.Height
	if p.feedback == nil {
		minHeight, maxHeight = min(minHeight, join.Height), max(maxHeight, join.Height)
	}
	// Work from the outside in. Widening for a closer row cannot
	// invalidate an outer row which already clears the hub.
	for delta := float64(n-1) / 2; delta > 0; delta-- {
		if delta*pitch > minHeight/2-pathInset {
			pitch = max(pitch, math.Ceil((maxHeight/2+30)/delta))
		}
	}
	if p.feedback == nil && n%2 == 0 && pitch > maxHeight {
		// Both ends turn vertically before entering their first lane.
		// The horizontal run already includes half the hub width.
		gaps[0], joinGap = 0, 0
		for _, path := range p.paths {
			gaps[0] = max(gaps[0], pathGap(path[0], true))
			joinGap = max(joinGap, pathGap(path[len(path)-1], true))
		}
	}
	if p.feedback != nil {
		widths[0] = max(widths[0], join.Width)
	}
	right = math.Round(-split.Width/2) + split.Width
	for i, w := range widths {
		if w == 0 {
			break
		}
		right += gaps[i] + w
		columns = append(columns, right-w/2)
	}
	return pitch, right, joinGap, columns
}

// The outermost row turns first so its vertical run clears all
// the inner rows. Reserve one bottom port for the common reply.
func (p *pathLanes) fan(a *layoutgraph.Node, i int, y, center, side float64) geo.Route {
	if math.Abs(y-center) <= a.Height/2-pathInset {
		return geo.Route{geo.NewPoint(a.Center().X+side*a.Width/2, y)}
	}
	px := math.Round(a.Center().X)
	py := a.TopLeft.Y
	if y > center {
		py += a.Height
		if p.feedback != nil {
			px = max(px, a.TopLeft.X+pathInset+pathStep)
		}
	}
	px += side * float64(min(i, len(p.paths)-1-i)) * pathStep
	if px > a.TopLeft.X+a.Width-pathInset || px < a.TopLeft.X+pathInset {
		return nil
	}
	return geo.Route{geo.NewPoint(px, py), geo.NewPoint(px, y)}
}
func (p *pathLanes) place(g *layoutgraph.Graph) bool {
	split, join := p.split, p.join
	n := len(p.paths)
	pitch, right, joinGap, columns := p.measure(g)
	center := float64(n-1) * pitch / 2
	put := func(s *layoutgraph.Node, x, y float64) {
		s.TopLeft = geo.NewPoint(math.Round(x-s.Width/2), math.Round(y-s.Height/2))
	}
	put(split, 0, center)
	if e := p.entry; e != nil {
		put(e.From, split.TopLeft.X-pathGap(e, false)-e.From.Width/2, center)
		e.Points = geo.Route{geo.NewPoint(e.From.TopLeft.X+e.From.Width, center), geo.NewPoint(split.TopLeft.X, center)}
	}
	if p.feedback == nil {
		put(join, right+joinGap+join.Width/2, center)
	}
	step, jy := 0.0, 0.0
	if p.feedback != nil {
		// A return track needs its own terminal with room on both sides for
		// the marker. Never grow the join or move a port into its corners.
		step = math.Min(26, math.Floor((join.Height-2*pathInset)/float64(n-1)))
		if step < pathInset {
			return false
		}
		jy = math.Round(2*center + pitch/2 + 32 + join.Height/2)
		put(join, columns[0], jy)
		// The bottom port nearest the entry is reserved for the common reply.
		replyX := split.TopLeft.X + pathInset
		p.feedback.Points = geo.Route{geo.NewPoint(join.TopLeft.X, jy), geo.NewPoint(replyX, jy), geo.NewPoint(replyX, split.TopLeft.Y+split.Height)}
	}
	for i, path := range p.paths {
		y := float64(i) * pitch
		for k, e := range path[:len(path)-1] {
			put(e.To, columns[k], y)
			a, b := e.From, e.To
			dest := geo.NewPoint(b.TopLeft.X, y)
			if k > 0 {
				e.Points = geo.Route{geo.NewPoint(a.TopLeft.X+a.Width, y), dest}
				continue
			}
			ports := p.fan(split, i, y, center, 1)
			if ports == nil {
				return false
			}
			e.Points = append(ports, dest)
		}
		back := path[len(path)-1]
		start := geo.NewPoint(back.From.TopLeft.X+back.From.Width, y)
		if p.feedback == nil {
			ports := p.fan(join, i, y, center, -1)
			if ports == nil {
				return false
			}
			slices.Reverse(ports)
			back.Points = append(geo.Route{start}, ports...)
			continue
		}
		offset := float64(n - 1 - i)
		tx := right + pathStep + pathInset + offset*step
		ty := math.Round(jy + (offset-float64(n-1)/2)*step)
		back.Points = geo.Route{start, geo.NewPoint(tx, y), geo.NewPoint(tx, ty), geo.NewPoint(join.TopLeft.X+join.Width, ty)}
	}
	fitPathFrames(g)
	return finishPathLanes(g) && pathFrameClearance(g, pathInset)
}

// Fit frames from the inside out so a nested header never consumes
// the first row. Children may share columns across frame boundaries.
func fitPathFrames(g *layoutgraph.Graph) {
	for level := len(g.Nodes); level > 0; level-- {
		for _, s := range g.Nodes {
			if !s.IsContainer() || s.Level() != level {
				continue
			}
			a, b := layoutgraph.Nodes(g.Containers[s]).BoundingBox()
			// Wrap bends shared by two descendants. On a cross-boundary
			// link reserve the part that leaves or enters the hub vertically.
			for _, e := range g.Edges {
				src, dst := e.From.IsDescendantOf(s), e.To.IsDescendantOf(s)
				last := len(e.Points) - 1
				for j := 1; j < last; j++ {
					q := e.Points[j]
					if src && dst || src && j == 1 && e.Points[0].X == q.X || dst && j == last-1 && e.Points[last].X == q.X {
						a.X, a.Y = min(a.X, q.X), min(a.Y, q.Y)
						b.X, b.Y = max(b.X, q.X), max(b.Y, q.Y)
					}
				}
			}
			header := float64(pathPadding)
			if l := s.Label; l != nil {
				l.Position = label.InsideTopCenter
				header += l.Height
				extra := max(0, math.Ceil((l.Width+24-(b.X-a.X+2*pathPadding))/2))
				a.X -= extra
				b.X += extra
			}
			s.TopLeft = geo.NewPoint(a.X-pathPadding, a.Y-header)
			s.Width, s.Height = b.X-a.X+2*pathPadding, b.Y-a.Y+header+pathPadding
		}
	}
}

func finishPathLanes(g *layoutgraph.Graph) bool {
	// A long title or turns shared inside a frame can expand it past
	// its original column. Keep a visible gutter between neighboring boxes.
	for i, a := range g.Nodes {
		for _, b := range g.Nodes[:i] {
			if a.Container == b.Container && finishBox(a.TopLeft, a.Width, a.Height).gap(finishBox(b.TopLeft, b.Width, b.Height)) < pathInset {
				return false
			}
		}
	}
	for _, e := range g.Edges {
		points := e.Points
		end := len(points) - 1
		points[0] = shape.TraceToShapeBorder(e.From.Shape, points[0], points[1])
		points[end] = shape.TraceToShapeBorder(e.To.Shape, points[end], points[end-1])
		for j := 1; j <= end; j++ {
			if math.Hypot(points[j].X-points[j-1].X, points[j].Y-points[j-1].Y) < finishMinSegment(e, j) {
				return false
			}
		}
		if l := e.Label; l != nil {
			// Keep text between the source's outermost exit wall and the
			// destination's first entry wall on the horizontal segment.
			left, right := points[0].X, points[end].X
			for _, s := range g.Nodes {
				if !s.IsContainer() {
					continue
				}
				if e.From.IsDescendantOf(s) && !e.To.IsDescendantOf(s) {
					left = max(left, s.TopLeft.X+s.Width)
				}
				if e.To.IsDescendantOf(s) && !e.From.IsDescendantOf(s) {
					right = min(right, s.TopLeft.X)
				}
			}
			if right-left < l.Width+32 {
				return false
			}
			l.Position = label.UnlockedTop
			lead := math.Abs(points[1].Y - points[0].Y)
			e.LabelPercentage = (lead + (left+right)/2 - points[0].X) / geo.Route(points).Length()
		}
	}
	return true
}

// A path may cross a frame that encloses one endpoint. Check the finished
// walls separately because widening a frame to fit its title can put a wall
// directly along a return segment without obstructing any node.
func pathFrameClearance(g *layoutgraph.Graph, margin float64) bool {
	for _, n := range g.Nodes {
		if !n.IsContainer() {
			continue
		}
		box := finishBox(n.TopLeft, n.Width, n.Height)
		for _, e := range g.Edges {
			for i := 1; i < len(e.Points); i++ {
				a, b := e.Points[i-1], e.Points[i]
				axis := 0
				if a.Y == b.Y {
					axis = 1
				} else if a.X != b.X {
					continue
				}
				at, start := runPoint(a, axis)
				_, end := runPoint(b, axis)
				if max(start, end) <= box[1-axis] || min(start, end) >= box[3-axis] {
					continue
				}
				if min(math.Abs(at-box[axis]), math.Abs(at-box[axis+2])) < margin {
					return false
				}
			}
		}
	}
	return true
}

func pathGap(e *layoutgraph.Edge, turn bool) float64 {
	gap := float64(linkedNodeGap)
	if turn {
		gap = 28
	}
	if e.Label != nil {
		gap = max(gap, e.Label.Width+44)
	}
	for c := e.From.Container; c != nil && !e.To.IsDescendantOf(c); c = c.Container {
		gap += pathPadding
	}
	for c := e.To.Container; c != nil && !e.From.IsDescendantOf(c); c = c.Container {
		gap += pathPadding
	}
	return gap
}
