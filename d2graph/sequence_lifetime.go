package d2graph

import "strings"

// ResolveSequenceLifetimes recognizes only direct, implicit receiving endpoints
// on a v2 timeline. Determine this once, while the original spelling and
// declarations are available. A named activation used for both a request and
// its reply stays an activation regardless of the order of the two references.
func ResolveSequenceLifetimes(edges []*Edge) {
	var candidates map[*Object]bool
	for _, e := range edges {
		for _, o := range []*Object{e.Src, e.Dst} {
			if !strings.EqualFold(o.IDVal, "create") && !strings.EqualFold(o.IDVal, "delete") {
				continue
			}
			if _, seen := candidates[o]; !seen {
				if candidates == nil {
					candidates = make(map[*Object]bool)
				}
				candidates[o] = o.Parent.IsSequenceDiagramActor() && o.IsSequenceDiagramSpan() &&
					len(o.ChildrenArray) == 0 && o.SequenceEndpointOnly()
			}
			candidates[o] = candidates[o] && lifetimeReceiver(e, o)
		}
	}
	for o, ok := range candidates {
		o.SequenceBoundary = ok
	}
}

// SequenceEndpointOnly reports whether all declarations are message endpoints.
// References outlive their edges when a message is removed or suspended.
func (o *Object) SequenceEndpointOnly() bool {
	if len(o.References) == 0 {
		return false
	}
	for _, r := range o.References {
		if r.MapKey == nil || !r.InEdge() {
			return false
		}
	}
	return true
}

// Object references also include indexed style edits and deleted messages.
// Only the live message declaration decides whether a name was escaped.
func lifetimeReceiver(e *Edge, o *Object) bool {
	if e.Src == e.Dst || e.SrcArrow == e.DstArrow {
		return false
	}
	i := e.SequenceDeclarationIndex
	if i < 0 || i >= len(e.References) || e.References[i].Edge == nil {
		return false
	}
	decl := e.References[i].Edge
	target, receiver := decl.Dst, e.Dst
	if e.SrcArrow {
		target, receiver = decl.Src, e.Src
	}
	if receiver != o || target == nil || len(target.Path) == 0 {
		return false
	}
	name := target.Path[len(target.Path)-1].Unbox()
	return name.IsUnquoted() && name.ScalarString() == strings.ToLower(o.IDVal)
}

// SequenceLifetimeEvent returns "create" or "delete" for a lifetime endpoint
// and the empty string for ordinary participants, activations and events.
func (o *Object) SequenceLifetimeEvent() string {
	if o != nil && o.SequenceBoundary {
		return strings.ToLower(o.IDVal)
	}
	return ""
}

// IsImplicitSequenceCreation recognizes a participant introduced only by
// incoming .create messages even after those messages have been deleted.
// An ordinary, escaped or explicitly declared activation keeps its actor.
func (o *Object) IsImplicitSequenceCreation() bool {
	if !strings.EqualFold(o.IDVal, "create") || !o.Parent.IsSequenceDiagramActor() ||
		!o.Parent.SequenceEndpointOnly() || !o.SequenceEndpointOnly() {
		return false
	}
	created := false
	for _, ref := range o.Parent.References {
		if ref.MapKey.EdgeIndex != nil {
			continue // An indexed edit does not declare an actor.
		}
		if ref.MapKeyEdgeIndex < 0 || ref.MapKeyEdgeIndex >= len(ref.MapKey.Edges) {
			return false
		}
		decl := ref.MapKey.Edges[ref.MapKeyEdgeIndex]
		if (decl.SrcArrow == "") == (decl.DstArrow == "") {
			return false
		}
		target := decl.Dst
		if decl.SrcArrow != "" {
			target = decl.Src
		}
		if target == nil || target != ref.Key || ref.KeyPathIndex+2 != len(target.Path) {
			return false
		}
		name := target.Path[len(target.Path)-1].Unbox()
		if !name.IsUnquoted() || name.ScalarString() != "create" {
			return false
		}
		created = true
	}
	return created
}
