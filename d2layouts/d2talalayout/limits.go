package d2talalayout

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

// Keep adapter preflight aligned with the native engine limits.
const (
	maxInputNodes       = limits.MaxEngineNodes
	maxInputEdges       = limits.MaxEngineEdges
	maxInputRoutePoints = limits.MaxEngineRoutePoints
	maxInputTreeDepth   = limits.MaxEngineTreeDepth

	// maxResultCoordinate keeps geometry within the range safely consumed by
	// D2's integer render dimensions while remaining far above practical space.
	maxResultCoordinate = 1_000_000_000
)

// Changing ranks, spacing or nested placement can reroute the whole board.
// With N obstacles the orthogonal search can span O(N²) row/column pairs per
// edge. Share a deterministic allowance across these trials. Always allow one
// alternative, with room for two spacing choices, two rank orders and a
// nested placement on smaller diagrams. Each solver enforces its own work
// limits during the admitted trials.
type hierarchyTrialBudget int

func hierarchyPlacementBudget(g *layoutgraph.Graph) hierarchyTrialBudget {
	const routingWork = 128 * 1024
	nodes := int64(max(1, len(g.Nodes)))
	cost := nodes * nodes * int64(max(1, len(g.Edges)))
	return hierarchyTrialBudget(max(1, min(5, routingWork/cost)))
}

func (b *hierarchyTrialBudget) take() bool {
	if *b == 0 {
		return false
	}
	*b--
	return true
}
