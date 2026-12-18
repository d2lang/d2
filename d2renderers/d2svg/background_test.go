package d2svg_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
)

func TestRenderBackgroundTransparent(t *testing.T) {
	makeDiagram := func(rootFill string) *d2target.Diagram {
		d := d2target.NewDiagram()
		if rootFill != "" {
			d.Root.Fill = rootFill
		}
		d.Shapes = []d2target.Shape{
			{
				ID:     "a",
				Type:   d2target.ShapeRectangle,
				Pos:    d2target.NewPoint(0, 0),
				Width:  100,
				Height: 60,
				Fill:   "B1",
				Stroke: "B2",
			},
		}
		return d
	}

	defaultSVG, err := d2svg.Render(makeDiagram(""), &d2svg.RenderOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(defaultSVG), `class=" fill-N7"`) {
		t.Fatalf("expected default SVG background rect to use fill-N7:\n%s", defaultSVG)
	}

	transparentSVG, err := d2svg.Render(makeDiagram(""), &d2svg.RenderOpts{
		Background:  "transparent",
		DarkThemeID: &d2themescatalog.DarkMauve.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(transparentSVG), `fill="transparent"`) {
		t.Fatalf("expected transparent SVG background rect:\n%s", transparentSVG)
	}
	if strings.Contains(string(transparentSVG), `class=" fill-N7"`) {
		t.Fatalf("expected no fill-N7 on transparent SVG background rect:\n%s", transparentSVG)
	}

	explicitSVG, err := d2svg.Render(makeDiagram("#123456"), &d2svg.RenderOpts{
		Background: "transparent",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(explicitSVG), `fill="#123456"`) {
		t.Fatalf("expected explicit root fill to take precedence:\n%s", explicitSVG)
	}

	configDiagram := makeDiagram("")
	configDiagram.Config = &d2target.Config{Background: "transparent"}
	configSVG, err := d2svg.Render(configDiagram, &d2svg.RenderOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(configSVG), `fill="transparent"`) {
		t.Fatalf("expected Config.Background to make SVG background transparent:\n%s", configSVG)
	}
}
