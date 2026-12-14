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
	var previous *d2graph.Object
	var share bool
	type interval struct {
		left, right int
		arrival     *d2graph.Object
	}
	var row []interval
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
		// Validate every covered lane on the same row, including its lifetime.
		// A gap on the page applies after the entire note.
		continuation := it.Object != nil && it.Object.SequenceNoteContinuation
		if (!share && !continuation) || previous != it.Frame {
			row = row[:0]
		}
		previous = it.Frame
		if it.Gap != nil {
			n, err := strconv.Atoi(it.Gap.Value)
			share = err == nil && n == 0
		} else if !continuation {
			share = false
		}
		// Empty frames reserve a row of their own on both sides of the border.
		if o := it.Object; o != nil && (o.IsSequenceDiagramGroup() || o.IsSequenceDiagramBranch()) {
			row = row[:0]
			continue
		}

		// A message may meet another message at a participant. Only shared
		// wire segments collide. An event occupies the participant itself.
		var current interval
		var departure *d2graph.Object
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
			}
			current.left, current.right = min(left, right), max(left, right)
			if descends && !self && !it.Edge.Src.SequenceBoundary && !it.Edge.Dst.SequenceBoundary {
				departure, current.arrival = it.Edge.SequenceEndpoints()
				if it.Edge.IsLostSequenceMessage() {
					current.arrival = nil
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
		for _, other := range row {
			// Two descending legs can share a turn, even if their horizontal
			// projections overlap. Activations on a lane are distinct endpoints.
			if departure != nil && departure == other.arrival {
				continue
			}
			left, right := max(current.left, other.left), min(current.right, other.right)
			if left < right || left == right && (current.left == current.right || other.left == other.right) {
				c.errorf(it.Key, "sequence timeline items overlap on a shared row; give them separate rows or use disjoint participants")
				break
			}
		}
		if descends {
			// The next item joins the arrival, below the other outgoing items.
			row = row[:0]
		}
		row = append(row, current)
	}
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
