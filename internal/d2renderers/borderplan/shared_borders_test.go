package borderplan

import (
	"math"
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

func divider(x1, y1, x2, y2 float64) BorderCut {
	return BorderCut{From: geo.Point{X: x1, Y: y1}, To: geo.Point{X: x2, Y: y2}}
}

func borderBox(id string, x, y, w, h int) d2target.Shape {
	s := *d2target.BaseShape()
	s.ID, s.Type, s.Pos, s.Width, s.Height = id, d2target.ShapeRectangle, d2target.Point{X: x, Y: y}, w, h
	s.Stroke, s.StrokeWidth, s.Fill = "#123456", 1, "white"
	return s
}

func TestShapeBorderPartialOwnership(t *testing.T) {
	large := borderBox("large", 0, 0, 10, 16)
	lower := borderBox("lower", 10, 8, 20, 8)
	upper := borderBox("upper", 10, 1, 3, 3)
	large.Fill = "red"
	large.FillPattern = "dots" // The pattern keeps these on their individual paint positions.
	result := SharedShapeBorders([]d2target.Shape{large, lower, upper}, nil, nil)
	a := func(kind svg.PathCommandKind, x, y float64) svg.PathCommand {
		return svg.PathCommand{Kind: kind, End: geo.Point{X: x, Y: y}}
	}
	move, line := svg.PathCommandMove, svg.PathCommandLine
	want := []svg.PathCommand{
		a(move, 10, 4), a(line, 10, 8),
		a(move, 10, 16), a(line, 0, 16), a(line, 0, 0), a(line, 10, 0), a(line, 10, 1),
	}
	if len(result) != 1 || !reflect.DeepEqual(result["large"][0].Path, want) {
		t.Fatalf("residual outline: %#v, want %#v", result, want)
	}
	wantCuts := []BorderCut{
		{From: geo.Point{X: 10, Y: 1}, To: geo.Point{X: 10, Y: 4}},
		{From: geo.Point{X: 10, Y: 8}, To: geo.Point{X: 10, Y: 16}},
	}
	if !reflect.DeepEqual(result[large.ID][0].RectCuts, wantCuts) {
		t.Fatalf("rectangle clip intervals: %v", result[large.ID][0].RectCuts)
	}
	large.Level = 2
	result = SharedShapeBorders([]d2target.Shape{large, lower, upper}, nil, nil)
	if len(result) != 2 || result["upper"] == nil || result["lower"] == nil {
		t.Fatalf("nested shape must be painted later: %v", result)
	}
}

func TestRectBorderRegionExtentFits(t *testing.T) {
	// Two individually valid rectangles can have a combined width larger
	// than int, particularly when a target is rendered by WASM.
	half := int(^uint(0)>>1)/2 + 1
	a := borderBox("a", -half, 0, half, 10)
	b := borderBox("b", 0, 0, half, 10)
	d := d2target.Diagram{Shapes: []d2target.Shape{a, b}}
	if err := d2target.ValidateRenderTarget(&d); err != nil {
		t.Fatalf("expected valid cells: %v", err)
	}
	plan := SharedShapeBorders(d.Shapes, nil, nil)
	if plan[b.ID][0].Region != nil || len(plan[a.ID][0].RectCuts) != 1 {
		t.Fatalf("unrepresentable strip should retain its individual border plans: %+v", plan)
	}
}

func TestShapeBorderCoverageByConnection(t *testing.T) {
	s := borderBox("frame", 0, 0, 20, 12)
	c := shaftWire(20, -3, 20, 15)
	c.Stroke = s.Stroke
	result := SharedShapeBorders([]d2target.Shape{s}, nil, []*d2target.Connection{&c})
	if len(result[s.ID][0].Path) != 4 {
		t.Fatalf("wire must cover right side: %v", result)
	}
	c.Route[0].X, c.Route[1].X = math.Nextafter(20, 21), math.Nextafter(20, 21)
	if got := SharedShapeBorders([]d2target.Shape{s}, nil, []*d2target.Connection{&c}); len(got) != 0 {
		t.Fatalf("nearby wire covered a border: %v", got)
	}
	c.Route[0].X, c.Route[1].X = 20, 20
	c.ZIndex = -1
	if got := SharedShapeBorders([]d2target.Shape{s}, nil, []*d2target.Connection{&c}); len(got) != 0 {
		t.Fatalf("lower wire changed upper border: %v", got)
	}
}

func TestShapeBorderDuplicateIDs(t *testing.T) {
	for _, id := range []string{"", "duplicate"} {
		ambiguous := borderBox(id, 0, 0, 10, 10)
		left := borderBox("left", 100, 0, 20, 20)
		right := borderBox("right", 120, 0, 20, 20)
		got := SharedShapeBorders([]d2target.Shape{ambiguous, ambiguous, left, right}, nil, nil)
		if _, collided := got[id]; collided || got["left"][0].Path == nil {
			t.Fatalf("duplicate ID %q affected other borders: %v", id, got)
		}
		// An unrelated shape sharing the ID in another layer cannot receive
		// the clipping instructions meant for the first occurrence either.
		otherLayer := ambiguous
		otherLayer.ZIndex++
		left.Pos.X = 10
		got = SharedShapeBorders([]d2target.Shape{ambiguous, left, otherLayer}, nil, nil)
		if _, ok := got[id]; ok {
			t.Fatalf("ID %q identifies more than one shape: %v", id, got)
		}
	}
}

func TestShapeBorderCompleteCoverage(t *testing.T) {
	for _, typ := range []string{d2target.ShapeRectangle, d2target.ShapeHexagon, d2target.ShapeDocument, d2target.ShapeDiamond, d2target.ShapePackage, d2target.ShapeOval, d2target.ShapeSQLTable, d2target.ShapeClass} {
		t.Run(typ, func(t *testing.T) {
			first := borderBox("first", -7, 8, 92, 60)
			first.Type = typ
			second := first
			second.ID = "second"
			got := SharedShapeBorders([]d2target.Shape{first, second}, nil, nil)
			if r, ok := got["first"][0]; !ok || r.Path == nil || len(r.Path) != 0 || len(got) != 1 {
				t.Fatalf("expected earlier border wholly removed, got %v", got)
			}
		})
	}
}

func TestShapeBorderRoundedCorners(t *testing.T) {
	left, right := borderBox("left", 0, 0, 20, 20), borderBox("right", 20, 0, 20, 20)
	left.BorderRadius = 5
	right.BorderRadius = 3
	got := SharedShapeBorders([]d2target.Shape{left, right}, nil, nil)
	res := got[left.ID][0].Path
	var cubics int
	for _, cmd := range res {
		if cmd.Kind == svg.PathCommandCubic {
			cubics++
		}
	}
	if cubics != 4 || len(got) != 1 || len(res) != 8 {
		t.Fatalf("expected four intact corners and three sides: %v", got)
	}
	right.Pos = left.Pos
	right.Width, right.Height, right.BorderRadius = 16, 16, left.BorderRadius
	cuts := SharedShapeBorders([]d2target.Shape{left, right}, nil, nil)[left.ID][0].RectCuts
	found := false
	for _, cut := range cuts {
		if cut.Curved && cut.From == (geo.Point{X: 0, Y: 5}) && cut.To == (geo.Point{X: 5, Y: 0}) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing curve cut at shared top-left corner: %v", cuts)
	}
}

func TestShapeBorderBarriers(t *testing.T) {
	a, b := borderBox("a", 0, 0, 20, 20), borderBox("b", 20, 0, 20, 20)
	for _, test := range []struct {
		name   string
		change func(*d2target.Shape)
	}{
		{"different ink", func(s *d2target.Shape) { s.Stroke = "red" }}, {"different weight", func(s *d2target.Shape) { s.StrokeWidth = 2 }},
		{"different class", func(s *d2target.Shape) { s.Classes = []string{"special"} }}, {"different z", func(s *d2target.Shape) { s.ZIndex = 1 }},
		{"stroke alpha", func(s *d2target.Shape) { s.Stroke = "rgba(0,0,0,0.9999)" }}, {"opacity", func(s *d2target.Shape) { s.Opacity = .5 }},
		{"dash", func(s *d2target.Shape) { s.StrokeDash = 1 }}, {"motion offset", func(s *d2target.Shape) { s.MotionOffset = &geo.Point{X: .25} }},
		{"shadow", func(s *d2target.Shape) { s.Shadow = true }}, {"double border", func(s *d2target.Shape) { s.DoubleBorder = true }},
		{"point contact", func(s *d2target.Shape) { s.Pos.Y = 20 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			next := b
			test.change(&next)
			if got := SharedShapeBorders([]d2target.Shape{a, next}, nil, nil); len(got) != 0 {
				t.Fatalf("unexpected edit: %v", got)
			}
		})
	}
	obstacle := b
	obstacle.ID = "overlay"
	obstacle.Opacity = .5
	if got := SharedShapeBorders([]d2target.Shape{a, obstacle, b}, nil, nil); len(got) != 0 {
		t.Fatalf("unrelated effect reordered: %v", got)
	}
	if got := SharedShapeBorders([]d2target.Shape{a, b}, func(i int) bool { return i == 0 }, nil); len(got) != 0 {
		t.Fatalf("renderer veto ignored: %v", got)
	}
}

func TestShapeBorderSingleFoldedPage(t *testing.T) {
	first := borderBox("paper", 0, 0, 120, 96)
	first.Type = d2target.ShapePage
	before := SharedShapeBorders([]d2target.Shape{first}, nil, nil)
	// The front sheet owns the middle of the shared bottom edge. Its folded
	// corner and the short exposed ends of the back sheet still have borders.
	plan := before[first.ID]
	commands, ok := plan[0]
	if !ok || len(plan) != 1 || len(commands.Path) == 0 {
		t.Fatalf("expected only the rear outline to be trimmed: %v", before)
	}
	var from geo.Point
	var corner, bottomMiddle bool
	for _, cmd := range commands.Path {
		if cmd.Kind == svg.PathCommandLine {
			if from == (geo.Point{X: 102, Y: 1}) && cmd.End == (geo.Point{X: 119, Y: 17}) {
				corner = true
			}
			if from.Y == 96 && cmd.End.Y == 96 && min(from.X, cmd.End.X) < 60 && max(from.X, cmd.End.X) > 60 {
				bottomMiddle = true
			}
		}
		from = cmd.End
	}
	if !corner || bottomMiddle {
		t.Fatalf("fold or bottom ownership changed: %v", commands)
	}
	for _, typ := range []string{d2target.ShapeCylinder, d2target.ShapeQueue, d2target.ShapeC4Person} {
		first.Type = typ
		if got := SharedShapeBorders([]d2target.Shape{first}, nil, nil); len(got) != 0 {
			t.Fatalf("%s has no retraced contour: %v", typ, got)
		}
	}
}

func TestShapeBorderSelfRetraceBelongsToOnePaint(t *testing.T) {
	p := func(x float64) geo.Point { return geo.Point{X: x} }
	// One painted path visits [0,5] twice. A separate shape owns [10,15].
	spans := []shaftSpan{{lo: p(0), hi: p(5), index: 0}, {lo: p(0), hi: p(5), index: 1}, {lo: p(10), hi: p(15), index: 2}}
	pieces := []borderPiece{{part: 0}, {part: 0}, {part: 1}}
	changed := map[int]bool{}
	assignBorderLine(shaftLine{axis: 'h'}, spans, pieces, changed)
	if len(changed) != 0 {
		t.Fatalf("single-paint retrace changed: %v", pieces)
	}
	spans[2].lo = p(3)
	assignBorderLine(shaftLine{axis: 'h'}, spans, pieces, changed)
	if !changed[0] || changed[1] || len(pieces[0].visible) != 1 || len(pieces[1].visible) != 1 || pieces[0].visible[0].hi != p(3) || pieces[1].visible[0].hi != p(3) {
		t.Fatalf("both traces must end at the later overlay: %v", pieces)
	}
}

func TestRectBorderRegion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cells []d2target.Shape
		want  RectBorderRegion
	}{
		{"row", []d2target.Shape{borderBox("a", -7, 2, 18, 30), borderBox("b", 11, 2, 25, 30), borderBox("c", 36, 2, 8, 30)}, RectBorderRegion{X: -7, Y: 2, Width: 51, Height: 30, Dividers: []BorderCut{divider(11, 2, 11, 32), divider(36, 2, 36, 32)}}},
		{"column", []d2target.Shape{borderBox("a", 4, -10, 36, 22), borderBox("b", 4, 12, 36, 37)}, RectBorderRegion{X: 4, Y: -10, Width: 36, Height: 59, Dividers: []BorderCut{divider(4, 12, 40, 12)}}},
		{"reverse", []d2target.Shape{borderBox("a", 4, 10, 36, 22), borderBox("b", 4, -27, 36, 37), borderBox("c", 4, -46, 36, 19)}, RectBorderRegion{X: 4, Y: -46, Width: 36, Height: 78, Dividers: []BorderCut{divider(4, -27, 40, -27), divider(4, 10, 40, 10)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &tc.cells[0]
			a.Label, a.LabelPosition, a.LabelWidth, a.LabelHeight = "A", "INSIDE_MIDDLE_CENTER", 8, 9
			a.Link, a.Fill = "https://example.org/a", "red"
			other := borderBox("unrelated", 600, 600, 10, 20)
			got := SharedShapeBorders(append([]d2target.Shape{other}, tc.cells...), nil, nil)
			for i, s := range tc.cells {
				part, found := got[s.ID][0]
				if !found || part.Path == nil || len(part.Path) != 0 || len(part.RectCuts) != 0 {
					t.Fatalf("cell %s should retain only its fill: %+v", s.ID, part)
				}
				if i == len(tc.cells)-1 {
					if !reflect.DeepEqual(part.Region, &tc.want) {
						t.Fatalf("outer border and dividers: got %+v, want %+v", part.Region, tc.want)
					}
				} else if part.Region != nil {
					t.Fatalf("cell %s cannot paint the combined border: %+v", s.ID, part.Region)
				}
			}
			if _, ok := got[other.ID]; ok {
				t.Fatalf("unrelated rectangle was included: %v", got)
			}
		})
	}
}

func TestRectBorderRegionPreservesOwnersAndContent(t *testing.T) {
	a, b := borderBox("a", 0, 0, 20, 20), borderBox("b", 20, 0, 20, 20)
	for _, tc := range []struct {
		name   string
		change func(*d2target.Shape)
	}{
		{"pattern", func(s *d2target.Shape) { s.FillPattern = "dots" }},
		{"oversized label", func(s *d2target.Shape) {
			s.Label, s.LabelPosition, s.LabelWidth, s.LabelHeight = "overflow", "INSIDE_MIDDLE_CENTER", 60, 14
		}},
		{"unmeasured label", func(s *d2target.Shape) { s.Label = "missing dimensions" }},
		{"rounded corners", func(s *d2target.Shape) { s.BorderRadius = 2 }},
		{"different levels", func(s *d2target.Shape) { s.Level = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cell := a
			tc.change(&cell)
			got := SharedShapeBorders([]d2target.Shape{cell, b}, nil, nil)
			for _, p := range got {
				if p[0].Region != nil {
					t.Fatal("combined border changes paint order", p)
				}
			}
		})
	}
	c := shaftWire(25, 0, 35, 0)
	c.Stroke = a.Stroke
	got := SharedShapeBorders([]d2target.Shape{a, b}, nil, []*d2target.Connection{&c})
	if got[b.ID][0].Region != nil || len(got[b.ID][0].RectCuts) == 0 || len(got[a.ID][0].RectCuts) == 0 {
		t.Fatalf("shared route lost its coverage: %v", got)
	}
}
