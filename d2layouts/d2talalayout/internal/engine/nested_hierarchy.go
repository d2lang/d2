package engine

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// HasNestedHierarchy reports whether a compound scope has requested or already
// selected layered placement, or has a staggered fan of matching frames.
func HasNestedHierarchy(graph *layoutgraph.Graph) bool {
	if len(graph.Nodes) > 128 || len(graph.Edges) > 256 || len(graph.Containers) <= 1 {
		return false
	}
	if graph.IsRootHierarchy {
		return true
	}
	for _, n := range graph.Nodes {
		if n.IsContainer() && (n.ForceHierarchy || n.Hierarchy != nil) {
			return true
		}
	}
	return hierarchy.HasStaggeredFan(graph)
}

// NestedHierarchyCandidate evaluates the containment tree on a private graph.
// The caller must refuse authored nears first: every near and cluster in a
// scope that is laid out again is taken for one the ordinary placement
// derived, and dropped. Align, and the report that lining up moved a block,
// are those of hierarchy.PlaceNested.
func NestedHierarchyCandidate(ctx context.Context, graph *layoutgraph.Graph, order map[layoutgraph.EntityID]int, align bool) (*layoutgraph.Graph, bool, error) {
	if !HasNestedHierarchy(graph) {
		return graph, false, nil
	}
	// Nears and clusters do not stop the route: PlaceNested drops those of
	// the scopes it lays out again. A step of a row stops it anywhere in the
	// drawing; the bound placement (BoundHierarchyCandidate) takes rows and
	// moves each as one block.
	for _, n := range graph.Nodes {
		if n.FixedTopLeft != nil || n.Sequence != nil || n.IsInvisible || (n.IsContainer() && n.ShapeType() != shape.SQUARE_TYPE && n.ShapeType() != "") {
			return graph, false, nil
		}
	}
	candidate, err := cloneGraphForPlacement(ctx, graph)
	if err != nil {
		return nil, false, err
	}
	// The graph of a finished layout is a clone, which keeps no loop extents.
	// Measure them, as the layout pipeline does before placement, so the
	// nested placement keeps room for the loops. Every route is redrawn below.
	loops.ComputeOffsets(candidate)
	headers := make(map[*layoutgraph.Node]bool)
	changed, aligned, err := hierarchy.PlaceNested(ctx, candidate, order, headers, align)
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return graph, false, nil
	}
	if err := reroutePlaced(ctx, candidate); err != nil {
		return nil, false, err
	}
	if err := routeNestedChannels(ctx, candidate, headers); err != nil {
		return nil, false, err
	}
	if err := routing.SeparateHierarchyTracks(ctx, candidate); err != nil {
		return nil, false, err
	}
	if err := routing.PreferNestedHeaders(ctx, candidate, headers); err != nil {
		return nil, false, err
	}
	candidate, err = rerouteOccludedContainerTitles(ctx, candidate, headers)
	if err != nil {
		return nil, false, err
	}
	placement.Normalize(candidate)
	return candidate, aligned, nil
}

// HasBoundScopes reports whether the drawing has a scope that shape: hierarchy
// asks to rank and the ranking of single shapes left unranked
// (hierarchy.BoundScopes), in a diagram small enough for nested placement.
func HasBoundScopes(graph *layoutgraph.Graph) bool {
	if len(graph.Nodes) > 128 || len(graph.Edges) > 256 {
		return false
	}
	return len(hierarchy.BoundScopes(graph)) > 0
}

// BoundRanks returns the connections that the scopes of HasBoundScopes rank,
// or nil when there are none.
func BoundRanks(graph *layoutgraph.Graph) *hierarchy.Ranks {
	if len(graph.Nodes) > 128 || len(graph.Edges) > 256 {
		return nil
	}
	return hierarchy.BoundRanks(graph)
}

// BoundHierarchyCandidate ranks the scopes of HasBoundScopes on a private
// graph (hierarchy.PlaceBound) and routes the drawing again. It is the
// placement of those scopes, not a trial. order and authored are those of
// hierarchy.PlaceBound. It returns graph itself when there is nothing to rank.
func BoundHierarchyCandidate(ctx context.Context, graph *layoutgraph.Graph, order map[layoutgraph.EntityID]int, authored map[layoutgraph.EntityID]layoutgraph.EntityID, align bool) (*layoutgraph.Graph, bool, error) {
	if !HasBoundScopes(graph) {
		return graph, false, nil
	}
	candidate, err := cloneGraphForPlacement(ctx, graph)
	if err != nil {
		return nil, false, err
	}
	loops.ComputeOffsets(candidate)
	headers := make(map[*layoutgraph.Node]bool)
	changed, aligned, err := hierarchy.PlaceBound(ctx, candidate, order, authored, headers, align)
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return graph, false, nil
	}
	if err := reroutePlaced(ctx, candidate); err != nil {
		return nil, false, err
	}
	if err := routeNestedChannels(ctx, candidate, headers); err != nil {
		return nil, false, err
	}
	if err := routing.SeparateHierarchyTracks(ctx, candidate); err != nil {
		return nil, false, err
	}
	if err := routing.PreferNestedHeaders(ctx, candidate, headers); err != nil {
		return nil, false, err
	}
	candidate, err = rerouteOccludedContainerTitles(ctx, candidate, headers)
	if err != nil {
		return nil, false, err
	}
	// A shape with a fixed position stands where it was written, so a drawing
	// with one keeps its coordinates (Normalize would take the padding of the
	// placement off again).
	if !candidate.HasFixedNode() {
		placement.Normalize(candidate)
	}
	return candidate, aligned, nil
}

// rerouteOccludedContainerTitles retries routing only edges that slice through
// a placed container title (for example, a narrow container whose wide title
// spans both top and bottom faces while external flows enter from both ends).
// It runs only when quality.Inspect reports TextOcclusions > 0 and keeps the
// trial only when it strictly lowers TextOcclusions without introducing any
// overlap, obstruction, hidden terminal, or crossing regression.
func rerouteOccludedContainerTitles(ctx context.Context, candidate *layoutgraph.Graph, headers map[*layoutgraph.Node]bool) (*layoutgraph.Graph, error) {
	before, err := quality.Inspect(ctx, candidate)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return candidate, nil
	}
	if before.TextOcclusions == 0 {
		return candidate, nil
	}
	type containerTitleBox struct {
		owner *layoutgraph.Node
		box   geo.Box
	}
	var titleBoxes []containerTitleBox
	for _, n := range candidate.Nodes {
		if n.IsInvisible || !n.IsContainer() || n.TopLeft == nil || n.Label == nil || n.Label.Text == "" ||
			n.Label.Position == label.Unset || n.Label.Width <= 0 || n.Label.Height <= 0 {
			continue
		}
		if tl := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height); tl != nil {
			titleBoxes = append(titleBoxes, containerTitleBox{
				owner: n,
				box:   geo.Box{TopLeft: tl, Width: n.Label.Width, Height: n.Label.Height},
			})
		}
	}
	if len(titleBoxes) == 0 {
		return candidate, nil
	}
	var offendingIndices []int
	for idx, e := range candidate.Edges {
		if e.IsInvisible || e.IsCurve || e.IsLoop() || len(e.Points) < 2 {
			continue
		}
		hit := false
		for _, tb := range titleBoxes {
			if e.From == tb.owner || e.To == tb.owner {
				continue
			}
			if routeIntersectsBox(e.Points, tb.box) {
				hit = true
				break
			}
		}
		if hit {
			offendingIndices = append(offendingIndices, idx)
		}
	}
	if len(offendingIndices) == 0 {
		return candidate, nil
	}

	trial, err := cloneGraphForPlacement(ctx, candidate)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return candidate, nil
	}
	for i, e := range candidate.Edges {
		trial.Edges[i].IsCurve = e.IsCurve
	}
	trialHeaders := make(map[*layoutgraph.Node]bool, len(headers))
	for i, n := range candidate.Nodes {
		if headers[n] {
			trialHeaders[trial.Nodes[i]] = true
		}
	}
	// PlaceLabels below repositions all movable edge captions. Reserving their
	// old locations here can squeeze a rerouted segment against a container
	// wall even after the caption switches sides. Keep fixed and loop labels
	// as obstacles since PlaceLabels preserves them.
	captions := make([]*layoutgraph.Label, len(trial.Edges))
	for i, e := range trial.Edges {
		if e.Label != nil && !e.IsLoop() && !e.Label.PositionFixed() {
			captions[i], e.Label = e.Label, nil
		}
	}
	trialEdges := make([]*layoutgraph.Edge, len(offendingIndices))
	for i, idx := range offendingIndices {
		trialEdges[i] = trial.Edges[idx]
	}
	// RouteEdges already runs unlooping, straight fallback, segment balancing,
	// and traceToShapeBorderGuarded on trialEdges; untouched edges in trial
	// already have traced endpoints. Avoid re-running simplifyEdgeRoutes (which
	// is blind to container titles) or traceEdgesToShapeBorder (which would
	// double-trace non-rectangular 3D/multiple endpoints inward).
	if err := routing.RouteEdges(routing.WithAvoidNodeLabels(ctx), trial, trialEdges); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return candidate, nil
	}
	for i, caption := range captions {
		if caption != nil {
			trial.Edges[i].Label = caption
		}
	}
	p := newPipeline(trial, 0, false)
	for _, stage := range []func(context.Context) error{
		p.reorderDuplicates,
		p.placeLabels,
	} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := stage(ctx); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return candidate, nil
		}
	}
	if err := routing.PreferNestedHeaders(ctx, trial, trialHeaders); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return candidate, nil
	}
	after, err := quality.Inspect(ctx, trial)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return candidate, nil
	}
	if after.TextOcclusions < before.TextOcclusions &&
		after.NodeOverlaps <= before.NodeOverlaps &&
		after.RouteObstructions <= before.RouteObstructions &&
		after.HiddenTerminals <= before.HiddenTerminals &&
		after.Crossings <= before.Crossings &&
		after.InteriorCrossings <= before.InteriorCrossings &&
		after.RouteLength <= before.RouteLength*2+6 {
		return trial, nil
	}
	return candidate, nil
}

func routeIntersectsBox(pts []*geo.Point, box geo.Box) bool {
	if box.TopLeft == nil || box.Width <= 0 || box.Height <= 0 {
		return false
	}
	left, top := box.TopLeft.X, box.TopLeft.Y
	right, bottom := left+box.Width, top+box.Height
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		if a == nil || b == nil {
			continue
		}
		if segmentEntersBox(a, b, left, top, right, bottom) {
			return true
		}
	}
	return false
}

// segmentEntersBox matches quality.Inspect's open-interior Liang-Barsky slab
// test, handling wholly-contained, collinear, and crossing segments consistently.
func segmentEntersBox(a, b *geo.Point, left, top, right, bottom float64) bool {
	if math.Max(a.X, b.X) <= left || math.Min(a.X, b.X) >= right ||
		math.Max(a.Y, b.Y) <= top || math.Min(a.Y, b.Y) >= bottom {
		return false
	}
	t0, t1 := 0.0, 1.0
	dx, dy := b.X-a.X, b.Y-a.Y
	clip := func(p, q float64) bool {
		if p == 0 {
			return q > 0
		}
		r := q / p
		if p < 0 {
			if r >= t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r <= t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
		return true
	}
	return clip(-dx, a.X-left) && clip(dx, right-a.X) &&
		clip(-dy, a.Y-top) && clip(dy, bottom-a.Y) && t0 < t1
}

// CloneForPlacement clones graph while preserving fixed decoration positions,
// self-loop extents, and existing hierarchy level counts for untouched components.
func CloneForPlacement(ctx context.Context, graph *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	return cloneGraphForPlacement(ctx, graph)
}

// cloneGraphForPlacement clones graph while preserving fixed decoration
// positions, self-loop extents, and existing hierarchy level counts for
// untouched components.
func cloneGraphForPlacement(ctx context.Context, graph *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	candidate, err := layoutgraph.Clone(ctx, graph)
	if err != nil {
		return nil, err
	}
	for i, n := range graph.Nodes {
		if n.Hierarchy != nil && candidate.Nodes[i].Hierarchy != nil {
			candidate.Nodes[i].Hierarchy.LevelCount = n.Hierarchy.LevelCount
		}
		if n.Label != nil && n.Label.PositionFixed() {
			candidate.Nodes[i].Label.FixPosition()
		}
		if n.Icon != nil && n.Icon.PositionFixed() {
			candidate.Nodes[i].Icon.FixPosition()
		}
		candidate.Nodes[i].SeparateLoopCorners = n.SeparateLoopCorners
		if len(n.LoopOffsets) > 0 {
			candidate.Nodes[i].LoopOffsets = make(map[geo.Orientation]float64, len(n.LoopOffsets))
			for k, v := range n.LoopOffsets {
				candidate.Nodes[i].LoopOffsets[k] = v
			}
		}
	}
	for i, e := range graph.Edges {
		candidate.Edges[i].IsCurve = e.IsCurve
		if e.Label != nil && e.Label.PositionFixed() {
			candidate.Edges[i].Label.FixPosition()
		}
	}
	return candidate, nil
}

// routeNestedChannels routes the connections of the placed scopes through the
// channels between their ranks. A scope with the keyword runs down unless it
// has a direction of its own, whatever the scope around it runs, and the
// router takes a scope's direction from the nearest scope that has one, so
// each such scope gets down while it runs. Only the keywords the source writes
// count (layoutgraph.Graph.HasHierarchyKeyword): a scope that a scope trial
// marks runs the way of the scope around it.
func routeNestedChannels(ctx context.Context, g *layoutgraph.Graph, headers map[*layoutgraph.Node]bool) error {
	var down []*layoutgraph.Node
	for _, n := range g.Nodes {
		if g.HasHierarchyKeyword(n) && g.Direction(n) == geo.NONE {
			g.Directions[n] = geo.Bottom
			down = append(down, n)
		}
	}
	err := routing.RouteNestedChannels(ctx, g, headers, false)
	for _, n := range down {
		delete(g.Directions, n)
	}
	return err
}
