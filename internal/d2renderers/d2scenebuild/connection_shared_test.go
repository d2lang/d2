package d2scenebuild

import (
	"context"
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2raster"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestSharedShaftPixels(t *testing.T) {
	// Each edge alone is the pixel reference both for the fractional shared
	// centerline and for its own branch and arrowhead.
	for _, reverse := range []bool{false, true} {
		name := "forward"
		if reverse {
			name = "reverse"
		}
		t.Run(name, func(t *testing.T) {
			diagram := validDiagram()
			straight := diagram.Connections[0]
			straight.StrokeWidth = 1
			straight.DstArrow = d2target.TriangleArrowhead
			const y = 10.25
			straight.Route = []*geo.Point{{X: 20, Y: y}, {X: 80, Y: y}}
			branch := straight
			branch.ID = "branch"
			branch.BorderRadius = 4
			branch.Route = []*geo.Point{{X: 20, Y: y}, {X: 55, Y: y}, {X: 55, Y: 45}}
			if reverse {
				slices.Reverse(branch.Route)
				branch.SrcArrow, branch.DstArrow = branch.DstArrow, branch.SrcArrow
			}

			single := renderShaftPixels(t, diagram, straight)
			turn := renderShaftPixels(t, diagram, branch)
			both := renderShaftPixels(t, diagram, straight, branch)
			if fringe := single(35, 9); fringe.R == 0 || fringe.R == 255 {
				t.Fatalf("fixture lacks an antialiased fringe, got %v", fringe)
			}
			compare := func(area image.Rectangle, want func(int, int) color.NRGBA) {
				t.Helper()
				for y := area.Min.Y; y < area.Max.Y; y++ {
					for x := area.Min.X; x < area.Max.X; x++ {
						if got, ref := both(x, y), want(x, y); got != ref {
							t.Fatalf("shared drawing at (%d,%d) = %v, single wire = %v", x, y, got, ref)
						}
					}
				}
			}
			compare(image.Rect(30, 7, 49, 14), single) // Shared shaft.
			compare(image.Rect(65, 3, 80, 18), single) // Straight shaft and marker.
			compare(image.Rect(48, 18, 62, 46), turn)  // Bent branch and marker.
		})
	}
}

func TestSharedShaftMasksBranchMarkerWithItsShaft(t *testing.T) {
	diagram := validDiagram()
	straight := diagram.Connections[0]
	branch := straight
	branch.ID = "branch"
	branch.DstArrow = d2target.TriangleArrowhead
	branch.Route = []*geo.Point{{X: 20, Y: 10}, {X: 55, Y: 10}, {X: 55, Y: 45}}

	// A neighboring caption partially masks the join between the branch's
	// arrowhead and its shaft. The straight wire is nowhere near that join.
	caption := straight
	caption.ID = "caption"
	caption.Route = []*geo.Point{{X: 35, Y: 50}, {X: 75, Y: 50}}
	caption.Label, caption.LabelWidth, caption.LabelHeight = " ", 28, 16
	caption.LabelPosition = label.OutsideTopCenter.String()
	caption.FontSize, caption.Color = 16, "#000"

	ref := renderShaftPixels(t, diagram, branch, caption)
	got := renderShaftPixels(t, diagram, straight, branch, caption)
	for y := 28; y < 45; y++ {
		for x := 47; x < 63; x++ {
			if a, b := got(x, y), ref(x, y); a != b {
				t.Fatalf("masked branch at (%d,%d) = %v, single branch = %v", x, y, a, b)
			}
		}
	}
}

func TestSharedShaftPartialOverlapHasNoCapSeam(t *testing.T) {
	diagram := validDiagram()
	wire := diagram.Connections[0]
	wire.StrokeWidth = 1
	const y = 10.25
	wire.Route = []*geo.Point{{X: 20, Y: y}, {X: 80, Y: y}}
	first, second := wire, wire
	first.Route = []*geo.Point{wire.Route[0], {X: 60, Y: y}}
	second.ID = "second"
	second.Route = []*geo.Point{{X: 40, Y: y}, wire.Route[1]}
	want := renderShaftPixels(t, diagram, wire)
	for _, reverse := range []bool{false, true} {
		if reverse {
			slices.Reverse(second.Route)
		}
		got := renderShaftPixels(t, diagram, first, second)
		for x := 20; x < 80; x++ {
			for y := 8; y < 13; y++ {
				if actual, expected := got(x, y), want(x, y); actual != expected {
					t.Fatalf("reverse=%t pixel at (%d,%d) = %v, continuous wire = %v", reverse, x, y, actual, expected)
				}
			}
		}
	}
}

func renderShaftPixels(t *testing.T, diagram *d2target.Diagram, connections ...d2target.Connection) func(int, int) color.NRGBA {
	t.Helper()
	diagram.Connections = connections
	doc, err := Build(context.Background(), diagram, Options{})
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
