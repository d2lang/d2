package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
)

// Free placement can pack a fan into a cluster and then spend two bends per
// wire reaching its ports. Give a small, bend-heavy flow one chance to form
// ranks instead. Run only the winning seed and stop at finishLayout, so the
// trial neither repeats the seed search nor starts another structural search.
func considerRankedFlow(ctx context.Context, source *d2graph.Graph, input seedInput, seed int64, incumbent seedResult) (seedResult, error) {
	direction, ok := rankedFlowDirection(source, input.graph, incumbent.graph)
	if !ok {
		return incumbent, ctx.Err()
	}
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		graph, err := layoutgraph.Clone(ctx, input.graph)
		if err != nil {
			return incumbent, err
		}
		graph.IsRootHierarchy = true
		if direction != geo.NONE {
			graph.Directions[nil] = direction
			// With fewer than n-1 links between n root children there
			// cannot be one connected flow. Give the components a common
			// direction but keep their independent packing.
			rootLinks := 0
			for _, e := range graph.Edges {
				if e.From.NearestSharedAncestor(e.To) == nil {
					rootLinks++
				}
			}
			graph.IsRootHierarchy = rootLinks >= len(graph.Containers[nil])-1
		}
		trial := seedInput{graph: graph, bindings: input.bindings}
		attempt := runLocalSeed(ctx, trial, 0, seed)
		if attempt.err != nil {
			return incumbent, attempt.err
		}
		candidate := attempt.result
		candidate.seed = seed
		if err := finishLayout(ctx, source, trial, &candidate); err != nil {
			return incumbent, err
		}

		// Move cramped leaf ports before rescoring, so any extra turns,
		// wire or obstructions count against the trial.
		for _, e := range candidate.graph.Edges {
			routing.CenterCrampedLeaf(e)
		}

		// The rank and axis are placement hints local to this attempt. Recheck
		// the finished result against the actual, unchanged layout request.
		candidate.graph.IsRootHierarchy = false
		delete(candidate.graph.Directions, nil)
		candidate, err = evaluateSeedResult(ctx, input, candidate.graph)
		if err != nil {
			return incumbent, err
		}
		better, err := rankedFlowImproves(ctx, incumbent.graph, candidate)
		if err != nil || !better {
			return incumbent, err
		}
		candidate.seed = seed
		return candidate, nil
	})
}

func rankedFlowDirection(source *d2graph.Graph, input, placed *layoutgraph.Graph) (geo.Orientation, bool) {
	if len(input.Nodes) > 24 || len(input.Edges) < 4 || len(input.Edges) > 20 || len(input.Edges) > len(input.Nodes) ||
		!source.IsWholeLayout() || input.IsTweenSample || input.IsRootHierarchy || len(input.Directions) > 0 ||
		source.Root.IsGridDiagram() || source.Root.IsSequenceDiagram() {
		return geo.NONE, false
	}
	if bends := countRouteBends(placed); bends < 4 || 4*bends < 3*len(input.Edges) {
		return geo.NONE, false
	}
	// Unmodeled decorations can hide an approach. Image bodies are part of
	// the measured box and can be checked like ordinary shapes.
	if !supportsStyles(source, true, false) {
		return geo.NONE, false
	}
	for _, obj := range source.Objects {
		if obj.Top != nil || obj.Left != nil || obj.NearKey != nil || obj.Hierarchy != nil ||
			obj.IsGridDiagram() || obj.IsSequenceDiagram() || obj.SQLTable != nil {
			return geo.NONE, false
		}
	}
	for _, node := range input.Nodes {
		if node.IsInvisible || node.ForceHierarchy || node.HasIconDecoration() {
			return geo.NONE, false
		}
	}
	directed, labeled := 0, 0
	arrivals := make(map[*layoutgraph.Node]int)
	join := false
	for _, e := range input.Edges {
		if e.IsInvisible || e.IsLoop() {
			return geo.NONE, false
		}
		if _, to, ok := e.DirectedEndpoints(); ok {
			directed++
			arrivals[to]++
			join = join || arrivals[to] > 1
		}
		if e.Label != nil {
			labeled++
		}
	}
	if directed < 2 {
		return geo.NONE, false
	}
	// A regular tree can have two bends per branch by design. For flat
	// drawings require a join as well as evidence of crowded ports.
	if len(input.Containers[nil]) == len(input.Nodes) && (!join || countAllCrowdedPorts(placed) == 0) {
		return geo.NONE, false
	}
	// A consistent unlabeled flow can spread its branches vertically. Mixed
	// links and wide captions benefit from choosing the axis per component.
	if directed == len(input.Edges) && labeled == 0 {
		return geo.Right, true
	}
	return geo.NONE, true
}

func rankedFlowImproves(ctx context.Context, before *layoutgraph.Graph, candidate seedResult) (bool, error) {
	after := candidate.graph
	// An aggregate score can ignore bends on clustered edges. Count the
	// visible wires directly and require a material reduction in turns.
	oldBends, newBends := countRouteBends(before), countRouteBends(after)
	if oldBends-newBends < 2 || 4*newBends > 3*oldBends {
		return false, nil
	}
	for _, e := range after.Edges {
		if !routing.HasTerminalRoom(e) {
			return false, nil
		}
	}
	for _, n := range after.Nodes {
		if mixesFlowOnFace(n) {
			return false, nil
		}
	}
	// The incumbent can have in-place route repairs after seed scoring.
	oldScore, err := quality.Evaluate(ctx, before)
	if err != nil {
		return false, err
	}
	if candidate.score.penalty > oldScore.Penalty || candidate.score.area > 1.05*oldScore.Area {
		return false, nil
	}
	// Keep long, thin canvases from winning on area alone. Include routes
	// and captions in both dimensions, and check actual wire length as well
	// as Inspect's length normalized by the average node size.
	extent := func(g *layoutgraph.Graph) (span, wire float64) {
		a, b := g.BoundingBox()
		for _, e := range g.Edges {
			wire += e.Length()
		}
		return b.X - a.X + b.Y - a.Y, wire
	}
	oldSpan, oldWire := extent(before)
	newSpan, newWire := extent(after)
	if newSpan > 1.05*oldSpan || newWire > oldWire {
		return false, nil
	}
	if countContainerEscapes(after) > countContainerEscapes(before) || countAllCrowdedPorts(after) > countAllCrowdedPorts(before) {
		return false, nil
	}
	// Compare contacts by object and wire ID. Equal totals can conceal a
	// newly covered label, blocked shape or crossing on a different branch.
	a, err := quality.InspectLoopClearance(ctx, before)
	if err != nil {
		return false, err
	}
	b, err := quality.InspectLoopClearance(ctx, after)
	if err != nil || !b.Preserves(a) || b.Metrics.HiddenTerminals > a.Metrics.HiddenTerminals ||
		b.Metrics.TextOcclusions > a.Metrics.TextOcclusions ||
		b.Metrics.RouteLength > a.Metrics.RouteLength {
		return false, err
	}
	return routing.PreservesSharedShafts(ctx, before, after)
}

// A hub reads clearly when arrivals and departures occupy separate faces.
// Splitting a shared trunk into fewer bends can instead put an input and
// an output side by side on each of several faces.
func mixesFlowOnFace(n *layoutgraph.Node) bool {
	var incoming, outgoing [4]bool
	for _, e := range n.Edges {
		_, to, directed := e.DirectedEndpoints()
		if !directed {
			continue
		}
		i, step := 0, 1
		if e.To == n {
			i, step = len(e.Points)-1, -1
		}
		face, _ := classifyEndpointFace(n, e.Points[i], e.Points[i+step])
		if n == to {
			incoming[face] = true
		} else {
			outgoing[face] = true
		}
		if incoming[face] && outgoing[face] {
			return true
		}
	}
	return false
}
