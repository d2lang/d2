package d2compiler_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
)

func TestRemovedGridKeys(t *testing.T) {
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
		{"shared columns", "classes.tiles.grid-columns: 2\na.class: tiles\nb: {class: tiles; layout: grid; x; y}", []string{"grid-columns"}},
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
			if len(tc.keys) == 0 {
				_, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), nil)
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			got := sourceErrors(t, tc.source, nil)
			if len(got) != len(tc.keys) {
				t.Fatalf("got %v, want one error for each of %v", got, tc.keys)
			}
			for _, w := range got {
				key := tc.source[w.Range.Start.Byte:w.Range.End.Byte]
				start := strings.Index(tc.source, key)
				if !slices.Contains(tc.keys, key) || w.Code != "removed-grid-key" || w.Range.Path != "main.d2" || w.Range.Start.Byte != start || w.Range.End.Byte != start+len(key) {
					t.Errorf("wrong error for %q: %+v", key, w)
				}
				for _, want := range []string{"D2 1.0", "layout: grid", `"` + strings.TrimPrefix(key, "grid-") + `"`} {
					if !strings.Contains(w.Message, want) {
						t.Errorf("missing %q in %q", want, w.Message)
					}
				}
				wantColumnFlow := key == "grid-columns" && tc.keys[0] == "grid-columns"
				if strings.Contains(w.Message, "flow: column") != wantColumnFlow {
					t.Errorf("unexpected flow guidance: %v", w)
				}
			}
		})
	}
}

func TestRemovedGridKeyLocations(t *testing.T) {
	t.Parallel()
	const library = "panel.GRID-COLUMNS: 2\npanel.x; panel.y"
	const main = "a: @library\nb: @library\nscenarios.later: {more}"
	got := sourceErrors(t, main, fstest.MapFS{"library.d2": {Data: []byte(library)}})
	if len(got) != 1 {
		t.Fatalf("want one error for reused source, got %v", got)
	}
	w := got[0]
	if w.Code != "removed-grid-key" || w.Range.Path != "library.d2" || library[w.Range.Start.Byte:w.Range.End.Byte] != "GRID-COLUMNS" {
		t.Errorf("unexpected error: %+v", w)
	}
}
