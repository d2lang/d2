package sequencediagram

import (
	"fmt"
	"math"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/label"
)

const clearanceError = "sequence-clearance"

func timelineError(key *d2ast.Key, message string) error {
	if key != nil {
		return d2ast.Error{Code: clearanceError, Range: key.Range, Message: fmt.Sprintf("%s: %s", key.Range, message)}
	}
	return fmt.Errorf("%s", message)
}

// The arriving leg and a reply can be separated in source order by
// independent sends or another arrow arriving at the same instant.
type pendingArrival struct {
	part      *item
	remaining float64
	crowded   bool
}

// With a short explicit gap, the next caption can still reach above
// the preceding delivery. Keep that delivery until it is out of reach.
func replyClearance(e *d2graph.Edge) float64 {
	return max(float64(e.LabelDimensions.Height), messageIconSize(e)) + label.PADDING + e.StrokeWidth()
}

func advanceArrivals(arrivals []pendingArrival, prev, next *item, maxCaption float64) []pendingArrival {
	if prev.afterGap == nil || prev.frame != next.frame {
		return arrivals[:0]
	}
	gap := signedGap(prev.afterGap, 0)
	active := arrivals[:0]
	for _, a := range arrivals {
		// A send after delivery can already occupy the reply side.
		a.crowded = a.crowded || a.remaining <= 0
		a.remaining -= prev.drop + gap
		if a.remaining >= -maxCaption-(a.part.below-a.part.drop) {
			active = append(active, a)
		}
	}
	if e := prev.edge; e != nil && e.SrcArrow != e.DstArrow && gap <= maxCaption+prev.below-prev.drop && !e.IsLostSequenceMessage() {
		// Earlier arrivals can already occupy the space above this send.
		active = append(active, pendingArrival{prev, -gap, len(arrivals) != 0})
	}
	return active
}

// Follow a transmission to the exact activation. A shorter flight can
// cross more than one earlier part before it reaches the receiver.
func (d *diagram) connectFlights(it *item, arrivals []pendingArrival) {
	start, to := it.edge.SequenceEndpoints()
	closest := math.Inf(-1)
	for _, pending := range arrivals {
		from, turn := pending.part.edge.SequenceEndpoints()
		if pending.remaining >= 0 && pending.remaining < pending.part.drop && to.SequenceLifetimeEvent() == "delete" && d.owner[to] == d.owner[from] {
			d.duringFlight = append(d.duringFlight, flightPair{pending.part, it})
			continue
		}
		if pending.remaining > 0 && it.drop > 0 && start == turn && to == from {
			d.duringFlight = append(d.duringFlight, flightPair{pending.part, it})
			it.captionBelow = it.edge.Attributes.LabelPosition == nil
		}
		if pending.remaining > 0 && start == from && to == turn {
			it.previous = pending.part
			if it.drop < pending.remaining {
				d.hasOvertakes = true
				it.overtaking, pending.part.overtaking = true, true
				if it.drop > 0 && hasEndpointLabels(it.edge) {
					// The open side switches at the crossing. Dock the sender's
					// label below the wire and the earlier receipt's above it.
					it.edge.SequenceEndpointSide = "split"
				}
			} else if pending.part.overtaking {
				it.overtaking = true
			}
		}
		// A horizontal call only changes automatic reply placement.
		if pending.part.drop == 0 && it.edge.Attributes.LabelPosition != nil {
			continue
		}
		if pending.remaining > 0 || pending.remaining < closest {
			continue
		}
		// A reply on a different activation of the same lifeline can
		// cross the endpoint label. Share only the clearance, and only
		// when both outer caption positions are free. A tight chain of
		// turns still requires the exact activation.
		if start != turn {
			if d.owner[start] != d.owner[turn] || !hasEndpointLabels(pending.part.edge) ||
				pending.crowded || signedGap(it.afterGap, math.Inf(1)) < 2*replyClearance(it.edge) {
				continue
			}
		}
		if pending.remaining < 0 && -pending.remaining >= replyClearance(it.edge)+pending.part.below-pending.part.drop {
			continue
		}
		// Forwarding through the participant keeps its usual caption side.
		a, b, c := d.rank[d.owner[from]], d.rank[d.owner[turn]], d.rank[d.owner[to]]
		if b < min(a, c) || b > max(a, c) {
			it.turnFrom = pending.part
			closest = pending.remaining
		}
	}
	prev := it.turnFrom
	if prev == nil {
		return
	}
	it.captionBelow = it.edge.Attributes.LabelPosition == nil
	// A middle leg has no free outside edge. Keep its caption on
	// the wire and dock each endpoint away from the turn it shares.
	prev.betweenTurns = prev.turnFrom != nil
	if prev.betweenTurns {
		// The preceding send need not be adjacent: another activation
		// on the same participant can receive a message in the meantime.
		prev.turnFrom.tightReply = true
	}
	if hasEndpointLabels(prev.edge) {
		if prev.betweenTurns {
			prev.edge.SequenceEndpointSide = "split"
		} else {
			prev.edge.SequenceEndpointSide = "top"
		}
		prev.above = max(prev.above, prev.below-prev.drop)
	}
	if hasEndpointLabels(it.edge) {
		it.edge.SequenceEndpointSide = "bottom"
	}
}

// A flat lost message occupies the wire up to the cross, even when
// addressed to a more distant lane. Width, activation offsets and caption
// measurement determine whether another wire fits in the unused space.
func (d *diagram) checkLostRows(reserve *[]laneConstraint) error {
	for i, it := range d.timeline {
		if it.lostMinimum == 0 || it.drop != 0 {
			continue
		}
		first := i
		for first > 0 && d.timeline[first-1].y == it.y && d.timeline[first-1].frame == it.frame {
			first--
		}
		for j := first; j < len(d.timeline); j++ {
			other := d.timeline[j]
			if other.y != it.y || other.frame != it.frame {
				break
			}
			e := other.edge
			if j <= i && other.lostMinimum > 0 {
				continue // Check each lost pair only once.
			}
			if e == nil || other.drop != 0 || e.SrcArrow == e.DstArrow || e.Src.SequenceBoundary || e.Dst.SequenceBoundary {
				continue
			}
			if err := d.checkLostPair(it.edge, e, reserve); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *diagram) checkLostPair(lost, other *d2graph.Edge, reserve *[]laneConstraint) error {
	sender, target := lost.SequenceEndpoints()
	from, to := d.rank[d.owner[sender]], d.rank[d.owner[target]]
	a, b := other.SequenceEndpoints()
	start, end := d.rank[d.owner[a]], d.rank[d.owner[b]]
	if max(min(from, to), min(start, end)) >= min(max(from, to), max(start, end)) {
		return nil // The projected intervals were already disjoint.
	}
	// edgeBounds includes the wire, icons and endpoint captions. The
	// horizontal cross is inset from the tip, inside that same interval.
	x, y := edgeBounds(lost), edgeBounds(other)
	left, right := min(x.maxX, y.maxX), max(x.minX, y.minX)
	if left >= right {
		const message = "sequence timeline items overlap on a shared row; shorten the lost message or give them separate rows"
		return timelineError(lost.WidthAttr.MapKey, message)
	}
	if reserve != nil {
		// Preserve only the occupied run and a small clearance during
		// width fitting. A trial must not compress two wires into one.
		near := a
		if !other.IsLostSequenceMessage() && (from < start && end < start || from > start && end > start) {
			near = b
		}
		limit := d.rank[d.owner[near]]
		lo, hi := min(from, limit), max(from, limit)
		margin := sharedClearance(lost)
		if other.IsLostSequenceMessage() {
			margin += sharedClearance(other)
		}
		if near.IsSequenceDiagramSpan() {
			// A wire can start on the far side of its activation.
			margin += near.Width
		}
		// Many pairs can constrain the same gap. Retain just the
		// strongest constraint for each adjacent pair of lanes.
		if *reserve == nil {
			*reserve = make([]laneConstraint, len(d.lanes)-1)
			for i := range *reserve {
				(*reserve)[i] = laneConstraint{from: i, to: i + 1}
			}
		}
		// Keep lanes under the occupied runs in place. Moving even an
		// intermediate lane may deflect its cross toward the other wire.
		for i := lo; i < hi; i++ {
			x0, x1 := d.lanes[i].Center().X, d.lanes[i+1].Center().X
			free := min(x1, right) - max(x0, left)
			constraint := &(*reserve)[i]
			constraint.distance = max(constraint.distance, x1-x0-max(0, free-margin))
		}
	}
	return nil
}

// An intervening lane may have pushed the marker back toward its sender.
// It can return to the requested position when the lanes move.
func sharedClearance(e *d2graph.Edge) float64 {
	width := math.Abs(e.Route[0].X - e.Route[1].X)
	// The exclusion around a lifeline includes half a stroke and rounds outwards.
	return lostMessageGap(e) + 2 + max(0, gap(e.WidthAttr, 0)-width)
}
