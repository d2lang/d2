package d2cli

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"testing"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestPNGBackgroundTransparent(t *testing.T) {
	pad := int64(10)
	scale := 1.0

	render := func(t *testing.T, diagram *d2target.Diagram, opts d2svg.RenderOpts) []byte {
		t.Helper()
		var out bytes.Buffer
		if _, err := renderPNGToWriter(context.Background(), "-", false, diagram, opts, nil, &out, nil); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}

	pngColorType := func(t *testing.T, data []byte) byte {
		t.Helper()
		idx := bytes.Index(data, []byte("IHDR"))
		if idx < 0 || idx+14 > len(data) {
			t.Fatalf("missing IHDR chunk in %d-byte PNG", len(data))
		}
		return data[idx+13]
	}

	t.Run("default opaque white RGB", func(t *testing.T) {
		diagram := simpleRasterDiagramWithSize(40, 40)
		data := render(t, diagram, d2svg.RenderOpts{Pad: &pad, Scale: &scale})
		if got := pngColorType(t, data); got != 2 {
			t.Fatalf("IHDR color type = %d, want 2 (RGB)", got)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
		want := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		if got != want {
			t.Fatalf("corner pixel = %v, want %v", got, want)
		}
	})

	t.Run("background transparent produces RGBA", func(t *testing.T) {
		diagram := simpleRasterDiagramWithSize(40, 40)
		diagram.Root.Fill = d2target.BG_COLOR
		data := render(t, diagram, d2svg.RenderOpts{
			Pad:        &pad,
			Scale:      &scale,
			Background: "transparent",
		})
		if got := pngColorType(t, data); got != 6 {
			t.Fatalf("IHDR color type = %d, want 6 (RGBA)", got)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		corner := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
		if corner.A != 0 {
			t.Fatalf("corner pixel alpha = %d, want 0", corner.A)
		}
		center := color.NRGBAModel.Convert(img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2)).(color.NRGBA)
		if center.A != 255 {
			t.Fatalf("shape center pixel alpha = %d, want 255", center.A)
		}
	})

	t.Run("explicit root fill takes precedence", func(t *testing.T) {
		diagram := simpleRasterDiagramWithSize(40, 40)
		diagram.Root.Fill = "#123456"
		data := render(t, diagram, d2svg.RenderOpts{
			Pad:        &pad,
			Scale:      &scale,
			Background: "transparent",
		})
		if got := pngColorType(t, data); got != 2 {
			t.Fatalf("IHDR color type = %d, want 2 (RGB)", got)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
		want := color.NRGBA{R: 0x12, G: 0x34, B: 0x56, A: 255}
		if got != want {
			t.Fatalf("corner pixel = %v, want %v", got, want)
		}
	})

	t.Run("root style.fill transparent produces RGBA", func(t *testing.T) {
		diagram := simpleRasterDiagramWithSize(40, 40)
		diagram.Root.Fill = "transparent"
		data := render(t, diagram, d2svg.RenderOpts{
			Pad:   go2.Pointer(int64(10)),
			Scale: &scale,
		})
		if got := pngColorType(t, data); got != 6 {
			t.Fatalf("IHDR color type = %d, want 6 (RGBA)", got)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		corner := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
		if corner.A != 0 {
			t.Fatalf("corner pixel alpha = %d, want 0", corner.A)
		}
	})
}

func TestCLITransparentPNGBackground(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		env    []string
	}{
		{"environment", "a -> b", []string{"D2_BACKGROUND=transparent"}},
		{"source", "vars.d2-config.background: transparent\na -> b", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := imageCLIWithEnv(t, t.TempDir(), tc.source, tc.env, "--stdout-format=png", "-")
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, alpha := img.At(0, 0).RGBA(); alpha != 0 {
				t.Fatalf("corner pixel alpha = %d, want 0", alpha)
			}
		})
	}
}
