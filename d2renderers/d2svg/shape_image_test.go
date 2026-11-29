package d2svg

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"net/url"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestFittedShapeImageSVG(t *testing.T) {
	const artwork = `<svg xmlns="http://www.w3.org/2000/svg" width="12" height="8"><rect width="12" height="8" fill="blue"/></svg>`
	embedded := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(artwork))
	for _, tt := range []struct {
		fit       d2target.ImageFit
		transform string
	}{
		{d2target.ImageContain, "matrix(2 0 0 2 0 8)"},
		{d2target.ImageCover, "matrix(3 0 0 3 -12 0)"},
		{d2target.ImageFill, "matrix(2 0 0 3 0 0)"},
		{d2target.ImageNone, "matrix(1 0 0 1 12 16)"},
		{d2target.ImageScaleDown, "matrix(1 0 0 1 12 16)"},
	} {
		t.Run(string(tt.fit), func(t *testing.T) {
			diagram := fittedImageDiagram(t, embedded, tt.fit)
			out, err := Render(diagram, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(out, []byte(tt.transform)) || !bytes.Contains(out, []byte(`overflow="hidden"`)) || bytes.Contains(out, []byte("foreignObject")) {
				t.Fatalf("unexpected fitted SVG for %q: %s", tt.fit, out)
			}
		})
	}
}

func TestFittedShapeImageResolverAndUnresolvedURL(t *testing.T) {
	const remote = "https://example.com/picture.svg?x=1&y=2"
	diagram := fittedImageDiagram(t, remote, d2target.ImageScaleDown)
	initialSVG, err := Render(diagram, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(initialSVG), "object-fit:scale-down;object-position:100% 100%") ||
		!strings.Contains(string(initialSVG), `src="https://example.com/picture.svg?x=1&amp;y=2"`) {
		t.Fatalf("unresolved fit SVG is not browser renderable: %s", initialSVG)
	}
	resolvedSVG, err := RenderContext(t.Context(), diagram, &RenderOpts{ImageSize: func(_ context.Context, src string) (float64, float64, bool) {
		if src != remote {
			t.Fatalf("image size receives %q, want %q", src, remote)
		}
		return 48, 24, true
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resolvedSVG), "matrix(0.5 0 0 0.5 0 12)") || bytes.Contains(resolvedSVG, []byte("foreignObject")) {
		t.Fatalf("size-known fit SVG is not pure SVG geometry: %s", resolvedSVG)
	}

	diagram.Shapes[0].ImageFit = d2target.ImageFill
	fillSVG, err := Render(diagram, nil)
	if err != nil || !bytes.Contains(fillSVG, []byte(`preserveAspectRatio="none"`)) || bytes.Contains(fillSVG, []byte("foreignObject")) {
		t.Fatalf("unresolved fill SVG = %q, %v", fillSVG, err)
	}
}

func TestFittedImagePNGDimensions(t *testing.T) {
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, image.NewRGBA(image.Rect(0, 0, 13, 7))); err != nil {
		t.Fatal(err)
	}
	source := "data:image/png;base64," + base64.StdEncoding.EncodeToString(fixture.Bytes())
	w, h, ok := dataImageSize(t.Context(), source)
	if !ok || w != 13 || h != 7 {
		t.Fatalf("PNG data dimensions = %v, %v, %t", w, h, ok)
	}
}

func fittedImageDiagram(t *testing.T, src string, fit d2target.ImageFit) *d2target.Diagram {
	t.Helper()
	icon, err := url.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	shape := d2target.BaseShape()
	shape.Type, shape.ID = d2target.ShapeImage, "photo"
	shape.Width, shape.Height = 24, 24
	shape.Icon, shape.ImageFit, shape.ImagePosition = icon, fit, "bottom-right"
	diagram := d2target.NewDiagram()
	diagram.Shapes = []d2target.Shape{*shape}
	return diagram
}
