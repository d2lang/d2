package hierarchy

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func assertKidsEnclosedAndDisjoint(t *testing.T, container *layoutgraph.Node, kids []*layoutgraph.Node) {
	t.Helper()
	for i, a := range kids {
		if a.TopLeft.X < container.TopLeft.X-0.5 || a.TopLeft.Y < container.TopLeft.Y-0.5 ||
			a.TopLeft.X+a.Width > container.TopLeft.X+container.Width+0.5 ||
			a.TopLeft.Y+a.Height > container.TopLeft.Y+container.Height+0.5 {
			t.Fatalf("child %d (%v %.0fx%.0f) escaped container (%v %.0fx%.0f)",
				a.ID, a.TopLeft, a.Width, a.Height, container.TopLeft, container.Width, container.Height)
		}
		for j := i + 1; j < len(kids); j++ {
			b := kids[j]
			if a.TopLeft.X < b.TopLeft.X+b.Width-0.5 && b.TopLeft.X < a.TopLeft.X+a.Width-0.5 &&
				a.TopLeft.Y < b.TopLeft.Y+b.Height-0.5 && b.TopLeft.Y < a.TopLeft.Y+a.Height-0.5 {
				t.Fatalf("children %d (%v %.0fx%.0f) and %d (%v %.0fx%.0f) overlap",
					a.ID, a.TopLeft, a.Width, a.Height, b.ID, b.TopLeft, b.Width, b.Height)
			}
		}
	}
}

func TestPlaceDirectedScopesPacksHybridDirectedBankAcrossDirections(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  geo.Orientation
	}{
		{"down", geo.Bottom},
		{"up", geo.Top},
		{"right", geo.Right},
		{"left", geo.Left},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = tc.dir

			elem := layoutgraph.NewNode(1, 500, 500)
			elem.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, elem)

			mat := layoutgraph.NewNode(2, 120, 60)
			shaft := layoutgraph.NewNode(3, 120, 60)
			disk := layoutgraph.NewNode(4, 120, 60)
			bearing := layoutgraph.NewNode(5, 120, 60)
			seal := layoutgraph.NewNode(6, 120, 60)
			// Deliberately scramble initial positions inside elem.
			mat.TopLeft = geo.NewPoint(350, 350)
			shaft.TopLeft = geo.NewPoint(40, 40)
			disk.TopLeft = geo.NewPoint(40, 150)
			bearing.TopLeft = geo.NewPoint(200, 260)
			seal.TopLeft = geo.NewPoint(200, 40)
			kids := []*layoutgraph.Node{mat, shaft, disk, bearing, seal}
			for _, n := range kids {
				g.AddNewNodeToContainer(elem, n)
			}

			rotor := layoutgraph.NewNode(7, 120, 60)
			rotor.TopLeft = geo.NewPoint(600, 600)
			g.AddNewNodeToContainer(nil, rotor)

			g.Connect(mat, shaft).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(mat, disk).TargetArrowhead = layoutgraph.TriangleArrowhead
			for _, n := range []*layoutgraph.Node{shaft, disk, bearing, seal} {
				g.Connect(n, rotor).TargetArrowhead = layoutgraph.TriangleArrowhead
			}

			declOrder := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4, 6: 5, 7: 6}
			measured := map[layoutgraph.EntityID]*layoutgraph.Node{
				7: layoutgraph.NewNode(7, 120, 60),
			}
			changed, err := PlaceDirectedScopes(t.Context(), g, declOrder, nil, DirectedScopeOptions{
				EnableFacePorts: true,
				Measured:        measured,
			})
			if err != nil {
				t.Fatalf("PlaceDirectedScopes error: %v", err)
			}
			if !changed {
				t.Fatalf("expected PlaceDirectedScopes to place hybrid directed bank")
			}
			assertKidsEnclosedAndDisjoint(t, elem, kids)

			exits := []*layoutgraph.Node{shaft, disk, bearing, seal}
			switch tc.dir {
			case geo.Bottom:
				for _, n := range exits {
					if !(mat.TopLeft.Y+mat.Height < n.TopLeft.Y) {
						t.Fatalf("down: expected mat (%v) above exit %d (%v)", mat.TopLeft, n.ID, n.TopLeft)
					}
					if math.Abs(n.TopLeft.Y-shaft.TopLeft.Y) > 1 {
						t.Fatalf("down: exit %d Y=%.1f not aligned with shaft Y=%.1f", n.ID, n.TopLeft.Y, shaft.TopLeft.Y)
					}
				}
				if rotor.Width <= 120 {
					t.Fatalf("down: expected rotor to stretch horizontally for 4 cross-container inputs, got width=%.1f", rotor.Width)
				}
			case geo.Top:
				for _, n := range exits {
					if !(n.TopLeft.Y+n.Height < mat.TopLeft.Y) {
						t.Fatalf("up: expected exit %d (%v) above mat (%v)", n.ID, n.TopLeft, mat.TopLeft)
					}
					if math.Abs(n.TopLeft.Y-shaft.TopLeft.Y) > 1 {
						t.Fatalf("up: exit %d Y=%.1f not aligned with shaft Y=%.1f", n.ID, n.TopLeft.Y, shaft.TopLeft.Y)
					}
				}
				if rotor.Width <= 120 {
					t.Fatalf("up: expected rotor to stretch horizontally for 4 cross-container inputs, got width=%.1f", rotor.Width)
				}
			case geo.Right:
				for _, n := range exits {
					if !(mat.TopLeft.X+mat.Width < n.TopLeft.X) {
						t.Fatalf("right: expected mat (%v) left of exit %d (%v)", mat.TopLeft, n.ID, n.TopLeft)
					}
					if math.Abs(n.TopLeft.X-shaft.TopLeft.X) > 1 {
						t.Fatalf("right: exit %d X=%.1f not aligned with shaft X=%.1f", n.ID, n.TopLeft.X, shaft.TopLeft.X)
					}
				}
				if rotor.Height <= 60 {
					t.Fatalf("right: expected rotor to stretch vertically for 4 cross-container inputs, got height=%.1f", rotor.Height)
				}
			case geo.Left:
				for _, n := range exits {
					if !(n.TopLeft.X+n.Width < mat.TopLeft.X) {
						t.Fatalf("left: expected exit %d (%v) left of mat (%v)", n.ID, n.TopLeft, mat.TopLeft)
					}
					if math.Abs(n.TopLeft.X-shaft.TopLeft.X) > 1 {
						t.Fatalf("left: exit %d X=%.1f not aligned with shaft X=%.1f", n.ID, n.TopLeft.X, shaft.TopLeft.X)
					}
				}
				if rotor.Height <= 60 {
					t.Fatalf("left: expected rotor to stretch vertically for 4 cross-container inputs, got height=%.1f", rotor.Height)
				}
			}
		})
	}
}

func TestPlaceDirectedScopesClearsStaleChildHierarchiesOnRepackedBanks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dir       geo.Orientation
		sharedOld bool
	}{
		{"inner_hierarchy/up", geo.Top, false},
		{"inner_hierarchy/right", geo.Right, false},
		{"root_hierarchy/up", geo.Top, true},
		{"root_hierarchy/right", geo.Right, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = tc.dir

			elem := layoutgraph.NewNode(1, 500, 500)
			elem.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, elem)

			a := layoutgraph.NewNode(2, 100, 50)
			b := layoutgraph.NewNode(3, 100, 50)
			c := layoutgraph.NewNode(4, 100, 50)
			d := layoutgraph.NewNode(5, 100, 50)
			a.TopLeft = geo.NewPoint(10, 10)
			b.TopLeft = geo.NewPoint(10, 100)
			c.TopLeft = geo.NewPoint(150, 100)
			d.TopLeft = geo.NewPoint(290, 100)
			kids := []*layoutgraph.Node{a, b, c, d}
			for _, k := range kids {
				g.AddNewNodeToContainer(elem, k)
			}

			sink := layoutgraph.NewNode(6, 100, 50)
			sink.TopLeft = geo.NewPoint(100, 600)
			g.AddNewNodeToContainer(nil, sink)

			g.Connect(a, b).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(a, c).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(b, sink).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(c, sink).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(d, sink).TargetArrowhead = layoutgraph.TriangleArrowhead

			// Seed stale incumbent hierarchy metadata on children before PlaceDirectedScopes.
			staleH := layoutgraph.NewHierarchy()
			staleH.LevelCount = 3
			levels := map[*layoutgraph.Node]int{a: 0, b: 1, c: 1, d: 1}
			if tc.sharedOld {
				levels[elem] = 0
				levels[sink] = 2
				elem.Hierarchy = staleH
				sink.Hierarchy = staleH
			}
			staleH.ReplaceLevels(levels)
			for _, k := range kids {
				k.Hierarchy = staleH
			}

			changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{})
			if err != nil {
				t.Fatalf("PlaceDirectedScopes error: %v", err)
			}
			if !changed {
				t.Fatalf("expected PlaceDirectedScopes to repack hybrid bank")
			}
			for _, k := range kids {
				if k.Hierarchy != nil {
					t.Fatalf("%s: child %d retained stale Hierarchy pointer after repacking", tc.name, k.ID)
				}
				if _, stillIn := staleH.Levels()[k]; stillIn {
					t.Fatalf("%s: child %d remained in stale Hierarchy.Levels() after repacking", tc.name, k.ID)
				}
			}
		})
	}
}

func TestHybridDirectedBankRejectsSingleEntryExitCyclesUndirectedAndExplicitDirection(t *testing.T) {
	for _, kind := range []string{"single_entry_exit", "cycle", "undirected_internal", "local_direction"} {
		t.Run(kind, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = geo.Bottom

			src := layoutgraph.NewNode(10, 100, 50)
			src.TopLeft = geo.NewPoint(100, 0)
			g.AddNewNodeToContainer(nil, src)

			box := layoutgraph.NewNode(1, 400, 400)
			box.TopLeft = geo.NewPoint(0, 100)
			g.AddNewNodeToContainer(nil, box)
			if kind == "local_direction" {
				g.Directions[box] = geo.Right
			}

			a := layoutgraph.NewNode(2, 100, 50)
			b := layoutgraph.NewNode(3, 100, 50)
			c := layoutgraph.NewNode(4, 100, 50)
			a.TopLeft = geo.NewPoint(10, 110)
			b.TopLeft = geo.NewPoint(150, 300)
			c.TopLeft = geo.NewPoint(10, 300)
			for _, n := range []*layoutgraph.Node{a, b, c} {
				g.AddNewNodeToContainer(box, n)
			}

			dst := layoutgraph.NewNode(5, 100, 50)
			dst.TopLeft = geo.NewPoint(100, 600)
			g.AddNewNodeToContainer(nil, dst)

			switch kind {
			case "single_entry_exit":
				// 1-entry / 1-exit chain has no multi-leaf boundary bank; must be rejected.
				g.Connect(src, a).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(a, b).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(b, c).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(c, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
			case "cycle":
				g.Connect(a, b).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(b, a).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(b, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(c, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
			case "undirected_internal":
				g.Connect(a, b) // no arrowheads
				g.Connect(b, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(c, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
			case "local_direction":
				g.Connect(a, b).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(b, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
				g.Connect(c, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
			}

			guard, err := limits.NewWorkGuard(t.Context(), "test", limits.MaxEngineWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			placer := &directedScopePlacer{
				g:     g,
				guard: guard,
			}
			siblings := map[*layoutgraph.Node]bool{src: true, box: true, dst: true}
			ok, err := placer.packHybridDirectedBank(box, geo.Bottom, siblings)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ok {
				t.Fatalf("%s: expected packHybridDirectedBank to reject container", kind)
			}
		})
	}
}

func TestHybridDirectedBankLeadingUntargetedSiblingAndPureEntryAndLabels(t *testing.T) {
	// 1. Leading untargeted sibling on rank 0 must not drag a targeted parent off-center.
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	box := layoutgraph.NewNode(1, 600, 400)
	box.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, box)

	// Declaration order puts untargeted u0 first, then mat feeding {d, e} on the far right.
	u0 := layoutgraph.NewNode(2, 100, 50)
	mat := layoutgraph.NewNode(3, 100, 50)
	x0 := layoutgraph.NewNode(4, 120, 50)
	x1 := layoutgraph.NewNode(5, 120, 50)
	d := layoutgraph.NewNode(6, 120, 50)
	e := layoutgraph.NewNode(7, 120, 50)
	for _, k := range []*layoutgraph.Node{u0, mat, x0, x1, d, e} {
		k.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(box, k)
	}
	dst := layoutgraph.NewNode(8, 120, 50)
	dst.TopLeft = geo.NewPoint(0, 500)
	g.AddNewNodeToContainer(nil, dst)

	me1 := g.Connect(mat, d)
	me1.TargetArrowhead = layoutgraph.TriangleArrowhead
	me1.Label = &layoutgraph.Label{Width: 60, Height: 80} // > default 56px rankGap
	me2 := g.Connect(mat, e)
	me2.TargetArrowhead = layoutgraph.TriangleArrowhead
	me2.Label = &layoutgraph.Label{Width: math.NaN(), Height: math.Inf(1)} // non-finite guarded
	for _, ex := range []*layoutgraph.Node{x0, x1, d, e} {
		g.Connect(ex, dst).TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	guard, err := limits.NewWorkGuard(t.Context(), "test", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	placer := &directedScopePlacer{g: g, guard: guard}
	ok, err := placer.packHybridDirectedBank(box, geo.Bottom, map[*layoutgraph.Node]bool{box: true, dst: true})
	if err != nil || !ok {
		t.Fatalf("packHybridDirectedBank = (%v, %v), want (true, nil)", ok, err)
	}
	assertKidsEnclosedAndDisjoint(t, box, []*layoutgraph.Node{u0, mat, x0, x1, d, e})

	wantMatCenter := (d.Center().X + e.Center().X) / 2
	if math.Abs(mat.Center().X-wantMatCenter) > 5 {
		t.Fatalf("leading untargeted sibling dragged mat center to %.1f, want %.1f (over d/e)", mat.Center().X, wantMatCenter)
	}
	if gap := d.TopLeft.Y - (mat.TopLeft.Y + mat.Height); gap < 80+30 {
		t.Fatalf("expected internal edge label to expand rankGap >= 110, got %.1f", gap)
	}

	// 2. Pure-entry sink bank: 2 entry leaves feeding an internal downstream node.
	gEntry := layoutgraph.NewGraph()
	gEntry.Directions[nil] = geo.Bottom
	src := layoutgraph.NewNode(1, 120, 50)
	src.TopLeft = geo.NewPoint(0, 0)
	gEntry.AddNewNodeToContainer(nil, src)
	sinkBox := layoutgraph.NewNode(2, 400, 300)
	sinkBox.TopLeft = geo.NewPoint(0, 120)
	gEntry.AddNewNodeToContainer(nil, sinkBox)
	in1 := layoutgraph.NewNode(3, 100, 50)
	in2 := layoutgraph.NewNode(4, 100, 50)
	agg := layoutgraph.NewNode(5, 100, 50)
	for _, k := range []*layoutgraph.Node{in1, in2, agg} {
		k.TopLeft = geo.NewPoint(0, 130)
		gEntry.AddNewNodeToContainer(sinkBox, k)
	}
	gEntry.Connect(src, in1).TargetArrowhead = layoutgraph.TriangleArrowhead
	gEntry.Connect(src, in2).TargetArrowhead = layoutgraph.TriangleArrowhead
	gEntry.Connect(in1, agg).TargetArrowhead = layoutgraph.TriangleArrowhead
	gEntry.Connect(in2, agg).TargetArrowhead = layoutgraph.TriangleArrowhead

	placerEntry := &directedScopePlacer{g: gEntry, guard: guard}
	ok, err = placerEntry.packHybridDirectedBank(sinkBox, geo.Bottom, map[*layoutgraph.Node]bool{src: true, sinkBox: true})
	if err != nil || !ok {
		t.Fatalf("pure-entry packHybridDirectedBank = (%v, %v), want (true, nil)", ok, err)
	}
	if math.Abs(in1.TopLeft.Y-in2.TopLeft.Y) > 1 || !(in1.TopLeft.Y+in1.Height < agg.TopLeft.Y) {
		t.Fatalf("expected pure-entry leaves aligned above agg: in1=%v in2=%v agg=%v", in1.TopLeft, in2.TopLeft, agg.TopLeft)
	}
}

func TestHybridDirectedBankDoesNotReflectBackwardsUnderTopAndLeft(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  geo.Orientation
	}{
		{"up", geo.Top},
		{"left", geo.Left},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = tc.dir

			elem := layoutgraph.NewNode(1, 500, 500)
			elem.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, elem)

			mat := layoutgraph.NewNode(2, 100, 50)
			a := layoutgraph.NewNode(3, 100, 50)
			b := layoutgraph.NewNode(4, 100, 50)
			c := layoutgraph.NewNode(5, 100, 50)
			for _, k := range []*layoutgraph.Node{mat, a, b, c} {
				k.TopLeft = geo.NewPoint(10, 10)
				g.AddNewNodeToContainer(elem, k)
			}

			hub1 := layoutgraph.NewNode(6, 100, 50)
			hub2 := layoutgraph.NewNode(7, 100, 50)
			hub1.TopLeft = geo.NewPoint(0, 0)
			hub2.TopLeft = geo.NewPoint(200, 0)
			g.AddNewNodeToContainer(nil, hub1)
			g.AddNewNodeToContainer(nil, hub2)

			g.Connect(mat, a).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(mat, b).TargetArrowhead = layoutgraph.TriangleArrowhead
			// Crossed peer targets to provoke refineContainerInterfaces reflection trials.
			g.Connect(a, hub2).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(b, hub1).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(c, hub1).TargetArrowhead = layoutgraph.TriangleArrowhead
			g.Connect(hub1, hub2).TargetArrowhead = layoutgraph.TriangleArrowhead

			changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{AlignEndpoints: true})
			if err != nil || !changed {
				t.Fatalf("%s: PlaceDirectedScopes = (%v, %v), want (true, nil)", tc.name, changed, err)
			}
			if tc.dir == geo.Top && !(a.TopLeft.Y+a.Height < mat.TopLeft.Y) {
				t.Fatalf("up: refineContainerInterfaces flipped hybrid bank backwards (a=%v mat=%v)", a.TopLeft, mat.TopLeft)
			}
			if tc.dir == geo.Left && !(a.TopLeft.X+a.Width < mat.TopLeft.X) {
				t.Fatalf("left: refineContainerInterfaces flipped hybrid bank backwards (a=%v mat=%v)", a.TopLeft, mat.TopLeft)
			}
		})
	}
}

func TestDirectedStretchSupportsReversedSourceArrowheadCrossContainerEdges(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	upstream := layoutgraph.NewNode(1, 600, 200)
	upstream.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, upstream)

	leaves := make([]*layoutgraph.Node, 4)
	for i := range leaves {
		k := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 110, 50)
		k.TopLeft = geo.NewPoint(float64(20+i*140), 120)
		g.AddNewNodeToContainer(upstream, k)
		leaves[i] = k
	}

	hub := layoutgraph.NewNode(2, 100, 50)
	hub.TopLeft = geo.NewPoint(200, 320)
	g.AddNewNodeToContainer(nil, hub)

	// Reversed source-arrowhead edges: hub <- leaf (semantic flow: leaf -> hub).
	for _, k := range leaves {
		e := g.Connect(hub, k)
		e.SourceArrowhead = layoutgraph.TriangleArrowhead
	}

	measured := map[layoutgraph.EntityID]*layoutgraph.Node{
		2: layoutgraph.NewNode(2, 100, 50),
	}
	changed, err := PlaceDirectedScopes(t.Context(), g, nil, nil, DirectedScopeOptions{
		EnableFacePorts: true,
		Measured:        measured,
	})
	if err != nil || !changed {
		t.Fatalf("PlaceDirectedScopes = (%v, %v), want (true, nil)", changed, err)
	}
	if hub.Width <= 100 {
		t.Fatalf("expected hub to stretch for 4 reversed source-arrowhead cross-container inputs, got width=%.1f", hub.Width)
	}
}
