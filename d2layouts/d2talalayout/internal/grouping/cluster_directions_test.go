package grouping

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/lib/geo"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/internal/testlog"
)

// arrowTestGraph builds a flat graph of count nodes joined by one arrow per
// {from, to} pair of node indexes.
func arrowTestGraph(count int, arrows ...[2]int) (*layoutgraph.Graph, []*layoutgraph.Node) {
	g := layoutgraph.NewGraph()
	nodes := make([]*layoutgraph.Node, count)
	for i := range nodes {
		nodes[i] = layoutgraph.NewNode(int64(i+1), 5, 5)
		nodes[i].TopLeft = geo.NewPoint(float64(40*i), 0)
		g.AddNewNodeToContainer(nil, nodes[i])
	}
	for _, arrow := range arrows {
		g.Connect(nodes[arrow[0]], nodes[arrow[1]]).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	return g, nodes
}

func addTestClusters(t *testing.T, g *layoutgraph.Graph) {
	t.Helper()
	ctx := log.With(context.Background(), testlog.New(t))
	if err := AddClusters(ctx, g, 1, rand.New(rand.NewSource(1))); err != nil {
		t.Fatal(err)
	}
}

// Opposite corners of a directed four-cycle share both neighbors and both
// degrees. They are consecutive steps of the loop, not siblings: each feeds
// the neighbor that the other is fed by.
func TestAddClustersKeepsCycleCornersApart(t *testing.T) {
	g, _ := arrowTestGraph(4, [2]int{0, 1}, [2]int{1, 2}, [2]int{2, 3}, [2]int{3, 0})
	addTestClusters(t, g)
	if len(g.Clusters) != 0 {
		t.Fatalf("got %d clusters in a four-step cycle, want none", len(g.Clusters))
	}
}

// Two steps between one source and one sink point the same way at both, so
// they stay interchangeable.
func TestAddClustersGroupsParallelSteps(t *testing.T) {
	g, nodes := arrowTestGraph(4, [2]int{0, 1}, [2]int{0, 2}, [2]int{1, 3}, [2]int{2, 3})
	addTestClusters(t, g)
	if len(g.Clusters) != 1 {
		t.Fatalf("got %d clusters, want 1", len(g.Clusters))
	}
	for _, cluster := range g.Clusters {
		if len(cluster.Nodes) != 2 || !clusterHasNode(cluster, nodes[1]) || !clusterHasNode(cluster, nodes[2]) {
			t.Fatalf("the cluster does not hold exactly the two parallel steps")
		}
	}
}
