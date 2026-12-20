package placement

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestSpatialQueryAlongEitherAxis(t *testing.T) {
	guard, err := limits.NewOptimizationWorkGuard(t.Context(), "test spatial index", limits.MaxOptimizationWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	var index optimizerSpatialIndex
	for _, vertical := range []bool{true, false} {
		g := layoutgraph.NewGraph()
		for i := range 128 {
			x, y := float64(127-i)*10, float64(i%2)
			if vertical {
				x, y = y, x
			}
			node := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 7, 7)
			node.TopLeft = geo.NewPoint(x, y)
			g.AddNodeUnchecked(node)
		}
		if err := index.rebuild(g, guard); err != nil {
			t.Fatal(err)
		}
		if vertical != index.vertical {
			t.Fatalf("vertical = %v, want %v", index.vertical, vertical)
		}
		left, top, right, bottom := 397.0, 0.0, 420.0, 7.0
		if vertical {
			left, top, right, bottom = top, left, bottom, right
		}
		got, err := index.query(left, top, right, bottom, guard)
		if err != nil {
			t.Fatal(err)
		}
		// Includes the two boxes touching the boundaries, in graph order.
		if want := []int{85, 86, 87, 88}; !slices.Equal(got, want) {
			t.Fatalf("vertical %v: got graph indices %v, want %v", vertical, got, want)
		}
	}
}
