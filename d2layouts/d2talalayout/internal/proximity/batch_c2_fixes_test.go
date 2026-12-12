package proximity_test

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/proximity"
	"github.com/d2lang/d2/lib/geo"
)

func TestAssignHerdsRecordsRootInCousinPairingSets(t *testing.T) {
	ctx := context.Background()

	g := layoutgraph.NewGraph()
	g.CellSize = 40

	// Wide uncle container (Width >= 2*Height) so CanUseBothSides(uncle, Top) is true.
	uncle := layoutgraph.NewNode(1, 300, 100)
	uncle.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, uncle)

	cousin := layoutgraph.NewNode(2, 60, 40)
	cousin.TopLeft = geo.NewPoint(20, 20)
	cousin.HerdAssignment = layoutgraph.NewHerdAssignment()
	cousin.HerdAssignment.Orientation = geo.Top
	g.AddNewNodeToContainer(uncle, cousin)

	var abductions []*layoutgraph.EdgeAbduction
	nextID := layoutgraph.EntityID(10)
	makeRoot := func() *layoutgraph.Node {
		r := layoutgraph.NewNode(nextID, 200, 120)
		nextID++
		g.AddNewNodeToContainer(nil, r)
		for i := 0; i < 2; i++ {
			s := layoutgraph.NewNode(nextID, 40, 40)
			nextID++
			g.AddNewNodeToContainer(r, s)
			e := g.Connect(r, uncle)
			abductions = append(abductions, &layoutgraph.EdgeAbduction{
				Edge:           e,
				OriginallyFrom: s,
				OriginallyTo:   cousin,
				CurrentFrom:    r,
				CurrentTo:      uncle,
			})
		}
		return r
	}

	root1 := makeRoot()
	root2 := makeRoot()
	root3 := makeRoot()

	// Each root pairs with cousin inside uncle:
	// root1 -> opposite (Bottom), oppositeCount=1, sameCount=0
	// root2 -> same (Top, since 0 < 1), oppositeCount=1, sameCount=1
	// root3 -> opposite (Bottom, since !(1 < 1)), oppositeCount=2, sameCount=1
	for _, r := range []*layoutgraph.Node{root1, root2, root3} {
		if err := proximity.AssignHerds(ctx, g, r, abductions); err != nil {
			t.Fatal(err)
		}
	}

	if got := cousin.HerdAssignment.OppositeSidePairCount(); got != 2 {
		t.Fatalf("cousin OppositeSidePairCount = %d, want 2 (distinct roots)", got)
	}
	if got := cousin.HerdAssignment.SameSidePairCount(); got != 1 {
		t.Fatalf("cousin SameSidePairCount = %d, want 1", got)
	}
}
