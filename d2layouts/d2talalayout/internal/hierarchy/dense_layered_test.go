package hierarchy

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func buildCylindricalMesh(ranks, cols int, dir geo.Orientation, skipMod int) (*layoutgraph.Graph, map[layoutgraph.EntityID]int) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = dir
	declOrder := make(map[layoutgraph.EntityID]int, ranks*cols)
	grid := make([][]*layoutgraph.Node, ranks)
	nextID := layoutgraph.EntityID(1)
	order := 0
	for r := 0; r < ranks; r++ {
		grid[r] = make([]*layoutgraph.Node, cols)
		for c := 0; c < cols; c++ {
			n := layoutgraph.NewNode(nextID, 72, 54)
			nextID++
			g.AddNewNodeToContainer(nil, n)
			declOrder[n.ID] = order
			order++
			grid[r][c] = n
		}
	}
	for r := 0; r < ranks-1; r++ {
		for c := 0; c < cols; c++ {
			e1 := g.Connect(grid[r][c], grid[r+1][c])
			e1.TargetArrowhead = layoutgraph.TriangleArrowhead
			e2 := g.Connect(grid[r][c], grid[r+1][(c+1)%cols])
			e2.TargetArrowhead = layoutgraph.TriangleArrowhead
			if skipMod > 0 && r+2 < ranks && (r*cols+c)%skipMod == 0 {
				e3 := g.Connect(grid[r][c], grid[r+2][(c+2)%cols])
				e3.TargetArrowhead = layoutgraph.TriangleArrowhead
			}
		}
	}
	return g, declOrder
}

func assertNoNodeOverlaps(t *testing.T, g *layoutgraph.Graph) {
	t.Helper()
	for i := 0; i < len(g.Nodes); i++ {
		a := g.Nodes[i]
		if a.TopLeft == nil {
			t.Fatalf("node %d has nil TopLeft", a.ID)
		}
		for j := i + 1; j < len(g.Nodes); j++ {
			b := g.Nodes[j]
			if a.TopLeft.X < b.TopLeft.X+b.Width-0.5 && b.TopLeft.X < a.TopLeft.X+a.Width-0.5 &&
				a.TopLeft.Y < b.TopLeft.Y+b.Height-0.5 && b.TopLeft.Y < a.TopLeft.Y+a.Height-0.5 {
				t.Fatalf("nodes %d and %d overlap: %+v vs %+v", a.ID, b.ID, a.TopLeft, b.TopLeft)
			}
		}
	}
}

func sampleCubic(p0, c1, c2, p3 *geo.Point, steps int) []*geo.Point {
	out := make([]*geo.Point, steps+1)
	for i := 0; i <= steps; i++ {
		u := float64(i) / float64(steps)
		v := 1 - u
		x := v*v*v*p0.X + 3*v*v*u*c1.X + 3*v*u*u*c2.X + u*u*u*p3.X
		y := v*v*v*p0.Y + 3*v*v*u*c1.Y + 3*v*u*u*c2.Y + u*u*u*p3.Y
		out[i] = geo.NewPoint(x, y)
	}
	return out
}

func assertZeroCurveBoxCollisions(t *testing.T, g *layoutgraph.Graph) {
	t.Helper()
	const inset = 1.5
	for _, e := range g.Edges {
		if len(e.Points) < 2 {
			t.Fatalf("edge %d has <2 points", e.ID)
		}
		var samples []*geo.Point
		if e.IsCurve {
			if (len(e.Points)-1)%3 != 0 {
				t.Fatalf("curve edge %d has invalid point count %d", e.ID, len(e.Points))
			}
			for i := 0; i+3 < len(e.Points); i += 3 {
				samples = append(samples, sampleCubic(e.Points[i], e.Points[i+1], e.Points[i+2], e.Points[i+3], 16)...)
			}
		} else {
			samples = e.Points
		}
		for _, n := range g.Nodes {
			if n == e.From || n == e.To {
				continue
			}
			minX := n.TopLeft.X + inset
			maxX := n.TopLeft.X + n.Width - inset
			minY := n.TopLeft.Y + inset
			maxY := n.TopLeft.Y + n.Height - inset
			for _, pt := range samples {
				if pt.X > minX && pt.X < maxX && pt.Y > minY && pt.Y < maxY {
					t.Fatalf("edge %d (%d->%d) point (%.1f,%.1f) intrudes into node %d box [%.1f..%.1f, %.1f..%.1f]",
						e.ID, e.From.ID, e.To.ID, pt.X, pt.Y, n.ID, minX, maxX, minY, maxY)
				}
			}
		}
	}
}

func TestLayoutDenseDirectedAllDirectionsAndStyles(t *testing.T) {
	dirs := []geo.Orientation{geo.Bottom, geo.Top, geo.Right, geo.Left}
	styles := []DenseRouteStyle{DenseRouteSpline, DenseRouteOrtho}

	for _, dir := range dirs {
		for _, style := range styles {
			name := fmt.Sprintf("dir_%d_style_%d", dir, style)
			t.Run(name, func(t *testing.T) {
				g, decl := buildCylindricalMesh(8, 6, dir, 5)
				ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: style})
				if err != nil {
					t.Fatalf("LayoutDenseDirected failed: %v", err)
				}
				if !ok {
					t.Fatalf("expected LayoutDenseDirected to succeed")
				}
				assertNoNodeOverlaps(t, g)
				if style == DenseRouteSpline || style == DenseRouteOrtho {
					assertZeroCurveBoxCollisions(t, g)
				}
			})
		}
	}
}

func TestLayoutDenseDirectedHeterogeneousHeightsAndFlatEdgesZeroCollisions(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	decl := make(map[layoutgraph.EntityID]int)

	// 4 ranks x 6 nodes with mixed tall cylinders and short rectangles, plus
	// 2-rank skips, 3-rank skips, a cycle back-edge, and a non-adjacent flat edge.
	grid := make([][]*layoutgraph.Node, 4)
	nextID := layoutgraph.EntityID(1)
	for r := 0; r < 4; r++ {
		grid[r] = make([]*layoutgraph.Node, 6)
		for c := 0; c < 6; c++ {
			w, h := 110.0, 52.0
			if (r+c)%2 == 0 {
				w, h = 150.0, 96.0 // tall wide cylinder next to short box
			}
			n := layoutgraph.NewNode(nextID, w, h)
			if (r+c)%2 == 0 {
				if s, _, ok := nodeshape.New(shape.CYLINDER_TYPE, geo.NewBox(geo.NewPoint(0, 0), w, h)); ok {
					n.Shape = s
				}
			}
			nextID++
			g.AddNewNodeToContainer(nil, n)
			decl[n.ID] = int(n.ID)
			grid[r][c] = n
		}
	}
	add := func(a, b *layoutgraph.Node) {
		e := g.Connect(a, b)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	for r := 0; r < 3; r++ {
		for c := 0; c < 6; c++ {
			add(grid[r][c], grid[r+1][c])
			add(grid[r][c], grid[r+1][(c+2)%6])
			if r+2 < 4 && c%2 == 0 {
				add(grid[r][c], grid[r+2][(c+3)%6])
			}
		}
	}
	// 3-rank skip + cycle back-edge + non-adjacent flat edge on rank 1.
	add(grid[0][0], grid[3][5])
	add(grid[3][1], grid[1][4])
	add(grid[1][0], grid[1][4])

	ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("LayoutDenseDirected(spline) failed: ok=%v err=%v", ok, err)
	}
	assertNoNodeOverlaps(t, g)
	assertZeroCurveBoxCollisions(t, g)
}

func TestLayoutDenseDirected200NodeScaleCompactAndFast(t *testing.T) {
	g, decl := buildCylindricalMesh(20, 10, geo.Bottom, 99)
	ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("200-node LayoutDenseDirected failed: ok=%v err=%v", ok, err)
	}
	assertNoNodeOverlaps(t, g)
	assertZeroCurveBoxCollisions(t, g)

	tl, br := g.BoundingBox()
	w, h := br.X-tl.X, br.Y-tl.Y
	if w > 1800 || h > 3000 {
		t.Fatalf("200-node dense layout unexpectedly bloated: %.0fx%.0f", w, h)
	}
}

func TestLayoutDenseDirectedLongSkipSmoothFunnelSplines(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	decl := make(map[layoutgraph.EntityID]int)

	const ranks, cols = 12, 4
	grid := make([][]*layoutgraph.Node, ranks)
	nextID := layoutgraph.EntityID(1)
	for r := 0; r < ranks; r++ {
		grid[r] = make([]*layoutgraph.Node, cols)
		for c := 0; c < cols; c++ {
			n := layoutgraph.NewNode(nextID, 84, 48)
			nextID++
			g.AddNewNodeToContainer(nil, n)
			decl[n.ID] = int(n.ID)
			grid[r][c] = n
		}
	}
	add := func(a, b *layoutgraph.Node) *layoutgraph.Edge {
		e := g.Connect(a, b)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		return e
	}
	for r := 0; r < ranks-1; r++ {
		for c := 0; c < cols; c++ {
			add(grid[r][c], grid[r+1][c])
			if (r+c)%2 == 0 {
				add(grid[r][c], grid[r+1][(c+1)%cols])
			}
		}
	}
	// Long 6..10 rank skip edges that used to generate 12..20 staircase cubic segments.
	var longSkips []*layoutgraph.Edge
	skipPairs := [][4]int{
		{0, 0, 8, 0}, {0, 1, 9, 2}, {0, 3, 10, 3}, {1, 0, 11, 1},
		{1, 2, 8, 3}, {2, 1, 10, 0}, {2, 3, 11, 2}, {3, 0, 11, 3},
	}
	for _, sp := range skipPairs {
		longSkips = append(longSkips, add(grid[sp[0]][sp[1]], grid[sp[2]][sp[3]]))
	}

	ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("LayoutDenseDirected failed: ok=%v err=%v", ok, err)
	}
	assertNoNodeOverlaps(t, g)
	assertZeroCurveBoxCollisions(t, g)

	totalSegs := 0
	for _, e := range longSkips {
		if !e.IsCurve || (len(e.Points)-1)%3 != 0 {
			t.Fatalf("long skip edge %d has invalid cubic curve: isCurve=%v pts=%d", e.ID, e.IsCurve, len(e.Points))
		}
		totalSegs += (len(e.Points) - 1) / 3
	}
	avgSegs := float64(totalSegs) / float64(len(longSkips))
	if avgSegs > 6.0 {
		t.Fatalf("expected funnel-guided smooth splines to average <= 6 cubic segments on 8-10 rank skips, got %.2f", avgSegs)
	}
}

func TestLayoutDenseDirectedLabelDeconflictionAndParallelFlatEdges(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	decl := make(map[layoutgraph.EntityID]int)

	// 2 ranks x 5 nodes with densely labeled crossing edges + 2 parallel same-rank edges.
	top := make([]*layoutgraph.Node, 5)
	bot := make([]*layoutgraph.Node, 5)
	nextID := layoutgraph.EntityID(1)
	for i := 0; i < 5; i++ {
		top[i] = layoutgraph.NewNode(nextID, 100, 48)
		nextID++
		g.AddNewNodeToContainer(nil, top[i])
		decl[top[i].ID] = int(top[i].ID)
	}
	for i := 0; i < 5; i++ {
		bot[i] = layoutgraph.NewNode(nextID, 100, 48)
		nextID++
		g.AddNewNodeToContainer(nil, bot[i])
		decl[bot[i].ID] = int(bot[i].ID)
	}
	var labeled []*layoutgraph.Edge
	for i := 0; i < 5; i++ {
		for _, j := range []int{i, (i + 1) % 5, (i + 2) % 5} {
			e := g.Connect(top[i], bot[j])
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			e.Label = &layoutgraph.Label{Width: 72, Height: 20}
			labeled = append(labeled, e)
		}
	}
	flat1 := g.Connect(top[0], top[1])
	flat1.TargetArrowhead = layoutgraph.TriangleArrowhead
	flat2 := g.Connect(top[0], top[1])
	flat2.TargetArrowhead = layoutgraph.TriangleArrowhead

	ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("LayoutDenseDirected failed: ok=%v err=%v", ok, err)
	}
	assertNoNodeOverlaps(t, g)
	assertZeroCurveBoxCollisions(t, g)

	staggered := 0
	for _, e := range labeled {
		if e.LabelPercentage != 0.5 {
			staggered++
		}
	}
	if staggered == 0 {
		t.Fatalf("expected edge-label deconfliction to stagger LabelPercentage off 0.5 for crowded labeled edges")
	}
	if !flat1.IsCurve || !flat2.IsCurve || len(flat1.Points) != 4 || len(flat2.Points) != 4 {
		t.Fatalf("expected parallel adjacent flat edges to bow into distinct cubic curves, got (%v,%d) and (%v,%d)",
			flat1.IsCurve, len(flat1.Points), flat2.IsCurve, len(flat2.Points))
	}
	if flat1.Points[1].Y == flat2.Points[1].Y && flat1.Points[1].X == flat2.Points[1].X {
		t.Fatalf("parallel adjacent flat edges still have identical control points: %v", flat1.Points[1])
	}
}

func TestLayoutDenseDirectedCompoundContainersZeroCollisions(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Right} {
		t.Run(fmt.Sprintf("dir_%d", dir), func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = dir
			decl := make(map[layoutgraph.EntityID]int)
			nextID := layoutgraph.EntityID(1)

			// 3 containers x (2 ranks x 4 leaves) with intra-, cross-, and skip-container edges.
			conts := make([]*layoutgraph.Node, 3)
			leaves := make([][][]*layoutgraph.Node, 3)
			for ci := 0; ci < 3; ci++ {
				cn := layoutgraph.NewNode(nextID, 0, 0)
				cn.Label = &layoutgraph.Label{Text: fmt.Sprintf("Zone %d", ci), Width: 72, Height: 20}
				nextID++
				g.AddNewNodeToContainer(nil, cn)
				decl[cn.ID] = int(cn.ID)
				conts[ci] = cn
				leaves[ci] = make([][]*layoutgraph.Node, 2)
				for r := 0; r < 2; r++ {
					leaves[ci][r] = make([]*layoutgraph.Node, 4)
					for c := 0; c < 4; c++ {
						ln := layoutgraph.NewNode(nextID, 76, 48)
						nextID++
						g.AddNewNodeToContainer(cn, ln)
						decl[ln.ID] = int(ln.ID)
						leaves[ci][r][c] = ln
					}
				}
				for c := 0; c < 4; c++ {
					e1 := g.Connect(leaves[ci][0][c], leaves[ci][1][c])
					e1.TargetArrowhead = layoutgraph.TriangleArrowhead
					e2 := g.Connect(leaves[ci][0][c], leaves[ci][1][(c+1)%4])
					e2.TargetArrowhead = layoutgraph.TriangleArrowhead
				}
			}
			for ci := 0; ci < 2; ci++ {
				for c := 0; c < 4; c++ {
					e1 := g.Connect(leaves[ci][1][c], leaves[ci+1][0][c])
					e1.TargetArrowhead = layoutgraph.TriangleArrowhead
					e2 := g.Connect(leaves[ci][0][c], leaves[ci+1][0][(c+1)%4])
					e2.TargetArrowhead = layoutgraph.TriangleArrowhead
				}
			}
			// Skip-container edges bypassing Zone 1.
			for _, c := range []int{0, 3} {
				es := g.Connect(leaves[0][1][c], leaves[2][0][c])
				es.TargetArrowhead = layoutgraph.TriangleArrowhead
			}

			ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
			if err != nil || !ok {
				t.Fatalf("compound LayoutDenseDirected failed: ok=%v err=%v", ok, err)
			}

			// Verify containers enclose all their children and don't overlap each other.
			for ci, cn := range conts {
				if cn.Width <= 0 || cn.Height <= 0 {
					t.Fatalf("container %d has invalid size %.0fx%.0f", ci, cn.Width, cn.Height)
				}
				for r := 0; r < 2; r++ {
					for _, ln := range leaves[ci][r] {
						if ln.TopLeft.X < cn.TopLeft.X || ln.TopLeft.Y < cn.TopLeft.Y ||
							ln.TopLeft.X+ln.Width > cn.TopLeft.X+cn.Width+0.5 ||
							ln.TopLeft.Y+ln.Height > cn.TopLeft.Y+cn.Height+0.5 {
							t.Fatalf("leaf %d escapes container %d", ln.ID, cn.ID)
						}
					}
				}
			}
			for i := 0; i < len(conts); i++ {
				for j := i + 1; j < len(conts); j++ {
					a, b := conts[i], conts[j]
					if a.TopLeft.X < b.TopLeft.X+b.Width-0.5 && b.TopLeft.X < a.TopLeft.X+a.Width-0.5 &&
						a.TopLeft.Y < b.TopLeft.Y+b.Height-0.5 && b.TopLeft.Y < a.TopLeft.Y+a.Height-0.5 {
						t.Fatalf("containers %d and %d overlap", i, j)
					}
				}
			}
			// Verify zero leaf-box and zero unrelated-container curve collisions.
			isAnc := func(anc, desc *layoutgraph.Node) bool {
				for cur := desc; cur != nil; cur = cur.Container {
					if cur == anc {
						return true
					}
				}
				return false
			}
			const inset = 1.5
			for _, e := range g.Edges {
				if !e.IsCurve || (len(e.Points)-1)%3 != 0 {
					t.Fatalf("edge %d invalid curve: isCurve=%v pts=%d", e.ID, e.IsCurve, len(e.Points))
				}
				var samples []*geo.Point
				for i := 0; i+3 < len(e.Points); i += 3 {
					samples = append(samples, sampleCubic(e.Points[i], e.Points[i+1], e.Points[i+2], e.Points[i+3], 16)...)
				}
				for _, n := range g.Nodes {
					if n == e.From || n == e.To {
						continue
					}
					if n.IsContainer() && (isAnc(n, e.From) || isAnc(n, e.To)) {
						continue
					}
					minX, maxX := n.TopLeft.X+inset, n.TopLeft.X+n.Width-inset
					minY, maxY := n.TopLeft.Y+inset, n.TopLeft.Y+n.Height-inset
					for _, pt := range samples {
						if pt.X > minX && pt.X < maxX && pt.Y > minY && pt.Y < maxY {
							t.Fatalf("edge %d intrudes into node %d (container=%v)", e.ID, n.ID, n.IsContainer())
						}
					}
				}
			}
		})
	}
}

func TestLayoutDenseDirectedUnobstructedEdgesStayStraightAndSymmetric(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	decl := make(map[layoutgraph.EntityID]int)

	nodes := make([]*layoutgraph.Node, 15)
	for i := range nodes {
		nodes[i] = layoutgraph.NewNode(layoutgraph.EntityID(i+1), 54, 66)
		g.AddNewNodeToContainer(nil, nodes[i])
		decl[nodes[i].ID] = i
	}
	for i := 1; i < len(nodes); i++ {
		e := g.Connect(nodes[(i-1)/2], nodes[i])
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("LayoutDenseDirected failed: ok=%v err=%v", ok, err)
	}
	assertNoNodeOverlaps(t, g)
	assertZeroCurveBoxCollisions(t, g)

	// Every unobstructed tree edge must be collinear (zero spurious S-curve bends).
	for _, e := range g.Edges {
		if len(e.Points) != 4 {
			t.Fatalf("expected single straight cubic on tree edge %d, got %d points", e.ID, len(e.Points))
		}
		p0, c1, c2, p3 := e.Points[0], e.Points[1], e.Points[2], e.Points[3]
		dx, dy := p3.X-p0.X, p3.Y-p0.Y
		segLen := math.Hypot(dx, dy)
		for _, cp := range []*geo.Point{c1, c2} {
			perp := math.Abs((cp.X-p0.X)*dy-(cp.Y-p0.Y)*dx) / max(1e-6, segLen)
			if perp > 0.5 {
				t.Fatalf("tree edge %d bent unnecessarily by %.2fpx off straight chord", e.ID, perp)
			}
		}
	}

	// Symmetric binary tree must produce left-right symmetric horizontal coordinates.
	centerX := func(n *layoutgraph.Node) float64 { return n.TopLeft.X + n.Width/2 }
	rootX := centerX(nodes[0])
	if diff := math.Abs((centerX(nodes[1])+centerX(nodes[2]))/2 - rootX); diff > 1.0 {
		t.Fatalf("level-1 children not centered under root: diff=%.2f", diff)
	}
	if diff := math.Abs((centerX(nodes[3])+centerX(nodes[6]))/2 - rootX); diff > 1.0 {
		t.Fatalf("outer level-2 nodes not mirror-symmetric: diff=%.2f", diff)
	}
	if diff := math.Abs((centerX(nodes[4])+centerX(nodes[5]))/2 - rootX); diff > 1.0 {
		t.Fatalf("inner level-2 nodes not mirror-symmetric: diff=%.2f", diff)
	}
}

func TestLayoutDenseDirectedCompoundPackageInvisibleAndNestedBounds(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	decl := make(map[layoutgraph.EntityID]int)
	nextID := layoutgraph.EntityID(1)
	addNode := func(parent *layoutgraph.Node, w, h float64, shType string) *layoutgraph.Node {
		n := layoutgraph.NewNode(nextID, w, h)
		if shType != "" {
			if s, _, ok := nodeshape.New(shType, &n.Box); ok {
				n.Shape = s
			}
		}
		nextID++
		g.AddNewNodeToContainer(parent, n)
		decl[n.ID] = int(n.ID)
		return n
	}

	aa := addNode(nil, 0, 0, "")
	aa.Label = &layoutgraph.Label{Text: "aa", Width: 24, Height: 18, Position: label.InsideTopCenter}
	bb := addNode(aa, 0, 0, "")
	bb.Label = &layoutgraph.Label{Text: "bb", Width: 24, Height: 18, Position: label.InsideTopCenter}
	cc := addNode(bb, 0, 0, "")
	cc.Label = &layoutgraph.Label{Text: "cc", Width: 24, Height: 18, Position: label.InsideTopCenter}
	ii := addNode(bb, 0, 0, shape.PACKAGE_TYPE)
	ii.Label = &layoutgraph.Label{Text: "ii", Width: 18, Height: 18, Position: label.InsideTopLeft}
	jj := addNode(ii, 60, 80, shape.DIAMOND_TYPE)
	kk := addNode(bb, 80, 80, shape.CIRCLE_TYPE) // isolated sibling inside bb
	gg := addNode(cc, 60, 48, "")
	hh := addNode(cc, 60, 48, "")
	ll := addNode(aa, 60, 60, "")
	mm := addNode(aa, 70, 90, shape.CYLINDER_TYPE)
	legend := addNode(nil, 120, 48, "")

	connect := func(a, b *layoutgraph.Node, inv bool) *layoutgraph.Edge {
		e := g.Connect(a, b)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.IsInvisible = inv
		return e
	}
	connect(mm, ll, false)
	connect(mm, bb, false)
	connect(mm, cc, false)
	connect(ii, mm, false)
	connect(ll, bb, false)
	connect(ll, cc, false)
	connect(ll, gg, false)
	connect(ii, ll, false)
	connect(ii, cc, false)
	connect(gg, hh, false)
	invEdge := connect(legend, bb, true)

	ok, err := LayoutDenseDirected(t.Context(), g, decl, DenseLayeredOptions{RouteStyle: DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("compound LayoutDenseDirected failed: ok=%v err=%v", ok, err)
	}

	// 1. Every child must stay strictly inside its parent container.
	for _, n := range g.Nodes {
		if n.Container == nil {
			continue
		}
		p := n.Container
		if n.TopLeft.X < p.TopLeft.X-0.5 || n.TopLeft.Y < p.TopLeft.Y-0.5 ||
			n.TopLeft.X+n.Width > p.TopLeft.X+p.Width+0.5 ||
			n.TopLeft.Y+n.Height > p.TopLeft.Y+p.Height+0.5 {
			t.Fatalf("child %d (%.0f,%.0f %.0fx%.0f) escaped parent %d (%.0f,%.0f %.0fx%.0f)",
				n.ID, n.TopLeft.X, n.TopLeft.Y, n.Width, n.Height,
				p.ID, p.TopLeft.X, p.TopLeft.Y, p.Width, p.Height)
		}
	}

	// 2. Package child jj must sit inside ii's inner box below the package top tab.
	innerII := shape.NewShape(shape.PACKAGE_TYPE, &ii.Box).GetInnerBox()
	if jj.TopLeft.Y < innerII.TopLeft.Y-0.5 {
		t.Fatalf("package child jj (Y=%.1f) intrudes into package top tab (inner Y=%.1f)", jj.TopLeft.Y, innerII.TopLeft.Y)
	}

	// 3. Invisible layout-hint edge must still have a complete >=2-point route.
	if len(invEdge.Points) < 2 {
		t.Fatalf("invisible edge missing route points: got %d", len(invEdge.Points))
	}

	// 4. Visible edges must not collide with isolated sibling kk.
	for _, e := range g.Edges {
		if e.IsInvisible || e.From == kk || e.To == kk {
			continue
		}
		for i := 0; i+3 < len(e.Points); i += 3 {
			for _, pt := range sampleCubic(e.Points[i], e.Points[i+1], e.Points[i+2], e.Points[i+3], 16) {
				if pt.X > kk.TopLeft.X+2 && pt.X < kk.TopLeft.X+kk.Width-2 &&
					pt.Y > kk.TopLeft.Y+2 && pt.Y < kk.TopLeft.Y+kk.Height-2 {
					t.Fatalf("edge %d collided with isolated sibling kk", e.ID)
				}
			}
		}
	}
}

// A local and an enclosing edge detour around the same side of an obstacle.
// The first scope in the traversal gets the closer lane.
func TestCompoundDetourOrder(t *testing.T) {
	g := layoutgraph.NewGraph()
	add := func(parent *layoutgraph.Node, x, y float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 20, 20)
		g.AddNewNodeToContainer(parent, n)
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	outer := add(nil, -100, -50)
	outer.Width, outer.Height = 300, 330
	inner := add(outer, -10, -10)
	inner.Width, inner.Height = 40, 40
	local := g.Connect(add(inner, 0, 0), add(outer, 0, 240))
	through := g.Connect(add(outer, 30, 0), add(nil, 30, 300))
	block := add(outer, -40, 120)
	block.Width, block.Height = 200, 80
	scopes := map[*layoutgraph.Node]*compoundScopeResult{
		outer: {scope: outer, chains: []*denseEdgeChain{{edge: local}}},
		nil:   {chains: []*denseEdgeChain{{edge: through}}},
	}
	isAncestor := func(anc, n *layoutgraph.Node) bool { return n.IsDescendantOf(anc) }
	left := func(e *layoutgraph.Edge) float64 {
		x := math.Inf(1)
		for _, p := range e.Points {
			x = min(x, p.X)
		}
		return x
	}
	for _, order := range [][]*layoutgraph.Node{{outer, nil}, {nil, outer}} {
		if err := routeCompoundDenseEdges(g, order, scopes, isAncestor, false, false, 1, DenseRouteSpline); err != nil {
			t.Fatal(err)
		}
		a, b := left(local), left(through)
		if a >= block.TopLeft.X || b >= block.TopLeft.X || (a > b) != (order[0] == outer) {
			t.Fatalf("incorrect lane order for shared obstacle: local=%v, outer=%v", a, b)
		}
	}
}
