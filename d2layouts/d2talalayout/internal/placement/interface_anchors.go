package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// InterfaceHints maps each container EntityID to its direct children's
// cross-container wall bitmasks, derived from a Pass-1 outer layout.
type InterfaceHints map[layoutgraph.EntityID]map[layoutgraph.EntityID]layoutgraph.WallMask

type interfaceHintsKey struct{}

// WithInterfaceHints attaches Pass-1 outer-geometry wall hints to ctx for an
// interface-anchored Pass-2 placement trial.
func WithInterfaceHints(ctx context.Context, hints InterfaceHints) context.Context {
	if len(hints) == 0 {
		return ctx
	}
	return context.WithValue(ctx, interfaceHintsKey{}, hints)
}

func interfaceHintsFromContext(ctx context.Context) InterfaceHints {
	hints, _ := ctx.Value(interfaceHintsKey{}).(InterfaceHints)
	return hints
}

func hasBoundaryWalls(g *layoutgraph.Graph) bool {
	if g == nil {
		return false
	}
	for _, n := range g.Nodes {
		if n != nil && n.BoundaryWalls != 0 {
			return true
		}
	}
	return false
}

// applyInterfaceHints attaches Pass-1 external wall bitmasks to children of
// root (propagating across cluster vessels) and assigns single-wall herds where
// no container-to-container herd already exists.
func applyInterfaceHints(ctx context.Context, childrenGraph *layoutgraph.Graph, root *layoutgraph.Node) {
	if root == nil || childrenGraph == nil {
		return
	}
	hints := interfaceHintsFromContext(ctx)
	if len(hints) == 0 {
		return
	}
	childHints := hints[root.ID]
	if len(childHints) == 0 {
		return
	}
	for _, child := range childrenGraph.Nodes {
		if child == nil || child.Hierarchy != nil || child.Sequence != nil || child.FixedTopLeft != nil {
			continue
		}
		var mask layoutgraph.WallMask
		if child.IsClusterVessel() {
			if cl := childrenGraph.Clusters[child]; cl != nil {
				for _, m := range cl.Nodes {
					if m != nil {
						mask |= childHints[m.ID]
					}
				}
			}
		} else {
			mask = childHints[child.ID]
		}
		if mask == 0 {
			continue
		}
		child.BoundaryWalls |= mask
		if child.HerdAssignment == nil {
			if dir, ok := mask.SingleOrientation(); ok {
				child.HerdAssignment = layoutgraph.NewHerdAssignment()
				child.HerdAssignment.Orientation = dir
			}
		}
	}
}

func clearBoundaryWalls(nodes []*layoutgraph.Node) {
	for _, n := range nodes {
		if n != nil {
			n.BoundaryWalls = 0
		}
	}
}

// appendWallCandidatePoints adds evenly-spaced grid candidate positions along a
// single-wall-anchored node's target perimeter so isolated external nodes (like
// EDRAM) can jump directly out of interior holes onto their facing wall.
func (optim *sizedOptimizer) appendWallCandidatePoints(node *layoutgraph.Node, scratch *placementPointsScratch) {
	if node == nil || node.BoundaryWalls == 0 || !optim.g.WallBounds.Active || !optim.g.WallBounds.Valid {
		return
	}
	dir, ok := node.BoundaryWalls.SingleOrientation()
	if !ok {
		return
	}
	cell := optim.cellSize
	wb := optim.g.WallBounds
	const samples = 9
	addPt := func(x, y float64) {
		if len(scratch.points) >= maxOptimizerPlacementCandidates {
			return
		}
		gx := math.Round(x/cell) * cell
		gy := math.Round(y/cell) * cell
		if optim.fixedOrigin != nil {
			if gx < optim.fixedOrigin.X {
				gx = math.Ceil(optim.fixedOrigin.X/cell) * cell
			}
			if gy < optim.fixedOrigin.Y {
				gy = math.Ceil(optim.fixedOrigin.Y/cell) * cell
			}
		}
		scratch.points = append(scratch.points, geo.Point{X: gx, Y: gy})
	}
	// Compute bounds of non-same-wall siblings so we offer tight wall rows
	// right alongside the interior (without ratcheting outward on every pass).
	intMinX, intMinY := wb.Left, wb.Top
	intMaxX, intMaxY := wb.Right, wb.Bottom
	hasInt := false
	for _, s := range optim.g.Nodes {
		if s == nil || s == node || s.TopLeft == nil || s.IsInvisible || s.BoundaryWalls&node.BoundaryWalls != 0 {
			continue
		}
		if !hasInt {
			intMinX, intMinY = s.TopLeft.X, s.TopLeft.Y
			intMaxX, intMaxY = s.TopLeft.X+s.Width, s.TopLeft.Y+s.Height
			hasInt = true
			continue
		}
		intMinX = math.Min(intMinX, s.TopLeft.X)
		intMinY = math.Min(intMinY, s.TopLeft.Y)
		intMaxX = math.Max(intMaxX, s.TopLeft.X+s.Width)
		intMaxY = math.Max(intMaxY, s.TopLeft.Y+s.Height)
	}
	switch dir {
	case geo.Bottom:
		yFlush := wb.Bottom - node.Height
		yTight := intMaxY - node.Height
		if yTight > yFlush {
			yTight = yFlush
		}
		span := math.Max(0, (wb.Right-wb.Left)-node.Width)
		for i := 0; i < samples; i++ {
			t := float64(i) / float64(samples-1)
			x := wb.Left + t*span
			addPt(x, yFlush)
			if hasInt && math.Abs(yTight-yFlush) > cell {
				addPt(x, yTight)
			}
		}
	case geo.Top:
		yFlush := wb.Top
		yTight := intMinY
		span := math.Max(0, (wb.Right-wb.Left)-node.Width)
		for i := 0; i < samples; i++ {
			t := float64(i) / float64(samples-1)
			x := wb.Left + t*span
			addPt(x, yFlush)
			if hasInt && math.Abs(yTight-yFlush) > cell {
				addPt(x, yTight)
			}
		}
	case geo.Right:
		xFlush := wb.Right - node.Width
		xTight := intMaxX - node.Width
		span := math.Max(0, (wb.Bottom-wb.Top)-node.Height)
		for i := 0; i < samples; i++ {
			t := float64(i) / float64(samples-1)
			y := wb.Top + t*span
			addPt(xFlush, y)
			if hasInt && math.Abs(xTight-xFlush) > cell {
				addPt(xTight, y)
			}
		}
	case geo.Left:
		xFlush := wb.Left
		xTight := intMinX
		span := math.Max(0, (wb.Bottom-wb.Top)-node.Height)
		for i := 0; i < samples; i++ {
			t := float64(i) / float64(samples-1)
			y := wb.Top + t*span
			addPt(xFlush, y)
			if hasInt && math.Abs(xTight-xFlush) > cell {
				addPt(xTight, y)
			}
		}
	}
}
