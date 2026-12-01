package d2svg_test

import (
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestRenderValidatesPaddingDimensions(t *testing.T) {
	t.Parallel()

	diagram := d2target.NewDiagram()
	fontFamily := d2fonts.SourceSansPro
	monoFontFamily := d2fonts.SourceCodePro
	diagram.FontFamily = &fontFamily
	diagram.MonoFontFamily = &monoFontFamily
	diagram.Root.StrokeWidth = 2
	diagram.Shapes = []d2target.Shape{{
		ID:          "a",
		Type:        d2target.ShapeRectangle,
		Pos:         d2target.Point{X: 10, Y: 20},
		Width:       100,
		Height:      80,
		Fill:        "#ffffff",
		Stroke:      "#000000",
		StrokeWidth: 2,
	}}

	tl, br := diagram.BoundingBox()
	shortestSide := min(br.X-tl.X, br.Y-tl.Y)
	zeroDimensionPad := int64(-shortestSide / 2)
	maxInt := int64(^uint(0) >> 1)
	postValidationOverflowPad := (maxInt - int64(br.X-tl.X)) / 2
	doubleBorderDiagram := *diagram
	doubleBorderDiagram.Root.StrokeWidth = 0
	doubleBorderDiagram.Root.DoubleBorder = true

	for _, tc := range []struct {
		name     string
		pad      int64
		wantZero bool
	}{
		{name: "negative crop", pad: -1},
		{name: "zero dimension", pad: zeroDimensionPad, wantZero: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pad := tc.pad
			// A visible root stroke expands the outer viewport beyond the crop.
			cropped := *diagram
			cropped.Root.StrokeWidth = 0
			out, err := d2svg.Render(&cropped, &d2svg.RenderOpts{Pad: &pad})
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			if strings.Contains(string(out), `width="-`) || strings.Contains(string(out), `height="-`) {
				t.Fatalf("Render() emitted a negative SVG dimension:\n%s", out)
			}
			if tc.wantZero && !strings.Contains(string(out), `height="0"`) && !strings.Contains(string(out), `width="0"`) {
				t.Fatalf("Render() did not preserve a zero SVG dimension:\n%s", out)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		pad    int64
		target *d2target.Diagram
	}{
		{name: "negative dimension", pad: zeroDimensionPad - 1, target: diagram},
		{name: "minimum integer", pad: math.MinInt64, target: diagram},
		{name: "maximum integer", pad: math.MaxInt64, target: diagram},
		{name: "root stroke overflow", pad: postValidationOverflowPad, target: diagram},
		{name: "double border overflow", pad: postValidationOverflowPad, target: &doubleBorderDiagram},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pad := tc.pad
			out, err := d2svg.Render(tc.target, &d2svg.RenderOpts{Pad: &pad})
			if err == nil {
				t.Fatalf("Render() succeeded with padding %d:\n%s", pad, out)
			}
			want := fmt.Sprintf("padding %d produces invalid SVG dimensions", pad)
			if err.Error() != want {
				t.Fatalf("Render() error = %q, want %q", err, want)
			}
			if out != nil {
				t.Fatalf("Render() returned output on error: %q", out)
			}
		})
	}
}

func TestRenderRejectsDangerousOrdinaryLinks(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		link   string
		shape  bool
		object string
	}{
		{name: "shape", link: "java%0ascript:alert(1)", shape: true, object: `shape "unsafe-shape"`},
		{name: "connection", link: "v&#x62;script:msgbox(1)", object: `connection "unsafe-connection"`},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diagram := d2target.NewDiagram()
			if tc.shape {
				diagram.Shapes = []d2target.Shape{{ID: "unsafe-shape", Link: tc.link}}
			} else {
				diagram.Connections = []d2target.Connection{{ID: "unsafe-connection", Link: tc.link}}
			}
			out, err := d2svg.Render(diagram, nil)
			if err == nil || !strings.Contains(err.Error(), tc.object+" uses an unsafe link URL scheme") {
				t.Fatalf("Render() output/error = %q/%v", out, err)
			}
			if out != nil {
				t.Fatalf("Render() returned output on error: %q", out)
			}
		})
	}
}

func TestRenderScaleConfigAndResponsiveOverride(t *testing.T) {
	t.Parallel()

	makeDiagram := func(cfgScale *float64) *d2target.Diagram {
		diagram := d2target.NewDiagram()
		diagram.Config = &d2target.Config{Scale: cfgScale}
		diagram.Shapes = []d2target.Shape{{
			ID:     "a",
			Type:   d2target.ShapeRectangle,
			Width:  100,
			Height: 80,
			Fill:   "#ffffff",
			Stroke: "#000000",
		}}
		return diagram
	}

	outerWidth := func(t *testing.T, svgBytes []byte) string {
		t.Helper()
		var root struct {
			Width string `xml:"width,attr"`
		}
		if err := xml.Unmarshal(svgBytes, &root); err != nil {
			t.Fatalf("xml.Unmarshal() error = %v", err)
		}
		return root.Width
	}

	t.Run("inherits diagram config scale", func(t *testing.T) {
		out, err := d2svg.Render(makeDiagram(new(0.5)), nil)
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		if got := outerWidth(t, out); got == "" {
			t.Fatalf("expected explicit outer width from diagram.Config.Scale, got responsive SVG")
		}
	})

	t.Run("negative one overrides diagram config scale to responsive", func(t *testing.T) {
		out, err := d2svg.Render(makeDiagram(new(0.5)), &d2svg.RenderOpts{Scale: new(-1.0)})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		if got := outerWidth(t, out); got != "" {
			t.Fatalf("expected responsive SVG with Scale=-1, got width=%q", got)
		}
	})

	t.Run("diagram config scale negative one renders responsive", func(t *testing.T) {
		out, err := d2svg.Render(makeDiagram(new(-1.0)), nil)
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		if got := outerWidth(t, out); got != "" {
			t.Fatalf("expected responsive SVG with diagram.Config.Scale=-1, got width=%q", got)
		}
	})

	t.Run("rejects other nonpositive scales", func(t *testing.T) {
		for _, bad := range []float64{0, -2, math.NaN()} {
			s := bad
			if _, err := d2svg.Render(makeDiagram(nil), &d2svg.RenderOpts{Scale: &s}); err == nil {
				t.Errorf("Render() with Scale=%v succeeded, want error", bad)
			}
		}
	})
}
