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

func TestCrosshatchFacingBipartiteSideConvertsDetouredEdge(t *testing.T) {
	makeRowK22 := func(labeled, obstructed bool) (*layoutgraph.Graph, []*layoutgraph.Edge) {
		g := layoutgraph.NewGraph()
		b := layoutgraph.NewNode(1, 54, 66)
		d := layoutgraph.NewNode(2, 54, 66)
		c := layoutgraph.NewNode(3, 53, 66)
		e := layoutgraph.NewNode(4, 53, 66)
		b.TopLeft = geo.NewPoint(0, 128)
		d.TopLeft = geo.NewPoint(74, 128)
		c.TopLeft = geo.NewPoint(1, 256)
		e.TopLeft = geo.NewPoint(74, 256)
		for _, n := range []*layoutgraph.Node{b, d, c, e} {
			g.AddNewNodeToContainer(nil, n)
		}
		if obstructed {
			blocker := layoutgraph.NewNode(9, 40, 20)
			blocker.TopLeft = geo.NewPoint(44, 215)
			g.AddNewNodeToContainer(nil, blocker)
		}

		vessel := layoutgraph.NewNode(5, 128, 66)
		vessel.TopLeft = geo.NewPoint(0, 128)
		vessel.Graph = g
		cluster := &layoutgraph.Cluster{
			Vessel:             vessel,
			Nodes:              []*layoutgraph.Node{b, d},
			Arrangement:        layoutgraph.Row,
			DesiredArrangement: layoutgraph.Row,
			Graph:              g,
		}
		b.Cluster = cluster
		d.Cluster = cluster
		g.Clusters[vessel] = cluster

		bc := g.Connect(b, c)
		be := g.Connect(b, e)
		dc := g.Connect(d, c)
		de := g.Connect(d, e)
		edges := []*layoutgraph.Edge{bc, be, dc, de}
		if labeled {
			for _, edge := range edges {
				edge.Label = &layoutgraph.Label{Text: "r", Width: 20, Height: 14}
			}
		}
		// Simulate orthogonal routing sending b->e out b's top face around the diagram
		// to dodge the crossing with d->c, leaving distinct ports on b.
		bc.Points = []*geo.Point{geo.NewPoint(27, 194), geo.NewPoint(27, 256)}
		be.Points = []*geo.Point{geo.NewPoint(12, 128), geo.NewPoint(12, 10), geo.NewPoint(188, 10), geo.NewPoint(188, 289), geo.NewPoint(127, 289)}
		dc.Points = []*geo.Point{geo.NewPoint(101, 194), geo.NewPoint(101, 225), geo.NewPoint(27, 225), geo.NewPoint(27, 256)}
		de.Points = []*geo.Point{geo.NewPoint(101, 194), geo.NewPoint(101, 256)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: bc, OriginallyFrom: b, CurrentFrom: b, CurrentTo: c},
			{Edge: be, OriginallyFrom: b, CurrentFrom: b, CurrentTo: e},
			{Edge: dc, OriginallyFrom: d, CurrentFrom: d, CurrentTo: c},
			{Edge: de, OriginallyFrom: d, CurrentFrom: d, CurrentTo: e},
		}
		return g, edges
	}

	t.Run("unlabeled unobstructed facing K2,2 converts all 4 edges including detoured edge", func(t *testing.T) {
		g, edges := makeRowK22(false, false)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for i, edge := range edges {
			if len(edge.Points) != 2 {
				t.Fatalf("edge %d expected 2-point straight crosshatch route, got %d points: %v", i, len(edge.Points), edge.Points)
			}
		}
	})

	t.Run("labeled facing K2,2 skips detoured conversion to protect label readability", func(t *testing.T) {
		g, edges := makeRowK22(true, false)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		if len(edges[1].Points) != 5 {
			t.Fatalf("expected labeled detoured edge to remain orthogonal, got %d points", len(edges[1].Points))
		}
	})

	t.Run("obstructed corridor leaves detoured edge orthogonal", func(t *testing.T) {
		g, edges := makeRowK22(false, true)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		if len(edges[1].Points) != 5 {
			t.Fatalf("expected obstructed detoured edge to remain orthogonal, got %d points", len(edges[1].Points))
		}
	})

	t.Run("unrelated wire across corridor blocks facing K2,2 crosshatch when crossings increase", func(t *testing.T) {
		g, edges := makeRowK22(false, false)
		u := layoutgraph.NewNode(10, 40, 40)
		v := layoutgraph.NewNode(11, 40, 40)
		u.TopLeft = geo.NewPoint(-120, 215)
		v.TopLeft = geo.NewPoint(140, 215)
		g.AddNewNodeToContainer(nil, u)
		g.AddNewNodeToContainer(nil, v)
		// Route unrelated wire through the corridor at y=235 ending at x=140:
		// orthogonal bc, dc, and de cross it (3), while be detours around the
		// outside at x=188 (0) -> total old unrelated crossings = 3.
		// Converting all 4 edges to straight lines makes all 4 cross y=235 -> 4 > 3.
		unrelated := g.Connect(u, v)
		unrelated.Points = []*geo.Point{geo.NewPoint(-80, 235), geo.NewPoint(140, 235)}
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		if len(edges[1].Points) != 5 {
			t.Fatalf("expected facing K2,2 crosshatch to abort when unrelated crossings increase, got %d points", len(edges[1].Points))
		}
		for i, edge := range edges {
			assertOrthogonalPoints(t, "aborted-facing-k22-edge", edge.Points)
			if i == 2 && len(edge.Points) != 4 {
				t.Fatalf("edge %d (dc) was partially converted by Pass 1 despite Pass 2 aborting K2,2 fan: %v", i, edge.Points)
			}
		}
	})
}

func TestCrosshatchPortGroupSkipsRayAddingUnrelatedCrossings(t *testing.T) {
	build := func(withUnrelatedWire bool) (*layoutgraph.Graph, *layoutgraph.Edge) {
		g := layoutgraph.NewGraph()
		c1 := layoutgraph.NewNode(1, 60, 60)
		c2 := layoutgraph.NewNode(2, 60, 60)
		t1 := layoutgraph.NewNode(3, 60, 60)
		t2 := layoutgraph.NewNode(4, 60, 60)
		c1.TopLeft = geo.NewPoint(0, 0)
		c2.TopLeft = geo.NewPoint(80, 0)
		t1.TopLeft = geo.NewPoint(0, 220)
		t2.TopLeft = geo.NewPoint(260, 220)
		for _, n := range []*layoutgraph.Node{c1, c2, t1, t2} {
			g.AddNewNodeToContainer(nil, n)
		}

		vessel := layoutgraph.NewNode(7, 140, 60)
		vessel.TopLeft = geo.NewPoint(0, 0)
		vessel.Graph = g
		cluster := &layoutgraph.Cluster{
			Vessel:      vessel,
			Nodes:       []*layoutgraph.Node{c1, c2},
			Arrangement: layoutgraph.Row,
			Graph:       g,
		}
		c1.Cluster = cluster
		c2.Cluster = cluster
		g.Clusters[vessel] = cluster

		// Both edges share port (30, 60) on c1.
		// The straight ray from c1 center (30,30) to t2 center (290,250) passes
		// x=170 at y≈148.5, completely clear of u=[150,190]x[0,40] and v=[150,190]x[200,240].
		e1 := g.Connect(c1, t1)
		e1.Points = []*geo.Point{geo.NewPoint(30, 60), geo.NewPoint(30, 220)}
		e2 := g.Connect(c1, t2)
		e2.Points = []*geo.Point{
			geo.NewPoint(30, 60),
			geo.NewPoint(30, 210),
			geo.NewPoint(290, 210),
			geo.NewPoint(290, 220),
		}
		if withUnrelatedWire {
			u := layoutgraph.NewNode(5, 40, 40)
			v := layoutgraph.NewNode(6, 40, 40)
			u.TopLeft = geo.NewPoint(150, 0)
			v.TopLeft = geo.NewPoint(150, 200)
			g.AddNewNodeToContainer(nil, u)
			g.AddNewNodeToContainer(nil, v)
			unrelated := g.Connect(u, v)
			unrelated.Points = []*geo.Point{geo.NewPoint(170, 40), geo.NewPoint(170, 200)}
		}

		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c1, CurrentFrom: c1, CurrentTo: t1},
			{Edge: e2, OriginallyFrom: c1, CurrentFrom: c1, CurrentTo: t2},
		}
		return g, e2
	}

	// Control: with clear line of sight and no unrelated wire, e2 converts to a 2-point straight ray.
	gCtrl, e2Ctrl := build(false)
	if err := Crosshatch(t.Context(), gCtrl); err != nil {
		t.Fatalf("control Crosshatch error: %v", err)
	}
	if len(e2Ctrl.Points) != 2 {
		t.Fatalf("control without unrelated wire should convert e2 to 2 points, got %v", e2Ctrl.Points)
	}

	// With unrelated vertical wire at x=170, y=[40,200], line of sight clears nodes u and v
	// but the ray slices the unrelated wire (1 > 0 crossings), so e2 stays orthogonal.
	g, e2 := build(true)
	if err := Crosshatch(t.Context(), g); err != nil {
		t.Fatalf("Crosshatch error: %v", err)
	}
	if len(e2.Points) != 4 {
		t.Fatalf("expected e2 to stay orthogonal instead of slicing unrelated wire u->v, got %v", e2.Points)
	}
}

func TestCrosshatchRespectsContainerBoundaries(t *testing.T) {
	makeContainedBipartite := func(withSibling, withContainerEdge, withContainerIcon bool) (*layoutgraph.Graph, []*layoutgraph.Edge) {
		g := layoutgraph.NewGraph()
		box := layoutgraph.NewNode(100, 220, 140)
		box.TopLeft = geo.NewPoint(-20, 100)
		g.AddNewNodeToContainer(nil, box)
		if withContainerIcon {
			box.Icon = &layoutgraph.Icon{}
		}

		b := layoutgraph.NewNode(1, 54, 66)
		d := layoutgraph.NewNode(2, 54, 66)
		c := layoutgraph.NewNode(3, 54, 66)
		e := layoutgraph.NewNode(4, 54, 66)
		b.TopLeft = geo.NewPoint(0, 128)
		d.TopLeft = geo.NewPoint(74, 128)
		c.TopLeft = geo.NewPoint(0, 0)
		e.TopLeft = geo.NewPoint(74, 0)
		g.AddNewNodeToContainer(box, b)
		g.AddNewNodeToContainer(box, d)
		g.AddNewNodeToContainer(nil, c)
		g.AddNewNodeToContainer(nil, e)
		if withSibling {
			sib := layoutgraph.NewNode(101, 40, 40)
			sib.TopLeft = geo.NewPoint(145, 130)
			g.AddNewNodeToContainer(box, sib)
		}
		if withContainerEdge {
			peer := layoutgraph.NewNode(102, 40, 40)
			peer.TopLeft = geo.NewPoint(300, 130)
			g.AddNewNodeToContainer(nil, peer)
			ce := g.Connect(box, peer)
			ce.Points = []*geo.Point{geo.NewPoint(200, 150), geo.NewPoint(300, 150)}
		}

		vessel := layoutgraph.NewNode(5, 128, 66)
		vessel.TopLeft = geo.NewPoint(0, 128)
		vessel.Graph = g
		cluster := &layoutgraph.Cluster{
			Vessel:             vessel,
			Container:          box,
			Nodes:              []*layoutgraph.Node{b, d},
			Arrangement:        layoutgraph.Row,
			DesiredArrangement: layoutgraph.Row,
			Graph:              g,
		}
		b.Cluster = cluster
		d.Cluster = cluster
		g.Clusters[vessel] = cluster

		cb := g.Connect(c, b)
		cd := g.Connect(c, d)
		eb := g.Connect(e, b)
		ed := g.Connect(e, d)
		edges := []*layoutgraph.Edge{cb, cd, eb, ed}
		// Share port (27, 128) on b and (101, 128) on d so both Pass 1 and Pass 2 see the fan.
		cb.Points = []*geo.Point{geo.NewPoint(27, 66), geo.NewPoint(27, 128)}
		eb.Points = []*geo.Point{geo.NewPoint(101, 66), geo.NewPoint(101, 90), geo.NewPoint(27, 90), geo.NewPoint(27, 128)}
		cd.Points = []*geo.Point{geo.NewPoint(27, 66), geo.NewPoint(27, 100), geo.NewPoint(101, 100), geo.NewPoint(101, 128)}
		ed.Points = []*geo.Point{geo.NewPoint(101, 66), geo.NewPoint(101, 128)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: cb, OriginallyTo: b, CurrentFrom: c, CurrentTo: b},
			{Edge: cd, OriginallyTo: d, CurrentFrom: c, CurrentTo: d},
			{Edge: eb, OriginallyTo: b, CurrentFrom: e, CurrentTo: b},
			{Edge: ed, OriginallyTo: d, CurrentFrom: e, CurrentTo: d},
		}
		return g, edges
	}

	t.Run("pure cluster container permits facing bipartite crosshatch", func(t *testing.T) {
		g, edges := makeContainedBipartite(false, false, false)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for i, e := range edges {
			if len(e.Points) != 2 {
				t.Fatalf("edge %d expected 2-point straight crosshatch across pure cluster container, got %v", i, e.Points)
			}
		}
	})

	t.Run("mixed container with non-cluster sibling stays orthogonal", func(t *testing.T) {
		g, edges := makeContainedBipartite(true, false, false)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for i, e := range edges {
			assertOrthogonalPoints(t, "mixed-container-edge", e.Points)
			if (i == 1 || i == 2) && len(e.Points) != 4 {
				t.Fatalf("edge %d mutated to %v; expected original 4-point orthogonal route", i, e.Points)
			}
		}
	})

	t.Run("container with its own edge stays orthogonal", func(t *testing.T) {
		g, edges := makeContainedBipartite(false, true, false)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for _, e := range edges {
			assertOrthogonalPoints(t, "container-with-edge", e.Points)
		}
	})

	t.Run("container with icon stays orthogonal", func(t *testing.T) {
		g, edges := makeContainedBipartite(false, false, true)
		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for _, e := range edges {
			assertOrthogonalPoints(t, "container-with-icon", e.Points)
		}
	})

	t.Run("invisible sub-container holding visible non-cluster child disqualifies pure container", func(t *testing.T) {
		g, edges := makeContainedBipartite(false, false, false)
		box := g.Containers[nil][0]
		wrapper := layoutgraph.NewNode(110, 60, 60)
		wrapper.TopLeft = geo.NewPoint(140, 120)
		wrapper.IsInvisible = true
		g.AddNewNodeToContainer(box, wrapper)
		visibleDesc := layoutgraph.NewNode(111, 30, 30)
		visibleDesc.TopLeft = geo.NewPoint(150, 130)
		g.AddNewNodeToContainer(wrapper, visibleDesc)

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for _, e := range edges {
			assertOrthogonalPoints(t, "invisible-wrapper-visible-descendant", e.Points)
		}
	})

	t.Run("nested outer container wrapping pure cluster container blocks crosshatch", func(t *testing.T) {
		g, edges := makeContainedBipartite(false, false, false)
		box := g.Containers[nil][0]
		outer := layoutgraph.NewNode(120, 260, 180)
		outer.TopLeft = geo.NewPoint(-40, 80)
		// Reparent pure box inside visible outer container.
		rootChildren := g.Containers[nil][:0]
		for _, ch := range g.Containers[nil] {
			if ch != box {
				rootChildren = append(rootChildren, ch)
			}
		}
		g.Containers[nil] = rootChildren
		g.AddNewNodeToContainer(nil, outer)
		box.Container = outer
		g.Containers[outer] = []*layoutgraph.Node{box}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		for _, e := range edges {
			assertOrthogonalPoints(t, "nested-outer-container", e.Points)
		}
	})

	t.Run("pass-2 detoured edge converts across pure container and stays orthogonal across mixed container", func(t *testing.T) {
		for _, mixed := range []bool{false, true} {
			g, edges := makeContainedBipartite(mixed, false, false)
			// Give every edge a distinct cluster port so Pass 1 cannot match; only Pass 2 can.
			edges[0].Points = []*geo.Point{geo.NewPoint(20, 66), geo.NewPoint(20, 128)}
			edges[1].Points = []*geo.Point{geo.NewPoint(27, 66), geo.NewPoint(27, 90), geo.NewPoint(95, 90), geo.NewPoint(95, 128)}
			edges[2].Points = []*geo.Point{geo.NewPoint(101, 66), geo.NewPoint(101, 20), geo.NewPoint(-30, 20), geo.NewPoint(-30, 160), geo.NewPoint(0, 160)}
			edges[3].Points = []*geo.Point{geo.NewPoint(110, 66), geo.NewPoint(110, 128)}

			if err := Crosshatch(t.Context(), g); err != nil {
				t.Fatalf("mixed=%v Crosshatch error: %v", mixed, err)
			}
			if mixed {
				for _, e := range edges {
					assertOrthogonalPoints(t, "pass2-mixed", e.Points)
				}
			} else {
				for i, e := range edges {
					if len(e.Points) != 2 {
						t.Fatalf("pass2-pure edge %d expected 2 points, got %v", i, e.Points)
					}
				}
			}
		}
	})

	t.Run("parallel labeled and unlabeled edges across distinct ports stay orthogonal", func(t *testing.T) {
		g, _, c2, ext1, ext2, cluster := makeClusterTestGraph()
		e1 := g.Connect(c2, ext1)
		e1DupLabeled := g.Connect(c2, ext1)
		e1DupLabeled.Label = &layoutgraph.Label{Text: "dup", Width: 24, Height: 14}
		e2 := g.Connect(c2, ext2)
		// e1 and e2 share port (240, 280), while e1DupLabeled uses a different port (240, 250).
		e1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
		e2.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 320), geo.NewPoint(120, 320)}
		e1DupLabeled.Points = []*geo.Point{geo.NewPoint(240, 250), geo.NewPoint(160, 250), geo.NewPoint(160, 140), geo.NewPoint(120, 140)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e1DupLabeled, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e2, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "e1", e1.Points)
		assertOrthogonalPoints(t, "e2", e2.Points)
		assertOrthogonalPoints(t, "e1DupLabeled", e1DupLabeled.Points)
	})
}

func TestCrosshatchPortGroupPartitionsBySideAndCommitsAtomically(t *testing.T) {
	t.Run("opposite-side targets sharing one port do not convert to stray diagonals", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		c1 := layoutgraph.NewNode(1, 80, 60)
		c2 := layoutgraph.NewNode(2, 80, 60)
		leftExt := layoutgraph.NewNode(3, 60, 60)
		rightExt := layoutgraph.NewNode(4, 60, 60)
		c1.TopLeft = geo.NewPoint(200, 100)
		c2.TopLeft = geo.NewPoint(200, 180)
		leftExt.TopLeft = geo.NewPoint(20, 40)
		rightExt.TopLeft = geo.NewPoint(420, 180)
		for _, n := range []*layoutgraph.Node{c1, c2, leftExt, rightExt} {
			g.AddNewNodeToContainer(nil, n)
		}
		vessel := layoutgraph.NewNode(5, 80, 140)
		vessel.TopLeft = geo.NewPoint(200, 100)
		vessel.Graph = g
		cluster := &layoutgraph.Cluster{
			Vessel: vessel, Nodes: []*layoutgraph.Node{c1, c2},
			Arrangement: layoutgraph.Column, Graph: g,
		}
		c1.Cluster, c2.Cluster = cluster, cluster
		g.Clusters[vessel] = cluster

		eLeft := g.Connect(c1, leftExt)
		eRight := g.Connect(c1, rightExt)
		eLeft.Points = []*geo.Point{geo.NewPoint(240, 100), geo.NewPoint(240, 70), geo.NewPoint(80, 70)}
		eRight.Points = []*geo.Point{geo.NewPoint(240, 100), geo.NewPoint(240, 70), geo.NewPoint(450, 70), geo.NewPoint(450, 180)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: eLeft, OriginallyFrom: c1, CurrentFrom: c1, CurrentTo: leftExt},
			{Edge: eRight, OriginallyFrom: c1, CurrentFrom: c1, CurrentTo: rightExt},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "eLeft", eLeft.Points)
		assertOrthogonalPoints(t, "eRight", eRight.Points)
	})

	t.Run("one obstructed edge aborts the entire same-side port group atomically", func(t *testing.T) {
		g, _, c2, ext1, ext2, cluster := makeClusterTestGraph()
		// Place a blocker directly on the ray from c2 center (300,280) to ext1 center (60,160),
		// leaving the ray to ext2 center (60,320) clear.
		blocker := layoutgraph.NewNode(9, 40, 40)
		blocker.TopLeft = geo.NewPoint(160, 200)
		g.AddNewNodeToContainer(nil, blocker)

		e1 := g.Connect(c2, ext1)
		e2 := g.Connect(c2, ext2)
		e1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(220, 280), geo.NewPoint(220, 160), geo.NewPoint(120, 160)}
		e2.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(220, 280), geo.NewPoint(220, 320), geo.NewPoint(120, 320)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e2, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "e1", e1.Points)
		assertOrthogonalPoints(t, "e2", e2.Points)
	})

	t.Run("labeled edges on shared port stay orthogonal", func(t *testing.T) {
		g, _, c2, ext1, ext2, cluster := makeClusterTestGraph()
		e1 := g.Connect(c2, ext1)
		e2 := g.Connect(c2, ext2)
		e1.Label = &layoutgraph.Label{Text: "lbl", Width: 24, Height: 14}
		e2.Label = &layoutgraph.Label{Text: "lbl", Width: 24, Height: 14}
		e1.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 160), geo.NewPoint(120, 160)}
		e2.Points = []*geo.Point{geo.NewPoint(240, 280), geo.NewPoint(180, 280), geo.NewPoint(180, 320), geo.NewPoint(120, 320)}
		cluster.EdgeAbductions = []*layoutgraph.EdgeAbduction{
			{Edge: e1, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext1},
			{Edge: e2, OriginallyFrom: c2, CurrentFrom: c2, CurrentTo: ext2},
		}

		if err := Crosshatch(t.Context(), g); err != nil {
			t.Fatalf("Crosshatch error: %v", err)
		}
		assertOrthogonalPoints(t, "labeled-e1", e1.Points)
		assertOrthogonalPoints(t, "labeled-e2", e2.Points)
	})
}
