// Package sequencetiming checks authored row constraints before and after text measurement.
package sequencetiming

import (
	"context"
	"fmt"
	"strconv"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
)

// VariableLoop reports whether measured text or icons can enlarge a self-call.
func VariableLoop(e *d2graph.Edge) bool {
	pos := e.Attributes.LabelPosition
	return pos != nil && !d2ast.LabelPositionsMapping[pos.Value].IsOutside() ||
		e.SrcArrowhead != nil && e.SrcArrowhead.Label.Value != "" ||
		e.DstArrowhead != nil && e.DstArrowhead.Label.Value != ""
}

// Check reports conflicting row assignments. A nil measure defers only
// the checks that depend on the height of a variable self-call.
func Check(ctx context.Context, timeline []d2graph.SequenceItem, lanes map[*d2graph.Object]int, measure func(*d2graph.Edge) float64, report func(*d2ast.Key, string)) error {
	var row []interval
	var after *d2graph.Scalar
	for i, it := range timeline {
		// Many concurrent deliveries can keep the entire prefix active.
		if i%64 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		// A shared page advances the timeline only after its last lane.
		if it.Gap != nil || it.Object == nil || !it.Object.SequenceNoteContinuation {
			after = it.Gap
		}
		// Empty frames reserve a row of their own on both sides of the border.
		if o := it.Object; o != nil && (o.IsSequenceDiagramGroup() || o.IsSequenceDiagramBranch()) {
			row = row[:0]
			continue
		}

		// A message may meet another message at a participant. Only shared
		// wire segments collide. An event occupies the participant itself.
		var current interval
		var height int
		var selfCall bool
		if e := it.Edge; e != nil {
			from, to := e.SequenceEndpoints()
			left, right := 2*lanes[from.SequenceDiagramActor()], 2*lanes[to.SequenceDiagramActor()]
			selfCall = left == right && !e.IsSequenceSeparator()
			if selfCall {
				right++ // A self-call projects to the right of its participant.
			} else if h := e.HeightAttr; h != nil && e.SrcArrow != e.DstArrow {
				n, _ := strconv.Atoi(h.Value)
				height = max(n, 0)
				current.remaining = float64(height)
			}
			current.left, current.right = min(left, right), max(left, right)
			if !selfCall && e.SrcArrow != e.DstArrow && !from.SequenceBoundary && !to.SequenceBoundary {
				current.departure = from
				current.flat, current.lost = height == 0, e.IsLostSequenceMessage()
				current.sender = left
				if !current.lost {
					current.arrival = to
				}
			}
			// A header or deletion cross occupies the participant itself.
			// A self-delete's cross lands only on the lower return leg.
			if to.SequenceBoundary && !selfCall {
				current.retirement = to.SequenceLifetimeEvent() == "delete"
				if right == current.left {
					current.left--
				} else {
					current.right++
				}
			}
		} else if it.Object.IsSequenceDiagramCheckpoint() {
			current.left, current.right = -1, 2*len(lanes)+1
		} else {
			lane := 2 * lanes[it.Object.SequenceDiagramActor()]
			current.left, current.right = lane, lane
			current.event = it.Object.IsSequenceDiagramEvent()
		}
		// A new part may leave at a receipt only while another part is
		// still in flight. That part can be older or newer than the receipt.
		for j := len(row) - 1; j >= 0; j-- {
			other := row[j]
			if current.follows(other) && (other.remaining > 0 || current.inFlight(row)) {
				continue
			}
			if !current.collides(other) {
				continue
			}
			if other.remaining > 0 {
				report(it.Key, "sequence item overlaps a message in flight. Use separate lanes or wait for its arrival")
			} else {
				report(it.Key, "sequence timeline items overlap on a shared row; give them separate rows or use disjoint participants")
			}
			break
		}
		// When a label can lengthen the self-call, the compiler cannot
		// tell which deliveries will still be pending at its return.
		// Layout replays this same check with the measured drop.
		if selfCall && len(row) > 0 {
			switch {
			case measure != nil:
				row = advance(row, measure(it.Edge))
			case VariableLoop(it.Edge):
				row = row[:0]
			default:
				row = advance(row, d2graph.MinSequenceSelfDrop)
			}
		}
		row = append(row, current)
		if i+1 < len(timeline) && timeline[i+1].Object != nil && timeline[i+1].Object.SequenceNoteContinuation {
			continue
		}
		if after == nil {
			row = row[:0] // Automatic spacing waits for every arrival.
			continue
		}
		nextInFrame := i+1 < len(timeline) && timeline[i+1].Frame == it.Frame
		gap, _ := strconv.Atoi(after.Value)
		if gap < 0 {
			switch {
			case current.remaining == 0:
				report(after.MapKey, "negative vertical-gap requires a one-way sequence message between different actors with positive height")
			case gap < -height:
				report(after.MapKey, fmt.Sprintf("vertical-gap cannot start the next item before dispatch. Use at least %d for this height", -height))
			case !nextInFrame:
				report(after.MapKey, "negative vertical-gap needs a following item in the same sequence frame or branch")
			}
		}
		if !nextInFrame || gap < -height {
			row = row[:0]
			continue
		}
		if gap < 0 {
			row = advance(row, float64(height+gap))
		} else {
			row = advance(row, float64(height)+float64(gap))
		}
	}
	return ctx.Err()
}

// A row includes wires that are still in flight from an earlier dispatch.
// remaining is zero for horizontal messages, events and completed arrivals.
type interval struct {
	left, right        int
	remaining          float64
	event, retirement  bool
	departure, arrival *d2graph.Object
	started            bool
	flat, lost         bool
	sender             int
}

func advance(row []interval, elapsed float64) []interval {
	if elapsed == 0 {
		return row
	}
	active := row[:0]
	for _, wire := range row {
		if wire.remaining >= elapsed {
			wire.remaining -= elapsed
			wire.started = true
			active = append(active, wire)
		}
	}
	return active
}

// Sends and receipts must each be distinct. A later send can arrive
// first, including a horizontal message between the same activations.
func (cur interval) follows(other interval) bool {
	return other.started && cur.remaining != other.remaining && cur.arrival != nil &&
		cur.arrival == other.arrival && cur.departure == other.departure
}

func (cur interval) inFlight(row []interval) bool {
	for _, other := range row {
		if other.remaining > 0 && cur.follows(other) {
			return true
		}
	}
	return false
}

func (cur interval) collides(other interval) bool {
	// Once dispatched, a message can outlive its sender. Only the
	// cross may project onto the departed wire, never the retirement
	// arrow itself. Layout checks the measured clearance at the cross.
	if cur.retirement && other.started && other.arrival != nil &&
		(cur.left+1 == other.sender && other.sender == other.right ||
			cur.right-1 == other.sender && other.sender == other.left) {
		return false
	}
	// A staggered pair can cross only between the same live endpoints.
	// A local event during transit must also clear the measured wire.
	if other.started && other.remaining > 0 && other.arrival != nil {
		if cur.event || cur.remaining > 0 && cur.remaining != other.remaining && cur.departure == other.arrival && cur.arrival == other.departure {
			return false
		}
	}
	// A flat or descending reply may leave the exact endpoint that
	// received a diagonal, but only once it has arrived.
	if other.started && other.remaining == 0 && cur.departure != nil && cur.departure == other.arrival {
		return false
	}
	left, right := max(cur.left, other.left), min(cur.right, other.right)
	if left > right || left == right && cur.left != cur.right && other.left != other.right {
		return false
	}
	// A lost message occupies only the run up to the cross. If its origin
	// is clear of the other wire, layout checks the actual measured gap.
	if cur.flat && other.flat && cur.sender != other.sender {
		if cur.lost && other.lost ||
			cur.lost && (cur.sender < other.left || cur.sender > other.right) ||
			other.lost && (other.sender < cur.left || other.sender > cur.right) {
			return false
		}
	}
	return true
}
