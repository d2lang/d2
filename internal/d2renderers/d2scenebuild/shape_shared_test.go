package d2scenebuild

import (
	"context"
	"fmt"
	"image/color"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2raster"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/lib/geo"
)

func TestSharedShapeBorderPixels(t *testing.T) {
	for _, tc := range []struct {
		name      string
		shapeType string
		radius    int
	}{
		{"rectangles", d2target.ShapeRectangle, 0},
		{"rounded", d2target.ShapeRectangle, 5},
		{"squares", d2target.ShapeSquare, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := effectTestShape("first", tc.shapeType, 10, 10, 50, 50)
			second := effectTestShape("second", tc.shapeType, 60, 25, 20, 20)
			first.BorderRadius, second.BorderRadius = tc.radius, tc.radius
			first.Stroke, second.Stroke = "#101010", "#101010"
			first.StrokeWidth, second.StrokeWidth = 1, 1
			first.Fill, second.Fill = "#ffe0aa", "#bedaff"

			// The single-border control keeps the same two fills and draw order.
			// Only the earlier shape's ink is transparent.
			oneBorder := first
			oneBorder.Stroke = "transparent"
			got := nativeShapePixels(t, first, second)
			single := nativeShapePixels(t, oneBorder, second)
			firstOnly := nativeShapePixels(t, first)
			for y := 32; y <= 38; y++ {
				for x := 57; x <= 62; x++ {
					if actual, want := got(x, y), single(x, y); actual != want {
						t.Fatalf("shared side at (%d,%d) = %v, one border over both fills = %v", x, y, actual, want)
					}
				}
			}
			for y := 8; y <= 62; y++ {
				for x := 8; x < 62; x++ {
					if x > 56 && y >= 24 && y <= 46 {
						continue
					}
					if actual, want := got(x, y), firstOnly(x, y); actual != want {
						t.Fatalf("outside shared side at (%d,%d) = %v, one shape = %v", x, y, actual, want)
					}
				}
			}
		})
	}
}

func TestSharedGridBorderJunctions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cells     []d2target.Point
		perimeter d2scene.Box
		outline   []d2scene.PathCommand
		dividers  []d2scene.PathCommand
	}{
		{"rows", []d2target.Point{{X: 10, Y: 10}, {X: 10, Y: 50}},
			d2scene.Box{X: 10, Y: 10, Width: 120, Height: 80}, nil,
			[]d2scene.PathCommand{d2scene.MoveTo(10, 50), d2scene.LineTo(130, 50)}},
		{"columns", []d2target.Point{{X: 10, Y: 10}, {X: 130, Y: 10}},
			d2scene.Box{X: 10, Y: 10, Width: 240, Height: 40}, nil,
			[]d2scene.PathCommand{d2scene.MoveTo(130, 10), d2scene.LineTo(130, 50)}},
		{"two by two", []d2target.Point{{X: 10, Y: 10}, {X: 130, Y: 10}, {X: 10, Y: 50}, {X: 130, Y: 50}},
			d2scene.Box{X: 10, Y: 10, Width: 240, Height: 80}, nil, []d2scene.PathCommand{
				d2scene.MoveTo(10, 50), d2scene.LineTo(250, 50),
				d2scene.MoveTo(130, 10), d2scene.LineTo(130, 90),
			}},
		{"L", []d2target.Point{{X: 10, Y: 10}, {X: 130, Y: 10}, {X: 10, Y: 50}},
			d2scene.Box{}, []d2scene.PathCommand{
				d2scene.MoveTo(10, 10), d2scene.LineTo(250, 10), d2scene.LineTo(250, 50),
				d2scene.LineTo(130, 50), d2scene.LineTo(130, 90), d2scene.LineTo(10, 90), d2scene.ClosePath(),
			}, []d2scene.PathCommand{
				d2scene.MoveTo(10, 50), d2scene.LineTo(130, 50),
				d2scene.MoveTo(130, 10), d2scene.LineTo(130, 50),
			}},
		{"hole", []d2target.Point{
			{X: 10, Y: 10}, {X: 130, Y: 10}, {X: 250, Y: 10}, {X: 10, Y: 50},
			{X: 250, Y: 50}, {X: 10, Y: 90}, {X: 130, Y: 90}, {X: 250, Y: 90},
		}, d2scene.Box{}, []d2scene.PathCommand{
			d2scene.MoveTo(10, 10), d2scene.LineTo(370, 10), d2scene.LineTo(370, 130), d2scene.LineTo(10, 130), d2scene.ClosePath(),
			d2scene.MoveTo(130, 50), d2scene.LineTo(130, 90), d2scene.LineTo(250, 90), d2scene.LineTo(250, 50), d2scene.ClosePath(),
		}, []d2scene.PathCommand{
			d2scene.MoveTo(10, 50), d2scene.LineTo(130, 50), d2scene.MoveTo(250, 50), d2scene.LineTo(370, 50),
			d2scene.MoveTo(10, 90), d2scene.LineTo(130, 90), d2scene.MoveTo(250, 90), d2scene.LineTo(370, 90),
			d2scene.MoveTo(130, 10), d2scene.LineTo(130, 50), d2scene.MoveTo(250, 10), d2scene.LineTo(250, 50),
			d2scene.MoveTo(130, 90), d2scene.LineTo(130, 130), d2scene.MoveTo(250, 90), d2scene.LineTo(250, 130),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := d2target.NewDiagram()
			fills := [...]string{"#fff", "#ffccaa", "#aaddbb", "#bedaff"}
			for i, p := range tc.cells {
				cell := effectTestShape(fmt.Sprintf("cell-%d", i), d2target.ShapeRectangle, p.X, p.Y, 120, 40)
				cell.Fill = fills[i%len(fills)]
				cell.Stroke, cell.StrokeWidth = "#101010", 1
				d.Shapes = append(d.Shapes, cell)
			}
			last := &d.Shapes[len(d.Shapes)-1]
			last.Link = "https://example.org/cell"
			if tc.name == "L" {
				// A wire on the same horizontal line, wholly outside the
				// cells, must not break their continuous border.
				wire := *d2target.BaseConnection()
				wire.ID, wire.Src, wire.Dst = "wire", d.Shapes[0].ID, last.ID
				wire.Stroke, wire.StrokeWidth = last.Stroke, last.StrokeWidth
				wire.Route = []*geo.Point{{X: -40, Y: 10}, {X: -10, Y: 10}}
				d.Connections = []d2target.Connection{wire}
			}
			ctx := context.Background()
			pad := int64(4)
			opt := Options{Pad: &pad, LinkBudget: LinkBudget{MaxRegions: 1, MaxStringBytes: 100}}
			got, err := Build(ctx, d, opt)
			if err != nil {
				t.Fatal(err)
			}
			// Native paged exports link just the authored cell, including its stroke.
			linkBox := d2scene.Box{X: float64(last.Pos.X - 1), Y: float64(last.Pos.Y - 1), Width: 122, Height: 42}
			if len(got.Links) != 1 || got.Links[0].Box != linkBox {
				t.Fatalf("links = %v, want last cell %v", got.Links, linkBox)
			}
			// Keep the authored fills. Supply the perimeter and dividers as a separate,
			// independent reference so every T junction and both ends are checked.
			for i := range d.Shapes {
				d.Shapes[i].Stroke = "transparent"
			}
			want, err := Build(ctx, d, opt)
			if err != nil {
				t.Fatal(err)
			}
			stroke := &d2scene.Stroke{
				Paint: d2scene.SolidPaint{Color: color.NRGBA{R: 16, G: 16, B: 16, A: 255}},
				Width: 1, Cap: d2scene.CapButt, Join: d2scene.JoinRound, MiterLimit: 4,
			}
			var frame d2scene.Primitive = d2scene.Rect{Box: tc.perimeter, Stroke: stroke}
			if tc.outline != nil {
				frame = d2scene.Path{Commands: tc.outline, Stroke: stroke}
			}
			want.Root.Children = append(want.Root.Children, d2scene.NewNode(frame))
			for i := 0; i < len(tc.dividers); i += 2 {
				line := d2scene.Path{Commands: tc.dividers[i : i+2], Stroke: stroke}
				want.Root.Children = append(want.Root.Children, d2scene.NewNode(line))
			}
			for _, scale := range []float64{0.75, 1, 1.25, 2} {
				options := shapeEffectFrameOptions()
				options.Scale = scale
				grid, err := d2raster.Render(ctx, got, options)
				if err != nil {
					t.Fatal(err)
				}
				reference, err := d2raster.Render(ctx, want, options)
				if err != nil {
					t.Fatal(err)
				}
				if grid.Bounds() != reference.Bounds() {
					t.Fatalf("grid bounds %v, reference %v", grid.Bounds(), reference.Bounds())
				}
				for y := 0; y < grid.Bounds().Dy(); y++ {
					for x := 0; x < grid.Bounds().Dx(); x++ {
						if actual, expected := grid.NRGBAAt(x, y), reference.NRGBAAt(x, y); actual != expected {
							t.Fatalf("scale %g pixel (%d,%d) = %v, single stroke per grid line = %v", scale, x, y, actual, expected)
						}
					}
				}
			}
		})
	}
}

func TestSharedCurvedAndDiagonalBorderPixels(t *testing.T) {
	for _, shapeType := range []string{d2target.ShapeOval, d2target.ShapeParallelogram} {
		t.Run(shapeType, func(t *testing.T) {
			a := effectTestShape("a", shapeType, 10, 10, 50, 50)
			b := a
			b.ID = "b"
			a.Fill, b.Fill = "#fff", "#bedaff"
			// Two coincident ellipses and two parallelograms touching along a
			// diagonal exercise each renderer's original body primitive.
			if shapeType == d2target.ShapeParallelogram {
				a.Width, a.Height = 52, 26
				b.Width, b.Height = a.Width, a.Height
				b.Pos.X += 26
			}
			both := nativeShapePixels(t, a, b)
			a.Stroke = "transparent"
			single := nativeShapePixels(t, a, b)
			if shapeType == d2target.ShapeOval {
				for y := 8; y <= 62; y++ {
					for x := 8; x <= 62; x++ {
						if got, want := both(x, y), single(x, y); got != want {
							t.Fatalf("coincident outlines at (%d,%d) = %v, one ellipse = %v", x, y, got, want)
						}
					}
				}
				return
			}
			for x := 41; x <= 54; x++ {
				for y := 70 - x; y <= 74-x; y++ {
					if got, want := both(x, y), single(x, y); got != want {
						t.Fatalf("shared diagonal at (%d,%d) = %v, one border = %v", x, y, got, want)
					}
				}
			}
		})
	}
}

func TestSinglePagePaintsSharedSidesOnce(t *testing.T) {
	page := effectTestShape("page", d2target.ShapePage, 10, 10, 80, 60)
	page.Stroke, page.StrokeWidth = "#111", 1
	single := page
	single.Type = d2target.ShapeRectangle
	got := nativeShapePixels(t, page)
	want := nativeShapePixels(t, single)
	// Both native paths in one page draw the left side. A rectangle
	// supplies a separate single-stroke reference on that same centerline.
	for y := 25; y < 56; y++ {
		for x := 7; x < 14; x++ {
			if actual, expected := got(x, y), want(x, y); actual != expected {
				t.Fatalf("page side at (%d,%d) = %v, one border = %v", x, y, actual, expected)
			}
		}
	}
}

func TestPageLegendIconUsesOwnBorders(t *testing.T) {
	diagram := legendTestDiagram()
	page := legendShape("page", "Page")
	page.Type = d2target.ShapePage
	diagram.Legend = &d2target.Legend{Shapes: []d2target.Shape{page}}
	doc, err := Build(context.Background(), diagram, Options{})
	if err != nil {
		t.Fatal(err)
	}
	geometry := findSceneNode(t, doc.Root, "legend:shape:0:icon:shape")
	// The outer path still paints the page fill. Its remaining outline is
	// separate from the inner folded-corner path.
	if len(geometry.Children) != 3 {
		t.Fatalf("legend page has %d paint nodes, want a fill, its residual stroke and the fold", len(geometry.Children))
	}
	fill := geometry.Children[0].Primitive.(d2scene.Path)
	border := geometry.Children[1].Primitive.(d2scene.Path)
	fold := geometry.Children[2].Primitive.(d2scene.Path)
	if fill.Fill == nil || fill.Stroke != nil || border.Fill != nil || border.Stroke == nil || fold.Stroke == nil {
		t.Fatal("legend page lost a fill or painted its repeated border twice")
	}
}

func TestConnectionSharesShapeBorderPixels(t *testing.T) {
	d := validDiagram()
	box := effectTestShape("box", d2target.ShapeRectangle, 35, 10, 30, 18)
	box.Fill, box.Stroke, box.StrokeWidth = "#f4ddbf", "#101010", 1
	edge := &d.Connections[0]
	edge.Stroke, edge.StrokeWidth = box.Stroke, box.StrokeWidth
	d.Shapes = append(d.Shapes, box)
	together := nativeSharedPixels(t, d)
	d.Shapes[2].Stroke = "transparent"
	one := nativeSharedPixels(t, d)
	for x := 39; x < 61; x++ {
		for y := 7; y < 13; y++ {
			if got, want := together(x, y), one(x, y); got != want {
				t.Fatalf("route on box at (%d,%d) = %v, one stroke = %v", x, y, got, want)
			}
		}
	}
}

func TestShortConnectionOnLongerShapeBorder(t *testing.T) {
	for _, width := range []float64{1, 1.5, 2, 5} {
		d := validDiagram()
		box := effectTestShape("box", d2target.ShapeRectangle, 35, 10, 50, 30)
		box.Fill, box.Stroke, box.StrokeWidth = "transparent", "#000", width
		d.Shapes = append(d.Shapes, box)
		c := &d.Connections[0]
		c.Stroke, c.StrokeWidth = box.Stroke, width
		c.Route = []*geo.Point{{X: 40, Y: 10}, {X: 72, Y: 10}}
		got := nativeSharedPixels(t, d)
		d.Connections = nil
		want := nativeSharedPixels(t, d)
		for y := 6; y <= 14; y++ {
			for x := 35; x < 77; x++ {
				if actual, expected := got(x, y), want(x, y); actual != expected {
					t.Fatalf("width %g at (%d,%d) = %v, uninterrupted border = %v", width, x, y, actual, expected)
				}
			}
		}
	}
}

func nativeShapePixels(t *testing.T, shapes ...d2target.Shape) func(int, int) color.NRGBA {
	t.Helper()
	diagram := d2target.NewDiagram()
	diagram.Shapes = shapes
	return nativeSharedPixels(t, diagram)
}

func nativeSharedPixels(t *testing.T, diagram *d2target.Diagram) func(int, int) color.NRGBA {
	t.Helper()
	pad := int64(4)
	doc, err := Build(context.Background(), diagram, Options{Pad: &pad})
	if err != nil {
		t.Fatal(err)
	}
	img, err := d2raster.Render(context.Background(), doc, shapeEffectFrameOptions())
	if err != nil {
		t.Fatal(err)
	}
	return func(x, y int) color.NRGBA {
		return img.NRGBAAt(x-int(doc.ViewBox.X), y-int(doc.ViewBox.Y))
	}
}
