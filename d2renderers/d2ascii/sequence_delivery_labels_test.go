package d2ascii_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequencePipelineKeepsDeliveryLabels(t *testing.T) {
	for _, tc := range []struct {
		pair, end, first, second string
	}{
		{"API -> Client", "target", "10:01", "10:02"},
		{"API -> Client", "target", "税 25%", "承認 42"},
		{"Client <- API", "source", "10:01", "10:02"},
		{"Client -> API", "target", "25% tax", "ID 42"},
		{"API <- Client", "source", "25% tax", "ID 42"},
	} {
		source := fmt.Sprintf(`shape: sequence-diagram
Client; API
%[1]s: Part A {height: 120; vertical-gap: -50; %[2]s-arrowhead: %[3]s}
%[1]s: Part B {height: 120; %[2]s-arrowhead: %[4]s}`, tc.pair, tc.end, tc.first, tc.second)
		board := compileSequence(t, source)
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode})
			if err != nil {
				t.Fatal(err)
			}
			text := strings.NewReplacer(">", "▶", "<", "◀").Replace(string(out))
			if strings.Count(text, "▶")+strings.Count(text, "◀") != 2 {
				t.Fatalf("missing delivery arrow for %s:\n%s", tc.pair, out)
			}
			for _, want := range []string{"1. Part A", "2. Part B", tc.first, tc.second} {
				if strings.Count(text, want) != 1 {
					t.Fatalf("missing delivery text %q for %s:\n%s", want, tc.pair, out)
				}
			}
		}
	}
}
