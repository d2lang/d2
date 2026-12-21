package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestClassSyntaxWarnings(t *testing.T) {
	const classes = "classes: {hot: {style.stroke: red}; heavy: {style.stroke-width: 6}}\n"
	for _, tt := range []struct {
		name, input, message, anchor string
	}{
		{"class application map", "classes.entity: {shape: class}\nuser.class: entity {id: string}", "block containing \"id\"", "{id"},
		{"normal class application", "classes.entity: {shape: class}\nuser: {class: entity; id: string}", "", ""},
		{"empty class application map", "classes.entity: {shape: class}\nuser.class: entity {}", "", ""},
		{"declared elsewhere on shape", "classes.entity: {shape: class}\nuser: {class: entity}\nuser.id: string", "", ""},
		{"superseded list", classes + "a -> b: {class: [hot, heavy]}\n(a -> b)[0].class: [hot]", "", ""},
		{"unknown class with map", "user.class: entity {id: string}", "", ""},
		{"class with map from glob", "classes.entity: {shape: class}\na\n*.class: entity {id: string}", "", ""},
		{"indexed connection", classes + "a -> b\n(a -> b)[0].class: [hot, heavy]", "", ""},
		{"correct separator", classes + "a -> b: {class: [hot, heavy]}", "", ""},
		{"quoted tag", classes + "a -> b: {class: [\"hot, heavy\"]}", "", ""},
		{"missing class", classes + "a -> b: {class: [hot, external]}", "", ""},
		{"existing class", classes + "classes.\"hot, heavy\": {style.stroke: blue}\na -> b: {class: [hot, heavy]}", "", ""},
		{"variable list", classes + "vars.bad: [hot, heavy]\na -> b: {class: ${bad}}", "", ""},
		{"glob list", classes + "a -> b\n(* -> *)[*].class: [hot, heavy]", "", ""},
		{"map variable", "classes.entity: {shape: class}\nvars.template: {class: entity {id: string}}\nuser: ${template}", "", ""},
		{"explicit board map", "classes.entity: {shape: class}\nscenarios.s: {user.class: entity {id: string}}", "block containing \"id\"", "{id"},
		{"implicit generic", "Ledger: {shape: class; store(data Map<Key,Value>): void}", "Quote the whole method signature", "store("},
		{"quoted generic", "Ledger: {shape: class; \"store(data Map<Key,Value>)\": void}", "", ""},
		{"explicit arrow operator", "Ledger: {shape: class; store(data Map<-Key,Value>): void}", "", ""},
		{"ordinary property", "Ledger: {shape: class; storage: void}", "", ""},
		{"other shape", "Ledger: {store(data Map<Key,Value>): void}", "", ""},
		{"imported shape", "...@shared", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) {
				warnings = append(warnings, w)
			})
			_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tt.input), &d2compiler.CompileOptions{Context: ctx, CheckSourceWarnings: true, FS: fstest.MapFS{
				"shared.d2": {Data: []byte("classes.entity: {shape: class}\nuser.class: entity {id: string}")},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if tt.message == "" {
				if len(warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", warnings)
				}
				return
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0].Message, tt.message) {
				t.Fatalf("expected warning containing %q, got %v", tt.message, warnings)
			}
			r := warnings[0].Range
			if r.Path != "test.d2" || r.Start.Byte != strings.Index(tt.input, tt.anchor) {
				t.Errorf("unexpected warning location %s", r)
			}
		})
	}
}
