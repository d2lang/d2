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
		{"implicit class array separator", classes + "a -> b: {class: [hot, heavy]}", "[hot; heavy]", ","},
		{"indexed connection", classes + "a -> b\n(a -> b)[0].class: [hot, heavy]", "[hot; heavy]", ","},
		{"correct separator", classes + "a -> b: {class: [hot; heavy]}", "", ""},
		{"quoted tag", classes + "a -> b: {class: [\"hot, heavy\"]}", "", ""},
		{"missing class", classes + "a -> b: {class: [hot, external]}", "", ""},
		{"existing class", classes + "classes.\"hot, heavy\": {style.stroke: blue}\na -> b: {class: [hot, heavy]}", "", ""},
		{"variable list", classes + "vars.bad: [hot, heavy]\na -> b: {class: ${bad}}", "", ""},
		{"glob list", classes + "a -> b\n(* -> *)[*].class: [hot, heavy]", "", ""},
		{"map variable", "classes.entity: {shape: class}\nvars.template: {class: entity {id: string}}\nuser: ${template}", "", ""},
		{"explicit board map", "classes.entity: {shape: class}\nscenarios.s: {user.class: entity {id: string}}", "block containing \"id\"", "{id"},
		{"quoted generic", "Ledger: {shape: class; \"store(data Map<Key,Value>)\": void}", "", ""},
		{"explicit arrow operator", "Ledger: {shape: class; store(data Map<-Key,Value>): void}", "", ""},
		{"ordinary property", "Ledger: {shape: class; storage: void}", "", ""},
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

func TestUnicodeConnectionClassSeparatorLocation(t *testing.T) {
	const src = "classes: {濃: {style.stroke: red}; 薄: {style.stroke: green}}\na -> b: {class: [濃, 薄]}"
	for _, pos := range []struct {
		utf16  bool
		column int
	}{{false, 20}, {true, 18}} {
		var warnings []d2ast.Error
		ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
		_, _, err := d2compiler.Compile("unicode.d2", strings.NewReader(src), &d2compiler.CompileOptions{
			Context: ctx, UTF16Pos: pos.utf16, CheckSourceWarnings: true,
		})
		if err != nil || len(warnings) != 1 {
			t.Fatalf("UTF16=%v warnings=%v err=%v", pos.utf16, warnings, err)
		}
		r := warnings[0].Range
		if r.Start.Line != 1 || r.Start.Column != pos.column || r.End.Column != pos.column+1 {
			t.Errorf("UTF16=%v unexpected range %s–%s", pos.utf16, r.Start, r.End)
		}
	}
}

func TestUnquotedGenericMethod(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"Ledger: {shape: class; store(data Map<Key,Value>): void}",
		"Ledger: {store(data Map<Key,Value>): void}",
	} {
		compileImplicitErr(t, src, "quote the key")
	}
}
