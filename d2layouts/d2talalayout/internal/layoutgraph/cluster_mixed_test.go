package layoutgraph

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestClusterMixedContainerAndLeafSizing(t *testing.T) {
	t.Parallel()

	g := NewGraph()
	vessel := g.AddNode(NewNode(1, 0, 0))
	cont := g.AddNode(NewNode(2, 220, 186))
	cont.isContainer = true
	child := g.AddNode(NewNode(3, 120, 60))
	child.Container = cont
	g.Containers[cont] = []*Node{child}
	leaf := g.AddNode(NewNode(4, 264, 66))

	cluster := &Cluster{
		Vessel:      vessel,
		Nodes:       []*Node{cont, leaf},
		Arrangement: Column,
		Graph:       g,
		Padding:     20,
	}
	cluster.Resize(vessel)

	if leaf.Height != 66 {
		t.Fatalf("expected mixed-cluster leaf height to remain natural 66, got %.1f", leaf.Height)
	}
	if leaf.Width != 264 || cont.Width != 264 {
		t.Fatalf("expected mixed-cluster column widths aligned to 264, got cont=%.1f leaf=%.1f", cont.Width, leaf.Width)
	}
	wantVesselH := 186.0 + 66.0 + 20.0
	if vessel.Height != wantVesselH {
		t.Fatalf("expected tight mixed-cluster vessel height %.1f, got %.1f", wantVesselH, vessel.Height)
	}
}

func TestClusterMixedColumnPreservesAspectRatio1Leaf(t *testing.T) {
	t.Parallel()

	g := NewGraph()
	vessel := g.AddNode(NewNode(1, 0, 0))
	cont := g.AddNode(NewNode(2, 260, 180))
	cont.isContainer = true
	child := g.AddNode(NewNode(3, 120, 60))
	child.Container = cont
	g.Containers[cont] = []*Node{child}

	circle := g.AddNode(NewNode(4, 80, 80))
	var ok bool
	circle.Shape, _, ok = nodeshape.New(shape.CIRCLE_TYPE, geo.NewBox(geo.NewPoint(0, 0), 80, 80))
	if !ok {
		t.Fatalf("failed to construct circle shape")
	}

	cluster := &Cluster{
		Vessel:      vessel,
		Nodes:       []*Node{cont, circle},
		Arrangement: Column,
		Graph:       g,
		Padding:     20,
	}
	cluster.Resize(vessel)

	if circle.Width != 80 || circle.Height != 80 {
		t.Fatalf("expected circle in mixed column cluster to preserve 80x80, got %.1fx%.1f", circle.Width, circle.Height)
	}
	if vessel.Width != 260 || vessel.Height != 280 {
		t.Fatalf("expected vessel 260x280, got %.1fx%.1f", vessel.Width, vessel.Height)
	}
}

func TestClusterFixedSizeUnequalVesselHeight(t *testing.T) {
	t.Parallel()

	g := NewGraph()
	vessel := g.AddNode(NewNode(1, 0, 0))
	big1 := g.AddNode(NewNode(2, 120, 120))
	small := g.AddNode(NewNode(3, 70, 70))
	big2 := g.AddNode(NewNode(4, 120, 120))

	cluster := &Cluster{
		Vessel:      vessel,
		Nodes:       []*Node{big1, small, big2},
		Arrangement: Column,
		Graph:       g,
		Padding:     20,
		FixedSize:   true,
	}
	cluster.Resize(vessel)

	wantH := 120.0 + 70.0 + 120.0 + 40.0
	if vessel.Height != wantH {
		t.Fatalf("expected tight FixedSize vessel height %.1f, got %.1f", wantH, vessel.Height)
	}
	if vessel.Width != 120 {
		t.Fatalf("expected FixedSize vessel width 120, got %.1f", vessel.Width)
	}
}
