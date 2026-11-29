package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestLegacySequenceWarningLocations(t *testing.T) {
	const library = "shape: sequence_diagram\na -> b"
	const main = "old: @legacy\ncopy: @legacy\nother: {shape: SEQUENCE_DIAGRAM}\n" +
		"scenarios.later: {extra}\nmodern: {shape: sequence-diagram; a -> b}"
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	_, _, err := d2compiler.Compile("main.d2", strings.NewReader(main), &d2compiler.CompileOptions{
		Context: ctx,
		FS:      fstest.MapFS{"legacy.d2": {Data: []byte(library)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 2 {
		t.Fatalf("want one warning per legacy declaration: %+v", warnings)
	}
	for i, want := range []struct {
		file  string
		start int
	}{
		{"legacy.d2", strings.Index(library, "sequence_diagram")},
		{"main.d2", strings.Index(main, "SEQUENCE_DIAGRAM")},
	} {
		w := warnings[i]
		if w.Code != "deprecated-sequence-diagram" || w.Range.Path != want.file ||
			w.Range.Start.Byte != want.start || w.Range.End.Byte != want.start+len("sequence_diagram") ||
			!strings.Contains(w.Message, "D2 1.0") {
			t.Errorf("unexpected warning: %+v", w)
		}
	}
}

func TestWarningProvenance(t *testing.T) {
	for _, tc := range []struct {
		name, source, wantAnchor string
	}{
		{"ordinary child called steps", "box.steps.inner.panel.grid-gap: 5", "box.steps"},
		{"ordinary nested child called layers", "box: {layers: {inner: {panel.grid-gap: 5}}}", "panel.grid-gap"},
		{"ordinary child under a board", "layers.first: {box.scenarios.inner.grid-gap: 5}", "box.scenarios"},
		{"board named quoted keyword", "layers.\"steps\".panel.grid-gap: 5", "layers."},
		{"board case folding", "layers.Kelvin: {}\nlayers.KELVIN.panel.grid-gap: 5", "layers.KELVIN"},
		{"reach board from shape", "box: {_.layers.x.panel.grid-gap: 5}", "_.layers"},
		{"reach sibling board", "layers: {x: {box: {_._.y.panel.grid-gap: 5}}; y: {}}", "_._.y"},
		{"quoted vars is a shape", "box.\"vars\".panel.grid-gap: 5", "box."},
		{"inherited board", "layers.first: {panel.grid-gap: 5; scenarios.later: {extra}}", "panel.grid-gap"},
		{"imported declarations", "...@library", ""},
		{"local override after import", "...@library\nlayers.foreign.panel.grid-gap: 9", "layers.foreign"},
		{"variable expansion", "vars.t: {panel.grid-gap: 5}\nbox: {...${t}}", ""},
		{"glob application", "box\n*: {panel.grid-gap: 5}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
			_, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{
				CheckSourceWarnings: true, Context: ctx,
				FS: fstest.MapFS{"library.d2": {Data: []byte("panel.grid-gap: 4\nlayers.foreign.panel.grid-gap: 6")}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantAnchor == "" {
				if len(warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", warnings)
				}
				return
			}
			if len(warnings) != 1 || warnings[0].Code != "grid-gap-without-grid" || warnings[0].Range.Path != "main.d2" || warnings[0].Range.Start.Byte != strings.Index(tc.source, tc.wantAnchor) {
				t.Errorf("expected one authored grid-gap warning at %q, got %v", tc.wantAnchor, warnings)
			}
		})
	}
}
