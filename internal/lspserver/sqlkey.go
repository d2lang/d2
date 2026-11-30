package lspserver

import (
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2target"
)

type sqlKeyReference struct {
	computed bool
}

func (s *Server) sqlKeyOccurrences(doc document, table *d2ir.Map, lines map[string][]string) []occurrence {
	key, inherited := sqlPrimaryKey(table)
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
				if scalar, ok := box.Unbox().(d2ast.Scalar); ok && sqlKeyLiteral(scalar) {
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
			sqlKey: &sqlKeyReference{computed: computed},
		})
	}
	return out
}

func sqlKeyLiteral(scalar d2ast.Scalar) bool {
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

func sqlPrimaryKey(table *d2ir.Map) (_ *d2ir.Field, inherited bool) {
	shapeKey := d2ast.FlatUnquotedString("shape")
	optionKey := d2ast.FlatUnquotedString("primary-key")
	shape := table.GetField(shapeKey)
	if shape != nil && shape.Primary() != nil {
		if d2target.CanonicalShape(shape.Primary().Value.ScalarString()) != d2target.ShapeSQLTable {
			return nil, false
		}
		if options := shape.Map(); options != nil {
			if key := options.GetField(optionKey); key != nil {
				return key, false
			}
		}
	}
	class := table.GetField(d2ast.FlatUnquotedString("class"))
	if class == nil {
		return nil, false
	}
	board := d2ir.ParentBoard(table)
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
	var shapeType string
	var key *d2ir.Field
	classesKey := d2ast.FlatUnquotedString("classes")
	for _, name := range names {
		classShape := board.Map().GetField(classesKey, d2ast.FlatUnquotedString(name), shapeKey)
		if classShape == nil {
			continue
		}
		if scalar := classShape.Primary(); scalar != nil {
			shapeType = scalar.Value.ScalarString()
		}
		if options := classShape.Map(); options != nil {
			if field := options.GetField(optionKey); field != nil {
				key = field
			}
		}
	}
	if shape != nil && shape.Primary() != nil {
		shapeType = shape.Primary().Value.ScalarString()
	}
	if d2target.CanonicalShape(shapeType) != d2target.ShapeSQLTable {
		return nil, false
	}
	if shape != nil && shape.Map() != nil {
		if field := shape.Map().GetField(optionKey); field != nil {
			return field, false
		}
	}
	return key, true
}

func (snap *snapshot) sharedSQLKey(sym *symbol) bool {
	sites := make(map[d2ast.Range]bool)
	for _, use := range sym.occurrences {
		if use.sqlKey != nil {
			sites[use.rng] = true
		}
	}
	if len(sites) == 0 {
		return false
	}
	for _, other := range snap.index {
		if other.sqlKey != nil && other.group != sym.hit.group && sites[other.rng] {
			return true
		}
	}
	return false
}

func sqlKeyRename(name string) string {
	// A name valid as a map key can be parsed as a typed array value. Keep
	// its exact spelling in that case, including values like `01`.
	if name[0] >= '0' && name[0] <= '9' || name[0] == '+' || name[0] == '-' || name[0] == '.' || name == "_" ||
		strings.EqualFold(name, "true") || strings.EqualFold(name, "false") {
		return d2format.Format(d2ast.FlatDoubleQuotedString(name))
	}
	return d2format.Format(d2ast.RawString(name, false))
}
