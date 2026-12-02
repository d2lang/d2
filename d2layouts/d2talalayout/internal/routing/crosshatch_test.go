package routing

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func makeClusterTestGraph() (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Cluster) {
	g := layoutgraph.NewGraph()
	c1 := layoutgraph.NewNode(1, 120, 120)
	c2 := layoutgraph.NewNode(2, 120, 120)
	ext1 := layoutgraph.NewNode(3, 120, 120)
	ext2 := layoutgraph.NewNode(4, 120, 120)
	c1.TopLeft = geo.NewPoint(240, 60)
	c2.TopLeft = geo.NewPoint(240, 220)
	ext1.TopLeft = geo.NewPoint(0, 100)
	ext2.TopLeft = geo.NewPoint(0, 260)
	for _, node := range []*layoutgraph.Node{c1, c2, ext1, ext2} {
		g.AddNewNodeToContainer(nil, node)
	}

	vessel := layoutgraph.NewNode(5, 160, 320)
	vessel.TopLeft = geo.NewPoint(220, 40)
	vessel.Graph = g
	cluster := &layoutgraph.Cluster{
		Vessel:             vessel,
		Nodes:              []*layoutgraph.Node{c1, c2},
		Arrangement:        layoutgraph.Column,
		DesiredArrangement: layoutgraph.Column,
		Graph:              g,
	}
	c1.Cluster = cluster
	c2.Cluster = cluster
	g.Clusters[vessel] = cluster
	return g, c1, c2, ext1, ext2, cluster
}

func assertOrthogonalPoints(t *testing.T, name string, pts []*geo.Point) {
	t.Helper()
	if len(pts) < 2 {
		t.Fatalf("%s: expected >= 2 points, got %d", name, len(pts))
	}
	for i := 1; i < len(pts); i++ {
		if pts[i-1].X != pts[i].X && pts[i-1].Y != pts[i].Y {
			t.Fatalf("%s: segment %d (%v -> %v) is diagonal; want orthogonal", name, i-1, pts[i-1], pts[i])
		}
	}
}

func TestCrosshatchIgnoresInvisibleEdges(t *testing.T) {
	g, _, c2, ext1, ext2, cluster := makeClusterTestGraph()
	hidden := g.Connect(c2, ext1)
	hidden.IsInvisible = true
	visible := g.Connect(c2, ext2)

	origHidden := []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
	origVisible := []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 320), geo.NewPoint(120, 320)}
	hidden.Points = origHidden
	visible.Points = origVisible
	cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
		{Edge: hidden, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
		{Edge: visible, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
	}

	if err := Crosshatch(t.Context(), g); err != nil {
		t.Fatalf("Crosshatch error: %v", err)
	}
	assertOrthogonalPoints(t, "visible", visible.Points)
	if len(visible.Points) != len(origVisible) {
		t.Fatalf("visible edge points mutated by invisible peer: got %v, want %v", visible.Points, origVisible)
	}
}

func TestCrosshatchRequiresDistinctNonDuplicateExternalTargets(t *testing.T) {
	t.Run("parallel same-direction edges on one port are not crosshatched", func(t *testing.T) {
		g, _, c2, ext1, _, cluster := makeClusterTestGraph()
		e1 := g.Connect(c2, ext1)
		e2 := g.Connect(c2, ext1)
		e1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
		e2.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 180), geo.NewPoint(120, 180)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e2, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "e1", e1.Points)
		assertOrthogonalPoints(t, "e2", e2.Points)
	})

	t.Run("opposite-direction edges on one port are not crosshatched", func(t *testing.T) {
		g, _, c2, ext1, _, cluster := makeClusterTestGraph()
		e1 := g.Connect(c2, ext1)
		e2 := g.Connect(ext1, c2)
		e1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
		e2.Points = []*geo.Point{geo.NewPoint(120, 180), geo.NewPoint(180, 180), geo.NewPoint(180, 280), geo.NewPoint(240, 280)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e2, OriginallyTo: c2, CurrentFrom: ext1, CurrentTo: c2},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "e1", e1.Points)
		assertOrthogonalPoints(t, "e2", e2.Points)
	})

	t.Run("mixed single edge and duplicate pair leaves only one eligible target", func(t *testing.T) {
		g, _, c2, ext1, ext2, cluster := makeClusterTestGraph()
		single := g.Connect(c2, ext1)
		dup1 := g.Connect(c2, ext2)
		dup2 := g.Connect(c2, ext2)
		single.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
		dup1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 300), geo.NewPoint(120, 300)}
		dup2.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 340), geo.NewPoint(120, 340)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: single, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: dup1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
			{Edge: dup2, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "single", single.Points)
		assertOrthogonalPoints(t, "dup1", dup1.Points)
		assertOrthogonalPoints(t, "dup2", dup2.Points)
	})

	t.Run("distinct external targets sharing a cluster port still crosshatch", func(t *testing.T) {
		g, _, c2, ext1, ext2, cluster := makeClusterTestGraph()
		e1 := g.Connect(c2, ext1)
		e2 := g.Connect(c2, ext2)
		e1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
		e2.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 320), geo.NewPoint(120, 320)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e2, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		if len(e1.Points) != 2 || len(e2.Points) != 2 {
			t.Fatalf("expected both multi-target fan edges to crosshatch to 2 points, got %d and %d", len(e1.Points), len(e2.Points))
		}
	})
}

func TestDirectedEdgesCanOverlapRejectsExactDuplicates(t *testing.T) {
	a := layoutgraph.NewNode(1, 100, 60)
	b := layoutgraph.NewNode(2, 100, 60)
	c := layoutgraph.NewNode(3, 100, 60)

	directed := func(from, to *layoutgraph.Node, fromCol, toCol *int) *layoutgraph.Edge {
		e := layoutgraph.NewEdge(from, to)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.FromTableColumnIndex = fromCol
		e.ToTableColumnIndex = toCol
		return e
	}
	col0, col1 := 0, 1

	cases := []struct {
		name string
		e1   *layoutgraph.Edge
		e2   *layoutgraph.Edge
		want bool
	}{
		{"fan-out", directed(a, b, nil, nil), directed(a, c, nil, nil), true},
		{"fan-in", directed(a, c, nil, nil), directed(b, c, nil, nil), true},
		{"unrelated", directed(a, b, nil, nil), directed(b, c, nil, nil), false},
		{"exact duplicate", directed(a, b, nil, nil), directed(a, b, nil, nil), false},
		{"opposite direction", directed(a, b, nil, nil), directed(b, a, nil, nil), false},
		{"table column fan-out", directed(a, b, &col0, &col0), directed(a, b, &col0, &col1), true},
		{"table column fan-in", directed(a, b, &col0, &col0), directed(a, b, &col1, &col0), true},
		{"table column exact duplicate", directed(a, b, &col0, &col0), directed(a, b, &col0, &col0), false},
		{"table column unrelated pairs", directed(a, b, &col0, &col0), directed(a, b, &col1, &col1), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := directedEdgesCanOverlap(tc.e1, []*layoutgraph.Edge{tc.e2}); got != tc.want {
				t.Fatalf("directedEdgesCanOverlap(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
