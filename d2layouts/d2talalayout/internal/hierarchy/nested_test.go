package hierarchy

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// nestedTestGraph returns an empty graph, the source order of its nodes, and a
// function that adds a node of the given size at the origin of a container.
func nestedTestGraph() (*layoutgraph.Graph, map[layoutgraph.EntityID]int, func(*layoutgraph.Node, float64, float64) *layoutgraph.Node) {
	g := layoutgraph.NewGraph()
	order := make(map[layoutgraph.EntityID]int)
	add := func(parent *layoutgraph.Node, w, h float64) *layoutgraph.Node {
		id := layoutgraph.EntityID(len(order) + 1)
		order[id] = len(order)
		n := layoutgraph.NewNode(id, w, h)
		n.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(parent, n)
		return n
	}
	return g, order, add
}

// Placing one component must leave the finished ones alone. A candidate with
// overlapping boxes is dropped later on, so check the placement itself.
func TestPlaceNestedKeepsFinishedComponents(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy = true
			g.Directions[nil] = dir
			var groups [][]*layoutgraph.Node
			for i := range 3 {
				frame := add(nil, 400, 400)
				first, last := add(frame, 60, 60), add(frame, 60, 60)
				sink := add(nil, 60+40*float64(i), 60+20*float64(i))
				connectFixedHierarchyTestEdge(g, first, last)
				connectFixedHierarchyTestEdge(g, last, sink)
				groups = append(groups, []*layoutgraph.Node{frame, sink})
			}
			changed, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{})
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			end := math.Inf(-1)
			for i, group := range groups {
				tl, br := layoutgraph.Nodes(group).BoundingBox()
				start, next, skew := tl.X, br.X, group[0].Center().X-group[1].Center().X
				if dir.IsHorizontal() {
					start, next, skew = tl.Y, br.Y, group[0].Center().Y-group[1].Center().Y
				}
				if start <= end {
					t.Fatalf("component %d starts at %v, but the one before it ends at %v", i, start, end)
				}
				if math.Abs(skew) > 1 {
					t.Fatalf("component %d lost its alignment by %v", i, skew)
				}
				end = next
			}
		})
	}
}

// A child connected to no sibling has no rank. It still needs a place of its
// own, and the ranked children keep their order.
func TestPlaceNestedPlacesLooseChildren(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy = true
			g.Directions[nil] = dir
			add(nil, 80, 40)
			frame := add(nil, 400, 400)
			first, last := add(frame, 60, 60), add(frame, 60, 60)
			sink := add(nil, 60, 60)
			add(nil, 120, 40)
			connectFixedHierarchyTestEdge(g, first, last)
			connectFixedHierarchyTestEdge(g, last, sink)
			changed, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{})
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			children := g.Containers[nil]
			for i, a := range children {
				for _, b := range children[i+1:] {
					if a.TopLeft.X < b.TopLeft.X+b.Width && b.TopLeft.X < a.TopLeft.X+a.Width &&
						a.TopLeft.Y < b.TopLeft.Y+b.Height && b.TopLeft.Y < a.TopLeft.Y+a.Height {
						t.Fatalf("children %d and %d overlap at %v and %v", a.ID, b.ID, *a.TopLeft, *b.TopLeft)
					}
				}
			}
			gap := map[geo.Orientation]float64{
				geo.Right:  sink.TopLeft.X - frame.TopLeft.X - frame.Width,
				geo.Left:   frame.TopLeft.X - sink.TopLeft.X - sink.Width,
				geo.Bottom: sink.TopLeft.Y - frame.TopLeft.Y - frame.Height,
				geo.Top:    frame.TopLeft.Y - sink.TopLeft.Y - sink.Height,
			}[dir]
			if gap < 0 {
				t.Fatalf("the sink is not after its frame: gap %v", gap)
			}
		})
	}
}
