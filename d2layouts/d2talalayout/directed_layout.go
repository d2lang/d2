package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

type scopedDirectionMetrics struct {
	directedTotal         int
	directedSepForward    int
	directedCenterForward int
	directedPerp          int
	directedBackward      int
	directedLeafBackward  int
	neutralTotal          int
	neutralSepForward     int
	neutralBackward       int
	badness               float64
}

func childInScope(node, scope *layoutgraph.Node) *layoutgraph.Node {
	cur := node
	for depth := 0; cur != nil && cur.Container != scope && depth < layoutgraph.MaxTopologyDepth; depth++ {
		cur = cur.Container
	}
	if cur != nil && cur.Container != scope {
		return nil
	}
	return cur
}

// measureScopedDirection evaluates how well a finished layout honors every
// explicitly directed scope (root or container), without applying any parent's
// direction to inner container scopes. Parallel edges between the same ordered
// pair of sibling blocks count once so repeated return arrows cannot outweigh
// an entire forward workflow.
func measureScopedDirection(ctx context.Context, g *layoutgraph.Graph) (scopedDirectionMetrics, error) {
	var m scopedDirectionMetrics
	if len(g.Directions) == 0 || len(g.Edges) == 0 {
		return m, nil
	}
	guard, err := limits.NewWorkGuard(ctx, "ScopedDirection", limits.MaxEngineWorkUnits)
	if err != nil {
		return m, err
	}

	scopeHasDirected := make(map[*layoutgraph.Node]bool, len(g.Directions))
	for _, e := range g.Edges {
		if err := guard.Step(); err != nil {
			return m, err
		}
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to {
			continue
		}
		lca := from.NearestSharedAncestor(to)
		if g.Direction(lca) == geo.NONE {
			continue
		}
		a, b := childInScope(from, lca), childInScope(to, lca)
		if a != nil && b != nil && a != b {
			scopeHasDirected[lca] = true
		}
	}

	const maxScopedLeafPairWeight = 4
	type scopedPair struct {
		scope, a, b *layoutgraph.Node
		directed    bool
	}
	type scopedEndpointPair struct {
		from, to *layoutgraph.Node
	}
	type pairAgg struct {
		directed     bool
		along        float64
		crossDist    float64
		sep          float64
		hasChildDesc bool
		allEpSepFwd  bool
		minEpSep     float64
	}
	flowMetrics := func(u, v *layoutgraph.Node, dir geo.Orientation) (along, crossDist, sep float64) {
		uc, vc := u.Center(), v.Center()
		switch dir {
		case geo.Right:
			return vc.X - uc.X, math.Abs(vc.Y - uc.Y), v.TopLeft.X - (u.TopLeft.X + u.Width)
		case geo.Left:
			return uc.X - vc.X, math.Abs(vc.Y - uc.Y), u.TopLeft.X - (v.TopLeft.X + v.Width)
		case geo.Top:
			return uc.Y - vc.Y, math.Abs(vc.X - uc.X), u.TopLeft.Y - (v.TopLeft.Y + v.Height)
		default:
			return vc.Y - uc.Y, math.Abs(vc.X - uc.X), v.TopLeft.Y - (u.TopLeft.Y + u.Height)
		}
	}

	pairOrder := make([]scopedPair, 0, len(g.Edges))
	pairs := make(map[scopedPair]*pairAgg)
	var seenEndpoints map[scopedEndpointPair]bool
	var leafBackCounts map[scopedPair]int

	for _, e := range g.Edges {
		if err := guard.Step(); err != nil {
			return m, err
		}
		if e.IsInvisible || e.IsLoop() || e.From == e.To {
			continue
		}
		from, to, directed := e.DirectedEndpoints()
		if !directed {
			from, to = e.From, e.To
		}
		lca := from.NearestSharedAncestor(to)
		dir := g.Direction(lca)
		if dir == geo.NONE {
			continue
		}
		if !directed && scopeHasDirected[lca] {
			continue
		}
		a, b := childInScope(from, lca), childInScope(to, lca)
		if a == nil || b == nil || a == b || a.TopLeft == nil || b.TopLeft == nil {
			continue
		}
		along, crossDist, sep := flowMetrics(a, b, dir)
		epSepFwd := false
		epSep := sep
		if (from != a || to != b) && from.TopLeft != nil && to.TopLeft != nil {
			_, _, epSep = flowMetrics(from, to, dir)
			epSepFwd = epSep >= -2
		}

		key := scopedPair{lca, a, b, directed}
		if directed && sep < -2 && !epSepFwd && along < -10 && leafBackCounts[key] < maxScopedLeafPairWeight {
			epKey := scopedEndpointPair{from, to}
			if !seenEndpoints[epKey] {
				if seenEndpoints == nil {
					seenEndpoints = make(map[scopedEndpointPair]bool)
					leafBackCounts = make(map[scopedPair]int)
				}
				seenEndpoints[epKey] = true
				leafBackCounts[key]++
				m.directedLeafBackward++
			}
		}
		agg := pairs[key]
		if agg == nil {
			agg = &pairAgg{
				directed:     directed,
				along:        along,
				crossDist:    crossDist,
				sep:          sep,
				hasChildDesc: from != a || to != b,
				allEpSepFwd:  epSepFwd,
				minEpSep:     epSep,
			}
			pairs[key] = agg
			pairOrder = append(pairOrder, key)
		} else {
			if from != a || to != b {
				agg.hasChildDesc = true
			}
			if !epSepFwd {
				agg.allEpSepFwd = false
			}
			if epSep < agg.minEpSep {
				agg.minEpSep = epSep
			}
		}
	}

	for _, key := range pairOrder {
		agg := pairs[key]
		sep := agg.sep
		if sep < -2 && agg.hasChildDesc && agg.allEpSepFwd {
			sep = agg.minEpSep
		}
		if agg.directed {
			m.directedTotal++
			if sep >= -2 {
				m.directedSepForward++
				m.directedCenterForward++
			} else if agg.along > 10 && agg.along >= agg.crossDist*0.5 {
				m.directedCenterForward++
			} else if agg.along < -10 {
				m.directedBackward++
			} else {
				m.directedPerp++
			}
		} else {
			m.neutralTotal++
			if sep >= -2 {
				m.neutralSepForward++
			} else if agg.along < -10 {
				m.neutralBackward++
			}
		}
	}

	m.badness = 4.0*float64(m.directedBackward) +
		2.0*float64(m.directedPerp) +
		0.75*float64(m.directedCenterForward-m.directedSepForward) +
		1.5*float64(m.neutralBackward) +
		0.5*float64(m.neutralTotal-m.neutralSepForward-m.neutralBackward)
	return m, guard.Finish()
}

// isForwardCrosshatchEdge reports whether a 2-point straight abducted cluster
// edge respects its enclosing directed scope's forward orientation (or sits in
// an undirected scope). Crosshatches that run sideways or backward against an
// explicit direction remain eligible for directed re-layering.
func isForwardCrosshatchEdge(g *layoutgraph.Graph, e *layoutgraph.Edge) bool {
	if e == nil || len(e.Points) != 2 || e.From == nil || e.To == nil || e.From == e.To {
		return false
	}
	from, to, directed := e.DirectedEndpoints()
	if !directed {
		return true
	}
	lca := from.NearestSharedAncestor(to)
	dir := g.Direction(lca)
	if dir == geo.NONE {
		return true
	}
	a, b := childInScope(from, lca), childInScope(to, lca)
	if a == nil || b == nil || a == b || a.TopLeft == nil || b.TopLeft == nil {
		return false
	}
	var sep float64
	switch dir {
	case geo.Right:
		sep = b.TopLeft.X - (a.TopLeft.X + a.Width)
	case geo.Left:
		sep = a.TopLeft.X - (b.TopLeft.X + b.Width)
	case geo.Top:
		sep = a.TopLeft.Y - (b.TopLeft.Y + b.Height)
	default:
		sep = b.TopLeft.Y - (a.TopLeft.Y + a.Height)
	}
	return sep >= -2
}

func countRouteDiagonals(g *layoutgraph.Graph) int {
	var crosshatchEdges map[*layoutgraph.Edge]bool
	if len(g.Clusters) > 0 {
		crosshatchEdges = make(map[*layoutgraph.Edge]bool)
		for _, c := range g.Clusters {
			if c == nil {
				continue
			}
			for _, abd := range c.EdgeAbductions {
				if abd != nil && abd.Edge != nil {
					crosshatchEdges[abd.Edge] = true
				}
			}
		}
	}
	n := 0
	for _, e := range g.Edges {
		if e.IsInvisible || e.IsCurve {
			continue
		}
		// Intentional cluster crosshatching converts multi-target cluster fans
		// into 2-point straight lines; StraightEdgesFallback explicitly skips
		// cluster nodes, so a forward-aligned 2-point abducted cluster edge is
		// an intentional crosshatch rather than a diagonal fallback.
		if crosshatchEdges[e] && isForwardCrosshatchEdge(g, e) {
			continue
		}
		for i := 0; i+1 < len(e.Points); i++ {
			a, b := e.Points[i], e.Points[i+1]
			if math.Abs(b.X-a.X) > 1 && math.Abs(b.Y-a.Y) > 1 {
				n++
			}
		}
	}
	return n
}

// muchTighter reports whether a directed candidate, tried only because
// connections rank in written order, is kept although it does not score
// better: it adds no crossing, cuts both the area and the wire length by a
// fifth, and adds at most one bend per connection.
func muchTighter(before, after layoutScore, beforeInsp, afterInsp quality.Metrics, edgeCount int) bool {
	return afterInsp.Crossings <= beforeInsp.Crossings &&
		after.area <= before.area*0.8 &&
		afterInsp.RouteLength <= beforeInsp.RouteLength*0.8 &&
		after.penalty <= before.penalty+0.5*float64(edgeCount)
}

func graphAspect(g *layoutgraph.Graph) float64 {
	tl, br := g.BoundingBox()
	if tl == nil || br == nil {
		return 1
	}
	w := math.Max(1, br.X-tl.X)
	h := math.Max(1, br.Y-tl.Y)
	if w >= h {
		return w / h
	}
	return h / w
}

func graphMaxDim(g *layoutgraph.Graph) float64 {
	tl, br := g.BoundingBox()
	if tl == nil || br == nil {
		return 0
	}
	return math.Max(br.X-tl.X, br.Y-tl.Y)
}

type evaluatedDirectedCandidate struct {
	res   seedResult
	dir   scopedDirectionMetrics
	diags int
}

// Directed variants clone the same graph and can route independently.
// Compare them in order so ties always favor the first variant.
func bestDirectedVariant(
	ctx context.Context,
	input seedInput,
	base *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	authoredNears map[layoutgraph.EntityID]bool,
	variants []engine.DirectedCandidateOptions,
	temporary map[layoutgraph.EntityID]geo.Orientation,
) (evaluatedDirectedCandidate, error) {
	type outcome struct {
		candidate evaluatedDirectedCandidate
		err       error
	}
	outcomes := make([]outcome, len(variants))
	run := func(i int) {
		out := &outcomes[i]
		defer recoverAsError("directed variant", &out.err)
		g, err := engine.DirectedScopeCandidate(ctx, base, input.graph, declOrder, authoredNears, variants[i])
		if err != nil || g == base {
			out.err = err
			return
		}
		// Score direction compliance only against authored scopes.
		clearTempDirections(g, temporary)
		res, err := evaluateSeedResult(ctx, input, g)
		if err != nil {
			out.err = err
			return
		}
		dir, err := measureScopedDirection(ctx, g)
		if err != nil {
			out.err = err
			return
		}
		out.candidate = evaluatedDirectedCandidate{res: res, dir: dir, diags: countRouteDiagonals(g)}
	}
	if !runParallelTrials(ctx, len(variants), base, run) {
		for i := range variants {
			run(i)
			if outcomes[i].err != nil {
				break
			}
		}
	}
	var best evaluatedDirectedCandidate
	for i := range outcomes {
		if outcomes[i].err != nil {
			return evaluatedDirectedCandidate{}, outcomes[i].err
		}
		c := &outcomes[i].candidate
		if c.res.graph != nil && (best.res.graph == nil || directedCandidateBetter(*c, best)) {
			best = *c
		}
	}
	return best, nil
}

// directedCandidateBetter defines a strict weak ordering over directed trials.
func directedCandidateBetter(a, b evaluatedDirectedCandidate) bool {
	// 1. Minimize hard geometric defects first.
	aHard := a.res.metrics.NodeOverlaps + a.res.metrics.RouteObstructions + a.res.metrics.TextOcclusions
	bHard := b.res.metrics.NodeOverlaps + b.res.metrics.RouteObstructions + b.res.metrics.TextOcclusions
	if aHard != bHard {
		return aHard < bHard
	}
	// 2. Better direction compliance (exact multiples of 0.25), breaking ties on
	// fewer backward distinct leaf-to-leaf cross-container edges.
	if a.dir.badness != b.dir.badness {
		return a.dir.badness < b.dir.badness
	}
	if a.dir.directedLeafBackward != b.dir.directedLeafBackward {
		return a.dir.directedLeafBackward < b.dir.directedLeafBackward
	}
	// 3. Fewer real interior crossings, then fewer total scored crossings.
	if a.res.metrics.InteriorCrossings != b.res.metrics.InteriorCrossings {
		return a.res.metrics.InteriorCrossings < b.res.metrics.InteriorCrossings
	}
	if a.res.metrics.Crossings != b.res.metrics.Crossings {
		return a.res.metrics.Crossings < b.res.metrics.Crossings
	}
	// 4. Fewer hidden terminals and diagonals.
	if a.res.metrics.HiddenTerminals != b.res.metrics.HiddenTerminals {
		return a.res.metrics.HiddenTerminals < b.res.metrics.HiddenTerminals
	}
	if a.diags != b.diags {
		return a.diags < b.diags
	}
	// 5. Combine bend/label penalty, wire length, and scale-invariant log-area
	// compactness so a wide, sparse layout does not beat a compact, well-aligned
	// candidate over one or two minor orthogonal bends.
	aScore := a.res.score.penalty + 0.12*a.res.metrics.RouteLength + 10.0*math.Log(math.Max(1, a.res.score.area))
	bScore := b.res.score.penalty + 0.12*b.res.metrics.RouteLength + 10.0*math.Log(math.Max(1, b.res.score.area))
	if aScore != bScore {
		return aScore < bScore
	}
	if cmpScore := a.res.score.compare(b.res.score); cmpScore != 0 {
		return cmpScore < 0
	}
	return a.res.metrics.RouteLength < b.res.metrics.RouteLength
}

// countCrowdedDirectedHubs counts stretch-eligible rectangular leaves in
// explicitly directed scopes that were bloated by uniform prescaling or have
// edges spilling onto non-forward side walls despite high distinct-neighbor
// forward degree.
func countCrowdedDirectedHubs(
	g, measured *layoutgraph.Graph,
	authoredNears, fixedSize map[layoutgraph.EntityID]bool,
	requireBloated bool,
) int {
	if g == nil || measured == nil || g.IsRootHierarchy {
		return 0
	}
	measuredByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(measured.Nodes))
	for _, m := range measured.Nodes {
		if m != nil {
			measuredByID[m.ID] = m
		}
	}
	crowded := 0
	for _, n := range g.Nodes {
		if n == nil || n.TopLeft == nil {
			continue
		}
		dir := g.Direction(n.Container)
		if dir == geo.NONE {
			continue
		}
		horizontal := dir.IsHorizontal()
		m := measuredByID[n.ID]
		if !hierarchy.IsStretchableDirectedLeaf(n, m, n.Container, horizontal, authoredNears, fixedSize) {
			continue
		}
		inPeers := make(map[*layoutgraph.Node]struct{})
		outPeers := make(map[*layoutgraph.Node]struct{})
		sideEdges := 0
		for _, e := range n.Edges {
			if e.IsInvisible || e.IsLoop() {
				continue
			}
			a, b, ok := e.DirectedEndpoints()
			if ok {
				aBlock, bBlock := childInScope(a, n.Container), childInScope(b, n.Container)
				if aBlock != nil && bBlock != nil && aBlock != bBlock {
					if a == n {
						outPeers[b] = struct{}{}
					} else if b == n {
						inPeers[a] = struct{}{}
					}
				}
			}
			if len(e.Points) >= 2 {
				var p, q *geo.Point
				if e.From == n {
					p, q = e.Points[0], e.Points[1]
				} else {
					p, q = e.Points[len(e.Points)-1], e.Points[len(e.Points)-2]
				}
				const tol = 1.0
				if horizontal && math.Abs(p.X-q.X) <= tol && (math.Abs(p.Y-n.TopLeft.Y) <= tol || math.Abs(p.Y-(n.TopLeft.Y+n.Height)) <= tol) ||
					!horizontal && math.Abs(p.Y-q.Y) <= tol && (math.Abs(p.X-n.TopLeft.X) <= tol || math.Abs(p.X-(n.TopLeft.X+n.Width)) <= tol) {
					sideEdges++
				}
			}
		}
		maxDeg := max(len(inPeers), len(outPeers))
		bloatedDepth := m.DesiredWidth == nil && m.DesiredHeight == nil &&
			((horizontal && n.Width > m.Width+4) || (!horizontal && n.Height > m.Height+4))
		if maxDeg >= 4 && (bloatedDepth || (!requireBloated && sideEdges >= 2)) {
			crowded++
		}
	}
	return crowded
}

// directedScopeInputs collects what a scoped layered layout reads from the D2
// graph: the declaration order of objects, the objects placed near another,
// and the grid and sequence diagrams, whose size is fixed.
func directedScopeInputs(source *d2graph.Graph, input seedInput) (declOrder map[layoutgraph.EntityID]int, authoredNears, fixedSize map[layoutgraph.EntityID]bool) {
	declOrder = make(map[layoutgraph.EntityID]int, len(source.Objects))
	authoredNears = make(map[layoutgraph.EntityID]bool)
	fixedSize = make(map[layoutgraph.EntityID]bool)
	for i, obj := range source.Objects {
		id, ok := input.bindings.objectIDs[obj]
		if !ok {
			continue
		}
		declOrder[id] = i
		if obj.NearKey != nil {
			authoredNears[id] = true
		}
		if obj.IsGridDiagram() || obj.IsSequenceDiagram() {
			fixedSize[id] = true
		}
	}
	for _, n := range input.graph.Nodes {
		if len(n.Nears) > 0 {
			authoredNears[n.ID] = true
		}
	}
	return declOrder, authoredNears, fixedSize
}

// considerDirectedScopes builds scoped layered candidates against the finished
// incumbent when explicit direction settings leave meaningful room for
// directional improvement, and adopts the cleanest finished variant when it
// improves direction fidelity (or removes diagonals / hub crowding) without
// making the drawing significantly uglier.
func considerDirectedScopes(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, refineRoutes bool) (seedResult, error) {
	if len(input.graph.Directions) == 0 || len(incumbent.graph.Nodes) < 2 || len(incumbent.graph.Edges) == 0 {
		return incumbent, nil
	}
	nodeCount := len(incumbent.graph.Nodes)
	edgeCount := len(incumbent.graph.Edges)
	if nodeCount > 250 || edgeCount > 300 {
		return incumbent, nil
	}

	declOrder, authoredNears, fixedSize := directedScopeInputs(source, input)
	base, err := selectDirectedScopes(ctx, source, input, incumbent, declOrder, authoredNears, fixedSize, refineRoutes, false)
	if err != nil {
		return incumbent, err
	}
	return considerAlignedHierarchicalContainers(ctx, source, input, incumbent, base, declOrder, authoredNears, fixedSize, refineRoutes)
}

func selectDirectedScopes(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	incumbent seedResult,
	declOrder map[layoutgraph.EntityID]int,
	authoredNears, fixedSize map[layoutgraph.EntityID]bool,
	refineRoutes, sidewaysTables bool,
) (seedResult, error) {
	nodeCount := len(incumbent.graph.Nodes)
	edgeCount := len(incumbent.graph.Edges)

	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		beforeDir, err := measureScopedDirection(ctx, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
		beforeDiags := countRouteDiagonals(incumbent.graph)

		beforeCrowded := 0
		beforeCrowdedComputed := false
		requireBloated := edgeCount > 60
		// forWrittenOrder is set when the layout is already forward and the
		// directed placement is tried only because connections rank in written
		// order.
		forWrittenOrder := false
		if beforeDir.badness <= 0 && beforeDiags == 0 {
			// When the layout is already 100% forward with zero diagonals, only
			// consider hub stretching on graphs eligible for dynamic face ports;
			// above 60 edges, only trigger for prescaler-bloated hubs so dense
			// non-hub DAGs incur zero extra work.
			if nodeCount <= 80 && edgeCount <= 100 {
				beforeCrowded = countCrowdedDirectedHubs(incumbent.graph, input.graph, authoredNears, fixedSize, requireBloated)
				beforeCrowdedComputed = true
			}
			if beforeCrowded == 0 {
				// The written order can make the flat ranking forward where the
				// directed placement, which keeps the same order, lays the
				// scopes out much tighter.
				if !hierarchy.HasWrittenOrder(ctx) {
					return incumbent, nil
				}
				forWrittenOrder = true
			}
		}

		beforeLoops := countLoopCollisions(incumbent.graph)
		beforeEval, err := evaluateSeedResult(ctx, input, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
		beforeScore, beforeInsp := beforeEval.score, beforeEval.metrics

		hasContainers := false
		for _, n := range incumbent.graph.Nodes {
			if n.IsContainer() {
				hasContainers = true
				break
			}
		}

		// Monotonic cubic routing-work budget matching hierarchyPlacementBudget:
		// smaller graphs try compact/standard × endpoint-alignment variants;
		// large or dense graphs run a single compact pass.
		const routingWork = 128 * 1024
		workCost := int64(max(1, nodeCount)) * int64(max(1, nodeCount)) * int64(max(1, edgeCount))
		maxTrials := int(max(1, min(4, routingWork/workCost)))
		if beforeDir.badness <= 0 && beforeDiags == 0 && (nodeCount > 45 || edgeCount > 50) {
			maxTrials = 1
		}

		var variants []engine.DirectedCandidateOptions
		if maxTrials == 1 {
			variants = []engine.DirectedCandidateOptions{
				{Compact: true, AlignEndpoints: hasContainers && edgeCount <= 80, FixedSize: fixedSize},
			}
		} else {
			variants = []engine.DirectedCandidateOptions{
				{Compact: false, FixedSize: fixedSize},
				{Compact: true, FixedSize: fixedSize},
			}
			if hasContainers && maxTrials >= 3 {
				variants = append(variants,
					engine.DirectedCandidateOptions{Compact: false, AlignEndpoints: true, FixedSize: fixedSize},
					engine.DirectedCandidateOptions{Compact: true, AlignEndpoints: true, FixedSize: fixedSize},
				)
			}
		}
		if len(variants) > maxTrials {
			variants = variants[:maxTrials]
		}
		tryLatest := maxTrials >= 2 && nodeCount <= 40 && edgeCount <= 55

		for i := range variants {
			variants[i].SidewaysTables = sidewaysTables
		}
		bestCand, err := bestDirectedVariant(ctx, input, incumbent.graph, declOrder, authoredNears, variants, nil)
		if err != nil || bestCand.res.graph == nil {
			return incumbent, err
		}
		if tryLatest && (bestCand.res.metrics.InteriorCrossings > 0 || bestCand.res.metrics.Crossings > 0) {
			latest, err := bestDirectedVariant(ctx, input, incumbent.graph, declOrder, authoredNears, []engine.DirectedCandidateOptions{{
				LatestRanks: true, FixedSize: fixedSize, SidewaysTables: sidewaysTables, SkipDuplicate: true,
			}}, nil)
			if err != nil {
				return incumbent, err
			}
			if latest.res.graph != nil && directedCandidateBetter(latest, bestCand) {
				bestCand = latest
			}
		}

		finishAndAccept := func(pick evaluatedDirectedCandidate) (seedResult, bool, error) {
			// Finish the winning candidate through the exact same
			// finishSelectedLayout pipeline already applied to incumbent so every
			// comparison is apples-to-apples and sibling-fan refinement runs once.
			if sidewaysTables {
				restore := engine.WithSidewaysTables(pick.res.graph)
				defer restore()
			}
			finishedCand, err := finishSelectedLayout(ctx, source, input, pick.res, refineRoutes)
			if err != nil {
				return incumbent, false, err
			}
			if sidewaysTables {
				// Restore authored KeepsDirection on the returned graph (which may be a clone)
				// so subsequent passes and metadata validation see immutable metadata.
				finishedCand.graph.RootKeepsDirection = input.graph.RootKeepsDirection
				origKeeps := make(map[layoutgraph.EntityID]bool, len(input.graph.Nodes))
				for _, n := range input.graph.Nodes {
					if n != nil && n.KeepsDirection {
						origKeeps[n.ID] = true
					}
				}
				for _, n := range finishedCand.graph.Nodes {
					if n != nil {
						n.KeepsDirection = origKeeps[n.ID]
					}
				}
			}
			candRes, err := evaluateSeedResult(ctx, input, finishedCand.graph)
			if err != nil {
				return incumbent, false, err
			}
			afterDir, err := measureScopedDirection(ctx, candRes.graph)
			if err != nil {
				return incumbent, false, err
			}
			afterInsp := candRes.metrics

			candidate := candRes
			afterDiags := countRouteDiagonals(candidate.graph)
			afterLoops := countLoopCollisions(candidate.graph)
			candGraph := candidate.graph

			// 1. Never introduce hard geometric defects, loop collisions, or new diagonal fallbacks.
			if afterInsp.NodeOverlaps > beforeInsp.NodeOverlaps ||
				afterInsp.RouteObstructions > beforeInsp.RouteObstructions ||
				afterInsp.TextOcclusions > beforeInsp.TextOcclusions ||
				afterLoops > beforeLoops ||
				afterDiags > beforeDiags {
				return incumbent, false, nil
			}
			dirGain := beforeDir.badness - afterDir.badness
			if afterInsp.HiddenTerminals > beforeInsp.HiddenTerminals && dirGain < 6 && afterDiags >= beforeDiags {
				return incumbent, false, nil
			}

			beforeAR := graphAspect(incumbent.graph)
			afterAR := graphAspect(candGraph)
			areaRatio := candidate.score.area / math.Max(1, beforeScore.area)
			lenRatio := 1.0
			if beforeInsp.RouteLength > 0 {
				lenRatio = afterInsp.RouteLength / beforeInsp.RouteLength
			}

			if dirGain <= 0 {
				if afterDir.badness > beforeDir.badness {
					return incumbent, false, nil
				}
				// Never trade real interior crossings or severe ribbon flattening
				// when there is zero directional gain.
				if afterInsp.InteriorCrossings > beforeInsp.InteriorCrossings {
					return incumbent, false, nil
				}
				if afterAR > 3.0*beforeAR && afterAR > 4.0 {
					return incumbent, false, nil
				}
				if !beforeCrowdedComputed {
					beforeCrowded = countCrowdedDirectedHubs(incumbent.graph, input.graph, authoredNears, fixedSize, requireBloated)
					beforeCrowdedComputed = true
				}
				afterCrowded := countCrowdedDirectedHubs(candGraph, input.graph, authoredNears, fixedSize, requireBloated)
				betterCross := afterInsp.InteriorCrossings < beforeInsp.InteriorCrossings ||
					(afterInsp.InteriorCrossings == beforeInsp.InteriorCrossings && afterInsp.Crossings < beforeInsp.Crossings)
				betterDiag := afterInsp.Crossings <= beforeInsp.Crossings && afterDiags < beforeDiags
				hubAreaCap := beforeScore.area * 1.65
				hubLenOK := true
				if hasContainers {
					hubAreaCap = beforeScore.area * 1.25
					hubLenOK = lenRatio <= 1.15
				}
				betterHub := afterInsp.Crossings <= beforeInsp.Crossings && afterDiags <= beforeDiags &&
					afterInsp.HiddenTerminals <= beforeInsp.HiddenTerminals &&
					afterCrowded < beforeCrowded && candidate.score.area <= hubAreaCap && hubLenOK
				betterScore := afterInsp.Crossings <= beforeInsp.Crossings && afterDiags <= beforeDiags &&
					candidate.score.compare(beforeScore) < 0 && candidate.score.area <= beforeScore.area*1.15
				betterLeafDir := afterInsp.Crossings <= beforeInsp.Crossings && afterDiags <= beforeDiags &&
					afterInsp.HiddenTerminals <= beforeInsp.HiddenTerminals &&
					afterDir.directedLeafBackward < beforeDir.directedLeafBackward &&
					candidate.score.area <= beforeScore.area*1.25 && lenRatio <= 1.25
				betterCompact := forWrittenOrder && muchTighter(beforeScore, candidate.score, beforeInsp, afterInsp, edgeCount)
				if betterCross || betterDiag || betterHub || betterScore || betterLeafDir || betterCompact {
					candidate.seed = incumbent.seed
					return candidate, true, nil
				}
				return incumbent, false, nil
			}

			// Positive direction gain: enforce principled, monotonic quality
			// guardrails so direction is not forced when it makes the drawing
			// significantly uglier.
			extraCross := afterInsp.Crossings - beforeInsp.Crossings
			extraInterior := float64(afterInsp.InteriorCrossings - beforeInsp.InteriorCrossings)
			worstExtraCross := math.Max(extraCross, extraInterior)

			// 2. Crossing blowup caps:
			// - If the incumbent had zero backward edges and zero diagonals (only
			//   perpendicular sibling edges), reject extra crossings unless a large
			//   share of the diagram was perpendicular and crossings rise by <= 1.
			if beforeDir.directedBackward == 0 && beforeDiags == 0 && worstExtraCross > 0 {
				if beforeDir.directedPerp*3 < beforeDir.directedTotal || worstExtraCross > 1 {
					return incumbent, false, nil
				}
			}
			// - Require crossing increases >= 4 to be earned by proportionate
			//   directional gains (or eliminated hard text/terminal/diagonal
			//   readability defects), and reject planar-to-tangle blowups.
			readabilityGain := 4*float64(max(0, beforeInsp.TextOcclusions-afterInsp.TextOcclusions)) +
				2*float64(max(0, beforeInsp.HiddenTerminals-afterInsp.HiddenTerminals)) +
				4*float64(max(0, beforeDiags-afterDiags))
			// For dense, already-crossing graphs where the incumbent violates the
			// explicit direction on a large share of edges (>=40% backward) and the
			// candidate achieves 100% forward compliance, use a lighter crossing-to-
			// direction ratio so improvements to the sideways incumbent do not block
			// explicit direction on non-planar bipartite DAGs like K_{5,5}.
			crossRatio := 2.5
			if afterDir.badness == 0 && beforeInsp.Crossings >= 10 &&
				beforeDir.directedTotal > 0 && beforeDir.directedBackward*5 >= beforeDir.directedTotal*2 {
				crossRatio = 1.25
			}
			if worstExtraCross >= 4 && (dirGain+readabilityGain < crossRatio*worstExtraCross || worstExtraCross > 40) {
				return incumbent, false, nil
			}
			if beforeInsp.Crossings == 0 && beforeDiags == 0 &&
				(afterInsp.Crossings >= 10 || afterInsp.InteriorCrossings >= 10) {
				return incumbent, false, nil
			}
			if beforeDiags == 0 && worstExtraCross >= 2 && dirGain <= 6 &&
				(afterInsp.Crossings >= beforeInsp.Crossings*2 || afterInsp.InteriorCrossings >= beforeInsp.InteriorCrossings*2) {
				return incumbent, false, nil
			}

			// 3. Area and decoupled aspect-ratio bloat caps.
			if areaRatio > 2.2 && afterDiags >= beforeDiags && beforeDir.directedSepForward > 0 &&
				(worstExtraCross > 0 || areaRatio > 2.8) {
				return incumbent, false, nil
			}
			if afterAR > 3.0*beforeAR && afterAR > 5.0 {
				if areaRatio > 1.8 || (afterDir.directedBackward > 0 && afterAR > 6.0 && graphMaxDim(candGraph) > 1500) {
					return incumbent, false, nil
				}
			}

			// 4. Simultaneous crossing + wire-length/area degradation caps.
			if worstExtraCross > 0 && beforeDiags == 0 {
				if lenRatio > 2.2 || (areaRatio > 2.0 && lenRatio > 2.0) ||
					(beforeInsp.InteriorCrossings <= 1 && worstExtraCross >= 2 && lenRatio > 1.8) {
					return incumbent, false, nil
				}
			}

			// 5. Undirected/bidirectional-only scopes should never double wire
			// length or add crossings just to enforce declaration-order layering.
			if beforeDir.directedTotal == 0 && (worstExtraCross > 0 || lenRatio > 2.0) {
				return incumbent, false, nil
			}

			candidate.seed = incumbent.seed
			return candidate, true, nil
		}

		// When the best rigid directed layout still has a backward edge across
		// containers, test splitting disconnected interior subcomponents of
		// multi-rank cyclic containers across ranks. Promote the split layout
		// only if it improves direction/quality AND passes all acceptance caps,
		// otherwise fall back cleanly to the best rigid candidate.
		if hasContainers && bestCand.dir.directedBackward > 0 {
			splitOpts := []engine.DirectedCandidateOptions{
				{Compact: true, AlignEndpoints: true, SplitCyclicContainers: true, FixedSize: fixedSize},
			}
			if maxTrials >= 3 {
				splitOpts = append(splitOpts, engine.DirectedCandidateOptions{
					Compact: false, AlignEndpoints: true, SplitCyclicContainers: true, FixedSize: fixedSize,
				})
			}
			// The trial budget may have excluded one or both aligned placements.
			// Only suppress a duplicate when we actually tried its rigid variant.
			for i := range splitOpts {
				splitOpts[i].SidewaysTables = sidewaysTables
				for _, tried := range variants {
					if tried.AlignEndpoints && tried.Compact == splitOpts[i].Compact {
						splitOpts[i].SkipDuplicate = true
					}
				}
			}
			bestSplit, err := bestDirectedVariant(ctx, input, incumbent.graph, declOrder, authoredNears, splitOpts, nil)
			if err != nil {
				return incumbent, err
			}
			if bestSplit.res.graph != nil && directedCandidateBetter(bestSplit, bestCand) {
				res, accepted, err := finishAndAccept(bestSplit)
				if err != nil {
					return incumbent, err
				}
				if accepted {
					return res, nil
				}
			}
		}

		res, accepted, err := finishAndAccept(bestCand)
		if err != nil || accepted || sidewaysTables || !engine.TablesTurnSideways(incumbent.graph) {
			return res, err
		}
		// A table's side row ports can cost a candidate routed along the
		// table's scope a crossing that sideways routing, used before such a
		// scope kept its direction with tables, avoids. Choose and judge the
		// candidates once more with those tables routed sideways, so the
		// rescue still takes what it took before.
		return selectDirectedScopes(ctx, source, input, incumbent, declOrder, authoredNears, fixedSize, refineRoutes, true)
	})
}
