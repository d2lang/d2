package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// A proper crossing has a negative gap. Require clearance as well on the
// new side so the wire cannot join a neighboring shaft.
func terminalCrosses(g *layoutgraph.Graph, e *layoutgraph.Edge, gap float64) bool {
	a, b := laneSegment(e, 0), laneSegment(e, 1)
	for _, w := range g.Edges {
		if w == e || w.IsInvisible {
			continue
		}
		for i := 1; i < len(w.Points); i++ {
			r := laneSegment(w, i-1)
			if min(a.gap(r), b.gap(r)) < gap {
				return true
			}
		}
	}
	return false
}

// A degree-one branch exiting a decision can cross its return loop.
// Reflect it across the fork's flow axis without changing ranks or lengths.
func uncrossTerminal(g *layoutgraph.Graph) spacingPass {
	axis := 0
	if g.Direction(nil).IsHorizontal() {
		axis = 1
	}
	for i, e := range g.Edges {
		fork, tip := e.From, e.To
		if len(e.Points) != 3 || len(tip.Edges) != 1 || len(fork.Edges) < 3 ||
			e.IsInvisible || e.IsNestedProxy || e.KeepExplicit || e.HasTableColumn() || e.HasNestedAnchor() ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			fork.IsInvisible || tip.IsInvisible || fork.Container != nil || tip.Container != nil ||
			fork.IsContainer() || tip.IsContainer() || tip.IsSequenceStep() || fork.Is3D || fork.IsMultiple ||
			fork.ShapeType() != shape.DIAMOND_TYPE && !resizeBoardFlatFace(fork) {
			continue
		}
		if l := e.Label; l != nil && (l.PositionFixed() || !l.Position.IsUnlocked() && l.Position != label.OutsideTopCenter && l.Position != label.OutsideBottomCenter) {
			continue
		}
		_, y := runPoint(e.Points[0], axis)
		u, v := runPoint(e.Points[1], axis)
		t, _ := runPoint(e.Points[2], axis)
		if y != v || u != t || sharesShortcutPort(e, fork) || !terminalCrosses(g, e, 0) {
			continue
		}
		return func(ctx context.Context, trial *layoutgraph.Graph) (bool, error) {
			edge := trial.Edges[i]
			paths := make([][]*geo.Point, len(trial.Edges))
			for j, w := range trial.Edges {
				paths[j] = w.Points
			}
			before, labels := bandGeometry(trial)
			twice := 2 * groupCenter(edge.From, axis)
			shift := linkedShift{axis: axis}
			// Translate the terminal by exactly the displacement of its port,
			// preserving the attachment even when it is off center.
			port, _ := runPoint(edge.Points[2], axis)
			edge.To.TopLeft = shift.shift(edge.To.TopLeft, twice-2*port)
			edge.Points = make([]*geo.Point, 3)
			for j, p := range paths[i] {
				a, _ := runPoint(p, axis)
				edge.Points[j] = shift.shift(p, twice-2*a)
			}
			if edge.Label != nil {
				edge.Label.Position = edge.Label.Position.Mirrored()
			}
			clear := func() bool {
				return !terminalCrosses(trial, edge, layoutgraph.MinRouteNodeClearance) && linkedClear(trial, before, labels, paths)
			}
			if clear() {
				return true, ctx.Err()
			}
			// A nearby obstacle might leave just a short approach on the open side.
			// Fold the first segment in half and re-center the automatic label.
			x, _ := runPoint(edge.Points[0], axis)
			z, _ := runPoint(edge.Points[1], axis)
			delta := math.Round((x - z) / 2)
			span := math.Abs(z + delta - x)
			if span < finishMinSegment(edge, 1) {
				return false, nil
			}
			edge.To.TopLeft = shift.shift(edge.To.TopLeft, delta)
			for j := 1; j < 3; j++ {
				edge.Points[j] = shift.shift(edge.Points[j], delta)
			}
			if l := edge.Label; l != nil {
				size := l.Width
				if axis == 1 {
					size = l.Height
				}
				if span < size+2*layoutgraph.MinRouteNodeClearance {
					return false, nil
				}
				switch l.Position {
				case label.OutsideTopCenter:
					l.Position = label.UnlockedTop
				case label.OutsideBottomCenter:
					l.Position = label.UnlockedBottom
				}
				edge.LabelPercentage = span / 2 / edge.Length()
			}
			return clear(), ctx.Err()
		}
	}
	return nil
}
