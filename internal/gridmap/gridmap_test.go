package gridmap_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/gridmap"
)

func TestParse(t *testing.T) {
	t.Parallel()
	const src = `layout.map: |
  Web    "API v2" "api v2"    Logs
  _      Billing  'on''call'  logs
  SQL    SQL      Cache       logs
|
`
	root, err := d2parser.Parse("map.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	block := root.Nodes[0].MapKey.Value.BlockString
	m, err := gridmap.Parse(block)
	if err != nil {
		t.Fatal(err)
	}
	if m.Rows != 3 || m.Columns != 4 || len(m.Areas) != 7 {
		t.Fatalf("unexpected map dimensions or areas: %+v", m)
	}
	for i, want := range []struct {
		name                 string
		quoted               bool
		row, col, rows, cols int
	}{
		{"Web", false, 0, 0, 1, 1},
		{"API v2", true, 0, 1, 1, 2},
		{"Logs", false, 0, 3, 3, 1},
		{"Billing", false, 1, 1, 1, 1},
		{"on'call", true, 1, 2, 1, 1},
		{"SQL", false, 2, 0, 1, 2},
		{"Cache", false, 2, 2, 1, 1},
	} {
		got := m.Areas[i]
		if got.Name.ScalarString() != want.name || got.Name.IsUnquoted() == want.quoted ||
			got.Row != want.row || got.Column != want.col || got.Rows != want.rows || got.Columns != want.cols ||
			got.Name.GetRange().Path != block.Range.Path {
			t.Errorf("area %d: %+v with name %q, want %+v", i, got, got.Name.ScalarString(), want)
		}
	}
}

func TestCellNames(t *testing.T) {
	t.Parallel()
	block := &d2ast.BlockString{Value: "\n\t" + `"a.b" "X\"Y" 'style' '_' "." "_"` + "\r\n"}
	// A quoted underscore names an object and still observes the rectangularity rule.
	if _, err := gridmap.Parse(block); err == nil || !strings.Contains(err.Error(), "rectangle") {
		t.Fatalf("separated quoted underscores: %v", err)
	}
	block.Value = `"a.b" "X\"Y" 'style' '.' "_" _`
	got, err := gridmap.Parse(block)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"a.b", `X"Y`, "style", ".", "_"}
	if len(got.Areas) != len(names) || got.Columns != 6 {
		t.Fatalf("wrong areas: %+v", got)
	}
	for i, name := range names {
		if got.Areas[i].Name.ScalarString() != name || got.Areas[i].Name.IsUnquoted() {
			t.Errorf("area %d: got %q, expected quoted %q", i, got.Areas[i].Name.ScalarString(), name)
		}
	}
}

func TestOnlyBareUnderscoreIsEmpty(t *testing.T) {
	t.Parallel()
	m, err := gridmap.Parse(&d2ast.BlockString{Value: `_ "_" _a foo_bar _`})
	if err != nil {
		t.Fatal(err)
	}
	if m.Columns != 5 || len(m.Areas) != 3 {
		t.Fatalf("expected five cells and three names, got %+v", m)
	}
	for i, name := range []string{"_", "_a", "foo_bar"} {
		a := m.Areas[i]
		if a.Column != i+1 || a.Name.ScalarString() != name {
			t.Errorf("expected %q in column %d, got %+v", name, i+1, a)
		}
	}
}

func TestFold(t *testing.T) {
	t.Parallel()
	if gridmap.Fold("API") != "api" || gridmap.Fold("Σ") != gridmap.Fold("ς") || gridmap.Fold("İ") == gridmap.Fold("i") {
		t.Fatal("grid lookup keys must follow D2 case folding")
	}
}

func TestGridCaseAndSpaces(t *testing.T) {
	t.Parallel()
	m, err := gridmap.Parse(&d2ast.BlockString{Value: "\r\n  Σ\tς\u2003api-2\r\n\n σ   'Σ'\t\"Api-2\"\r\n"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Rows != 2 || m.Columns != 3 || len(m.Areas) != 2 ||
		m.Areas[0].Columns != 2 || m.Areas[0].Rows != 2 || m.Areas[1].Rows != 2 {
		t.Fatalf("unexpected map: %+v", m)
	}
}

func TestInvalid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ input, message string }{
		{"", "named cell"},
		{"_ _\n_ _", "named cell"},
		{"a b\nc", "row 2 has a different length (expected 2, got 1)"},
		{"a b\nc d e", "row 2 has a different length (expected 2, got 3)"},
		{"a a\na b", "rectangle"},
		{"a b a", "rectangle"},
		{"a _\n_ a", "rectangle"},
		{"_ A\na a", "rectangle"},
		{"a.b", "simple cell name"},
		{"a -> b", "column 2"},
		{"*", "simple cell name"},
		{"a--b", "simple cell name"},
		{"a: b", "simple cell name"},
		{"a b\n. c", "row 2, column 1"},
		{"Style", "must be quoted"},
		{"\"STYLE\" style", "must be quoted"},
		{"grid-map", "must be quoted"},
		{`''`, "cannot be empty"},
		{`"abc`, "unterminated"},
		{`a 'b`, "unterminated"},
		{`"abc"d`, "whitespace"},
		{`"a"."b"`, "whitespace"},
		{strings.Repeat("x", 519), "key length"},
	} {
		_, err := gridmap.Parse(&d2ast.BlockString{Value: tc.input})
		if err == nil || !strings.Contains(err.Error(), tc.message) || !strings.HasPrefix(err.Error(), "layout.map ") {
			t.Errorf("input %q: got %v, wanted %q", tc.input, err, tc.message)
		}
	}
	for _, tag := range []string{"md", "markdown", "go", "txt"} {
		if _, err := gridmap.Parse(&d2ast.BlockString{Tag: tag, Value: "a b"}); err == nil || !strings.Contains(err.Error(), "untagged") {
			t.Errorf("tag %q: got %v", tag, err)
		}
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ value, msg string }{
		{strings.Repeat("_ ", gridmap.MaxDimension) + "last", "columns"},
		{strings.Repeat("_\n", gridmap.MaxDimension) + "last", "rows"},
		{strings.Repeat(strings.Repeat("_ ", 1000)+"\n", 1001), "cells"},
	} {
		if _, err := gridmap.Parse(&d2ast.BlockString{Value: tc.value}); err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("expected %q limit: %v", tc.msg, err)
		}
	}
	block := &d2ast.BlockString{Value: strings.Repeat("_ ", gridmap.MaxDimension-1) + "last"}
	m, err := gridmap.Parse(block)
	if err != nil || m.Columns != gridmap.MaxDimension || len(m.Areas) != 1 {
		t.Fatalf("last permitted column: %v %v", m, err)
	}
}
