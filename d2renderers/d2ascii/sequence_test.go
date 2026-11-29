package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2renderers/d2ascii/charset"
	"github.com/d2lang/d2/lib/log"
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
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []charset.Type{charset.ASCII, charset.Unicode} {
		output, err := d2ascii.NewASCIIartist().Render(ctx, board, &d2ascii.RenderOpts{Charset: ch})
		if err != nil {
			t.Fatal(err)
		}
		text := string(output)
		i := strings.Index(text, "[Missing]")
		if !strings.Contains(text, "Outcome [Available]") || i < 0 {
			t.Fatalf("lost the frame title or guard:\n%s", text)
		}
		before := strings.Split(text[:i], "\n")
		sep := before[len(before)-2]
		if strings.Count(sep, "- ") < 8 {
			t.Fatalf("branch divider does not span the frame:\n%s", text)
		}
		if strings.Count(text, charset.New(ch).ArrowLeft()) != 2 || strings.Count(text, charset.New(ch).ArrowRight()) != 1 {
			t.Fatalf("a message lost its arrowhead:\n%s", text)
		}
	}
}
