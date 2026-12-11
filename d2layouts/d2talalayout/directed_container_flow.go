package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

// perpHierarchicalContainers finds unconstrained containers inside explicitly
// directed scopes whose internal direct-child graph is a clear acyclic flow
// oriented perpendicular or 180-degrees reversed relative to the parent's
// direction and fed by at least one cross-boundary edge from the parent scope.
//
// Containers with cycles, disconnected-only children (e.g. stacked sequence
// diagrams or port banks), fixed positions, authored near constraints, or
// explicit directions of their own are skipped, and so are containers with
// shape: hierarchy: the keyword ranks one without a direction down (see
// hierarchy.RankedConnection), so it is no more free to turn than one with a
// direction written.
func perpHierarchicalContainers(
	g *layoutgraph.Graph,
	authoredNears, fixedSize map[layoutgraph.EntityID]bool,
) map[layoutgraph.EntityID]geo.Orientation {
	if g == nil || len(g.Directions) == 0 {
		return nil
	}
	var result map[layoutgraph.EntityID]geo.Orientation

	for _, c := range g.Nodes {
		if c == nil || !c.IsContainer() || c.TopLeft == nil {
			continue
		}
		if c.FixedTopLeft != nil || c.Sequence != nil || c.IsInvisible || fixedSize[c.ID] || authoredNears[c.ID] {
			continue
		}
		if g.Direction(c) != geo.NONE || g.HasHierarchyKeyword(c) {
			continue
		}
		parent := c.OwningContainer()
		parentDir := g.Direction(parent)
		if parentDir == geo.NONE {
			continue
		}
		kids := g.Containers[c]
		if len(kids) < 2 || len(kids) > 16 {
			continue
		}

		// Require no fixed or near-authored descendants inside c.
		blocked := false
		for _, desc := range g.AllDescendantNodes(c, false) {
			if desc.FixedTopLeft != nil || authoredNears[desc.ID] {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}

		kidSet := make(map[*layoutgraph.Node]bool, len(kids))
		for _, k := range kids {
			if k == nil || k.TopLeft == nil {
				blocked = true
				break
			}
			kidSet[k] = true
		}
		if blocked {
			continue
		}

		// Collect direct-child directed edges whose LCA is c, and verify at
		// least one cross-boundary edge connects a descendant of c into parent.
		type pair struct{ from, to *layoutgraph.Node }
		seenPairs := make(map[pair]bool)
		adj := make(map[*layoutgraph.Node][]*layoutgraph.Node, len(kids))
		inDeg := make(map[*layoutgraph.Node]int, len(kids))
		hasBoundaryFlow := false

		for _, e := range g.Edges {
			if e == nil || e.IsLoop() || e.From == nil || e.To == nil || e.From == e.To {
				continue
			}
			fromIn := e.From.IsDescendantOf(c)
			toIn := e.To.IsDescendantOf(c)
			if fromIn != toIn {
				if e.From.NearestSharedAncestor(e.To) == parent {
					hasBoundaryFlow = true
				}
				continue
			}
			if e.IsInvisible || !fromIn {
				continue
			}
			from, to, directed := e.DirectedEndpoints()
			if !directed || from == to {
				continue
			}
			if from.NearestSharedAncestor(to) != c {
				continue
			}
			u, v := childInScope(from, c), childInScope(to, c)
			if u == nil || v == nil || u == v || !kidSet[u] || !kidSet[v] {
				continue
			}
			k := pair{u, v}
			if seenPairs[k] {
				continue
			}
			seenPairs[k] = true
			adj[u] = append(adj[u], v)
			inDeg[v]++
		}
		if !hasBoundaryFlow || len(seenPairs) == 0 {
			continue
		}

		// Require at least half of the container's direct children to participate
		// in its internal directed flow so sparse, mostly-unconnected banks stay
		// on their compact grid/cluster layout.
		activeKids := make(map[*layoutgraph.Node]bool, len(kids))
		for p := range seenPairs {
			activeKids[p.from] = true
			activeKids[p.to] = true
		}
		if len(activeKids)*2 < len(kids) {
			continue
		}

		// Acyclicity check (Kahn's topological sort): only clearly hierarchical
		// DAG interiors are eligible; cycles stay on their existing layout.
		queue := make([]*layoutgraph.Node, 0, len(kids))
		for _, k := range kids {
			if inDeg[k] == 0 {
				queue = append(queue, k)
			}
		}
		visited := 0
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			visited++
			for _, nxt := range adj[cur] {
				inDeg[nxt]--
				if inDeg[nxt] == 0 {
					queue = append(queue, nxt)
				}
			}
		}
		if visited != len(kids) {
			continue
		}

		// Check whether the container's current internal directed flow is
		// predominantly perpendicular (consistent along the perpendicular axis)
		// or 180-degrees reversed relative to parentDir (supporting both chains
		// and branching DAGs).
		horizontalParent := parentDir.IsHorizontal()
		sumAlong, netAlong, sumPerp, netPerp := 0.0, 0.0, 0.0, 0.0
		counted := 0
		for p := range seenPairs {
			a, b := p.from.Center(), p.to.Center()
			if a == nil || b == nil {
				continue
			}
			dx, dy := b.X-a.X, b.Y-a.Y
			length := math.Abs(dx) + math.Abs(dy)
			if length == 0 {
				continue
			}
			counted++
			switch parentDir {
			case geo.Right:
				netAlong += dx / length
			case geo.Left:
				netAlong -= dx / length
			case geo.Bottom:
				netAlong += dy / length
			case geo.Top:
				netAlong -= dy / length
			}
			if horizontalParent {
				sumAlong += math.Abs(dx) / length
				sumPerp += math.Abs(dy) / length
				netPerp += dy / length
			} else {
				sumAlong += math.Abs(dy) / length
				sumPerp += math.Abs(dx) / length
				netPerp += dx / length
			}
		}
		isPerp := sumPerp > sumAlong && math.Abs(netPerp) >= 0.7*sumPerp
		isReversed := sumAlong >= sumPerp && netAlong < -0.5*sumAlong
		if counted == 0 || (!isPerp && !isReversed) {
			continue
		}

		if result == nil {
			result = make(map[layoutgraph.EntityID]geo.Orientation)
		}
		result[c.ID] = parentDir
	}
	return result
}

// considerAlignedHierarchicalContainers tests aligning unconstrained
// perpendicular hierarchical containers with their enclosing directed scope,
// keeping the trial only when it strictly improves the completed layout without
// introducing defects, bloating area, or over-stretching aspect ratio.
func considerAlignedHierarchicalContainers(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	incumbent seedResult,
	base seedResult,
	declOrder map[layoutgraph.EntityID]int,
	authoredNears, fixedSize map[layoutgraph.EntityID]bool,
	refineRoutes bool,
) (seedResult, error) {
	if len(input.graph.Directions) == 0 || len(base.graph.Nodes) > 80 || len(base.graph.Edges) > 100 {
		return base, nil
	}
	targets := perpHierarchicalContainers(base.graph, authoredNears, fixedSize)
	if len(targets) == 0 {
		return base, nil
	}

	return refineSeedResult(ctx, base, func() (seedResult, error) {
		trialSource, err := engine.CloneForPlacement(ctx, incumbent.graph)
		if err != nil {
			return base, err
		}
		var tempKeys []*layoutgraph.Node
		for _, n := range trialSource.Nodes {
			if dir, ok := targets[n.ID]; ok && trialSource.Direction(n) == geo.NONE {
				trialSource.Directions[n] = dir
				tempKeys = append(tempKeys, n)
			}
		}
		if len(tempKeys) == 0 {
			return base, nil
		}

		variants := []engine.DirectedCandidateOptions{
			{Compact: false, FixedSize: fixedSize},
			{Compact: true, FixedSize: fixedSize},
			{Compact: false, AlignEndpoints: true, FixedSize: fixedSize},
			{Compact: true, AlignEndpoints: true, FixedSize: fixedSize},
		}

		var bestCand evaluatedDirectedCandidate
		hasBest := false
		for _, opts := range variants {
			candGraph, err := engine.DirectedScopeCandidate(ctx, trialSource, input.graph, declOrder, authoredNears, opts)
			if err != nil || candGraph == trialSource {
				if err != nil {
					return base, err
				}
				continue
			}
			// Clear the temporary container direction hints before evaluation so
			// scored direction compliance reflects only authored scopes.
			clearTempDirections(candGraph, targets)
			candRes, err := evaluateSeedResult(ctx, input, candGraph)
			if err != nil {
				return base, err
			}
			candDir, err := measureScopedDirection(ctx, candGraph)
			if err != nil {
				return base, err
			}
			candInsp, err := quality.Inspect(ctx, candGraph)
			if err != nil {
				return base, err
			}
			ec := evaluatedDirectedCandidate{
				res:   candRes,
				dir:   candDir,
				insp:  candInsp,
				diags: countRouteDiagonals(candGraph),
			}
			if !hasBest || directedCandidateBetter(ec, bestCand) {
				bestCand = ec
				hasBest = true
			}
		}
		if !hasBest {
			return base, nil
		}

		finished, err := finishSelectedLayout(ctx, source, input, bestCand.res, refineRoutes)
		if err != nil {
			return base, err
		}
		clearTempDirections(finished.graph, targets)
		trialRes, err := evaluateSeedResult(ctx, input, finished.graph)
		if err != nil {
			return base, err
		}
		trialDir, err := measureScopedDirection(ctx, trialRes.graph)
		if err != nil {
			return base, err
		}
		trialInsp, err := quality.Inspect(ctx, trialRes.graph)
		if err != nil {
			return base, err
		}
		trialDiags := countRouteDiagonals(trialRes.graph)

		baseRes, err := evaluateSeedResult(ctx, input, base.graph)
		if err != nil {
			return base, err
		}
		baseDir, err := measureScopedDirection(ctx, base.graph)
		if err != nil {
			return base, err
		}
		baseInsp, err := quality.Inspect(ctx, base.graph)
		if err != nil {
			return base, err
		}
		baseDiags := countRouteDiagonals(base.graph)

		// 1. Never worsen authored direction compliance, hard defects, crossings,
		// hidden terminals, or diagonal fallbacks.
		if trialDir.badness > baseDir.badness ||
			trialInsp.NodeOverlaps > baseInsp.NodeOverlaps ||
			trialInsp.RouteObstructions > baseInsp.RouteObstructions ||
			trialInsp.TextOcclusions > baseInsp.TextOcclusions ||
			trialInsp.InteriorCrossings > baseInsp.InteriorCrossings ||
			trialInsp.Crossings > baseInsp.Crossings ||
			trialInsp.HiddenTerminals > baseInsp.HiddenTerminals ||
			trialDiags > baseDiags {
			return base, nil
		}

		// 2. Require a clear net improvement (eliminating a geometric defect /
		// crossing, or improving the completed-layout score).
		improvedDefect := trialInsp.Crossings < baseInsp.Crossings ||
			trialInsp.InteriorCrossings < baseInsp.InteriorCrossings ||
			trialInsp.TextOcclusions < baseInsp.TextOcclusions ||
			trialInsp.RouteObstructions < baseInsp.RouteObstructions ||
			trialDiags < baseDiags
		improvedScore := trialRes.score.compare(baseRes.score) < 0
		if !improvedDefect && !improvedScore {
			return base, nil
		}

		// 3. Guard against growing endlessly along a single axis.
		// When aligning the container eliminates an actual crossing or geometric
		// defect without worsening layout penalty, allow a bounded aspect/area
		// trade-off; otherwise enforce tight compactness and aspect bounds.
		baseAR := graphAspect(base.graph)
		trialAR := graphAspect(trialRes.graph)
		if improvedDefect && trialRes.score.penalty <= baseRes.score.penalty {
			if trialAR > math.Max(3.0, baseAR*1.25) || trialRes.score.area > baseRes.score.area*1.15 {
				return base, nil
			}
		} else {
			if trialAR > 2.5 && trialAR > baseAR+0.05 {
				return base, nil
			}
			if trialAR > math.Max(2.25, baseAR*1.10) {
				return base, nil
			}
			if trialRes.score.area > baseRes.score.area*1.02 {
				return base, nil
			}
		}

		trialRes.seed = base.seed
		return trialRes, nil
	})
}

func clearTempDirections(g *layoutgraph.Graph, targets map[layoutgraph.EntityID]geo.Orientation) {
	if g == nil || len(g.Directions) == 0 || len(targets) == 0 {
		return
	}
	for n := range g.Directions {
		if n != nil {
			if _, ok := targets[n.ID]; ok {
				delete(g.Directions, n)
			}
		}
	}
}
