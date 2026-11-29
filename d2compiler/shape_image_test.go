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
