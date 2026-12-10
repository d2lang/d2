package hierarchy

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// RankedConnections takes the one-way connections between two children of
// the lowest scope that holds both ends, where the source writes the keyword
// on that scope, running in the scope's direction or down. A trial's ranks,
// a loop, a connection into the container's own shape and one without a
// single arrowhead rank nowhere.
func TestRankedConnections(t *testing.T) {
	g, frames, shapes := boundTestGraph()
	writeKeyword(g, frames[0])
	g.Directions[frames[0]] = geo.Left
	frames[1].ForceHierarchy = true
	connectFixedHierarchyTestEdge(g, shapes[0], shapes[0])
	connectFixedHierarchyTestEdge(g, frames[0], shapes[0])
	g.Connect(shapes[1], shapes[3])
	both := g.Connect(shapes[0], shapes[3])
	both.SourceArrowhead, both.TargetArrowhead = layoutgraph.TriangleArrowhead, layoutgraph.TriangleArrowhead
	back := g.Connect(shapes[3], shapes[0])
	back.SourceArrowhead = layoutgraph.TriangleArrowhead

	type ranked struct {
		from, to, fromBlock, toBlock, scope *layoutgraph.Node
		dir                                 geo.Orientation
	}
	check := func(want ...ranked) {
		t.Helper()
		got := RankedConnections(g)
		if len(got) != len(want) {
			t.Fatalf("%d ranked connections, want %d: %+v", len(got), len(want), got)
		}
		for i, c := range got {
			if w := want[i]; c.From != w.from || c.To != w.to || c.FromBlock != w.fromBlock || c.ToBlock != w.toBlock || c.Scope != w.scope || c.Direction != w.dir {
				t.Errorf("connection %d is %+v, want %+v", i, c, w)
			}
		}
	}
	inFrame := ranked{shapes[0], shapes[1], shapes[0], shapes[1], frames[0], geo.Left}
	check(
		inFrame,
		ranked{shapes[1], shapes[2], frames[0], frames[1], nil, geo.Bottom},
		ranked{shapes[0], shapes[3], frames[0], frames[1], nil, geo.Bottom},
	)
	// A trial ranks the diagram of its copy, which the source does not write.
	g.RootHierarchyKeyword = false
	check(inFrame)
	frames[0].HierarchyKeyword = false
	if got := RankedConnections(g); got != nil {
		t.Fatalf("ranked %+v without a keyword", got)
	}
}
