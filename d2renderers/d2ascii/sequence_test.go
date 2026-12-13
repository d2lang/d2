package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSequenceBranchCaptionsAndRoutes(t *testing.T) {
	const source = `shape: sequence-diagram
client
service
result: Outcome {
  shape: edge-group {branched: true}
  hit: Available {
    client -> service: Request
    service -> client: Return item
  }
  miss: Missing {service -> client: Return error}
}`
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	ctx := log.WithDefault(t.Context())
	board, _, err := d2lib.Compile(ctx, source, &d2lib.CompileOptions{
		Ruler: ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return d2dagrelayout.DefaultLayout, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		charset    d2ascii.Charset
		arrowLeft  string
		arrowRight string
	}{
		{charset: d2ascii.ASCII, arrowLeft: "<", arrowRight: ">"},
		{charset: d2ascii.Unicode, arrowLeft: "◀", arrowRight: "▶"},
	} {
		output, err := d2ascii.Render(ctx, board, &d2ascii.RenderOpts{Charset: tc.charset})
		if err != nil {
			t.Fatal(err)
		}
		text := string(output)
		i := strings.Index(text, "[Missing]")
		title, first := strings.Index(text, "Outcome"), strings.Index(text, "[Available]")
		if title < 0 || first <= title || i <= first || !strings.Contains(text[title:first], "\n") {
			t.Fatalf("expected separate title and guard rows in order:\n%s", text)
		}
		column := func(at int) int { return len([]rune(text[strings.LastIndex(text[:at], "\n")+1 : at])) }
		if column(first) != column(i) {
			t.Fatalf("branch guards should align:\n%s", text)
		}
		before := strings.Split(text[:i], "\n")
		sep := before[len(before)-2]
		if strings.Count(sep, "- ") < 8 {
			t.Fatalf("branch divider does not span the frame:\n%s", text)
		}
		if strings.Count(text, tc.arrowLeft) != 2 || strings.Count(text, tc.arrowRight) != 1 {
			t.Fatalf("a message lost its arrowhead:\n%s", text)
		}
	}
}
