package d2oracle

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/d2lang/util-go/xdefer"

	"github.com/d2lang/util-go/xrand"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
)

type OutsideScopeError struct{}

func (e OutsideScopeError) Error() string {
	return "operation would modify AST outside of given scope"
}

// A board normally has a writable map in the file. A connection such as
// steps.show.a -> steps.show.b can also introduce a local board implicitly.
// Give that board a body for the override, leaving the caller's AST and
// boards owned by imported files alone.
func editableBoard(g *d2graph.Graph, path []string, key string) (root, board *d2graph.Graph, base *d2ast.Map, err error) {
	if len(path) == 0 {
		return g, g, g.AST, nil
	}
	board = GetBoardGraph(g, path)
	if board == nil {
		return nil, nil, nil, fmt.Errorf("board %v not found", path)
	}
	if board.BaseAST != nil {
		return g, board, board.BaseAST, nil
	}
	mk, err := d2parser.ParseMapKey(key)
	if err != nil || len(mk.Edges) != 1 || board.BoardRange.Path != g.AST.Range.Path {
		return nil, nil, nil, fmt.Errorf("board %v cannot be modified through this file", path)
	}
	prefix := &d2ast.KeyPath{}
	for b := board; b != g; b = b.Parent {
		if b.Parent == nil {
			return nil, nil, nil, fmt.Errorf("board %v AST not found", path)
		}
		holder := "layers"
		if slices.Contains(b.Parent.Steps, b) {
			holder = "steps"
		} else if slices.Contains(b.Parent.Scenarios, b) {
			holder = "scenarios"
		}
		prefix.Path = append(prefix.Path,
			d2ast.MakeValueBox(d2ast.FlatDoubleQuotedString(b.Name)).StringBox(),
			d2ast.MakeValueBox(d2ast.FlatUnquotedString(holder)).StringBox())
	}
	slices.Reverse(prefix.Path)
	ast := *g.AST
	ast.Nodes = slices.Clone(ast.Nodes)
	appendMapKey(&ast, &d2ast.Key{Key: prefix, Value: d2ast.MakeValueBox(&d2ast.Map{Range: board.BoardRange})})
	root, err = recompile(&d2graph.Graph{AST: &ast, FS: g.FS})
	if err != nil {
		return nil, nil, nil, err
	}
	board = GetBoardGraph(root, path)
	if board == nil || board.BaseAST == nil {
		return nil, nil, nil, fmt.Errorf("board %v AST not found", path)
	}
	return root, board, board.BaseAST, nil
}

func Create(g *d2graph.Graph, boardPath []string, key string) (_ *d2graph.Graph, newKey string, err error) {
	defer xdefer.Errorf(&err, "failed to create %#v", key)

	g, boardG, baseAST, err := editableBoard(g, boardPath, key)
	if err != nil {
		return nil, "", err
	}

	newKey, edge, err := generateUniqueKey(boardG, key, nil, nil)
	if err != nil {
		return nil, "", err
	}

	if edge {
		// An endpoint can reference a missing host. Set rolls back the
		// source in that case instead of leaving a dangling declaration.
		result, err := Set(g, boardPath, key, nil, nil)
		if err != nil {
			return nil, "", err
		}
		if board := GetBoardGraph(result, boardPath); board != nil {
			newKey = createdEdgeID(board, newKey)
		}
		return result, newKey, nil
	}
	err = _set(boardG, boardPath, baseAST, newKey, nil, nil)

	if len(boardPath) > 0 {
		replaced := ReplaceBoardNode(g.AST, baseAST, boardPath)
		if !replaced {
			return nil, "", fmt.Errorf("board %v AST not found", boardPath)
		}
	}

	if err != nil {
		return nil, "", err
	}
	g, err = recompile(g)
	if err != nil {
		return nil, "", err
	}
	created, _ := d2parser.ParseKey(newKey)
	if shared := sequenceParticipantKey(boardG, created); shared != created {
		newKey = d2format.Format(&d2ast.Key{Key: shared})
	}
	return g, newKey, nil
}

// Create appends to the source family. A gap can be a deletion or a
// suspended connection, so the first unused graph index is unreliable.
func createdEdgeID(board *d2graph.Graph, key string) string {
	mk, err := d2parser.ParseMapKey(key)
	if err != nil || len(mk.Edges) != 1 {
		return key
	}
	family, _ := board.Root.FindEdges(mk)
	index := -1
	for _, e := range family {
		if e.SourceIndex() > index {
			if id := e.SourceID(); id != "" {
				key, index = id, e.SourceIndex()
			}
		}
	}
	return key
}

// TODO: update graph in place when compiler can accept single modifications
// TODO: go through all references to decide best spot to insert something
func Set(g *d2graph.Graph, boardPath []string, key string, tag, value *string) (_ *d2graph.Graph, err error) {
	var valueHelp string
	if value == nil {
		valueHelp = fmt.Sprintf("%#v", value)
	} else {
		valueHelp = fmt.Sprintf("%#v", *value)
	}
	if tag != nil {
		defer xdefer.Errorf(&err, "failed to set %#v to %#v %#v", key, *tag, valueHelp)
	} else {
		defer xdefer.Errorf(&err, "failed to set %#v to %#v", key, valueHelp)
	}

	if value == nil {
		g, err = prepareArrayReset(g, boardPath, key)
		if err != nil {
			return nil, err
		}
	}

	g, boardG, baseAST, err := editableBoard(g, boardPath, key)
	if err != nil {
		return nil, err
	}

	defer rollbackEditOnError(g, boardPath, baseAST, &err)()

	err = _set(boardG, boardPath, baseAST, key, tag, value)
	if err != nil {
		return nil, err
	}

	if len(boardPath) > 0 {
		replaced := ReplaceBoardNode(g.AST, baseAST, boardPath)
		if !replaced {
			return nil, fmt.Errorf("board %v AST not found", boardPath)
		}
	}

	return recompile(g)
}

func ReconnectEdge(g *d2graph.Graph, boardPath []string, edgeKey string, srcKey, dstKey *string) (*d2graph.Graph, error) {
	return editConnection(g, boardPath, edgeKey, connectionChange{src: srcKey, dst: dstKey}, nil)
}

// Changing either an endpoint or the arrows can move a declaration to a
// different index family. Use the same edit for previews and actual changes.
type connectionChange struct {
	src, dst *string
	arrows   *d2ast.Edge
}

func editConnection(g *d2graph.Graph, boardPath []string, edgeKey string, change connectionChange, deltas map[string]string) (_ *d2graph.Graph, err error) {
	srcKey, dstKey := change.src, change.dst
	mk, err := parseEditKey(edgeKey)
	if err != nil {
		return nil, err
	}

	if len(mk.Edges) == 0 {
		return nil, errors.New("edgeKey must be an edge")
	}

	if mk.EdgeIndex == nil {
		return nil, errors.New("edgeKey must refer to an existing edge")
	}

	edgeTrimCommon(mk)

	boardG := g
	baseAST := g.AST

	if len(boardPath) > 0 {
		// When compiling a nested board, we can read from boardG but only write to baseBoardG
		boardG = GetBoardGraph(g, boardPath)
		if boardG == nil {
			return nil, fmt.Errorf("board %v not found", boardPath)
		}
		// TODO beter name
		baseAST = boardG.BaseAST
		if baseAST == nil {
			return nil, fmt.Errorf("board %v cannot be modified through this file", boardPath)
		}
	}

	edge, ok := boardG.Root.HasEdge(mk)
	if !ok {
		return nil, errors.New("edge not found")
	}

	if srcKey != nil {
		if edge.Src.AbsID() == *srcKey {
			srcKey = nil
		}
	}

	if dstKey != nil {
		if edge.Dst.AbsID() == *dstKey {
			dstKey = nil
		}
	}

	if srcKey == nil && dstKey == nil && change.arrows == nil {
		return g, nil
	}

	var src *d2graph.Object
	var dst *d2graph.Object
	if srcKey != nil {
		srcmk, err := parseEditKey(*srcKey)
		if err != nil {
			return nil, err
		}
		if len(srcmk.Edges) != 0 {
			return nil, errors.New("newSrc must name a shape")
		}
		src, ok = boardG.Root.HasChild(d2graph.Key(srcmk.Key))
		if !ok {
			return nil, errors.New("newSrc not found")
		}
	}
	if dstKey != nil {
		dstmk, err := parseEditKey(*dstKey)
		if err != nil {
			return nil, err
		}
		if len(dstmk.Edges) != 0 {
			return nil, errors.New("newDst must name a shape")
		}
		dst, ok = boardG.Root.HasChild(d2graph.Key(dstmk.Key))
		if !ok {
			return nil, errors.New("newDst not found")
		}
	}

	next := *edge
	if a := change.arrows; a != nil {
		next.SrcArrow, next.DstArrow = a.SrcArrow == "<", a.DstArrow == ">"
	}
	if src != nil {
		next.Src, next.SrcEdge = src, nil
	}
	if dst != nil {
		next.Dst, next.DstEdge = dst, nil
	}
	// A new end is a shape and not the column or method of the old one.
	address := next.SourceAddress
	if address == nil {
		address = next.MemberAddress
	}
	if address != nil {
		moved := *address
		if src != nil {
			moved.Src = ""
		}
		if dst != nil {
			moved.Dst = ""
		}
		next.SourceAddress = &moved
	}
	if err := checkConnectionEdit(boardG, edge, &next); err != nil {
		return nil, err
	}

	if edge.SequenceKey != nil {
		if err := validateSequenceReconnect(edge, src, dst); err != nil {
			return nil, err
		}
	}
	refs := GetWriteableEdgeRefs(edge, baseAST)
	if len(refs) == 0 {
		return nil, OutsideScopeError{}
	}
	for _, r := range edge.References {
		if r.MapKey.EdgeIndex == nil && (r.IsVar || r.ScopeAST != baseAST || r.MapKey.Range.Path != baseAST.Range.Path || r.MapKey.HasGlob()) {
			return nil, OutsideScopeError{}
		}
	}
	if hasArrays(baseAST) {
		destination, err := d2parser.ParseMapKey(next.SourceID())
		if err != nil {
			return nil, err
		}
		if edge.SequenceKey != nil || edge.LegacySequenceKey != nil {
			// The stored sequence key still describes the old message.
			end := destination.Edges[0]
			reconnectSequencePaths(end, edge, src, dst)
			if a := change.arrows; a != nil {
				end.SrcArrow, end.DstArrow = a.SrcArrow, a.DstArrow
			}
		}
		prepared, err := splitArrayFamilies(g, boardPath, mk, destination)
		if err != nil {
			return nil, err
		}
		if prepared != g {
			// Resolve the edit again against the independent declarations.
			return editConnection(prepared, boardPath, edgeKey, change, deltas)
		}
	}
	bindings, err := bindConnectionIndices(g, baseAST)
	if err != nil {
		return nil, err
	}
	ref := refs[0]
	defer rollbackEditOnError(g, boardPath, baseAST, &err)()

	// for loops where only one end is changing, node is always ensured
	if edge.Src != edge.Dst && (srcKey == nil || dstKey == nil) {
		var refEdges []*d2ast.Edge
		for _, ref := range refs {
			refEdges = append(refEdges, ref.Edge)
		}

		if srcKey != nil && (edge.SequenceKey == nil || !hasOtherReference(edge.Src, refEdges)) {
			ensureNode(g, refEdges, ref.ScopeObj, ref.Scope, ref.MapKey, ref.MapKey.Edges[ref.MapKeyEdgeIndex].Src, true)
		}
		if dstKey != nil && (edge.SequenceKey == nil || !hasOtherReference(edge.Dst, refEdges)) {
			ensureNode(g, refEdges, ref.ScopeObj, ref.Scope, ref.MapKey, ref.MapKey.Edges[ref.MapKeyEdgeIndex].Dst, false)
		}
	}

	for i := range refs {
		ref := refs[i]
		if ref.MapKey.HasGlob() || ref.IsVar {
			continue
		}
		if a := change.arrows; a != nil {
			reverse := ref.MapKey.EdgeIndex != nil && reversedEdgeReference(ref.Edge, edge)
			ref.Edge.SrcArrow, ref.Edge.DstArrow = a.SrcArrow, a.DstArrow
			if reverse {
				ref.Edge.SrcArrow, ref.Edge.DstArrow = "", ""
				if next.SrcArrow {
					ref.Edge.DstArrow = ">"
				}
				if next.DstArrow {
					ref.Edge.SrcArrow = "<"
				}
			}
			continue
		}
		// it's a chain
		if len(ref.MapKey.Edges) > 1 && ref.MapKey.EdgeIndex == nil {
			splitChain := true
			// Changing the start of a chain is okay
			if ref.MapKeyEdgeIndex == 0 && dstKey == nil {
				splitChain = false
			}
			// Changing the end of a chain is okay
			if ref.MapKeyEdgeIndex == len(ref.MapKey.Edges)-1 && srcKey == nil {
				splitChain = false
			}
			if splitChain {
				tmp := *ref.MapKey
				mk2 := &tmp
				mk2.Edges = []*d2ast.Edge{ref.MapKey.Edges[ref.MapKeyEdgeIndex]}
				ref.Scope.InsertAfter(ref.MapKey, mk2)

				if ref.MapKeyEdgeIndex < len(ref.MapKey.Edges)-1 {
					tmp := *ref.MapKey
					mk2 := &tmp
					mk2.Edges = ref.MapKey.Edges[ref.MapKeyEdgeIndex+1:]
					ref.Scope.InsertAfter(ref.MapKey, mk2)
				}
				ref.MapKey.Edges = ref.MapKey.Edges[:ref.MapKeyEdgeIndex]
				if len(ref.MapKey.Edges) == 0 {
					deleteFromMap(ref.Scope, ref.MapKey)
				}
			}
		}

		if edge.SequenceKey != nil {
			reconnectSequencePaths(ref.Edge, edge, src, dst)
			continue
		}
		from, to := &ref.Edge.Src, &ref.Edge.Dst
		if ref.MapKey.EdgeIndex != nil && !edge.IsEquivalent(next.Src, next.SrcArrow, next.Dst, next.DstArrow) && reversedEdgeReference(ref.Edge, edge) {
			from, to = to, from
		}
		for _, end := range []struct {
			key  *string
			path **d2ast.KeyPath
		}{{srcKey, from}, {dstKey, to}} {
			if end.key == nil {
				continue
			}
			target, _ := parseEditKey(*end.key)
			path, err := pathFromScopeObj(boardG, target, ref.ScopeObj)
			if err != nil {
				return nil, err
			}
			*end.path = &d2ast.KeyPath{Path: path}
		}
	}
	if err := bindings.reindex(g, boardG, baseAST, edge, deltas); err != nil {
		return nil, err
	}
	g, err = recompile(g)
	if err != nil {
		return nil, err
	}
	// A declaration can name its scope or a host in another way than the
	// graph does. Report the ID of the edited connection, if it is visible.
	for old, id := range deltas {
		if e := GetEdge(g, boardPath, id); e != nil && e.SourceID() != "" {
			deltas[old] = e.SourceID()
		}
	}
	return g, nil
}

func pathFromScopeKey(g *d2graph.Graph, key *d2ast.Key, scopeak []string) ([]*d2ast.StringBox, error) {
	ak2 := d2graph.Key(key.Key)

	// The path has to end in a name: _._.a and not _ for a itself.
	commonPath := getCommonPath(scopeak, ak2[:len(ak2)-1])

	var newPath []*d2ast.StringBox
	// Move out to most common scope
	for i := len(commonPath); i < len(scopeak); i++ {
		newPath = append(newPath, d2ast.MakeValueBox(d2ast.RawString("_", true)).StringBox())
	}
	// From most common scope, target the toKey
	newPath = append(newPath, key.Key.Path[len(commonPath):]...)

	return newPath, nil
}

func pathFromScopeObj(g *d2graph.Graph, key *d2ast.Key, fromScope *d2graph.Object) ([]*d2ast.StringBox, error) {
	// We don't want this to be underscore-resolved scope. We want to ignore underscores
	var base []*d2ast.StringBox
	if fromScope != g.Root {
		scopek, err := d2parser.ParseKey(fromScope.AbsID())
		if err != nil {
			return nil, err
		}
		base = scopek.Path
	}
	return relativePath(nil, base, key.Key), nil
}

func recompile(g *d2graph.Graph) (*d2graph.Graph, error) {
	s := d2format.Format(g.AST)
	g2, _, err := d2compiler.Compile(g.AST.Range.Path, strings.NewReader(s), &d2compiler.CompileOptions{
		FS: g.FS,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to recompile:\n%s\n%w", s, err)
	}
	return g2, nil
}

// Board holders are reserved at the board root and ordinary children of shapes.
func reservedField(id string, boardRoot bool) bool {
	if _, board := d2ast.BoardKeywords[strings.ToLower(id)]; board {
		return boardRoot
	}
	_, reserved := d2ast.ReservedKeywords[id]
	return reserved
}

// TODO merge flat styles
func _set(g *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, key string, tag, value *string) error {
	if tag != nil {
		if hasSpace(*tag) {
			return fmt.Errorf("spaces are not allowed in blockstring tags")
		}
	}

	mk, err := parseEditKey(key)
	if err != nil {
		return err
	}

	if len(mk.Edges) > 1 {
		return errors.New("can only set one edge at a time")
	}

	if value != nil {
		mk.Value = d2ast.MakeValueBox(d2ast.RawString(*value, false))
	} else {
		mk.Value = d2ast.ValueBox{}
	}
	if tag != nil && value != nil {
		mk.Value = d2ast.MakeValueBox(&d2ast.BlockString{
			Tag:   *tag,
			Value: *value,
		})
	}

	if handled, err := editShapeProperty(g, boardPath, baseAST, mk, false); handled || err != nil {
		return err
	}

	if handled, err := overrideShape(g, boardPath, baseAST, mk); handled || err != nil {
		return err
	}

	scope := baseAST
	edgeTrimCommon(mk)
	edge, _ := g.Root.HasEdge(mk)
	if edge != nil {
		if edge.SourceID() == "" || edge.SequenceKey != nil && variableSequenceMessage(edge) {
			return OutsideScopeError{}
		}
		if slices.ContainsFunc(edge.References, func(r d2graph.EdgeReference) bool { return r.ArrayKey != nil || r.ArrayItem != nil }) {
			// A later shared selector can override an earlier scalar. Write
			// after it, using an explicit label to override nested labels too.
			if mk.EdgeKey == nil {
				mk.EdgeKey = d2ast.MakeKeyPath([]string{"label"})
			}
			writeConnectionOverride(baseAST, mk)
			return nil
		}
		switch {
		case edge.SequenceKey != nil:
			if !localSequenceDeclaration(edge, baseAST) {
				writeSequenceOverride(baseAST, edge, mk)
				return nil
			}
			scope = edge.References[0].Scope
			mk.Key = nil
		case edge.LegacySequenceKey != nil, baseAST != g.AST && len(GetWriteableEdgeRefs(edge, baseAST)) == 0:
			// Preserve the full scope for hoisted actors and inherited
			// edges, even when the board overrides part of an ancestor.
			appendMapKey(baseAST, mk)
			return nil
		}
	}
	barrier := findTargetStyleOrderingBarrier(g, baseAST, mk)
	obj := g.Root
	toSkip := 1

	reserved := false
	imported := false

	// If you're setting `(x -> y)[0].style.opacity`
	// There's 3 cases you need to handle:
	// 1. The edge has no map.
	// 2. The edge has a style map with opacity not existing
	// 3. The edge has a style map with opacity existing
	//
	// How each case is handled:
	// 1. Append that mapkey to edge.
	// 2. Append opacity to the style map
	// 3. Set opacity
	//
	// There's certainly cleaner code to achieve this, but currently, there's a lot of logic to correctly scope, merge, append.
	// The tests should be comprehensive enough for a safe refactor someday
	//
	// reservedKey = "style"
	// reservedTargetKey = "opacity"
	reservedKey := ""
	reservedTargetKey := ""
	if mk.Key != nil {
		found := true
		for _, idel := range d2graph.Key(mk.Key) {
			if reservedField(idel, obj == g.Root) {
				reserved = true
				break
			}
			o, ok := obj.HasChild([]string{idel})
			if !ok {
				found = false
				break
			}
			obj = o
			imported = IsImportedObj(baseAST, obj)

			var maybeNewScope *d2ast.Map
			if baseAST != g.AST || imported {
				writeableRefs := GetWriteableRefs(obj, baseAST)
				for _, ref := range writeableRefs {
					if ref.MapKey != nil && ref.MapKey.Value.Map != nil && ref.MapKey.Key == mk.Key && isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) {
						maybeNewScope = ref.MapKey.Value.Map
					}
				}
			} else if obj.Map != nil {
				// Never write shape overrides into a shared class, vars, or glob map,
				// or into a shape map that precedes an overriding glob/substitution.
				for _, ref := range obj.References {
					if ref.MapKey != nil && ref.MapKey.Value.Map == obj.Map && isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) {
						maybeNewScope = obj.Map
						break
					}
				}
			}

			if maybeNewScope == nil {
				// If we find a deeper obj.Map we need to skip this key too.
				toSkip++
				continue
			}

			scope = maybeNewScope
			mk.Key.Path = mk.Key.Path[toSkip:]
			toSkip = 1
			if len(mk.Key.Path) == 0 {
				mk.Key = nil
			}
		}

		if obj == g.Root && mk.Key != nil && len(mk.Key.Path) == 2 {
			boardType := d2ast.Keyword(mk.Key.Path[0].Unbox())
			if boardType == "layers" || boardType == "scenarios" || boardType == "steps" {
				boardName := mk.Key.Path[1].Unbox().ScalarString()
				if strings.ContainsAny(boardName, ".\"") {
					return fmt.Errorf("board names cannot contain dots or quotes")
				}
				// Force map structure
				var containerMap *d2ast.Map
				for _, n := range scope.Nodes {
					if n.MapKey != nil && n.MapKey.Key != nil && len(n.MapKey.Key.Path) == 1 &&
						d2ast.Keyword(n.MapKey.Key.Path[0].Unbox()) == boardType {
						containerMap = n.MapKey.Value.Map
						break
					}
				}

				if containerMap == nil {
					containerMap = &d2ast.Map{
						Range: d2ast.MakeRange(",1:0:0-1:0:0"),
					}
					containerMK := &d2ast.Key{
						Key: &d2ast.KeyPath{
							Path: []*d2ast.StringBox{
								d2ast.MakeValueBox(d2ast.RawString(boardType, true)).StringBox(),
							},
						},
						Value: d2ast.MakeValueBox(containerMap),
					}
					appendMapKey(scope, containerMK)
				}

				itemMK := &d2ast.Key{
					Key: &d2ast.KeyPath{
						Path: []*d2ast.StringBox{
							d2ast.MakeValueBox(d2ast.RawString(mk.Key.Path[1].Unbox().ScalarString(), true)).StringBox(),
						},
					},
					Value: mk.Value,
				}
				appendMapKey(containerMap, itemMK)
				return nil
			}
		}

		writeableLabelMK := true
		var objK *d2ast.Key
		if baseAST != g.AST || imported {
			writeableRefs := GetWriteableRefs(obj, baseAST)
			for _, ref := range writeableRefs {
				if isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) {
					objK = ref.MapKey
					break
				}
			}
			if objK == nil {
				if found && !reserved && len(mk.Edges) == 0 && value != nil && setByLabelKey(obj.Label.MapKey) {
					mk.Key.Path = append(mk.Key.Path, d2ast.MakeKeyPath([]string{"label"}).Path...)
				}
				appendMapKey(scope, mk)
				return nil
			}
			writeableLabelMK = false
			for _, ref := range writeableRefs {
				if ref.MapKey == obj.Label.MapKey && isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) {
					writeableLabelMK = true
					break
				}
			}
		} else {
			// Even if not imported or different board, a label can be not writeable if it's in a class or var or glob
			// In those cases, the label is not a direct object reference
			found := false
			for _, ref := range obj.References {
				if ref.MapKey == obj.Label.MapKey && isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) {
					found = true
					break
				}
			}
			if !found {
				writeableLabelMK = false
			}
		}
		var m *d2ast.Map
		if objK != nil {
			m = objK.Value.Map
		} else {
			m = obj.Map
		}

		if (obj.Label.MapKey != nil && writeableLabelMK) && m == nil && (!found || reserved || len(mk.Edges) > 0) &&
			// Label is not set like `hey.label: mylabel`
			// This should only work when label is set like `hey: mylabel`
			(obj.Label.MapKey.Key == nil ||
				len(obj.Label.MapKey.Key.Path) == 0 ||
				obj.Label.MapKey.Key.Path[len(obj.Label.MapKey.Key.Path)-1].Unbox().ScalarString() != "label") {
			m2 := &d2ast.Map{
				Range: d2ast.MakeRange(",1:0:0-1:0:0"),
			}
			if objK == nil {
				obj.Map = m2
				objK = obj.Label.MapKey
			} else {
				objK.Value.Map = m2
			}
			objK.Primary = objK.Value.ScalarBox()
			objK.Value = d2ast.MakeValueBox(m2)
			defer discardUnusedEditMap(objK, m2)
			scope = m2

			mk.Key.Path = mk.Key.Path[toSkip-1:]
			toSkip = 1
			if len(mk.Key.Path) == 0 {
				mk.Key = nil
			}
		}

		if !found {
			appendMapKey(scope, mk)
			return nil
		}
	}
	ir, _, err := d2ir.Compile(g.AST, &d2ir.CompileOptions{
		FS: g.FS,
	})
	if err != nil {
		return err
	}
	attrs := obj.Attributes
	var fallbackMK *d2ast.Key
	if len(mk.Edges) == 1 {
		if mk.EdgeIndex == nil {
			appendMapKey(scope, mk)
			return nil
		}
		if edge == nil {
			return errors.New("edge not found")
		}
		imported = IsImportedEdge(baseAST, edge)
		refs := edge.References
		if baseAST != g.AST || imported {
			refs = GetWriteableEdgeRefs(edge, baseAST)
		}
		onlyInChain := true
		var earliestRef *d2graph.EdgeReference
		for i, ref := range refs {
			// A glob setter is shared by other connections. It cannot
			// supply a writable map or a placement for this override.
			if ref.MapKey.EdgeIndex != nil && ref.MapKey.HasGlob() {
				continue
			}
			if earliestRef == nil || ref.MapKey.Range.Before(earliestRef.MapKey.Range) {
				earliestRef = &refs[i]
			}
			// TODO merge flat edgekeys
			// E.g. this can group into a map
			// (y -> z)[0].style.opacity: 0.4
			// (y -> z)[0].style.animated: true
			if len(ref.MapKey.Edges) == 1 {
				if ref.MapKey.EdgeIndex == nil || ref.MapKey.Value.Map != nil {
					onlyInChain = false
				}
			}

			if isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) && (ref.MapKey.EdgeIndex == nil || !ref.MapKey.EdgeIndex.Glob) {
				// If a ref has an exact match on this key, just change the value
				tmp1 := *ref.MapKey
				tmp2 := *mk
				noVal1 := &tmp1
				noVal2 := &tmp2
				noVal1.Value = d2ast.ValueBox{}
				noVal2.Value = d2ast.ValueBox{}
				if noVal1.D2OracleEquals(noVal2) {
					ref.MapKey.Value = mk.Value
					return nil
				}
			}
		}
		if onlyInChain {
			if earliestRef != nil && isWriteableASTKey(baseAST, earliestRef.MapKey) && !keyBlockedByBarrier(barrier, earliestRef.MapKey) && scope.Range.Before(earliestRef.MapKey.Range) {
				// Since the original mk was trimmed to common, we set to the edge that
				// the ref's scope is in
				// Only replace with earliestRef.Edge if it's not a glob pattern
				if !earliestRef.Edge.Src.HasGlob() && !earliestRef.Edge.Dst.HasGlob() {
					mk.Key = earliestRef.MapKey.Key
					mk.Edges[0] = earliestRef.Edge
				}
				// We can't reference an edge before it's been defined
				earliestRef.Scope.InsertAfter(earliestRef.MapKey, mk)
			} else {
				appendMapKey(scope, mk)
			}
			return nil
		}
		attrs = edge.Attributes

		if mk.EdgeKey != nil {
			if _, ok := d2ast.ReservedKeywords[mk.EdgeKey.Path[0].Unbox().ScalarString()]; !ok {
				return errors.New("edge key must be reserved")
			}
			reserved = true

			origEdgeMK := mk
			toSkip = 1
			mk = &d2ast.Key{
				Key:   cloneKey(mk.EdgeKey),
				Value: mk.Value,
			}

			foundMap := false
			for _, ref := range refs {
				// TODO get the most nested one
				if !isWriteableASTKey(baseAST, ref.MapKey) || keyBlockedByBarrier(barrier, ref.MapKey) || ref.MapKey.EdgeKey != nil {
					continue
				}
				if ref.MapKey.Value.Map != nil {
					foundMap = true
					scope = ref.MapKey.Value.Map
					for _, n := range scope.Nodes {
						if n.MapKey == nil || n.MapKey.Value.Map == nil {
							continue
						}
						if n.MapKey.Key == nil || len(n.MapKey.Key.Path) != 1 {
							continue
						}
						if n.MapKey.Key.Path[0].Unbox().ScalarString() == mk.Key.Path[toSkip-1].Unbox().ScalarString() {
							scope = n.MapKey.Value.Map
							if mk.Key.Path[0].Unbox().ScalarString() == "source-arrowhead" && edge.SrcArrowhead != nil {
								attrs = *edge.SrcArrowhead
							}
							if mk.Key.Path[0].Unbox().ScalarString() == "target-arrowhead" && edge.DstArrowhead != nil {
								attrs = *edge.DstArrowhead
							}
							reservedKey = mk.Key.Path[0].Unbox().ScalarString()
							mk.Key.Path = mk.Key.Path[1:]
							reservedTargetKey = mk.Key.Path[0].Unbox().ScalarString()
							break
						}
					}
					break
				}
			}
			if !foundMap {
				edgeLabelMK := attrs.Label.MapKey
				if edgeLabelMK != nil && (!isWriteableASTKey(baseAST, edgeLabelMK) || keyBlockedByBarrier(barrier, edgeLabelMK) || edgeLabelMK.EdgeKey != nil || len(edgeLabelMK.Edges) != 1) {
					edgeLabelMK = nil
				}
				if edgeLabelMK == nil {
					for _, ref := range refs {
						if ref.MapKey != nil && isWriteableASTKey(baseAST, ref.MapKey) && !keyBlockedByBarrier(barrier, ref.MapKey) && ref.MapKey.EdgeKey == nil && len(ref.MapKey.Edges) == 1 {
							edgeLabelMK = ref.MapKey
							break
						}
					}
				}
				if edgeLabelMK != nil {
					edgeLabelMK.Primary = edgeLabelMK.Value.ScalarBox()
					edgeMap := &d2ast.Map{
						Range: d2ast.MakeRange(",1:0:0-1:0:0"),
					}
					edgeLabelMK.Value = d2ast.MakeValueBox(edgeMap)
					defer discardUnusedEditMap(edgeLabelMK, edgeMap)
					scope = edgeMap
				} else {
					// Preserve the full edge selector if no inlined scalar matches and we append to scope.
					fallbackMK = origEdgeMK
				}
			}
		}
	}

	if reserved {
		inlined := func(s *d2graph.Scalar) bool {
			if s == nil || s.MapKey == nil {
				return false
			}
			return isWriteableASTKey(baseAST, s.MapKey) && !keyBlockedByBarrier(barrier, s.MapKey) && !ir.InClass(s.MapKey)
		}
		reservedIndex := toSkip - 1
		if mk.Key != nil && len(mk.Key.Path) > 0 {
			if reservedKey == "" {
				reservedKey = mk.Key.Path[reservedIndex].Unbox().ScalarString()
			}
			switch reservedKey {
			case "layout":
				if len(mk.Key.Path[reservedIndex:]) == 1 && inlined(attrs.Layout) {
					attrs.Layout.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "shape":
				if len(mk.Key.Path[reservedIndex:]) == 1 && inlined(&attrs.Shape) {
					attrs.Shape.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "link":
				if inlined(attrs.Link) {
					attrs.Link.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "tooltip":
				if inlined(attrs.Tooltip) {
					attrs.Tooltip.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "annotation":
				// Only the note itself is rewritten in place. A key under it,
				// such as annotation.shape, is set like any other.
				if reservedTargetKey == "" && len(mk.Key.Path) == reservedIndex+1 && attrs.Annotation != nil && inlined(&attrs.Annotation.Label) {
					attrs.Annotation.Label.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "width":
				if inlined(attrs.WidthAttr) {
					attrs.WidthAttr.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "height":
				if inlined(attrs.HeightAttr) {
					attrs.HeightAttr.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "top":
				if inlined(attrs.Top) {
					attrs.Top.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "left":
				if inlined(attrs.Left) {
					attrs.Left.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "grid-map":
				if attrs.GridMap != nil && inlined(attrs.GridRows) {
					attrs.GridRows.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "grid-rows":
				if attrs.GridMap == nil && inlined(attrs.GridRows) && !gridTrackList(attrs.GridRows) {
					attrs.GridRows.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "grid-columns":
				if attrs.GridMap == nil && inlined(attrs.GridColumns) && !gridTrackList(attrs.GridColumns) {
					attrs.GridColumns.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "grid-gap":
				if inlined(attrs.GridGap) {
					attrs.GridGap.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "vertical-gap":
				if inlined(attrs.VerticalGap) {
					attrs.VerticalGap.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "horizontal-gap":
				if inlined(attrs.HorizontalGap) {
					attrs.HorizontalGap.MapKey.SetScalar(mk.Value.ScalarBox())
					return nil
				}
			case "source-arrowhead", "target-arrowhead":
				var arrowhead *d2graph.Attributes
				if reservedKey == "source-arrowhead" {
					if edge.SrcArrowhead != nil {
						attrs = *edge.SrcArrowhead
					}
					arrowhead = edge.SrcArrowhead
				} else {
					if edge.DstArrowhead != nil {
						attrs = *edge.DstArrowhead
					}
					arrowhead = edge.DstArrowhead
				}
				if arrowhead != nil {
					if reservedTargetKey == "" {
						if len(mk.Key.Path[reservedIndex:]) < 2 {
							return errors.New("malformed style setting, expected >= 2 part path")
						}
						reservedTargetKey = mk.Key.Path[reservedIndex+1].Unbox().ScalarString()
					}
					switch reservedTargetKey {
					case "shape":
						if inlined(&arrowhead.Shape) {
							arrowhead.Shape.MapKey.SetScalar(mk.Value.ScalarBox())
							return nil
						}
					case "label":
						if inlined(&arrowhead.Label) {
							arrowhead.Label.MapKey.SetScalar(mk.Value.ScalarBox())
							return nil
						}
					case "style":
						if inlined(attrs.Style.Filled) {
							attrs.Style.Filled.MapKey.SetScalar(mk.Value.ScalarBox())
							return nil
						}
					}
				}
			case "style":
				var subPath []*d2ast.StringBox
				if reservedTargetKey == "" {
					if len(mk.Key.Path[reservedIndex:]) < 2 {
						return errors.New("malformed style setting, expected 2 part path")
					}
					subPath = mk.Key.Path[reservedIndex+1:]
					reservedTargetKey = d2ast.Keyword(subPath[0].Unbox())
					if reservedTargetKey == "" {
						reservedTargetKey = subPath[0].Unbox().ScalarString()
					}
				} else {
					subPath = mk.Key.Path[reservedIndex:]
					if kw := d2ast.Keyword(subPath[0].Unbox()); kw != "" {
						reservedTargetKey = kw
					}
				}
				isFillPatternColor := reservedTargetKey == "fill-pattern" &&
					len(subPath) == 2 &&
					subPath[0].Unbox().IsUnquoted() &&
					subPath[1].Unbox().IsUnquoted() &&
					strings.EqualFold(subPath[1].Unbox().ScalarString(), "color")
				if len(subPath) != 1 && !isFillPatternColor {
					return errors.New("malformed style setting, expected 2 part path")
				}
				switch reservedTargetKey {
				case "opacity":
					if inlined(attrs.Style.Opacity) {
						attrs.Style.Opacity.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "stroke":
					if inlined(attrs.Style.Stroke) {
						attrs.Style.Stroke.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "fill":
					if inlined(attrs.Style.Fill) {
						attrs.Style.Fill.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "stroke-width":
					if inlined(attrs.Style.StrokeWidth) {
						attrs.Style.StrokeWidth.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "stroke-dash":
					if inlined(attrs.Style.StrokeDash) {
						attrs.Style.StrokeDash.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "border-radius":
					if inlined(attrs.Style.BorderRadius) {
						attrs.Style.BorderRadius.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "shadow":
					if inlined(attrs.Style.Shadow) {
						attrs.Style.Shadow.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "3d":
					if inlined(attrs.Style.ThreeDee) {
						attrs.Style.ThreeDee.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "multiple":
					if inlined(attrs.Style.Multiple) {
						attrs.Style.Multiple.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "double-border":
					if inlined(attrs.Style.DoubleBorder) {
						attrs.Style.DoubleBorder.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "font":
					if inlined(attrs.Style.Font) {
						attrs.Style.Font.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "font-size":
					if inlined(attrs.Style.FontSize) {
						attrs.Style.FontSize.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "font-color":
					if inlined(attrs.Style.FontColor) {
						attrs.Style.FontColor.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "animated":
					if inlined(attrs.Style.Animated) {
						attrs.Style.Animated.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "bold":
					if inlined(attrs.Style.Bold) {
						attrs.Style.Bold.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "italic":
					if inlined(attrs.Style.Italic) {
						attrs.Style.Italic.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "underline":
					if inlined(attrs.Style.Underline) {
						attrs.Style.Underline.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				case "fill-pattern":
					if isFillPatternColor {
						if inlined(attrs.Style.FillPatternColor) {
							attrs.Style.FillPatternColor.MapKey.SetScalar(mk.Value.ScalarBox())
							return nil
						}
					} else if inlined(attrs.Style.FillPattern) {
						attrs.Style.FillPattern.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				}
			case "label":
				if len(mk.Key.Path[reservedIndex:]) > 1 {
					reservedTargetKey = mk.Key.Path[reservedIndex+1].Unbox().ScalarString()
					switch reservedTargetKey {
					case "near":
						if inlined(attrs.LabelPosition) {
							attrs.LabelPosition.MapKey.SetScalar(mk.Value.ScalarBox())
							return nil
						}
					}
				} else {
					if inlined(&attrs.Label) {
						attrs.Label.MapKey.SetScalar(mk.Value.ScalarBox())
						return nil
					}
				}
			}
		}
	} else if isWriteableASTKey(baseAST, attrs.Label.MapKey) {
		// Implicit grid-map cells have no writable key in the source. A
		// label edit for them must fall through to a new declaration.
		attrs.Label.MapKey.SetScalar(mk.Value.ScalarBox())
		return nil
	}
	if fallbackMK != nil {
		mk = fallbackMK
	}
	if !reserved && len(mk.Edges) == 0 {
		// The label comes from a class, variable, glob or another file.
		from := attrs.Label.MapKey
		if mk.Key == nil {
			// The scope is the shape's own map.
			if value == nil {
				return nil
			}
			mk.Key = d2ast.MakeKeyPath([]string{"label"})
		} else if value != nil && setByLabelKey(from) && !ir.InClass(from) {
			// A later primary value loses to an imported label, and replaces
			// a whole variable with its other properties.
			mk.Key.Path = append(mk.Key.Path, d2ast.MakeKeyPath([]string{"label"}).Path...)
		}
	}
	appendMapKey(scope, mk)
	return nil
}

// setByLabelKey reports whether from sets a label as `x.label: a` does, which
// wins over a later `x: b`.
func setByLabelKey(from *d2ast.Key) bool {
	return from != nil && from.Key != nil && len(from.Key.Path) > 0 && !from.HasGlob() &&
		d2ast.Keyword(from.Key.Path[len(from.Key.Path)-1].Unbox()) == "label"
}

// editShapeProperty uses the full IR path to edit shape and layout options
// and frame or caption fills. Inherited properties need a local override.
func editShapeProperty(board *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, mk *d2ast.Key, remove bool) (bool, error) {
	if len(mk.Edges) != 0 || mk.Key == nil {
		return false, nil
	}
	path := mk.Key.IDA()
	property := len(path)
	for i, part := range path {
		if _, reserved := d2ast.ReservedKeywords[strings.ToLower(part.ScalarString())]; reserved && part.IsUnquoted() {
			property = i
			break
		}
	}
	if property == len(path) {
		return false, nil
	}
	parts := d2graph.Key(mk.Key)
	obj, ok := board.Root.HasChild(parts[:property])
	if !ok {
		return false, nil
	}
	if !remove && property+1 == len(path) && parts[property] == "shape" && (obj.Sequence != nil || obj.Port != nil) &&
		mk.Value.Unbox() != nil && d2target.CanonicalShape(mk.Value.ScalarBox().ScalarString()) != d2target.CanonicalShape(obj.Shape.Value) {
		return replaceAttributeWithOptions(board, boardPath, baseAST, mk)
	}
	if !remove && property+1 == len(path) && d2ast.Keyword(path[property]) == "layout" && obj.Layout != nil &&
		mk.Value.Unbox() != nil && !strings.EqualFold(mk.Value.ScalarBox().ScalarString(), obj.Layout.Value) {
		return replaceAttributeWithOptions(board, boardPath, baseAST, mk)
	}
	var active bool
	var reset d2ast.Scalar
	key := strings.ToLower(strings.Join(parts[property:], "."))
	switch {
	case !remove && gridCellFit(obj, key):
		// fit is a grid policy with no numeric attribute to edit in place.
		// Look up the authored declaration through the IR below.
	case len(parts) == property+2 && d2ast.Keyword(path[property]) == "layout":
		if obj.Layout == nil {
			return false, nil
		}
		option := d2target.FindLayoutOption(obj.Layout.Value, parts[property+1])
		if option == nil {
			return false, nil
		}
		reset = &d2ast.Null{}
		switch key {
		case "layout.center":
			active = obj.Cycle != nil && obj.Cycle.Center != ""
		case "layout.start":
			active = obj.Cycle != nil && obj.Cycle.Start != "" && obj.Cycle.Start != option.Values.Default
		case "layout.map":
			active = obj.GridMap != nil
		case "layout.rows":
			active = obj.GridMap == nil && obj.GridRows != nil && !gridTrackList(obj.GridRows)
		case "layout.columns":
			active = obj.GridMap == nil && obj.GridColumns != nil && !gridTrackList(obj.GridColumns)
		case "layout.widths":
			active = obj.GridSizing != nil && len(obj.GridSizing.Widths) != 0
		case "layout.heights":
			active = obj.GridSizing != nil && len(obj.GridSizing.Heights) != 0
		case "layout.padding":
			active = obj.GridSizing != nil && obj.GridSizing.Padding != nil
		case "layout.gap":
			active = obj.GridGap != nil
		case "layout.horizontal-gap":
			active = obj.HorizontalGap != nil
		case "layout.vertical-gap":
			active = obj.VerticalGap != nil
		case "layout.flow":
			active = obj.GridRowsFirst != nil && !*obj.GridRowsFirst
		case "layout.orthogonal":
			active = obj.Hierarchy != nil && !obj.Hierarchy.Orthogonal
		case "layout.numbered":
			active = obj.Sequence != nil && obj.Sequence.NumberStyle != option.Values.Default
		case "layout.mirrored":
			active = obj.Sequence != nil && obj.Sequence.Mirrored
		}
	case len(parts) == property+2 && strings.EqualFold(parts[property], "shape"):
		option := d2target.FindShapeOption(obj.Shape.Value, parts[property+1])
		if option == nil {
			return false, nil
		}
		switch {
		case obj.Port != nil:
			switch option.Name {
			case "side":
				active = obj.Port.Side != option.Values.Default
			case "icon":
				def := option.Values.Default
				if obj.Label.Value == "" {
					def = "none"
				}
				active = obj.Port.Marker != def
			}
			reset = &d2ast.Null{}
		case option.Name == "numbered" && obj.IsSequenceDiagramV2():
			active = obj.Sequence != nil && obj.Sequence.NumberStyle != option.Values.Default
			reset = d2ast.FlatUnquotedString(option.Values.Default)
		case option.Values.Type == "boolean":
			def := option.Values.Default == "true"
			if flag := obj.ShapeOptionFlag(option.Name); flag != nil {
				active = *flag != def
			}
			reset = &d2ast.Boolean{Value: def}
		default:
			return false, nil
		}
	case key == "style.fill" || key == "label.style.fill":
		if obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup {
			return false, nil
		}
		if len(path)-property == 3 {
			active = obj.LabelFill != nil
		} else {
			active = obj.Style.Fill != nil
		}
		reset = &d2ast.Null{}
	default:
		return false, nil
	}
	root := board.RootBoard()
	ir, _, err := d2ir.Compile(root.AST, &d2ir.CompileOptions{FS: root.FS})
	if err != nil {
		return true, err
	}
	boardIR := ir.FindBoardRoot(boardPath)
	if boardIR == nil {
		return true, fmt.Errorf("board %v not found", boardPath)
	}
	field := boardIR.GetField(path...)
	removed := false
	if field != nil {
		last := field.LastPrimaryKey()
		for _, ref := range field.References {
			ctx := ref.Context()
			if !ref.Primary() || ctx.ScopeAST != baseAST || ctx.Key.Range.Path != baseAST.Range.Path ||
				ref.DueToGlob() || ctx.ArrayItem != nil || ctx.ScopeMap == nil || d2ir.IsVar(ctx.ScopeMap) || variableKey(ctx.Key.Key) {
				continue
			}
			if remove {
				if deleteFromMap(ctx.Scope, ctx.Key) {
					removed = true
					pruneEmptyPropertyMaps(field, ctx.Scope, len(path)-property-1)
				}
			} else if ctx.Key == last {
				ctx.Key.SetScalar(mk.Value.ScalarBox())
				return true, nil
			}
		}
	}
	if remove {
		if removed || !active {
			return true, nil
		}
		mk.Value = d2ast.MakeValueBox(reset)
	}
	appendMapKey(baseAST, mk)
	return true, nil
}

// Remove empty style/label wrappers while keeping the object itself and any
// primary label alongside its former style map.
func pruneEmptyPropertyMaps(field *d2ir.Field, scope *d2ast.Map, levels int) {
	for levels > 0 && len(scope.Nodes) == 0 {
		field = d2ir.ParentField(field)
		if field == nil {
			return
		}
		for _, ref := range field.References {
			ctx := ref.Context()
			if ctx.Key.Value.Map == scope {
				if ctx.Key.Primary.Unbox() != nil {
					discardUnusedEditMap(ctx.Key, scope)
					return
				}
				deleteFromMap(ctx.Scope, ctx.Key)
				scope = ctx.Scope
				break
			}
		}
		levels--
	}
}

// Setting an inline label can reuse its original key without writing any child
// into the map allocated for the edit. Keep that key scalar in this case.
func discardUnusedEditMap(key *d2ast.Key, m *d2ast.Map) {
	if key.Value.Map == m && len(m.Nodes) == 0 {
		key.Value = d2ast.MakeValueBox(key.Primary.Unbox())
		key.Primary = d2ast.ScalarBox{}
	}
}

func appendUniqueMapKey(m *d2ast.Map, mk *d2ast.Key) {
	for _, n := range m.Nodes {
		if n.MapKey != nil && n.MapKey.D2OracleEquals(mk) && mk.Primary.Unbox() == nil {
			return
		}
	}
	appendMapKey(m, mk)
}

func appendMapKey(m *d2ast.Map, mk *d2ast.Key) {
	m.Nodes = append(m.Nodes, d2ast.MapNodeBox{
		MapKey: mk,
	})
	if len(m.Nodes) == 1 &&
		mk.Key != nil &&
		len(mk.Key.Path) > 0 {
		_, ok := d2ast.ReservedKeywords[mk.Key.Path[0].Unbox().ScalarString()]
		if ok {
			// Allow one line reserved key (like shape) maps.
			// TODO: This needs to be smarter as certain keys are only reserved in context.
			// e.g. all keys under style are reserved. And constraint is only reserved
			// under sql_table shapes.
			return
		}
	}
	if !m.IsFileMap() && m.Range.OneLine() {
		// This doesn't require any shenanigans to prevent consuming sibling spacing because
		// d2format will use the mapkey's range to determine whether to insert extra newlines.
		// See TestCreate/make_scope_multiline_spacing_2
		m.Range.End.Line++
	}
}

// A center is a local ID reference. Follow a rename in the same scope
// or clear it when the hub disappears. A local null also masks a center
// supplied by a shared class, without editing other instances.
func editCycleCenter(board *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, obj *d2graph.Object, replacement d2ast.String) error {
	owner := obj.Parent
	if owner == nil || owner.Cycle == nil || owner.Cycle.Center == "" || !strings.EqualFold(owner.Cycle.Center, obj.IDVal) {
		return nil
	}
	name := "layout.center"
	if owner.Parent != nil {
		name = owner.AbsID() + "." + name
	}
	key, err := d2parser.ParseMapKey(name)
	if err != nil {
		return err
	}
	key.Value = d2ast.MakeValueBox(&d2ast.Null{})
	if replacement != nil {
		key.Value = d2ast.MakeValueBox(d2ast.RawString(replacement.ScalarString(), false))
	}
	_, err = editShapeProperty(board, boardPath, baseAST, key, false)
	return err
}

func Delete(g *d2graph.Graph, boardPath []string, key string) (_ *d2graph.Graph, err error) {
	defer xdefer.Errorf(&err, "failed to delete %#v", key)

	mk, err := parseEditKey(key)
	if err != nil {
		return nil, err
	}

	if len(mk.Edges) > 1 {
		return nil, errors.New("can only delete one edge at a time")
	}

	if len(mk.Edges) == 1 {
		edgeTrimCommon(mk)
	}

	g, err = prepareArrayEdit(g, boardPath, mk)
	if err != nil {
		return nil, err
	}

	g, boardG, baseAST, err := editableBoard(g, boardPath, key)
	if err != nil {
		return nil, err
	}

	if handled, err := editShapeProperty(boardG, boardPath, baseAST, mk, true); handled || err != nil {
		if err != nil {
			return nil, err
		}
		return recompile(g)
	}

	if edge, ok := boardG.Root.HasEdge(mk); ok && edge.SequenceKey != nil {
		isVariable := variableSequenceMessage(edge)
		if isVariable && mk.EdgeKey != nil {
			return nil, OutsideScopeError{}
		}
		previous := baseAST.Nodes
		deleteSequenceMessage(boardG, baseAST, edge, mk)
		if len(boardPath) > 0 && !ReplaceBoardNode(g.AST, baseAST, boardPath) {
			return nil, fmt.Errorf("board %v AST not found", boardPath)
		}
		g2, err := recompile(g)
		if isVariable {
			// Indexed deletion works after a spread, but a direct map substitution
			// resolves later and can silently restore the edge. Keep the source
			// intact when this occurrence cannot be edited independently.
			baseAST.Nodes = previous
			if err == nil && len(GetBoardGraph(g2, boardPath).Edges) == len(boardG.Edges) {
				return nil, OutsideScopeError{}
			}
		}
		return g2, err
	}

	g2, err := deleteReserved(g, boardPath, baseAST, mk)
	if err != nil {
		return nil, err
	}
	// A request for an edge property can never mean deleting the edge itself.
	if g != g2 || mk.EdgeKey != nil {
		return g2, nil
	}

	if len(mk.Edges) == 1 {
		obj := boardG.Root
		if mk.Key != nil {
			var ok bool
			obj, ok = boardG.Root.HasChild(d2graph.Key(mk.Key))
			if !ok {
				return g, nil
			}
		}
		e, ok := obj.HasEdge(mk)
		if !ok {
			return g, nil
		}

		if err := checkConnectionEdit(boardG, e, nil); err != nil {
			return nil, err
		}

		imported := IsImportedEdge(baseAST, e)

		if imported || sparseEdgeFamily(obj, mk) {
			mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
			appendMapKey(baseAST, mk)
		} else {
			refs := e.References
			if len(boardPath) > 0 {
				refs := GetWriteableEdgeRefs(e, baseAST)
				if len(refs) != len(e.References) {
					mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
				}
			}

			if _, ok := mk.Value.Unbox().(*d2ast.Null); !ok {
				ref := refs[0]
				var refEdges []*d2ast.Edge
				for _, ref := range refs {
					refEdges = append(refEdges, ref.Edge)
				}
				ensureNode(g, refEdges, ref.ScopeObj, ref.Scope, ref.MapKey, ref.MapKey.Edges[ref.MapKeyEdgeIndex].Src, true)
				ensureNode(g, refEdges, ref.ScopeObj, ref.Scope, ref.MapKey, ref.MapKey.Edges[ref.MapKeyEdgeIndex].Dst, false)

				for i := len(e.References) - 1; i >= 0; i-- {
					ref := e.References[i]
					// Leave glob setters alone
					if !(ref.MapKey.EdgeIndex != nil && ref.MapKey.EdgeIndex.Glob) {
						deleteEdge(g, ref.Scope, ref.MapKey, ref.MapKeyEdgeIndex)
					}
				}

				edges, ok := obj.FindEdges(mk)
				if ok {
					for _, e2 := range edges {
						if e2.SourceIndex() <= e.SourceIndex() {
							continue
						}
						for i := len(e2.References) - 1; i >= 0; i-- {
							ref := e2.References[i]
							if ref.MapKey.EdgeIndex != nil && ref.MapKey.EdgeIndex.Int != nil {
								*ref.MapKey.EdgeIndex.Int--
							}
						}
					}
				}
			} else {
				// NOTE: it only needs to be after the last ref, but perhaps simplest and cleanest to append all nulls at the end
				appendMapKey(baseAST, mk)
			}
		}
		if len(boardPath) > 0 {
			replaced := ReplaceBoardNode(g.AST, baseAST, boardPath)
			if !replaced {
				return nil, fmt.Errorf("board %v AST not found", boardPath)
			}
			return recompile(g)
		}
		return recompile(boardG)
	}

	// A board alone may not compile: it flattens what it inherits.
	prevG, err := recompile(g)
	if err != nil {
		return nil, err
	}
	prevG = GetBoardGraph(prevG, boardPath)

	obj, ok := boardG.Root.HasChild(d2graph.Key(mk.Key))
	if !ok {
		return g, nil
	}

	if mappedGridCell(obj) || obj.GridMap != nil {
		defer rollbackEditOnError(g, boardPath, baseAST, &err)()
	}
	if mappedGridCell(obj) {
		if err := editGridCell(baseAST, obj, nil); err != nil {
			return nil, err
		}
	}
	if err := editHostShape(boardG, baseAST, obj, nil); err != nil {
		return nil, err
	}

	if err := editCycleCenter(boardG, boardPath, baseAST, obj, nil); err != nil {
		return nil, err
	}

	// A branch owns its timeline, a participant owns its activations,
	// a leaf shape owns its ports, and children of mapped cells have
	// no position in the parent grid. None can become siblings.
	if cascadeSequenceDelete(obj) || ownsOnlyPorts(obj) || sharedPort(obj) || (mappedGridCell(obj) && len(obj.ChildrenArray) != 0) {
		previous := baseAST.Nodes
		mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
		appendMapKey(baseAST, mk)
		if len(boardPath) > 0 && !ReplaceBoardNode(g.AST, baseAST, boardPath) {
			return nil, fmt.Errorf("board %v AST not found", boardPath)
		}
		result, err := recompile(g)
		if sharedPort(obj) {
			// A spread accepts a local null. A whole-map substitution
			// resolves later and can recreate the port.
			baseAST.Nodes = previous
			if err == nil && GetObj(result, boardPath, key) != nil {
				return nil, OutsideScopeError{}
			}
		}
		return result, err
	}

	imported := IsImportedObj(baseAST, obj)

	if imported {
		mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
		appendMapKey(baseAST, mk)
	} else {
		// Remove attached ports before hoisting a container's ordinary children.
		if stripped, err := withoutAttachedPorts(g, boardPath, obj); err != nil {
			return nil, err
		} else if stripped != g {
			return Delete(stripped, boardPath, key)
		}
		if freed, err := freeGridCells(g, boardPath, baseAST, obj); err != nil {
			return nil, err
		} else if freed != g {
			return Delete(freed, boardPath, key)
		}
		if len(boardPath) > 0 && !canEditReferences(obj, baseAST) {
			mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
		} else {
			g, err = renameConflictsToParent(g, boardPath, mk.Key)
			if err != nil {
				return nil, err
			}
			boardG = GetBoardGraph(g, boardPath)
			baseAST = boardG.BaseAST
			obj, ok = boardG.Root.HasChild(d2graph.Key(mk.Key))
			if !ok {
				return g, nil
			}
		}

		if _, ok := mk.Value.Unbox().(*d2ast.Null); !ok {
			boardG, err = deleteObject(boardG, baseAST, mk.Key, obj)
			if err != nil {
				return nil, err
			}

			if err := updateNear(prevG, boardG, &key, nil, false); err != nil {
				return nil, err
			}
		} else {
			appendMapKey(baseAST, mk)
		}
	}

	if len(boardPath) > 0 && !ReplaceBoardNode(g.AST, baseAST, boardPath) {
		return nil, fmt.Errorf("board %v AST not found", boardPath)
	}
	if len(boardPath) == 0 {
		g = boardG
	}
	result, err := recompile(g)
	if err == nil && obj.Port != nil && GetObj(result, boardPath, obj.Parent.AbsID()) == nil {
		// The last dotted port declaration may have been its owner's only reference.
		mk.Key.Path = mk.Key.Path[:len(mk.Key.Path)-1]
		appendMapKey(baseAST, mk)
		return recompile(g)
	}
	return result, err
}

// A flat declaration like vars.socket.side lives in the surrounding map,
// so a scope check alone cannot identify a shared variable definition.
func variableKey(k *d2ast.KeyPath) bool {
	return k != nil && slices.ContainsFunc(k.Path, func(part *d2ast.StringBox) bool {
		return d2ast.Keyword(part.Unbox()) == "vars"
	})
}

func sharedPort(obj *d2graph.Object) bool {
	return obj.Port != nil && slices.ContainsFunc(obj.References, func(r d2graph.Reference) bool {
		return r.IsVar || variableKey(r.Key)
	})
}

func ownsOnlyPorts(obj *d2graph.Object) bool {
	return len(obj.ChildrenArray) > 0 && !obj.IsContainer()
}

// Deleting a mixed container hoists only ordinary children. Work on a copy,
// so delta calculation is read-only and each edit sees current edge indexes
// (a single chain can touch several of the ports).
func withoutAttachedPorts(g *d2graph.Graph, path []string, owner *d2graph.Object) (*d2graph.Graph, error) {
	result := g
	for _, child := range owner.ChildrenArray {
		if child.Port == nil {
			continue
		}
		if sharedPort(child) {
			return nil, OutsideScopeError{}
		}
		var err error
		if result == g {
			result, err = recompile(g)
			if err != nil {
				return nil, err
			}
		}
		id := child.AbsID()
		result, err = Delete(result, path, id)
		if err != nil {
			return nil, err
		}
		if GetObj(result, path, id) != nil {
			return nil, OutsideScopeError{}
		}
	}
	return result, nil
}

// continuesChain reports whether the edge starts at the end of the previous one,
// as the second one in a -> b -> c does. They share the key of b.
func continuesChain(mk *d2ast.Key, i int) bool {
	return i > 0 && mk.Edges[i].Src == mk.Edges[i-1].Dst
}

// rewriteOuterPaths passes each path in m that leaves the block of a shape, such
// as _.x, to fn and stores the result. In m, which is depth levels inside the
// block, those paths start with more than depth underscores.
func rewriteOuterPaths(m *d2ast.Map, depth int, fn func(path []*d2ast.StringBox) ([]*d2ast.StringBox, error)) error {
	if m == nil {
		return nil
	}
	leaves := func(k *d2ast.KeyPath) bool {
		return k != nil && len(k.Path) > depth && k.Path[depth].Unbox().ScalarString() == "_"
	}
	rewrite := func(k *d2ast.KeyPath) error {
		if !leaves(k) {
			return nil
		}
		path, err := fn(k.Path[depth:])
		k.Path = append(k.Path[:depth:depth], path...)
		return err
	}
	for _, n := range m.Nodes {
		if n.MapKey == nil {
			continue
		}
		if len(n.MapKey.Edges) == 0 && n.MapKey.Key != nil && !leaves(n.MapKey.Key) {
			inner := depth
			for _, x := range n.MapKey.Key.Path {
				if x.Unbox().ScalarString() == "_" {
					inner--
				} else {
					inner++
				}
			}
			if err := rewriteOuterPaths(n.MapKey.Value.Map, inner, fn); err != nil {
				return err
			}
		}
		if err := rewrite(n.MapKey.Key); err != nil {
			return err
		}
		for i, e := range n.MapKey.Edges {
			if !continuesChain(n.MapKey, i) {
				if err := rewrite(e.Src); err != nil {
					return err
				}
			}
			if err := rewrite(e.Dst); err != nil {
				return err
			}
		}
	}
	return nil
}

// bumpChildrenUnderscores prepares m to move up one level.
func bumpChildrenUnderscores(m *d2ast.Map, depth int) {
	_ = rewriteOuterPaths(m, depth, func(path []*d2ast.StringBox) ([]*d2ast.StringBox, error) { return path[1:], nil })
}

// isPortGlobMapKey reports whether mk is a direct-child glob on the container
// being deleted that declares shape: port (e.g. `*: { shape: port }` or
// `*.shape: port`). Deeper globs like `sub.*.shape: port` stay attached to
// their hoisted sub-container and remain valid.
func isPortGlobMapKey(mk *d2ast.Key) bool {
	if mk == nil || mk.Key == nil || mk.Key.FirstGlob() != 0 {
		return false
	}
	if len(mk.Key.Path) == 2 && d2ast.Keyword(mk.Key.Path[1].Unbox()) == "shape" {
		if mk.Primary.Unbox() != nil && d2target.CanonicalShape(mk.Primary.Unbox().ScalarString()) == d2target.ShapePort {
			return true
		}
		if mk.Value.ScalarBox().Unbox() != nil && d2target.CanonicalShape(mk.Value.ScalarBox().Unbox().ScalarString()) == d2target.ShapePort {
			return true
		}
	}
	if len(mk.Key.Path) == 1 && mk.Value.Map != nil {
		for _, cn := range mk.Value.Map.Nodes {
			if cn.MapKey == nil || cn.MapKey.Key == nil || len(cn.MapKey.Key.Path) != 1 {
				continue
			}
			if d2ast.Keyword(cn.MapKey.Key.Path[0].Unbox()) != "shape" {
				continue
			}
			if cn.MapKey.Primary.Unbox() != nil && d2target.CanonicalShape(cn.MapKey.Primary.Unbox().ScalarString()) == d2target.ShapePort {
				return true
			}
			if cn.MapKey.Value.ScalarBox().Unbox() != nil && d2target.CanonicalShape(cn.MapKey.Value.ScalarBox().Unbox().ScalarString()) == d2target.ShapePort {
				return true
			}
		}
	}
	return false
}

func hoistRefChildren(g *d2graph.Graph, key *d2ast.KeyPath, ref d2graph.Reference) {
	if ref.MapKey == nil || ref.MapKey.Value.Map == nil {
		return
	}

	bumpChildrenUnderscores(ref.MapKey.Value.Map, 0)
	scopeKey, scope := findNearestParentScope(g, key)
	for i := 0; i < len(ref.MapKey.Value.Map.Nodes); i++ {
		n := ref.MapKey.Value.Map.Nodes[i]
		if n.MapKey == nil {
			continue
		}
		if n.MapKey.Key != nil {
			if reservedField(d2ast.Keyword(n.MapKey.Key.Path[0].Unbox()), false) || isPortGlobMapKey(n.MapKey) {
				continue
			}
		}
		scopeKey := cloneKey(scopeKey)
		scopeKey.Path = scopeKey.Path[:len(scopeKey.Path)-1]
		if n.MapKey.Key != nil {
			scopeKey.Path = append(scopeKey.Path, n.MapKey.Key.Path...)
		}
		if len(scopeKey.Path) > 0 {
			n.MapKey.Key = scopeKey
		}
		scope.InsertBefore(ref.MapKey, n.Unbox())
	}
}

// renameConflictsToParent renames would-be ID conflicts.
func renameConflictsToParent(g *d2graph.Graph, boardPath []string, key *d2ast.KeyPath) (*d2graph.Graph, error) {
	boardG := GetBoardGraph(g, boardPath)
	obj, ok := boardG.Root.HasChild(d2graph.Key(key))
	if !ok {
		return g, nil
	}
	if obj.Port != nil || obj.Shape.Value == d2target.ShapeSQLTable || obj.Shape.Value == d2target.ShapeClass {
		return g, nil
	}

	// Usually ignore the object when generating, but if a sibling has the same ID, can't ignore
	ignored := obj
	for _, ch := range obj.ChildrenArray {
		if strings.EqualFold(ch.ID, obj.ID) {
			ignored = nil
			break
		}
	}

	// The keys of obj can spell its path in different ways, such as _.App and app.
	objKey, err := d2parser.ParseKey(obj.AbsID())
	if err != nil {
		return nil, err
	}
	parentKey := cloneKey(objKey)
	parentKey.Path = parentKey.Path[:len(parentKey.Path)-1]

	// Keep a list of newly generated IDs, so that generateUniqueKey considers them for conflict
	var newIDs []string
	// If we already renamed the key from another reference, no need to touch
	dedupedRenames := map[string]struct{}{}
	for _, ref := range obj.References {
		var absKeys []*d2ast.KeyPath

		if len(ref.Key.Path)-1 == ref.KeyPathIndex {
			if ref.MapKey == nil || ref.MapKey.Value.Map == nil {
				continue
			}
			var mapKeys []*d2ast.KeyPath
			for _, n := range ref.MapKey.Value.Map.Nodes {
				if n.MapKey == nil || n.MapKey.HasKeyArray() {
					continue // an array here belongs to an inherited board
				}
				if n.MapKey.Key != nil {
					if reservedField(d2ast.Keyword(n.MapKey.Key.Path[0].Unbox()), false) {
						continue
					}
					mapKeys = append(mapKeys, n.MapKey.Key)
				}
				for _, e := range n.MapKey.Edges {
					mapKeys = append(mapKeys, e.Src)
					mapKeys = append(mapKeys, e.Dst)
				}
			}
			for _, k := range mapKeys {
				if len(k.Path) == 0 {
					// Only shape paths introduce child names that can collide.
					continue
				}
				absKey := cloneKey(objKey)
				absKey.Path = append(absKey.Path, k.Path[0])
				absKeys = append(absKeys, absKey)
			}
		} else if !setsOwnProperty(ref) {
			absKey := cloneKey(objKey)
			absKey.Path = append(absKey.Path, ref.Key.Path[ref.KeyPathIndex+1])
			absKeys = append(absKeys, absKey)
		}

		renames := make(map[string]string)
		for _, absKey := range absKeys {
			ida := d2graph.Key(absKey)
			absKeyStr := strings.Join(ida, ".")
			if _, ok := dedupedRenames[strings.ToLower(absKeyStr)]; ok {
				continue
			}
			// Frame-local participant declarations and message endpoints already
			// belong to the diagram. Only actual frame children will be hoisted.
			if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup {
				if _, exists := boardG.Root.HasChild(ida); !exists {
					continue
				}
			}
			// Stale reference
			dedupedRenames[strings.ToLower(absKeyStr)] = struct{}{}
			// Do not consider the parent for conflicts, assume the parent will be deleted
			if strings.EqualFold(ida[len(ida)-1], ida[len(ida)-2]) {
				continue
			}

			hoistedAbsKey := cloneKey(parentKey)
			hoistedAbsKey.Path = append(hoistedAbsKey.Path, absKey.Path[len(absKey.Path)-1])

			// Can't generate a key that'd conflict with a sibling, whichever reference names it
			var siblingHoistedIDs []string
			for _, ch := range obj.ChildrenArray {
				if _, ok := dedupedRenames[strings.ToLower(ch.AbsID())]; !ok {
					siblingHoistedIDs = append(siblingHoistedIDs, strings.Join(append(d2graph.Key(parentKey), ch.ID), "."))
				}
			}

			uniqueKeyStr, _, err := generateUniqueKey(boardG, strings.Join(d2graph.Key(hoistedAbsKey), "."), ignored, append(newIDs, siblingHoistedIDs...))
			if err != nil {
				return nil, err
			}
			newIDs = append(newIDs, uniqueKeyStr)
			uniqueKey, err := d2parser.ParseKey(uniqueKeyStr)
			if err != nil {
				return nil, err
			}

			renamedKey := cloneKey(absKey)
			renamedKey.Path[len(renamedKey.Path)-1].Unbox().SetString(uniqueKey.Path[len(uniqueKey.Path)-1].Unbox().ScalarString())

			renamedKeyStr := strings.Join(d2graph.Key(renamedKey), ".")
			if absKeyStr != renamedKeyStr {
				renames[absKeyStr] = renamedKeyStr
			}
			dedupedRenames[strings.ToLower(renamedKeyStr)] = struct{}{}
		}
		// We need to rename in a conflict-free order
		// E.g. imagine you have children `Text 4` and `Text`.
		// `Text 4` would get renamed to `Text` and `Text` gets renamed to `Text 2`
		// But if we follow that order, then both would get named to `Text 2`
		// So order such that the ones that have a conflict are done last, after the no-conflict ones are done
		// A cycle would never occur, as the uniqueness constraint is guaranteed
		var renameOrder []string
		for k, v := range renames {
			// conflict
			if _, ok := renames[v]; ok {
				renameOrder = append(renameOrder, k)
			} else {
				renameOrder = append([]string{k}, renameOrder...)
			}
		}
		for _, k := range renameOrder {
			var err error
			g, err = move(g, boardPath, k, renames[k], false)
			if err != nil {
				return nil, err
			}
		}
		boardG = GetBoardGraph(g, boardPath)
	}
	return g, nil
}

func isShapeOptionKey(path []*d2ast.StringBox) bool {
	if len(path) < 2 {
		return false
	}
	if d2ast.Keyword(path[len(path)-2].Unbox()) != "shape" {
		return false
	}
	if len(path) >= 3 {
		switch d2ast.Keyword(path[len(path)-3].Unbox()) {
		case "annotation", "icon", "source-arrowhead", "target-arrowhead":
			return false
		}
	}
	last := path[len(path)-1].Unbox()
	if !last.IsUnquoted() {
		return false
	}
	switch strings.ToLower(last.ScalarString()) {
	case "src", "fit", "position", "primary-key":
		return true
	default:
		return d2target.UnqualifiedShapeOptionValues(last.ScalarString()) != nil
	}
}

func shapeOptionValidFor(shape, opt string) bool {
	switch d2target.CanonicalShape(shape) {
	case d2target.ShapeImage:
		return opt == "src" || opt == "fit" || opt == "position"
	case d2target.ShapeSQLTable:
		return opt == "primary-key"
	default:
		return d2target.FindShapeOption(shape, opt) != nil
	}
}

func hasExternalRef(baseAST *d2ast.Map, obj *d2graph.Object) bool {
	for _, ref := range obj.References {
		if ref.ScopeAST != baseAST || ref.Key.Range.Path != baseAST.Range.Path || ref.MapKey.HasGlob() || ref.IsVar {
			return true
		}
	}
	return false
}

func inspectASTKey(m *d2ast.Map, target *d2ast.Key, inClass, inVars, inGlob bool) (found, isClass, isVars, isGlob bool) {
	if m == nil || target == nil {
		return false, false, false, false
	}
	for _, n := range m.Nodes {
		mk := n.MapKey
		if mk == nil {
			continue
		}
		keyInClass := inClass
		keyInVars := inVars
		if (!keyInClass || !keyInVars) && mk.Key != nil {
			for _, seg := range mk.Key.Path {
				switch d2ast.Keyword(seg.Unbox()) {
				case "classes":
					keyInClass = true
				case "vars":
					keyInVars = true
				}
			}
		}
		// An array shares its properties across every shape or connection.
		keyInGlob := inGlob || mk.HasGlob() || mk.HasEndpointArray() || mk.HasKeyArray()
		if mk == target {
			return true, keyInClass, keyInVars, keyInGlob
		}
		if mk.Value.Map != nil {
			if f, c, v, g := inspectASTKey(mk.Value.Map, target, keyInClass, keyInVars, keyInGlob); f {
				return true, c, v, g
			}
		}
	}
	return false, false, false, false
}

func isWriteableASTKey(baseAST *d2ast.Map, mk *d2ast.Key) bool {
	if mk == nil || mk.Range.Path != baseAST.Range.Path || mk.HasGlob() {
		return false
	}
	found, inClass, inVars, inGlob := inspectASTKey(baseAST, mk, false, false, false)
	return found && !inClass && !inVars && !inGlob
}

type astOrderingBarrier struct {
	parent *d2ast.Map
	index  int
}

func mapContainsASTKey(m *d2ast.Map, target *d2ast.Key) bool {
	if m == nil || target == nil {
		return false
	}
	for _, n := range m.Nodes {
		mk := n.MapKey
		if mk == nil {
			continue
		}
		if mk == target {
			return true
		}
		if mk.Value.Map != nil && mapContainsASTKey(mk.Value.Map, target) {
			return true
		}
	}
	return false
}

func keyBlockedByBarrier(barrier *astOrderingBarrier, candidate *d2ast.Key) bool {
	if barrier == nil || barrier.parent == nil || candidate == nil {
		return false
	}
	limit := barrier.index
	if limit >= len(barrier.parent.Nodes) {
		limit = len(barrier.parent.Nodes) - 1
	}
	for i := 0; i <= limit; i++ {
		mk := barrier.parent.Nodes[i].MapKey
		if mk == nil {
			continue
		}
		if mk == candidate || mapContainsASTKey(mk.Value.Map, candidate) {
			return true
		}
	}
	return false
}

func findOutermostGlobBarrier(m *d2ast.Map, target *d2ast.Key) (*astOrderingBarrier, bool) {
	if m == nil || target == nil {
		return nil, false
	}
	for i, n := range m.Nodes {
		mk := n.MapKey
		if mk == nil {
			continue
		}
		skip := false
		if mk.Key != nil {
			for _, seg := range mk.Key.Path {
				kw := d2ast.Keyword(seg.Unbox())
				if kw == "classes" || kw == "vars" {
					skip = true
					break
				}
			}
		}
		if skip {
			continue
		}
		if mk.HasGlob() {
			if mk == target || mapContainsASTKey(mk.Value.Map, target) {
				return &astOrderingBarrier{parent: m, index: i}, true
			}
			continue
		}
		if mk.Value.Map != nil {
			if b, ok := findOutermostGlobBarrier(mk.Value.Map, target); ok {
				return b, true
			}
		}
	}
	return nil, false
}

func scalarHasSubstitution(s d2ast.Scalar) bool {
	switch v := s.(type) {
	case *d2ast.UnquotedString:
		for _, box := range v.Value {
			if box.Substitution != nil {
				return true
			}
		}
	case *d2ast.DoubleQuotedString:
		for _, box := range v.Value {
			if box.Substitution != nil {
				return true
			}
		}
	}
	return false
}

func keyHasScalarSubstitution(mk *d2ast.Key) bool {
	if mk == nil {
		return false
	}
	return scalarHasSubstitution(mk.Value.ScalarBox().Unbox()) || scalarHasSubstitution(mk.Primary.Unbox())
}

func mapHasSpreadSubstitution(m *d2ast.Map) bool {
	if m == nil {
		return false
	}
	for _, n := range m.Nodes {
		if n.Substitution != nil {
			return true
		}
	}
	return false
}

func resolveStyleScalar(attrs d2graph.Attributes, reservedParts []string) *d2graph.Scalar {
	if len(reservedParts) < 2 || !strings.EqualFold(reservedParts[0], "style") {
		return nil
	}
	switch strings.ToLower(reservedParts[1]) {
	case "fill-pattern":
		if len(reservedParts) == 3 && strings.EqualFold(reservedParts[2], "color") {
			return attrs.Style.FillPatternColor
		}
		if len(reservedParts) == 2 {
			return attrs.Style.FillPattern
		}
	case "opacity":
		return attrs.Style.Opacity
	case "stroke":
		return attrs.Style.Stroke
	case "fill":
		return attrs.Style.Fill
	case "stroke-width":
		return attrs.Style.StrokeWidth
	case "stroke-dash":
		return attrs.Style.StrokeDash
	case "border-radius":
		return attrs.Style.BorderRadius
	case "shadow":
		return attrs.Style.Shadow
	case "3d":
		return attrs.Style.ThreeDee
	case "multiple":
		return attrs.Style.Multiple
	case "double-border":
		return attrs.Style.DoubleBorder
	case "font":
		return attrs.Style.Font
	case "font-size":
		return attrs.Style.FontSize
	case "font-color":
		return attrs.Style.FontColor
	case "animated":
		return attrs.Style.Animated
	case "bold":
		return attrs.Style.Bold
	case "italic":
		return attrs.Style.Italic
	case "underline":
		return attrs.Style.Underline
	case "text-transform":
		return attrs.Style.TextTransform
	case "filled":
		return attrs.Style.Filled
	}
	return nil
}

func findTargetStyleOrderingBarrier(g *d2graph.Graph, baseAST *d2ast.Map, mk *d2ast.Key) *astOrderingBarrier {
	if g == nil || baseAST == nil || mk == nil {
		return nil
	}
	type ancestorStep struct {
		scope    *d2ast.Map
		childKey *d2ast.Key
	}
	var steps []ancestorStep
	curScope := baseAST
	obj := g.Root
	var reservedParts []string

	if mk.Key != nil {
		parts := d2graph.Key(mk.Key)
		for i, idel := range parts {
			if len(mk.Edges) == 0 && reservedField(d2ast.Keyword(mk.Key.Path[i].Unbox()), obj == g.Root) {
				reservedParts = parts[i:]
				break
			}
			o, ok := obj.HasChild([]string{idel})
			if !ok {
				return nil
			}
			if len(mk.Edges) == 1 || (i+1 < len(parts) && !reservedField(d2ast.Keyword(mk.Key.Path[i+1].Unbox()), false)) {
				// Track container map descent so outer globs can block entering earlier containers.
				if o.Map != nil {
					for _, ref := range o.References {
						if ref.MapKey != nil && ref.MapKey.Value.Map == o.Map && isWriteableASTKey(baseAST, ref.MapKey) {
							steps = append(steps, ancestorStep{scope: curScope, childKey: ref.MapKey})
							curScope = o.Map
							break
						}
					}
				}
			}
			obj = o
		}
	}

	var attrs d2graph.Attributes
	targetRefKeys := make(map[*d2ast.Key]struct{})
	var targetPrimaryMap *d2ast.Map
	if len(mk.Edges) == 1 {
		if mk.EdgeIndex == nil || mk.EdgeKey == nil {
			return nil
		}
		edge, ok := obj.HasEdge(mk)
		if !ok {
			return nil
		}
		attrs = edge.Attributes
		reservedParts = d2graph.Key(mk.EdgeKey)
		for _, ref := range edge.References {
			if ref.MapKey != nil {
				targetRefKeys[ref.MapKey] = struct{}{}
				if targetPrimaryMap == nil && ref.MapKey.Value.Map != nil && ref.MapKey.EdgeKey == nil && isWriteableASTKey(baseAST, ref.MapKey) {
					targetPrimaryMap = ref.MapKey.Value.Map
				}
			}
		}
	} else {
		attrs = obj.Attributes
		targetPrimaryMap = obj.Map
		for _, ref := range obj.References {
			if ref.MapKey != nil {
				targetRefKeys[ref.MapKey] = struct{}{}
			}
		}
	}

	attrScalar := resolveStyleScalar(attrs, reservedParts)
	if attrScalar == nil || attrScalar.MapKey == nil {
		return nil
	}

	found, _, inVars, inGlob := inspectASTKey(baseAST, attrScalar.MapKey, false, false, false)
	if !found {
		return nil
	}
	if inGlob {
		b, _ := findOutermostGlobBarrier(baseAST, attrScalar.MapKey)
		return b
	}
	if !inVars {
		return nil
	}

	// For styles inherited from vars, block writing into any earlier declaration
	// that precedes a glob (e.g. `*: ${swatch}`) or a substitution reference on
	// the target itself (e.g. `x: ${swatch}` or a later `x: { ...${swatch} }`).
	findInMap := func(m *d2ast.Map) *astOrderingBarrier {
		if m == nil {
			return nil
		}
		for i := len(m.Nodes) - 1; i >= 0; i-- {
			if m.Nodes[i].Substitution != nil {
				return &astOrderingBarrier{parent: m, index: i}
			}
			nmk := m.Nodes[i].MapKey
			if nmk == nil {
				continue
			}
			if nmk.HasGlob() {
				return &astOrderingBarrier{parent: m, index: i}
			}
			if _, ok := targetRefKeys[nmk]; ok {
				if keyHasScalarSubstitution(nmk) {
					return &astOrderingBarrier{parent: m, index: i}
				}
				if nmk.Value.Map != nil && nmk.Value.Map != targetPrimaryMap && mapHasSpreadSubstitution(nmk.Value.Map) {
					return &astOrderingBarrier{parent: m, index: i}
				}
			}
		}
		return nil
	}

	for _, step := range steps {
		if b := findInMap(step.scope); b != nil && keyBlockedByBarrier(b, step.childKey) {
			return b
		}
	}
	return findInMap(curScope)
}

func restoreASTSource(m *d2ast.Map, origSource string) {
	if m == nil || d2format.Format(m) == origSource {
		return
	}
	if restored, err := d2parser.Parse(m.Range.Path, strings.NewReader(origSource), nil); err == nil {
		m.Nodes = restored.Nodes
	}
}

func rollbackEditOnError(g *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, err *error) func() {
	origSource := d2format.Format(g.AST)
	var origBaseSource string
	if len(boardPath) > 0 {
		origBaseSource = d2format.Format(baseAST)
	}
	return func() {
		if *err != nil {
			restoreGraphOnError(g, boardPath, baseAST, origSource, origBaseSource)
		}
	}
}

func restoreGraphOnError(g *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, origSource, origBaseSource string) {
	if g == nil || g.AST == nil {
		return
	}
	if d2format.Format(g.AST) == origSource && (len(boardPath) == 0 || d2format.Format(baseAST) == origBaseSource) {
		return
	}
	if restored, _, err := d2compiler.Compile(g.AST.Range.Path, strings.NewReader(origSource), &d2compiler.CompileOptions{
		FS: g.FS,
	}); err == nil {
		origAST := g.AST
		*g = *restored
		// Keep any caller-held reference to the pre-call AST map synchronized
		// with the restored source while g itself points into restored.AST.
		origAST.Nodes = restored.AST.Nodes
	} else {
		restoreASTSource(g.AST, origSource)
	}
	if len(boardPath) > 0 {
		restoreASTSource(baseAST, origBaseSource)
	}
}

func isFillPatternColorParts(parts []string) bool {
	return len(parts) == 3 &&
		strings.EqualFold(parts[0], "style") &&
		strings.EqualFold(parts[1], "fill-pattern") &&
		strings.EqualFold(parts[2], "color")
}

func isFillPatternPathParts(parts []string) bool {
	return isFillPatternColorParts(parts) ||
		(len(parts) == 2 &&
			strings.EqualFold(parts[0], "style") &&
			strings.EqualFold(parts[1], "fill-pattern"))
}

func isFillPatternPath(path []*d2ast.StringBox) bool {
	if len(path) != 2 && len(path) != 3 {
		return false
	}
	parts := make([]string, len(path))
	for i, seg := range path {
		s := seg.Unbox()
		if s == nil || !s.IsUnquoted() {
			return false
		}
		parts[i] = s.ScalarString()
	}
	return isFillPatternPathParts(parts)
}

func isReservedDeleteKeyPath(kp *d2ast.KeyPath) bool {
	if kp == nil || len(kp.Path) == 0 {
		return false
	}
	last := kp.Path[len(kp.Path)-1].Unbox()
	if reservedField(d2ast.Keyword(last), len(kp.Path) == 1) {
		return true
	}
	if len(kp.Path) >= 3 &&
		d2ast.Keyword(kp.Path[len(kp.Path)-3].Unbox()) == "style" &&
		d2ast.Keyword(kp.Path[len(kp.Path)-2].Unbox()) == "fill-pattern" &&
		last != nil && strings.EqualFold(last.ScalarString(), "color") && last.IsUnquoted() {
		return true
	}
	return false
}

func hasBoardIRField(g *d2graph.Graph, boardPath []string, path []d2ast.String) (bool, error) {
	root := g.RootBoard()
	ir, _, err := d2ir.Compile(root.AST, &d2ir.CompileOptions{FS: root.FS})
	if err != nil {
		return false, err
	}
	boardIR := ir.FindBoardRoot(boardPath)
	if boardIR == nil {
		return false, nil
	}
	return boardIR.GetField(path...) != nil, nil
}

func hasBoardIREdgeField(g *d2graph.Graph, boardPath []string, mk *d2ast.Key, path []d2ast.String) (bool, error) {
	eids := d2ir.NewEdgeIDs(mk)
	if len(eids) != 1 {
		return false, nil
	}
	root := g.RootBoard()
	ir, _, err := d2ir.Compile(root.AST, &d2ir.CompileOptions{FS: root.FS})
	if err != nil {
		return false, err
	}
	scopeIR := ir.FindBoardRoot(boardPath)
	if scopeIR == nil {
		return false, nil
	}
	if mk.Key != nil {
		f := scopeIR.GetField(mk.Key.IDA()...)
		if f == nil || f.Map() == nil {
			return false, nil
		}
		scopeIR = f.Map()
	}
	for _, edgeIR := range scopeIR.GetEdges(eids[0], nil, nil) {
		if edgeIR.Map() != nil && edgeIR.Map().GetField(path...) != nil {
			return true, nil
		}
	}
	return false, nil
}

func deleteReserved(g *d2graph.Graph, boardPath []string, baseAST *d2ast.Map, mk *d2ast.Key) (_ *d2graph.Graph, err error) {
	targetKey := mk.Key
	if len(mk.Edges) == 1 {
		if mk.EdgeKey == nil {
			return g, nil
		}
		targetKey = mk.EdgeKey
	}
	isShapeOpt := len(mk.Edges) == 0 && isShapeOptionKey(targetKey.Path)
	if !isShapeOpt && !isReservedDeleteKeyPath(targetKey) {
		return g, nil
	}

	defer rollbackEditOnError(g, boardPath, baseAST, &err)()

	var e *d2graph.Edge
	var ok bool
	obj := g.Root
	if len(boardPath) > 0 {
		boardG := GetBoardGraph(g, boardPath)
		if boardG == nil {
			return nil, fmt.Errorf("board %v not found", boardPath)
		}
		obj = boardG.Root
	}
	if len(mk.Edges) == 1 {
		if mk.Key != nil {
			var ok bool
			obj, ok = obj.HasChild(d2graph.Key(mk.Key))
			if !ok {
				return g, nil
			}
		}
		e, ok = obj.HasEdge(mk)
		if !ok {
			return g, nil
		}
		imported := IsImportedEdge(baseAST, e)

		deleted := deleteEdgeField(baseAST, e, targetKey.Path)
		isFillPattern := isFillPatternPath(targetKey.Path)
		if !deleted && (imported || (isFillPattern && len(boardPath) > 0)) {
			mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
			appendMapKey(baseAST, mk)
		} else if isFillPattern {
			if exists, err := hasBoardIREdgeField(g, boardPath, mk, targetKey.IDA()); err != nil {
				return nil, err
			} else if exists {
				mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
				appendMapKey(baseAST, mk)
			}
		}
		if len(boardPath) > 0 {
			if !ReplaceBoardNode(g.AST, baseAST, boardPath) {
				return nil, fmt.Errorf("board %v AST not found", boardPath)
			}
		}
		return recompile(g)
	}

	imported := false
	parts := d2graph.Key(targetKey)
	for i, id := range parts {
		if keyword := d2ast.Keyword(targetKey.Path[i].Unbox()); reservedField(keyword, obj.Parent == nil) {
			fieldPath := targetKey.Path[i:]
			if keyword == "shape" {
				if len(fieldPath) > 2 {
					break
				}
				if len(fieldPath) == 2 {
					opt := strings.ToLower(fieldPath[1].Unbox().ScalarString())
					if !shapeOptionValidFor(obj.Shape.Value, opt) {
						break
					}
					deleted, err := deleteObjField(g, boardPath, baseAST, obj, fieldPath)
					if err != nil {
						return nil, err
					}
					if !deleted {
						exists, err := hasBoardIRField(g, boardPath, targetKey.IDA())
						if err != nil {
							return nil, err
						}
						if exists {
							mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
							appendMapKey(baseAST, mk)
						}
					}
					break
				}
				if _, err := deleteObjField(g, boardPath, baseAST, obj, fieldPath); err != nil {
					return nil, err
				}
				exists, err := hasBoardIRField(g, boardPath, targetKey.IDA())
				if err != nil {
					return nil, err
				}
				if exists {
					mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
					appendMapKey(baseAST, mk)
				}
				break
			}
			if keyword == "layout" || isFillPatternPath(fieldPath) {
				if _, err := deleteObjField(g, boardPath, baseAST, obj, fieldPath); err != nil {
					return nil, err
				}
				exists, err := hasBoardIRField(g, boardPath, targetKey.IDA())
				if err != nil {
					return nil, err
				}
				if exists {
					mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
					appendMapKey(baseAST, mk)
				}
				break
			}
			if (i < len(parts)-1 && (keyword == "style" || keyword == "label")) || keyword == "icon" ||
				keyword == "near" || keyword == "tooltip" || keyword == "annotation" || keyword == "width" || keyword == "height" ||
				keyword == "left" || keyword == "top" || keyword == "link" {
				deleted, err := deleteObjField(g, boardPath, baseAST, obj, fieldPath)
				if err != nil {
					return nil, err
				}
				inherited := imported || (obj.Parent != nil && len(boardPath) > 0 && hasExternalRef(baseAST, obj))
				if !deleted && (inherited || gridCellFit(obj, keyword)) {
					mk.Value = d2ast.MakeValueBox(&d2ast.Null{})
					appendMapKey(baseAST, mk)
				}
			}
			break
		}
		obj, ok = obj.HasChild([]string{id})
		if !ok {
			return nil, fmt.Errorf("object not found")
		}
		imported = IsImportedObj(baseAST, obj)
	}

	if len(boardPath) > 0 {
		if !ReplaceBoardNode(g.AST, baseAST, boardPath) {
			return nil, fmt.Errorf("board %v AST not found", boardPath)
		}
	}
	return recompile(g)
}

// Property paths may be split across nested maps and dotted assignments.
// Only unquoted property names consume a component of the requested path.
func remainingFieldPath(target, prefix []*d2ast.StringBox) ([]*d2ast.StringBox, bool) {
	n := min(len(target), len(prefix))
	for i, part := range prefix[:n] {
		lhs, rhs := part.Unbox(), target[i].Unbox()
		if lhs == nil || rhs == nil || !lhs.IsUnquoted() || !rhs.IsUnquoted() || !strings.EqualFold(lhs.ScalarString(), rhs.ScalarString()) {
			return nil, false
		}
	}
	return target[n:], true
}

func deleteMapField(m *d2ast.Map, path []*d2ast.StringBox) (deleted bool) {
	for i := len(m.Nodes) - 1; i >= 0; i-- {
		key := m.Nodes[i].MapKey
		if key == nil || key.Key == nil || key.HasKeyArray() || len(key.Edges) != 0 {
			continue
		}
		rest, matches := remainingFieldPath(path, key.Key.Path)
		if !matches {
			continue
		}
		if len(rest) != 0 {
			child := key.Value.Map
			if child == nil || !deleteMapField(child, rest) {
				continue
			}
			deleted = true
			if len(child.Nodes) == 0 && key.Primary.Unbox() != nil {
				discardUnusedEditMap(key, child)
				continue
			}
			if len(child.Nodes) != 0 {
				continue
			}
		}
		m.Nodes = append(m.Nodes[:i], m.Nodes[i+1:]...)
		deleted = true
	}
	return deleted
}

func deleteEdgeField(ast *d2ast.Map, e *d2graph.Edge, path []*d2ast.StringBox) (deleted bool) {
	for _, ref := range e.References {
		if len(ref.MapKey.Edges) > 1 || ref.MapKey.Range.Path != ast.Range.Path || !isWriteableASTKey(ast, ref.MapKey) {
			continue
		}
		rest := path
		if key := ref.MapKey.EdgeKey; key != nil {
			var matches bool
			rest, matches = remainingFieldPath(path, key.Path)
			if !matches {
				continue
			}
		}
		if len(rest) == 0 {
			if deleteFromMap(ref.Scope, ref.MapKey) {
				deleted = true
			}
		} else if m := ref.MapKey.Value.Map; m != nil && deleteMapField(m, rest) {
			deleted = true
			if ref.MapKey.EdgeKey != nil && len(ref.MapKey.EdgeKey.Path) > 0 && len(m.Nodes) == 0 {
				if ref.MapKey.Primary.Unbox() != nil {
					discardUnusedEditMap(ref.MapKey, m)
				} else {
					deleteFromMap(ref.Scope, ref.MapKey)
				}
			}
		}
	}
	return deleted
}

func deleteObjField(g *d2graph.Graph, boardPath []string, ast *d2ast.Map, obj *d2graph.Object, path []*d2ast.StringBox) (deleted bool, _ error) {
	if obj.Parent == nil {
		return deleteMapField(ast, path), nil
	}
	objK, err := d2parser.ParseKey(obj.AbsID())
	if err != nil {
		return false, err
	}
	type removedRef struct {
		scope *d2ast.Map
		index int
		node  d2ast.MapNodeBox
		ref   d2graph.Reference
	}
	var removed []removedRef
	removeRef := func(ref d2graph.Reference) bool {
		idx := slices.IndexFunc(ref.Scope.Nodes, func(n d2ast.MapNodeBox) bool {
			return n.MapKey == ref.MapKey
		})
		if idx < 0 {
			return false
		}
		removed = append(removed, removedRef{
			scope: ref.Scope,
			index: idx,
			node:  ref.Scope.Nodes[idx],
			ref:   ref,
		})
		ref.Scope.Nodes = append(ref.Scope.Nodes[:idx], ref.Scope.Nodes[idx+1:]...)
		return true
	}
	for _, ref := range obj.References {
		if ref.InEdge() {
			continue
		}
		if ref.ScopeAST != ast || ref.Key.Range.Path != ast.Range.Path || ref.MapKey.HasGlob() || ref.IsVar || !isWriteableASTKey(ast, ref.MapKey) {
			continue
		}
		suffix := ref.Key.Path[ref.KeyPathIndex+1:]
		rest, matches := remainingFieldPath(path, suffix)
		if !matches {
			continue
		}
		if len(rest) > 0 {
			if m := ref.MapKey.Value.Map; m != nil && deleteMapField(m, rest) {
				deleted = true
				if len(suffix) > 0 && len(m.Nodes) == 0 {
					if ref.MapKey.Primary.Unbox() != nil {
						discardUnusedEditMap(ref.MapKey, m)
					} else {
						removeRef(ref)
					}
				}
			}
		} else if removeRef(ref) {
			deleted = true
		}
	}
	if len(removed) > 0 {
		// Check IR presence once after removing all matching flat references so
		// paired fields like a.shape and a.shape.src (or an inherited image
		// missing src before a.shape: null is appended) do not fail mid-deletion.
		exists, err := hasBoardIRField(g, boardPath, objK.IDA())
		if err != nil {
			return false, err
		}
		if !exists {
			// The object itself disappeared; restore its first reference as a bare key.
			first := removed[0]
			pos := min(first.index, len(first.scope.Nodes))
			first.scope.Nodes = slices.Insert(first.scope.Nodes, pos, first.node)
			first.ref.MapKey.Primary = d2ast.ScalarBox{}
			first.ref.MapKey.Value = d2ast.ValueBox{}
			first.ref.Key.Path = first.ref.Key.Path[:first.ref.KeyPathIndex+1]
		}
	}
	return deleted, nil
}

func deleteObject(g *d2graph.Graph, baseAST *d2ast.Map, key *d2ast.KeyPath, obj *d2graph.Object) (*d2graph.Graph, error) {
	if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup {
		if err := unwrapMessageIndexes(g, baseAST, obj); err != nil {
			return nil, err
		}
	}
	var refEdges []*d2ast.Edge
	for _, ref := range obj.References {
		if ref.InEdge() {
			refEdges = append(refEdges, ref.MapKey.Edges[ref.MapKeyEdgeIndex])
		}
	}

	parentRefs := 0
	if obj.Parent != nil {
		parentRefs = len(obj.Parent.References)
	}
	for i := len(obj.References) - 1; i >= 0; i-- {
		ref := obj.References[i]

		if len(ref.MapKey.Edges) == 0 {
			if obj.Port != nil || mappedGridCell(obj) {
				// A leaf's dotted options must not be promoted to the owner
				// (svc.p.shape or grid.cell.width must disappear with the leaf).
				deleteFromMap(ref.Scope, ref.MapKey)
				continue
			}
			if setsOwnProperty(ref) {
				// Delete x.style.fill: red like a plain x.
				ref.Key.Path = ref.Key.Path[:ref.KeyPathIndex+1]
				ref.MapKey.Value = d2ast.ValueBox{}
			}
			isSuffix := ref.KeyPathIndex == len(ref.Key.Path)-1
			if isSuffix && ref.MapKey != nil {
				ref.MapKey.Primary = d2ast.ScalarBox{}
			}
			depth := len(ref.Key.Path) - 1 - ref.KeyPathIndex
			ref.Key.Path = append(ref.Key.Path[:ref.KeyPathIndex], ref.Key.Path[ref.KeyPathIndex+1:]...)
			withoutSpecial := go2.Filter(ref.Key.Path, func(x *d2ast.StringBox) bool {
				isReserved := reservedField(d2ast.Keyword(x.Unbox()), false)
				isSpecial := isReserved || x.Unbox().ScalarString() == "_"
				return !isSpecial
			})
			if obj.Shape.Value == d2target.ShapeSQLTable || obj.Shape.Value == d2target.ShapeClass {
				deleteFromMap(ref.Scope, ref.MapKey)
			} else if len(withoutSpecial) == 0 {
				hoistRefChildren(g, key, ref)
				deleteFromMap(ref.Scope, ref.MapKey)
				continue
			}
			bumpChildrenUnderscores(ref.MapKey.Value.Map, depth)
			if ref.MapKey.Value.Unbox() == nil &&
				isSuffix &&
				parentRefs > 1 {
				// Redundant key.
				deleteFromMap(ref.Scope, ref.MapKey)
				parentRefs--
			} else if ref.MapKey.Value.Map != nil && isSuffix {
				for i := 0; i < len(ref.MapKey.Value.Map.Nodes); i++ {
					n := ref.MapKey.Value.Map.Nodes[i]
					if n.MapKey != nil && n.MapKey.Key != nil {
						if reservedField(d2ast.Keyword(n.MapKey.Key.Path[0].Unbox()), false) {
							deleteFromMap(ref.MapKey.Value.Map, n.MapKey)
							i--
							continue
						}
					}
				}
			} else if isSuffix {
				ref.MapKey.Value = d2ast.ValueBox{}
			}
		} else if ref.InEdge() {
			edge := ref.MapKey.Edges[ref.MapKeyEdgeIndex]

			isTable := obj.Shape.Value == d2target.ShapeSQLTable || obj.Shape.Value == d2target.ShapeClass
			if isTable || ref.KeyPathIndex == len(ref.Key.Path)-1 {
				other, before := edge.Dst, ref.MapKeyEdgeDest()
				if before {
					other = edge.Src
				}
				kept := ensureNode(g, refEdges, ref.ScopeObj, ref.Scope, ref.MapKey, other, before)
				deleteEdge(g, ref.Scope, ref.MapKey, ref.MapKeyEdgeIndex)
				if before && i > 0 && obj.References[i-1].Key == other {
					// In x -> x or x.y -> x, the other end loses x too.
					at := obj.References[i-1].KeyPathIndex
					inner := other.Path[at+1:]
					if isTable || len(inner) == 0 {
						inner = nil
						i--
					}
					if kept != nil {
						at += len(kept.Key.Path) - len(other.Path)
						kept.Key = &d2ast.KeyPath{Path: append(kept.Key.Path[:at:at], inner...)}
						if at == 0 && inner == nil || kept.Key.Last().Unbox().ScalarString() == "_" {
							deleteFromMap(ref.Scope, kept)
						}
					}
				}
			} else {
				ref.Key.Path = append(ref.Key.Path[:ref.KeyPathIndex], ref.Key.Path[ref.KeyPathIndex+1:]...)

				// Skip visiting the same middle key in an edge chain
				if i > 0 && obj.References[i-1].Key == ref.Key {
					i--
				}
			}
		} else {
			// MapKey.Key with edge.
			ref.Key.Path = append(ref.Key.Path[:ref.KeyPathIndex], ref.Key.Path[ref.KeyPathIndex+1:]...)
			if len(ref.Key.Path) == 0 {
				ref.MapKey.Key = nil
			}
		}
	}

	return g, nil
}

func findNearestParentScope(g *d2graph.Graph, k *d2ast.KeyPath) (prefix *d2ast.KeyPath, _ *d2ast.Map) {
	for i := 1; i < len(k.Path); i++ {
		scopeKey := cloneKey(k)
		scopeKey.Path = scopeKey.Path[:len(k.Path)-i]
		obj, ok := g.Root.HasChild(d2graph.Key(scopeKey))
		if ok && obj.Map != nil {
			prefix := cloneKey(k)
			prefix.Path = prefix.Path[len(k.Path)-i:]
			return prefix, obj.Map
		}
	}
	return k, g.BaseAST
}

func deleteEdge(g *d2graph.Graph, scope *d2ast.Map, mk *d2ast.Key, i int) {
	edgesAfter := mk.Edges[i+1:]
	mk.Edges = mk.Edges[:i]

	for _, obj := range g.Objects {
		for j := range obj.References {
			ref := obj.References[j]
			if ref.InEdge() {
				if ref.MapKey == mk && ref.MapKeyEdgeIndex >= i {
					obj.References[j].MapKeyEdgeIndex -= i
				}
			}
		}
	}

	if len(edgesAfter) > 0 {
		tmp := *mk
		mk2 := &tmp
		mk2.Edges = edgesAfter
		scope.InsertAfter(mk, mk2)
	}
	if len(mk.Edges) == 0 {
		deleteFromMap(scope, mk)
	}
}

// ensureNode ensures that `k` exists in `scope` if `excludedEdges` were removed.
// It returns the key that it wrote, if any.
func ensureNode(g *d2graph.Graph, excludedEdges []*d2ast.Edge, scopeObj *d2graph.Object, scope *d2ast.Map, cursor *d2ast.Key, k *d2ast.KeyPath, before bool) *d2ast.Key {
	if k == nil || len(k.Path) == 0 {
		return nil
	}
	if cursor.Key != nil && len(cursor.Key.Path) > 0 {
		k = cloneKey(k)
		k.Path = append(cursor.Key.Path, k.Path...)
	}

	obj, ok := scopeObj.HasChild(d2graph.Key(k))
	if ok && hasOtherReference(obj, excludedEdges) {
		return nil
	}
	mk := &d2ast.Key{
		Key: k,
	}

	for _, n := range scope.Nodes {
		if n.MapKey != nil && n.MapKey.D2OracleEquals(mk) {
			return nil
		}
	}

	if before {
		scope.InsertBefore(cursor, mk)
	} else {
		scope.InsertAfter(cursor, mk)
	}
	return mk
}

// An endpoint survives an edit if it has a declaration or is still used by another edge.
func hasOtherReference(obj *d2graph.Object, excluded []*d2ast.Edge) bool {
	for _, ref := range obj.References {
		if !ref.InEdge() || len(ref.MapKey.Edges) > 0 && !go2.Contains(excluded, ref.MapKey.Edges[ref.MapKeyEdgeIndex]) {
			return true
		}
	}
	return false
}

func Rename(g *d2graph.Graph, boardPath []string, key, newName string) (_ *d2graph.Graph, newKey string, err error) {
	defer xdefer.Errorf(&err, "failed to rename %#v to %#v", key, newName)

	mk, err := parseEditKey(key)
	if err != nil {
		return nil, "", err
	}

	boardG := g

	if len(boardPath) > 0 {
		boardG = GetBoardGraph(g, boardPath)
		if boardG == nil {
			return nil, "", fmt.Errorf("board %v not found", boardPath)
		}
	}

	if len(mk.Edges) > 0 && mk.EdgeKey == nil {
		target, err := parseEditKey(newName)
		if err != nil {
			return nil, "", err
		}
		if len(target.Edges) != 1 {
			return nil, "", errors.New("expected one connection")
		}
		edgeTrimCommon(mk)
		edge, ok := boardG.Root.HasEdge(mk)
		if !ok {
			return nil, "", errors.New("edge not found")
		}
		// The new arrow family can start at zero or contain other
		// declarations. Return the actual selector, as Create does.
		old := edge.SourceID()
		deltas := make(map[string]string)
		result, err := editConnection(g, boardPath, key, connectionChange{arrows: target.Edges[0]}, deltas)
		if err != nil {
			return nil, "", err
		}
		return result, deltas[old], nil
	}
	if reservedField(newName, mk.Key == nil || len(mk.Key.Path) == 1) {
		return nil, "", fmt.Errorf("cannot rename to reserved keyword: %#v", newName)
	}
	if mk.Key != nil {
		obj, ok := boardG.Root.HasChild(d2graph.Key(mk.Key))
		if !ok {
			return nil, "", fmt.Errorf("key does not exist")
		}
		// Resolve conflicts with siblings in the object's own scope.
		last := len(mk.Key.Path) - 1
		mk.Key.Path[last] = d2ast.MakeValueBox(d2ast.RawString(newName, true)).StringBox()
		generated, _, err := generateUniqueKey(boardG, d2format.Format(&d2ast.Key{Key: mk.Key}), obj, nil)
		if err != nil {
			return nil, "", err
		}
		mk.Key, err = d2parser.ParseKey(generated)
		if err != nil {
			return nil, "", err
		}
		newName = mk.Key.Path[last].Unbox().ScalarString()
	}

	g, err = move(g, boardPath, key, d2format.Format(mk), false)
	return g, newName, err
}

func trimReservedSuffix(path []*d2ast.StringBox) []*d2ast.StringBox {
	for i, p := range path {
		if reservedField(d2ast.Keyword(p.Unbox()), false) {
			return path[:i]
		}
	}
	return path
}

// setsOwnProperty reports whether the key goes on to an option of the shape,
// like x.style.fill or x.layout.gap, and not to one of its children.
func setsOwnProperty(ref d2graph.Reference) bool {
	next := ref.KeyPathIndex + 1
	return next < len(ref.Key.Path) && reservedField(d2ast.Keyword(ref.Key.Path[next].Unbox()), false)
}

// Move does not handle reserved edge properties such as (a -> b)[0].style.stroke.
func Move(g *d2graph.Graph, boardPath []string, key, newKey string, includeDescendants bool) (_ *d2graph.Graph, err error) {
	defer xdefer.Errorf(&err, "failed to move: %#v to %#v", key, newKey)
	return move(g, boardPath, key, newKey, includeDescendants)
}

func move(g *d2graph.Graph, boardPath []string, key, newKey string, includeDescendants bool) (_ *d2graph.Graph, err error) {
	if key == newKey {
		return g, nil
	}

	boardG := g
	baseAST := g.AST

	if len(boardPath) > 0 {
		// When compiling a nested board, we can read from boardG but only write to baseBoardG
		boardG = GetBoardGraph(g, boardPath)
		if boardG == nil {
			return nil, fmt.Errorf("board %v not found", boardPath)
		}
		// TODO beter name
		baseAST = boardG.BaseAST
		if baseAST == nil {
			return nil, fmt.Errorf("board %v cannot be modified through this file", boardPath)
		}
	}

	newKey, _, err = generateUniqueKey(boardG, newKey, sequenceMoveSource(boardG, key, newKey), nil)
	if err != nil {
		return nil, err
	}

	mk, err := parseEditKey(key)
	if err != nil {
		return nil, err
	}

	mk2, err := parseEditKey(newKey)
	if err != nil {
		return nil, err
	}
	edgeTrimCommon(mk)
	edgeTrimCommon(mk2)

	ak := d2graph.Key(mk.Key)
	ak2 := d2graph.Key(mk2.Key)

	isCrossScope := len(ak) > 0 && len(ak2) > 0 && strings.Join(ak[:len(ak)-1], ".") != strings.Join(ak2[:len(ak2)-1], ".")

	// Renames can update a spelling in place. A change of scope
	// can require a different path for each pair.
	if len(mk.Edges) == 0 && mk.Key != nil && hasArrays(baseAST) {
		var prepared *d2graph.Graph
		if isCrossScope {
			prepared, err = prepareArrayEdit(g, boardPath, mk)
			if err == nil {
				// The new container's block must not be shared either.
				prepared, err = isolateShapes(prepared, boardPath, removesShape, &d2ast.KeyPath{Path: mk2.Key.Path[:len(mk2.Key.Path)-1]})
			}
		} else {
			prepared, err = isolateShapes(g, boardPath, renamesShape, mk.Key)
		}
		if err != nil {
			return nil, err
		}
		if prepared != g {
			g = prepared
			boardG = GetBoardGraph(g, boardPath)
			baseAST = g.AST
			if len(boardPath) > 0 {
				baseAST = boardG.BaseAST
			}
		}
	}

	if len(mk.Edges) > 0 && mk.EdgeKey == nil {
		if d2format.Format(mk.Key) != d2format.Format(mk2.Key) {
			// TODO just prevent moving edges at all
			return nil, errors.New("moving across scopes isn't supported for edges")
		}
		if len(mk2.Edges) != 1 {
			return nil, errors.New("expected one connection")
		}
		return editConnection(g, boardPath, key, connectionChange{arrows: mk2.Edges[0]}, nil)
	}

	// A board alone may not compile: it flattens what it inherits.
	prevG, err := recompile(g)
	if err != nil {
		return nil, err
	}
	prevG = GetBoardGraph(prevG, boardPath)

	source, found := boardG.Root.HasChild(ak)
	if found && sharedPort(source) {
		return nil, OutsideScopeError{}
	}
	if found && (mappedGridCell(source) || source.GridMap != nil) {
		defer rollbackEditOnError(g, boardPath, baseAST, &err)()
	}
	if found && isCrossScope {
		if err := editHostShape(boardG, baseAST, source, nil); err != nil {
			return nil, err
		}
	}

	if found && isCrossScope && !includeDescendants {
		if source.Port != nil || ownsOnlyPorts(source) {
			includeDescendants = true
		} else if slices.ContainsFunc(source.ChildrenArray, func(ch *d2graph.Object) bool { return ch.Port != nil }) {
			// Move ordinary children up first. This leaves the owner and
			// all of its ports together, including their endpoint references.
			tmp, err := recompile(g)
			if err != nil {
				return nil, err
			}
			namesake := ""
			for _, child := range source.ChildrenArray {
				if child.Port != nil {
					continue
				}
				if strings.EqualFold(child.ID, source.ID) {
					// Its new ID is free once the owner has moved.
					namesake = child.ID
					continue
				}
				target := strings.Join(append(source.Parent.AbsIDArray(), child.ID), ".")
				tmp, err = move(tmp, boardPath, child.AbsID(), target, true)
				if err != nil {
					return nil, err
				}
			}
			tmp, err = move(tmp, boardPath, key, newKey, true)
			if err != nil || namesake == "" {
				return tmp, err
			}
			return move(tmp, boardPath, newKey+"."+namesake, strings.Join(append(source.Parent.AbsIDArray(), namesake), "."), true)
		}
	}
	if found && isCrossScope && !includeDescendants {
		if freed, err := freeGridCells(g, boardPath, baseAST, source); err != nil {
			return nil, err
		} else if freed != g {
			return move(freed, boardPath, key, newKey, false)
		}
	}
	if found && isCrossScope && !includeDescendants && source.Cycle != nil && slices.ContainsFunc(source.ChildrenArray, func(ch *d2graph.Object) bool {
		return strings.EqualFold(ch.IDVal, source.Cycle.Center) && len(writeableReferences(ch, baseAST)) > 0
	}) {
		// The shape in the center stays behind like the others.
		tmp, err := Delete(g, boardPath, source.AbsID()+".layout.center")
		if err != nil {
			return nil, err
		}
		if ring := GetObj(tmp, boardPath, key); ring.Cycle != nil && ring.Cycle.Center != "" {
			return nil, OutsideScopeError{}
		}
		return move(tmp, boardPath, key, newKey, false)
	}
	if isCrossScope && !includeDescendants {
		g, err = renameConflictsToParent(g, boardPath, mk.Key)
		if err != nil {
			return nil, err
		}
		boardG = GetBoardGraph(g, boardPath)
		baseAST = boardG.BaseAST
	}

	obj, ok := boardG.Root.HasChild(ak)
	if !ok {
		return nil, fmt.Errorf("key referenced by from does not exist")
	}

	if len(boardPath) > 0 && !canEditReferences(obj, baseAST) {
		return nil, OutsideScopeError{}
	}

	toParent := boardG.Root
	if isCrossScope && len(ak2) > 1 {
		toParent, ok = boardG.Root.HasChild(ak2[:len(ak2)-1])
		if !ok {
			return nil, fmt.Errorf("key referenced by to parent does not exist")
		}
	}

	if isCrossScope && obj.Port != nil {
		if toParent == boardG.Root {
			return nil, errors.New("a port must be declared inside a shape")
		}
		if !d2target.CanHavePorts(toParent.Shape.Value) || toParent.OuterSequenceDiagram() != nil {
			return nil, fmt.Errorf("cannot move a port to %q", toParent.AbsID())
		}
	}

	edgeTarget := *mk2
	if actor := obj.SequenceDiagramActor(); isCrossScope && (actor != nil || obj.IsSequenceDiagramActorGroup()) {
		if actor != nil {
			edgeTarget.Key = sequenceParticipantKey(boardG, mk2.Key)
		}
		diagram := obj.OuterSequenceDiagram()
		if toParent != diagram && toParent.OuterSequenceDiagram() != diagram {
			for _, e := range boardG.Edges {
				for _, endpoint := range []*d2graph.Object{e.Src, e.Dst} {
					for node := endpoint; node != nil && node != diagram; node = node.Parent {
						if node == obj {
							return nil, errors.New("cannot move a connected sequence participant outside its diagram")
						}
						if !includeDescendants {
							break
						}
					}
				}
			}
		}
	}

	var replacement d2ast.String
	if !isCrossScope && len(mk2.Key.Path) > 0 {
		replacement = mk2.Key.Path[len(mk2.Key.Path)-1].Unbox()
	}
	if mappedGridCell(obj) {
		if err := editGridCell(baseAST, obj, replacement); err != nil {
			return nil, err
		}
		// Move the keys of the cell. It can do without them if only the map names it.
		if refs := writeableReferences(obj, baseAST); isCrossScope && len(refs) > 0 {
			obj.References = refs
		}
	}
	if err := editCycleCenter(boardG, boardPath, baseAST, obj, replacement); err != nil {
		return nil, err
	}

	// Cross-scope move:
	// 1. Ensure parent node exists as a Key
	// 2. Ensure parent node Key has a map to accept moved node
	// 3. Rename
	// 4. Update all Key references
	// 5. Update all Edge references

	// 1. Ensure parent node exists as a Key
	// The toParent may only exist as an implicit, edge-created node
	//
	// For example, d.e here
	// a.b.c -> d.e.f
	// MOVE(a.b, d.e.q)
	// We can't open d.e as a map, so we need to create a new key

	// If the key targeted exists only as implicit edge creation, e.g. the b in `a.b -> ...`,
	// then we'll be able to move it anywhere by changing that key, e.g. `_._.c.x -> ...`
	// Otherwise, we'll need to make sure the parent exists as a map to move into
	needsLandingMap := false
	if isCrossScope {
		for _, ref := range obj.References {
			if !ref.InEdge() {
				needsLandingMap = true
				break
			}
			if ref.KeyPathIndex != len(ref.Key.Path)-1 {
				needsLandingMap = true
				break
			}
		}
	}
	if isCrossScope && len(ak2) > 1 && needsLandingMap {
		// The new container cannot open inside the shape that moves. Splitting
		// a.b.c to open a would cut off its c.
		toParent.References = slices.DeleteFunc(writeableReferences(toParent, baseAST), func(ref d2graph.Reference) bool {
			return slices.ContainsFunc(obj.References, func(r d2graph.Reference) bool {
				return len(ref.MapKey.Edges) == 0 && r.MapKey == ref.MapKey || mapContainsASTKey(r.MapKey.Value.Map, ref.MapKey)
			})
		})
		if len(toParent.References) == 0 {
			// The container is only declared in a grid map, an import or an
			// inherited board, so open it here.
			landingMK := &d2ast.Key{Key: &d2ast.KeyPath{Path: slices.Clone(mk2.Key.Path[:len(mk2.Key.Path)-1])}, Range: d2ast.MakeRange(",1:0:0-1:0:0")}
			appendMapKey(baseAST, landingMK)
			toParent.References = []d2graph.Reference{{
				Key:          landingMK.Key,
				KeyPathIndex: len(landingMK.Key.Path) - 1,
				MapKey:       landingMK,
				Scope:        baseAST,
				ScopeAST:     baseAST,
				ScopeObj:     boardG.Root,
			}}
		}
		parentExistsAsKey := false
		for _, ref := range toParent.References {
			if len(ref.MapKey.Edges) == 0 {
				parentExistsAsKey = true
				break
			}
		}
		if !parentExistsAsKey {
			// Choose the most nested edge as cursor for this new node
			var mostNestedRef d2graph.Reference
			for _, ref := range toParent.References {
				if mostNestedRef == (d2graph.Reference{}) || len(ref.ScopeObj.AbsIDArray()) > len(mostNestedRef.ScopeObj.AbsIDArray()) {
					mostNestedRef = ref
				}
			}
			detachedMK := &d2ast.Key{Key: &d2ast.KeyPath{}, Range: d2ast.MakeRange(",1:0:0-1:0:0")}
			if mostNestedRef.InEdge() {
				// In a.(b -> c), b is a.b.
				detachedMK.Key = cloneKey(mostNestedRef.MapKey.Key)
			}
			detachedMK.Key.Path = append(detachedMK.Key.Path, mostNestedRef.Key.Path[:mostNestedRef.KeyPathIndex+1]...)
			mostNestedRef.Scope.InsertAfter(mostNestedRef.MapKey, detachedMK)

			// The parent need not be inside the edge's scope: a message frame
			// names actors of its diagram, and _.x is outside too.
			toParent.References = append(toParent.References, d2graph.Reference{
				Key:          detachedMK.Key,
				KeyPathIndex: len(detachedMK.Key.Path) - 1,
				MapKey:       detachedMK,
				Scope:        mostNestedRef.Scope,
				ScopeObj:     mostNestedRef.ScopeObj,
			})
		}
	}

	// 2. Ensure parent node Key has a map to accept moved node.
	// This map will be what MOVE will append the new key to
	toScope := baseAST
	if isCrossScope && len(ak2) > 1 && needsLandingMap {
		mostNestedParentRefs := getMostNestedRefs(toParent)
		mapExists := false
		for _, ref := range mostNestedParentRefs {
			if ref.KeyPathIndex == len(ref.Key.Path)-1 && ref.MapKey.Value.Map != nil {
				toScope = ref.MapKey.Value.Map
				mapExists = true
				break
			}
		}

		if !mapExists {
			toScope = &d2ast.Map{
				Range: d2ast.MakeRange(",1:0:0-1:0:0"),
			}

			ref := mostNestedParentRefs[len(mostNestedParentRefs)-1]
			// Parent node key exists as part of a flat key, need to split up
			if ref.KeyPathIndex < len(ref.Key.Path)-1 {
				detachedMK := &d2ast.Key{
					Key: cloneKey(ref.MapKey.Key),
				}
				detachedMK.Primary, ref.MapKey.Primary = ref.MapKey.Primary, d2ast.ScalarBox{}
				detachedMK.Value = ref.MapKey.Value
				detachedMK.Key.Path = ref.Key.Path[ref.KeyPathIndex+1:]
				detachedMK.Range = d2ast.MakeRange(",1:0:0-1:0:0")

				ref.Key.Path = ref.Key.Path[:ref.KeyPathIndex+1]
				appendUniqueMapKey(toScope, detachedMK)
			} else {
				ref.MapKey.Primary = ref.MapKey.Value.ScalarBox()
			}
			ref.MapKey.Value = d2ast.MakeValueBox(toScope)
		}
	}
	if !isCrossScope {
		if err := editHostShape(boardG, baseAST, obj, mk2.Key.Last()); err != nil {
			return nil, err
		}
	}

	inMoved := func(path []string) bool {
		return len(path) >= len(ak) && slices.EqualFunc(path[:len(ak)], ak, strings.EqualFold)
	}
	// Find a path that leaves the moved shape from its new place.
	relocate := func(path []*d2ast.StringBox) ([]*d2ast.StringBox, error) {
		resolvedParent, resolvedScopeKey, err := d2graph.ResolveUnderscoreKey(d2graph.Key(&d2ast.KeyPath{Path: path}), obj)
		if err != nil {
			return nil, err
		}
		target := append(resolvedParent.AbsIDArray(), resolvedScopeKey...)
		if inMoved(target) {
			target = append(slices.Clone(ak2), target[len(ak):]...)
		}
		// These are IDs, so they have their quotes.
		targetKey, err := d2parser.ParseKey(strings.Join(target, "."))
		if err != nil {
			return nil, err
		}
		return pathFromScopeKey(boardG, &d2ast.Key{Key: targetKey}, ak2)
	}
	if isCrossScope {
		// A path like _.a in a moves with its block. If the block stays behind
		// for the children, the path has to lead from there to the new place.
		var last *d2ast.KeyPath
		obj.References = slices.DeleteFunc(obj.References, func(ref d2graph.Reference) bool {
			scope := ref.ScopeObj.AbsIDArray()
			if ref.Key == last {
				return true
			}
			if ref.Key.Path[0].Unbox().ScalarString() != "_" || !inMoved(scope) {
				return false
			}
			last = ref.Key
			if !includeDescendants {
				target := mk2.Key
				if ref.KeyPathIndex < len(ref.Key.Path)-1 && !setsOwnProperty(ref) {
					target = &d2ast.KeyPath{Path: mk.Key.Path[:len(ak)-1]}
				}
				target = cloneKey(target)
				target.Path = append(target.Path, ref.Key.Path[ref.KeyPathIndex+1:]...)
				scope = append(scope[:len(ak)-1], scope[len(ak):]...)
				ref.Key.Path, _ = pathFromScopeKey(boardG, &d2ast.Key{Key: target}, scope)
				if len(getCommonPath(scope, d2graph.Key(target))) < len(ak) {
					// It loses this one with the others that leave the block.
					ref.Key.Path = append(d2ast.MakeKeyPath([]string{"_"}).Path, ref.Key.Path...)
				}
			}
			return true
		})
	}
	mostNestedRefs := getMostNestedRefs(obj)
	for _, ref := range obj.References {
		isExplicit := ref.KeyPathIndex == len(trimReservedSuffix(ref.Key.Path))-1 && ref.MapKey.Value.Map == nil

		// 3. Rename
		if ak[len(ak)-1] != ak2[len(ak2)-1] {
			// Items of an array share their names with its declaration.
			*ref.Key.Path[ref.KeyPathIndex] = *d2ast.MakeValueBox(d2ast.RawString(
				mk2.Key.Path[len(mk2.Key.Path)-1].Unbox().ScalarString(),
				true,
			)).StringBox()
		}

		// 4. Update all Key references
		if len(ref.MapKey.Edges) != 0 {
			continue
		}

		firstNonUnderscoreIndex := 0
		ida := d2graph.Key(ref.Key)
		for i, id := range ida {
			if id != "_" {
				firstNonUnderscoreIndex = i
				break
			}
		}
		resolvedObj, resolvedIDA, err := d2graph.ResolveUnderscoreKey(ida, ref.ScopeObj)
		if err != nil {
			return nil, err
		}
		if resolvedObj != obj {
			ida = resolvedIDA
		}
		// e.g. "a.b.shape: circle" or "a.b.layout.gap: 5"
		options := len(ref.Key.Path) - len(trimReservedSuffix(ref.Key.Path))
		ida = ida[:len(ida)-options]
		// The key and its value are all about the moved shape, or move with it.
		whole := includeDescendants || setsOwnProperty(ref)

		// There are 3 cases of what we want to do with Key references in cross scope
		// 1. Transplant. Remove from its current scope, plop it into new scope
		// -- The ref key is the key being moved
		// 2. Split. One node remains, while another gets added to new scope
		// -- The ref key is a flat map with more than just the key being moved
		// 3. Extend.
		// -- The key is moving from its current scope into a more nested scope
		// 4. Slice.
		// -- The key is moving from its current scope out to a less nested scope
		if isCrossScope {
			scopePath := ref.ScopeObj.AbsIDArray()
			extends := len(ak) > 1 && len(getCommonPath(ak, ak2)) == len(ak)-1
			// Whether the new container is below the block that holds the key.
			belowScope := len(ak2) > len(scopePath)+1 && len(getCommonPath(scopePath, ak2)) == len(scopePath)
			if (!includeDescendants && len(ida) == 1) || (includeDescendants && ref.KeyPathIndex == firstNonUnderscoreIndex) {
				// 1. Transplant
				absKey, err := d2parser.ParseKey(ref.ScopeObj.AbsID())
				if err != nil {
					absKey = &d2ast.KeyPath{}
				}
				absKey.Path = append(absKey.Path, ref.Key.Path...)
				if !whole {
					hoistRefChildren(boardG, absKey, ref)
				}
				deleteFromMap(ref.Scope, ref.MapKey)
				detachedMK := &d2ast.Key{Primary: ref.MapKey.Primary, Key: cloneKey(ref.MapKey.Key)}
				detachedMK.Key.Path = go2.Filter(detachedMK.Key.Path, func(x *d2ast.StringBox) bool {
					return x.Unbox().ScalarString() != "_"
				})
				detachedMK.Value = ref.MapKey.Value
				if ref.MapKey != nil && ref.MapKey.Value.Map != nil {
					// Without including descendants, just copy over the reserved
					if !whole {
						detachedMK.Value.Map = &d2ast.Map{
							Range: ref.MapKey.Value.Map.Range,
						}
						for _, n := range ref.MapKey.Value.Map.Nodes {
							if n.MapKey == nil {
								continue
							}
							if n.MapKey.Key != nil {
								if reservedField(d2ast.Keyword(n.MapKey.Key.Path[0].Unbox()), false) {
									detachedMK.Value.Map.Nodes = append(detachedMK.Value.Map.Nodes, n)
								}
							}
						}
						if len(detachedMK.Value.Map.Nodes) == 0 {
							detachedMK.Value.Map = nil
						}
					} else {
						// Usually copy everything as is when including descendants
						// The exception is underscored keys, which need to be updated
						if err := rewriteOuterPaths(ref.MapKey.Value.Map, len(ref.Key.Path)-1-ref.KeyPathIndex, relocate); err != nil {
							return nil, err
						}
					}
				}
				appendUniqueMapKey(toScope, detachedMK)
			} else if len(ida) > 1 && (options > 0 || !isExplicit || ref.MapKey.Value.Unbox() != nil || go2.Contains(mostNestedRefs, ref) || !extends && belowScope) {
				// 2. Split
				detachedMK := &d2ast.Key{Key: cloneKey(ref.MapKey.Key)}
				detachedMK.Key.Path = append([]*d2ast.StringBox{}, ref.Key.Path[ref.KeyPathIndex:]...)
				if whole || len(detachedMK.Key.Path) == 1 {
					detachedMK.Primary, ref.MapKey.Primary = ref.MapKey.Primary, d2ast.ScalarBox{}
				}
				if whole {
					if err := rewriteOuterPaths(ref.MapKey.Value.Map, len(detachedMK.Key.Path)-1, relocate); err != nil {
						return nil, err
					}
					detachedMK.Value, ref.MapKey.Value = ref.MapKey.Value, d2ast.ValueBox{}
					ref.Key.Path = ref.Key.Path[:ref.KeyPathIndex]
				} else {
					if len(detachedMK.Key.Path) == 1 {
						detachedMK.Value, ref.MapKey.Value = filterReserved(ref.MapKey.Value)
					}
					bumpChildrenUnderscores(ref.MapKey.Value.Map, len(detachedMK.Key.Path)-1)
					detachedMK.Key.Path = detachedMK.Key.Path[:1]
					ref.Key.Path = append(ref.Key.Path[:ref.KeyPathIndex], ref.Key.Path[ref.KeyPathIndex+1:]...)
				}
				appendUniqueMapKey(toScope, detachedMK)
			} else if extends {
				// 3. Extend
				// This case does not make sense for includeDescendants
				newKeyPath := ref.Key.Path[:ref.KeyPathIndex]
				newKeyPath = append(newKeyPath, mk2.Key.Path[len(ak)-1:]...)
				ref.Key.Path = append(newKeyPath, ref.Key.Path[ref.KeyPathIndex+1:]...)
			} else {
				// 4. Slice
				if len(getCommonPath(scopePath, ak2)) != len(scopePath) {
					deleteFromMap(ref.Scope, ref.MapKey)
				} else {
					ref.Key.Path = ref.Key.Path[ref.KeyPathIndex:]
					exists := false
					for _, n := range toScope.Nodes {
						if n.MapKey != nil && n.MapKey != ref.MapKey && n.MapKey.D2OracleEquals(ref.MapKey) {
							exists = true
						}
					}
					if exists {
						deleteFromMap(ref.Scope, ref.MapKey)
					}
				}
			}
		}
	}
	var refEdges []*d2ast.Edge
	for _, ref := range obj.References {
		if ref.InEdge() {
			refEdges = append(refEdges, ref.MapKey.Edges[ref.MapKeyEdgeIndex])
		}
	}
	for i := 0; i < len(obj.References); i++ {
		if !isCrossScope {
			break
		}

		ref := obj.References[i]
		// 5. Update all Edge references
		if len(ref.MapKey.Edges) == 0 {
			continue
		}

		if includeDescendants && mk.Key.EqualFold(edgeTarget.Key) {
			continue
		}
		if i > 0 && ref.Key == obj.References[i-1].Key {
			continue
		}

		// A frame supplies the timeline row. Its message endpoints use
		// participant paths relative to the diagram, including in nested frames.
		diagram := ref.ScopeObj.OuterSequenceDiagram()
		if ref.InEdge() && (ref.ScopeObj.IsSequenceDiagramBranch() || ref.ScopeObj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup) &&
			obj.OuterSequenceDiagram() == diagram && (toParent == diagram || toParent.OuterSequenceDiagram() == diagram) &&
			(includeDescendants || ref.KeyPathIndex == len(ref.Key.Path)-1) {
			prefix := len(diagram.AbsIDArray())
			oldKey := cloneKey(mk.Key)
			oldKey.Path = oldKey.Path[prefix:]
			// The rename pass has already updated the final segment.
			oldKey.Path[len(oldKey.Path)-1] = ref.Key.Path[ref.KeyPathIndex]
			newKey := &d2ast.KeyPath{Path: edgeTarget.Key.Path[prefix:]}
			actorPath := &d2ast.KeyPath{Path: ref.Key.Path[:ref.KeyPathIndex+1]}
			replacement := replaceSequencePath(actorPath, oldKey, newKey)
			ref.Key.Path = append(replacement.Path, ref.Key.Path[ref.KeyPathIndex+1:]...)
			continue
		}

		firstNonUnderscoreIndex := 0
		ida := d2graph.Key(ref.Key)
		for i, id := range ida {
			if id != "_" {
				firstNonUnderscoreIndex = i
				break
			}
		}

		if ref.KeyPathIndex != len(ref.Key.Path)-1 {
			// When moving a node out of an edge, e.g. the `b` out of `a.b.c -> ...`,
			// The edge needs to continue targeting the same thing (c)
			// Split
			detachedMK := &d2ast.Key{
				Key: cloneKey(ref.Key),
			}
			oldPath, err := pathFromScopeObj(boardG, mk, ref.ScopeObj)
			if err != nil {
				return nil, err
			}
			newPath, err := pathFromScopeObj(boardG, &edgeTarget, ref.ScopeObj)
			if err != nil {
				return nil, err
			}
			if includeDescendants {
				// When including descendants, the only thing that gets dropped, if any, is the uncommon leading path of new key and key
				// E.g. when moving `a.b` to `x.b` with edge ref key of `a.b.c`, then changing it to `x.b.c` will drop `a`
				diff := len(oldPath) - len(newPath)
				// Only need to check uncommon path if the lengths are the same
				if diff == 0 {
					diff = len(getUncommonPath(d2graph.Key(&d2ast.KeyPath{Path: oldPath}), d2graph.Key(&d2ast.KeyPath{Path: newPath})))
				}
				// If the old key is longer than the new key, we already know all the diff would be dropped
				if diff > 0 && ref.KeyPathIndex != firstNonUnderscoreIndex {
					detachedMK.Key.Path = append([]*d2ast.StringBox{}, ref.Key.Path[:ref.KeyPathIndex]...)
					appendUniqueMapKey(ref.Scope, detachedMK)
				}
			} else {
				detachedMK.Key.Path = []*d2ast.StringBox{ref.Key.Path[ref.KeyPathIndex]}
				appendUniqueMapKey(toScope, detachedMK)
			}

			if includeDescendants {
				ref.Key.Path = append(ref.Key.Path[:ref.KeyPathIndex-len(oldPath)+1], append(newPath, ref.Key.Path[ref.KeyPathIndex+1:]...)...)
			} else {
				ref.Key.Path = append(ref.Key.Path[:ref.KeyPathIndex], ref.Key.Path[ref.KeyPathIndex+1:]...)
			}
		} else {
			// When moving a node connected to an edge, we have to ensure parents continue to exist
			// e.g. the `c` out of `a.b.c -> ...`
			// `a.b` needs to exist
			newPath, err := pathFromScopeObj(boardG, &edgeTarget, ref.ScopeObj)
			if err != nil {
				return nil, err
			}
			if len(go2.Filter(ref.Key.Path, func(x *d2ast.StringBox) bool { return x.Unbox().ScalarString() != "_" })) > 1 {
				detachedK := cloneKey(ref.Key)
				detachedK.Path = detachedK.Path[:len(detachedK.Path)-1]
				if ref.InEdge() {
					ensureNode(boardG, refEdges, ref.ScopeObj, ref.Scope, ref.MapKey, detachedK, false)
				} else {
					appendUniqueMapKey(ref.Scope, &d2ast.Key{Key: detachedK, Range: d2ast.MakeRange(",1:0:0-1:0:0")})
				}
			}

			if includeDescendants {
				ref.Key.Path = append(newPath, ref.Key.Path[go2.Min(len(ref.Key.Path), ref.KeyPathIndex+len(newPath)):]...)
			} else {
				ref.Key.Path = newPath
			}
		}
	}

	if err := updateNear(prevG, boardG, &key, &newKey, includeDescendants); err != nil {
		return nil, err
	}

	if len(boardPath) > 0 {
		replaced := ReplaceBoardNode(g.AST, baseAST, boardPath)
		if !replaced {
			return nil, fmt.Errorf("board %v AST not found", boardPath)
		}
		return recompile(g)
	}

	return recompile(boardG)
}

// filterReserved takes a Value and splits it into 2
// 1. Value with reserved keywords
// 2. Without reserved keywords
// Maintains structure, so if reserved keywords were part of map, the output will keep them in a map
func filterReserved(value d2ast.ValueBox) (with, without d2ast.ValueBox) {
	with, without = d2ast.MakeValueBox(value.Unbox()), d2ast.ValueBox{}

	if value.Map != nil {
		var forWith []d2ast.MapNodeBox
		var forWithout []d2ast.MapNodeBox

		// assume comments are above what they describe
		// going down the map line by line, we batch here as we encounter, and flush to either forWith or forWithout, whichever hits first
		var commentBatch []d2ast.MapNodeBox
		flushComments := func(to *[]d2ast.MapNodeBox) {
			*to = append(*to, commentBatch...)
			commentBatch = nil
		}

		for _, n := range value.Map.Nodes {
			if n.MapKey == nil {
				if n.Comment != nil || n.BlockComment != nil {
					commentBatch = append(commentBatch, n)
				}
				continue
			}
			if n.MapKey.Key == nil {
				flushComments(&forWithout)
				forWithout = append(forWithout, n)
				continue
			}
			if !reservedField(d2ast.Keyword(n.MapKey.Key.Path[0].Unbox()), false) {
				flushComments(&forWithout)
				forWithout = append(forWithout, n)
				continue
			}
			flushComments(&forWith)
			forWith = append(forWith, n)
		}

		if len(forWith) > 0 {
			if with.Map == nil {
				with.Map = &d2ast.Map{
					Range: d2ast.MakeRange(",1:0:0-1:0:0"),
				}
			}
			with.Map.Nodes = forWith
		} else {
			with.Map = nil
		}
		if len(forWithout) > 0 {
			if without.Map == nil {
				without.Map = &d2ast.Map{
					Range: value.Map.Range,
				}
			}
			without.Map.Nodes = forWithout
		} else {
			without.Map = nil
		}
	}

	return
}

// updateNear updates all the Near fields
// prevG is the graph before the update (i.e. deletion, rename, move)
func updateNear(prevG, g *d2graph.Graph, from, to *string, includeDescendants bool) error {
	mk, err := d2parser.ParseMapKey(*from)
	if err != nil {
		return err
	}
	if len(mk.Edges) > 0 {
		return nil
	}
	if mk.Key == nil {
		return nil
	}
	if len(mk.Key.Path) == 0 {
		return nil
	}

	var deltas map[string]string
	update := func(near *d2ast.Key, id string) (err error) {
		if deltas == nil && to == nil {
			deltas, err = DeleteIDDeltas(prevG, nil, *from)
		} else if deltas == nil {
			deltas, err = MoveIDDeltas(prevG, *from, *to, includeDescendants)
		}
		if v, ok := deltas[id]; ok {
			near.Value = d2ast.MakeValueBox(d2ast.RawString(v, false))
		}
		return err
	}

	// Update all the `near` keys that are one level nested
	// x: {
	//   near: z
	// }
	for _, obj := range g.Objects {
		if obj.Map == nil {
			continue
		}
		for _, n := range obj.Map.Nodes {
			if n.MapKey == nil {
				continue
			}
			if n.MapKey.Key == nil {
				continue
			}
			if len(n.MapKey.Key.Path) == 0 {
				continue
			}
			if len(n.MapKey.Key.Path) > 1 {
				if n.MapKey.Key.Path[len(n.MapKey.Key.Path)-2].Unbox().ScalarString() == "label" ||
					n.MapKey.Key.Path[len(n.MapKey.Key.Path)-2].Unbox().ScalarString() == "icon" {
					continue
				}
			}
			if n.MapKey.Key.Path[len(n.MapKey.Key.Path)-1].Unbox().ScalarString() == "near" {
				k := n.MapKey.Value.ScalarBox().Unbox().ScalarString()
				if _, ok := d2ast.NearConstants[k]; ok {
					continue
				}
				if strings.EqualFold(k, *from) && to == nil {
					deleteFromMap(obj.Map, n.MapKey)
				} else {
					if err := update(n.MapKey, k); err != nil {
						return err
					}
				}
			}
		}
	}

	// Update all the `near` keys that are flat (x.near: z)
	for _, obj := range g.Objects {
		for _, ref := range obj.References {
			if ref.MapKey == nil {
				continue
			}
			field := &ref.MapKey.Key
			if k := ref.ArrayKey; k != nil && k.HasKeyArray() {
				// The items share the declaration in the source.
				ref.MapKey, field = k, &k.EdgeKey
			}
			if *field == nil {
				continue
			}
			path := (*field).Path
			if len(path) == 0 {
				continue
			}
			if path[len(path)-1].Unbox().ScalarString() == "near" {
				k := ref.MapKey.Value.ScalarBox().Unbox().ScalarString()
				if strings.EqualFold(k, *from) && to == nil {
					// The declaration can be the only one for its shape.
					ref.MapKey.Value = d2ast.ValueBox{}
					if (*field).Path = path[:len(path)-1]; len(path) == 1 {
						*field = nil
					}
				} else {
					if err := update(ref.MapKey, k); err != nil {
						return err
					}
				}
			}
		}
	}

	return nil
}

func deleteFromMap(m *d2ast.Map, mk *d2ast.Key) bool {
	for i, n := range m.Nodes {
		if n.MapKey == mk {
			m.Nodes = append(m.Nodes[:i], m.Nodes[i+1:]...)
			return true
		}
	}
	return false
}

func ReparentIDDelta(g *d2graph.Graph, boardPath []string, key, parentKey string) (string, error) {
	mk, err := parseEditKey(key)
	if err != nil {
		return "", err
	}

	boardG := g

	if len(boardPath) > 0 {
		// When compiling a nested board, we can read from boardG but only write to baseBoardG
		boardG = GetBoardGraph(g, boardPath)
		if boardG == nil {
			return "", fmt.Errorf("board %v not found", boardPath)
		}
	}

	obj, ok := boardG.Root.HasChild(d2graph.Key(mk.Key))
	if !ok {
		return "", errors.New("not found")
	}

	parent := boardG.Root
	if parentKey != "" {
		mk2, err := d2parser.ParseMapKey(parentKey)
		if err != nil {
			return "", err
		}
		parent, ok = boardG.Root.HasChild(d2graph.Key(mk2.Key))
		if !ok {
			return "", errors.New("not found")
		}
	}

	if obj.SequenceDiagramActor() != nil && sharedParticipantScope(parent) {
		parent = parent.OuterSequenceDiagram()
	}
	prevParent := obj.Parent
	obj.Parent = parent
	id := obj.AbsID()
	obj.Parent = prevParent
	return id, nil
}

// ReconnectEdgeIDDeltas previews the same edit on a detached AST. Reading
// the resulting declarations accounts for source gaps, members and chains.
func ReconnectEdgeIDDeltas(g *d2graph.Graph, boardPath []string, edgeKey string, srcKey, dstKey *string) (deltas map[string]string, err error) {
	defer xdefer.Errorf(&err, "failed to get deltas for reconnect edge %#v", edgeKey)
	return previewConnection(g, boardPath, edgeKey, connectionChange{src: srcKey, dst: dstKey})
}

func previewConnection(g *d2graph.Graph, boardPath []string, key string, change connectionChange) (map[string]string, error) {
	preview, err := recompile(g)
	if err != nil {
		return nil, err
	}
	deltas := make(map[string]string)
	if _, err := editConnection(preview, boardPath, key, change, deltas); err != nil {
		return nil, err
	}
	return deltas, nil
}

// generateUniqueKey generates a unique key by appending a number after `prefix` such that it doesn't conflict with any IDs in `g`
// If `ignored` is not nil, a conflict with the ignored object is allowed. An example use case is to generate a unique ID for a child being
// hoisted out of its container, and you know the container is going to be deleted.
//
// If `included` is not nil, the generated key must also not conflict with a key in `included`, on top of not conflicting with any IDs in `g`.
// This is for when an operation needs to generate multiple unique keys in one go, like deleting a container and giving new IDs to all children
func generateUniqueKey(g *d2graph.Graph, prefix string, ignored *d2graph.Object, included []string) (key string, edge bool, _ error) {
	mk, err := parseEditKey(prefix)
	if err != nil {
		return "", false, err
	}

	if len(mk.Edges) > 1 {
		return "", false, errors.New("cannot generate unique key for edge chain")
	}

	if len(mk.Edges) == 1 {
		if mk.EdgeIndex == nil || mk.EdgeIndex.Int == nil {
			mk.EdgeIndex = &d2ast.EdgeIndex{
				Int: go2.Pointer(0),
			}
		}

		edgeTrimCommon(mk)
		family, _ := g.Root.FindEdges(mk)
		for _, e := range family {
			*mk.EdgeIndex.Int = max(*mk.EdgeIndex.Int, e.SourceIndex()+1)
		}
		return d2format.Format(mk), true, nil
	}

	// If a key is not provided, we generate one.
	if mk.Key == nil {
		mk.Key = &d2ast.KeyPath{
			Path: []*d2ast.StringBox{d2ast.MakeValueBox(d2ast.RawString(xrand.Base64(16), true)).StringBox()},
		}
	} else if obj, ok := g.Root.HasChild(d2graph.Key(mk.Key)); ok && obj != ignored {
		// The key may already have an index, e.g. "x 2"
		spaced := strings.Split(prefix, " ")
		if len(spaced) > 1 {
			if _, err := strconv.Atoi(spaced[len(spaced)-1]); err == nil {
				withoutIndex := strings.Join(spaced[:len(spaced)-1], " ")
				mk, err = d2parser.ParseMapKey(withoutIndex)
				if err != nil {
					return "", false, err
				}
			}
		}
	}

	k2 := cloneKey(mk.Key)
	i := 0
	for {
		formatted := d2format.Format(&d2ast.Key{Key: k2})
		conflictsWithIncluded := slices.ContainsFunc(included, func(id string) bool { return strings.EqualFold(id, formatted) })
		if !conflictsWithIncluded {
			obj, ok := g.Root.HasChild(d2graph.Key(k2))
			if !ok && (ignored == nil || ignored.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup) {
				if shared := sequenceParticipantKey(g, k2); shared != k2 {
					obj, ok = g.Root.HasChild(d2graph.Key(shared))
				}
			}
			if !ok || obj == ignored {
				return formatted, false, nil
			}
		}

		rr := fmt.Sprintf("%s %d", mk.Key.Path[len(mk.Key.Path)-1].Unbox().ScalarString(), i+2)
		k2.Path[len(k2.Path)-1] = d2ast.MakeValueBox(d2ast.RawString(rr, true)).StringBox()
		i++
	}
}

func cloneKey(k *d2ast.KeyPath) *d2ast.KeyPath {
	if k == nil {
		return &d2ast.KeyPath{}
	}
	tmp := *k
	k2 := &tmp
	k2.Path = nil
	for _, p := range k.Path {
		k2.Path = append(k2.Path, d2ast.MakeValueBox(p.Unbox().Copy()).StringBox())
	}
	return k2
}

func getCommonPath(a, b []string) []string {
	var out []string
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			break
		}
		out = a[:i+1]
	}
	return out
}

func getUncommonPath(a, b []string) []string {
	var out []string
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			out = a[:i+1]
		}
	}
	return out
}

func edgeTrimCommon(mk *d2ast.Key) {
	if len(mk.Edges) != 1 {
		return
	}
	e := mk.Edges[0]
	for _, end := range []*d2ast.KeyPath{e.Src, e.Dst} {
		if end.Edge != nil {
			edgeTrimCommon(end.Edge)
		}
	}
	for len(e.Src.Path) > 1 && len(e.Dst.Path) > 1 {
		if !strings.EqualFold(e.Src.Path[0].Unbox().ScalarString(), e.Dst.Path[0].Unbox().ScalarString()) {
			return
		}
		if mk.Key == nil {
			mk.Key = &d2ast.KeyPath{}
		}
		mk.Key.Path = append(mk.Key.Path, e.Src.Path[0])
		e.Src.Path = e.Src.Path[1:]
		e.Dst.Path = e.Dst.Path[1:]
	}
}

func MoveIDDeltas(g *d2graph.Graph, key, newKey string, includeDescendants bool) (deltas map[string]string, err error) {
	defer xdefer.Errorf(&err, "failed to get deltas for move from %#v to %#v", key, newKey)
	deltas = make(map[string]string)

	if key == newKey {
		return deltas, nil
	}

	mk, err := parseEditKey(key)
	if err != nil {
		return nil, err
	}

	newKey, _, err = generateUniqueKey(g, newKey, sequenceMoveSource(g, key, newKey), nil)
	if err != nil {
		return nil, err
	}

	mk2, err := parseEditKey(newKey)
	if err != nil {
		return nil, err
	}

	if obj, found := g.Root.HasChild(d2graph.Key(mk.Key)); found && obj.SequenceDiagramActor() != nil && mk2.Key != nil {
		mk2.Key = sequenceParticipantKey(g, mk2.Key)
		if mk.Key.EqualFold(mk2.Key) {
			return deltas, nil
		}
	}

	ak := d2graph.Key(mk.Key)
	ak2 := d2graph.Key(mk2.Key)
	isCrossScope := len(ak) > 0 && len(ak2) > 0 && strings.Join(ak[:len(ak)-1], ".") != strings.Join(ak2[:len(ak2)-1], ".")

	edgeTrimCommon(mk)
	obj := g.Root

	// Conflict IDs are when a container is moved and the children conflict with something in parent
	conflictNewIDs := make(map[*d2graph.Object]string)
	conflictOldIDs := make(map[*d2graph.Object]string)
	var newIDs []string
	if mk.Key != nil {
		var ok bool
		obj, ok = g.Root.HasChild(d2graph.Key(mk.Key))
		if !ok {
			return nil, nil
		}

		ignored := obj
		for _, ch := range obj.ChildrenArray {
			if ch.ID == obj.ID {
				ignored = nil
				break
			}
		}

		if !includeDescendants {
			for _, ch := range obj.ChildrenArray {
				if ch.Port != nil {
					continue
				}
				chMK, err := d2parser.ParseMapKey(ch.AbsID())
				if err != nil {
					return nil, err
				}
				ida := d2graph.Key(chMK.Key)
				if ida[len(ida)-1] == ida[len(ida)-2] {
					continue
				}

				hoistedAbsID := ch.ID
				if obj.Parent != g.Root {
					hoistedAbsID = obj.Parent.AbsID() + "." + ch.ID
				}
				hoistedMK, err := d2parser.ParseMapKey(hoistedAbsID)
				if err != nil {
					return nil, err
				}

				conflictsWithNewID := false
				for _, id := range newIDs {
					if id == d2format.Format(hoistedMK.Key) {
						conflictsWithNewID = true
						break
					}
				}

				if _, ok := g.Root.HasChild(d2graph.Key(hoistedMK.Key)); ok || conflictsWithNewID {
					newKey, _, err := generateUniqueKey(g, hoistedAbsID, ignored, newIDs)
					if err != nil {
						return nil, err
					}
					newMK, err := parseEditKey(newKey)
					if err != nil {
						return nil, err
					}
					newAK := d2graph.Key(newMK.Key)
					conflictOldIDs[ch] = ch.ID
					conflictNewIDs[ch] = newAK[len(newAK)-1]
					newIDs = append(newIDs, d2format.Format(newMK.Key))
				} else {
					newIDs = append(newIDs, d2format.Format(hoistedMK.Key))
				}
			}
		}
	}

	if len(mk.Edges) > 1 {
		return nil, nil
	}
	if len(mk.Edges) == 1 {
		if len(mk2.Edges) == 0 {
			return nil, errors.New("cannot rename edge to node")
		}
		if len(mk2.Edges) > 1 {
			return nil, errors.New("cannot rename edge to edge chain")
		}

		if _, ok := obj.HasEdge(mk); !ok {
			return nil, nil
		}
		return previewConnection(g, nil, key, connectionChange{arrows: mk2.Edges[0]})
	}

	if isCrossScope {
		if err := editHostShape(g, nil, obj, nil); err != nil {
			return nil, err
		}
	}
	beforeObjID := obj.ID

	toParent := g.Root
	if len(ak2) > 1 {
		var ok bool
		toParent, ok = g.Root.HasChild(ak2[:len(ak2)-1])
		if !ok {
			return nil, errors.New("to parent not found")
		}
	}
	id := ak2[len(ak2)-1]

	tmpRenames := func() func() {
		if isCrossScope && !includeDescendants {
			for _, ch := range obj.ChildrenArray {
				if ch.Port == nil {
					ch.Parent = obj.Parent
				}
			}
		}

		prevParent := obj.Parent
		obj.Parent = toParent
		obj.ID = id

		for k, v := range conflictNewIDs {
			k.ID = v
		}
		return func() {
			for k, v := range conflictOldIDs {
				k.ID = v
			}
			obj.ID = beforeObjID
			obj.Parent = prevParent

			if isCrossScope && !includeDescendants {
				for _, ch := range obj.ChildrenArray {
					ch.Parent = obj
				}
			}
		}
	}

	appendNodeDelta := func(ch *d2graph.Object) {
		beforeID := ch.AbsID()
		revert := tmpRenames()
		deltas[beforeID] = ch.AbsID()
		revert()
	}

	appendEdgeDelta := func(ch *d2graph.Object) {
		for _, e := range obj.Graph.Edges {
			if e.SequenceKey == nil && e.LegacySequenceKey == nil && (e.Src == ch || e.Dst == ch) {
				beforeID := e.SourceID()
				if beforeID == "" {
					continue
				}
				revert := tmpRenames()
				deltas[beforeID] = e.SourceID()
				revert()
			}
		}
	}

	var recurse func(ch *d2graph.Object)
	recurse = func(ch *d2graph.Object) {
		for _, ch := range ch.ChildrenArray {
			appendNodeDelta(ch)
			appendEdgeDelta(ch)
			recurse(ch)
		}
	}
	appendNodeDelta(obj)
	appendEdgeDelta(obj)
	recurse(obj)
	var removed, moved *d2graph.Object
	if isCrossScope {
		moved = obj
		if !includeDescendants {
			removed = obj
		}
	} else {
		renamedBranchDeltas(g, obj, mk2.Key.Last(), deltas)
	}
	movedSequenceMessageDeltas(g, deltas, removed, moved)
	return deltas, nil
}

func DeleteIDDeltas(g *d2graph.Graph, boardPath []string, key string) (deltas map[string]string, err error) {
	defer xdefer.Errorf(&err, "failed to get deltas for deletion of %#v", key)
	deltas = make(map[string]string)

	mk, err := parseEditKey(key)
	if err != nil {
		return nil, err
	}

	edgeTrimCommon(mk)

	boardG := g
	if len(boardPath) > 0 {
		boardG = GetBoardGraph(g, boardPath)
		if boardG == nil {
			return nil, fmt.Errorf("board %v not found", boardPath)
		}
	}

	if edge, ok := boardG.Root.HasEdge(mk); ok && edge.SequenceKey != nil {
		if mk.EdgeKey == nil && !sparseEdgeFamily(boardG.Root, mk) {
			shiftSequenceDeltas(deltas, boardG, edge.SequenceKey, edge.SourceIndex()+1, -1, edge)
		}
		return deltas, nil
	}
	obj := boardG.Root
	conflictNewIDs := make(map[*d2graph.Object]string)
	conflictOldIDs := make(map[*d2graph.Object]string)
	var newIDs []string
	if mk.Key != nil {
		ida := d2graph.Key(mk.Key)
		// Deleting a reserved field cannot possibly have any deltas
		if reservedField(ida[len(ida)-1], len(ida) == 1) {
			return nil, nil
		}

		var ok bool
		obj, ok = boardG.Root.HasChild(d2graph.Key(mk.Key))
		if !ok {
			return nil, nil
		}

		if len(mk.Edges) == 0 {
			if err := editHostShape(boardG, nil, obj, nil); err != nil {
				return nil, err
			}
			if cascadeSequenceDelete(obj) {
				return cascadeSequenceDeltas(boardG, obj), nil
			}
			if ownsOnlyPorts(obj) || mappedGridCell(obj) {
				return deltas, nil
			}
			if IsImportedObj(boardG.BaseAST, obj) || len(boardPath) > 0 && !canEditReferences(obj, boardG.BaseAST) {
				// Delete writes a null, which removes the children too.
				return deltas, nil
			}
			if stripped, err := withoutAttachedPorts(g, boardPath, obj); err != nil {
				return nil, err
			} else if stripped != g {
				return DeleteIDDeltas(stripped, boardPath, key)
			}
		}

		ignored := obj
		for _, ch := range obj.ChildrenArray {
			if ch.ID == obj.ID {
				ignored = nil
				break
			}
		}

		for _, ch := range obj.ChildrenArray {
			// Record siblings as the unique key generated should not conflict with any siblings either
			var siblingsToBeHoisted []string
			for _, ch2 := range obj.ChildrenArray {
				if ch2 != ch {
					chMK, err := d2parser.ParseMapKey(ch2.AbsID())
					if err != nil {
						return nil, err
					}
					ida := d2graph.Key(chMK.Key)
					if ida[len(ida)-1] == ida[len(ida)-2] {
						continue
					}
					hoistedAbsID := ch2.ID
					if obj.Parent != boardG.Root {
						hoistedAbsID = obj.Parent.AbsID() + "." + ch2.ID
					}
					siblingsToBeHoisted = append(siblingsToBeHoisted, hoistedAbsID)
				}
			}
			chMK, err := d2parser.ParseMapKey(ch.AbsID())
			if err != nil {
				return nil, err
			}
			ida := d2graph.Key(chMK.Key)
			if ida[len(ida)-1] == ida[len(ida)-2] {
				continue
			}
			hoistedAbsID := ch.ID
			if obj.Parent != boardG.Root {
				hoistedAbsID = obj.Parent.AbsID() + "." + ch.ID
			}
			hoistedMK, err := d2parser.ParseMapKey(hoistedAbsID)
			if err != nil {
				return nil, err
			}

			conflictsWithNewID := false
			for _, id := range newIDs {
				if id == d2format.Format(hoistedMK.Key) {
					conflictsWithNewID = true
					break
				}
			}

			if conflictingObj, ok := boardG.Root.HasChild(d2graph.Key(hoistedMK.Key)); (ok && conflictingObj != obj) || conflictsWithNewID {
				newKey, _, err := generateUniqueKey(boardG, hoistedAbsID, ignored, append(newIDs, siblingsToBeHoisted...))
				if err != nil {
					return nil, err
				}
				newMK, err := parseEditKey(newKey)
				if err != nil {
					return nil, err
				}
				newAK := d2graph.Key(newMK.Key)
				conflictOldIDs[ch] = ch.ID
				conflictNewIDs[ch] = newAK[len(newAK)-1]
				newIDs = append(newIDs, d2format.Format(newMK.Key))
			} else {
				newIDs = append(newIDs, d2format.Format(hoistedMK.Key))
			}
		}
	}
	if len(mk.Edges) > 1 {
		return nil, nil
	}
	if len(mk.Edges) == 1 {
		// Anything deleted in an edge key cannot affect deltas
		if mk.EdgeKey != nil {
			return nil, nil
		}
		e, ok := obj.HasEdge(mk)
		if !ok {
			return nil, nil
		}
		if err := checkConnectionEdit(boardG, e, nil); err != nil {
			return nil, err
		}
		if boardG.BaseAST == nil || sparseEdgeFamily(obj, mk) || IsImportedEdge(boardG.BaseAST, e) ||
			len(GetWriteableEdgeRefs(e, boardG.BaseAST)) != len(e.References) {
			return deltas, nil
		}
		ea, ok := obj.FindEdges(mk)
		if !ok {
			return nil, nil
		}
		for _, e2 := range ea {
			if e2.SourceIndex() > e.SourceIndex() {
				if id := e2.SourceID(); id != "" {
					key, err := d2parser.ParseMapKey(id)
					if err != nil {
						return nil, err
					}
					*key.EdgeIndex.Int--
					deltas[id] = d2format.Format(key)
				}
			}
		}
		return deltas, nil
	}

	for _, ch := range obj.ChildrenArray {
		tmpRenames := func() func() {
			prevIDs := make(map[*d2graph.Object]string)
			for _, ch := range obj.ChildrenArray {
				prevIDs[ch] = ch.ID
				ch.Parent = obj.Parent
			}
			for k, v := range conflictNewIDs {
				k.ID = v
			}

			return func() {
				for k, v := range conflictOldIDs {
					k.ID = v
				}
				for _, ch := range obj.ChildrenArray {
					ch.Parent = obj
					ch.ID = prevIDs[ch]
				}
			}
		}

		appendNodeDelta := func(ch2 *d2graph.Object) {
			beforeAbsID := ch2.AbsID()
			revert := tmpRenames()
			deltas[beforeAbsID] = ch2.AbsID()
			revert()

		}
		appendEdgeDelta := func(ch2 *d2graph.Object) {
			for _, e := range obj.Graph.Edges {
				if e.SequenceKey == nil && e.LegacySequenceKey == nil && (e.Src == ch2 || e.Dst == ch2) {
					beforeAbsID := e.SourceID()
					if beforeAbsID == "" {
						continue
					}
					revert := tmpRenames()
					deltas[beforeAbsID] = e.SourceID()
					revert()

				}
			}
		}

		var recurse func(ch2 *d2graph.Object)
		recurse = func(ch2 *d2graph.Object) {
			for _, ch2 := range ch2.ChildrenArray {
				appendNodeDelta(ch2)
				appendEdgeDelta(ch2)
				recurse(ch2)
			}
		}

		appendNodeDelta(ch)
		appendEdgeDelta(ch)
		recurse(ch)
	}
	movedSequenceMessageDeltas(boardG, deltas, obj, nil)
	return deltas, nil
}

func RenameIDDeltas(g *d2graph.Graph, boardPath []string, key, newName string) (deltas map[string]string, err error) {
	defer xdefer.Errorf(&err, "failed to get deltas for renaming of %#v to %#v", key, newName)
	deltas = make(map[string]string)

	mk, err := parseEditKey(key)
	if err != nil {
		return nil, err
	}

	boardG := g
	if len(boardPath) > 0 {
		boardG = GetBoardGraph(g, boardPath)
		if boardG == nil {
			return nil, fmt.Errorf("board %v not found", boardPath)
		}
	}

	edgeTrimCommon(mk)
	obj := boardG.Root
	// The scope of a message need not be a shape: look it up from the root.
	if mk.Key != nil && len(mk.Edges) == 0 {
		var ok bool
		obj, ok = boardG.Root.HasChild(d2graph.Key(mk.Key))
		if !ok {
			return nil, nil
		}
	}
	if len(mk.Edges) > 1 {
		return nil, nil
	}
	if len(mk.Edges) == 1 {
		mk2, err := parseEditKey(newName)
		if err != nil {
			return nil, err
		}
		if len(mk2.Edges) == 0 {
			return nil, errors.New("cannot rename edge to node")
		}
		if len(mk2.Edges) > 1 {
			return nil, errors.New("cannot rename edge to edge chain")
		}

		if _, ok := obj.HasEdge(mk); !ok {
			return nil, nil
		}
		return previewConnection(g, boardPath, key, connectionChange{arrows: mk2.Edges[0]})
	}

	if mk.Key.Path[len(mk.Key.Path)-1].Unbox().ScalarString() == newName {
		return deltas, nil
	}

	mk.Key.Path[len(mk.Key.Path)-1].Unbox().SetString(newName)
	uniqueKeyStr, _, err := generateUniqueKey(boardG, d2format.Format(&d2ast.Key{Key: mk.Key}), obj, nil)
	if err != nil {
		return nil, err
	}
	uniqueKey, err := d2parser.ParseKey(uniqueKeyStr)
	if err != nil {
		return nil, err
	}
	newNameKey := uniqueKey.Path[len(uniqueKey.Path)-1].Unbox().ScalarString()
	newNameKey = d2format.Format(d2ast.RawString(newNameKey, true))

	beforeObjID := obj.ID

	appendNodeDelta := func(ch *d2graph.Object) {
		if obj.ID != newNameKey {
			beforeID := ch.AbsID()
			obj.ID = newNameKey
			deltas[beforeID] = ch.AbsID()
			obj.ID = beforeObjID
		}
	}

	appendEdgeDelta := func(ch *d2graph.Object) {
		for _, e := range obj.Graph.Edges {
			if e.SequenceKey == nil && e.LegacySequenceKey == nil && (e.Src == ch || e.Dst == ch) {
				if obj.ID != newNameKey {
					beforeID := e.SourceID()
					if beforeID == "" {
						continue
					}
					obj.ID = newNameKey
					deltas[beforeID] = e.SourceID()
					obj.ID = beforeObjID
				}
			}
		}
	}

	var recurse func(ch *d2graph.Object)
	recurse = func(ch *d2graph.Object) {
		for _, ch := range ch.ChildrenArray {
			appendNodeDelta(ch)
			appendEdgeDelta(ch)
			recurse(ch)
		}
	}
	appendNodeDelta(obj)
	appendEdgeDelta(obj)
	recurse(obj)
	renamedBranchDeltas(boardG, obj, uniqueKey.Last(), deltas)
	movedSequenceMessageDeltas(boardG, deltas, nil, nil)
	return deltas, nil
}

func hasSpace(tag string) bool {
	for _, r := range tag {
		if unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func getMostNestedRefs(obj *d2graph.Object) []d2graph.Reference {
	var most d2graph.Reference
	for _, ref := range obj.References {
		if len(ref.MapKey.Edges) == 0 {
			most = ref
			break
		}
	}
	for _, ref := range obj.References {
		if len(ref.MapKey.Edges) != 0 {
			continue
		}

		scopeKey, err := d2parser.ParseKey(ref.ScopeObj.AbsID())
		if err != nil {
			scopeKey = &d2ast.KeyPath{}
		}
		mostKey, err := d2parser.ParseKey(most.ScopeObj.AbsID())
		if err != nil {
			mostKey = &d2ast.KeyPath{}
		}
		_, resolvedScopeKey, err := d2graph.ResolveUnderscoreKey(d2graph.Key(scopeKey), ref.ScopeObj)
		if err != nil {
			continue
		}
		_, resolvedMostKey, err := d2graph.ResolveUnderscoreKey(d2graph.Key(mostKey), ref.ScopeObj)
		if err != nil {
			continue
		}
		if len(resolvedScopeKey) > len(resolvedMostKey) {
			most = ref
		}
	}

	var out []d2graph.Reference
	for _, ref := range obj.References {
		if len(ref.MapKey.Edges) != 0 {
			continue
		}
		if ref.ScopeObj.AbsID() == most.ScopeObj.AbsID() {
			out = append(out, ref)
		}
	}

	return out
}

func UpdateImport(dsl, path string, newPath *string) (_ string, err error) {
	if newPath == nil {
		defer xdefer.Errorf(&err, "failed to remove import %#v", path)
	} else {
		defer xdefer.Errorf(&err, "failed to update import from %#v to %#v", path, *newPath)
	}

	ast, err := d2parser.Parse("", strings.NewReader(dsl), nil)
	if err != nil {
		return "", err
	}

	_updateImport(ast, path, newPath)

	return d2format.Format(ast), nil
}

func _updateImport(m *d2ast.Map, oldPath string, newPath *string) {
	for i := 0; i < len(m.Nodes); i++ {
		node := m.Nodes[i]

		if node.Import != nil {
			importPath := node.Import.PathWithPre()
			if matchesImportPath(importPath, oldPath) {
				if newPath == nil {
					if node.Import.Spread {
						m.Nodes = append(m.Nodes[:i], m.Nodes[i+1:]...)
						i--
					} else {
						node.Import = nil
					}
				} else {
					updateImportPath(node.Import, getNewImportPath(importPath, oldPath, *newPath))
				}
				continue
			}
		}

		if node.MapKey != nil {
			if node.MapKey.Value.Import != nil {
				importPath := node.MapKey.Value.Import.PathWithPre()
				if matchesImportPath(importPath, oldPath) {
					if newPath == nil {
						if node.MapKey.Value.Import.Spread && node.MapKey.Value.Map == nil {
							m.Nodes = append(m.Nodes[:i], m.Nodes[i+1:]...)
							i--
						} else {
							node.MapKey.Value.Import = nil
						}
					} else {
						updateImportPath(node.MapKey.Value.Import, getNewImportPath(importPath, oldPath, *newPath))
					}
				}
			}

			primaryImport := node.MapKey.Primary.Unbox()
			if primaryImport != nil {
				value, ok := primaryImport.(d2ast.Value)
				if ok {
					importBox := d2ast.MakeValueBox(value)
					if importBox.Import != nil {
						importPath := importBox.Import.PathWithPre()
						if matchesImportPath(importPath, oldPath) {
							if newPath == nil {
								node.MapKey.Primary = d2ast.ScalarBox{}
							} else {
								updateImportPath(importBox.Import, getNewImportPath(importPath, oldPath, *newPath))
							}
						}
					}
				}
			}

			if node.MapKey.Value.Map != nil {
				_updateImport(node.MapKey.Value.Map, oldPath, newPath)
			}
		}
	}
}

func updateImportPath(imp *d2ast.Import, newPath string) {
	var pre string
	pathPart := newPath

	for i, r := range newPath {
		if r != '.' && r != '/' {
			pre = newPath[:i]
			pathPart = newPath[i:]
			break
		}
	}

	if pre == "" && len(newPath) > 0 && (newPath[0] == '.' || newPath[0] == '/') {
		pre = newPath
		pathPart = ""
	}

	imp.Pre = pre

	if pathPart != "" {
		if len(imp.Path) > 0 {
			imp.Path[0] = d2ast.MakeValueBox(d2ast.RawString(pathPart, true)).StringBox()
		} else {
			imp.Path = []*d2ast.StringBox{
				d2ast.MakeValueBox(d2ast.RawString(pathPart, true)).StringBox(),
			}
		}
	} else if len(imp.Path) == 0 {
		imp.Path = []*d2ast.StringBox{
			d2ast.MakeValueBox(d2ast.RawString("", true)).StringBox(),
		}
	}
}

func matchesImportPath(importPath, oldPath string) bool {
	isDir := strings.HasSuffix(oldPath, "/")
	if isDir {
		return strings.HasPrefix(importPath, oldPath)
	}
	return importPath == oldPath
}

func getNewImportPath(importPath, oldPath, newPath string) string {
	isOldDir := strings.HasSuffix(oldPath, "/")
	isNewDir := strings.HasSuffix(newPath, "/")
	if isOldDir && isNewDir {
		relPath := importPath[len(oldPath):]
		return newPath + relPath
	}
	return newPath
}
