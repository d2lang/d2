package d2compiler_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
)

func TestCompositePrimaryKey(t *testing.T) {
	t.Parallel()
	const input = `projects: {
  shape: sql-table {primary-key: [tenant_id; project_id]}
  tenant_id: uuid
  title: text
  project_id: uuid
}
ref -> projects.project_id
scenarios: {
  reverse: {projects.shape.primary-key: [project_id; tenant_id]}
  clear: {projects.shape.primary-key: []}
}`
	g, _, err := d2compiler.Compile("composite.d2", strings.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Objects[0].SQLTable.PrimaryKey; !slices.Equal(got, []int{0, 2}) {
		t.Fatalf("primary key = %v, want column indices [0 2]", got)
	}
	if got := g.Scenarios[0].Objects[0].SQLTable.PrimaryKey; !slices.Equal(got, []int{2, 0}) {
		t.Fatalf("scenario primary key = %v, want column indices [2 0]", got)
	}
	if got := g.Scenarios[1].Objects[0].SQLTable.PrimaryKey; len(got) != 0 {
		t.Fatalf("cleared scenario primary key = %v, want none", got)
	}
	index := g.Edges[0].DstTableColumnIndex
	if index == nil || *index != 2 {
		t.Fatalf("edge targets column index %v, want 2", index)
	}
}

func TestCompositePrimaryKeyClearClassDefault(t *testing.T) {
	t.Parallel()
	const input = `classes: {records: {shape: sql-table {primary-key: [a; b]}}}
record: {
  class: records
  shape.primary-key: []
  project_id: uuid {constraint: primary-key}
}`
	g, _, err := d2compiler.Compile("composite.d2", strings.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}
	table := g.Objects[0].SQLTable
	if len(table.PrimaryKey) != 0 || table.Columns[0].ConstraintAbbr() != "PK" {
		t.Fatalf("cleared table = %+v, want a legacy PK constraint only", table)
	}
}

func TestCompositePrimaryKeyClassAndGlob(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, input string
	}{
		{"class override", `classes: {records: {shape: sql-table {primary-key: [a; b]}}}
record: {
  class: records
  shape.primary-key: ["project id"; TENANT_ID]
  "Project ID": uuid
  tenant_id: uuid
}`},
		{"filtered glob", `record: {
  shape: sql-table
  "Project ID": uuid
  tenant_id: uuid
}
*: {
  &shape: sql-table
  shape.primary-key: ["project id"; TENANT_ID]
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("composite.d2", strings.NewReader(tc.input), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := g.Objects[0].SQLTable.PrimaryKey; !slices.Equal(got, []int{0, 1}) {
				t.Fatalf("primary key = %v, want column indices [0 1]", got)
			}
		})
	}
}

func TestCompositePrimaryKeyErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, option, column, want string
	}{
		{"scalar", "primary-key: tenant_id", "uuid", "array of at least two column names"},
		{"one column", "primary-key: [tenant_id]", "uuid", "array of at least two column names"},
		{"missing", "primary-key: [missing; project_id]", "uuid", `column "missing" in shape.primary-key does not exist`},
		{"duplicate", "primary-key: [tenant_id; TENANT_ID]", "uuid", "appears more than once in shape.primary-key"},
		{"null member", "primary-key: [null; project_id]", "uuid", "entries must be column names"},
		{"unknown option", "primary: [tenant_id; project_id]", "uuid", `unknown sql-table shape option "primary"`},
		{"legacy primary key", "primary-key: [tenant_id; project_id]", "uuid {constraint: [primary-key; unique]}", "cannot be used with a primary-key constraint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			input := "projects: {shape: sql-table {" + tc.option + "}; tenant_id: " + tc.column + "; project_id: uuid}"
			_, _, err := d2compiler.Compile("composite.d2", strings.NewReader(input), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Compile error = %v, want %q", err, tc.want)
			}
		})
	}
}
