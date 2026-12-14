package d2ports

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Place captions after routing so that even the last wire is visible to the
// first caption. Keep the layout engine's labels on ordinary edges fixed.
func (p *plan) placeWireLabels(ctx context.Context, g *d2graph.Graph) error {
	moving := make(map[*d2graph.Edge]bool)
	for _, e := range p.wires {
		if e.Label.Value != "" {
			moving[e] = true
		}
	}
	if len(moving) == 0 {
		return nil
	}
	var occupied []*geo.Box
	for _, o := range g.Objects {
		if o.IsContainer() {
			// A wire can run inside a container, but its label shouldn't
			// straddle the border.
			x, y, w, h := o.TopLeft.X, o.TopLeft.Y, o.Width, o.Height
			occupied = append(occupied, geo.NewBox(o.TopLeft, w, 0), geo.NewBox(o.TopLeft, 0, h),
				geo.NewBox(geo.NewPoint(x+w, y), 0, h), geo.NewBox(geo.NewPoint(x, y+h), w, 0))
		} else {
			occupied = append(occupied, o.Box)
		}
		if o.HasLabel() {
			if pt := o.GetLabelTopLeft(); pt != nil {
				occupied = append(occupied, geo.NewBox(pt, float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)))
			}
		}
	}
	for _, e := range g.Edges {
		if len(e.Route) < 2 {
			continue
		}
		r := e.StrokeWidth() / 2
		for i, b := range e.Route[1:] {
			a := e.Route[i]
			occupied = append(occupied, geo.NewBox(geo.NewPoint(min(a.X, b.X)-r, min(a.Y, b.Y)-r), math.Abs(a.X-b.X)+2*r, math.Abs(a.Y-b.Y)+2*r))
		}
		if !moving[e] && e.Label.Value != "" && e.LabelPosition != nil {
			var fraction float64
			if e.LabelPercentage != nil {
				fraction = *e.LabelPercentage
			}
			w, h := float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height)
			if pt, _ := label.FromString(*e.LabelPosition).GetPointOnRoute(e.Route, e.StrokeWidth(), fraction, w, h); pt != nil {
				occupied = append(occupied, geo.NewBox(pt, w, h))
			}
		}
	}
	for _, e := range p.wires {
		if !moving[e] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if box := placeWireLabel(e, occupied); box != nil {
			occupied = append(occupied, box)
		}
	}
	return nil
}

// Try both sides of each straight run. Prefer the fewest collisions, then
// the most room on either side of the caption along that run.
func placeWireLabel(e *d2graph.Edge, occupied []*geo.Box) *geo.Box {
	total := geo.Route(e.Route).Length()
	if total == 0 {
		return nil
	}
	w, h := float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height)
	var best *geo.Box
	minHits, bestRoom := math.MaxInt, math.Inf(-1)
	var distance float64
	for i, b := range e.Route[1:] {
		a := e.Route[i]
		length := math.Abs(a.X-b.X) + math.Abs(a.Y-b.Y)
		if length == 0 {
			continue
		}
		span := w
		if a.X == b.X {
			span = h
		}
		for _, f := range []float64{.5, .33, .67, .15, .85} {
			fraction := (distance + length*f) / total
			room := length*min(f, 1-f) - span/2
			for _, side := range []label.Position{label.UnlockedTop, label.UnlockedBottom} {
				pt, _ := side.GetPointOnRoute(e.Route, e.StrokeWidth(), fraction, w, h)
				area := geo.NewBox(geo.NewPoint(pt.X-2, pt.Y-2), w+4, h+4)
				hits := 0
				for _, other := range occupied {
					if area.Overlaps(*other) {
						hits++
					}
				}
				if hits < minHits || hits == minHits && room > bestRoom {
					minHits, bestRoom = hits, room
					best = geo.NewBox(pt, w, h)
					e.LabelPosition = new(side.String())
					e.LabelPercentage = new(fraction)
				}
			}
		}
		distance += length
	}
	return best
}
