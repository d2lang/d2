package d2oracle

import (
	"errors"
	"slices"
	"strings"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
)

// Variable substitutions and spreads refer to the same template AST. A write
// to a template declaration would modify every occurrence of the message.
func variableSequenceMessage(edge *d2graph.Edge) bool {
	for _, ref := range edge.References {
		if ref.IsVar && ref.MapKey.EdgeIndex == nil {
			return true
		}
	}
	return false
}

func localSequenceDeclaration(edge *d2graph.Edge, ast *d2ast.Map) bool {
	if len(edge.References) != 1 {
		return false
	}
	r := edge.References[0]
	return r.ScopeAST == ast && r.MapKey.Range.Path == ast.Range.Path && !r.IsVar &&
		r.MapKey.EdgeIndex == nil && len(r.MapKey.Edges) == 1 && !r.MapKey.HasGlob()
}

// Set and reset only this materialized message, even if its source is a chain,
// a glob, an imported map, or an inherited board. Keeping the override at the
// board scope also avoids writing to a shared template.
func writeSequenceOverride(ast *d2ast.Map, edge *d2graph.Edge, change *d2ast.Key) {
	key := *edge.SequenceKey
	key.EdgeIndex = &d2ast.EdgeIndex{Int: go2.Pointer(*key.EdgeIndex.Int)}
	key.EdgeKey, key.Value = change.EdgeKey, change.Value
	if change.EdgeKey != nil && change.Value.Null != nil {
		// A flat indexed key with a null value deletes the whole edge in D2.
		key.EdgeKey = nil
		key.Value = d2ast.MakeValueBox(&d2ast.Map{
			Range: d2ast.MakeRange(",1:0:0-1:0:0"),
			Nodes: []d2ast.MapNodeBox{{MapKey: &d2ast.Key{Key: change.EdgeKey, Value: change.Value}}},
		})
		appendMapKey(ast, &key)
		return
	}
	writeConnectionOverride(ast, &key)
}

// A repeated edit can replace the last local assignment in place.
func writeConnectionOverride(ast *d2ast.Map, key *d2ast.Key) {
	if key.Value.Null == nil && len(ast.Nodes) > 0 {
		last := ast.Nodes[len(ast.Nodes)-1].MapKey
		if last != nil && len(last.Edges) == 1 && last.EdgeIndex != nil && last.EdgeIndex.Int != nil &&
			*last.EdgeIndex.Int == *key.EdgeIndex.Int && last.SameEdgeFamily(key) &&
			last.EdgeKey.EqualFold(key.EdgeKey) {
			last.SetScalar(key.Value.ScalarBox())
			return
		}
	}
	appendMapKey(ast, key)
}

func deleteSequenceMessage(g *d2graph.Graph, ast *d2ast.Map, edge *d2graph.Edge, key *d2ast.Key) {
	key.Value = d2ast.MakeValueBox(&d2ast.Null{})
	// A reset applies to one field, including inherited styles and values
	// supplied by wildcard setters.
	if key.EdgeKey != nil || sparseEdgeFamily(g.Root, key) {
		writeSequenceOverride(ast, edge, key)
		return
	}
	for _, ref := range edge.References {
		if ref.MapKey.EdgeIndex == nil && (ref.IsVar || ref.ScopeAST != ast || ref.MapKey.Range.Path != ast.Range.Path ||
			ref.Edge.Src.HasGlob() || ref.Edge.Dst.HasGlob()) {
			writeSequenceOverride(ast, edge, key)
			return
		}
	}

	// The declaration can be physically removed. Preserve implicit endpoints,
	// and only shift explicit references in this source scope's index family.
	var removed []*d2ast.Edge
	for _, ref := range edge.References {
		removed = append(removed, ref.Edge)
	}
	for i := len(edge.References) - 1; i >= 0; i-- {
		ref := edge.References[i]
		if ref.ScopeAST != ast || ref.IsVar || ref.Edge.Src.HasGlob() || ref.Edge.Dst.HasGlob() ||
			ref.MapKey.EdgeIndex != nil && ref.MapKey.EdgeIndex.Glob {
			continue
		}
		if ref.MapKey.EdgeIndex == nil {
			if !hasOtherReference(edge.Src, removed) {
				ensureNode(g, removed, ref.ScopeObj, ref.Scope, ref.MapKey, ref.Edge.Src, true)
			}
			if !hasOtherReference(edge.Dst, removed) {
				ensureNode(g, removed, ref.ScopeObj, ref.Scope, ref.MapKey, ref.Edge.Dst, false)
			}
		}
		deleteEdge(g, ref.Scope, ref.MapKey, ref.MapKeyEdgeIndex)
	}
	shiftSequenceReferences(g, ast, edge.SequenceKey, *edge.SequenceKey.EdgeIndex.Int+1, -1, edge)
}

func shiftSequenceReferences(g *d2graph.Graph, ast *d2ast.Map, family *d2ast.Key, from, delta int, except *d2graph.Edge) {
	for _, sibling := range g.Edges {
		k := sibling.SequenceKey
		if sibling == except || k == nil || *k.EdgeIndex.Int < from || !k.SameEdgeFamily(family) {
			continue
		}
		for _, ref := range sibling.References {
			index := ref.MapKey.EdgeIndex
			if ref.ScopeAST == ast && !ref.IsVar && !ref.MapKey.HasGlob() && index != nil && index.Int != nil && *index.Int == *k.EdgeIndex.Int {
				*index.Int += delta
			}
		}
	}
}

// The source path can have a frame prefix (f.a), parent prefix (_.a), or be
// local (a). Replace just the participant portion, preserving that spelling.
func sequenceReconnectPath(path *d2ast.KeyPath, old, next *d2graph.Object) *d2ast.KeyPath {
	if next == nil {
		return path
	}
	oldKey, _ := d2parser.ParseKey(old.AbsID())
	newKey, _ := d2parser.ParseKey(next.AbsID())
	diagram := old.OuterSequenceDiagram()
	if diagram != nil && diagram == next.OuterSequenceDiagram() && diagram.Parent != nil {
		prefix, _ := d2parser.ParseKey(diagram.AbsID())
		oldKey.Path = oldKey.Path[len(prefix.Path):]
		newKey.Path = newKey.Path[len(prefix.Path):]
	}
	return replaceSequencePath(path, oldKey, newKey)
}

func replaceSequencePath(path, oldKey, newKey *d2ast.KeyPath) *d2ast.KeyPath {
	// Keep the authored qualification, such as a frame prefix or leading
	// underscores. For an implicit actor prefix, navigate from that actor
	// to the new participant or activation.
	n := matchingSequenceSuffix(path, oldKey)
	base := oldKey.Path[:len(oldKey.Path)-n]
	return &d2ast.KeyPath{Path: relativePath(path.Path[:len(path.Path)-n], base, newKey)}
}

// Compare identifier values so a quoted keyword and its graph object share
// a scope. Always retain the final component when targeting an ancestor.
func relativePath(prefix, base []*d2ast.StringBox, newKey *d2ast.KeyPath) []*d2ast.StringBox {
	common := 0
	for common < len(base) && common < len(newKey.Path)-1 &&
		strings.EqualFold(base[common].Unbox().ScalarString(), newKey.Path[common].Unbox().ScalarString()) {
		common++
	}
	out := slices.Clone(prefix)
	for i := common; i < len(base); i++ {
		out = append(out, d2ast.MakeValueBox(d2ast.FlatUnquotedString("_")).StringBox())
	}
	return append(out, newKey.Path[common:]...)
}

func matchingSequenceSuffix(a, b *d2ast.KeyPath) int {
	n := 0
	for n < len(a.Path) && n < len(b.Path) && strings.EqualFold(a.Path[len(a.Path)-n-1].Unbox().ScalarString(), b.Path[len(b.Path)-n-1].Unbox().ScalarString()) {
		n++
	}
	return n
}

// Indexed overrides may spell an edge in reverse, including a symmetric
// arrow. Keep that spelling when reconnecting its endpoints.
func reversedEdgeReference(e *d2ast.Edge, edge *d2graph.Edge) bool {
	reversed := (e.SrcArrow != "") != edge.SrcArrow
	if edge.SrcArrow == edge.DstArrow && edge.Src != edge.Dst {
		s, _ := d2parser.ParseKey(edge.Src.AbsID())
		d, _ := d2parser.ParseKey(edge.Dst.AbsID())
		if s != nil && d != nil {
			reversed = matchingSequenceSuffix(e.Src, d)+matchingSequenceSuffix(e.Dst, s) > matchingSequenceSuffix(e.Src, s)+matchingSequenceSuffix(e.Dst, d)
		}
	}
	return reversed
}

func reconnectSequencePaths(e *d2ast.Edge, edge *d2graph.Edge, src, dst *d2graph.Object) {
	if reversedEdgeReference(e, edge) {
		e.Src = sequenceReconnectPath(e.Src, edge.Dst, dst)
		e.Dst = sequenceReconnectPath(e.Dst, edge.Src, src)
	} else {
		e.Src = sequenceReconnectPath(e.Src, edge.Src, src)
		e.Dst = sequenceReconnectPath(e.Dst, edge.Dst, dst)
	}
}

func validateSequenceReconnect(edge *d2graph.Edge, src, dst *d2graph.Object) error {
	for _, node := range []*d2graph.Object{src, dst} {
		if node != nil && (node.OuterSequenceDiagram() != edge.Src.OuterSequenceDiagram() || !node.IsSequenceDiagramActor() && !node.IsSequenceDiagramSpan()) {
			return errors.New("sequence diagram messages must connect actors or spans in the same diagram")
		}
	}
	return nil
}

func shiftSequenceDeltas(deltas map[string]string, g *d2graph.Graph, family *d2ast.Key, from, delta int, except *d2graph.Edge) {
	for _, e := range g.Edges {
		if e == except || e.SequenceKey == nil || e.SourceIndex() < from || !e.SequenceKey.SameEdgeFamily(family) {
			continue
		}
		next := *e.SequenceKey
		next.EdgeIndex = &d2ast.EdgeIndex{Int: go2.Pointer(e.SourceIndex() + delta)}
		deltas[e.AbsID()] = d2format.Format(&next)
	}
}

// Changing a shape or layout also discards options of the previous type,
// including options written as dotted keys.
func replaceAttributeWithOptions(board *d2graph.Graph, boardPath []string, ast *d2ast.Map, change *d2ast.Key) (bool, error) {
	root := board.RootBoard()
	ir, _, err := d2ir.Compile(root.AST, &d2ir.CompileOptions{FS: root.FS})
	if err != nil {
		return true, err
	}
	field := ir.FindBoardRoot(boardPath).GetField(change.Key.IDA()...)
	if field.Map() == nil {
		return false, nil
	}
	inherited := func(ref *d2ir.FieldReference) bool {
		ctx := ref.Context()
		return ctx.ScopeAST != ast || ctx.Key.Range.Path != ast.Range.Path || ref.DueToGlob() || d2ir.IsVar(ctx.ScopeMap) || variableKey(ctx.Key.Key)
	}
	// An option spread can be shared even if the attribute is local. Cleared
	// options have no live references, so replace those with a local reset too.
	shared := func(option *d2ir.Field) bool {
		return slices.ContainsFunc(option.References, inherited)
	}
	if shared(field) || slices.ContainsFunc(field.Map().Fields, shared) ||
		field.Map().HasClearedField("side") || field.Map().HasClearedField("icon") {
		reset := *change
		reset.Value = d2ast.MakeValueBox(&d2ast.Null{})
		appendMapKey(ast, &reset)
		appendMapKey(ast, change)
		return true, nil
	}
	for _, option := range field.Map().Fields {
		for _, ref := range option.References {
			if ref.Primary() {
				deleteFromMap(ref.Context().Scope, ref.Context().Key)
			}
		}
	}
	last := field.LastPrimaryKey()
	for _, ref := range field.References {
		key := ref.Context().Key
		if ref.Primary() && key.Value.Map != nil {
			if key.Primary.Unbox() == nil && key != last {
				deleteFromMap(ref.Context().Scope, key)
			} else {
				key.Value = d2ast.MakeValueBox(key.Primary.Unbox())
				key.Primary = d2ast.ScalarBox{}
			}
		}
	}
	if last == nil {
		appendMapKey(ast, change)
	} else {
		last.SetScalar(change.Value.ScalarBox())
	}
	return true, nil
}

func sharedParticipantScope(obj *d2graph.Object) bool {
	return obj.IsSequenceDiagramBranch() || (obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && (obj.Sequence == nil || !obj.Sequence.Branched))
}

// A new participant written in a frame lives in the diagram. Existing nested
// frames keep their own namespace, including nested branch names.
func sequenceParticipantKey(g *d2graph.Graph, key *d2ast.KeyPath) *d2ast.KeyPath {
	obj := g.Root
	for i, id := range d2graph.Key(key) {
		child, exists := obj.HasChild([]string{id})
		if !exists {
			if sharedParticipantScope(obj) {
				diagram := obj.OuterSequenceDiagram()
				path := append([]*d2ast.StringBox(nil), key.Path[:len(diagram.AbsIDArray())]...)
				return &d2ast.KeyPath{Path: append(path, key.Path[i:]...)}
			}
			break
		}
		obj = child
	}
	return key
}

// An actor moved into a frame can retain its graph ID. Ignore that actor when
// choosing a free destination key, even though the authored path is different.
func sequenceMoveSource(g *d2graph.Graph, key, newKey string) *d2graph.Object {
	next, err := d2parser.ParseKey(newKey)
	if err != nil || sequenceParticipantKey(g, next) == next {
		return nil
	}
	from, err := d2parser.ParseKey(key)
	if err != nil {
		return nil
	}
	obj, _ := g.Root.HasChild(d2graph.Key(from))
	return obj
}

// Unwrapping a frame merges its message index families with its parent's.
// Renumber explicit overrides in declaration order so they still style the
// same messages when a pair of participants also communicates outside it.
func unwrappedMessageIndexes(g *d2graph.Graph, frame *d2graph.Object) map[*d2graph.Edge]int {
	outer := frame.Parent
	if !outer.IsSequenceDiagramGroup() && !outer.IsSequenceDiagramBranch() {
		outer = nil
	}
	var messages []*d2graph.Edge
	for _, edge := range g.Edges {
		// The scope of a message can go on past its frame, as in
		// frame.group.(a -> b)[0], so go by the frame itself.
		if edge.SequenceKey != nil && edge.Src.OuterSequenceDiagram() == frame.OuterSequenceDiagram() {
			if group := edge.GetGroup(); group == frame || group == outer {
				messages = append(messages, edge)
			}
		}
	}
	xsort.StableFunc(messages, func(a, b *d2graph.Edge) int { return slices.Compare(a.SequenceOrder, b.SequenceOrder) })
	type family struct {
		src, dst   *d2graph.Object
		head, tail bool
	}
	counts := make(map[family]int)
	indexes := make(map[*d2graph.Edge]int)
	for _, edge := range messages {
		f := family{edge.Src, edge.Dst, edge.SrcArrow, edge.DstArrow}
		if _, ok := counts[f]; !ok {
			f = family{edge.Dst, edge.Src, edge.DstArrow, edge.SrcArrow}
		}
		indexes[edge] = counts[f]
		counts[f]++
	}
	return indexes
}

func unwrapMessageIndexes(g *d2graph.Graph, ast *d2ast.Map, frame *d2graph.Object) error {
	updates := make(map[*int]int)
	for edge, index := range unwrappedMessageIndexes(g, frame) {
		if index == edge.SourceIndex() {
			continue
		}
		for _, ref := range edge.References {
			idx := ref.MapKey.EdgeIndex
			if idx != nil && idx.Int != nil && !ref.MapKey.HasGlob() {
				if ref.IsVar || ref.ScopeAST != ast || ref.MapKey.Range.Path != ast.Range.Path {
					return OutsideScopeError{}
				}
				updates[idx.Int] = index
			}
		}
	}
	for ptr, index := range updates {
		*ptr = index
	}
	return nil
}

func cascadeSequenceDelete(obj *d2graph.Object) bool {
	return obj.IsSequenceDiagramActor() || obj.IsSequenceDiagramBranch() || (obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && obj.Sequence != nil && obj.Sequence.Branched)
}

func cascadeSequenceDeltas(g *d2graph.Graph, obj *d2graph.Object) map[string]string {
	deltas := make(map[string]string)
	if obj.IsSequenceDiagramActor() {
		// All messages for these endpoint pairs disappear with the actor.
		return deltas
	}
	shifts := make(map[string][]int)
	for _, e := range g.Edges {
		for group := e.GetGroup(); group != nil; group = group.Parent {
			if group == obj {
				id := e.AbsID()
				family := id[:strings.LastIndexByte(id, '[')]
				shifts[family] = append(shifts[family], e.SourceIndex())
				break
			}
		}
	}
	for _, indexes := range shifts {
		xsort.Ordered(indexes)
	}
	for _, e := range g.Edges {
		if e.SequenceKey == nil {
			continue
		}
		id := e.AbsID()
		removed := shifts[id[:strings.LastIndexByte(id, '[')]]
		count, deleted := slices.BinarySearch(removed, e.SourceIndex())
		if !deleted && count > 0 {
			next := *e.SequenceKey
			next.EdgeIndex = &d2ast.EdgeIndex{Int: go2.Pointer(e.SourceIndex() - count)}
			deltas[id] = d2format.Format(&next)
		}
	}
	return deltas
}

// Moving a frame rewrites a message's source scope. Moving a participant can
// rewrite its endpoints even though that participant was hoisted out of the
// frame. Start with both full source paths and trim their new common scope.
// The children of a removed container join its parent. A moved participant
// of a legacy diagram can leave the diagram, or become a span of another.
func movedSequenceMessageDeltas(g *d2graph.Graph, deltas map[string]string, removed, moved *d2graph.Object) {
	if len(deltas) == 0 && removed == nil {
		return
	}
	// movedScope returns the new path of a diagram, frame or container.
	movedScope := func(id string) (*d2ast.KeyPath, bool) {
		to, ok := deltas[id]
		if removed != nil && id == removed.AbsID() {
			if removed.Parent == g.Root {
				return &d2ast.KeyPath{}, true
			}
			to, ok = removed.Parent.AbsID(), true
		}
		if !ok || to == id {
			return nil, false
		}
		path, _ := d2parser.ParseKey(to)
		return path, true
	}
	var indexes map[*d2graph.Edge]int
	if removed != nil && removed.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup {
		indexes = unwrappedMessageIndexes(g, removed)
	}
	for _, e := range g.Edges {
		next := *e
		key, id := &next.SequenceKey, (*d2graph.Edge).AbsID
		if *key == nil {
			key, id = &next.LegacySequenceKey, (*d2graph.Edge).SourceID
		}
		if *key == nil || id(e) == "" {
			continue
		}
		k := **key
		diagram := e.Src.OuterSequenceDiagram()
		movedEndpoint := func(path *d2ast.KeyPath, endpoint *d2graph.Object) *d2ast.KeyPath {
			full := &d2ast.KeyPath{}
			if k.Key != nil {
				full.Path = slices.Clone(k.Key.Path)
			}
			full.Path = append(full.Path, path.Path...)
			for i := len(full.Path) - 1; i > 0; i-- {
				prefix := &d2ast.KeyPath{Path: full.Path[:i]}
				to, ok := movedScope(d2format.Format(prefix))
				if !ok {
					continue
				}
				// A participant inside a block of a legacy diagram moves with
				// the block, and its own new path replaces the old one below.
				obj, _ := g.Root.HasChild(d2graph.Key(prefix))
				if obj != nil && (obj.OuterSequenceDiagram() == nil || !endpoint.IsDescendantOf(obj)) {
					full.Path = append(to.Path, full.Path[i:]...)
					break
				}
			}
			oldID := endpoint.AbsID()
			newID, ok := deltas[oldID]
			if !ok || newID == oldID {
				return full
			}
			old, _ := d2parser.ParseKey(oldID)
			newPath, _ := d2parser.ParseKey(newID)
			if e.SequenceKey == nil && (!endpoint.IsDescendantOf(diagram) ||
				moved != nil && moved != diagram && moved.IsDescendantOf(diagram) && (endpoint == moved || removed == nil && endpoint.IsDescendantOf(moved))) {
				return newPath
			}
			if diagram != nil && diagram.Parent != nil {
				prefix := len(diagram.AbsIDArray())
				if len(old.Path) > prefix {
					old.Path = old.Path[prefix:]
				}
				if d, ok := movedScope(diagram.AbsID()); ok {
					prefix = len(d.Path)
				}
				if len(newPath.Path) > prefix {
					newPath.Path = newPath.Path[prefix:]
				}
			}
			return replaceSequencePath(full, old, newPath)
		}
		ends := *k.Edges[0]
		ends.Src = movedEndpoint(ends.Src, e.Src)
		ends.Dst = movedEndpoint(ends.Dst, e.Dst)
		k.Key, k.Edges = nil, []*d2ast.Edge{&ends}
		edgeTrimCommon(&k)
		if index, ok := indexes[e]; ok {
			k.EdgeIndex = &d2ast.EdgeIndex{Int: &index}
		}
		*key = &k
		if before, after := id(e), id(&next); before != after {
			deltas[before] = after
		}
	}
}
