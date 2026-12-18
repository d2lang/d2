package d2ports

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// PlaceWireLabels fits captions to rerouted connections around the rest of the board.
func PlaceWireLabels(ctx context.Context, g *d2graph.Graph, wires []*d2graph.Edge) error {
	return (&plan{wires: wires}).placeWireLabels(ctx, g)
}

// Place captions after routing so that even the last wire is visible to the
// first caption. Keep the layout engine's labels on ordinary edges fixed.
func (p *plan) placeWireLabels(ctx context.Context, g *d2graph.Graph) error {
	// A moving caption can only cover a segment of its own wire.
	// Keep the corresponding obstacle pointers for internal grid links.
	moving := make(map[*d2graph.Edge][]*geo.Box)
	for _, e := range p.wires {
		if e.Label.Value != "" {
			moving[e] = nil
		}
	}
	if len(moving) == 0 {
		return nil
	}
	var occupied []*geo.Box
	inside := func(a, b *d2graph.Object) bool {
		pin := p.pins[a]
		return pin != nil && pin.innerW > 0 && b != nil && b.IsDescendantOf(a.Parent)
	}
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
		line := p.track(e)
		start := len(occupied)
		for i, b := range line[1:] {
			a := line[i]
			occupied = append(occupied, geo.NewBox(geo.NewPoint(min(a.X, b.X)-r, min(a.Y, b.Y)-r), math.Abs(a.X-b.X)+2*r, math.Abs(a.Y-b.Y)+2*r))
		}
		_, movable := moving[e]
		if p.refine && movable && (inside(e.Src, e.Dst) || inside(e.Dst, e.Src)) {
			moving[e] = occupied[start:len(occupied):len(occupied)]
		}
		if !movable && e.Label.Value != "" && e.LabelPosition != nil {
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
	// Reserve all initial caption positions before repairing a collision.
	// An earlier caption must not take space needed by a later one.
	type caption struct {
		edge *d2graph.Edge
		box  *geo.Box
	}
	var captions []caption
	for _, e := range p.wires {
		if _, ok := moving[e]; !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if box := p.placeWireLabel(e, occupied, nil, nil); box != nil {
			occupied = append(occupied, box)
			if p.refine {
				captions = append(captions, caption{e, box})
			}
		}
	}
	for _, c := range captions {
		*c.box = paintedCaption(c.edge, c.box.TopLeft)
	}
	for _, c := range captions {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, b := range occupied {
			if b != c.box && c.box.Overlaps(*b) {
				if clear := p.placeWireLabel(c.edge, occupied, c.box, moving[c.edge]); clear != nil {
					*c.box = *clear
				}
				break
			}
		}
	}
	return nil
}

// The renderer paints beyond the measured text for plain captions.
func paintedCaption(e *d2graph.Edge, pt *geo.Point) geo.Box {
	var c d2target.Connection
	c.LabelWidth, c.LabelHeight, c.Language = e.LabelDimensions.Width, e.LabelDimensions.Height, e.Language
	x, y, w, h := c.LabelFillBounds(pt.X, pt.Y)
	return geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
}

// Try both sides of each straight run. Prefer the fewest collisions, then
// the most room on either side of the caption along that run.
// When revisiting an existing label, accept only a completely clear
// alternative, using the entire painted area for all captions.
func (p *plan) placeWireLabel(e *d2graph.Edge, occupied []*geo.Box, current *geo.Box, own []*geo.Box) *geo.Box {
	route := geo.Route(e.Route)
	// Score the same coordinates the exporter will paint. Rounding a
	// route and its fraction can move a caption across a pixel boundary.
	if p.refine {
		route = make(geo.Route, len(e.Route))
		for i, point := range e.Route {
			q := *point
			q.TruncateDecimals()
			q.TruncateFloat32()
			route[i] = &q
		}
	}
	total := route.Length()
	if total == 0 {
		return nil
	}
	w, h := float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height)
	var best *geo.Box
	minHits, bestRoom := math.MaxInt, math.Inf(-1)
	var distance float64
	for i, b := range route[1:] {
		a := route[i]
		length := math.Abs(a.X-b.X) + math.Abs(a.Y-b.Y)
		if length == 0 {
			continue
		}
		span := w
		if a.X == b.X {
			span = h
		}
		// Prefer the same physical side of a row even for return signals.
		order := [...]label.Position{label.UnlockedTop, label.UnlockedBottom, label.UnlockedMiddle}
		sides := order[:2]
		// When neither side fits between adjacent wires, center the text
		// on its own vertical segment. Never mask a turn or another wire.
		if len(own) == len(route)-1 && a.X == b.X && length >= span+2*shapeGap {
			sides = order[:]
		}
		if p.refine && len(e.Route) == 2 && (a.X > b.X || a.Y > b.Y) {
			sides[0], sides[1] = sides[1], sides[0]
		}
		// The center may just clip a crossing wire while the next
		// regular fraction runs into a box. On a retry, also try the
		// two positions that leave exactly one clearance at the ends.
		samples := [7]float64{.5, .33, .67, .15, .85}
		fractions := samples[:5]
		if current != nil && length > span+2*shapeGap {
			f := (span/2 + shapeGap) / length
			fractions = append(fractions, f, 1-f)
		}
		// A shallow jog splits a long channel into two short segments.
		// Try a caption near the turn if the ordinary samples would put
		// it under the port or over the destination.
		if len(own) > 0 && length > 2*shapeGap && length < span+2*shapeGap {
			f := shapeGap / 2 / length
			if i > 0 {
				fractions = append(fractions, f)
			}
			if i+2 < len(route) {
				fractions = append(fractions, 1-f)
			}
		}
		for _, f := range fractions {
			fraction := (distance + length*f) / total
			if p.refine {
				fraction = float64(float32(fraction))
			}
			room := length*min(f, 1-f) - span/2
			if minHits == 0 && room <= bestRoom {
				continue
			}
			for _, side := range sides {
				var skip *geo.Box
				if side == label.UnlockedMiddle {
					if room < shapeGap {
						continue
					}
					skip = own[i]
				}
				pt, _ := side.GetPointOnRoute(route, e.StrokeWidth(), fraction, w, h)
				area := geo.Box{TopLeft: geo.NewPoint(pt.X-2, pt.Y-2), Width: w + 4, Height: h + 4}
				if current != nil {
					area = paintedCaption(e, pt)
				}
				hits := 0
				for _, other := range occupied {
					if other != current && other != skip && area.Overlaps(*other) {
						hits++
						if current != nil || hits > minHits {
							break
						}
					}
				}
				if current != nil && hits > 0 {
					continue
				}
				if hits < minHits || hits == minHits && room > bestRoom {
					minHits, bestRoom = hits, room
					if current == nil {
						best = geo.NewBox(pt, w, h)
					} else {
						best = &area
					}
					e.LabelPosition = new(side.String())
					e.LabelPercentage = new(fraction)
				}
				if hits == 0 {
					break
				}
			}
		}
		distance += length
	}
	return best
}
