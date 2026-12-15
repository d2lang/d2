package d2ir

import (
	"slices"

	"github.com/d2lang/d2/d2ast"
)

func structureCounts(m *Map) (fields, edges int) {
	if m == nil {
		return 0, 0
	}
	return m.FieldCountRecursive(), m.EdgeCountRecursive()
}

func markStructureCountDelta(parent *Map, beforeFields, beforeEdges int, after *Map) {
	afterFields, afterEdges := structureCounts(after)
	if beforeFields != afterFields || beforeEdges != afterEdges {
		parent.markStructureChanged()
	}
}

func OverlayMap(base, overlay *Map) {
	overlayMap(base, overlay, false)
}

func overlayMapIndexed(base, overlay *Map) {
	overlayMap(base, overlay, true)
}

func overlayMap(base, overlay *Map, indexed bool) {
	mergeMap(base, overlay, indexed, nil, 0)
}

func ExpandSubstitution(m, resolved *Map, placeholder *Field) {
	expandSubstitution(m, resolved, placeholder, false, nil)
}

type spreadSite struct {
	fieldOrder
	compiler *compiler
	source   Node
}

func (s *spreadSite) allows(order fieldOrder) bool {
	return s == nil || s.compiler == nil || !s.before(order)
}

// A spread occupies its written position, but direct values on either side
// of the merge still beat glob defaults.
func (s *spreadSite) valueWins(specificity bool, incoming, existing implicitKind, existingOrder fieldOrder) bool {
	if specificity && (incoming^existing)&implicitGlob != 0 {
		return incoming&implicitGlob == 0
	}
	return s.allows(existingOrder)
}

func (s *spreadSite) place(order fieldOrder) fieldOrder {
	if s == nil {
		return order
	}
	return order.within(&s.fieldOrder)
}

func (r *FieldReference) occurrence() fieldOrder { return r.order }
func (r *EdgeReference) occurrence() fieldOrder  { return r.order }

// Keep the later explicit assignments at the end for diagnostics and edits.
// Successive earlier spreads normally move just that trailing assignment.
func insertEarlierRefs[R interface{ occurrence() fieldOrder }](dst, incoming []R, site *spreadSite) []R {
	at := len(dst)
	for at > 0 && site.before(dst[at-1].occurrence()) {
		at--
	}
	if !site.compiler.reserveVariableExpansion(site.source.LastRef().AST(), int64(len(dst)-at)) {
		return dst
	}
	return slices.Insert(dst, at, incoming...)
}

func (s *spreadSite) insertionIndex(m *Map) int {
	if s == nil {
		return 0
	}
	at := 0
	for at < len(m.Fields) && !s.before(m.Fields[at].declaration) {
		at++
	}
	return at
}

func expandSubstitution(m, resolved *Map, placeholder *Field, indexed bool, c *compiler) {
	at := slices.Index(m.Fields, placeholder)
	if at < 0 {
		at = len(m.Fields)
	}
	site := spreadSite{compiler: c, source: placeholder}
	if placeholder != nil {
		site.fieldOrder = placeholder.declaration
	}
	if placeholder != nil && placeholder.spreadDeletions != nil {
		if c != nil && !c.reserveVariableCopy(placeholder.LastRef().AST(), resolved) {
			return
		}
		resolved = resolved.Copy(nil).(*Map)
		if !placeholder.spreadDeletions.apply(c, resolved, placeholder.LastRef().AST()) {
			return
		}
	}
	mergeMap(m, resolved, indexed, &site, at)
	if c != nil && c.hasTemplateNull && !c.stopped() && !IsVar(m) {
		c.collectSpreadNulls(m, resolved, &site)
	}
}

// Merge a deferred spread at its original position. Earlier declarations retain
// their slots, while fields first mentioned by later keys or edge endpoints go
// in the spread's order. Apply the same rule inside overlapping containers.
func mergeMap(m, overlay *Map, indexed bool, site *spreadSite, at int) {
	if overlay.sequenceDeletes != nil {
		var occurrence *fieldOrder
		if site != nil {
			occurrence = &site.fieldOrder
		}
		m.sequenceDeletes = combineSequenceDeletions(m.sequenceDeletes, overlay.sequenceDeletes, occurrence)
	}
	if overlay.edgePropertyRules != nil {
		m.mergeEdgeRules(overlay.edgePropertyRules, site)
	}
	if len(overlay.clearedFields) > 0 && (isTypedOptionMap(m) || IsVar(m)) {
		shapeMap := isTypedOptionMap(m)
		reordered := false
		for key, order := range overlay.clearedFields {
			placed := clearedField{site.place(order.fieldOrder), order.fromGlob}
			var bf *Field
			name := d2ast.FlatUnquotedString(key)
			if indexed {
				bf = m.getFieldIndexed(name)
			} else {
				bf = m.getFieldLinear(false, name)
			}
			if bf != nil {
				if !shapeMap {
					continue
				}
				if indexed && bf.primary != nil && (bf.primary.implicit&implicitGlob != 0) != placed.fromGlob {
					if placed.fromGlob {
						continue
					}
					m.deleteField(bf)
					m.recordClearedFieldOrder(key, placed)
				} else if site == nil {
					m.deleteField(bf)
					m.recordClearedFieldOrder(key, placed)
				} else if bf.retainAfter(placed.fieldOrder) {
					reordered = true
				} else {
					m.deleteField(bf)
					m.recordClearedFieldOrder(key, placed)
				}
			} else {
				m.recordClearedFieldOrder(key, placed)
			}
		}
		if reordered {
			m.sortFieldsByDeclaration()
		}
	}
	var spread map[*Field]bool
	var insert []*Field
	if site != nil {
		spread = make(map[*Field]bool, len(overlay.Fields))
	}
	for _, of := range overlay.Fields {
		if key, ok := clearedOptionKey(of.Name); ok && len(m.clearedFields) > 0 {
			if clearOrder, cleared := m.clearedFields[key]; cleared {
				incoming := of.compositeImplicit
				if of.primary != nil {
					incoming = of.primary.implicit
				}
				if site.valueWins(indexed, incoming, clearOrder.implicit(), clearOrder.fieldOrder) {
					delete(m.clearedFields, key)
					if len(m.clearedFields) == 0 {
						m.clearedFields = nil
					}
				} else {
					continue
				}
			}
		}
		var bf *Field
		if of.Name != nil { // An unresolved spread placeholder always has its own slot.
			if indexed {
				bf = m.getFieldIndexed(of.Name)
			} else {
				bf = m.getFieldLinear(false, of.Name)
			}
		}
		if bf == nil {
			bf = of.Copy(m).(*Field)
			if site != nil {
				bf.nestDeclarationOrder(&site.fieldOrder)
			}
			if !isTypedOptionField(bf) && !IsVar(bf) && bf.Map() != nil {
				bf.Map().clearedFields = nil
			}
			m.appendField(bf)
		} else {
			overlayFieldAt(bf, of, indexed, site)
			if site != nil && site.compiler != nil && site.compiler.halted {
				return
			}
		}
		if site != nil && !spread[bf] {
			spread[bf] = true
			insert = append(insert, bf)
		}
	}
	if site != nil {
		for _, f := range m.Fields[:at] {
			delete(spread, f)
		}
		if len(spread) != 0 {
			insert = slices.DeleteFunc(insert, func(f *Field) bool { return !spread[f] })
			tail := slices.DeleteFunc(m.Fields[at:], func(f *Field) bool { return spread[f] })
			copy(m.Fields[at+len(insert):], tail)
			copy(m.Fields[at:], insert)
		}
	}

	for _, oe := range overlay.Edges {
		var bea []*Edge
		if indexed {
			bea = m.getEdgesIndexed(oe.ID)
		} else {
			bea = m.GetEdges(oe.ID, nil, nil)
		}
		if len(bea) == 0 {
			edge := oe.Copy(m).(*Edge)
			if site != nil {
				edge.nestDeclarationOrder(&site.fieldOrder)
			}
			m.appendEdge(edge)
			continue
		}
		overlayEdge(bea[0], oe, indexed, site)
	}
}

// OverlayField applies one field overlay directly to another field.
//
// Deprecated: construct overlays as maps and apply them with OverlayMap.
// OverlayField is an internal IR mutation detail and will be removed after one
// compatibility release.
func OverlayField(bf, of *Field) {
	overlayField(bf, of, false)
}

func overlayFieldIndexed(bf, of *Field) {
	overlayField(bf, of, true)
}

func overlayField(bf, of *Field, indexed bool) {
	overlayFieldAt(bf, of, indexed, nil)
}

func overlayFieldAt(bf, of *Field, indexed bool, site *spreadSite) {
	if of.templateNull != nil {
		order := site.place(*of.templateNull)
		if bf.templateNull == nil || bf.templateNull.before(order) {
			bf.templateNull = &order
		}
	}
	// Composite substitutions share their variable's map until an overlay
	// edits it. Detach this occurrence and anchor its children at the use,
	// which may precede the variable definition or follow an earlier reference.
	if site != nil && of.Map() != nil && bf.Map() != nil && bf.Map().Parent() != bf {
		if site.compiler != nil && !site.compiler.reserveVariableCopy(site.source.LastRef().AST(), bf.Map()) {
			return
		}
		bf.setComposite(bf.copyAliasMap(bf))
	}
	if site != nil && site.before(bf.declaration) {
		bf.declaration = of.declaration.within(&site.fieldOrder)
	}
	oldPrimary := bf.primary
	shapeField := isTypedOptionField(bf)
	if shapeField && len(of.shapeChanges) != 0 {
		for _, ch := range of.shapeChanges {
			bf.recordShapeChange(ch.prev, ch.next, site.place(ch.order))
		}
	}
	specificity := indexed && !ParentMap(bf).inVariableData()
	applyPrimary := of.primary != nil && (bf.primary == nil || site.valueWins(specificity, of.primary.implicit, bf.primary.implicit, bf.primary.order))
	classValue := d2ast.Keyword(bf.Name) == "class"
	if _, oldList := bf.Composite.(*Array); applyPrimary && classValue && oldList {
		applyPrimary = site.valueWins(specificity, of.primary.implicit, bf.compositeImplicit, bf.compositeOrder)
		if applyPrimary {
			bf.setComposite(nil)
		}
	}
	if applyPrimary {
		bf.primary = of.primary.Copy(bf).(*Scalar)
		bf.primary.order = site.place(bf.primary.order)
	}

	skipComposite := false
	if shapeField {
		if of.primary != nil {
			ofStart := site.place(of.shapeStartOrder())
			ofReset := of.mapReset.sequence != 0
			if applyPrimary {
				if oldPrimary == nil {
					bf.shapeStart = ofStart
					if ofReset {
						if site == nil {
							bf.clearShapeOptions()
							if bf.mapReset.before(of.mapReset) {
								bf.mapReset = of.mapReset
							}
						} else {
							bf.resetShapeOptionsBefore(site.fieldOrder)
						}
					}
				} else if same, known := bf.sameOptionScalar(oldPrimary.Value, of.primary.Value); known {
					if !same || ofReset {
						bf.shapeStart = ofStart
						if site == nil {
							bf.clearShapeOptions()
							if ofReset && bf.mapReset.before(of.mapReset) {
								bf.mapReset = of.mapReset
							}
						} else {
							bf.resetShapeOptionsBefore(site.fieldOrder)
						}
					} else if (bf.shapeStart.sequence == 0 || ofStart.before(bf.shapeStart)) && !ofStart.before(bf.mapReset) {
						bf.shapeStart = ofStart
					}
				} else {
					if ofReset {
						if site == nil {
							bf.clearShapeOptions()
							if bf.mapReset.before(of.mapReset) {
								bf.mapReset = of.mapReset
							}
						} else {
							bf.resetShapeOptionsBefore(site.fieldOrder)
						}
					}
					cutoff := bf.primary.order
					if site != nil {
						cutoff = site.fieldOrder
					}
					bf.recordShapeChange(oldPrimary, bf.primary, cutoff)
				}
			} else if oldPrimary != nil {
				if same, known := bf.sameOptionScalar(of.primary.Value, oldPrimary.Value); known {
					if !same {
						skipComposite = true
						bf.resetShapeOptionsBefore(bf.shapeStartOrder())
					} else if ofReset && site != nil && site.allows(bf.mapReset) {
						bf.shapeStart = ofStart
						bf.resetShapeOptionsBefore(site.fieldOrder)
					} else if (bf.shapeStart.sequence == 0 || ofStart.before(bf.shapeStart)) && site.allows(bf.mapReset) {
						bf.shapeStart = ofStart
					}
				} else {
					bf.recordShapeChange(of.primary, oldPrimary, bf.shapeStartOrder())
				}
			}
		}
		if site != nil && !site.allows(bf.mapReset) {
			skipComposite = true
		}
	}

	if !skipComposite {
		if of.Map() != nil && site != nil && site.compiler != nil {
			site.compiler.noteMapOpening(bf, site.fieldOrder)
		}
		_, array := of.Composite.(*Array)
		applyComposite := of.Composite != nil
		if array && classValue && bf.primary != nil {
			applyComposite = site.valueWins(specificity, of.compositeImplicit, bf.primary.implicit, bf.primary.order)
			if applyComposite {
				bf.primary = nil
			}
		}
		if applyComposite && !(array && site.applyArrayReset(bf)) {
			if bf.Map() != nil && of.Map() != nil {
				if site.allows(bf.mapReset) {
					mergeMap(bf.Map(), of.Map(), indexed, site, site.insertionIndex(bf.Map()))
				}
				if site.allows(bf.compositeOrder) {
					bf.compositeOrder = site.place(of.compositeOrder)
					if of.compositeImplicit == 0 {
						bf.compositeImplicit = 0
					}
				}
			} else if bf.Composite == nil || site.valueWins(specificity && classValue && array, of.compositeImplicit, bf.compositeImplicit, bf.compositeOrder) {
				beforeFields, beforeEdges := structureCounts(bf.Map())
				if of.Map() != nil && of.Map().Parent() != of {
					bf.setComposite(of.copyAliasMap(bf))
				} else {
					bf.setComposite(of.Composite.Copy(bf).(Composite))
				}
				if !isTypedOptionField(bf) && !IsVar(bf) && bf.Map() != nil {
					bf.Map().clearedFields = nil
				}
				bf.compositeOrder = site.place(of.compositeOrder)
				bf.compositeImplicit = of.compositeImplicit
				if _, ok := bf.Composite.(*Array); ok {
					bf.mapReset = bf.compositeOrder
				}
				if site != nil {
					bf.Map().nestDeclarationOrder(&site.fieldOrder)
				}
				markStructureCountDelta(ParentMap(bf), beforeFields, beforeEdges, bf.Map())
			}
		}
	}

	// Preserve the winning assignment as the last primary reference so
	// diagnostics and graph edits address the same source that supplied it.
	refs := of.References
	if site != nil {
		refs = fieldRefsWithin(refs, &site.fieldOrder)
	}
	if of.primary != nil && !applyPrimary {
		if site == nil {
			bf.References = slices.Concat(refs, bf.References)
		} else {
			bf.References = insertEarlierRefs(bf.References, refs, site)
		}
	} else {
		bf.References = append(bf.References, refs...)
	}
}

// OverlayEdge applies one edge overlay directly to another edge.
//
// Deprecated: construct overlays as maps and apply them with OverlayMap.
// OverlayEdge is an internal IR mutation detail and will be removed after one
// compatibility release.
func OverlayEdge(be, oe *Edge) {
	overlayEdge(be, oe, false, nil)
}

func overlayEdge(be, oe *Edge, indexed bool, site *spreadSite) {
	applyPrimary := oe.primary != nil && (be.primary == nil || site.valueWins(indexed, oe.primary.implicit, be.primary.implicit, be.primary.order))
	if applyPrimary {
		be.primary = oe.primary.Copy(be).(*Scalar)
		be.primary.order = site.place(be.primary.order)
	}
	if oe.map_ != nil {
		if be.map_ != nil {
			mergeMap(be.map_, oe.map_, indexed, site, site.insertionIndex(be.map_))
		} else {
			beforeFields, beforeEdges := structureCounts(be.Map())
			be.map_ = oe.map_.Copy(be).(*Map)
			if site != nil {
				be.map_.nestDeclarationOrder(&site.fieldOrder)
			}
			markStructureCountDelta(ParentMap(be), beforeFields, beforeEdges, be.Map())
		}
	}
	refs := oe.References
	if site != nil {
		refs = edgeRefsWithin(refs, &site.fieldOrder)
	}
	if oe.primary != nil && !applyPrimary {
		if site == nil {
			be.References = slices.Concat(refs, be.References)
		} else {
			be.References = insertEarlierRefs(be.References, refs, site)
		}
	} else {
		be.References = append(be.References, refs...)
	}
}

func latestFieldOrder(f *Field) fieldOrder {
	order := f.declaration
	if f.primary != nil && order.before(f.primary.order) {
		order = f.primary.order
	}
	if f.Composite != nil && order.before(f.compositeOrder) {
		order = f.compositeOrder
	}
	for _, ref := range f.References {
		if order.before(ref.order) {
			order = ref.order
		}
	}
	return order
}

// SequenceField looks up a field while normalizing a compiler-owned
// sequence scope. The same actors may appear in thousands of frames.
// Like OverlaySequenceActor, it requires exclusive access to the map.
func (m *Map) SequenceField(name d2ast.String) *Field {
	return m.getFieldIndexedMode([]d2ast.String{name}, true)
}

// OverlaySequenceActor moves an actor out of a v2 message frame. Its attributes
// may already have declarations in the diagram or another frame. Unlike a
// normal overlay, traversal order says nothing about which declaration wins.
func OverlaySequenceActor(dst *Map, field *Field) {
	old := dst.SequenceField(field.Name)
	if old == nil {
		dst.appendField(field.Copy(dst).(*Field))
		return
	}
	primary := old.primary
	oldRefCount := len(old.References)
	keepPrimary := field.primary != nil && primary != nil && field.primary.order.before(primary.order)
	if isTypedOptionField(old) {
		if primary != nil && field.primary != nil {
			if same, known := old.sameOptionScalar(primary.Value, field.primary.Value); known && !same {
				if keepPrimary {
					cutoff := old.shapeStartOrder()
					if cutoff.before(field.primary.order) {
						cutoff = field.primary.order
					}
					if old.shapeStart.before(field.primary.order) {
						old.shapeStart = primary.order
					}
					old.resetShapeOptionsBefore(cutoff)
					old.References = slices.Concat(field.References, old.References)
					return
				}
				old.resetShapeOptionsBefore(field.shapeStartOrder())
				old.primary = field.primary.Copy(old).(*Scalar)
				old.shapeStart = field.shapeStartOrder()
			}
		}
		if field.mapReset.sequence != 0 {
			old.resetShapeOptionsBefore(field.mapReset)
			if old.shapeStart.before(field.mapReset) {
				old.shapeStart = field.mapReset
			}
		}
		if old.mapReset.sequence != 0 && field.Map() != nil {
			filtered := field.Copy(field.Parent()).(*Field)
			filtered.resetShapeOptionsBefore(old.mapReset)
			field = filtered
		}
	}
	if old.Map() != nil && field.Map() != nil {
		for _, child := range field.Map().Fields {
			if key, ok := clearedOptionKey(child.Name); ok && len(old.Map().clearedFields) > 0 {
				if clearOrder, cleared := old.Map().clearedFields[key]; cleared {
					if !clearOrder.before(latestFieldOrder(child)) {
						continue
					}
					delete(old.Map().clearedFields, key)
					if len(old.Map().clearedFields) == 0 {
						old.Map().clearedFields = nil
					}
				}
			}
			OverlaySequenceActor(old.Map(), child)
		}
		reordered := false
		for key, order := range field.Map().clearedFields {
			existing := old.Map().GetField(d2ast.FlatUnquotedString(key))
			if existing == nil {
				old.Map().recordClearedFieldOrder(key, order)
			} else if existing.retainAfter(order.fieldOrder) {
				reordered = true
			} else {
				old.Map().deleteField(existing)
				old.Map().recordClearedFieldOrder(key, order)
			}
		}
		if reordered {
			old.Map().sortFieldsByDeclaration()
		}
		// Edges from distinct message groups remain distinct, even when both
		// originated inside declarations for the same actor.
		for _, e := range field.Map().Edges {
			old.Map().appendEdge(e.Copy(old.Map()).(*Edge))
		}
	}
	if old.Map() != nil && field.Map() != nil || old.Composite != nil && field.compositeOrder.before(old.compositeOrder) {
		// Overlapping maps were merged above; a later array also keeps its value.
		scalarOnly := *field
		scalarOnly.Composite = nil
		field = &scalarOnly
	}
	if isTypedOptionField(old) && field.mapReset.sequence != 0 {
		noReset := *field
		noReset.mapReset = fieldOrder{}
		field = &noReset
	}
	overlayField(old, field, false)
	if keepPrimary {
		old.primary = primary
		// The graph editor and diagnostics use the last primary reference.
		// Keep it attached to the winning assignment even though the earlier
		// frame was merged last.
		old.References = slices.Concat(old.References[oldRefCount:], old.References[:oldRefCount])
	}
}
