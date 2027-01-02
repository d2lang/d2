package d2talalayout_test

import "testing"

const squareHubSource = `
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

func TestSquareContainerSkipsSingleWallHerding(t *testing.T) {
	d := compileRoutingDiagram(t, testLogCtx(t), squareHubSource, 1, nil)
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

func TestForcedHierarchySquareHub(t *testing.T) {
	d := compileWithDefaults(t, "layout: hierarchical\n"+squareHubSource)
	assertInsideContainers(t, d)
	assertNoOverlaps(t, d)
	hub := shapeMap(d)["hub"]
	if hub.Width != hub.Height || hub.Width > 700 {
		t.Fatalf("expected a compact square, got %dx%d", hub.Width, hub.Height)
	}
	for _, edge := range d.Connections {
		if len(edge.Route) != 2 {
			t.Errorf("expected a straight line on %s", edge.ID)
		}
	}
}
