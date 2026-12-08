package hierarchy

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestConnectPlacementNodesSingleSidedTableColumns(t *testing.T) {
	t.Run("multi_column_table_wires_single_sided_column_edge", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		isNode := g.AddNode(layoutgraph.NewNode(1, 80, 60))
		tableA := g.AddNode(layoutgraph.NewNode(2, 120, 108))
		tableA.SetShape(shape.TABLE_TYPE)
		tableA.SetNumColumns(2)
		tableB := g.AddNode(layoutgraph.NewNode(3, 120, 108))
		tableB.SetShape(shape.TABLE_TYPE)
		tableB.SetNumColumns(2)

		col0, col1 := 0, 1
		e1 := g.Connect(isNode, tableB)
		e1.TargetArrowhead = layoutgraph.TriangleArrowhead
		e1.ToTableColumnIndex = &col0

		e2 := g.Connect(tableA, tableB)
		e2.TargetArrowhead = layoutgraph.TriangleArrowhead
		e2.FromTableColumnIndex = &col0
		e2.ToTableColumnIndex = &col1

		h := layoutgraph.NewHierarchy()
		isNode.Hierarchy = h
		tableA.Hierarchy = h
		tableB.Hierarchy = h
		h.Levels()[isNode] = 0
		h.Levels()[tableA] = 0
		h.Levels()[tableB] = 1
		h.LevelCount = 2

		pns := createPlacementNodes(g, g.Nodes, nil)
		connectPlacementNodes(g, pns)

		var pnIs, pnTableB *placementNode
		for _, pn := range pns {
			switch pn.graphNode {
			case isNode:
				pnIs = pn
			case tableB:
				pnTableB = pn
			}
		}
		if pnIs == nil || pnTableB == nil {
			t.Fatal("missing placement nodes")
		}
		if _, ok := pnTableB.children[0].aboves[pnIs]; !ok {
			t.Fatal("expected single-sided edge is -> tableB.row1 to connect to tableB.children[0] when tableB references >=2 distinct columns")
		}
	})

	t.Run("single_referenced_column_table_does_not_wire_single_sided_column_edge", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		tableIs := g.AddNode(layoutgraph.NewNode(1, 100, 72))
		tableIs.SetShape(shape.TABLE_TYPE)
		tableIs.SetNumColumns(1)
		someNode := g.AddNode(layoutgraph.NewNode(2, 80, 60))
		withNode := g.AddNode(layoutgraph.NewNode(3, 80, 60))

		col0 := 0
		e1 := g.Connect(tableIs, someNode)
		e1.TargetArrowhead = layoutgraph.TriangleArrowhead
		e1.FromTableColumnIndex = &col0
		e2 := g.Connect(tableIs, withNode)
		e2.TargetArrowhead = layoutgraph.TriangleArrowhead
		e2.FromTableColumnIndex = &col0

		h := layoutgraph.NewHierarchy()
		tableIs.Hierarchy = h
		someNode.Hierarchy = h
		withNode.Hierarchy = h
		h.Levels()[tableIs] = 0
		h.Levels()[someNode] = 1
		h.Levels()[withNode] = 1
		h.LevelCount = 2

		pns := createPlacementNodes(g, g.Nodes, nil)
		connectPlacementNodes(g, pns)

		for _, pn := range pns {
			if pn.graphNode == tableIs {
				if len(pn.children[0].belows) != 0 {
					t.Fatalf("single-column table should not wire single-sided column dummy links, got %d", len(pn.children[0].belows))
				}
			}
		}
	})
}

func TestHierarchyTableColumnsReorderAndAlign(t *testing.T) {
	g := layoutgraph.NewGraph()
	thisNode := g.AddNode(layoutgraph.NewNode(1, 80, 60))
	isNode := g.AddNode(layoutgraph.NewNode(2, 60, 60))
	aNode := g.AddNode(layoutgraph.NewNode(3, 60, 60))
	hierNode := g.AddNode(layoutgraph.NewNode(4, 100, 60))
	withNode := g.AddNode(layoutgraph.NewNode(5, 80, 60))
	someNode := g.AddNode(layoutgraph.NewNode(6, 80, 60))
	levelsNode := g.AddNode(layoutgraph.NewNode(7, 80, 60))
	toNode := g.AddNode(layoutgraph.NewNode(8, 60, 60))
	tableA := g.AddNode(layoutgraph.NewNode(9, 120, 108))
	tableA.SetShape(shape.TABLE_TYPE)
	tableA.SetNumColumns(2)
	tableB := g.AddNode(layoutgraph.NewNode(10, 120, 108))
	tableB.SetShape(shape.TABLE_TYPE)
	tableB.SetNumColumns(2)

	connectDir := func(from, to *layoutgraph.Node) *layoutgraph.Edge {
		e := g.Connect(from, to)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		return e
	}
	connectDir(thisNode, isNode)
	connectDir(isNode, aNode)
	connectDir(aNode, hierNode)
	connectDir(thisNode, hierNode)
	connectDir(thisNode, someNode)
	connectDir(withNode, someNode)
	connectDir(someNode, levelsNode)
	connectDir(levelsNode, toNode)

	col0, col1 := 0, 1
	eIsB := connectDir(isNode, tableB)
	eIsB.ToTableColumnIndex = &col0
	eAB := connectDir(tableA, tableB)
	eAB.FromTableColumnIndex = &col0
	eAB.ToTableColumnIndex = &col1

	g.ComputeCellSize()
	declareRootContainment(g)

	ctx := context.Background()
	if err := Assign(ctx, g, nil, Candidates(g)); err != nil {
		t.Fatal(err)
	}
	p := Placement{
		Random:          nil,
		ReorderLayers:   true,
		SweepFromBottom: true,
	}
	if err := p.Place(ctx, g, nil); err != nil {
		t.Fatal(err)
	}

	if tableA.TopLeft == nil || tableB.TopLeft == nil || isNode.TopLeft == nil {
		t.Fatal("expected placed nodes")
	}
	// Because tableB.row1 is above tableB.row2, is must sit above tableA.
	if !(isNode.Center().Y < tableA.Center().Y) {
		t.Fatalf("expected is (y=%v) above tableA (y=%v) to avoid crossing into tableB.row1/row2", isNode.Center().Y, tableA.Center().Y)
	}
	// tableA.row1 and tableB.row2 should align horizontally so their link is straight.
	fromPort, toPort, hasFrom, hasTo, _ := eAB.FacingTablePortValues(nil, nil)
	if !hasFrom || !hasTo {
		t.Fatal("expected facing table ports for tableA.row1 -> tableB.row2")
	}
	if diff := math.Abs(fromPort.Y - toPort.Y); diff > 1.0 {
		t.Fatalf("expected tableA.row1 (y=%v) aligned with tableB.row2 (y=%v), diff=%v", fromPort.Y, toPort.Y, diff)
	}
}

func TestAlignHorizontalHierarchyTableColumnsRespectsSiblings(t *testing.T) {
	g := layoutgraph.NewGraph()
	tableA := g.AddNode(layoutgraph.NewNode(1, 120, 108))
	tableA.SetShape(shape.TABLE_TYPE)
	tableA.SetNumColumns(2)
	tableA.TopLeft = geo.NewPoint(0, 100)

	blocker := g.AddNode(layoutgraph.NewNode(2, 120, 80))
	blocker.TopLeft = geo.NewPoint(0, 240)

	tableB := g.AddNode(layoutgraph.NewNode(3, 240, 108))
	tableB.SetShape(shape.TABLE_TYPE)
	tableB.SetNumColumns(2)
	tableB.TopLeft = geo.NewPoint(240, 180)

	col0, col1 := 0, 1
	e := g.Connect(tableA, tableB)
	e.FromTableColumnIndex = &col0
	e.ToTableColumnIndex = &col1

	byLevel := map[int][]*placementNode{
		0: {newPlacementNode(0, tableA), newPlacementNode(0, blocker)},
		1: {newPlacementNode(1, tableB)},
	}
	origY := tableA.TopLeft.Y
	(Placement{}).alignHorizontalHierarchyTableColumns(g, byLevel)
	if tableA.TopLeft.Y != origY {
		t.Fatalf("expected sibling blocker to prevent tableA shift, moved from %v to %v", origY, tableA.TopLeft.Y)
	}

	// Long-edge chaining dummy in the same level (still in transposed space:
	// TopLeft.X is its horizontal-hierarchy Y lane) must block tableA from jumping across its lane.
	dummyNode := layoutgraph.NewNode(-1, 1, 1)
	dummyNode.TopLeft = geo.NewPoint(225, 0)
	dummyPN := newPlacementNode(0, dummyNode)
	dummyPN.isDummy = true
	dummyPN.isChainningConnection = true
	byLevelDummy := map[int][]*placementNode{
		0: {newPlacementNode(0, tableA), dummyPN},
		1: {newPlacementNode(1, tableB)},
	}
	(Placement{}).alignHorizontalHierarchyTableColumns(g, byLevelDummy)
	if tableA.TopLeft.Y != origY {
		t.Fatalf("expected long-edge chaining dummy to prevent tableA shift, moved from %v to %v", origY, tableA.TopLeft.Y)
	}

	// Outside bottom label overhang on tableA must be respected.
	farBlocker := g.AddNode(layoutgraph.NewNode(4, 120, 80))
	farBlocker.TopLeft = geo.NewPoint(0, 310)
	tableA.Label = &layoutgraph.Label{Position: label.OutsideBottomCenter, Width: 80, Height: 40}
	byLevelLabel := map[int][]*placementNode{
		0: {newPlacementNode(0, tableA), newPlacementNode(0, farBlocker)},
		1: {newPlacementNode(1, tableB)},
	}
	(Placement{}).alignHorizontalHierarchyTableColumns(g, byLevelLabel)
	if tableA.TopLeft.Y != origY {
		t.Fatalf("expected outside bottom label overhang to prevent tableA shift, moved from %v to %v", origY, tableA.TopLeft.Y)
	}
	tableA.Label = nil

	// Out-of-bounds column index must bail out cleanly without panicking.
	oob := 99
	e.ToTableColumnIndex = &oob
	byLevelFree := map[int][]*placementNode{
		0: {newPlacementNode(0, tableA)},
		1: {newPlacementNode(1, tableB)},
	}
	(Placement{}).alignHorizontalHierarchyTableColumns(g, byLevelFree)
	if tableA.TopLeft.Y != origY {
		t.Fatalf("expected OOB column index to skip alignment cleanly")
	}
	e.ToTableColumnIndex = &col1

	// Cross-hierarchy peer (not in g.Nodes) must not drive alignment from an unrelated frame.
	foreignGraph := layoutgraph.NewGraph()
	foreignTable := foreignGraph.AddNode(layoutgraph.NewNode(99, 120, 108))
	foreignTable.SetShape(shape.TABLE_TYPE)
	foreignTable.SetNumColumns(2)
	foreignTable.TopLeft = geo.NewPoint(240, 900)
	eForeign := g.Connect(tableA, foreignTable)
	eForeign.FromTableColumnIndex = &col0
	eForeign.ToTableColumnIndex = &col1
	(Placement{}).alignHorizontalHierarchyTableColumns(g, byLevelFree)
	if tableA.TopLeft.Y != origY {
		t.Fatalf("expected cross-hierarchy peer to skip alignment, moved from %v to %v", origY, tableA.TopLeft.Y)
	}
}

func TestSnapshotHierarchyOrderRestoresContainerChildren(t *testing.T) {
	g := layoutgraph.NewGraph()
	cont := g.AddNode(layoutgraph.NewNode(1, 100, 100))
	cont.SetContainer(true)
	c1 := g.AddNode(layoutgraph.NewNode(2, 50, 50))
	c2 := g.AddNode(layoutgraph.NewNode(3, 50, 50))
	c1.Container = cont
	c2.Container = cont
	g.Containers[cont] = []*layoutgraph.Node{c1, c2}

	pnCont := newPlacementNode(0, cont)
	pnCont.isContainer = true
	pnCont.optimizeChildrenCrossings = true
	pnC1 := newPlacementNode(0, c1)
	pnC2 := newPlacementNode(0, c2)
	pnCont.children = []*placementNode{pnC1, pnC2}

	byLevel := map[int][]*placementNode{0: {pnCont}}
	snap := snapshotHierarchyOrder(byLevel)
	pnCont.children[0], pnCont.children[1] = pnCont.children[1], pnCont.children[0]
	restoreHierarchyOrder(byLevel, snap)
	if pnCont.children[0] != pnC1 || pnCont.children[1] != pnC2 {
		t.Fatalf("restoreHierarchyOrder did not restore container children order")
	}
}
