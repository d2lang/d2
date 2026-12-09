package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// balancePair compares the two axes for a single straight connection. The
// placement search can settle on the same axis in every seed, particularly
// when the endpoints are large, rigid subdiagrams.
func balancePair(ctx context.Context, g *layoutgraph.Graph) error {
	if len(g.Edges) != 1 || len(g.Nodes) > 3 || g.IsRootHierarchy || g.HasRootNear {
		return nil
	}
	e := g.Edges[0]
	a, b := e.From, e.To
	root := a.Container
	if b.Container != root || g.Direction(root) != geo.NONE || len(g.Containers[root]) != 2 {
		return nil
	}
	// A local improvement need not improve the page after packing other
	// components. Only choose an axis directly for a stand-alone pair or
	// the sole frame around it. Leave peers to the full drawing comparison.
	if root != nil && (root.Container != nil || len(g.Containers[nil]) != 1 ||
		root.FixedTopLeft != nil || root.ForceHierarchy || root.Hierarchy != nil ||
		root.Cluster != nil || root.Sequence != nil) {
		return nil
	}
	if e.IsLoop() || e.HasNestedAnchor() || e.IsInvisible || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
		return nil
	}
	for _, n := range []*layoutgraph.Node{a, b} {
		if !isFoldablePlainLeaf(g, n) || len(n.Edges) != 1 || n.HerdAssignment != nil || n.BoundaryWalls != 0 || n.Is3D || n.IsMultiple {
			return nil
		}
	}
	dx, dy := a.OrthogonalDistanceTo(b)
	// Diagonal or overlapping endpoints do not give us a single gap.
	if (dx > 0) == (dy > 0) {
		return nil
	}
	gap := math.Max(dx, dy)
	if gap < float64(max(e.MinWidth, e.MinHeight, layoutgraph.ConnectedNodeGap)) {
		return nil
	}

	// Keep upright geometry and the same edge clearance in both candidates.
	// Include parent padding, label and shape constraints in the comparison.
	rowW, rowH := a.Width+gap+b.Width, math.Max(a.Height, b.Height)
	colW, colH := math.Max(a.Width, b.Width), a.Height+gap+b.Height
	if root != nil {
		pad := g.ContainerPadding(root, false)
		rowW, rowH = root.FittedDimensions(rowW, rowH, pad)
		colW, colH = root.FittedDimensions(colW, colH, pad)
	}
	// A direction on an enclosing frame can give the pair a reading
	// order. Never turn away from an axis it already follows.
	direction := g.Direction(nil)
	if direction == geo.Left || direction == geo.Top {
		a, b = b, a
	}
	// Only turn two tall panels into a row or two wide panels into a
	// column. For nearly square nodes the connector itself dominates the
	// difference and later packing can easily reverse a local gain.
	var to *geo.Point
	if dy > 0 {
		if a.Height-a.Width < gap || b.Height-b.Width < gap ||
			direction.IsVertical() || !moreBalanced(rowW, rowH, colW, colH) {
			return nil
		}
		to = geo.NewPoint(a.TopLeft.X+a.Width+gap, a.TopLeft.Y+math.Round((a.Height-b.Height)/2))
	} else {
		if a.Width-a.Height < gap || b.Width-b.Height < gap ||
			direction.IsHorizontal() || !moreBalanced(colW, colH, rowW, rowH) {
			return nil
		}
		to = geo.NewPoint(a.TopLeft.X+math.Round((a.Width-b.Width)/2), a.TopLeft.Y+a.Height+gap)
	}
	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true})
	if err != nil {
		return err
	}
	defer txn.Release()
	txn.AddOp(func() error {
		b.TopLeft = to
		return nil
	})
	err = txn.Commit(ctx)
	if layoutgraph.IsCandidateRejection(err) {
		return nil
	}
	return err
}

// Limit the trade to near-equal area. A squarer shape is only useful here
// when it also shortens the longest side.
func moreBalanced(w, h, oldW, oldH float64) bool {
	skew, before := layoutgraph.Skew(w, h), layoutgraph.Skew(oldW, oldH)
	const pairSkewWeight = 0.05
	return max(w, h) < max(oldW, oldH) && skew < before &&
		w*h*(1+pairSkewWeight*skew) < oldW*oldH*(1+pairSkewWeight*before)
}
