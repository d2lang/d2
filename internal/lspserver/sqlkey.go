package lspserver

import (
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

type idOptionReference struct {
	center   bool
	computed bool
}

func (s *Server) sqlKeyOccurrences(doc document, table *d2ir.Map, lines map[string][]string) []occurrence {
	key, inherited := idOptionField(table, "shape", d2target.ShapeSQLTable, "primary-key")
	if key == nil {
		return nil
	}
	array, ok := key.Composite.(*d2ir.Array)
	if !ok {
		return nil
	}

	// Only an authored member of the option's own array can be edited. A
	// substitution may keep a source range from another array or synthesize
	// a scalar whose spelling is no longer present in the document.
	var source d2ast.Range
	literals := make(map[d2ast.Range]d2ast.Scalar)
	if ref, ok := key.LastPrimaryRef().(*d2ir.FieldReference); ok {
		source = ref.AST().GetRange()
		if authored := ref.Context().Key.Value.Array; authored != nil && !inherited &&
			!ref.DueToGlob() && !ref.DueToLazyGlob() && !d2ir.IsVar(ref.Context().ScopeMap) {
			for _, box := range authored.Nodes {
				if scalar, ok := box.Unbox().(d2ast.Scalar); ok && idOptionLiteral(scalar) {
					literals[scalar.GetRange()] = scalar
				}
			}
		}
	}
	columns := make(map[string]*d2ir.Field, len(table.Fields))
	for _, column := range table.Fields {
		if d2ast.Keyword(column.Name) == "" {
			columns[strings.ToLower(column.Name.ScalarString())] = column
		}
	}
	var out []occurrence
	for _, value := range array.Values {
		scalar, ok := value.(*d2ir.Scalar)
		if !ok || scalar.Value == nil {
			continue
		}
		column := columns[strings.ToLower(scalar.Value.ScalarString())]
		if column == nil {
			continue
		}
		rng := source
		literal := literals[scalar.Value.GetRange()]
		computed := literal == nil || literal.ScalarString() != scalar.Value.ScalarString()
		if !computed {
			rng = literal.GetRange()
			if name, ok := literal.(d2ast.String); ok {
				rng = s.fieldRange(doc, name, lines)
			}
		} else if !rng.Start.Before(rng.End) {
			rng = scalar.Value.GetRange()
		}
		out = append(out, occurrence{
			rng: rng, field: column, kind: kindObject, name: column.Name,
			idOption: &idOptionReference{computed: computed},
		})
	}
	return out
}

func idOptionLiteral(scalar d2ast.Scalar) bool {
	var parts []d2ast.InterpolationBox
	switch value := scalar.(type) {
	case *d2ast.UnquotedString:
		parts = value.Value
	case *d2ast.DoubleQuotedString:
		parts = value.Value
	default:
		return true
	}
	return len(parts) == 1 && parts[0].StringRaw != nil
}

// Object IDs can occur in both shape and layout options. Distinguish
// literal local values from settings inherited from a shared class.
func idOptionField(m *d2ir.Map, attribute, kind, option string) (_ *d2ir.Field, inherited bool) {
	matches := func(v string) bool {
		if attribute == "shape" {
			return d2target.CanonicalShape(v) == kind
		}
		return strings.EqualFold(v, kind)
	}
	attrKey := d2ast.FlatUnquotedString(attribute)
	optionKey := d2ast.FlatUnquotedString(option)
	attr := m.GetField(attrKey)
	if attr != nil && attr.Primary() != nil {
		if !matches(attr.Primary().Value.ScalarString()) {
			return nil, false
		}
		if options := attr.Map(); options != nil {
			if key := options.GetField(optionKey); key != nil {
				return key, false
			}
		}
	}
	class := m.GetField(d2ast.FlatUnquotedString("class"))
	if class == nil {
		return nil, false
	}
	var board d2ir.Node = m
	if d2ir.NodeBoardKind(m) == "" {
		board = d2ir.ParentBoard(m)
	}
	if board == nil {
		return nil, false
	}
	var names []string
	if class.Primary() != nil {
		names = append(names, class.Primary().String())
	} else if classes, ok := class.Composite.(*d2ir.Array); ok {
		for _, value := range classes.Values {
			if scalar, ok := value.(*d2ir.Scalar); ok {
				names = append(names, scalar.Value.ScalarString())
			}
		}
	}
	var value string
	var key *d2ir.Field
	classesKey := d2ast.FlatUnquotedString("classes")
	for _, name := range names {
		classAttr := board.Map().GetField(classesKey, d2ast.FlatUnquotedString(name), attrKey)
		if classAttr == nil {
			continue
		}
		if scalar := classAttr.Primary(); scalar != nil {
			next := scalar.Value.ScalarString()
			if value != "" && !strings.EqualFold(value, next) {
				key = nil
			}
			value = next
		}
		if options := classAttr.Map(); options != nil {
			if options.HasClearedField(option) {
				key = nil
			}
			if field := options.GetField(optionKey); field != nil {
				key = field
			}
		}
	}
	if attr != nil && attr.Primary() != nil {
		value = attr.Primary().Value.ScalarString()
	}
	if !matches(value) {
		return nil, false
	}
	if attr != nil && attr.Map() != nil {
		if attr.Map().HasClearedField(option) {
			return nil, false
		}
		if field := attr.Map().GetField(optionKey); field != nil {
			return field, false
		}
	}
	return key, true
}

func (snap *snapshot) sharedIDOption(sym *symbol) bool {
	sites := make(map[d2ast.Range]bool)
	for _, use := range sym.occurrences {
		if use.idOption != nil {
			sites[use.rng] = true
		}
	}
	if len(sites) == 0 {
		return false
	}
	for _, other := range snap.index {
		if other.idOption != nil && other.group != sym.hit.group && sites[other.rng] {
			return true
		}
	}
	return false
}

func idOptionRename(name string) string {
	// A name valid as a map key can be parsed as a typed option value. Keep
	// its exact spelling in that case, including values like `01`.
	if name[0] >= '0' && name[0] <= '9' || name[0] == '+' || name[0] == '-' || name[0] == '.' || name == "_" ||
		strings.EqualFold(name, "true") || strings.EqualFold(name, "false") {
		return d2format.Format(d2ast.FlatDoubleQuotedString(name))
	}
	return d2format.Format(d2ast.RawString(name, false))
}
