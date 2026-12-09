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
keep: {
  class: poster
  icon: ./ignored.png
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
	assertShape(graph.Objects[3], "./legacy.png", d2target.ImageContain, "top-left", "")
	assertShape(graph.Objects[4], "./default.png", d2target.ImageContain, "top-left", "")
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

	t.Run("non_image_class_icon_null_clears_border_radius", func(t *testing.T) {
		const source = `classes.art: { icon: https://example.com/a.png { style.border-radius: 6 } }
vars.d2-legend: {
  box: Box { class: art; icon: null }
}
x`
		g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		box := g.Legend.Objects[0]
		if box.Icon != nil || box.IconStyle.BorderRadius != nil {
			t.Fatalf("legend box = icon %v radius %+v, want nil icon and nil radius", box.Icon, box.IconStyle.BorderRadius)
		}
	})

	t.Run("image_class_icon_null_clears_border_radius", func(t *testing.T) {
		const source = `classes.art: { icon: https://example.com/a.png { style.border-radius: 6 } }
classes.rounded: { icon.style.border-radius: 7 }
vars.d2-legend: {
  from_art: Pic1 { class: art; shape: image { src: https://example.com/b.png }; icon: null }
  from_rounded: Pic2 { class: rounded; shape: image { src: https://example.com/b.png }; icon: null }
}
x`
		g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		if g.Legend == nil || len(g.Legend.Objects) != 2 {
			t.Fatalf("expected 2 legend objects, got %+v", g.Legend)
		}
		for _, obj := range g.Legend.Objects {
			if obj.Icon == nil || obj.Icon.String() != "https://example.com/b.png" {
				t.Fatalf("%s: got icon %v, want https://example.com/b.png", obj.ID, obj.Icon)
			}
			if obj.IconStyle.BorderRadius != nil {
				t.Fatalf("%s: got border-radius %+v, want nil", obj.ID, obj.IconStyle.BorderRadius)
			}
		}
	})
}

func TestImageShapeMixinIconStyle(t *testing.T) {
	const source = `
classes.rounded: { icon.style.border-radius: 7 }
classes.rounded12: { icon.style.border-radius: 12 }
classes.img: { shape: image { src: https://example.com/art.png } }
classes.art: { icon: https://example.com/old.png { style.border-radius: 4 } }
classes.styled_img: { shape: image { src: https://example.com/art.png; fit: cover }; icon.style.border-radius: 9 }

mixin_before_shape: { class: rounded; shape: image { src: https://example.com/art.png } }
field_before_shape: { icon.style.border-radius: 7; shape: image { src: https://example.com/art.png } }
multi_class: { class: [rounded; img] }
multi_class_override: { class: [rounded; rounded12; img] }
instance_override: { class: [rounded; img]; icon.style.border-radius: 15 }
interleaved_primary: { class: [rounded; art]; shape: image { src: https://example.com/new.png } }
interleaved_after_primary: { class: [rounded; art; rounded12]; shape: image { src: https://example.com/new.png } }
image_with_icon: { class: rounded; shape: image; icon: https://example.com/art.png }
non_image_no_icon: { class: rounded }
non_image_with_icon: { class: rounded; icon: https://example.com/art.png }
overridden_to_rect: { class: styled_img; shape: rectangle }
plain_icon_cleared: { icon: https://example.com/art.png { style.border-radius: 6 } }

vars.d2-legend: {
  rounded_pic: Pic { class: rounded; shape: image { src: https://example.com/art.png } }
}

scenarios.clear_plain: {
  plain_icon_cleared.icon: null
}
`
	g, _, err := d2compiler.Compile("mixin.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatalf("Compile() unexpected error: %v", err)
	}

	byID := make(map[string]*d2graph.Object, len(g.Objects))
	for _, obj := range g.Objects {
		byID[obj.ID] = obj
	}
	assertRadius := func(obj *d2graph.Object, want string) {
		t.Helper()
		if want == "" {
			if obj.IconStyle.BorderRadius != nil {
				t.Fatalf("%s: got radius %q, want nil", obj.ID, obj.IconStyle.BorderRadius.Value)
			}
			return
		}
		if obj.IconStyle.BorderRadius == nil || obj.IconStyle.BorderRadius.Value != want {
			t.Fatalf("%s: got radius %+v, want %q", obj.ID, obj.IconStyle.BorderRadius, want)
		}
	}

	assertRadius(byID["mixin_before_shape"], "7")
	assertRadius(byID["field_before_shape"], "7")
	assertRadius(byID["multi_class"], "7")
	assertRadius(byID["multi_class_override"], "12")
	assertRadius(byID["instance_override"], "15")
	assertRadius(byID["interleaved_primary"], "4")
	assertRadius(byID["interleaved_after_primary"], "12")
	assertRadius(byID["image_with_icon"], "7")
	assertRadius(byID["non_image_no_icon"], "")
	if byID["non_image_no_icon"].Icon != nil {
		t.Fatalf("non_image_no_icon: got icon %v, want nil", byID["non_image_no_icon"].Icon)
	}
	assertRadius(byID["non_image_with_icon"], "")
	assertRadius(byID["overridden_to_rect"], "")
	if byID["overridden_to_rect"].Icon != nil {
		t.Fatalf("overridden_to_rect: got icon %v, want nil", byID["overridden_to_rect"].Icon)
	}
	assertRadius(byID["plain_icon_cleared"], "6")

	if g.Legend == nil || len(g.Legend.Objects) != 1 {
		t.Fatalf("expected 1 legend object, got %+v", g.Legend)
	}
	assertRadius(g.Legend.Objects[0], "7")

	var clearedPlain *d2graph.Object
	for _, obj := range g.Scenarios[0].Objects {
		if obj.ID == "plain_icon_cleared" {
			clearedPlain = obj
			break
		}
	}
	if clearedPlain == nil || clearedPlain.Icon != nil || clearedPlain.IconStyle.BorderRadius != nil {
		t.Fatalf("scenario plain_icon_cleared = %+v, want nil icon and nil radius", clearedPlain)
	}

	t.Run("invalid_mixin_styles_still_error", func(t *testing.T) {
		for _, tc := range []struct {
			name, src, want string
		}{
			{
				name: "invalid_value",
				src:  "classes.bad: { icon.style.border-radius: -1 }\nb: { class: bad }",
				want: `expected "border-radius" to be a number greater or equal to 0`,
			},
			{
				name: "invalid_key",
				src:  "classes.bad: { icon.style.bogus: 5 }\nb: { class: bad }",
				want: `invalid style keyword: "bogus"`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := d2compiler.Compile("bad.d2", strings.NewReader(tc.src), nil)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Compile() err = %v, want substring %q", err, tc.want)
				}
			})
		}
	})
}

func TestImageShapeNullOverrides(t *testing.T) {
	t.Run("classes_scenarios_steps_and_options", func(t *testing.T) {
		const source = `
classes.poster: { shape: image { src: ./default.png; fit: cover; position: top-left } }
classes.clear_src: { shape.src: null }
classes.set_c: { shape.src: ./c.png }

clear_instance: { class: poster; shape.src: null; icon: ./override.png }
keep_default: { class: poster; icon: ./override.png }
reset_opts: { class: poster; shape.fit: null; shape.position: null }
case_insensitive: { class: poster; shape.SRC: null; shape.Fit: null; shape.POSITION: null; icon: ./upper.png }
quoted_does_not_clear: { class: poster; shape."src": null; icon: ./override.png }
multi_clear: { class: [poster; clear_src]; icon: ./override.png }
multi_reoverride: { class: [poster; clear_src; set_c]; icon: ./override.png }
reset_then_set: { class: poster; shape.src: null; shape.src: ./later.png }
local_clear: { shape: image { src: ./a.png }; shape.src: null; icon: ./b.png }
glob_target: { class: poster; icon: ./globbed.png }
glob_target.shape.src: null

scenarios.restore_in_scenario: {
  clear_instance.shape.src: ./scenario.png
  keep_default.shape.src: null
}

steps: {
  s1: {
    keep_default.shape.src: null
    keep_default.shape.fit: null
  }
  s2: {}
  s3: {
    keep_default.shape.src: ./step3.png
    keep_default.shape.fit: fill
  }
  s4: {
    keep_default.shape.src: null
  }
}

vars.d2-legend: {
  from_class_null: Pic { class: poster; shape.src: null; shape.fit: null; icon: ./legend.png }
  from_multi_class: Pic2 { class: [poster; clear_src]; icon: ./legend2.png }
}
`
		g, _, err := d2compiler.Compile("nulls.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}

		objByID := func(board *d2graph.Graph, id string) *d2graph.Object {
			t.Helper()
			for _, obj := range board.Objects {
				if obj.ID == id {
					return obj
				}
			}
			t.Fatalf("object %q not found in board %q", id, board.Name)
			return nil
		}
		assertImg := func(obj *d2graph.Object, wantPath string, wantFit d2target.ImageFit, wantPos d2target.ImagePosition) {
			t.Helper()
			if obj.Icon == nil || obj.Icon.Path != wantPath || obj.ImageFit != wantFit || obj.ImagePosition != wantPos {
				t.Fatalf("%s: got icon=%v fit=%q pos=%q, want path=%q fit=%q pos=%q",
					obj.ID, obj.Icon, obj.ImageFit, obj.ImagePosition, wantPath, wantFit, wantPos)
			}
		}

		assertImg(objByID(g, "clear_instance"), "./override.png", d2target.ImageCover, "top-left")
		assertImg(objByID(g, "keep_default"), "./default.png", d2target.ImageCover, "top-left")
		assertImg(objByID(g, "reset_opts"), "./default.png", "", "")
		assertImg(objByID(g, "case_insensitive"), "./upper.png", "", "")
		assertImg(objByID(g, "quoted_does_not_clear"), "./default.png", d2target.ImageCover, "top-left")
		assertImg(objByID(g, "multi_clear"), "./override.png", d2target.ImageCover, "top-left")
		assertImg(objByID(g, "multi_reoverride"), "./c.png", d2target.ImageCover, "top-left")
		assertImg(objByID(g, "reset_then_set"), "./later.png", d2target.ImageCover, "top-left")
		assertImg(objByID(g, "local_clear"), "./b.png", "", "")
		assertImg(objByID(g, "glob_target"), "./globbed.png", d2target.ImageCover, "top-left")

		s := g.Scenarios[0]
		assertImg(objByID(s, "clear_instance"), "./scenario.png", d2target.ImageCover, "top-left")
		assertImg(objByID(s, "keep_default"), "./override.png", d2target.ImageCover, "top-left")

		assertImg(objByID(g.Steps[0], "keep_default"), "./override.png", "", "top-left")
		assertImg(objByID(g.Steps[1], "keep_default"), "./override.png", "", "top-left")
		assertImg(objByID(g.Steps[2], "keep_default"), "./step3.png", d2target.ImageFill, "top-left")
		assertImg(objByID(g.Steps[3], "keep_default"), "./override.png", d2target.ImageFill, "top-left")

		if g.Legend == nil || len(g.Legend.Objects) != 2 {
			t.Fatalf("expected 2 legend objects, got %+v", g.Legend)
		}
		assertImg(g.Legend.Objects[0], "./legend.png", "", "top-left")
		assertImg(g.Legend.Objects[1], "./legend2.png", d2target.ImageCover, "top-left")
	})

	t.Run("spreads_imports_and_globs", func(t *testing.T) {
		files := fstest.MapFS{
			"clear.d2": {Data: []byte("shape.src: null\n")},
		}
		const source = `
vars: {
  clear_shape: { shape.src: null }
  clear_opt: { src: null }
  set_shape: { shape.src: ./from_var.png }
}
classes.poster: { shape: image { src: ./default.png; fit: cover } }

spread_clear: { class: poster; ...${clear_shape}; icon: ./override.png }
spread_clear_opt: { class: poster; shape: image { ...${clear_opt} }; icon: ./override.png }
spread_clear_then_set: { class: poster; ...${clear_shape}; ...${set_shape}; icon: ./override.png }
spread_set_then_clear: { class: poster; ...${set_shape}; ...${clear_shape}; icon: ./override.png }
spread_clear_then_local: { class: poster; ...${clear_shape}; shape.src: ./local.png; icon: ./override.png }
sub_then_null: ${set_shape}
sub_then_null: { class: poster; shape.src: null; icon: ./override.png }
import_spread_clear: { class: poster; shape.src: ./local.png; ...@clear; icon: ./override.png }
import_spread_then_local: { class: poster; ...@clear; shape.src: ./local.png; icon: ./override.png }
glob_a: { class: poster; icon: ./glob_a.png }
glob_*: { shape.src: null }
`
		g, _, err := d2compiler.Compile("spread.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: files})
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		byID := make(map[string]*d2graph.Object, len(g.Objects))
		for _, obj := range g.Objects {
			byID[obj.ID] = obj
		}
		want := map[string]string{
			"spread_clear":             "./override.png",
			"spread_clear_opt":         "./override.png",
			"spread_clear_then_set":    "./from_var.png",
			"spread_set_then_clear":    "./override.png",
			"spread_clear_then_local":  "./local.png",
			"sub_then_null":            "./override.png",
			"import_spread_clear":      "./override.png",
			"import_spread_then_local": "./local.png",
			"glob_a":                   "./default.png",
		}
		for id, wantPath := range want {
			obj := byID[id]
			if obj == nil || obj.Icon == nil || obj.Icon.Path != wantPath {
				t.Fatalf("%s: got icon %v, want %q", id, obj.Icon, wantPath)
			}
			if obj.ImageFit != d2target.ImageCover {
				t.Fatalf("%s: got fit %q, want cover", id, obj.ImageFit)
			}
		}
	})

	t.Run("filtered_lazy_globs", func(t *testing.T) {
		t.Run("earlier_glob_does_not_override_later_null", func(t *testing.T) {
			const source = `
*: { &class: poster; shape.src: ./early.png }
classes.poster: { shape: image { src: ./default.png; fit: cover } }
a: { class: poster; shape.src: null; icon: ./override.png }
`
			g, _, err := d2compiler.Compile("glob.d2", strings.NewReader(source), nil)
			if err != nil {
				t.Fatalf("Compile() unexpected error: %v", err)
			}
			a := g.Objects[0]
			if a.Icon == nil || a.Icon.Path != "./override.png" || a.ImageFit != d2target.ImageCover {
				t.Fatalf("a: got icon=%v fit=%q, want ./override.png cover", a.Icon, a.ImageFit)
			}
		})

		t.Run("explicit_null_overrides_later_glob", func(t *testing.T) {
			for _, tc := range []struct {
				name, source string
			}{
				{
					name: "eager_later_glob",
					source: `
classes.poster: { shape: image { src: ./default.png; fit: cover } }
a: { class: poster; shape.src: null; icon: ./override.png }
*: { &class: poster; shape.src: ./later.png }
`,
				},
				{
					name: "lazy_later_glob",
					source: `
classes.poster: { shape: image { src: ./default.png; fit: cover } }
a: { shape.src: null; icon: ./override.png }
*: { &class: poster; shape.src: ./later.png }
a.class: poster
`,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					g, _, err := d2compiler.Compile("glob.d2", strings.NewReader(tc.source), nil)
					if err != nil {
						t.Fatalf("Compile() unexpected error: %v", err)
					}
					a := g.Objects[0]
					if a.Icon == nil || a.Icon.Path != "./override.png" || a.ImageFit != d2target.ImageCover {
						t.Fatalf("a: got icon=%v fit=%q, want ./override.png cover", a.Icon, a.ImageFit)
					}
				})
			}
		})
	})

	t.Run("sequence_actor_spread_clear", func(t *testing.T) {
		files := fstest.MapFS{
			"clear.d2": {Data: []byte("x.shape.src: null\n")},
		}
		const source = `
shape: sequence-diagram
classes.poster: { shape: image { src: ./default.png; fit: cover } }
g1: {
  shape: edge-group
  alice.shape.src: ./early.png
  alice -> bob
}
alice: {
  class: poster
  shape: { ...@clear.x.shape }
  icon: ./override.png
}
g2: {
  shape: edge-group
  carol.shape.src: ./early2.png
  carol -> bob
}
carol: {
  class: poster
  shape: { ...@clear.x.shape }
  icon: ./override2.png
}
g3: {
  shape: edge-group
  carol.shape.src: ./after.png
  bob -> carol
}
`
		g, _, err := d2compiler.Compile("seq.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: files})
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		byID := make(map[string]*d2graph.Object, len(g.Objects))
		for _, obj := range g.Objects {
			byID[obj.ID] = obj
		}
		if alice := byID["alice"]; alice == nil || alice.Icon == nil || alice.Icon.Path != "./override.png" || alice.ImageFit != d2target.ImageCover {
			t.Fatalf("alice: got %+v, want ./override.png cover", alice)
		}
		if carol := byID["carol"]; carol == nil || carol.Icon == nil || carol.Icon.Path != "./after.png" || carol.ImageFit != d2target.ImageCover {
			t.Fatalf("carol: got %+v, want ./after.png cover", carol)
		}
	})

	t.Run("non_shape_import_does_not_leak_cleared", func(t *testing.T) {
		files := fstest.MapFS{
			"mod.d2": {Data: []byte("shape.src: null\n")},
		}
		const source = `
classes.poster: { shape: image { src: ./default.png; fit: cover } }
vars: {
  v_import: @mod.shape
  v_spread: { ...@mod.shape }
}
box_spread: { src: keep_me; ...@mod.shape }
box_import: @mod.shape
box_var_spread: { src: keep_me; ...${v_import} }
from_var_import: { class: poster; shape: { ...${v_import} }; icon: ./b.png }
from_var_spread: { class: poster; shape: { ...${v_spread} }; icon: ./b2.png }
`
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(source), &d2compiler.CompileOptions{FS: files})
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		byID := make(map[string]*d2graph.Object, len(g.Objects))
		for _, obj := range g.Objects {
			byID[obj.ID] = obj
		}
		for _, id := range []string{"box_spread", "box_var_spread"} {
			box := byID[id]
			if box == nil || box.Children["src"] == nil || box.Children["src"].Label.Value != "keep_me" {
				t.Fatalf("%s: expected child src=keep_me, got %+v", id, box)
			}
		}
		if byID["box_import"] == nil || byID["box_import"].Shape.Value != d2target.ShapeRectangle {
			t.Fatalf("box_import: got %+v, want rectangle", byID["box_import"])
		}
		if obj := byID["from_var_import"]; obj == nil || obj.Icon == nil || obj.Icon.Path != "./b.png" || obj.ImageFit != d2target.ImageCover {
			t.Fatalf("from_var_import: got %+v, want ./b.png cover", obj)
		}
		if obj := byID["from_var_spread"]; obj == nil || obj.Icon == nil || obj.Icon.Path != "./b2.png" || obj.ImageFit != d2target.ImageCover {
			t.Fatalf("from_var_spread: got %+v, want ./b2.png cover", obj)
		}
	})

	t.Run("errors", func(t *testing.T) {
		for _, tc := range []struct {
			name, src, want string
		}{
			{
				name: "class_src_null_without_icon",
				src:  "classes.poster: { shape: image { src: ./default.png; fit: cover } }\nempty: { class: poster; shape.src: null }",
				want: `image shape requires "shape.src" or "icon"`,
			},
			{
				name: "legend_class_src_null_without_icon",
				src:  "classes.poster: { shape: image { src: ./default.png } }\nvars.d2-legend: { pic: Pic { class: poster; shape.src: null } }\na",
				want: `image shape requires "shape.src" or "icon"`,
			},
			{
				name: "non_image_shape_src_null",
				src:  "a: { shape: rectangle; shape.src: null }",
				want: `"shape" must be the last part of the key`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := d2compiler.Compile("err.d2", strings.NewReader(tc.src), nil)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Compile() err = %v, want substring %q", err, tc.want)
				}
			})
		}
	})
}

func TestImageShapeOverrideAndMixinInteractions(t *testing.T) {
	t.Run("image_class_overridden_to_rectangle_clears_options_and_radius", func(t *testing.T) {
		const source = `
classes.poster: { shape: image { src: ./a.png; fit: cover }; icon.style.border-radius: 7 }
box: { class: poster; shape: rectangle }
box_pre_null: { class: poster; shape.src: null; shape: rectangle }
`
		g, _, err := d2compiler.Compile("override.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		for _, obj := range g.Objects {
			if obj.Shape.Value != d2target.ShapeRectangle {
				t.Fatalf("%s: got shape %q, want rectangle", obj.ID, obj.Shape.Value)
			}
			if obj.Icon != nil {
				t.Fatalf("%s: got icon %v, want nil", obj.ID, obj.Icon)
			}
			if obj.IconStyle.BorderRadius != nil {
				t.Fatalf("%s: got border-radius %+v, want nil", obj.ID, obj.IconStyle.BorderRadius)
			}
		}
	})

	t.Run("sql_table_and_rounded_mixin_overridden_to_image", func(t *testing.T) {
		const source = `
classes.tbl: { shape: sql_table { primary-key: [id] } }
classes.rounded: { icon.style.border-radius: 7 }
box: { class: [tbl; rounded]; shape: image { src: ./a.png } }
`
		g, _, err := d2compiler.Compile("override.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		box := g.Objects[0]
		if box.Shape.Value != d2target.ShapeImage {
			t.Fatalf("got shape %q, want image", box.Shape.Value)
		}
		if box.Icon == nil || box.Icon.Path != "./a.png" {
			t.Fatalf("got icon %v, want ./a.png", box.Icon)
		}
		if box.IconStyle.BorderRadius == nil || box.IconStyle.BorderRadius.Value != "7" {
			t.Fatalf("got border-radius %+v, want 7", box.IconStyle.BorderRadius)
		}
	})

	t.Run("shape_redeclared_before_null_src_preserves_tombstone", func(t *testing.T) {
		const source = `
classes.poster: { shape: image { src: ./a.png; fit: cover } }
classes.tbl: { shape: sql_table { primary-key: [id] } }

same_shape: { class: poster; shape: image; shape.src: null; icon: ./b.png }
changed_shape: { class: poster; shape: rectangle; shape: image; shape.src: null; icon: ./b.png }
from_table: { class: tbl; shape: image; shape.src: null; icon: ./b.png }
`
		g, _, err := d2compiler.Compile("override.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Fatalf("Compile() unexpected error: %v", err)
		}
		byID := make(map[string]*d2graph.Object, len(g.Objects))
		for _, obj := range g.Objects {
			byID[obj.ID] = obj
		}
		for _, id := range []string{"same_shape", "changed_shape", "from_table"} {
			obj := byID[id]
			if obj.Shape.Value != d2target.ShapeImage {
				t.Fatalf("%s: got shape %q, want image", id, obj.Shape.Value)
			}
			if obj.Icon == nil || obj.Icon.Path != "./b.png" {
				t.Fatalf("%s: got icon %v, want ./b.png", id, obj.Icon)
			}
		}
		if byID["same_shape"].ImageFit != d2target.ImageCover {
			t.Fatalf("same_shape: got fit %q, want cover", byID["same_shape"].ImageFit)
		}
	})

	t.Run("post_rectangle_shape_src_null_still_errors", func(t *testing.T) {
		const source = `
classes.poster: { shape: image { src: ./a.png; fit: cover } }
box: { class: poster; shape: rectangle; shape.src: null }
`
		_, _, err := d2compiler.Compile("override.d2", strings.NewReader(source), nil)
		if err == nil || !strings.Contains(err.Error(), `"shape" must be the last part of the key`) {
			t.Fatalf("Compile() err = %v, want invalid shape option diagnostic", err)
		}
	})
}
