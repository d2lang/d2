package quality

import (
	"context"
	"fmt"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// Metrics describe a positioned drawing for bounded repair triggers and safety
// checks. They are not weights or ordering components in the layout score.
// NodeOverlaps covers rectangular shapes; RouteObstructions also inspects true
// open silhouettes for circles, ovals, and diamonds and GetInnerBox() for other
// non-rectangular shapes, matching TextOcclusions.
type Metrics struct {
	NodeOverlaps, RouteObstructions int64
	TextOcclusions, HiddenTerminals int64
	InteriorCrossings               int64 // Intersections strictly inside both straight route segments.
	CrossContainerCrossings         int64 // Interior crossings involving a wire between different scopes.
	Crossings, Detour, RouteLength  float64
}

// NestedMetrics separates contacts along a shared stem from the ordinary
// crossing count. Only nested placement needs that distinction. Keep it
// out of the metrics cached and copied with every layout candidate.
type NestedMetrics struct {
	Metrics
	SharedDepartures float64 // Scored contacts at the fork of a common outbound stem.
}

// Request extra diagnostics only in the passes that need them. The
// ordinary score and inspections have no use for fork classification.
type inspectionDetails struct {
	loops      *LoopInspection
	departures *int64
}

func InspectNested(ctx context.Context, g *layoutgraph.Graph) (NestedMetrics, error) {
	var forks int64
	metrics, _, err := inspectWithIssues(ctx, g, maxEvaluationWorkUnits, inspectionDetails{departures: &forks})
	return NestedMetrics{Metrics: metrics, SharedDepartures: float64(forks)}, err
}

// Inspect reads diagnostics without mutating the graph or influencing Score.
func Inspect(ctx context.Context, graph *layoutgraph.Graph) (Metrics, error) {
	metrics, _, err := inspectWithLimit(ctx, graph, maxEvaluationWorkUnits)
	return metrics, err
}

func inspectWithLimit(ctx context.Context, graph *layoutgraph.Graph, workLimit int64) (Metrics, int64, error) {
	return inspectWithIssues(ctx, graph, workLimit, inspectionDetails{})
}

func inspectWithIssues(ctx context.Context, graph *layoutgraph.Graph, workLimit int64, details inspectionDetails) (Metrics, int64, error) {
	if graph == nil {
		return Metrics{}, 0, fmt.Errorf("cannot evaluate a nil graph")
	}
	if err := layoutgraph.ValidatePositionedGraph(ctx, "Inspect", graph); err != nil {
		return Metrics{}, 0, err
	}
	guard, err := limits.NewWorkGuard(ctx, "Inspect", workLimit)
	if err != nil {
		return Metrics{}, 0, err
	}
	var score Metrics
	fail := func(err error) (Metrics, int64, error) { return Metrics{}, guard.Used(), err }
	// Normalize by typical noncontainer dimensions, rather than drawing bounds:
	// opening empty space or expanding a container cannot make wire cheaper.
	scale, nodeCount := 0.0, 0
	for _, node := range graph.Nodes {
		if err := guard.Step(); err != nil {
			return fail(err)
		}
		if !node.IsContainer() && !node.IsInvisible {
			scale += (node.Width + node.Height) / 2
			nodeCount++
		}
	}
	scale = math.Max(1, scale/float64(max(1, nodeCount)))
	// Two markers arriving at the same point along the same ray read as one.
	// Include the owner: coincident coordinates on distinct boxes are a
	// separate placement defect. Curves do not have polygonal end tangents.
	type terminal struct {
		node  *layoutgraph.Node
		point geo.Point
		side  geo.Orientation
	}
	occupied := make(map[terminal]struct{})
	mark := func(n *layoutgraph.Node, p, adjacent *geo.Point) {
		side := p.GetOrientation(adjacent)
		if !side.IsHorizontal() && !side.IsVertical() {
			return
		}
		key := terminal{n, *p, side}
		if _, used := occupied[key]; used {
			score.HiddenTerminals++
		}
		occupied[key] = struct{}{}
	}
	visible := make([]*layoutgraph.Edge, 0, len(graph.Edges))
	for _, edge := range graph.Edges {
		if err := guard.Step(); err != nil {
			return fail(err)
		}
		if edge.IsInvisible {
			continue
		}
		visible = append(visible, edge)
		length := 0.0
		for i := 1; i < len(edge.Points); i++ {
			if err := guard.Step(); err != nil {
				return fail(err)
			}
			a, b := edge.Points[i-1], edge.Points[i]
			length += math.Hypot(b.X-a.X, b.Y-a.Y)
		}
		score.RouteLength += length / scale
		if last := len(edge.Points) - 1; last >= 1 && !edge.IsCurve {
			if edge.HasSourceArrow() {
				mark(edge.From, edge.Points[0], edge.Points[1])
			}
			if edge.HasTargetArrow() {
				mark(edge.To, edge.Points[last], edge.Points[last-1])
			}
		}
		if len(edge.Points) < 2 || edge.IsLoop() {
			continue
		}
		first, last := edge.Points[0], edge.Points[len(edge.Points)-1]
		direct := math.Abs(last.X-first.X) + math.Abs(last.Y-first.Y)
		score.Detour += math.Max(0, length-direct) / math.Max(scale, direct)

	}
	crossings, err := countRouteCrossings(visible, guard, details)
	if err != nil {
		return fail(err)
	}
	score.Crossings = float64(crossings.scored)
	score.InteriorCrossings = crossings.interior
	score.CrossContainerCrossings = crossings.crossContainer
	if err := measureGeometry(graph, &score, guard, details.loops); err != nil {
		return fail(err)
	}
	if err := measureLabels(graph, &score, guard, details.loops); err != nil {
		return fail(err)
	}
	if !finite(score.RouteLength) || !finite(score.Detour) {
		return fail(fmt.Errorf("TALA Inspect produced non-finite geometry"))
	}
	if err := guard.Finish(); err != nil {
		return fail(err)
	}
	return score, guard.Used(), nil
}
