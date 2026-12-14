package sequencediagram

import (
	"math"
	"sort"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A local event or an opposite send may occur between dispatch and receipt.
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
	dst = messageObstacles(dst, c, 0)
	if c.Opacity <= 0 {
		return dst
	}
	a, b := c.Route[0], c.Route[1]
	head := c.DstArrow
	if a.Y > b.Y {
		a, b = b, a
		head = c.SrcArrow
	}
	if tip, ok := arrowheadBounds(a, b, head, c.StrokeWidth); ok {
		dst = append(dst, captionObstacle{bounds: tip})
	}
	return dst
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
	diamond := event.Shape.Value == d2target.ShapeDiamond && !event.HasIcon() &&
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
			// A diamond only occupies the center of each side of its box.
			// Test its four vertices before widening lanes.
			if diamond && o.slope != 0 {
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

func crossingSpacing(first, second d2target.Connection, limit int) int {
	moveFirst, moveSecond := flightTrial(&first), flightTrial(&second)
	var a, b [6]captionObstacle
	clear := func(extra int) bool {
		moveFirst(float64(extra))
		moveSecond(float64(extra))
		return obstaclesClear(flightObstacles(a[:0], &first), flightObstacles(b[:0], &second), true)
	}
	if clear(0) {
		return 0
	}
	return sort.Search(limit, clear)
}

func (d *diagram) clearDuringFlight(pass int) (bool, error) {
	adjusted := false
	for _, pair := range d.duringFlight {
		e := pair.flight.edge
		i, j := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
		if i > j {
			i, j = j, i
		}
		first := d2exporter.ToConnection(e, d.graph.Theme)
		limit := int(math.Ceil(2 * (d.lanes[j].Center().X - d.lanes[i].Center().X)))
		var extra int
		if pair.next.object != nil {
			i, j, extra = d.eventSpacing(pair, first, i, j, limit)
			if extra == limit || extra > 0 && pass == maxReflows {
				return false, timelineError(pair.next.key, "sequence event overlaps a message in flight. Move the event farther from the wire or change the message height")
			}
		} else {
			second := d2exporter.ToConnection(pair.next.edge, d.graph.Theme)
			extra = crossingSpacing(first, second, limit)
			if extra == limit && pass < maxReflows && packTurn(pair.flight, pair.next, first, second) {
				adjusted = true
				continue
			}
			if extra == limit || extra > 0 && pass == maxReflows {
				return false, timelineError(pair.next.key, "crossed messages overlap a caption or arrowhead. Leave more time between endpoints or move a caption")
			}
		}
		if extra > 0 {
			width := d.lanes[j].Center().X - d.lanes[i].Center().X
			d.laneGaps = append(d.laneGaps, laneConstraint{i, j, width + float64(extra)})
			adjusted = true
		}
	}
	return adjusted, nil
}
