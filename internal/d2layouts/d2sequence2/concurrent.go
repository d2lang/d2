package sequencediagram

import (
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A local event or another send may occur between dispatch and receipt.
// The timing check keeps both instants fixed. Check the actual ink once
// we know the lane spacing and any activation offsets.
type flightPair struct {
	flight, next *item
}

func (d *diagram) connectEvent(event *item, arrivals []pendingArrival) {
	lane := d.rank[d.owner[event.object]]
	for _, a := range arrivals {
		if a.remaining <= 0 || a.remaining >= a.part.drop {
			continue
		}
		e := a.part.edge
		i, j := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
		if i != j && lane >= min(i, j) && lane <= max(i, j) {
			d.duringFlight = append(d.duringFlight, flightPair{a.part, event})
		}
	}
}

// Include the arrowhead when another wire can pass in front of the tip.
func flightObstacles(dst []captionObstacle, c *d2target.Connection) []captionObstacle {
	return arrowheadObstacles(messageObstacles(dst, c, 0), c, 0)
}

// Crossing runs compare one message with many others. Project it once
// per routing pass and reuse the same rounded geometry for every pair.
type flightDrawing struct {
	wire    d2target.Connection
	marks   []captionObstacle
	storage [6]captionObstacle
}

func (d *diagram) flight(it *item) *flightDrawing {
	if it.drawing == nil {
		f := &flightDrawing{}
		d.exportMessage(&f.wire, it.edge)
		f.marks = flightObstacles(f.storage[:0], &f.wire)
		it.drawing = f
	}
	return it.drawing
}

// Move the right endpoint on a private copy when testing wider lanes.
func flightTrial(c *d2target.Connection) func(float64) {
	a, b := *c.Route[0], *c.Route[1]
	c.Route = []*geo.Point{&a, &b}
	right := &b
	if a.X > b.X {
		right = &a
	}
	x := right.X
	return func(extra float64) { right.X = x + extra }
}

// An event keeps its exact time and center on its participant. When the
// participant is between the sender and receiver, try opening each adjacent
// interval separately so a balanced lane solve cannot undo the clearance.
func (d *diagram) eventSpacing(pair flightPair, first d2target.Connection, left, right, limit int) (int, int, int) {
	event := pair.next.object
	box := objectBounds(event)
	pad := label.PADDING + event.StrokeWidth()/2
	box = bounds{box.minX - pad, box.minY - pad, box.maxX + pad, box.maxY + pad}
	// A decorated marker may extend past its outline. For a plain marker
	// we can use the actual boundary when testing the slanted segment.
	plain := !event.HasIcon() && event.Link == nil && event.Tooltip == nil &&
		!event.Is3D() && !event.IsMultiple() &&
		(event.LabelPosition == nil || !label.FromString(*event.LabelPosition).IsOutside())
	move := flightTrial(&first)
	var a [6]captionObstacle
	clear := func(extra int, shift bool) bool {
		move(float64(extra))
		body := box
		if shift {
			body.minX += float64(extra)
			body.maxX += float64(extra)
		}
		for _, o := range flightObstacles(a[:0], &first) {
			side := o.at(body)
			if !body.overlaps(side) {
				continue
			}
			if plain && event.Shape.Value == d2target.ShapeCircle && o.slope != 0 {
				// The radius perpendicular to the segment projects to a larger
				// vertical distance. Compare at the center, not the box corners.
				x := (body.minX + body.maxX) / 2
				y := (o.minY+o.maxY)/2 + o.slope*(x-(o.minX+o.maxX)/2)
				r := max(body.maxY-body.minY, body.maxX-body.minX) / 2
				if math.Abs(event.Center().Y-y) > (r+first.StrokeWidth/2)*math.Hypot(1, o.slope) {
					continue
				}
			}
			// A diamond only occupies the center of each side of its box.
			// Test its four vertices before widening lanes.
			if plain && event.Shape.Value == d2target.ShapeDiamond && o.slope != 0 {
				mid := (body.minX + body.maxX) / 2
				center := o.at(bounds{minX: mid - pad, maxX: mid + pad})
				if center.maxY < body.minY && side.maxY < event.Center().Y-pad ||
					center.minY > body.maxY && side.minY > event.Center().Y+pad {
					continue
				}
			}
			return false
		}
		return true
	}
	if clear(0, false) {
		return left, right, 0
	}
	lane := d.rank[d.owner[event]]
	before, after := limit, limit
	if lane > left {
		before = sort.Search(limit, func(n int) bool { return clear(n, true) })
	}
	if lane < right {
		after = sort.Search(limit, func(n int) bool { return clear(n, false) })
	}
	if before < after {
		return left, lane, before
	}
	return lane, right, after
}

func crossingSpacing(a, b *flightDrawing, sameRoute bool, limit int) int {
	if (!sameRoute || clearFlightTips(&a.wire, &b.wire)) && obstaclesClear(a.marks, b.marks, true) {
		return 0
	}
	return widerCrossing(a.wire, b.wire, sameRoute, limit)
}

func widerCrossing(first, second d2target.Connection, sameRoute bool, limit int) int {
	moveFirst, moveSecond := flightTrial(&first), flightTrial(&second)
	var a, b [6]captionObstacle
	clear := func(extra int) bool {
		moveFirst(float64(extra))
		moveSecond(float64(extra))
		if sameRoute && !clearFlightTips(&first, &second) {
			return false
		}
		return obstaclesClear(flightObstacles(a[:0], &first), flightObstacles(b[:0], &second), true)
	}
	return sort.Search(limit, clear)
}

// A single event can force a large lane expansion solely to clear the
// caption. Compare the two measured positions before committing that space.
// Coupled deliveries choose their caption sides together in clearFlights.
func (d *diagram) canFlipFlight(pair flightPair) bool {
	it := pair.flight
	if it.edge.Attributes.LabelPosition != nil || it.captionBelow || it.betweenTurns || it.previous != nil || it.overtaking {
		return false
	}
	for _, p := range d.duringFlight {
		if p.flight == it && p.next != pair.next {
			return false
		}
	}
	for _, next := range d.timeline {
		if next.turnFrom == it || next.previous == it {
			return false
		}
	}
	return true
}

func (d *diagram) clearDuringFlight(ctx context.Context, pass int) (bool, error) {
	adjusted := false
	var last *laneConstraint
	for k, pair := range d.duringFlight {
		if k%128 == 0 && ctx.Err() != nil {
			return false, ctx.Err()
		}
		e := pair.flight.edge
		i, j := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
		if i > j {
			i, j = j, i
		}
		width := d.lanes[j].Center().X - d.lanes[i].Center().X
		limit := int(math.Ceil(2 * width))
		var extra int
		if pair.next.object != nil {
			var first d2target.Connection
			d.exportMessage(&first, e)
			left, right := i, j
			i, j, extra = d.eventSpacing(pair, first, left, right, limit)
			if extra > 0 && pass < d.reflowLimit && first.HasLabel() && d.canFlipFlight(pair) {
				it := pair.flight
				it.captionBelow = true
				d.positionMessageLabel(it)
				var alt d2target.Connection
				d.exportMessage(&alt, e)
				if a, b, needed := d.eventSpacing(pair, alt, left, right, limit); needed < extra {
					i, j, extra = a, b, needed
					extent := max(float64(e.LabelDimensions.Height), messageIconSize(e)) + label.PADDING + e.StrokeWidth()/2
					it.below = max(it.below, it.drop+extent)
					adjusted = true
				} else {
					it.captionBelow = false
					d.positionMessageLabel(it)
				}
			}
			if extra == limit || extra > 0 && pass == d.reflowLimit {
				return false, timelineError(pair.next.key, "sequence event overlaps a message in flight. Move the event farther from the wire or change the message height")
			}
		} else if _, end := pair.next.edge.SequenceEndpoints(); end.SequenceLifetimeEvent() == "delete" {
			var first, second d2target.Connection
			d.exportMessage(&first, e)
			d.exportMessage(&second, pair.next.edge)
			var a, b [7]captionObstacle
			cross := objectBounds(end)
			pad := end.StrokeWidth() / 2
			cross = bounds{cross.minX - pad, cross.minY - pad, cross.maxX + pad, cross.maxY + pad}
			incoming := arrowheadObstacles(messageObstacles(b[:0], &second, 0), &second, 0)
			incoming = append(incoming, captionObstacle{bounds: cross})
			for _, departure := range flightObstacles(a[:0], &first) {
				for _, arrival := range incoming {
					if departure.at(arrival.bounds).overlaps(arrival.at(departure.bounds)) {
						return false, timelineError(pair.next.key, "sequence deletion overlaps a message in flight. Leave more time after dispatch")
					}
				}
			}
			continue
		} else {
			from, _ := e.SequenceEndpoints()
			start, _ := pair.next.edge.SequenceEndpoints()
			// A wider run also frees new positions along the wire.
			// Once these lanes will already double in width, no other
			// crossing on the same route can change this pass's bound.
			canWiden := start == from && pass < d.reflowLimit
			if canWiden && last != nil && last.from == i && last.to == j && last.distance >= width+float64(limit/2) {
				continue
			}
			first, second := d.flight(pair.flight), d.flight(pair.next)
			extra = crossingSpacing(first, second, start == from, limit)
			if canWiden {
				extra = min(extra, limit/2)
			}
			if extra == limit && pass < d.reflowLimit && packTurn(pair.flight, pair.next, first.wire, second.wire) {
				pair.flight.drawing, pair.next.drawing = nil, nil
				adjusted = true
				continue
			}
			if extra == limit || extra > 0 && pass == d.reflowLimit {
				return false, timelineError(pair.next.key, crossingConflict)
			}
		}
		if extra > 0 {
			distance := d.lanes[j].Center().X - d.lanes[i].Center().X + float64(extra)
			if last != nil && last.from == i && last.to == j {
				last.distance = max(last.distance, distance)
			} else {
				d.laneGaps = append(d.laneGaps, laneConstraint{i, j, distance})
				last = &d.laneGaps[len(d.laneGaps)-1]
			}
			adjusted = true
		}
	}
	return adjusted, nil
}
