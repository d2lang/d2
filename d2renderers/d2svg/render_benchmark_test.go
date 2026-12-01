package d2svg

import (
	"strconv"
	"testing"

	"github.com/d2lang/d2/d2target"
)

// BenchmarkSVGMetadata renders already laid-out diagrams with warm font caches.
// The opaque and late-fallback cases exercise costs hidden by plain text-only benchmarks.
func BenchmarkSVGMetadata(b *testing.B) {
	for _, tc := range []struct {
		name, shapeType string
		threeDEvery     int // Zero leaves every shape flat.
		lateFallback    bool
	}{
		{"Rectangles", d2target.ShapeRectangle, 0, false},
		{"Ovals", d2target.ShapeOval, 0, false},
		{"RectanglesLateFallback", d2target.ShapeRectangle, 0, true},
		{"Opaque3D", d2target.ShapeRectangle, 1, false},
		{"Opaque3DLateFallback", d2target.ShapeRectangle, 1, true},
		{"Alternating3D", d2target.ShapeRectangle, 2, false},
		{"Sparse3D", d2target.ShapeRectangle, 8, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			d := d2target.NewDiagram()
			for i := range 256 {
				s := d2target.BaseShape()
				s.ID = "node" + strconv.Itoa(i)
				s.Type = tc.shapeType
				s.ThreeDee = tc.threeDEvery > 0 && i%tc.threeDEvery == 0
				s.Pos = d2target.Point{X: (i % 16) * 120, Y: (i / 16) * 80}
				s.Width, s.Height = 100, 60
				s.Label, s.LabelPosition = s.ID, "INSIDE_MIDDLE_CENTER"
				s.LabelWidth, s.LabelHeight, s.FontSize = 55, 18, 16
				s.Fill, s.Stroke = "B5", "B1"
				d.Shapes = append(d.Shapes, *s)
			}
			if tc.lateFallback {
				// The font and palette collectors tokenize nonbreaking spaces differently.
				d.Shapes[len(d.Shapes)-1].Classes = []string{"fill-B5\u00a0stroke-B2"}
			}
			benchmarkSVGMetadata(b, d, &RenderOpts{})
		})
	}
}

func benchmarkSVGMetadata(b *testing.B, d *d2target.Diagram, opts *RenderOpts) {
	b.Helper()
	if _, err := Render(d, opts); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Render(d, opts); err != nil {
			b.Fatal(err)
		}
	}
}
