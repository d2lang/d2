package d2ir

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
)

func gridAreaNames(m *Map) []string {
	var names []string
	for _, f := range m.Fields {
		if d2ast.Keyword(f.Name) == "" {
			names = append(names, f.Name.ScalarString())
		}
	}
	return names
}

func TestGridMapDeclaresChildren(t *testing.T) {
	const src = `*.style.fill: blue
grid-map: |
  api    API    _
  cache  db    "grid-map"
|
api: Gateway
cache.style.fill: green
api -> db: lookup
*.style.stroke: black`
	ast, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	count := len(ast.Nodes)
	for range 2 {
		m, _, err := Compile(ast, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(ast.Nodes) != count {
			t.Fatal("grid-map expansion changed the parsed source")
		}
		if names := gridAreaNames(m); !slices.Equal(names, []string{"api", "cache", "db", "grid-map"}) {
			t.Fatalf("unexpected grid children %v", names)
		}
		if len(m.Edges) != 1 || fieldAt(m, "api").Primary().Value.ScalarString() != "Gateway" {
			t.Fatal("grid area did not merge with an explicit label or edge")
		}
		for _, f := range m.Fields {
			if d2ast.Keyword(f.Name) != "" {
				continue
			}
			want := "blue"
			if f.Name.ScalarString() == "cache" {
				want = "green"
			}
			for k, v := range map[string]string{"fill": want, "stroke": "black"} {
				got := fieldAt(f.Map(), "style", k)
				if got == nil || got.Primary().Value.ScalarString() != v {
					t.Fatalf("%s.style.%s = %v, want %s", f.Name.ScalarString(), k, got, v)
				}
			}
		}
	}
}

func TestGridMapScopes(t *testing.T) {
	for name, src := range map[string]string{
		"nested":                           "g: {*.style.fill: red\n grid-map: |\n a b\n |\n}",
		"dotted":                           "g.*.style.fill: red\ng.grid-map: |\n a b\n|",
		"glob first":                       "*.grid-map: |\n a b\n|\ng; h\n*.*.style.fill: red",
		"interpolation":                    "vars: {cell: b}\ng: {grid-map: |\n a ${cell}\n |\n *.style.fill: red}",
		"forward spread":                   "g: { ...${tmpl}; *.style.fill: red }\nvars: {tmpl: {grid-map: |\n a b\n |\n}}",
		"wildcard":                         "g; h\n*.grid-map: |\n a b\n|\n*.*.style.fill: red",
		"spread":                           "vars: {tmpl: {grid-map: |\n a b\n |\n}}\ng: { ...${tmpl}; *.style.fill: red }",
		"spread with earlier declarations": "g.a: custom\nvars: {tmpl: {grid-map: |\n a b\n |\n}}\ng: { ...${tmpl}; *.style.fill: red }",
		"variable":                         "vars: {layout: |\n a b\n |\n}\ng: { grid-map: ${layout}; *.style.fill: red }",
	} {
		t.Run(name, func(t *testing.T) {
			m := compileIRTest(t, src, nil)
			g := fieldAt(m, "g").Map()
			if names := gridAreaNames(g); !slices.Equal(names, []string{"a", "b"}) {
				t.Fatalf("unexpected children %v", names)
			}
			assertLazyGlobScalar(t, g, "red", "b", "style", "fill")
			primary := 0
			for _, ref := range fieldAt(g, "b").References {
				if ref.Primary() {
					primary++
				}
			}
			if primary != 1 {
				t.Fatalf("b has %d declarations, want one", primary)
			}
			if fieldAt(m, "a") != nil || fieldAt(m, "b") != nil {
				t.Fatal("nested grid leaked children at root")
			}
		})
	}
}

func TestGridMapInheritedBoards(t *testing.T) {
	m := compileIRTest(t, `grid-map: |
  a b
|
a: first
a -> b
steps: {
  swap: {
    grid-map: |
      b a
    |
  }
  more: {
    grid-map: |
      b a c
    |
  }
}`, nil)
	for name, want := range map[string]string{"swap": "b a", "more": "b a c"} {
		sub := fieldAt(m, "steps", name).Map()
		if got := fieldAt(sub, "grid-map").Primary().Value.ScalarString(); got != want {
			t.Fatalf("step %s inherited wrong layout key %q", name, got)
		}
		if len(sub.Edges) != 1 || fieldAt(sub, "a").Primary().Value.ScalarString() != "first" || len(gridAreaNames(sub)) != len(strings.Fields(want)) {
			t.Fatalf("step %s failed to preserve children and links", name)
		}
	}
	if fieldAt(m, "c") != nil || fieldAt(m, "grid-map").Primary().Value.ScalarString() != "a b" {
		t.Fatal("step mutated root grid")
	}
}

func TestGridMapGlobBudget(t *testing.T) {
	for _, placement := range []string{"grid-map: | a b c d e f g h i j k l m n o p |", "layout: grid {map: | a b c d e f g h i j k l m n o p |}", "layout: ${setting}"} {
		ast, err := d2parser.Parse("test.d2", strings.NewReader("vars.setting: grid {map: | a b c d e f g h i j k l m n o p |}\none; two\n*."+placement), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = Compile(ast, &CompileOptions{MaxGlobExpansion: 20})
		if err == nil || !strings.Contains(err.Error(), "glob expansion exceeds limit") {
			t.Fatalf("expected child declaration for %s to consume glob budget, got %v", placement, err)
		}
	}
}

func TestGridMapScopeBoundaries(t *testing.T) {
	m := compileIRTest(t, `classes.layout.grid-map: | a b |
vars.grid-map: | a b |
"grid-map": | a b |
g.grid-map: | a a b |
g.b: null`, nil)
	for _, scope := range []*Map{m, fieldAt(m, "classes", "layout").Map(), fieldAt(m, "vars").Map()} {
		if fieldAt(scope, "a") != nil || fieldAt(scope, "b") != nil {
			t.Fatal("layout declarations escaped into an unrelated scope")
		}
	}
	if fieldAt(m, "g", "a") == nil || fieldAt(m, "g", "b") != nil {
		t.Fatal("deleting an area should remove its object")
	}
}

func TestGridMapBoundDeclarations(t *testing.T) {
	m := compileIRTest(t, `vars.cells: | a b |
x.grid-map: ${cells}
x.b: null
y: @template
z: @template`, fstest.MapFS{"template.d2": {Data: []byte("grid-map: ${cells}")}})
	if fieldAt(m, "x", "a") == nil || fieldAt(m, "x", "b") != nil {
		t.Fatal("resolving a variable should not recreate a deleted cell")
	}
	for _, name := range []string{"y", "z"} {
		if names := gridAreaNames(fieldAt(m, name).Map()); !slices.Equal(names, []string{"a", "b"}) {
			t.Fatalf("grid in imported template %s has children %v", name, names)
		}
	}
}

func TestLayoutGridMapScopes(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"nested":                  "g: {*.style.fill: red; layout: grid {map: | a b |}}",
		"dotted":                  "g.*.style.fill: red; g.layout: grid; g.LAYOUT.MAP: | a b |",
		"interpolation":           "vars.cell: b; g: {layout: grid {map: | a ${cell} |}; *.style.fill: red}",
		"glob":                    "*.layout: grid {map: | a b |}; g; h; *.*.style.fill: red",
		"spread":                  "g: {...${tmpl}; *.style.fill: red}; vars.tmpl: {layout: grid {map: | a b |}}",
		"variable":                "vars.cells: | a b |; g: {layout: grid {map: ${cells}}; *.style.fill: red}",
		"mixed variable":          "vars.setting: grid {map: | a b |}; g: {layout: ${setting}; layout.gap: 5; *.style.fill: red}",
		"glob variable":           "vars.setting: grid {map: | a b |}; *.layout: ${setting}; g; *.*.style.fill: red",
		"variable options spread": "vars.setting: {map: | a b |}; g: {layout: grid {...${setting}}; *.style.fill: red}",
		"full layout variable":    "vars.setting: grid {map: | a b |}; g: {layout: ${setting}; *.style.fill: red}",
	} {
		t.Run(name, func(t *testing.T) {
			m := compileIRTest(t, src, nil)
			g := fieldAt(m, "g").Map()
			if names := gridAreaNames(g); !slices.Equal(names, []string{"a", "b"}) {
				t.Fatalf("unexpected children %v", names)
			}
			if fieldAt(m, "a") != nil || fieldAt(g, "layout", "a") != nil {
				t.Fatal("grid-map children escaped their container")
			}
			assertLazyGlobScalar(t, g, "red", "b", "style", "fill")
			n := 0
			for _, ref := range fieldAt(g, "b").References {
				if ref.Primary() {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("b has %d declarations, want one", n)
			}
		})
	}
}

func TestLayoutGridMapInheritance(t *testing.T) {
	t.Parallel()
	m := compileIRTest(t, `
vars.cells: | a b |
classes.tiles.layout: grid {map: | x y |}
"layout".map: | p q |
legacy.grid-map: | a b |
rack: @base
rack.b: null
steps: {add: {rack.layout.map: | a c |}}
*: {&layout: grid; style.fill: red}
`, fstest.MapFS{"base.d2": {Data: []byte("layout: grid {map: ${cells}}")}})
	for _, name := range []string{"rack", "legacy"} {
		assertLazyGlobScalar(t, m, "red", name, "style", "fill")
	}
	if got := gridAreaNames(fieldAt(m, "rack").Map()); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("resolved map recreated a deleted child or leaked a step: %v", got)
	}
	if got := gridAreaNames(fieldAt(m, "steps", "add", "rack").Map()); !slices.Equal(got, []string{"a", "c"}) {
		t.Fatalf("step lost the imported cell or the new cell: %v", got)
	}
	if fieldAt(m, "classes", "tiles", "x") != nil || fieldAt(m, "p") != nil {
		t.Fatal("expanded cells outside a layout declaration")
	}
}
