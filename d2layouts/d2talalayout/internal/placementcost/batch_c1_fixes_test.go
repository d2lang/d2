package placementcost

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestMultipleLabeledEdgesAgreeOnFlowDirectionFromBothEndpoints(t *testing.T) {
	ctx := context.Background()
	makeGraph := func(aX, bX float64) (*layoutgraph.Node, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		g.CellSize = 40
		a := layoutgraph.NewNode(1, 100, 60)
		a.TopLeft = geo.NewPoint(aX, 0)
		b := layoutgraph.NewNode(2, 100, 60)
		b.TopLeft = geo.NewPoint(bX, 0)
		g.AddNewNodeToContainer(nil, a)
		g.AddNewNodeToContainer(nil, b)
		for i := 0; i < 3; i++ {
			e := g.Connect(a, b)
			e.ID = layoutgraph.EntityID(10 + i)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			e.Label = &layoutgraph.Label{Width: 40, Height: 20}
		}
		return a, b
	}

	opts := EdgeLengthOptions{
		IncludeNodeSizes:  true,
		EnforceMinimumGap: false,
		PenalizeDirection: true,
	}

	aRight, bRight := makeGraph(0, 300) // A -> B flows rightward
	costARight, err := NodeEdgeLength(ctx, aRight, opts)
	if err != nil {
		t.Fatal(err)
	}
	costBRight, err := NodeEdgeLength(ctx, bRight, opts)
	if err != nil {
		t.Fatal(err)
	}

	aLeft, bLeft := makeGraph(300, 0) // A -> B flows leftward
	costALeft, err := NodeEdgeLength(ctx, aLeft, opts)
	if err != nil {
		t.Fatal(err)
	}
	costBLeft, err := NodeEdgeLength(ctx, bLeft, opts)
	if err != nil {
		t.Fatal(err)
	}

	if !(costARight < costALeft) {
		t.Fatalf("source endpoint A failed to prefer rightward flow: cost(A->B)=%.2f, cost(B<-A)=%.2f", costARight, costALeft)
	}
	if !(costBRight < costBLeft) {
		t.Fatalf("target endpoint B failed to prefer rightward flow: cost(A->B)=%.2f, cost(B<-A)=%.2f", costBRight, costBLeft)
	}
}
