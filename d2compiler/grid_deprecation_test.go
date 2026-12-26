package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestLegacyGridWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		keys         []string
	}{
		{"column first", "grid-columns: 2\ngrid-rows: 2\na; b; c; d", []string{"grid-columns", "grid-rows"}},
		{"row first", "grid-rows: 2\ngrid-columns: 2\na; b; c; d", []string{"grid-rows", "grid-columns"}},
		{"gaps before grid", "panel: {grid-gap: 10; horizontal-gap: 2; vertical-gap: 3; grid-rows: 1; x; y}", []string{"grid-gap", "horizontal-gap", "vertical-gap", "grid-rows"}},
		{"flat map", "panel.grid-map: |\n  api db\n|", []string{"grid-map"}},
		{"mixed", "layout: grid {columns: 2}\nvertical-gap: 12\na; b", []string{"vertical-gap"}},
		{"class", "classes.row.grid-rows: 1\na.class: row\nb.class: row", []string{"grid-rows"}},
		{"glob", "a; b\n*.grid-columns: 2", []string{"grid-columns"}},
		{"array", "[a; b].grid-rows: 1", []string{"grid-rows"}},
		{"spread", "vars.cells: {grid-columns: 2}\na: {...${cells}}", []string{"grid-columns"}},
		{"modern", "layout: grid {columns: 2; gap: 4; horizontal-gap: 8}\nlayout.vertical-gap: 10\na; b", nil},
		{"modern map", "layout: grid {map: |\n  api db\n|}", nil},
		{"quoted", "\"grid-map\" -> \"grid-rows\"", nil},
		{"sequence", "layout: sequence\ngrid-gap: 6\nhorizontal-gap: 20\nvertical-gap: 40\na -> b: hello {vertical-gap: 0}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{Context: ctx})
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != len(tc.keys) {
				t.Fatalf("got %v, want one warning for each of %v", warnings, tc.keys)
			}
			for i, key := range tc.keys {
				w := warnings[i]
				start := strings.Index(tc.source, key)
				if w.Code != "deprecated-grid-key" || w.Range.Path != "main.d2" || w.Range.Start.Byte != start || w.Range.End.Byte != start+len(key) {
					t.Errorf("wrong warning for %q: %+v", key, w)
				}
				for _, want := range []string{"D2 1.0", "layout: grid", `"` + strings.TrimPrefix(key, "grid-") + `"`} {
					if !strings.Contains(w.Message, want) {
						t.Errorf("missing %q in %q", want, w.Message)
					}
				}
			}
			if tc.name == "column first" || tc.name == "row first" {
				rowsFirst := tc.keys[0] == "grid-rows"
				if g.Root.Layout != nil || g.Root.GridRowsFirst == nil || *g.Root.GridRowsFirst != rowsFirst {
					t.Error("warning changed legacy grid placement")
				}
				wantColumnFlow := tc.keys[0] == "grid-columns"
				if strings.Contains(warnings[0].Message, "flow: column") != wantColumnFlow || strings.Contains(warnings[1].Message, "flow: column") {
					t.Errorf("unexpected flow guidance: %v", warnings)
				}
			}
		})
	}
}

func TestLegacyGridWarningLocations(t *testing.T) {
	t.Parallel()
	const library = "panel.GRID-COLUMNS: 2\npanel.x; panel.y"
	const main = "a: @library\nb: @library\nscenarios.later: {more}"
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	_, _, err := d2compiler.Compile("main.d2", strings.NewReader(main), &d2compiler.CompileOptions{
		Context: ctx,
		FS:      fstest.MapFS{"library.d2": {Data: []byte(library)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 {
		t.Fatalf("want one warning for reused source, got %v", warnings)
	}
	w := warnings[0]
	if w.Code != "deprecated-grid-key" || w.Range.Path != "library.d2" || library[w.Range.Start.Byte:w.Range.End.Byte] != "GRID-COLUMNS" {
		t.Errorf("unexpected warning: %+v", w)
	}
}
