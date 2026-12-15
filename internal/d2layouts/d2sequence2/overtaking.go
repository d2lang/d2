package sequencediagram

import (
	"context"
	"math"
	"math/bits"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

const crossingConflict = "crossed messages overlap a caption or arrowhead. Leave more time between endpoints or move a caption"

// Each flight in a crossing has a single arrowhead at receipt.
func receiptHeight(e *d2graph.Edge) float64 {
	src, dst := e.Arrowheads()
	if e.SrcArrow {
		dst = src
	}
	_, height := dst.Dimensions(e.StrokeWidth())
	return height
}

// A late part can turn an ordered pipeline into a crossing. Mark the
// earlier parts before choosing which captions can move, keeping ordinary
// pipelines on their neighbor-only fast path.
func (d *diagram) collectFlightPeers(ctx context.Context, arrivals []pendingArrival, maxCaption float64) error {
	for i := len(d.timeline) - 1; i >= 0; i-- {
		it := d.timeline[i]
		if it.overtaking && it.previous != nil {
			it.previous.overtaking = true
			it.previous = nil
		}
	}
	// One caption can move below its wire while the next sits above.
	// Keep recently completed deliveries within reach of both captions,
	// even when another message is still on its way.
	for i := 1; i < len(d.timeline); i++ {
		if i%32 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		it := d.timeline[i]
		arrivals = advanceArrivals(arrivals, d.timeline[i-1], it, 2*maxCaption)
		if it.edge == nil || it.edge.SrcArrow == it.edge.DstArrow || it.edge.IsLostSequenceMessage() {
			continue
		}
		from, to := it.edge.SequenceEndpoints()
		for _, a := range arrivals {
			prev := a.part
			if !it.overtaking && !prev.overtaking {
				continue
			}
			if start, end := prev.edge.SequenceEndpoints(); from != start || to != end {
				continue
			}
			// Even an infinitely wide lane cannot beat clearFlightTips at
			// slope zero. Check before storing the pairs and trying wider
			// lanes. The explicit gaps fix both times on this route.
			gap := (prev.edge.StrokeWidth() + it.edge.StrokeWidth()) / 2
			if prev.drop-a.remaining <= gap || math.Abs(it.drop-a.remaining) <= gap+(receiptHeight(prev.edge)+receiptHeight(it.edge))/2 {
				return timelineError(it.key, crossingConflict)
			}
			d.duringFlight = append(d.duringFlight, flightPair{prev, it})
			if it.overtaking {
				it.flightPeers = append(it.flightPeers, prev)
			}
			if prev.overtaking {
				prev.flightPeers = append(prev.flightPeers, it)
			}
		}
		// A retry can double the lane width. Allow one more retry
		// per doubling of the number of competing captions at this
		// dispatch. A long run of short, separate messages stays cheap.
		d.reflowLimit = max(d.reflowLimit, 1+bits.Len(uint(len(it.flightPeers))))
	}
	return nil
}

// Try the center, then the available space near dispatch and receipt.
// Keep the label and any icon together, and respect an explicit anchor.
func (d *diagram) positionOvertakes(ctx context.Context) (bool, error) {
	if !d.hasOvertakes {
		return false, nil
	}
	var marks []captionObstacle
	adjusted := false
	for i, it := range d.timeline {
		if i%32 == 0 && ctx.Err() != nil {
			return false, ctx.Err()
		}
		e := it.edge
		others := it.flightPeers
		if !it.overtaking || it.betweenTurns || it.turnFrom != nil || e.Label.Value == "" && e.SequenceNumber == 0 {
			continue
		}
		marks = marks[:0]
		for _, other := range others {
			marks = append(marks, d.flight(other).marks...)
		}
		c := d.flight(it).wire
		if !placeOvertakeCaption(it, &c, marks) {
			continue
		}
		if e.Attributes.LabelPosition == nil {
			pos, fraction := c.LabelPosition, c.LabelPercentage
			e.LabelPosition, e.LabelPercentage = &pos, &fraction
		}
		it.drawing = nil
		e.SequenceLabelOffsetY = c.SequenceLabelOffsetY
		// The new caption can extend past either end of the message.
		var parts [2]captionObstacle
		for _, part := range messageCaptionObstacles(parts[:0], &c, 0) {
			if it.y-part.minY > it.above || part.maxY-it.y > it.below {
				it.above = max(it.above, math.Ceil(it.y-part.minY))
				it.below = max(it.below, math.Ceil(part.maxY-it.y))
				adjusted = true
			}
		}
	}
	if adjusted {
		d.reserveRunTop()
	}
	return adjusted, nil
}

func placeOvertakeCaption(it *item, c *d2target.Connection, marks []captionObstacle) bool {
	var a [2]captionObstacle
	clear := func() bool {
		for _, part := range messageCaptionObstacles(a[:0], c, 0) {
			for _, m := range marks {
				if part.minX >= m.maxX || m.minX >= part.maxX {
					continue
				}
				if b := m.at(part.bounds); part.minY <= b.maxY && b.minY <= part.maxY {
					return false
				}
			}
		}
		return true
	}
	if clear() {
		return false
	}
	if it.edge.Attributes.LabelPosition != nil {
		// Keep the authored side and horizontal position. Only move an
		// outside caption far enough to clear the other diagonal.
		pos := it.labelPosition()
		if !pos.IsOutside() {
			return false
		}
		for _, part := range messageCaptionObstacles(a[:0], c, 0) {
			for _, m := range marks {
				b := m.at(part.bounds)
				if !part.overlaps(b) {
					continue
				}
				if bottomMessageLabel(pos) {
					c.SequenceLabelOffsetY = max(c.SequenceLabelOffsetY, math.Ceil(b.maxY+label.PADDING-part.minY))
				} else {
					c.SequenceLabelOffsetY = min(c.SequenceLabelOffsetY, math.Floor(b.minY-label.PADDING-part.maxY))
				}
			}
		}
		// If the label would float too far from its own wire, let
		// the next pass widen the lanes and try a gentler slope.
		return math.Abs(c.SequenceLabelOffsetY) <= float64(c.LabelHeight) && clear()
	}
	u, v := c.Route[0].X, c.Route[1].X
	width := math.Abs(v - u)
	free := max(0, width-messageLabelRun(it.edge, u > v, 0, 0)) / 2
	icon := 0.
	if size := messageIconSize(it.edge); size > 0 {
		icon = (size + d2target.CONNECTION_ICON_LABEL_GAP) / 2
	}
	if (v < u) != it.reversed() {
		free = -free
	}
	// Match the exporter's fraction precision before rounding the mask.
	fraction := func(offset float64) float64 { return float64(float32(0.5 + (offset+icon)/(v-u))) }
	for _, below := range []bool{false, true} {
		pos := label.UnlockedTop
		if below != (u > v) {
			pos = label.UnlockedBottom
		}
		c.LabelPosition = pos.String()
		for _, offset := range []float64{0, -free, free, -free / 2, free / 2} {
			c.LabelPercentage = fraction(offset)
			if clear() {
				return true
			}
		}
	}
	// An inner message may have wires on both sides. An inline mask
	// is safe only when it clears every other line and arrowhead.
	if icon == 0 && free != 0 {
		c.LabelPosition = label.UnlockedMiddle.String()
		for _, offset := range []float64{-free, free} {
			c.LabelPercentage = fraction(offset)
			// Unlocked middle captions normally sit at mid-height on
			// a turn. Center the mask on this wire at the chosen column.
			c.SequenceLabelOffsetY = 0
			y := c.Route[0].Y + c.LabelPercentage*(c.Route[1].Y-c.Route[0].Y)
			center := y - c.GetLabelTopLeft().Y - float64(c.LabelHeight)/2
			pad := min(float64(label.PADDING), float64(c.LabelHeight)/4)
			for _, dy := range []float64{0, pad, -pad} {
				c.SequenceLabelOffsetY = center + dy
				if clear() {
					return true
				}
			}
		}
	}
	return false
}
