package d2compiler_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2parser"
)

// Exercise Compile without opting into source warnings. A retired form
// must fail even if there is no diagnostic handler installed.
func sourceErrors(t *testing.T, src string, files fstest.MapFS) []d2ast.Error {
	t.Helper()
	_, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: files})
	var pe *d2parser.ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("want source errors for %q, got %v", src, err)
	}
	return pe.Errors
}

func TestRemovedShapeAndConstraintNames(t *testing.T) {
	t.Parallel()

	const library = "shape: sql_table\nid: int {constraint: primary_key}\n"
	const main = `classes.storage.shape: stored_data
vars.tbl: SQL_TABLE
a: @legacy
b: @legacy
c.class: storage
d: {
  shape: ${tbl}
  id: int {constraint: [primary_key; foreign_key; unique; PRIMARY_KEY]}
}
`
	sources := map[string]string{"legacy.d2": library, "main.d2": main}
	got := sourceErrors(t, main, fstest.MapFS{"legacy.d2": {Data: []byte(library)}})
	want := map[string]string{
		"legacy.d2/sql_table":   "sql-table",
		"legacy.d2/primary_key": "primary-key",
		"main.d2/stored_data":   "stored-data",
		"main.d2/SQL_TABLE":     "sql-table",
		"main.d2/primary_key":   "primary-key",
		"main.d2/foreign_key":   "foreign-key",
	}
	for _, e := range got {
		r := e.Range
		token := sources[r.Path][r.Start.Byte:r.End.Byte]
		key := r.Path + "/" + token
		replacement, ok := want[key]
		code := "removed-shape-name"
		if strings.HasSuffix(token, "_key") {
			code = "removed-constraint-name"
		}
		if !ok || e.Code != code || !strings.Contains(e.Message, replacement) {
			t.Errorf("unexpected diagnostic at %q: %+v", key, e)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing diagnostics: %v", want)
	}
}

func TestUnusedClassAndFilterSyntax(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ src, code, hint string }{
		{"classes.old.shape: sql_table", "removed-shape-name", "sql-table"},
		{"classes.old.shape: sequence_diagram", "removed-sequence-diagram", "layout: sequence"},
		{"classes.old.constraint: [primary_key; unique]", "removed-constraint-name", "primary-key"},
		{"classes.old.grid-columns: 2", "removed-grid-key", "layout: grid"},
		{"*: {&shape: stored_data; style.fill: blue}", "removed-shape-name", "stored-data"},
		{"*: {&shape: sequence_diagram; style.fill: blue}", "removed-sequence-diagram", "&layout: sequence"},
		{"noMatch*: {!&shape: hierarchy; style.fill: blue}", "removed-layout-shape", "&layout: hierarchical"},
		{"noMatch*: {!&constraint: foreign_key; style.fill: blue}", "removed-constraint-name", "foreign-key"},
		{"vars.old: sql_table; a; *: {&shape: ${old}; style.fill: blue}", "removed-shape-name", "sql-table"},
	} {
		got := sourceErrors(t, tc.src, nil)
		if len(got) != 1 || got[0].Code != tc.code || !strings.Contains(got[0].Message, tc.hint) {
			t.Errorf("got %v for %q, want one %s with %q", got, tc.src, tc.code, tc.hint)
		}
	}
}

func TestLegacyWordsAsUserData(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `
stored_data.shape: stored-data
"grid-rows" -> "grid-map": sequence_diagram
vars.d2-config.data: {theme-id: private; grid-columns: 2}
users: {shape: sql-table; id: int {constraint: [primary-key; PRIMARY_KEY; custom_name]}}
`, nil)
	if got := g.Edges[0].Label.Value; got != "sequence_diagram" {
		t.Errorf("unexpected label: %s", got)
	}
	table := findObject(t, g, "users")
	if got := table.SQLTable.Columns[0].Constraint; !slices.Equal(got, []string{"primary-key", "PRIMARY_KEY", "custom_name"}) {
		t.Errorf("unexpected constraints: %v", got)
	}
}

func TestShapeCasingEquivalence(t *testing.T) {
	t.Parallel()

	const mixedCase = `
users: {
  shape: SQL-TABLE
  id: int {constraint: primary-key}
  org_id: int {constraint: [foreign-key; unique]}
}
projects: {
  shape: SQL-TABLE {primary-key: [tenant_id; project_id]}
  tenant_id: uuid
  project_id: uuid
}
bucket: {shape: STORED-DATA}
users.org_id -> bucket
*: {&shape: SQL-TABLE; style.fill: "#eee"}
*: {&shape: STORED-DATA; style.stroke: "#333"}
`
	const canonical = `
users: {
  shape: sql-table
  id: int {constraint: primary-key}
  org_id: int {constraint: [foreign-key; unique]}
}
projects: {
  shape: sql-table {primary-key: [tenant_id; project_id]}
  tenant_id: uuid
  project_id: uuid
}
bucket: {shape: stored-data}
users.org_id -> bucket
*: {&shape: sql-table; style.fill: "#eee"}
*: {&shape: stored-data; style.stroke: "#333"}
`

	gMixed, _, err := d2compiler.Compile("mixed.d2", strings.NewReader(mixedCase), nil)
	if err != nil {
		t.Fatalf("compile mixedCase: %v", err)
	}
	var canonicalWarnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { canonicalWarnings = append(canonicalWarnings, w) })
	gCanon, _, err := d2compiler.Compile("canon.d2", strings.NewReader(canonical), &d2compiler.CompileOptions{
		Context:             ctx,
		CheckSourceWarnings: true,
	})
	if err != nil {
		t.Fatalf("compile canonical: %v", err)
	}
	if len(canonicalWarnings) != 0 {
		t.Fatalf("canonical source emitted unexpected warnings: %+v", canonicalWarnings)
	}

	if len(gMixed.Objects) != len(gCanon.Objects) {
		t.Fatalf("object counts differ: %d vs %d", len(gMixed.Objects), len(gCanon.Objects))
	}
	for i := range gMixed.Objects {
		a, b := gMixed.Objects[i], gCanon.Objects[i]
		if a.AbsID() != b.AbsID() || a.Shape.Value != b.Shape.Value {
			t.Errorf("object[%d] = (%s, %s), want (%s, %s)", i, a.AbsID(), a.Shape.Value, b.AbsID(), b.Shape.Value)
		}
		if (a.Style.Fill == nil) != (b.Style.Fill == nil) || (a.Style.Fill != nil && a.Style.Fill.Value != b.Style.Fill.Value) {
			t.Errorf("object %s fill differs", a.AbsID())
		}
		if (a.Style.Stroke == nil) != (b.Style.Stroke == nil) || (a.Style.Stroke != nil && a.Style.Stroke.Value != b.Style.Stroke.Value) {
			t.Errorf("object %s stroke differs", a.AbsID())
		}
		if (a.SQLTable == nil) != (b.SQLTable == nil) {
			t.Errorf("object %s SQLTable presence differs", a.AbsID())
			continue
		}
		if a.SQLTable != nil {
			if !slices.Equal(a.SQLTable.PrimaryKey, b.SQLTable.PrimaryKey) {
				t.Errorf("object %s primary key = %v, want %v", a.AbsID(), a.SQLTable.PrimaryKey, b.SQLTable.PrimaryKey)
			}
			for j := range a.SQLTable.Columns {
				if !slices.Equal(a.SQLTable.Columns[j].Constraint, b.SQLTable.Columns[j].Constraint) {
					t.Errorf("object %s column[%d] constraints = %v, want %v", a.AbsID(), j, a.SQLTable.Columns[j].Constraint, b.SQLTable.Columns[j].Constraint)
				}
			}
		}
	}
}

func TestRemovedNamesWithErrors(t *testing.T) {
	t.Parallel()
	const src = "t: {shape: sql_table; id: int {constraint: primary_key}}\nbad.style.opacity: 7"
	report, err := d2compiler.Validate("err.d2", strings.NewReader(src), nil)
	if err != nil || report.Valid || report.ErrorCount != 3 || report.WarningCount != 0 {
		t.Fatalf("expected three errors, got %+v, %v", report, err)
	}
	if report.Diagnostics[0].Code != "removed-shape-name" || report.Diagnostics[1].Code != "removed-constraint-name" {
		t.Fatalf("missing removal codes: %+v", report.Diagnostics)
	}
	compileImplicitErr(t, `t: {shape: sql-table {primary-key: [a; b]}; a: int {constraint: primary-key}; b: int}`,
		"cannot be used with a primary-key constraint")
}

func TestMixedCaseReassignmentPreservesShapeOptions(t *testing.T) {
	t.Parallel()

	const src = `
vars: {
  upper_tbl: SQL-TABLE
  lower_tbl: sql-table
}
classes: {
  tbl: {shape: SQL-TABLE {primary-key: [a; b]}}
}
direct: {
  shape: SQL-TABLE {primary-key: [a; b]}
  shape: sql-table
  a: uuid
  b: uuid
}
via_var: {
  shape: ${upper_tbl} {primary-key: [a; b]}
  shape: ${lower_tbl}
  a: uuid
  b: uuid
}
via_class: {
  class: tbl
  shape: sql-table
  a: uuid
  b: uuid
}
`
	g, _, err := d2compiler.Compile("alias_preserve.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	for _, id := range []string{"direct", "via_var", "via_class"} {
		obj, ok := g.Root.HasChild([]string{id})
		if !ok || obj.SQLTable == nil || !slices.Equal(obj.SQLTable.PrimaryKey, []int{0, 1}) {
			t.Errorf("%s primary key not preserved across SQL-TABLE -> sql-table: %+v", id, obj)
		}
	}
}
