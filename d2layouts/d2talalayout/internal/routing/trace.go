package routing

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// TraceEdgesToShapeBorder trims every route endpoint to the rendered shape.
func TraceEdgesToShapeBorder(ctx context.Context, graph *layoutgraph.Graph) error {
	return traceEdgesToShapeBorderWithWorkLimit(ctx, graph, maxRouteStageWorkUnits)
}

func traceEdgesToShapeBorderWithWorkLimit(ctx context.Context, graph *layoutgraph.Graph, workLimit uint64) error {
	return runAtomicRouteStage(ctx, "TraceEdgesToShapeBorder", graph, nil, workLimit, func(guard *routeWorkGuard) error {
		for _, edge := range graph.Edges {
			if err := traceToShapeBorderGuarded(edge, guard); err != nil {
				return err
			}
		}
		return nil
	})
}

func traceToShapeBorder(edge *layoutgraph.Edge) {
	if edge == nil || edge.From == nil || edge.To == nil || len(edge.Points) < 2 {
		return
	}
	if borderPoint := traceEndpointToShapeBorder(edge.From, edge.Points[0], edge.Points[1]); borderPoint != nil {
		edge.Points[0] = borderPoint
	}
	if borderPoint := traceEndpointToShapeBorder(edge.To, edge.Points[len(edge.Points)-1], edge.Points[len(edge.Points)-2]); borderPoint != nil {
		edge.Points[len(edge.Points)-1] = borderPoint
	}
}

// traceEndpointToShapeBorder adjusts a single endpoint for 3D/multiple modifiers,
// traces it to the rendered shape border, and immediately restores node.TopLeft
// before returning so self-loops (edge.From == edge.To) never evaluate one end
// against the other end's temporarily shifted box.
func traceEndpointToShapeBorder(node *layoutgraph.Node, endpoint, adjacent *geo.Point) *geo.Point {
	if dx, dy := node.ModifierElementAdjustments(); dx != 0 || dy != 0 {
		if endpoint.X > node.TopLeft.X+dx &&
			endpoint.Y < node.TopLeft.Y+node.Height-dy {
			originalPointer := node.TopLeft
			originalTopLeft := node.TopLeft.Copy()
			defer func() {
				*originalPointer = *originalTopLeft
				node.TopLeft = originalPointer
			}()

			orientation := node.PortOrientation(endpoint)
			if orientation == geo.Right || endpoint.X == originalTopLeft.X+node.Width {
				node.TopLeft.X += dx
				topRight := node.TopLeft.AddVector(geo.Vector{node.Width, 0})
				bottomRight := topRight.AddVector(geo.Vector{0, node.Height})
				if newPt := geo.IntersectionPoint(endpoint, adjacent, topRight, bottomRight); newPt != nil {
					endpoint.X = newPt.X
					endpoint.Y = newPt.Y
				}
			} else if orientation == geo.Top || endpoint.Y == originalTopLeft.Y {
				node.TopLeft.Y -= dy
				topRight := node.TopLeft.AddVector(geo.Vector{node.Width, 0})
				if newPt := geo.IntersectionPoint(endpoint, adjacent, node.TopLeft, topRight); newPt != nil {
					endpoint.X = newPt.X
					endpoint.Y = newPt.Y
				}
			}
		}
	}
	// Pass the underlying outline so tracing does not build the perimeter.
	// A diagonal can approach a port on the far side of a curved
	// cell. Trace the first visible edge if the port faces away
	// from the preceding bend, or rounding could pass that bend.
	if node.GridCell && !node.Shape.Shape.IsRectangular() && gridFaceHidden(node, endpoint, adjacent) {
		if q, ok := shape.TraceBorderHit(node.Shape.Shape, endpoint, adjacent); ok {
			return q
		}
	}
	return shape.TraceToShapeBorder(node.Shape.Shape, endpoint, adjacent)
}

// A modifier can extend exactly to the other pinned shape. When tracing
// consumes the whole connector, use two exposed ports on the isolated pair.
func routeTouchingPins(edge *layoutgraph.Edge) {
	from, to := edge.From, edge.To
	if from == to || from.Graph == nil || len(from.Graph.Nodes) != 2 || len(from.Graph.Edges) != 1 ||
		from.FixedTopLeft == nil || to.FixedTopLeft == nil || from.Container != nil || to.Container != nil ||
		edge.IsCurve || !(from.Is3D || from.IsMultiple || to.Is3D || to.IsMultiple) {
		return
	}
	for _, n := range []*layoutgraph.Node{from, to} {
		// An authored decoration on the border can occupy the exterior lane.
		if n.Icon != nil || n.Label != nil && n.Label.PositionFixed() && (n.Label.Position.IsOutside() || n.Label.Position.IsBorder()) {
			return
		}
		switch n.ShapeType() {
		case shape.SQUARE_TYPE, shape.HEXAGON_TYPE:
		default:
			return
		}
	}
	// Both modifiers extend up and right. The left and bottom faces are
	// available without crossing either outline.
	start, end := from.Center(), to.Center()
	// Border tracing snaps non-rectangular ports to integer coordinates.
	start.X, start.Y = math.Round(start.X), math.Round(start.Y)
	end.X, end.Y = math.Round(end.X), math.Round(end.Y)
	first, last := *start, *end
	if from.TopLeft.Y+from.Height <= to.TopLeft.Y || to.TopLeft.Y+to.Height <= from.TopLeft.Y {
		start.X, end.X = from.TopLeft.X, to.TopLeft.X
		first.X = min(start.X, end.X) - layoutgraph.MinPortClearance
		last.X = first.X
	} else if from.TopLeft.X+from.Width <= to.TopLeft.X || to.TopLeft.X+to.Width <= from.TopLeft.X {
		start.Y, end.Y = from.TopLeft.Y+from.Height, to.TopLeft.Y+to.Height
		first.Y = max(start.Y, end.Y) + layoutgraph.MinPortClearance
		last.Y = first.Y
	} else {
		return
	}
	edge.Points = []*geo.Point{start, &first, &last, end}
	traceToShapeBorder(edge)
}

func gridFaceHidden(n *layoutgraph.Node, port, next *geo.Point) bool {
	dx, dy := math.Abs(port.X-next.X), math.Abs(port.Y-next.Y)
	if dx+dy <= 2 {
		return true
	}
	// A panel can still stretch. Keep the direction of its
	// diagonal until the tracks reach their final sizes.
	if n.GridStretch {
		return false
	}
	if dx == 0 || dy == 0 {
		return false
	}
	x, y := n.TopLeft.X, n.TopLeft.Y
	facing := port.X <= x && next.X < x || port.X >= x+n.Width && next.X > x+n.Width ||
		port.Y <= y && next.Y < y || port.Y >= y+n.Height && next.Y > y+n.Height
	return !facing
}
