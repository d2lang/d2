package d2talalayout_test

import "testing"

// Two shapes that each share several connections with a hub were clustered
// and stacked on one side of it, where all six connections crowded one face
// and bent. Left apart, they take opposite sides and every connection is
// straight.
func TestMultiplyConnectedPairTakesOppositeSides(t *testing.T) {
	const source = `ada -> hub
bob -> hub
ada -> hub
bob -> hub
hub -> bob
hub -> ada`
	diagram := compileDefaultMode(t, source)
	if bends := routeBends(diagram); bends != 0 {
		t.Fatalf("got %d bends, want every connection straight", bends)
	}
	center := make(map[string][2]int, len(diagram.Shapes))
	for _, shape := range diagram.Shapes {
		center[shape.ID] = [2]int{shape.Pos.X + shape.Width/2, shape.Pos.Y + shape.Height/2}
	}
	ada, hub, bob := center["ada"], center["hub"], center["bob"]
	between := func(axis int) bool {
		return (ada[axis] < hub[axis] && hub[axis] < bob[axis]) || (bob[axis] < hub[axis] && hub[axis] < ada[axis])
	}
	if !between(0) && !between(1) {
		t.Fatalf("hub at %v is not between ada at %v and bob at %v", hub, ada, bob)
	}
}
