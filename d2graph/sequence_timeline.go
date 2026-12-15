package d2graph

import (
	"slices"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/internal/xsort"
)

// MinSequenceSelfDrop is the minimum vertical distance in pixels from
// a self-call's outgoing leg to its return. Layout may enlarge it for text.
const MinSequenceSelfDrop = 32

// SequenceChildren returns a participant or group's children in authored order.
func (o *Object) SequenceChildren() []*Object {
	children := slices.Clone(o.ChildrenArray)
	xsort.StableFunc(children, func(a, b *Object) int {
		return slices.Compare(a.SequenceOrder, b.SequenceOrder)
	})
	return children
}

// SequenceItem is an authored timeline entry. Frame is the innermost frame
// owning the declaration, even if later keys edit it from a different scope.
type SequenceItem struct {
	Object *Object
	Edge   *Edge
	Frame  *Object
	Order  []uint64
	Gap    *Scalar
	Key    *d2ast.Key
}

func containingFrame(o *Object) *Object {
	for ; o != nil && !o.IsSequenceDiagram(); o = o.Parent {
		if o.IsSequenceDiagramGroup() || o.IsSequenceDiagramBranch() {
			return o
		}
	}
	return nil
}

// SequenceTimeline includes empty spans and frames at the declaration where
// they reserve space. The compiler and layout must agree on every row boundary.
func SequenceTimeline(edges []*Edge, events, spans, frames []*Object) []SequenceItem {
	items := make([]SequenceItem, 0, len(edges)+len(events))
	usedSpans := make(map[*Object]bool)
	usedFrames := make(map[*Object]bool)
	markSpans := func(p *Object) {
		for ; p != nil && p.IsSequenceDiagramSpan() && !usedSpans[p]; p = p.Parent {
			usedSpans[p] = true
		}
	}
	add := func(it SequenceItem) {
		items = append(items, it)
		for f := it.Frame; f != nil && !usedFrames[f]; f = containingFrame(f.Parent) {
			usedFrames[f] = true
		}
	}
	addObject := func(o *Object, gap *Scalar) {
		it := SequenceItem{Object: o, Order: o.SequenceOrder, Gap: gap, Frame: containingFrame(o.Parent)}
		if i := o.SequenceDeclarationIndex; i >= 0 && i < len(o.References) {
			ref := o.References[i]
			it.Key = ref.MapKey
			if it.Frame == nil {
				it.Frame = containingFrame(ref.ScopeObj)
			}
		}
		add(it)
	}
	for _, e := range edges {
		markSpans(e.Src)
		markSpans(e.Dst)
		it := SequenceItem{Edge: e, Order: e.SequenceOrder, Gap: e.VerticalGap}
		if i := e.SequenceDeclarationIndex; i >= 0 && i < len(e.References) {
			ref := e.References[i]
			it.Frame, it.Key = containingFrame(ref.ScopeObj), ref.MapKey
		}
		add(it)
	}
	for _, o := range events {
		markSpans(o.Parent)
		addObject(o, o.VerticalGap)
	}
	for _, o := range spans {
		if !usedSpans[o] {
			addObject(o, nil)
		}
	}
	for _, f := range slices.Backward(frames) {
		if !usedFrames[f] {
			addObject(f, nil)
		}
	}
	xsort.SharedStableFunc(items, func(a, b SequenceItem) int { return slices.Compare(a.Order, b.Order) })
	return items
}
