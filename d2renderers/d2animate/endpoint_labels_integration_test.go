package d2animate_test

import (
	"bytes"
	"encoding/xml"
	"image"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2raster"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestEndpointLabelTransferPaint(t *testing.T) {
	const source = `direction: right
vars.d2-config: {animate-interval: 400ms; animate-duration: 160ms}
client -> gateway: HTTPS {
  source-arrowhead: {label: GET /orders; style.font-color: "#ff0000"}
}
steps.delivered: {
  (client -> gateway)[0]: {
    source-arrowhead.label: null
    target-arrowhead: {label: GET /orders; style.font-color: "#ff0000"}
  }
}`
	film, root, _ := compileAndAnimateSVG(t, source)
	arrival := root.Steps[0]
	if len(arrival.TweenFrames) < 3 {
		t.Fatalf("expected samples between endpoints, got %d", len(arrival.TweenFrames))
	}

	// Read the caption's actual painted position, including in the packed SVG.
	type label struct {
		Text  string  `xml:",chardata"`
		X     float64 `xml:"x,attr"`
		Y     float64 `xml:"y,attr"`
		Fill  string  `xml:"fill,attr"`
		Class string  `xml:"class,attr"`
	}
	messages := func(data []byte) []label {
		t.Helper()
		dec := xml.NewDecoder(bytes.NewReader(data))
		var matches []label
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				return matches
			}
			if err != nil {
				t.Fatal(err)
			}
			el, ok := tok.(xml.StartElement)
			if ok && el.Name.Local == "text" {
				var l label
				if err := dec.DecodeElement(&l, &el); err != nil {
					t.Fatal(err)
				}
				if l.Text == "GET /orders" {
					matches = append(matches, l)
				}
			}
		}
	}
	packed := messages(film)
	var centers []float64
	for _, board := range []*d2target.Diagram{root, arrival.TweenFrames[len(arrival.TweenFrames)/2], arrival} {
		frame, err := d2svg.Render(board, nil)
		if err != nil {
			t.Fatal(err)
		}
		painted := messages(frame)
		if len(painted) != 1 || bytes.Count(frame, []byte(">HTTPS</text>")) != 1 {
			t.Fatalf("expected one moving message and one wire caption, got %v", painted)
		}
		msg := painted[0]
		if msg.Fill != "#ff0000" || !slices.Contains(strings.Fields(msg.Class), "text") {
			t.Fatalf("lost endpoint style: %+v", msg)
		}
		centers = append(centers, msg.X)
		if !slices.Contains(packed, msg) {
			t.Fatalf("packed SVG lost the endpoint label at (%v, %v)", msg.X, msg.Y)
		}

		// Only the endpoint text is red. Its ink in the raster export must be
		// centered where the SVG painted it, including between authored boards.
		zero, one := int64(0), 1.
		img, err := d2raster.Render(t.Context(), board, &d2raster.RenderOpts{Pad: &zero, Scale: &one})
		if err != nil {
			t.Fatal(err)
		}
		var ink image.Rectangle
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				p := img.NRGBAAt(x, y)
				if p.R > 200 && p.G < 65 && p.B < 65 {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		tl, _ := board.BoundingBox()
		rasterX := float64(ink.Min.X+ink.Max.X)/2 + float64(tl.X)
		baseline := float64(ink.Max.Y + tl.Y)
		if ink.Empty() || math.Abs(rasterX-msg.X) > 4 || math.Abs(baseline-msg.Y) > 4 {
			t.Fatalf("red raster ink %v at world offset %v disagrees with SVG baseline (%v, %v)", ink, tl, msg.X, msg.Y)
		}
	}
	if !(centers[0]+1 < centers[1] && centers[1]+1 < centers[2]) {
		t.Fatalf("message must advance between the two parked positions: %v", centers)
	}
}

func TestEndpointLabelPillOpacityAndDarkThemeAnimation(t *testing.T) {
	const source = `direction: right
vars.d2-config: {
  animate-interval: 400ms
  animate-duration: 160ms
  dark-theme-id: 200
}
client -> gateway: HTTPS {
  source-arrowhead: {
    label: pay_941
    style.opacity: 0.75
  }
}
steps.delivered: {
  (client -> gateway)[0]: {
    source-arrowhead.label: null
    target-arrowhead: {
      label: pay_941
      style.opacity: 0.75
    }
  }
}`
	film, _, _ := compileAndAnimateSVG(t, source)
	svgStr := string(film)
	if !strings.Contains(svgStr, `opacity:0.75`) {
		t.Fatalf("animated SVG lost endpoint pill opacity wrapper")
	}
	if !strings.Contains(svgStr, `fill-B5`) || !strings.Contains(svgStr, `stroke-B2`) {
		t.Fatalf("animated SVG lost theme-aware endpoint pill classes")
	}
	if !strings.Contains(svgStr, `prefers-color-scheme:dark`) {
		t.Fatalf("animated SVG lost dark-theme media query for endpoint pills")
	}
}
