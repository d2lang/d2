package d2talalayout_test

import (
	"fmt"
	"strings"
	"testing"
)

// stackedHub is a hub with eight branches, each ending in its own arrowhead at
// the hub, two of them with a leaf. Tree placement gives each arrowhead a side
// of the hub and a hub has four, so four branches went behind others and their
// connections crossed, at the top level and in a container. It is the smallest
// hub found to fail both ways: with fewer branches or leaves, one placement
// draws it without a crossing.
func stackedHub() string {
	arrowheads := []string{"triangle", "diamond", "circle", "box", "cross", "arrow", "cf-one", "cf-many"}
	var tree strings.Builder
	for i, arrowhead := range arrowheads {
		fmt.Fprintf(&tree, "b%d -> hub: {target-arrowhead.shape: %s}\n", i, arrowhead)
	}
	tree.WriteString("l1a -> b1\nl4a -> b4\n")
	return tree.String()
}

// The stacked hub is drawn in layers: no crossing, and each leaf joins its
// branch with at most one bend and each branch the hub with at most two.
func TestStackedTreeIsDrawnInLayers(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{name: "top level", source: stackedHub()},
		{name: "in a container", source: "group: {\n" + stackedHub() + "}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diagram := compileDefaultMode(t, tc.source)
			if crossings := fanRouteCrossings(diagram.Connections); crossings != 0 {
				t.Errorf("the tree has %d crossings, want none", crossings)
			}
			if bends := routeBends(diagram); bends > 2+2*8 {
				t.Errorf("the tree has %d bends, want at most %d", bends, 2+2*8)
			}
		})
	}
}

// A hub with nine bare branches, each ending in its own arrowhead. In compact
// layers two of its connections reached the hub in the other order from their
// branches and crossed beside it. Of hubs with five to nine branches, only
// hubs with nine did, and this is the smallest of them. The layers with the
// usual gaps draw it without a crossing.
func TestStackedTreeLayersAvoidCrossing(t *testing.T) {
	arrowheads := []string{"triangle", "diamond", "circle", "box", "cross", "arrow", "cf-one", "cf-many", "cf-one-required"}
	var tree strings.Builder
	for i, arrowhead := range arrowheads {
		fmt.Fprintf(&tree, "b%d -> hub: {target-arrowhead.shape: %s}\n", i, arrowhead)
	}
	diagram := compileDefaultMode(t, tree.String())
	if crossings := fanRouteCrossings(diagram.Connections); crossings != 0 {
		t.Errorf("the tree has %d crossings, want none", crossings)
	}
	if bends := routeBends(diagram); bends > 2*9 {
		t.Errorf("the tree has %d bends, want at most %d", bends, 2*9)
	}
}

// Two containers holding the stacked hub and joined by a connection have
// their trees drawn in layers, which makes them smaller. The top level has no
// direction, so each container kept the corner it had in the larger star
// drawing and an empty band, over 500 high, separated them. They now stand as
// close as in the star drawing.
func TestStackedTreeContainersStayClose(t *testing.T) {
	diagram := compileDefaultMode(t, "west: {\n"+stackedHub()+"}\neast: {\n"+stackedHub()+"}\nwest -> east\n")
	box := func(id string) (x, y, w, h int) {
		for _, s := range diagram.Shapes {
			if s.ID == id {
				return s.Pos.X, s.Pos.Y, s.Width, s.Height
			}
		}
		t.Fatalf("no shape %q", id)
		return
	}
	wx, wy, ww, wh := box("west")
	ex, ey, ew, eh := box("east")
	gap := max(ey-(wy+wh), wy-(ey+eh), ex-(wx+ww), wx-(ex+ew))
	if gap > 200 {
		t.Errorf("the containers stand %d apart, want at most 200", gap)
	}
	if crossings := fanRouteCrossings(diagram.Connections); crossings != 0 {
		t.Errorf("the drawing has %d crossings, want none", crossings)
	}
}
