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
		"dotted variable":         "vars.cells: | a b |; g.*.style.fill: red; g.layout: grid {map: ${cells}}",
		"dotted interpolation":    "vars.cell: b; g.layout: grid {map: | a ${cell} |}; g.*.style.fill: red",
		"dotted options":          "vars.cells: | a b |; g: {layout: grid}; **.style.fill: red; g.layout: {map: ${cells}}",
		"wildcard variable":       "vars.cells: | a b |; g; h; *.*.style.fill: red; *.layout: grid {map: ${cells}}",
		"recursive wildcard":      "vars.cells: | a b |; g; **.style.fill: red; **.layout: grid {map: ${cells}}",
		"recursive flat key":      "vars.cells: | a b |; g; **.style.fill: red; **.grid-map: ${cells}",
		"recursive block":         "vars.cells: | a b |; g; **.style.fill: red; **: {grid-map: ${cells}}",
		"recursive layout block":  "vars.cell: b; g; **.style.fill: red; **: {layout: grid {map: | a ${cell} |}}",
		"recursive beside glob":   "vars.cells: | a b |; **.style.fill: red; **.grid-map: ${cells}; h; * -> g",
		"later container glob":    "vars.cells: | a b |; g.layout: grid {map: ${cells}}; g: {*.style.fill: red}",
		"glob after flat key":     "vars.cells: | a b |; g.grid-map: ${cells}; g: {*.style.fill: red}",
		"repeated layout":         "vars.cells: | a b |; g: {layout: grid {map: ${cells}}; *.style.fill: red}; g.layout: grid {map: ${cells}}",
	} {
		t.Run(name, func(t *testing.T) {
			m := compileIRTest(t, src, nil)
			g := fieldAt(m, "g").Map()
			if names := gridAreaNames(g); !slices.Equal(names, []string{"a", "b"}) {
				t.Fatalf("unexpected children %v", names)
			}
			if fieldAt(m, "a") != nil || fieldAt(g, "layout", "a") != nil || fieldAt(g, "a", "layout") != nil {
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
			if fieldAt(g, "b", "b") != nil {
				t.Fatal("a cell of the grid became a grid too")
			}
		})
	}
}

func TestLayoutGridMapBoards(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"g.layout: grid {map: ${cells}}; g.*.style.fill: red; scenarios: {s: {z}}",
		"g.layout: grid {map: ${cells}}; g.*.style.fill: red; scenarios: {r: {z}; s: {vars.cells: | b |}}",
		"g.layout: grid {map: ${cells}}; *.*.style.fill: blue; scenarios: {s: {g.*.style.fill: red}}",
		"g.layout: grid {map: ${cells}}; *.*.style.fill: blue; scenarios: {s: {g: {*.style.fill: red}}}",
		"g; **.layout: grid {map: ${cells}}; g.*.style.fill: red; scenarios: {s: {z}}",
	} {
		for _, kind := range []string{"scenarios", "steps"} {
			m := compileIRTest(t, "vars.cells: | a b |; "+strings.Replace(src, "scenarios", kind, 1), nil)
			assertLazyGlobScalar(t, fieldAt(m, kind, "s").Map(), "red", "g", "b", "style", "fill")
		}
	}
}

// The importer can supply the names of cells and other shapes of an imported
// container. The globs of the file already applied and must not crash on them.
func TestImportedGlobsBesideLateShapes(t *testing.T) {
	t.Parallel()
	for _, racks := range []string{
		"**.style.fill: red; rack: {grid-map: | ${name} west |}",
		"rack: {*.style.fill: red; layout: grid {map: | west ${name} |}}",
		"**.style.fill: red; rack: {west; ...${shapes}}",
		"rack: {*.style.fill: red; west; ...${shapes}}",
		"rack: {west; * -> hub; ...${shapes}}",
		"rack: {*.style.fill: red; west; east: {hub; ...${shapes}}}; *: {}",
	} {
		files := fstest.MapFS{"racks.d2": {Data: []byte(racks)}, "hall.d2": {Data: []byte("site: @racks")}}
		for _, src := range []string{"site: @racks", "site: {...@racks}", "...@hall"} {
			m := compileIRTest(t, "vars: {name: east; shapes: {east}}; "+src, files)
			for _, name := range []string{"east", "west"} {
				if fieldAt(m, "site", "rack", name) == nil {
					t.Errorf("%s with %s: missing %s", src, racks, name)
				}
			}
		}
	}
}

func TestLayoutGridMapImports(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"wide.d2":   {Data: []byte("vars.cell: b; layout: grid {map: | a ${cell} |}")},
		"cells.d2":  {Data: []byte("map: | a b |")},
		"shared.d2": {Data: []byte("wide: grid {map: | a b |}")},
		"box.d2":    {Data: []byte("g.layout: @wide.layout")},
	}
	for _, src := range []string{
		"g.layout: @wide.layout",
		"g: {layout: @wide.layout}",
		"g.layout: grid {...@cells}",
		"g.layout: @shared.wide",
		"g; *.layout: @wide.layout",
		"...@box",
		"vars.wide: @wide.layout; g.layout: ${wide}",
		"vars.shared: @shared; g.layout: ${shared.wide}; g.layout.gap: 5",
		"vars.cells: @cells; g.layout: grid {...${cells}}",
	} {
		g := fieldAt(compileIRTest(t, src+"; *.*.style.fill: red", files), "g").Map()
		if names := gridAreaNames(g); !slices.Equal(names, []string{"a", "b"}) {
			t.Fatalf("%s: unexpected children %v", src, names)
		}
		assertLazyGlobScalar(t, g, "red", "b", "style", "fill")
	}
	// Neither a later option nor a repeated mode restores a deleted cell.
	for _, src := range []string{
		"g.layout: @wide.layout; g.a: null; g.layout: {gap: 5}",
		"g.layout.map: | a b |; g.a: null; g.layout: grid",
	} {
		if names := gridAreaNames(fieldAt(compileIRTest(t, src, files), "g").Map()); !slices.Equal(names, []string{"b"}) {
			t.Fatalf("%s: unexpected children %v", src, names)
		}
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

func TestGridMapOverrides(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"glob before":      "*.layout: grid {map: | a b |}; p.layout: grid {map: | x y |}",
		"glob after":       "p.layout: grid {map: | x y |}; *.layout: grid {map: | a b |}",
		"auto before":      "p: {layout: auto; x; y}; *.layout: grid {map: | a b |}",
		"auto after":       "*.layout: grid {map: | a b |}; p: {layout: auto; x; y}",
		"style glob":       "*.layout: grid {map: | a b |}; *.*.style.fill: red; p.layout: grid {map: | x y |}",
		"flat":             "*.grid-map: | a b |; p.grid-map: | x y |",
		"flat over scoped": "*.layout: grid {map: | a b |}; p.grid-map: | x y |",
		"scoped over flat": "*.grid-map: | a b |; p.layout: grid {map: | x y |}",
		"class auto":       "classes.base.layout: auto; *.layout: grid {map: | a b |}; p: {class: base; x; y}",
		"flat auto":        "*.grid-map: | a b |; p: {layout: auto; x; y}",
		"common cell":      "*.layout: grid {map: | x b |}; p.layout.map: | x y |",
		"template":         "vars.opt: grid {map: | x y |}; *.layout: grid {map: | x b |}; p.layout: ${opt}",
		"written twice":    "p.layout: grid {map: | a b |}; p.layout.map: | x y |",
		"clear":            "*.layout: grid {map: | a b |}; p: {layout.map: null; x; y}",
		"variable":         "vars.layout: {layout: grid {map: | x y |}}; p: ${layout}",
		"board":            "layers.layout: {layout: grid {map: | x y |}}",
	} {
		t.Run(name, func(t *testing.T) {
			m := compileIRTest(t, src, nil)
			p := fieldAt(m, "p")
			if name == "board" {
				p = fieldAt(m, "layers", "layout")
			}
			if got := gridAreaNames(p.Map()); !slices.Equal(got, []string{"x", "y"}) {
				t.Fatalf("unexpected remaining children %v", got)
			}
		})
	}
}

func TestGridMapPreservesIndependentChildren(t *testing.T) {
	t.Parallel()
	m := compileIRTest(t, `*.layout: grid {map: | a b c d e |}
p: {
	a
	b: explicit
	c -> d
	layout: auto
}`, nil)
	p := fieldAt(m, "p").Map()
	if got := gridAreaNames(p); !slices.Equal(got, []string{"a", "b", "c", "d"}) || len(p.Edges) != 1 {
		t.Fatalf("independent children or connection lost: %v, %d edges", got, len(p.Edges))
	}
}

func TestGridMapInvalidDefaults(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"| _ |", "| a _ a |", "{}", "invalid"} {
		for _, src := range []string{
			"*.grid-map: " + value + "; p: {layout: auto; x; y}",
			"p.layout: grid {map: | x y |}; *.grid-map: " + value,
			"*.layout: grid {map: " + value + "}; p.grid-map: | x y |",
		} {
			m := fieldAt(compileIRTest(t, src, nil), "p").Map()
			if got := gridAreaNames(m); !slices.Equal(got, []string{"x", "y"}) {
				t.Fatalf("%s: got cells %v", src, got)
			}
			if strings.HasPrefix(src, "*.layout") {
				if fieldAt(m, "layout", "map") != nil {
					t.Fatalf("%s: kept invalid layout.map", src)
				}
			} else if fieldAt(m, "grid-map") != nil {
				t.Fatalf("%s: kept invalid grid-map", src)
			}
		}
		// Let the graph compiler diagnose malformed maps that actually win.
		for _, src := range []string{
			"*.grid-map: " + value + "; p.x",
			"*.grid-map: | a b |; p.layout: auto; p.grid-map: " + value,
			"*.layout: grid {map: | x y |}; p.grid-map: " + value,
			"p.layout: grid {map: | x y |}; p.grid-map: " + value,
		} {
			if fieldAt(compileIRTest(t, src, nil), "p", "grid-map") == nil {
				t.Fatalf("%s: discarded active grid-map", src)
			}
		}
	}
}

func TestGridMapWildcardEndpoints(t *testing.T) {
	t.Parallel()
	const grid = "*.layout: grid {map: | a b |}; p: {layout: auto; x; y}; "
	for _, edges := range []string{"p.* -> p.*", "p.* -> q; q.layout: auto", "q -> p.*; q.layout: auto"} {
		m := compileIRTest(t, grid+edges, nil)
		p := fieldAt(m, "p").Map()
		if got := gridAreaNames(p); !slices.Equal(got, []string{"x", "y"}) || len(p.Edges)+len(m.Edges) != 2 {
			t.Fatalf("%s: got cells %v, %d edges", edges, got, len(p.Edges)+len(m.Edges))
		}
	}
	// The literal side of a wildcard edge still declares its endpoint.
	p := fieldAt(compileIRTest(t, grid+"p.a -> p.*", nil), "p").Map()
	if fieldAt(p, "a") == nil || fieldAt(p, "b") != nil || len(p.Edges) != 2 {
		t.Fatal("expected links from a to x and y only")
	}
}
func TestGridClearedMapOrder(t *testing.T) {
	t.Parallel()
	const defaults = "*.layout: grid {map: | db logs api |}\n"
	const header = "vars.tmpl: {API; Cache; DB; Logs}\n"
	files := fstest.MapFS{"cells.d2": {Data: []byte("API; Cache; DB; Logs")}, "links.d2": {Data: []byte("API -> DB; Logs")}}
	for _, body := range []string{
		"API; Cache; DB; Logs",
		"API -> DB -> Logs; Cache",
		"Cache; API -> DB; Logs",
		"API; Cache -> DB; Logs",
		"API -> Cache; DB -> Logs",
		"API: A; Cache; DB: B; Logs",
		"API.style.fill: red; Cache; DB; Logs",
		"Cache; API -> *; DB; Logs",
		"Cache; * -> DB; API; Logs",
		"API: {worker}; API.worker -> DB; Cache; Logs",
		"...${tmpl}",
		"First; ...${tmpl}; Last",
		"...@cells",
		"First; ...@links; Last",
	} {
		t.Run(body, func(t *testing.T) {
			local := "p: {layout: grid {map: null; columns: 2}; " + body + "}\n"
			names := func(src string) []string {
				m := compileIRTest(t, header+src, files)
				return gridAreaNames(fieldAt(m, "p").Map())
			}
			want := names(local)
			for _, src := range []string{defaults + local, local + defaults} {
				if got := names(src); !slices.Equal(got, want) {
					t.Errorf("%s: got %v, want %v", src, got, want)
				}
			}
		})
	}
}
func TestGridReplacedMapSpelling(t *testing.T) {
	for _, src := range []string{
		"*.layout: grid {map: | api db |}; p.layout: grid {map: | API DB |}",
		"*.layout: grid {map: | db api |}; p.layout: grid {map: | API DB |}",
		"p.layout: grid {map: | db api |}; p.layout.map: | API DB |",
		"*.layout: grid {map: | db api |}; p.grid-map: | API DB |",
	} {
		m := compileIRTest(t, src, nil)
		if names := gridAreaNames(fieldAt(m, "p").Map()); !slices.Equal(names, []string{"API", "DB"}) {
			t.Errorf("%s: got %v", src, names)
		}
	}
}
