package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

// shapeGap is the distance between two shapes that do not overlap, along the
// axis that separates them.
func shapeGap(t *testing.T, diagram *d2target.Diagram, firstID, secondID string) int {
	t.Helper()
	var first, second *d2target.Shape
	for i, shape := range diagram.Shapes {
		switch shape.ID {
		case firstID:
			first = &diagram.Shapes[i]
		case secondID:
			second = &diagram.Shapes[i]
		}
	}
	if first == nil || second == nil {
		t.Fatalf("diagram does not have both %s and %s", firstID, secondID)
	}
	horizontal := max(second.Pos.X-(first.Pos.X+first.Width), first.Pos.X-(second.Pos.X+second.Width))
	vertical := max(second.Pos.Y-(first.Pos.Y+first.Height), first.Pos.Y-(second.Pos.Y+second.Height))
	return max(horizontal, vertical)
}

// Gap normalization pulled two connected shapes that started further apart
// than 150 to exactly 150. The tight-gap trial lets such a pair come as close
// as 60, and its drawing is kept when the completed-layout score prefers it.
func TestTightGapsCloseAPlainConnection(t *testing.T) {
	diagram := compileDefaultMode(t, "a.b -> c.d")
	if gap := shapeGap(t, diagram, "a", "c"); gap < 60 || gap >= 150 {
		t.Fatalf("the two containers are %d apart, want at least 60 and less than 150", gap)
	}
}

// A label shares the gap with its connection, so a labelled pair keeps the
// fixed target.
func TestTightGapsKeepRoomForALabel(t *testing.T) {
	diagram := compileDefaultMode(t, "a.b -> c.d: reads")
	if gap := shapeGap(t, diagram, "a", "c"); gap < 150 {
		t.Fatalf("the two containers are %d apart, want at least 150", gap)
	}
}
