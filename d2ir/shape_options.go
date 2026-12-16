package d2ir

import (
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2target"
)

// shapeChange records a shape primary transition whose old or new value still
// contains a variable substitution, so option reset is deferred until
// substitutions resolve.
type shapeChange struct {
	prev  *Scalar
	next  *Scalar
	order fieldOrder
}

// An object's shape and layout each own an option map. A change of type
// discards options from the preceding type. Board, class and variable names,
// and sub-attributes like icon.shape, do not participate in this rule.
func isTypedOptionField(f *Field) bool {
	if f == nil {
		return false
	}
	if key := d2ast.Keyword(f.Name); key != "shape" && key != "layout" {
		return false
	}
	return isObjectAttribute(f)
}

// An object attribute can also occur in a class or a variable template.
// Board and variable names and nested options use their own semantics.
func isObjectAttribute(f *Field) bool {
	m := ParentMap(f)
	if m == nil {
		return false
	}
	if NodeBoardKind(m) != "" {
		return true
	}
	parent, ok := m.parent.(*Field)
	if !ok || NodeBoardKind(f) != "" {
		return false
	}
	if grandparent := ParentField(parent); grandparent != nil {
		switch d2ast.Keyword(grandparent.Name) {
		case "classes":
			return NodeBoardKind(ParentMap(grandparent)) != ""
		case "vars":
			return d2ast.Keyword(parent.Name) != "vars"
		}
	}
	return d2ast.Keyword(parent.Name) == ""
}

func isTypedOptionMap(m *Map) bool {
	if m == nil {
		return false
	}
	parent, ok := m.parent.(*Field)
	return ok && isTypedOptionField(parent)
}

func clearedOptionKey(name d2ast.String) (string, bool) {
	if name == nil || !name.IsUnquoted() {
		return "", false
	}
	key := strings.ToLower(name.ScalarString())
	switch key {
	case "src", "fit", "position", "side", "marker", "center", "start", "numbered", "mirrored",
		"orthogonal", "map", "rows", "columns", "widths", "heights", "padding",
		"gap", "horizontal-gap", "vertical-gap", "flow":
		return key, true
	default:
		return "", false
	}
}

// A shape or layout option cleared with null can mask an inherited class option.
// Retain how that clear was written just as for scalar values.
type clearedField struct {
	fieldOrder
	fromGlob bool
}

func (clear clearedField) implicit() implicitKind {
	if clear.fromGlob {
		return implicitGlob
	}
	return 0
}

func (m *Map) recordClearedField(name d2ast.String, order fieldOrder, fromGlob bool) {
	if !isTypedOptionMap(m) {
		return
	}
	key, ok := clearedOptionKey(name)
	if !ok {
		return
	}
	m.recordClearedFieldOrder(key, clearedField{order, fromGlob})
}

func (m *Map) recordClearedFieldOrder(key string, order clearedField) {
	if m == nil {
		return
	}
	if m.clearedFields == nil {
		m.clearedFields = make(map[string]clearedField, 1)
	}
	if prev, exists := m.clearedFields[key]; !exists || (prev.fromGlob && !order.fromGlob) || (prev.fromGlob == order.fromGlob && prev.before(order.fieldOrder)) {
		m.clearedFields[key] = order
	}
}

func (m *Map) clearClearedField(name d2ast.String, order fieldOrder) {
	if m == nil || len(m.clearedFields) == 0 {
		return
	}
	key, ok := clearedOptionKey(name)
	if !ok {
		return
	}
	if clearOrder, exists := m.clearedFields[key]; exists && !order.before(clearOrder.fieldOrder) {
		delete(m.clearedFields, key)
		if len(m.clearedFields) == 0 {
			m.clearedFields = nil
		}
	}
}

// HasClearedField reports whether the unquoted option name was explicitly
// cleared with null in this map and not subsequently reassigned.
func (m *Map) HasClearedField(name string) bool {
	if m == nil || len(m.clearedFields) == 0 {
		return false
	}
	_, ok := m.clearedFields[strings.ToLower(name)]
	return ok
}

// ClearedFieldFromGlob distinguishes a default clear from an explicit null.
func (m *Map) ClearedFieldFromGlob(name string) bool {
	return m != nil && m.clearedFields[strings.ToLower(name)].fromGlob
}

func (m *Map) hasClearedFieldAfter(name d2ast.String, order fieldOrder) bool {
	if m == nil || len(m.clearedFields) == 0 {
		return false
	}
	key, ok := clearedOptionKey(name)
	if !ok {
		return false
	}
	clearOrder, exists := m.clearedFields[key]
	return exists && (!clearOrder.fromGlob || order.before(clearOrder.fieldOrder))
}

func (f *Field) sameOptionType(a, b string) bool {
	if d2ast.Keyword(f.Name) == "layout" {
		return strings.EqualFold(a, b)
	}
	return d2target.CanonicalShape(a) == d2target.CanonicalShape(b)
}

func (f *Field) sameOptionScalar(a, b d2ast.Scalar) (same, known bool) {
	if a == nil || b == nil {
		return false, false
	}
	if _, ok := a.(*d2ast.Null); ok {
		return false, false
	}
	if _, ok := b.(*d2ast.Null); ok {
		return false, false
	}
	if hasSubstitution(a) || hasSubstitution(b) {
		return false, false
	}
	return f.sameOptionType(a.ScalarString(), b.ScalarString()), true
}

func isDeferredShapeScalar(s d2ast.Scalar) bool {
	if s == nil {
		return false
	}
	if _, ok := s.(*d2ast.Null); ok {
		return false
	}
	return true
}

func (f *Field) recordShapeChange(prev, next *Scalar, order fieldOrder) {
	if prev == nil || next == nil || !isDeferredShapeScalar(prev.Value) || !isDeferredShapeScalar(next.Value) {
		return
	}
	f.shapeChanges = append(f.shapeChanges, shapeChange{
		prev:  prev.Copy(f).(*Scalar),
		next:  next.Copy(f).(*Scalar),
		order: order,
	})
}

func (f *Field) resetShapeOptionsBefore(cutoff fieldOrder) {
	if f.mapReset.before(cutoff) {
		f.mapReset = cutoff
	}
	m := f.Map()
	if m == nil {
		return
	}
	beforeFields, beforeEdges := structureCounts(m)
	if m.Parent() != f {
		if f.compositeOrder.before(cutoff) {
			f.setComposite(nil)
			markStructureCountDelta(ParentMap(f), beforeFields, beforeEdges, nil)
		}
		return
	}
	m.discardBefore(cutoff)
	if len(m.Fields)+len(m.Edges) == 0 && len(m.clearedFields) == 0 && f.compositeOrder.before(cutoff) {
		f.setComposite(nil)
	}
	markStructureCountDelta(ParentMap(f), beforeFields, beforeEdges, f.Map())
}

func (f *Field) clearShapeOptions() {
	m := f.Map()
	if m == nil {
		return
	}
	beforeFields, beforeEdges := structureCounts(m)
	f.setComposite(nil)
	markStructureCountDelta(ParentMap(f), beforeFields, beforeEdges, nil)
}

func (m *Map) clearContents() {
	if m == nil || (len(m.Fields) == 0 && len(m.Edges) == 0 && len(m.clearedFields) == 0) {
		return
	}
	for len(m.Fields) > 0 {
		m.removeField(len(m.Fields) - 1)
	}
	for len(m.Edges) > 0 {
		m.removeEdge(len(m.Edges) - 1)
	}
	m.clearedFields = nil
}

func (c *compiler) resolveShapeScalar(scalar *Scalar, parent *Field, varsStack []*Map) (string, bool) {
	if scalar == nil || scalar.Value == nil {
		return "", false
	}
	if _, ok := scalar.Value.(*d2ast.Null); ok {
		return "", false
	}
	if !hasSubstitution(scalar.Value) {
		return scalar.Value.ScalarString(), true
	}
	if !c.reserveVariableExpansion(scalar.Value, variableExpansionScalarValueUnits(scalar.Value)) {
		return "", false
	}
	tmp := scalar.Copy(parent).(*Scalar)
	prevResolutions, prevVisits, prevTweens := c.scalarResolutions, c.substitutionVisits, c.retainTweenBindings
	c.scalarResolutions = make(map[*Scalar]scalarResolution)
	c.substitutionVisits = make(map[Node]struct{})
	c.retainTweenBindings = false
	before := len(c.err.Errors)
	c.resolveSubstitutions(varsStack, tmp)
	c.scalarResolutions, c.substitutionVisits, c.retainTweenBindings = prevResolutions, prevVisits, prevTweens
	if len(c.err.Errors) != before {
		c.err.Errors = c.err.Errors[:before]
		return "", false
	}
	if tmp.Value == nil {
		return "", false
	}
	if _, ok := tmp.Value.(*d2ast.Null); ok {
		return "", false
	}
	if hasSubstitution(tmp.Value) {
		return "", false
	}
	return tmp.Value.ScalarString(), true
}

func sameFieldOrder(a, b fieldOrder) bool {
	return !a.before(b) && !b.before(a)
}

func (f *Field) shapeStartOrder() fieldOrder {
	if f.shapeStart.sequence != 0 {
		return f.shapeStart
	}
	if f.primary != nil {
		return f.primary.order
	}
	return fieldOrder{}
}

func (c *compiler) resolveShapeChanges(f *Field, varsStack []*Map) {
	if len(f.shapeChanges) == 0 || c.stopped() {
		return
	}
	if !isTypedOptionField(f) {
		f.shapeChanges = nil
		return
	}
	var resetAt fieldOrder
	var pending []shapeChange
	for i, ch := range f.shapeChanges {
		if c.stopped() {
			return
		}
		prevVal, prevOK := c.resolveShapeScalar(ch.prev, f, varsStack)
		nextScalar := ch.next
		if i == len(f.shapeChanges)-1 && f.primary != nil && sameFieldOrder(f.primary.order, ch.order) {
			nextScalar = f.primary
		}
		nextVal, nextOK := c.resolveShapeScalar(nextScalar, f, varsStack)
		if !prevOK || !nextOK {
			if len(c.importStack) > 1 {
				if prevOK {
					ch.prev = &Scalar{parent: f, Value: d2ast.FlatUnquotedString(prevVal), order: ch.prev.order}
				}
				if nextOK {
					ch.next = &Scalar{parent: f, Value: d2ast.FlatUnquotedString(nextVal), order: ch.next.order}
				}
				pending = append(pending, ch)
			}
			continue
		}
		if !f.sameOptionType(prevVal, nextVal) && resetAt.before(ch.order) {
			resetAt = ch.order
		}
	}
	f.shapeChanges = pending
	if resetAt.sequence != 0 {
		if f.shapeStart.before(resetAt) {
			f.shapeStart = resetAt
		}
		f.resetShapeOptionsBefore(resetAt)
	}
}

func fieldAssignedAfter(f *Field, cutoff fieldOrder) bool {
	if f.primary != nil && cutoff.before(f.primary.order) {
		return true
	}
	if f.Composite != nil && cutoff.before(f.compositeOrder) {
		return true
	}
	for _, ref := range f.References {
		if cutoff.before(ref.order) {
			return true
		}
	}
	return false
}

func edgeAssignedAfter(e *Edge, cutoff fieldOrder) bool {
	if e.primary != nil && cutoff.before(e.primary.order) {
		return true
	}
	for _, ref := range e.References {
		if cutoff.before(ref.order) {
			return true
		}
	}
	return false
}

// ShapeOptionsAfterPrimary returns a read-only view of the options written
// at or after the assignment that established the current shape or layout
// type, or nil if no composite options remain after that assignment.
func (f *Field) ShapeOptionsAfterPrimary() *Field {
	if f == nil || f.primary == nil || f.Map() == nil {
		return nil
	}
	cutoff := f.shapeStartOrder()
	if cutoff.sequence == 0 {
		return f
	}
	m := f.Map()
	lastPrimary := f.LastPrimaryRef()
	var refs []*FieldReference
	for _, ref := range f.References {
		if ref == lastPrimary || cutoff.before(ref.order) {
			refs = append(refs, ref)
		}
	}
	if m.Parent() != f {
		// Alias maps share their variable's children (with definition-site orders).
		// Check when the alias itself was assigned to f.
		if f.compositeOrder.before(cutoff) {
			return nil
		}
		if len(refs) == len(f.References) {
			return f
		}
		filtered := *f
		if len(refs) != 0 {
			filtered.References = refs
		}
		return &filtered
	}
	var fields []*Field
	for _, child := range m.Fields {
		if fieldAssignedAfter(child, cutoff) {
			fields = append(fields, child)
		}
	}
	var edges []*Edge
	for _, e := range m.Edges {
		if edgeAssignedAfter(e, cutoff) {
			edges = append(edges, e)
		}
	}
	var cleared map[string]clearedField
	for key, order := range m.clearedFields {
		if !order.before(cutoff) {
			if cleared == nil {
				cleared = make(map[string]clearedField, len(m.clearedFields))
			}
			cleared[key] = order
		}
	}
	if len(fields) == 0 && len(edges) == 0 && len(cleared) == 0 && f.compositeOrder.before(cutoff) {
		return nil
	}
	if len(fields) == len(m.Fields) && len(edges) == len(m.Edges) && len(cleared) == len(m.clearedFields) && len(refs) == len(f.References) {
		return f
	}
	filtered := *f
	filtered.Composite = &Map{
		parent:        &filtered,
		Fields:        fields,
		Edges:         edges,
		clearedFields: cleared,
	}
	if len(refs) != 0 {
		filtered.References = refs
	}
	return &filtered
}
