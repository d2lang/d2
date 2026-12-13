package hierarchy

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestOptimizeDirectedCrossingsReordersContainerChildrenAndUsesDescendantEdges(t *testing.T) {
	ctx := context.Background()

	t.Run("widestLevel 1 still reorders children inside containers", func(t *testing.T) {
		c0 := newPlacementNode(0, layoutgraph.NewNode(1, 200, 100))
		c0.isContainer = true
		a1 := newPlacementNode(0, layoutgraph.NewNode(2, 60, 40))
		a2 := newPlacementNode(0, layoutgraph.NewNode(3, 60, 40))
		a1.container = c0
		a2.container = c0
		c0.children = []*placementNode{a1, a2}

		c1 := newPlacementNode(1, layoutgraph.NewNode(4, 200, 100))
		c1.isContainer = true
		b1 := newPlacementNode(1, layoutgraph.NewNode(5, 60, 40))
		b2 := newPlacementNode(1, layoutgraph.NewNode(6, 60, 40))
		b1.container = c1
		b2.container = c1
		c1.children = []*placementNode{b1, b2}

		// Crossed: a1 -> b2, a2 -> b1.
		b2.connect(a1)
		b1.connect(a2)

		byLevel := map[int][]*placementNode{
			0: {c0},
			1: {c1},
		}
		initializeRanks(byLevel)

		var scratch crossingScratch
		before, _ := totalHierarchyCrossings(byLevel, &scratch)
		if before != 1 {
			t.Fatalf("expected 1 initial crossing, got %d", before)
		}
		if err := optimizeDirectedCrossings(ctx, byLevel, false); err != nil {
			t.Fatal(err)
		}
		after, _ := totalHierarchyCrossings(byLevel, &scratch)
		if after != 0 {
			t.Fatalf("expected optimizeDirectedCrossings to untangle container children to 0 crossings, got %d", after)
		}
	})

	t.Run("sortLevelByFixedNeighbors aggregates descendant edges on containers", func(t *testing.T) {
		topLeft := newPlacementNode(0, layoutgraph.NewNode(1, 60, 40))
		topRight := newPlacementNode(0, layoutgraph.NewNode(2, 60, 40))

		c0 := newPlacementNode(1, layoutgraph.NewNode(3, 120, 80))
		c0.isContainer = true
		c0Child := newPlacementNode(1, layoutgraph.NewNode(4, 60, 40))
		c0Child.container = c0
		c0.children = []*placementNode{c0Child}

		c1 := newPlacementNode(1, layoutgraph.NewNode(5, 120, 80))
		c1.isContainer = true
		c1Child := newPlacementNode(1, layoutgraph.NewNode(6, 60, 40))
		c1Child.container = c1
		c1.children = []*placementNode{c1Child}

		// Only descendant nodes hold cross-level edges (after RestoreEdgeAbductions).
		c0Child.connect(topRight)
		c1Child.connect(topLeft)

		byLevel := map[int][]*placementNode{
			0: {topLeft, topRight},
			1: {c0, c1},
		}
		initializeRanks(byLevel)

		sortLevelByFixedNeighbors(byLevel[1], true, false)
		if byLevel[1][0] != c1 || byLevel[1][1] != c0 {
			t.Fatalf("expected containers sorted by descendant barycenters [c1, c0], got [%d, %d]",
				byLevel[1][0].graphNode.ID, byLevel[1][1].graphNode.ID)
		}
	})
}

func TestPlaceNodesByLevelCentersContainerWithChildrenAndSkipsUnplacedDescendants(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 40

	tall := layoutgraph.NewNode(1, 80, 300)
	tall.SetShape(shape.SQUARE_TYPE)
	g.AddNewNodeToContainer(nil, tall)

	container := layoutgraph.NewNode(2, 160, 140)
	container.SetShape(shape.SQUARE_TYPE)
	g.AddNewNodeToContainer(nil, container)

	placedChild := layoutgraph.NewNode(3, 60, 40)
	placedChild.SetShape(shape.SQUARE_TYPE)
	g.AddNewNodeToContainer(container, placedChild)

	// An opaque container whose child is not part of this hierarchy (TopLeft == nil).
	opaque := layoutgraph.NewNode(4, 120, 100)
	opaque.SetShape(shape.SQUARE_TYPE)
	g.AddNewNodeToContainer(nil, opaque)
	unplacedChild := layoutgraph.NewNode(5, 60, 40)
	unplacedChild.SetShape(shape.SQUARE_TYPE)
	g.AddNewNodeToContainer(opaque, unplacedChild)

	pnTall := newPlacementNode(0, tall)
	pnCont := newPlacementNode(0, container)
	pnCont.isContainer = true
	pnChild := newPlacementNode(0, placedChild)
	pnChild.container = pnCont
	pnCont.children = []*placementNode{pnChild}
	pnOpaque := newPlacementNode(0, opaque)

	byLevel := map[int][]*placementNode{
		0: {pnTall, pnCont, pnOpaque},
	}

	Placement{}.placeNodesByLevel(g, byLevel, false)

	if container.TopLeft.Y <= 0 {
		t.Fatalf("expected shorter container to be centered down relative to tall sibling, got Y=%.1f", container.TopLeft.Y)
	}
	if placedChild.TopLeft.Y <= container.TopLeft.Y {
		t.Fatalf("expected hierarchy child (Y=%.1f) to move with centered container (Y=%.1f)",
			placedChild.TopLeft.Y, container.TopLeft.Y)
	}
	if opaque.TopLeft.Y <= 0 {
		t.Fatalf("expected opaque container to be centered down, got Y=%.1f", opaque.TopLeft.Y)
	}
	if unplacedChild.TopLeft != nil {
		t.Fatalf("expected non-hierarchy unplaced child to remain untouched, got %v", *unplacedChild.TopLeft)
	}
}

func TestOrderCompoundSlotsRespectsAsymmetricLoopOffsets(t *testing.T) {
	guard, err := limits.NewWorkGuard(context.Background(), "TestOrderCompoundSlots", 10000)
	if err != nil {
		t.Fatal(err)
	}

	makeBlocks := func(bX float64) ([]*compoundBlock, []compoundInterface) {
		h := layoutgraph.NewHierarchy()
		h.LevelCount = 2

		// Single wide top block on level 0 so only swapping (a, b) on level 1 can resolve the crossing.
		top := layoutgraph.NewNode(1, bX+100, 60)
		top.TopLeft = geo.NewPoint(0, 0)
		top.Hierarchy = h
		h.Levels()[top] = 0

		a := layoutgraph.NewNode(2, 100, 60)
		a.TopLeft = geo.NewPoint(0, 200)
		a.Hierarchy = h
		h.Levels()[a] = 1

		b := layoutgraph.NewNode(3, 100, 60)
		b.TopLeft = geo.NewPoint(bX, 200)
		b.Hierarchy = h
		b.LoopOffsets = map[geo.Orientation]float64{geo.Right: 80}
		h.Levels()[b] = 1

		blkTop := &compoundBlock{original: top, proxy: top}
		blkA := &compoundBlock{original: a, proxy: a}
		blkB := &compoundBlock{original: b, proxy: b}

		// Crossed ports: left side of top -> b, right side of top -> a.
		ifaces := []compoundInterface{
			{from: blkTop, to: blkB, fromOffset: geo.Point{X: 50, Y: 60}, toOffset: geo.Point{X: 50, Y: 0}},
			{from: blkTop, to: blkA, fromOffset: geo.Point{X: bX + 50, Y: 60}, toOffset: geo.Point{X: 50, Y: 0}},
		}
		return []*compoundBlock{blkTop, blkA, blkB}, ifaces
	}

	// Tight gap (60px): swapping puts b (with 80px Right loop) on the left of a with only 60px gap (< 140px).
	tightBlocks, tightIfaces := makeBlocks(160)
	if err := orderCompoundSlots(tightBlocks, tightIfaces, false, guard, nil); err != nil {
		t.Fatal(err)
	}
	if tightBlocks[1].proxy.TopLeft.X != 0 || tightBlocks[2].proxy.TopLeft.X != 160 {
		t.Fatalf("swap violated b's right LoopOffset: a.X=%.1f, b.X=%.1f",
			tightBlocks[1].proxy.TopLeft.X, tightBlocks[2].proxy.TopLeft.X)
	}

	// Wide gap (140px = siblingSpacing 60 + 80 loop): swapping preserves full clearance and should proceed.
	wideBlocks, wideIfaces := makeBlocks(240)
	if err := orderCompoundSlots(wideBlocks, wideIfaces, false, guard, nil); err != nil {
		t.Fatal(err)
	}
	if wideBlocks[2].proxy.TopLeft.X != 0 || wideBlocks[1].proxy.TopLeft.X != 240 {
		t.Fatalf("expected valid loop-safe swap to proceed: a.X=%.1f, b.X=%.1f",
			wideBlocks[1].proxy.TopLeft.X, wideBlocks[2].proxy.TopLeft.X)
	}
}

func TestAlignStretchedLeavesPass2PreservesNeighborLoopOffsets(t *testing.T) {
	guard, err := limits.NewWorkGuard(context.Background(), "TestAlignStretchedLeaves", 10000)
	if err != nil {
		t.Fatal(err)
	}

	g := layoutgraph.NewGraph()
	g.CellSize = 40
	g.Directions[nil] = geo.Bottom

	h := layoutgraph.NewHierarchy()
	h.LevelCount = 2

	// Level 0: sibling on the left with a Right self-loop (80px), hub to its right.
	sibOrig := layoutgraph.NewNode(1, 80, 60)
	hubOrig := layoutgraph.NewNode(2, 100, 60)
	c1Orig := layoutgraph.NewNode(3, 60, 40)
	c2Orig := layoutgraph.NewNode(4, 60, 40)
	c3Orig := layoutgraph.NewNode(5, 60, 40)
	for _, n := range []*layoutgraph.Node{sibOrig, hubOrig, c1Orig, c2Orig, c3Orig} {
		g.AddNewNodeToContainer(nil, n)
	}
	for _, c := range []*layoutgraph.Node{c1Orig, c2Orig, c3Orig} {
		e := g.Connect(hubOrig, c)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	comp := layoutgraph.NewGraph()
	sib := layoutgraph.NewNode(1, 80, 60)
	sib.TopLeft = geo.NewPoint(0, 0)
	sib.LoopOffsets = map[geo.Orientation]float64{geo.Right: 80}
	sib.Hierarchy = h
	h.Levels()[sib] = 0

	// Place hub right outside sib's loop clearance: 80 + 60 + 80 = 220 (give 20px slack -> 240).
	hub := layoutgraph.NewNode(2, 100, 60)
	hub.TopLeft = geo.NewPoint(240, 0)
	hub.Hierarchy = h
	h.Levels()[hub] = 0

	// Children span far left (x=20..360) so Pass 2 tries to stretch hub leftward toward x=20.
	c1 := layoutgraph.NewNode(3, 60, 40)
	c1.TopLeft = geo.NewPoint(20, 200)
	c1.Hierarchy = h
	h.Levels()[c1] = 1

	c2 := layoutgraph.NewNode(4, 60, 40)
	c2.TopLeft = geo.NewPoint(200, 200)
	c2.Hierarchy = h
	h.Levels()[c2] = 1

	c3 := layoutgraph.NewNode(5, 60, 40)
	c3.TopLeft = geo.NewPoint(340, 200)
	c3.Hierarchy = h
	h.Levels()[c3] = 1

	for _, n := range []*layoutgraph.Node{sib, hub, c1, c2, c3} {
		comp.AddNewNodeToContainer(nil, n)
	}

	blkSib := &compoundBlock{original: sibOrig, proxy: sib}
	blkHub := &compoundBlock{original: hubOrig, proxy: hub}
	blkC1 := &compoundBlock{original: c1Orig, proxy: c1}
	blkC2 := &compoundBlock{original: c2Orig, proxy: c2}
	blkC3 := &compoundBlock{original: c3Orig, proxy: c3}

	byProxy := map[*layoutgraph.Node]*compoundBlock{
		sib: blkSib,
		hub: blkHub,
		c1:  blkC1,
		c2:  blkC2,
		c3:  blkC3,
	}
	sized := map[*compoundBlock]*directedLeafSize{
		blkHub: {maxFaceLoad: 3, width: hub.Width, height: hub.Height},
	}

	placer := &directedScopePlacer{guard: guard}
	if err := placer.alignStretchedLeaves(comp, byProxy, geo.Bottom, sized); err != nil {
		t.Fatal(err)
	}

	minAllowedX := sib.TopLeft.X + sib.Width + siblingSpacing + 80
	if hub.TopLeft.X < minAllowedX-1e-6 {
		t.Fatalf("Pass 2 stretched hub into sibling's Right LoopOffset: hub.X=%.1f < minAllowed=%.1f",
			hub.TopLeft.X, minAllowedX)
	}
}

func TestPlaceParallelBandsPreservesInsideTitleLabelWidth(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 40
	g.Directions[nil] = geo.Bottom

	h := layoutgraph.NewHierarchy()
	h.LevelCount = 2

	// Frame 0 has a wide inside title (360px) and 2 leaves initially spread wide so
	// measured leading/trailing padding is small (20px each).
	f0 := layoutgraph.NewNode(1, 440, 140)
	f0.TopLeft = geo.NewPoint(0, 0)
	f0.Label = &layoutgraph.Label{Width: 360, Height: 24, Position: label.InsideTopCenter}
	f0.Hierarchy = h
	h.Levels()[f0] = 0
	g.AddNewNodeToContainer(nil, f0)

	a1 := layoutgraph.NewNode(2, 60, 40)
	a1.TopLeft = geo.NewPoint(20, 60)
	a1.Hierarchy = h
	h.Levels()[a1] = 0
	g.AddNewNodeToContainer(f0, a1)

	a2 := layoutgraph.NewNode(3, 60, 40)
	a2.TopLeft = geo.NewPoint(360, 60)
	a2.Hierarchy = h
	h.Levels()[a2] = 0
	g.AddNewNodeToContainer(f0, a2)

	f1 := layoutgraph.NewNode(4, 220, 140)
	f1.TopLeft = geo.NewPoint(110, 240)
	f1.Hierarchy = h
	h.Levels()[f1] = 1
	g.AddNewNodeToContainer(nil, f1)

	b1 := layoutgraph.NewNode(5, 60, 40)
	b1.TopLeft = geo.NewPoint(130, 300)
	b1.Hierarchy = h
	h.Levels()[b1] = 1
	g.AddNewNodeToContainer(f1, b1)

	b2 := layoutgraph.NewNode(6, 60, 40)
	b2.TopLeft = geo.NewPoint(250, 300)
	b2.Hierarchy = h
	h.Levels()[b2] = 1
	g.AddNewNodeToContainer(f1, b2)

	e1 := g.Connect(a1, b1)
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := g.Connect(a2, b2)
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead

	if _, err := PlaceParallelBands(context.Background(), g, false); err != nil {
		t.Fatal(err)
	}

	wantMinWidth := f0.Label.Width + 4*label.PADDING
	if f0.Width < wantMinWidth {
		t.Fatalf("PlaceParallelBands shrank frame narrower than inside title label: width=%.1f, want >= %.1f",
			f0.Width, wantMinWidth)
	}
}
