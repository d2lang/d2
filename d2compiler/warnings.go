package d2compiler

import (
	"cmp"
	"slices"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/internal/xsort"
)

type warningLocation struct {
	code string
	r    d2ast.Range
}

// A board namespace is special at a board root. Inside an ordinary shape a
// child named steps, scenarios or layers is another shape. Keep the lexical
// parent so a leading underscore can return to the containing scope.
type warningKeyScope struct {
	parent       *warningKeyScope
	board, group *d2ir.Map
	boardRoot    bool
}

// Index the original syntax, before graph construction expands classes and
// builds synthetic board ASTs. Only keys written on this board are eligible.
func (c *compiler) indexWarningKeys(ast *d2ast.Map, ir *d2ir.Map) {
	type groupKey struct {
		board *d2ir.Map
		name  string
	}
	groups := make(map[groupKey]*d2ir.Map)
	boards := make(map[*d2ir.Map]map[d2ast.String]*d2ir.Map)

	child := func(parent *warningKeyScope, name d2ast.String) *warningKeyScope {
		if name.IsUnquoted() && name.ScalarString() == "_" {
			return parent.parent
		}
		s := &warningKeyScope{parent: parent, board: parent.board}
		if group := parent.group; group != nil {
			// IR references retain the exact source path component, even in
			// dotted board declarations. Index them once per group instead of
			// looking up every board with a linear scan of its siblings.
			names := boards[group]
			if names == nil {
				names = make(map[d2ast.String]*d2ir.Map)
				boards[group] = names
				for _, field := range group.Fields {
					for _, ref := range field.References {
						if c.stopped() {
							return nil
						}
						if !ref.DueToGlob() {
							names[ref.String] = field.Map()
						}
					}
				}
			}
			s.board, s.boardRoot = names[name], true
			if s.board == nil {
				return nil
			}
			return s
		}
		keyword := d2ast.Keyword(name)
		if keyword == "classes" || keyword == "vars" {
			return nil
		}
		if _, boardGroup := d2ast.BoardKeywords[keyword]; parent.boardRoot && boardGroup {
			key := groupKey{parent.board, keyword}
			group, found := groups[key]
			if !found {
				// At most three group lookups per board.
				group = parent.board.GetField(name).Map()
				groups[key] = group
			}
			s.group = group
			if s.group == nil {
				return nil
			}
		}
		return s
	}

	var walk func(*d2ast.Map, *warningKeyScope)
	walk = func(m *d2ast.Map, scope *warningKeyScope) {
		if m == nil {
			return
		}
		for _, n := range m.Nodes {
			if c.stopped() {
				return
			}
			k := n.MapKey
			if k == nil || k.Ampersand || k.NotAmpersand {
				continue
			}
			target := scope
			path := k.Key
			if k.HasKeyArray() {
				// Its shapes share a board, and cannot be board groups.
				target, path = &warningKeyScope{parent: scope, board: scope.board}, k.EdgeKey
			}
			if path != nil {
				for _, part := range path.Path {
					target = child(target, part.Unbox())
					if target == nil {
						break
					}
				}
			}
			if target != nil {
				c.authored[k] = target.board
				if !k.HasGlob() {
					walk(k.Value.Map, target)
				}
			}
		}
	}
	walk(ast, &warningKeyScope{board: ir, boardRoot: true})
}

func (c *compiler) authoredKey(k *d2ast.Key) bool {
	return k != nil && c.boardRoot != nil && c.authored[k] == c.boardRoot && len(c.classNames) == 0
}

func (c *compiler) directKey(k *d2ast.Key) bool {
	return c.authoredKey(k) && !k.HasGlob()
}

func (c *compiler) warnAt(code string, r d2ast.Range, message string) {
	if c.warn == nil {
		return
	}
	if c.findings == nil {
		c.findings = make(map[warningLocation]string)
	}
	c.findings[warningLocation{code, r}] = message
}

// With graph errors, only report facts established by the successfully
// compiled IR and the authored literals. Graph-dependent checks may have
// visited only part of a board.
func (c *compiler) emitWarnings(graphErrors []d2ast.Error) {
	if len(c.findings) == 0 {
		return
	}
	out := make([]d2ast.Error, 0, len(c.findings))
	for loc, msg := range c.findings {
		if len(graphErrors) > 0 {
			switch loc.code {
			case "contradictory-glob-filters", "overwritten-style", "deprecated-sequence-diagram",
				"deprecated-layout-shape", "deprecated-shape-name", "deprecated-constraint-name", "deprecated-config-key", "deprecated-grid-key", "deprecated-layout-engine":
			default:
				continue
			}
		}
		out = append(out, d2ast.Error{Code: loc.code, Range: loc.r, Message: msg})
	}
	byLocation := func(a, b d2ast.Error) int {
		return cmp.Or(cmp.Compare(a.Range.Path, b.Range.Path),
			cmp.Compare(a.Range.Start.Byte, b.Range.Start.Byte),
			cmp.Compare(a.Range.End.Byte, b.Range.End.Byte), cmp.Compare(a.Code, b.Code))
	}
	xsort.SharedFunc(out, byLocation)
	// The original error order is part of the compiler API. Walk a sorted
	// copy alongside the sorted warnings to check for overlapping sources.
	if len(out) > 0 && len(graphErrors) > 0 {
		graphErrors = slices.Clone(graphErrors)
		xsort.SharedFunc(graphErrors, byLocation)
	}
	if c.ctx.Err() != nil {
		return
	}
	for _, w := range out {
		if len(graphErrors) > 0 {
			r := w.Range
			if replacement, ok := c.replacements[r]; ok {
				r.End = replacement.End
			}
			for len(graphErrors) > 0 {
				e := graphErrors[0].Range
				if e.Path > r.Path || (e.Path == r.Path && e.End.Byte > r.Start.Byte) {
					break
				}
				graphErrors = graphErrors[1:]
			}
			if len(graphErrors) > 0 && graphErrors[0].Range.Path == r.Path && graphErrors[0].Range.Start.Byte < r.End.Byte {
				continue
			}
		}
		c.warn(w)
	}
}
