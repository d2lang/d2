package d2format_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

func TestGridMapFormat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source, want string }{
		{"nested", `stack: {
  GRID-MAP: |
    Web Mobile Kiosk Logs
    API API API Logs
    Orders Billing Search Logs
    SQL SQL Cache Logs
  |
}
`, `stack: {
  grid-map: |
    Web     Mobile   Kiosk   Logs
    API     API      API     Logs
    Orders  Billing  Search  Logs
    SQL     SQL      Cache   Logs
  |
}
`},
		{"quoted keys and display widths", `panel.grid-map: |
  東 "a.b" 'X''s'
  aa _ "Y Z"
|
`, `panel.grid-map: |
  東  "a.b"  'X''s'
  aa  _      "Y Z"
|
`},
		{"preserve quote spelling", `grid-map: |
  "a\"b" "a\"b" _
  'x' z test
|
`, `grid-map: |
  "a\"b"  "a\"b"  _
  'x'     z       test
|
`},
		{"layout option", `stack: {
  LAYOUT: grid {
    map: |
      api api
      a cache
    |
  }
}
`, `stack: {
  layout: grid {
    map: |
      api  api
      a    cache
    |
  }
}
`},
		{"dotted layout", "rack.layout: grid\nrack.LAYOUT.map: | a    b |\n", "rack.layout: grid\nrack.layout.map: | a  b |\n"},
		{"quoted option", "layout: grid\nlayout.\"map\": | a    b |\n", "layout: grid\nlayout.\"map\": | a  b |\n"},
		{"class layout", "classes.rack.layout: grid {map: | a    b |}\n", "classes.rack.layout: grid {map: | a  b |}\n"},
		{"map names", `layout: grid {map: | a    b |}
map: | a    b |
"layout".map: | a    b |
'layout': {map: | a    b |}
classes.layout.map: | a    b |
`, `layout: grid {map: | a  b |}
map: |md a    b |
"layout".map: |md a    b |
'layout': {map: |md a    b |}
classes.layout.map: |md a    b |
`},
		{"layout variables", "vars.layout.map: | a    b |\n", "vars.layout.map: | a    b |\n"},
		{"explicit layout tag", "layout: grid {map: |md a    b |}\n", "layout: grid {map: |md a    b |}\n"},
		{"inline", "grid-map: | a     b c |\n", "grid-map: | a  b  c |\n"},
		{"malformed map", "grid-map: |\n  a    b\n  c\n|\n", "grid-map: |\n  a    b\n  c\n|\n"},
		{"other blocks", "x: | a    b |\n\"grid-map\": | c    d |\n", "x: |md a    b |\n\"grid-map\": |md c    d |\n"},
		{"user data", "vars: {grid-map: | a    b |}\nclasses: {grid-map: | a    b |}\n", "vars: {grid-map: | a    b |}\nclasses: {grid-map: |md a    b |}\n"},
		{"explicit tags", "grid-map: |md a    b |\nx: |go a   b |\n", "grid-map: |md a    b |\nx: |go a   b |\n"},
		{"escaped fence", `grid-map: |! "a|b"   x !|` + "\n", `grid-map: |! "a|b"  x !|` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.source
			for range 2 {
				ast, err := d2parser.Parse("map.d2", strings.NewReader(source), nil)
				if err != nil {
					t.Fatal(err)
				}
				got := d2format.Format(ast)
				if got != tc.want {
					t.Fatalf("wanted:\n%s\ngot:\n%s", tc.want, got)
				}
				if second := d2format.Format(ast); second != got {
					t.Fatal("formatting mutated the grid block")
				}
				source = got
			}
		})
	}
}

func TestGridMapPaddingLimit(t *testing.T) {
	t.Parallel()
	// Expanding a sparse first column with a long identifier adds a quadratic
	// amount of whitespace if each subsequent line is aligned without a budget.
	source := "grid-map: |\n  " + strings.Repeat("a", 500) + " b\n" + strings.Repeat("  _ b\n", 1000) + "|\n"
	ast, err := d2parser.Parse("map.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d2format.Format(ast); got != source {
		t.Fatalf("oversized padding expanded %d bytes to %d", len(source), len(got))
	}
}

func TestGridMapVariableRoundTrip(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"vars: {layout: |\n  a   b\n|\n}\ng: {layout: grid {map: ${layout}}}",
		"vars: {tmpl: {layout: grid; layout.map: |\n  a   b\n|\n}}\ng: {...${tmpl}}",
		"vars.cells: | a   b |\ng.layout: grid {map: ${cells}}",
		"vars.cells: | a   b |\ng.layout: grid\ng.layout.map: ${cells}",
		"vars.layout: | a   b |\ng.layout: grid\ng.layout.map: ${layout}",
	} {
		ast, err := d2parser.Parse("map.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatal(err)
		}
		formatted := d2format.Format(ast)
		if strings.Contains(formatted, "|md") || !strings.Contains(formatted, "a   b") {
			t.Fatalf("rewrote variable contents:\n%s", formatted)
		}
		for _, input := range []string{source, formatted} {
			g, _, err := d2compiler.Compile("map.d2", strings.NewReader(input), nil)
			if err != nil {
				t.Fatal(err)
			}
			if grid := g.Root.Children["g"]; grid == nil || len(grid.ChildrenArray) != 2 || len(grid.GridMap) != 2 {
				t.Fatalf("lost grid cells:\n%s", input)
			}
		}
	}
}
