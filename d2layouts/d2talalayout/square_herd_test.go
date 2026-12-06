package d2talalayout_test

import "testing"

func TestSquareContainerSkipsSingleWallHerding(t *testing.T) {
	source := `
hub: Square Hub {
  shape: square
  a; b; c; d; e; core
  core -> a
  core -> b
}
ext: External {
  x; y
}
hub.a -> ext.x
hub.b -> ext.x
hub.c -> ext.x
hub.d -> ext.y
hub.e -> ext.y
`
	d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
	shapes := shapeMap(d)
	hub, ok := shapes["hub"]
	if !ok {
		t.Fatal("missing hub shape")
	}
	// Previously AssignHerds slammed all 5 children onto one 1D fence of the
	// shape: square container, bloating hub to >1100x1100 px with ~90% empty void.
	if hub.Width != hub.Height {
		t.Fatalf("square container lost 1:1 aspect ratio: %dx%d", hub.Width, hub.Height)
	}
	if hub.Width > 700 || hub.Height > 700 {
		t.Fatalf("square container bloated to %dx%d (want <= 700x700 without 1D herding)", hub.Width, hub.Height)
	}
}
