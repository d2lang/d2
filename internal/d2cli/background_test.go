package d2cli

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestCLIBackground(t *testing.T) {
	clear := color.NRGBA{}
	flag := []string{"--background", "transparent"}
	for _, tc := range []struct {
		name, setup string
		env, flags  []string
		want        color.NRGBA
	}{
		{"default", "", nil, nil, color.NRGBA{255, 255, 255, 255}},
		{"flag", "", nil, flag, clear},
		{"environment", "", []string{"D2_BACKGROUND=transparent"}, nil, clear},
		{"source", "vars.d2-config.background: transparent\n", nil, nil, clear},
		{"root transparent", "style.fill: transparent\n", nil, nil, clear},
		{"root color", "style.fill: \"#6495ed\"\n", nil, flag, color.NRGBA{0x64, 0x95, 0xed, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := imageCLIWithEnv(t, t.TempDir(), tc.setup+"a -> b", tc.env, append(tc.flags, "--stdout-format=png", "-")...)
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
			// IHDR color type is chosen before the first band is rendered.
			want := byte(2) // RGB
			if tc.want.A == 0 {
				want = 6
			} // RGBA
			if data[25] != want {
				t.Fatalf("PNG color type = %d, want %d", data[25], want)
			}
		})
	}
}

func TestTransparentPNGBands(t *testing.T) {
	t.Parallel()
	d := simpleRasterDiagramWithSize(90, pngBandHeight*2)
	d.Root.Fill = d2target.BG_COLOR
	opts := d2svg.RenderOpts{Background: "transparent", Pad: new(int64(10))}
	full, err := renderPNGWithEncoder(t.Context(), "-", false, d, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	var streamed bytes.Buffer
	if _, err := renderPNGToWriter(t.Context(), "-", false, d, opts, nil, &streamed, nil); err != nil {
		t.Fatal(err)
	}
	assertPNGOutputPixels(t, streamed.Bytes(), full)
	img, err := png.Decode(bytes.NewReader(full))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	for _, y := range []int{0, pngBandHeight, b.Max.Y - 1} {
		if _, _, _, a := img.At(0, y).RGBA(); a != 0 {
			t.Errorf("alpha at row %d = %d", y, a)
		}
	}
	if _, _, _, a := img.At(b.Dx()/2, b.Dy()/2).RGBA(); a != 65535 {
		t.Errorf("shape alpha = %d", a)
	}
}
