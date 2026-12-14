package d2compiler_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestConnectionAndColumnWarnings(t *testing.T) {
	const bare = "arrowhead-on-unmarked-end"
	const prop = "inapplicable-edge-attribute"
	const column = "discarded-column-style"
	for _, tt := range []struct {
		name, src string
		want      []string
	}{
		{"unmarked source", "client -> api: {source-arrowhead.shape: diamond}", []string{bare}},
		{"unmarked target", "client <- api: {target-arrowhead.style.filled: true}", []string{bare}},
		{"unmarked indexed connection", "a -- b\n(a -- b)[0].target-arrowhead.shape: circle", []string{bare}},
		{"marked source and target", "a <-> b: {source-arrowhead.shape: diamond; target-arrowhead.style.filled: true}", nil},
		{"bare ends with labels and resets", "a -- b: {source-arrowhead: start; target-arrowhead: end {shape: none; style.filled: true}; source-arrowhead.style.filled: f}", nil},
		{"edge body properties", "a -> b: {width: 6; shape: diamond; style: {shadow: true; multiple: true; fill-pattern: dots}}", []string{prop, prop, prop, prop, prop}},
		{"edge fill-pattern color", "a -> b: {style.fill-pattern.color: red}", []string{prop}},
		{"supported properties", "a -> b: message {style.stroke-width: 6; style.fill: red; icon.shape: diamond; target-arrowhead.shape: diamond}", nil},
		{"lost sequence reply", "shape: sequence-diagram\na <- b: {source-arrowhead.shape: cross; width: 90}", nil},
		{"ordinary cross", "a -> b: {target-arrowhead.shape: cross; width: 90}", []string{prop}},
		{"sequence self cross", "shape: sequence-diagram\na -> a: {target-arrowhead.shape: cross; width: 90}", []string{prop}},
		{"sequence deletion cross", "shape: sequence-diagram\na -> b.delete: {target-arrowhead.shape: cross; width: 90}", []string{prop}},
		{"bidirectional cross", "shape: sequence-diagram\na <-> b: {target-arrowhead.shape: cross; width: 90}", []string{prop}},
		{"neutral properties", "a -> b: {width: 0; shape: none; style: {shadow: false; multiple: 0; fill-pattern: none}}", nil},
		{"shared class", "classes.cfg: {width: 6; style.shadow: true; source-arrowhead.shape: diamond}\na -> b: {class: cfg}", nil},
		{"globbed properties", "a -> b\n(* -> *)[*]: {style.multiple: true; source-arrowhead.style.filled: true}", nil},
		{"variable property", "vars.w: 6\na -> b: {width: ${w}}", nil},
		{"column fill", "users: {shape: sql-table; id: int {style.fill: gold}}", []string{column}},
		{"class determines table", "classes.table: {shape: sql-table}\nusers: {class: table; id: int {style.fill: gold}}", []string{column}},
		{"ordinary child", "users: {id: int {style.fill: gold}}", nil},
		{"table fill", "users: {shape: sql-table; style.fill: gold; id: int {constraint: primary-key}}", nil},
		{"globbed column fill", "users: {shape: sql-table; id: int; *.style.fill: gold}", nil},
		{"column class fill", "classes.highlight: {style.fill: gold}\nusers: {shape: sql-table; id: int {class: highlight}}", nil},
		{"spread map", "vars.t: {style.fill: gold}\nusers: {shape: sql-table; id: int {...${t}}}", nil},
		{"imported site", "...@shared", nil},
		{"inherited fill", "users: {shape: sql-table; id: int {style.fill: gold}}\nsteps: {s1: {}; s2: {}}", []string{column}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) {
				if w.Range.Path != "test.d2" {
					t.Errorf("warning from unexpected source %v", w)
				}
				got = append(got, w.Code)
			})
			_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tt.src), &d2compiler.CompileOptions{
				Context: ctx, CheckSourceWarnings: true,
				FS: fstest.MapFS{"shared.d2": {Data: []byte("a -> b: {width: 6}\nusers: {shape: sql-table; id: int {style.fill: gold}}")}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(tt.want, got) {
				t.Errorf("expected %v, got %v", tt.want, got)
			}
		})
	}
}
