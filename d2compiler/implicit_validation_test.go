package d2compiler_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/util-go/mapfs"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func compileImplicit(t *testing.T, src string, files map[string]string) *d2graph.Graph {
	t.Helper()
	var opts *d2compiler.CompileOptions
	if len(files) > 0 {
		all := map[string]string{"index.d2": src}
		maps.Copy(all, files)
		fs, err := mapfs.New(all)
		require.NoError(t, err)
		t.Cleanup(func() { fs.Close() })
		opts = &d2compiler.CompileOptions{FS: fs}
	}
	g, _, err := d2compiler.Compile("index.d2", strings.NewReader(src), opts)
	require.NoError(t, err)
	return g
}

func compileImplicitErr(t *testing.T, src string, wantSubstr string) {
	t.Helper()
	_, _, err := d2compiler.Compile("index.d2", strings.NewReader(src), nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), wantSubstr)
}

func TestIssue3189DoubleGlobShapeOptions(t *testing.T) {
	t.Parallel()

	t.Run("sequence-diagram mirrored", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
**.style.border-radius: 8
shape: sequence-diagram {
  mirrored: true
}
alice -> bob: hi
`, nil)
		require.NotNil(t, g.Root.Sequence)
		require.True(t, g.Root.Sequence.Mirrored)
		alice := findObject(t, g, "alice")
		require.NotNil(t, alice.Style.BorderRadius)
		require.Equal(t, "8", alice.Style.BorderRadius.Value)
	})

	t.Run("sql-table primary-key", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
**.style.border-radius: 8
t: {
  shape: sql-table {
    primary-key: [a; b]
  }
  a: int
  b: int
}
`, nil)
		tbl := findObject(t, g, "t")
		require.NotNil(t, tbl.SQLTable)
		require.Equal(t, []int{0, 1}, tbl.SQLTable.PrimaryKey)
	})

	t.Run("image src and fit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
**.style.border-radius: 8
pic: {
  shape: image {
    src: https://example.com/a.png
    fit: cover
  }
}
`, nil)
		pic := findObject(t, g, "pic")
		require.Equal(t, d2target.ImageCover, pic.ImageFit)
		require.NotNil(t, pic.Icon)
	})

	t.Run("triple glob across layers with shape options", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
***.style.border-radius: 8
layers: {
  l1: {
    shape: sequence-diagram {
      mirrored: true
    }
    alice -> bob: hi
  }
}
`, nil)
		require.Len(t, g.Layers, 1)
		require.True(t, g.Layers[0].Root.Sequence.Mirrored)
	})
}

func TestImplicitShapeOptionsIgnoredWhenInapplicable(t *testing.T) {
	t.Parallel()

	t.Run("globs across mixed shapes", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
*.shape.fit: cover
*.shape.mirrored: true
rect: { shape: rectangle }
pic: { shape: image { src: https://example.com/a.png } }
tbl: { shape: sql_table; id: int }
seq: { shape: sequence-diagram; a -> b }
`, nil)
		require.Equal(t, d2target.ImageCover, findObject(t, g, "pic").ImageFit)
		require.True(t, findObject(t, g, "seq").Sequence.Mirrored)
	})

	t.Run("classes and variable spreads and imports", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  img_opts: { shape.fit: cover }
  poster: { shape: image { src: https://example.com/a.png; fit: cover } }
}
vars: {
  img_opts: { shape.fit: cover }
}
r1: { class: img_opts; shape: rectangle }
t1: { class: img_opts; shape: sql_table; id: int }
i1: { class: img_opts; shape: image { src: https://example.com/b.png } }
r2: { ...${img_opts}; shape: rectangle }
r3: { ...@opts; shape: rectangle }
r1 -> r2: { class: poster }
(* -> *)[*].shape.fit: cover
`, map[string]string{
			"opts.d2": "shape.fit: cover\n",
		})
		require.Equal(t, d2target.ImageCover, findObject(t, g, "i1").ImageFit)
	})

	t.Run("implicit sql primary-key ignored when column already has primary_key", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
*.shape.primary-key: [a; b]
t1: {
  shape: sql_table
  a: int { constraint: primary-key }
  b: int
}
t2: {
  shape: sql_table
  a: int
  b: int
}
`, nil)
		require.Empty(t, findObject(t, g, "t1").SQLTable.PrimaryKey)
		require.Equal(t, []int{0, 1}, findObject(t, g, "t2").SQLTable.PrimaryKey)
	})

	t.Run("explicit invalid shape options still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `a: { shape: rectangle { fit: cover } }`, "reserved field shape does not accept composite")
		compileImplicitErr(t, "classes.bad: { shape: rectangle { fit: cover } }\na.class: bad", "reserved field shape does not accept composite")
		compileImplicitErr(t, "classes.bad: { shape: rectangle; shape.fit: cover }\na.class: bad", `"shape" must be the last part of the key`)
		compileImplicitErr(t, "*.shape.bogus: 1\na: { shape: rectangle }", `"shape" must be the last part of the key`)
		compileImplicitErr(t, `a: { shape: sql_table; shape.fit: cover; id: int }`, `unknown sql-table shape option "fit"`)
		compileImplicitErr(t, `a -> b: { shape: sequence-diagram { mirrored: true } }`, "connections and arrowheads cannot declare object shape options")
	})
}

func TestImplicitStyleAndDimensionsAndConstraints(t *testing.T) {
	t.Parallel()

	t.Run("3d and double-border via glob, class, var, import, inheritance", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  fancy: { style.3d: true; style.double-border: true }
}
vars: {
  fancy: { style.3d: true; style.double-border: true }
}
*.style.3d: true
*.style.double-border: true
rect: { shape: rectangle }
ov: { shape: oval }
cyl: { shape: cylinder }
cls_ov: { shape: oval; class: fancy; style.fill: blue }
cls_cyl: { shape: cylinder; class: fancy }
var_cyl: { ...${fancy}; shape: cylinder }
imp_cyl: { ...@fancy; shape: cylinder }
field_imp: @fancy
field_imp.shape: cylinder
base_rect: {
  shape: rectangle
  style.3d: true
  style.double-border: true
}
scenarios: {
  s1: {
    base_rect.shape: cylinder
  }
}
`, map[string]string{
			"fancy.d2": "style.3d: true\nstyle.double-border: true\n",
		})

		require.NotNil(t, findObject(t, g, "rect").Style.ThreeDee)
		require.NotNil(t, findObject(t, g, "rect").Style.DoubleBorder)
		require.Nil(t, findObject(t, g, "ov").Style.ThreeDee)
		require.NotNil(t, findObject(t, g, "ov").Style.DoubleBorder)
		require.Nil(t, findObject(t, g, "cyl").Style.ThreeDee)
		require.Nil(t, findObject(t, g, "cyl").Style.DoubleBorder)
		require.Nil(t, findObject(t, g, "cls_ov").Style.ThreeDee)
		require.Nil(t, findObject(t, g, "cls_cyl").Style.ThreeDee)
		require.Nil(t, findObject(t, g, "cls_cyl").Style.DoubleBorder)
		require.Nil(t, findObject(t, g, "var_cyl").Style.ThreeDee)
		require.Nil(t, findObject(t, g, "imp_cyl").Style.ThreeDee)
		require.Nil(t, findObject(t, g, "field_imp").Style.ThreeDee)

		s1Rect := findObject(t, g.Scenarios[0], "base_rect")
		require.Nil(t, s1Rect.Style.ThreeDee)
		require.Nil(t, s1Rect.Style.DoubleBorder)
	})

	t.Run("explicit 3d and double-border still error with accurate line after lazy glob", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, "*.style.3d: true\na.style.3d: true\na.shape: oval", `index.d2:2:1: key "3d" can only be applied to squares, rectangles, and hexagons`)
		compileImplicitErr(t, `a: { shape: cylinder; style.double-border: true }`, `key "double-border" can only be applied to squares, rectangles, circles, ovals`)
		compileImplicitErr(t, "*.style.3d: notabool\na: { shape: oval }", "expected \"3d\" to be true or false")
		compileImplicitErr(t, "vars.flag: true\na: { shape: oval; style.3d: ${flag} }", `key "3d" can only be applied to squares, rectangles, and hexagons`)
		compileImplicitErr(t, "vars.d2-legend: { a: { shape: oval; style.3d: true } }\nx", `key "3d" can only be applied to squares, rectangles, and hexagons`)
	})

	t.Run("unequal width and height on circle and square when implicit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  wide: { width: 200; height: 100 }
}
*.width: 200
*.height: 100
rect: { shape: rectangle }
circ: { shape: circle }
circ_explicit_w: { shape: circle; width: 120 }
sq_explicit_h: { shape: square; height: 90 }
cls_circ: { shape: circle; class: wide }
base_box: {
  shape: rectangle
  width: 200
  height: 100
}
scenarios: {
  s1: {
    base_box.shape: circle
  }
}
`, nil)
		require.Equal(t, "200", findObject(t, g, "rect").WidthAttr.Value)
		require.Equal(t, "100", findObject(t, g, "rect").HeightAttr.Value)
		require.Nil(t, findObject(t, g, "circ").WidthAttr)
		require.Nil(t, findObject(t, g, "circ").HeightAttr)
		require.Equal(t, "120", findObject(t, g, "circ_explicit_w").WidthAttr.Value)
		require.Nil(t, findObject(t, g, "circ_explicit_w").HeightAttr)
		require.Nil(t, findObject(t, g, "sq_explicit_h").WidthAttr)
		require.Equal(t, "90", findObject(t, g, "sq_explicit_h").HeightAttr.Value)
		require.Nil(t, findObject(t, g, "cls_circ").WidthAttr)
		require.Nil(t, findObject(t, g, "cls_circ").HeightAttr)
		s1Box := findObject(t, g.Scenarios[0], "base_box")
		require.Nil(t, s1Box.WidthAttr)
		require.Nil(t, s1Box.HeightAttr)
	})

	t.Run("explicit unequal circle dimensions still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `a: { shape: circle; width: 100; height: 200 }`, "width and height must be equal for circle shapes")
		compileImplicitErr(t, "*.width: nope\na", "non-integer width")
	})

	t.Run("constraint on non-sql-table when implicit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  pk: { constraint: [primary-key; unique] }
}
*.constraint: primary-key
a: { shape: rectangle }
b: { shape: rectangle; class: pk }
t: { shape: sql_table; id: int }
`, nil)
		require.Empty(t, findObject(t, g, "a").Constraint)
		require.Empty(t, findObject(t, g, "b").Constraint)
	})

	t.Run("explicit constraint on non-sql-table still errors", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `a: { shape: rectangle; constraint: primary-key }`, `"constraint" keyword can only be used in "sql-table" shapes`)
	})
}

func TestImplicitPositioningAndNearAndLabels(t *testing.T) {
	t.Parallel()

	t.Run("near via glob, class, and deleted target in scenario", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
**.near: top-center
outer: {
  inner
}
outer -> outer.inner
target
pinned: {
  near: target
}
free_root
scenarios: {
  s1: {
    target: null
  }
}
`, nil)
		require.Nil(t, findObject(t, g, "outer").NearKey)
		require.Nil(t, findObject(t, g, "outer.inner").NearKey)
		require.Nil(t, findObject(t, g, "target").NearKey)
		require.NotNil(t, findObject(t, g, "pinned").NearKey)
		require.NotNil(t, findObject(t, g, "free_root").NearKey)
		require.Nil(t, findObject(t, g.Scenarios[0], "pinned").NearKey)
	})

	t.Run("near to ancestor, descendant, grid cell, sequence actor when implicit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
grid: {
  grid-columns: 2
  c1
  c2
}
seq: {
  shape: sequence-diagram
  a -> b
}
**.near: grid.c1
other: {
  shape: rectangle
}
`, nil)
		require.Nil(t, findObject(t, g, "other").NearKey)
		require.Nil(t, findObject(t, g, "grid").NearKey)
	})

	t.Run("constant near on a grid cell when implicit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes.pinned.near: top-center
title.class: pinned
regions: {
  grid-map: | east west |
  east.class: pinned
}
hosts: {
  *.near: top-center
  grid-rows: 1
  small.width: fit
  large
}
`, nil)
		require.NotNil(t, findObject(t, g, "title").NearKey)
		require.Nil(t, findObject(t, g, "regions.east").NearKey)
		require.True(t, findObject(t, g, "hosts.small").GridSizing.FitWidth)
	})

	t.Run("top and left inside grid, hierarchy, and sequence diagram when implicit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
**.top: 10
**.left: 20
free
g: {
  grid-columns: 2
  cell
}
h: {
  shape: hierarchy
  node
}
seq: {
  shape: sequence-diagram
  a -> b
}
`, nil)
		require.Equal(t, "10", findObject(t, g, "free").Top.Value)
		require.Nil(t, findObject(t, g, "g.cell").Top)
		require.Nil(t, findObject(t, g, "g.cell").Left)
		require.Nil(t, findObject(t, g, "h.node").Top)
		require.Nil(t, findObject(t, g, "seq.a").Top)
	})

	t.Run("explicit invalid near and top/left still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `a: { b: { near: top-center } }`, "constant near keys can only be set on root level shapes")
		compileImplicitErr(t, `a: { near: missing }`, `near key "missing" must be the absolute path`)
		compileImplicitErr(t, `g: { grid-columns: 2; a: { top: 10 } }`, `position keywords cannot be used with grids`)
		compileImplicitErr(t, `seq: { shape: sequence-diagram; a: { top: 10 }; a -> b }`, `position keywords cannot be used inside shape "sequence-diagram"`)
		compileImplicitErr(t, "*.top: -5\na", "top must be a non-negative integer")
	})

	t.Run("empty text label and multiline sql-table label when implicit", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  blank: { label: "" }
  multi: { label: "line1\nline2" }
}
t1: "Hello" { shape: text; class: blank }
t2: { shape: text; class: blank }
sql1: "Users" { shape: sql_table; class: multi; id: int }
sql2: { shape: sql_table; class: multi; id: int }
`, nil)
		require.Equal(t, "Hello", findObject(t, g, "t1").Label.Value)
		require.Equal(t, "t2", findObject(t, g, "t2").Label.Value)
		require.Equal(t, "Users", findObject(t, g, "sql1").Label.Value)
		require.Equal(t, "sql2", findObject(t, g, "sql2").Label.Value)
	})

	t.Run("explicit invalid text and sql-table labels still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `t: "" { shape: text }`, "shape text must have a non-empty label")
		compileImplicitErr(t, "t: \"a\\nb\" { shape: sql_table; id: int }", "shape sql-table cannot have newlines in label")
	})
}

func TestImplicitArrowheadsELKIconsAnnotations(t *testing.T) {
	t.Parallel()

	t.Run("arrowheads, elk-layer-constraint, icon.shape, icon.style.animated, icon.near", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  edge_style: {
    source-arrowhead.shape: diamond
    target-arrowhead.shape: triangle
    icon.shape: circle
    icon.style.animated: 2/s
  }
  layered: {
    elk-layer-constraint: first
  }
}
vars: {
  root_attrs: {
    elk-layer-constraint: first
  }
}
...${root_attrs}
a: { class: [edge_style; layered]; icon: https://example.com/a.svg }
b: { icon: https://example.com/b.svg }
a -> b: { class: [edge_style; layered] }
b -> a: { icon: https://example.com/c.svg }
(* -> *)[*].icon.shape: circle
(* -> *)[*].icon.near: top-left
`, nil)
		require.Equal(t, "", g.Root.ELKLayerConstraint)
		require.Equal(t, "FIRST", findObject(t, g, "a").ELKLayerConstraint)
		require.Len(t, g.Edges, 2)
		// First edge has class icon.shape: circle + animated: 2/s, icon.near cleared (static/no-label).
		require.NotNil(t, g.Edges[0].IconShape)
		require.Equal(t, "circle", g.Edges[0].IconShape.Value)
		require.Equal(t, "2/s", g.Edges[0].IconStyle.Animated.Value)
		// Second edge has explicit URL which beats implicit glob icon.shape, and implicit icon.near cleared.
		require.NotNil(t, g.Edges[1].Icon)
		require.Nil(t, g.Edges[1].IconShape)
		require.Nil(t, g.Edges[1].IconPosition)
	})

	t.Run("explicit icon.shape beats implicit glob or inherited icon URL", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
(* -> *)[*].icon: https://example.com/default.svg
a -> b: { icon.shape: diamond }
b -> c: { icon: https://example.com/base.svg }
scenarios: {
  s1: {
    (b -> c)[0].icon.shape: circle
  }
}
`, nil)
		require.Nil(t, g.Edges[0].Icon)
		require.NotNil(t, g.Edges[0].IconShape)
		require.Equal(t, "diamond", g.Edges[0].IconShape.Value)

		s1Edge := g.Scenarios[0].Edges[1]
		require.Nil(t, s1Edge.Icon)
		require.NotNil(t, s1Edge.IconShape)
		require.Equal(t, "circle", s1Edge.IconShape.Value)
	})

	t.Run("explicit arrowheads, elk, and icons still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `a.target-arrowhead.shape: triangle`, `"target-arrowhead" can only be used on connections`)
		compileImplicitErr(t, `elk-layer-constraint: first`, "elk-layer-constraint can only be set on shapes")
		compileImplicitErr(t, `a -> b: { elk-layer-constraint: first }`, "elk-layer-constraint can only be set on shapes")
		compileImplicitErr(t, "classes.bad: { elk-layer-constraint: bogus }\na -> b: { class: bad }", "elk-layer-constraint expects first, last or none")
		compileImplicitErr(t, `a.icon.shape: circle`, "icon.shape is only supported on connections")
		compileImplicitErr(t, "*.icon.shape: bogus\na", "connection icon.shape must be one of")
		compileImplicitErr(t, `a -> b: { icon: https://example.com/a.svg; icon.shape: circle }`, "connection icon cannot specify both an image URL and a shape")
		compileImplicitErr(t, "classes.bad: { icon: https://example.com/a.svg; icon.shape: circle }\na -> b: { class: bad }", "connection icon cannot specify both an image URL and a shape")
		compileImplicitErr(t, `a -> b: { icon.shape: circle; icon.near: top-left }`, "connection icon.near must be a position on the connection")
	})

	t.Run("annotations via glob, class, and var spread", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
vars: {
  pen: { stroke: red; fill: blue }
  caption_opts: { shape: circle; near: top-center }
}
classes: {
  conn_mark: { annotation.shape: trace }
  shape_mark: { annotation.shape: circle }
  hi: { annotation.shape: highlight }
}
annotation: "Board caption" {
  ...${caption_opts}
}
a: { class: conn_mark }
b: {
  annotation: "Note" {
    style: { ...${pen} }
  }
}
a -> b: { class: shape_mark }
b -> a: { class: hi }
a -> b: "labeled" { class: hi }
`, nil)
		require.NotNil(t, g.Root.Annotation)
		require.Equal(t, "Board caption", g.Root.Annotation.Label.Value)
		require.Nil(t, g.Root.Annotation.Shape)
		require.Nil(t, g.Root.Annotation.Position)

		require.Nil(t, findObject(t, g, "a").Annotation)
		require.NotNil(t, findObject(t, g, "b").Annotation)
		require.Equal(t, "red", findObject(t, g, "b").Annotation.Stroke.Value)

		require.Nil(t, g.Edges[0].Annotation)
		require.Nil(t, g.Edges[1].Annotation)
		require.NotNil(t, g.Edges[2].Annotation)
		require.Equal(t, "highlight", g.Edges[2].Annotation.Shape.Value)
	})

	t.Run("explicit invalid annotations still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `a.annotation.shape: trace`, `annotation shape "trace" follows a connection`)
		compileImplicitErr(t, `a -> b: { annotation.shape: circle }`, `annotation shape "circle" marks a shape`)
		compileImplicitErr(t, `a -> b: { annotation.shape: highlight }`, `annotation shape "highlight" runs over a label`)
		compileImplicitErr(t, `annotation: { shape: circle }`, "a board's annotation is its caption and has no shape")
		compileImplicitErr(t, `annotation: { near: top-center }`, "a board's annotation is its caption and is always placed below the diagram")
		compileImplicitErr(t, `a.annotation.style.fill: red`, `an annotation can only style its "stroke"`)
		compileImplicitErr(t, "classes.bad: { annotation.style.fill: red }\na.class: bad", `an annotation can only style its "stroke"`)
	})
}

func TestImplicitChildrenAndSequenceDiagramApplicability(t *testing.T) {
	t.Parallel()

	t.Run("glob and spread children skipped on childless shapes", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
classes: {
  pic: { shape: image; icon: https://example.com/a.png }
}
vars: {
  with_child: { extra }
}
img1: { shape: image; icon: https://example.com/a.png; ...${with_child} }
img2: { class: pic }
tbl: { shape: sql_table; id: int }
cls: { shape: class; field: string }
**: { extra }
`, nil)
		require.Empty(t, findObject(t, g, "img1").ChildrenArray)
		require.Empty(t, findObject(t, g, "img2").ChildrenArray)
		require.NotNil(t, findObject(t, g, "tbl").SQLTable)
		require.NotNil(t, findObject(t, g, "cls").Class)
	})

	t.Run("explicit and inherited children on childless shapes still error", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `img: { shape: image; icon: https://example.com/a.png; child }`, "image shapes cannot have children")
		compileImplicitErr(t, "a: { child }\nscenarios.s1: { a.shape: image; a.icon: https://example.com/a.png }", "image shapes cannot have children")
		compileImplicitErr(t, `t: { shape: sql_table; col: { sub } }`, "sql-table columns cannot have children")
		compileImplicitErr(t, `c: { shape: class; f: { sub } }`, "class fields cannot have children")
	})

	t.Run("inherited connections skipped below class and table members", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
Backend: { API: { auth -> billing } }
Web -> Backend
scenarios: {
  class: { Backend.shape: class }
  table: { Backend.shape: sql_table }
}
`, nil)
		for _, board := range g.Scenarios {
			require.Len(t, board.Objects, 2)
			require.Len(t, board.Edges, 1)
		}
		require.Len(t, findObject(t, g.Scenarios[0], "Backend").Class.Fields, 1)
		require.Len(t, findObject(t, g.Scenarios[1], "Backend").SQLTable.Columns, 1)
		compileImplicitErr(t, `c: { shape: class; f: { a -> b } }`, "class fields cannot have children")
	})

	t.Run("sequence diagram v2 applicability via globs and classes", func(t *testing.T) {
		t.Parallel()
		g := compileImplicit(t, `
**.label.style.fill: red
**.width: 200
**.near: top-center
*.direction: right
seq.**.shape: rectangle
outer_box
seq: {
  shape: sequence-diagram
  alt: {
    shape: edge-group { branched: true }
    ok: {
      a -> b: hi
    }
  }
  cp: {
    shape: sequence-diagram-checkpoint
  }
  a.note: { shape: page }
}
(* -> *)[*].label.near: top-left
`, nil)
		seq := findObject(t, g, "seq")
		require.Equal(t, "", seq.Direction.Value)
		alt := findObject(t, g, "seq.alt")
		require.Nil(t, alt.WidthAttr)
		require.NotNil(t, alt.LabelFill)
		require.Equal(t, "red", alt.LabelFill.Value)
		cp := findObject(t, g, "seq.cp")
		require.Nil(t, cp.NearKey)
		require.Nil(t, findObject(t, g, "seq.a").LabelFill)
		require.Nil(t, findObject(t, g, "outer_box").LabelFill)
		require.Len(t, g.Edges, 1)
		require.Nil(t, g.Edges[0].LabelPosition)
	})

	t.Run("explicit sequence diagram v2 errors still fire", func(t *testing.T) {
		t.Parallel()
		compileImplicitErr(t, `shape: sequence-diagram; direction: right; a -> b`, "direction must be down")
		compileImplicitErr(t, `shape: sequence-diagram; grp: { shape: edge-group; width: 200; a -> b }`, "edge-group width is determined by its participants")
		compileImplicitErr(t, `shape: sequence-diagram; cp: { shape: sequence-diagram-checkpoint; near: top-center }; a -> b`, "sequence-diagram-checkpoint is positioned by its declaration on the timeline")
		compileImplicitErr(t, `shape: sequence-diagram; alt: { shape: edge-group { branched: true }; ok: { shape: rectangle; a -> b } }`, "a branch cannot have a shape")
		compileImplicitErr(t, `shape: sequence-diagram; a -> b: hi { label.near: top-left }`, "sequence message label.near must use")
		compileImplicitErr(t, `shape: sequence-diagram; a: { label.style.fill: red }; a -> b`, "label.style.fill is only supported on sequence diagram edge-groups")
	})
}

func TestImplicitUnresolvedBoardLinkWarningSuppressed(t *testing.T) {
	t.Parallel()

	collectWarnings := func(src string) []d2ast.Error {
		var warnings []d2ast.Error
		ctx := d2compiler.WithWarningHandler(context.Background(), func(w d2ast.Error) {
			warnings = append(warnings, w)
		})
		_, _, err := d2compiler.Compile("index.d2", strings.NewReader(src), &d2compiler.CompileOptions{
			Context: ctx,
		})
		require.NoError(t, err)
		return warnings
	}

	// Implicit links (glob, class, var spread) should not warn in normal CLI mode.
	warnings := collectWarnings(`
classes: {
  nav: { link: layers.missing }
}
vars: {
  nav: { link: layers.missing }
}
*.link: layers.missing
a
b.class: nav
c: { ...${nav} }
`)
	require.Empty(t, warnings)

	// Explicit unresolved link must still warn.
	explicitWarnings := collectWarnings(`a.link: layers.missing`)
	require.Len(t, explicitWarnings, 1)
	require.Contains(t, explicitWarnings[0].Message, `board link "layers.missing" has no matching board`)
}
