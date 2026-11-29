package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestSVGLabelWarnings(t *testing.T) {
	for _, tc := range []struct {
		name, src, code, detail string
		line                    int // one-based line of the warning
	}{
		{"hover emphasis", "server.tooltip: |md Deploy **only** nightly. |", "markdown-in-hover-tooltip", "**only**", 1},
		{"hover soft break", "server.tooltip: |markdown\n  Deploy a release\n  every night.\n|", "markdown-in-hover-tooltip", `line break between "release" and "every"`, 1},
		{"hover plain Markdown", "server.tooltip: |md deploy_in_progress |", "", "", 0},
		{"untagged scalar", "server.tooltip: deploy **only** nightly", "", "", 0},
		{"untagged block", "server.tooltip: | deploy **only** nightly |", "", "", 0},
		{"positioned Markdown", "server.tooltip: |md Deploy **only** nightly. | {near: top-right}", "", "", 0},
		{"linked shape hover", "server.tooltip: |md **Tip** |\nserver.link: https://example.org", "markdown-in-hover-tooltip", "**Tip**", 1},
		{"scenario positions same tooltip", "server.tooltip: |md **Tip** |\nscenarios.callout.server.tooltip.near: top-right", "", "", 0},
		{"scenario positions different tooltip", "server.tooltip: |md **Tip** |\nscenarios.callout.server.tooltip: |md **Other** | {near: top-right}", "markdown-in-hover-tooltip", "**Tip**", 1},
		{"class supplies position", "classes: {callout: {tooltip.near: top-right}}\nserver.class: callout\nserver.tooltip: |md Deploy **only** nightly. |", "", "", 0},
		{"class supplies tooltip", "classes: {note: {tooltip: |md **Tip** |}}\nserver.class: note", "", "", 0},
		{"glob supplies tooltip", "server\n*.tooltip: |md **Tip** |", "", "", 0},
		{"linked plain", "a -> b: docs {\nlink: https://example.org\nstyle.font-color: red\n}", "linked-edge-font-color", "|md docs |", 3},
		{"scenario removes link", "a -> b: docs {link: https://example.org; style.font-color: red}\nscenarios.unlinked: {(a -> b)[0].link: null}", "", "", 0},
		{"scenario uses Markdown", "a -> b: docs {link: https://example.org; style.font-color: red}\nscenarios.rich: {(a -> b)[0]: |md docs |}", "", "", 0},
		{"scenario drops self-link", "a -> b: docs {link: https://example.org; style.font-color: red}\nscenarios.unlinked: {(a -> b)[0].link: root.scenarios.unlinked}", "", "", 0},
		{"scenario uses different color", "a -> b: docs {link: https://example.org; style.font-color: red}\nscenarios.unlinked: {(a -> b)[0]: {link: null; style.font-color: green}}", "linked-edge-font-color", "|md docs |", 1},
		{"unrelated layer's color", "a -> b: docs {link: https://example.org; style.font-color: red}\nlayers.rich: {a -> b: |md docs | {style.font-color: red}}", "linked-edge-font-color", "|md docs |", 1},
		{"rich label", "a -> b: |md docs | {link: https://example.org; style.font-color: red; style.bold: true; style.italic: true}", "", "", 0},
		{"no link", "a -> b: docs {style.font-color: red}", "", "", 0},
		{"color already blue", "a -> b: docs {link: https://example.org; style.font-color: \"#0000ff\"}", "", "", 0},
		{"color via class", "classes: {hot: {style.font-color: red}}\na -> b: docs {link: https://example.org; class: hot}", "", "", 0},
		{"color via variable", "vars: {ink: red}\na -> b: docs {link: https://example.org; style.font-color: ${ink}}", "", "", 0},
		{"self link removed", "a -> b: docs {link: root; style.font-color: red}", "", "", 0},
		{"endpoint label", "a -> b: docs {link: https://example.org; target-arrowhead: to {style.font-color: red}}", "", "", 0},
		{"bold and italic", "x -- y: Critical {\nstyle.bold: true\nstyle.italic: true\n}", "plain-label-bold-italic", "labels.d2:2:1", 3},
		{"italic and bold", "x -- y: Critical {\nstyle.italic: true\nstyle.bold: true\n}", "plain-label-bold-italic", "labels.d2:2:1", 3},
		{"normal and italic", "x -- y: Critical {style.bold: false; style.italic: true}", "", "", 0},
		{"implicit italic", "x -- y: Critical {style.bold: true}", "", "", 0},
		{"class supplies bold", "classes: {heavy: {style.bold: true}}\nx -- y: Critical {class: heavy; style.italic: true}", "", "", 0},
		{"empty label", "x -- y: {style.bold: true; style.italic: true}", "", "", 0},
		{"shape label", "x: Critical {style.bold: true; style.italic: true}", "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) {
				switch w.Code {
				case "markdown-in-hover-tooltip", "linked-edge-font-color", "plain-label-bold-italic":
					got = append(got, w)
				}
			})
			_, _, err := d2compiler.Compile("labels.d2", strings.NewReader(tc.src), &d2compiler.CompileOptions{Context: ctx, CheckSourceWarnings: true})
			if err != nil {
				t.Fatal(err)
			}
			if tc.code == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected warnings: %+v", got)
				}
			} else if len(got) != 1 || got[0].Code != tc.code || got[0].Range.Start.Line+1 != tc.line || !strings.Contains(got[0].Message, tc.detail) {
				t.Fatalf("got warnings %+v, want %s on line %d containing %q", got, tc.code, tc.line, tc.detail)
			}
		})
	}
}
