package d2syntax_test

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2syntax"
)

func TestSourceShapes(t *testing.T) {
	original := d2target.AllShapes()
	shapes := d2syntax.SourceShapes()
	for _, name := range []string{"hierarchy", "sequence_diagram", "sequence-diagram", "sql_table", "stored_data"} {
		if slices.Contains(shapes, name) {
			t.Errorf("removed shape %q offered for new source", name)
		}
	}
	for _, name := range []string{"actor-group", "edge-group", "sql-table", "stored-data"} {
		if !slices.Contains(shapes, name) {
			t.Errorf("missing source shape %q", name)
		}
	}
	if !slices.Equal(d2target.Shapes, original) {
		t.Fatal("source filtering modified the target catalog")
	}
}
