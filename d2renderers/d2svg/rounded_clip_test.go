package d2svg

import (
	"encoding/xml"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2svgimport"
	"github.com/d2lang/d2/internal/svg"
)

func TestRoundedClipPath(t *testing.T) {
	shape := d2target.BaseShape()
	shape.Pos = d2target.Point{X: -3, Y: -2}
	shape.Width, shape.Height = 21, 13
	top := []d2scene.PathCommand{
		d2scene.MoveTo(-3, 2.5),
		d2scene.CubicTo(-3, 2.5, -3, -2, 1.5, -2),
		d2scene.LineTo(13.5, -2),
		d2scene.CubicTo(13.5, -2, 18, -2, 18, 2.5),
	}
	for _, squareBottom := range []bool{false, true} {
		clip := roundedClipPath(svg.LiteralID("rounded"), shape, 4.5, squareBottom)
		var doc struct {
			Path struct {
				D string `xml:"d,attr"`
			} `xml:"path"`
		}
		if err := xml.Unmarshal([]byte(clip), &doc); err != nil {
			t.Fatal(err)
		}
		// A browser can draw the valid prefix of an invalid path. Parse it
		// strictly as an imported SVG too, including the final close command.
		got, err := d2svgimport.ParsePath(t.Context(), "rounded clip", doc.Path.D, d2svgimport.PathLimits{MaxBytes: 512, MaxCommands: 32})
		if err != nil {
			t.Fatal(err)
		}
		want := slices.Clone(top)
		if squareBottom {
			want = append(want, d2scene.LineTo(18, 11), d2scene.LineTo(-3, 11))
		} else {
			want = append(want,
				d2scene.LineTo(18, 6.5),
				d2scene.CubicTo(18, 6.5, 18, 11, 13.5, 11),
				d2scene.LineTo(1.5, 11),
				d2scene.CubicTo(1.5, 11, -3, 11, -3, 6.5),
			)
		}
		want = append(want, d2scene.ClosePath())
		if !slices.Equal(got, want) {
			t.Fatalf("incorrect clip geometry in %s: %v", clip, got)
		}
	}
}
