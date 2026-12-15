package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequenceLongRouteKeepsEndpoint(t *testing.T) {
	// Exceed the generic route walk limit in both directions. The
	// terminal can still represent the entire connection on its grid.
	payload := strings.Repeat("W", 240)
	d := compileSequence(t, "shape: sequence-diagram\nA -> B: "+payload+" {target-arrowhead: Received}\nB -> A: ACK {target-arrowhead: Confirmed}")
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		right, left := "▶", "◀"
		if mode == d2ascii.ASCII {
			right, left = ">", "<"
		}
		for _, want := range []string{payload, "Confirmed", "Received", right, left} {
			if strings.Count(string(out), want) != 1 {
				t.Fatalf("missing or duplicated %q on long route:\n%s", want, out)
			}
		}
	}
}

func TestSequenceSeparatesEndpointWords(t *testing.T) {
	d := compileSequence(t, `shape: sequence-diagram
L; M; R
M.run: Commit transaction {label.near: bottom-right}
L -> R: Before
L -> M.run: Request {source-arrowhead: Source; target-arrowhead: Target}
M.run -> L: Finish {source-arrowhead: Source; target-arrowhead: Target}
R -> L: After`)
	for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
		out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: mode})
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		if strings.Count(text, "Source") != 2 || strings.Count(text, "Target") != 2 || strings.Contains(text, "TargetSource") || strings.Contains(text, "SourceTarget") {
			t.Fatalf("endpoint labels need distinct cells:\n%s", text)
		}
	}
}
