package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestOverwrittenStyle(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         int
	}{
		{"dotted", "a.style.fill: red\na.style.fill: gold", 1},
		{"nested", "a: {style: {fill: red; fill: gold}}", 1},
		{"edge", "a -> b\n(a -> b)[0].style.stroke: red\n(a -> b)[0].style.stroke: gold", 1},
		{"same", "a.style.fill: gold\na.style.fill: gold", 0},
		{"different object", "a.style.fill: red\nb.style.fill: gold", 0},
		{"intervening declaration", "a.style.fill: red\nb\na.style.fill: gold", 0},
		{"independent boards", "a.style.fill: red\nscenarios.x: {a.style.fill: gold}", 0},
		{"within board", "layers.x: {a.style.fill: red; a.style.fill: gold}", 1},
		{"class", "classes.a: {style.fill: red; style.fill: gold}\na.class: a", 0},
		{"glob", "a\n*: {style.fill: red; style.fill: gold}", 0},
		{"glob observing the first value", "*: {&style.fill: red; style.stroke: green}\na.style.fill: red\na.style.fill: gold", 0},
		{"substitution", "vars.color: red\na.style.fill: ${color}\na.style.fill: gold", 0},
		{"ordinary child", "a: {\"style\": {\"fill\": red; \"fill\": gold}}", 0},
		{"parallel edges", "a -> b: {style.stroke: red}\na -> b: {style.stroke: gold}", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, enabled := range []bool{false, true} {
				var warnings []d2ast.Error
				ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
				_, _, err := d2compiler.Compile("in.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{Context: ctx, CheckSourceWarnings: true, WarnOverwrittenStyle: enabled})
				if err != nil {
					t.Fatal(err)
				}
				want := 0
				if enabled {
					want = tc.want
				}
				if len(warnings) != want {
					t.Fatalf("enabled=%v: want %d warnings, got %v", enabled, want, warnings)
				}
				for _, w := range warnings {
					if w.Code != "overwritten-style" || w.Range.Path != "in.d2" {
						t.Errorf("unexpected warning %+v", w)
					}
				}
			}
		})
	}
}
