package d2lib

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestGridBandRecognition(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rows, cols int
		order      string
		shouldOpen bool
	}{
		{"column", 2, 3, "a x b c y d", true},
		{"row", 3, 2, "a b x y c d", true},
		{"leading row", 3, 2, "x y a b c d", true},
		{"stationary trailing row", 3, 2, "a b c d x y", false},
		{"half row", 3, 2, "a b x c d", false},
		{"scattered insertions", 2, 3, "a x b y c d", false},
		{"shuffled survivors", 3, 2, "b a x y c d", false},
		{"replacement and insertion", 3, 2, "a b x y c z", false},
		{"one-cell replacement", 2, 2, "a b x d", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cell := func(id string) string { return fmt.Sprintf("%s: cell {width: 80; height: 50}\n", id) }
			var src strings.Builder
			src.WriteString("layout: grid {rows: 2; columns: 2}\n")
			src.WriteString("title: Release matrix {shape: text; near: top-center}\n")
			for id := range strings.FieldsSeq("a b c d") {
				src.WriteString(cell(id))
			}
			fmt.Fprintf(&src, "steps: {edit: {layout: grid {rows: %d; columns: %d}\n", tc.rows, tc.cols)
			src.WriteString("a: null; b: null; c: null; d: null\n")
			for id := range strings.FieldsSeq(tc.order) {
				src.WriteString(cell(id))
			}
			src.WriteString("}}")
			board, g := compileGridMotionTest(t, src.String())
			old, next := gridNodes(board, g), gridNodes(board.Steps[0], g.Steps[0])
			for _, test := range []struct {
				before, after map[string]*gridNode
				want          gridBand
			}{{old, next, gridBandOpen}, {next, old, gridBandClose}} {
				plans := planGridBands(test.before, test.after)
				if plans["title"] != gridBandNone {
					t.Fatalf("detached title joined the grid band: %v", plans)
				}
				if !tc.shouldOpen {
					if plans != nil {
						t.Fatalf("unexpected band: %v", plans)
					}
					continue
				}
				if plans["x"] != test.want || plans["y"] != test.want {
					t.Fatalf("missing band cells: %v", plans)
				}
				for id := range strings.FieldsSeq("a b c d") {
					moved := gridBandBoundsChanged(old[id], next[id])
					if (plans[id] == test.want) != moved {
						t.Fatalf("unexpected timing for %s, moved=%v: %v", id, moved, plans)
					}
				}
			}
		})
	}
}

func TestGridBandNestedMembership(t *testing.T) {
	board, g := compileGridMotionTest(t, `
rack: {
 layout: grid {rows: 2; columns: 2}
 a: {layout: grid {columns: 1; flow: column}; primary}
 b; c: {layout: grid {columns: 1; flow: column}; primary}; d
}
side: {layout: grid {columns: 2; flow: column}; service}
steps: {edit: {
 rack: {
  layout: grid {rows: 3; columns: 2}
  c: null; d: null
  x: {layout: grid {columns: 2; flow: column}; audit; metrics}; y; c: {layout: grid {columns: 1; flow: column}; primary; extra}; d
  a.extra
 }
 side.observer
}}
`)
	old, next := gridNodes(board, g), gridNodes(board.Steps[0], g.Steps[0])
	plans := planGridBands(old, next)
	for _, id := range []string{"rack", "rack.x", "rack.x.audit", "rack.x.metrics", "rack.y", "rack.c", "rack.d"} {
		if plans[id] != gridBandOpen {
			t.Fatalf("%s missing from band: %v", id, plans)
		}
	}
	for _, id := range []string{"rack.a.extra", "rack.c.extra", "side", "side.observer", "side.service"} {
		if plans[id] != gridBandNone {
			t.Fatalf("unrelated %s joined band: %v", id, plans)
		}
	}
	// An independently added child uses the ordinary pop clock but follows
	// the position of its parent, which is sliding on the band clock.
	motion := newGridMotion(board, board.Steps[0], g, g.Steps[0])
	sample := motion.sample(board.Steps[0], 1360, 2000)
	parent, child := shapeByID(t, sample, "rack.c"), shapeByID(t, sample, "rack.c.extra")
	destParent, destChild := next["rack.c"].shape, next["rack.c.extra"].shape
	if parent.Pos == destParent.Pos || child.Width != destChild.Width || child.Opacity != destChild.Opacity ||
		child.Pos.Y-parent.Pos.Y != destChild.Pos.Y-destParent.Pos.Y {
		t.Fatalf("child failed to follow parent after its own pop settled: frame %v/%v, endpoint %v/%v", child.Pos, parent.Pos, destChild.Pos, destParent.Pos)
	}
}

func TestGridBandStages(t *testing.T) {
	const duration = 900
	start, _ := gridBandOpen.window(duration)
	// The slide settles at 630ms. At a third of the travel time only the neighboring
	// cells have moved; the new band has not started its pop.
	shift, _, alpha := gridBandOpen.sample(210, duration)
	if math.Abs(shift-4./27) > 1e-6 || alpha != 0 {
		t.Fatalf("expected eased opening gap, got travel=%v alpha=%v", shift, alpha)
	}
	shift, scale, alpha := gridBandOpen.sample(float64(start+(duration-start)/4), duration)
	if shift != 1 || math.Abs(scale-.390625) > 1e-12 || alpha != .5 {
		t.Fatalf("expected band settling after neighbors arrived, got travel=%v scale=%v alpha=%v", shift, scale, alpha)
	}
	for ms := 0; ms <= duration; ms++ {
		travel, scale, alpha := gridBandOpen.sample(float64(ms), duration)
		back, shrink, fade := gridBandClose.sample(float64(duration-ms), duration)
		if math.Abs(back-(1-travel)) > 1e-12 || scale != shrink || alpha != fade {
			t.Fatalf("removal not reverse at %dms: %g %g %g / %g %g %g", ms, 1-travel, scale, alpha, back, shrink, fade)
		}
	}
}

// Variable-height cards in one row need only overlap along that axis.
func TestGridBandCenteredCells(t *testing.T) {
	var cells []*gridNode
	for _, s := range []d2target.Shape{
		{ID: "a", Pos: d2target.Point{X: 0, Y: 0}, Width: 40, Height: 40}, {ID: "b", Pos: d2target.Point{X: 40, Y: 10}, Width: 30, Height: 20},
		{ID: "c", Pos: d2target.Point{X: 5, Y: 40}, Width: 30, Height: 20}, {ID: "d", Pos: d2target.Point{X: 40, Y: 40}, Width: 30, Height: 20},
	} {
		cells = append(cells, &gridNode{shape: &s})
	}
	m := gridBandLayout(cells)
	if m == nil || m.rows != 2 || m.cols != 2 || m.slots["b"] != (gridBandSlot{0, 1}) {
		t.Fatalf("lost shared track: %v", m)
	}
}

func TestGridBandConnectedCell(t *testing.T) {
	board, g := compileGridMotionTest(t, `
layout: grid {rows: 2; columns: 2}
a; b; c; d
steps: {edit: {
 layout.columns: 3
 b: null; c: null; d: null
 x; b; c; y; d
 x -> b
}}`)
	full, fullGraph := board.Steps[0], g.Steps[0]
	for _, c := range []struct {
		motion          *gridMotion
		base            *d2target.Diagram
		hidden, visible int
	}{{newGridMotion(board, full, g, fullGraph), full, 540, 630}, {newGridMotion(full, board, fullGraph, g), board, 360, 270}} {
		if c.motion.bands["x"] == gridBandNone {
			t.Fatal("connected stripe undetected")
		}
		if edges := c.motion.sample(c.base, float64(c.hidden), 900).Connections; len(edges) != 0 {
			t.Fatalf("edge visible without its stripe: %v", edges)
		}
		frame := c.motion.sample(c.base, float64(c.visible), 900)
		cell := shapeByID(t, frame, "x")
		if len(frame.Connections) != 1 || frame.Connections[0].Opacity != cell.Opacity || cell.Opacity <= 0 || cell.Opacity >= 1 {
			t.Fatalf("edge and band opacity disagree: %v vs %v", frame.Connections, cell.Opacity)
		}
	}
}
