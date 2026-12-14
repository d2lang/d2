package d2compiler

import (
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
)

func (c *compiler) validateSequenceTimeline(diagram *d2graph.Object, edges []*d2graph.Edge) {
	d2graph.ResolveSequenceLifetimes(edges)
	var events, spans, frames []*d2graph.Object
	lanes := make(map[*d2graph.Object]int)
	var visit func(*d2graph.Object)
	visit = func(parent *d2graph.Object) {
		for _, o := range parent.SequenceChildren() {
			if parent == diagram && o.IsConstantNear() {
				continue
			}
			switch {
			case o.IsSequenceDiagramGroup(), o.IsSequenceDiagramBranch():
				frames = append(frames, o)
			case o.IsSequenceDiagramActor(), o.IsSequenceDiagramActorGroup() && len(o.ChildrenArray) == 0:
				lanes[o] = len(lanes)
			case o.IsSequenceDiagramSpan():
				spans = append(spans, o)
			case o.IsSequenceDiagramNote(), o.IsSequenceDiagramEvent(), o.IsSequenceDiagramActorRepeat(), o.IsSequenceDiagramCheckpoint():
				events = append(events, o)
			}
			visit(o)
		}
	}
	visit(diagram)
	lifetimes := sequenceLifetimes(spans)
	last := make(map[*d2graph.Object]int)
	var row []sequenceInterval
	var after *d2graph.Scalar
	timeline := d2graph.SequenceTimeline(edges, events, spans, frames)
	if c.warn != nil && (len(events) > 0 || (len(spans) > 0 && len(frames) > 0)) {
		c.warnReusedSequenceIDs(timeline, events)
	}
	c.resolveSharedNotes(timeline, lanes)
	assignBranchNumbers(timeline, frames)
	for i, it := range timeline {
		for f := it.Frame; f != nil && f != diagram; f = f.Parent {
			if end, ok := last[f]; ok && i > end+1 {
				kind := "edge-group"
				if f.IsSequenceDiagramBranch() {
					kind = "branch"
				}
				c.errorf(frameReopening(f, it.Key), "events in sequence diagram %s %s must be consecutive", kind, f.AbsID())
				break
			}
			last[f] = i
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
		var current sequenceInterval
		var descends bool
		if it.Edge != nil {
			src, dst := it.Edge.Src.SequenceDiagramActor(), it.Edge.Dst.SequenceDiagramActor()
			left, right := 2*lanes[src], 2*lanes[dst]
			self := left == right
			if self && !it.Edge.IsSequenceSeparator() {
				right++ // A self-call projects to the right of its participant.
				descends = true
			} else if h := it.Edge.HeightAttr; h != nil && it.Edge.SrcArrow != it.Edge.DstArrow {
				n, _ := strconv.Atoi(h.Value)
				if n < 0 {
					if c.isImplicitScalar(h) {
						it.Edge.HeightAttr = nil
					} else {
						c.errorf(h.MapKey, "sequence message height must be a non-negative integer: %#v", h.Value)
					}
				}
				descends = n > 0
				current.remaining = max(n, 0)
			}
			current.left, current.right = min(left, right), max(left, right)
			if it.Edge.SrcArrow != it.Edge.DstArrow && !self && !it.Edge.Src.SequenceBoundary && !it.Edge.Dst.SequenceBoundary {
				from, to := it.Edge.SequenceEndpoints()
				current.departure = from
				current.flat, current.lost = !descends, it.Edge.IsLostSequenceMessage()
				current.sender = 2 * lanes[from.SequenceDiagramActor()]
				if descends && !current.lost {
					current.arrival = to
				}
			}
			if len(lifetimes) != 0 {
				sender, receiver, target := src, dst, it.Edge.Dst
				if it.Edge.SrcArrow {
					sender, receiver, target = dst, src, it.Edge.Src
				}
				if sender != receiver {
					c.checkSequenceLifetime(lifetimes[sender], sender, "", it)
				}
				event := target.SequenceLifetimeEvent()
				c.checkSequenceLifetime(lifetimes[receiver], receiver, event, it)
				// A header or deletion cross occupies the participant itself.
				// A self-delete's cross lands on the lower return leg, so
				// another message can still meet its outgoing leg here.
				if event != "" && !self {
					if 2*lanes[receiver] == current.left {
						current.left--
					} else {
						current.right++
					}
				}
			}
		} else if it.Object.IsSequenceDiagramCheckpoint() {
			current.left, current.right = -1, 2*len(lanes)+1
		} else {
			actor := it.Object.SequenceDiagramActor()
			if len(lifetimes) != 0 {
				c.checkSequenceLifetime(lifetimes[actor], actor, "", it)
			}
			lane := 2 * lanes[actor]
			current.left, current.right = lane, lane
		}
		// Check the newest send first. Part C may leave when A arrives
		// if B is still travelling. With no pending part, a zero gap
		// keeps the usual rule that a reply must start at the recipient.
		pipeline := false
		for j := len(row) - 1; j >= 0; j-- {
			other := row[j]
			if (other.remaining > 0 || pipeline) && current.follows(other) {
				pipeline = true
				continue
			}
			if !current.collides(other) {
				continue
			}
			if other.remaining > 0 {
				c.errorf(it.Key, "sequence item overlaps a message in flight. Use separate lanes or wait for its arrival")
			} else {
				c.errorf(it.Key, "sequence timeline items overlap on a shared row; give them separate rows or use disjoint participants")
			}
			break
		}
		// Earlier deliveries keep travelling during a self-call. Charge
		// only the distance guaranteed before text measurement, leaving
		// any arrival at the return instant subject to the usual turn rule.
		if descends && current.remaining == 0 {
			row = advanceSequenceRow(row, d2graph.MinSequenceSelfDrop, 0)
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
				c.errorf(after.MapKey, "negative vertical-gap requires a one-way sequence message between different actors with positive height")
			case gap < -current.remaining:
				c.errorf(after.MapKey, "vertical-gap cannot start the next item before dispatch. Use at least %d for this height", -current.remaining)
			case !nextInFrame:
				c.errorf(after.MapKey, "negative vertical-gap needs a following item in the same sequence frame or branch")
			}
		}
		if !nextInFrame || gap < -current.remaining {
			row = row[:0]
			continue
		}
		row = advanceSequenceRow(row, current.remaining, gap)
	}
}

// A row includes wires that are still in flight from an earlier dispatch.
// remaining is zero for horizontal messages, events and completed arrivals.
type sequenceInterval struct {
	left, right        int
	remaining          int
	departure, arrival *d2graph.Object
	started            bool
	flat, lost         bool
	sender             int
}

// Time advances by the height of the last message plus its signed gap.
// Subtract separately to avoid overflowing for large positive gaps.
func advanceSequenceRow(row []sequenceInterval, height, gap int) []sequenceInterval {
	if gap == -height {
		return row
	}
	active := row[:0]
	for _, wire := range row {
		if wire.remaining-height >= gap {
			wire.remaining -= height + gap
			wire.started = true
			active = append(active, wire)
		}
	}
	return active
}

// Strict order at both ends guarantees the two diagonals cannot cross.
// The endpoints include the activation, not just the participant.
func (cur sequenceInterval) follows(other sequenceInterval) bool {
	return other.started && cur.remaining > other.remaining && cur.arrival != nil &&
		cur.arrival == other.arrival && cur.departure == other.departure
}

func (cur sequenceInterval) collides(other sequenceInterval) bool {
	// A flat or descending reply may leave the exact endpoint that
	// received a diagonal, but only once it has arrived.
	if other.remaining == 0 && cur.departure != nil && cur.departure == other.arrival {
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

// Resolve omitted labels while we can still distinguish them from explicit
// labels equal to the page ID. Each new page must extend one end of the run.
func (c *compiler) resolveSharedNotes(items []d2graph.SequenceItem, lanes map[*d2graph.Object]int) {
	var first *d2graph.SequenceItem
	var left, right int
	for i := range items {
		it := &items[i]
		o := it.Object
		if o == nil || !o.Parent.IsSequenceDiagramActor() || !o.IsSequenceDiagramNote() {
			first = nil
			continue
		}
		lane := lanes[o.Parent]
		if c.hasExplicitLabel(&o.Attributes) {
			first, left, right = it, lane, lane
			continue
		}
		// Keep independent content and interactions on their own page.
		if first == nil || first.Object.Label.Value == "" || it.Frame != first.Frame ||
			o.HasIcon() || o.Annotation != nil || hasTooltipContent(o) ||
			!strings.EqualFold(o.IDVal, first.Object.IDVal) || (lane != left-1 && lane != right+1) {
			first = nil
			continue
		}
		o.SequenceNoteContinuation = true
		left, right = min(left, lane), max(right, lane)
	}
}

// Underline the reopening key when the offending declaration is inside one
// of the frame's maps. Flattened imports can instead point at the declaration.
func frameReopening(frame *d2graph.Object, key *d2ast.Key) *d2ast.Key {
	for _, ref := range frame.References {
		k := ref.MapKey
		if k == nil || k.Value.Map == nil || k.Range.Path != key.Range.Path {
			continue
		}
		if !key.Range.Start.Before(k.Range.Start) && !k.Range.End.Before(key.Range.End) {
			return k
		}
	}
	return key
}
