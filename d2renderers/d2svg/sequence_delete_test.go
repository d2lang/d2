package d2svg_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestSequenceDeleteMarker(t *testing.T) {
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{{
		ID: "worker.delete", Type: d2target.ShapeText, SequenceRole: "delete",
		Pos: d2target.Point{X: 10, Y: 20}, Width: 16, Height: 16, Opacity: 1,
		Stroke: "B1", StrokeWidth: 2, StrokeOpacity: 0.5,
	}}
	for _, sketch := range []bool{false, true} {
		doc := renderCrossingSVG(t, d, &d2svg.RenderOpts{Sketch: &sketch})
		p := doc.Find("g.shape path.stroke-B1")
		if p.Length() != 1 || p.AttrOr("d", "") != "M 11 21 L 25 35 M 25 21 L 11 35" {
			t.Fatalf("sketch=%v, missing deletion marker or incorrect geometry: %q", sketch, p.AttrOr("d", ""))
		}
		style := p.AttrOr("style", "")
		if !strings.Contains(style, "stroke-linecap:round") || !strings.Contains(style, "stroke-opacity:0.5") {
			t.Fatalf("unexpected deletion marker style %q", style)
		}
	}
}
