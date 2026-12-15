package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequenceCrossAtActor(t *testing.T) {
	for _, tc := range []struct {
		edge        string
		left, right string
	}{
		{"API -> Client: Rejected {target-arrowhead.shape: cross}", "X", "─"},
		{"Client <- API: Rejected {source-arrowhead.shape: cross}", "X", "─"},
		{"Client -> API: Rejected {target-arrowhead.shape: cross; height: 60}", "─", "X"},
		{"API <- Client: Rejected {source-arrowhead.shape: cross; height: 60}", "─", "X"},
		{"Client <-> API: Rejected {source-arrowhead.shape: cross}", "X", "▶"},
		{"Client <-> API: Rejected {target-arrowhead.shape: cross}", "◀", "X"},
	} {
		board := compileSequence(t, "shape: sequence-diagram\nClient; API\n"+tc.edge)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			text := strings.NewReplacer("|", "│", "<", "◀", ">", "▶", "-", "─").Replace(string(out))
			if strings.Count(text, "X") != 1 || !strings.Contains(text, "1. Rejected") ||
				!strings.Contains(text, "│"+tc.left) || !strings.Contains(text, tc.right+"│") {
				t.Fatalf("wrong endpoint marks for %q:\n%s", tc.edge, out)
			}
		}
	}
}

// An explicit cross on a stop request and the worker's deletion marker
// occupy adjacent cells. A normal stop request still ends with an arrow.
func TestSequenceCrossBeforeDelete(t *testing.T) {
	const start = "shape: sequence-diagram\nAPI -> Worker.create: Launch\n"
	for _, tc := range []struct{ stop, marks string }{
		{"API -> Worker.delete: Stop", "▶X"},
		{"API -> Worker.delete: Stop {target-arrowhead.shape: cross}", "XX"},
		{"Worker.delete <- API: Stop {source-arrowhead.shape: cross}", "XX"},
	} {
		board := compileSequence(t, start+tc.stop)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			text := strings.ReplaceAll(string(out), ">", "▶")
			if !strings.Contains(text, tc.marks) {
				t.Fatalf("expected %q for %s:\n%s", tc.marks, tc.stop, text)
			}
		}
	}
}
