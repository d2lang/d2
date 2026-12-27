package d2compiler_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2target"
)

func TestDeprecatedShapeAndConstraintWarnings(t *testing.T) {
	t.Parallel()

	const library = "shape: sql_table\nid: int {constraint: primary_key}\n"
	const main = `classes: {
  storage: {shape: stored_data}
}
vars: {
  tbl: SQL_TABLE
}
a: @legacy
b: @legacy
c: {class: storage}
d: {
  shape: ${tbl}
  id: int {constraint: [primary_key; foreign_key; unique; PRIMARY_KEY]}
}
e: {
  shape: sql-table
  id: int {constraint: primary-key}
  ref: int {constraint: foreign-key}
}
f.shape: stored-data
*: {&shape: sql_table; style.opacity: 0.9}
d.*: {&constraint: foreign_key; label: ref}
`
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(main), &d2compiler.CompileOptions{
		Context: ctx,
		FS:      fstest.MapFS{"legacy.d2": {Data: []byte(library)}},
	})
	if err != nil {
		t.Fatal(err)
	}

	type wantWarning struct {
		file, code, token, replacement string
	}
	wants := []wantWarning{
		{"legacy.d2", "deprecated-shape-name", "sql_table", "sql-table"},
		{"legacy.d2", "deprecated-constraint-name", "primary_key", "primary-key"},
		{"main.d2", "deprecated-shape-name", "stored_data", "stored-data"},
		{"main.d2", "deprecated-shape-name", "SQL_TABLE", "sql-table"},
		{"main.d2", "deprecated-constraint-name", "primary_key", "primary-key"},
		{"main.d2", "deprecated-constraint-name", "foreign_key", "foreign-key"},
		{"main.d2", "deprecated-shape-name", "sql_table", "sql-table"},
		{"main.d2", "deprecated-constraint-name", "foreign_key", "foreign-key"},
	}
	if len(warnings) != len(wants) {
		t.Fatalf("got %d warnings, want %d:\n%+v", len(warnings), len(wants), warnings)
	}
	sources := map[string]string{"legacy.d2": library, "main.d2": main}
	for i, want := range wants {
		w := warnings[i]
		src := sources[w.Range.Path]
		gotToken := src[w.Range.Start.Byte:w.Range.End.Byte]
		if w.Range.Path != want.file || w.Code != want.code || gotToken != want.token ||
			!strings.Contains(w.Message, "D2 1.0") || !strings.Contains(w.Message, want.replacement) {
			t.Errorf("warning[%d] = %+v (token %q), want %+v", i, w, gotToken, want)
		}
	}

	// Compiled graph uses canonical names everywhere.
	for _, id := range []string{"a", "b", "d", "e"} {
		obj, ok := g.Root.HasChild([]string{id})
		if !ok || obj.Shape.Value != d2target.ShapeSQLTable {
			t.Errorf("object %q shape = %q, want %q", id, obj.Shape.Value, d2target.ShapeSQLTable)
		}
	}
	for _, id := range []string{"c", "f"} {
		obj, ok := g.Root.HasChild([]string{id})
		if !ok || obj.Shape.Value != d2target.ShapeStoredData {
			t.Errorf("object %q shape = %q, want %q", id, obj.Shape.Value, d2target.ShapeStoredData)
		}
	}
	dObj, _ := g.Root.HasChild([]string{"d"})
	wantConstraints := []string{"primary-key", "foreign-key", "unique", "PRIMARY_KEY"}
	if got := dObj.SQLTable.Columns[0].Constraint; !slices.Equal(got, wantConstraints) {
		t.Errorf("d.id constraints = %v, want %v", got, wantConstraints)
	}
}

func TestDeprecatedAliasEquivalence(t *testing.T) {
	t.Parallel()

	const deprecated = `
users: {
  shape: sql_table
  id: int {constraint: primary_key}
  org_id: int {constraint: [foreign_key; unique]}
}
projects: {
  shape: sql_table {primary-key: [tenant_id; project_id]}
  tenant_id: uuid
  project_id: uuid
}
bucket: {shape: stored_data}
users.org_id -> bucket
*: {&shape: sql_table; style.fill: "#eee"}
*: {&shape: stored_data; style.stroke: "#333"}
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

	gDep, _, err := d2compiler.Compile("dep.d2", strings.NewReader(deprecated), nil)
	if err != nil {
		t.Fatalf("compile deprecated: %v", err)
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

	if len(gDep.Objects) != len(gCanon.Objects) {
		t.Fatalf("object counts differ: %d vs %d", len(gDep.Objects), len(gCanon.Objects))
	}
	for i := range gDep.Objects {
		a, b := gDep.Objects[i], gCanon.Objects[i]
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

func TestDeprecatedWarningsWithErrors(t *testing.T) {
	t.Parallel()

	t.Run("alongside unrelated error", func(t *testing.T) {
		const src = "t: {shape: sql_table; id: int {constraint: primary_key}}\nbad.style.opacity: 7"
		var warnings []d2ast.Error
		ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
		_, _, err := d2compiler.Compile("err.d2", strings.NewReader(src), &d2compiler.CompileOptions{Context: ctx})
		if err == nil {
			t.Fatal("expected opacity error")
		}
		codes := make([]string, len(warnings))
		for i, w := range warnings {
			codes[i] = w.Code
		}
		if !slices.Equal(codes, []string{"deprecated-shape-name", "deprecated-constraint-name"}) {
			t.Fatalf("warnings = %v, want [deprecated-shape-name deprecated-constraint-name]", codes)
		}
	})

	t.Run("suppressed when constraint itself is an error", func(t *testing.T) {
		const src = "a: {constraint: primary_key}"
		var warnings []d2ast.Error
		ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
		_, _, err := d2compiler.Compile("err.d2", strings.NewReader(src), &d2compiler.CompileOptions{Context: ctx})
		if err == nil {
			t.Fatal("expected invalid constraint error")
		}
		if len(warnings) != 0 {
			t.Fatalf("expected overlapping warning to be suppressed, got %+v", warnings)
		}
	})

	t.Run("composite primary-key rejects primary_key column", func(t *testing.T) {
		const src = `t: {shape: sql_table {primary-key: [a; b]}; a: int {constraint: primary_key}; b: int}`
		_, _, err := d2compiler.Compile("err.d2", strings.NewReader(src), nil)
		if err == nil || !strings.Contains(err.Error(), "cannot be used with a primary-key constraint") {
			t.Fatalf("err = %v, want composite primary-key conflict", err)
		}
	})
}

func TestAliasReassignmentPreservesShapeOptions(t *testing.T) {
	t.Parallel()

	const src = `
vars: {
  old_tbl: sql_table
  new_tbl: sql-table
}
classes: {
  tbl: {shape: sql_table {primary-key: [a; b]}}
}
direct: {
  shape: sql_table {primary-key: [a; b]}
  shape: sql-table
  a: uuid
  b: uuid
}
via_var: {
  shape: ${old_tbl} {primary-key: [a; b]}
  shape: ${new_tbl}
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
			t.Errorf("%s primary key not preserved across sql_table -> sql-table: %+v", id, obj)
		}
	}
}

func TestUnusedClassAndFilterSyntax(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ src, code, hint string }{
		{"classes.old.shape: sql_table", "deprecated-shape-name", "sql-table"},
		{"classes.old.shape: sequence_diagram", "deprecated-sequence-diagram", "layout: sequence"},
		{"classes.old.constraint: [primary_key; unique]", "deprecated-constraint-name", "primary-key"},
		{"classes.old.grid-columns: 2", "deprecated-grid-key", "layout: grid"},
		{"*: {&shape: stored_data; style.fill: blue}", "deprecated-shape-name", "stored-data"},
		{"*: {&shape: sequence_diagram; style.fill: blue}", "deprecated-sequence-diagram", "&layout: sequence"},
		{"noMatch*: {!&shape: hierarchy; style.fill: blue}", "deprecated-layout-shape", "&layout: hierarchical"},
		{"noMatch*: {!&constraint: foreign_key; style.fill: blue}", "deprecated-constraint-name", "foreign-key"},
		{"vars.old: sql_table; a; *: {&shape: ${old}; style.fill: blue}", "deprecated-shape-name", "sql-table"},
	} {
		var got []d2ast.Error
		ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { got = append(got, w) })
		_, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.src), &d2compiler.CompileOptions{Context: ctx})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Code != tc.code || !strings.Contains(got[0].Message, tc.hint) {
			t.Errorf("got %v for %q, want one %s with %q", got, tc.src, tc.code, tc.hint)
		}
	}
}
