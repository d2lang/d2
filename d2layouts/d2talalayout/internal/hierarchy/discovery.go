package hierarchy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sync/atomic"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
)

const (
	minHierarchyLevels = 3

	// Limit automatic workflow recognition to modest graphs. Long rank axes
	// and dense edge sets can exhaust geometry or placement budgets.
	maxAutomaticWorkflowNodes = 128
	maxAutomaticWorkflowEdges = 256
)

// Self-loops are routed, but they do not describe a relationship between
// hierarchy levels. Keep hierarchy detection and ordering consistent with the
// DAG ranker, which removes them before assigning levels.
func isHierarchyStructuralEdge(edge *layoutgraph.Edge) bool {
	return !edge.IsLoop()
}

func countHierarchyStructuralEdges(node *layoutgraph.Node) int {
	count := 0
	for _, edge := range node.Edges {
		if isHierarchyStructuralEdge(edge) {
			count++
		}
	}
	return count
}

// Discovery controls the optional promotion of split-and-rejoin workflows
// when their enclosing scope specifies a direction.
type Discovery struct {
	LatestRanks            bool
	SkipDirectedSplitJoins bool
	UsedDirectedSplitJoin  bool
}

// Assign identifies hierarchical structures within the subgraphs of this graph.
func Assign(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, hierarchicalNodes map[*layoutgraph.Node]struct{}) error {
	return new(Discovery).Assign(ctx, g, root, hierarchicalNodes)
}

// Assign records whether this run used an automatic, direction-scoped split and rejoin.
func (d *Discovery) Assign(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, hierarchicalNodes map[*layoutgraph.Node]struct{}) (err error) {
	d.UsedDirectedSplitJoin = false
	if err := layoutgraph.Validate(ctx, "AssignNodeHierarchy", g); err != nil {
		return err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "AssignNodeHierarchyTransactions")
	if err != nil {
		return err
	}
	state := layoutgraph.NewGraphStateSnapshot(layoutgraph.GraphStateSnapshotOptions{
		CaptureTopology:   true,
		CaptureEdgeRoutes: true,
	})
	if err := state.UpdateWithWorkGuard(g, guard); err != nil {
		return err
	}
	rollback := &layoutgraph.Transaction{Graph: g, PriorGraphState: state}
	complete := false
	defer func() {
		if !complete {
			rollback.Rollback()
		}
	}()
	ownedNodes, err := state.OwnedNodes(g, guard)
	if err != nil {
		return err
	}
	seenHierarchies := make(map[*layoutgraph.Hierarchy]struct{})
	for node := range ownedNodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if node.Hierarchy != nil {
			seenHierarchies[node.Hierarchy] = struct{}{}
		}
	}
	for hierarchy := range seenHierarchies {
		for node := range hierarchy.Levels() {
			if err := guard.Step(); err != nil {
				return err
			}
			if _, owned := ownedNodes[node]; owned {
				delete(hierarchy.Levels(), node)
			}
		}
	}
	for node := range ownedNodes {
		if err := guard.Step(); err != nil {
			return err
		}
		node.Hierarchy = nil
	}
	if err := d.assign(ctx, g, root, hierarchicalNodes); err != nil {
		return err
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

// RemoveIsolatedMemberships removes leaf nodes that inherited a container's
// hierarchy but have no edges of their own. They remain ordinary routing
// obstacles after hierarchy placement.
func RemoveIsolatedMemberships(g *layoutgraph.Graph) {
	for _, node := range g.Nodes {
		if node.Hierarchy != nil && len(node.Edges) == 0 && !node.IsContainer() {
			delete(node.Hierarchy.Levels(), node)
			node.Hierarchy = nil
		}
	}
}

func (d *Discovery) assign(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, hierarchicalNodes map[*layoutgraph.Node]struct{}) error {

	force := g.ForcesHierarchy(root)

	hierarchyGraph := layoutgraph.NewGraph()
	hierarchyGraph.CopyEntitiesFrom(g)

	for _, node := range g.Containers[root] {
		hierarchyGraph.AddNodeUnchecked(node)
	}
	edgeAbductions := g.AbductEdges(root, hierarchyGraph)
	edgesRestored := false
	var splitOwnership layoutgraph.NodeGraphOwnershipJournal
	defer func() {
		if !edgesRestored {
			g.RestoreEdgeAbductions(edgeAbductions)
		}
		// Edge reachability can include nodes outside hierarchyGraph.Nodes. Restore
		// those exact owners before retaining the assignment stage's existing owner
		// state for nodes in g.
		splitOwnership.Restore()
		layoutgraph.Nodes(g.Nodes).SetGraphReference(g)
	}()

	for _, child := range g.Containers[root] {
		// if this container can't be in a hierarchy, it may have one inside it
		if _, isHierarchical := hierarchicalNodes[child]; !isHierarchical && child.IsContainer() {
			if err := d.assign(ctx, g, child, hierarchicalNodes); err != nil {
				return err
			}
		}
	}

	// A nested scope can request or discover ranks independently. Skip
	// only this scope, after the recursive walk and before ranking.
	if g.ForcesOrthogonal(root) {
		return nil
	}

	// does not consider Nears when splitting the subgraph
	subgraphs, splitOwnership, err := hierarchyGraph.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{}, nil)
	if err != nil {
		return err
	}
	for _, subgraph := range subgraphs {
		hierarchy, err := d.build(ctx, subgraph, force, hierarchicalNodes, edgeAbductions)
		if err != nil {
			return err
		}
		if hierarchy == nil {
			continue
		}
		for _, node := range subgraph.Nodes {
			node.Hierarchy = hierarchy
			for _, descendant := range g.AllDescendantNodes(node, false) {
				hierarchy.Levels()[descendant] = hierarchy.Levels()[node]
				descendant.Hierarchy = hierarchy
			}
		}
	}
	g.RestoreEdgeAbductions(edgeAbductions)
	edgesRestored = true

	return nil
}

// build ranks a connected component of eligible nodes by simplifying its
// edges into a DAG and minimizing weighted edge spans with network simplex.
// Automatic discovery requires a source and sink, at least one non-table
// node, and a layout that meets the hierarchy heuristics. Forced placement
// skips these automatic-discovery checks.
func (d *Discovery) build(ctx context.Context, g *layoutgraph.Graph, force bool, hierarchicalNodes map[*layoutgraph.Node]struct{}, edgeAbductions []*layoutgraph.EdgeAbduction) (*layoutgraph.Hierarchy, error) {
	if len(g.Nodes) <= 1 {
		return nil, nil
	}
	sourceCount := 0
	sinkCount := 0
	allNodesAreTable := true
	for _, node := range g.Nodes {
		if _, isHierarchical := hierarchicalNodes[node]; !isHierarchical {
			return nil, nil
		}
		allNodesAreTable = allNodesAreTable && node.IsTable()

		// `if/else if` to ensure source and sink are different nodes
		if isSource(node) {
			sourceCount++
		} else if isSink(node) {
			sinkCount++
		}
	}

	// Two-way and undirected links keep both their ends from being a source or
	// a sink. Ranking a component that has none only because of such links is
	// left to a scored trial (WithTwoWayFlows).
	cutOff := !force && !allNodesAreTable && (sourceCount == 0 || sinkCount == 0)
	found, flows := ctx.Value(twoWayFlowsKey{}).(*atomic.Bool)
	if cutOff && flows {
		sourceCount, sinkCount = flowEnds(g)
	}
	if !force && (allNodesAreTable || sourceCount == 0 || sinkCount == 0) {
		return nil, nil
	}

	// Entry-aware feedback can make an automatic component taller than its
	// admissible aspect ratio. Also try the degree-based ordering in that
	// case so a usable hierarchy is not lost to ordinary free placement.
	for _, degreeOnly := range []bool{false, true} {
		order := feedbackOrder{degreeOnly: degreeOnly}
		ranks, err := order.rank(ctx, g, d.LatestRanks)
		if err != nil {
			return nil, err
		}
		h := layoutgraph.NewHierarchy()
		h.ReplaceLevels(mapDAGToGraphLevels(g, ranks.nodeToLevel))
		h.LevelCount = ranks.levelCount
		if force || d.isValid(h, g, edgeAbductions, sourceCount, sinkCount) {
			if cutOff && found != nil {
				found.Store(true)
				return nil, nil
			}
			return h, nil
		}
		if !order.boundaryTie {
			break
		}
	}

	return nil, nil
}

type twoWayFlowsKey struct{}

// WithTwoWayFlows concerns a component that has no source or no sink only
// because two-way or undirected links join shapes that carry arrows of their
// own, such as a flow whose first step has a two-way link to the next
// (main <-> a, main -> b, a -> c). Automatic discovery leaves such a component
// to free placement, and with this option it sets found when ranking the
// component would pass its checks. With a nil found, it ranks the component.
// Ranking can turn a column that free placement stacked into rows, but it can
// also bend connections that free placement drew straight, so the coordinator
// ranks such components only in a scored trial.
func WithTwoWayFlows(ctx context.Context, found *atomic.Bool) context.Context {
	return context.WithValue(ctx, twoWayFlowsKey{}, found)
}

// flowEnds counts sources and sinks as build does, except that a two-way or
// undirected link is skipped when its other end carries arrows:
// makeSimpleDAG ranks such a link along them. A link to a shape without
// arrows, such as a store hung off a service, still rejects its other end.
func flowEnds(g *layoutgraph.Graph) (sources, sinks int) {
	for _, n := range g.Nodes {
		if endsArrows(n, false) {
			sources++
		} else if endsArrows(n, true) {
			sinks++
		}
	}
	return sources, sinks
}

// endsArrows reports whether n is where the arrows of its component start,
// or with sink where they end: at least one arrow leaves (enters) n, none
// enters (leaves) it, and its other links lead to shapes with arrows.
func endsArrows(n *layoutgraph.Node, sink bool) bool {
	ends := false
	for _, e := range n.Edges {
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		from, _, directed := e.DirectedEndpoints()
		if !directed {
			if carriesArrows(n.Adjacent(e)) {
				continue
			}
			return false
		}
		if (from == n) == sink {
			return false
		}
		ends = true
	}
	return ends
}

func carriesArrows(n *layoutgraph.Node) bool {
	for _, e := range n.Edges {
		if isHierarchyStructuralEdge(e) && e.IsDirected() {
			return true
		}
	}
	return false
}

// isValid prefers compact hierarchies with a dominant edge direction. Fully
// directed branched workflows retain their reading order even when they are
// too tall for the usual compactness heuristic.
func (d *Discovery) isValid(h *layoutgraph.Hierarchy, g *layoutgraph.Graph, edgeAbductions []*layoutgraph.EdgeAbduction, sourceCount, sinkCount int) bool {
	if h.LevelCount < minHierarchyLevels {
		return false
	}
	// a perfect square hierarchy would have nLevels and nLevels nodes on each level (a matrix nLevels x nLevels)
	// so, taking the ratio to nLevels * nLevels tries to approximate this estimate this hierarchy "squaredness"
	unique := make(map[*layoutgraph.Node]struct{})
	for node := range h.Levels() {
		unique[node] = struct{}{}
		for _, descendant := range g.AllDescendantNodes(node, false) {
			unique[descendant] = struct{}{}
		}
	}
	aspectRatio := float64(len(unique)) / float64(h.LevelCount*h.LevelCount)
	tooTall := aspectRatio < 0.5
	tooWide := aspectRatio > 2.0

	// At least 60% of the structural edges must point forward. The workflow
	// exception requires every structural edge to point forward.
	forwardEdges, backOrNeutralEdges := countEdgeDirection(h, g)
	edgesFlowInOneDirection := float64(forwardEdges) >= 1.5*float64(backOrNeutralEdges)
	allEdgesForward := backOrNeutralEdges == 0
	// More nodes than ranks requires a parallel rank: ordinary chains retain
	// their existing placement path. Count only top-level blocks here, since
	// descendants do not add parallel branches to the outer workflow.
	branchedWorkflow := len(g.Nodes) > h.LevelCount && sourceCount == 1 && sinkCount == 1 && allEdgesForward &&
		len(unique) <= maxAutomaticWorkflowNodes && forwardEdges+backOrNeutralEdges <= maxAutomaticWorkflowEdges
	if tooTall && branchedWorkflow && !minimumWorkflowExtentFits(h, g) {
		branchedWorkflow = false
	}

	// we want to avoid nodes with many edges, as they would create a lot of noisy routes
	nEdgesAbductions := make(map[*layoutgraph.Node]int)
	for _, ea := range edgeAbductions {
		if !isHierarchyStructuralEdge(ea.Edge) {
			continue
		}
		if ea.OriginallyFrom != nil {
			nEdgesAbductions[ea.CurrentFrom] += 1
		}
		if ea.OriginallyTo != nil {
			nEdgesAbductions[ea.CurrentTo] += 1
		}
	}
	maxEdges := int(2 * math.Ceil(math.Sqrt(float64(len(unique)))))
	hasDenselyConnectedNode := false
	for node := range unique {
		edgeCount := countHierarchyStructuralEdges(node) - nEdgesAbductions[node]
		if edgeCount > maxEdges {
			hasDenselyConnectedNode = true
			break
		}
	}

	if tooWide || (tooTall && !branchedWorkflow) || !edgesFlowInOneDirection || hasDenselyConnectedNode {
		return false
	}
	if !is1N1(h, edgeAbductions) {
		return true
	}
	// A cluster can rotate a split and rejoin onto a different axis. When
	// the author specifies a direction in this scope, preserve the flow of
	// its directed branches. Keep ordinary, unconstrained diamonds flexible.
	_, explicitDirection := g.Directions[g.Nodes[0].Container]
	if d.SkipDirectedSplitJoins || !explicitDirection || !branchedWorkflow || !minimumWorkflowExtentFits(h, g) {
		return false
	}
	d.UsedDirectedSplitJoin = true
	return true
}

// minimumWorkflowExtentFits screens current rank dimensions with the minimum
// placement gaps. Container resizing can change these dimensions, and later
// padding can add space. Only bounded automatic workflows use this screen.
func minimumWorkflowExtentFits(h *layoutgraph.Hierarchy, g *layoutgraph.Graph) bool {
	horizontal := IsHorizontal(g.Nodes)
	levelSize := make([]float64, h.LevelCount)
	levelBreadth := make([]float64, h.LevelCount)
	for node, level := range h.Levels() {
		size, breadth := node.Height, node.Width
		if horizontal {
			size, breadth = node.Width, node.Height
		}
		levelSize[level] = math.Max(levelSize[level], size)
		levelBreadth[level] += math.Ceil(breadth) + siblingSpacing
		if levelBreadth[level]-siblingSpacing > limits.MaxGraphSize {
			return false
		}
	}
	extent := float64(h.LevelCount-1) * (crossingSpacing + 2*layoutgraph.MinPortClearance)
	for _, size := range levelSize {
		extent += math.Ceil(size)
	}
	return extent <= limits.MaxGraphSize
}

// countHierarchyEdgesDirections counts the direction of the edges in the given graph considering the node levels.
// Forward edges are the targeted ones coming (source) from top (lower level value) to (target) bottom (higher level value).
// Undirected edges and bidirectional edges are counted as backwardOrNeutral.
// Targeted edges coming from bottom to top are as backwardOrNeutral.
func countEdgeDirection(h *layoutgraph.Hierarchy, g *layoutgraph.Graph) (int, int) {
	forward := 0
	structural := 0
	for _, e := range g.Edges {
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		structural++
		if !e.IsDirected() {
			continue
		}
		from, to, _ := e.DirectedEndpoints()
		if h.Levels()[to] > h.Levels()[from] {
			forward += 1
		}
	}
	return forward, structural - forward
}

// is1N1Hierarchy identifies if it has the format below
// .      ┌───────┐
// .      │       │
// .    ┌─┤       ├──┐
// .    │ │       │  │
// .    │ └───────┘  │
// . ┌──▼────┐   ┌───▼───┐
// . │       │   │       │
// . │       │   │       │
// . │       │   │       │
// . └──┬────┘   └────┬──┘
// .    │  ┌───────┐  │
// .    │  │       │  │
// .    └──►       ◄──┘
// .       │       │
// .       └───────┘
func is1N1(h *layoutgraph.Hierarchy, edgeAbductions []*layoutgraph.EdgeAbduction) bool {
	if h.LevelCount != 3 {
		return false
	}

	nodesByLevel := make(map[int][]*layoutgraph.Node)
	for node, level := range h.Levels() {
		nodesByLevel[level] = append(nodesByLevel[level], node)
	}
	if len(nodesByLevel[0]) != 1 || len(nodesByLevel[2]) != 1 {
		return false
	}

	// This doesn't qualify
	// .┌──────────────────────────────────────────────────┐
	// .│                                                  │
	// .│                                                  │
	// .│                                                  │
	// .│       ┌────┐      ┌──────┐                       │
	// .│       │    │      │      │        ┌──────┐       │
	// .│       │    │      │      │        │      │       │
	// .│       └───┬┘      └─────┬┘        └────┬─┘       │
	// .│           │             │              │         │
	// .│           │             │              │         │
	// .└───────────┼─────────────┼──────────────┼─────────┘
	// .            │             │              │
	// .            │             │              │
	// .            │             │              │
	// .            │             │              │
	// .            │             │              │
	// .            ▼             │              │
	// .        ┌────────┐        │           ┌──▼───┐
	// .        │        │     ┌──▼──┐        │      │
	// .        │        │     │     │        │      │
	// .        └────┬───┘     └───┬─┘        └───┬──┘
	// .             │             │              │
	// .             │             │              │
	// .             │             │              │
	// .             │             │              │
	// .             │             │              │
	// .             │         ┌───▼───┐          │
	// .             │         │       │          │
	// .             └───────► │       │ ◄────────┘
	// .                       │       │
	// .                       └───────┘
	// A terminal represents a single real endpoint on every branch. Edges
	// attached directly to the container still count alongside redirected ones.
	originals := make(map[*layoutgraph.Edge]*layoutgraph.EdgeAbduction, len(edgeAbductions))
	for _, abduction := range edgeAbductions {
		originals[abduction.Edge] = abduction
	}
	for _, terminal := range []*layoutgraph.Node{nodesByLevel[0][0], nodesByLevel[2][0]} {
		var first *layoutgraph.Node
		for _, edge := range terminal.Edges {
			if !isHierarchyStructuralEdge(edge) {
				continue
			}
			endpoint := terminal
			if original := originals[edge]; original != nil {
				if edge.From == terminal && original.OriginallyFrom != nil {
					endpoint = original.OriginallyFrom
				} else if edge.To == terminal && original.OriginallyTo != nil {
					endpoint = original.OriginallyTo
				}
			}
			if first != nil && first != endpoint {
				return false
			}
			first = endpoint
		}
	}

	// all nodes on level 2 must be connected at least once above and once below
	for _, node := range nodesByLevel[1] {
		hasEdgeAbove := false
		hasEdgeBelow := false
		for _, e := range node.Edges {
			if !isHierarchyStructuralEdge(e) {
				continue
			}
			adj := node.Adjacent(e)
			if h.Levels()[adj] == 0 {
				hasEdgeAbove = true
			} else if h.Levels()[adj] == 2 {
				hasEdgeBelow = true
			} else {
				return false
			}
			if hasEdgeAbove && hasEdgeBelow {
				break
			}
		}
		if !hasEdgeAbove || !hasEdgeBelow {
			return false
		}
	}

	// the source (level=0) can't be connected to the sink (level=2)
	source := nodesByLevel[0][0]
	for _, e := range source.Edges {
		if !isHierarchyStructuralEdge(e) {
			continue
		}
		adj := source.Adjacent(e)
		if h.Levels()[adj] != 1 {
			return false
		}
	}

	return true
}

type feedbackOrder struct {
	degreeOnly  bool
	boundaryTie bool
	// criticalPath points neutral edges along criticalPathOrder instead of
	// the ID order.
	criticalPath bool
}

// rank ranks the simple DAG of g. Neutral edges, those without a one-way
// arrow that do not rank in written order (WithWrittenOrder), follow the ID
// order, a hash of the names, which can point a two-way link at the start of
// a flow (main <-> a beside main -> b, a -> c) from a to main: a then sits on
// top and pushes main and everything after it a rank down. When g has neutral
// edges they are also pointed along criticalPathOrder, and that ranking is
// kept when its weighted span is strictly smaller.
func (order *feedbackOrder) rank(ctx context.Context, g *layoutgraph.Graph, latest bool) (rankResult, error) {
	return order.rankWithAlternativeLimit(ctx, g, latest, limits.MaxOptimizationWorkUnits)
}

// rankWithAlternativeLimit is rank with its own work limit for the second
// ranking. That ranking is optional: when it runs out of budget the first is
// kept, so a component that ranks within budget never fails because of it.
// Cancellation still fails. Only the ranking can run out where the first did
// not, since its simplex pivots differ; the second DAG repeats the first one's
// work under fresh guards, plus a few linear passes.
func (order *feedbackOrder) rankWithAlternativeLimit(ctx context.Context, g *layoutgraph.Graph, latest bool, alternativeLimit uint64) (rankResult, error) {
	dag, err := order.makeSimpleDAG(ctx, g)
	if err != nil {
		return rankResult{}, err
	}
	ranks, err := rankDAGForPlacement(ctx, dag, latest)
	if err != nil || !hasNeutralEdges(g, writtenOrders(ctx)) {
		return ranks, err
	}
	alternative := *order
	alternative.criticalPath = true
	alternativeDAG, err := alternative.makeSimpleDAG(ctx, g)
	if err != nil {
		return rankResult{}, err
	}
	alternativeRanks, err := rankDAGWithOptions(ctx, alternativeDAG, alternativeLimit, latest)
	if errors.Is(err, limits.ErrOptimizationResourceLimit) {
		return ranks, nil
	}
	if err != nil {
		return rankResult{}, fmt.Errorf("TALA RankDAG failed: %w", err)
	}
	if weightedSpan(alternativeDAG, alternativeRanks) < weightedSpan(dag, ranks) {
		return alternativeRanks, nil
	}
	return ranks, nil
}

func hasNeutralEdges(g *layoutgraph.Graph, written map[layoutgraph.EntityID]int) bool {
	for _, edge := range g.Edges {
		if _, inOrder := written[edge.ID]; isHierarchyStructuralEdge(edge) && !edge.IsDirected() && !inOrder {
			return true
		}
	}
	return false
}

// weightedSpan is the objective the ranker minimizes: the sum over DAG edges
// of rank weight times the number of levels spanned.
func weightedSpan(dag *layoutgraph.Graph, ranks rankResult) int {
	span := 0
	for _, edge := range dag.Edges {
		span += edge.HierarchyRankWeight() * (ranks.nodeToLevel[edge.To] - ranks.nodeToLevel[edge.From])
	}
	return span
}

// makeSimpleDAG preserves the directed component order and gives every
// non-loop authored edge one unit of rank weight, including neutral edges.
// Edges in written order are added after the arrows' cycles are broken and
// before the neutral edges, which then follow them too.
func (order *feedbackOrder) makeSimpleDAG(ctx context.Context, g *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	guard, err := limits.NewWorkGuard(ctx, "MakeSimpleDAG", limits.MaxEngineWorkUnits)
	if err != nil {
		return nil, err
	}
	dag := layoutgraph.NewGraph()
	nodes := make(map[*layoutgraph.Node]*layoutgraph.Node, len(g.Nodes))
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		newN := dag.AddNode(layoutgraph.NewNode(n.ID, n.Width, n.Height))
		newN.D2ID = n.D2ID
		nodes[n] = newN
	}

	connect := func(from, to *layoutgraph.Node) {
		e := dag.Connect(from, to)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	written := writtenOrders(ctx)
	var neutral, inOrder []*layoutgraph.Edge
	for _, edge := range g.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if !isHierarchyStructuralEdge(edge) {
			continue
		}
		if from, to, directed := edge.DirectedEndpoints(); directed {
			connect(nodes[from], nodes[to])
		} else if _, ok := written[edge.ID]; ok {
			inOrder = append(inOrder, edge)
		} else {
			neutral = append(neutral, edge)
		}
	}

	cycleEdges, err := order.findCycleEdges(ctx, dag)
	if err != nil {
		return nil, err
	}
	if err := reverseEdges(ctx, cycleEdges); err != nil {
		return nil, err
	}
	if len(inOrder) > 0 {
		if err := orientWritten(dag, nodes, inOrder, written, guard); err != nil {
			return nil, err
		}
	}
	if len(neutral) > 0 {
		topological := topologicalOrder
		if order.criticalPath {
			topological = criticalPathOrder
		}
		order, err := topological(dag, guard)
		if err != nil {
			return nil, err
		}
		for _, edge := range neutral {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			from, to := nodes[edge.From], nodes[edge.To]
			if order[from] > order[to] {
				from, to = to, from
			}
			connect(from, to)
		}
	}
	if err := removeDuplicateEdges(ctx, dag); err != nil {
		return nil, err
	}

	// Simple edges have unique endpoint pairs. Number them by this stable
	// identity so simplex pivot ties are independent of declaration order.
	if err := chargeHierarchySort(guard, len(dag.Edges)); err != nil {
		return nil, err
	}
	xsort.Func(dag.Edges, func(a, b *layoutgraph.Edge) int {
		if order := cmp.Compare(a.From.ID, b.From.ID); order != 0 {
			return order
		}
		return cmp.Compare(a.To.ID, b.To.ID)
	})
	for i, edge := range dag.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		edge.ID = layoutgraph.EntityID(i + 1)
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return dag, nil
}

func chargeHierarchySort(guard *limits.WorkGuard, n int) error {
	if n < 2 {
		return nil
	}
	return guard.Add(int64(n) * int64(bits.Len(uint(n-1))))
}

// topologicalOrder extends the directed precedence to a total order. Neutral
// edges can follow this order without introducing cycles or reversing arrows.
func topologicalOrder(dag *layoutgraph.Graph, guard *limits.WorkGuard) (map[*layoutgraph.Node]int, error) {
	if err := chargeHierarchySort(guard, len(dag.Nodes)); err != nil {
		return nil, err
	}
	nodes := slices.Clone(dag.Nodes)
	layoutgraph.SortNodesByID(nodes)
	return readyOrder(dag, nodes, guard)
}

// criticalPathOrder is a topological order that takes, among the nodes whose
// predecessors are placed, the one with the longest directed path still ahead
// of it, then the lower ID. A neutral edge pointed along it leaves the end of
// the longer chain, so that chain is not pushed a rank down.
func criticalPathOrder(dag *layoutgraph.Graph, guard *limits.WorkGuard) (map[*layoutgraph.Node]int, error) {
	order, err := topologicalOrder(dag, guard)
	if err != nil {
		return nil, err
	}
	sequence := make([]*layoutgraph.Node, len(order))
	for n, i := range order {
		sequence[i] = n
	}
	ahead := make(map[*layoutgraph.Node]int, len(sequence))
	for i := len(sequence) - 1; i >= 0; i-- {
		n := sequence[i]
		for _, edge := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if edge.From == n {
				ahead[n] = max(ahead[n], ahead[edge.To]+1)
			}
		}
	}
	if err := chargeHierarchySort(guard, len(sequence)); err != nil {
		return nil, err
	}
	xsort.Func(sequence, func(a, b *layoutgraph.Node) int {
		if longer := cmp.Compare(ahead[b], ahead[a]); longer != 0 {
			return longer
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return readyOrder(dag, sequence, guard)
}

// readyOrder runs Kahn's algorithm and takes the ready node that comes first
// in nodes.
func readyOrder(dag *layoutgraph.Graph, nodes []*layoutgraph.Node, guard *limits.WorkGuard) (map[*layoutgraph.Node]int, error) {
	index := make(map[*layoutgraph.Node]int, len(nodes))
	indegree := make([]int, len(nodes))
	for i, node := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		index[node] = i
	}
	for _, edge := range dag.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		indegree[index[edge.To]]++
	}
	var ready nodeMinHeap
	for i, degree := range indegree {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if degree == 0 {
			ready.push(i)
		}
	}
	order := make(map[*layoutgraph.Node]int, len(nodes))
	for len(ready) > 0 {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		n := nodes[ready.pop()]
		order[n] = len(order)
		for _, edge := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if edge.From == n {
				to := index[edge.To]
				indegree[to]--
				if indegree[to] == 0 {
					ready.push(to)
				}
			}
		}
	}
	if len(order) != len(nodes) {
		return nil, invariant.New("directed hierarchy still contains a cycle")
	}
	return order, nil
}

// findCycleEdges selects feedback edges within each strongly connected
// component of the directed graph. Inter-component arrows retain their
// original direction.
func (order *feedbackOrder) findCycleEdges(ctx context.Context, g *layoutgraph.Graph) (map[*layoutgraph.Edge]struct{}, error) {
	guard, err := limits.NewWorkGuard(ctx, "FindCycleEdges", limits.MaxEngineWorkUnits)
	if err != nil {
		return nil, err
	}
	return order.findCycleEdgesGuarded(g, guard)
}

func (order *feedbackOrder) findCycleEdgesGuarded(g *layoutgraph.Graph, guard *limits.WorkGuard) (map[*layoutgraph.Edge]struct{}, error) {
	// Kosaraju's first pass records directed DFS finishing order. Use an
	// explicit stack so graph depth does not consume the call stack.
	type frame struct {
		node *layoutgraph.Node
		next int
	}
	const (
		visiting = 1
		visited  = 2
	)
	color := make(map[*layoutgraph.Node]uint8, len(g.Nodes))
	hasCycle := false
	finished := make([]*layoutgraph.Node, 0, len(g.Nodes))
	var stack []frame
	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if color[node] != 0 {
			continue
		}
		color[node] = visiting
		stack = append(stack, frame{node: node})
		for len(stack) > 0 {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			top := &stack[len(stack)-1]
			if top.next == len(top.node.Edges) {
				color[top.node] = visited
				finished = append(finished, top.node)
				stack = stack[:len(stack)-1]
				continue
			}
			edge := top.node.Edges[top.next]
			top.next++
			from, to, _ := edge.DirectedEndpoints()
			if from == top.node {
				switch color[to] {
				case 0:
					color[to] = visiting
					stack = append(stack, frame{node: to})
				case visiting:
					hasCycle = true
				}
			}
		}
	}

	if !hasCycle {
		return nil, guard.Finish()
	}

	// Walk incoming edges in reverse finishing order. Only edges internal
	// to one strong component can belong to a directed cycle.
	component := make(map[*layoutgraph.Node]int, len(g.Nodes))
	var componentEdges [][]*layoutgraph.Edge
	var queue []*layoutgraph.Node
	for i := len(finished) - 1; i >= 0; i-- {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		root := finished[i]
		if _, found := component[root]; found {
			continue
		}
		id := len(componentEdges)
		componentEdges = append(componentEdges, nil)
		component[root] = id
		queue = append(queue[:0], root)
		for head := 0; head < len(queue); head++ {
			for _, edge := range queue[head].Edges {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				from, to, _ := edge.DirectedEndpoints()
				if _, found := component[from]; to == queue[head] && !found {
					component[from] = id
					queue = append(queue, from)
				}
			}
		}
	}
	boundaryFlow := make(map[*layoutgraph.Node]int)
	for _, edge := range g.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		id := component[edge.From]
		if id == component[edge.To] {
			componentEdges[id] = append(componentEdges[id], edge)
		} else if !order.degreeOnly {
			from, to, _ := edge.DirectedEndpoints()
			boundaryFlow[from]--
			boundaryFlow[to]++
		}
	}
	reverse := make(map[*layoutgraph.Edge]struct{})
	for _, edges := range componentEdges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if len(edges) > 0 {
			if err := order.markComponentFeedback(edges, boundaryFlow, reverse, guard); err != nil {
				return nil, err
			}
		}
	}
	return reverse, guard.Finish()
}

// markComponentFeedback applies the Eades feedback-arc heuristic: prune
// sources and sinks, then choose the node with the largest outdegree minus
// indegree and reverse its remaining incoming edges.
func (order *feedbackOrder) markComponentFeedback(componentEdges []*layoutgraph.Edge, boundaryFlow map[*layoutgraph.Node]int, reverse map[*layoutgraph.Edge]struct{}, guard *limits.WorkGuard) error {
	incomingEdges := make(map[*layoutgraph.Node]map[*layoutgraph.Edge]struct{})
	outgoingEdges := make(map[*layoutgraph.Node]map[*layoutgraph.Edge]struct{})
	addEdgeToSet := func(e *layoutgraph.Edge, n *layoutgraph.Node, set map[*layoutgraph.Node]map[*layoutgraph.Edge]struct{}) {
		if nodeEdges, exists := set[n]; exists {
			nodeEdges[e] = struct{}{}
		} else {
			set[n] = map[*layoutgraph.Edge]struct{}{e: {}}
		}
	}

	nodes := make(map[*layoutgraph.Node]struct{})
	var nodeOrder []*layoutgraph.Node
	addNode := func(n *layoutgraph.Node) {
		if _, ok := nodes[n]; !ok {
			nodes[n] = struct{}{}
			nodeOrder = append(nodeOrder, n)
		}
	}
	for _, e := range componentEdges {
		if err := guard.Step(); err != nil {
			return err
		}
		addNode(e.From)
		addNode(e.To)
		if e.IsTargetedTo(e.From) {
			addEdgeToSet(e, e.From, incomingEdges)
			addEdgeToSet(e, e.To, outgoingEdges)
		} else {
			addEdgeToSet(e, e.From, outgoingEdges)
			addEdgeToSet(e, e.To, incomingEdges)
		}
	}

	if err := chargeHierarchySort(guard, len(nodeOrder)); err != nil {
		return err
	}
	layoutgraph.SortNodesByID(nodeOrder)

	pruneNode := func(n *layoutgraph.Node) error {
		for e := range incomingEdges[n] {
			if err := guard.Step(); err != nil {
				return err
			}
			// update the adjacent node
			adj := n.Adjacent(e)
			adjEdges := outgoingEdges[adj]
			delete(adjEdges, e)
			// removes the isolated adjacent node
			if len(adjEdges) == 0 && len(incomingEdges[adj]) == 0 {
				delete(nodes, adj)
				delete(outgoingEdges, adj)
				delete(incomingEdges, adj)
			}
		}
		for e := range outgoingEdges[n] {
			if err := guard.Step(); err != nil {
				return err
			}
			// update the adjacent node
			adj := n.Adjacent(e)
			adjEdges := incomingEdges[adj]
			delete(adjEdges, e)
			// removes the isolated adjacent node
			if len(adjEdges) == 0 && len(outgoingEdges[adj]) == 0 {
				delete(nodes, adj)
				delete(outgoingEdges, adj)
				delete(incomingEdges, adj)
			}
		}
		delete(nodes, n)
		delete(incomingEdges, n)
		delete(outgoingEdges, n)
		return nil
	}
	for len(nodes) > 0 {
		if err := guard.Step(); err != nil {
			return err
		}
		for {
			// as we delete sinks we might be creating new sinks
			// so this part runs until all sinks were removed
			foundSink := false
			for _, n := range nodeOrder {
				if err := guard.Step(); err != nil {
					return err
				}
				if _, ok := nodes[n]; !ok {
					continue
				}
				// only incoming edges = sink
				if len(outgoingEdges[n]) == 0 {
					foundSink = true
					if err := pruneNode(n); err != nil {
						return err
					}
				}
			}
			if !foundSink {
				break
			}
		}

		// isolated nodes are handled in `pruneNode` when we remove the edge of the adjacent node

		// sources
		for {
			foundSource := false
			for _, n := range nodeOrder {
				if err := guard.Step(); err != nil {
					return err
				}
				if _, ok := nodes[n]; !ok {
					continue
				}
				// only outgoing edges = source
				if len(incomingEdges[n]) == 0 {
					foundSource = true
					if err := pruneNode(n); err != nil {
						return err
					}
				}
			}
			if !foundSource {
				break
			}
		}

		if len(nodes) > 0 {
			var maxNode *layoutgraph.Node
			maxDiff := math.MinInt
			for _, node := range nodeOrder {
				if err := guard.Step(); err != nil {
					return err
				}
				if _, ok := nodes[node]; !ok {
					continue
				}
				diff := len(outgoingEdges[node]) - len(incomingEdges[node])
				if diff > maxDiff {
					maxDiff = diff
					maxNode = node
				} else if diff == maxDiff {
					// For equally costly feedback decisions, enter the cycle
					// through a node with incoming flow from the rest of the DAG.
					if boundaryFlow[node] != boundaryFlow[maxNode] {
						order.boundaryTie = true
					}
					if boundaryFlow[node] > boundaryFlow[maxNode] ||
						(boundaryFlow[node] == boundaryFlow[maxNode] && len(incomingEdges[node]) > len(incomingEdges[maxNode])) {
						maxNode = node
					}
				}
			}
			for e := range incomingEdges[maxNode] {
				if err := guard.Step(); err != nil {
					return err
				}
				reverse[e] = struct{}{}
				delete(incomingEdges[maxNode], e)
				delete(outgoingEdges[maxNode.Adjacent(e)], e)
			}
			if err := pruneNode(maxNode); err != nil {
				return err
			}
		}
	}

	return nil
}

// ReverseEdges exchanges from, to = to, from
// arrowheads don't change because we want `a -> b` to become `b -> a` and not `b <- a`
func reverseEdges(ctx context.Context, edges map[*layoutgraph.Edge]struct{}) error {
	guard, err := limits.NewWorkGuard(ctx, "ReverseEdges", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	for range edges {
		if err := guard.Step(); err != nil {
			return err
		}
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	for e := range edges {
		e.From, e.To = e.To, e.From
	}
	return nil
}

// removeDuplicateEdges combines multiple instances of the same edge (from -> to),
// summing their hierarchy rank weights.
// assumes all edges are directed
func removeDuplicateEdges(ctx context.Context, g *layoutgraph.Graph) error {
	guard, err := limits.NewWorkGuard(ctx, "RemoveDuplicateEdges", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	edges := make(map[*layoutgraph.Node]map[*layoutgraph.Node]*layoutgraph.Edge)
	uniqueEdges := make([]*layoutgraph.Edge, 0, len(g.Edges))
	rankWeights := make(map[*layoutgraph.Edge]int)
	for _, e := range g.Edges {
		if err := guard.Step(); err != nil {
			return err
		}
		if fromEdges, exists := edges[e.From]; exists {
			if retained, exists := fromEdges[e.To]; exists {
				rankWeights[retained] += e.HierarchyRankWeight()
			} else {
				fromEdges[e.To] = e
				uniqueEdges = append(uniqueEdges, e)
				rankWeights[e] = e.HierarchyRankWeight()
			}
		} else {
			edges[e.From] = make(map[*layoutgraph.Node]*layoutgraph.Edge)
			edges[e.From][e.To] = e
			uniqueEdges = append(uniqueEdges, e)
			rankWeights[e] = e.HierarchyRankWeight()
		}
	}

	if err := guard.Finish(); err != nil {
		return err
	}
	for _, e := range uniqueEdges {
		e.SetHierarchyRankWeight(rankWeights[e])
	}
	g.ReplaceEdgesUnchecked(uniqueEdges)
	return nil
}

func mapDAGToGraphLevels(g *layoutgraph.Graph, dagNodeToLevel map[*layoutgraph.Node]int) map[*layoutgraph.Node]int {
	idToNode := make(map[layoutgraph.EntityID]*layoutgraph.Node)
	for _, n := range g.Nodes {
		idToNode[n.ID] = n
	}

	nodeToLevel := make(map[*layoutgraph.Node]int)
	for dagN, level := range dagNodeToLevel {
		nodeToLevel[idToNode[dagN.ID]] = level
	}
	return nodeToLevel
}
