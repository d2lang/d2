package engine

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/lib/geo"
)

// The graph of a finished layout keeps no loop extents. The nested candidate
// measures them before it places anything, so the peers of a shape with a
// self-loop stay clear of the loop.
func TestNestedHierarchyCandidateKeepsRoomForLoops(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.IsRootHierarchy, g.RootHierarchyKeyword = true, true
			g.Directions[nil] = dir
			order := make(map[layoutgraph.EntityID]int)
			add := func(parent *layoutgraph.Node, w, h float64) *layoutgraph.Node {
				id := layoutgraph.EntityID(len(order) + 1)
				order[id] = len(order)
				n := layoutgraph.NewNode(id, w, h)
				n.TopLeft = geo.NewPoint(0, 0)
				g.AddNewNodeToContainer(parent, n)
				return n
			}
			connect := func(from, to *layoutgraph.Node) {
				e := g.Connect(from, to)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
			}
			frame := add(nil, 800, 800)
			// The keyword ranks only the scope it is written on, so the
			// frame's inside is laid out again only with its own.
			frame.ForceHierarchy, frame.HierarchyKeyword = true, true
			g.Directions[frame] = dir
			connect(frame, add(nil, 60, 60))
			hub := add(frame, 60, 60)
			var leaves []*layoutgraph.Node
			for range 3 {
				leaf := add(frame, 60, 60)
				connect(hub, leaf)
				leaves = append(leaves, leaf)
			}
			connect(leaves[1], leaves[1])
			candidate, _, err := NestedHierarchyCandidate(t.Context(), g, order, true)
			if err != nil {
				t.Fatal(err)
			}
			if candidate == g {
				t.Fatal("no nested candidate")
			}
			// Measure the room of the loop where the candidate put its shape.
			measured, err := layoutgraph.Clone(t.Context(), candidate)
			if err != nil {
				t.Fatal(err)
			}
			loops.ComputeOffsets(measured)
			index := map[*layoutgraph.Node]int{}
			for i, n := range g.Nodes {
				index[n] = i
			}
			looped := candidate.Nodes[index[leaves[1]]]
			o := measured.Nodes[index[leaves[1]]].LoopOffsets
			if len(o) == 0 {
				t.Fatal("the loop takes no room")
			}
			x0, y0 := looped.TopLeft.X-o[geo.Left], looped.TopLeft.Y-o[geo.Top]
			x1, y1 := looped.TopLeft.X+looped.Width+o[geo.Right], looped.TopLeft.Y+looped.Height+o[geo.Bottom]
			for _, leaf := range []*layoutgraph.Node{leaves[0], leaves[2]} {
				n := candidate.Nodes[index[leaf]]
				if n.TopLeft.X < x1 && x0 < n.TopLeft.X+n.Width && n.TopLeft.Y < y1 && y0 < n.TopLeft.Y+n.Height {
					t.Errorf("node %d at %v stands in the room of the loop of node %d at %v", n.ID, *n.TopLeft, looped.ID, *looped.TopLeft)
				}
			}
		})
	}
}
