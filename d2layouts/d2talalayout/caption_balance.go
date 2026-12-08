package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A route's midpoint can be right on a bend. Center an automatic caption
// along the straight run it already describes, without changing its side.
// The caller supplies a bounded copy of a whole, fully routed layout.
func balanceCaptions(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !slices.ContainsFunc(g.Edges, func(e *layoutgraph.Edge) bool {
		return e.Label != nil && len(e.Points) >= 3 && !e.Label.PositionFixed()
	}) {
		return false, nil
	}
	obstacles := fixedFinishObstacles(g)
	var containers []finishRect
	for _, n := range g.Nodes {
		if n.IsInvisible {
			continue
		}
		b := finishBox(n.TopLeft, n.Width, n.Height)
		if !n.IsContainer() {
			obstacles = append(obstacles, b)
			continue
		}
		// A caption may occupy the interior, but must clear all four walls.
		containers = append(containers, b)
		x, y, r, bottom := b[0], b[1], b[2], b[3]
		obstacles = append(obstacles, finishRect{x, y, x, bottom}, finishRect{r, y, r, bottom},
			finishRect{x, y, r, y}, finishRect{x, bottom, r, bottom})
	}

	// Record the index of each wire and label. A caption must avoid
	// every obstacle except its own box and the segment it describes.
	type caption struct {
		edge      *layoutgraph.Edge
		wire, box int
	}
	var captions []caption
	for _, e := range g.Edges {
		if e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		wire := len(obstacles)
		for i, b := range e.Points[1:] {
			a := e.Points[i]
			obstacles = append(obstacles, finishRect{min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y)})
		}
		if l := e.Label; l != nil && l.Position != label.Unset {
			captions = append(captions, caption{e, wire, len(obstacles)})
			obstacles = append(obstacles, finishBox(e.RenderedLabelTopLeft(), l.Width, l.Height))
		}
	}
	changed := false
	for _, c := range captions {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		e, old := c.edge, obstacles[c.box]
		if e.Label.PositionFixed() || e.IsLoop() || e.IsCurve || len(e.Points) < 3 ||
			e.MovingIcon.Footprint != 0 || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			continue
		}
		l := e.Label
		var side label.Position
		switch l.Position {
		case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight, label.UnlockedTop:
			side = label.UnlockedTop
		case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight, label.UnlockedBottom:
			side = label.UnlockedBottom
		default:
			continue
		}
		// Only the segment index is needed here. Stroke width affects
		// the perpendicular offset, which RenderedLabelTopLeft supplies.
		_, i := l.Position.GetPointOnRoute(e.Points, 0, e.LabelPercentage, l.Width, l.Height)
		p, q := e.Points[i], e.Points[i+1]
		if p.X != q.X && p.Y != q.Y {
			continue
		}
		run := math.Hypot(q.X-p.X, q.Y-p.Y)
		span, center, prev := l.Width, (p.X+q.X)/2, (old[0]+old[2])/2
		if p.X == q.X {
			span, center, prev = l.Height, (p.Y+q.Y)/2, (old[1]+old[3])/2
		}
		// Leave room at both bends for rounding or an arrowhead. Keep
		// minor offsets intact and avoid docking near a route endpoint.
		markers, _ := finishMarkers(e, i+1)
		if (run-span)/2 < max(14, markers+4) || math.Abs(center-prev) < 12 {
			continue
		}
		fraction := (geo.Route(e.Points[:i+1]).Length() + run/2) / e.Length()
		if fraction < .18 || fraction > .82 {
			continue
		}
		oldSide, oldFraction := l.Position, e.LabelPercentage
		l.Position, e.LabelPercentage = side, fraction
		next := finishBox(e.RenderedLabelTopLeft(), l.Width, l.Height)
		if !captionFits(obstacles, containers, c.box, c.wire+i, next) {
			l.Position, e.LabelPercentage = oldSide, oldFraction
			continue
		}
		obstacles[c.box] = next
		changed = true
	}
	return changed, nil
}

func captionFits(obstacles, containers []finishRect, box, wire int, next finishRect) bool {
	old := obstacles[box]
	// Don't move a caption into or out of a container. If it already
	// touches a wall, either side is eligible once it clears the wall.
	for _, r := range containers {
		inside := r[0] < old[0] && r[1] < old[1] && r[2] > old[2] && r[3] > old[3]
		if (inside && r.gap(next) >= 0) || (r.gap(old) > 0 && r.gap(next) < 0) {
			return false
		}
	}
	before, after := 18., 18.
	for j, obstacle := range obstacles {
		if j == wire || j == box {
			continue
		}
		before = min(before, old.gap(obstacle))
		after = min(after, next.gap(obstacle))
	}
	// Require at least 12 px around the new caption and preserve any
	// extra breathing room up to 18 px.
	return after >= max(12, before)
}
