// Package d2ir implements a tree data structure to keep track of the resolved value of D2
// keys.
package d2ir

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2key"
)

// Most errors returned by a node should be created with d2parser.Errorf
// to indicate the offending AST node.
type Node interface {
	node()
	Copy(newParent Node) Node
	Parent() Node
	Primary() *Scalar
	Map() *Map
	Equal(n2 Node) bool

	AST() d2ast.Node
	fmt.Stringer

	LastRef() Reference
	LastPrimaryRef() Reference
	LastPrimaryKey() *d2ast.Key
}

var _ Node = &Scalar{}
var _ Node = &Field{}
var _ Node = &Edge{}
var _ Node = &Array{}
var _ Node = &Map{}

type Value interface {
	Node
	value()
}

var _ Value = &Scalar{}
var _ Value = &Array{}
var _ Value = &Map{}

type Composite interface {
	Node
	Value
	composite()
}

var _ Composite = &Array{}
var _ Composite = &Map{}

func (n *Scalar) node() {}
func (n *Field) node()  {}
func (n *Edge) node()   {}
func (n *Array) node()  {}
func (n *Map) node()    {}

func (n *Scalar) Parent() Node { return n.parent }
func (n *Field) Parent() Node  { return n.parent }
func (n *Edge) Parent() Node   { return n.parent }
func (n *Array) Parent() Node  { return n.parent }
func (n *Map) Parent() Node    { return n.parent }

func (n *Scalar) Primary() *Scalar { return n }
func (n *Field) Primary() *Scalar  { return n.primary }
func (n *Edge) Primary() *Scalar   { return n.primary }
func (n *Array) Primary() *Scalar  { return nil }
func (n *Map) Primary() *Scalar    { return nil }

func (n *Scalar) Map() *Map { return nil }

// Share the nil checks and interface call across hundreds of field lookups.
// Inlining adds about 36 KiB to the macOS/amd64 CLI.
//
//go:noinline
func (n *Field) Map() *Map {
	if n == nil {
		return nil
	}
	if n.Composite == nil {
		return nil
	}
	return n.Composite.Map()
}
func (n *Edge) Map() *Map {
	if n == nil {
		return nil
	}
	return n.map_
}
func (n *Array) Map() *Map { return nil }
func (n *Map) Map() *Map   { return n }

func (n *Scalar) value() {}
func (n *Array) value()  {}
func (n *Map) value()    {}

func (n *Array) composite() {}
func (n *Map) composite()   {}

func (n *Scalar) String() string { return d2format.Format(n.AST()) }
func (n *Field) String() string  { return d2format.Format(n.AST()) }
func (n *Edge) String() string   { return d2format.Format(n.AST()) }
func (n *Array) String() string  { return d2format.Format(n.AST()) }
func (n *Map) String() string    { return d2format.Format(n.AST()) }

func (n *Scalar) LastRef() Reference { return parentRef(n) }
func (n *Map) LastRef() Reference    { return parentRef(n) }
func (n *Array) LastRef() Reference  { return parentRef(n) }

func (n *Scalar) LastPrimaryRef() Reference { return parentPrimaryRef(n) }
func (n *Map) LastPrimaryRef() Reference    { return parentPrimaryRef(n) }
func (n *Array) LastPrimaryRef() Reference  { return parentPrimaryRef(n) }

func (n *Scalar) LastPrimaryKey() *d2ast.Key { return parentPrimaryKey(n) }
func (n *Map) LastPrimaryKey() *d2ast.Key    { return parentPrimaryKey(n) }
func (n *Array) LastPrimaryKey() *d2ast.Key  { return parentPrimaryKey(n) }

type Reference interface {
	reference()
	// Most specific AST node for the reference.
	AST() d2ast.Node
	Primary() bool
	Context() *RefContext
	// Result of a glob in Context or from above.
	DueToGlob() bool
	DueToLazyGlob() bool
}

var _ Reference = &FieldReference{}
var _ Reference = &EdgeReference{}

func (r *FieldReference) reference()           {}
func (r *EdgeReference) reference()            {}
func (r *FieldReference) Context() *RefContext { return r.context }
func (r *EdgeReference) Context() *RefContext  { return r.context }
func (r *FieldReference) DueToGlob() bool      { return r.dueToGlob }
func (r *EdgeReference) DueToGlob() bool       { return r.dueToGlob }
func (r *FieldReference) DueToLazyGlob() bool  { return r.dueToLazyGlob }
func (r *EdgeReference) DueToLazyGlob() bool   { return r.dueToLazyGlob }

type Scalar struct {
	order     fieldOrder // Occurrence that supplied this primary value.
	implicit  implicitKind
	gridMapID uint32 // Shared with the cell references this map declares, including copies.
	// binding retains a step expression for interpolation after its endpoint resolves.
	binding  *tweenBinding
	markdown *markdownBinding
	// globPattern is shared read-only when an interpolated scalar is used as a filter.
	globPattern *interpolatedGlobPattern
	parent      Node
	Value       d2ast.Scalar `json:"value"`
	// BoardLinkSource retains the spelling before resolution against a declaration or import.
	BoardLinkSource string `json:"-"`
	// TweenOffset retains precision lost when formatting a numeric sample for
	// text. Continuous paint properties can use it for the unrounded value.
	TweenOffset float64 `json:"-"`
	// NumericTween identifies interpolated numbers, including samples that land on an integer.
	NumericTween bool `json:"-"`
}

func (s *Scalar) Copy(newParent Node) Node {
	tmp := *s
	s = &tmp

	s.parent = newParent
	s.Value = cloneASTScalar(s.Value)
	return s
}

func (s *Scalar) Equal(n2 Node) bool {
	s2 := n2.(*Scalar)
	if _, ok := s.Value.(d2ast.String); ok {
		if _, ok = s2.Value.(d2ast.String); ok {
			return s.Value.ScalarString() == s2.Value.ScalarString()
		}
	}
	return s.Value.Type() == s2.Value.Type() && s.Value.ScalarString() == s2.Value.ScalarString()
}

type Map struct {
	// TweenFrames are fully resolved, read-only samples of this board's incoming
	// transition. They are shared across IR copies, outside the authored board tree.
	TweenFrames     []*Map `json:"-"`
	TweenDurationMS int    `json:"-"`

	parent    Node
	importAST d2ast.Node
	// variableExpansion is shared across automatic copies created during one
	// compilation. It is intentionally omitted from JSON output.
	variableExpansion *variableExpansionBudget
	Fields            []*Field `json:"fields"`
	Edges             []*Edge  `json:"edges"`

	sequenceDeletes   *sequenceDeletion
	clearedFields     map[string]clearedField
	globs             []*globContext
	edgePropertyRules *spreadEdgeRule
	pendingSpreads    []*Field

	// Fields and Edges retain source order. These indexes are derived lookup
	// accelerators only; they never determine iteration order.
	fieldIndex     map[fieldIndexKey]*Field
	fieldIndexSize int
	edgeIndex      map[string]edgeFamily
	edgeIndexSize  int

	// structureVersion changes whenever a field or edge is added or removed in
	// this map or any descendant. Lazy globs use it instead of recursively
	// recounting the whole IR around every compiled key.
	structureVersion uint64

	// Fields whose subtrees have held edges. The selector restores source
	// order after matching, so these links can be maintained without a slice.
	firstEdgeField *Field
}

type fieldIndexKey struct {
	folded           string
	unquotedReserved bool
}

func foldString(s string) string {
	ascii := true
	lower := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
		if s[i] >= 'a' && s[i] <= 'z' {
			lower = true
		}
	}
	if ascii {
		if !lower {
			return s
		}
		folded := []byte(s)
		for i := range folded {
			if folded[i] >= 'a' && folded[i] <= 'z' {
				folded[i] -= 'a' - 'A'
			}
		}
		return string(folded)
	}

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		min := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < min {
				min = next
			}
		}
		b.WriteRune(min)
	}
	return b.String()
}

func makeFieldIndexKey(s d2ast.String) fieldIndexKey {
	name := s.ScalarString()
	_, reserved := d2ast.ReservedKeywords[strings.ToLower(name)]
	return fieldIndexKey{
		folded:           foldString(name),
		unquotedReserved: reserved && s.IsUnquoted(),
	}
}

func (m *Map) ensureFieldIndex() {
	if m.fieldIndex != nil && m.fieldIndexSize == len(m.Fields) {
		return
	}
	m.fieldIndex = make(map[fieldIndexKey]*Field, len(m.Fields))
	for _, f := range m.Fields {
		if f == nil || f.Name == nil {
			continue
		}
		key := makeFieldIndexKey(f.Name)
		if _, exists := m.fieldIndex[key]; !exists {
			m.fieldIndex[key] = f
		}
	}
	m.fieldIndexSize = len(m.Fields)
}

func (m *Map) lookupField(name d2ast.String) *Field {
	if m == nil || name == nil {
		return nil
	}
	m.ensureFieldIndex()
	return m.fieldIndex[makeFieldIndexKey(name)]
}

func appendEdgePathKey(b *strings.Builder, path []d2ast.String) {
	b.WriteString(strconv.Itoa(len(path)))
	b.WriteByte(':')
	for _, part := range path {
		folded := foldString(part.ScalarString())
		b.WriteString(strconv.Itoa(len(folded)))
		b.WriteByte(':')
		b.WriteString(folded)
	}
}

func makeEdgeIndexKey(eid *EdgeID) string {
	var src, dst strings.Builder
	appendEndpointKey(&src, eid.SrcPath, eid.SrcEdge)
	if eid.SrcArrow {
		src.WriteByte('*')
	} else {
		src.WriteByte('-')
	}
	appendEndpointKey(&dst, eid.DstPath, eid.DstEdge)
	if eid.DstArrow {
		dst.WriteByte('*')
	} else {
		dst.WriteByte('-')
	}

	first, second := src.String(), dst.String()
	if first > second {
		first, second = second, first
	}
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(first)))
	b.WriteByte(':')
	b.WriteString(first)
	b.WriteString(strconv.Itoa(len(second)))
	b.WriteByte(':')
	b.WriteString(second)
	return b.String()
}

// The key groups equivalent endpoints and arrowheads, including a reversed
// spelling. A deletion invalidates the index, so next always follows the
// highest surviving source index, even after overlays or sparse deletions.
type edgeFamily struct {
	edges []*Edge
	next  int
}

func (m *Map) indexEdge(e *Edge) {
	key := makeEdgeIndexKey(e.ID)
	family := m.edgeIndex[key]
	family.edges = append(family.edges, e)
	if i := e.ID.Index; i != nil {
		family.next = max(family.next, *i+1)
	}
	m.edgeIndex[key] = family
}

func (m *Map) ensureEdgeIndex() {
	if m.edgeIndex != nil && m.edgeIndexSize == len(m.Edges) {
		return
	}
	m.edgeIndex = make(map[string]edgeFamily, len(m.Edges))
	for _, e := range m.Edges {
		if e == nil || e.ID == nil {
			continue
		}
		m.indexEdge(e)
	}
	m.edgeIndexSize = len(m.Edges)
}

func (m *Map) markStructureChanged() {
	for current := m; current != nil; current = ParentMap(current) {
		current.structureVersion++
	}
}

func (m *Map) mayHaveEdges() bool {
	return m != nil && (len(m.Edges) > 0 || m.firstEdgeField != nil)
}

func (m *Map) addEdgeField(f *Field) {
	f.nextEdgeField = m.firstEdgeField
	f.inEdgeFields = true
	m.firstEdgeField = f
}

func (f *Field) noteEdges() {
	for f != nil && !f.inEdgeFields {
		parent, ok := f.parent.(*Map)
		if !ok {
			return
		}
		parent.addEdgeField(f)
		f, _ = parent.parent.(*Field)
	}
}

func (f *Field) setComposite(value Composite) {
	f.Composite = value
	if f.Map().mayHaveEdges() {
		f.noteEdges()
	}
}

func (m *Map) appendField(f *Field) {
	if f.Name == nil {
		m.pendingSpreads = append(m.pendingSpreads, f)
	}
	oldLen := len(m.Fields)
	m.Fields = append(m.Fields, f)
	if m.fieldIndex != nil && m.fieldIndexSize == oldLen && f != nil && f.Name != nil {
		key := makeFieldIndexKey(f.Name)
		if _, exists := m.fieldIndex[key]; !exists {
			m.fieldIndex[key] = f
		}
		m.fieldIndexSize++
	} else {
		m.fieldIndex = nil
		m.fieldIndexSize = 0
	}
	if f.Map().mayHaveEdges() {
		f.noteEdges()
	}
	m.markStructureChanged()
}

func (m *Map) removeField(index int) *Field {
	f := m.Fields[index]
	if f.Name == nil {
		if j := slices.Index(m.pendingSpreads, f); j >= 0 {
			m.pendingSpreads = slices.Delete(m.pendingSpreads, j, j+1)
		}
	}
	if f != nil && f.inEdgeFields {
		for link := &m.firstEdgeField; *link != nil; link = &(*link).nextEdgeField {
			if *link == f {
				*link = f.nextEdgeField
				break
			}
		}
		f.nextEdgeField = nil
		f.inEdgeFields = false
	}
	copy(m.Fields[index:], m.Fields[index+1:])
	m.Fields = m.Fields[:len(m.Fields)-1]
	m.fieldIndex = nil
	m.fieldIndexSize = 0
	m.markStructureChanged()
	return f
}

func (m *Map) appendEdge(e *Edge) {
	oldLen := len(m.Edges)
	m.Edges = append(m.Edges, e)
	if m.edgeIndex != nil && m.edgeIndexSize == oldLen && e != nil && e.ID != nil {
		m.indexEdge(e)
		m.edgeIndexSize++
	} else {
		m.edgeIndex = nil
		m.edgeIndexSize = 0
	}
	if f, ok := m.parent.(*Field); ok {
		f.noteEdges()
	}
	m.markStructureChanged()
}

func (m *Map) removeEdge(index int) *Edge {
	e := m.Edges[index]
	copy(m.Edges[index:], m.Edges[index+1:])
	m.Edges = m.Edges[:len(m.Edges)-1]
	m.edgeIndex = nil
	m.edgeIndexSize = 0
	m.markStructureChanged()
	return e
}

func (m *Map) initRoot() {
	m.parent = &Field{
		Name: d2ast.FlatUnquotedString("root"),
		References: []*FieldReference{{
			context: &RefContext{
				ScopeMap: m,
			},
		}},
	}
}

func (m *Map) ImportAST() d2ast.Node {
	return m.importAST
}

func (m *Map) SetImportAST(node d2ast.Node) {
	m.importAST = node
	for _, f := range m.Fields {
		f.SetImportAST(node)
	}
	for _, e := range m.Edges {
		e.SetImportAST(node)
	}
}

func (m *Map) Copy(newParent Node) Node {
	var variableExpansion *variableExpansionBudget
	if newParent == nil {
		variableExpansion = variableExpansionBudgetFor(m)
	}
	tmp := *m
	m = &tmp
	if m.clearedFields != nil {
		m.clearedFields = maps.Clone(m.clearedFields)
	}
	m.edgePropertyRules = m.edgePropertyRules.fork()
	m.fieldIndex = nil
	m.fieldIndexSize = 0
	m.edgeIndex = nil
	m.edgeIndexSize = 0
	m.structureVersion = 0
	m.firstEdgeField = nil
	m.pendingSpreads = nil

	m.parent = newParent
	pfields := m.Fields
	m.Fields = make([]*Field, 0, len(pfields))
	for _, f := range pfields {
		field := f.Copy(m).(*Field)
		if field.Name == nil {
			m.pendingSpreads = append(m.pendingSpreads, field)
		}
		m.Fields = append(m.Fields, field)
		if field.Map().mayHaveEdges() {
			m.addEdgeField(field)
		}
	}
	m.Edges = append([]*Edge(nil), m.Edges...)
	for i := range m.Edges {
		m.Edges[i] = m.Edges[i].Copy(m).(*Edge)
	}
	if m.parent == nil {
		m.variableExpansion = variableExpansion
		m.initRoot()
	}
	return m
}

// CopyBase copies the map m without layers/scenarios/steps.
func (m *Map) CopyBase(newParent Node) *Map {
	if m == nil {
		return (&Map{}).Copy(newParent).(*Map)
	}

	// The historical delete-and-restore implementation also canonicalized board
	// fields to layers, scenarios, steps at the end of the source map. Preserve
	// that observable ordering without reporting a structural mutation: the
	// field set is unchanged, and compile generations are for glob membership.
	base, boards := m.baseCopyView()
	for _, board := range boards {
		if board != nil {
			m.deleteEdgesForReferences(board.References, nil)
		}
	}
	base.Edges = m.Edges
	copy := base.Copy(newParent).(*Map)
	m.Fields = append(m.Fields[:0], base.Fields...)
	for _, board := range boards {
		if board != nil {
			m.Fields = append(m.Fields, board)
		}
	}
	m.fieldIndex = nil
	m.fieldIndexSize = 0
	return copy
}

// baseCopyView selects the fields inherited by a board. Keeping the child
// boards out of this view makes expansion accounting match the actual copy.
func (m *Map) baseCopyView() (Map, [3]*Field) {
	baseFields := make([]*Field, 0, len(m.Fields))
	var layers, scenarios, steps *Field
	for _, field := range m.Fields {
		if field.Name != nil {
			switch {
			case layers == nil && strings.EqualFold(field.Name.ScalarString(), "layers"):
				layers = field
				continue
			case scenarios == nil && strings.EqualFold(field.Name.ScalarString(), "scenarios"):
				scenarios = field
				continue
			case steps == nil && strings.EqualFold(field.Name.ScalarString(), "steps"):
				steps = field
				continue
			}
		}
		baseFields = append(baseFields, field)
	}
	base := *m
	base.Fields = baseFields
	return base, [3]*Field{layers, scenarios, steps}
}

func (m *Map) deleteEdgesForReferences(refs []*FieldReference, cutoff *fieldOrder) {
	// An edge attribute can refer to the edge selector that assigned it, but
	// it is never an endpoint whose removal should delete that connection.
	if ParentEdge(m) != nil {
		return
	}
	for _, fr := range refs {
		if cutoff != nil && (!fr.InEdge() || cutoff.before(fr.order)) {
			continue
		}
		currM := m
		for currM != nil {
			// A field in an edge's attribute map cannot be an endpoint of
			// an outer edge, even when they share an indexed assignment.
			if _, insideEdge := currM.parent.(*Edge); insideEdge {
				break
			}
			for i := len(currM.Edges) - 1; i >= 0; i-- {
				edge := currM.Edges[i]
				for _, er := range edge.References {
					if er.context == fr.context {
						if cutoff == nil || !edge.recreatedAfter(*cutoff) {
							currM.removeEdge(i)
						}
						break
					}
				}
			}
			if NodeBoardKind(currM) != "" {
				break
			}
			currM = ParentMap(currM)
		}
	}
}

// Outside their declaration contexts, board keywords can name shapes or
// variables. A variable can also be named classes. Keep the literal name
// in the IR and the original spelling in its source references.
func (m *Map) fieldName(name d2ast.String, variableNames bool) d2ast.String {
	keyword := d2ast.Keyword(name)
	_, board := d2ast.BoardKeywords[keyword]
	if m == nil || (!board && !(variableNames && keyword == "classes")) || NodeBoardKind(m) != "" {
		return name
	}
	parent, ok := m.parent.(*Field)
	inShape := board && ok && d2ast.Keyword(parent.Name) == ""
	if !inShape && !(variableNames && m.inVariableData()) {
		return name
	}
	literal := d2ast.FlatDoubleQuotedString(name.ScalarString())
	literal.Range = name.GetRange()
	return literal
}

// Root reports whether the Map is the root of the D2 tree.
func (m *Map) Root() bool {
	// m.parent exists even on the root map as we store the root AST in
	// m.parent.References[0].Context.Map for reporting error messages about the whole IR.
	// Or if otherwise needed.
	f, ok := m.parent.(*Field)
	if !ok {
		return false
	}
	return f.Root()
}

func (f *Field) Root() bool {
	return f.parent == nil
}

type BoardKind string

const (
	BoardLayer    BoardKind = "layer"
	BoardScenario BoardKind = "scenario"
	BoardStep     BoardKind = "step"
)

// NodeBoardKind reports whether n represents the root of a board.
// n should be *Field or *Map
func NodeBoardKind(n Node) BoardKind {
	var f *Field
	switch n := n.(type) {
	case *Field:
		if n.parent == nil {
			return BoardLayer
		}
		f = ParentField(n)
	case *Map:
		if n == nil {
			return ""
		}
		var ok bool
		f, ok = n.parent.(*Field)
		if !ok {
			return ""
		}
		if f.Root() {
			return BoardLayer
		}
		f = ParentField(f)
	}
	if f == nil {
		return ""
	}
	switch d2ast.Keyword(f.Name) {
	case "layers":
		return BoardLayer
	case "scenarios":
		return BoardScenario
	case "steps":
		return BoardStep
	default:
		return ""
	}
}

type Importable interface {
	ImportAST() d2ast.Node
	SetImportAST(d2ast.Node)
}

var _ Importable = &Edge{}
var _ Importable = &Field{}
var _ Importable = &Map{}

type Field struct {
	templateNull      *fieldOrder // Last null assigned in a map variable, retained through later edits.
	spreadDeletions   *spreadDeletion
	declaration       fieldOrder
	compositeOrder    fieldOrder // Occurrence that supplied the map or array.
	compositeImplicit implicitKind
	mapReset          fieldOrder // Last array or shape-type reset, even when the map was subsequently reopened.
	shapeStart        fieldOrder // First occurrence establishing the current shape type.
	shapeChanges      []shapeChange
	// *Map.
	parent        Node
	importAST     d2ast.Node
	suspended     bool
	inEdgeFields  bool
	nextEdgeField *Field

	Name d2ast.String `json:"name"`

	primary   *Scalar
	Composite Composite `json:"composite,omitempty"`

	References []*FieldReference `json:"references,omitempty"`
}

func (f *Field) ImportAST() d2ast.Node {
	return f.importAST
}

func (f *Field) SetImportAST(node d2ast.Node) {
	f.importAST = node
	if f.Map() != nil {
		f.Map().SetImportAST(node)
	}
}

func (f *Field) Copy(newParent Node) Node {
	old := f
	tmp := *f
	f = &tmp

	f.nextEdgeField = nil
	f.inEdgeFields = false
	f.parent = newParent
	f.References = append([]*FieldReference(nil), f.References...)
	if f.primary != nil {
		f.primary = f.primary.Copy(f).(*Scalar)
	}
	if len(f.shapeChanges) != 0 {
		changes := make([]shapeChange, len(f.shapeChanges))
		for i, ch := range f.shapeChanges {
			changes[i] = shapeChange{
				prev:  ch.prev.Copy(f).(*Scalar),
				next:  ch.next.Copy(f).(*Scalar),
				order: ch.order,
			}
		}
		f.shapeChanges = changes
	}
	if old.Map() != nil && old.Map().Parent() != old {
		f.Composite = old.copyAliasMap(f)
	} else if f.Composite != nil {
		f.Composite = f.Composite.Copy(f).(Composite)
	}
	return f
}

func (f *Field) LastPrimaryRef() Reference {
	var bare Reference
	for i := len(f.References) - 1; i >= 0; i-- {
		ref := f.References[i]
		if !ref.Primary() {
			continue
		}
		if !ref.bareItem() {
			return ref
		}
		if bare == nil {
			bare = ref
		}
	}
	return bare
}

// An array without a value, such as [a; b], only names its shapes. Edits and
// diagnostics about a value belong to another declaration if there is one.
func (r *FieldReference) bareItem() bool {
	return r.context.ArrayItem != nil && r.context.Key.Primary.Unbox() == nil && r.context.Key.Value.Unbox() == nil
}

// PrimarySourceRef returns the reference that supplied f's primary value for
// diagnostics. When a dotted explicit key triggers an earlier lazy glob,
// LastPrimaryRef can point to the lazy glob reference even though the explicit
// key supplied f.primary.
func (f *Field) PrimarySourceRef() Reference {
	if f.primary != nil && f.primary.implicit&implicitGlob == 0 {
		for i := len(f.References) - 1; i >= 0; i-- {
			ref := f.References[i]
			if ref.Primary() && !ref.dueToGlob && !ref.bareItem() {
				return ref
			}
		}
	}
	return f.LastPrimaryRef()
}

func (f *Field) PrimarySourceKey() *d2ast.Key {
	fr := f.PrimarySourceRef()
	if fr == nil {
		return nil
	}
	return fr.(*FieldReference).context.Key
}

func (f *Field) LastPrimaryKey() *d2ast.Key {
	fr := f.LastPrimaryRef()
	if fr == nil {
		return nil
	}
	return fr.(*FieldReference).context.Key
}

func (f *Field) LastRef() Reference {
	return f.References[len(f.References)-1]
}

type EdgeID struct {
	// Each endpoint is either a shape path or an indexed connection.
	SrcEdge *EdgeID `json:"src_edge,omitempty"`
	DstEdge *EdgeID `json:"dst_edge,omitempty"`

	SrcPath  []d2ast.String `json:"src_path"`
	SrcArrow bool           `json:"src_arrow"`

	DstPath  []d2ast.String `json:"dst_path"`
	DstArrow bool           `json:"dst_arrow"`

	// If nil, then any EdgeID with equal src/dst/arrows matches.
	Index *int `json:"index"`
	Glob  bool `json:"glob"`
}

// NewEdgeIDs returns one ID per concrete connection, or nil if the
// endpoint arrays exceed DefaultMaxEdgeExpansion.
func NewEdgeIDs(k *d2ast.Key) (eida []*EdgeID) {
	k, err := d2key.QueryKey(k, DefaultMaxEdgeExpansion)
	if err != nil {
		return nil
	}
	for _, ke := range k.Edges {
		eid := &EdgeID{
			SrcPath:  ke.Src.IDA(),
			SrcEdge:  edgeReference(ke.Src.Edge),
			SrcArrow: ke.SrcArrow == "<",
			DstPath:  ke.Dst.IDA(),
			DstEdge:  edgeReference(ke.Dst.Edge),
			DstArrow: ke.DstArrow == ">",
		}
		if k.EdgeIndex != nil {
			eid.Index = k.EdgeIndex.Int
			eid.Glob = k.EdgeIndex.Glob
		}
		eida = append(eida, eid)
	}
	return eida
}

func (eid *EdgeID) Copy() *EdgeID {
	tmp := *eid
	eid = &tmp

	if eid.SrcEdge != nil {
		eid.SrcEdge = eid.SrcEdge.Copy()
	}
	if eid.DstEdge != nil {
		eid.DstEdge = eid.DstEdge.Copy()
	}
	eid.SrcPath = append([]d2ast.String(nil), eid.SrcPath...)
	eid.DstPath = append([]d2ast.String(nil), eid.DstPath...)
	if eid.Index != nil {
		index := *eid.Index
		eid.Index = &index
	}
	return eid
}

func (eid *EdgeID) Match(eid2 *EdgeID) bool {
	if eid.Index != nil && eid2.Index != nil {
		if *eid.Index != *eid2.Index {
			return false
		}
	}

	direct := sameEndpoint(eid.SrcPath, eid.SrcEdge, eid2.SrcPath, eid2.SrcEdge) &&
		eid.SrcArrow == eid2.SrcArrow &&
		sameEndpoint(eid.DstPath, eid.DstEdge, eid2.DstPath, eid2.DstEdge) &&
		eid.DstArrow == eid2.DstArrow
	if direct {
		return true
	}

	return sameEndpoint(eid.SrcPath, eid.SrcEdge, eid2.DstPath, eid2.DstEdge) &&
		eid.SrcArrow == eid2.DstArrow &&
		sameEndpoint(eid.DstPath, eid.DstEdge, eid2.SrcPath, eid2.SrcEdge) &&
		eid.DstArrow == eid2.SrcArrow
}

func edgePathEqual(p1, p2 []d2ast.String) bool {
	if len(p1) != len(p2) {
		return false
	}
	for i, s := range p1 {
		if !strings.EqualFold(s.ScalarString(), p2[i].ScalarString()) {
			return false
		}
	}
	return true
}

// A path segment containing a star stays part of the edge ID, even when
// both endpoints share it. Only literal scope prefixes are trimmed.
func canTrimEdgeScope(name d2ast.String) bool {
	return !strings.Contains(name.ScalarString(), "*")
}

// resolve resolves both underscores and commons in eid.
// It returns the new eid, containing map adjusted for underscores and common ida.
func (eid *EdgeID) resolve(m *Map) (_ *EdgeID, _ *Map, common []d2ast.String, _ error) {
	eid = eid.Copy()
	if eid.HasEdgeEndpoint() {
		return eid.resolveBranch(m)
	}
	maxUnderscores := go2.Max(countUnderscores(eid.SrcPath), countUnderscores(eid.DstPath))
	for i := 0; i < maxUnderscores; i++ {
		if len(eid.SrcPath) == 0 || len(eid.DstPath) == 0 {
			// An endpoint of only underscores names no field, so
			// countUnderscores counts none in it, but the other endpoint's
			// underscores have used it up.
			return nil, nil, nil, errors.New("field key must contain more than underscores")
		}
		if eid.SrcPath[0].ScalarString() == "_" && eid.SrcPath[0].IsUnquoted() {
			eid.SrcPath = eid.SrcPath[1:]
		} else {
			mf := ParentField(m)
			eid.SrcPath = append([]d2ast.String{mf.Name}, eid.SrcPath...)
		}
		if eid.DstPath[0].ScalarString() == "_" && eid.DstPath[0].IsUnquoted() {
			eid.DstPath = eid.DstPath[1:]
		} else {
			mf := ParentField(m)
			eid.DstPath = append([]d2ast.String{mf.Name}, eid.DstPath...)
		}
		m = ParentMap(m)
		if m == nil {
			return nil, nil, nil, errors.New("invalid underscore")
		}
	}

	for len(eid.SrcPath) > 1 && len(eid.DstPath) > 1 {
		if !strings.EqualFold(eid.SrcPath[0].ScalarString(), eid.DstPath[0].ScalarString()) || !canTrimEdgeScope(eid.SrcPath[0]) {
			return eid, m, common, nil
		}
		common = append(common, eid.SrcPath[0])
		eid.SrcPath = eid.SrcPath[1:]
		eid.DstPath = eid.DstPath[1:]
	}

	return eid, m, common, nil
}

type Edge struct {
	// SequenceKey retains the scoped, indexed source address through sequence actor hoisting.
	SequenceKey *d2ast.Key `json:"-"`

	// *Map
	parent    Node
	importAST d2ast.Node
	suspended bool

	ID *EdgeID `json:"edge_id"`

	primary *Scalar
	map_    *Map

	References []*EdgeReference `json:"references,omitempty"`
}

func (e *Edge) ImportAST() d2ast.Node {
	return e.importAST
}

func (e *Edge) SetImportAST(node d2ast.Node) {
	e.importAST = node
	if e.Map() != nil {
		e.Map().SetImportAST(node)
	}
}

func (e *Edge) Copy(newParent Node) Node {
	tmp := *e
	e = &tmp

	e.parent = newParent
	if e.ID != nil {
		e.ID = e.ID.Copy()
	}
	e.References = append([]*EdgeReference(nil), e.References...)
	if e.primary != nil {
		e.primary = e.primary.Copy(e).(*Scalar)
	}
	if e.map_ != nil {
		e.map_ = e.map_.Copy(e).(*Map)
	}
	return e
}

func (e *Edge) LastPrimaryRef() Reference {
	for i := len(e.References) - 1; i >= 0; i-- {
		fr := e.References[i]
		if fr.context.Key.EdgeKey == nil && !fr.DueToLazyGlob() {
			return fr
		}
	}
	return nil
}

func (e *Edge) LastPrimaryKey() *d2ast.Key {
	er := e.LastPrimaryRef()
	if er == nil {
		return nil
	}
	return er.(*EdgeReference).context.Key
}

func (e *Edge) LastRef() Reference {
	return e.References[len(e.References)-1]
}

type Array struct {
	parent Node
	Values []Value `json:"values"`
}

func (a *Array) Copy(newParent Node) Node {
	tmp := *a
	a = &tmp

	a.parent = newParent
	a.Values = append([]Value(nil), a.Values...)
	for i := range a.Values {
		a.Values[i] = a.Values[i].Copy(a).(Value)
	}
	return a
}

type FieldReference struct {
	order   fieldOrder
	String  d2ast.String   `json:"string"`
	KeyPath *d2ast.KeyPath `json:"key_path"`

	context       *RefContext
	dueToGlob     bool
	dueToLazyGlob bool
	implicit      implicitKind
}

// appendReference records a source reference once. Lazy glob rules are
// reevaluated as the IR grows, but replaying the same rule against the same
// field does not create a new source location. Keeping one reference per
// (context, key-path element) prevents glob evaluation order from inflating
// reference lists quadratically while preserving every distinct source.
func (f *Field) appendReference(ref *FieldReference) {
	ref.order = ref.context.order
	if ref.dueToLazyGlob {
		for _, existing := range f.References {
			if sameReferenceContext(existing.context, ref.context) &&
				existing.KeyPath == ref.KeyPath &&
				existing.String == ref.String &&
				existing.dueToGlob == ref.dueToGlob &&
				existing.dueToLazyGlob == ref.dueToLazyGlob &&
				existing.implicit == ref.implicit {
				return
			}
		}
	}
	f.References = append(f.References, ref)
}

// Primary returns true if the Value in Context.Key.Value corresponds to the Field
// represented by String.
func (fr *FieldReference) Primary() bool {
	if fr.KeyPath == fr.context.Key.Key {
		return len(fr.context.Key.Edges) == 0 && fr.KeyPathIndex() == len(fr.KeyPath.Path)-1
	} else if fr.KeyPath == fr.context.Key.EdgeKey {
		return len(fr.context.Key.Edges) == 1 && fr.KeyPathIndex() == len(fr.KeyPath.Path)-1
	}
	return false
}

func (fr *FieldReference) KeyPathIndex() int {
	for i, sb := range fr.KeyPath.Path {
		if sb.Unbox() == fr.String {
			return i
		}
	}
	panic("d2ir.KeyReference.KeyPathIndex: String not in KeyPath?")
}

func (fr *FieldReference) EdgeDest() bool {
	return fr.KeyPath == fr.context.Edge.Dst
}

func (fr *FieldReference) InEdge() bool {
	return fr.context.Edge != nil
}

func (fr *FieldReference) AST() d2ast.Node {
	if fr.String == nil {
		// Root map.
		return fr.context.Scope
	}
	return fr.String
}

type EdgeReference struct {
	endpointScope *endpointScope
	order         fieldOrder
	context       *RefContext
	dueToGlob     bool
	dueToLazyGlob bool
}

func (e *Edge) appendReference(ref *EdgeReference) {
	ref.order = ref.context.order
	if ref.dueToLazyGlob {
		for _, existing := range e.References {
			if sameReferenceContext(existing.context, ref.context) &&
				existing.dueToGlob == ref.dueToGlob &&
				existing.dueToLazyGlob == ref.dueToLazyGlob {
				return
			}
		}
	}
	if e.ID.HasEdgeEndpoint() {
		ref.endpointScope = relativeEndpointScope(ParentMap(e), ref.context.ScopeMap)
	}
	e.References = append(e.References, ref)
}

func sameReferenceContext(a, b *RefContext) bool {
	return a == b || a != nil && b != nil &&
		a.Key == b.Key && a.Edge == b.Edge &&
		a.Scope == b.Scope && a.ScopeMap == b.ScopeMap && a.ScopeAST == b.ScopeAST
}

func (er *EdgeReference) AST() d2ast.Node {
	return er.context.Edge
}

// Primary returns true if the Value in Context.Key.Value corresponds to the *Edge
// represented by Context.Edge
func (er *EdgeReference) Primary() bool {
	return len(er.context.Key.Edges) == 1 && er.context.Key.EdgeKey == nil
}

type RefContext struct {
	// ArrayKey is the written declaration when Key is one shape or pair of an array.
	ArrayKey             *d2ast.Key       `json:"-"`
	ArrayItem            *d2key.ArrayItem `json:"-"`
	importedPlaybackRoot bool
	importedVarsEscape   bool
	gridMapID            uint32
	order                fieldOrder  // Original key position, including its lazy glob applications.
	Edge                 *d2ast.Edge `json:"edge"`
	Key                  *d2ast.Key  `json:"key"`
	Scope                *d2ast.Map  `json:"-"`
	ScopeMap             *Map        `json:"-"`
	ScopeAST             *d2ast.Map  `json:"-"`
}

func (rc *RefContext) Copy() *RefContext {
	tmp := *rc
	return &tmp
}

func (rc *RefContext) EdgeIndex() int {
	for i, e := range rc.Key.Edges {
		if e == rc.Edge {
			return i
		}
	}
	return -1
}

// block returns the array item whose block contains the declaration. The
// shapes of an array share Scope, but wildcards apply to each separately.
func (rc *RefContext) block() *d2key.ArrayItem {
	if rc.ArrayItem != nil && rc.ArrayItem.Key == rc.Key {
		return rc.ArrayItem.Outer
	}
	return rc.ArrayItem
}

func (rc *RefContext) Equal(rc2 *RefContext) bool {
	// We intentionally ignore edges here because the same glob can produce multiple RefContexts that should be treated  the same with only the edge as the difference.
	// Same with ScopeMap.
	if !(rc.Key.Equals(rc2.Key) && rc.Scope == rc2.Scope && rc.ScopeAST == rc2.ScopeAST && rc.block().Equal(rc2.block())) {
		return false
	}

	// Check if suspension values match for suspension operations
	// We don't want these two to equal
	// 1. *: suspend
	// 2. *: unsuspend
	hasSuspension1 := (rc.Key.Primary.Suspension != nil || rc.Key.Value.Suspension != nil)
	hasSuspension2 := (rc2.Key.Primary.Suspension != nil || rc2.Key.Value.Suspension != nil)

	if hasSuspension1 || hasSuspension2 {
		var val1, val2 bool
		if rc.Key.Primary.Suspension != nil {
			val1 = rc.Key.Primary.Suspension.Value
		} else if rc.Key.Value.Suspension != nil {
			val1 = rc.Key.Value.Suspension.Value
		}

		if rc2.Key.Primary.Suspension != nil {
			val2 = rc2.Key.Primary.Suspension.Value
		} else if rc2.Key.Value.Suspension != nil {
			val2 = rc2.Key.Value.Suspension.Value
		}

		if hasSuspension1 && hasSuspension2 && val1 != val2 {
			return false
		}

		if hasSuspension1 != hasSuspension2 {
			return false
		}
	}

	return true
}

func (m *Map) FieldCountRecursive() int {
	if m == nil {
		return 0
	}
	acc := len(m.Fields)
	for _, f := range m.Fields {
		if f.Map() != nil {
			acc += f.Map().FieldCountRecursive()
		}
	}
	for _, e := range m.Edges {
		if e.map_ != nil {
			acc += e.map_.FieldCountRecursive()
		}
	}
	return acc
}

func classDeclaresPort(m *Map, name string) bool {
	if m == nil {
		return false
	}
	cm := m.GetClassMap(name)
	if cm == nil {
		return false
	}
	sf := cm.GetField(d2ast.FlatUnquotedString("shape"))
	return sf != nil && sf.Primary() != nil && d2target.CanonicalShape(sf.Primary().Value.ScalarString()) == d2target.ShapePort
}

func fieldDeclaresPort(f *Field) bool {
	if f == nil || f.Map() == nil {
		return false
	}
	if sf := f.Map().GetField(d2ast.FlatUnquotedString("shape")); sf != nil && sf.Primary() != nil {
		return d2target.CanonicalShape(sf.Primary().Value.ScalarString()) == d2target.ShapePort
	}
	if cf := f.Map().GetField(d2ast.FlatUnquotedString("class")); cf != nil {
		if cf.Primary() != nil {
			return classDeclaresPort(f.Map(), cf.Primary().Value.ScalarString())
		}
		if arr, ok := cf.Composite.(*Array); ok {
			for _, v := range arr.Values {
				if sc, ok := v.(*Scalar); ok && classDeclaresPort(f.Map(), sc.Value.ScalarString()) {
					return true
				}
			}
		}
	}
	return false
}

// astDirectShape returns the shape assigned directly to mk's immediate child key
// (e.g. `p.shape: port` or `p: { shape: port }`), ignoring deeper paths such as
// `child.port.shape: port` which declare a port on a child shape instead.
func astDirectShape(mk *d2ast.Key) (string, bool) {
	if mk == nil || mk.Key == nil {
		return "", false
	}
	if len(mk.Key.Path) == 2 && d2ast.Keyword(mk.Key.Path[1].Unbox()) == "shape" {
		if mk.Primary.Unbox() != nil {
			return d2target.CanonicalShape(mk.Primary.Unbox().ScalarString()), true
		}
		if mk.Value.ScalarBox().Unbox() != nil {
			return d2target.CanonicalShape(mk.Value.ScalarBox().Unbox().ScalarString()), true
		}
	}
	if len(mk.Key.Path) == 1 && mk.Value.Map != nil {
		var shape string
		found := false
		for _, cn := range mk.Value.Map.Nodes {
			if cn.MapKey == nil || cn.MapKey.Key == nil || len(cn.MapKey.Key.Path) != 1 {
				continue
			}
			if d2ast.Keyword(cn.MapKey.Key.Path[0].Unbox()) != "shape" {
				continue
			}
			if cn.MapKey.Primary.Unbox() != nil {
				shape, found = d2target.CanonicalShape(cn.MapKey.Primary.Unbox().ScalarString()), true
			} else if cn.MapKey.Value.ScalarBox().Unbox() != nil {
				shape, found = d2target.CanonicalShape(cn.MapKey.Value.ScalarBox().Unbox().ScalarString()), true
			}
		}
		return shape, found
	}
	return "", false
}

func astKeyClassNames(mk *d2ast.Key) []string {
	var names []string
	if mk.Value.ScalarBox().Unbox() != nil {
		names = append(names, mk.Value.ScalarBox().Unbox().ScalarString())
	} else if mk.Primary.Unbox() != nil {
		names = append(names, mk.Primary.Unbox().ScalarString())
	} else if mk.Value.Array != nil {
		for _, av := range mk.Value.Array.Nodes {
			if av.Unbox() != nil {
				if sc, ok := av.Unbox().(d2ast.Scalar); ok {
					names = append(names, sc.ScalarString())
				}
			}
		}
	}
	return names
}

func astDirectClasses(mk *d2ast.Key) []string {
	if mk == nil || mk.Key == nil {
		return nil
	}
	if len(mk.Key.Path) == 2 && d2ast.Keyword(mk.Key.Path[1].Unbox()) == "class" {
		return astKeyClassNames(mk)
	}
	if len(mk.Key.Path) == 1 && mk.Value.Map != nil {
		var names []string
		for _, cn := range mk.Value.Map.Nodes {
			if cn.MapKey == nil || cn.MapKey.Key == nil || len(cn.MapKey.Key.Path) != 1 {
				continue
			}
			if d2ast.Keyword(cn.MapKey.Key.Path[0].Unbox()) == "class" {
				names = append(names, astKeyClassNames(cn.MapKey)...)
			}
		}
		return names
	}
	return nil
}

func astMapHasChildContent(mp *d2ast.Map) bool {
	if mp == nil {
		return false
	}
	for _, cn := range d2key.Nodes(mp) {
		if cn.MapKey == nil {
			continue
		}
		if len(cn.MapKey.Edges) > 0 {
			return true
		}
		if cn.MapKey.Key != nil && len(cn.MapKey.Key.Path) > 0 {
			if d2ast.Keyword(cn.MapKey.Key.Path[0].Unbox()) == "" && !cn.MapKey.Key.HasGlob() {
				return true
			}
		}
	}
	return false
}

func (c *compiler) IsContainer(m *Map) bool {
	if m == nil {
		return false
	}
	// Check references as the fields and edges may not be compiled yet
	f := m.Parent().(*Field)
	for _, ref := range f.References {
		if ref.Primary() && ref.context.Key != nil && ref.context.Key.Value.Map != nil {
			nodes := d2key.Nodes(ref.context.Key.Value.Map)
			childShape := map[string]string{}
			childPortClass := map[string]bool{}
			hasWildcardPortGlob := false
			for _, n := range nodes {
				if n.MapKey == nil || n.MapKey.Key == nil || len(n.MapKey.Key.Path) == 0 {
					continue
				}
				if s, ok := astDirectShape(n.MapKey); ok {
					if !n.MapKey.Key.HasGlob() {
						name := m.fieldName(n.MapKey.Key.Path[0].Unbox(), true)
						childShape[strings.ToLower(name.ScalarString())] = s
					} else if n.MapKey.Key.Path[0].Unbox().ScalarString() == "*" {
						hasWildcardPortGlob = (s == d2target.ShapePort)
					}
				}
				if !n.MapKey.Key.HasGlob() {
					for _, cls := range astDirectClasses(n.MapKey) {
						if classDeclaresPort(m, cls) {
							name := m.fieldName(n.MapKey.Key.Path[0].Unbox(), true)
							childPortClass[strings.ToLower(name.ScalarString())] = true
						}
					}
				}
			}
			for _, n := range nodes {
				if n.MapKey == nil {
					if n.Import != nil {
						impn, ok := c.peekImport(n.Import)
						if ok {
							for _, f := range impn.Fields {
								if d2ast.Keyword(f.Name) == "" && !fieldDeclaresPort(f) {
									return true
								}
							}
						}
					}
					continue
				}
				if len(n.MapKey.Edges) > 0 {
					return true
				}
				if n.MapKey.Key != nil {
					if n.MapKey.Key.FirstGlob() == 0 {
						if s, ok := astDirectShape(n.MapKey); ok && s == d2target.ShapePort {
							continue
						}
					}
					name := m.fieldName(n.MapKey.Key.Path[0].Unbox(), true)
					if d2ast.Keyword(name) == "" {
						// A dotted path like `db.query.shape: port` or a sub-map with child
						// shapes/edges means Path[0] itself is an ordinary child, not a port.
						if len(n.MapKey.Key.Path) >= 2 && d2ast.Keyword(n.MapKey.Key.Path[1].Unbox()) == "" {
							return true
						}
						if len(n.MapKey.Key.Path) == 1 && astMapHasChildContent(n.MapKey.Value.Map) {
							return true
						}
						low := strings.ToLower(name.ScalarString())
						if s, hasExplicit := childShape[low]; hasExplicit {
							if s == d2target.ShapePort {
								continue
							}
							return true
						}
						if cf := m.GetField(name); cf != nil {
							if fieldDeclaresPort(cf) {
								continue
							}
							if cf.Map() != nil {
								if sf := cf.Map().GetField(d2ast.FlatUnquotedString("shape")); sf != nil && sf.Primary() != nil {
									return true
								}
							}
						}
						if childPortClass[low] {
							continue
						}
						if hasWildcardPortGlob {
							continue
						}
						return true
					}
				}
			}
		}
	}
	for _, f := range m.Fields {
		if d2ast.Keyword(f.Name) == "" && !fieldDeclaresPort(f) {
			return true
		}
	}
	return false
}

func (m *Map) EdgeCountRecursive() int {
	if m == nil {
		return 0
	}
	acc := len(m.Edges)
	for _, f := range m.Fields {
		if f.Map() != nil {
			acc += f.Map().EdgeCountRecursive()
		}
	}
	for _, e := range m.Edges {
		if e.map_ != nil {
			acc += e.map_.EdgeCountRecursive()
		}
	}
	return acc
}

func (m *Map) GetClassMap(name string) *Map {
	root := RootMap(m)
	classes := root.Map().GetField(d2ast.FlatUnquotedString("classes"))
	if classes != nil && classes.Map() != nil {
		class := classes.Map().GetField(d2ast.FlatUnquotedString(name))
		if class != nil && class.Map() != nil {
			return class.Map()
		}
	}
	return nil
}

func (m *Map) GetField(ida ...d2ast.String) *Field {
	for len(ida) > 0 && ida[0].ScalarString() == "_" && ida[0].IsUnquoted() {
		m = ParentMap(m)
		if m == nil {
			return nil
		}
	}
	return m.getFieldLinear(true, ida...)
}

// getFieldLinear keeps the exported lookup safe for maps assembled or mutated
// directly through the public Fields slice. Compiler-owned lookups use the
// derived index below while the IR is being built single-threadedly.
func (m *Map) getFieldLinear(variableNames bool, ida ...d2ast.String) *Field {
	if len(ida) == 0 {
		return nil
	}

	s := m.fieldName(ida[0], false)
	rest := ida[1:]

	if s.ScalarString() == "_" && s.IsUnquoted() {
		return nil
	}

	for s != nil {
		for _, f := range m.Fields {
			if f == nil || f.Name == nil || !strings.EqualFold(f.Name.ScalarString(), s.ScalarString()) {
				continue
			}
			if _, reserved := d2ast.ReservedKeywords[strings.ToLower(s.ScalarString())]; reserved &&
				f.Name.IsUnquoted() != s.IsUnquoted() {
				continue
			}
			if len(rest) == 0 {
				return f
			}
			if f.Map() != nil {
				return f.Map().getFieldLinear(variableNames, rest...)
			}
		}
		if !variableNames {
			break
		}
		s = m.variableAlias(s)
	}
	return nil
}

// Preserve the identity of imported fields during overlays and exact variable
// lookup. Their original board root may contain both classes and "classes".
func (m *Map) getFieldIndexed(ida ...d2ast.String) *Field {
	return m.getFieldIndexedMode(ida, false)
}

// Read a variable name written without quotes after looking for an exact
// match. An imported map can still contain both spellings of a keyword.
func (m *Map) variableAlias(name d2ast.String) d2ast.String {
	if name.IsUnquoted() {
		if literal := m.fieldName(name, true); !literal.IsUnquoted() {
			return literal
		}
	}
	return nil
}

func (m *Map) getFieldIndexedMode(ida []d2ast.String, variableNames bool) *Field {
	for len(ida) > 0 && ida[0].ScalarString() == "_" && ida[0].IsUnquoted() {
		m = ParentMap(m)
		if m == nil {
			return nil
		}
	}
	if len(ida) == 0 {
		return nil
	}
	name := m.fieldName(ida[0], false)
	f := m.lookupField(name)
	if f == nil && variableNames {
		if alias := m.variableAlias(name); alias != nil {
			f = m.lookupField(alias)
		}
	}
	if f == nil || len(ida) == 1 {
		return f
	}
	if f.Map() == nil {
		return nil
	}
	return f.Map().getFieldIndexedMode(ida[1:], variableNames)
}

// EnsureField is a bit of a misnomer. It's more of a Query/Ensure combination function at this point.
func (m *Map) EnsureField(kp *d2ast.KeyPath, refctx *RefContext, create bool, c *compiler) ([]*Field, error) {
	return m.ensureFieldMode(kp, refctx, create, c, false)
}

func (m *Map) ensureFieldIndexed(kp *d2ast.KeyPath, refctx *RefContext, create bool, c *compiler) ([]*Field, error) {
	return m.ensureFieldMode(kp, refctx, create, c, true)
}

func (m *Map) ensureFieldMode(kp *d2ast.KeyPath, refctx *RefContext, create bool, c *compiler, indexed bool) ([]*Field, error) {
	i := 0
	for kp.Path[i].Unbox().ScalarString() == "_" && kp.Path[i].Unbox().IsUnquoted() {
		m = ParentMap(m)
		if m == nil {
			return nil, d2parser.Errorf(kp.Path[i].Unbox(), "invalid underscore: no parent")
		}
		if i+1 == len(kp.Path) {
			return nil, d2parser.Errorf(kp.Path[i].Unbox(), "field key must contain more than underscores")
		}
		i++
	}

	var gctx *globContext
	if refctx != nil && refctx.Key.HasGlob() && c != nil {
		gctx = c.getGlobContext(refctx)
	}

	// In a wildcard path, the whole object path selects existing objects.
	// Only the trailing properties may be created. An explicit map body
	// starts a fresh path, so *: {api.style.fill: red} can introduce api.
	createFrom := 0
	if !create {
		createFrom = len(kp.Path)
	} else if kp.HasGlob() {
		createFrom = globSelectorEnd(kp)
	}

	var fa []*Field
	var created []*Field
	err := m.ensureField(i, kp, refctx, createFrom, gctx, c, indexed, &fa, &created)
	if c != nil && c.applyingLazyWorklist && len(c.globRefContextStack) > 0 {
		if len(created) > 0 {
			c.enqueueLazyGlobFields(fa...)
		}
	}
	if len(fa) > 0 && c != nil && len(c.globRefContextStack) == 0 {
		// A new board can have supplied the requested field by inheritance.
		// Its key updates an existing shape just as it would inside a map.
		newTarget := len(created) > 0
		if newTarget && len(fa) == 1 {
			last := created[len(created)-1]
			newTarget = fa[0] == last || NodeBoardKind(last) == ""
		}
		if newTarget {
			c.enqueueLazyPostTargets(fa...)
		}
		c.applyFieldGlobs(m, fa, newTarget)
	}
	return fa, err
}

// Board groups are part of the selector, as in layers.*.service.style.fill.
// In a shape those same names refer to children, also part of the selector.
func globSelectorEnd(kp *d2ast.KeyPath) int {
	end := len(kp.Path)
	for i := len(kp.Path) - 1; i >= 0; i-- {
		part := kp.Path[i]
		if part.UnquotedString != nil && len(part.UnquotedString.Pattern) > 0 {
			break
		}
		keyword := d2ast.Keyword(part.Unbox())
		if _, board := d2ast.BoardKeywords[keyword]; keyword != "" && !board {
			end = i
		}
	}
	return end
}

func (m *Map) ensureField(i int, kp *d2ast.KeyPath, refctx *RefContext, createFrom int, gctx *globContext, c *compiler, indexed bool, fa, created *[]*Field) error {
	visitGlobCandidate := func(*Field) bool {
		// A read-only check against a board base also visits candidates,
		// even though it does not record applications in a glob context.
		if c == nil || (gctx == nil && len(c.globRefContextStack) == 0) {
			return true
		}
		return c.reserveGlobWork(c.globSource(refctx), 1)
	}
	filter := func(f *Field, passthrough bool) bool {
		if gctx != nil {
			ks := gctx.appliedKey(f)
			applied := gctx.fields(ks)
			if !kp.HasGlob() {
				if !passthrough {
					applied[ks] = struct{}{}
				}
				return true
			}
			// A later match at the other end of an edge must see every
			// endpoint again, even when the path ends in a literal name.
			// The edge itself is deduplicated by its resolved endpoints.
			if len(refctx.Key.Edges) == 0 || kp == refctx.Key.Key || kp == refctx.Key.EdgeKey {
				if _, ok := applied[ks]; ok {
					return false
				}
				if !passthrough && gctx.inheritsApplication(f) {
					// The board will start as a copy of a board the glob
					// has already applied to.
					applied[ks] = struct{}{}
					if refctx.Key.Value.Map != nil || refctx.Key.Value.Import != nil {
						// The glob makes it a board, with a map.
						c.inheritingBoards = append(c.inheritingBoards, f)
					}
					return false
				}
			}
			if !passthrough {
				applied[ks] = struct{}{}
			}
		}
		return true
	}
	faAppend := func(fa2 ...*Field) {
		for _, f := range fa2 {
			if filter(f, false) {
				*fa = append(*fa, f)
			}
		}
	}

	// A scenario or step can have inherited children even before its
	// own map has opened. Other bare fields cannot match a child selector.
	canDescend := func(f *Field) bool {
		if f.Map() != nil || i+1 >= createFrom {
			return true
		}
		if gctx == nil {
			return false
		}
		base := boardBase(f)
		if base == nil {
			return false
		}
		// Probe the inherited selector without recording applications or
		// opening a new board on a miss. Walk errors on the actual board.
		remaining := d2ast.KeyPath{Path: kp.Path[i+1 : createFrom]}
		if !remaining.HasGlob() {
			return base.getFieldIndexed(remaining.IDA()...) != nil
		}
		view, _ := base.baseCopyView()
		matches, err := view.ensureFieldMode(&remaining, nil, false, c, indexed)
		return err != nil || len(matches) > 0
	}

	us, ok := kp.Path[i].Unbox().(*d2ast.UnquotedString)
	if ok && us.Pattern != nil {
		var fa2 []*Field
		var multi bool
		if c != nil && c.lazyGlobTarget != nil && gctx != nil &&
			(d2ast.IsDoubleGlob(us.Pattern) || d2ast.IsTripleGlob(us.Pattern)) {
			fa2 = m.multiGlobMatchesToward(c.lazyGlobTarget, us.Pattern, visitGlobCandidate)
			multi = true
		} else {
			fa2, multi = m.multiGlob(us.Pattern, visitGlobCandidate)
		}
		if c != nil && c.stopped() {
			return nil
		}
		if d2ast.IsDoubleGlob(us.Pattern) {
			// The candidates already include direct children. Match the
			// next object name against them once, in traversal order.
			var name d2ast.String
			i, name = m.doubleGlobSuffix(kp, i)
			if name != nil {
				if pattern, ok := name.(*d2ast.UnquotedString); ok && pattern.Pattern != nil {
					fa2 = slices.DeleteFunc(fa2, func(f *Field) bool {
						return !matchPattern(f.Name.ScalarString(), pattern.Pattern)
					})
				} else {
					// Keep literal lookups on the normal path so their source
					// references survive for editor operations.
					for _, f := range fa2 {
						if !strings.EqualFold(f.Name.ScalarString(), name.ScalarString()) {
							continue
						}
						if err := ParentMap(f).ensureField(i, kp, refctx, createFrom, gctx, c, indexed, fa, created); err != nil {
							return err
						}
					}
					return nil
				}
			}
		}
		if multi {
			if i == len(kp.Path)-1 {
				faAppend(fa2...)
			} else {
				for _, f := range fa2 {
					if !filter(f, true) {
						continue
					}
					if f.Map() == nil {
						if !canDescend(f) {
							continue
						}
						c.openFieldMap(f)
					}
					err := f.Map().ensureField(i+1, kp, refctx, createFrom, gctx, c, indexed, fa, created)
					if err != nil {
						return err
					}
				}
			}
			return nil
		}
		fields := m.Fields
		if c != nil && c.lazyGlobTarget != nil && gctx != nil {
			if candidate := m.directChildToward(c.lazyGlobTarget); candidate != nil {
				fields = []*Field{candidate}
			} else {
				fields = nil
			}
		}
		if c != nil && c.sequenceGlobs != nil && c.sequenceGlobs.scope == m && i == 0 && gctx != nil && refctx.Key.Key == kp {
			fields = c.sequenceGlobs.participants
		}
		for _, f := range fields {
			if !visitGlobCandidate(f) {
				return nil
			}
			if f.Name == nil {
				continue
			}
			if d2ast.Keyword(f.Name) == "" && matchPattern(f.Name.ScalarString(), us.Pattern) {
				if i == len(kp.Path)-1 {
					valueMap := gctx != nil && (refctx.Key.Value.Map != nil || refctx.Key.Value.Import != nil)
					if valueMap && c.awaitsBase(f) {
						continue
					}
					if filter(f, false) {
						*fa = append(*fa, f)
						if valueMap {
							c.enterStep(f)
						}
					}
				} else {
					if !filter(f, true) {
						continue
					}
					if !canDescend(f) {
						continue
					}
					if !c.ensurePathMap(f, gctx) {
						if c.stopped() {
							return nil
						}
						continue
					}
					err := f.Map().ensureField(i+1, kp, refctx, createFrom, gctx, c, indexed, fa, created)
					if err != nil {
						return err
					}
				}
			}
		}
		return nil
	}

	head := m.fieldName(kp.Path[i].Unbox(), true)
	keyword := d2ast.Keyword(head)

	if keyword != "" && keyword != "vars" && i < len(kp.Path)-1 {
		if _, ok := d2ast.CompositeReservedKeywords[keyword]; !ok && !m.inVariableData() {
			return d2parser.Errorf(kp.Path[i].Unbox(), fmt.Sprintf(`"%s" must be the last part of the key`, keyword))
		}
	}

	if head.ScalarString() == "_" && head.IsUnquoted() {
		return d2parser.Errorf(kp.Path[i].Unbox(), `parent "_" can only be used in the beginning of paths, e.g. "_.x"`)
	}

	if keyword == "classes" && NodeBoardKind(m) == "" {
		return d2parser.Errorf(kp.Path[i].Unbox(), "%s must be declared at a board root scope", keyword)
	}

	if _, board := d2ast.BoardKeywords[keyword]; board {
		if NodeBoardKind(m) == "" {
			return d2parser.Errorf(head, "%s must be declared at a board root scope", keyword)
		}
		if i == len(kp.Path)-1 && refctx != nil && refctx.Edge != nil && (kp == refctx.Edge.Src || kp == refctx.Edge.Dst) {
			return d2parser.Errorf(head, "edge with board keyword alone doesn't make sense")
		}
	}

	var existing *Field
	if indexed {
		existing = m.lookupField(head)
	} else {
		existing = m.getFieldLinear(false, head)
	}
	appendReference := func(f *Field) {
		// Don't add references for fake common KeyPath from trimCommon in CreateEdge.
		if refctx != nil {
			dueToGlob := c != nil && len(c.globRefContextStack) > 0
			dueToLazyGlob := c != nil && c.lazyGlobBeingApplied
			f.appendReference(&FieldReference{
				String:        kp.Path[i].Unbox(),
				KeyPath:       kp,
				context:       refctx,
				dueToGlob:     dueToGlob,
				dueToLazyGlob: dueToLazyGlob,
				implicit:      c.currentImplicit(m),
			})
		}
	}
	if f := existing; f != nil {
		if gctx != nil && i+1 < createFrom {
			// A literal selector prefix is referenced only on a full match.
			before := len(*fa)
			defer func() {
				if len(*fa) > before {
					appendReference(f)
				}
			}()
		} else {
			appendReference(f)
		}

		if i+1 == len(kp.Path) {
			faAppend(f)
			return nil
		}
		if !filter(f, true) {
			return nil
		}
		if _, ok := f.Composite.(*Array); ok {
			return d2parser.Errorf(kp.Path[i].Unbox(), "cannot index into array")
		}
		if !canDescend(f) {
			return nil
		}
		c.applyBoardEntryGlobs(f, false)
		if !c.ensurePathMap(f, gctx) {
			return nil
		}
		return f.Map().ensureField(i+1, kp, refctx, createFrom, gctx, c, indexed, fa, created)
	}

	if i < createFrom {
		return nil
	}
	if keyword == "" && c != nil && len(c.globRefContextStack) > 0 {
		shape := ParentShape(m)
		if shape == d2target.ShapeClass || shape == d2target.ShapeSQLTable ||
			shape == d2target.ShapeSequenceDiagramCheckpoint || shape == d2target.ShapePort ||
			(shape == d2target.ShapeImage && !c.inSequenceDiagram(m)) {
			// Shape and layout maps hold options, not fields or columns.
			if !isTypedOptionMap(m) {
				return nil
			}
		}
	}
	var globSource d2ast.Node
	if c != nil && len(c.globRefContextStack) > 0 {
		globSource = c.globSource(refctx)
		if !c.reserveGlobGeneratedFieldWork(m, globSource) {
			return nil
		}
	}
	f := &Field{
		parent: m,
		Name:   head,
	}
	defer func() {
		if c == nil || i < kp.FirstGlob() {
			return
		}
		for _, grefctx := range c.globRefContextStack {
			gctx2 := c.getGlobContext(grefctx)
			if gctx2 == nil {
				// The glob is a parent board's, such as * in layers: {*: {a}},
				// whose value is compiled in a board of its own (here each
				// layer), which has its own glob contexts.
				continue
			}
			if gctx2.refctx.ScopeMap != nil && treeRoot(f) != treeRoot(gctx2.refctx.ScopeMap) {
				// f is in an import compiled for the glob's value, as in
				// *: @x, which is a tree of its own.
				continue
			}
			ks := gctx2.appliedKey(f)
			gctx2.fields(ks)[ks] = struct{}{}
		}
	}()
	appendReference(f)
	if !filter(f, true) {
		return nil
	}
	if c != nil && len(c.globRefContextStack) > 0 {
		if !c.reserveGlobField(globSource) {
			return nil
		}
	}
	if c != nil {
		f.declaration = c.nextFieldOrder()
	}
	m.appendField(f)
	*created = append(*created, f)
	if i+1 == len(kp.Path) {
		faAppend(f)
		return nil
	}
	c.applyBoardEntryGlobs(f, true)
	if f.Composite == nil {
		c.openFieldMap(f)
	}
	return f.Map().ensureField(i+1, kp, refctx, createFrom, gctx, c, indexed, fa, created)
}

// A dotted declaration enters its board group and its board in sequence.
// Give each prefix the same opportunity to apply rules as opening its map.
func (c *compiler) applyBoardEntryGlobs(f *Field, created bool) {
	if c == nil || len(c.globContextStack) == 0 || len(c.globContexts()) == 0 || len(c.globRefContextStack) != 0 {
		return
	}
	if _, group := d2ast.BoardKeywords[d2ast.Keyword(f.Name)]; !group && !isBoardGroup(ParentMap(f)) {
		return
	}
	if created {
		c.applyLazyGlobs([]*Field{f})
	} else {
		c.applyLazyGlobs(nil)
	}
}

// ensurePathMap gives existing field f, which a key path continues into, a
// map. A scenario or step that a glob's path enters this way starts as a copy
// of the board it builds on, as it does when its own map value is compiled
// first. It reports false if the path stops at f: f is a step that awaitsBase,
// or the compilation stopped.
func (c *compiler) ensurePathMap(f *Field, gctx *globContext) bool {
	if f.Map() == nil {
		if gctx != nil && c.awaitsBase(f) {
			return false
		}
		c.openFieldMap(f)
		if c != nil && c.stopped() {
			return false
		}
	}
	if gctx != nil {
		c.enterStep(f)
	}
	return true
}

// enterStep records that the glob being applied applies in f, if f is a step.
func (c *compiler) enterStep(f *Field) {
	if NodeBoardKind(f) != BoardStep {
		return
	}
	if c.globSteps == nil {
		c.globSteps = make(map[*Field]struct{})
	}
	c.globSteps[f] = struct{}{}
}

// awaitsBase reports whether f is a step with no map that would start as a
// copy of a step the glob being applied has entered (see enterStep). The glob
// has not finished applying there: its values and connections come after all
// its matches. Rather than copy that step now and apply the glob again, f is
// copied from it once the glob has applied (see compileKey), as it would
// be if the steps were compiled in order. It counts as entered itself.
func (c *compiler) awaitsBase(f *Field) bool {
	if c == nil || len(c.globSteps) == 0 || f.Map() != nil || NodeBoardKind(f) != BoardStep {
		return false
	}
	steps := ParentMap(f)
	for j := slices.Index(steps.Fields, f) - 1; j >= 0; j-- {
		p := steps.Fields[j]
		if _, ok := c.globSteps[p]; ok {
			c.globSteps[f] = struct{}{}
			c.pendingStepCopies = append(c.pendingStepCopies, f)
			return true
		}
		if p.Map() != nil {
			return false
		}
	}
	return false
}

// copyBases gives each scenario or step in boards, from start on, that still
// has no map its map, as a copy of the board it builds on, and removes them.
func (c *compiler) copyBases(boards *[]*Field, start int) {
	pending := slices.Clone((*boards)[start:])
	*boards = (*boards)[:start]
	for _, f := range pending {
		if c.stopped() {
			return
		}
		if f.Map() == nil {
			f.Composite = &Map{
				parent: f,
			}
			c.overlayBase(f)
		}
	}
}

func (m *Map) DeleteEdge(eid *EdgeID) *Edge {
	if eid == nil {
		return nil
	}

	resolvedEID, resolvedM, common, err := eid.resolve(m)
	if err != nil {
		return nil
	}

	if len(common) > 0 {
		f := resolvedM.GetField(common...)
		if f == nil {
			return nil
		}
		if f.Map() == nil {
			return nil
		}
		return f.Map().DeleteEdge(resolvedEID)
	}

	for i, e := range resolvedM.Edges {
		if e.ID.Match(resolvedEID) {
			return resolvedM.removeEdge(i)
		}
	}
	return nil
}

func (m *Map) DeleteField(ida ...string) *Field {
	if len(ida) == 0 {
		return nil
	}

	s := ida[0]
	rest := ida[1:]

	for i, f := range m.Fields {
		if f.Name == nil || !strings.EqualFold(f.Name.ScalarString(), s) {
			continue
		}
		if len(rest) == 0 {
			m.deleteFieldAt(i)
			return f
		}
		if f.Map() != nil {
			return f.Map().DeleteField(rest...)
		}
	}
	return nil
}

// deleteAnnotations removes the annotation of the board and of every object
// and connection on it. Classes and variables keep theirs: those are
// declarations, and they apply again wherever they are used.
func givenByGlob(f *Field) bool {
	for _, ref := range f.References {
		if !ref.DueToGlob() {
			return false
		}
	}
	return len(f.References) > 0
}

func (m *Map) deleteAnnotations() {
	for i := len(m.Fields) - 1; i >= 0; i-- {
		f := m.Fields[i]
		switch d2ast.Keyword(f.Name) {
		case "annotation":
			// An annotation that a glob gave the shape is a standing rule,
			// like one a class carries: it holds on every board.
			if !givenByGlob(f) {
				m.deleteFieldAt(i)
			}
		case "":
			if child := f.Map(); child != nil {
				child.deleteAnnotations()
			}
		}
	}
	for _, e := range m.Edges {
		if child := e.Map(); child != nil {
			child.deleteAnnotations()
		}
	}
}

func (m *Map) deleteField(f *Field) {
	if i := slices.Index(m.Fields, f); i >= 0 {
		m.deleteFieldAt(i)
	}
}

func (m *Map) deleteFieldAt(i int) {
	f := m.Fields[i]
	m.deleteEdgesForReferences(f.References, nil)
	m.removeField(i)
	// An empty keyword holder has no independent meaning.
	parent := ParentField(f)
	if parent == nil || parent.Name == nil || !parent.Name.IsUnquoted() || len(m.Fields) != 0 {
		return
	}
	if _, ok := d2ast.ReservedKeywordHolders[d2ast.Keyword(parent.Name)]; ok {
		holder := ParentMap(parent)
		if holder != nil {
			if i := slices.Index(holder.Fields, parent); i >= 0 {
				holder.removeField(i)
			}
		}
	}
}

func (m *Map) GetEdges(eid *EdgeID, refctx *RefContext, c *compiler) []*Edge {
	if refctx != nil {
		return m.getEdgesMode(eid, refctx, c, false)
	}

	eid, m, common, err := eid.resolve(m)
	if err != nil {
		return nil
	}
	if len(common) > 0 {
		f := m.GetField(common...)
		if f == nil {
			return nil
		}
		if f.Map() != nil {
			return f.Map().GetEdges(eid, nil, nil)
		}
		return nil
	}

	var ea []*Edge
	for _, e := range m.Edges {
		if e.ID.Match(eid) {
			ea = append(ea, e)
		}
	}
	return ea
}

func (m *Map) getEdgesForCompile(eid *EdgeID, refctx *RefContext, c *compiler) []*Edge {
	return m.getEdgesMode(eid, refctx, c, true)
}

func (m *Map) getEdgesMode(eid *EdgeID, refctx *RefContext, c *compiler, indexed bool) []*Edge {
	var gctx *globContext
	if refctx.Key.HasGlob() && c != nil {
		gctx = c.ensureGlobContext(refctx)
	}
	if eid.HasEdgeEndpoint() {
		if !indexed {
			return m.GetEdges(eid, nil, nil)
		}
		matches := m.getEdgesIndexed(eid)
		if gctx == nil {
			return matches
		}
		applied := matches[:0]
		for _, e := range matches {
			if !c.reserveEdgeWork(refctx.Edge) {
				return nil
			}
			key := gctx.edgeKey(e)
			seen := gctx.edges(key)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			applied = append(applied, e)
		}
		return applied
	}
	if indexed && eid.Glob && gctx != nil && sameRecursiveEndpoints(refctx.Edge) {
		return m.selectRecursiveEdges(eid, refctx, gctx, c)
	}
	var ea []*Edge
	if c != nil && c.sequenceGlobs != nil && c.sequenceGlobs.scope == m && gctx != nil {
		return c.sequenceGlobs.selectMessages(eid, refctx, gctx, c)
	}
	m.getEdges(eid, refctx, gctx, c, indexed, &ea)
	return ea
}

func (m *Map) getEdgesIndexed(eid *EdgeID) []*Edge {
	eid, m, common, err := eid.resolve(m)
	if err != nil {
		return nil
	}
	if len(common) > 0 {
		f := m.getFieldIndexed(common...)
		if f == nil || f.Map() == nil {
			return nil
		}
		return f.Map().getEdgesIndexed(eid)
	}

	m.ensureEdgeIndex()
	var edges []*Edge
	for _, edge := range m.edgeIndex[makeEdgeIndexKey(eid)].edges {
		if edge.ID.Match(eid) {
			edges = append(edges, edge)
		}
	}
	return edges
}

func (m *Map) getEdges(eid *EdgeID, refctx *RefContext, gctx *globContext, c *compiler, indexed bool, ea *[]*Edge) error {
	if c != nil && c.stopped() {
		return nil
	}
	eid, m, common, err := eid.resolve(m)
	if err != nil {
		return err
	}

	if len(common) > 0 {
		commonKP := d2ast.MakeKeyPathString(common)
		lastMatch := 0
		for i, el := range commonKP.Path {
			for j := lastMatch; j < len(refctx.Edge.Src.Path); j++ {
				realEl := refctx.Edge.Src.Path[j]
				if el.ScalarString() == realEl.ScalarString() {
					commonKP.Path[i] = realEl
					lastMatch += j + 1
				}
			}
		}
		fa, err := m.ensureFieldMode(commonKP, nil, false, c, indexed)
		if err != nil {
			return nil
		}
		for _, f := range fa {
			if c != nil && c.stopped() {
				return nil
			}
			if _, ok := f.Composite.(*Array); ok {
				return d2parser.Errorf(refctx.Edge.Src, "cannot index into array")
			}
			if f.Map() == nil {
				c.openFieldMap(f)
			}
			err = f.Map().getEdges(eid, refctx, gctx, c, indexed, ea)
			if err != nil {
				return err
			}
		}
		return nil
	}

	srcFA, err := refctx.ScopeMap.ensureFieldMode(refctx.Edge.Src, nil, false, c, indexed)
	if err != nil {
		return err
	}
	dstFA, err := refctx.ScopeMap.ensureFieldMode(refctx.Edge.Dst, nil, false, c, indexed)
	if err != nil {
		return err
	}

	m.getEdgesBetween(eid, refctx, gctx, c, indexed, srcFA, dstFA, ea)
	return nil
}

func (m *Map) getEdgesBetween(eid *EdgeID, refctx *RefContext, gctx *globContext, c *compiler, indexed bool, srcFA, dstFA []*Field, ea *[]*Edge) {
	for _, src := range srcFA {
		for _, dst := range dstFA {
			if c != nil && c.stopped() {
				return
			}
			if c != nil && (refctx.Edge.Src.HasGlob() || refctx.Edge.Dst.HasGlob()) && !c.reserveEdgeExpansion(refctx.Edge, gctx, src, dst, true) {
				return
			}
			eid2 := eid.Copy()
			eid2.SrcPath = RelIDA(m, src)
			eid2.DstPath = RelIDA(m, dst)

			var ea2 []*Edge
			if indexed {
				ea2 = m.getEdgesIndexed(eid2)
			} else {
				ea2 = m.GetEdges(eid2, nil, nil)
			}
			for _, e := range ea2 {
				if gctx != nil {
					ks := gctx.edgeKey(e)
					if _, ok := gctx.edges(ks)[ks]; ok {
						continue
					}
					gctx.edges(ks)[ks] = struct{}{}
				}
				*ea = append(*ea, e)
			}
		}
	}
}

func (m *Map) CreateEdge(eid *EdgeID, refctx *RefContext, c *compiler) ([]*Edge, error) {
	return m.createEdgeMode(eid, refctx, c, false)
}

func (m *Map) createEdgeForCompile(eid *EdgeID, refctx *RefContext, c *compiler) ([]*Edge, error) {
	return m.createEdgeMode(eid, refctx, c, true)
}

func (m *Map) createEdgeMode(eid *EdgeID, refctx *RefContext, c *compiler, indexed bool) ([]*Edge, error) {
	if c != nil && c.stopped() {
		return nil, nil
	}
	var ea []*Edge
	var gctx *globContext
	if refctx != nil && refctx.Key.HasGlob() && c != nil {
		gctx = c.ensureGlobContext(refctx)
	}
	err := m.createEdge(eid, refctx, gctx, c, indexed, &ea)
	if len(ea) > 0 && c != nil && len(c.globRefContextStack) == 0 {
		for _, gctx2 := range c.globContexts() {
			if c.stopped() {
				return nil, nil
			}
			old := c.lazyGlobBeingApplied
			c.lazyGlobBeingApplied = true
			c.compileKey(gctx2.refctx)
			c.lazyGlobBeingApplied = old
		}
	}
	return ea, err
}

func (m *Map) createEdge(eid *EdgeID, refctx *RefContext, gctx *globContext, c *compiler, indexed bool, ea *[]*Edge) error {
	if c != nil && c.stopped() {
		return nil
	}
	if ParentEdge(m) != nil {
		return d2parser.Errorf(refctx.Edge, "cannot create edge inside edge")
	}

	eid, m, common, err := eid.resolve(m)
	if err != nil {
		return d2parser.Errorf(refctx.Edge, err.Error())
	}
	if len(common) > 0 {
		commonKP := d2ast.MakeKeyPathString(common)
		lastMatch := 0
		for i, el := range commonKP.Path {
			for j := lastMatch; j < len(refctx.Edge.Src.Path); j++ {
				realEl := refctx.Edge.Src.Path[j]
				if el.ScalarString() == realEl.ScalarString() {
					commonKP.Path[i] = realEl
					lastMatch += j + 1
				}
			}
		}
		var ctx *RefContext
		if eid.HasEdgeEndpoint() {
			// A branch between two connections has no shape endpoint to
			// introduce its shared scope. Retain its spelling and source
			// reference even if both hosts are declared later.
			for i, part := range common {
				commonKP.Path[i] = d2ast.MakeValueBox(part).StringBox()
			}
			if eid.SrcEdge != nil && eid.DstEdge != nil {
				ctx = refctx
			}
		}
		// A shared literal prefix of two wildcard endpoints is still
		// part of the selector. A literal endpoint can declare its scope.
		createScope := !refctx.Edge.Src.HasGlob() || !refctx.Edge.Dst.HasGlob()
		fa, err := m.ensureFieldMode(commonKP, ctx, createScope, c, indexed)
		if err != nil {
			return err
		}
		for _, f := range fa {
			if c != nil && c.stopped() {
				return nil
			}
			if _, ok := f.Composite.(*Array); ok {
				return d2parser.Errorf(refctx.Edge.Src, "cannot index into array")
			}
			if f.Map() == nil {
				if !createScope && boardBase(f) == nil {
					continue
				}
				c.openFieldMap(f)
			}
			err = f.Map().createEdge(eid, refctx, gctx, c, indexed, ea)
			if c != nil && len(f.References) == 0 {
				// The edge failed, or its globs matched nothing.
				c.unreferencedFields = true
			}
			if err != nil {
				return err
			}
		}
		return nil
	}

	if err := checkEdgeKeyword(refctx.Edge.Src, eid.SrcPath); err != nil {
		return err
	}
	if err := checkEdgeKeyword(refctx.Edge.Dst, eid.DstPath); err != nil {
		return err
	}

	if eid.HasEdgeEndpoint() {
		return m.createBranch(eid, refctx, gctx, c, indexed, ea)
	}

	srcFA, err := refctx.ScopeMap.ensureFieldMode(refctx.Edge.Src, refctx, true, c, indexed)
	if err != nil {
		return err
	}
	dstFA, err := refctx.ScopeMap.ensureFieldMode(refctx.Edge.Dst, refctx, true, c, indexed)
	if err != nil {
		return err
	}

	for _, src := range srcFA {
		for _, dst := range dstFA {
			if c != nil && c.stopped() {
				return nil
			}
			if c != nil && (refctx.Edge.Src.HasGlob() || refctx.Edge.Dst.HasGlob()) && !c.reserveEdgeExpansion(refctx.Edge, gctx, src, dst, false) {
				return nil
			}
			if (refctx.Edge.Src.HasGlob() || refctx.Edge.Dst.HasGlob()) && (src == dst || ParentBoard(src) != ParentBoard(dst)) {
				// Globs make neither self edges nor edges between boards: one
				// over boards, as in scenarios.*.x -> scenarios.*.y, connects
				// the objects it matches within each board.
				continue
			}

			if refctx.Edge.Src.HasMultiGlob() {
				// If src has a double glob we only select leafs, those without children.
				if c.IsContainer(src.Map()) {
					continue
				}
				if c.stopped() {
					return nil
				}
				if NodeBoardKind(src) != "" {
					continue
				}
			}
			if refctx.Edge.Dst.HasMultiGlob() {
				// If dst has a double glob we only select leafs, those without children.
				if c.IsContainer(dst.Map()) {
					continue
				}
				if c.stopped() {
					return nil
				}
				if NodeBoardKind(dst) != "" {
					continue
				}
			}

			eid2 := eid.Copy()
			eid2.SrcPath = RelIDA(m, src)
			eid2.DstPath = RelIDA(m, dst)

			es, err := m.createEdge2(eid2, refctx, gctx, c, indexed, src, dst)
			if err != nil {
				return err
			}
			for _, e := range es {
				*ea = append(*ea, e)
			}
		}
	}
	return nil
}

func (m *Map) createEdge2(eid *EdgeID, refctx *RefContext, gctx *globContext, c *compiler, indexed bool, src, dst *Field) ([]*Edge, error) {
	if NodeBoardKind(src) != "" {
		return nil, d2parser.Errorf(refctx.Edge.Src, "cannot create edges between boards")
	}
	if NodeBoardKind(dst) != "" {
		return nil, d2parser.Errorf(refctx.Edge.Dst, "cannot create edges between boards")
	}
	if ParentBoard(src) != ParentBoard(dst) {
		return nil, d2parser.Errorf(refctx.Edge, "cannot create edges between boards")
	}

	eid, m, common, err := eid.resolve(m)
	if err != nil {
		return nil, d2parser.Errorf(refctx.Edge, err.Error())
	}
	if len(common) > 0 {
		commonKP := d2ast.MakeKeyPathString(common)
		lastMatch := 0
		for i, el := range commonKP.Path {
			for j := lastMatch; j < len(refctx.Edge.Src.Path); j++ {
				realEl := refctx.Edge.Src.Path[j]
				if el.ScalarString() == realEl.ScalarString() {
					commonKP.Path[i] = realEl
					lastMatch += j + 1
				}
			}
		}
		fa, err := m.ensureFieldMode(commonKP, nil, true, c, indexed)
		if err != nil {
			return nil, err
		}
		var edges []*Edge
		for _, f := range fa {
			if _, ok := f.Composite.(*Array); ok {
				return nil, d2parser.Errorf(refctx.Edge.Src, "cannot index into array")
			}
			if f.Map() == nil {
				c.openFieldMap(f)
			}
			edges2, err := f.Map().createEdge2(eid, refctx, gctx, c, indexed, src, dst)
			if err != nil {
				return nil, err
			}
			edges = append(edges, edges2...)
		}
		return edges, nil
	}

	return m.insertEdge(eid, refctx, gctx, c, indexed)
}

func (m *Map) insertEdge(eid *EdgeID, refctx *RefContext, gctx *globContext, c *compiler, indexed bool) ([]*Edge, error) {
	index := 0
	if indexed {
		// Both callers have already resolved parent steps and common scope.
		// Appending a message should not copy and scan every earlier message.
		m.ensureEdgeIndex()
		index = m.edgeIndex[makeEdgeIndexKey(eid)].next
	} else {
		eid.Index = nil
		eid.Glob = true
		for _, existing := range m.GetEdges(eid, nil, nil) {
			if i := existing.ID.Index; i != nil {
				index = max(index, *i+1)
			}
		}
	}
	eid.Index = &index
	eid.Glob = false
	e := &Edge{parent: m, ID: eid}
	e.appendReference(&EdgeReference{
		context:       refctx,
		dueToGlob:     len(c.globRefContextStack) > 0,
		dueToLazyGlob: c.lazyGlobBeingApplied,
	})

	if gctx != nil {
		// We only ever want to create one of the edge per glob so we filter without the edge index.
		e2 := e.Copy(e.Parent()).(*Edge)
		e2.ID = e2.ID.Copy()
		e2.ID.Index = nil
		ks := gctx.appliedKey(e2)
		if _, ok := gctx.edges(ks)[ks]; ok {
			return nil, nil
		}
		gctx.edges(ks)[ks] = struct{}{}
	}

	m.appendEdge(e)

	return []*Edge{e}, nil
}

func (s *Scalar) AST() d2ast.Node {
	return s.Value
}

func (f *Field) AST() d2ast.Node {
	k := &d2ast.Key{
		Key: &d2ast.KeyPath{
			Path: []*d2ast.StringBox{
				d2ast.MakeValueBox(f.Name).StringBox(),
			},
		},
	}

	if f.primary != nil {
		value := d2ast.MakeValueBox(f.primary.AST().(d2ast.Value))
		// A standalone block belongs in Value, as in the parsed AST. The
		// formatter uses its key context there to keep grid maps untagged.
		if value.BlockString != nil && f.Composite == nil {
			k.Value = value
		} else {
			k.Primary = value.ScalarBox()
		}
	}
	if f.Composite != nil {
		value := f.Composite.AST().(d2ast.Value)
		if m, ok := value.(*d2ast.Map); ok {
			path := m.Range.Path
			// Treat it as multi-line, but not file-map (line 0)
			m.Range = d2ast.MakeRange(",1:0:0-2:0:0")
			m.Range.Path = path
		}
		k.Value = d2ast.MakeValueBox(value)
	}

	return k
}

// A flattened board can be compiled again by the editor. Quoted property names
// and the parent marker must still refer to shapes in its edge endpoints.
func edgeEndpointAST(path []d2ast.String) *d2ast.KeyPath {
	kp := &d2ast.KeyPath{}
	for _, part := range path {
		name := part.ScalarString()
		if !part.IsUnquoted() {
			_, keyword := d2ast.ReservedKeywords[strings.ToLower(name)]
			if keyword || name == "_" {
				kp.Path = append(kp.Path, d2ast.MakeValueBox(part).StringBox())
				continue
			}
		}
		part = d2ast.RawString(name, true)
		kp.Path = append(kp.Path, d2ast.MakeValueBox(part).StringBox())
	}
	return kp
}

func (eid *EdgeID) AST() *d2ast.Edge {
	edge := &d2ast.Edge{Src: endpointAST(eid.SrcPath, eid.SrcEdge), Dst: endpointAST(eid.DstPath, eid.DstEdge)}
	if eid.SrcArrow {
		edge.SrcArrow = "<"
	}
	if eid.DstArrow {
		edge.DstArrow = ">"
	}
	return edge
}

func (e *Edge) AST() d2ast.Node {
	k := &d2ast.Key{Edges: []*d2ast.Edge{e.ID.AST()}}

	if e.primary != nil {
		k.Primary = d2ast.MakeValueBox(e.primary.AST().(d2ast.Value)).ScalarBox()
	}
	if e.map_ != nil {
		k.Value = d2ast.MakeValueBox(e.map_.AST().(*d2ast.Map))
	}

	return k
}

func (e *Edge) IDString() d2ast.String {
	ast := e.AST().(*d2ast.Key)
	if e.ID.Index != nil {
		ast.EdgeIndex = &d2ast.EdgeIndex{
			Int: e.ID.Index,
		}
	}
	ast.Primary = d2ast.ScalarBox{}
	ast.Value = d2ast.ValueBox{}
	formatted := d2format.Format(ast)
	return d2ast.FlatUnquotedString(formatted)
}

func (a *Array) AST() d2ast.Node {
	if a == nil {
		return nil
	}
	astArray := &d2ast.Array{}
	for _, av := range a.Values {
		astArray.Nodes = append(astArray.Nodes, d2ast.MakeArrayNodeBox(av.AST().(d2ast.ArrayNode)))
	}
	return astArray
}

func (m *Map) AST() d2ast.Node {
	if m == nil {
		return nil
	}
	astMap := &d2ast.Map{
		Range: d2ast.MakeRange(",0:0:0-1:0:0"),
	}
	if m.parent != nil && NodeBoardKind(m) != "" {
		f, ok := m.parent.(*Field)
		if ok {
			astMap.Range.Path = f.Name.GetRange().Path
		}
	}
	for _, f := range m.Fields {
		astMap.Nodes = append(astMap.Nodes, d2ast.MakeMapNodeBox(f.AST().(d2ast.MapNode)))
	}
	var ordinals flattenedOrdinals
	for _, e := range m.Edges {
		k := e.AST().(*d2ast.Key)
		if e.ID.HasEdgeEndpoint() {
			if ordinals == nil {
				ordinals = make(flattenedOrdinals)
			}
			ordinals.rewrite(m, e.ID.SrcEdge, k.Edges[0].Src)
			ordinals.rewrite(m, e.ID.DstEdge, k.Edges[0].Dst)
		}
		astMap.Nodes = append(astMap.Nodes, d2ast.MakeMapNodeBox(k))
	}
	return astMap
}

func (m *Map) appendFieldReferences(i int, kp *d2ast.KeyPath, refctx *RefContext, c *compiler) {
	if kp.Edge != nil {
		return
	}
	sb := kp.Path[i]
	f := m.GetField(sb.Unbox())
	if f == nil {
		return
	}

	f.appendReference(&FieldReference{
		String:        sb.Unbox(),
		KeyPath:       kp,
		context:       refctx,
		dueToGlob:     len(c.globRefContextStack) > 0,
		dueToLazyGlob: c.lazyGlobBeingApplied,
		implicit:      c.currentImplicit(m),
	})
	if i+1 == len(kp.Path) {
		return
	}
	if f.Map() != nil {
		f.Map().appendFieldReferences(i+1, kp, refctx, c)
	}
}

func RootMap(m *Map) *Map {
	if m.Root() {
		return m
	}
	return RootMap(ParentMap(m))
}

func ParentMap(n Node) *Map {
	for {
		n = n.Parent()
		if n == nil {
			return nil
		}
		if m, ok := n.(*Map); ok {
			return m
		}
	}
}

func ParentField(n Node) *Field {
	for {
		n = n.Parent()
		if n == nil {
			return nil
		}
		if f, ok := n.(*Field); ok {
			return f
		}
	}
}

func IsVar(n Node) bool {
	for {
		if n == nil {
			return false
		}
		if NodeBoardKind(n) != "" {
			return false
		}
		if f, ok := n.(*Field); ok && d2ast.Keyword(f.Name) == "vars" {
			return true
		}
		if n == (*Map)(nil) {
			return false
		}
		n = n.Parent()
	}
}

// The immediate entries in vars are variable names. Their composite values
// can be read as data or used as diagram templates. The configuration and
// legend are interpreted by their own compilers.
func (m *Map) inVariableData() bool {
	var child *Field
	for f := ParentField(m); f != nil; f = ParentField(f) {
		if d2ast.Keyword(f.Name) == "vars" {
			if child != nil && child.Name != nil {
				name := child.Name.ScalarString()
				return !strings.EqualFold(name, "d2-config") && !strings.EqualFold(name, "d2-legend")
			}
			return true
		}
		if NodeBoardKind(f) != "" {
			break
		}
		child = f
	}
	return false
}

func ParentBoard(n Node) Node {
	for {
		n = n.Parent()
		if n == nil {
			return nil
		}
		if NodeBoardKind(n) != "" {
			return n
		}
	}
}

func ParentEdge(n Node) *Edge {
	for {
		n = n.Parent()
		if n == nil {
			return nil
		}
		if e, ok := n.(*Edge); ok {
			return e
		}
	}
}

func (c *compiler) inSequenceDiagram(n Node) bool {
	for cur := n; cur != nil; cur = cur.Parent() {
		f, ok := cur.(*Field)
		if !ok {
			continue
		}
		switch c.sequenceShapeValue(f.Map(), false) {
		case d2target.ShapeSequenceDiagram, d2target.ShapeSequenceDiagramV2:
			return true
		}
		if NodeBoardKind(f) != "" {
			return false
		}
	}
	return false
}

// ParentShape returns the canonical name of the shape of the nearest field
// containing n that sets one (see d2target.CanonicalShape).
func ParentShape(n Node) string {
	for {
		f, ok := n.(*Field)
		if ok {
			if f.Map() != nil {
				shapef := f.Map().GetField(d2ast.FlatUnquotedString("shape"))
				if shapef != nil && shapef.Primary() != nil {
					return d2target.CanonicalShape(shapef.Primary().Value.ScalarString())
				}
			}
		}
		n = n.Parent()
		if n == nil {
			return ""
		}
	}
}

func countUnderscores(p []d2ast.String) int {
	for i, el := range p {
		if el.ScalarString() != "_" || !el.IsUnquoted() {
			return i
		}
	}
	return 0
}

// checkEdgeKeyword reports a reserved keyword in path, the path that resolve
// made of an edge endpoint's key kp.
func checkEdgeKeyword(kp *d2ast.KeyPath, path []d2ast.String) error {
	ij := findProhibitedEdgeKeyword(path...)
	if ij == -1 {
		return nil
	}
	// resolve only changes the front of a path (it drops underscores and a
	// common prefix and adds the names of enclosing fields), so path ends as
	// kp does.
	var n d2ast.Node = kp
	if k := len(kp.Path) - len(path) + ij; k >= 0 {
		n = kp.Path[k].Unbox()
	}
	if keyword := d2ast.Keyword(path[ij]); keyword == "annotation" || keyword == "layout" {
		// Existing diagrams may use names that became reserved later.
		return d2parser.Errorf(n, fmt.Sprintf(`reserved keywords are prohibited in edges. If %q is the name of a shape here, quote it`, keyword))
	}
	return d2parser.Errorf(n, "reserved keywords are prohibited in edges")
}

func findProhibitedEdgeKeyword(ida ...d2ast.String) int {
	for i := range ida {
		keyword := d2ast.Keyword(ida[i])
		if _, ok := d2ast.SimpleReservedKeywords[keyword]; ok {
			return i
		}
		if _, ok := d2ast.ReservedKeywordHolders[keyword]; ok {
			return i
		}
	}
	return -1
}

func parentRef(n Node) Reference {
	f := ParentField(n)
	if f != nil {
		return f.LastRef()
	}
	e := ParentEdge(n)
	if e != nil {
		return e.LastRef()
	}
	return nil
}

func parentPrimaryRef(n Node) Reference {
	f := ParentField(n)
	if f != nil {
		return f.LastPrimaryRef()
	}
	e := ParentEdge(n)
	if e != nil {
		return e.LastPrimaryRef()
	}
	return nil
}

func parentPrimaryKey(n Node) *d2ast.Key {
	f := ParentField(n)
	if f != nil {
		return f.LastPrimaryKey()
	}
	e := ParentEdge(n)
	if e != nil {
		return e.LastPrimaryKey()
	}
	return nil
}

// BoardIDA returns the absolute path to n from the nearest board root.
func BoardIDA(n Node) (ida []d2ast.String) {
	ida, _ = boardIDA(n)
	return ida
}

// boardIDA returns BoardIDA(n) and the field of the board it is relative to,
// which is n itself if n is a board.
func boardIDA(n Node) (ida []d2ast.String, board *Field) {
	for {
		switch n := n.(type) {
		case *Field:
			if n.Root() || NodeBoardKind(n) != "" {
				reverseIDA(ida)
				return ida, n
			}
			ida = append(ida, n.Name)
		case *Edge:
			ida = append(ida, n.IDString())
		}
		n = n.Parent()
		if n == nil {
			reverseIDA(ida)
			return ida, nil
		}
	}
}

// appliedKey is the key under which g records that it has applied to n, a
// *Field or *Edge or the *Map of one. A triple glob uses IDA. Any other glob
// uses BoardIDA inside the board of its scope map: the scenario or step for a
// copy of a glob, and for a glob written in the map of a board's layers,
// scenarios or steps, and its copies, the board that holds that map. A copy in
// a scenario or step so recognizes the inherited copies of what it applied
// to. A board itself, and anything in another board, gets an absolute key (see
// fields): BoardIDA is empty for every board and repeats across boards.
func (g *globContext) appliedKey(n Node) string {
	if g.refctx.Key.HasTripleGlob() {
		return d2format.FormatKeyPath(IDA(n))
	}
	if m, ok := n.(*Map); ok {
		n = m.Parent()
	}
	scope := g.refctx.ScopeMap
	if g.boardGroup {
		// The copy of such a glob in a board shares what has been applied
		// with the glob, which is declared outside the boards.
		scope = g.root.refctx.ScopeMap
	}
	ida, board := boardIDA(n)
	if board == n {
		return absoluteAppliedKey(n)
	}
	if scope != nil {
		if _, scopeBoard := boardIDA(scope); board != scopeBoard {
			return absoluteAppliedKey(n)
		}
	}
	return d2format.FormatKeyPath(ida)
}

// absoluteAppliedKey is IDA(n) behind a dot, which FormatKeyPath never writes
// first, so it never equals a BoardIDA or IDA key.
func absoluteAppliedKey(n Node) string {
	return "." + d2format.FormatKeyPath(IDA(n))
}

// isAbsoluteAppliedKey reports whether k was made by absoluteAppliedKey.
func isAbsoluteAppliedKey(k string) bool {
	return strings.HasPrefix(k, ".")
}

// treeRoot returns the root of the tree n is in. An import compiled for a
// glob's value, as in *: @x, is a tree of its own until it is attached.
func treeRoot(n Node) Node {
	for {
		p := n.Parent()
		if m, ok := p.(*Map); p == nil || (ok && m == nil) {
			return n
		}
		n = p
	}
}

// isBoardGroup reports whether m is the map of a board's layers, scenarios or
// steps.
func isBoardGroup(m *Map) bool {
	if m == nil {
		return false
	}
	f, ok := m.parent.(*Field)
	if !ok {
		return false
	}
	_, group := d2ast.BoardKeywords[d2ast.Keyword(f.Name)]
	return group && NodeBoardKind(ParentMap(f)) != ""
}

// inheritApplications runs as scenario or step f is made a copy of board
// base. Each glob has applied in f to the copies of what it applied to in
// base, and to f itself if it applied to base. This copies the absolute keys
// (see fields) under base to f, as for steps.*.x or * in steps: {*: {...}},
// and a triple glob's keys, which are all absolute. Keys relative to a board
// come with the board's own copies of the globs (see boardGlob and stepGlobs).
func (c *compiler) inheritApplications(base *Map, f *Field) {
	from, to := absoluteAppliedKey(base), absoluteAppliedKey(f)
	tripleFrom, tripleTo := d2format.FormatKeyPath(IDA(base)), d2format.FormatKeyPath(IDA(f))
	seen := make(map[*globContext]struct{})
	for _, globs := range c.globContextStack {
		for _, g := range globs {
			if _, ok := seen[g.root]; ok {
				continue
			}
			seen[g.root] = struct{}{}
			applied, from, to := g.root, from, to
			if g.refctx.Key.HasTripleGlob() {
				// A triple glob keys everything by IDA, in the set its copies
				// share (see boardGlob).
				applied, from, to = g, tripleFrom, tripleTo
			}
			// Absolute keys are the root's (see fields).
			for _, k := range inheritedKeys(applied.appliedFields, from, to) {
				applied.appliedFields[k] = struct{}{}
			}
			for _, k := range inheritedKeys(applied.appliedEdges, from, to) {
				applied.appliedEdges[k] = struct{}{}
			}
		}
	}
}

// inheritedKeys returns key from and the keys under it in applied, moved to
// key to.
func inheritedKeys(applied map[string]struct{}, from, to string) []string {
	var inherited []string
	prefix := from + "."
	for k := range applied {
		if k == from {
			inherited = append(inherited, to)
		} else if strings.HasPrefix(k, prefix) && !startsInBoardGroup(k[len(prefix):]) {
			inherited = append(inherited, to+k[len(from):])
		}
	}
	return inherited
}

// startsInBoardGroup reports whether a path from a board root starts in the
// board's layers, scenarios or steps, which a copy of the board leaves out.
// FormatKeyPath writes keywords in lower case.
func startsInBoardGroup(rel string) bool {
	for keyword := range d2ast.BoardKeywords {
		if rel == keyword || strings.HasPrefix(rel, keyword+".") {
			return true
		}
	}
	return false
}

// inheritsApplication reports whether g has applied to the board that
// scenario or step f, which has no map yet, is about to be made a copy of.
func (g *globContext) inheritsApplication(f *Field) bool {
	if f.Map() != nil {
		return false
	}
	base := boardBase(f)
	if base == nil {
		return false
	}
	k := g.appliedKey(base)
	_, ok := g.fields(k)[k]
	return ok
}

// IDA returns the absolute path to n.
func IDA(n Node) (ida []d2ast.String) {
	for {
		switch n := n.(type) {
		case *Field:
			ida = append(ida, n.Name)
			if n.Root() {
				reverseIDA(ida)
				return ida
			}
		case *Edge:
			ida = append(ida, n.IDString())
		}
		n = n.Parent()
		if n == nil {
			reverseIDA(ida)
			return ida
		}
	}
}

// RelIDA returns the path to n relative to p.
func RelIDA(p, n Node) (ida []d2ast.String) {
	for {
		switch n := n.(type) {
		case *Field:
			ida = append(ida, n.Name)
			if n.Root() {
				reverseIDA(ida)
				return ida
			}
		case *Edge:
			ida = append(ida, d2ast.FlatUnquotedString(n.String()))
		}
		n = n.Parent()
		f, fok := n.(*Field)
		e, eok := n.(*Edge)
		if n == nil || (fok && (f.Root() || f == p || f.Composite == p)) || (eok && (e == p || e.map_ == p)) {
			reverseIDA(ida)
			return ida
		}
	}
}

func reverseIDA[T any](slice []T) {
	for i := 0; i < len(slice)/2; i++ {
		tmp := slice[i]
		slice[i] = slice[len(slice)-i-1]
		slice[len(slice)-i-1] = tmp
	}
}

func (f *Field) Equal(n2 Node) bool {
	f2 := n2.(*Field)

	if f.Name != f2.Name {
		return false
	}
	if !f.primary.Equal(f2.primary) {
		return false
	}
	if !f.Composite.Equal(f2.Composite) {
		return false
	}
	return true
}

func (e *Edge) Equal(n2 Node) bool {
	e2 := n2.(*Edge)

	if !e.ID.Match(e2.ID) {
		return false
	}
	if !e.primary.Equal(e2.primary) {
		return false
	}
	if !e.map_.Equal(e2.map_) {
		return false
	}
	return true
}

func (a *Array) Equal(n2 Node) bool {
	a2 := n2.(*Array)

	if len(a.Values) != len(a2.Values) {
		return false
	}

	for i := range a.Values {
		if !a.Values[i].Equal(a2.Values[i]) {
			return false
		}
	}

	return true
}

func (m *Map) Equal(n2 Node) bool {
	m2 := n2.(*Map)

	if len(m.Fields) != len(m2.Fields) {
		return false
	}
	if len(m.Edges) != len(m2.Edges) {
		return false
	}

	for i := range m.Fields {
		if !m.Fields[i].Equal(m2.Fields[i]) {
			return false
		}
	}
	for i := range m.Edges {
		if !m.Edges[i].Equal(m2.Edges[i]) {
			return false
		}
	}

	return true
}

func (m *Map) InClass(key *d2ast.Key) bool {
	if key == nil {
		return false
	}
	classes := m.Map().GetField(d2ast.FlatUnquotedString("classes"))
	if classes == nil || classes.Map() == nil {
		return false
	}

	for _, class := range classes.Map().Fields {
		if mapHasKeyRef(class.Map(), key) {
			return true
		}
	}
	return false
}

func mapHasKeyRef(m *Map, key *d2ast.Key) bool {
	if m == nil {
		return false
	}
	for _, f := range m.Fields {
		for _, ref := range f.References {
			if ref.context.Key == key {
				return true
			}
		}
		if mapHasKeyRef(f.Map(), key) {
			return true
		}
	}
	for _, e := range m.Edges {
		for _, ref := range e.References {
			if ref.context.Key == key {
				return true
			}
		}
		if mapHasKeyRef(e.Map(), key) {
			return true
		}
	}
	return false
}

func (m *Map) IsClass() bool {
	parentBoard := ParentBoard(m)
	if parentBoard.Map() == nil {
		return false
	}
	classes := parentBoard.Map().GetField(d2ast.FlatUnquotedString("classes"))
	if classes == nil || classes.Map() == nil {
		return false
	}

	for _, class := range classes.Map().Fields {
		if class.Map() == m {
			return true
		}
	}
	return false
}

func (m *Map) FindBoardRoot(path []string) *Map {
	if m == nil {
		return nil
	}
	if len(path) == 0 {
		return m
	}

	layersf := m.GetField(d2ast.FlatUnquotedString("layers"))
	scenariosf := m.GetField(d2ast.FlatUnquotedString("scenarios"))
	stepsf := m.GetField(d2ast.FlatUnquotedString("steps"))

	if layersf != nil && layersf.Map() != nil {
		for _, f := range layersf.Map().Fields {
			if f.Name.ScalarString() == path[0] {
				if len(path) == 1 {
					return f.Map()
				}
				return f.Map().FindBoardRoot(path[1:])
			}
		}
	}

	if scenariosf != nil && scenariosf.Map() != nil {
		for _, f := range scenariosf.Map().Fields {
			if f.Name.ScalarString() == path[0] {
				if len(path) == 1 {
					return f.Map()
				}
				return f.Map().FindBoardRoot(path[1:])
			}
		}
	}

	if stepsf != nil && stepsf.Map() != nil {
		for _, f := range stepsf.Map().Fields {
			if f.Name.ScalarString() == path[0] {
				if len(path) == 1 {
					return f.Map()
				}
				return f.Map().FindBoardRoot(path[1:])
			}
		}
	}

	return nil
}
