package d2ports

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// PlaceWireLabels fits captions to rerouted connections around the rest of the board.
func PlaceWireLabels(ctx context.Context, g *d2graph.Graph, wires []*d2graph.Edge) error {
	return (&plan{wires: wires}).placeWireLabels(ctx, g)
}

type wireCaption struct {
	edge *d2graph.Edge
	box  *geo.Box
}

// RepairHostLabels moves an automatic caption only if its painted background
// covers a marker and another position clears every obstacle. Do this after
// choosing a branch order so a retry sees the same hosts as its baseline.
func RepairHostLabels(ctx context.Context, g *d2graph.Graph, branches []*d2graph.Edge) error {
	var repair []wireCaption
	seen := make(map[*d2graph.Edge]bool)
	for _, e := range branches {
		for i, h := range [2]*d2graph.Edge{e.SrcEdge, e.DstEdge} {
			if h == nil || seen[h] || h.Label.Value == "" || h.IsCurve || h.LabelPosition == nil || h.Attributes.LabelPosition != nil || h.HasIcon() || len(h.Route) < 2 || len(e.Route) < 2 {
				continue
			}
			c := d2exporter.ToConnection(h, g.Theme)
			pt := c.GetLabelTopLeft()
			if pt == nil {
				continue
			}
			box := paintedCaption(h, pt)
			if !coversMarker(h, box, -1) && !coversMarker(e, box, i) {
				continue
			}
			seen[h] = true
			repair = append(repair, wireCaption{h, &box})
		}
	}
	if len(repair) == 0 {
		return nil
	}
	return (&plan{refine: true, junctions: true}).positionWireLabels(ctx, g, repair)
}

// Place captions after routing so that even the last wire is visible to the
// first caption. Keep the layout engine's labels on ordinary edges fixed.
func (p *plan) placeWireLabels(ctx context.Context, g *d2graph.Graph) error {
	return p.positionWireLabels(ctx, g, nil)
}

func (p *plan) positionWireLabels(ctx context.Context, g *d2graph.Graph, repair []wireCaption) error {
	// A moving caption can only cover a segment of its own wire.
	// Keep the corresponding obstacle pointers for internal grid links.
	moving := make(map[*d2graph.Edge][]*geo.Box)
	for _, e := range p.wires {
		if e.Label.Value != "" {
			moving[e] = nil
		}
	}
	for _, c := range repair {
		moving[c.edge] = nil
	}
	if len(moving) == 0 {
		return nil
	}
	occupied := objectInk(g)
	inside := func(a, b *d2graph.Object) bool {
		pin := p.pins[a]
		return pin != nil && pin.innerW > 0 && b != nil && b.IsDescendantOf(a.Parent)
	}
	for _, e := range g.Edges {
		if len(e.Route) < 2 {
			continue
		}
		start := len(occupied)
		occupied = p.appendLine(occupied, e)
		_, movable := moving[e]
		if movable && (p.junctions || p.refine && (inside(e.Src, e.Dst) || inside(e.Dst, e.Src))) {
			moving[e] = occupied[start:len(occupied):len(occupied)]
		}
		if p.junctions {
			for _, box := range wireMarkers(e) {
				if box.TopLeft != nil {
					occupied = append(occupied, &box)
				}
			}
		}
		if !movable && e.Label.Value != "" && e.LabelPosition != nil {
			var fraction float64
			if e.LabelPercentage != nil {
				fraction = *e.LabelPercentage
			}
			w, h := float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height)
			if pt, _ := label.FromString(*e.LabelPosition).GetPointOnRoute(e.Route, e.StrokeWidth(), fraction, w, h); pt != nil {
				if p.junctions {
					ink := paintedCaption(e, pt)
					occupied = append(occupied, &ink)
				} else {
					occupied = append(occupied, geo.NewBox(pt, w, h))
				}
			}
		}
	}
	// Reserve all initial caption positions before repairing a collision.
	// An earlier caption must not take space needed by a later one.
	var captions []wireCaption
	for _, e := range p.wires {
		if _, ok := moving[e]; !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var own []*geo.Box
		if p.junctions {
			own = moving[e]
		}
		if box := p.placeWireLabel(e, occupied, nil, own); box != nil {
			occupied = append(occupied, box)
			if p.refine {
				captions = append(captions, wireCaption{e, box})
			}
		}
	}
	for _, c := range captions {
		if !p.junctions {
			*c.box = paintedCaption(c.edge, c.box.TopLeft)
		}
	}
	for _, c := range repair {
		occupied = append(occupied, c.box)
	}
	for _, c := range append(captions, repair...) {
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

// objectInk returns the space that a label of a wire should stay off, except
// for that of the wires.
func objectInk(g *d2graph.Graph) []*geo.Box {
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
	return occupied
}

// appendLine adds the segments of a wire as painted.
func (p *plan) appendLine(ink []*geo.Box, e *d2graph.Edge) []*geo.Box {
	r := e.StrokeWidth() / 2
	line := p.track(e)
	for i := 1; i < len(line); i++ {
		a, b := line[i-1], line[i]
		ink = append(ink, geo.NewBox(geo.NewPoint(min(a.X, b.X)-r, min(a.Y, b.Y)-r), math.Abs(a.X-b.X)+2*r, math.Abs(a.Y-b.Y)+2*r))
	}
	return ink
}

// clearPortNames moves the labels at the ends of a wire to its other side if
// one of them covers the name of a port and the other side is clear.
func (p *plan) clearPortNames(g *d2graph.Graph) {
	for _, e := range p.wires {
		// A second layout of the same board starts over.
		e.FlipEndpointLabels = false
		if p.pins[e.Src] == nil && p.pins[e.Dst] == nil || e.SrcArrowhead == nil && e.DstArrowhead == nil {
			continue
		}
		var c d2target.Connection
		d2exporter.ExportConnectionForLayout(&c, e, g.Theme)
		bottom, _ := c.EndpointLabelLane()
		var flipped []*geo.Box
		covered := false
		for i, text := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
			if text == nil {
				continue
			}
			w, h := float64(text.LabelWidth), float64(text.LabelHeight)
			o := [2]*d2graph.Object{e.Src, e.Dst}[i]
			if pin := p.pins[o]; pin != nil && !lateral(pin.side) && o.HasLabel() {
				box := geo.NewBox(c.ArrowheadLabelDock(i == 1, bottom, text), w, h)
				if pt := o.GetLabelTopLeft(); pt != nil && box.Overlaps(*geo.NewBox(pt, float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height))) {
					covered = true
				}
			}
			flipped = append(flipped, geo.NewBox(c.ArrowheadLabelDock(i == 1, !bottom, text), w, h))
		}
		if !covered {
			continue
		}
		ink := objectInk(g)
		for _, other := range g.Edges {
			ink = append(ink, routedLabels([]*d2graph.Edge{other}, other != e)...)
			ink = p.appendLine(ink, other)
		}
		e.FlipEndpointLabels = true
		for _, box := range flipped {
			for _, b := range ink {
				if box.Overlaps(*b) {
					e.FlipEndpointLabels = false
				}
			}
		}
	}
}

// The renderer paints beyond the measured text for plain captions.
func paintedCaption(e *d2graph.Edge, pt *geo.Point) geo.Box {
	var c d2target.Connection
	c.LabelWidth, c.LabelHeight, c.Language = e.LabelDimensions.Width, e.LabelDimensions.Height, e.Language
	x, y, w, h := c.LabelFillBounds(pt.X, pt.Y)
	return geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
}

// Try both sides of each straight run. Prefer the least collisions, then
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
	var runs [2]float64
	var paintX, paintY float64
	if p.junctions {
		runs = MarkerRuns(e)
		area := paintedCaption(e, &geo.Point{})
		paintX, paintY = area.Width, area.Height
	}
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
		if current != nil && len(own) == len(route)-1 && a.X == b.X && length >= span+2*shapeGap {
			sides = order[:]
		}
		if p.refine && len(e.Route) == 2 && (a.X > b.X || a.Y > b.Y) {
			sides[0], sides[1] = sides[1], sides[0]
		}
		// The center may just clip a crossing wire while the next
		// regular fraction runs into a box. On a retry, also try the
		// two positions that leave exactly one clearance at the ends.
		samples := [9]float64{.5, .33, .67, .15, .85}
		fractions := samples[:5]
		if p.junctions {
			// Try the interval beside a wall or a large arrowhead when
			// none of the usual caption fractions fit between them.
			ink := paintX
			if a.X == b.X {
				ink = paintY
			}
			lo, hi := shapeGap+ink/2, shapeGap+ink/2
			if i == 0 {
				lo = max(lo, runs[0]+ink/2+5)
			}
			if i+2 == len(route) {
				hi = max(hi, runs[1]+ink/2+5)
			}
			if lo+hi < length {
				fractions = append(fractions, lo/length, 1-hi/length)
			}
		}
		if current != nil && length > span+2*shapeGap {
			f := (span/2 + shapeGap) / length
			fractions = append(fractions, f, 1-f)
		}
		// A shallow jog splits a long channel into two short segments.
		// Try a caption near the turn if the ordinary samples would put
		// it under the port or over the destination.
		if current != nil && len(own) > 0 && length > 2*shapeGap && length < span+2*shapeGap {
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
				// Pixel rounding can place the padded background a fraction
				// over its own stroke. Only skip that one segment, never
				// another wire, the neighboring bend or a marker.
				if p.junctions && len(own) == len(route)-1 {
					skip = own[i]
				}
				if side == label.UnlockedMiddle {
					if room < shapeGap {
						continue
					}
					skip = own[i]
				}
				pt, _ := side.GetPointOnRoute(route, e.StrokeWidth(), fraction, w, h)
				area := geo.Box{TopLeft: geo.NewPoint(pt.X-2, pt.Y-2), Width: w + 4, Height: h + 4}
				if current != nil || p.junctions {
					area = paintedCaption(e, pt)
				}
				hits := 0
				for _, other := range occupied {
					if other != current && other != skip && area.Overlaps(*other) {
						hits++
						// Hiding text, a shape or an arrowhead is worse than
						// touching a wire or the border of a container.
						if min(other.Width, other.Height) > 6 {
							hits += 9
						}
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
					if current == nil && !p.junctions {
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
