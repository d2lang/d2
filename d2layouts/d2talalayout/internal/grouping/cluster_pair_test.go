package grouping

import (
	"testing"

	"github.com/d2lang/d2/lib/shape"
)

// Two leaves that each share several connections with one hub are left
// unclustered, so that placement can put them on opposite sides of it.
func TestAddClustersLeavesMultiplyConnectedPairApart(t *testing.T) {
	g, _ := arrowTestGraph(3, [2]int{1, 0}, [2]int{1, 0}, [2]int{2, 0}, [2]int{2, 0})
	addTestClusters(t, g)
	if len(g.Clusters) != 0 {
		t.Fatalf("got %d clusters for a multiply connected pair, want none", len(g.Clusters))
	}
}

// The exception covers such a pair only. Three of those leaves still form a
// row, and so does a pair with one connection each.
func TestAddClustersGroupsOtherLeaves(t *testing.T) {
	for name, tc := range map[string]struct {
		nodes  int
		arrows [][2]int
		want   int
	}{
		"three multiply connected leaves": {4, [][2]int{{1, 0}, {1, 0}, {2, 0}, {2, 0}, {3, 0}, {3, 0}}, 3},
		"singly connected pair":           {3, [][2]int{{1, 0}, {2, 0}}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := arrowTestGraph(tc.nodes, tc.arrows...)
			addTestClusters(t, g)
			if len(g.Clusters) != 1 {
				t.Fatalf("got %d clusters, want 1", len(g.Clusters))
			}
			for _, cluster := range g.Clusters {
				if len(cluster.Nodes) != tc.want {
					t.Fatalf("got %d nodes in the cluster, want %d", len(cluster.Nodes), tc.want)
				}
			}
		})
	}
}

func TestAddClustersDiamondNeighbors(t *testing.T) {
	for _, tc := range []struct {
		name         string
		nodes        int
		arrows       [][2]int
		wantClusters int
	}{
		{"two leaves", 3, [][2]int{{0, 1}, {0, 2}}, 0},
		{"three leaves and an input", 5, [][2]int{{4, 0}, {0, 1}, {0, 2}, {0, 3}}, 0},
		{"more edges than corners", 6, [][2]int{{5, 0}, {0, 1}, {0, 2}, {0, 3}, {0, 4}}, 1},
		{"branches rejoin", 4, [][2]int{{0, 1}, {0, 2}, {1, 3}, {2, 3}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, nodes := arrowTestGraph(tc.nodes, tc.arrows...)
			nodes[0].SetShape(shape.DIAMOND_TYPE)
			addTestClusters(t, g)
			if got := len(g.Clusters); got != tc.wantClusters {
				t.Fatalf("got %d clusters, want %d", got, tc.wantClusters)
			}
		})
	}
}
