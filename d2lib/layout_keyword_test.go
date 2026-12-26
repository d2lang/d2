package d2lib

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
)

func TestLayoutKeywordEngine(t *testing.T) {
	for _, source := range []string{
		"layout: hierarchical; a -> b",
		"box: {shape: package; layout: orthogonal; a -> b}",
		"a -> b; scenarios.tree.layout: hierarchical",
		"layout: grid; a: {layout: hierarchical; b -> c}; d",
	} {
		t.Run(source, func(t *testing.T) {
			requested := false
			opts := &CompileOptions{LayoutResolver: func(engine string) (d2graph.LayoutGraph, error) {
				if engine != "tala" {
					t.Fatalf("requested engine %q", engine)
				}
				requested = true
				return d2talalayout.DefaultLayout, nil
			}}
			if _, _, err := Compile(t.Context(), source, opts); err != nil {
				t.Fatal(err)
			}
			if !requested {
				t.Fatal("forced placement should select TALA")
			}
		})
	}
	for engine, want := range map[string]string{
		"DaGrE": "dagre is deprecated, use tala instead",
		"elk":   "elk is deprecated, use tala instead",
	} {
		_, _, err := Compile(t.Context(), "layout: orthogonal; a -> b", &CompileOptions{Layout: &engine})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("expected engine conflict for %s, got %v", engine, err)
		}
	}
}

func TestLayoutKeywordGrid(t *testing.T) {
	for _, tc := range []struct {
		source string
		row    bool
	}{
		{"layout: grid", true},
		{"layout: grid {columns: 2; rows: 2}", true},
		{"layout: grid {columns: 2; flow: column}", false},
	} {
		t.Run(tc.source, func(t *testing.T) {
			_, g, err := Compile(t.Context(), tc.source+"; a; b; c; d", &CompileOptions{
				LayoutFunc: d2talalayout.DefaultLayout,
				Layout:     new("tala"),
			})
			if err != nil {
				t.Fatal(err)
			}
			a, b, c := g.Objects[0].Center(), g.Objects[1].Center(), g.Objects[2].Center()
			if !tc.row {
				b, c = c, b
			}
			if b.X <= a.X || c.Y <= a.Y || a.Y != b.Y || a.X != c.X {
				t.Errorf("unexpected centers for %q: %v %v %v", tc.source, a, b, c)
			}
		})
	}
}

func TestLayoutKeywordBoardReuse(t *testing.T) {
	// A change of layout is geometric even if every shape is unchanged.
	// The recolored scenario should still reuse the original geometry.
	src := `
frame: {style.fill: blue; a -> b -> c; a -> d -> c}
scenarios: {
  recolor: {frame.style.fill: red}
  ranked: {frame.layout: hierarchical}
  unranked: {frame.layout: orthogonal}
  board: {layout: hierarchical}
}
`
	calls := 0
	opts := &CompileOptions{
		LayoutReuse: true,
		LayoutResolver: func(engine string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				calls++
				return d2talalayout.DefaultLayout(ctx, g)
			}, nil
		},
	}
	got, _, err := Compile(t.Context(), src, opts)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Fatalf("got %d layout calls, wanted one base and three forced placements", calls)
	}
	want, _, err := Compile(t.Context(), src, &CompileOptions{LayoutFunc: d2talalayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	assertExactDiagramAndSVG(t, got, want)
}
