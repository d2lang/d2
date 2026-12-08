package placement

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func newSQLTableNode(g *layoutgraph.Graph, container *layoutgraph.Node, id layoutgraph.EntityID, w, h float64, cols int) *layoutgraph.Node {
	n := layoutgraph.NewNode(id, w, h)
	n.SetShape(shape.TABLE_TYPE)
	n.SetNumColumns(cols)
	g.AddNewNodeToContainer(container, n)
	return n
}

func connectCols(g *layoutgraph.Graph, from *layoutgraph.Node, fromCol int, to *layoutgraph.Node, toCol int, bidir bool) *layoutgraph.Edge {
	e := g.Connect(from, to)
	fc, tc := fromCol, toCol
	e.FromTableColumnIndex = &fc
	e.ToTableColumnIndex = &tc
	if bidir {
		e.SourceArrowhead = layoutgraph.TriangleArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	return e
}

func TestCompactCylinderTableStarMonotonicColumns(t *testing.T) {
	parent := layoutgraph.NewGraph()
	cyl := layoutgraph.NewNode(1, 0, 0)
	cyl.SetShape(shape.CYLINDER_TYPE)
	cyl.SetContainer(true)
	parent.AddNewNodeToContainer(nil, cyl)

	combined := layoutgraph.NewGraph()
	hub := newSQLTableNode(combined, cyl, 10, 210, 180, 4)
	leafCol2 := newSQLTableNode(combined, cyl, 11, 160, 108, 2)
	leafCol0 := newSQLTableNode(combined, cyl, 12, 260, 144, 3)
	leafCol1 := newSQLTableNode(combined, cyl, 13, 145, 108, 2)

	// Start in a flattened 3-wide + bottom T-shape layout.
	hub.TopLeft = geo.NewPoint(320, 0)
	leafCol2.TopLeft = geo.NewPoint(0, 0)
	leafCol0.TopLeft = geo.NewPoint(650, 0)
	leafCol1.TopLeft = geo.NewPoint(320, 260)

	connectCols(combined, hub, 2, leafCol2, 0, true)
	connectCols(combined, hub, 0, leafCol0, 0, true)
	connectCols(combined, hub, 1, leafCol1, 0, true)
	combined.ComputeCellSize()

	if err := compactCylinderTableStar(context.Background(), combined, cyl, nil); err != nil {
		t.Fatalf("compactCylinderTableStar failed: %v", err)
	}

	// Leaves must be stacked monotonically in ascending hub-column order on the
	// right of hub with at least TableNodeGap horizontal clearance.
	if !(leafCol0.TopLeft.Y < leafCol1.TopLeft.Y && leafCol1.TopLeft.Y < leafCol2.TopLeft.Y) {
		t.Fatalf("expected ascending hub-column vertical order, got y=(%v, %v, %v)",
			leafCol0.TopLeft.Y, leafCol1.TopLeft.Y, leafCol2.TopLeft.Y)
	}
	for _, leaf := range []*layoutgraph.Node{leafCol0, leafCol1, leafCol2} {
		gap := leaf.TopLeft.X - (hub.TopLeft.X + hub.Width)
		if gap < float64(layoutgraph.TableNodeGap)-1e-6 {
			t.Fatalf("leaf %d horizontal gap = %v, want >= %d", leaf.ID, gap, layoutgraph.TableNodeGap)
		}
	}
	if leafCol0.DoesOverlap(leafCol1) || leafCol1.DoesOverlap(leafCol2) {
		t.Fatal("stacked leaf tables must not overlap")
	}
}

func TestCompactCylinderTableStarLeavesOnLeftFractionalWidthAndTallHub(t *testing.T) {
	parent := layoutgraph.NewGraph()
	cyl := layoutgraph.NewNode(1, 0, 0)
	cyl.SetShape(shape.CYLINDER_TYPE)
	cyl.SetContainer(true)
	parent.AddNewNodeToContainer(nil, cyl)

	combined := layoutgraph.NewGraph()
	// Tall hub (height 400 > stacked leaf height) with directed edges leaf -> hub
	// so hubOnLeft is false, plus fractional leaf width 100.4 to verify Floor.
	hub := newSQLTableNode(combined, cyl, 10, 200, 400, 4)
	l0 := newSQLTableNode(combined, cyl, 11, 200.0, 108, 2)
	l1 := newSQLTableNode(combined, cyl, 12, 100.4, 108, 2)
	hub.TopLeft = geo.NewPoint(400, 0)
	l0.TopLeft = geo.NewPoint(0, 0)
	l1.TopLeft = geo.NewPoint(800, 0)

	e0 := connectCols(combined, l0, 0, hub, 0, false)
	e0.TargetArrowhead = layoutgraph.TriangleArrowhead
	e1 := connectCols(combined, l1, 0, hub, 1, false)
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	combined.ComputeCellSize()

	if err := compactCylinderTableStar(context.Background(), combined, cyl, nil); err != nil {
		t.Fatalf("compactCylinderTableStar failed: %v", err)
	}
	if !(l0.TopLeft.X+l0.Width <= hub.TopLeft.X-float64(layoutgraph.TableNodeGap)+1e-6) {
		t.Fatalf("expected l0 left of hub with >= TableNodeGap, l0=%v hub=%v", l0.TopLeft, hub.TopLeft)
	}
	if !(l1.TopLeft.X+l1.Width <= hub.TopLeft.X-float64(layoutgraph.TableNodeGap)+1e-6) {
		t.Fatalf("expected fractional-width l1 left of hub with >= TableNodeGap, l1.right=%v hub.x=%v", l1.TopLeft.X+l1.Width, hub.TopLeft.X)
	}
	if hub.TopLeft.Y < 0 || l0.TopLeft.Y < 0 || l1.TopLeft.Y < 0 {
		t.Fatalf("expected non-negative normalized Y coords for tall hub, got hub=%v l0=%v l1=%v", hub.TopLeft, l0.TopLeft, l1.TopLeft)
	}
}

func TestCompactCylinderTableStarBailoutsAndCancellation(t *testing.T) {
	makeFixture := func(rootShape string, dir geo.Orientation, addTriangle bool) (*layoutgraph.Graph, *layoutgraph.Node, []geo.Point) {
		parent := layoutgraph.NewGraph()
		root := layoutgraph.NewNode(1, 0, 0)
		root.SetShape(rootShape)
		root.SetContainer(true)
		parent.AddNewNodeToContainer(nil, root)
		if dir != geo.NONE {
			parent.Directions[root] = dir
		}

		g := layoutgraph.NewGraph()
		hub := newSQLTableNode(g, root, 10, 200, 160, 3)
		a := newSQLTableNode(g, root, 11, 150, 108, 2)
		b := newSQLTableNode(g, root, 12, 150, 108, 2)
		hub.TopLeft = geo.NewPoint(320, 0)
		a.TopLeft = geo.NewPoint(0, 0)
		b.TopLeft = geo.NewPoint(640, 0)
		connectCols(g, hub, 0, a, 0, false)
		connectCols(g, hub, 1, b, 0, false)
		if addTriangle {
			connectCols(g, a, 0, b, 0, false)
		}
		g.ComputeCellSize()
		saved := []geo.Point{*hub.TopLeft, *a.TopLeft, *b.TopLeft}
		return g, root, saved
	}

	assertUnchanged := func(t *testing.T, g *layoutgraph.Graph, saved []geo.Point) {
		t.Helper()
		for i, n := range g.Nodes {
			if *n.TopLeft != saved[i] {
				t.Fatalf("node %d moved from %v to %v", n.ID, saved[i], *n.TopLeft)
			}
		}
	}

	t.Run("non_cylinder_noop", func(t *testing.T) {
		g, root, saved := makeFixture(shape.SQUARE_TYPE, geo.NONE, false)
		if err := compactCylinderTableStar(context.Background(), g, root, nil); err != nil {
			t.Fatal(err)
		}
		assertUnchanged(t, g, saved)
	})

	t.Run("explicit_direction_noop", func(t *testing.T) {
		g, root, saved := makeFixture(shape.CYLINDER_TYPE, geo.Right, false)
		if err := compactCylinderTableStar(context.Background(), g, root, nil); err != nil {
			t.Fatal(err)
		}
		assertUnchanged(t, g, saved)
	})

	t.Run("triangle_non_star_noop", func(t *testing.T) {
		g, root, saved := makeFixture(shape.CYLINDER_TYPE, geo.NONE, true)
		if err := compactCylinderTableStar(context.Background(), g, root, nil); err != nil {
			t.Fatal(err)
		}
		assertUnchanged(t, g, saved)
	})

	t.Run("obstacles_noop", func(t *testing.T) {
		g, root, saved := makeFixture(shape.CYLINDER_TYPE, geo.NONE, false)
		obs := []geo.Box{{TopLeft: geo.NewPoint(1000, 0), Width: 100, Height: 100}}
		if err := compactCylinderTableStar(context.Background(), g, root, obs); err != nil {
			t.Fatal(err)
		}
		assertUnchanged(t, g, saved)
	})

	t.Run("canceled_context_restores", func(t *testing.T) {
		g, root, saved := makeFixture(shape.CYLINDER_TYPE, geo.NONE, false)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := compactCylinderTableStar(ctx, g, root, nil); err == nil {
			t.Fatal("expected cancellation error")
		}
		assertUnchanged(t, g, saved)
	})
}

func TestOrientContainerInteriorsHorizontally(t *testing.T) {
	buildTwoCylinders := func(directedInternal bool) (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		leftCyl := layoutgraph.NewNode(1, 580, 460)
		leftCyl.SetShape(shape.CYLINDER_TYPE)
		leftCyl.SetContainer(true)
		leftCyl.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, leftCyl)

		rightCyl := layoutgraph.NewNode(2, 580, 460)
		rightCyl.SetShape(shape.CYLINDER_TYPE)
		rightCyl.SetContainer(true)
		rightCyl.TopLeft = geo.NewPoint(720, 0)
		g.AddNewNodeToContainer(nil, rightCyl)

		// Both containers start with hub on the left and leaves on the right.
		lHub := newSQLTableNode(g, leftCyl, 10, 180, 140, 2)
		lHub.TopLeft = geo.NewPoint(60, 160)
		lLeaf := newSQLTableNode(g, leftCyl, 11, 160, 108, 2)
		lLeaf.TopLeft = geo.NewPoint(360, 96)
		lLeaf2 := newSQLTableNode(g, leftCyl, 12, 160, 108, 2)
		lLeaf2.TopLeft = geo.NewPoint(360, 256)
		connectCols(g, lHub, 0, lLeaf, 0, true)
		connectCols(g, lHub, 1, lLeaf2, 0, true)

		rHub := newSQLTableNode(g, rightCyl, 20, 180, 140, 2)
		rHub.TopLeft = geo.NewPoint(780, 160)
		rLeaf := newSQLTableNode(g, rightCyl, 21, 160, 108, 2)
		rLeaf.TopLeft = geo.NewPoint(1080, 96)
		rLeaf2 := newSQLTableNode(g, rightCyl, 22, 160, 108, 2)
		rLeaf2.TopLeft = geo.NewPoint(1080, 256)
		e1 := connectCols(g, rHub, 0, rLeaf, 0, false)
		e2 := connectCols(g, rHub, 1, rLeaf2, 0, false)
		if directedInternal {
			e1.TargetArrowhead = layoutgraph.TriangleArrowhead
			e2.TargetArrowhead = layoutgraph.TriangleArrowhead
		}

		// Cross-container link between leftCyl's leaf and rightCyl's leaf.
		connectCols(g, lLeaf, 1, rLeaf, 1, true)
		g.ComputeCellSize()
		return g, leftCyl, rightCyl, lLeaf, rLeaf
	}

	t.Run("mirrors_undirected_right_cylinder_so_linked_tables_face_each_other", func(t *testing.T) {
		g, leftCyl, rightCyl, lLeaf, rLeaf := buildTwoCylinders(false)
		origRightBox := *rightCyl.TopLeft
		origLeftLeafX := lLeaf.TopLeft.X
		beforeDist := math.Abs(rLeaf.Center().X - lLeaf.Center().X)

		if err := orientContainerInteriorsHorizontally(context.Background(), g, nil); err != nil {
			t.Fatal(err)
		}
		if *rightCyl.TopLeft != origRightBox || rightCyl.Width != 580 || rightCyl.Height != 460 {
			t.Fatalf("right container outer box changed: tl=%v size=%.0fx%.0f", rightCyl.TopLeft, rightCyl.Width, rightCyl.Height)
		}
		if lLeaf.TopLeft.X != origLeftLeafX {
			t.Fatalf("left cylinder was already facing right and should not have mirrored: x=%v want %v", lLeaf.TopLeft.X, origLeftLeafX)
		}
		_ = leftCyl
		afterDist := math.Abs(rLeaf.Center().X - lLeaf.Center().X)
		if !(afterDist+100 < beforeDist) {
			t.Fatalf("expected right cylinder mirror to move linked leaf closer: before=%v after=%v", beforeDist, afterDist)
		}
	})

	t.Run("preserves_container_with_directed_horizontal_internal_flow", func(t *testing.T) {
		g, _, _, _, rLeaf := buildTwoCylinders(true)
		origX := rLeaf.TopLeft.X
		if err := orientContainerInteriorsHorizontally(context.Background(), g, nil); err != nil {
			t.Fatal(err)
		}
		if rLeaf.TopLeft.X != origX {
			t.Fatalf("container with directed horizontal internal flow must not mirror: x=%v want %v", rLeaf.TopLeft.X, origX)
		}
	})

	t.Run("nested_root_ignores_out_of_scope_peer_in_unrelated_frame", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		outerA := layoutgraph.NewNode(1, 1200, 500)
		outerA.SetContainer(true)
		outerA.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, outerA)

		outerB := layoutgraph.NewNode(2, 500, 500)
		outerB.SetContainer(true)
		outerB.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, outerB)

		// Foreign peer inside outerB at local X=10 (unrelated coordinate frame).
		foreign := newSQLTableNode(g, outerB, 3, 120, 100, 2)
		foreign.TopLeft = geo.NewPoint(10, 100)

		// Two sub-cylinders inside outerA.
		subLeft := layoutgraph.NewNode(4, 560, 420)
		subLeft.SetShape(shape.CYLINDER_TYPE)
		subLeft.SetContainer(true)
		subLeft.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(outerA, subLeft)

		subRight := layoutgraph.NewNode(5, 560, 420)
		subRight.SetShape(shape.CYLINDER_TYPE)
		subRight.SetContainer(true)
		subRight.TopLeft = geo.NewPoint(640, 0)
		g.AddNewNodeToContainer(outerA, subRight)

		// subRight has hub left, leaf right; ONLY external edge goes to foreign (outside outerA).
		rHub := newSQLTableNode(g, subRight, 6, 180, 140, 2)
		rHub.TopLeft = geo.NewPoint(700, 140)
		rLeaf := newSQLTableNode(g, subRight, 7, 160, 108, 2)
		rLeaf.TopLeft = geo.NewPoint(1000, 140)
		connectCols(g, rHub, 0, rLeaf, 0, true)
		connectCols(g, rLeaf, 1, foreign, 0, true)
		g.ComputeCellSize()

		origLeafX := rLeaf.TopLeft.X
		if err := orientContainerInteriorsHorizontally(context.Background(), g, outerA); err != nil {
			t.Fatal(err)
		}
		if rLeaf.TopLeft.X != origLeafX {
			t.Fatalf("nested root=%d must ignore external peer outside root's frame: rLeaf.X=%v want %v", outerA.ID, rLeaf.TopLeft.X, origLeafX)
		}
	})
}

func TestIsCompactCylinderTableStarNodePreventsTransposeWidening(t *testing.T) {
	g := layoutgraph.NewGraph()
	cyl := layoutgraph.NewNode(1, 620, 500)
	cyl.SetShape(shape.CYLINDER_TYPE)
	cyl.SetContainer(true)
	cyl.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, cyl)

	prod := newSQLTableNode(g, cyl, 2, 145, 144, 3)
	prod.TopLeft = geo.NewPoint(78, 108)
	wh := newSQLTableNode(g, cyl, 3, 163, 108, 2)
	wh.TopLeft = geo.NewPoint(60, 312)
	stock := newSQLTableNode(g, cyl, 4, 216, 180, 4)
	stock.TopLeft = geo.NewPoint(343, 174)
	connectCols(g, stock, 0, prod, 2, false)
	connectCols(g, stock, 1, wh, 0, false)
	g.ComputeCellSize()

	for _, n := range []*layoutgraph.Node{prod, wh, stock} {
		if !isCompactCylinderTableStarNode(g, n) {
			t.Fatalf("expected isCompactCylinderTableStarNode=true for node %d", n.ID)
		}
	}

	if err := TransposeAll(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	if !(wh.TopLeft.X+wh.Width <= stock.TopLeft.X) {
		t.Fatalf("TransposeAll widened cylinder star by rotating leaf past hub: wh=%v stock=%v", wh.TopLeft, stock.TopLeft)
	}
}
