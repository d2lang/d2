package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type cycleInk struct {
	edge   *d2graph.Edge
	stroke float64
	points []geo.Point
}

type cycleClearance struct {
	guard *limits.WorkGuard
	frame *geo.Box
	boxes []*geo.Box
	paths []cycleInk
}

func (s *cycleClearance) score(box *geo.Box, own *d2graph.Edge, best int) (int, error) {
	if err := s.guard.Add(int64(len(s.boxes))); err != nil {
		return 0, err
	}
	hits := 0
	if s.frame != nil && (!s.frame.Contains(box.TopLeft) || !s.frame.Contains(geo.NewPoint(box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height))) {
		hits += 100
	}
	for _, item := range s.boxes {
		if box.Overlaps(*item) {
			hits += 100
		}
	}
	for _, other := range s.paths {
		if hits >= best {
			break
		}
		if own != nil && own == other.edge {
			continue
		}
		if err := s.guard.Add(int64(len(other.points))); err != nil {
			return 0, err
		}
		for i := 1; i < len(other.points); i++ {
			a, b := &other.points[i-1], &other.points[i]
			if box.Contains(a) || box.Intersects(geo.Segment{Start: a, End: b}, other.stroke/2) {
				hits++
				break
			}
		}
	}
	return hits, nil
}

// Reserve the same painted centerlines, marker bounds, and text backdrops
// as export. An inline caption can mask its own shaft, but should avoid
// crossings and adjacent return wires.
func (r *cycleRing) labels(ctx context.Context, move bool, protect func(*d2graph.Object, *geo.Box)) error {
	guard, err := limits.NewWorkGuard(ctx, "cycle labels", limits.MaxLabelPlacementWorkUnits)
	if err != nil {
		return err
	}
	s := cycleClearance{guard: guard}
	if r.owner.Parent != nil {
		s.frame = r.owner.Box
		s.reserveLabel(r.owner)
	}
	for _, m := range r.byNode {
		s.boxes = append(s.boxes, m.node.Box)
	}
	for _, e := range r.links {
		if len(e.Route) < 2 {
			continue
		}
		var c d2target.Connection
		d2exporter.ExportConnectionForLayout(&c, e, e.Src.Graph.Theme)
		points := c.EndpointMotionPath(e.EndpointStrokeWidths()).Points
		s.paths = append(s.paths, cycleInk{e, c.StrokeWidth, points})
		for i, arrow := range [2]d2target.Arrowhead{c.SrcArrow, c.DstArrow} {
			a, b := 1, 0
			if i == 1 {
				a, b = len(c.Route)-2, len(c.Route)-1
			}
			if lo, hi, ok := arrow.ProjectedBounds(c.Route[a], c.Route[b], c.StrokeWidth); ok {
				s.boxes = append(s.boxes, geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y))
			}
		}
	}
	// An outside caller approaches its member from beyond the rim.
	// Keep the approach clear when choosing the side of an image caption.
	for _, c := range r.calls {
		if c.peer.Box != nil && c.peer.TopLeft != nil && c.child.TopLeft != nil {
			s.paths = append(s.paths, cycleInk{nil, 2, []geo.Point{*c.child.Center(), *c.peer.Center()}})
		}
	}
	for _, o := range r.owner.ChildrenArray {
		if move && o.Port == nil && o.HasLabel() && o.Attributes.LabelPosition == nil && o.LabelPosition != nil && label.FromString(*o.LabelPosition).IsOutside() {
			if blocked, err := s.moveCaption(o); err != nil {
				return err
			} else if blocked {
				protect(o, geo.NewBox(o.GetLabelTopLeft(), float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)))
			}
		}
		s.reserveLabel(o)
	}
	for _, e := range r.links {
		if len(e.Route) >= 2 && e.Label.Value != "" {
			if err := s.placeCaption(e); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func (s *cycleClearance) reserveLabel(o *d2graph.Object) {
	if !o.HasLabel() {
		return
	}
	if tl := o.GetLabelTopLeft(); tl != nil {
		s.boxes = append(s.boxes, geo.NewBox(tl, float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)))
	}
}

func (s *cycleClearance) moveCaption(o *d2graph.Object) (bool, error) {
	best := math.MaxInt
	for _, pos := range [...]label.Position{
		label.OutsideBottomCenter, label.OutsideTopCenter, label.OutsideLeftMiddle, label.OutsideRightMiddle,
		label.OutsideLeftBottom, label.OutsideRightBottom, label.OutsideLeftTop, label.OutsideRightTop,
		label.OutsideCornerSW, label.OutsideCornerSE, label.OutsideCornerNW, label.OutsideCornerNE,
	} {
		w, h := float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)
		pt := pos.GetPointOnBox(o.Box, label.PADDING, w, h)
		box := geo.NewBox(geo.NewPoint(pt.X-2, pt.Y-2), w+4, h+4)
		hits, err := s.score(box, nil, best)
		if err != nil {
			return false, err
		}
		if hits < best {
			best = hits
			o.LabelPosition = new(pos.String())
		}
		if hits == 0 {
			break
		}
	}
	return best > 0, nil
}

// LabelPercentage measures distance along the control polygon. Only at
// cubic joins do the polygon and the painted arc share a point and tangent.
// Try those joins from the middle out, including any endpoint extensions
// in the length used by the renderer.
func cycleCaptionFractions(c *d2target.Connection) []float64 {
	if !c.IsCurve || len(c.Route) < 7 {
		return []float64{.5, .35, .65, .25, .75, .15, .85}
	}
	route := geo.Route(c.Route)
	length, n := route.Length(), (len(route)-1)/3
	fractions := make([]float64, 0, n-1)
	for i := 0; i < n-1; i++ {
		joint := (n + 1 + i) / 2
		if i%2 != 0 {
			joint = (n - i) / 2
		}
		fractions = append(fractions, route[:3*joint+1].Length()/length)
	}
	return fractions
}

func (s *cycleClearance) placeCaption(e *d2graph.Edge) error {
	var c d2target.Connection
	d2exporter.ExportConnectionForLayout(&c, e, e.Src.Graph.Theme)
	best := math.MaxInt
	var chosen *geo.Box
search:
	for _, f := range cycleCaptionFractions(&c) {
		for _, pos := range [...]label.Position{label.UnlockedMiddle, label.UnlockedTop, label.UnlockedBottom} {
			c.LabelPosition, c.LabelPercentage = pos.String(), float64(float32(f))
			pt := c.GetLabelTopLeft()
			x, y, width, height := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
			box := geo.NewBox(geo.NewPoint(x-1, y-1), width+2, height+2)
			var own *d2graph.Edge
			if pos.IsOnEdge() {
				own = e
			}
			hits, err := s.score(box, own, best)
			if err != nil {
				return err
			}
			if hits < best {
				best, chosen = hits, box
				e.LabelPosition, e.LabelPercentage = new(pos.String()), new(f)
			}
			if hits == 0 {
				break search
			}
		}
	}
	s.boxes = append(s.boxes, chosen)
	return nil
}
