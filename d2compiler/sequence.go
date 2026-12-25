package d2compiler

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

func sequencePathKey(path []d2ast.String) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = strings.ToLower(p.ScalarString())
	}
	return strings.Join(parts, "\x00")
}

func (c *compiler) sequenceShape(m *d2ir.Map) string {
	return c.sequenceShapeValue(m, false)
}

func (c *compiler) sequenceShapeValue(m *d2ir.Map, branched bool) string {
	if c.stopped() {
		return ""
	}
	return c.sequenceClassValues.Value(m, branched, c.getClassMap)
}

func sequenceObjectField(f *d2ir.Field) bool {
	_, reserved := d2ast.ReservedKeywords[strings.ToLower(f.Name.ScalarString())]
	return !(reserved && f.Name.IsUnquoted())
}

func sequenceItemShape(shape string) bool {
	switch shape {
	case "", d2target.ShapeSequenceDiagramActor, d2target.ShapeSequenceDiagramActorGroup,
		d2target.ShapeSequenceDiagramEdgeGroup, d2target.ShapeSequenceDiagramCheckpoint:
		return false
	}
	return true
}

// Normalize v2 message groups only after imports, variables, and boards have
// been resolved by the IR compiler.
func (c *compiler) sequenceDiagramMaps(m *d2ir.Map, selected map[*d2ir.Map]bool) bool {
	if c.stopped() {
		return false
	}
	if c.sequenceShape(m) == d2target.ShapeSequenceDiagramV2 {
		selected[m] = true
		return true
	}
	found := false
	for _, f := range m.Fields {
		if sequenceObjectField(f) && f.Map() != nil && c.sequenceDiagramMaps(f.Map(), selected) {
			found = true
		}
	}
	if found {
		selected[m] = false
	}
	return found
}

func (c *compiler) preprocessSequenceDiagram(diagram *d2ir.Map) error {
	type scope struct {
		m            *d2ir.Map
		original     []d2ast.String
		canonical    []d2ast.String
		messageGroup bool
		branched     bool
	}
	var scopes []scope
	var importedItems []int
	actorGroups := make(map[string]bool)
	branches := make(map[*d2ir.Field]bool)
	invalid := false
	paths := make(map[string][]d2ast.String)
	base := d2ir.BoardIDA(diagram)
	frame := func(scope *d2ir.Map) bool {
		return c.sequenceShape(scope) == d2target.ShapeSequenceDiagramEdgeGroup || c.sequenceShapeValue(d2ir.ParentMap(scope), true) == "true"
	}
	// Materialized references no longer carry an IR scope. Pair the AST
	// body with its surviving frame within this particular import site.
	var sites map[*d2ir.Map]map[*d2ast.Map]*d2ir.Map
	var collect func(*d2ir.Map, []d2ast.String, []d2ast.String, bool)
	collect = func(m *d2ir.Map, canonical, group []d2ast.String, isGroup bool) {
		m.PruneSequenceFrameReferences(diagram, base, frame, func(ref d2ir.Reference) bool {
			site := m
			for site != nil && site != diagram && !frame(site) {
				site = d2ir.ParentMap(site)
			}
			if site == nil {
				return false
			}
			if sites == nil {
				sites = make(map[*d2ir.Map]map[*d2ast.Map]*d2ir.Map)
			}
			index := sites[site]
			if index == nil {
				index = make(map[*d2ast.Map]*d2ir.Map)
				sites[site] = index
				indexSequenceBodies(site, index)
			}
			owner := index[ref.Context().Scope]
			if owner == nil {
				return true
			}
			if frame(owner) {
				c.recordSequenceScope(ref, d2ir.BoardIDA(owner), false)
			}
			return false
		})
		original := d2ir.BoardIDA(m)
		branched := isGroup && c.sequenceShapeValue(m, true) == "true"
		scopes = append(scopes, scope{m, original, canonical, isGroup, branched})
		paths[sequencePathKey(original)] = canonical
		// Retain the containing message group as the reference scope of moved
		// actors' contents. Their graph parent remains the owning actor.
		referenceScope := canonical
		if group != nil {
			referenceScope = group
		}
		c.sequenceScopes[sequencePathKey(original)] = referenceScope
		if group != nil {
			for _, e := range m.Edges {
				owner := group
				if branched {
					// IR stores parent-relative endpoints in their common map,
					// while the sequence row belongs to the authored branch.
					_, index := d2ir.DeclarationOrder(e)
					decl := e.References[index]
					branch := sequenceMessageBranch(m, decl)
					if branch == nil {
						c.errorf(decl.AST(), "place messages inside a named branch of the branched edge-group")
						invalid = true
						continue
					}
					owner = append(slices.Clone(group), branch.Name)
				}
				for _, ref := range e.References {
					c.recordSequenceScope(ref, owner, false)
				}
			}
		}
		for _, f := range m.Fields {
			if !sequenceObjectField(f) {
				continue
			}
			if group != nil {
				for _, ref := range f.References {
					c.recordSequenceScope(ref, group, !isGroup && !ref.InEdge())
				}
			}
			parent := canonical
			childGroup := group
			childShape := c.sequenceShape(f.Map())
			if childShape == d2target.ShapeSequenceDiagramV2 || childShape == d2target.ShapeSequenceDiagram {
				c.errorf(f.LastRef().AST(), "actors in sequence diagrams cannot themselves be sequence diagrams: %s", f.Name.ScalarString())
				invalid = true
				continue
			}
			branch := branched && !f.SequenceEndpointOnly()
			if branch {
				branches[f] = true
			}
			if branch && childShape != "" {
				if hasExplicitShape(f.Map()) {
					c.errorf(f.LastRef().AST(), "a branch cannot have a shape; place nested shapes inside the branch")
					invalid = true
				} else {
					childShape = ""
				}
			}
			childIsGroup := childShape == d2target.ShapeSequenceDiagramEdgeGroup || branch
			if isGroup && !childIsGroup && childShape != d2target.ShapeSequenceDiagramCheckpoint {
				parent = base
				if existing := diagram.SequenceField(f.Name); existing != nil {
					switch c.sequenceShape(existing.Map()) {
					case d2target.ShapeSequenceDiagramEdgeGroup:
						c.errorf(f.LastRef().AST(), "sequence diagram actor %q conflicts with an edge-group of the same name", f.Name.ScalarString())
						invalid = true
					case d2target.ShapeSequenceDiagramCheckpoint:
						c.errorf(f.LastRef().AST(), "sequence diagram actor %q conflicts with a checkpoint of the same name", f.Name.ScalarString())
						invalid = true
					}
				}
			}
			childPath := append(append([]d2ast.String(nil), parent...), f.Name)
			if childIsGroup {
				childGroup = childPath
			}
			originalChild := append(append([]d2ast.String(nil), original...), f.Name)
			paths[sequencePathKey(originalChild)] = childPath
			if childShape == d2target.ShapeSequenceDiagramActorGroup {
				actorGroups[sequencePathKey(childPath)] = true
			} else if group != nil && !isGroup && sequenceItemShape(childShape) && (f.ImportAST() != nil || m.HasSequenceDeletions()) {
				// A shaped descendant of a participant is a note or event.
				// Its participant's actor-group may be declared in a different frame.
				importedItems = append(importedItems, len(scopes))
			}
			if f.Map() != nil {
				collect(f.Map(), childPath, childGroup, childIsGroup)
			}
		}
	}
	collect(diagram, base, nil, false)
	if invalid {
		return nil
	}

	// Null removes the original field from the IR. Remember its identity for
	// subsequent clears and re-declarations in the same occurrence.
	removed := make(map[*d2ir.Map]map[string]bool)
	for _, s := range scopes {
		if !s.m.HasSequenceDeletions() || len(s.original) <= len(s.canonical) || actorGroups[sequencePathKey(s.canonical)] {
			continue
		}
		err := s.m.VisitDeletedSequenceImports(c.ctx, func(f *d2ir.Field) {
			if sequenceItemShape(c.sequenceShape(f.Map())) {
				if removed[s.m] == nil {
					removed[s.m] = make(map[string]bool)
				}
				removed[s.m][strings.ToLower(f.Name.ScalarString())] = true
			}
		})
		if err != nil {
			return err
		}
	}
	wasImported := func(f *d2ir.Field) bool {
		return sequenceObjectField(f) && removed[d2ir.ParentMap(f)][strings.ToLower(f.Name.ScalarString())]
	}

	// Imports have already received their local edits. Separate their timeline
	// items before reconciling deletions or overlaying the shared participants.
	// Use private child keys that cannot collide with authored names. The graph
	// exposes the source path and original label, never the private spelling.
	if len(importedItems) != 0 {
		taken := make(map[string]bool, len(paths))
		for _, path := range paths {
			taken[sequencePathKey(path)] = true
		}
		if c.sequenceOccurrences == nil {
			c.sequenceOccurrences = make(map[d2ast.String][]d2ast.String)
		}
		for _, i := range importedItems {
			s := scopes[i]
			last := len(s.canonical) - 1
			if actorGroups[sequencePathKey(s.canonical[:last])] {
				continue // An actor with a custom header shape.
			}
			f := d2ir.ParentField(s.m)
			if f.ImportAST() == nil && !wasImported(f) {
				continue
			}
			id := d2format.FormatKeyPath(s.original[len(base):])
			s.canonical[last] = d2ast.FlatDoubleQuotedString(id)
			for n := 2; taken[sequencePathKey(s.canonical)]; n++ {
				s.canonical[last] = d2ast.FlatDoubleQuotedString(id + " " + strconv.Itoa(n))
			}
			taken[sequencePathKey(s.canonical)] = true
			f.Name = s.canonical[last]
			c.sequenceOccurrences[f.Name] = s.original
		}
	}

	// Deleting an actor or one of its attributes must also clear preceding
	// declarations in sibling frames. Do this while each endpoint still has
	// the original edge scope that created it.
	if slices.ContainsFunc(scopes, func(s scope) bool { return s.m.HasSequenceDeletions() }) {
		actorScopes := []*d2ir.Map{diagram}
		var branchScopes []*d2ir.Map
		shared := make(map[string][]*d2ir.Map)
		for _, s := range scopes {
			if s.branched {
				// A branch can reference _.actor, stored directly beside the
				// branches. Receive actor deletions here, but never propagate a
				// deleted branch to an actor with the same name.
				branchScopes = append(branchScopes, s.m)
			}
			if s.messageGroup && !s.branched {
				actorScopes = append(actorScopes, s.m)
			} else if s.m != diagram {
				key := sequencePathKey(s.canonical)
				shared[key] = append(shared[key], s.m)
			}
		}
		if err := d2ir.ApplySequenceDeletions(c.ctx, actorScopes, func(f *d2ir.Field) bool {
			shape := c.sequenceShape(f.Map())
			return !branches[f] && sequenceObjectField(f) && shape != d2target.ShapeSequenceDiagramEdgeGroup && shape != d2target.ShapeSequenceDiagramCheckpoint
		}, branchScopes...); err != nil {
			return err
		}
		// An imported note removed by a scoped null no longer appears in
		// the collected items. Its deletion must stay in that occurrence too.
		sharedField := func(f *d2ir.Field) bool { return !wasImported(f) }
		for _, parts := range shared {
			if err := d2ir.ApplySequenceDeletions(c.ctx, parts, sharedField); err != nil {
				return err
			}
		}
	}

	// Resolve both endpoints independently in the original hierarchy, then
	// express their canonical paths relative to their eventual graph scope.
	// This also handles parent paths and edges within hoisted actor maps.
	for _, s := range scopes {
		for _, e := range s.m.Edges {
			if e.ID.HasEdgeEndpoint() {
				c.errorf(e.References[0].AST(), sequenceBranchError)
				continue
			}
			// Graph edge indexes span frames. Source indexes belong to the
			// original IR scope, including materialized imports and variables.
			e.SequenceKey = &d2ast.Key{Edges: []*d2ast.Edge{e.ID.AST()}, EdgeIndex: &d2ast.EdgeIndex{Int: e.ID.Index}}
			if len(s.original) != 0 {
				e.SequenceKey.Key = d2ast.MakeKeyPathString(s.original)
			}
			for _, endpoint := range []*[]d2ast.String{&e.ID.SrcPath, &e.ID.DstPath} {
				absolute := append([]d2ast.String(nil), s.original...)
				path := *endpoint
				for len(path) > 0 && path[0].IsUnquoted() && path[0].ScalarString() == "_" {
					if len(absolute) > 0 {
						absolute = absolute[:len(absolute)-1]
					}
					path = path[1:]
				}
				absolute = append(absolute, path...)
				for i := len(absolute); i >= len(base); i-- {
					if canonical, ok := paths[sequencePathKey(absolute[:i])]; ok {
						absolute = append(append([]d2ast.String(nil), canonical...), absolute[i:]...)
						break
					}
				}
				common := 0
				for common < len(absolute) && common < len(s.canonical) &&
					sequencePathKey(absolute[common:common+1]) == sequencePathKey(s.canonical[common:common+1]) {
					common++
				}
				// An endpoint naming this scope or one of its ancestors must
				// retain a final identifier. Empty paths (or only underscores)
				// are not valid IR edge paths during the subsequent hoist.
				if common == len(absolute) && common > 0 {
					common--
				}
				var relative []d2ast.String
				for i := common; i < len(s.canonical); i++ {
					relative = append(relative, d2ast.FlatUnquotedString("_"))
				}
				*endpoint = append(relative, absolute[common:]...)
			}
		}
	}

	// Iterate the snapshot: moving fields must not skip siblings or process
	// newly appended actors again. Copy through OverlayMap to retain IR parents.
	for _, s := range scopes {
		if !s.messageGroup {
			continue
		}
		var retained []*d2ir.Field
		for _, f := range s.m.Fields {
			shape := c.sequenceShape(f.Map())
			if !sequenceObjectField(f) || branches[f] || shape == d2target.ShapeSequenceDiagramEdgeGroup || shape == d2target.ShapeSequenceDiagramCheckpoint {
				retained = append(retained, f)
				continue
			}
			d2ir.OverlaySequenceActor(diagram, f)
		}
		// This is a move, not a user deletion: DeleteField would also remove
		// messages whose original references named the moved actors.
		s.m.Fields = retained
	}
	return nil
}

// Index only the live bodies in this occurrence. Cached imports can
// share AST pointers with another occurrence that has different edits.
func indexSequenceBodies(m *d2ir.Map, index map[*d2ast.Map]*d2ir.Map) {
	if parent := d2ir.ParentField(m); parent != nil {
		for _, r := range parent.References {
			if k := r.Context().Key; k != nil && k.Value.Map != nil && r.Primary() {
				index[k.Value.Map] = m
			}
		}
	}
	for _, f := range m.Fields {
		if f.Map() != nil && sequenceObjectField(f) {
			indexSequenceBodies(f.Map(), index)
		}
	}
}

func sequenceMessageBranch(frame *d2ir.Map, ref *d2ir.EdgeReference) *d2ir.Field {
	context := ref.Context()
	// The IR map that owns the edge can differ from the map that declared
	// it. Resolve the declaring branch structurally, including dotted keys.
	if scope := context.ScopeMap; scope != nil && !d2ir.IsVar(scope) {
		prefix, path := d2ir.BoardIDA(frame), d2ir.BoardIDA(scope)
		if len(path) > len(prefix) && sequencePathKey(path[:len(prefix)]) == sequencePathKey(prefix) {
			if field := frame.GetField(path[len(prefix)]); field != nil && !field.SequenceEndpointOnly() {
				return field
			}
		}
	}
	for _, field := range frame.Fields {
		if !sequenceObjectField(field) || field.SequenceEndpointOnly() {
			continue
		}
		for _, r := range field.References {
			key := r.Context().Key
			if key == context.Key && r.KeyPath == key.Key {
				return field
			}
			if key.Value.Map == nil {
				continue
			}
			// Materialized imports have no IR scope. Their references still
			// point into the authored AST, including for generated source.
			if key.Value.Map == context.Scope {
				return field
			}
			at := context.Key.GetRange()
			if at.Start.Before(at.End) && at.Path == key.Range.Path &&
				!at.Start.Before(key.Range.Start) && !key.Range.End.Before(at.End) {
				return field
			}
		}
	}
	return nil
}

// Remember the owning frame before hoisting participants. Imports and
// templates lack a local scope. A dotted item such as result.ok.Bank.note
// can also be declared above its frame.
func (c *compiler) recordSequenceScope(ref d2ir.Reference, group []d2ast.String, item bool) {
	if _, ok := c.sequenceRefScopes[ref]; ok {
		return
	}
	m := ref.Context().ScopeMap
	if m != nil && !d2ir.IsVar(m) {
		if !item {
			return
		}
		// A parent-relative key can name a deeper frame in a sibling.
		// Only move the item into a descendant of its lexical scope.
		path := d2ir.BoardIDA(m)
		if len(path) >= len(group) || sequencePathKey(path) != sequencePathKey(group[:len(path)]) {
			return
		}
	}
	if c.sequenceRefScopes == nil {
		c.sequenceRefScopes = make(map[d2ir.Reference][]d2ast.String)
	}
	c.sequenceRefScopes[ref] = group
}

func (c *compiler) sequenceScope(ref d2ir.Reference) ([]d2ast.String, bool) {
	if group, ok := c.sequenceRefScopes[ref]; ok {
		return group, true
	}
	m := ref.Context().ScopeMap
	if m == nil || d2ir.IsVar(m) {
		return nil, false
	}
	path := d2ir.BoardIDA(m)
	if len(c.sequenceScopes) != 0 {
		if canonical, ok := c.sequenceScopes[sequencePathKey(path)]; ok {
			return canonical, true
		}
	}
	return path, true
}

func hasExplicitShape(m *d2ir.Map) bool {
	if m == nil {
		return false
	}
	shape := m.GetField(d2ast.FlatUnquotedString("shape"))
	return shape != nil && shape.Primary() != nil && !shape.PrimaryImplicit()
}

func (c *compiler) compileSequenceDiagrams(g, base *d2graph.Graph) {
	unused := make(map[*d2graph.Object]bool)
	for _, obj := range append([]*d2graph.Object{g.Root}, g.Objects...) {
		if obj.SequencePath != nil {
			// Endpoint resolution is complete. Retire the private IR name and
			// index the item under its unique frame-qualified path.
			delete(obj.Parent.Children, strings.ToLower(obj.ID))
			obj.ID = obj.SequencePath[len(obj.SequencePath)-1]
			obj.Parent.Children[strings.ToLower(obj.AbsID())] = obj
		}
		// A recursive shape default can style actor headers. Keep implicit
		// endpoints below them as spans, but leave off-timeline objects alone.
		if obj.Shape.Value != "" && c.isImplicitShape(&obj.Attributes) {
			if obj.IsSequenceDiagramBranch() || (obj.SequenceTimelineOwner() != nil &&
				obj.Parent.SequenceDiagramActor() != nil && obj.SequenceEndpointOnly()) {
				obj.Shape = d2graph.Scalar{}
			}
		}
		if obj.IsSequenceDiagramV2() && obj.Direction.MapKey != nil && obj.Direction.Value != "down" {
			if c.isImplicitDirection(&obj.Attributes) {
				obj.Direction = d2graph.Scalar{}
			} else {
				c.errorf(obj.Direction.MapKey, "sequence-diagram lays out messages from top to bottom; direction must be down")
			}
		}
		if obj.IsGridDiagram() && len(obj.ChildrenArray) != 0 && obj.SequenceTimelineOwner() != nil {
			// The timeline places the contents of participants and frames.
			for _, grid := range []*d2graph.Scalar{obj.GridRows, obj.GridColumns} {
				if grid != nil && c.gridDefaults[grid] == gridExplicit {
					c.errorf(grid.MapKey, "layout cannot be set inside a sequence diagram")
				}
			}
			obj.GridRows, obj.GridColumns, obj.GridRowsFirst, obj.GridMap = nil, nil, nil, nil
		}
		switch obj.Shape.Value {
		case d2target.ShapeSequenceDiagramEdgeGroup:
			if obj.WidthAttr != nil {
				if c.isImplicitScalar(obj.WidthAttr) {
					obj.WidthAttr = nil
				} else {
					c.errorf(obj.WidthAttr.MapKey, "edge-group width is determined by its participants")
				}
			}
			if !obj.OuterSequenceDiagram().IsSequenceDiagramV2() ||
				(!obj.Parent.IsSequenceDiagramV2() && !obj.Parent.IsSequenceDiagramGroup() && !obj.Parent.IsSequenceDiagramBranch()) {
				c.errorf(obj.Shape.MapKey, "edge-group must be inside a sequence-diagram or another edge-group")
			}
		case d2target.ShapeSequenceDiagramCheckpoint:
			if !obj.Parent.IsSequenceDiagramV2() && !obj.Parent.IsSequenceDiagramGroup() && !obj.Parent.IsSequenceDiagramBranch() {
				c.errorf(obj.Shape.MapKey, "sequence-diagram-checkpoint must be inside a sequence-diagram, frame, or branch")
			}
			if len(obj.ChildrenArray) != 0 {
				c.errorf(obj.Shape.MapKey, "sequence-diagram-checkpoint cannot have children")
			}
			if obj.NearKey != nil {
				if c.isImplicitNear(&obj.Attributes) {
					obj.NearKey = nil
				} else {
					c.errorf(obj.NearKey, "sequence-diagram-checkpoint is positioned by its declaration on the timeline")
				}
			}
		case d2target.ShapeSequenceDiagramActorGroup:
			if !obj.Parent.IsSequenceDiagramV2() && !obj.Parent.IsSequenceDiagramActorGroup() {
				c.errorf(obj.Shape.MapKey, "actor-group must be inside a sequence-diagram or another actor-group")
			}
		case d2target.ShapeSequenceDiagramActor:
			if !obj.IsSequenceDiagramActorRepeat() {
				c.errorf(obj.Shape.MapKey, "shape actor must be a descendant of a sequence-diagram actor")
			}
		}
		if len(c.sequenceScopes) == 0 {
			continue
		}
		if obj.Sequence != nil && obj.Sequence.Branched {
			obj.SequenceDecisionTitle = c.hasExplicitLabel(&obj.Attributes)
		}
		if obj.IsSequenceDiagramBranch() && obj.Label.Value != "" && obj.Language == "" &&
			!(strings.HasPrefix(obj.Label.Value, "[") && strings.HasSuffix(obj.Label.Value, "]")) {
			obj.Label.Value = "[" + obj.Label.Value + "]"
		}
		if obj.IsSequenceDiagramSpan() && obj.SequenceTimelineOwner() != nil && !c.hasExplicitLabel(&obj.Attributes) {
			obj.Label.Value = ""
			if obj.SequenceEndpointOnly() {
				unused[obj] = true
				if obj.IsImplicitSequenceCreation() {
					unused[obj.Parent] = true
				}
			}
		}
		if (obj.IsSequenceDiagramNote() || obj.IsSequenceDiagramEvent() || obj.IsSequenceDiagramActorRepeat()) &&
			obj.OuterSequenceDiagram().IsSequenceDiagramV2() && len(obj.ChildrenArray) > 0 {
			c.errorf(obj.Shape.MapKey, "sequence diagram notes, events, and repeated actors cannot have children")
		}
	}

	if len(c.sequenceScopes) == 0 {
		return
	}
	edges := append([]*d2graph.Edge(nil), g.Edges...)
	sort.SliceStable(edges, func(i, j int) bool {
		return slices.Compare(edges[i].SequenceOrder, edges[j].SequenceOrder) < 0
	})
	byDiagram := make(map[*d2graph.Object][]*d2graph.Edge)
	numbers := make(map[*d2graph.Object]int)
	for _, e := range edges {
		delete(unused, e.Src)
		delete(unused, e.Dst)
		srcDiagram, dstDiagram := e.Src.OuterSequenceDiagram(), e.Dst.OuterSequenceDiagram()
		if !srcDiagram.IsSequenceDiagramV2() && !dstDiagram.IsSequenceDiagramV2() {
			continue
		}
		if srcDiagram != dstDiagram {
			// The enclosing graph routes these edges to the original header
			// after placing the nested diagrams. They occupy no timeline row.
			for _, endpoint := range []*d2graph.Object{e.Src, e.Dst} {
				if endpoint.OuterSequenceDiagram().IsSequenceDiagramV2() && !endpoint.IsSequenceDiagramActor() {
					c.errorf(e.GetAstEdge(), "external sequence connections must attach to a participant header; %s is not a participant", endpoint.AbsID())
					break
				}
			}
			continue
		}
		if (!e.Src.IsSequenceDiagramActor() && !e.Src.IsSequenceDiagramSpan()) ||
			(!e.Dst.IsSequenceDiagramActor() && !e.Dst.IsSequenceDiagramSpan()) {
			c.errorf(e.GetAstEdge(), "sequence diagram messages can only connect actors or spans")
			continue
		}
		if e.Src.SequenceTimelineOwner() == nil || e.Dst.SequenceTimelineOwner() == nil {
			// A connection of a constant-near object is not a message.
			continue
		}
		byDiagram[srcDiagram] = append(byDiagram[srcDiagram], e)
		if near := e.Attributes.LabelPosition; near != nil && !d2ast.LabelPositionsMapping[near.Value].IsEdgePosition() {
			if c.isImplicitScalar(near) {
				e.Attributes.LabelPosition = nil
			} else {
				c.errorf(near.MapKey, "sequence message label.near must use outside-top, center, or outside-bottom with left, center, or right")
			}
		}
		if srcDiagram.Sequence != nil && srcDiagram.Sequence.Numbered && !e.IsSequenceSeparator() {
			numbers[srcDiagram]++
			e.SequenceNumber = numbers[srcDiagram]
			e.SequenceNumberStyle = srcDiagram.Sequence.NumberStyle
		}
	}
	if len(c.err.Errors) == 0 {
		if len(unused) > 0 {
			pruneSequenceEndpoints(g, unused)
		}
		for _, diagram := range append([]*d2graph.Object{g.Root}, g.Objects...) {
			if diagram.IsSequenceDiagramV2() {
				c.validateSequenceTimeline(diagram, byDiagram[diagram], base)
			}
		}
	}
}

// The IR retains endpoints of deleted and suspended messages. Drop implicit
// activations and actors introduced only by removed creation messages.
// Objects are created parent first, so a reverse pass preserves
// the full chain of parents of each surviving message, note or explicit span.
func pruneSequenceEndpoints(g *d2graph.Graph, unused map[*d2graph.Object]bool) {
	removed := func(o *d2graph.Object) bool { return unused[o] }
	for _, o := range slices.Backward(g.Objects) {
		if unused[o] {
			delete(o.Parent.Children, strings.ToLower(o.ID))
			continue
		}
		delete(unused, o.Parent)
		if len(o.ChildrenArray) != len(o.Children) {
			o.ChildrenArray = slices.DeleteFunc(o.ChildrenArray, removed)
		}
	}
	if len(g.Root.ChildrenArray) != len(g.Root.Children) {
		g.Root.ChildrenArray = slices.DeleteFunc(g.Root.ChildrenArray, removed)
	}
	g.Objects = slices.DeleteFunc(g.Objects, removed)
}
