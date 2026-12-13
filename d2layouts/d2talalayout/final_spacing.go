package d2talalayout

import (
	"context"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Coordinates in drawing order: left, top, right, bottom. The finishing
// passes work on orthogonal lines, so intervals on each axis suffice.
type finishRect [4]float64

func finishBox(p *geo.Point, w, h float64) finishRect {
	return finishRect{p.X, p.Y, p.X + w, p.Y + h}
}

// gap is negative for overlapping interiors and zero for touching edges.
func (a finishRect) gap(b finishRect) float64 {
	return max(a[0]-b[2], b[0]-a[2], a[1]-b[3], b[1]-a[3])
}

// Keep decoration order stable so a trial can compare the same pairs before
// and after moving geometry. Edge captions are handled separately while moving.
func fixedFinishObstacles(g *layoutgraph.Graph) []finishRect {
	var rects []finishRect
	// The visible back face may extend beyond a node's nominal bounds.
	for _, n := range g.Nodes {
		if n.Is3D || n.IsMultiple {
			top, right, bottom, left := n.OuterVisualMargins()
			rects = append(rects, finishRect{n.TopLeft.X - left, n.TopLeft.Y - top, n.TopLeft.X + n.Width + right, n.TopLeft.Y + n.Height + bottom})
		}
		if n.IsInvisible {
			continue
		}
		if l := n.Label; l != nil && l.Position != label.Unset {
			rects = append(rects, finishBox(n.LabelTopLeft(l.Position, l.Width, l.Height), l.Width, l.Height))
		}
		if n.Icon != nil && !n.IsImage() && n.Icon.Position != label.Unset {
			size := n.IconSize(n.Icon.Position)
			rects = append(rects, finishBox(n.IconTopLeft(n.Icon.Position, size, size), size, size))
		}
	}
	for _, e := range g.Edges {
		if e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for i, l := range []*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
			if l != nil {
				if p := e.ArrowheadLabelTopLeft(e.Points, i == 1); p != nil {
					rects = append(rects, finishBox(p, l.Width, l.Height))
				}
			}
		}
	}
	return rects
}

func finishObstacles(g *layoutgraph.Graph) []finishRect {
	rects := fixedFinishObstacles(g)
	for _, e := range g.Edges {
		if l := e.Label; !e.IsInvisible && len(e.Points) >= 2 && l != nil && l.Position != label.Unset {
			rects = append(rects, finishBox(e.RenderedLabelTopLeft(), l.Width, l.Height))
		}
	}
	return rects
}

// Board transitions reuse earlier positions. Annotations and edge icons
// have no corresponding obstacles in the internal layout graph.
func canFinishSpacing(g *d2graph.Graph) bool {
	return g.IsWholeLayout() && hasFinishGeometry(g)
}

func hasFinishGeometry(g *d2graph.Graph) bool {
	if g.Parent != nil || len(g.Steps) != 0 || len(g.Scenarios) != 0 {
		return false
	}
	// A scope with shape: hierarchy {orthogonal: false} only redraws its own
	// connections after these passes, so it does not stop them for the
	// rest of the drawing.
	for _, n := range g.Objects {
		if n.Annotation != nil {
			return false
		}
	}
	for _, e := range g.Edges {
		if e.Annotation != nil || e.HasIcon() {
			return false
		}
	}
	return true
}

// finishSpacing operates on the final routes, after all passes that may
// reroute, resize or replace a component. A partial layout can be missing
// obstacles such as notes with an absolute near position.
//
// ranked holds the scopes the source ranks (see rankedScopes): the passes keep
// the one-way connections in them forward.
func finishSpacing(ctx context.Context, input seedInput, best seedResult, ranked map[layoutgraph.EntityID]bool) (seedResult, error) {
	g := best.graph
	// Bound the pairwise geometry checks, including graphs with long paths.
	if g.IsTweenSample || len(g.Nodes) > 200 || len(g.Edges) > 200 {
		return best, nil
	}
	points := 0
	hasInteriorRun := false
	for _, e := range g.Edges {
		points += len(e.Points)
		hasInteriorRun = hasInteriorRun || len(e.Points) >= 4
		if e.IsCurve || e.MovingIcon.Footprint != 0 || points > 1000 || len(e.Points) < 2 {
			return best, nil
		}
	}
	// Keep the existing result if a more invasive trial is rejected.
	if len(g.Edges) > 0 {
		var err error
		best, err = refineSpacing(ctx, input, best, compactEmptyBands, centerRouteRuns, balanceCaptions)
		if err != nil {
			return best, err
		}
	}
	if len(g.Nodes) < 2 || g.HasFixedNode() {
		return best, nil
	}
	// The remaining trials model a boundary as four straight walls. A child
	// can fit inside a circle's bounding box and still cross its outline.
	for _, n := range g.Nodes {
		if n.IsContainer() && !resizeBoardFlatFace(n) {
			return best, nil
		}
	}
	// The engine also assigns proximity links between siblings. Only
	// the original input distinguishes those from authored near constraints.
	for _, n := range input.graph.Nodes {
		if len(n.Nears) != 0 {
			return best, nil
		}
	}
	for _, e := range g.Edges {
		if hasWideMarkers(e) {
			return best, nil
		}
		for i, p := range e.Points[1:] {
			if q := e.Points[i]; p.X != q.X && p.Y != q.Y {
				return best, nil
			}
		}
	}
	// Judge rerouting independently. A rejected slide must not prevent a
	// crossing-free route on the original geometry from being considered.
	lanes := func(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
		return compactLocalLanes(ctx, g, ranked)
	}
	align := func(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
		return alignLinkedGroups(ctx, g, ranked)
	}
	var trials [][]spacingPass
	if step := uncrossTerminal(best.graph); step != nil {
		trials = append(trials, []spacingPass{step})
	}
	trials = append(trials, []spacingPass{compactFramePadding, lanes, align})
	if hasInteriorRun {
		trials = append(trials, []spacingPass{searchRouteLanes})
	}
	if slices.ContainsFunc(best.graph.Edges, shortcutWorthTrying) {
		if paint, ok := shortcutPaintFor(input); ok {
			trials = append(trials, []spacingPass{paint.shortenRoutes})
		}
	}
	for _, passes := range trials {
		candidate, err := refineSpacing(ctx, input, best, passes...)
		if err != nil {
			return best, err
		}
		if candidate.graph != best.graph && preservesMirroredBranches(best.graph, candidate.graph) {
			best = candidate
		}
	}
	return best, nil
}

type spacingPass func(context.Context, *layoutgraph.Graph) (bool, error)

func refineSpacing(ctx context.Context, input seedInput, best seedResult, passes ...spacingPass) (seedResult, error) {
	g := best.graph
	// Work on one private copy. A failed optional refinement cannot invalidate
	// a completed layout, but caller cancellation must still abort the commit.
	trial, err := engine.CloneForPlacement(ctx, g)
	if err != nil {
		return best, ctx.Err()
	}
	changed := false
	for _, pass := range passes {
		moved, err := pass(ctx, trial)
		if err != nil {
			return best, ctx.Err()
		}
		changed = changed || moved
	}
	if !changed {
		return best, nil
	}
	candidate, err := evaluateSeedResult(ctx, input, trial)
	if err != nil {
		return best, ctx.Err()
	}
	if candidate.score.area > best.score.area+1 || countRouteBends(trial) > countRouteBends(g) || totalVisibleRouteLength(trial) > totalVisibleRouteLength(g)+.01 {
		return best, nil
	}
	// Compare contacts by identity. Losing one crossing cannot pay for a new
	// collision elsewhere in the drawing.
	before, err := quality.InspectLoopClearance(ctx, g)
	if err != nil {
		return best, ctx.Err()
	}
	after, err := quality.InspectLoopClearance(ctx, trial)
	if err != nil || !after.Preserves(before) {
		return best, ctx.Err()
	}
	best.graph = trial
	best.sequenceEdges = candidate.sequenceEdges
	best.score = candidate.score
	best.metrics = candidate.metrics
	best.set(seedHasMetrics, candidate.has(seedHasMetrics))
	return best, nil
}

// finishMinSegment reserves space for the shaft and any markers on the
// segment between points i-1 and i. On a straight route both markers count.
func finishMinSegment(e *layoutgraph.Edge, i int) float64 {
	markers, stroke := finishMarkers(e, i)
	return max(28, max(12, 3*stroke)+markers)
}

func finishMarkers(e *layoutgraph.Edge, i int) (room, stroke float64) {
	stroke = 1.5
	if w := e.Style.StrokeWidth; w != nil {
		if v, err := strconv.ParseFloat(w.Value, 64); err == nil {
			stroke = v
		}
	}

	if i == 1 {
		src, _ := d2target.Arrowhead(e.SourceArrowhead).Dimensions(stroke)
		room += src
	}
	if i == len(e.Points)-1 {
		dst, _ := d2target.Arrowhead(e.TargetArrowhead).Dimensions(stroke)
		room += dst
	}
	return room, stroke
}
