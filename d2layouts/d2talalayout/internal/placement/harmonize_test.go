package placement

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestStraightenChainVerticallyRespectsOutsideLabelsAnd3D(t *testing.T) {
	sg := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 100, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	a.Label = &layoutgraph.Label{
		Text:     "bottom caption",
		Width:    110,
		Height:   40,
		Position: label.OutsideBottomCenter,
	}
	a.UpdateSpacing()

	b := layoutgraph.NewNode(2, 100, 60)
	b.TopLeft = geo.NewPoint(200, 0)
	b.Is3D = true
	b.Label = &layoutgraph.Label{
		Text:     "top caption",
		Width:    100,
		Height:   35,
		Position: label.OutsideTopCenter,
	}
	b.UpdateSpacing()

	c := layoutgraph.NewNode(3, 100, 60)
	c.TopLeft = geo.NewPoint(200, 200)

	sg.AddNodeUnchecked(a)
	sg.AddNodeUnchecked(b)
	sg.AddNodeUnchecked(c)
	e1 := sg.Connect(a, b)
	e1.ID = 10
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := sg.Connect(b, c)
	e2.ID = 11
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead

	guard, err := limits.NewWorkGuard(context.Background(), "TestStraighten", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	if err := straightenChainVertically(sg, guard); err != nil {
		t.Fatalf("straightenChainVertically failed: %v", err)
	}
	if !(a.TopLeft.Y < b.TopLeft.Y && b.TopLeft.Y < c.TopLeft.Y) {
		t.Fatalf("expected vertical chain a < b < c, got a=%v b=%v c=%v", a.TopLeft, b.TopLeft, c.TopLeft)
	}
	if a.DoesOverlap(b) || b.DoesOverlap(c) || a.DoesOverlap(c) {
		t.Fatalf("straightened chain nodes overlap: a=%v b=%v c=%v", a.TopLeft, b.TopLeft, c.TopLeft)
	}
	// Margin between a (bottom label) and b (top label + 3D) must exceed plain ConnectedNodeGap.
	gapAB := b.TopLeft.Y - (a.TopLeft.Y + a.Height)
	wantMin := float64(b.DeltaTo(a, b.TopLeft))
	if gapAB < wantMin {
		t.Fatalf("gap a->b = %g < required DeltaTo %g", gapAB, wantMin)
	}
}

func TestContainerEdgeDirectionsHandlesAbductedSourceOnlyEmptyTargetArrowhead(t *testing.T) {
	g := layoutgraph.NewGraph()
	c1 := layoutgraph.NewNode(1, 120, 100)
	c1.TopLeft = geo.NewPoint(0, 0)
	c2 := layoutgraph.NewNode(2, 120, 100)
	c2.TopLeft = geo.NewPoint(200, 0)
	child1 := layoutgraph.NewNode(3, 60, 40)
	child1.Container = c1
	child2 := layoutgraph.NewNode(4, 60, 40)
	child2.Container = c2

	g.AddNodeUnchecked(c1)
	g.AddNodeUnchecked(c2)
	g.AddNodeToContainer(nil, c1)
	g.AddNodeToContainer(nil, c2)
	g.AddNodeToContainer(c1, child1)
	g.AddNodeToContainer(c2, child2)

	// Source-only arrow with empty TargetArrowhead ("", not NoArrowhead) points from c2 -> c1 (left).
	edge := layoutgraph.NewEdge(child1, child2)
	edge.ID = 20
	edge.SourceArrowhead = layoutgraph.TriangleArrowhead
	edge.TargetArrowhead = ""
	abductions := []*layoutgraph.EdgeAbduction{
		{Edge: edge, CurrentFrom: c1, CurrentTo: c2},
	}

	counts, counted := containerEdgeDirections(g, nil, abductions)
	if counts.left != 1 || counts.right != 0 {
		t.Fatalf("expected source-only abducted edge to vote left=1, right=0; got %+v", counts)
	}
	if _, ok := counted[edge]; ok {
		t.Fatalf("abducted edge must not pollute counted map passed to distinctEdgeDirections")
	}
}

func TestIsSymmetricFlowSwapBlocksPathsButAllowsHubLeaves(t *testing.T) {
	// 1. 3-node directed path A -> B -> C: swapping A and C is a symmetric reflection.
	gPath := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 80, 50)
	b := layoutgraph.NewNode(2, 80, 50)
	c := layoutgraph.NewNode(3, 80, 50)
	gPath.AddNodeUnchecked(a)
	gPath.AddNodeUnchecked(b)
	gPath.AddNodeUnchecked(c)
	e1 := gPath.Connect(a, b)
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := gPath.Connect(b, c)
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead
	if !isSymmetricFlowSwap(gPath, a, c) {
		t.Fatalf("expected 3-node path endpoints A->B->C to be treated as symmetric flow swap")
	}

	// 2. Hub with >= 3 edges: adding D connected to B means swapping A and C
	// changes topology relative to D and must NOT be blocked.
	d := layoutgraph.NewNode(4, 80, 50)
	gPath.AddNodeUnchecked(d)
	e3 := gPath.Connect(b, d)
	e3.TargetArrowhead = layoutgraph.TriangleArrowhead
	if isSymmetricFlowSwap(gPath, a, c) {
		t.Fatalf("expected hub leaf swap to be allowed when midpoint degree > 2")
	}

	// 3. Isolated 2-node pair: swapping is blocked.
	gPair := layoutgraph.NewGraph()
	p1 := layoutgraph.NewNode(10, 80, 50)
	p2 := layoutgraph.NewNode(11, 80, 50)
	gPair.AddNodeUnchecked(p1)
	gPair.AddNodeUnchecked(p2)
	pe := gPair.Connect(p1, p2)
	pe.TargetArrowhead = layoutgraph.TriangleArrowhead
	if !isSymmetricFlowSwap(gPair, p1, p2) {
		t.Fatalf("expected isolated 2-node pair swap to be blocked")
	}
	if isSymmetricFlowSwap(gPair, p1, p1) {
		t.Fatalf("self-swap check must return false")
	}
}

func TestHarmonizePeerSubgraphsRollsBackOnCancellation(t *testing.T) {
	master := layoutgraph.NewGraph()
	makeChain := func(idStart layoutgraph.EntityID, horiz bool) *layoutgraph.Graph {
		sg := layoutgraph.NewGraph()
		sg.CopyEntitiesFrom(master)
		n1 := layoutgraph.NewNode(idStart, 80, 50)
		n2 := layoutgraph.NewNode(idStart+1, 80, 50)
		if horiz {
			n1.TopLeft = geo.NewPoint(0, 0)
			n2.TopLeft = geo.NewPoint(140, 0)
		} else {
			n1.TopLeft = geo.NewPoint(0, 0)
			n2.TopLeft = geo.NewPoint(0, 120)
		}
		sg.AddNodeUnchecked(n1)
		sg.AddNodeUnchecked(n2)
		e := sg.Connect(n1, n2)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		return sg
	}
	sgH := makeChain(1, true)
	sgV1 := makeChain(10, false)
	sgV2 := makeChain(20, false)

	origN1 := *sgH.Nodes[0].TopLeft
	origN2 := *sgH.Nodes[1].TopLeft

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	err := harmonizePeerSubgraphs(canceledCtx, master, nil, []*layoutgraph.Graph{sgH, sgV1, sgV2}, nil)
	if err == nil {
		t.Fatalf("expected error on canceled context")
	}
	if *sgH.Nodes[0].TopLeft != origN1 || *sgH.Nodes[1].TopLeft != origN2 {
		t.Fatalf("canceled harmonizePeerSubgraphs mutated node positions")
	}
}
