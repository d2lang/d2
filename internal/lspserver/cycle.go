package lspserver

import (
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

// A cycle center is a single ID, even when the name contains dots.
// Keep references in the same group as the direct child declaration.
func (s *Server) cycleCenterOccurrence(doc document, m *d2ir.Map, lines map[string][]string) (occurrence, bool) {
	key, inherited := idOptionField(m, "layout", d2target.LayoutCycle, "center")
	if key == nil {
		key, inherited = idOptionField(m, "shape", d2target.ShapeCycle, "center")
	}
	if key == nil || key.Primary() == nil {
		return occurrence{}, false
	}
	id := key.Primary().Value
	for _, child := range m.Fields {
		if d2ast.Keyword(child.Name) != "" || !strings.EqualFold(child.Name.ScalarString(), id.ScalarString()) {
			continue
		}
		rng, computed := id.GetRange(), true
		if ref, ok := key.LastPrimaryRef().(*d2ir.FieldReference); ok && ref.Context().Key != nil && !inherited &&
			!ref.DueToGlob() && !ref.DueToLazyGlob() && !d2ir.IsVar(ref.Context().ScopeMap) {
			literal := ref.Context().Key.Value.ScalarBox().Unbox()
			if literal != nil && idOptionLiteral(literal) && literal.ScalarString() == id.ScalarString() && literal.GetRange() == rng {
				computed = false
				if name, ok := literal.(d2ast.String); ok {
					rng = s.fieldRange(doc, name, lines)
				}
			}
		}
		return occurrence{rng: rng, field: child, kind: kindObject, name: child.Name, idOption: &idOptionReference{center: true, computed: computed}}, true
	}
	return occurrence{}, false
}
