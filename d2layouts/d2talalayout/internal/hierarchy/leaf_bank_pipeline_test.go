package hierarchy

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func buildThreeStageLeafBankGraph() (
	g *layoutgraph.Graph,
	s0Wrap, s0Cyl, s1Square, s2Wrap, s2Cyl *layoutgraph.Node,
	l0, l1, l2 []*layoutgraph.Node,
) {
	g = layoutgraph.NewGraph()

	s0Wrap = layoutgraph.NewNode(1, 300, 400)
	s0Wrap.TopLeft = geo.NewPoint(0, 0)
	s0Cyl = layoutgraph.NewNode(2, 240, 320)
	s0Cyl.SetShape(shape.CYLINDER_TYPE)
	s0Cyl.TopLeft = geo.NewPoint(30, 40)

	s1Square = layoutgraph.NewNode(3, 300, 300)
	s1Square.SetShape(shape.REAL_SQUARE_TYPE)
	s1Square.TopLeft = geo.NewPoint(400, 0)

	s2Wrap = layoutgraph.NewNode(4, 300, 400)
	s2Wrap.TopLeft = geo.NewPoint(800, 0)
	s2Cyl = layoutgraph.NewNode(5, 240, 320)
	s2Cyl.SetShape(shape.CYLINDER_TYPE)
	s2Cyl.TopLeft = geo.NewPoint(830, 40)

	g.AddNewNodeToContainer(nil, s0Wrap)
	g.AddNewNodeToContainer(s0Wrap, s0Cyl)
	g.AddNewNodeToContainer(nil, s1Square)
	g.AddNewNodeToContainer(nil, s2Wrap)
	g.AddNewNodeToContainer(s2Wrap, s2Cyl)

	// Intentionally scramble initial Y positions across stages so ordinary
	// coordinates have maximum crossings.
	for i := 0; i < 3; i++ {
		n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 100, 50)
		n.TopLeft = geo.NewPoint(60, float64(60+i*80))
		g.AddNewNodeToContainer(s0Cyl, n)
		l0 = append(l0, n)
	}
	for i := 0; i < 3; i++ {
		n := layoutgraph.NewNode(layoutgraph.EntityID(20+i), 100, 50)
		// Reversed order in middle stage.
		n.TopLeft = geo.NewPoint(460, float64(220-i*80))
		g.AddNewNodeToContainer(s1Square, n)
		l1 = append(l1, n)
	}
	for i := 0; i < 3; i++ {
		n := layoutgraph.NewNode(layoutgraph.EntityID(30+i), 100, 50)
		n.TopLeft = geo.NewPoint(860, float64(60+i*80))
		g.AddNewNodeToContainer(s2Cyl, n)
		l2 = append(l2, n)
	}

	// Attach derived proximity nears and a derived cluster to verify detection
	// accepts them and PlaceLeafBankPipeline strips stale derived metadata.
	l1[0].Nears = map[*layoutgraph.Node]struct{}{l1[1]: {}}
	vessel := layoutgraph.NewNode(99, 100, 100)
	vessel.SetClusterVessel(true)
	cl := &layoutgraph.Cluster{Vessel: vessel, Nodes: []*layoutgraph.Node{l2[0], l2[1]}, Graph: g}
	g.Clusters[vessel] = cl
	l2[0].Cluster, l2[1].Cluster = cl, cl

	// Parallel pipelines: l0[i] -> l1[i] -> l2[i] (0 crossings when aligned).
	for i := 0; i < 3; i++ {
		addDirectedEdge(g, l0[i], l1[i])
		addDirectedEdge(g, l1[i], l2[i])
	}
	return g, s0Wrap, s0Cyl, s1Square, s2Wrap, s2Cyl, l0, l1, l2
}

func TestLeafBankPipelineJointOrderingAndContainment(t *testing.T) {
	t.Parallel()

	g, s0Wrap, s0Cyl, s1Square, s2Wrap, s2Cyl, l0, l1, l2 := buildThreeStageLeafBankGraph()
	if !HasLeafBankPipeline(g) {
		t.Fatal("expected 3-stage cylinder+square leaf-bank pipeline to be detected")
	}

	changed, err := PlaceLeafBankPipeline(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected PlaceLeafBankPipeline to place stages")
	}

	// Stages must flow left-to-right without overlap.
	if !(s0Wrap.TopLeft.X+s0Wrap.Width < s1Square.TopLeft.X && s1Square.TopLeft.X+s1Square.Width < s2Wrap.TopLeft.X) {
		t.Fatalf("expected left-to-right stage frames s0 < s1 < s2, got s0=[%.0f..%.0f] s1=[%.0f..%.0f] s2=[%.0f..%.0f]",
			s0Wrap.TopLeft.X, s0Wrap.TopLeft.X+s0Wrap.Width,
			s1Square.TopLeft.X, s1Square.TopLeft.X+s1Square.Width,
			s2Wrap.TopLeft.X, s2Wrap.TopLeft.X+s2Wrap.Width)
	}

	// REAL_SQUARE_TYPE container must preserve 1:1 aspect ratio.
	if s1Square.Width != s1Square.Height {
		t.Fatalf("square stage lost 1:1 aspect ratio: %.0fx%.0f", s1Square.Width, s1Square.Height)
	}

	// Zero cross-stage inversions across both corridors.
	for i := 0; i < 3; i++ {
		for j := i + 1; j < 3; j++ {
			if (l0[i].TopLeft.Y < l0[j].TopLeft.Y) != (l1[i].TopLeft.Y < l1[j].TopLeft.Y) {
				t.Fatalf("corridor 0->1 inversion between pair (%d,%d): l0=(%.0f,%.0f) l1=(%.0f,%.0f)",
					i, j, l0[i].TopLeft.Y, l0[j].TopLeft.Y, l1[i].TopLeft.Y, l1[j].TopLeft.Y)
			}
			if (l1[i].TopLeft.Y < l1[j].TopLeft.Y) != (l2[i].TopLeft.Y < l2[j].TopLeft.Y) {
				t.Fatalf("corridor 1->2 inversion between pair (%d,%d): l1=(%.0f,%.0f) l2=(%.0f,%.0f)",
					i, j, l1[i].TopLeft.Y, l1[j].TopLeft.Y, l2[i].TopLeft.Y, l2[j].TopLeft.Y)
			}
		}
	}

	// Verify 4-sided containment of every leaf in its bank and every cylinder in its wrapper.
	assertContained := func(name string, parent, child *layoutgraph.Node) {
		t.Helper()
		if child.TopLeft.X < parent.TopLeft.X ||
			child.TopLeft.Y < parent.TopLeft.Y ||
			child.TopLeft.X+child.Width > parent.TopLeft.X+parent.Width ||
			child.TopLeft.Y+child.Height > parent.TopLeft.Y+parent.Height {
			t.Fatalf("%s child [%.0f..%.0f, %.0f..%.0f] escaped parent [%.0f..%.0f, %.0f..%.0f]",
				name,
				child.TopLeft.X, child.TopLeft.X+child.Width, child.TopLeft.Y, child.TopLeft.Y+child.Height,
				parent.TopLeft.X, parent.TopLeft.X+parent.Width, parent.TopLeft.Y, parent.TopLeft.Y+parent.Height)
		}
	}
	assertContained("s0Wrap->s0Cyl", s0Wrap, s0Cyl)
	assertContained("s2Wrap->s2Cyl", s2Wrap, s2Cyl)
	for _, n := range l0 {
		assertContained("s0Cyl->l0", s0Cyl, n)
	}
	for _, n := range l1 {
		assertContained("s1Square->l1", s1Square, n)
	}
	for _, n := range l2 {
		assertContained("s2Cyl->l2", s2Cyl, n)
	}

	// Derived clusters and proximity nears must be stripped after commit.
	if len(g.Clusters) != 0 || l2[0].Cluster != nil || len(l1[0].Nears) != 0 {
		t.Fatalf("expected derived cluster/near metadata stripped, got clusters=%d l2[0].Cluster=%v nears=%d",
			len(g.Clusters), l2[0].Cluster, len(l1[0].Nears))
	}
}

func TestLeafBankPipelineRespectsRootDirection(t *testing.T) {
	t.Parallel()

	t.Run("direction-left", func(t *testing.T) {
		g, s0Wrap, _, s1Square, s2Wrap, _, _, _, _ := buildThreeStageLeafBankGraph()
		g.Directions[nil] = geo.Left
		changed, err := PlaceLeafBankPipeline(t.Context(), g)
		if err != nil || !changed {
			t.Fatalf("PlaceLeafBankPipeline(Left) = (%v, %v), want (true, nil)", changed, err)
		}
		if !(s2Wrap.TopLeft.X+s2Wrap.Width < s1Square.TopLeft.X && s1Square.TopLeft.X+s1Square.Width < s0Wrap.TopLeft.X) {
			t.Fatalf("expected right-to-left stage order s2 < s1 < s0, got s0.X=%.0f s1.X=%.0f s2.X=%.0f",
				s0Wrap.TopLeft.X, s1Square.TopLeft.X, s2Wrap.TopLeft.X)
		}
	})

	t.Run("direction-down", func(t *testing.T) {
		g, s0Wrap, _, s1Square, s2Wrap, _, _, _, _ := buildThreeStageLeafBankGraph()
		g.Directions[nil] = geo.Bottom
		changed, err := PlaceLeafBankPipeline(t.Context(), g)
		if err != nil || !changed {
			t.Fatalf("PlaceLeafBankPipeline(Bottom) = (%v, %v), want (true, nil)", changed, err)
		}
		if !(s0Wrap.TopLeft.Y+s0Wrap.Height < s1Square.TopLeft.Y && s1Square.TopLeft.Y+s1Square.Height < s2Wrap.TopLeft.Y) {
			t.Fatalf("expected top-to-bottom stage order s0 < s1 < s2, got s0.Y=%.0f s1.Y=%.0f s2.Y=%.0f",
				s0Wrap.TopLeft.Y, s1Square.TopLeft.Y, s2Wrap.TopLeft.Y)
		}
	})
}

func TestLeafBankPipelineCancellationIsAtomic(t *testing.T) {
	t.Parallel()

	g, _, _, _, _, _, l0, l1, l2 := buildThreeStageLeafBankGraph()
	type geomSnap struct {
		tl   geo.Point
		w, h float64
	}
	orig := make(map[*layoutgraph.Node]geomSnap, len(g.Nodes))
	for _, n := range g.Nodes {
		orig[n] = geomSnap{tl: *n.TopLeft, w: n.Width, h: n.Height}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	changed, err := PlaceLeafBankPipeline(ctx, g)
	if !errors.Is(err, context.Canceled) || changed {
		t.Fatalf("canceled PlaceLeafBankPipeline = (%v, %v), want (false, context.Canceled)", changed, err)
	}
	for _, n := range g.Nodes {
		want := orig[n]
		if *n.TopLeft != want.tl || n.Width != want.w || n.Height != want.h {
			t.Fatalf("canceled call mutated node %d: got (%v, %.0fx%.0f), want (%v, %.0fx%.0f)",
				n.ID, *n.TopLeft, n.Width, n.Height, want.tl, want.w, want.h)
		}
	}
	if len(g.Clusters) == 0 || l2[0].Cluster == nil || len(l1[0].Nears) == 0 || l0[0] == nil {
		t.Fatal("canceled call mutated cluster/near metadata")
	}
}

func TestLeafBankPipelineClearsResizedOutsideFrameLabel(t *testing.T) {
	t.Parallel()

	g, s0Wrap, _, s1Square, _, _, _, _, _ := buildThreeStageLeafBankGraph()
	// Start s0Wrap very wide (800px) so its pre-resize shapeMargins reports zero
	// overhang for a 500px-wide OutsideTopCenter label. After fitting around
	// its 100px-wide leaves, s0Wrap shrinks to ~340px so the label overhangs
	// past both sides; s1Square must clear the resized label overhang.
	s0Wrap.Width = 800
	s0Wrap.Label = &layoutgraph.Label{
		Width:    500,
		Height:   30,
		Position: label.OutsideTopCenter,
	}

	changed, err := PlaceLeafBankPipeline(t.Context(), g)
	if err != nil || !changed {
		t.Fatalf("PlaceLeafBankPipeline = (%v, %v), want (true, nil)", changed, err)
	}
	lblTL := s0Wrap.LabelTopLeft(s0Wrap.Label.Position, s0Wrap.Label.Width, s0Wrap.Label.Height)
	lblRight := lblTL.X + s0Wrap.Label.Width
	if s1Square.TopLeft.X <= lblRight {
		t.Fatalf("next stage s1Square (X=%.0f) overlaps resized s0Wrap outside label right edge (%.0f)",
			s1Square.TopLeft.X, lblRight)
	}
}

func TestLeafBankPipelineNegativeControls(t *testing.T) {
	t.Parallel()

	t.Run("internal-edge-rejected", func(t *testing.T) {
		g, _, _, _, _, _, l0, _, _ := buildThreeStageLeafBankGraph()
		addDirectedEdge(g, l0[0], l0[1])
		if HasLeafBankPipeline(g) {
			t.Fatal("pipeline with internal edge inside a stage must be rejected")
		}
	})

	t.Run("cyclic-stage-graph-rejected", func(t *testing.T) {
		g, _, _, _, _, _, l0, _, l2 := buildThreeStageLeafBankGraph()
		addDirectedEdge(g, l2[0], l0[0])
		if HasLeafBankPipeline(g) {
			t.Fatal("cyclic stage graph must be rejected")
		}
	})

	t.Run("fixed-leaf-rejected", func(t *testing.T) {
		g, _, _, _, _, _, l0, _, _ := buildThreeStageLeafBankGraph()
		l0[0].FixedTopLeft = geo.NewPoint(60, 60)
		if HasLeafBankPipeline(g) {
			t.Fatal("pipeline with FixedTopLeft leaf must be rejected")
		}
	})

	t.Run("inner-direction-rejected", func(t *testing.T) {
		g, _, _, s1Square, _, _, _, _, _ := buildThreeStageLeafBankGraph()
		g.Directions[s1Square] = geo.Bottom
		if HasLeafBankPipeline(g) {
			t.Fatal("pipeline with explicit inner stage direction must be rejected")
		}
	})

	t.Run("desired-frame-width-rejected", func(t *testing.T) {
		g, s0Wrap, _, _, _, _, _, _, _ := buildThreeStageLeafBankGraph()
		w := 350.0
		s0Wrap.DesiredWidth = &w
		if HasLeafBankPipeline(g) {
			t.Fatal("pipeline with explicit frame DesiredWidth must be rejected")
		}
	})

	t.Run("cyclic-containers-map-rejected", func(t *testing.T) {
		g, s0Wrap, s0Cyl, _, _, _, _, _, _ := buildThreeStageLeafBankGraph()
		// Introduce a cycle s0Wrap -> s0Cyl -> s0Wrap in g.Containers.
		g.Containers[s0Cyl] = []*layoutgraph.Node{s0Wrap}
		if HasLeafBankPipeline(g) {
			t.Fatal("cyclic g.Containers must return false cleanly without hanging")
		}
	})

	t.Run("orphan-node-in-graph-rejected", func(t *testing.T) {
		g, _, _, _, _, _, _, _, _ := buildThreeStageLeafBankGraph()
		orphan := layoutgraph.NewNode(999, 60, 40)
		orphan.TopLeft = geo.NewPoint(0, 0)
		// Add to g.Nodes without placing under any root frame.
		g.Nodes = append(g.Nodes, orphan)
		if HasLeafBankPipeline(g) {
			t.Fatal("graph with orphan node outside stage frames must be rejected")
		}
	})
}
