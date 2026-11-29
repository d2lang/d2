package routing

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestAlignHierarchyArrivalsOrdersForwardPorts(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Right, geo.Top, geo.Left} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g := layoutgraph.NewGraph()
			// The enclosing scope runs against the root direction.
			scope := g.AddNode(layoutgraph.NewNode(1, 500, 500))
			scope.TopLeft = geo.NewPoint(-250, -250)
			g.Directions[nil], g.Directions[scope] = dir.GetOpposite(), dir
			h := layoutgraph.NewHierarchy()
			point := func(u, v float64) *geo.Point {
				if dir == geo.Top || dir == geo.Left {
					u = -u
				}
				if dir.IsVertical() {
					return geo.NewPoint(v, u)
				}
				return geo.NewPoint(u, v)
			}
			add := func(id int64, u, v, size float64, level int) *layoutgraph.Node {
				a, b := point(u, v), point(u+size, v+size)
				n := layoutgraph.NewNode(id, size, size)
				g.AddNewNodeToContainer(scope, n)
				n.TopLeft = geo.NewPoint(min(a.X, b.X), min(a.Y, b.Y))
				n.Hierarchy = h
				h.Levels()[n] = level
				return n
			}
			sink := add(2, 114, -36, 72, 1)
			var all []*layoutgraph.Edge
			center := 0.
			if dir.IsHorizontal() {
				center = 14 // Two pixels short of room for a third marker on the face.
			}
			for i, cross := range []float64{-80, center, 80} {
				node := add(int64(i+3), 0, cross-12, 24, 0)
				var e *layoutgraph.Edge
				p := []*geo.Point{point(24, cross), point(114, cross)}
				if i != 1 {
					end := 36.
					if cross < 0 {
						end = -36
					}
					p = []*geo.Point{point(24, cross), point(150, cross), point(150, end)}
				}
				// Declaration order and arrow direction can differ.
				if i == 2 {
					e = g.Connect(sink, node)
					e.SourceArrowhead = layoutgraph.TriangleArrowhead
					slices.Reverse(p)
				} else {
					e = g.Connect(node, sink)
					e.TargetArrowhead = layoutgraph.TriangleArrowhead
				}
				e.Points = p
				all = append(all, e)
			}
			straight := all[1].Points
			if err := AlignHierarchyArrivals(t.Context(), g); err != nil {
				t.Fatal(err)
			}
			last := -1000.
			for _, e := range all {
				tip, next := fanEndpoint(e, sink)
				cross := channelCoordinate(tip, dir.IsVertical())
				if fanFace(sink, tip, next) != dir.GetOpposite() || cross-last < fanMarkerPitch {
					t.Errorf("unordered or side-facing approach %v -> %v", next, tip)
				}
				last = cross
			}
			if center != 0 && (len(all[1].Points) != 2 || channelCoordinate(all[1].Points[1], dir.IsVertical()) != 12) {
				t.Fatal("expected a two-pixel slide of the straight approach")
			}
			if center == 0 && !slices.Equal(straight, all[1].Points) {
				t.Fatal("moved the direct approach already in its own slot")
			}
		})
	}
}

func TestAlignHierarchyArrivalsKeepsAnObstructedMerge(t *testing.T) {
	g := layoutgraph.NewGraph()
	h := layoutgraph.NewHierarchy()
	add := func(id int64, x, y, size float64, level int) *layoutgraph.Node {
		n := g.AddNode(layoutgraph.NewNode(id, size, size))
		n.TopLeft = geo.NewPoint(x, y)
		n.Hierarchy = h
		h.Levels()[n] = level
		return n
	}
	sink := add(1, 100, 120, 80, 1)
	fixed := g.Connect(add(2, 110, 0, 24, 0), sink)
	fixed.Points = shortcutTestPoints(122, 24, 122, 120)
	fixed.TargetArrowhead = layoutgraph.TriangleArrowhead
	side := g.Connect(add(3, 0, 0, 20, 0), sink)
	side.Points = shortcutTestPoints(10, 20, 10, 160, 100, 160)
	side.TargetArrowhead = layoutgraph.TriangleArrowhead
	add(4, 96, 87, 18, 0) // Leaves room to slide the straight lane but blocks the outer approach.
	before, straight := side.Points, fixed.Points
	if err := AlignHierarchyArrivals(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(side.Points, before) || !slices.Equal(fixed.Points, straight) {
		t.Fatal("rerouted across an obstacle to change the arrival face")
	}
}
