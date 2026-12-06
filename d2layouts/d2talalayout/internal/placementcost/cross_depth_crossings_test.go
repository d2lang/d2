package placementcost

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestGraphEdgeCrossingsCountsCrossDepthEdges(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	r1 := layoutgraph.NewNode(1, 20, 20)
	r1.TopLeft = geo.NewPoint(0, 0)
	r2 := layoutgraph.NewNode(2, 20, 20)
	r2.TopLeft = geo.NewPoint(0, 200)
	g.AddNewNodeToContainer(nil, r1)
	g.AddNewNodeToContainer(nil, r2)

	c1 := layoutgraph.NewNode(3, 240, 260)
	c1.TopLeft = geo.NewPoint(200, 0)
	g.AddNewNodeToContainer(nil, c1)

	a1 := layoutgraph.NewNode(4, 20, 20)
	a1.TopLeft = geo.NewPoint(220, 10)
	a2 := layoutgraph.NewNode(5, 20, 20)
	a2.TopLeft = geo.NewPoint(220, 190)
	g.AddNewNodeToContainer(c1, a1)
	g.AddNewNodeToContainer(c1, a2)

	c2 := layoutgraph.NewNode(6, 120, 100)
	c2.TopLeft = geo.NewPoint(300, 140)
	g.AddNewNodeToContainer(c1, c2)

	d1 := layoutgraph.NewNode(7, 20, 20)
	d1.TopLeft = geo.NewPoint(340, 180)
	g.AddNewNodeToContainer(c2, d1)

	// Two depth 0<->1 edges crossing each other in root/c1 space.
	g.Connect(r1, a2)
	g.Connect(r2, a1)

	got, err := GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("crossings for two crossing 0<->1 edges = %d; want 1", got)
	}

	// Add a depth 0<->2 edge r1 -> d1 crossing r2 -> a1.
	g.Connect(r1, d1)
	got, err = GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if got != 2 {
		t.Fatalf("crossings after adding crossing 0<->2 edge = %d; want 2", got)
	}

	// Add an edge (r2 -> d1) that genuinely crosses r1 -> a2 while visible,
	// then verify marking it invisible (and adding a self-loop) excludes it.
	inv := g.Connect(r2, d1)
	got, err = GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if got != 3 {
		t.Fatalf("crossings with visible r2->d1 = %d; want 3", got)
	}
	inv.IsInvisible = true
	g.Connect(r1, r1)
	got, err = GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if got != 2 {
		t.Fatalf("crossings after marking r2->d1 invisible and adding self-loop = %d; want 2", got)
	}
}

func TestGraphEdgeCrossingsIsolatesUnrelatedContainers(t *testing.T) {
	t.Parallel()

	makeFixture := func() (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		box := layoutgraph.NewNode(1, 200, 200)
		box.TopLeft = geo.NewPoint(100, 100)
		g.AddNewNodeToContainer(nil, box)

		c1 := layoutgraph.NewNode(2, 20, 20)
		c1.TopLeft = geo.NewPoint(120, 120)
		c2 := layoutgraph.NewNode(3, 20, 20)
		c2.TopLeft = geo.NewPoint(260, 260)
		g.AddNewNodeToContainer(box, c1)
		g.AddNewNodeToContainer(box, c2)

		left := layoutgraph.NewNode(4, 20, 20)
		left.TopLeft = geo.NewPoint(0, 190)
		right := layoutgraph.NewNode(5, 20, 20)
		right.TopLeft = geo.NewPoint(400, 190)
		g.AddNewNodeToContainer(nil, left)
		g.AddNewNodeToContainer(nil, right)
		return g, box, c1, c2, left, right
	}

	t.Run("external-chord-over-unrelated-container", func(t *testing.T) {
		g, _, c1, c2, left, right := makeFixture()
		g.Connect(c1, c2)
		g.Connect(left, right)
		got, err := GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if got != 0 {
			t.Fatalf("crossings = %d; want 0 (external chord routes around container)", got)
		}
	})

	t.Run("border-edge-isolated-from-interior", func(t *testing.T) {
		g, box, c1, c2, _, _ := makeFixture()
		c1.TopLeft = geo.NewPoint(120, 240)
		c2.TopLeft = geo.NewPoint(260, 240)
		bottom := layoutgraph.NewNode(6, 20, 20)
		bottom.TopLeft = geo.NewPoint(190, 380)
		g.AddNewNodeToContainer(nil, bottom)
		g.Connect(c1, c2)
		g.Connect(box, bottom)
		got, err := GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if got != 0 {
			t.Fatalf("crossings = %d; want 0 (outer border edge cannot cross interior edge)", got)
		}
	})

	t.Run("container-to-child-isolated-from-external", func(t *testing.T) {
		g, box, _, _, left, right := makeFixture()
		left.TopLeft = geo.NewPoint(0, 230)
		right.TopLeft = geo.NewPoint(400, 230)
		c3 := layoutgraph.NewNode(6, 20, 20)
		c3.TopLeft = geo.NewPoint(190, 270)
		g.AddNewNodeToContainer(box, c3)
		// box -> c3 stays inside box (scope = box); left -> right stays outside box.
		g.Connect(box, c3)
		g.Connect(left, right)
		got, err := GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if got != 0 {
			t.Fatalf("crossings = %d; want 0 (container-to-child edge stays inside container)", got)
		}
	})

	t.Run("entering-edge-crosses-interior", func(t *testing.T) {
		g, box, c1, c2, left, _ := makeFixture()
		c4 := layoutgraph.NewNode(6, 20, 20)
		c4.TopLeft = geo.NewPoint(260, 120)
		g.AddNewNodeToContainer(box, c4)
		g.Connect(c1, c2)
		g.Connect(left, c4)
		got, err := GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if got != 1 {
			t.Fatalf("crossings = %d; want 1 (cross-depth edge entering container crosses interior edge)", got)
		}
	})

	t.Run("nested-containers-both-scopes-non-nil", func(t *testing.T) {
		// Outer container A encloses inner container B (scope B ⊂ scope A).
		// An edge inside A that does not enter B (A -> a1) must not cross B's
		// interior edge (b1 -> b2), whereas A -> b3 enters B and does cross b1 -> b2.
		g := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(1, 300, 300)
		outer.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, outer)

		inner := layoutgraph.NewNode(2, 160, 160)
		inner.TopLeft = geo.NewPoint(70, 70)
		g.AddNewNodeToContainer(outer, inner)

		b1 := layoutgraph.NewNode(3, 20, 20)
		b1.TopLeft = geo.NewPoint(90, 90)
		b2 := layoutgraph.NewNode(4, 20, 20)
		b2.TopLeft = geo.NewPoint(190, 190)
		b3 := layoutgraph.NewNode(5, 20, 20)
		b3.TopLeft = geo.NewPoint(190, 90)
		g.AddNewNodeToContainer(inner, b1)
		g.AddNewNodeToContainer(inner, b2)
		g.AddNewNodeToContainer(inner, b3)

		a1 := layoutgraph.NewNode(6, 20, 20)
		a1.TopLeft = geo.NewPoint(10, 140)
		a2 := layoutgraph.NewNode(7, 20, 20)
		a2.TopLeft = geo.NewPoint(270, 140)
		g.AddNewNodeToContainer(outer, a1)
		g.AddNewNodeToContainer(outer, a2)

		g.Connect(b1, b2) // scope = inner
		g.Connect(a1, a2) // scope = outer (does not enter inner)
		got, err := GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if got != 0 {
			t.Fatalf("crossings for outer-scope chord over inner container = %d; want 0", got)
		}

		g.Connect(a1, b3) // scope = outer, enters inner -> crosses b1 -> b2
		got, err = GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if got != 1 {
			t.Fatalf("crossings after adding outer->inner edge = %d; want 1", got)
		}
	})
}

func TestEdgeLengthSessionMatchesCrossDepthAndScopedCrossings(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	g.RestoreRoutingCosts(layoutgraph.RoutingCostState{
		Turn:          100,
		NonCenterPort: 50,
		Crossing:      1000,
	})
	g.CellSize = 50

	box := layoutgraph.NewNode(1, 220, 220)
	box.TopLeft = geo.NewPoint(200, 0)
	g.AddNewNodeToContainer(nil, box)

	c1 := layoutgraph.NewNode(2, 20, 20)
	c1.TopLeft = geo.NewPoint(220, 20)
	c2 := layoutgraph.NewNode(3, 20, 20)
	c2.TopLeft = geo.NewPoint(220, 180)
	c3 := layoutgraph.NewNode(4, 20, 20)
	c3.TopLeft = geo.NewPoint(380, 180)
	for _, n := range []*layoutgraph.Node{c1, c2, c3} {
		g.AddNewNodeToContainer(box, n)
	}

	r1 := layoutgraph.NewNode(5, 20, 20)
	r1.TopLeft = geo.NewPoint(0, 20)
	r2 := layoutgraph.NewNode(6, 20, 20)
	r2.TopLeft = geo.NewPoint(0, 180)
	far := layoutgraph.NewNode(7, 20, 20)
	far.TopLeft = geo.NewPoint(500, 100)
	for _, n := range []*layoutgraph.Node{r1, r2, far} {
		g.AddNewNodeToContainer(nil, n)
	}

	g.Connect(r1, c2)  // depth 0<->1
	g.Connect(r2, c1)  // depth 0<->1 (crosses r1->c2)
	g.Connect(c1, c3)  // interior to box
	g.Connect(r2, far) // external chord over box (does not cross c1->c3, DOES cross r1->c2)
	g.Connect(box, c2) // container-to-descendant
	inv := g.Connect(r1, c3)
	inv.IsInvisible = true // invisible crossing edge must stay excluded on session path
	g.Connect(r1, r1)      // self-loop must stay excluded on session path

	opts := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	session := NewEdgeLengthSession(g, opts)
	defer session.Close()

	checkParity := func(step string, rebase bool) {
		t.Helper()
		var gotL float64
		var err error
		if rebase {
			gotL, err = session.EdgeLengthBase(ctx)
		} else {
			gotL, err = session.EdgeLength(ctx)
		}
		if err != nil {
			t.Fatalf("%s: session EdgeLength: %v", step, err)
		}
		if !session.baseOK {
			t.Fatalf("%s: session fell back to plain evaluation (baseOK == false)", step)
		}
		wantL, err := EdgeLength(ctx, g, opts)
		if err != nil {
			t.Fatalf("%s: plain EdgeLength: %v", step, err)
		}
		if math.Abs(gotL-wantL) > 1e-9 {
			t.Fatalf("%s: session EdgeLength = %.6f; want %.6f", step, gotL, wantL)
		}
		gotX, err := session.GraphEdgeCrossings(ctx)
		if err != nil {
			t.Fatalf("%s: session GraphEdgeCrossings: %v", step, err)
		}
		wantX, err := GraphEdgeCrossings(ctx, g)
		if err != nil {
			t.Fatalf("%s: plain GraphEdgeCrossings: %v", step, err)
		}
		if gotX != wantX {
			t.Fatalf("%s: session crossings = %d; want %d", step, gotX, wantX)
		}
	}

	checkParity("initial-base", true)

	// Swap r1 and r2 to untangle the cross-depth crossing.
	r1.TopLeft, r2.TopLeft = r2.TopLeft, r1.TopLeft
	checkParity("after-untangle", false)

	// Move c2 inside box to cross interior/container-to-child edges.
	c2.TopLeft = geo.NewPoint(380, 20)
	checkParity("after-interior-move", false)

	// Rebase and restore.
	checkParity("rebase-moved", true)
	r1.TopLeft, r2.TopLeft = r2.TopLeft, r1.TopLeft
	checkParity("after-restore", false)
}
