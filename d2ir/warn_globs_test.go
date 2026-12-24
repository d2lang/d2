package d2ir_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
)

func TestGlobWarnings(t *testing.T) {
	const miss = "worker\napi*.style.fill: gold"
	const contradictory = "api.shape: rectangle\n*: {\n  &shape: rectangle\n  !&shape: rectangle\n  style.fill: gold\n}"
	for _, tt := range []struct {
		name, source, code, anchor, message string
		unmatched, partial, wantErr         bool
	}{
		{name: "unmatched is opt in", source: miss},
		{name: "recursive glob matches root", source: "Question1\n**.Question*.style.fill: gold", unmatched: true},
		{name: "missing shape", source: miss, unmatched: true, code: "unmatched-glob", anchor: "api*", message: `"api*" did not match any shapes`},
		{name: "contradiction is default", source: contradictory, code: "contradictory-glob-filters", anchor: "!&shape", message: "main.d2:3:3"},
		{name: "one warning for both", source: contradictory, unmatched: true, code: "contradictory-glob-filters", anchor: "!&shape"},
		{name: "opposite order", source: "worker\n*: {!&shape: rectangle; &shape: rectangle; style.fill: gold}", code: "contradictory-glob-filters", anchor: "&shape: rectangle; style"},
		{name: "different predicates", source: "worker\n*: {&shape: rectangle; !&shape: circle; style.fill: gold}", unmatched: true},
		{name: "both positive class", source: "worker\n*: {&class: a; &class: b; style.fill: gold}"},
		{name: "wildcard operands", source: "worker\n*: {&label: w*; !&label: w*; style.fill: gold}"},
		{name: "substituted operands", source: "vars.myshape: rectangle\nworker\n*: {&shape: ${myshape}; !&shape: ${myshape}; style.fill: gold}"},
		{name: "separate filter blocks", source: "worker\n*: {&shape: circle; style.fill: gold}\n*: {!&shape: circle; style.fill: red}"},
		{name: "filter missed", source: "worker\n*: {&shape: circle; style.fill: gold}", unmatched: true, code: "unmatched-glob", anchor: "*:", message: `"*" did not match any shapes`},
		{name: "filter hit", source: "worker\n*: {&shape: rectangle; style.fill: gold}", unmatched: true},
		{name: "match via replay", source: "api*.style.fill: gold\napi1", unmatched: true},
		{name: "same scalar counts", source: "api1.style.fill: gold\napi*.style.fill: gold", unmatched: true},
		{name: "style map", source: "worker\napi*.style: {fill: gold; stroke: blue}", unmatched: true, code: "unmatched-glob", anchor: "api*", message: `"api*" did not match any shapes`},
		{name: "fill-pattern color dotted", source: "worker\napi*.style.fill-pattern.color: red", unmatched: true, code: "unmatched-glob", anchor: "api*", message: `"api*" did not match any shapes`},
		{name: "fill-pattern color block", source: "worker\napi*.style.fill-pattern: dots {color: red}", unmatched: true, code: "unmatched-glob", anchor: "api*", message: `"api*" did not match any shapes`},
		{name: "ordinary child called steps", source: "box.steps.worker\nbox.steps.api*.style.fill: red", unmatched: true, code: "unmatched-glob", anchor: "box.steps.api*", message: `"box.steps.api*" did not match any shapes`},
		{name: "explicit child path", source: "box.worker\nbox.api*.style.fill: gold", unmatched: true, code: "unmatched-glob", anchor: "box.api*", message: `"box.api*" did not match any shapes`},
		{name: "global contradiction", source: "worker\n***: {&shape: circle; !&shape: circle; style.fill: gold}", unmatched: true, code: "contradictory-glob-filters", anchor: "!&shape"},
		{name: "unmatched global style pack", source: "worker\n***: {&shape: circle; style.fill: gold}", unmatched: true},
		{name: "non-style contradiction", source: "worker\n*: {&shape: circle; !&shape: circle; child}", code: "contradictory-glob-filters", anchor: "!&shape"},
		{name: "imported style pack", source: "...@pack\nworker", unmatched: true},
		{name: "imported matching object", source: "...@objects\napi*.style.fill: gold", unmatched: true},
		{name: "unapplied before spread import", source: "api*.style.fill: gold\n...@objects", unmatched: true, code: "unmatched-glob", anchor: "api*", message: `"api*" did not match any shapes`},
		{name: "library alone", source: "vars.color: gold\napi*.style.fill: ${color}", unmatched: true},
		{name: "variable template", source: "worker\nvars.template: {api*.style.fill: gold}", unmatched: true},
		{name: "nested glob", source: "worker\n*: {api*.style.fill: gold}", unmatched: true},
		{name: "literal child missed", source: "api1\napi*.child.style.fill: gold", unmatched: true, code: "unmatched-glob", anchor: "api*.child", message: `"api*.child" did not match any shapes`},
		{name: "literal child matched later", source: "api*.child.style.fill: gold\napi1.child", unmatched: true},
		{name: "edge creation", source: "worker\napi* -> worker: {style.stroke: gold}", unmatched: true},
		{name: "array selector hit", source: "worker -> api\n(worker -> [api; db])[*].style.stroke: gold", unmatched: true},
		{name: "shape array hit", source: "api1\n[api*; db].style.fill: red", unmatched: true},
		{name: "shape array hit by one item", source: "api1\n[missing*; api*].style.fill: red", unmatched: true},
		{name: "shape array missed", source: "api1\n[missing*; gone*].style.fill: red", unmatched: true, code: "unmatched-glob", anchor: "[missing"},
		{name: "array selector replay", source: "(worker -> [api; db])[*].style.stroke: gold\nworker -> db", unmatched: true},
		{name: "array selector missed", source: "worker -> queue\n(worker -> [api; db])[*].style.stroke: gold", unmatched: true, code: "unmatched-glob", anchor: "(worker -> [api; db])", message: `"(worker -> [api; db])[*]" did not match any connections`},
		{name: "edge selector hit", source: "worker -> api1\n(* -> api*)[*].style.stroke: gold", unmatched: true},
		{name: "edge selector missed", source: "worker -> db\n(* -> api*)[*].style.stroke: gold", unmatched: true, code: "unmatched-glob", anchor: "(* -> api*)", message: `did not match any connections`},
		{name: "board rule missed", source: "api1\nlayers.x: {worker; api*.style.fill: gold}", unmatched: true, code: "unmatched-glob", anchor: "api*", message: `"api*" did not match any shapes`},
		{name: "dotted board", source: "worker\nlayers.x.worker\nlayers.x.api*.style.fill: gold", unmatched: true, code: "unmatched-glob", anchor: "layers.x.api*", message: `"layers.x.api*" did not match any shapes`},
		{name: "partial IR", source: miss + "\nbad: @missing", unmatched: true, partial: true, wantErr: true},
		{name: "unresolved import", source: miss + "\nbad: @missing", unmatched: true, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ast, err := d2parser.Parse("main.d2", strings.NewReader(tt.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []d2ast.Error
			opts := &d2ir.CompileOptions{
				Partial: tt.partial, WarnUnmatchedGlob: tt.unmatched,
				FS: fstest.MapFS{"pack.d2": {Data: []byte("missing*.style.fill: red")}, "objects.d2": {Data: []byte("api1")}},
				ReportGlobWarning: func(code string, r d2ast.Range, msg string) {
					got = append(got, d2ast.Error{Code: code, Range: r, Message: msg})
				},
			}
			_, _, err = d2ir.Compile(ast, opts)
			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected compile result: %v", err)
			}
			if tt.code == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected warnings: %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Code != tt.code || got[0].Range.Start.Byte != strings.Index(tt.source, tt.anchor) || got[0].Range.Path != "main.d2" || !strings.Contains(got[0].Message, tt.message) {
				t.Fatalf("expected %s at %q containing %q, got %+v", tt.code, tt.anchor, tt.message, got)
			}
		})
	}
}
