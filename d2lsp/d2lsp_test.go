package d2lsp_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2lsp"
	"github.com/d2lang/util-go/assert"
)

func TestGetFieldRanges(t *testing.T) {
	script := `x
x.a
a.x
x -> y`
	fs := map[string]string{
		"index.d2": script,
	}
	ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, "x")
	assert.Success(t, err)
	assert.Equal(t, 3, len(ranges))
	assert.Equal(t, 0, ranges[0].Start.Line)
	assert.Equal(t, 1, ranges[1].Start.Line)
	assert.Equal(t, 3, ranges[2].Start.Line)

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, nil, "a.x")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 2, ranges[0].Start.Line)
}

func TestGetEdgeRanges(t *testing.T) {
	script := `x
x.a
a.x
x -> y
y -> z
x -> z
b: {
  x -> y
}
`
	fs := map[string]string{
		"index.d2": script,
	}
	ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, "x -> y")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 3, ranges[0].Start.Line)

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, nil, "y -> z")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 4, ranges[0].Start.Line)

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, nil, "x -> z")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 5, ranges[0].Start.Line)

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, nil, "a -> b")
	assert.Success(t, err)
	assert.Equal(t, 0, len(ranges))

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, nil, "b.(x -> y)")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 7, ranges[0].Start.Line)
}

func TestGetRangesImported(t *testing.T) {
	fs := map[string]string{
		"index.d2": `
...@ok
hi
hey: @ok
`,
		"ok.d2": `
what
lala
okay
`,
	}
	ranges, importRanges, err := d2lsp.GetRefRanges("index.d2", fs, nil, "hi")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 2, ranges[0].Start.Line)
	assert.Equal(t, 0, len(importRanges))

	ranges, importRanges, err = d2lsp.GetRefRanges("index.d2", fs, nil, "okay")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, "ok.d2", ranges[0].Path)
	assert.Equal(t, 1, len(importRanges))
	assert.Equal(t, 1, importRanges[0].Start.Line)

	ranges, importRanges, err = d2lsp.GetRefRanges("index.d2", fs, nil, "hey.okay")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, "ok.d2", ranges[0].Path)
	assert.Equal(t, 1, len(importRanges))
	assert.Equal(t, 3, importRanges[0].Start.Line)
	assert.Equal(t, 5, importRanges[0].Start.Column)

	ranges, _, err = d2lsp.GetRefRanges("ok.d2", fs, nil, "hi")
	assert.Success(t, err)
	assert.Equal(t, 0, len(ranges))

	ranges, _, err = d2lsp.GetRefRanges("ok.d2", fs, nil, "okay")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
}

func TestGetRangesBoards(t *testing.T) {
	fs := map[string]string{
		"index.d2": `
hi
layers: {
  x: {
    hello

    layers: {
      y: {
        qwer
      }
    }
  }
}
`,
	}
	ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, []string{"x"}, "hello")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, 4, ranges[0].Start.Line)

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, []string{"x"}, "hi")
	assert.Success(t, err)
	assert.Equal(t, 0, len(ranges))

	ranges, _, err = d2lsp.GetRefRanges("index.d2", fs, []string{"x", "y"}, "qwer")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))

	_, _, err = d2lsp.GetRefRanges("index.d2", fs, []string{"y"}, "hello")
	assert.Equal(t, `board "[y]" not found`, err.Error())
}

func TestGetBoardAtPosition(t *testing.T) {
	tests := []struct {
		name     string
		fs       map[string]string
		path     string
		position d2ast.Position
		want     []string
		expErr   bool
	}{
		{
			name: "cursor in layer",
			fs: map[string]string{
				"index.d2": `x
layers: {
  basic: {
    x -> y
  }
}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 3, Column: 4},
			want:     []string{"layers", "basic"},
		},
		{
			name: "cursor in nested layer",
			fs: map[string]string{
				"index.d2": `
layers: {
  outer: {
    layers: {
      inner: {
        x -> y
      }
    }
  }
}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 5, Column: 4},
			want:     []string{"layers", "outer", "layers", "inner"},
		},
		{
			name: "cursor in second sibling nested layer",
			fs: map[string]string{
				"index.d2": `
layers: {
	outer: {
		layers: {
			first: {
				a -> b
			}
			second: {
				x -> y
			}
		}
	}
}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 8, Column: 4},
			want:     []string{"layers", "outer", "layers", "second"},
		},
		{
			name: "cursor in root container",
			fs: map[string]string{
				"index.d2": `
wumbo: {
  car
}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 2, Column: 4},
			want:     nil,
		},
		{
			name: "cursor in layer container",
			fs: map[string]string{
				"index.d2": `
layers: {
	x: {
    wumbo: {
      car
    }
  }
}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 4, Column: 4},
			want:     []string{"layers", "x"},
		},
		{
			name: "cursor in scenario",
			fs: map[string]string{
				"index.d2": `
		scenarios: {
			happy: {
				x -> y
			}
		}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 3, Column: 4},
			want:     []string{"scenarios", "happy"},
		},
		{
			name: "cursor in step",
			fs: map[string]string{
				"index.d2": `
		steps: {
			first: {
				x -> y
			}
		}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 3, Column: 4},
			want:     []string{"steps", "first"},
		},
		{
			name: "cursor in broken step",
			fs: map[string]string{
				"index.d2": `
		steps: {
			first: {
				(x -> y)[]
			}
		}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 3, Column: 4},
			want:     []string{"steps", "first"},
			expErr:   true,
		},
		{
			name: "cursor outside any board",
			fs: map[string]string{
				"index.d2": `
		x -> y
		layers: {
			basic: {
				a -> b
			}
		}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 1, Column: 1},
			want:     nil,
		},
		{
			name: "cursor in empty board",
			fs: map[string]string{
				"index.d2": `
		layers: {
			basic: {
			}
		}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 3, Column: 2},
			want:     []string{"layers", "basic"},
		},
		{
			name: "cursor in between",
			fs: map[string]string{
				"index.d2": `
		layers: {
			basic: {
			}
		}`,
			},
			path:     "index.d2",
			position: d2ast.Position{Line: 2, Column: 2},
			want:     nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := d2lsp.GetBoardAtPosition(tt.fs[tt.path], tt.position)
			if tt.expErr {
				assert.True(t, err != nil)
			} else {
				assert.Success(t, err)
			}
			if tt.want == nil {
				assert.Equal(t, true, got == nil)
			} else {
				assert.Equal(t, len(tt.want), len(got))
				assert.True(t, slices.Equal(tt.want, got))
			}
		})
	}
}

func TestArrayConnectionRanges(t *testing.T) {
	const src = "Fruit -> [Apple; Pear] -> Market\n(Fruit -> Apple)[0]: local"
	fs := map[string]string{"index.d2": src}
	for key, want := range map[string][]string{
		"Fruit":                       {"Fruit", "Fruit"},
		"Apple":                       {"Apple", "Apple"},
		"Pear":                        {"Pear"},
		"Market":                      {"Market"},
		"(Fruit -> Pear)[0]":          {"Fruit -> [Apple; Pear]"},
		"(Fruit -> [Apple; Pear])[0]": {"Fruit -> [Apple; Pear]", "Fruit -> Apple"},
	} {
		ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, key)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range ranges {
			got = append(got, src[r.Start.Byte:r.End.Byte])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s ranges = %q, want %q", key, got, want)
		}
	}
}

func TestShapeArrayRanges(t *testing.T) {
	const src = "[Apple; Pear]: fruit {seed}\nApple.seed -> Pear"
	fs := map[string]string{"index.d2": src}
	for key, want := range map[string][]string{
		"Apple":      {"Apple", "Apple"},
		"Pear":       {"Pear", "Pear"},
		"Apple.seed": {"seed", "seed"},
		"Pear.seed":  {"seed"},
	} {
		ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, key)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range ranges {
			got = append(got, src[r.Start.Byte:r.End.Byte])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s ranges = %q, want %q", key, got, want)
		}
	}
	if _, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, "[Apple; Pear]"); err == nil {
		t.Error("expected an error when looking up an array of shapes")
	}
}

func TestImportedConnectionArrayRanges(t *testing.T) {
	fs := map[string]string{"index.d2": "west: @part", "part.d2": "Fruit -> [Apple; Pear]"}
	ranges, imports, err := d2lsp.GetRefRanges("index.d2", fs, nil, "west.(Fruit -> [Apple; Pear])[0]")
	assert.Success(t, err)
	assert.Equal(t, 1, len(ranges))
	assert.Equal(t, "part.d2", ranges[0].Path)
	assert.Equal(t, 1, len(imports))
	assert.Equal(t, "index.d2", imports[0].Path)
}

func TestBoardReferenceCasing(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"layers", "scenarios", "steps"} {
		fs := map[string]string{"index.d2": `layers."Deploy.US": {
  ` + kind + `.Build: {client -> server}
  ` + kind + `.build: {client -> log}
}`}
		for _, board := range [][]string{{"Deploy.US", "Build"}, {"deploy.us", "bUILD"}} {
			ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, board, "client")
			assert.Success(t, err)
			assert.Equal(t, 2, len(ranges))
			assert.Equal(t, 1, ranges[0].Start.Line)
			assert.Equal(t, 2, ranges[1].Start.Line)
		}
	}
}

func TestBoardAtPositionUsesKeySegments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{`LaYeRs: {Build: {client}}`, []string{"layers", "Build"}},
		{`layers."Deploy.US".StEpS.Build: {client}`, []string{"layers", "Deploy.US", "steps", "Build"}},
		{`scenarios: {BUILD.layers: {steps: {client}}}`, []string{"scenarios", "BUILD", "layers", "steps"}},
		{`layers.Test.service: {steps: {client}}`, []string{"layers", "Test"}},
		{`"layers": {Build: {client}}`, nil},
		{`service.layers.Build: {client}`, nil},
	} {
		pos := d2ast.Position{Column: strings.Index(tc.source, "client")}
		got, err := d2lsp.GetBoardAtPosition(tc.source, pos)
		assert.Success(t, err)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got board path %q, want %q", tc.source, got, tc.want)
		}
	}
}
