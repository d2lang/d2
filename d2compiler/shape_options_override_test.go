package d2compiler_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func findObject(t *testing.T, g *d2graph.Graph, absID string) *d2graph.Object {
	t.Helper()
	for _, obj := range g.Objects {
		if obj.AbsID() == absID {
			return obj
		}
	}
	t.Fatalf("object %q not found in graph", absID)
	return nil
}

func TestShapeOverrideClassToScalar(t *testing.T) {
	t.Parallel()
	const src = `
classes: {
  poster: { shape: image { src: ./a.png; fit: cover; position: top-left } }
  tbl: { shape: sql_table { primary-key: [id; tenant_id] } }
  seq: { shape: sequence-diagram { numbered: true; mirrored: true } }
  grp: { shape: edge-group { branched: true } }
}
from_image: { class: poster; shape: rectangle }
from_table: { class: tbl; shape: circle }
from_seq: { class: seq; shape: rectangle }
seq_parent: {
  shape: sequence-diagram
  from_grp: { class: grp; shape: rectangle }
  from_grp -> peer: ping
}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}

	fromImage := findObject(t, g, "from_image")
	if fromImage.Shape.Value != d2target.ShapeRectangle || fromImage.Icon != nil || fromImage.ImageFit != "" || fromImage.ImagePosition != "" {
		t.Fatalf("from_image: shape=%q icon=%v fit=%q pos=%q", fromImage.Shape.Value, fromImage.Icon, fromImage.ImageFit, fromImage.ImagePosition)
	}

	fromTable := findObject(t, g, "from_table")
	if fromTable.Shape.Value != d2target.ShapeCircle || fromTable.SQLTable != nil {
		t.Fatalf("from_table: shape=%q table=%v", fromTable.Shape.Value, fromTable.SQLTable)
	}

	fromSeq := findObject(t, g, "from_seq")
	if fromSeq.Shape.Value != d2target.ShapeRectangle || fromSeq.Sequence != nil {
		t.Fatalf("from_seq: shape=%q seq=%v", fromSeq.Shape.Value, fromSeq.Sequence)
	}

	fromGrp := findObject(t, g, "seq_parent.from_grp")
	if fromGrp.Shape.Value != d2target.ShapeRectangle || fromGrp.Sequence != nil {
		t.Fatalf("from_grp: shape=%q seq=%v", fromGrp.Shape.Value, fromGrp.Sequence)
	}
}

func TestShapeOverrideClassCompositeToComposite(t *testing.T) {
	t.Parallel()
	const src = `
classes: {
  poster: { shape: image { src: ./a.png; fit: cover } }
  tbl: { shape: sql_table { primary-key: [a; b] } }
  seq: { shape: sequence-diagram { numbered: true } }
}
tbl_to_img: { class: tbl; shape: image { src: ./b.png; fit: contain } }
img_to_tbl: {
  class: poster
  shape: sql_table { primary-key: [x; y] }
  x: int
  y: int
}
img_to_seq: {
  class: poster
  shape: sequence-diagram { mirrored: true }
  a -> b
}
seq_to_img: { class: seq; shape: image { src: ./c.png } }
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}

	tblToImg := findObject(t, g, "tbl_to_img")
	if tblToImg.Shape.Value != d2target.ShapeImage || tblToImg.Icon == nil || tblToImg.Icon.Path != "./b.png" || tblToImg.ImageFit != d2target.ImageContain {
		t.Fatalf("tbl_to_img: shape=%q icon=%v fit=%q", tblToImg.Shape.Value, tblToImg.Icon, tblToImg.ImageFit)
	}

	imgToTbl := findObject(t, g, "img_to_tbl")
	if imgToTbl.Shape.Value != d2target.ShapeSQLTable || imgToTbl.Icon != nil || imgToTbl.ImageFit != "" || imgToTbl.SQLTable == nil || !slices.Equal(imgToTbl.SQLTable.PrimaryKey, []int{0, 1}) {
		t.Fatalf("img_to_tbl: shape=%q icon=%v table=%+v", imgToTbl.Shape.Value, imgToTbl.Icon, imgToTbl.SQLTable)
	}

	imgToSeq := findObject(t, g, "img_to_seq")
	if imgToSeq.Shape.Value != d2target.ShapeSequenceDiagramV2 || imgToSeq.Icon != nil || imgToSeq.Sequence == nil || !imgToSeq.Sequence.Numbered || imgToSeq.Sequence.NumberStyle != "paired" || !imgToSeq.Sequence.Mirrored {
		t.Fatalf("img_to_seq: shape=%q icon=%v seq=%+v", imgToSeq.Shape.Value, imgToSeq.Icon, imgToSeq.Sequence)
	}

	seqToImg := findObject(t, g, "seq_to_img")
	if seqToImg.Shape.Value != d2target.ShapeImage || seqToImg.Sequence != nil || seqToImg.Icon == nil || seqToImg.Icon.Path != "./c.png" {
		t.Fatalf("seq_to_img: shape=%q seq=%v icon=%v", seqToImg.Shape.Value, seqToImg.Sequence, seqToImg.Icon)
	}
}

func TestShapeOverrideMultiClass(t *testing.T) {
	t.Parallel()
	const src = `
classes: {
  poster: { shape: image { src: ./a.png; fit: cover; position: top-left } }
  rect: { shape: rectangle }
  tbl: { shape: sql_table { primary-key: [x; y] } }
  other_img: { shape: image { src: ./b.png } }
  branched_grp: { shape: edge-group { branched: true } }
  plain_grp: { shape: edge-group }
}
to_rect: { class: [poster; rect] }
to_tbl: { class: [poster; tbl]; x: int; y: int }
roundtrip: { class: [poster; rect; other_img] }
seq: {
  shape: sequence-diagram
  frame: { class: [branched_grp; rect; plain_grp]; a -> b }
}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}

	toRect := findObject(t, g, "to_rect")
	if toRect.Shape.Value != d2target.ShapeRectangle || toRect.Icon != nil || toRect.ImageFit != "" {
		t.Fatalf("to_rect: shape=%q icon=%v fit=%q", toRect.Shape.Value, toRect.Icon, toRect.ImageFit)
	}

	toTbl := findObject(t, g, "to_tbl")
	if toTbl.Shape.Value != d2target.ShapeSQLTable || toTbl.Icon != nil || !slices.Equal(toTbl.SQLTable.PrimaryKey, []int{0, 1}) {
		t.Fatalf("to_tbl: shape=%q icon=%v table=%+v", toTbl.Shape.Value, toTbl.Icon, toTbl.SQLTable)
	}

	roundtrip := findObject(t, g, "roundtrip")
	if roundtrip.Shape.Value != d2target.ShapeImage || roundtrip.Icon == nil || roundtrip.Icon.Path != "./b.png" || roundtrip.ImageFit != "" || roundtrip.ImagePosition != "" {
		t.Fatalf("roundtrip: shape=%q icon=%v fit=%q pos=%q (expected old poster options cleared by rect)", roundtrip.Shape.Value, roundtrip.Icon, roundtrip.ImageFit, roundtrip.ImagePosition)
	}

	frame := findObject(t, g, "seq.frame")
	if frame.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup || (frame.Sequence != nil && frame.Sequence.Branched) {
		t.Fatalf("seq.frame: shape=%q seq=%+v (expected branched cleared by rect)", frame.Shape.Value, frame.Sequence)
	}
}

func TestShapeOverrideSameBoardAndScenariosAndSteps(t *testing.T) {
	t.Parallel()
	const src = `
classes.poster: { shape: image { src: ./class.png; fit: cover } }

a: { shape: image { src: ./a.png; fit: cover } }
b: { shape: image { src: ./b.png; fit: cover } }
b.shape: rectangle

c: { shape: sequence-diagram { numbered: true }; x -> y }
c.shape: image { src: ./c.png; fit: contain }
c.x: null
c.y: null

d: { class: poster; shape.fit: contain }

scenarios: {
  s1: {
    a.shape: rectangle
    d.shape: rectangle
  }
  s2: {
    a.shape: sql_table { primary-key: [k1; k2] }
    a.k1: int
    a.k2: int
    d.shape: sql_table { primary-key: [k1; k2] }
    d.k1: int
    d.k2: int
  }
  s3: {
    a.shape: null
  }
}

steps: {
  1: {
    a.shape: circle
    d.shape: rectangle
  }
  2: {
    a.shape: image { src: ./step2.png }
    d.shape: image { src: ./d-step2.png }
  }
  3: {
    a.shape: null
  }
}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Base board checks
	aBase := findObject(t, g, "a")
	if aBase.Shape.Value != d2target.ShapeImage || aBase.Icon.Path != "./a.png" || aBase.ImageFit != d2target.ImageCover {
		t.Fatalf("base a: shape=%q icon=%v fit=%q", aBase.Shape.Value, aBase.Icon, aBase.ImageFit)
	}
	bBase := findObject(t, g, "b")
	if bBase.Shape.Value != d2target.ShapeRectangle || bBase.Icon != nil || bBase.ImageFit != "" {
		t.Fatalf("base b: shape=%q icon=%v fit=%q", bBase.Shape.Value, bBase.Icon, bBase.ImageFit)
	}
	cBase := findObject(t, g, "c")
	if cBase.Shape.Value != d2target.ShapeImage || cBase.Sequence != nil || cBase.Icon.Path != "./c.png" || cBase.ImageFit != d2target.ImageContain {
		t.Fatalf("base c: shape=%q seq=%v icon=%v fit=%q", cBase.Shape.Value, cBase.Sequence, cBase.Icon, cBase.ImageFit)
	}
	dBase := findObject(t, g, "d")
	if dBase.Shape.Value != d2target.ShapeImage || dBase.Icon.Path != "./class.png" || dBase.ImageFit != d2target.ImageContain {
		t.Fatalf("base d: shape=%q icon=%v fit=%q", dBase.Shape.Value, dBase.Icon, dBase.ImageFit)
	}

	// Scenario s1: scalar overrides (direct + class-with-refined-option)
	s1a := findObject(t, g.Scenarios[0], "a")
	if s1a.Shape.Value != d2target.ShapeRectangle || s1a.Icon != nil || s1a.ImageFit != "" {
		t.Fatalf("s1 a: shape=%q icon=%v fit=%q", s1a.Shape.Value, s1a.Icon, s1a.ImageFit)
	}
	s1d := findObject(t, g.Scenarios[0], "d")
	if s1d.Shape.Value != d2target.ShapeRectangle || s1d.Icon != nil || s1d.ImageFit != "" {
		t.Fatalf("s1 d: shape=%q icon=%v fit=%q", s1d.Shape.Value, s1d.Icon, s1d.ImageFit)
	}

	// Scenario s2: composite-to-composite overrides
	s2a := findObject(t, g.Scenarios[1], "a")
	if s2a.Shape.Value != d2target.ShapeSQLTable || s2a.Icon != nil || !slices.Equal(s2a.SQLTable.PrimaryKey, []int{0, 1}) {
		t.Fatalf("s2 a: shape=%q icon=%v table=%+v", s2a.Shape.Value, s2a.Icon, s2a.SQLTable)
	}
	s2d := findObject(t, g.Scenarios[1], "d")
	if s2d.Shape.Value != d2target.ShapeSQLTable || s2d.Icon != nil || !slices.Equal(s2d.SQLTable.PrimaryKey, []int{0, 1}) {
		t.Fatalf("s2 d: shape=%q icon=%v table=%+v", s2d.Shape.Value, s2d.Icon, s2d.SQLTable)
	}

	// Scenario s3: null reset
	s3a := findObject(t, g.Scenarios[2], "a")
	if s3a.Shape.Value != d2target.ShapeRectangle || s3a.Icon != nil || s3a.ImageFit != "" {
		t.Fatalf("s3 a: shape=%q icon=%v fit=%q", s3a.Shape.Value, s3a.Icon, s3a.ImageFit)
	}

	// Steps 1 -> 2 -> 3
	st1a := findObject(t, g.Steps[0], "a")
	if st1a.Shape.Value != d2target.ShapeCircle || st1a.Icon != nil || st1a.ImageFit != "" {
		t.Fatalf("step 1 a: shape=%q icon=%v fit=%q", st1a.Shape.Value, st1a.Icon, st1a.ImageFit)
	}
	st2a := findObject(t, g.Steps[1], "a")
	if st2a.Shape.Value != d2target.ShapeImage || st2a.Icon.Path != "./step2.png" || st2a.ImageFit != "" {
		t.Fatalf("step 2 a: shape=%q icon=%v fit=%q", st2a.Shape.Value, st2a.Icon, st2a.ImageFit)
	}
	st2d := findObject(t, g.Steps[1], "d")
	if st2d.Shape.Value != d2target.ShapeImage || st2d.Icon.Path != "./d-step2.png" || st2d.ImageFit != d2target.ImageCover {
		t.Fatalf("step 2 d: shape=%q icon=%v fit=%q (expected poster fit=cover, not base contain)", st2d.Shape.Value, st2d.Icon, st2d.ImageFit)
	}
	st3a := findObject(t, g.Steps[2], "a")
	if st3a.Shape.Value != d2target.ShapeRectangle || st3a.Icon != nil || st3a.ImageFit != "" {
		t.Fatalf("step 3 a: shape=%q icon=%v fit=%q", st3a.Shape.Value, st3a.Icon, st3a.ImageFit)
	}
}

func TestShapeSameTypeMergePreserved(t *testing.T) {
	t.Parallel()
	const src = `
classes: {
  poster: { shape: image { src: ./a.png; fit: cover } }
  tbl: { shape: sql_table { primary-key: [a; b] } }
  seq: { shape: sequence-diagram { numbered: filled } }
}

img_merge: { class: poster; shape: image { position: top-left } }
img_case: { class: poster; shape: IMAGE { position: bottom-right } }
img_dot: { class: poster; shape.fit: contain }
img_reassert: { class: poster; shape: IMAGE }

tbl_case: {
  class: tbl
  shape: SQL_TABLE
  a: int
  b: int
}

seq_merge: {
  class: seq
  shape: SEQUENCE-DIAGRAM { mirrored: true }
  u -> v
}

direct: { shape: image { src: ./direct.png; fit: cover } }
scenarios: {
  refine_dot: { direct.shape.fit: contain }
  refine_block: { direct.shape: IMAGE { position: center } }
}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}

	assertImg := func(obj *d2graph.Object, path string, fit d2target.ImageFit, pos d2target.ImagePosition) {
		t.Helper()
		if obj.Shape.Value != d2target.ShapeImage || obj.Icon == nil || obj.Icon.Path != path || obj.ImageFit != fit || obj.ImagePosition != pos {
			t.Fatalf("%s: shape=%q icon=%v fit=%q pos=%q, want path=%q fit=%q pos=%q",
				obj.AbsID(), obj.Shape.Value, obj.Icon, obj.ImageFit, obj.ImagePosition, path, fit, pos)
		}
	}

	assertImg(findObject(t, g, "img_merge"), "./a.png", d2target.ImageCover, "top-left")
	assertImg(findObject(t, g, "img_case"), "./a.png", d2target.ImageCover, "bottom-right")
	assertImg(findObject(t, g, "img_dot"), "./a.png", d2target.ImageContain, "")
	assertImg(findObject(t, g, "img_reassert"), "./a.png", d2target.ImageCover, "")

	tblCase := findObject(t, g, "tbl_case")
	if tblCase.Shape.Value != d2target.ShapeSQLTable || !slices.Equal(tblCase.SQLTable.PrimaryKey, []int{0, 1}) {
		t.Fatalf("tbl_case: shape=%q table=%+v", tblCase.Shape.Value, tblCase.SQLTable)
	}

	seqMerge := findObject(t, g, "seq_merge")
	if seqMerge.Sequence == nil || !seqMerge.Sequence.Numbered || seqMerge.Sequence.NumberStyle != "filled" || !seqMerge.Sequence.Mirrored {
		t.Fatalf("seq_merge: seq=%+v", seqMerge.Sequence)
	}

	assertImg(findObject(t, g.Scenarios[0], "direct"), "./direct.png", d2target.ImageContain, "")
	assertImg(findObject(t, g.Scenarios[1], "direct"), "./direct.png", d2target.ImageCover, "center")
}

func TestShapeOverrideVariablesSpreadsImportsAndSequenceFrames(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"poster.d2": {Data: []byte("shape: image { src: ./imp.png; fit: cover }")},
		"reset.d2":  {Data: []byte("a.shape: rectangle")},
	}
	const src = `
vars: {
  rect: rectangle
  img_tpl: { shape: image { src: ./tpl.png; fit: cover } }
  null_tpl: { shape: null }
}
var_override: { shape: image { src: ./a.png; fit: cover }; shape: ${rect} }
spread_override: { ...${img_tpl}; shape: rectangle }
spread_null: { shape: image { src: ./a.png; fit: cover }; ...${null_tpl} }
imp_override: @poster
imp_override.shape: rectangle
a: { shape: image { src: ./a.png; fit: cover } }
...@reset

seq: {
  shape: sequence-diagram
  g1: {
    shape: edge-group
    actor1: { shape: image { src: ./actor.png; fit: cover } }
    actor1 -> actor2: first
  }
  actor1.shape: rectangle
  actor2: { shape: image { src: ./actor2.png; fit: cover } }
  g2: {
    shape: edge-group
    actor2.shape: rectangle
    actor1 -> actor2: second
  }
}
`
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: files})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"var_override", "spread_override", "imp_override", "a", "seq.actor1", "seq.actor2"} {
		obj := findObject(t, g, id)
		if obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil || obj.ImageFit != "" {
			t.Fatalf("%s: shape=%q icon=%v fit=%q, want rectangle with no image options", id, obj.Shape.Value, obj.Icon, obj.ImageFit)
		}
	}
	spreadNull := findObject(t, g, "spread_null")
	if spreadNull.Shape.Value != d2target.ShapeRectangle || spreadNull.Icon != nil || spreadNull.ImageFit != "" {
		t.Fatalf("spread_null: shape=%q icon=%v fit=%q", spreadNull.Shape.Value, spreadNull.Icon, spreadNull.ImageFit)
	}
}

func TestShapeOverrideInvalidCompositesStillError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "direct invalid composite on rectangle",
			src:  `a: { shape: rectangle { foo: bar } }`,
			want: "reserved field shape does not accept composite",
		},
		{
			name: "direct empty composite on rectangle",
			src:  `a: { shape: rectangle {} }`,
			want: "reserved field shape does not accept composite",
		},
		{
			name: "dotted option on rectangle",
			src:  `a: { shape: rectangle; shape.foo: bar }`,
			want: `"shape" must be the last part of the key`,
		},
		{
			name: "option before rectangle without prior shape",
			src:  `a: { shape.fit: cover; shape: rectangle }`,
			want: `"shape" must be the last part of the key`,
		},
		{
			name: "reassignment to rectangle with composite",
			src:  "a: { shape: image { src: ./a.png } }\na.shape: rectangle { foo: bar }",
			want: "reserved field shape does not accept composite",
		},
		{
			name: "reassignment to rectangle then dotted option",
			src:  "a: { shape: image { src: ./a.png } }\na.shape: rectangle\na.shape.foo: bar",
			want: `"shape" must be the last part of the key`,
		},
		{
			name: "class override to rectangle with composite",
			src:  "classes.poster: { shape: image { src: ./a.png } }\nbox: { class: poster; shape: rectangle { foo: bar } }",
			want: "reserved field shape does not accept composite",
		},
		{
			name: "class override to rectangle then dotted option",
			src:  "classes.poster: { shape: image { src: ./a.png } }\nbox: { class: poster; shape: rectangle; shape.foo: bar }",
			want: `"shape" must be the last part of the key`,
		},
		{
			name: "class refined option then override to rectangle with empty map",
			src:  "classes.poster: { shape: image { src: ./a.png } }\na: { class: poster; shape.fit: contain }\nscenarios.s1: { a.shape: rectangle {} }",
			want: "reserved field shape does not accept composite",
		},
		{
			name: "class refined option then override then invalid option then reassert rectangle",
			src:  "classes.poster: { shape: image { src: ./a.png } }\na: { class: poster; shape.fit: contain }\na.shape: rectangle\na.shape.bad: 1\na.shape: rectangle",
			want: `"shape" must be the last part of the key`,
		},
		{
			name: "step 2 invalid option after step 1 override reports step 2 line",
			src:  "classes.poster: { shape: image { src: ./a.png } }\na: { class: poster; shape.fit: contain }\nsteps.1: { a.shape: rectangle }\nsteps.2: { a.shape.fit: fill }",
			want: `err.d2:4:`,
		},
		{
			name: "class override to sql_table with wrong option",
			src:  "classes.poster: { shape: image { src: ./a.png } }\nbox: { class: poster; shape: sql_table { fit: cover }; x: int; y: int }",
			want: `unknown sql-table shape option "fit"`,
		},
		{
			name: "class override to array composite",
			src:  "classes.poster: { shape: image { src: ./a.png } }\nbox: { class: poster; shape: [rectangle] }",
			want: "reserved field shape does not accept composite",
		},
		{
			name: "scenario null reset followed by dotted option",
			src:  "a: { shape: image { src: ./a.png } }\nscenarios.s1: { a.shape: null; a.shape.fit: contain }",
			want: `"shape" must be the last part of the key`,
		},
		{
			name: "whole-value variable rectangle with empty map still errors on override",
			src:  "vars.rect_empty: rectangle {}\na: { shape: image { src: ./a.png }; shape: ${rect_empty} }",
			want: "reserved field shape does not accept composite",
		},
		{
			name: "whole-value variable rectangle with empty map still errors on class override",
			src:  "vars.rect_empty: rectangle {}\nclasses.poster: { shape: image { src: ./a.png } }\na: { class: poster; shape: ${rect_empty} }",
			want: "reserved field shape does not accept composite",
		},
		{
			name: "whole-value variable rectangle with empty map still errors on class+scenario override",
			src:  "vars.rect_empty: rectangle {}\nclasses.poster: { shape: image { src: ./a.png } }\na: { class: poster; shape.fit: contain }\nscenarios.s1: { a.shape: ${rect_empty} }",
			want: "reserved field shape does not accept composite",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := d2compiler.Compile("err.d2", strings.NewReader(tc.src), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Compile error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestShapeOverrideReviewRegressions(t *testing.T) {
	t.Parallel()

	t.Run("1A and 1B whole-value shape variable substitution", func(t *testing.T) {
		t.Parallel()
		const src = `
vars: {
  img: image { src: ./a.png; fit: cover }
}
classes.tbl: { shape: sql_table { primary-key: [x; y] } }
from_rect: { shape: rectangle; shape: ${img} }
from_class_tbl: { class: tbl; shape: ${img} }
`
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"from_rect", "from_class_tbl"} {
			obj := findObject(t, g, id)
			if obj.Shape.Value != d2target.ShapeImage || obj.Icon == nil || obj.Icon.Path != "./a.png" || obj.ImageFit != d2target.ImageCover {
				t.Fatalf("%s: shape=%q icon=%v fit=%q, want image ./a.png cover", id, obj.Shape.Value, obj.Icon, obj.ImageFit)
			}
		}
	})

	t.Run("2A and 2B sequence frames with pre-override options and roundtrip", func(t *testing.T) {
		t.Parallel()
		const src = `
seq2a: {
  shape: sequence-diagram
  g1: {
    shape: edge-group
    a: { shape: image { src: ./a.png; fit: cover } }
    a -> b: m1
  }
  g2: {
    shape: edge-group
    a.shape.fit: contain
    a -> b: m2
  }
  a.shape: rectangle
}
seq2b: {
  shape: sequence-diagram
  g1: {
    shape: edge-group
    a: { shape: image { src: ./g1.png; fit: cover } }
    a -> b: m1
  }
  g2: {
    shape: edge-group
    a.shape: rectangle
    a -> b: m2
  }
  a.shape: image { src: ./final.png }
}
`
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		if err != nil {
			t.Fatal(err)
		}
		a2a := findObject(t, g, "seq2a.a")
		if a2a.Shape.Value != d2target.ShapeRectangle || a2a.Icon != nil || a2a.ImageFit != "" {
			t.Fatalf("seq2a.a: shape=%q icon=%v fit=%q, want clean rectangle", a2a.Shape.Value, a2a.Icon, a2a.ImageFit)
		}
		a2b := findObject(t, g, "seq2b.a")
		if a2b.Shape.Value != d2target.ShapeImage || a2b.Icon == nil || a2b.Icon.Path != "./final.png" || a2b.ImageFit != "" {
			t.Fatalf("seq2b.a: shape=%q icon=%v fit=%q, want image ./final.png with empty fit", a2b.Shape.Value, a2b.Icon, a2b.ImageFit)
		}
	})

	t.Run("sequence actor reset preserves merged options across frames", func(t *testing.T) {
		t.Parallel()
		const src = `
classes.tbl: { shape: sql_table { primary-key: [x; y] } }

repro1: {
  shape: sequence-diagram
  a: {
    shape: rectangle
    shape: image { src: ./base.png; fit: cover }
  }
  g1: {
    shape: edge-group
    a.shape: image { position: top-left }
    a -> b: m1
  }
}

repro2: {
  shape: sequence-diagram
  a: { shape: image { src: ./base.png; fit: cover } }
  g1: {
    shape: edge-group
    a: {
      shape: rectangle
      shape: image { src: ./g1.png }
    }
    a -> b: m1
  }
  a.shape.position: top-left
}

repro3: {
  shape: sequence-diagram
  a: { shape: image { src: ./base.png; fit: cover } }
  g1: {
    shape: edge-group
    a: {
      shape: rectangle
      shape: image
    }
    a -> b: m1
  }
  a.shape.src: ./after.png
}

guard_shape_start: {
  shape: sequence-diagram
  g1: {
    shape: edge-group
    a: { shape: image { src: ./early.png; fit: cover } }
    a -> b: m1
  }
  a: {
    class: tbl
    shape: rectangle
    shape: image { src: ./final.png }
  }
}
`
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		if err != nil {
			t.Fatal(err)
		}

		r1 := findObject(t, g, "repro1.a")
		if r1.Shape.Value != d2target.ShapeImage || r1.Icon == nil || r1.Icon.Path != "./base.png" || r1.ImageFit != d2target.ImageCover || r1.ImagePosition != "top-left" {
			t.Fatalf("repro1.a: shape=%q icon=%v fit=%q pos=%q, want ./base.png cover top-left", r1.Shape.Value, r1.Icon, r1.ImageFit, r1.ImagePosition)
		}

		r2 := findObject(t, g, "repro2.a")
		if r2.Shape.Value != d2target.ShapeImage || r2.Icon == nil || r2.Icon.Path != "./g1.png" || r2.ImageFit != "" || r2.ImagePosition != "top-left" {
			t.Fatalf("repro2.a: shape=%q icon=%v fit=%q pos=%q, want ./g1.png empty-fit top-left", r2.Shape.Value, r2.Icon, r2.ImageFit, r2.ImagePosition)
		}

		r3 := findObject(t, g, "repro3.a")
		if r3.Shape.Value != d2target.ShapeImage || r3.Icon == nil || r3.Icon.Path != "./after.png" || r3.ImageFit != "" {
			t.Fatalf("repro3.a: shape=%q icon=%v fit=%q, want ./after.png empty-fit", r3.Shape.Value, r3.Icon, r3.ImageFit)
		}

		gs := findObject(t, g, "guard_shape_start.a")
		if gs.Shape.Value != d2target.ShapeImage || gs.Icon == nil || gs.Icon.Path != "./final.png" || gs.ImageFit != "" {
			t.Fatalf("guard_shape_start.a: shape=%q icon=%v fit=%q, want ./final.png empty-fit", gs.Shape.Value, gs.Icon, gs.ImageFit)
		}
	})

	t.Run("3 same-shape overlay with internal mapReset in layer and spread", func(t *testing.T) {
		t.Parallel()
		const src = `
vars.reset_img: {
  shape: rectangle
  shape: image { src: ./new.png }
}
classes.poster: { shape: image { src: ./a.png; fit: cover } }
layers.l1: {
  classes.poster: {
    shape: rectangle
    shape: image { src: ./layer.png }
  }
  box: { class: poster }
}
spread_box: {
  shape: image { src: ./old.png; fit: cover }
  ...${reset_img}
}
`
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		if err != nil {
			t.Fatal(err)
		}
		layerBox := findObject(t, g.Layers[0], "box")
		if layerBox.Shape.Value != d2target.ShapeImage || layerBox.Icon == nil || layerBox.Icon.Path != "./layer.png" || layerBox.ImageFit != "" {
			t.Fatalf("l1.box: shape=%q icon=%v fit=%q, want ./layer.png with no leaked fit", layerBox.Shape.Value, layerBox.Icon, layerBox.ImageFit)
		}
		spreadBox := findObject(t, g, "spread_box")
		if spreadBox.Shape.Value != d2target.ShapeImage || spreadBox.Icon == nil || spreadBox.Icon.Path != "./new.png" || spreadBox.ImageFit != "" {
			t.Fatalf("spread_box: shape=%q icon=%v fit=%q, want ./new.png with no leaked fit", spreadBox.Shape.Value, spreadBox.Icon, spreadBox.ImageFit)
		}
	})

	t.Run("4A, 4B, and 5 field imports and module-local variable bindings", func(t *testing.T) {
		t.Parallel()
		files := fstest.MapFS{
			"sql.d2": {Data: []byte(`x: { shape: sql_table { primary-key: [a; b] } }`)},
			"mod.d2": {Data: []byte(`
vars.s: image
x: {
  shape: ${s} { src: ./a.png; fit: cover }
  shape: ${target}
}
`)},
		}
		const src = `
vars: {
  s: rectangle
  target: rectangle
}
spread_field: {
  shape: image { src: ./old.png; fit: cover }
  shape: { ...@sql.x.shape }
  a: int
  b: int
}
direct_field: {
  shape: @mod.x.shape
}
imported_obj: @mod.x
`
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: files})
		if err != nil {
			t.Fatal(err)
		}
		sf := findObject(t, g, "spread_field")
		if sf.Shape.Value != d2target.ShapeSQLTable || sf.Icon != nil || sf.SQLTable == nil || !slices.Equal(sf.SQLTable.PrimaryKey, []int{0, 1}) {
			t.Fatalf("spread_field: shape=%q icon=%v table=%+v", sf.Shape.Value, sf.Icon, sf.SQLTable)
		}
		for _, id := range []string{"direct_field", "imported_obj"} {
			obj := findObject(t, g, id)
			if obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil || obj.ImageFit != "" {
				t.Fatalf("%s: shape=%q icon=%v fit=%q, want clean rectangle", id, obj.Shape.Value, obj.Icon, obj.ImageFit)
			}
		}
	})
}
