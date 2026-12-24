package d2ir

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2parser"
)

// boardGlobSource builds scenarios boards of plain shapes under one triple
// glob, so the glob creates one field per shape on every board.
func boardGlobSource(scenarios, shapes int) string {
	var b strings.Builder
	b.WriteString("***: {style.border-radius: 5}\nscenarios: {\n")
	for s := range scenarios {
		fmt.Fprintf(&b, "  s%d: {\n", s)
		for i := range shapes {
			fmt.Fprintf(&b, "    n%d\n", i)
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func compileBoardGlob(t *testing.T, source string, opts *CompileOptions) error {
	t.Helper()
	ast, err := d2parser.Parse("board-glob.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = Compile(ast, opts)
	return err
}

func TestGlobCreatedFieldsLimitIsSeparateFromWorkLimit(t *testing.T) {
	source := boardGlobSource(60, 100)
	fieldsErr := fmt.Sprintf("glob expansion exceeds limit of %d created fields", DefaultMaxGlobCreatedFields)

	// Raising only the work limit leaves the created-fields ceiling in place.
	err := compileBoardGlob(t, source, &CompileOptions{MaxGlobExpansion: 1 << 24})
	if err == nil || !strings.Contains(err.Error(), fieldsErr) {
		t.Fatalf("Compile() error = %v, want %q", err, fieldsErr)
	}

	// Raising the created-fields limit as well lets the diagram compile.
	if err := compileBoardGlob(t, source, &CompileOptions{MaxGlobExpansion: 1 << 24, MaxGlobCreatedFields: 1 << 20}); err != nil {
		t.Fatalf("Compile() with raised glob limits: %v", err)
	}

	// A lower created-fields limit is enforced and reported with its value.
	err = compileBoardGlob(t, boardGlobSource(2, 10), &CompileOptions{MaxGlobCreatedFields: 5})
	if err == nil || !strings.Contains(err.Error(), "glob expansion exceeds limit of 5 created fields") {
		t.Fatalf("Compile() error = %v, want created fields limit of 5", err)
	}

	if _, err := newGlobExpansionBudget(0, -1); err == nil || !strings.Contains(err.Error(), "MaxGlobCreatedFields must not be negative") {
		t.Fatalf("newGlobExpansionBudget(0, -1) error = %v, want negative MaxGlobCreatedFields error", err)
	}
	budget, err := newGlobExpansionBudget(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if budget.fieldLimit != DefaultMaxGlobCreatedFields {
		t.Fatalf("zero-value field limit = %d, want %d", budget.fieldLimit, DefaultMaxGlobCreatedFields)
	}
}

func TestBoardGlobWorkLimitDefault(t *testing.T) {
	err := compileBoardGlob(t, boardGlobSource(40, 100), nil)
	want := fmt.Sprintf("glob expansion exceeds limit of %d work units", DefaultMaxGlobExpansion)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Compile() error = %v, want %q", err, want)
	}
	if err := compileBoardGlob(t, boardGlobSource(40, 100), &CompileOptions{MaxGlobExpansion: 1 << 20}); err != nil {
		t.Fatalf("Compile() with raised glob work limit: %v", err)
	}
}
