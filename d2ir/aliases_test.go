package d2ir_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
)

func TestGlobFilterShapeAndConstraintAliases(t *testing.T) {
	t.Parallel()

	const src = `
t_old: {shape: sql_table; id: int {constraint: primary_key}}
t_new: {shape: sql-table; id: int {constraint: primary-key}}
t_cap: {shape: SQL_TABLE; id: int {constraint: [foreign_key; unique]}}
s_old: {shape: stored_data}
s_new: {shape: stored-data}
seq_old: {shape: sequence_diagram}
seq_new: {shape: sequence-diagram}

*: {&shape: sql-table; style.fill: blue}
*: {&shape: stored_data; style.stroke: green}
*: {&shape: sequence-diagram; style.opacity: 0.5}
*: {!&shape: hierarchy; style.italic: true}
t_old.*: {&constraint: primary-key; label: pk}
t_new.*: {&constraint: primary_key; label: pk}
t_cap.*: {&constraint: foreign-key; label: fk}
`
	ast, err := d2parser.Parse("glob.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	var depCodes, layouts []string
	m, _, err := d2ir.Compile(ast, &d2ir.CompileOptions{
		ReportDeprecation: func(code string, _ d2ast.Range, message string) {
			depCodes = append(depCodes, code)
			if code == "deprecated-layout-shape" {
				layouts = append(layouts, message)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	check := func(want string, path ...string) {
		t.Helper()
		keys := make([]d2ast.String, len(path))
		for i, p := range path {
			keys[i] = d2ast.FlatUnquotedString(p)
		}
		f := m.GetField(keys...)
		var got string
		if f != nil && f.Primary() != nil {
			got = f.Primary().Value.ScalarString()
		}
		if got != want {
			t.Errorf("%s = %q, want %q", strings.Join(path, "."), got, want)
		}
	}

	for _, id := range []string{"t_old", "t_new", "t_cap"} {
		check("blue", id, "style", "fill")
	}
	for _, id := range []string{"s_old", "s_new"} {
		check("green", id, "style", "stroke")
	}
	// sequence_diagram and sequence-diagram must not match each other.
	check("", "seq_old", "style", "opacity")
	check("0.5", "seq_new", "style", "opacity")

	check("pk", "t_old", "id", "label")
	check("pk", "t_new", "id", "label")
	check("fk", "t_cap", "id", "label")

	for _, message := range []string{
		`shape "sequence-diagram" is deprecated and will be removed in D2 1.0. Use "&layout: sequence" instead.`,
		`shape "hierarchy" is deprecated and will be removed in D2 1.0. Use "&layout: hierarchical" instead.`,
	} {
		if !slices.Contains(layouts, message) {
			t.Errorf("missing deprecation %q, got %v", message, layouts)
		}
	}
	if !slices.Contains(depCodes, "deprecated-shape-name") || !slices.Contains(depCodes, "deprecated-constraint-name") {
		t.Errorf("expected deprecation callbacks for filter aliases, got %v", depCodes)
	}
}

func TestContradictoryGlobFilterAliases(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, src string
	}{
		{"layout", "a.layout: sequence\n*: {&layout.numbered: true; !&layout.numbered: PAIRED; style.fill: gold}"},
		{"shape", "a.shape: sql-table\n*: {&shape: sql_table; !&shape: sql-table; style.fill: gold}"},
		{"constraint", "t: {shape: sql-table; id: int {constraint: primary-key}}\nt.*: {&constraint: primary_key; !&constraint: primary-key; style.bold: true}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ast, err := d2parser.Parse("in.d2", strings.NewReader(tc.src), nil)
			if err != nil {
				t.Fatal(err)
			}
			var codes []string
			_, _, err = d2ir.Compile(ast, &d2ir.CompileOptions{
				ReportGlobWarning: func(code string, _ d2ast.Range, _ string) {
					codes = append(codes, code)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(codes, "contradictory-glob-filters") {
				t.Fatalf("got warnings %v, want contradictory-glob-filters", codes)
			}
		})
	}
}

func TestParentShapeCanonicalizesAlias(t *testing.T) {
	t.Parallel()

	for _, shape := range []string{"sql-table", "sql_table", "SQL_TABLE"} {
		t.Run(shape, func(t *testing.T) {
			src := "box: {shape: " + shape + "; id: int}\n*: {generated: value}\n"
			ast, err := d2parser.Parse("in.d2", strings.NewReader(src), nil)
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := d2ir.Compile(ast, nil)
			if err != nil {
				t.Fatal(err)
			}
			if f := m.GetField(d2ast.FlatUnquotedString("box"), d2ast.FlatUnquotedString("generated")); f != nil {
				t.Fatalf("glob created column inside %s", shape)
			}
		})
	}
}

func TestShapeOptionPreservedAcrossAliasSpelling(t *testing.T) {
	t.Parallel()

	const src = `
vars: { old_s: sql_table; new_s: sql-table }
direct: { shape: sql_table { primary-key: [a; b] }; shape: sql-table }
deferred: { shape: ${old_s} { primary-key: [a; b] }; shape: ${new_s} }
`
	ast, err := d2parser.Parse("in.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := d2ir.Compile(ast, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"direct", "deferred"} {
		pk := m.GetField(d2ast.FlatUnquotedString(id), d2ast.FlatUnquotedString("shape"), d2ast.FlatUnquotedString("primary-key"))
		if pk == nil || pk.Composite == nil {
			t.Errorf("%s lost shape.primary-key across sql_table -> sql-table", id)
		}
	}
}
