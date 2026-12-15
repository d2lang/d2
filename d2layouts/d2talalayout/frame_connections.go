package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// Frames are initially fitted to their children. A later detour or a caption
// beside a short branch can leave the frame even if it clears every obstacle.
// Fit the affected walls to that final ink without moving branches or ports.
func containFrameConnections(ctx context.Context, input seedInput, best seedResult) (seedResult, error) {
	g := best.graph
	if g.HasFixedNode() {
		return best, nil
	}
	for _, n := range input.graph.Nodes {
		if len(n.Nears) != 0 {
			return best, nil
		}
	}

	// Collect only the walls that need to move. A frame enclosing a resized
	// child must also enclose its new bounds. Compare against the original walls
	// so the result does not depend on the order in which edges are visited.
	bounds := make(map[*layoutgraph.Node]finishRect)
	points := 0
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return best, err
		}
		points += len(e.Points)
		if points > 1000 || e.IsCurve {
			return best, nil
		}
		if e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		frame := e.From.NearestSharedAncestor(e.To)
		if frame == nil {
			continue
		}
		ink := frameConnectionBounds(e)
		for ; frame != nil; frame = frame.Container {
			old := finishBox(frame.TopLeft, frame.Width, frame.Height)
			next := fitConnectionBounds(frame, old, ink)
			if next == old {
				break
			}
			// Moving a wall with incident edges would detach their ports.
			if !resizeBoardFlatFace(frame) || frame.Shape.AspectRatio1() || frame.IsInvisible || frame.RigidSize ||
				len(frame.Edges) != 0 || frame.DesiredWidth != nil || frame.DesiredHeight != nil {
				return best, nil
			}
			if prev, ok := bounds[frame]; ok {
				next = next.union(prev)
			}
			bounds[frame] = next
			ink = next
		}
	}
	if len(bounds) == 0 {
		insetCaptionWall(g, bounds)
	}
	if len(bounds) == 0 {
		return best, nil
	}

	// One private trial for the drawing. In particular, a wider frame can
	// recenter its title over a wire or envelop an unrelated sibling.
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		for _, frame := range g.Nodes {
			if r, ok := bounds[frame]; ok {
				// Preserve existing sibling clearance up to the ordinary gap.
				old := finishBox(frame.TopLeft, frame.Width, frame.Height)
				for _, sibling := range g.Containers[frame.Container] {
					if sibling == frame || sibling.IsInvisible {
						continue
					}
					a, b := sibling.BoundingBox(nil)
					prev := finishRect{a.X, a.Y, b.X, b.Y}
					next, changed := bounds[sibling]
					if !changed {
						next = prev
					}
					if r.gap(next) < min(layoutgraph.NodeGap, old.gap(prev)) {
						return best, nil
					}
				}
			}
		}
		trial, err := engine.CloneForPlacement(ctx, g)
		if err != nil {
			return best, err
		}
		for i, frame := range g.Nodes {
			if r, ok := bounds[frame]; ok {
				n := trial.Nodes[i]
				n.TopLeft = geo.NewPoint(r[0], r[1])
				n.Width, n.Height = r[2]-r[0], r[3]-r[1]
			}
		}
		placement.Normalize(trial)
		if w, h := trial.Dimensions(); w > limits.MaxGraphSize || h > limits.MaxGraphSize {
			return best, nil
		}
		before, err := quality.InspectLoopClearance(ctx, g)
		if err != nil {
			return best, err
		}
		after, err := quality.InspectLoopClearance(ctx, trial)
		if err != nil || !after.Preserves(before) {
			return best, err
		}
		candidate, err := evaluateSeedResult(ctx, input, trial)
		candidate.seed = best.seed
		return candidate, err
	})
}

func (r finishRect) union(s finishRect) finishRect {
	return finishRect{min(r[0], s[0]), min(r[1], s[1]), max(r[2], s[2]), max(r[3], s[3])}
}

// Use the unrounded route and the actual stroke offset of outside captions.
// The placement bounds round coordinates and use a nominal line width.
func frameConnectionBounds(e *layoutgraph.Edge) finishRect {
	ink := finishBox(e.Points[0], 0, 0)
	for _, p := range e.Points[1:] {
		ink = ink.union(finishBox(p, 0, 0))
	}
	if l := e.Label; l != nil && l.Position != label.Unset {
		ink = ink.union(finishBox(e.RenderedLabelTopLeft(), l.Width, l.Height))
	}
	if l := e.SourceArrowheadLabel; l != nil {
		ink = ink.union(finishBox(e.ArrowheadLabelTopLeft(e.Points, false), l.Width, l.Height))
	}
	if l := e.TargetArrowheadLabel; l != nil {
		ink = ink.union(finishBox(e.ArrowheadLabelTopLeft(e.Points, true), l.Width, l.Height))
	}
	return ink
}

func fitConnectionBounds(frame *layoutgraph.Node, r, ink finishRect) finishRect {
	// Leave a gutter on the expanding side. If a route went around the
	// header, move the title band past it too.
	const gap = layoutgraph.MinRouteNodeClearance
	if ink[0] < r[0] {
		r[0] = math.Floor(ink[0] - gap)
	}
	if ink[2] > r[2] {
		r[2] = math.Ceil(ink[2] + gap)
	}
	var header, footer float64
	if l := frame.Label; l != nil {
		switch l.Position {
		case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight:
			header = l.Height + label.PADDING
		case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight:
			footer = l.Height + label.PADDING
		}
	}
	if ink[1] < r[1] {
		r[1] = math.Floor(ink[1] - gap - header)
	}
	if ink[3] > r[3] {
		r[3] = math.Ceil(ink[3] + gap + footer)
	}
	return r
}

// A caption on a horizontal run can straddle a wall even when the frame
// has unused padding. Try reclaiming some of that padding before giving up.
// Only one wall moves. The existing private trial checks title clearance.
func insetCaptionWall(g *layoutgraph.Graph, bounds map[*layoutgraph.Node]finishRect) {
	for _, e := range g.Edges {
		l := e.Label
		if e.IsInvisible || len(e.Points) < 2 ||
			l == nil || l.Position == label.Unset || l.PositionFixed() {
			continue
		}
		last, segment := len(e.Points)-1, 0
		if last > 1 {
			_, segment = l.Position.GetPointOnRoute(e.Points, 0, e.LabelPercentage, l.Width, l.Height)
			if segment != 0 && segment != last-1 {
				continue
			}
		}
		p, q := e.Points[segment], e.Points[segment+1]
		if p.Y != q.Y {
			continue
		}
		box := finishBox(e.RenderedLabelTopLeft(), l.Width, l.Height)
		// A bent route can only adjust the frame on the labeled end.
		// Keep the whole caption on that run and leave the bend in place.
		if last > 1 && (box[0] < min(p.X, q.X) || box[2] > max(p.X, q.X)) {
			continue
		}
		for _, side := range []struct {
			inside, outside *layoutgraph.Node
			segment, wall   int
		}{{e.From, e.To, 0, 2}, {e.To, e.From, last - 1, 0}} {
			if segment != side.segment {
				continue
			}
			f, wall := side.inside.Container, side.wall
			if p.X > q.X {
				wall = 2 - wall
			}
			if f == nil || len(f.Edges) != 0 || f.DesiredWidth != nil || f.DesiredHeight != nil || f.RigidSize || f.IsInvisible ||
				f.Is3D || f.IsMultiple || f.Icon != nil || side.outside.IsDescendantOf(f) ||
				(f.ShapeType() != shape.SQUARE_TYPE && f.ShapeType() != shape.PACKAGE_TYPE) {
				continue
			}
			r := finishBox(f.TopLeft, f.Width, f.Height)
			if r[wall] <= box[0] || r[wall] >= box[2] || box[1] < r[1] || box[3] > r[3] {
				continue
			}
			strip := r
			if wall == 2 {
				r[2] = math.Floor(box[0] - layoutgraph.MinRouteNodeClearance)
			} else {
				r[0] = math.Ceil(box[2] + layoutgraph.MinRouteNodeClearance)
			}
			strip[2-wall] = r[wall]
			if r[0] >= r[2] || f.Label != nil && r[2]-r[0] < f.Label.Width+2*label.PADDING {
				continue
			}
			if clearWallStrip(g, f, strip, box, wall) {
				bounds[f] = r
				return
			}
		}
	}
}

// Keep children inside with a gutter. Moving past a bend or another
// caption could change which frame that part of the wire belongs to.
func clearWallStrip(g *layoutgraph.Graph, f *layoutgraph.Node, strip, box finishRect, wall int) bool {
	for _, child := range g.Containers[f] {
		a, b := child.BoundingBox(nil)
		if strip.gap(finishRect{a.X, a.Y, b.X, b.Y}) < layoutgraph.NodeGap {
			return false
		}
	}
	for _, e := range g.Edges {
		for _, p := range e.Points {
			if strip.gap(finishBox(p, 0, 0)) <= 0 {
				return false
			}
		}
	}
	// Leave room inside the new wall. A caption outside the old one
	// only gains clearance.
	if wall == 2 {
		strip[0] -= label.PADDING
	} else {
		strip[2] += label.PADDING
	}
	for _, caption := range finishObstacles(g) {
		if caption != box && strip.gap(caption) <= 0 {
			return false
		}
	}
	return true
}
