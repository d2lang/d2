package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestConnectionDeclarationWarnings(t *testing.T) {
	const labeled = "a -> b: send\nb -> c: ack\n"
	const glob = "* -> *: {style.font-size: 28}"
	const second = "a -> b: {style: {font-color: red}}"
	for _, tt := range []struct {
		name, input, anchor, count, selector string
	}{
		{"edge glob", labeled + glob, "* -> *", "6 unlabeled connections", "(* -> *)[*]"},
		{"parallel", labeled + second, second, "an unlabeled connection", "(a -> b)[0]"},
		{"array label", "a -> [b; c]: send\n" + second, second, "an unlabeled connection", "(a -> b)[0]"},
		{"array style", "a -> [b; c]: send\na -> [b; c]: {style.font-size: 28}", "a -> [b; c]: {", "2 unlabeled connections", ""},
		{"array override", "a -> [b; c]: send\n(a -> [b; c])[0].style.font-size: 28", "", "", ""},
		{"nested", "box: {a -> b: send; " + second + "}", second, "an unlabeled connection", "(a -> b)[0]"},
		{"reversed prior", "b <- a: send\n" + second, second, "an unlabeled connection", "(a -> b)[0]"},
		{"connection label field", "a -> b: {label: send}\n" + second, second, "an unlabeled connection", "(a -> b)[0]"},
		{"indexed prior label", "a -> b\n(a -> b)[0].label: send\n" + second, second, "an unlabeled connection", "(a -> b)[0]"},
		{"ambiguous index", "a -> b: one\na -> b: two\n" + second, second, "an unlabeled connection", ""},
		{"self-loop could match index glob", labeled + "a -> a\n" + glob, "* -> *", "6 unlabeled connections", ""},
		{"index selector", labeled + "(* -> *)[*].style.font-size: 28", "", "", ""},
		{"explicit parallel", labeled + "a -> b", "", "", ""},
		{"no labeled prior", "a -> b\n" + second, "", "", ""},
		{"unrelated prior", "c -> d: send\n" + second, "", "", ""},
		{"label authored after", "a -> b\n" + second + "\n(a -> b)[0].label: send", "", "", ""},
		{"creation before prior", glob + "\n" + labeled, "", "", ""},
		{"later use", labeled + glob + "\n(a -> b)[1].tooltip: intended", "", "", ""},
		{"later label", labeled + second + "\n(a -> b)[1].label: intentional", "", "", ""},
		{"later arrowhead label", labeled + second + "\n(a -> b)[1].target-arrowhead.label: target", "", "", ""},
		{"later deletion", labeled + glob + "\n(a -> b)[1]: null", "", "", ""},
		{"labeled declaration", labeled + "a -> b: another {style.font-color: red}", "", "", ""},
		{"mixed visible styles", labeled + "* -> *: {style: {font-size: 18; stroke: red}}", "", "", ""},
		{"class style", "classes.big.style.font-size: 28\n" + labeled + "a -> b: {class: big}", "", "", ""},
		{"sequence messages", "layout: sequence\n" + labeled + second, "", "", ""},
		{"nested sequence", "seq: {layout: sequence; a -> b: send; " + second + "}", "", "", ""},
		{"inherited declaration", labeled + second + "\nscenarios: {later: {c -> a}}", second, "an unlabeled connection", "(a -> b)[0]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) {
				if w.Code == "text-style-creates-connections" {
					warnings = append(warnings, w)
				}
			})
			_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tt.input), &d2compiler.CompileOptions{Context: ctx, CheckSourceWarnings: true})
			if err != nil {
				t.Fatal(err)
			}
			if tt.anchor == "" {
				if len(warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", warnings)
				}
				return
			}
			if len(warnings) != 1 {
				t.Fatalf("want one warning, got %v", warnings)
			}
			w := warnings[0]
			if w.Range.Path != "test.d2" || w.Range.Start.Byte != strings.Index(tt.input, tt.anchor) || !strings.Contains(w.Message, tt.count) {
				t.Fatalf("wrong warning: %+v", w)
			}
			if tt.selector != "" && !strings.Contains(w.Message, tt.selector) || tt.selector == "" && strings.Contains(w.Message, "use ") {
				t.Errorf("wrong selector recommendation: %s", w.Message)
			}
		})
	}
}
