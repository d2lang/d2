package packing

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func assertNoItemOverlaps(t *testing.T, items []packItem, positions []geo.Point) {
	t.Helper()
	if len(items) != len(positions) {
		t.Fatalf("got %d positions for %d items", len(positions), len(items))
	}
	for i := 0; i < len(items); i++ {
		pi := positions[items[i].index]
		for j := i + 1; j < len(items); j++ {
			pj := positions[items[j].index]
			gx := math.Max(items[i].gapX, items[j].gapX)
			gy := math.Max(items[i].gapY, items[j].gapY)
			overlapX := pi.X < pj.X+items[j].width+gx-1e-9 && pi.X+items[i].width+gx-1e-9 > pj.X
			overlapY := pi.Y < pj.Y+items[j].height+gy-1e-9 && pi.Y+items[i].height+gy-1e-9 > pj.Y
			if overlapX && overlapY {
				t.Fatalf("items %d (%v %gx%g) and %d (%v %gx%g) violate gap (%g,%g)",
					items[i].index, pi, items[i].width, items[i].height,
					items[j].index, pj, items[j].width, items[j].height, gx, gy)
			}
		}
	}
}

func TestGeneratePackLayoutsUniformGridPreservesOrderAndHasNoHoles(t *testing.T) {
	guard, err := limits.NewWorkGuard(context.Background(), "TestUniformGrid", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	items := make([]packItem, 6)
	for i := range items {
		items[i] = packItem{index: i, width: 100, height: 60, gapX: subgraphPadding, gapY: subgraphPadding}
	}
	frame := packingFrame{}
	cands, err := generatePackLayouts(items, frame, math.Inf(1), math.Inf(1), 6, guard)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) == 0 {
		t.Fatal("expected at least one layout candidate")
	}
	best := cands[0]
	assertNoItemOverlaps(t, items, best.positions)

	// 6 equal 100x60 boxes must pack into a hole-free 2x3 or 3x2 grid in exact
	// row-major declaration order.
	rows := make(map[float64][]int)
	cols := make(map[float64]struct{})
	for i, p := range best.positions {
		rows[p.Y] = append(rows[p.Y], i)
		cols[p.X] = struct{}{}
	}
	if len(rows)*len(cols) != len(items) {
		t.Fatalf("expected hole-free grid for 6 equal items; got %d rows x %d cols", len(rows), len(cols))
	}
	// Verify declaration order is monotonic top-to-bottom, left-to-right.
	for i := 1; i < len(items); i++ {
		prev, cur := best.positions[i-1], best.positions[i]
		if cur.Y < prev.Y || (cur.Y == prev.Y && cur.X <= prev.X) {
			t.Fatalf("declaration order broken at %d: prev=%v cur=%v", i, prev, cur)
		}
	}
}

func TestGeneratePackLayoutsHeterogeneousAllowsReorderingForLargeSavings(t *testing.T) {
	guard, err := limits.NewWorkGuard(context.Background(), "TestHeterogeneous", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	// Small items followed by one giant item in the middle followed by small items:
	// largest-first Skyline/MaxRects packs much tighter than declaration order.
	items := []packItem{
		{index: 0, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 1, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 2, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 3, width: 320, height: 320, gapX: 20, gapY: 20},
		{index: 4, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 5, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 6, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 7, width: 80, height: 50, gapX: 20, gapY: 20},
		{index: 8, width: 80, height: 50, gapX: 20, gapY: 20},
	}
	cands, err := generatePackLayouts(items, packingFrame{}, math.Inf(1), math.Inf(1), 6, guard)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) == 0 {
		t.Fatal("expected layout candidates")
	}
	best := cands[0]
	assertNoItemOverlaps(t, items, best.positions)
	// Bounding box area should stay tight (< 1.8x sum of item areas).
	sumArea := 0.0
	for _, it := range items {
		sumArea += (it.width + it.gapX) * (it.height + it.gapY)
	}
	if best.width*best.height > sumArea*1.8 {
		t.Fatalf("heterogeneous layout too wasteful: %.0fx%.0f (area %.0f vs sum %.0f)",
			best.width, best.height, best.width*best.height, sumArea)
	}
}

func TestGeneratePackLayoutsLargeNDeterministicAndNonOverlapping(t *testing.T) {
	items := make([]packItem, 85)
	for i := range items {
		items[i] = packItem{
			index:  i,
			width:  float64(60 + (i*37)%110),
			height: float64(40 + (i*23)%70),
			gapX:   subgraphPadding,
			gapY:   subgraphPadding,
		}
	}
	run := func() packCandidateLayout {
		guard, err := limits.NewWorkGuard(context.Background(), "TestLargeN", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		cands, err := generatePackLayouts(items, packingFrame{}, math.Inf(1), math.Inf(1), 4, guard)
		if err != nil {
			t.Fatal(err)
		}
		if len(cands) == 0 {
			t.Fatal("expected layout candidates for N=85")
		}
		assertNoItemOverlaps(t, items, cands[0].positions)
		return cands[0]
	}
	first := run()
	second := run()
	if !sameLayoutPositions(first.positions, second.positions) {
		t.Fatalf("large-N packing was non-deterministic")
	}
}

func TestCombineSubgraphsInContainerAccountsForInsideLabelWidth(t *testing.T) {
	master := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 100, 100)
	container.TopLeft = geo.NewPoint(0, 0)
	container.Label = &layoutgraph.Label{
		Text:     "legend",
		Width:    100,
		Height:   30,
		Position: label.InsideTopCenter,
	}
	foo := layoutgraph.NewNode(2, 22, 21)
	foo.TopLeft = geo.NewPoint(0, 0)
	foo.Container = container
	bar := layoutgraph.NewNode(3, 22, 21)
	bar.TopLeft = geo.NewPoint(0, 0)
	bar.Container = container

	master.AddNodeUnchecked(container)
	master.AddNodeUnchecked(foo)
	master.AddNodeUnchecked(bar)
	master.Containers[nil] = []*layoutgraph.Node{container}
	master.Containers[container] = []*layoutgraph.Node{foo, bar}

	g1 := layoutgraph.NewGraph()
	g1.CopyEntitiesFrom(master)
	g1.AddNodeUnchecked(foo)
	g2 := layoutgraph.NewGraph()
	g2.CopyEntitiesFrom(master)
	g2.AddNodeUnchecked(bar)

	if _, err := CombineSubgraphsInContainer(context.Background(), master, container, []*layoutgraph.Graph{g1, g2}, nil); err != nil {
		t.Fatal(err)
	}
	// Because "legend" already forces container width >= ~140, placing foo and bar
	// side-by-side keeps container height minimal instead of stacking them vertically.
	if foo.TopLeft.Y != bar.TopLeft.Y {
		t.Fatalf("expected foo (%v) and bar (%v) side-by-side under wide container label", foo.TopLeft, bar.TopLeft)
	}
	if !(foo.TopLeft.X < bar.TopLeft.X) {
		t.Fatalf("expected declaration order foo (%v) left of bar (%v)", foo.TopLeft, bar.TopLeft)
	}
}

func TestCombineSubgraphsFixedOriginContainerStaysNonNegative(t *testing.T) {
	master := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 200, 200)
	container.TopLeft = geo.NewPoint(0, 0)

	fixed := layoutgraph.NewNode(2, 60, 60)
	fixed.TopLeft = geo.NewPoint(50, 50)
	fixed.FixedTopLeft = geo.NewPoint(50, 50)
	fixed.Container = container

	b := layoutgraph.NewNode(3, 60, 60)
	b.TopLeft = geo.NewPoint(0, 0)
	b.Container = container

	wide := layoutgraph.NewNode(4, 300, 60)
	wide.TopLeft = geo.NewPoint(0, 0)
	wide.Container = container

	master.AddNodeUnchecked(container)
	master.AddNodeUnchecked(fixed)
	master.AddNodeUnchecked(b)
	master.AddNodeUnchecked(wide)
	master.Containers[nil] = []*layoutgraph.Node{container}
	master.Containers[container] = []*layoutgraph.Node{fixed, b, wide}

	gFixed := layoutgraph.NewGraph()
	gFixed.CopyEntitiesFrom(master)
	gFixed.AddNodeUnchecked(fixed)
	gB := layoutgraph.NewGraph()
	gB.CopyEntitiesFrom(master)
	gB.AddNodeUnchecked(b)
	gWide := layoutgraph.NewGraph()
	gWide.CopyEntitiesFrom(master)
	gWide.AddNodeUnchecked(wide)

	if _, err := CombineSubgraphsInContainer(context.Background(), master, container, []*layoutgraph.Graph{gFixed, gB, gWide}, nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range []*layoutgraph.Node{fixed, b, wide} {
		if n.TopLeft.X < 0 || n.TopLeft.Y < 0 {
			t.Fatalf("node %d placed at negative local coordinate %v inside fixed-origin container", n.ID, n.TopLeft)
		}
	}
	if b.DoesOverlap(fixed) || wide.DoesOverlap(fixed) || b.DoesOverlap(wide) {
		t.Fatalf("nodes overlap inside fixed-origin container: fixed=%v b=%v wide=%v", fixed.TopLeft, b.TopLeft, wide.TopLeft)
	}
}

func TestCombineSubgraphsProtectsEdgeCorridorsFromInterlocking(t *testing.T) {
	master := layoutgraph.NewGraph()
	// Chain 1: two nodes separated by a 140px vertical gap (enough to physically
	// fit a 50px box between them if edge corridors are ignored).
	a := layoutgraph.NewNode(1, 140, 50)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 140, 50)
	b.TopLeft = geo.NewPoint(0, 190)
	e1 := layoutgraph.NewEdge(a, b)
	e1.ID = 10

	// Chain 2: same tall vertical gap.
	c := layoutgraph.NewNode(3, 140, 50)
	c.TopLeft = geo.NewPoint(0, 0)
	d := layoutgraph.NewNode(4, 140, 50)
	d.TopLeft = geo.NewPoint(0, 190)
	e2 := layoutgraph.NewEdge(c, d)
	e2.ID = 11

	// Lone tile that would fit inside the 140px gap between a and b.
	lone := layoutgraph.NewNode(5, 100, 50)
	lone.TopLeft = geo.NewPoint(0, 0)

	for _, n := range []*layoutgraph.Node{a, b, c, d, lone} {
		master.AddNodeUnchecked(n)
	}
	master.AddEdge(e1)
	master.AddEdge(e2)
	master.Containers[nil] = []*layoutgraph.Node{a, b, c, d, lone}

	g1 := layoutgraph.NewGraph()
	g1.CopyEntitiesFrom(master)
	g1.AddNodeUnchecked(a)
	g1.AddNodeUnchecked(b)
	g1.AddEdge(e1)

	g2 := layoutgraph.NewGraph()
	g2.CopyEntitiesFrom(master)
	g2.AddNodeUnchecked(c)
	g2.AddNodeUnchecked(d)
	g2.AddEdge(e2)

	g3 := layoutgraph.NewGraph()
	g3.CopyEntitiesFrom(master)
	g3.AddNodeUnchecked(lone)

	if _, err := CombineSubgraphs(context.Background(), master, []*layoutgraph.Graph{g1, g2, g3}, nil); err != nil {
		t.Fatal(err)
	}

	// Ensure no node from another subgraph sits inside the vertical edge corridor of e1 or e2.
	checkCorridor := func(u, v *layoutgraph.Node, others []*layoutgraph.Node) {
		corridor := geo.NewBox(
			geo.NewPoint(math.Min(u.TopLeft.X, v.TopLeft.X), math.Min(u.TopLeft.Y, v.TopLeft.Y)),
			math.Max(u.TopLeft.X+u.Width, v.TopLeft.X+v.Width)-math.Min(u.TopLeft.X, v.TopLeft.X),
			math.Max(u.TopLeft.Y+u.Height, v.TopLeft.Y+v.Height)-math.Min(u.TopLeft.Y, v.TopLeft.Y),
		)
		for _, o := range others {
			if o.Box.Overlaps(*corridor) {
				t.Fatalf("node %d at %v intrudes into edge corridor %d->%d (%v)", o.ID, o.TopLeft, u.ID, v.ID, corridor)
			}
		}
	}
	checkCorridor(a, b, []*layoutgraph.Node{c, d, lone})
	checkCorridor(c, d, []*layoutgraph.Node{a, b, lone})
}

func TestBinPackDoesNotChurnEqualScoreLayout(t *testing.T) {
	g := layoutgraph.NewGraph()
	// 4 equal boxes already in an optimal 2x2 grid at exact subgraphPadding.
	stepX := 100 + subgraphPadding
	stepY := 60 + subgraphPadding
	coords := [][2]float64{{0, 0}, {stepX, 0}, {0, stepY}, {stepX, stepY}}
	nodes := make([]*layoutgraph.Node, 4)
	for i, c := range coords {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 100, 60)
		n.TopLeft = geo.NewPoint(c[0], c[1])
		g.AddNodeUnchecked(n)
		nodes[i] = n
	}
	g.Containers[nil] = nodes

	if err := Pack(context.Background(), g, nil); err != nil {
		t.Fatal(err)
	}
	for i, n := range nodes {
		if n.TopLeft.X != coords[i][0] || n.TopLeft.Y != coords[i][1] {
			t.Fatalf("node %d churned from (%.0f,%.0f) to %v despite optimal score tie",
				n.ID, coords[i][0], coords[i][1], n.TopLeft)
		}
	}
}

func TestGeneratePackLayoutsMixedTableAndFractionalGaps(t *testing.T) {
	for _, n := range []int{12, 80} {
		items := make([]packItem, n)
		for i := range items {
			gx := subgraphPadding
			gy := subgraphPadding
			if i%7 == 0 {
				gx = layoutgraph.TableNodeGap
			}
			if i%11 == 0 {
				gy = 45
			}
			items[i] = packItem{
				index:  i,
				width:  80.4 + float64((i*17)%53) + 0.3,
				height: 44.6 + float64((i*13)%37) + 0.2,
				gapX:   gx,
				gapY:   gy,
			}
		}
		guard, err := limits.NewWorkGuard(context.Background(), "TestMixedGaps", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		cands, err := generatePackLayouts(items, packingFrame{}, math.Inf(1), math.Inf(1), 6, guard)
		if err != nil {
			t.Fatalf("N=%d: generatePackLayouts error: %v", n, err)
		}
		if len(cands) == 0 {
			t.Fatalf("N=%d: expected candidates", n)
		}
		for k, cand := range cands {
			assertNoItemOverlaps(t, items, cand.positions)
			if math.IsNaN(cand.width) || math.IsNaN(cand.height) || cand.width <= 0 || cand.height <= 0 {
				t.Fatalf("N=%d cand %d: invalid dimensions %gx%g", n, k, cand.width, cand.height)
			}
		}
	}
}

func TestGeneratePackLayoutsVeryLargeNStaysWithinWorkGuard(t *testing.T) {
	const n = 2500
	items := make([]packItem, n)
	for i := range items {
		items[i] = packItem{
			index:  i,
			width:  float64(60 + (i*19)%40),
			height: float64(40 + (i*11)%30),
			gapX:   subgraphPadding,
			gapY:   subgraphPadding,
		}
	}
	guard, err := limits.NewWorkGuard(context.Background(), "TestVeryLargeN", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	cands, err := generatePackLayouts(items, packingFrame{}, math.Inf(1), math.Inf(1), 4, guard)
	if err != nil {
		t.Fatalf("generatePackLayouts(N=%d) failed: %v", n, err)
	}
	if len(cands) == 0 {
		t.Fatalf("generatePackLayouts(N=%d) returned no candidates", n)
	}
	best := cands[0]
	if best.width <= 0 || best.height <= 0 {
		t.Fatalf("invalid bounding dimensions %gx%g", best.width, best.height)
	}
	// Spot-check first 200 items for non-overlap (full N^2 check would be slow).
	for i := 0; i < 200; i++ {
		pi := best.positions[i]
		for j := i + 1; j < 200; j++ {
			pj := best.positions[j]
			overlapX := pi.X < pj.X+items[j].width+subgraphPadding-1e-9 && pi.X+items[i].width+subgraphPadding-1e-9 > pj.X
			overlapY := pi.Y < pj.Y+items[j].height+subgraphPadding-1e-9 && pi.Y+items[i].height+subgraphPadding-1e-9 > pj.Y
			if overlapX && overlapY {
				t.Fatalf("N=%d: overlap between %d and %d", n, i, j)
			}
		}
	}
}

func TestCombineSubgraphsHandlesEmptySubgraphs(t *testing.T) {
	master := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 100, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 100, 60)
	b.TopLeft = geo.NewPoint(0, 0)
	master.AddNodeUnchecked(a)
	master.AddNodeUnchecked(b)
	master.Containers[nil] = []*layoutgraph.Node{a, b}

	empty := layoutgraph.NewGraph()
	empty.CopyEntitiesFrom(master)
	g1 := layoutgraph.NewGraph()
	g1.CopyEntitiesFrom(master)
	g1.AddNodeUnchecked(a)
	g2 := layoutgraph.NewGraph()
	g2.CopyEntitiesFrom(master)
	g2.AddNodeUnchecked(b)

	combined, err := CombineSubgraphs(context.Background(), master, []*layoutgraph.Graph{empty, g1, empty, g2}, nil)
	if err != nil {
		t.Fatalf("CombineSubgraphs with empty subgraphs failed: %v", err)
	}
	if len(combined.Nodes) != 2 {
		t.Fatalf("got %d combined nodes, want 2", len(combined.Nodes))
	}
	if a.DoesOverlap(b) {
		t.Fatalf("nodes overlap after combining with empty subgraphs: a=%v b=%v", a.TopLeft, b.TopLeft)
	}
}

func TestCombineSubgraphsFixedBorderLabelInsideFixedOriginContainer(t *testing.T) {
	master := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 300, 300)
	container.TopLeft = geo.NewPoint(0, 0)

	fixed := layoutgraph.NewNode(2, 80, 80)
	fixed.TopLeft = geo.NewPoint(40, 40)
	fixed.FixedTopLeft = geo.NewPoint(40, 40)
	fixed.Container = container
	fixed.Label = &layoutgraph.Label{
		Text:     "wide border label",
		Width:    180,
		Height:   24,
		Position: label.BorderTopCenter,
	}

	moving := layoutgraph.NewNode(3, 80, 60)
	moving.TopLeft = geo.NewPoint(0, 0)
	moving.Container = container

	master.AddNodeUnchecked(container)
	master.AddNodeUnchecked(fixed)
	master.AddNodeUnchecked(moving)
	master.Containers[nil] = []*layoutgraph.Node{container}
	master.Containers[container] = []*layoutgraph.Node{fixed, moving}

	gFixed := layoutgraph.NewGraph()
	gFixed.CopyEntitiesFrom(master)
	gFixed.AddNodeUnchecked(fixed)
	gMoving := layoutgraph.NewGraph()
	gMoving.CopyEntitiesFrom(master)
	gMoving.AddNodeUnchecked(moving)

	if _, err := CombineSubgraphsInContainer(context.Background(), master, container, []*layoutgraph.Graph{gFixed, gMoving}, nil); err != nil {
		t.Fatalf("CombineSubgraphsInContainer failed: %v", err)
	}
	if moving.TopLeft.X < 0 || moving.TopLeft.Y < 0 {
		t.Fatalf("moving node escaped fixed-origin container: %v", moving.TopLeft)
	}
	// Moving node must not overlap fixed node's border label box.
	ltl := fixed.LabelTopLeft(fixed.Label.Position, fixed.Label.Width, fixed.Label.Height)
	labelBox := geo.Box{TopLeft: ltl, Width: fixed.Label.Width, Height: fixed.Label.Height}
	if moving.Box.Overlaps(labelBox) {
		t.Fatalf("moving node %v overlaps fixed border label %v", moving.Box, labelBox)
	}
}

func TestCombineSubgraphsDiagonalSelfEdgeLoopsDoNotFalseRejectGrid(t *testing.T) {
	master := layoutgraph.NewGraph()
	// Node A has a large self-edge loop ONLY on Left/Top (Bottom=0, Right=0),
	// mirroring shapes like Page in self_edges_large. Node B sits directly below A's
	// left loop with exact NodeGap (20px) vertical separation.
	a := layoutgraph.NewNode(1, 114, 126)
	a.TopLeft = geo.NewPoint(151, 90)
	a.LoopOffsets = map[geo.Orientation]float64{
		geo.Left: 151, geo.Top: 90, geo.Right: 0, geo.Bottom: 0,
		geo.TopLeft: 151, geo.TopRight: 90, geo.BottomLeft: 151, geo.BottomRight: 0,
	}
	b := layoutgraph.NewNode(2, 113, 126)
	b.TopLeft = geo.NewPoint(0, 0)
	c := layoutgraph.NewNode(3, 113, 126)
	c.TopLeft = geo.NewPoint(0, 0)
	d := layoutgraph.NewNode(4, 113, 126)
	d.TopLeft = geo.NewPoint(0, 0)

	for _, n := range []*layoutgraph.Node{a, b, c, d} {
		master.AddNodeUnchecked(n)
	}
	master.Containers[nil] = []*layoutgraph.Node{a, b, c, d}

	graphs := make([]*layoutgraph.Graph, 4)
	for i, n := range []*layoutgraph.Node{a, b, c, d} {
		g := layoutgraph.NewGraph()
		g.CopyEntitiesFrom(master)
		g.AddNodeUnchecked(n)
		graphs[i] = g
	}
	if _, err := CombineSubgraphs(context.Background(), master, graphs, nil); err != nil {
		t.Fatalf("CombineSubgraphs failed: %v", err)
	}
	// Verify loop-expanded boxes do not overlap with NodeGap clearance.
	guard, err := limits.NewWorkGuard(context.Background(), "TestLoopOverlap", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	overlaps, err := subgraphsHaveOverlap(graphs, true, guard)
	if err != nil {
		t.Fatal(err)
	}
	if overlaps {
		t.Fatalf("combined loop subgraphs reported overlap")
	}
}

func TestBinPackHandlesDeeplyNegativeCoordinates(t *testing.T) {
	g := layoutgraph.NewGraph()
	nodes := make([]*layoutgraph.Node, 4)
	for i := range nodes {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 80, 50)
		// Place near -100100 where a fixed +100000 park offset would collide.
		n.TopLeft = geo.NewPoint(-100100+float64(i)*300, -100100)
		g.AddNodeUnchecked(n)
		nodes[i] = n
	}
	g.Containers[nil] = nodes

	if err := Pack(context.Background(), g, nil); err != nil {
		t.Fatalf("Pack failed on negative coordinates: %v", err)
	}
	for i := 0; i < len(nodes); i++ {
		for j := i + 1; j < len(nodes); j++ {
			if nodes[i].DoesOverlap(nodes[j]) {
				t.Fatalf("nodes %d (%v) and %d (%v) overlap after Pack", nodes[i].ID, nodes[i].TopLeft, nodes[j].ID, nodes[j].TopLeft)
			}
		}
	}
}

func TestBinPackInPaddedContainerPreservesPaddingAndLabelRoom(t *testing.T) {
	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 500, 300)
	container.TopLeft = geo.NewPoint(200, 150)
	container.Label = &layoutgraph.Label{
		Text:     "container title",
		Width:    140,
		Height:   30,
		Position: label.InsideTopCenter,
	}
	g.AddNodeUnchecked(container)

	children := make([]*layoutgraph.Node, 4)
	for i := range children {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 80, 50)
		// Spread far apart in a long strip so 2D packing beats original layout.
		n.TopLeft = geo.NewPoint(260+float64(i)*220, 220)
		n.Container = container
		g.AddNodeUnchecked(n)
		children[i] = n
	}
	g.Containers[nil] = []*layoutgraph.Node{container}
	g.Containers[container] = children

	if err := Pack(context.Background(), g, container); err != nil {
		t.Fatalf("Pack in padded container failed: %v", err)
	}
	for i, c := range children {
		if c.TopLeft.X < container.TopLeft.X || c.TopLeft.Y < container.TopLeft.Y {
			t.Fatalf("child %d escaped container top-left: child=%v container=%v", i, c.TopLeft, container.TopLeft)
		}
		for j := i + 1; j < len(children); j++ {
			if c.DoesOverlap(children[j]) {
				t.Fatalf("children %d (%v) and %d (%v) overlap inside container", i, c.TopLeft, j, children[j].TopLeft)
			}
		}
	}
}

func TestAlignRowBodyTopsPreservesRowHeightAndAlignsBodies(t *testing.T) {
	items := []packItem{
		{index: 0, width: 100, height: 142, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 0},
		{index: 1, width: 160, height: 173, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 31},
		{index: 2, width: 160, height: 173, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 31},
		{index: 3, width: 100, height: 142, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 0},
	}
	guard, err := limits.NewWorkGuard(t.Context(), "TestAlignRowBodyTops", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}

	pos, _, h, err := packSingleRow(items, guard)
	if err != nil {
		t.Fatal(err)
	}
	if h != 173 {
		t.Fatalf("packSingleRow height = %v, want 173 (must not expand row height)", h)
	}
	assertNoItemOverlaps(t, items, pos)
	for i, it := range items {
		bodyY := pos[it.index].Y + it.topOverhang
		if bodyY != 31 {
			t.Fatalf("item %d body top = %v (pos.Y=%v, overhang=%v), want 31", i, bodyY, pos[it.index].Y, it.topOverhang)
		}
	}

	gridPos, _, gridH, err := packAlignedGrid(items, 4, guard)
	if err != nil {
		t.Fatal(err)
	}
	if gridH != 173 {
		t.Fatalf("packAlignedGrid height = %v, want 173", gridH)
	}
	assertNoItemOverlaps(t, items, gridPos)
	for i, it := range items {
		if bodyY := gridPos[it.index].Y + it.topOverhang; bodyY != 31 {
			t.Fatalf("grid item %d body top = %v, want 31", i, bodyY)
		}
	}
}

func TestNodeTopDecorationOverhangIgnoresSelfEdgeLoops(t *testing.T) {
	loopOnly := layoutgraph.NewNode(1, 100, 100)
	loopOnly.TopLeft = geo.NewPoint(100, 100)
	loopOnly.LoopOffsets = map[geo.Orientation]float64{geo.Top: 60}
	if got := nodeTopDecorationOverhang(loopOnly); got != 0 {
		t.Fatalf("self-edge loop nodeTopDecorationOverhang = %v, want 0", got)
	}

	labeled := layoutgraph.NewNode(2, 120, 100)
	labeled.TopLeft = geo.NewPoint(100, 100)
	labeled.Label = &layoutgraph.Label{Text: "OutsideTopCenter", Width: 110, Height: 21, Position: label.OutsideTopCenter}
	if got := nodeTopDecorationOverhang(labeled); got <= 0 {
		t.Fatalf("outside-top labeled nodeTopDecorationOverhang = %v, want > 0", got)
	}

	bottomLabeled := layoutgraph.NewNode(3, 120, 100)
	bottomLabeled.TopLeft = geo.NewPoint(100, 100)
	bottomLabeled.Label = &layoutgraph.Label{Text: "OutsideBottomCenter", Width: 110, Height: 21, Position: label.OutsideBottomCenter}
	if got := nodeTopDecorationOverhang(bottomLabeled); got != 0 {
		t.Fatalf("outside-bottom labeled nodeTopDecorationOverhang = %v, want 0", got)
	}

	borderTop := layoutgraph.NewNode(4, 120, 100)
	borderTop.TopLeft = geo.NewPoint(100, 100)
	borderTop.Label = &layoutgraph.Label{Text: "BorderTopCenter", Width: 110, Height: 21, Position: label.BorderTopCenter}
	if got := nodeTopDecorationOverhang(borderTop); got <= 0 {
		t.Fatalf("border-top labeled nodeTopDecorationOverhang = %v, want > 0", got)
	}
}

func TestAlignRowBodyTopsFractionalSlackAndMultiRowGap(t *testing.T) {
	// Fractional height (89.4 vs rowH=100.0 -> slack=10.6) would overshoot rowH
	// and violate gapY with the second row if math.Round were used instead of Floor.
	items := []packItem{
		{index: 0, width: 100, height: 100.0, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 20},
		{index: 1, width: 100, height: 89.4, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 0},
		{index: 2, width: 100, height: 100.0, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 20},
		{index: 3, width: 100, height: 89.4, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: 0},
	}
	guard, err := limits.NewWorkGuard(t.Context(), "TestAlignRowBodyTopsFractional", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}

	gridPos, _, gridH, err := packAlignedGrid(items, 2, guard)
	if err != nil {
		t.Fatal(err)
	}
	if gridH != 220 {
		t.Fatalf("packAlignedGrid totalH = %v, want 220", gridH)
	}
	assertNoItemOverlaps(t, items, gridPos)
	for _, it := range items {
		if gridPos[it.index].Y+it.height > gridH+1e-9 {
			t.Fatalf("grid item %d bottom %v exceeds totalH %v", it.index, gridPos[it.index].Y+it.height, gridH)
		}
	}

	balPos, _, balH, ok, err := packBalancedRowShelves(items, 240, guard)
	if err != nil || !ok {
		t.Fatalf("packBalancedRowShelves failed: ok=%v err=%v", ok, err)
	}
	assertNoItemOverlaps(t, items, balPos)
	for _, it := range items {
		if balPos[it.index].Y+it.height > balH+1e-9 {
			t.Fatalf("balanced shelf item %d bottom %v exceeds totalH %v", it.index, balPos[it.index].Y+it.height, balH)
		}
	}

	greedyPos, _, greedyH, ok, err := packGreedyRowShelves(items, 240, guard)
	if err != nil || !ok {
		t.Fatalf("packGreedyRowShelves failed: ok=%v err=%v", ok, err)
	}
	assertNoItemOverlaps(t, items, greedyPos)
	for _, it := range items {
		if greedyPos[it.index].Y+it.height > greedyH+1e-9 {
			t.Fatalf("greedy shelf item %d bottom %v exceeds totalH %v", it.index, greedyPos[it.index].Y+it.height, greedyH)
		}
	}

	// Column shelves transpose items without copying topOverhang, so X must not shift.
	colPos, _, _, ok, err := packBalancedColumnShelves(items, 240, guard)
	if err != nil || !ok {
		t.Fatalf("packBalancedColumnShelves failed: ok=%v err=%v", ok, err)
	}
	assertNoItemOverlaps(t, items, colPos)
	if colPos[0].X != colPos[1].X {
		t.Fatalf("column shelf unexpectedly shifted X: item0.X=%v item1.X=%v", colPos[0].X, colPos[1].X)
	}

	// Non-finite topOverhang values must never poison coordinates with NaN/Inf.
	badItems := []packItem{
		{index: 0, width: 100, height: 100, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: math.NaN()},
		{index: 1, width: 100, height: 80, gapX: subgraphPadding, gapY: subgraphPadding, topOverhang: math.Inf(1)},
	}
	badPos := []geo.Point{{X: 0, Y: 0}, {X: 120, Y: 0}}
	if err := alignRowBodyTops(badPos, badItems, 100, guard); err != nil {
		t.Fatal(err)
	}
	for i, p := range badPos {
		if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
			t.Fatalf("non-finite coordinate at item %d: %v", i, p)
		}
	}
}

func TestBinPackOversizedFlatConvexContainerShrinksOnScoreTie(t *testing.T) {
	// Container (900x240) is much wider than its 2 edge-free children (120x120),
	// which already sit at exact subgraphPadding spacing in the only layout that
	// fits within maxH (120), so best2DScore.compare(originalScore) == 0.
	// Pack must preserve child positions and still shrink container.Width tightly.
	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 900, 240)
	container.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, container)

	children := make([]*layoutgraph.Node, 2)
	for i := range children {
		n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 120, 120)
		n.TopLeft = geo.NewPoint(60+float64(i)*(120+subgraphPadding), 60)
		g.AddNewNodeToContainer(container, n)
		children[i] = n
	}
	g.ComputeCellSize()

	if err := Pack(t.Context(), g, container); err != nil {
		t.Fatalf("Pack failed: %v", err)
	}
	if container.Width >= 900 {
		t.Fatalf("expected oversized container width 900 to shrink on score tie, got %v", container.Width)
	}
	if !(children[0].TopLeft.X < children[1].TopLeft.X) || children[0].TopLeft.Y != children[1].TopLeft.Y {
		t.Fatalf("expected tie wrap to preserve 1x2 order, got %v and %v", children[0].TopLeft, children[1].TopLeft)
	}
}

func TestBinPackMultiNodeInteriorOverhangDoesNotShiftSiblings(t *testing.T) {
	// Subgraph 0 has two connected nodes stacked vertically: n1 (Y=0) and
	// n2 (Y=200) where ONLY interior n2 carries an OutsideTopCenter label.
	// Subgraph 1 is a single plain node. Because n2's label sits well below
	// n1.TopLeft.Y, subgraph 0's effective topOverhang is 0 and subgraph 1
	// must not be shifted downward by n2's overhang.
	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 1000, 460)
	container.TopLeft = geo.NewPoint(0, 0)
	g.AddNodeUnchecked(container)

	n1 := layoutgraph.NewNode(2, 100, 60)
	n1.TopLeft = geo.NewPoint(60, 60)
	n1.Container = container
	n2 := layoutgraph.NewNode(3, 100, 60)
	n2.TopLeft = geo.NewPoint(60, 260)
	n2.Container = container
	n2.Label = &layoutgraph.Label{Text: "InteriorTop", Width: 80, Height: 21, Position: label.OutsideTopCenter}
	g.AddNodeUnchecked(n1)
	g.AddNodeUnchecked(n2)
	g.Connect(n1, n2)

	sib := layoutgraph.NewNode(4, 100, 60)
	sib.TopLeft = geo.NewPoint(600, 60)
	sib.Container = container
	g.AddNodeUnchecked(sib)

	g.Containers[nil] = []*layoutgraph.Node{container}
	g.Containers[container] = []*layoutgraph.Node{n1, n2, sib}

	if err := Pack(t.Context(), g, container); err != nil {
		t.Fatalf("Pack failed: %v", err)
	}
	if sib.TopLeft.Y != n1.TopLeft.Y {
		t.Fatalf("sibling Y=%v shifted away from top node n1 Y=%v due to interior node label", sib.TopLeft.Y, n1.TopLeft.Y)
	}
}

func TestBinPackContainerWithOutsideTopLabelsPreservesRowAndOrder(t *testing.T) {
	// Container with 5 edge-free single children arranged in a single horizontal
	// row (blank, 3 outside-top labeled boxes, blank), mirroring blank_ot in
	// grid_label_positions. Pack must keep the single-row declaration order and
	// must not grow the container height.
	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 1200, 293)
	container.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, container)

	specs := []struct {
		w, h     float64
		hasLabel bool
		pos      label.Position
	}{
		{80, 142, false, 0},
		{200, 142, true, label.OutsideTopLeft},
		{200, 142, true, label.OutsideTopCenter},
		{200, 142, true, label.OutsideTopRight},
		{80, 142, false, 0},
	}
	children := make([]*layoutgraph.Node, len(specs))
	x := 60.0
	for i, sp := range specs {
		n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), sp.w, sp.h)
		n.TopLeft = geo.NewPoint(x, 91)
		if sp.hasLabel {
			n.Label = &layoutgraph.Label{Text: "OutsideTop", Width: 90, Height: 21, Position: sp.pos}
		}
		g.AddNewNodeToContainer(container, n)
		children[i] = n
		x += sp.w + 40
	}
	g.ComputeCellSize()

	beforeHeight := container.Height
	if err := Pack(t.Context(), g, container); err != nil {
		t.Fatalf("Pack failed: %v", err)
	}
	if container.Height > beforeHeight {
		t.Fatalf("container grew vertically from %v to %v", beforeHeight, container.Height)
	}
	for i := 1; i < len(children); i++ {
		if !(children[i-1].TopLeft.X < children[i].TopLeft.X) {
			t.Fatalf("declaration order broken between child %d (%v) and %d (%v)", i-1, children[i-1].TopLeft, i, children[i].TopLeft)
		}
		if children[i].TopLeft.Y != children[0].TopLeft.Y {
			t.Fatalf("child %d body Y=%v misaligned with child 0 body Y=%v", i, children[i].TopLeft.Y, children[0].TopLeft.Y)
		}
	}
}

func TestSkylineInsertionAcrossSpans(t *testing.T) {
	// Inserting at 2 covers one segment and part of the next. The
	// inserted segment merges with the segment to its left.
	for _, spare := range []int{0, 1} {
		skyline := make([]skylineSegment, 4, 4+spare)
		skyline[0] = skylineSegment{x: 0, width: 2, y: 9}
		skyline[1] = skylineSegment{x: 2, width: 1, y: 1}
		skyline[2] = skylineSegment{x: 3, width: 4, y: 2}
		skyline[3] = skylineSegment{x: 7, width: 3, y: 5}
		guard, err := limits.NewWorkGuard(context.Background(), "Insertion", 5)
		if err != nil {
			t.Fatal(err)
		}
		got, err := insertSkylineSegment(skyline, 1, 2, 5, 9, guard)
		if err != nil {
			t.Fatal(err)
		}
		want := []skylineSegment{{x: 0, width: 5, y: 9}, {x: 5, width: 2, y: 2}, {x: 7, width: 3, y: 5}}
		if !slices.Equal(got, want) || guard.Used() != 5 {
			t.Fatalf("spare %d, got %v and %d units, want %v and 5", spare, got, guard.Used(), want)
		}
	}
}

func BenchmarkGeneratePackLayouts(b *testing.B) {
	items := make([]packItem, 48)
	for i := range items {
		items[i] = packItem{index: i, width: 80.25 + float64(i*17%53), height: 44.5 + float64(i*13%37), gapX: subgraphPadding, gapY: subgraphPadding}
	}
	b.ReportAllocs()
	for b.Loop() {
		guard, err := limits.NewWorkGuard(context.Background(), "Pack", limits.MaxEngineWorkUnits)
		if err != nil {
			b.Fatal(err)
		}
		if _, err = generatePackLayouts(items, packingFrame{}, math.Inf(1), math.Inf(1), 6, guard); err != nil {
			b.Fatal(err)
		}
	}
}
