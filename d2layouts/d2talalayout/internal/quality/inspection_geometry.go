package quality

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// measureGeometry counts occupied interiors. Container containment is
// intentional, and an edge may cross a boundary enclosing either endpoint.
// Node-node overlaps require rectangular footprints (nonrectangular boxes are
// only used as veto pairs in LoopInspection), whereas orthogonal route
// obstructions check exact silhouettes for circles, ovals, and diamonds, and
// inscribed boxes for other nonrectangular shapes.
func measureGeometry(g *layoutgraph.Graph, score *Metrics, guard *limits.WorkGuard, issues *LoopInspection) error {
	for i, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if node.IsInvisible {
			continue
		}
		rectangular := node.Shape.IsRectangular()
		if rectangular || issues != nil {
			for _, other := range g.Nodes[i+1:] {
				if err := guard.Step(); err != nil {
					return err
				}
				known := rectangular && other.Shape.IsRectangular()
				if other.IsInvisible || (!known && issues == nil) || !boxesOverlapWithPadding(node.Box, other.Box, 0) {
					continue
				}
				related, err := relatedNodes(node, other, guard)
				if err != nil {
					return err
				}
				if !related {
					if known {
						score.NodeOverlaps++
					}
					issues.add(nodeItem(node), nodeItem(other), 1, known && (len(node.LoopOffsets) != 0 || len(other.LoopOffsets) != 0))
				}
			}
		}
		for _, edge := range g.Edges {
			if err := guard.StepInline(); err != nil {
				return err
			}
			if edge.IsInvisible || edge.IsCurve {
				continue
			}
			ancestor, err := endpointAncestor(edge, node, guard)
			if err != nil {
				return err
			}
			if ancestor && edge.From != node && edge.To != node {
				continue
			}
			// A route connecting a container directly to one of its own descendants
			// legitimately travels inside the container on all segments.
			if edge.From == node && edge.To != node {
				toInside, err := evaluationIsDescendantOf(edge.To, node, guard)
				if err != nil {
					return err
				}
				if toInside {
					continue
				}
			}
			if edge.To == node && edge.From != node {
				fromInside, err := evaluationIsDescendantOf(edge.From, node, guard)
				if err != nil {
					return err
				}
				if fromInside {
					continue
				}
			}
			enteredBox := false
			enteredShape := false
			for j := 1; j < len(edge.Points); j++ {
				if err := guard.StepInline(); err != nil {
					return err
				}
				// The first/last approach may begin inside a shape before border
				// tracing. When the endpoint lies on or outside a rectangular
				// border, entering the open interior of its own endpoint is an obstacle.
				if j == 1 && edge.From == node {
					if !rectangular || pointStrictlyInsideBox(node.Box, edge.Points[0]) {
						continue
					}
				}
				if j == len(edge.Points)-1 && edge.To == node {
					if !rectangular || pointStrictlyInsideBox(node.Box, edge.Points[j]) {
						continue
					}
				}
				if !segmentEntersBox(node.Box, edge.Points[j-1], edge.Points[j]) {
					continue
				}
				enteredBox = true
				if rectangular || segmentEntersNonRectangularShape(node, edge.Points[j-1], edge.Points[j]) {
					enteredShape = true
					break // One obstruction per edge/node, independent of subdivision.
				}
			}
			if enteredShape {
				score.RouteObstructions++
				issues.obstructs(nodeItem(node), node.Box)
				issues.add(nodeItem(node), routeItem(edge), 1, edge.IsLoop() || len(node.LoopOffsets) != 0)
			} else if enteredBox && issues != nil {
				issues.obstructs(nodeItem(node), node.Box)
				issues.add(nodeItem(node), routeItem(edge), 1, false)
			}
		}
	}
	return nil
}

func relatedNodes(a, b *layoutgraph.Node, guard *limits.WorkGuard) (bool, error) {
	yes, err := evaluationIsDescendantOf(a, b, guard)
	if yes || err != nil {
		return yes, err
	}
	return evaluationIsDescendantOf(b, a, guard)
}

func endpointAncestor(edge *layoutgraph.Edge, node *layoutgraph.Node, guard *limits.WorkGuard) (bool, error) {
	yes, err := evaluationIsDescendantOf(edge.From, node, guard)
	if yes || err != nil {
		return yes, err
	}
	return evaluationIsDescendantOf(edge.To, node, guard)
}

// enclosesEndpoint reports whether node contains an endpoint of edge other than
// itself. A label may lie inside such a node. That includes an endpoint that
// contains the other endpoint, because the whole route then runs inside it.
func enclosesEndpoint(edge *layoutgraph.Edge, node *layoutgraph.Node, guard *limits.WorkGuard) (bool, error) {
	if node != edge.From {
		yes, err := evaluationIsDescendantOf(edge.From, node, guard)
		if yes || err != nil {
			return yes, err
		}
	}
	if node == edge.To {
		return false, nil
	}
	return evaluationIsDescendantOf(edge.To, node, guard)
}

func pointStrictlyInsideBox(box geo.Box, p *geo.Point) bool {
	if p == nil || box.TopLeft == nil || box.Width <= 0 || box.Height <= 0 {
		return false
	}
	const eps = 1e-6
	return p.X > box.TopLeft.X+eps && p.X < box.TopLeft.X+box.Width-eps &&
		p.Y > box.TopLeft.Y+eps && p.Y < box.TopLeft.Y+box.Height-eps
}

// An open-rectangle slab intersection: touching or following a border does not
// occlude the interior. This also handles diagonal segments without sampling.
func segmentEntersBox(box geo.Box, a, b *geo.Point) bool {
	if box.Width <= 0 || box.Height <= 0 || a.X == b.X && a.Y == b.Y {
		return false
	}
	low, high := 0.0, 1.0
	for _, axis := range [][4]float64{
		{a.X, b.X - a.X, box.TopLeft.X, box.TopLeft.X + box.Width},
		{a.Y, b.Y - a.Y, box.TopLeft.Y, box.TopLeft.Y + box.Height},
	} {
		start, delta, minValue, maxValue := axis[0], axis[1], axis[2], axis[3]
		if delta == 0 {
			if start <= minValue || start >= maxValue {
				return false
			}
			continue
		}
		first, last := (minValue-start)/delta, (maxValue-start)/delta
		if first > last {
			first, last = last, first
		}
		low, high = math.Max(low, first), math.Min(high, last)
		if low >= high {
			return false
		}
	}
	return low < high
}

// segmentEntersNonRectangularShape reports whether the open segment (a, b)
// penetrates the true interior of a non-rectangular shape silhouette.
func segmentEntersNonRectangularShape(node *layoutgraph.Node, a, b *geo.Point) bool {
	if node == nil || node.Shape == nil || node.Box.TopLeft == nil || a == nil || b == nil ||
		!(node.Box.Width > 0 && node.Box.Height > 0) || (a.X == b.X && a.Y == b.Y) {
		return false
	}
	switch node.Shape.GetType() {
	case shape.CIRCLE_TYPE, shape.OVAL_TYPE:
		return segmentEntersEllipse(node.Box, a, b)
	case shape.DIAMOND_TYPE:
		return segmentEntersDiamond(node.Box, a, b)
	default:
		if inner := node.Shape.GetInnerBox(); inner != nil && inner.TopLeft != nil && inner.Width > 0 && inner.Height > 0 {
			return segmentEntersBox(*inner, a, b)
		}
		return false
	}
}

func segmentEntersEllipse(box geo.Box, a, b *geo.Point) bool {
	if box.TopLeft == nil || a == nil || b == nil {
		return false
	}
	rx := box.Width / 2
	ry := box.Height / 2
	if !(rx > 0 && ry > 0) {
		return false
	}
	cx := box.TopLeft.X + rx
	cy := box.TopLeft.Y + ry
	ux0, uy0 := (a.X-cx)/rx, (a.Y-cy)/ry
	dux, duy := (b.X-a.X)/rx, (b.Y-a.Y)/ry
	denom := dux*dux + duy*duy
	t := 0.0
	if denom > 0 {
		t = -(ux0*dux + uy0*duy) / denom
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}
	px, py := ux0+t*dux, uy0+t*duy
	return px*px+py*py < 1-1e-6
}

func segmentEntersDiamond(box geo.Box, a, b *geo.Point) bool {
	if box.TopLeft == nil || a == nil || b == nil {
		return false
	}
	rx := box.Width / 2
	ry := box.Height / 2
	if !(rx > 0 && ry > 0) {
		return false
	}
	const interiorLimit = 1 - 1e-6
	cx := box.TopLeft.X + rx
	cy := box.TopLeft.Y + ry
	ux0, uy0 := (a.X-cx)/rx, (a.Y-cy)/ry
	dux, duy := (b.X-a.X)/rx, (b.Y-a.Y)/ry
	low, high := 0.0, 1.0
	for _, signs := range [][2]float64{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
		sx, sy := signs[0], signs[1]
		// Clip against sx*u(t) + sy*v(t) < interiorLimit
		start := sx*ux0 + sy*uy0
		delta := sx*dux + sy*duy
		if delta == 0 {
			if start >= interiorLimit {
				return false
			}
			continue
		}
		bound := (interiorLimit - start) / delta
		if delta > 0 {
			high = math.Min(high, bound)
		} else {
			low = math.Max(low, bound)
		}
		if low >= high-1e-9 {
			return false
		}
	}
	return low < high-1e-9
}
