package d2raster_test

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2raster"
)

func TestPNGCanvasFill(t *testing.T) {
	t.Parallel()
	const source = "vars.d2-config.background: transparent\n"
	white := color.NRGBA{255, 255, 255, 255}
	blue := color.NRGBA{0x64, 0x95, 0xed, 255}
	for _, tc := range []struct {
		name, setup, background string
		opts                    *d2raster.RenderOpts
		want                    color.NRGBA
	}{
		{"default", "", "", nil, white},
		{"source", source, "", nil, color.NRGBA{}},
		{"compile option", "", "transparent", nil, color.NRGBA{}},
		{"root transparent", "style.fill: transparent\n", "", nil, color.NRGBA{}},
		{"root color", source + "style.fill: \"#6495ed\"\n", "", nil, blue},
		{"explicit matte", source, "", &d2raster.RenderOpts{Background: blue}, blue},
		{"root over matte", source + "style.fill: \"#6495ed\"\n", "", &d2raster.RenderOpts{Background: white}, blue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, err := d2lib.Compile(t.Context(), tc.setup+"a -> b", &d2lib.CompileOptions{
				LayoutFunc: d2talalayout.DefaultLayout, Background: tc.background,
			})
			if err != nil {
				t.Fatal(err)
			}
			before := d.Root.Fill
			data, err := d2raster.RenderPNG(t.Context(), d, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if got := color.NRGBAModel.Convert(img.At(0, 0)); got != tc.want {
				t.Fatalf("canvas pixel = %v, want %v", got, tc.want)
			}
			if d.Root.Fill != before {
				t.Fatal("RenderPNG changed the input diagram")
			}
		})
	}
}
