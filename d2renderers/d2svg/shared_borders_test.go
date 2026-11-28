package d2svg_test

import (
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func neighboringShapes() *d2target.Diagram {
	a := *d2target.BaseShape()
	a.ID, a.Type, a.Fill, a.Stroke, a.StrokeWidth = "a", d2target.ShapeRectangle, "white", "B1", 1
	a.Width, a.Height = 50, 30
	b := a
	b.ID, b.Pos.X, b.Fill = "b", 50, "pink"
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{a, b}
	return d
}

func TestSVGSharedShapeBorder(t *testing.T) {
	d := neighboringShapes()
	a := &d.Shapes[0]
	a.FillPattern, a.Link = "dots", "https://example.org/a"
	a.Label, a.LabelPosition, a.FontSize, a.LabelWidth, a.LabelHeight = "A", "INSIDE_MIDDLE_CENTER", 16, 14, 16
	a.BorderRadius, d.Shapes[1].BorderRadius = 4, 4
	dark := int64(200)
	doc := renderCrossingSVG(t, d, &d2svg.RenderOpts{DarkThemeID: &dark})

	link := doc.Find(`a[href="https://example.org/a"]`)
	geometry := link.Find("g.shape")
	parts := geometry.ChildrenFiltered("rect, path")
	if parts.Length() != 3 || !parts.Eq(0).Is(`rect[fill="white"][stroke-opacity="0"][rx="4"]`) ||
		!parts.Eq(1).Is(`rect.stroke-B1[fill="none"][pointer-events="none"][mask][rx="4"]`) || !parts.Eq(2).Is("rect.dots-overlay") {
		t.Fatal("expected the original rounded fill and hit target, its residual border, and its fill pattern in paint order")
	}
	if label := link.Find("text").Text(); label != "A" {
		t.Fatalf("linked shape label = %q, want A", label)
	}
	if doc.Find(`rect[fill="pink"].stroke-B1`).Length() != 1 ||
		doc.Find(`rect[fill="pink"][stroke-opacity="0"]`).Length() != 0 {
		t.Fatal("later shape lost its original stroke or fill")
	}
}

func TestSVGContiguousRectangleStrips(t *testing.T) {
	for _, vertical := range []bool{false, true} {
		d := neighboringShapes()
		a, b := &d.Shapes[0], &d.Shapes[1]
		c := *b
		c.ID, c.Fill = "c", "blue"
		var frame, first, last string
		if vertical {
			b.Pos.X, b.Pos.Y, c.Pos.X, c.Pos.Y = 0, 30, 0, 60
			frame = `rect[x="0"][y="0"][width="50"][height="90"]`
			first, last = `line[x1="0"][x2="50"][y1="30"][y2="30"]`, `line[x1="0"][x2="50"][y1="60"][y2="60"]`
		} else {
			c.Pos.X = 100
			frame = `rect[x="0"][y="0"][width="150"][height="30"]`
			first, last = `line[y1="0"][y2="30"][x1="50"][x2="50"]`, `line[y1="0"][y2="30"][x1="100"][x2="100"]`
		}
		a.Label, a.LabelPosition, a.FontSize, a.LabelWidth, a.LabelHeight = "A", "INSIDE_MIDDLE_CENTER", 12, 9, 14
		d.Shapes = append(d.Shapes, c)
		doc := renderCrossingSVG(t, d, nil)
		groups := doc.Find("g.shape")
		if groups.Length() != 3 || groups.Find(`rect[stroke-opacity="0"]`).Length() != 3 || doc.Find("text").Text() != "A" {
			t.Fatal("all three cells must retain their original fill, hit target, and label")
		}
		paints := groups.Eq(2).ChildrenFiltered(`[pointer-events="none"]`)
		if paints.Length() != 3 || !paints.Eq(0).Is(frame) || !paints.Eq(1).Is(first) || !paints.Eq(2).Is(last) {
			t.Fatal("expected one continuous outside border and two individual dividers after all cell fills")
		}
	}
}

func TestSVGSharedShapeBorderOnNarrowRectangle(t *testing.T) {
	d := neighboringShapes()
	d.Shapes[0].Width, d.Shapes[1].Pos.X, d.Shapes[1].Height = 1, 1, 20
	doc := renderCrossingSVG(t, d, nil)
	path := doc.Find(`g.shape > path[pointer-events="none"]`)
	if path.Length() != 1 {
		t.Fatal("a narrow rectangle should retain its other three sides as explicit stroke geometry")
	}
	if d, _ := path.Attr("d"); d != "M 1 20 L 1 30 L 0 30 L 0 0 L 1 0" {
		t.Fatalf("narrow border after removing its right edge = %q", d)
	}
}

func TestSVGSharedShapeBorderWithConnection(t *testing.T) {
	d := neighboringShapes()
	d.Shapes = d.Shapes[:1]
	c := *d2target.BaseConnection()
	c.ID, c.Stroke, c.StrokeWidth = "wire", "B1", 1
	c.Route = []*geo.Point{{X: -10, Y: 0}, {X: 60, Y: 0}}
	d.Connections = []d2target.Connection{c}
	doc := renderCrossingSVG(t, d, nil)
	if doc.Find(`rect[stroke-opacity="0"]`).Length() != 1 || doc.Find(`path.connection`).Length() != 1 ||
		doc.Find(`path.connection[stroke-opacity="0"]`).Length() != 0 {
		t.Fatal("the wire should own the shared part of the border and retain its original hit path")
	}
	// A crossing-mask gap must reveal what is behind the connection.
	cross := c
	cross.ID, cross.Stroke = "over", "blue"
	cross.Route = []*geo.Point{{X: 25, Y: -15}, {X: 25, Y: 15}}
	d.Connections = append(d.Connections, cross)
	if doc := renderCrossingSVG(t, d, nil); doc.Find(`rect[stroke-opacity="0"]`).Length() != 0 {
		t.Fatal("a wire with its own crossing mask removed a shape border")
	}
}

func TestSVGIndependentShapeBorders(t *testing.T) {
	clear := "transparent"
	dark := int64(200)
	for _, tc := range []struct {
		name string
		opts *d2svg.RenderOpts
		edit func(*d2target.Diagram)
	}{
		{"dark palette with alpha", &d2svg.RenderOpts{DarkThemeID: &dark, DarkThemeOverrides: &d2target.ThemeOverrides{B1: &clear}}, nil},
		{"frame", &d2svg.RenderOpts{MasterID: "animation"}, nil},
		{"border label", nil, func(d *d2target.Diagram) {
			s := &d.Shapes[1]
			s.Label, s.LabelPosition, s.FontSize, s.LabelWidth, s.LabelHeight = "B", "BORDER_TOP_CENTER", 16, 14, 16
		}},
		{"stroke color", nil, func(d *d2target.Diagram) { d.Shapes[1].Stroke = "red" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := neighboringShapes()
			if tc.edit != nil {
				tc.edit(d)
			}
			if doc := renderCrossingSVG(t, d, tc.opts); doc.Find(`rect[stroke-opacity="0"]`).Length() != 0 {
				t.Fatal("expected both independent shape borders")
			}
		})
	}
}

func TestSVGPagePreservesBothFilledContours(t *testing.T) {
	d := neighboringShapes()
	d.Shapes = d.Shapes[:1]
	page := &d.Shapes[0]
	page.Type, page.FillPattern, page.Link = d2target.ShapePage, "dots", "https://example.org/page"
	doc := renderCrossingSVG(t, d, nil)
	parts := doc.Find("g.shape").Children()
	if parts.Length() != 5 || !parts.Eq(0).Is(`path[fill="white"][stroke-opacity="0"]`) ||
		!parts.Eq(1).Is(`path[fill="none"][pointer-events="none"]`) ||
		!parts.Eq(2).Is("path.dots-overlay") || !parts.Eq(3).Is(`path[fill="white"].stroke-B1`) ||
		parts.Eq(3).Is("[stroke-opacity]") || !parts.Eq(4).Is("path.dots-overlay") {
		t.Fatal("expected independent fills and patterns in original order with the duplicate stroke removed from the earlier page contour")
	}
}

func TestSVGSharedPageBordersInLegend(t *testing.T) {
	d := neighboringShapes()
	d.Shapes = d.Shapes[:1]
	page := d.Shapes[0]
	page.ID, page.Type, page.Label, page.Link = "legend-page", d2target.ShapePage, "Printed page", "https://example.org/page"
	d.Legend = &d2target.Legend{Shapes: []d2target.Shape{page}}
	doc := renderCrossingSVG(t, d, nil)
	panel := doc.Find(`rect[stroke="#DEE1EB"]`)
	if panel.Length() != 1 || !panel.Is(`[fill="#ffffff"][style*="drop-shadow"]`) {
		t.Fatal("the white legend panel should cast its shadow and paint its border in one element")
	}
	pageIcon := doc.Find(`a[href="https://example.org/page"] g.shape`)
	if pageIcon.ChildrenFiltered("path").Length() != 3 || pageIcon.ChildrenFiltered(`path[stroke-opacity="0"]`).Length() != 1 {
		t.Fatal("the folded page legend icon should share its own overlapping strokes")
	}
}
