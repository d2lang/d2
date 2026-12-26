package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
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
		// Dense placement supplies a default direction for its own calculations.
		// Restore the actual source metadata before validating the winner.
		if dir, ok := input.graph.Directions[nil]; ok {
			trial.Directions[nil] = dir
		} else {
			delete(trial.Directions, nil)
		}
		return evaluateSeedResult(ctx, input, trial)
	})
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

	// Start at the dense coordinates so unranked interiors retain their
	// geometry. Initialize captions from the source so that only authored
	// positions are locked during the new placement.
	base, err := layoutgraph.Clone(ctx, input.graph)
	if err != nil {
		return nil, err
	}
	for i, n := range base.Nodes {
		placed := g.Nodes[i]
		if placed.ID != n.ID {
			return nil, nil
		}
		n.TopLeft = placed.TopLeft.Copy()
		n.Width, n.Height = placed.Width, placed.Height
	}
	base.Directions[nil] = g.Direction(nil)
	labeling.Initialize(base)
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

// makeWayForCurves moves the loops that meet another connection to a freer
// corner of their shape, then the names and icons that a connection or another
// shape covers, that lie on each other, or that cross the border of their
// container. The layout places them before it draws the curves, and the dense
// one keeps no room for what lies outside a shape. A name or icon with a written
// position stays. So does one that has no better place.
func makeWayForCurves(g *layoutgraph.Graph) {
	if !slices.ContainsFunc(g.Edges, func(e *layoutgraph.Edge) bool { return e.IsCurve }) {
		return
	}
	touched := func(loop *layoutgraph.Edge) int { return hierarchy.TouchedConnections(g, loop) }
	// Twice, as a loop can move onto one that had no reason to move before.
	for range 2 {
		for _, e := range g.Edges {
			if e.IsLoop() && !e.IsInvisible && !loops.IsTableRowLoop(e) && touched(e) > 0 {
				loops.RouteAvoidingObstacles(e.From, g.Nodes, touched)
			}
		}
	}
	// The icon and the name of each shape in turn, without a corner if absent.
	boxes := make([]geo.Box, 2*len(g.Nodes))
	place := func(i int, pos label.Position) geo.Box {
		n := g.Nodes[i/2]
		if i%2 == 0 {
			size := n.IconSize(pos)
			return geo.Box{TopLeft: n.IconTopLeft(pos, size, size), Width: size, Height: size}
		}
		return geo.Box{TopLeft: n.LabelTopLeft(pos, n.Label.Width, n.Label.Height), Width: n.Label.Width, Height: n.Label.Height}
	}
	for i, n := range g.Nodes {
		if n.HasIconDecoration() && !n.IsInvisible {
			boxes[2*i] = place(2*i, n.Icon.Position)
		}
		if n.Label != nil && !n.IsInvisible {
			boxes[2*i+1] = place(2*i+1, n.Label.Position)
		}
	}
	// inTheWay counts the connections over box, a name or an icon there as two
	// of them, and the shapes and borders that box lies on.
	inTheWay := func(i int, box geo.Box) (lines, shapes int) {
		n := g.Nodes[i/2]
		lines = hierarchy.ConnectionsOver(g, box)
		for j, o := range boxes {
			// Of an icon and a name that can both move, the name moves.
			if j != i && o.TopLeft != nil && box.Overlaps(o) && (j != i+1 || i%2 == 1 || n.Label.PositionFixed()) {
				lines += 2
			}
		}
		if c := n.Container; c != nil && !layoutgraph.LabelBoxFits(&c.Box, &box) {
			shapes++
		}
		for _, o := range g.Nodes {
			if o != n && !o.IsInvisible && box.Overlaps(o.Box) && !n.IsDescendantOf(o) {
				shapes++
			}
		}
		return
	}
	for i := range boxes {
		n := g.Nodes[i/2]
		// The layout itself keeps connections away from a plain box.
		if boxes[i].TopLeft == nil || !n.IsContainer() && n.Icon == nil && !n.Label.Position.IsOutside() {
			continue
		}
		var pos *label.Position
		if i%2 == 1 && !n.Label.PositionFixed() {
			pos = &n.Label.Position
		} else if i%2 == 0 && !n.Icon.PositionFixed() {
			pos = &n.Icon.Position
		} else {
			continue
		}
		lines, shapes := inTheWay(i, boxes[i])
		best := 100 * (lines + shapes)
		if best == 0 {
			continue
		}
		for _, p := range labeling.Positions(n, i%2 == 0) {
			box := place(i, p)
			if !p.IsOutside() {
				// Only where it fits, and not over the rows of a table.
				var tl geo.Point
				inner := n.LabelInnerBoxValue(p, box.Width, box.Height, &tl)
				if n.IsTable() || n.IsClass() || box.Width+2*label.PADDING > inner.Width || box.Height+2*label.PADDING > inner.Height {
					continue
				}
			}
			l, s := inTheWay(i, box)
			if l > lines || s > shapes || 100*(l+s) >= best {
				continue
			}
			// Of several places as good, prefer one with some room around it.
			const pad = label.PADDING - 1
			wl, ws := inTheWay(i, geo.Box{TopLeft: geo.NewPoint(box.TopLeft.X-pad, box.TopLeft.Y-pad), Width: box.Width + 2*pad, Height: box.Height + 2*pad})
			if k := 100*(l+s) + wl + ws; k < best {
				best, *pos, boxes[i] = k, p, box
			}
		}
	}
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
