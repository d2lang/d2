package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestHerdRowsProbeRemembersIntermediateHole(t *testing.T) {
	g := layoutgraph.NewGraph()
	parent := layoutgraph.NewNode(1, 400, 100)
	parent.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, parent)
	var last *layoutgraph.Node
	for i, x := range []float64{20, 80, 140} {
		last = layoutgraph.NewNode(layoutgraph.EntityID(i+2), 40, 40)
		last.TopLeft = geo.NewPoint(x, 20)
		last.HerdAssignment = layoutgraph.NewHerdAssignment()
		last.HerdAssignment.Orientation = geo.Top
		g.AddNewNodeToContainer(parent, last)
	}
	probe := &HerdRowsProbe{Staggered: true}
	ctx := WithHerdRowsProbe(t.Context(), probe)
	for _, step := range []struct {
		x    float64
		want bool
	}{{140, false}, {220, true}, {140, true}} {
		last.TopLeft.X = step.x
		if err := CloseHerdRowHoles(ctx, g); err != nil {
			t.Fatal(err)
		}
		if probe.CanClose != step.want || last.TopLeft.X != step.x {
			t.Fatalf("scan at %g reported %t and left x=%g", step.x, probe.CanClose, last.TopLeft.X)
		}
	}
}
