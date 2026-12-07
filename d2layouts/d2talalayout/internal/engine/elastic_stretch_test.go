package engine

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestStretchElasticCandidateSiblingPushAndWrap(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 240, 220)
	container.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, container)

	topSib := layoutgraph.NewNode(2, 120, 44)
	topSib.TopLeft = geo.NewPoint(60, 60)
	fs := 16
	topSib.FontSize = &fs
	g.AddNewNodeToContainer(container, topSib)

	botSib := layoutgraph.NewNode(3, 120, 44)
	botSib.TopLeft = geo.NewPoint(60, 124) // exact 20px NodeGap below topSib
	g.AddNewNodeToContainer(container, botSib)

	peer := layoutgraph.NewNode(4, 120, 80)
	peer.TopLeft = geo.NewPoint(360, 60)
	g.AddNewNodeToContainer(nil, peer)
	g.Connect(topSib, peer)
	g.Connect(botSib, peer)

	container.WrapChildren()

	measured, err := layoutgraph.Clone(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}

	out, err := StretchElasticCandidate(t.Context(), g, measured, map[layoutgraph.EntityID]ElasticNodeExpansion{
		topSib.ID: {ExtendBottom: 24},
	}, false)
	if err != nil {
		t.Fatalf("StretchElasticCandidate failed: %v", err)
	}
	if out == g {
		t.Fatalf("expected StretchElasticCandidate to produce a stretched candidate via 1D sibling-push")
	}

	var outTop, outBot, outCont *layoutgraph.Node
	for _, n := range out.Nodes {
		switch n.ID {
		case topSib.ID:
			outTop = n
		case botSib.ID:
			outBot = n
		case container.ID:
			outCont = n
		}
	}
	if outTop == nil || outBot == nil || outCont == nil {
		t.Fatalf("missing output nodes")
	}
	if outTop.Height < 64 {
		t.Fatalf("expected topSib to grow via sibling push, got height %.1f (was 44)", outTop.Height)
	}
	if outTop.FontSize == nil || *outTop.FontSize != 16 {
		t.Fatalf("expected font size to remain 16, got %v", outTop.FontSize)
	}
	if gap := outBot.TopLeft.Y - (outTop.TopLeft.Y + outTop.Height); gap < layoutgraph.NodeGap-0.5 {
		t.Fatalf("sibling gap collapsed to %.1fpx (< %dpx)", gap, layoutgraph.NodeGap)
	}
	if outBot.TopLeft.Y+outBot.Height > outCont.TopLeft.Y+outCont.Height {
		t.Fatalf("botSib escaped enclosing container bottom")
	}
}

func TestStretchElasticCandidatePreservesPinnedAndCumulativeContainerBudget(t *testing.T) {
	t.Parallel()

	// Container c1 has 2 stacked stretchable children and only 20px of outward
	// clearance to c2 directly below (gap = 40px -> 20px usable budget above NodeGap).
	// Pinned container cPinned sits nearby and must NEVER be re-wrapped or moved.
	g := layoutgraph.NewGraph()
	c1 := layoutgraph.NewNode(1, 240, 260)
	c1.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, c1)

	s1 := layoutgraph.NewNode(2, 120, 44)
	s1.TopLeft = geo.NewPoint(60, 60)
	s2 := layoutgraph.NewNode(3, 120, 44)
	s2.TopLeft = geo.NewPoint(60, 124)
	s3 := layoutgraph.NewNode(4, 120, 44)
	s3.TopLeft = geo.NewPoint(60, 188)
	g.AddNewNodeToContainer(c1, s1)
	g.AddNewNodeToContainer(c1, s2)
	g.AddNewNodeToContainer(c1, s3)
	c1.WrapChildren()

	// Place c2 40px below c1 so c1 has exactly 20px outward bottom budget.
	c2 := layoutgraph.NewNode(5, 240, 100)
	c2.TopLeft = geo.NewPoint(0, c1.TopLeft.Y+c1.Height+40)
	g.AddNewNodeToContainer(nil, c2)

	// Place a pinned container to the right with custom oversize bounds; it must
	// not move or shrink when c1 is stretched.
	cPinned := layoutgraph.NewNode(6, 300, 200)
	cPinned.TopLeft = geo.NewPoint(500, 0)
	cPinned.FixedTopLeft = geo.NewPoint(500, 0)
	g.AddNewNodeToContainer(nil, cPinned)
	pChild := layoutgraph.NewNode(7, 80, 44)
	pChild.TopLeft = geo.NewPoint(560, 60)
	g.AddNewNodeToContainer(cPinned, pChild)

	g.Connect(s1, c2)
	g.Connect(s2, c2)

	measured, err := layoutgraph.Clone(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}

	out, err := StretchElasticCandidate(t.Context(), g, measured, map[layoutgraph.EntityID]ElasticNodeExpansion{
		s1.ID: {ExtendBottom: 24},
		s2.ID: {ExtendBottom: 24},
	}, false)
	if err != nil {
		t.Fatalf("StretchElasticCandidate failed: %v", err)
	}

	var outC1, outC2, outPinned *layoutgraph.Node
	for _, n := range out.Nodes {
		switch n.ID {
		case c1.ID:
			outC1 = n
		case c2.ID:
			outC2 = n
		case cPinned.ID:
			outPinned = n
		}
	}
	if outC1.TopLeft.Y+outC1.Height > outC2.TopLeft.Y-layoutgraph.NodeGap+1 {
		t.Fatalf("cumulative sibling push slammed c1 bottom (%.1f) into c2 top (%.1f)",
			outC1.TopLeft.Y+outC1.Height, outC2.TopLeft.Y)
	}
	if outPinned.Width != cPinned.Width || outPinned.Height != cPinned.Height {
		t.Fatalf("untouched pinned container was re-wrapped: %.0fx%.0f -> %.0fx%.0f",
			cPinned.Width, cPinned.Height, outPinned.Width, outPinned.Height)
	}
}

func TestCloneForElasticPreservesLoopsAndFixedLabels(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 100, 44)
	n.TopLeft = geo.NewPoint(100, 100)
	n.Label = &layoutgraph.Label{Text: "fixed", Width: 40, Height: 16, Position: label.OutsideBottomCenter}
	n.Label.FixPosition()
	n.Icon = &layoutgraph.Icon{Position: label.InsideTopRight}
	n.Icon.FixPosition()
	n.LoopOffsets = map[geo.Orientation]float64{geo.Top: 28}
	n.SeparateLoopCorners = true
	g.AddNewNodeToContainer(nil, n)

	loopEdge := g.Connect(n, n)
	loopEdge.Label = &layoutgraph.Label{Text: "retry", Width: 30, Height: 16, Position: label.InsideMiddleCenter}
	loopEdge.Label.FixPosition()

	cloned, err := cloneForElastic(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	cn := cloned.Nodes[0]
	if !cn.Label.PositionFixed() {
		t.Fatalf("cloneForElastic lost fixed node label position")
	}
	if !cn.Icon.PositionFixed() {
		t.Fatalf("cloneForElastic lost fixed node icon position")
	}
	if !cn.SeparateLoopCorners || cn.LoopOffsets[geo.Top] != 28 {
		t.Fatalf("cloneForElastic lost loop metadata: corners=%v offsets=%v", cn.SeparateLoopCorners, cn.LoopOffsets)
	}
	if !cloned.Edges[0].Label.PositionFixed() {
		t.Fatalf("cloneForElastic lost fixed edge label position")
	}

	// Oval sibling-push trimming: horizontal oval cannot grow vertically past its
	// width, so siblings below must not receive an orphaned downward shift.
	gOval := layoutgraph.NewGraph()
	c := layoutgraph.NewNode(10, 240, 220)
	c.TopLeft = geo.NewPoint(0, 0)
	gOval.AddNewNodeToContainer(nil, c)
	oval := layoutgraph.NewNode(11, 80, 60)
	oval.SetShape(shape.OVAL_TYPE)
	oval.TopLeft = geo.NewPoint(80, 60)
	sib := layoutgraph.NewNode(12, 80, 44)
	sib.TopLeft = geo.NewPoint(80, 140)
	gOval.AddNewNodeToContainer(c, oval)
	gOval.AddNewNodeToContainer(c, sib)
	c.WrapChildren()

	mOval, err := layoutgraph.Clone(t.Context(), gOval)
	if err != nil {
		t.Fatal(err)
	}
	outOval, err := StretchElasticCandidate(t.Context(), gOval, mOval, map[layoutgraph.EntityID]ElasticNodeExpansion{
		oval.ID: {ExtendRight: 4, ExtendBottom: 40},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	var oOval, oSib *layoutgraph.Node
	for _, nd := range outOval.Nodes {
		if nd.ID == oval.ID {
			oOval = nd
		} else if nd.ID == sib.ID {
			oSib = nd
		}
	}
	if oOval.Height > oOval.Width+0.5 {
		t.Fatalf("horizontal oval became vertical: %.0fx%.0f", oOval.Width, oOval.Height)
	}
	if gap := oSib.TopLeft.Y - (oOval.TopLeft.Y + oOval.Height); gap > float64(layoutgraph.NodeGap)+2.0 {
		t.Fatalf("oval sibling-push left orphaned extra gap %.1fpx (want <= %dpx)", gap, layoutgraph.NodeGap)
	}

	// 3D nodes must not accumulate doubled margins across MultiPortRerouteCandidate.
	g3D := layoutgraph.NewGraph()
	n3D := layoutgraph.NewNode(30, 120, 60)
	n3D.TopLeft = geo.NewPoint(0, 0)
	n3D.Is3D = true
	p3D := layoutgraph.NewNode(31, 100, 60)
	p3D.TopLeft = geo.NewPoint(240, 0)
	g3D.AddNewNodeToContainer(nil, n3D)
	g3D.AddNewNodeToContainer(nil, p3D)
	g3D.Connect(n3D, p3D)
	g3D.ComputeNodeSpacing()
	wantTop, wantRight, _, _ := n3D.OuterVisualMargins()

	out3D, err := MultiPortRerouteCandidate(t.Context(), g3D, false)
	if err != nil {
		t.Fatal(err)
	}
	gotTop, gotRight, _, _ := out3D.Nodes[0].OuterVisualMargins()
	if gotTop != wantTop || gotRight != wantRight {
		t.Fatalf("3D node outer margins drifted across reroute: got (%.0f,%.0f), want (%.0f,%.0f)",
			gotTop, gotRight, wantTop, wantRight)
	}
}
