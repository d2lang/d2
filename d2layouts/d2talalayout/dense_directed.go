package d2talalayout

import (
	"context"
	"math"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

const (
	// Proactive dense-directed thresholds calibrated from empirical crossover
	// testing: trees of arbitrary size (Cyc == 0) and sparse workflow DAGs
	// (E/N <= 1.25, Cyc <= 25) stay in orthogonal regular TALA, while large
	// heavily cross-connected directed components switch proactively before
	// multi-seed annealing and global O(N^2) OVG construction.
	denseProactiveMinNodes      = 45
	denseProactiveMinEdges      = 85
	denseProactiveMinCyclomatic = 40
	denseProactiveMinRatioPct   = 145 // E/N >= 1.45
	denseProactiveMinBranching  = 15  // nodes with degree >= 3 (excludes 1->k->1 planar diamond fans)

	// Post-layout quality-gate thresholds (Layer 3): rescue below-threshold flat
	// directed diagrams whose regular orthogonal layout becomes an unusable tangled
	// mess (massive crossings and/or severe wire-channel area bloat), while keeping
	// normal everyday diagrams (<= 3 crossings across the entire corpus) untouched.
	denseQualityMinEdges      = 20
	denseQualityMinCyclomatic = 12
	denseQualityMinRatioPct   = 125 // E/N >= 1.25
	denseQualityMinBranching  = 8   // nodes with degree >= 3 (excludes planar 1->k->1 diamond fans)
	denseQualityMinCrossings  = 24
)

type denseComponentStats struct {
	proactiveDense  bool
	preferSpline    bool
	qualityEligible bool
	nonLoopEdges    int
}

func analyzeDenseComponents(g *layoutgraph.Graph) denseComponentStats {
	n := len(g.Nodes)
	if n < 2 || len(g.Edges) == 0 {
		return denseComponentStats{}
	}
	index := make(map[*layoutgraph.Node]int, n)
	for i, node := range g.Nodes {
		index[node] = i
	}
	adj := make([][]int, n)
	deg := make([]int, n)
	for _, e := range g.Edges {
		if e == nil || e.IsLoop() || e.IsInvisible {
			continue
		}
		u, okU := index[e.From]
		v, okV := index[e.To]
		if !okU || !okV || u == v {
			continue
		}
		adj[u] = append(adj[u], v)
		adj[v] = append(adj[v], u)
		deg[u]++
		deg[v]++
	}

	visited := make([]bool, n)
	queue := make([]int, 0, n)
	var stats denseComponentStats
	for i := 0; i < n; i++ {
		if visited[i] || len(adj[i]) == 0 {
			continue
		}
		visited[i] = true
		queue = append(queue[:0], i)
		compNodes := 0
		compDegSum := 0
		compBranching := 0
		for head := 0; head < len(queue); head++ {
			u := queue[head]
			compNodes++
			compDegSum += deg[u]
			if deg[u] >= 3 {
				compBranching++
			}
			for _, v := range adj[u] {
				if !visited[v] {
					visited[v] = true
					queue = append(queue, v)
				}
			}
		}
		compEdges := compDegSum / 2
		stats.nonLoopEdges += compEdges
		cyc := compEdges - compNodes + 1
		isMesh := compBranching >= denseProactiveMinBranching && compBranching*3 >= compNodes
		if isMesh && cyc >= denseProactiveMinCyclomatic && compEdges*100 >= compNodes*denseProactiveMinRatioPct {
			stats.preferSpline = true
			if compNodes >= denseProactiveMinNodes && compEdges >= denseProactiveMinEdges {
				stats.proactiveDense = true
			}
		}
		isQualityMesh := compBranching >= denseQualityMinBranching && compBranching*3 >= compNodes
		if isQualityMesh && compEdges >= denseQualityMinEdges && cyc >= denseQualityMinCyclomatic && compEdges*100 >= compNodes*denseQualityMinRatioPct {
			stats.qualityEligible = true
		}
	}
	return stats
}

func baseEligibleForDenseDirected(source *d2graph.Graph, g *layoutgraph.Graph, isFallback, explicitNonOrtho bool) bool {
	if source == nil || g == nil || source.Root == nil {
		return false
	}
	if !source.IsWholeLayout() || source.Root.IsGridDiagram() || source.Root.IsSequenceDiagram() {
		return false
	}
	if !explicitNonOrtho && g.IsRootHierarchy {
		return false
	}
	rootDir := g.Direction(nil)
	if !explicitNonOrtho && rootDir == geo.NONE {
		return false
	}
	if len(g.Nodes) < 2 || len(g.Edges) == 0 {
		return false
	}
	effRootDir := rootDir
	if effRootDir == geo.NONE {
		effRootDir = geo.Bottom
	}
	for _, n := range g.Nodes {
		if n == nil || n.FixedTopLeft != nil || n.Sequence != nil || len(n.Nears) > 0 {
			return false
		}
		if n.IsContainer() {
			if cDir := g.Direction(n); cDir != geo.NONE && cDir != effRootDir {
				return false
			}
		}
		if !explicitNonOrtho {
			if n.IsTable() || n.Icon != nil || n.IsInvisible {
				return false
			}
			if !isFallback {
				if n.Label != nil && n.Label.Position.IsOutside() {
					return false
				}
				if n.Shape != nil {
					switch n.Shape.GetType() {
					case shape.PERSON_TYPE, shape.C4_PERSON_TYPE, shape.IMAGE_TYPE:
						return false
					}
				}
			}
		}
	}
	isAncestor := func(anc, desc *layoutgraph.Node) bool {
		for cur := desc; cur != nil; cur = cur.Container {
			if cur == anc {
				return true
			}
		}
		return false
	}
	for _, e := range g.Edges {
		if e == nil {
			return false
		}
		if !explicitNonOrtho && (e.IsInvisible ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.MovingIcon.Footprint != 0) {
			return false
		}
		if e.From != nil && e.To != nil && e.From != e.To && (isAncestor(e.From, e.To) || isAncestor(e.To, e.From)) {
			return false
		}
	}
	for _, obj := range source.Objects {
		if obj.NearKey != nil || obj.IsGridDiagram() || obj.IsSequenceDiagram() {
			return false
		}
	}
	return true
}

func eligibleForDenseDirected(source *d2graph.Graph, g *layoutgraph.Graph, isFallback bool) (hierarchy.DenseRouteStyle, bool) {
	if !isFallback && source != nil && source.Root.IsNonOrthogonalHierarchy() {
		if baseEligibleForDenseDirected(source, g, false, true) {
			return hierarchy.DenseRouteSpline, true
		}
		return hierarchy.DenseRouteSpline, false
	}
	if !baseEligibleForDenseDirected(source, g, isFallback, false) {
		return hierarchy.DenseRouteSpline, false
	}
	stats := analyzeDenseComponents(g)
	if !isFallback {
		if !stats.proactiveDense {
			return hierarchy.DenseRouteSpline, false
		}
		return hierarchy.DenseRouteSpline, true
	}
	// Failure safety net: preserve orthogonal routing for giant sparse directed
	// graphs that exceed the global OVG budget, and use spline routing when dense.
	if stats.preferSpline {
		return hierarchy.DenseRouteSpline, true
	}
	return hierarchy.DenseRouteOrtho, true
}

// isOVGOrRouteLimitError reports whether runLocalSeeds failed due to an OVG or
// route-search resource limit (rather than caller cancellation, invalid input,
// or canvas dimension limits).
func isOVGOrRouteLimitError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "OVG resource limit") || strings.Contains(msg, "route search work limit")
}

func runDenseDirectedWithStyle(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	routeStyle hierarchy.DenseRouteStyle,
) (seedResult, hierarchy.DenseLayoutStats, bool, error) {
	declOrder := make(map[layoutgraph.EntityID]int, len(source.Objects))
	for i, obj := range source.Objects {
		if id, ok := input.bindings.objectIDs[obj]; ok {
			declOrder[id] = i
		}
	}
	g, err := layoutgraph.Clone(ctx, input.graph)
	if err != nil {
		return seedResult{}, hierarchy.DenseLayoutStats{}, false, err
	}
	if g.Direction(nil) == geo.NONE {
		g.Directions[nil] = geo.Bottom
	}
	for _, n := range g.Nodes {
		if n.Label != nil && n.Label.Position == label.Unset {
			if n.IsContainer() {
				n.Label.Position = label.InsideTopCenter
			} else if n.Shape != nil && (n.Shape.GetType() == shape.PERSON_TYPE || n.Shape.GetType() == shape.C4_PERSON_TYPE || n.Shape.GetType() == shape.IMAGE_TYPE) {
				n.Label.Position = label.OutsideBottomCenter
			} else {
				n.Label.Position = label.InsideMiddleCenter
			}
		}
	}
	stats, ok, err := hierarchy.LayoutDenseDirectedWithStats(ctx, g, declOrder, hierarchy.DenseLayeredOptions{
		RouteStyle: routeStyle,
	})
	if err != nil || !ok {
		return seedResult{}, stats, false, err
	}
	// Route any self-loops cleanly at final placed coordinates.
	for _, n := range g.Nodes {
		for _, loopEdge := range loops.RouteAvoidingObstacles(n, g.Nodes) {
			if loopEdge.Label != nil {
				loopEdge.Label.Position = label.InsideMiddleCenter
				loopEdge.LabelPercentage = 0.5
			}
		}
	}
	// Dense splines spread ports along the flow face, but a SQL column is a
	// fixed side port. Route only those edges against the final placement,
	// leaving the other splines and the row-aware loops above intact.
	var rows []*layoutgraph.Edge
	for _, e := range g.Edges {
		if e.HasTableColumn() && !e.IsLoop() {
			e.IsCurve = false
			if e.Label != nil && !e.Label.PositionFixed() {
				// The dense label fraction was chosen along the discarded spline.
				e.LabelPercentage = 0
			}
			rows = append(rows, e)
		}
	}
	if len(rows) > 0 {
		if err := routing.RouteEdges(ctx, g, rows); err != nil {
			return seedResult{}, stats, false, err
		}
	}
	return seedResult{graph: g, bindings: input.bindings}, stats, true, nil
}

func tryDenseDirectedLayout(ctx context.Context, source *d2graph.Graph, input seedInput, isFallback bool) (seedResult, bool, error) {
	routeStyle, eligible := eligibleForDenseDirected(source, input.graph, isFallback)
	if !eligible {
		return seedResult{}, false, nil
	}
	res, _, ok, err := runDenseDirectedWithStyle(ctx, source, input, routeStyle)
	return res, ok, err
}

// considerDenseQualityFallback implements Layer 3: if a below-threshold flat
// directed diagram finishes regular orthogonal TALA in a heavily tangled or
// severely routing-bloated state, run the ~1-3ms dense spline layout as a
// challenger and adopt it only when it produces a materially cleaner result.
func considerDenseQualityFallback(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	orthoResult seedResult,
) seedResult {
	if orthoResult.graph == nil || !baseEligibleForDenseDirected(source, input.graph, false, false) {
		return orthoResult
	}
	compStats := analyzeDenseComponents(input.graph)
	if !compStats.qualityEligible {
		return orthoResult
	}
	metrics, err := quality.Inspect(ctx, orthoResult.graph)
	if err != nil {
		return orthoResult
	}
	orthoCross := max(metrics.InteriorCrossings, int64(math.Round(metrics.Crossings)))
	if orthoCross < denseQualityMinCrossings {
		return orthoResult
	}
	if orthoCross*5 < int64(compStats.nonLoopEdges)*2 && orthoCross < 40 {
		return orthoResult
	}

	denseRes, denseStats, ok, err := runDenseDirectedWithStyle(ctx, source, input, hierarchy.DenseRouteSpline)
	if err != nil || !ok || denseRes.graph == nil || breaksRanks(ctx, orthoResult.graph, denseRes.graph) {
		return orthoResult
	}

	orthoArea, orthoLeafArea := layoutGraphAreas(orthoResult.graph)
	denseArea, _ := layoutGraphAreas(denseRes.graph)
	if orthoArea <= 0 || denseArea <= 0 {
		return orthoResult
	}
	denseCross := max(denseStats.Crossings, hierarchy.CountGeometricCrossings(denseRes.graph))
	crossTol := max(int64(4), orthoCross/8)

	// 1. Severe orthogonal wire-channel bloat (e.g. 2.2x-8x area expansion) with comparable/fewer crossings.
	if orthoArea >= denseArea*2.2 && denseCross <= orthoCross+crossTol {
		return denseRes
	}
	// 2. Severe crossing tangle rescued by >=25% fewer crossings without bloating area.
	if orthoCross >= 35 && denseCross*4 <= orthoCross*3 && denseArea <= orthoArea*1.15 {
		return denseRes
	}
	// 3. Extreme wire-sea layout (<5% of canvas occupied by nodes) with heavy crossings.
	if orthoCross >= 45 && orthoLeafArea/orthoArea < 0.05 && denseArea <= orthoArea*0.70 {
		return denseRes
	}
	return orthoResult
}

func layoutGraphAreas(g *layoutgraph.Graph) (bboxArea, leafArea float64) {
	tl, br := g.BoundingBox()
	if tl != nil && br != nil && br.X > tl.X && br.Y > tl.Y {
		bboxArea = (br.X - tl.X) * (br.Y - tl.Y)
	}
	for _, n := range g.Nodes {
		if n != nil && !n.IsContainer() && !n.IsInvisible && n.Width > 0 && n.Height > 0 {
			leafArea += n.Width * n.Height
		}
	}
	return bboxArea, leafArea
}

// applyNonOrthogonalHierarchyContainers re-routes edges strictly enclosed by
// any container declaring `shape: hierarchy { orthogonal: false }` inside an
// otherwise orthogonal layout, preserving node positions and external wires.
func applyNonOrthogonalHierarchyContainers(source *d2graph.Graph, input seedInput, selected seedResult) {
	if source == nil || selected.graph == nil {
		return
	}
	var nonOrthoIDs map[layoutgraph.EntityID]bool
	var explicitOrthoIDs map[layoutgraph.EntityID]bool
	for _, obj := range source.Objects {
		if obj == nil || obj == source.Root || obj.Hierarchy == nil {
			continue
		}
		id, ok := input.bindings.objectIDs[obj]
		if !ok {
			continue
		}
		if obj.IsNonOrthogonalHierarchy() {
			if nonOrthoIDs == nil {
				nonOrthoIDs = make(map[layoutgraph.EntityID]bool)
			}
			nonOrthoIDs[id] = true
		} else if obj.Hierarchy.Orthogonal {
			if explicitOrthoIDs == nil {
				explicitOrthoIDs = make(map[layoutgraph.EntityID]bool)
			}
			explicitOrthoIDs[id] = true
		}
	}
	if len(nonOrthoIDs) == 0 {
		return
	}

	g := selected.graph
	isAncestor := func(anc, desc *layoutgraph.Node) bool {
		for cur := desc; cur != nil; cur = cur.Container {
			if cur == anc {
				return true
			}
		}
		return false
	}
	byOwner := make(map[*layoutgraph.Node][]*layoutgraph.Edge)
	var ownerOrder []*layoutgraph.Node
	for _, e := range g.Edges {
		// Keep the row-specific side ports already chosen by the regular router.
		if e == nil || e.IsLoop() || e.IsInvisible || e.HasTableColumn() || e.From == nil || e.To == nil {
			continue
		}
		if e.From != e.To && (isAncestor(e.From, e.To) || isAncestor(e.To, e.From)) {
			continue
		}
		lca := e.From.NearestSharedAncestor(e.To)
		var owner *layoutgraph.Node
		for cur := lca; cur != nil; cur = cur.Container {
			if explicitOrthoIDs[cur.ID] {
				break
			}
			if nonOrthoIDs[cur.ID] {
				owner = cur
				break
			}
		}
		if owner == nil {
			continue
		}
		if _, seen := byOwner[owner]; !seen {
			ownerOrder = append(ownerOrder, owner)
		}
		byOwner[owner] = append(byOwner[owner], e)
	}
	for _, owner := range ownerOrder {
		dir := g.Direction(owner)
		for p := owner.Container; dir == geo.NONE && p != nil; p = p.Container {
			dir = g.Direction(p)
		}
		if dir == geo.NONE {
			dir = g.Direction(nil)
		}
		if dir == geo.NONE {
			dir = geo.Bottom
		}
		hierarchy.RouteNonOrthogonalSubgraphEdges(g, byOwner[owner], dir)
	}
}
