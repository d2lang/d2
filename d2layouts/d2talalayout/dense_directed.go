package d2talalayout

import (
	"context"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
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
)

type denseComponentStats struct {
	proactiveDense bool
	preferSpline   bool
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
		cyc := compEdges - compNodes + 1
		isMesh := compBranching >= denseProactiveMinBranching && compBranching*3 >= compNodes
		if isMesh && cyc >= denseProactiveMinCyclomatic && compEdges*100 >= compNodes*denseProactiveMinRatioPct {
			stats.preferSpline = true
			if compNodes >= denseProactiveMinNodes && compEdges >= denseProactiveMinEdges {
				stats.proactiveDense = true
			}
		}
	}
	return stats
}

func eligibleForDenseDirected(source *d2graph.Graph, g *layoutgraph.Graph, isFallback bool) (hierarchy.DenseRouteStyle, bool) {
	if source == nil || g == nil || source.Root == nil {
		return hierarchy.DenseRouteSpline, false
	}
	if !source.IsWholeLayout() || source.Root.IsGridDiagram() || source.Root.IsSequenceDiagram() || g.IsRootHierarchy {
		return hierarchy.DenseRouteSpline, false
	}
	if g.Direction(nil) == geo.NONE {
		return hierarchy.DenseRouteSpline, false
	}
	nodeCount := len(g.Nodes)
	if nodeCount < 2 || len(g.Edges) == 0 || len(g.Containers[nil]) != nodeCount {
		return hierarchy.DenseRouteSpline, false
	}
	for _, n := range g.Nodes {
		if n == nil || n.IsContainer() || n.FixedTopLeft != nil || n.Sequence != nil ||
			n.IsTable() || n.Icon != nil || len(n.Nears) > 0 || n.IsInvisible {
			return hierarchy.DenseRouteSpline, false
		}
		if !isFallback {
			if n.Label != nil && n.Label.Position.IsOutside() {
				return hierarchy.DenseRouteSpline, false
			}
			if n.Shape != nil {
				switch n.Shape.GetType() {
				case shape.PERSON_TYPE, shape.C4_PERSON_TYPE, shape.IMAGE_TYPE:
					return hierarchy.DenseRouteSpline, false
				}
			}
		}
	}
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.MovingIcon.Footprint != 0 {
			return hierarchy.DenseRouteSpline, false
		}
	}
	for _, obj := range source.Objects {
		if obj.NearKey != nil || obj.IsGridDiagram() || obj.IsSequenceDiagram() {
			return hierarchy.DenseRouteSpline, false
		}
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

func tryDenseDirectedLayout(ctx context.Context, source *d2graph.Graph, input seedInput, isFallback bool) (seedResult, bool, error) {
	routeStyle, eligible := eligibleForDenseDirected(source, input.graph, isFallback)
	if !eligible {
		return seedResult{}, false, nil
	}
	declOrder := make(map[layoutgraph.EntityID]int, len(source.Objects))
	for i, obj := range source.Objects {
		if id, ok := input.bindings.objectIDs[obj]; ok {
			declOrder[id] = i
		}
	}
	g, err := layoutgraph.Clone(ctx, input.graph)
	if err != nil {
		return seedResult{}, false, err
	}
	for _, n := range g.Nodes {
		if n.Label != nil && n.Label.Position == label.Unset {
			if n.Shape != nil && (n.Shape.GetType() == shape.PERSON_TYPE || n.Shape.GetType() == shape.C4_PERSON_TYPE || n.Shape.GetType() == shape.IMAGE_TYPE) {
				n.Label.Position = label.OutsideBottomCenter
			} else {
				n.Label.Position = label.InsideMiddleCenter
			}
		}
	}
	ok, err := hierarchy.LayoutDenseDirected(ctx, g, declOrder, hierarchy.DenseLayeredOptions{
		RouteStyle: routeStyle,
	})
	if err != nil || !ok {
		return seedResult{}, false, err
	}
	// Route any self-loops cleanly at final placed coordinates.
	for _, n := range g.Nodes {
		for _, loopEdge := range loops.Route(n) {
			if loopEdge.Label != nil {
				loopEdge.Label.Position = label.InsideMiddleCenter
				loopEdge.LabelPercentage = 0.5
			}
		}
	}
	return seedResult{graph: g, bindings: input.bindings}, true, nil
}
