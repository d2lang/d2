package d2graph

import (
	"strconv"

	"github.com/d2lang/d2/d2target"
)

const sequenceFontSize = 18

// These predicates appear throughout compilation, layout and export.
// Sharing the shape comparisons saves about 16 KB on macOS/amd64.
//
//go:noinline
func (obj *Object) IsSequenceDiagram() bool {
	return obj != nil && (obj.Shape.Value == d2target.ShapeSequenceDiagram || obj.IsSequenceDiagramV2())
}

//go:noinline
func (obj *Object) IsSequenceDiagramV2() bool {
	return obj != nil && (obj.Shape.Value == d2target.ShapeSequenceDiagramV2 ||
		obj.Layout != nil && obj.Layout.Value == d2target.LayoutSequence)
}

// HasSequenceFrame reports whether an authored shape or stroke requests
// a visible frame around a timeline. A plain timeline has no outline.
func (obj *Object) HasSequenceFrame() bool {
	return obj != nil && obj.Layout != nil && obj.Layout.Value == d2target.LayoutSequence &&
		(obj.Shape.MapKey != nil || obj.Shape.Value != "" && obj.Shape.Value != d2target.ShapeRectangle ||
			obj.Style.Stroke != nil || obj.Style.StrokeDash != nil)
}

// Actors are the direct children of a v2 diagram or an actor group. Descendants
// of an actor have timeline semantics rather than introducing another lifeline.
func (obj *Object) IsSequenceDiagramActor() bool {
	return obj != nil && (obj.Parent.IsSequenceDiagramV2() || obj.Parent.IsSequenceDiagramActorGroup()) &&
		obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup && obj.Shape.Value != d2target.ShapeSequenceDiagramActorGroup && !obj.IsSequenceDiagramCheckpoint()
}

// SequenceTimelineOwner returns the v2 diagram that lays out this timeline item.
// A constant-near child and its subtree are laid out separately.
func (obj *Object) SequenceTimelineOwner() *Object {
	for ; obj != nil && obj.Parent != nil; obj = obj.Parent {
		if obj.Parent.IsSequenceDiagram() {
			if obj.Parent.IsSequenceDiagramV2() && !obj.IsConstantNear() {
				return obj.Parent
			}
			return nil
		}
	}
	return nil
}

func (obj *Object) isRectangularSequenceActor() bool {
	return (obj.Shape.Value == "" || obj.Shape.Value == d2target.ShapeRectangle) &&
		obj.IsSequenceDiagramActor() && obj.SequenceTimelineOwner() != nil
}

// The default header keeps its compact footprint at the message font size.
// Its name is measured separately at the ordinary D2 node font size for painting.
func (obj *Object) sequenceHeaderSizingText(text *d2target.MText) *d2target.MText {
	if obj.Icon != nil || obj.Style.FontSize != nil || text.Language != "" ||
		(obj.WidthAttr != nil && obj.HeightAttr != nil) || !obj.isRectangularSequenceActor() {
		return nil
	}
	sizing := *text
	sizing.FontSize = sequenceFontSize
	return &sizing
}

func (obj *Object) isSequenceActivationBar() bool {
	return obj.SequenceTimelineOwner() != nil && obj.IsSequenceDiagramSpan()
}

func (obj *Object) IsSequenceDiagramCheckpoint() bool {
	return obj != nil && obj.Shape.Value == d2target.ShapeSequenceDiagramCheckpoint
}

func (obj *Object) IsSequenceDiagramActorGroup() bool {
	return obj != nil && obj.OuterSequenceDiagram().IsSequenceDiagramV2() && obj.Shape.Value == d2target.ShapeSequenceDiagramActorGroup
}

// IsSequenceDiagramBranch reports a named compartment of a branched message frame.
func (obj *Object) IsSequenceDiagramBranch() bool {
	return obj != nil && obj.Parent != nil && obj.Parent.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && obj.Parent.Sequence != nil && obj.Parent.Sequence.Branched
}

// SequenceDiagramActor returns the lifeline owning this actor or timeline item.
func (obj *Object) SequenceDiagramActor() *Object {
	for obj != nil && !obj.IsSequenceDiagram() {
		if obj.IsSequenceDiagramActor() {
			return obj
		}
		obj = obj.Parent
	}
	return nil
}

// Spans, repeats, events and page notes belong to a lifeline. The
// actor itself can have the same shape as one of these descendants.
func (obj *Object) isSequenceActorDescendant() bool {
	return obj.OuterSequenceDiagram().IsSequenceDiagramV2() && !obj.IsSequenceDiagramActor() &&
		obj.SequenceDiagramActor() != nil
}

func (obj *Object) IsSequenceDiagramSpan() bool {
	return obj != nil && obj.Shape.Value == "" && obj.isSequenceActorDescendant()
}

func (obj *Object) IsSequenceDiagramActorRepeat() bool {
	return obj != nil && obj.Shape.Value == d2target.ShapeSequenceDiagramActor && obj.isSequenceActorDescendant()
}

func (obj *Object) IsSequenceDiagramEvent() bool {
	return obj != nil && obj.Shape.Value != "" && obj.Shape.Value != d2target.ShapePage &&
		obj.Shape.Value != d2target.ShapeSequenceDiagramActor && obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup &&
		obj.Shape.Value != d2target.ShapeSequenceDiagramActorGroup && !obj.IsSequenceDiagramCheckpoint() && obj.isSequenceActorDescendant()
}

func (obj *Object) isSequencePageNote() bool {
	return obj.Shape.Value == d2target.ShapePage && obj.isSequenceActorDescendant()
}

func (obj *Object) OuterSequenceDiagram() *Object {
	for obj != nil {
		obj = obj.Parent
		if obj.IsSequenceDiagram() {
			return obj
		}
	}
	return nil
}

// groups are objects in sequence diagrams that have no messages connected
// and does not have a note as a child (a note can appear within a group, but it's a child of an actor)
func (obj *Object) IsSequenceDiagramGroup() bool {
	if obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
		return obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup
	}
	if obj.OuterSequenceDiagram() == nil {
		return false
	}
	for _, e := range obj.Graph.Edges {
		if e.Src == obj || e.Dst == obj {
			return false
		}
	}
	for _, ch := range obj.ChildrenArray {
		// if the child contains a message, it's a span, not a note
		// a child that is itself a group (e.g. a nested group holding only a note) is also fine
		if !ch.ContainsAnyEdge(obj.Graph.Edges) && !ch.IsSequenceDiagramGroup() {
			return false
		}
	}
	return obj.ContainsAnyObject(obj.Graph.Objects) || obj.ContainsAnyEdge(obj.Graph.Edges)
}

// A v2 note is a page owned by an actor. Legacy diagrams use
// descendants without edges or children.
func (obj *Object) IsSequenceDiagramNote() bool {
	outer := obj.OuterSequenceDiagram()
	if outer == nil {
		return false
	}
	if outer.IsSequenceDiagramV2() {
		return obj.isSequencePageNote()
	}
	return !obj.hasEdgeRef() && !obj.ContainsAnyEdge(obj.Graph.Edges) && len(obj.ChildrenArray) == 0 && !obj.ContainsAnyObject(obj.Graph.Objects)
}

// isOriginalSequenceNote reports a note that the original sequence layout puts
// on a lifeline. Grids and constant-near objects are laid out separately, so
// the boxes inside them are not notes.
func (obj *Object) isOriginalSequenceNote() bool {
	for p := obj.Parent; p != nil && !p.IsSequenceDiagram() && !p.IsGridDiagram() && !p.IsConstantNear(); p = p.Parent {
		if p.Parent.IsSequenceDiagram() {
			return obj.IsSequenceDiagramNote()
		}
	}
	return false
}

func (obj *Object) hasEdgeRef() bool {
	for _, ref := range obj.References {
		if ref.MapKey != nil && len(ref.MapKey.Edges) > 0 {
			return true
		}
	}

	return false
}

func (obj *Object) ContainsAnyObject(objects []*Object) bool {
	for _, o := range objects {
		if o.ContainedBy(obj) {
			return true
		}
	}
	return false
}

func (o *Object) ContainedBy(obj *Object) bool {
	for _, ref := range o.References {
		curr := ref.ScopeObj
		for curr != nil {
			if curr == obj {
				return true
			}
			curr = curr.Parent
		}
	}
	return false
}

func (obj *Object) ContainsAnyEdge(edges []*Edge) bool {
	for _, e := range edges {
		if e.ContainedBy(obj) {
			return true
		}
	}
	return false
}

func (e *Edge) ContainedBy(obj *Object) bool {
	for _, ref := range e.References {
		curr := ref.ScopeObj
		for curr != nil {
			if curr == obj {
				return true
			}
			curr = curr.Parent
		}
	}
	return false
}

func (e *Edge) GetGroup() *Object {
	for _, ref := range e.References {
		if ref.ScopeObj.IsSequenceDiagramGroup() || ref.ScopeObj.IsSequenceDiagramBranch() {
			return ref.ScopeObj
		}
	}
	return nil
}

// isSequenceMessage excludes outer connections, generated lifelines and
// branch dividers. They can also be arrowless and still need distinct styles.
func (e *Edge) isSequenceMessage() bool {
	owner := e.Src.SequenceTimelineOwner()
	return owner != nil && owner == e.Dst.SequenceTimelineOwner() && !e.Dst.IsSequenceDiagramBranch()
}

// IsSequenceSeparator uses the authored -- operator, independent of any
// arrowhead styling or words in the caption.
func (e *Edge) IsSequenceSeparator() bool {
	return !e.SrcArrow && !e.DstArrow && e.isSequenceMessage()
}

// SequenceEndpoints returns the sender and receiver in time order for
// one-way messages. Other connections keep their written order.
func (e *Edge) SequenceEndpoints() (sender, receiver *Object) {
	if e.SrcArrow && !e.DstArrow {
		return e.Dst, e.Src
	}
	return e.Src, e.Dst
}

// IsLostSequenceMessage reports whether width sets the horizontal distance
// to a receiving cross. Bare crosses and lifetime events reach the actor.
func (e *Edge) IsLostSequenceMessage() bool {
	if e.WidthAttr == nil || e.SrcArrow == e.DstArrow || e.Src.SequenceBoundary || e.Dst.SequenceBoundary {
		return false
	}
	head := e.DstArrowhead
	if e.SrcArrow {
		head = e.SrcArrowhead
	}
	width, _ := strconv.Atoi(e.WidthAttr.Value)
	return width > 0 && head != nil && head.Shape.Value == string(d2target.CrossArrowhead) &&
		e.isSequenceMessage() && e.Src.SequenceDiagramActor() != e.Dst.SequenceDiagramActor()
}

func (e *Edge) isRichMessage() bool {
	return e.Language != "" && e.Language != "latex" && e.isSequenceMessage()
}
