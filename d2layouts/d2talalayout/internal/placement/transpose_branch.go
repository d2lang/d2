package placement

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// The optimizer changes positions, sizes and costs between passes. Reachability
// and ownership are constant outside spoke suppression. Keep the first walk's
// exact order (including ties on branch size). chargeOptimizerTranspose still
// reserves the full traversal work on every call.
type transposeBranch struct {
	pivot   *layoutgraph.Node
	nodes   []*layoutgraph.Node
	blocked bool // the two adjacent nodes connect even without the rotated node
}

func (optim *sizedOptimizer) transposeBranch(ctx context.Context, node *layoutgraph.Node) *transposeBranch {
	g := optim.g
	if len(node.Edges) < 1 || len(node.Edges) > 2 || len(g.Nodes) < 3 || len(g.Nodes) > 192 ||
		len(g.Clusters) != 0 || len(g.Sequences) != 0 || optim.scores.suspended || ctx.Done() == nil {
		return nil
	}
	if b := optim.branches[node]; b != nil {
		return b
	}
	if optim.branches == nil {
		optim.branches = make(map[*layoutgraph.Node]*transposeBranch)
	}
	b := new(transposeBranch)
	optim.branches[node] = b
	return b
}
