package hierarchy

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func addDirectedEdge(g *layoutgraph.Graph, from, to *layoutgraph.Node) *layoutgraph.Edge {
	e := g.Connect(from, to)
	e.SourceArrowhead = layoutgraph.NoArrowhead
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	return e
}

func TestDirectedChildGrowsAndPushesMovableSiblingsInUndirectedRoot(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	// Put the farther sibling FIRST in g.Containers[nil] to verify wave-ordered
	// propagation pushes outward without ping-ponging regardless of slice order.
	sibFar := layoutgraph.NewNode(1, 80, 60)
	sibFar.TopLeft = geo.NewPoint(340, 60)
	g.AddNewNodeToContainer(nil, sibFar)

	sibNear := layoutgraph.NewNode(2, 80, 60)
	sibNear.TopLeft = geo.NewPoint(240, 60)
	g.AddNewNodeToContainer(nil, sibNear)
	// Include an unplaced descendant inside sibNear to verify push translation
	// skips nil TopLeft descendants without panicking.
	unplacedDesc := layoutgraph.NewNode(20, 40, 30)
	g.AddNewNodeToContainer(sibNear, unplacedDesc)

	// Narrow vertical container with explicit direction: right whose 3-step chain
	// a -> b -> c grows much wider when layered horizontally.
	box := layoutgraph.NewNode(3, 220, 420)
	box.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, box)
	g.Directions[box] = geo.Right

	a := layoutgraph.NewNode(4, 100, 60)
	a.TopLeft = geo.NewPoint(60, 60)
	b := layoutgraph.NewNode(5, 100, 60)
	b.TopLeft = geo.NewPoint(60, 180)
	c := layoutgraph.NewNode(6, 100, 60)
	c.TopLeft = geo.NewPoint(60, 300)
	for _, n := range []*layoutgraph.Node{a, b, c} {
		g.AddNewNodeToContainer(box, n)
	}
	addDirectedEdge(g, a, b)
	addDirectedEdge(g, b, c)

	declOrder := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5}
	changed, err := PlaceDirectedScopes(t.Context(), g, declOrder, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected PlaceDirectedScopes to keep grown directed child by pushing movable siblings")
	}
	if !(a.TopLeft.X < b.TopLeft.X && b.TopLeft.X < c.TopLeft.X) {
		t.Fatalf("expected rightward chain a < b < c, got X=(%.0f, %.0f, %.0f)", a.TopLeft.X, b.TopLeft.X, c.TopLeft.X)
	}
	if !(box.TopLeft.X+box.Width+layoutgraph.NodeGap <= sibNear.TopLeft.X) {
		t.Fatalf("expected sibNear pushed right of box with gap %d: box=[%.0f..%.0f] sibNear.X=%.0f",
			layoutgraph.NodeGap, box.TopLeft.X, box.TopLeft.X+box.Width, sibNear.TopLeft.X)
	}
	if !(sibNear.TopLeft.X+sibNear.Width+layoutgraph.NodeGap <= sibFar.TopLeft.X) {
		t.Fatalf("expected sibFar pushed right of sibNear preserving order (gap %d): sibNear=[%.0f..%.0f] sibFar.X=%.0f",
			layoutgraph.NodeGap, sibNear.TopLeft.X, sibNear.TopLeft.X+sibNear.Width, sibFar.TopLeft.X)
	}
	siblings := []*layoutgraph.Node{box, sibNear, sibFar}
	for i := 0; i < len(siblings); i++ {
		for j := i + 1; j < len(siblings); j++ {
			if nodesOverlapWithGap(siblings[i], siblings[j], layoutgraph.NodeGap) {
				t.Fatalf("siblings %d and %d still overlap with NodeGap", siblings[i].ID, siblings[j].ID)
			}
		}
	}
}

func TestDirectedChildGrowsAndRefitsUndirectedParentContainer(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	outer := layoutgraph.NewNode(1, 460, 540)
	outer.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, outer)

	// Root sibling tightly packed 20px to the right of outer.
	rootSib := layoutgraph.NewNode(2, 80, 80)
	rootSib.TopLeft = geo.NewPoint(480, 120)
	g.AddNewNodeToContainer(nil, rootSib)

	// Inside undirected outer: directed container inner + movable sibling innerSib.
	inner := layoutgraph.NewNode(3, 220, 420)
	inner.TopLeft = geo.NewPoint(60, 60)
	g.AddNewNodeToContainer(outer, inner)
	g.Directions[inner] = geo.Right

	innerSib := layoutgraph.NewNode(4, 80, 60)
	innerSib.TopLeft = geo.NewPoint(300, 120)
	g.AddNewNodeToContainer(outer, innerSib)

	a := layoutgraph.NewNode(5, 100, 60)
	a.TopLeft = geo.NewPoint(120, 120)
	b := layoutgraph.NewNode(6, 100, 60)
	b.TopLeft = geo.NewPoint(120, 240)
	c := layoutgraph.NewNode(7, 100, 60)
	c.TopLeft = geo.NewPoint(120, 360)
	for _, n := range []*layoutgraph.Node{a, b, c} {
		g.AddNewNodeToContainer(inner, n)
	}
	addDirectedEdge(g, a, b)
	addDirectedEdge(g, b, c)

	declOrder := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5, 7: 6}
	changed, err := PlaceDirectedScopes(t.Context(), g, declOrder, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected recursive push + refit to preserve inner directed scope")
	}
	if !(a.TopLeft.X < b.TopLeft.X && b.TopLeft.X < c.TopLeft.X) {
		t.Fatalf("expected inner rightward chain a < b < c, got X=(%.0f, %.0f, %.0f)", a.TopLeft.X, b.TopLeft.X, c.TopLeft.X)
	}
	if nodesOverlapWithGap(inner, innerSib, layoutgraph.NodeGap) {
		t.Fatal("inner and innerSib overlap inside refitted outer container")
	}
	for name, child := range map[string]*layoutgraph.Node{"inner": inner, "innerSib": innerSib} {
		if child.TopLeft.X < outer.TopLeft.X ||
			child.TopLeft.Y < outer.TopLeft.Y ||
			child.TopLeft.X+child.Width > outer.TopLeft.X+outer.Width ||
			child.TopLeft.Y+child.Height > outer.TopLeft.Y+outer.Height {
			t.Fatalf("outer container [%.0f..%.0f, %.0f..%.0f] failed to enclose %s [%.0f..%.0f, %.0f..%.0f]",
				outer.TopLeft.X, outer.TopLeft.X+outer.Width, outer.TopLeft.Y, outer.TopLeft.Y+outer.Height,
				name, child.TopLeft.X, child.TopLeft.X+child.Width, child.TopLeft.Y, child.TopLeft.Y+child.Height)
		}
	}
	if nodesOverlapWithGap(outer, rootSib, layoutgraph.NodeGap) {
		t.Fatalf("refitted outer [%.0f..%.0f] overlaps rootSib [%.0f..%.0f]",
			outer.TopLeft.X, outer.TopLeft.X+outer.Width, rootSib.TopLeft.X, rootSib.TopLeft.X+rootSib.Width)
	}
}

func TestDirectedChildRespectsImmovableSiblings(t *testing.T) {
	t.Parallel()

	t.Run("shifts-grown-child-away-from-fixed-wall-on-one-side", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		box := layoutgraph.NewNode(1, 220, 420)
		box.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, box)
		g.Directions[box] = geo.Right

		fixedRight := layoutgraph.NewNode(2, 80, 200)
		fixedRight.TopLeft = geo.NewPoint(240, 0)
		fixedRight.FixedTopLeft = geo.NewPoint(240, 0)
		g.AddNewNodeToContainer(nil, fixedRight)

		a := layoutgraph.NewNode(3, 100, 60)
		a.TopLeft = geo.NewPoint(60, 60)
		b := layoutgraph.NewNode(4, 100, 60)
		b.TopLeft = geo.NewPoint(60, 180)
		c := layoutgraph.NewNode(5, 100, 60)
		c.TopLeft = geo.NewPoint(60, 300)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(box, n)
		}
		addDirectedEdge(g, a, b)
		addDirectedEdge(g, b, c)

		changed, err := PlaceDirectedScopes(t.Context(), g, map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4}, nil, DirectedScopeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatal("expected grown box to shift left away from fixedRight instead of rolling back")
		}
		if fixedRight.TopLeft.X != 240 || fixedRight.TopLeft.Y != 0 {
			t.Fatalf("fixed sibling moved to (%.0f, %.0f); must stay at (240, 0)", fixedRight.TopLeft.X, fixedRight.TopLeft.Y)
		}
		if nodesOverlapWithGap(box, fixedRight, layoutgraph.NodeGap) {
			t.Fatalf("box [%.0f..%.0f] overlaps fixedRight [%.0f..%.0f]",
				box.TopLeft.X, box.TopLeft.X+box.Width, fixedRight.TopLeft.X, fixedRight.TopLeft.X+fixedRight.Width)
		}
		if !(a.TopLeft.X < b.TopLeft.X && b.TopLeft.X < c.TopLeft.X) {
			t.Fatalf("expected rightward chain a < b < c, got X=(%.0f, %.0f, %.0f)", a.TopLeft.X, b.TopLeft.X, c.TopLeft.X)
		}
	})

	t.Run("rolls-back-cleanly-inside-fixed-parent", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(1, 360, 500)
		outer.TopLeft = geo.NewPoint(0, 0)
		outer.FixedTopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, outer)

		inner := layoutgraph.NewNode(2, 220, 420)
		inner.TopLeft = geo.NewPoint(60, 40)
		g.AddNewNodeToContainer(outer, inner)
		g.Directions[inner] = geo.Right

		a := layoutgraph.NewNode(3, 100, 60)
		a.TopLeft = geo.NewPoint(120, 100)
		b := layoutgraph.NewNode(4, 100, 60)
		b.TopLeft = geo.NewPoint(120, 220)
		c := layoutgraph.NewNode(5, 100, 60)
		c.TopLeft = geo.NewPoint(120, 340)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(inner, n)
		}
		addDirectedEdge(g, a, b)
		addDirectedEdge(g, b, c)

		changed, err := PlaceDirectedScopes(t.Context(), g, map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4}, nil, DirectedScopeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Fatal("expected growth inside unrefittable FixedTopLeft parent to roll back")
		}
		if inner.Width != 220 || inner.Height != 420 || a.TopLeft.X != 120 || b.TopLeft.X != 120 {
			t.Fatalf("expected full rollback inside fixed parent, got inner=%.0fx%.0f a.X=%.0f b.X=%.0f",
				inner.Width, inner.Height, a.TopLeft.X, b.TopLeft.X)
		}
	})

	t.Run("rolls-back-when-grown-child-is-authored-near-and-overlaps-fixed-sibling", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		box := layoutgraph.NewNode(1, 220, 420)
		box.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, box)
		g.Directions[box] = geo.Right

		fixedRight := layoutgraph.NewNode(2, 80, 200)
		fixedRight.TopLeft = geo.NewPoint(240, 0)
		fixedRight.FixedTopLeft = geo.NewPoint(240, 0)
		g.AddNewNodeToContainer(nil, fixedRight)

		a := layoutgraph.NewNode(3, 100, 60)
		a.TopLeft = geo.NewPoint(60, 60)
		b := layoutgraph.NewNode(4, 100, 60)
		b.TopLeft = geo.NewPoint(60, 180)
		c := layoutgraph.NewNode(5, 100, 60)
		c.TopLeft = geo.NewPoint(60, 300)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(box, n)
		}
		addDirectedEdge(g, a, b)
		addDirectedEdge(g, b, c)

		// Both box (authored near) and fixedRight (FixedTopLeft) are immovable,
		// so overlap cannot be resolved by pushing either one -> must roll back box.
		authoredNears := map[layoutgraph.EntityID]bool{box.ID: true}
		changed, err := PlaceDirectedScopes(t.Context(), g, map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4}, authoredNears, DirectedScopeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Fatal("expected immovable grown child overlapping fixed sibling to roll back")
		}
		if box.Width != 220 || box.Height != 420 || fixedRight.TopLeft.X != 240 {
			t.Fatalf("expected atomic rollback, got box=%.0fx%.0f fixedRight.X=%.0f", box.Width, box.Height, fixedRight.TopLeft.X)
		}
	})
}

func TestDirectedChildPushIgnoresUnrelatedPreExistingOverlap(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	// Two unrelated siblings far away that already overlap before PlaceDirectedScopes.
	u := layoutgraph.NewNode(10, 60, 60)
	u.TopLeft = geo.NewPoint(1000, 1000)
	u.FixedTopLeft = geo.NewPoint(1000, 1000)
	v := layoutgraph.NewNode(11, 60, 60)
	v.TopLeft = geo.NewPoint(1010, 1010)
	g.AddNewNodeToContainer(nil, u)
	g.AddNewNodeToContainer(nil, v)

	// Separate directed container that grows and pushes its own movable sibling.
	box := layoutgraph.NewNode(1, 220, 420)
	box.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, box)
	g.Directions[box] = geo.Right

	sib := layoutgraph.NewNode(2, 80, 60)
	sib.TopLeft = geo.NewPoint(240, 60)
	g.AddNewNodeToContainer(nil, sib)

	a := layoutgraph.NewNode(3, 100, 60)
	a.TopLeft = geo.NewPoint(60, 60)
	b := layoutgraph.NewNode(4, 100, 60)
	b.TopLeft = geo.NewPoint(60, 180)
	c := layoutgraph.NewNode(5, 100, 60)
	c.TopLeft = geo.NewPoint(60, 300)
	for _, n := range []*layoutgraph.Node{a, b, c} {
		g.AddNewNodeToContainer(box, n)
	}
	addDirectedEdge(g, a, b)
	addDirectedEdge(g, b, c)

	changed, err := PlaceDirectedScopes(t.Context(), g, map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 10: 5, 11: 6}, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected unrelated pre-existing overlap not to block directed child sibling push")
	}
	if u.TopLeft.X != 1000 || u.TopLeft.Y != 1000 || v.TopLeft.X != 1010 || v.TopLeft.Y != 1010 {
		t.Fatalf("unrelated pre-existing pair moved: u=(%.0f,%.0f) v=(%.0f,%.0f)", u.TopLeft.X, u.TopLeft.Y, v.TopLeft.X, v.TopLeft.Y)
	}
	if nodesOverlapWithGap(box, sib, layoutgraph.NodeGap) {
		t.Fatal("expected sib to be pushed clear of grown box")
	}
}

func TestDirectedChildPushPreservesSequenceClusterAndTreeSiblings(t *testing.T) {
	t.Parallel()

	t.Run("preserves-sequence-step-abutment", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		box := layoutgraph.NewNode(1, 220, 420)
		box.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, box)
		g.Directions[box] = geo.Right

		// Sequence steps intentionally overlap by wedge width and must not be
		// pushed apart by NodeGap.
		step1 := layoutgraph.NewNode(2, 100, 60)
		step1.TopLeft = geo.NewPoint(240, 60)
		step2 := layoutgraph.NewNode(3, 100, 60)
		step2.TopLeft = geo.NewPoint(325, 60)
		g.AddNewNodeToContainer(nil, step1)
		g.AddNewNodeToContainer(nil, step2)
		seqVessel := layoutgraph.NewNode(100, 185, 60)
		seq := &layoutgraph.Sequence{Vessel: seqVessel, Nodes: []*layoutgraph.Node{step1, step2}, Graph: g}
		g.Sequences[seqVessel] = seq
		step1.Sequence = seq
		step2.Sequence = seq

		a := layoutgraph.NewNode(4, 100, 60)
		a.TopLeft = geo.NewPoint(60, 60)
		b := layoutgraph.NewNode(5, 100, 60)
		b.TopLeft = geo.NewPoint(60, 180)
		c := layoutgraph.NewNode(6, 100, 60)
		c.TopLeft = geo.NewPoint(60, 300)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(box, n)
		}
		addDirectedEdge(g, a, b)
		addDirectedEdge(g, b, c)

		changed, err := PlaceDirectedScopes(t.Context(), g, map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5}, nil, DirectedScopeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatal("expected grown box to shift left away from immovable sequence without rolling back")
		}
		if step1.TopLeft.X != 240 || step1.TopLeft.Y != 60 || step2.TopLeft.X != 325 || step2.TopLeft.Y != 60 {
			t.Fatalf("sequence steps moved/separated: step1=(%.0f,%.0f) step2=(%.0f,%.0f)",
				step1.TopLeft.X, step1.TopLeft.Y, step2.TopLeft.X, step2.TopLeft.Y)
		}
		if nodesOverlapWithGap(box, step1, layoutgraph.NodeGap) {
			t.Fatalf("box [%.0f..%.0f] overlaps step1 [%.0f..%.0f]",
				box.TopLeft.X, box.TopLeft.X+box.Width, step1.TopLeft.X, step1.TopLeft.X+step1.Width)
		}
	})

	t.Run("does-not-split-undirected-cluster-or-tree-siblings", func(t *testing.T) {
		for _, kind := range []string{"cluster", "tree"} {
			t.Run(kind, func(t *testing.T) {
				g := layoutgraph.NewGraph()
				box := layoutgraph.NewNode(1, 220, 420)
				box.TopLeft = geo.NewPoint(0, 0)
				g.AddNewNodeToContainer(nil, box)
				g.Directions[box] = geo.Right

				member := layoutgraph.NewNode(2, 80, 60)
				member.TopLeft = geo.NewPoint(240, 60)
				g.AddNewNodeToContainer(nil, member)
				if kind == "cluster" {
					vessel := layoutgraph.NewNode(100, 80, 60)
					vessel.SetClusterVessel(true)
					cl := &layoutgraph.Cluster{Vessel: vessel, Nodes: []*layoutgraph.Node{member}, Graph: g}
					g.Clusters[vessel] = cl
					member.Cluster = cl
				} else {
					root := layoutgraph.NewNode(101, 80, 60)
					root.TopLeft = geo.NewPoint(360, 60)
					g.AddNewNodeToContainer(nil, root)
					e := g.Connect(root, member)
					childTree := &layoutgraph.Tree{Node: member, SentinelEdge: e}
					rootTree := &layoutgraph.Tree{Node: root, Children: []*layoutgraph.Tree{childTree}}
					childTree.Parent = rootTree
					g.Trees[root] = []*layoutgraph.Tree{rootTree}
					g.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{root: rootTree, member: childTree}
				}

				a := layoutgraph.NewNode(3, 100, 60)
				a.TopLeft = geo.NewPoint(60, 60)
				b := layoutgraph.NewNode(4, 100, 60)
				b.TopLeft = geo.NewPoint(60, 180)
				c := layoutgraph.NewNode(5, 100, 60)
				c.TopLeft = geo.NewPoint(60, 300)
				for _, n := range []*layoutgraph.Node{a, b, c} {
					g.AddNewNodeToContainer(box, n)
				}
				addDirectedEdge(g, a, b)
				addDirectedEdge(g, b, c)

				changed, err := PlaceDirectedScopes(t.Context(), g, map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4}, nil, DirectedScopeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if !changed {
					t.Fatalf("expected grown box to shift away from %s member", kind)
				}
				if member.TopLeft.X != 240 || member.TopLeft.Y != 60 {
					t.Fatalf("%s sibling moved to (%.0f, %.0f); must stay put", kind, member.TopLeft.X, member.TopLeft.Y)
				}
				if nodesOverlapWithGap(box, member, layoutgraph.NodeGap) {
					t.Fatalf("box overlaps %s sibling", kind)
				}
			})
		}
	})
}

func TestPushSiblingsForGrownIsOrderIndependentIn2D(t *testing.T) {
	t.Parallel()

	run := func(reverseOrder bool) geo.Point {
		g := layoutgraph.NewGraph()
		g1 := layoutgraph.NewNode(1, 180, 50)
		g1.TopLeft = geo.NewPoint(0, 120)
		g2 := layoutgraph.NewNode(2, 100, 180)
		g2.TopLeft = geo.NewPoint(200, 0)
		m := layoutgraph.NewNode(3, 180, 100)
		m.TopLeft = geo.NewPoint(120, 120)

		order := []*layoutgraph.Node{g1, g2, m}
		if reverseOrder {
			order = []*layoutgraph.Node{g2, g1, m}
		}
		for _, n := range order {
			g.AddNewNodeToContainer(nil, n)
		}

		guard, err := limits.NewWorkGuard(t.Context(), "test-push-2d", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		placer := &directedScopePlacer{g: g, guard: guard}
		grownSet := map[*layoutgraph.Node]bool{g1: true, g2: true}
		origRects := map[*layoutgraph.Node]effectiveRect{
			g1: {x0: 0, y0: 120, x1: 100, y1: 170},
			g2: {x0: 200, y0: 0, x1: 300, y1: 100},
			m:  {x0: 120, y0: 120, x1: 300, y1: 220},
		}
		immovable := map[*layoutgraph.Node]bool{}
		ok, err := placer.pushSiblingsForGrown(g.Containers[nil], grownSet, origRects, immovable)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatal("expected 2D push to succeed")
		}
		if nodesOverlapWithGap(g1, m, layoutgraph.NodeGap) || nodesOverlapWithGap(g2, m, layoutgraph.NodeGap) {
			t.Fatalf("pushed movable m=%v still overlaps grown siblings", *m.TopLeft)
		}
		return *m.TopLeft
	}

	p1 := run(false)
	p2 := run(true)
	if p1 != p2 {
		t.Fatalf("2D push depended on slice order: [g1,g2,m]->%v vs [g2,g1,m]->%v", p1, p2)
	}
}
