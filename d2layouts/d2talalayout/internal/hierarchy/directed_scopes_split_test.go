package hierarchy

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestPlaceDirectedScopesSplitsMultiRankCyclicContainer(t *testing.T) {
	t.Parallel()

	buildSyntheticCycle := func(dir geo.Orientation) (g *layoutgraph.Graph, box, p1, p2, extB, extC *layoutgraph.Node) {
		g = layoutgraph.NewGraph()
		g.Directions[nil] = dir

		// Use a non-zero initial origin (200, 300) so refitting tests that
		// scratch.Shape is rebound to scratch.Box rather than aliasing box.Box.
		box = layoutgraph.NewNode(1, 220, 260)
		box.TopLeft = geo.NewPoint(200, 300)
		p1 = layoutgraph.NewNode(2, 80, 50)
		p1.TopLeft = geo.NewPoint(260, 360)
		p2 = layoutgraph.NewNode(3, 80, 50)
		p2.TopLeft = geo.NewPoint(260, 450)

		extB = layoutgraph.NewNode(4, 80, 50)
		extB.TopLeft = geo.NewPoint(500, 360)
		extC = layoutgraph.NewNode(5, 80, 50)
		extC.TopLeft = geo.NewPoint(660, 360)

		g.AddNewNodeToContainer(nil, box)
		g.AddNewNodeToContainer(box, p1)
		g.AddNewNodeToContainer(box, p2)
		g.AddNewNodeToContainer(nil, extB)
		g.AddNewNodeToContainer(nil, extC)

		// Acyclic path p1 -> extB -> extC -> p2 becomes a synthetic 3-cycle
		// box -> extB -> extC -> box under rigid single-proxy contraction.
		addDirectedEdge(g, p1, extB)
		addDirectedEdge(g, extB, extC)
		addDirectedEdge(g, extC, p2)
		return g, box, p1, p2, extB, extC
	}

	t.Run("splits-disconnected-subcomponents-on-isolated-lane-horizontal", func(t *testing.T) {
		g, box, p1, p2, extB, extC := buildSyntheticCycle(geo.Right)
		decl := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4}
		var split bool
		changed, err := PlaceDirectedScopes(t.Context(), g, decl, nil, DirectedScopeOptions{
			SplitCyclicContainers: true,
			AlignEndpoints:        true,
			AlternativeUsed:       &split,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !split {
			t.Fatal("split placement would be discarded as a duplicate rigid trial")
		}
		if !changed {
			t.Fatal("expected split placement to succeed")
		}
		// Strictly left-to-right flow across all 4 endpoints.
		if !(p1.TopLeft.X+p1.Width <= extB.TopLeft.X &&
			extB.TopLeft.X+extB.Width <= extC.TopLeft.X &&
			extC.TopLeft.X+extC.Width <= p2.TopLeft.X) {
			t.Fatalf("expected strictly rightward endpoint flow p1 < extB < extC < p2, got p1=[%.0f..%.0f] extB=[%.0f..%.0f] extC=[%.0f..%.0f] p2=[%.0f..%.0f]",
				p1.TopLeft.X, p1.TopLeft.X+p1.Width,
				extB.TopLeft.X, extB.TopLeft.X+extB.Width,
				extC.TopLeft.X, extC.TopLeft.X+extC.Width,
				p2.TopLeft.X, p2.TopLeft.X+p2.Width)
		}
		// Both p1 and p2 must be fully contained inside refitted box.
		for name, child := range map[string]*layoutgraph.Node{"p1": p1, "p2": p2} {
			if child.TopLeft.X < box.TopLeft.X ||
				child.TopLeft.Y < box.TopLeft.Y ||
				child.TopLeft.X+child.Width > box.TopLeft.X+box.Width ||
				child.TopLeft.Y+child.Height > box.TopLeft.Y+box.Height {
				t.Fatalf("refitted box [%.0f..%.0f, %.0f..%.0f] failed to contain %s [%.0f..%.0f, %.0f..%.0f]",
					box.TopLeft.X, box.TopLeft.X+box.Width, box.TopLeft.Y, box.TopLeft.Y+box.Height,
					name, child.TopLeft.X, child.TopLeft.X+child.Width, child.TopLeft.Y, child.TopLeft.Y+child.Height)
			}
		}
		// Refitted box must NOT overlap external intermediate nodes extB or extC.
		for name, ext := range map[string]*layoutgraph.Node{"extB": extB, "extC": extC} {
			if nodesOverlapWithGap(box, ext, layoutgraph.NodeGap) {
				t.Fatalf("refitted box [%.0f..%.0f, %.0f..%.0f] overlaps %s [%.0f..%.0f, %.0f..%.0f]",
					box.TopLeft.X, box.TopLeft.X+box.Width, box.TopLeft.Y, box.TopLeft.Y+box.Height,
					name, ext.TopLeft.X, ext.TopLeft.X+ext.Width, ext.TopLeft.Y, ext.TopLeft.Y+ext.Height)
			}
		}
	})

	t.Run("splits-disconnected-subcomponents-on-isolated-lane-vertical", func(t *testing.T) {
		g, box, p1, p2, extB, extC := buildSyntheticCycle(geo.Bottom)
		decl := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2, 4: 3, 5: 4}
		changed, err := PlaceDirectedScopes(t.Context(), g, decl, nil, DirectedScopeOptions{
			SplitCyclicContainers: true,
			AlignEndpoints:        true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatal("expected vertical split placement to succeed")
		}
		// Strictly top-to-bottom flow across all 4 endpoints.
		if !(p1.TopLeft.Y+p1.Height <= extB.TopLeft.Y &&
			extB.TopLeft.Y+extB.Height <= extC.TopLeft.Y &&
			extC.TopLeft.Y+extC.Height <= p2.TopLeft.Y) {
			t.Fatalf("expected strictly downward endpoint flow p1 < extB < extC < p2, got p1=[%.0f..%.0f] extB=[%.0f..%.0f] extC=[%.0f..%.0f] p2=[%.0f..%.0f]",
				p1.TopLeft.Y, p1.TopLeft.Y+p1.Height,
				extB.TopLeft.Y, extB.TopLeft.Y+extB.Height,
				extC.TopLeft.Y, extC.TopLeft.Y+extC.Height,
				p2.TopLeft.Y, p2.TopLeft.Y+p2.Height)
		}
		for name, child := range map[string]*layoutgraph.Node{"p1": p1, "p2": p2} {
			if child.TopLeft.X < box.TopLeft.X ||
				child.TopLeft.Y < box.TopLeft.Y ||
				child.TopLeft.X+child.Width > box.TopLeft.X+box.Width ||
				child.TopLeft.Y+child.Height > box.TopLeft.Y+box.Height {
				t.Fatalf("refitted box [%.0f..%.0f, %.0f..%.0f] failed to contain %s [%.0f..%.0f, %.0f..%.0f]",
					box.TopLeft.X, box.TopLeft.X+box.Width, box.TopLeft.Y, box.TopLeft.Y+box.Height,
					name, child.TopLeft.X, child.TopLeft.X+child.Width, child.TopLeft.Y, child.TopLeft.Y+child.Height)
			}
		}
		for name, ext := range map[string]*layoutgraph.Node{"extB": extB, "extC": extC} {
			if nodesOverlapWithGap(box, ext, layoutgraph.NodeGap) {
				t.Fatalf("refitted vertical box overlaps %s", name)
			}
		}
	})

	t.Run("negative-controls-do-not-split", func(t *testing.T) {
		// 1. Internal edge connecting p1 and p2 makes container interior connected -> must stay rigid.
		gConn, boxC, p1C, p2C, _, _ := buildSyntheticCycle(geo.Right)
		addDirectedEdge(gConn, p1C, p2C)
		origW := boxC.Width
		if _, err := PlaceDirectedScopes(t.Context(), gConn, nil, nil, DirectedScopeOptions{SplitCyclicContainers: true}); err != nil {
			t.Fatal(err)
		}
		if boxC.Width != origW {
			t.Fatalf("internally connected container unexpectedly split/resized: width %.0f -> %.0f", origW, boxC.Width)
		}

		// 2. FixedSize and DesiredWidth containers must not split.
		gFix, boxF, _, _, _, _ := buildSyntheticCycle(geo.Right)
		origWF := boxF.Width
		if _, err := PlaceDirectedScopes(t.Context(), gFix, nil, nil, DirectedScopeOptions{
			SplitCyclicContainers: true,
			FixedSize:             map[layoutgraph.EntityID]bool{boxF.ID: true},
		}); err != nil {
			t.Fatal(err)
		}
		if boxF.Width != origWF {
			t.Fatalf("FixedSize container unexpectedly split/resized: width %.0f -> %.0f", origWF, boxF.Width)
		}

		gDes, boxD, p1D, p2D, _, _ := buildSyntheticCycle(geo.Right)
		dw := 220.0
		boxD.DesiredWidth = &dw
		if _, err := PlaceDirectedScopes(t.Context(), gDes, nil, nil, DirectedScopeOptions{SplitCyclicContainers: true}); err != nil {
			t.Fatal(err)
		}
		if p1D.TopLeft.X != p2D.TopLeft.X {
			t.Fatalf("DesiredWidth container unexpectedly split across ranks: p1.X=%.0f p2.X=%.0f", p1D.TopLeft.X, p2D.TopLeft.X)
		}

		// 3. Direct container-boundary edge box -> extB must prevent splitting.
		gBound, boxB, p1B, p2B, extB, _ := buildSyntheticCycle(geo.Right)
		addDirectedEdge(gBound, boxB, extB)
		if _, err := PlaceDirectedScopes(t.Context(), gBound, nil, nil, DirectedScopeOptions{SplitCyclicContainers: true}); err != nil {
			t.Fatal(err)
		}
		if p1B.TopLeft.X != p2B.TopLeft.X {
			t.Fatalf("container with direct boundary edge unexpectedly split p1/p2 across ranks: p1.X=%.0f p2.X=%.0f", p1B.TopLeft.X, p2B.TopLeft.X)
		}

		// 4. 2-node feedback pair box <-> extB (SCC size 2 < 3) must stay rigid.
		gTwo := layoutgraph.NewGraph()
		gTwo.Directions[nil] = geo.Right
		box2 := layoutgraph.NewNode(1, 220, 260)
		box2.TopLeft = geo.NewPoint(0, 0)
		a1 := layoutgraph.NewNode(2, 80, 50)
		a1.TopLeft = geo.NewPoint(60, 60)
		a2 := layoutgraph.NewNode(3, 80, 50)
		a2.TopLeft = geo.NewPoint(60, 150)
		peer := layoutgraph.NewNode(4, 80, 50)
		peer.TopLeft = geo.NewPoint(300, 60)
		gTwo.AddNewNodeToContainer(nil, box2)
		gTwo.AddNewNodeToContainer(box2, a1)
		gTwo.AddNewNodeToContainer(box2, a2)
		gTwo.AddNewNodeToContainer(nil, peer)
		addDirectedEdge(gTwo, a1, peer)
		addDirectedEdge(gTwo, peer, a2)
		if _, err := PlaceDirectedScopes(t.Context(), gTwo, nil, nil, DirectedScopeOptions{SplitCyclicContainers: true}); err != nil {
			t.Fatal(err)
		}
		if a1.TopLeft.X != a2.TopLeft.X {
			t.Fatalf("2-node feedback cycle unexpectedly split a1/a2 across ranks: a1.X=%.0f a2.X=%.0f", a1.TopLeft.X, a2.TopLeft.X)
		}
	})
}
