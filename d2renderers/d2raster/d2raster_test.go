package d2raster_test

import (
	"bytes"
	"context"
	"image/png"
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
