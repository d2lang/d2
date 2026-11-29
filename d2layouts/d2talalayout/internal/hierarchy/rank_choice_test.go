package hierarchy

import (
	"slices"
	"testing"
)

// Both ends of the side branch must move together: increasing the weight of
// its internal edge forces a tight span in every optimal ranking.
func TestLatestRanksMoveTightBlocksTogether(t *testing.T) {
	g, nodes := newDirectedGraph(8, [][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 4}, {4, 5},
		{0, 6}, {6, 7}, {7, 5},
	})
	g.Edges[6].SetHierarchyRankWeight(5)
	for i := range 2 {
		ranks, err := rankDAGForPlacement(t.Context(), g, true)
		if err != nil {
			t.Fatal(err)
		}
		want := []int{0, 1, 2, 3, 4, 5, 3, 4}
		for index, node := range nodes {
			if got := ranks.nodeToLevel[node]; got != want[index] {
				t.Fatalf("ordering %d, node %d: level %d, want %d", i, index, got, want[index])
			}
		}
		slices.Reverse(g.Nodes)
		slices.Reverse(g.Edges)
	}
}

func TestFeedbackUsesEntryAndExitOfComponent(t *testing.T) {
	for _, edgeOrder := range [][][2]int{
		{{0, 2}, {2, 1}, {1, 3}, {1, 2}},
		{{1, 2}, {1, 3}, {2, 1}, {0, 2}},
	} {
		g, nodes := newDirectedGraph(4, edgeOrder)
		levels := preparedRankLevels(t, g, nodes)
		if want := []int{0, 2, 1, 3}; !slices.Equal(levels, want) {
			t.Fatalf("levels %v, want %v", levels, want)
		}
	}
}

func TestCoupledSwapsUntangleOpposingFans(t *testing.T) {
	for _, width := range []int{3, 4, 5} {
		levels := make(map[int][]*placementNode)
		for level := range 2 {
			for range width {
				levels[level] = append(levels[level], newPlacementNode(level, nil))
			}
		}
		for i := range width {
			levels[1][i].connect(levels[0][width/2])
			levels[1][width/2].connect(levels[0][i])
		}
		initializeRanks(levels)
		if err := untangleAdjacentLevels(t.Context(), levels); err != nil {
			t.Fatal(err)
		}
		var scratch crossingScratch
		remaining := scratch.countCrossings(scratch.crossLevelSegments(levels[0], false, true))
		if remaining != 0 {
			t.Fatalf("width %d: %d crossings remain", width, remaining)
		}
	}
}
