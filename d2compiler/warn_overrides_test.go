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
		{"parallel grouped edges", "(a -> b): {style.stroke: red}\n(a -> b): {style.stroke: blue}", 0},
		{"parallel scoped edges", "box.(a -> b): {style.stroke: red}\nbox.(a -> b): {style.stroke: blue}", 0},
		{"parallel chained edges", "a -> b -> c: {style.stroke: red}\na -> b -> c: {style.stroke: blue}", 0},
		{"indexed chained edges", "a -> b -> c\n(a -> b -> c)[0].style.stroke: red\n(a -> b -> c)[0].style.stroke: blue", 1},
		{"indexed scoped edges", "box.(a -> b)\nbox.(a -> b)[0].style.stroke: red\nbox.(a -> b)[0].style.stroke: blue", 1},
		{"different edge indices", "a -> b\na -> b\n(a -> b)[0].style.stroke: red\n(a -> b)[1].style.stroke: blue", 0},
		{"edge map overwrite", "(a -> b): {style.stroke: red; style.stroke: blue}", 1},
		{"edge style map overwrite", "(a -> b): {style: {stroke: red; stroke: blue}}", 1},
		{"edge map then unindexed edge", "(a -> b): {style.stroke: red}\na -> b: {style.stroke: blue}", 0},
		{"edge map overwrite then unindexed edge", "(a -> b): {style.stroke: red; style.stroke: blue}\na -> b: {style.stroke: green}", 1},
		{"unindexed edge then indexed overwrite", "a -> b: {style.stroke: red}\n(a -> b)[0].style.stroke: blue", 0},
		{"intervening unindexed edge", "a.style.fill: red\na -> b: {style.stroke: blue}\na.style.fill: gold", 0},
		{"intervening unindexed edge between indexed edges", "a -> b\n(a -> b)[0].style.stroke: red\na -> b: {style.stroke: blue}\n(a -> b)[0].style.stroke: gold", 0},
		{"parallel edge arrowhead styles", "a -> b: {target-arrowhead.style.filled: true}\na -> b: {target-arrowhead.style.filled: false}", 0},
		{"indexed edge arrowhead overwrite", "a -> b\n(a -> b)[0].target-arrowhead.style.filled: true\n(a -> b)[0].target-arrowhead.style.filled: false", 1},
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

func TestOverwrittenStyleParallelEdgesDistinct(t *testing.T) {
	const src = "a -> b: {style.stroke: red}\na -> b: {style.stroke: blue}"
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	g, _, err := d2compiler.Compile("in.d2", strings.NewReader(src), &d2compiler.CompileOptions{
		Context: ctx, CheckSourceWarnings: true, WarnOverwrittenStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("want 0 warnings, got %v", warnings)
	}
	if len(g.Edges) != 2 {
		t.Fatalf("want 2 parallel edges, got %d", len(g.Edges))
	}
	if g.Edges[0].Style.Stroke == nil || g.Edges[0].Style.Stroke.Value != "red" ||
		g.Edges[1].Style.Stroke == nil || g.Edges[1].Style.Stroke.Value != "blue" {
		t.Fatalf("unexpected edge strokes: %v, %v", g.Edges[0].Style.Stroke, g.Edges[1].Style.Stroke)
	}
}

func TestOverwrittenStyleEdgeMapLocation(t *testing.T) {
	const src = "(a -> b): {style.stroke: red; style.stroke: blue}\na -> b: {style.stroke: green}"
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	_, _, err := d2compiler.Compile("in.d2", strings.NewReader(src), &d2compiler.CompileOptions{
		Context: ctx, CheckSourceWarnings: true, WarnOverwrittenStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 {
		t.Fatalf("want 1 warning, got %v", warnings)
	}
	wantStart := strings.Index(src, "style.stroke: red")
	if warnings[0].Code != "overwritten-style" || warnings[0].Range.Start.Byte != wantStart {
		t.Fatalf("want overwritten-style at byte %d, got %+v", wantStart, warnings[0])
	}
}

func TestOverwrittenFillPatternColorWarning(t *testing.T) {
	const src = "a.style.fill-pattern.color: red\na.style.fill-pattern.color: blue\n"
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	_, _, err := d2compiler.Compile("in.d2", strings.NewReader(src), &d2compiler.CompileOptions{
		Context: ctx, CheckSourceWarnings: true, WarnOverwrittenStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || warnings[0].Code != "overwritten-style" {
		t.Fatalf("want 1 overwritten-style warning, got %v", warnings)
	}
}
