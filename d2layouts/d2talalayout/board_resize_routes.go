package d2talalayout

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// routeResizeBoard keeps the preceding board's wires and captions on a proposed
// placement. Only connections that lose an attachment or acquire an obstruction
// need the router. Work on a private graph until the whole board is ready.
func routeResizeBoard(ctx context.Context, previous, current *d2graph.Graph, plan map[*d2graph.Object]*geo.Box) bool {
	ref := newResizeReference(ctx, previous)
	if ref == nil {
		return false
	}
	solver := newResizeSolver(ctx, previous)
	if solver == nil {
		return false
	}
	poses, nodeLabels, nodeIcons, ok := solver.solve(ctx, ref, current, plan, nil, nil)
	if !ok {
		return false
	}
	applyResizeSample(current, plan, nodeLabels, nodeIcons, poses)
	return true
}

// Translating and inspecting each immutable endpoint once bounds the work per
// sample to the candidate placement and the affected wires.
type resizeReference struct {
	edges    map[string]*d2graph.Edge
	nodes    map[layoutgraph.EntityID]*layoutgraph.Node
	lanes    map[layoutgraph.EntityID]*layoutgraph.Edge
	baseline *quality.LoopInspection
}

func newResizeReference(ctx context.Context, g *d2graph.Graph) *resizeReference {
	before := layoutgraph.NewGraph()
	if _, err := translateGraph(ctx, g, before, true); err != nil {
		return nil
	}
	ref := &resizeReference{
		edges: continuityEdges(g),
		nodes: make(map[layoutgraph.EntityID]*layoutgraph.Node, len(before.Nodes)),
		lanes: make(map[layoutgraph.EntityID]*layoutgraph.Edge, len(before.Edges)),
	}
	for _, n := range before.Nodes {
		ref.nodes[n.ID] = n
	}
	for _, e := range before.Edges {
		if e.IsCurve {
			return nil
		}
		ref.lanes[e.ID] = e
	}
	if len(before.Edges) > 0 || len(before.Nodes) > 1 {
		var err error
		ref.baseline, err = quality.InspectLoopClearance(ctx, before)
		if err != nil {
			return nil
		}
	}
	return ref
}

// resizeSolver reuses a single translated layoutgraph across all interstitial
// frames of a resize transition instead of re-translating d2graph -> layoutgraph
// twice per frame. Because sameResizeContent and sameResizeWire already proved
// identical structure, shapes, labels and arrows across the track, only node
// boxes, visibility, and edge geometry vary per sample.
type resizeSolver struct {
	trial         *layoutgraph.Graph
	nodesByAbsID  map[string]*layoutgraph.Node
	edgesByAbsID  map[string]*layoutgraph.Edge
	absIDByEdgeID map[layoutgraph.EntityID]string
	baseNodeInvis map[layoutgraph.EntityID]bool
	baseEdgeInvis map[layoutgraph.EntityID]bool
	reversedEdge  map[layoutgraph.EntityID]bool
}

func newResizeSolver(ctx context.Context, template *d2graph.Graph) *resizeSolver {
	trial := layoutgraph.NewGraph()
	bindings, err := translateGraph(ctx, template, trial, true)
	if err != nil {
		return nil
	}
	s := &resizeSolver{
		trial:         trial,
		nodesByAbsID:  make(map[string]*layoutgraph.Node, len(trial.Nodes)),
		edgesByAbsID:  make(map[string]*layoutgraph.Edge, len(trial.Edges)),
		absIDByEdgeID: make(map[layoutgraph.EntityID]string, len(trial.Edges)),
		baseNodeInvis: make(map[layoutgraph.EntityID]bool, len(trial.Nodes)),
		baseEdgeInvis: make(map[layoutgraph.EntityID]bool, len(trial.Edges)),
		reversedEdge:  make(map[layoutgraph.EntityID]bool, len(trial.Edges)),
	}
	for _, n := range trial.Nodes {
		if n.D2ID == nil {
			return nil
		}
		s.nodesByAbsID[*n.D2ID] = n
		s.baseNodeInvis[n.ID] = n.IsInvisible
	}
	for _, e := range trial.Edges {
		if e.IsCurve || e.D2ID == nil {
			return nil
		}
		s.edgesByAbsID[*e.D2ID] = e
		s.absIDByEdgeID[e.ID] = *e.D2ID
		s.baseEdgeInvis[e.ID] = e.IsInvisible
	}
	for _, e := range template.Edges {
		if id, ok := bindings.edgeIDs[e]; ok {
			if e.SrcArrow && !e.DstArrow {
				s.reversedEdge[id] = true
			}
			if e.Attributes.LabelPosition != nil {
				if le := s.edgesByAbsID[e.AbsID()]; le != nil && le.Label != nil {
					le.Label.FixPosition()
				}
			}
		}
	}
	return s
}

type resizeEdgeSnapshot struct {
	edge layoutgraph.Edge
	from layoutgraph.Node
	to   layoutgraph.Node
}

func snapshotResizeEdge(e *layoutgraph.Edge) *resizeEdgeSnapshot {
	pts := make([]*geo.Point, len(e.Points))
	for i, p := range e.Points {
		pts[i] = p.Copy()
	}
	snap := &resizeEdgeSnapshot{
		edge: *e,
		from: layoutgraph.Node{Box: *e.From.Box.Copy()},
		to:   layoutgraph.Node{Box: *e.To.Box.Copy()},
	}
	snap.edge.From = &snap.from
	if e.IsLoop() {
		snap.edge.To = &snap.from
	} else {
		snap.edge.To = &snap.to
	}
	snap.edge.Points = pts
	return snap
}

func (snap *resizeEdgeSnapshot) asEdge() *layoutgraph.Edge { return &snap.edge }

func (s *resizeSolver) loadBoxes(ref *resizeReference, current *d2graph.Graph, plan map[*d2graph.Object]*geo.Box, anchors map[string]*d2graph.Object) (map[string]*string, map[string]*string, bool) {
	nodeLabels := make(map[string]*string, len(current.Objects))
	nodeIcons := make(map[string]*string, len(current.Objects))
	for _, o := range current.Objects {
		id := o.AbsID()
		n := s.nodesByAbsID[id]
		if n == nil {
			return nil, nil, false
		}
		old := ref.nodes[n.ID]
		b := plan[o]
		if old == nil || b == nil || !boardLeafPoint(b.TopLeft) || !boardLeafDimension(b.Width) || !boardLeafDimension(b.Height) ||
			b.TopLeft.X+b.Width > limits.MaxGraphSize || b.TopLeft.Y+b.Height > limits.MaxGraphSize {
			return nil, nil, false
		}
		n.Box = *b.Copy()
		n.IsInvisible = s.baseNodeInvis[n.ID] || continuityHidden(o.Style)
		if n.Label != nil && old.Label != nil {
			n.Label.Position = old.Label.Position
		}
		if n.Icon != nil && old.Icon != nil {
			n.Icon.Position = old.Icon.Position
		}
		if anchor := anchors[id]; anchor != nil {
			if n.Label != nil && anchor.LabelPosition != nil {
				n.Label.Position = label.FromString(*anchor.LabelPosition)
			}
			if n.Icon != nil && anchor.IconPosition != nil {
				n.Icon.Position = label.FromString(*anchor.IconPosition)
			}
		}
		if n.Label != nil {
			nodeLabels[id] = new(n.Label.Position.String())
		}
		if n.Icon != nil {
			nodeIcons[id] = new(n.Icon.Position.String())
		}
	}
	return nodeLabels, nodeIcons, true
}

func (s *resizeSolver) solve(
	ctx context.Context,
	ref *resizeReference,
	current *d2graph.Graph,
	plan map[*d2graph.Object]*geo.Box,
	anchors map[string]*d2graph.Object,
	detours map[layoutgraph.EntityID]*resizeEdgeSnapshot,
) (map[string]resizeWirePose, map[string]*string, map[string]*string, bool) {
	if ctx.Err() != nil {
		return nil, nil, nil, false
	}
	nodeLabels, nodeIcons, ok := s.loadBoxes(ref, current, plan, anchors)
	if !ok {
		return nil, nil, nil, false
	}
	edgesByAbsID := continuityEdges(current)
	needsRoute := make(map[layoutgraph.EntityID]bool)
	unplaced := make(map[*layoutgraph.Edge]bool)
	changedLabels := make(map[layoutgraph.EntityID]bool)
	for _, e := range s.trial.Edges {
		old := ref.lanes[e.ID]
		if e.IsCurve || old == nil || len(old.Points) < 2 {
			return nil, nil, nil, false
		}
		absID := s.absIDByEdgeID[e.ID]
		original := ref.edges[absID]
		currEdge := edgesByAbsID[absID]
		if original == nil || currEdge == nil {
			return nil, nil, nil, false
		}
		e.IsInvisible = s.baseEdgeInvis[e.ID] || continuityHidden(currEdge.Style)
		e.IsCurve = false
		if e.Label != nil && old.Label != nil {
			e.Label.Position, e.LabelPercentage = old.Label.Position, old.LabelPercentage
		}
		if route := resizeBoardWire(old, e); route != nil {
			e.Points = route
			if resizeBoardLabel(old, e) {
				changedLabels[e.ID] = true
			}
		} else {
			needsRoute[e.ID] = true
			// A stale route from another frame is unrelated to this trial.
			// Inspect the scene without this wire until routed.
			unplaced[e] = e.IsInvisible
			e.IsInvisible = true
		}
	}

	if len(s.trial.Edges) != 0 || len(s.trial.Nodes) > 1 {
		baseline := ref.baseline
		candidate, ok := clearResizeLabels(ctx, s.trial, baseline, changedLabels)
		obstacles := make(map[layoutgraph.EntityID][]geo.Box)
		if !ok || candidate.HasNewNodeOverlap(baseline) || !candidate.CollectObstructedRoutes(baseline, needsRoute, nil, obstacles) {
			return nil, nil, nil, false
		}
		// An obstruction in one segment does not invalidate the corridor
		// on the other side of the drawing. Bypass the obstructed interval
		// locally before handing unresolved attachments to the native router.
		repaired := false
		for _, edge := range s.trial.Edges {
			boxes := obstacles[edge.ID]
			if len(boxes) == 0 || len(boxes) > 8 || len(edge.Points) > 128 {
				continue
			}
			if len(boxes) > 1 {
				sort.Slice(boxes, func(i, j int) bool {
					a, b := boxes[i], boxes[j]
					if n := a.TopLeft.Compare(b.TopLeft); n != 0 {
						return n < 0
					}
					if a.Width != b.Width {
						return cmp.Less(a.Width, b.Width)
					}
					return cmp.Less(a.Height, b.Height)
				})
			}
			for _, box := range boxes {
				if detour := bypassResizeBox(edge.Points, box); detour != nil {
					edge.Points = detour
					repaired = true
				}
			}
		}
		if repaired {
			candidate, ok = clearResizeLabels(ctx, s.trial, baseline, changedLabels)
			clear(needsRoute)
			if !ok || !candidate.CollectObstructedRoutes(baseline, needsRoute, nil, nil) {
				return nil, nil, nil, false
			}
		}
		for edge, invisible := range unplaced {
			needsRoute[edge.ID] = true
			edge.IsInvisible = invisible
		}

		// Clear cached detours for any wire that returned to its clean held corridor.
		if detours != nil {
			for id := range detours {
				if !needsRoute[id] {
					delete(detours, id)
				}
			}
		}

		// Before invoking TALA's visibility-graph router, try carrying the
		// previous frame's clean detour for edges whose held corridor is still
		// blocked. This avoids redundant OVG routing across adjacent 60fps frames
		// while still snapping back to the held corridor as soon as it clears.
		if len(needsRoute) != 0 && len(detours) != 0 {
			carried := false
			savedPoints := make(map[layoutgraph.EntityID][]*geo.Point)
			for _, e := range s.trial.Edges {
				if !needsRoute[e.ID] {
					continue
				}
				snap := detours[e.ID]
				if snap == nil {
					continue
				}
				if route := resizeBoardWire(snap.asEdge(), e); route != nil {
					savedPoints[e.ID] = e.Points
					e.Points = route
					carried = true
				}
			}
			if carried {
				// Hide still-unplaced edges that had no detour while inspecting.
				tempHidden := make(map[*layoutgraph.Edge]bool)
				for edge := range unplaced {
					if savedPoints[edge.ID] == nil {
						tempHidden[edge] = edge.IsInvisible
						edge.IsInvisible = true
					}
				}
				candidate, ok = clearResizeLabels(ctx, s.trial, baseline, changedLabels)
				stillNeeds := make(map[layoutgraph.EntityID]bool)
				if !ok || !candidate.CollectObstructedRoutes(baseline, stillNeeds, nil, nil) {
					return nil, nil, nil, false
				}
				for edge, invisible := range tempHidden {
					stillNeeds[edge.ID] = true
					edge.IsInvisible = invisible
				}
				for id := range needsRoute {
					if savedPoints[id] == nil {
						stillNeeds[id] = true
					}
				}
				needsRoute = stillNeeds
			}
		}

		if len(needsRoute) != 0 {
			var changed []*layoutgraph.Edge
			for _, e := range s.trial.Edges {
				if needsRoute[e.ID] {
					changed = append(changed, e)
				}
			}
			if err := routing.RouteEdges(ctx, s.trial, changed); err != nil {
				return nil, nil, nil, false
			}
			// A replacement lane can pass through a caption on a different
			// edge. Label placement must see those final lanes as obstacles.
			if _, ok := clearResizeLabels(ctx, s.trial, baseline, changedLabels); !ok {
				return nil, nil, nil, false
			}
			if detours != nil {
				for _, e := range changed {
					if len(e.Points) >= 2 && !e.IsCurve {
						detours[e.ID] = snapshotResizeEdge(e)
					}
				}
			}
		}
	}

	poses := s.extractPoses(ctx, ref, edgesByAbsID, needsRoute, changedLabels)
	if poses == nil {
		return nil, nil, nil, false
	}
	return poses, nodeLabels, nodeIcons, true
}

// repairHybridLabels verifies and repairs edge captions on a frame that combines
// forward routes from one endpoint-pair group with backward routes from another.
func (s *resizeSolver) repairHybridLabels(
	ctx context.Context,
	baseline *quality.LoopInspection,
	ref *resizeReference,
	current *d2graph.Graph,
	plan map[*d2graph.Object]*geo.Box,
	anchors map[string]*d2graph.Object,
	poses map[string]resizeWirePose,
) bool {
	if baseline == nil || len(s.trial.Edges) == 0 {
		return true
	}
	if _, _, ok := s.loadBoxes(ref, current, plan, anchors); !ok {
		return false
	}
	edgesByAbsID := continuityEdges(current)
	for _, e := range s.trial.Edges {
		absID := s.absIDByEdgeID[e.ID]
		pose, ok := poses[absID]
		if !ok || len(pose.route) < 2 {
			return false
		}
		currEdge := edgesByAbsID[absID]
		e.IsInvisible = s.baseEdgeInvis[e.ID] || continuityHidden(currEdge.Style)
		e.IsCurve = false
		pts := make([]*geo.Point, len(pose.route))
		if s.reversedEdge[e.ID] {
			for i, p := range pose.route {
				pts[len(pose.route)-1-i] = p.Copy()
			}
		} else {
			for i, p := range pose.route {
				pts[i] = p.Copy()
			}
		}
		e.Points = pts
		if e.Label != nil && pose.label != nil {
			pos := label.FromString(*pose.label)
			pct := 0.5
			if pose.percentage != nil {
				pct = *pose.percentage
			}
			if s.reversedEdge[e.ID] {
				pos = pos.Mirrored()
				pct = 1 - pct
			}
			e.Label.Position, e.LabelPercentage = pos, pct
		}
	}
	changedLabels := make(map[layoutgraph.EntityID]bool)
	if _, ok := clearResizeLabels(ctx, s.trial, baseline, changedLabels); !ok {
		return false
	}
	for _, e := range s.trial.Edges {
		if !changedLabels[e.ID] || e.Label == nil {
			continue
		}
		absID := s.absIDByEdgeID[e.ID]
		pose := poses[absID]
		pos, pct := e.Label.Position, e.LabelPercentage
		if s.reversedEdge[e.ID] {
			pos = pos.Mirrored()
			pct = 1 - pct
		}
		pose.label = new(pos.String())
		pose.percentage = new(pct)
		poses[absID] = pose
	}
	return true
}

func (s *resizeSolver) extractPoses(
	ctx context.Context,
	ref *resizeReference,
	edgesByAbsID map[string]*d2graph.Edge,
	needsRoute, changedLabels map[layoutgraph.EntityID]bool,
) map[string]resizeWirePose {
	poses := make(map[string]resizeWirePose, len(s.trial.Edges))
	for _, result := range s.trial.Edges {
		if ctx.Err() != nil {
			return nil
		}
		if err := validateResultEdge(ctx, result); err != nil {
			return nil
		}
		absID := s.absIDByEdgeID[result.ID]
		currEdge := edgesByAbsID[absID]
		if currEdge == nil {
			return nil
		}
		reversed := s.reversedEdge[result.ID]
		route := make([]*geo.Point, 0, len(result.Points))
		for i := range result.Points {
			idx := i
			if reversed {
				idx = len(result.Points) - 1 - i
			}
			pt := result.Points[idx]
			if !result.IsCurve && len(route) > 0 && pt.Equals(route[len(route)-1]) {
				continue
			}
			route = append(route, pt.Copy())
		}
		route = distinctResizePoints(route)
		if len(route) < 2 {
			return nil
		}

		var lblPos *string
		var lblPct *float64
		if result.Label != nil && result.Label.StaticIcon.Position == label.Unset {
			if !needsRoute[result.ID] && !changedLabels[result.ID] {
				// Reversing a source-only arrow for layout mirrors its label percentage.
				// Preserve the original value (including nil) on a carried wire.
				old := ref.edges[absID]
				if old.LabelPosition != nil {
					lblPos = new(*old.LabelPosition)
				}
				if old.LabelPercentage != nil {
					lblPct = new(*old.LabelPercentage)
				}
			} else {
				pos, pct := result.Label.Position, result.LabelPercentage
				if reversed {
					pos = pos.Mirrored()
					pct = 1 - pct
				}
				lblPos = new(pos.String())
				lblPct = new(pct)
			}
		}
		pose, ok := buildResizeWirePose(currEdge, route, lblPos, lblPct)
		if !ok {
			return nil
		}
		poses[absID] = pose
	}
	return poses
}

func applyResizeSample(
	current *d2graph.Graph,
	plan map[*d2graph.Object]*geo.Box,
	nodeLabels, nodeIcons map[string]*string,
	poses map[string]resizeWirePose,
) {
	for _, o := range current.Objects {
		id := o.AbsID()
		o.Box = plan[o]
		if pos := nodeLabels[id]; pos != nil {
			o.LabelPosition = new(*pos)
		}
		if pos := nodeIcons[id]; pos != nil {
			o.IconPosition = new(*pos)
		}
	}
	for _, e := range current.Edges {
		pose := poses[e.AbsID()]
		e.Route = pose.route
		e.IsCurve = false
		e.LabelPosition = pose.label
		e.LabelPercentage = pose.percentage
	}
}

func clearResizeLabels(ctx context.Context, trial *layoutgraph.Graph, baseline *quality.LoopInspection, changed map[layoutgraph.EntityID]bool) (*quality.LoopInspection, bool) {
	scene, err := quality.InspectRouteClearance(ctx, trial)
	obscured := make(map[layoutgraph.EntityID]bool)
	if err != nil || !scene.CollectObstructedRoutes(baseline, nil, obscured, nil) {
		return nil, false
	}
	if len(obscured) == 0 {
		return scene, true
	}
	var labels []*layoutgraph.Edge
	for _, e := range trial.Edges {
		if obscured[e.ID] && e.Label != nil && !e.Label.PositionFixed() {
			changed[e.ID] = true
			labels = append(labels, e)
		}
	}
	if len(labels) == 0 {
		return scene, true
	}
	if err := labeling.PlaceNewEdges(ctx, trial, labels); err != nil {
		return nil, false
	}
	scene, err = quality.InspectRouteClearance(ctx, trial)
	return scene, err == nil
}

// The render target stores float32 coordinates truncated to three decimals.
// A disappearing elbow can survive double arithmetic yet become precisely
// the preceding vertex on export. Remove only those indistinguishable legs.
func distinctResizePoints(route []*geo.Point) []*geo.Point {
	out := route[:0]
	var previous geo.Point
	for _, p := range route {
		rendered := *p
		rendered.TruncateDecimals()
		rendered.TruncateFloat32()
		if len(out) != 0 && rendered == previous {
			continue
		}
		out = append(out, p)
		previous = rendered
	}
	return out
}

// Preserve the old interior lanes. A rigid translation applies even to traced
// silhouettes and table row ports. For independently moving ends only adjust
// the first and last runs, and leave unsupported attachments to native routing.
func resizeBoardWire(old, current *layoutgraph.Edge) []*geo.Point {
	route := old.Points
	last := len(route) - 1
	port := func(a, b *layoutgraph.Node, p, next *geo.Point) *geo.Point {
		x, y := p.X+(b.TopLeft.X-a.TopLeft.X), p.Y+(b.TopLeft.Y-a.TopLeft.Y)
		if a.Width == b.Width && a.Height == b.Height {
			return geo.NewPoint(x, y)
		}
		if !resizeBoardFlatFace(b) || old.HasTableColumn() {
			return nil
		}
		// An unchanged lane on the same flat face stays put as the shape
		// grows. For a shrinking face, keep the port strictly on its span.
		if p.Y == next.Y {
			delta := p.X - a.TopLeft.X
			if math.Abs(delta-a.Width) <= 1 && next.X > p.X {
				x += b.Width - a.Width
			} else if math.Abs(delta) > 1 || next.X >= p.X {
				return nil
			}
			y = max(b.TopLeft.Y, min(b.TopLeft.Y+b.Height, y))
		} else if p.X == next.X {
			delta := p.Y - a.TopLeft.Y
			if math.Abs(delta-a.Height) <= 1 && next.Y > p.Y {
				y += b.Height - a.Height
			} else if math.Abs(delta) > 1 || next.Y >= p.Y {
				return nil
			}
			x = max(b.TopLeft.X, min(b.TopLeft.X+b.Width, x))
		} else {
			return nil
		}
		return geo.NewPoint(x, y)
	}
	start := port(old.From, current.From, route[0], route[1])
	end := port(old.To, current.To, route[last], route[last-1])
	if start == nil || end == nil {
		return nil
	}
	dx, dy := start.X-route[0].X, start.Y-route[0].Y
	if dx == end.X-route[last].X && dy == end.Y-route[last].Y {
		return translatedBoardRoute(route, dx, dy)
	}
	if old.IsLoop() {
		return nil
	}
	// When both endpoint boxes travel together, carry the interior corridor
	// by their shared displacement. Only the remaining relative motion
	// belongs in the two approaches.
	shared := func(a, b float64) float64 {
		if a > 0 && b > 0 {
			return min(a, b)
		}
		if a < 0 && b < 0 {
			return max(a, b)
		}
		return 0
	}
	out := translatedBoardRoute(route, shared(dx, end.X-route[last].X), shared(dy, end.Y-route[last].Y))
	out[0], out[last] = start, end
	if last == 2 {
		// The growing endpoint can swallow the first elbow. The remaining
		// rail then ends on the adjacent face, on exactly the same lane.
		if p := resizeBoardCoveredElbow(current.From, start, end, route[0], route[1], route[2]); p != nil {
			return []*geo.Point{p, end}
		}
		if p := resizeBoardCoveredElbow(current.To, end, start, route[2], route[1], route[0]); p != nil {
			return []*geo.Point{start, p}
		}
	}
	if last == 1 && !old.HasTableColumn() {
		// The attached ports above include rigidly translated silhouettes. Keep
		// the original approach directions as the boxes slide apart. Reciprocal
		// connections bend at opposite thirds.
		if route[0].X == route[1].X && start.X != end.X && (end.Y-start.Y)*(route[1].Y-route[0].Y) > 0 {
			y := start.Y + (end.Y-start.Y)/3
			return []*geo.Point{start, geo.NewPoint(start.X, y), geo.NewPoint(end.X, y), end}
		}
		if route[0].Y == route[1].Y && start.Y != end.Y && (end.X-start.X)*(route[1].X-route[0].X) > 0 {
			x := start.X + (end.X-start.X)/3
			return []*geo.Point{start, geo.NewPoint(x, start.Y), geo.NewPoint(x, end.Y), end}
		}
	}
	if last == 3 {
		// A transverse run between parallel approaches can shrink to zero
		// and grow on its other side as the two ports pass into alignment.
		// Keep both port directions and the old fraction along the channel.
		if route[0].X == route[1].X && route[2].X == route[3].X && route[1].Y == route[2].Y &&
			(route[1].Y-route[0].Y)*(route[3].Y-route[2].Y) > 0 && (end.Y-start.Y)*(route[3].Y-route[0].Y) > 0 {
			if start.X == end.X {
				return []*geo.Point{start, end}
			}
			y := start.Y + (end.Y-start.Y)*(route[1].Y-route[0].Y)/(route[3].Y-route[0].Y)
			return []*geo.Point{start, geo.NewPoint(start.X, y), geo.NewPoint(end.X, y), end}
		}
		if route[0].Y == route[1].Y && route[2].Y == route[3].Y && route[1].X == route[2].X &&
			(route[1].X-route[0].X)*(route[3].X-route[2].X) > 0 && (end.X-start.X)*(route[3].X-route[0].X) > 0 {
			if start.Y == end.Y {
				return []*geo.Point{start, end}
			}
			x := start.X + (end.X-start.X)*(route[1].X-route[0].X)/(route[3].X-route[0].X)
			return []*geo.Point{start, geo.NewPoint(x, start.Y), geo.NewPoint(x, end.Y), end}
		}
	}
	if last > 1 {
		if route[0].X == route[1].X {
			out[1].X = start.X
		} else if route[0].Y == route[1].Y {
			out[1].Y = start.Y
		} else {
			return nil
		}
		if route[last].X == route[last-1].X {
			out[last-1].X = end.X
		} else if route[last].Y == route[last-1].Y {
			out[last-1].Y = end.Y
		} else {
			return nil
		}
	}
	for i := 1; i <= last; i++ {
		ox, oy := route[i].X-route[i-1].X, route[i].Y-route[i-1].Y
		x, y := out[i].X-out[i-1].X, out[i].Y-out[i-1].Y
		if ox == 0 && x == 0 && y*oy > 0 || oy == 0 && y == 0 && x*ox > 0 {
			continue
		}
		return nil
	}
	return out
}

func resizeBoardFlatFace(n *layoutgraph.Node) bool {
	return !n.Is3D && !n.IsMultiple && (n.ShapeType() == shape.SQUARE_TYPE || n.ShapeType() == shape.REAL_SQUARE_TYPE)
}

// If the original first run has disappeared inside this box, move the tip
// around the corner onto the remaining orthogonal run.
func resizeBoardCoveredElbow(n *layoutgraph.Node, tip, other, oldTip, bend, oldOther *geo.Point) *geo.Point {
	if !resizeBoardFlatFace(n) {
		return nil
	}
	if oldTip.Y == bend.Y && bend.X == oldOther.X && (other.X-tip.X)*(bend.X-oldTip.X) <= 0 && other.X >= n.TopLeft.X && other.X <= n.TopLeft.X+n.Width {
		if oldOther.Y > bend.Y && other.Y > n.TopLeft.Y+n.Height {
			return geo.NewPoint(other.X, n.TopLeft.Y+n.Height)
		}
		if oldOther.Y < bend.Y && other.Y < n.TopLeft.Y {
			return geo.NewPoint(other.X, n.TopLeft.Y)
		}
	}
	if oldTip.X == bend.X && bend.Y == oldOther.Y && (other.Y-tip.Y)*(bend.Y-oldTip.Y) <= 0 && other.Y >= n.TopLeft.Y && other.Y <= n.TopLeft.Y+n.Height {
		if oldOther.X > bend.X && other.X > n.TopLeft.X+n.Width {
			return geo.NewPoint(n.TopLeft.X+n.Width, other.Y)
		}
		if oldOther.X < bend.X && other.X < n.TopLeft.X {
			return geo.NewPoint(n.TopLeft.X, other.Y)
		}
	}
	return nil
}

// When a straight wire gains bends, its old arclength percentage can land on
// a transverse run and put the caption on the opposite side of the drawing.
// Keep its original side and longitudinal position on the parallel approach.
func resizeBoardLabel(old, edge *layoutgraph.Edge) bool {
	if old.Label == nil || edge.Label == nil || edge.Label.PositionFixed() || len(old.Points) != 2 || len(edge.Points) != 4 {
		return false
	}
	// The two approach runs divide the old straight line in the same
	// order. Count the newly inserted crosswise run only for a caption
	// that belonged beyond its bend.
	p := edge.Points
	first := math.Hypot(p[1].X-p[0].X, p[1].Y-p[0].Y)
	cross := math.Hypot(p[2].X-p[1].X, p[2].Y-p[1].Y)
	last := math.Hypot(p[3].X-p[2].X, p[3].Y-p[2].Y)
	position, fraction := old.Label.Position, old.LabelPercentage
	switch position {
	case label.OutsideTopLeft, label.InsideMiddleLeft, label.OutsideBottomLeft:
		fraction = label.LEFT_LABEL_POSITION
	case label.OutsideTopCenter, label.InsideMiddleCenter, label.OutsideBottomCenter:
		fraction = label.CENTER_LABEL_POSITION
	case label.OutsideTopRight, label.InsideMiddleRight, label.OutsideBottomRight:
		fraction = label.RIGHT_LABEL_POSITION
	}
	switch position {
	case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
		position = label.UnlockedTop
	case label.InsideMiddleLeft, label.InsideMiddleCenter, label.InsideMiddleRight:
		position = label.UnlockedMiddle
	case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
		position = label.UnlockedBottom
	}
	if !position.IsUnlocked() {
		return false
	}
	edge.Label.Position = position
	along := (first + last) * fraction
	if along > first {
		along += cross
	}
	edge.LabelPercentage = along / (first + cross + last)
	return true
}

func sameResizePoints(a, b []*geo.Point) bool {
	return slices.EqualFunc(a, b, (*geo.Point).Equals)
}
