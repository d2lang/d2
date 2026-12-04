package hierarchy

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/lib/geo"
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
	styles := []DenseRouteStyle{DenseRouteSpline, DenseRouteOrtho, DenseRoutePolyline}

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
