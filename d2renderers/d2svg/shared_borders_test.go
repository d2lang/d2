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
		c.ID, c.Fill, c.Link = "c", "blue", "https://example.org/c"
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
		link := doc.Find(`a[href="https://example.org/c"]`)
		if link.Find(frame).Length() != 0 {
			t.Fatal("a linked cell's keyboard focus box must cover only its own geometry")
		}
		paints := link.NextFiltered(`g[pointer-events="none"][aria-hidden="true"]`).Children()
		if paints.Length() != 3 || !paints.Eq(0).Is(frame) || !paints.Eq(1).Is(first) || !paints.Eq(2).Is(last) {
			t.Fatal("expected one continuous outside border and two individual dividers after all cell fills")
		}
	}
}

func TestSVGSharedShapeBorderOnNarrowRectangle(t *testing.T) {
	d := neighboringShapes()
	d.Shapes[0].Width, d.Shapes[1].Pos.X, d.Shapes[1].Height = 1, 1, 20
	// An outside caption keeps the two cells as separate shapes. The
	// residual border must remain intact even on the one-unit-wide cell.
	d.Shapes[1].Label, d.Shapes[1].LabelPosition = "B", "OUTSIDE_BOTTOM_CENTER"
	d.Shapes[1].LabelWidth, d.Shapes[1].LabelHeight, d.Shapes[1].FontSize = 9, 14, 12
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

func TestSVGUnnormalizedShapeAliasCannotCoverAnotherBorder(t *testing.T) {
	for _, types := range [][2]string{
		{d2target.ShapeOval, d2target.ShapeCircle},
		{d2target.ShapeRectangle, d2target.ShapeSquare},
	} {
		t.Run(types[1], func(t *testing.T) {
			d := neighboringShapes()
			d.Shapes[0].Type, d.Shapes[1].Type = types[0], types[1]
			d.Shapes[1].Pos = d.Shapes[0].Pos
			doc := renderCrossingSVG(t, d, nil)
			if doc.Find(`g.shape [stroke-opacity="0"]`).Length() != 0 {
				t.Fatal("a raw target alias with no SVG body removed another shape's border")
			}
		})
	}
}

func TestSVGCustomLegendPanelKeepsBothLayers(t *testing.T) {
	base := d2svg.BaseStylesheet
	t.Cleanup(func() { d2svg.BaseStylesheet = base })
	d2svg.BaseStylesheet += `rect[fill="#ffffff"] { filter: none !important }`
	d := neighboringShapes()
	d.Shapes[0].Label = "Entry"
	d.Legend = &d2target.Legend{Shapes: d.Shapes}
	doc := renderCrossingSVG(t, d, nil)
	layers := doc.Find(`rect[stroke="#DEE1EB"]`)
	if layers.Length() != 2 || !layers.Eq(0).Is(`[fill="#F7F7FA"][style*="drop-shadow"]`) || !layers.Eq(1).Is(`[fill="#ffffff"]`) {
		t.Fatal("the custom rule on the white legend panel must leave its separate shadow visible")
	}
}

func TestSVGShortShaftOnContinuousBorder(t *testing.T) {
	d := neighboringShapes()
	d.Shapes = d.Shapes[:1]
	c := *d2target.BaseConnection()
	c.ID, c.Stroke, c.StrokeWidth = "wire", "B1", 1
	c.Route = []*geo.Point{{X: 5, Y: 0}, {X: 40, Y: 0}}
	c.DstArrow = d2target.TriangleArrowhead
	d.Connections = []d2target.Connection{c}
	doc := renderCrossingSVG(t, d, nil)
	if doc.Find(`g.shape > rect.stroke-B1`).Length() != 1 || doc.Find(`g.shape [stroke-opacity],g.shape [mask]`).Length() != 0 {
		t.Fatal("a wire contained within a border should leave the uninterrupted rectangle painted")
	}
	if doc.Find(`path.connection[stroke-opacity="0"][marker-end][mask]`).Length() != 1 ||
		doc.Find(`g.shared-shaft`).Length() != 0 || doc.Find(`marker polygon.connection.fill-B1`).Length() != 1 {
		t.Fatal("only the wire's visible shaft should disappear, retaining its hit target and solid marker")
	}

	c.Opacity = .5
	d.Connections[0] = c
	doc = renderCrossingSVG(t, d, nil)
	if doc.Find(`path.connection[stroke-opacity]`).Length() != 0 || doc.Find(`g[style*="opacity:0.5"] path.connection[marker-end]`).Length() != 1 {
		t.Fatal("a translucent wire and its marker must stay independent")
	}

	c.Opacity = 1
	c.Label, c.LabelPosition, c.LabelWidth, c.LabelHeight, c.FontSize = "more", "INSIDE_MIDDLE_CENTER", 28, 16, 12
	c.Link = "https://example.org/more"
	d.Connections[0] = c
	doc = renderCrossingSVG(t, d, nil)
	if doc.Find(`path.connection[stroke-opacity]`).Length() != 0 ||
		doc.Find(`path.connection[mask][marker-end]`).Length() != 1 || doc.Find(`a[href="https://example.org/more"]`).Text() != "more" {
		t.Fatal("a linked caption must retain its own masked shaft above the continuous shape border")
	}
}

func TestSVGThreeCellsAroundAnEmptyCorner(t *testing.T) {
	d := neighboringShapes()
	c := d.Shapes[0]
	c.ID, c.Pos.Y, c.Link = "c", 30, "https://example.org/c"
	d.Shapes = append(d.Shapes, c)
	doc := renderCrossingSVG(t, d, nil)
	paint := doc.Find(`a[href="https://example.org/c"]`).NextFiltered("g.shared-border")
	if paint.Length() != 1 || paint.Find("rect").Length() != 0 || paint.ChildrenFiltered("path.shape").Length() != 1 || paint.ChildrenFiltered("line.shape").Length() != 2 {
		t.Fatal("expected the L-shaped perimeter and its two dividers outside the last cell's link")
	}
}

func TestSVGAuthoredBlendKeepsIndependentShapePaint(t *testing.T) {
	d := neighboringShapes()
	for i := range d.Shapes {
		d.Shapes[i].Classes = []string{"tile blend"}
	}
	doc := renderCrossingSVG(t, d, nil)
	if doc.Find("g.tile.blend g.shape > rect.stroke-B1").Length() != 2 ||
		doc.Find(`g.shared-border, g.tile.blend [stroke-opacity="0"]`).Length() != 0 {
		t.Fatal("each blended cell must composite its own fill and stroke together")
	}
}
