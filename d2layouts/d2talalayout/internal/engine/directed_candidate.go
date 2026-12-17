package engine

import (
	"context"
	"fmt"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
)

// DirectedCandidateOptions configures a scoped directed-layout trial.
type DirectedCandidateOptions struct {
	Compact               bool
	LatestRanks           bool
	AlignEndpoints        bool
	SplitCyclicContainers bool
	FixedSize             map[layoutgraph.EntityID]bool
	// SkipDuplicate omits a latest-rank or split trial that did not differ
	// from a previous trial with otherwise identical options.
	SkipDuplicate bool
	// NormalizeRootGaps normalizes gaps once the scopes are layered, when the
	// top level has no direction. Such a scope keeps its children at their
	// corners, so a container that layering made smaller leaves the rest of
	// its old extent empty. Gap normalization skips shapes in trees and
	// layers, so set this only when the top level holds nothing else.
	NormalizeRootGaps bool
	// SidewaysTables routes the tables of a scope that runs up or down
	// because its source writes that direction, but not `shape: hierarchy`,
	// from left to right, as hierarchy routing did before such a scope kept
	// its direction with tables (see TablesTurnSideways).
	SidewaysTables bool
}

// DirectedScopeCandidate builds a scoped layered layout proposal for diagrams
// that explicitly specify a direction on at least one scope (root or container).
// Inner containers without their own direction keep their existing interior
// layout untouched; only explicitly directed scopes are re-layered bottom-up.
func DirectedScopeCandidate(
	ctx context.Context,
	graph *layoutgraph.Graph,
	measured *layoutgraph.Graph,
	declOrder map[layoutgraph.EntityID]int,
	authoredNears map[layoutgraph.EntityID]bool,
	opts DirectedCandidateOptions,
) (*layoutgraph.Graph, error) {
	if ctx == nil || graph == nil {
		return nil, fmt.Errorf("TALA directed candidate requires a context and graph")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(graph.Directions) == 0 || len(graph.Nodes) < 2 || len(graph.Edges) == 0 {
		return graph, nil
	}
	candidate, err := cloneGraphForPlacement(ctx, graph)
	if err != nil {
		return nil, err
	}
	if opts.SidewaysTables {
		restore := routeTablesSideways(candidate)
		defer restore()
	}

	var measuredByID map[layoutgraph.EntityID]*layoutgraph.Node
	if measured != nil {
		measuredByID = make(map[layoutgraph.EntityID]*layoutgraph.Node, len(measured.Nodes))
		for _, n := range measured.Nodes {
			if n != nil {
				measuredByID[n.ID] = n
			}
		}
	}

	var alternativeUsed *bool
	if opts.SkipDuplicate && (opts.LatestRanks || opts.SplitCyclicContainers) && !layoutgraph.HasTransactionWorkGuard(ctx) {
		alternativeUsed = new(bool)
	}
	changed, err := hierarchy.PlaceDirectedScopes(ctx, candidate, declOrder, authoredNears, hierarchy.DirectedScopeOptions{
		Compact:               opts.Compact,
		LatestRanks:           opts.LatestRanks,
		AlignEndpoints:        opts.AlignEndpoints,
		EnableFacePorts:       enableDirectedFacePorts(candidate),
		SplitCyclicContainers: opts.SplitCyclicContainers,
		AlternativeUsed:       alternativeUsed,
		Measured:              measuredByID,
		FixedSize:             opts.FixedSize,
		KeepLeafSizes:         placement.KeepsShapeSizes(ctx),
	})
	if err != nil {
		return nil, err
	}
	if !changed || alternativeUsed != nil && !*alternativeUsed {
		return graph, nil
	}

	clearStaleDirectedGroupings(candidate)

	if opts.NormalizeRootGaps && candidate.Direction(nil) == geo.NONE {
		if err := normalizeRootGaps(ctx, candidate); err != nil {
			return nil, err
		}
	}

	if err := reroutePlacedDirected(ctx, candidate); err != nil {
		return nil, err
	}
	tl, br := candidate.BoundingBox()
	if tl != nil && br != nil && (br.X-tl.X > maxGraphSize || br.Y-tl.Y > maxGraphSize) {
		return graph, nil
	}
	return candidate, nil
}

// TablesTurnSideways reports whether DirectedCandidateOptions.SidewaysTables
// changes how g routes a table: whether a table sits in a scope that runs up
// or down because its source writes that direction but not
// `shape: hierarchy`. Ranks that a layout trial tries on such a scope do not
// count as the keyword.
func TablesTurnSideways(g *layoutgraph.Graph) bool {
	for _, n := range g.Nodes {
		if n.IsTable() && n.ContainerKeepsDirection() && !n.ContainerHasHierarchyKeyword() &&
			!n.ContainerDirection().IsHorizontal() {
			return true
		}
	}
	return false
}

// WithSidewaysTables temporarily drops KeepsDirection on scopes where a written
// direction alone set it (so hierarchy routing/tracks run those scopes' tables
// sideways) and returns a restore function that puts the authored flags back.
func WithSidewaysTables(g *layoutgraph.Graph) func() {
	return routeTablesSideways(g)
}

// routeTablesSideways drops KeepsDirection where a written direction alone set
// it, returning a closure that restores the original metadata so immutable
// authored flags are never leaked out of a speculative candidate.
func routeTablesSideways(g *layoutgraph.Graph) func() {
	origRoot := g.RootKeepsDirection
	var changed []*layoutgraph.Node
	g.RootKeepsDirection = g.RootKeepsDirection && g.RootHierarchyKeyword
	for _, n := range g.Nodes {
		if n.KeepsDirection && !n.HierarchyKeyword {
			n.KeepsDirection = false
			changed = append(changed, n)
		}
	}
	return func() {
		g.RootKeepsDirection = origRoot
		for _, n := range changed {
			n.KeepsDirection = true
		}
	}
}

func enableDirectedFacePorts(g *layoutgraph.Graph) bool {
	if len(g.Nodes) > 80 || len(g.Edges) > 100 {
		return false
	}
	if len(g.Edges)*2 <= len(g.Nodes)*3 || len(g.Edges) <= 45 {
		return true
	}
	// Symmetric fan-out / fan-in diamonds (1 -> k -> 1) have E/N -> 2.0 even
	// though they are sparse hub-and-spoke graphs where dynamic face ports are
	// essential. Allow E <= 2*N when at least one directed-scope leaf has >= 10
	// distinct same-scope neighbors on a single directed side.
	return len(g.Edges) <= len(g.Nodes)*2 && hasHighFanDirectedHub(g)
}

func childBlockInScope(node, scope *layoutgraph.Node) *layoutgraph.Node {
	cur := node
	for depth := 0; cur != nil && cur.Container != scope && depth < layoutgraph.MaxTopologyDepth; depth++ {
		cur = cur.Container
	}
	if cur != nil && cur.Container != scope {
		return nil
	}
	return cur
}

func hasHighFanDirectedHub(g *layoutgraph.Graph) bool {
	for _, n := range g.Nodes {
		if n == nil || n.IsContainer() || g.Direction(n.Container) == geo.NONE {
			continue
		}
		inPeers := make(map[*layoutgraph.Node]struct{})
		outPeers := make(map[*layoutgraph.Node]struct{})
		for _, e := range n.Edges {
			if e.IsInvisible || e.IsLoop() {
				continue
			}
			a, b, ok := e.DirectedEndpoints()
			if !ok {
				continue
			}
			aBlock, bBlock := childBlockInScope(a, n.Container), childBlockInScope(b, n.Container)
			if aBlock == nil || bBlock == nil || aBlock == bBlock {
				continue
			}
			if a == n {
				outPeers[b] = struct{}{}
			} else if b == n {
				inPeers[a] = struct{}{}
			}
		}
		if len(inPeers) >= 10 || len(outPeers) >= 10 {
			return true
		}
	}
	return false
}

// clearStaleDirectedGroupings clears stale tree and cluster groupings only for
// scopes that explicitly set a direction, leaving untouched undirected inner
// containers (and undirected outer trees whose sentinel is a directed container)
// with valid routing metadata consistent with layoutgraph.Validate.
func clearStaleDirectedGroupings(g *layoutgraph.Graph) {
	cleared := make(map[*layoutgraph.Node]bool)
	for _, n := range g.Nodes {
		if g.Direction(n.Container) == geo.NONE {
			continue
		}
		n.Cluster = nil
		cleared[n] = true
	}

	if len(g.Trees) > 0 {
		// g.Trees is sentinel-keyed (key = sentinel node, or nil for isolated
		// root trees). Remove a tree root iff its sentinel or any member node
		// belongs to a cleared scope, and remove all members of removed trees
		// from g.NodeToTree so NodeToTree stays the exact inverse of g.Trees.
		for sentinel, roots := range g.Trees {
			sentinelCleared := sentinel != nil && cleared[sentinel]
			kept := roots[:0]
			for _, root := range roots {
				if root == nil {
					continue
				}
				nodes := collectTreeNodes(root)
				stale := sentinelCleared
				if !stale {
					for _, tn := range nodes {
						if cleared[tn] {
							stale = true
							break
						}
					}
				}
				if stale {
					for _, tn := range nodes {
						delete(g.NodeToTree, tn)
					}
					continue
				}
				kept = append(kept, root)
			}
			if len(kept) == 0 {
				delete(g.Trees, sentinel)
			} else {
				g.Trees[sentinel] = kept
			}
		}
	}
	for n := range cleared {
		delete(g.NodeToTree, n)
	}

	if len(cleared) == 0 || len(g.Clusters) == 0 {
		return
	}
	var deletedVessels []*layoutgraph.Node
	for vessel, c := range g.Clusters {
		if c == nil {
			delete(g.Clusters, vessel)
			vessel.UnmarkClusterVessel()
			deletedVessels = append(deletedVessels, vessel)
			continue
		}
		nodes := c.Nodes[:0]
		for _, n := range c.Nodes {
			if !cleared[n] {
				nodes = append(nodes, n)
			}
		}
		c.Nodes = nodes
		if len(c.Nodes) == 0 {
			delete(g.Clusters, vessel)
			vessel.UnmarkClusterVessel()
			deletedVessels = append(deletedVessels, vessel)
		}
	}
	g.DetachClusterVesselReferences(deletedVessels...)
}

func collectTreeNodes(root *layoutgraph.Tree) []*layoutgraph.Node {
	var out []*layoutgraph.Node
	stack := []*layoutgraph.Tree{root}
	seen := make(map[*layoutgraph.Tree]bool)
	for len(stack) > 0 {
		t := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if t == nil || seen[t] {
			continue
		}
		seen[t] = true
		if t.Node != nil {
			out = append(out, t.Node)
		}
		for _, ch := range t.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
	return out
}

// normalizeRootGaps prepares a placed candidate as the prescale trim does
// before it normalizes gaps, then normalizes them. It clears the routes, which
// the caller computes again.
func normalizeRootGaps(ctx context.Context, g *layoutgraph.Graph) error {
	newPipeline(g, 0, false).resetFullLayoutRouteState()
	g.ComputeCellSize()
	g.ComputeNodeSpacing()
	g.ResetTurnCost()
	g.ResetPlacementCosts()
	_, err := placement.NormalizeGaps(ctx, g)
	return err
}

func reroutePlacedDirected(ctx context.Context, g *layoutgraph.Graph) error {
	p := newPipeline(g, 0, false)
	p.resetFullLayoutRouteState()
	// On sparse directed layered graphs (where crossings are avoidable without
	// meandering orthogonal fences), the default edge-count-scaled crossing cost
	// can fall below a single orthogonal turn cost, causing long skip edges to
	// slice across interior corridors. Enforce the floor on every routed subgraph
	// via context so multi-component graphs (e.g. with near titles) inherit it.
	routeCtx := routing.WithDirectedFlowOrder(ctx)
	if len(g.Edges) <= len(g.Nodes) || (len(g.Edges) <= 25 && len(g.Edges)*5 <= len(g.Nodes)*7) {
		routeCtx = routing.WithDirectedCrossingTurnFloor(routeCtx, 3.5)
	}
	if len(g.Edges) <= 45 {
		routeCtx = routing.WithMultiFlavorHierarchy(routeCtx)
	}
	if enableDirectedFacePorts(g) {
		routeCtx = routing.WithDirectedFacePorts(routeCtx)
	}
	// Deliberately omit straightEdgesFallback so explicitly directed layered
	// layouts keep clean orthogonal routing instead of diagonal shortcuts.
	stages := []func(context.Context) error{
		p.edgeRoutingStage, p.simplifyEdgeRoutes, p.swapEdgePorts,
		p.balanceEdgeSegments,
		p.fixClusterEdgeBranching, p.traceEdgesToShapeBorder,
		p.reorderDuplicates, p.placeLabels,
		p.nudgeEdgeChannels, p.shortcutEdgeRoutes,
		p.placeLabels,
	}
	for _, stage := range stages {
		if err := routeCtx.Err(); err != nil {
			return err
		}
		if err := stage(routeCtx); err != nil {
			return err
		}
	}
	g.ResetPlacementCosts()
	if !g.HasFixedNode() {
		placement.Normalize(g)
	}
	return ctx.Err()
}
