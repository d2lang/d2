package d2target_test

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestShapeAliases(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		input      string
		canonical  string
		deprecated bool
		valid      bool
	}{
		{"sql-table", d2target.ShapeSQLTable, false, true},
		{"SQL-TABLE", d2target.ShapeSQLTable, false, true},
		{"sql_table", d2target.ShapeSQLTable, true, true},
		{"SQL_TABLE", d2target.ShapeSQLTable, true, true},
		{"stored-data", d2target.ShapeStoredData, false, true},
		{"Stored-Data", d2target.ShapeStoredData, false, true},
		{"stored_data", d2target.ShapeStoredData, true, true},
		{"Stored_Data", d2target.ShapeStoredData, true, true},
		// Legacy sequence_diagram selects different rules and must never alias sequence-diagram.
		{"sequence_diagram", d2target.ShapeSequenceDiagram, false, true},
		{"sequence-diagram", d2target.ShapeSequenceDiagramV2, false, true},
		{"c4-person", d2target.ShapeC4Person, false, true},
		{"c4_person", "c4_person", false, false},
		{"unknown", "unknown", false, false},
	} {
		if got := d2target.CanonicalShape(tc.input); got != tc.canonical {
			t.Errorf("CanonicalShape(%q) = %q, want %q", tc.input, got, tc.canonical)
		}
		gotCanon, gotDep := d2target.DeprecatedShapeName(tc.input)
		if gotDep != tc.deprecated || (gotDep && gotCanon != tc.canonical) {
			t.Errorf("DeprecatedShapeName(%q) = (%q, %v), want (%q, %v)", tc.input, gotCanon, gotDep, tc.canonical, tc.deprecated)
		}
		if got := d2target.IsShape(tc.input); got != tc.valid {
			t.Errorf("IsShape(%q) = %v, want %v", tc.input, got, tc.valid)
		}
	}

	if d2target.CanonicalShape(d2target.ShapeSequenceDiagram) == d2target.CanonicalShape(d2target.ShapeSequenceDiagramV2) {
		t.Fatal("sequence_diagram must stay distinct from sequence-diagram")
	}
}

func TestSQLConstraintAliases(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		input      string
		canonical  string
		deprecated bool
		abbr       string
	}{
		{"primary-key", d2target.SQLConstraintPrimaryKey, false, "PK"},
		{"primary_key", d2target.SQLConstraintPrimaryKey, true, "PK"},
		{"foreign-key", d2target.SQLConstraintForeignKey, false, "FK"},
		{"foreign_key", d2target.SQLConstraintForeignKey, true, "FK"},
		{"unique", d2target.SQLConstraintUnique, false, "UNQ"},
		// Constraints are free text; other capitalizations render as written.
		{"PRIMARY_KEY", "PRIMARY_KEY", false, "PRIMARY_KEY"},
		{"NOT NULL", "NOT NULL", false, "NOT NULL"},
	} {
		if got := d2target.CanonicalSQLConstraint(tc.input); got != tc.canonical {
			t.Errorf("CanonicalSQLConstraint(%q) = %q, want %q", tc.input, got, tc.canonical)
		}
		gotCanon, gotDep := d2target.DeprecatedSQLConstraint(tc.input)
		if gotDep != tc.deprecated || (gotDep && gotCanon != tc.canonical) {
			t.Errorf("DeprecatedSQLConstraint(%q) = (%q, %v), want (%q, %v)", tc.input, gotCanon, gotDep, tc.canonical, tc.deprecated)
		}
		col := d2target.SQLColumn{Constraint: []string{tc.input}}
		if got := col.ConstraintAbbr(); got != tc.abbr {
			t.Errorf("SQLColumn{%q}.ConstraintAbbr() = %q, want %q", tc.input, got, tc.abbr)
		}
		if !col.HasConstraint(tc.canonical) {
			t.Errorf("SQLColumn{%q}.HasConstraint(%q) = false, want true", tc.input, tc.canonical)
		}
	}
}
