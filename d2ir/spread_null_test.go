package d2ir

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/util-go/assert"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
)

func TestNullSuppliedByMapSpread(t *testing.T) {
	for _, tc := range []struct{ name, template, body string }{
		{"delete color", "node.style.fill: null", "node.style.fill: red; node.style.stroke: green; ...${t}"},
		{"remove empty style", "node.style.fill: null", "node.style.fill: red; ...${t}"},
		{"remove absent color", "node.style.fill: null", "...${t}"},
		{"later color", "node.style.fill: null", "node.style.fill: red; ...${t}; node.style.fill: blue"},
		{"later spread", "node: null", "node.old; ...${t}; ...${fresh}"},
		{"drop old children", "node: null", "node: old {a; b}; ...${t}; node.c"},
		{"bare recreation", "node: null", "node: old; middle; ...${t}; last; node"},
		{"recreate within template", "node: null; node: next {c}", "node: old {a; b}; ...${t}"},
		{"recreate child within template", "node: null; node.new", "node: old {a; b}; ...${t}"},
		{"nested use", "node: null", "node.old; ...${indirect}; node.later"},
		{"repeated use", "node: null", "node.old; ...${t}; node.middle; ...${t}; node.last"},
		{"multiple deletions", "node.a: null; node: null", "node: old {a; b}; ...${t}; node.a: new"},
		{"template null and revival", "node: null; node.new; node.style.fill: null", "node: old {a; b}; ...${t}; node.later"},
		{"remove connected endpoint", "node: null", "node -> other; ...${t}"},
		{"reuse the same edge template", "node: null", "...${edge}; ...${t}; ...${edge}"},
		{"delete then reconnect", "node: null", "node -> other; ...${t}; node -> next"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := "vars: {t: {" + tc.template + "}; fresh: {node.current: new}; edge: {node -> other}; indirect: {...${t}}}\n"
			inline := strings.NewReplacer("...${t}", tc.template, "...${indirect}", tc.template, "...${edge}", "node -> other").Replace(tc.body)
			assert.String(t, compileIndexTestSource(t, vars+inline).String(), compileIndexTestSource(t, vars+tc.body).String())
		})
	}
}

func TestImportedTemplateNull(t *testing.T) {
	const source = `vars: {outside: {node.style.fill: red; node.style.stroke: blue}}
first: @library
cached: @library
...@library
steps: {inherit: {next}}`
	for _, tc := range []struct{ name, library, fill string }{
		{"caller spread before deletion", "...${outside}; ...${del}", ""},
		{"caller spread after deletion", "...${del}; ...${outside}", "red"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ast, err := d2parser.Parse("main.d2", strings.NewReader(source), nil)
			if err != nil {
				t.Fatal(err)
			}
			library := "vars: {del: {node.style.fill: null}}\n" + tc.library
			root, _, err := Compile(ast, &CompileOptions{FS: fstest.MapFS{"library.d2": {Data: []byte(library)}}})
			if err != nil {
				t.Fatal(err)
			}
			for _, scope := range []string{"", "first.", "cached.", "steps.inherit.", "steps.inherit.first.", "steps.inherit.cached."} {
				assertSpreadPrimaries(t, root, map[string]string{scope + "node.style.stroke": "blue"})
				if tc.fill != "" {
					assertSpreadPrimaries(t, root, map[string]string{scope + "node.style.fill": tc.fill})
				} else if nodes, err := root.QueryAll(scope + "node.style.fill"); err != nil || len(nodes) != 0 {
					t.Errorf("%snode.style.fill = %v (%v), want deleted", scope, nodes, err)
				}
			}
		})
	}
}

func TestTemplateNullOnlyAffectsItsAlias(t *testing.T) {
	root := compileIndexTestSource(t, `vars: {original: {style.fill: red; keep: original}; changes: {first.style.fill: null}}
first: ${original}
other: ${original}
...${changes}`)
	assertSpreadPrimaries(t, root, map[string]string{"first.keep": "original", "other.style.fill": "red"})
	assertSpreadPrimaries(t, root.getFieldIndexed(d2ast.FlatUnquotedString("vars")).Map(), map[string]string{"original.style.fill": "red"})
	if nodes, err := root.QueryAll("first.style"); err != nil || len(nodes) != 0 {
		t.Errorf("first.style = %v (%v), want deleted", nodes, err)
	}
}

func TestShapeOptionClearedMetadata(t *testing.T) {
	root := compileIndexTestSource(t, `a: { shape.src: null; shape.fit: null; shape.position: null }
b: { src: null }
c: { "shape".src: null }
d: { icon.shape.src: null }
layers.shape: { src: null }
`)
	shapeField := root.GetField(d2ast.FlatUnquotedString("a"), d2ast.FlatUnquotedString("shape"))
	if shapeField == nil || shapeField.Map() == nil {
		t.Fatalf("expected a.shape map, got %v", shapeField)
	}
	shapeMap := shapeField.Map()
	if len(shapeMap.Fields) != 0 {
		t.Fatalf("expected no retained null fields in a.shape, got %v", shapeMap.Fields)
	}
	for _, opt := range []string{"src", "fit", "position"} {
		if !shapeMap.HasClearedField(opt) {
			t.Fatalf("expected HasClearedField(%q) == true", opt)
		}
	}

	copied := shapeMap.Copy(nil).(*Map)
	if !copied.HasClearedField("src") {
		t.Fatal("expected copied map to preserve clearedFields")
	}
	copied.clearClearedField(d2ast.FlatUnquotedString("src"), fieldOrder{sequence: ^uint64(0)})
	if copied.HasClearedField("src") {
		t.Fatal("expected copied map to clear src")
	}
	if !shapeMap.HasClearedField("src") {
		t.Fatal("mutating copied clearedFields must not affect original")
	}

	copied.clearContents()
	if copied.HasClearedField("fit") || copied.HasClearedField("position") {
		t.Fatal("clearContents must clear clearedFields")
	}

	for _, tc := range []struct {
		name string
		path []d2ast.String
	}{
		{"ordinary_map", []d2ast.String{d2ast.FlatUnquotedString("b")}},
		{"quoted_shape", []d2ast.String{d2ast.FlatUnquotedString("c"), d2ast.FlatDoubleQuotedString("shape")}},
		{"icon_shape", []d2ast.String{d2ast.FlatUnquotedString("d"), d2ast.FlatUnquotedString("icon"), d2ast.FlatUnquotedString("shape")}},
		{"layer_named_shape", []d2ast.String{d2ast.FlatUnquotedString("layers"), d2ast.FlatUnquotedString("shape")}},
	} {
		f := root.GetField(tc.path...)
		if f == nil || f.Map() == nil {
			t.Fatalf("%s: expected map, got %v", tc.name, f)
		}
		if f.Map().HasClearedField("src") {
			t.Fatalf("%s: non-shape-option map should not record clearedFields", tc.name)
		}
	}

	t.Run("ShapeOptionsAfterPrimary_preserves_post_primary_cleared_only_map", func(t *testing.T) {
		ir := compileIndexTestSource(t, `x: { shape.fit: null; shape: image; shape.src: null }`)
		shape := ir.GetField(d2ast.FlatUnquotedString("x"), d2ast.FlatUnquotedString("shape"))
		filtered := shape.ShapeOptionsAfterPrimary()
		if filtered == nil || filtered.Map() == nil {
			t.Fatalf("expected non-nil filtered shape options, got %v", filtered)
		}
		if filtered.Map().HasClearedField("fit") {
			t.Fatal("expected pre-primary cleared fit to be dropped")
		}
		if !filtered.Map().HasClearedField("src") {
			t.Fatal("expected post-primary cleared src to be preserved")
		}
	})

	t.Run("ShapeOptionsAfterPrimary_drops_pre_primary_only_cleared_map", func(t *testing.T) {
		ir := compileIndexTestSource(t, `x: { shape.src: null; shape: rectangle }`)
		shape := ir.GetField(d2ast.FlatUnquotedString("x"), d2ast.FlatUnquotedString("shape"))
		if filtered := shape.ShapeOptionsAfterPrimary(); filtered != nil {
			t.Fatalf("expected nil filtered shape options when only pre-primary cleared fields existed, got %v", filtered)
		}
	})

	t.Run("filtered_lazy_globs_respect_clearedFields_order", func(t *testing.T) {
		earlyIR := compileIndexTestSource(t, `
*: { &class: poster; shape.src: ./early.png }
classes.poster: { shape: image { src: ./default.png } }
a: { class: poster; shape.src: null; icon: ./override.png }
`)
		earlyShape := earlyIR.GetField(d2ast.FlatUnquotedString("a"), d2ast.FlatUnquotedString("shape"))
		if earlyShape == nil || earlyShape.Map() == nil {
			t.Fatalf("expected a.shape map, got %v", earlyShape)
		}
		if got := earlyShape.Map().GetField(d2ast.FlatUnquotedString("src")); got != nil {
			t.Fatalf("earlier filtered glob resurrected src field: %v", got)
		}
		if !earlyShape.Map().HasClearedField("src") {
			t.Fatal("expected a.shape to retain cleared src after earlier filtered glob")
		}

		laterIR := compileIndexTestSource(t, `
classes.poster: { shape: image { src: ./default.png } }
a: { shape.src: null; icon: ./override.png }
*: { &class: poster; shape.src: ./later.png }
a.class: poster
`)
		laterShape := laterIR.GetField(d2ast.FlatUnquotedString("a"), d2ast.FlatUnquotedString("shape"))
		if laterShape == nil || laterShape.Map() == nil {
			t.Fatalf("expected a.shape map, got %v", laterShape)
		}
		gotSrc := laterShape.Map().GetField(d2ast.FlatUnquotedString("src"))
		if gotSrc == nil || gotSrc.Primary() == nil || gotSrc.Primary().String() != "./later.png" {
			t.Fatalf("later filtered glob src = %v, want ./later.png", gotSrc)
		}
		if laterShape.Map().HasClearedField("src") {
			t.Fatal("expected later filtered glob to clear clearedFields[src]")
		}
	})

	t.Run("non_shape_field_import_and_spread_do_not_leak_clearedFields", func(t *testing.T) {
		ast, err := d2parser.Parse("main.d2", strings.NewReader(`
vars.v: @mod.shape
box_spread: { src: keep_me; ...@mod.shape }
box_import: @mod.shape
box_var_spread: { src: keep_me; ...${v} }
img: { shape: { ...${v} } }
`), nil)
		if err != nil {
			t.Fatal(err)
		}
		ir, _, err := Compile(ast, &CompileOptions{
			FS: fstest.MapFS{"mod.d2": {Data: []byte("shape.src: null\n")}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"box_spread", "box_var_spread"} {
			box := ir.GetField(d2ast.FlatUnquotedString(name))
			if box == nil || box.Map() == nil {
				t.Fatalf("expected %s map, got %v", name, box)
			}
			src := box.Map().GetField(d2ast.FlatUnquotedString("src"))
			if src == nil || src.Primary() == nil || src.Primary().String() != "keep_me" {
				t.Fatalf("%s.src = %v, want keep_me", name, src)
			}
			if box.Map().HasClearedField("src") {
				t.Fatalf("%s unexpectedly recorded clearedFields[src]", name)
			}
		}
		boxImport := ir.GetField(d2ast.FlatUnquotedString("box_import"))
		if boxImport == nil || boxImport.Map() == nil {
			t.Fatalf("expected box_import map, got %v", boxImport)
		}
		if boxImport.Map().HasClearedField("src") {
			t.Fatal("box_import unexpectedly inherited clearedFields[src]")
		}
		imgShape := ir.GetField(d2ast.FlatUnquotedString("img"), d2ast.FlatUnquotedString("shape"))
		if imgShape == nil || imgShape.Map() == nil || !imgShape.Map().HasClearedField("src") {
			t.Fatalf("expected img.shape to receive clearedFields[src] from vars.v spread, got %v", imgShape)
		}
	})
}
