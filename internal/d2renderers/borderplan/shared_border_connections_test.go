package borderplan

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestSharedBorderConnectionsRespectPaintOrderAndMasks(t *testing.T) {
	box := *d2target.BaseShape()
	wire := *d2target.BaseConnection()
	wire.Stroke = "#123455"
	other := wire
	other.Stroke = "red"
	lower := wire
	lower.ZIndex = -1
	pick := func(shapes []d2target.Shape, edges []d2target.Connection, reject int) []*d2target.Connection {
		got, _ := SharedBorderConnections(edges, shapes, func(i int) bool { return i != reject }, nil)
		return got
	}
	if got, _ := SharedBorderConnections([]d2target.Connection{wire}, []d2target.Shape{box}, nil, nil); len(got) != 1 {
		t.Fatal("nil eligibility should allow the default solid wire")
	}
	got := pick([]d2target.Shape{box}, []d2target.Connection{wire, other, wire, lower}, -1)
	if len(got) != 2 || got[1].ZIndex != -1 {
		t.Fatalf("crossed an intervening paint: %v", got)
	}
	if got := pick([]d2target.Shape{box}, []d2target.Connection{wire, wire}, 0); len(got) != 0 {
		t.Fatal("crossed an ineligible paint")
	}
	caption := wire
	caption.Label = "hole"
	if got := pick([]d2target.Shape{box}, []d2target.Connection{wire, caption}, -1); len(got) != 0 {
		t.Fatal("ignored a board-wide label mask")
	}
}

func TestBorderOwnsEnclosedShaft(t *testing.T) {
	box := borderBox("box", 0, 0, 100, 25)
	wire := shaftWire(80, 0, 20, 0)
	wire.Stroke = box.Stroke
	vertical := shaftWire(100, 3, 100, 20)
	vertical.Stroke, vertical.SrcArrow = box.Stroke, d2target.TriangleArrowhead
	partial := shaftWire(20, 0, 110, 0)
	partial.Stroke = box.Stroke
	hollow := partial
	hollow.DstArrow = d2target.DiamondArrowhead
	hidden := box
	hidden.ID, hidden.Fill, hidden.Pos.Y = "other", "red", -10
	owner, covered := SharedBorderConnections([]d2target.Connection{wire, vertical, partial}, []d2target.Shape{box}, nil, nil)
	if len(owner) != 1 || owner[0].Route[1] != partial.Route[1] || len(covered) != 2 || !covered[0] || !covered[1] {
		t.Fatalf("expected the rectangle to own both enclosed wires, got owners %v, covered %v", owner, covered)
	}
	for _, tc := range []struct {
		name     string
		shapes   []d2target.Shape
		edges    []d2target.Connection
		eligible func(int) bool
	}{
		{"intervening shape", []d2target.Shape{box, hidden}, []d2target.Connection{wire}, nil},
		{"unpainted shape", []d2target.Shape{box}, []d2target.Connection{wire}, func(int) bool { return false }},
		{"intervening hollow marker", []d2target.Shape{box}, []d2target.Connection{hollow, wire}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owners, covered := SharedBorderConnections(tc.edges, tc.shapes, nil, tc.eligible)
			if len(covered) != 0 || len(owners) != len(tc.edges) {
				t.Fatalf("paint order changed: owners %v, covered %v", owners, covered)
			}
		})
	}
	// The higher-level box is painted last regardless of input order.
	box.Level++
	if _, covered := SharedBorderConnections([]d2target.Connection{wire}, []d2target.Shape{box, hidden}, nil, nil); !covered[0] {
		t.Fatal("missed last box by level")
	}
	// A short wire near a corner can flip direction when its endpoint shape
	// has a very thick outline. Check the actual inset shaft, including the
	// portion extending outside the border after that flip.
	thick := borderBox("thick", -100, -100, 2, 2)
	thick.StrokeWidth = 30
	flipped := shaftWire(2, 0, 3, 0)
	flipped.Dst, flipped.Stroke = thick.ID, box.Stroke
	if _, covered := SharedBorderConnections([]d2target.Connection{flipped}, []d2target.Shape{thick, box}, nil, nil); len(covered) != 0 {
		t.Fatal("removed the portion of the inset shaft outside the rectangle")
	}
}
