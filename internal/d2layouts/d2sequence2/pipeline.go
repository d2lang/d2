package sequencediagram

import (
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

// Check neighboring parts of an upload or a sequence of immediate
// replies. Only move the lanes, never the times of the endpoints.
func (d *diagram) clearFlights(ctx context.Context, pass int) (bool, error) {
	moved, err := d.positionOvertakes(ctx)
	if err != nil {
		return false, err
	}
	adjusted, err := d.clearDuringFlight(ctx, pass)
	if err != nil {
		return false, err
	}
	for index, it := range d.timeline {
		e := it.edge
		prev := it.previous
		turn := it.turnFrom != nil
		if turn {
			prev = it.turnFrom
		}
		if prev == nil {
			continue
		}
		var upper, lower d2target.Connection
		d.exportMessage(&upper, prev.edge)
		d.exportMessage(&lower, e)
		if turn {
			at, dst := e.SequenceEndpoints()
			e.SequenceReplyInset = replyInset(&upper, &lower, at.StrokeWidth(), dst.StrokeWidth())
		}
		if separated(&upper, &lower, turn) {
			continue
		}
		if pass == d.reflowLimit {
			if turn {
				return false, timelineError(it.key, "immediate replies overlap. Increase the message height or leave more time between replies")
			}
			return false, timelineError(it.key, "pipelined messages overlap. Leave more time between sends or shorten the captions")
		}
		// A final automatic caption can also go below the wire. In a
		// longer run let the preceding pairs set the lane width first.
		if !turn && (prev.previous == nil || pass > 0) && !it.captionBelow && e.Attributes.LabelPosition == nil && it.afterGap == nil && lower.HasLabel() {
			it.captionBelow = true
			d.positionMessageLabel(it)
			d.exportMessage(&lower, e)
			if separated(&upper, &lower, turn) {
				it.below = max(it.below, it.drop+it.above)
				adjusted = true
				continue
			}
			it.captionBelow = false
			d.positionMessageLabel(it)
			d.exportMessage(&lower, e)
		}
		// A wider run reduces the slope across the text. The lane solver
		// shares this constraint across all parts of the pipeline.
		i, j := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
		if i > j {
			i, j = j, i
		}
		// A reply can turn back past the original sender or stop
		// short of it. Widen the shared interval so both legs gain
		// the distance used in the clearance calculation.
		if turn {
			from, tip := prev.edge.SequenceEndpoints()
			a, b := d.rank[d.owner[from]], d.rank[d.owner[tip]]
			i, j = max(i, min(a, b)), min(j, max(a, b))
		}
		width := d.lanes[j].Center().X - d.lanes[i].Center().X
		extra, fits := pipelineClearance(upper, lower, turn)
		if turn && !fits && packTurn(prev, it, upper, lower) {
			// A pinned reply can run back across several legs of the
			// same forwarding chain. Keep their automatic captions the
			// same distance above the outgoing wire.
			if index > 0 && prev == d.timeline[index-1] && prev.key != nil && prev.edge.SequenceLabelOffsetY < 0 && prev.edge.Attributes.LabelPosition == nil {
				for j := index - 2; j >= 0 && d.timeline[j].key == prev.key; j-- {
					part := d.timeline[j]
					if part.edge == nil || part.turnFrom != nil || part.edge.Attributes.LabelPosition != nil {
						break
					}
					part.edge.SequenceLabelOffsetY = min(part.edge.SequenceLabelOffsetY, prev.edge.SequenceLabelOffsetY)
					part.above = max(part.above, prev.above)
				}
			}
			adjusted = true
			continue
		}
		d.laneGaps = append(d.laneGaps, laneConstraint{i, j, width + float64(extra)})
		adjusted = true
	}
	if adjusted || moved {
		// A packed reply can lift an earlier send above the first
		// message in a run. Keep the actor headers clear as well.
		d.reserveRunTop()
	}
	return adjusted || moved, nil
}

// Test wider lanes on copies so the search cannot move any actual
// endpoint. Pixel rounding is checked again after the lanes settle.
func pipelineClearance(upper, lower d2target.Connection, turn bool) (int, bool) {
	moveFirst, moveSecond := flightTrial(&upper), flightTrial(&lower)
	a, b := upper.Route[0], upper.Route[1]
	limit := int(math.Ceil(2 * math.Abs(b.X-a.X)))
	extra := sort.Search(limit, func(n int) bool {
		moveFirst(float64(n))
		moveSecond(float64(n))
		return separated(&upper, &lower, turn)
	})
	return extra, extra < limit
}

// An explicit caption can point into a turn narrower than its text.
// Use the open side of the pair before tripling the lane width.
// The authored endpoints and times stay fixed.
func packTurn(prev, it *item, upper, lower d2target.Connection) bool {
	if prev.turnFrom != nil || it.betweenTurns || !upper.HasLabel() || !lower.HasLabel() {
		return false
	}
	first, second := prev.labelPosition(), it.labelPosition()
	// A pinned inline label can miss clearance by just one rounded
	// pixel. Keep the wire inside its mask and the horizontal anchor
	// unchanged. Stop as soon as both arrows have room.
	if first.IsOnEdge() || second.IsOnEdge() {
		for offset := 1.0; offset <= label.PADDING; offset++ {
			if first.IsOnEdge() && offset < float64(upper.LabelHeight)/2 {
				upper.SequenceLabelOffsetY = -offset
			}
			if second.IsOnEdge() && offset < float64(lower.LabelHeight)/2 {
				lower.SequenceLabelOffsetY = offset
			}
			if separated(&upper, &lower, true) {
				prev.above += prev.edge.SequenceLabelOffsetY - upper.SequenceLabelOffsetY
				it.below += lower.SequenceLabelOffsetY - it.edge.SequenceLabelOffsetY
				prev.edge.SequenceLabelOffsetY, it.edge.SequenceLabelOffsetY = upper.SequenceLabelOffsetY, lower.SequenceLabelOffsetY
				return true
			}
		}
		return false
	}
	if !first.IsOutside() || !second.IsOutside() || bottomMessageLabel(first) != bottomMessageLabel(second) {
		return false
	}
	extent := func(c *d2target.Connection) (float64, float64) {
		p := c.GetLabelTopLeft()
		_, y, _, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		if icon := c.GetIconPosition(); icon != nil {
			return min(y, icon.Y), max(y+h, icon.Y+float64(c.IconSize()))
		}
		return y, y + h
	}
	a, b := extent(&upper)
	c, d := extent(&lower)
	if bottomMessageLabel(first) {
		upper.SequenceLabelOffsetY += math.Ceil(max(0, it.y+it.drop+lower.StrokeWidth/2+label.PADDING-a))
		_, b = extent(&upper)
		lower.SequenceLabelOffsetY += math.Ceil(max(0, b+label.PADDING-c))
	} else {
		lower.SequenceLabelOffsetY -= math.Ceil(max(0, d+label.PADDING+upper.StrokeWidth/2-prev.y))
		c, _ = extent(&lower)
		upper.SequenceLabelOffsetY -= math.Ceil(max(0, b+label.PADDING-c))
	}
	if !separated(&upper, &lower, true) {
		return false
	}
	prev.edge.SequenceLabelOffsetY, it.edge.SequenceLabelOffsetY = upper.SequenceLabelOffsetY, lower.SequenceLabelOffsetY
	a, _ = extent(&upper)
	_, d = extent(&lower)
	prev.above = max(prev.above, prev.y-a)
	it.below = max(it.below, d-it.y)
	return true
}

// Same-direction messages must separate at dispatch and leave room for
// both arrowheads at receipt, in either delivery order.
func clearFlightTips(upper, lower *d2target.Connection) bool {
	a, b := upper.Route[0], upper.Route[1]
	c, d := lower.Route[0], lower.Route[1]
	if a.Y > b.Y {
		a, b = b, a
	}
	if c.Y > d.Y {
		c, d = d, c
	}
	gap := (upper.StrokeWidth + lower.StrokeWidth) / 2
	tipHeight := func(wire *d2target.Connection) float64 {
		tip := wire.DstArrow
		if wire.Route[0].Y > wire.Route[1].Y || wire.Route[0].Y == wire.Route[1].Y && wire.SrcArrow != d2target.NoArrowhead {
			tip = wire.SrcArrow
		}
		_, h := tip.Dimensions(wire.StrokeWidth)
		return h
	}
	// The vertical section of a stroke grows with the slope. Both
	// heads need clearance, including a heavier first message.
	scale := math.Hypot(1, max(math.Abs((b.Y-a.Y)/(b.X-a.X)), math.Abs((d.Y-c.Y)/(d.X-c.X))))
	return c.Y-a.Y > gap*scale && math.Abs(d.Y-b.Y) > ((tipHeight(upper)+tipHeight(lower))/2+gap)*scale
}

func separated(upper, lower *d2target.Connection, turn bool) bool {
	if !turn && !clearFlightTips(upper, lower) {
		return false
	}
	var first, second [5]captionObstacle
	return obstaclesClear(messageObstacles(first[:0], upper, 0), messageObstacles(second[:0], lower, 0), turn)
}

// For a turn or crossing, either label may lie above the other wire.
func obstaclesClear(top, bottom []captionObstacle, turn bool) bool {
	for i, x := range top {
		for j, y := range bottom {
			if i == 0 && j == 0 || x.minX >= y.maxX || y.minX >= x.maxX {
				continue
			}
			a, b := x.at(y.bounds), y.at(x.bounds)
			if a.maxY >= b.minY && !(turn && a.minY > b.maxY) {
				return false
			}
		}
	}
	return true
}

// On an immediate turn the reply may start inside the arriving marker.
// Keep the shared route point for time, labels and activation bounds.
// Project the marker onto the reply to trim just its painted shaft.
func replyInset(call, reply *d2target.Connection, border, endBorder float64) float64 {
	if len(call.Route) != 2 || len(reply.Route) != 2 {
		return 0
	}
	a, b, head := call.Route[0], call.Route[1], call.DstArrow
	if call.SrcArrow != d2target.NoArrowhead {
		a, b, head = b, a, call.SrcArrow
	}
	c, d, tail, tip := reply.Route[0], reply.Route[1], reply.SrcArrow, reply.DstArrow
	if tail != d2target.NoArrowhead {
		c, d, tail, tip = d, c, tip, tail
	}
	if *b != *c || head == d2target.NoArrowhead || tail != d2target.NoArrowhead || tip == d2target.NoArrowhead {
		return 0
	}
	ux, uy := a.X-b.X, a.Y-b.Y
	vx, vy := d.X-c.X, d.Y-c.Y
	dot, cross := ux*vx+uy*vy, math.Abs(ux*vy-uy*vx)
	if cross == 0 {
		return 0
	}
	w, h := head.InkDimensions(call.StrokeWidth)
	norm := math.Hypot(dot, cross)
	cos, sin := dot/norm, cross/norm
	// Measure between the stroke centerlines. Outlined heads inset
	// their vertices by half a stroke and have round caps and joins.
	pen := 0.
	if head == d2target.UnfilledTriangleArrowhead || head == d2target.LineArrowhead {
		pen = call.StrokeWidth / 2
	}
	run, half := w-2*pen, h/2-pen
	offset, radius := border/2+pen, reply.StrokeWidth/2+pen

	// Project the near flank onto the reply. Usually the shaft
	// runs under the far wing and must start beyond that wing.
	along, rise := run*cos+half*sin, run*sin-half*cos
	inset := offset*cos + max(0, along) + radius
	if offset*sin+rise > radius {
		// The wing clears the shaft, but the round cap can still
		// overlap the sloping side near the tip. At distance s down
		// the reply, that side is (offset*half+s*rise)/hypot(run,half)
		// away. Only move the cap if it touches the side.
		if rise <= 0 || pen == 0 && head != d2target.TriangleArrowhead && head != d2target.ArrowArrowhead {
			return 0
		}
		clear := (radius*math.Hypot(run, half) - offset*half) / rise
		start := (border + reply.StrokeWidth) / 2
		if clear <= start {
			return 0
		}
		// If the cap projects past the tip of the flank, the
		// nearest ink is the tip itself, not the extended line.
		if start*along <= offset*run && math.Hypot(max(0, start-offset*cos), offset*sin) > radius {
			return 0
		}
		inset = min(inset, clear)
	}
	// Leave two pixels beyond the round cap. Never trim through
	// the opposite arrow of a short reply.
	inset += 2
	width, _ := tip.InkDimensions(reply.StrokeWidth)
	return max(0, min(inset, math.Hypot(vx, vy)-width-endBorder/2))
}
