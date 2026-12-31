package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// alignNestedLeaf slides a rigid panel so its connected cell faces the
// peer. Moving only a leaf keeps the peer's other connections in place.
func alignNestedLeaf(ctx context.Context, g *layoutgraph.Graph, txn *layoutgraph.Transaction, e *layoutgraph.Edge) error {
	panel, peer, cell := e.From, e.To, e.FromAnchor
	if !cell.Valid {
		panel, peer, cell = e.To, e.From, e.ToAnchor
	}
	if !panel.RigidSize || len(panel.Edges) != 1 || panel.TopLeft == nil || peer.TopLeft == nil ||
		panel.IsContainer() || peer.IsContainer() ||
		peer.Hierarchy != nil || len(panel.Nears) != 0 || len(alignableUnit(g, panel)) != 1 {
		return nil
	}

	// Use the panel for separation and the cell for the usable routing span.
	facing := panel.Orientation(peer)
	start, size := panel.TopLeft.X+cell.X, cell.Width
	other, extent := peer.TopLeft.X, peer.Width
	if facing.IsHorizontal() {
		start, size = panel.TopLeft.Y+cell.Y, cell.Height
		other, extent = peer.TopLeft.Y, peer.Height
	} else if !facing.IsVertical() {
		return nil
	}
	// Allow one pixel for snapping half-pixel centers to the routing grid.
	overlap := min(start+size, other+extent) - max(start, other)
	if overlap < 0 || overlap >= min(size, extent, straightTunnelMinOverlap+layoutgraph.AxisAlignmentTolerance) {
		return nil
	}
	delta := math.Round((other + extent/2) - (start + size/2))
	if math.Abs(delta) <= layoutgraph.AxisAlignmentTolerance || math.Abs(delta) > straightTunnelMinOverlap {
		return nil
	}

	at := *panel.TopLeft
	if facing.IsHorizontal() {
		at.Y += delta
	} else {
		at.X += delta
	}
	// The slide may catch the corner of a neighboring box. Extend the
	// straight run by at most one node gap to clear it. The transaction
	// validates the full panel at its new position.
	var extra float64
	for _, sibling := range g.Containers[panel.Container] {
		if sibling == panel || sibling == peer || sibling.TopLeft == nil || !panel.DoesOverlapAt(sibling, &at) {
			continue
		}
		gap := float64(panel.DeltaTo(sibling, &at))
		switch facing {
		case geo.Right:
			extra = max(extra, sibling.TopLeft.X+sibling.Width+gap-at.X)
		case geo.Left:
			extra = min(extra, sibling.TopLeft.X-gap-at.X-panel.Width)
		case geo.Bottom:
			extra = max(extra, sibling.TopLeft.Y+sibling.Height+gap-at.Y)
		case geo.Top:
			extra = min(extra, sibling.TopLeft.Y-gap-at.Y-panel.Height)
		}
	}
	if math.Abs(extra) > layoutgraph.NodeGap {
		return nil
	}
	if facing.IsHorizontal() {
		at.X += extra
	} else {
		at.Y += extra
	}

	txn.Clear()
	if err := txn.UpdateState(); err != nil {
		return err
	}
	txn.AddOp(func() error {
		panel.Translate(at.X-panel.TopLeft.X, at.Y-panel.TopLeft.Y)
		center := geo.NewPoint(at.X+cell.X+cell.Width/2, at.Y+cell.Y+cell.Height/2)
		if !withinMaxSize(g) || intersectsOtherNode(g, panel, peer, center) {
			return layoutgraph.ErrInvalidCandidate
		}
		return nil
	})
	err := txn.Commit(ctx)
	if layoutgraph.IsCandidateRejection(err) {
		return nil
	}
	return err
}
