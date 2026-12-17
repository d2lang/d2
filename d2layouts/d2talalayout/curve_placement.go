package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// The dense layout is fast and leaves little empty space. On a small drawing
// its tight ranks can leave nowhere to route a spline or put a label. Compare
// against a layered placement without starting another seed search.
// Only the proactive, explicitly curved path calls this pass.
func considerCurvePlacement(ctx context.Context, source *d2graph.Graph, input seedInput, dense seedResult) (seedResult, error) {
	return refineSeedResult(ctx, dense, func() (seedResult, error) {
		trial, err := curvePlacementTrial(ctx, source, input, dense.graph)
		if err != nil || trial == nil {
			return dense, err
		}
		restoreWrittenDirection(input, trial)
		return evaluateSeedResult(ctx, input, trial)
	})
}

// restoreWrittenDirection gives a trial that ranked the diagram down, as the
// dense layout does when the diagram writes no direction, the direction the
// diagram writes, before the trial is validated.
func restoreWrittenDirection(input seedInput, trial *layoutgraph.Graph) {
	if dir, ok := input.graph.Directions[nil]; ok {
		trial.Directions[nil] = dir
	} else {
		delete(trial.Directions, nil)
	}
}

func curvePlacementTrial(ctx context.Context, source *d2graph.Graph, input seedInput, g *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	// Require the full hierarchy placement allowance. Also cap each
	// dimension independently for wide sparse graphs and parallel bundles.
	if len(g.Nodes) > 36 || len(g.Edges) > 28 || hierarchyPlacementBudget(g) < 5 || len(g.Edges) < 2 {
		return nil, nil
	}
	for _, e := range input.graph.Edges {
		if e.HasTableColumn() || e.Label != nil && e.Label.Position != label.Unset {
			return nil, nil
		}
	}
	if !comparableCurves(g) {
		return nil, nil
	}
	before, err := measureCurvePlacement(ctx, g)
	if err != nil || before.crossings == 0 && before.labels == 0 && before.boxes == 0 && before.TextOcclusions == 0 {
		return nil, err
	}
	check := func(trial *layoutgraph.Graph) (*layoutgraph.Graph, error) {
		if !comparableCurves(trial) || !curvesStayInFrames(trial) {
			return nil, nil
		}
		after, err := measureCurvePlacement(ctx, trial)
		if err != nil || !after.improves(before) {
			return nil, err
		}
		return trial, nil
	}
	if len(g.Nodes) == 2 {
		pair, err := layoutgraph.Clone(ctx, g)
		if err != nil || !fanCurvePair(pair) {
			return nil, err
		}
		return check(pair)
	}

	base, err := drawnBase(ctx, input, g)
	if err != nil || base == nil {
		return nil, err
	}
	order, nears, fixed := directedScopeInputs(source, input)
	directed, err := engine.DirectedScopeCandidate(ctx, base, input.graph, order, nears, engine.DirectedCandidateOptions{
		Compact: true, LatestRanks: true, AlignEndpoints: true, FixedSize: fixed,
	})
	if err != nil {
		return nil, err
	}
	if directed != base {
		applyNonOrthogonalHierarchyContainers(source, input, directed)
		best, err := check(directed)
		if err != nil || best != nil {
			return best, err
		}
	}
	// If the local ranks cannot clear a frame, try ranking its children
	// together with the surrounding scopes. Flat graphs have no such pass.
	// Limit a second reroute to small bundles.
	if len(g.Edges) > 20 {
		return nil, nil
	}
	nested, _, err := engine.NestedHierarchyCandidate(ctx, base, order, true)
	if err != nil || nested == base {
		return nil, err
	}
	applyNonOrthogonalHierarchyContainers(source, input, nested)
	return check(nested)
}

// drawnBase is the input graph with its shapes where g draws them, to place
// again from there, so that unranked interiors keep their geometry. A diagram
// that writes no direction runs down, as the dense layout ranks it. Captions
// start from the source, so that only authored positions are locked.
func drawnBase(ctx context.Context, input seedInput, g *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	base, err := layoutgraph.Clone(ctx, input.graph)
	if err != nil {
		return nil, err
	}
	drawn := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(g.Nodes))
	for _, n := range g.Nodes {
		drawn[n.ID] = n
	}
	for _, n := range base.Nodes {
		placed := drawn[n.ID]
		if placed == nil || placed.TopLeft == nil {
			return nil, nil
		}
		n.TopLeft = placed.TopLeft.Copy()
		n.Width, n.Height = placed.Width, placed.Height
	}
	base.Directions[nil] = g.Direction(nil)
	if base.Directions[nil] == geo.NONE {
		base.Directions[nil] = geo.Bottom
	}
	labeling.Initialize(base)
	return base, nil
}

func curvesStayInFrames(g *layoutgraph.Graph) bool {
	// Control points bound the entire cubic. Reject an alternate that may
	// send a local connection or its caption outside the enclosing wall.
	for _, e := range g.Edges {
		if frame := e.From.NearestSharedAncestor(e.To); frame != nil {
			box := finishBox(frame.TopLeft, frame.Width, frame.Height)
			if box.union(frameConnectionBounds(e)) != box {
				return false
			}
		}
	}
	return true
}

// Keep special ports and decorations on their original paths. Bound the
// pairwise spline comparisons separately from the placement work.
func comparableCurves(g *layoutgraph.Graph) bool {
	points := 0
	for _, e := range g.Edges {
		points += len(e.Points)
		if points > 512 || len(e.Points) < 4 || (len(e.Points)-1)%3 != 0 || !e.IsCurve || e.IsLoop() || e.IsInvisible || e.IsNestedProxy ||
			e.MovingIcon.Footprint != 0 || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.Label != nil && e.Label.PositionFixed() {
			return false
		}
	}
	return true
}

type curveMeasure struct {
	NodeOverlaps, TextOcclusions int64
	crossings                    int64
	labels, boxes, tips          int
	area, wire                   float64
}

// Inspect handles shape and text overlap. Its straight segment checks skip
// curves, so measure the sampled strokes separately.
func measureCurvePlacement(ctx context.Context, g *layoutgraph.Graph) (curveMeasure, error) {
	m, err := quality.Inspect(ctx, g)
	if err != nil {
		return curveMeasure{}, err
	}
	q := curveMeasure{NodeOverlaps: m.NodeOverlaps, TextOcclusions: m.TextOcclusions}
	q.area, _ = layoutGraphAreas(g)
	q.tips, _ = alternativePorts(g)
	q.crossings, q.labels, q.boxes, q.wire = hierarchy.CurveClearance(g)
	return q, nil
}

// Preserve the compact layout on ties. Require the alternate curves to clear
// every caption even when the total number of obstructions would fall.
func (a curveMeasure) improves(b curveMeasure) bool {
	if a.area > b.area*1.6 || a.wire > b.wire*1.4 {
		return false
	}
	if a.tips > b.tips || a.NodeOverlaps > b.NodeOverlaps || a.TextOcclusions > b.TextOcclusions ||
		a.boxes > b.boxes || a.labels > 0 || a.crossings > b.crossings {
		return false
	}
	return a.crossings < b.crossings || a.labels < b.labels || a.boxes < b.boxes || a.TextOcclusions < b.TextOcclusions
}

// A two-node bundle needs no new placement. Keep the existing ports, and
// fan out to one lane per caption with a smooth join at the midpoint.
func fanCurvePair(g *layoutgraph.Graph) bool {
	horizontal := g.Direction(nil).IsHorizontal()
	xy := func(p *geo.Point) (along, across float64) {
		if horizontal {
			return p.X, p.Y
		}
		return p.Y, p.X
	}
	pt := func(a, b float64) *geo.Point {
		if horizontal {
			return geo.NewPoint(a, b)
		}
		return geo.NewPoint(b, a)
	}
	// A maximum of 28 entries. Insert in port order, preserving ties.
	type lane struct {
		edge        *layoutgraph.Edge
		slot, width float64
	}
	lanes := make([]lane, len(g.Edges))
	span := 0.0
	for i, e := range g.Edges {
		if e.Label == nil {
			return false
		}
		_, a := xy(e.Points[0])
		_, b := xy(e.Points[len(e.Points)-1])
		w := e.Label.Width
		if horizontal {
			w = e.Label.Height
		}
		w += layoutgraph.NodeGap / 2
		span += w
		for i > 0 && lanes[i-1].slot > a+b {
			lanes[i] = lanes[i-1]
			i--
		}
		lanes[i] = lane{e, a + b, w}
	}
	_, center := xy(g.Nodes[0].Center())
	start := center - span/2
	for _, l := range lanes {
		e, w := l.edge, l.width
		a, b := e.Points[0], e.Points[len(e.Points)-1]
		s, u := xy(a)
		t, v := xy(b)
		if math.Abs(t-s) < layoutgraph.MinPortClearance {
			return false
		}
		x := start + w/2
		mid, delta := (s+t)/2, (t-s)/6
		e.Points = []*geo.Point{a, pt(s+delta, u), pt(mid-delta, x), pt(mid, x), pt(mid+delta, x), pt(t-delta, v), b}
		e.IsCurve = true
		e.Label.Position = label.UnlockedMiddle
		// D2 positions the caption by length along the control polygon.
		// The two halves differ when the ports are not aligned.
		e.LabelPercentage = geo.Route(e.Points[:4]).Length() / geo.Route(e.Points).Length()
		start += w
	}
	return true
}
