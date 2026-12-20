package hierarchy

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// Verifies that DFS/multi-start crossing minimization escapes cluster-trapped
// initial orderings and is deterministic across repeated runs.
func TestOptimizeDirectedCrossingsMultiStartEscapesTrappedCluster(t *testing.T) {
	buildLevels := func() map[int][]*placementNode {
		// Three 2-rank columns A, B, C connected as A--B and B--C, initially
		// interleaved as [A, C, B] on every rank so reversing gives [B, C, A]
		// (leaving C trapped in the middle under both forward and reverse starts).
		makeRow := func(level int, baseID int64) []*placementNode {
			var row []*placementNode
			for i := 0; i < 6; i++ {
				n := layoutgraph.NewNode(layoutgraph.EntityID(baseID+int64(i)), 60, 40)
				row = append(row, newPlacementNode(level, n))
			}
			return row
		}
		// Columns in each level: 0,1 = A; 2,3 = C; 4,5 = B.
		l0 := makeRow(0, 10)
		l1 := makeRow(1, 20)
		l2 := makeRow(2, 30)
		link := func(upper, lower []*placementNode, u, v int) {
			lower[v].connect(upper[u])
		}
		// Vertical chains inside A (0,1), C (2,3), B (4,5) plus A<->B and B<->C bridges.
		for _, pair := range [][2]*[]*placementNode{{&l0, &l1}, {&l1, &l2}} {
			u, l := *pair[0], *pair[1]
			for i := 0; i < 6; i++ {
				link(u, l, i, i)
			}
			// A <-> B bridges across C.
			link(u, l, 1, 4)
			link(u, l, 4, 1)
			// B <-> C bridges.
			link(u, l, 5, 3)
			link(u, l, 3, 5)
		}
		byLevel := map[int][]*placementNode{0: l0, 1: l1, 2: l2}
		initializeRanks(byLevel)
		return byLevel
	}

	var scratch crossingScratch
	baseLevels := buildLevels()
	initialCross, _ := totalHierarchyCrossings(baseLevels, &scratch)

	multiLevels := buildLevels()
	if err := optimizeDirectedCrossings(context.Background(), multiLevels, true); err != nil {
		t.Fatal(err)
	}
	multiCross, _ := totalHierarchyCrossings(multiLevels, &scratch)
	if multiCross >= initialCross {
		t.Fatalf("expected multi-start crossing minimization to beat initial %d crossings, got %d", initialCross, multiCross)
	}

	// Verify determinism across repeated runs.
	repeatLevels := buildLevels()
	if err := optimizeDirectedCrossings(context.Background(), repeatLevels, true); err != nil {
		t.Fatal(err)
	}
	for lvl := 0; lvl < len(multiLevels); lvl++ {
		for i, pn := range multiLevels[lvl] {
			if repeatLevels[lvl][i].graphNode.ID != pn.graphNode.ID {
				t.Fatalf("non-deterministic ordering at level %d index %d: %d vs %d",
					lvl, i, pn.graphNode.ID, repeatLevels[lvl][i].graphNode.ID)
			}
		}
	}
}
