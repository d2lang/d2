package d2ir

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
)

func compileIRTest(t *testing.T, src string, fs fstest.MapFS) *Map {
	t.Helper()
	ast, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	var opts *CompileOptions
	if fs != nil {
		opts = &CompileOptions{FS: fs}
	}
	m, _, err := Compile(ast, opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func fieldAt(m *Map, path ...string) *Field {
	parts := make([]d2ast.String, len(path))
	for i, p := range path {
		parts[i] = d2ast.FlatUnquotedString(p)
	}
	return m.GetField(parts...)
}

func TestShapeOverrideClearsOldOptions(t *testing.T) {
	t.Parallel()

	t.Run("same board scalar override", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
a: { shape: image { src: ./a.png; fit: cover } }
a.shape: rectangle
`, nil)
		shape := fieldAt(m, "a", "shape")
		if shape == nil || shape.Primary() == nil || shape.Primary().Value.ScalarString() != "rectangle" {
			t.Fatalf("got shape = %v, want rectangle", shape)
		}
		if shape.Composite != nil {
			t.Fatalf("expected nil composite after shape change, got %v", shape.Composite)
		}
	})

	t.Run("same board composite to composite", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
a: { shape: image { src: ./a.png; fit: cover } }
a.shape: sql_table { primary-key: [x; y] }
`, nil)
		shape := fieldAt(m, "a", "shape")
		if shape == nil || shape.Primary() == nil || shape.Primary().Value.ScalarString() != "sql_table" {
			t.Fatalf("got shape = %v, want sql_table", shape)
		}
		if shape.Map() == nil || len(shape.Map().Fields) != 1 || fieldAt(shape.Map(), "primary-key") == nil {
			t.Fatalf("expected only primary-key in shape map, got %v", shape.Map())
		}
	})

	t.Run("same shape case-insensitive preserves and merges", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
a: { shape: image { src: ./a.png; fit: cover } }
a.shape: IMAGE { position: top-left }
b: { shape: image { src: ./b.png; fit: contain } }
b.shape: IMAGE
`, nil)
		aShape := fieldAt(m, "a", "shape")
		if aShape.Map() == nil || fieldAt(aShape.Map(), "src") == nil || fieldAt(aShape.Map(), "fit") == nil || fieldAt(aShape.Map(), "position") == nil {
			t.Fatalf("expected merged image options on a, got %v", aShape)
		}
		bShape := fieldAt(m, "b", "shape")
		if bShape.Map() == nil || fieldAt(bShape.Map(), "src") == nil || fieldAt(bShape.Map(), "fit") == nil {
			t.Fatalf("expected preserved image options on b, got %v", bShape)
		}
	})

	t.Run("option before shape preserved", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
configured: {
  shape.numbered: true
  shape: sequence-diagram { mirrored: true }
}
`, nil)
		shape := fieldAt(m, "configured", "shape")
		if shape.Map() == nil || fieldAt(shape.Map(), "numbered") == nil || fieldAt(shape.Map(), "mirrored") == nil {
			t.Fatalf("expected both numbered and mirrored, got %v", shape)
		}
	})

	t.Run("scenario and step overrides leave base intact", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
a: { shape: image { src: ./a.png; fit: cover } }
scenarios.s1: { a.shape: rectangle }
scenarios.s2: { a.shape: null }
steps.1: { a.shape: sql_table { primary-key: [x; y] } }
steps.2: { a.shape: circle }
`, nil)
		baseShape := fieldAt(m, "a", "shape")
		if baseShape.Map() == nil || fieldAt(baseShape.Map(), "src") == nil {
			t.Fatalf("base shape lost options: %v", baseShape)
		}
		s1Shape := fieldAt(m, "scenarios", "s1", "a", "shape")
		if s1Shape == nil || s1Shape.Primary().Value.ScalarString() != "rectangle" || s1Shape.Composite != nil {
			t.Fatalf("s1 shape = %v, want rectangle with nil composite", s1Shape)
		}
		if s2Shape := fieldAt(m, "scenarios", "s2", "a", "shape"); s2Shape != nil {
			t.Fatalf("s2 shape = %v, want nil after null reset", s2Shape)
		}
		st1Shape := fieldAt(m, "steps", "1", "a", "shape")
		if st1Shape.Map() == nil || len(st1Shape.Map().Fields) != 1 || fieldAt(st1Shape.Map(), "primary-key") == nil {
			t.Fatalf("step 1 shape = %v, want sql_table with only primary-key", st1Shape)
		}
		st2Shape := fieldAt(m, "steps", "2", "a", "shape")
		if st2Shape == nil || st2Shape.Primary().Value.ScalarString() != "circle" || st2Shape.Composite != nil {
			t.Fatalf("step 2 shape = %v, want circle with nil composite", st2Shape)
		}
	})

	t.Run("variable substitution shape override", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
vars: {
  rect: rectangle
  img: IMAGE
  img_with_pos: image { position: top-left }
}
a: { shape: image { src: ./a.png; fit: cover }; shape: ${rect} }
b: { shape: image { src: ./b.png; fit: cover }; shape: ${img} }
c: { shape: sql_table { primary-key: [x; y] }; shape: ${img_with_pos} }
d: { shape: image { src: ./d.png; fit: cover }; shape: ${img_with_pos} }
`, nil)
		if shape := fieldAt(m, "a", "shape"); shape.Primary().Value.ScalarString() != "rectangle" || shape.Composite != nil {
			t.Fatalf("a.shape = %v, want rectangle with nil composite", shape)
		}
		if shape := fieldAt(m, "b", "shape"); shape.Map() == nil || fieldAt(shape.Map(), "src") == nil || fieldAt(shape.Map(), "fit") == nil {
			t.Fatalf("b.shape = %v, want preserved image options", shape)
		}
		if shape := fieldAt(m, "c", "shape"); shape.Map() == nil || len(shape.Map().Fields) != 1 || fieldAt(shape.Map(), "position") == nil {
			t.Fatalf("c.shape = %v, want only position", shape)
		}
		if shape := fieldAt(m, "d", "shape"); shape.Map() == nil || fieldAt(shape.Map(), "src") == nil || fieldAt(shape.Map(), "position") == nil {
			t.Fatalf("d.shape = %v, want merged src and position", shape)
		}
	})

	t.Run("spread overrides and reset isolation", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
vars: {
  base_img: { shape: image { src: ./a.png; fit: cover } }
  to_rect: { shape: rectangle }
  to_sql: { shape: sql_table }
}
a: { ...${base_img}; shape: rectangle }
b: { shape: image { src: ./a.png; fit: cover }; ...${to_rect} }
c: { shape: image { src: ./a.png; fit: cover }; ...${to_sql}; shape.primary-key: [x; y] }
d: { ...${base_img}; shape: rectangle; shape: image { src: ./d.png } }
e: { ...${base_img}; shape.fit: contain; shape: rectangle }
`, nil)
		if s := fieldAt(m, "a", "shape"); s.Primary().Value.ScalarString() != "rectangle" || s.Composite != nil {
			t.Fatalf("a.shape = %v, want rectangle with nil composite", s)
		}
		if s := fieldAt(m, "b", "shape"); s.Primary().Value.ScalarString() != "rectangle" || s.Composite != nil {
			t.Fatalf("b.shape = %v, want rectangle with nil composite", s)
		}
		if s := fieldAt(m, "c", "shape"); s.Map() == nil || len(s.Map().Fields) != 1 || fieldAt(s.Map(), "primary-key") == nil {
			t.Fatalf("c.shape = %v, want sql_table with only primary-key", s)
		}
		if s := fieldAt(m, "d", "shape"); s.Map() == nil || len(s.Map().Fields) != 1 || fieldAt(s.Map(), "src").Primary().Value.ScalarString() != "./d.png" {
			t.Fatalf("d.shape = %v, want image with only ./d.png (no leaked fit from base_img)", s)
		}
		if s := fieldAt(m, "e", "shape"); s.Primary().Value.ScalarString() != "rectangle" || s.Composite != nil {
			t.Fatalf("e.shape = %v, want rectangle with nil composite", s)
		}
	})

	t.Run("glob override and filter consistency", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
a: { shape: sequence-diagram { numbered: true } }
a.shape: rectangle
*: { &shape.numbered: true; style.fill: red }
`, nil)
		if s := fieldAt(m, "a", "shape"); s.Composite != nil {
			t.Fatalf("a.shape = %v, want nil composite", s)
		}
		if fill := fieldAt(m, "a", "style", "fill"); fill != nil {
			t.Fatalf("stale shape.numbered matched glob filter; fill = %v", fill)
		}
	})

	t.Run("layer class override clears old shape options", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
classes.poster: { shape: image { src: ./a.png; fit: cover } }
layers.l1: {
  classes.poster: { shape: rectangle }
}
`, nil)
		s := fieldAt(m, "layers", "l1", "classes", "poster", "shape")
		if s == nil || s.Primary().Value.ScalarString() != "rectangle" || s.Composite != nil {
			t.Fatalf("layer class shape = %v, want rectangle with nil composite", s)
		}
	})

	t.Run("non-spread import override", func(t *testing.T) {
		t.Parallel()
		fs := fstest.MapFS{
			"img.d2": {Data: []byte("shape: image { src: ./a.png; fit: cover }")},
		}
		m := compileIRTest(t, `
a.shape: rectangle
a: @img
b: @img
b.shape: rectangle
`, fs)
		if s := fieldAt(m, "a", "shape"); s.Primary().Value.ScalarString() != "rectangle" || s.Composite != nil {
			t.Fatalf("a.shape = %v, want rectangle with nil composite", s)
		}
		if s := fieldAt(m, "b", "shape"); s.Primary().Value.ScalarString() != "rectangle" || s.Composite != nil {
			t.Fatalf("b.shape = %v, want rectangle with nil composite", s)
		}
	})

	t.Run("direct invalid composite after override is preserved", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
a: { shape: image { src: ./a.png } }
a.shape: rectangle { foo: bar }
b: { shape: image { src: ./a.png } }
b.shape: rectangle
b.shape.foo: bar
`, nil)
		if s := fieldAt(m, "a", "shape"); s.Map() == nil || len(s.Map().Fields) != 1 || fieldAt(s.Map(), "foo") == nil {
			t.Fatalf("a.shape = %v, want only new invalid option foo", s)
		}
		if s := fieldAt(m, "b", "shape"); s.Map() == nil || len(s.Map().Fields) != 1 || fieldAt(s.Map(), "foo") == nil {
			t.Fatalf("b.shape = %v, want only new invalid option foo", s)
		}
	})

	t.Run("whole-value shape variable substitution", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
vars: {
  img: image { src: ./a.png; fit: cover }
  rect_empty: rectangle {}
}
a: { shape: rectangle; shape: ${img} }
b: { shape: image { src: ./old.png }; shape: ${rect_empty} }
`, nil)
		aShape := fieldAt(m, "a", "shape")
		if aShape == nil || aShape.Primary().Value.ScalarString() != "image" || aShape.Map() == nil ||
			fieldAt(aShape.Map(), "src") == nil || fieldAt(aShape.Map(), "fit") == nil {
			t.Fatalf("a.shape = %v, want image with alias options src and fit", aShape)
		}
		if filtered := aShape.ShapeOptionsAfterPrimary(); filtered == nil || filtered.Map() == nil ||
			fieldAt(filtered.Map(), "src") == nil || fieldAt(filtered.Map(), "fit") == nil {
			t.Fatalf("a.shape.ShapeOptionsAfterPrimary() = %v, want alias options preserved", filtered)
		}
		bShape := fieldAt(m, "b", "shape")
		if bShape == nil || bShape.Primary().Value.ScalarString() != "rectangle" || bShape.Map() == nil {
			t.Fatalf("b.shape = %v, want rectangle with preserved empty composite map", bShape)
		}
		if len(bShape.Map().Fields) != 0 {
			t.Fatalf("b.shape.Map() = %v, want empty map (old src cleared)", bShape.Map())
		}
	})

	t.Run("same-shape overlay propagates internal mapReset", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
vars: {
  reset_img: {
    shape: rectangle
    shape: image { src: ./new.png }
  }
  base_img: {
    shape: image { src: ./base.png; fit: cover }
  }
}
classes.poster: { shape: image { src: ./a.png; fit: cover } }
layers.l1: {
  classes.poster: {
    shape: rectangle
    shape: image { src: ./layer.png }
  }
}
spread_after: {
  shape: image { src: ./old.png; fit: cover }
  ...${reset_img}
}
spread_middle: {
  ...${base_img}
  ...${reset_img}
  shape: image { position: top-left }
}
`, nil)
		lShape := fieldAt(m, "layers", "l1", "classes", "poster", "shape")
		if lShape.Map() == nil || len(lShape.Map().Fields) != 1 || fieldAt(lShape.Map(), "src").Primary().Value.ScalarString() != "./layer.png" {
			t.Fatalf("layer poster.shape = %v, want only src=./layer.png", lShape)
		}
		sAfter := fieldAt(m, "spread_after", "shape")
		if sAfter.Map() == nil || len(sAfter.Map().Fields) != 1 || fieldAt(sAfter.Map(), "src").Primary().Value.ScalarString() != "./new.png" {
			t.Fatalf("spread_after.shape = %v, want only src=./new.png", sAfter)
		}
		sMid := fieldAt(m, "spread_middle", "shape")
		if sMid.Map() == nil || len(sMid.Map().Fields) != 2 || fieldAt(sMid.Map(), "src").Primary().Value.ScalarString() != "./new.png" || fieldAt(sMid.Map(), "position") == nil || fieldAt(sMid.Map(), "fit") != nil {
			t.Fatalf("spread_middle.shape = %v, want src=./new.png and position without leaked fit", sMid)
		}
	})

	t.Run("field imports preserve shape resets and deferred shapeChanges", func(t *testing.T) {
		t.Parallel()
		fs := fstest.MapFS{
			"sql.d2": {Data: []byte(`x: { shape: sql_table { primary-key: [a; b] } }`)},
			"mod.d2": {Data: []byte(`
vars.s: image
x: {
  shape: ${s} { src: ./a.png; fit: cover }
  shape: ${target}
}
`)},
		}
		m := compileIRTest(t, `
vars: {
  s: rectangle
  target: rectangle
}
spread_field: {
  shape: image { src: ./old.png; fit: cover }
  shape: { ...@sql.x.shape }
}
direct_field: {
  shape: @mod.x.shape
}
spread_deferred: {
  shape: image { src: ./old.png; fit: cover }
  shape: { ...@mod.x.shape }
}
`, fs)
		sf := fieldAt(m, "spread_field", "shape")
		if sf == nil || sf.Primary().Value.ScalarString() != "sql_table" || sf.Map() == nil || len(sf.Map().Fields) != 1 || fieldAt(sf.Map(), "primary-key") == nil {
			t.Fatalf("spread_field.shape = %v, want sql_table with only primary-key", sf)
		}
		df := fieldAt(m, "direct_field", "shape")
		if df == nil || df.Primary().Value.ScalarString() != "rectangle" || df.Composite != nil {
			t.Fatalf("direct_field.shape = %v, want rectangle with nil composite (module-local vars.s=image preserved)", df)
		}
		sd := fieldAt(m, "spread_deferred", "shape")
		if sd == nil || sd.Primary().Value.ScalarString() != "rectangle" || sd.Composite != nil {
			t.Fatalf("spread_deferred.shape = %v, want rectangle with nil composite", sd)
		}
	})

	t.Run("non-shape field ignores shapeChanges on overlay", func(t *testing.T) {
		t.Parallel()
		m := compileIRTest(t, `
vars: {
  target: rectangle
  tpl: {
    shape: image { child: 1 }
    shape: ${target}
  }
  shape: Old { keep: yes }
}
classes: {
  shape: OldClass { style.fill: red }
  ...${tpl}
}
`, nil)
		// classes.shape is a class named "shape", NOT a shape attribute:
		// overlaying tpl's shape field onto classes.shape must NOT wipe style.fill.
		if fieldAt(m, "classes", "shape", "style", "fill") == nil {
			t.Fatalf("classes.shape lost style.fill after spread overlay: %v", fieldAt(m, "classes", "shape"))
		}
	})
}

func TestShapeOverrideDoesNotAffectNonShapeFields(t *testing.T) {
	t.Parallel()
	m := compileIRTest(t, `
vars: {
  shape: OldVar { child: 1 }
  shape: NewVar
}
classes: {
  shape: OldClass { style.fill: red }
  shape: NewClass
}
box: OldLabel { child: 1 }
box: NewLabel
"shape": QuotedOld { child: 2 }
"shape": QuotedNew
icon_node: {
  icon: ./a.png { style.border-radius: 4 }
  icon: ./b.png
  label: Old { near: top-center }
  label: New
}
layers: {
  shape: LayerOld { inside }
  shape: LayerNew
}
scenarios: {
  shape: ScenarioOld { box.style.fill: blue }
  shape: ScenarioNew
}
`, nil)

	if fieldAt(m, "vars", "shape", "child") == nil {
		t.Fatal("vars.shape lost child map")
	}
	if fieldAt(m, "classes", "shape", "style", "fill") == nil {
		t.Fatal("classes.shape lost style.fill")
	}
	if fieldAt(m, "box", "child") == nil {
		t.Fatal("box lost child map on label reassignment")
	}
	quoted := m.GetField(d2ast.FlatDoubleQuotedString("shape"))
	if quoted == nil || quoted.Map() == nil || fieldAt(quoted.Map(), "child") == nil {
		t.Fatalf("quoted \"shape\" lost child map: %v", quoted)
	}
	if fieldAt(m, "icon_node", "icon", "style", "border-radius") == nil {
		t.Fatal("icon lost style.border-radius on URL reassignment")
	}
	if fieldAt(m, "icon_node", "label", "near") == nil {
		t.Fatal("label lost near on text reassignment")
	}
	if fieldAt(m, "layers", "shape", "inside") == nil {
		t.Fatal("layers.shape lost board contents on label reassignment")
	}
	if fieldAt(m, "scenarios", "shape", "box", "style", "fill") == nil {
		t.Fatal("scenarios.shape lost board contents on label reassignment")
	}
}
