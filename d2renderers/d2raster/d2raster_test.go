package d2raster_test

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2raster"
)

func TestRenderPNG(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	diagram, _, err := d2lib.Compile(ctx, "x -> y: hello", &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
	})
	if err != nil {
		t.Fatal(err)
	}

	out, err := d2raster.RenderPNG(ctx, diagram, nil)
	if err != nil {
		t.Fatalf("RenderPNG() error = %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("png.DecodeConfig() error = %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		t.Fatalf("invalid rendered PNG dimensions: %dx%d", cfg.Width, cfg.Height)
	}
}

func TestRenderEmbeddedContent(t *testing.T) {
	t.Parallel()

	const redPixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg=="
	const svgIcon = `data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='10' height='10'><rect width='10' height='10' fill='red'/></svg>`
	for _, tc := range []struct {
		name, src, wantErr string
		red                bool // center of the drawing
	}{
		{name: "raster icon", src: `a: "" {shape: image; icon: "data:image/png;base64,` + redPixel + `"}`, red: true},
		{name: "SVG icon", src: `a: "" {shape: image; icon: "` + svgIcon + `"}`, red: true},
		{name: "file icon", src: `a: {icon: ./missing.png}`, wantErr: "local-file access is disabled"},
		{name: "LaTeX", src: "a: |latex x^2 |"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			diagram, _, err := d2lib.Compile(ctx, tc.src, &d2lib.CompileOptions{LayoutFunc: d2dagrelayout.DefaultLayout})
			if err != nil {
				t.Fatal(err)
			}
			img, err := d2raster.Render(ctx, diagram, &d2raster.RenderOpts{Pad: new(int64)})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			if got := img.NRGBAAt(b.Dx()/2, b.Dy()/2); tc.red && got != (color.NRGBA{R: 0xff, A: 0xff}) {
				t.Errorf("center %v, want red", got)
			}
		})
	}
}

func TestRenderScale(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	diagram, _, err := d2lib.Compile(ctx, `a: "" {width: 100; height: 100; style.stroke-width: 0}
vars.d2-config.scale: .5`, &d2lib.CompileOptions{LayoutFunc: d2dagrelayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	three := 3.0
	for _, tc := range []struct {
		scale *float64
		width int
	}{{nil, 100}, {&three, 300}} {
		img, err := d2raster.Render(ctx, diagram, &d2raster.RenderOpts{Pad: new(int64), Scale: tc.scale})
		if err != nil {
			t.Fatal(err)
		}
		if got := img.Bounds().Dx(); got != tc.width {
			t.Errorf("width %d, want %d", got, tc.width)
		}
	}
}
