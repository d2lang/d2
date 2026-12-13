package d2graph

// ResolveSequenceLifetimes recognizes only direct, implicit receiving endpoints
// on a v2 timeline. Determine this once, while the original spelling and
// declarations are available. A named activation used for both a request and
// its reply stays an activation regardless of the order of the two references.
func ResolveSequenceLifetimes(edges []*Edge) {
	var candidates map[*Object]bool
	for _, e := range edges {
		for _, o := range []*Object{e.Src, e.Dst} {
			if o.IDVal != "create" && o.IDVal != "delete" {
				continue
			}
			if _, seen := candidates[o]; !seen {
				if candidates == nil {
					candidates = make(map[*Object]bool)
				}
				candidates[o] = implicitLifetimeEndpoint(o)
			}
			receives := e.Src != e.Dst && e.SrcArrow != e.DstArrow &&
				(e.Src == o && e.SrcArrow || e.Dst == o && e.DstArrow)
			if !receives {
				candidates[o] = false
			}
		}
	}
	for o, ok := range candidates {
		o.SequenceBoundary = ok
	}
}

func implicitLifetimeEndpoint(o *Object) bool {
	if !o.Parent.IsSequenceDiagramActor() || !o.IsSequenceDiagramSpan() || len(o.ChildrenArray) != 0 || len(o.References) == 0 {
		return false
	}
	for _, r := range o.References {
		if r.MapKey == nil || !r.InEdge() || r.Key == nil || r.KeyPathIndex < 0 || r.KeyPathIndex >= len(r.Key.Path) {
			return false
		}
		name := r.Key.Path[r.KeyPathIndex].Unbox()
		if !name.IsUnquoted() || name.ScalarString() != o.IDVal {
			return false
		}
	}
	return true
}

// SequenceLifetimeEvent returns "create" or "delete" for a lifetime endpoint
// and the empty string for ordinary participants, activations and events.
func (o *Object) SequenceLifetimeEvent() string {
	if o != nil && o.SequenceBoundary {
		return o.IDVal
	}
	return ""
}
