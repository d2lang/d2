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
