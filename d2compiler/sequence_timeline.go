package d2compiler

import (
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/sequencetiming"
)

func (c *compiler) validateSequenceTimeline(diagram *d2graph.Object, edges []*d2graph.Edge, base *d2graph.Graph) {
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
	timeline := d2graph.SequenceTimeline(edges, events, spans, frames)
	if c.warn != nil && (len(events) > 0 || (len(spans) > 0 && len(frames) > 0)) {
		c.warnReusedSequenceIDs(timeline, events)
	}
	c.resolveSharedNotes(timeline, lanes, base)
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
		if e := it.Edge; e != nil {
			sender, receiver := e.SequenceEndpoints()
			src, dst := sender.SequenceDiagramActor(), receiver.SequenceDiagramActor()
			if h := e.HeightAttr; h != nil && src != dst && e.SrcArrow != e.DstArrow {
				if n, _ := strconv.Atoi(h.Value); n < 0 {
					if c.isImplicitScalar(h) {
						e.HeightAttr = nil
					} else {
						c.errorf(h.MapKey, "sequence message height must be a non-negative integer: %#v", h.Value)
					}
				}
			}
			if len(lifetimes) != 0 {
				if src != dst {
					c.checkSequenceLifetime(lifetimes[src], src, "", it)
				}
				c.checkSequenceLifetime(lifetimes[dst], dst, receiver.SequenceLifetimeEvent(), it)
			}
		} else if len(lifetimes) != 0 && !it.Object.IsSequenceDiagramCheckpoint() && !it.Object.IsSequenceDiagramGroup() && !it.Object.IsSequenceDiagramBranch() {
			actor := it.Object.SequenceDiagramActor()
			c.checkSequenceLifetime(lifetimes[actor], actor, "", it)
		}
	}
	if err := sequencetiming.Check(c.ctx, timeline, lanes, nil, func(key *d2ast.Key, message string) {
		c.errorf(key, "%s", message)
	}); err != nil {
		c.fatalErr = err
	}
}

// Resolve omitted labels while we can still distinguish them from explicit
// labels equal to the page ID. Each new page must extend one end of the run.
func (c *compiler) resolveSharedNotes(items []d2graph.SequenceItem, lanes map[*d2graph.Object]int, base *d2graph.Graph) {
	var first *d2graph.SequenceItem
	var inherited sequenceNoteSource
	var left, right int
	for i := range items {
		it := &items[i]
		o := it.Object
		if o == nil || !o.Parent.IsSequenceDiagramActor() || !o.IsSequenceDiagramNote() {
			first = nil
			continue
		}
		lane := lanes[o.Parent]
		source := c.inheritedSequenceNote(base, o)
		promote := source.page != nil && source != inherited
		if promote || c.hasExplicitLabel(&o.Attributes) {
			if promote {
				// The first remaining lane becomes the page. A later step
				// can hide this lane too, or restore the original page.
				c.inheritSequenceNote(o, source.page)
				c.sequenceNoteSources[o] = sequenceNoteSource{source.origin, o}
			}
			inherited = source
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
		if c.sequenceNoteSources == nil {
			c.sequenceNoteSources = make(map[*d2graph.Object]sequenceNoteSource)
		}
		head := c.sequenceNoteSources[first.Object]
		if head.page == nil {
			head = sequenceNoteSource{first.Object, first.Object}
		}
		c.sequenceNoteSources[o] = head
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
