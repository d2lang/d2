package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2elklayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestLongEdgeLabelKeepsNeighboringBoxIntact(t *testing.T) {
	const label = "To err is human, to moo bovine"
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	board, _, err := d2lib.Compile(t.Context(), `dogs -> cats -> mice: chase
replica 1 <-> replica 2
a -> b: `+label+` {
  source-arrowhead: 1
  target-arrowhead: * { shape: diamond }
}`, &d2lib.CompileOptions{Ruler: ruler, LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2elklayout.DefaultLayout, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		mode d2ascii.Charset
		wall string
	}{
		{"extended", d2ascii.Unicode, "│"},
		{"standard", d2ascii.ASCII, "|"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: tt.mode})
			if err != nil {
				t.Fatal(err)
			}
			text := string(out)
			if strings.Count(text, label) != 1 || strings.Count(text, "chase") != 2 {
				t.Fatalf("expected all three edge labels:\n%s", out)
			}
			rows := strings.Split(text, "\n")
			for i, row := range rows {
				if before, _, ok := strings.Cut(row, tt.wall+"replica 2 "+tt.wall); ok {
					want := tt.wall + strings.Repeat(" ", len("replica 2 ")) + tt.wall
					left := len([]rune(before))
					if i+1 >= len(rows) {
						t.Fatalf("missing neighboring box row:\n%s", out)
					}
					next := []rune(rows[i+1])
					if len(next) < left || !strings.HasPrefix(string(next[left:]), want) {
						t.Fatalf("edge label overwrote the neighboring box:\n%s", out)
					}
					return
				}
			}
			t.Fatalf("missing neighboring box:\n%s", out)
		})
	}
}
