package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func TestImageShapeOptions(t *testing.T) {
	const source = `
vars.photo: "./local photo.png"
classes.poster: {
  shape: image {
    src: ./default.png
    fit: contain
    position: top-left
  }
}
classes.rounded: {shape: image; icon.style.border-radius: 7}
primary: {
  class: poster
  icon: ./ignored.svg {
    style.border-radius: 4
  }
  shape.src: ${photo}
  shape.fit: cover
}
independent: {
  class: rounded
  shape: image {src: ./art.svg; position: bottom-center}
}
fallback: {
  shape: image {fit: scale-down}
  icon: ./fallback.png
}
clear: {
  class: poster
  shape.src: null
  icon: ./legacy.png
}
scenarios.native: {
  primary.shape.fit: none
  primary.shape.position: center
  independent.shape.src: null
  independent.icon: ./alternate.svg
}
`
	graph, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertShape := func(obj *d2graph.Object, path string, fit d2target.ImageFit, anchor d2target.ImagePosition, radius string) {
		t.Helper()
		if obj.Icon == nil || obj.Icon.Path != path || obj.ImageFit != fit || obj.ImagePosition != anchor {
			t.Fatalf("image %s: path=%v fit=%q position=%q", obj.ID, obj.Icon, obj.ImageFit, obj.ImagePosition)
		}
		if radius != "" && (obj.IconStyle.BorderRadius == nil || obj.IconStyle.BorderRadius.Value != radius) {
			t.Fatalf("image %s lost radius %s", obj.ID, radius)
		}
	}
	assertShape(graph.Objects[0], "./local photo.png", d2target.ImageCover, "top-left", "4")
	assertShape(graph.Objects[1], "./art.svg", "", "bottom-center", "7")
	assertShape(graph.Objects[2], "./fallback.png", d2target.ImageScaleDown, "", "")
	assertShape(graph.Objects[3], "./default.png", d2target.ImageContain, "top-left", "")
	assertShape(graph.Scenarios[0].Objects[0], "./local photo.png", d2target.ImageNone, "center", "4")
	assertShape(graph.Scenarios[0].Objects[1], "./alternate.svg", "", "bottom-center", "7")
}

func TestImageShapeSourceFromImports(t *testing.T) {
	files := fstest.MapFS{
		"library/pictures.d2": {Data: []byte(`
local: {
  shape: image {src: "./my picture.png"; fit: fill}
}
remote: {
  shape: image
  shape.src: https://example.com/picture.png?a=1&b=2
}
plain.src: untouched
`)},
	}
	graph, _, err := d2compiler.Compile("main.d2", strings.NewReader("...@library/pictures"), &d2compiler.CompileOptions{FS: files})
	if err != nil {
		t.Fatal(err)
	}
	if got := graph.Objects[0].Icon.Path; got != "library/my picture.png" {
		t.Fatalf("import-relative src = %q", got)
	}
	if got := graph.Objects[1].Icon.String(); got != "https://example.com/picture.png?a=1&b=2" {
		t.Fatalf("remote src = %q", got)
	}
	if got := graph.Objects[2].ChildrenArray[0].Label.Value; got != "untouched" {
		t.Fatalf("ordinary src label = %q", got)
	}
}

func TestInvalidImageShapeOptions(t *testing.T) {
	for _, item := range []struct{ options, diagnostic string }{
		{"src: x.png; fit: unknown", "shape.fit must be"},
		{"src: x.png; position: bottom", "shape.position must be"},
		{"src: [x.png]", "shape.src requires a single value"},
		{"src: \"\"", "shape.src requires an image URL or file path"},
		{"src: x.png; crop: 1", "unknown image shape option"},
		{"src: x.png; a -> b", "shape options cannot contain connections"},
	} {
		t.Run(item.options, func(t *testing.T) {
			src := "node: {shape: image {" + item.options + "}}"
			_, _, err := d2compiler.Compile("img.d2", strings.NewReader(src), nil)
			if err == nil || !strings.Contains(err.Error(), item.diagnostic) {
				t.Fatalf("got %v, want %q", err, item.diagnostic)
			}
		})
	}
}

func TestInheritedImageShapeRequiresSource(t *testing.T) {
	for _, node := range []string{
		"photo: {class: thumbnail}",
		"photo: {class: thumbnail; shape.position: center}",
		`photo: {shape: image; icon: ""}`,
		`photo: {shape: image; icon: "   "}`,
	} {
		t.Run(node, func(t *testing.T) {
			source := "classes.thumbnail: {shape: image {fit: cover}}\n" + node
			_, _, err := d2compiler.Compile("photo.d2", strings.NewReader(source), nil)
			if err == nil || !strings.Contains(err.Error(), "photo.d2:2:") ||
				!strings.Contains(err.Error(), `image shape requires "shape.src" or "icon"`) {
				t.Fatalf("expected a missing source diagnostic on the object, got %v", err)
			}
		})
	}
}

func TestLegendImageShapeValidation(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		cases := []struct {
			name       string
			source     string
			wantLine   int
			wantMsg    string
			wantErrors int
		}{
			{
				name: "missing_source",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image }
}
a`,
				wantLine:   2,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name:       "dotted_key_missing_source",
				source:     "vars.d2-legend.pic.shape: image\na",
				wantLine:   1,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "empty_icon",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image; icon: "" }
}
a`,
				wantLine:   2,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "whitespace_icon",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image; icon: "   " }
}
a`,
				wantLine:   2,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "empty_shape_src",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image { src: "" } }
}
a`,
				wantLine:   2,
				wantMsg:    "image shape.src requires an image URL or file path",
				wantErrors: 1,
			},
			{
				name: "class_without_source",
				source: `classes.img: { shape: image }
vars.d2-legend: {
  pic: My Pic { class: img }
}
a`,
				wantLine:   3,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "class_with_empty_icon",
				source: `classes.img: { shape: image; icon: "" }
vars.d2-legend: {
  pic: My Pic { class: img }
}
a`,
				wantLine:   3,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "class_icon_cleared_by_empty_icon",
				source: `classes.img: { shape: image; icon: https://example.com/a.png }
vars.d2-legend: {
  pic: My Pic { class: img; icon: "" }
}
a`,
				wantLine:   3,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "nested_container_missing_source",
				source: `vars.d2-legend: {
  group: {
    pic: My Pic { shape: image }
  }
}
a`,
				wantLine:   3,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "layer_legend_missing_source",
				source: `a
layers.detail: {
  vars.d2-legend: {
    pic: My Pic { shape: image }
  }
  b
}`,
				wantLine:   4,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "scenario_legend_missing_source",
				source: `a
scenarios.alt: {
  vars.d2-legend: {
    pic: My Pic { shape: image }
  }
}`,
				wantLine:   4,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "step_legend_missing_source",
				source: `a
steps.step1: {
  vars.d2-legend: {
    pic: My Pic { shape: image }
  }
}`,
				wantLine:   4,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "scenario_clears_inherited_icon",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image; icon: https://example.com/a.png }
}
a
scenarios.alt: {
  vars.d2-legend.pic.icon: null
}`,
				wantLine:   6,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "scenario_clears_inherited_src",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image { src: https://example.com/a.png } }
}
a
scenarios.alt: {
  vars.d2-legend.pic.shape.src: null
}`,
				wantLine:   2,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 1,
			},
			{
				name: "alongside_main_board_error",
				source: `bad.style.opacity: 7
vars.d2-legend: {
  pic: My Pic { shape: image }
}`,
				wantLine:   3,
				wantMsg:    `image shape requires "shape.src" or "icon"`,
				wantErrors: 2,
			},
			{
				name: "empty_shape_src_inherited_into_scenario",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image { src: "" } }
}
a
scenarios.alt: {}`,
				wantLine:   2,
				wantMsg:    "image shape.src requires an image URL or file path",
				wantErrors: 1,
			},
			{
				name: "shared_broken_class_with_main_board",
				source: `classes.bad: { shape: image { src: "" } }
a: { class: bad }
vars.d2-legend: {
  pic: My Pic { class: bad }
}`,
				wantLine:   1,
				wantMsg:    "image shape.src requires an image URL or file path",
				wantErrors: 1,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := d2compiler.Compile("legend.d2", strings.NewReader(tc.source), nil)
				if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
					t.Fatalf("Compile() err = %v, want substring %q", err, tc.wantMsg)
				}

				report, valErr := d2compiler.Validate("legend.d2", strings.NewReader(tc.source), nil)
				if valErr != nil {
					t.Fatalf("Validate() unexpected error: %v", valErr)
				}
				if report.Valid || report.ErrorCount != tc.wantErrors {
					t.Fatalf("Validate() report = %+v, want valid=false error_count=%d", report, tc.wantErrors)
				}
				found := false
				for _, d := range report.Diagnostics {
					if d.Severity == "error" && d.File == "legend.d2" && d.Line == tc.wantLine && strings.Contains(d.Message, tc.wantMsg) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("Validate() diagnostics = %+v, want error at legend.d2:%d containing %q", report.Diagnostics, tc.wantLine, tc.wantMsg)
				}
			})
		}
	})

	t.Run("valid", func(t *testing.T) {
		const wantURL = "https://example.com/a.png"
		cases := []struct {
			name            string
			source          string
			wantScenarioURL string
		}{
			{
				name: "shape_src",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image { src: https://example.com/a.png } }
}
a`,
			},
			{
				name: "icon",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image; icon: https://example.com/a.png }
}
a`,
			},
			{
				name: "class_with_src",
				source: `classes.img: { shape: image { src: https://example.com/a.png } }
vars.d2-legend: {
  pic: My Pic { class: img }
}
a`,
			},
			{
				name: "class_with_icon",
				source: `classes.img: { shape: image; icon: https://example.com/a.png }
vars.d2-legend: {
  pic: My Pic { class: img }
}
a`,
			},
			{
				name: "class_shape_with_entry_src",
				source: `classes.img: { shape: image }
vars.d2-legend: {
  pic: My Pic { class: img; shape.src: https://example.com/a.png }
}
a`,
			},
			{
				name: "shape_src_overrides_empty_icon",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image { src: https://example.com/a.png }; icon: "" }
}
a`,
			},
			{
				name: "mixed_legend_entries",
				source: `vars.d2-legend: "Legend Title" {
  pic: My Pic { shape: image { src: https://example.com/a.png; fit: cover; position: top-left } }
  box: Service { style.fill: "#eef" }
  hidden: "" { style.opacity: 0 }
  a -> b: Flow { style.stroke-dash: 4 }
}
a`,
			},
			{
				name: "scenario_switches_src_to_icon",
				source: `vars.d2-legend: {
  pic: My Pic { shape: image { src: https://example.com/a.png } }
}
a
scenarios.alt: {
  vars.d2-legend.pic.shape.src: null
  vars.d2-legend.pic.icon: https://example.com/b.png
}`,
				wantScenarioURL: "https://example.com/b.png",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(tc.source), nil)
				if err != nil {
					t.Fatalf("Compile() unexpected error: %v", err)
				}
				if g.Legend == nil || len(g.Legend.Objects) == 0 {
					t.Fatalf("expected legend objects, got %+v", g.Legend)
				}
				pic := g.Legend.Objects[0]
				if pic.Shape.Value != d2target.ShapeImage || pic.Icon == nil || pic.Icon.String() != wantURL {
					t.Fatalf("legend pic = shape %q icon %v, want image %q", pic.Shape.Value, pic.Icon, wantURL)
				}
				if tc.wantScenarioURL != "" {
					if len(g.Scenarios) == 0 || g.Scenarios[0].Legend == nil || len(g.Scenarios[0].Legend.Objects) == 0 {
						t.Fatalf("expected scenario legend objects, got %+v", g.Scenarios)
					}
					spic := g.Scenarios[0].Legend.Objects[0]
					if spic.Shape.Value != d2target.ShapeImage || spic.Icon == nil || spic.Icon.String() != tc.wantScenarioURL {
						t.Fatalf("scenario legend pic = shape %q icon %v, want image %q", spic.Shape.Value, spic.Icon, tc.wantScenarioURL)
					}
				}

				report, valErr := d2compiler.Validate("legend.d2", strings.NewReader(tc.source), nil)
				if valErr != nil {
					t.Fatalf("Validate() unexpected error: %v", valErr)
				}
				if !report.Valid || report.ErrorCount != 0 {
					t.Fatalf("Validate() report = %+v, want valid", report)
				}
			})
		}
	})
}

func TestLegendNullOverrides(t *testing.T) {
	t.Run("shape_fit_and_position_null", func(t *testing.T) {
		const source = `vars.d2-legend: {
  pic: My Pic { shape: image { src: https://example.com/a.png; fit: cover; position: top-left } }
}
a
scenarios.reset: {
  vars.d2-legend.pic.shape.fit: null
  vars.d2-legend.pic.shape.position: null
}`
		g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		rootPic := g.Legend.Objects[0]
		if rootPic.ImageFit != d2target.ImageCover || rootPic.ImagePosition != "top-left" {
			t.Fatalf("root legend pic fit=%q position=%q, want cover/top-left", rootPic.ImageFit, rootPic.ImagePosition)
		}
		altPic := g.Scenarios[0].Legend.Objects[0]
		if altPic.ImageFit != "" || altPic.ImagePosition != "" {
			t.Fatalf("scenario legend pic fit=%q position=%q, want empty/empty", altPic.ImageFit, altPic.ImagePosition)
		}
		if altPic.Icon == nil || altPic.Icon.String() != "https://example.com/a.png" {
			t.Fatalf("scenario legend pic icon=%v, want https://example.com/a.png", altPic.Icon)
		}
	})

	t.Run("connection_icon_null_and_shape_switch", func(t *testing.T) {
		const source = `classes.packet: { icon.shape: diamond }
vars.d2-legend: {
  a -> b: Flow { icon: https://example.com/a.png }
  c -> d: Packet { icon.shape: circle }
  e -> f: Cleared { class: packet; icon: null }
}
x
scenarios.alt: {
  vars.d2-legend.(a -> b)[0].icon: null
  vars.d2-legend.(a -> b)[0].icon.shape: circle
  vars.d2-legend.(c -> d)[0].icon.shape: null
  vars.d2-legend.(c -> d)[0].icon: https://example.com/b.png
}`
		g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		if g.Legend.Edges[2].Icon != nil || g.Legend.Edges[2].IconShape != nil {
			t.Fatalf("root edge 2 = icon %v shape %+v, want nil icon and nil shape", g.Legend.Edges[2].Icon, g.Legend.Edges[2].IconShape)
		}
		edges := g.Scenarios[0].Legend.Edges
		if len(edges) != 3 {
			t.Fatalf("expected 3 scenario legend edges, got %d", len(edges))
		}
		if edges[0].Icon != nil || edges[0].IconShape == nil || edges[0].IconShape.Value != "circle" {
			t.Fatalf("edge 0 = icon %v shape %+v, want nil icon and circle shape", edges[0].Icon, edges[0].IconShape)
		}
		if edges[1].Icon == nil || edges[1].Icon.String() != "https://example.com/b.png" || edges[1].IconShape != nil {
			t.Fatalf("edge 1 = icon %v shape %+v, want https://example.com/b.png and nil shape", edges[1].Icon, edges[1].IconShape)
		}
		if edges[2].Icon != nil || edges[2].IconShape != nil {
			t.Fatalf("edge 2 = icon %v shape %+v, want nil icon and nil shape", edges[2].Icon, edges[2].IconShape)
		}
	})

	t.Run("non_image_icon_null_clears_border_radius", func(t *testing.T) {
		const source = `vars.d2-legend: {
  box: Box { icon: https://example.com/a.png { style.border-radius: 6 } }
}
x
scenarios.alt: {
  vars.d2-legend.box.icon: null
}`
		g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		rootBox := g.Legend.Objects[0]
		if rootBox.Icon == nil || rootBox.IconStyle.BorderRadius == nil || rootBox.IconStyle.BorderRadius.Value != "6" {
			t.Fatalf("root box = icon %v radius %+v, want icon and radius 6", rootBox.Icon, rootBox.IconStyle.BorderRadius)
		}
		altBox := g.Scenarios[0].Legend.Objects[0]
		if altBox.Icon != nil || altBox.IconStyle.BorderRadius != nil {
			t.Fatalf("scenario box = icon %v radius %+v, want nil icon and nil radius", altBox.Icon, altBox.IconStyle.BorderRadius)
		}
	})
}
