package d2target

import "testing"

func TestSharedBorderConnectionsRespectPaintOrderAndMasks(t *testing.T) {
	box := *BaseShape()
	wire := *BaseConnection()
	wire.Stroke = "#123455"
	other := wire
	other.Stroke = "red"
	lower := wire
	lower.ZIndex = -1
	pick := func(shapes []Shape, edges []Connection, reject int) []Connection {
		return SharedBorderConnections(edges, shapes, func(i int) bool { return i != reject })
	}
	got := pick([]Shape{box}, []Connection{wire, other, wire, lower}, -1)
	if len(got) != 2 || got[1].ZIndex != -1 {
		t.Fatalf("crossed an intervening paint: %v", got)
	}
	if got := pick([]Shape{box}, []Connection{wire, wire}, 0); len(got) != 0 {
		t.Fatal("crossed an ineligible paint")
	}
	caption := wire
	caption.Label = "hole"
	if got := pick([]Shape{box}, []Connection{wire, caption}, -1); len(got) != 0 {
		t.Fatal("ignored a board-wide label mask")
	}
}
