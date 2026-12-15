package d2ir

import (
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2target"
)

// SequenceShapeCache resolves the same class-provided shape and branch options
// for glob matching and for the subsequent graph normalization.
type SequenceShapeCache map[*Map]sequenceClassState

type sequenceClassState struct {
	shape    string
	branched string
}

func (cache *SequenceShapeCache) Value(m *Map, branched bool, lookup func(*Map, string) *Map) string {
	if m == nil {
		return ""
	}
	if !branched {
		if f := m.getFieldIndexed(d2ast.FlatUnquotedString("shape")); f != nil && f.Primary() != nil && !f.Primary().FromGlob() {
			return d2target.CanonicalShape(f.Primary().Value.ScalarString())
		}
	}
	state := cache.state(m, lookup)
	if branched {
		return state.branched
	}
	return state.shape
}

func (cache *SequenceShapeCache) state(m *Map, lookup func(*Map, string) *Map) sequenceClassState {
	if m == nil {
		return sequenceClassState{}
	}
	var res sequenceClassState
	if class := m.getFieldIndexed(d2ast.FlatUnquotedString("class")); class != nil {
		var names []string
		if class.Primary() != nil {
			names = append(names, class.Primary().String())
		} else if array, ok := class.Composite.(*Array); ok {
			for _, value := range array.Values {
				if scalar, ok := value.(*Scalar); ok {
					names = append(names, scalar.Value.ScalarString())
				}
			}
		}
		for _, name := range names {
			classMap := lookup(m, name)
			if classMap == nil {
				continue
			}
			if *cache == nil {
				*cache = make(map[*Map]sequenceClassState)
			}
			inherited, known := (*cache)[classMap]
			if !known {
				// A temporary empty value also terminates cyclic lookups. The
				// normal class compiler reports cycles at their source keys.
				(*cache)[classMap] = sequenceClassState{}
				inherited = cache.state(classMap, lookup)
				(*cache)[classMap] = inherited
			}
			if inherited.shape != "" {
				if res.shape != "" && res.shape != inherited.shape {
					res.branched = ""
				}
				res.shape = inherited.shape
			}
			if inherited.branched != "" {
				res.branched = inherited.branched
			}
		}
	}
	if shape := m.getFieldIndexed(d2ast.FlatUnquotedString("shape")); shape != nil {
		optField := shape
		if shape.Primary() != nil && (res.shape == "" || !shape.Primary().FromGlob()) {
			next := d2target.CanonicalShape(shape.Primary().Value.ScalarString())
			if res.shape != "" && res.shape != next {
				res.branched = ""
				optField = shape.ShapeOptionsAfterPrimary()
			}
			res.shape = next
		}
		if optField != nil && optField.Map() != nil {
			if b := optField.Map().getFieldIndexed(d2ast.FlatUnquotedString("branched")); b != nil && b.Primary() != nil && (res.branched == "" || !b.primary.FromGlob()) {
				res.branched = strings.ToLower(b.Primary().Value.ScalarString())
			}
		}
	}
	return res
}

func (c *compiler) sequenceShapeValue(m *Map, branched bool) string {
	return c.sequenceShapeCache.Value(m, branched, func(scope *Map, name string) *Map {
		for board := ParentBoard(scope); board != nil; {
			f := board.Map().getFieldIndexed(d2ast.FlatUnquotedString("classes"), d2ast.FlatUnquotedString(name))
			if f != nil {
				return f.Map()
			}
			outer := ParentMap(board)
			if outer == nil {
				break
			}
			board = ParentBoard(outer)
		}
		return nil
	})
}

func sequenceObjectStyle(path *d2ast.KeyPath, value *d2ast.Map) bool {
	if len(path.Path) > 1 {
		return d2ast.Keyword(path.Path[1].Unbox()) != ""
	}
	if value == nil {
		return false
	}
	for _, n := range value.Nodes {
		if k := n.MapKey; k != nil && !k.Ampersand && !k.NotAmpersand &&
			(k.Key == nil || d2ast.Keyword(k.Key.Path[0].Unbox()) == "") {
			return false
		}
	}
	return true
}

// SequenceEndpointOnly reports an implicit participant introduced solely by
// message endpoints. Such a field beside a branch is not a branch declaration.
func (f *Field) SequenceEndpointOnly() bool {
	return len(f.References) != 0 && !slices.ContainsFunc(f.References, func(ref *FieldReference) bool {
		return ref.Context().Edge == nil || ref.KeyPath == ref.Context().Key.Key
	})
}

type sequenceGlobTargets struct {
	scope        *Map
	participants []*Field
	frames       map[*Field]bool
	messages     []*Edge
}

func (c *compiler) sequenceTargets(m *Map, source *d2ast.Key) *sequenceGlobTargets {
	t := &sequenceGlobTargets{scope: m, frames: make(map[*Field]bool)}
	var collect func(*Map, bool)
	collect = func(scope *Map, frame bool) {
		branched := frame && c.sequenceShapeValue(scope, true) == "true"
		for _, f := range scope.Fields {
			if !c.reserveGlobWork(source, 1) {
				return
			}
			if f.Name == nil || d2ast.Keyword(f.Name) != "" {
				continue
			}
			if c.sequenceShapeValue(f.Map(), false) == "edge-group" || (branched && !f.SequenceEndpointOnly()) {
				t.frames[f] = true
				if f.Map() != nil {
					collect(f.Map(), true)
				}
			} else {
				if frame {
					t.participants = append(t.participants, f)
				}
				// Self-calls between activations can live in their actor's
				// map instead of the containing frame.
				if child := f.Map(); child.mayHaveEdges() {
					collect(child, false)
				}
			}
		}
		if !c.reserveGlobWork(source, int64(len(scope.Edges))) {
			return
		}
		t.messages = append(t.messages, scope.Edges...)
	}
	collect(m, false)
	return t
}

// The IR can store a parent-relative message beside its frame. Remove frame
// names from each actual endpoint, regardless of the map holding the edge.
func (t *sequenceGlobTargets) endpoint(f *Field) []d2ast.String {
	var path []d2ast.String
	for _, field := range t.scope.pathToField(f) {
		if !t.frames[field] {
			path = append(path, field.Name)
		}
	}
	return path
}

// If a suffix fails, extend only the most recent glob and retry that suffix.
// This avoids recursively enumerating partitions of a deeply nested path.
func (c *compiler) sequenceEndpointMatches(pattern, path []d2ast.String) bool {
	i, suffix, start := 0, 0, 0
	for j := 0; j < len(path); j++ {
		if i < len(pattern) {
			part := pattern[i]
			if us, ok := part.(*d2ast.UnquotedString); ok && us.Pattern != nil {
				double := d2ast.IsDoubleGlob(us.Pattern)
				if double || d2ast.IsTripleGlob(us.Pattern) {
					i++
					if i == len(pattern) {
						return true
					}
					if double && d2ast.Keyword(pattern[i]) == "" {
						// Try the participant after ** at the current level first.
						j--
					}
					suffix, start = i, j
					continue
				}
				if matchPattern(path[j].ScalarString(), us.Pattern) {
					i++
					continue
				}
			} else if strings.EqualFold(part.ScalarString(), path[j].ScalarString()) {
				i++
				continue
			}
		}
		if suffix == 0 || !c.reserveGlobWork(pattern[suffix-1], int64(i-suffix+1)) {
			return false
		}
		start++
		i, j = suffix, start
	}
	return i == len(pattern)
}

func (t *sequenceGlobTargets) selectMessages(selector *EdgeID, ref *RefContext, glob *globContext, c *compiler) []*Edge {
	var edges []*Edge
	for _, e := range t.messages {
		if !c.reserveEdgeWork(ref.Edge) {
			return nil
		}
		key := glob.edgeKey(e)
		if _, applied := glob.edges(key)[key]; applied {
			continue
		}
		id, scope := e.ID, ParentMap(e)
		src, dst := scope.getFieldIndexed(id.SrcPath...), scope.getFieldIndexed(id.DstPath...)
		if src == nil || dst == nil {
			continue
		}
		srcPath, dstPath := t.endpoint(src), t.endpoint(dst)
		direct := selector.SrcArrow == id.SrcArrow && selector.DstArrow == id.DstArrow &&
			c.sequenceEndpointMatches(selector.SrcPath, srcPath) && c.sequenceEndpointMatches(selector.DstPath, dstPath)
		reverse := selector.SrcArrow == id.DstArrow && selector.DstArrow == id.SrcArrow &&
			c.sequenceEndpointMatches(selector.SrcPath, dstPath) && c.sequenceEndpointMatches(selector.DstPath, srcPath)
		if !direct && !reverse {
			continue
		}
		if !c.reserveEdgePair(ref.Edge, glob, src, dst, true) {
			return nil
		}
		glob.edges(key)[key] = struct{}{}
		edges = append(edges, e)
	}
	return edges
}

func sequenceStyleRule(key *d2ast.Key) bool {
	if len(key.Edges) != 0 {
		return key.Key == nil && key.EdgeIndex != nil && key.EdgeIndex.Glob && replaysEdgeProperties(key) &&
			!slices.ContainsFunc(key.Edges, sameRecursiveEndpoints)
	}
	return key.Key != nil && key.Key.Path[0].UnquotedString != nil && key.Key.Path[0].UnquotedString.Pattern != nil &&
		!key.Key.HasMultiGlob() && sequenceObjectStyle(key.Key, key.Value.Map)
}

// Frames can acquire their shape or their contents after their declaration.
// Wait until substitutions have materialized them, then replay only existing-
// object selectors against the participants and messages the frames introduced.
func (c *compiler) applySequenceGlobs(m *Map) {
	lazy, replay, worklist := c.lazyGlobBeingApplied, c.replayingSpreadGlobs, c.applyingLazyWorklist
	c.lazyGlobBeingApplied, c.replayingSpreadGlobs, c.applyingLazyWorklist = true, true, true
	defer func() {
		c.lazyGlobBeingApplied, c.replayingSpreadGlobs, c.applyingLazyWorklist = lazy, replay, worklist
		c.sequenceGlobs = nil
	}()
	rules := c.sequenceStyleRules[m]
	// Reopening a map starts a new lexical glob stack. Its original selectors
	// still describe the participants shared between all of its sequence frames.
	for _, g := range m.globs {
		if g.refctx.ScopeMap == m && sequenceStyleRule(g.refctx.Key) && !slices.Contains(rules, g) {
			rules = append(rules, g)
		}
	}
	for _, g := range rules {
		if c.stopped() {
			return
		}
		key := g.refctx.Key
		if c.sequenceGlobs == nil {
			c.sequenceGlobs = c.sequenceTargets(m, key)
			if len(c.sequenceGlobs.frames) == 0 {
				return
			}
		}
		c.globContextStack = append(c.globContextStack, []*globContext{g})
		c.compileKey(g.refctx)
		c.globContextStack = c.globContextStack[:len(c.globContextStack)-1]
	}
	if targets := c.sequenceGlobs; targets != nil {
		// A subsequent local null can have removed a property before these
		// deferred glob assignments were materialized.
		clearDeleted := func(scope *Map) {
			if scope != nil && scope.HasSequenceDeletions() && !c.stopped() {
				if err := ApplySequenceDeletions(c.ctx, []*Map{scope}, nil); err != nil {
					c.expansionErr = err
					c.halted = true
				}
			}
		}
		for _, actor := range targets.participants {
			clearDeleted(actor.Map())
		}
		for _, message := range targets.messages {
			clearDeleted(message.Map())
		}
	}
}
