package borderplan

import (
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

func TestRectBorderGrid(t *testing.T) {
	// Different row heights and column widths. Paint order is not row order.
	cells := []d2target.Shape{
		borderBox("br", 0, 8, 20, 12), borderBox("tl", -8, -4, 8, 12),
		borderBox("bl", -8, 8, 8, 12), borderBox("tr", 0, -4, 20, 12),
	}
	plans := SharedShapeBorders(cells, nil, nil)
	frame := &RectBorderRegion{X: -8, Y: -4, Width: 28, Height: 24, Dividers: []BorderCut{divider(-8, 8, 20, 8), divider(0, -4, 0, 20)}}
	if got := plans["tr"][0].Region; !reflect.DeepEqual(got, frame) {
		t.Fatalf("grid on last cell = %+v, want %+v", got, frame)
	}
	for _, cell := range cells[:3] {
		if p := plans[cell.ID][0]; p.Path == nil || len(p.Path) != 0 || p.Region != nil {
			t.Fatalf("additional frame or border on %s: %+v", cell.ID, p)
		}
	}
	for _, change := range []func(*d2target.Shape){
		func(s *d2target.Shape) { s.Pos.X++ }, func(s *d2target.Shape) { s.Height-- },
		func(s *d2target.Shape) { s.Pos = cells[0].Pos }, func(s *d2target.Shape) { s.Level++ },
		func(s *d2target.Shape) { s.BorderRadius = 2 }, func(s *d2target.Shape) { s.Stroke = "red" },
	} {
		altered := append([]d2target.Shape(nil), cells...)
		change(&altered[2])
		for _, p := range SharedShapeBorders(altered, nil, nil) {
			if g := p[0].Region; g != nil && reflect.DeepEqual(g, frame) {
				t.Fatalf("unexpected complete grid with modified cell: %+v", altered[2])
			}
		}
	}
}

func TestRectBorderRegionWithWires(t *testing.T) {
	cells := []d2target.Shape{borderBox("a", 0, 0, 10, 10), borderBox("b", 10, 0, 10, 10), borderBox("c", 0, 10, 10, 10)}
	for _, tc := range []struct {
		name   string
		wire   d2target.Connection
		region bool
	}{
		{"perpendicular crossing", shaftWire(2, -5, 2, 30), true},
		{"horizontal crossing", shaftWire(-5, 5, 25, 5), true},
		{"touches endpoint", shaftWire(20, 0, 40, 0), true},
		{"same line farther away", shaftWire(30, 0, 40, 0), true},
		{"owns shared side", shaftWire(5, 10, 15, 10), false},
		{"owns exterior", shaftWire(-10, 0, 2, 0), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.wire
			c.Stroke = cells[0].Stroke
			plans := SharedShapeBorders(cells, nil, []*d2target.Connection{&c})
			got := plans["c"][0].Region
			if (got != nil && len(got.Outline) != 0) != tc.region {
				t.Fatalf("expected continuous L perimeter = %v, got %+v", tc.region, got)
			}
		})
	}
}

func TestRectLRegionInEveryPaintOrder(t *testing.T) {
	cells := []d2target.Shape{borderBox("a", 0, 0, 45, 30), borderBox("b", 45, 0, 45, 30), borderBox("c", 0, 30, 45, 30)}
	far := borderBox("other", 1, 500, 7, 4)
	p := func(x, y int) geo.Point { return geo.Point{X: float64(x), Y: float64(y)} }
	want := &RectBorderRegion{X: 0, Y: 0, Width: 90, Height: 60, Outline: []svg.PathCommand{
		{Kind: svg.PathCommandMove, End: p(0, 0)}, {Kind: svg.PathCommandLine, End: p(90, 0)},
		{Kind: svg.PathCommandLine, End: p(90, 30)}, {Kind: svg.PathCommandLine, End: p(45, 30)},
		{Kind: svg.PathCommandLine, End: p(45, 60)}, {Kind: svg.PathCommandLine, End: p(0, 60)}, {Kind: svg.PathCommandClose},
	}, Dividers: []BorderCut{{From: p(0, 30), To: p(45, 30)}, {From: p(45, 0), To: p(45, 30)}}}
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		shapes := []d2target.Shape{cells[order[0]], far, cells[order[1]], cells[order[2]]}
		plans := SharedShapeBorders(shapes, nil, nil)
		if len(plans) != 3 || !reflect.DeepEqual(plans[shapes[3].ID][0].Region, want) {
			t.Fatalf("paint order %v changed the L outline or its dividers: %+v", order, plans[shapes[3].ID][0].Region)
		}
	}
}

func TestRectRegionsKeepInterveningPaint(t *testing.T) {
	a, b := borderBox("a", 0, 0, 30, 30), borderBox("b", 30, 0, 30, 30)
	for _, other := range []d2target.Shape{
		borderBox("inside", 3, 3, 12, 12),  // Enclosed without sharing a side.
		borderBox("overlap", 5, 5, 30, 30), // Two pairs of perpendicular crossings.
		borderBox("near", 5, -12, 10, 10),  // The thick stroke reaches across the gap.
	} {
		a.StrokeWidth, b.StrokeWidth, other.StrokeWidth = 8, 8, 8
		plans := SharedShapeBorders([]d2target.Shape{a, other, b}, nil, nil)
		if plans[b.ID][0].Region != nil {
			t.Fatalf("moved an outline across %s", other.ID)
		}
	}
}

func TestRectBorderRegionBesideRoundedBend(t *testing.T) {
	cells := []d2target.Shape{borderBox("a", 16, 6, 4, 4), borderBox("b", 20, 6, 4, 4), borderBox("c", 16, 10, 4, 4)}
	wire := shaftWire(0, 15, 40, 15)
	wire.Route = []*geo.Point{wire.Route[0], geo.NewPoint(20, 0), wire.Route[1]}
	wire.Stroke = cells[0].Stroke
	if plan := SharedShapeBorders(cells, nil, []*d2target.Connection{&wire}); plan["c"][0].Region == nil {
		t.Fatal("a rounded bend above the cells does not paint its horizontal chord")
	}
}
