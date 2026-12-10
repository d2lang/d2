package layoutgraph

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestSmallOverlapPairsMatchOrderedSweep(t *testing.T) {
	rng := rand.New(rand.NewPCG(72, 145))
	for trial := 0; trial < 400; trial++ {
		count := rng.IntN(129)
		padding := float64(rng.IntN(4) * 50)
		tx := &Transaction{commitScratch: &commitScratch{
			overlapCandidates: make([][]int, count),
			overlapBoxes:      make([]transactionBox, count),
			dirtyNodeMarks:    make([]bool, count),
		}}
		maxLeft := math.Inf(-1)
		for i := range count {
			if rng.IntN(7) == 0 {
				continue // an unpositioned node
			}
			x, y := float64(rng.IntN(8)*50), float64(rng.IntN(9)*50)
			n := &Node{TopLeft: &geo.Point{X: x, Y: y}, Width: float64(rng.IntN(3) * 25), Height: float64(rng.IntN(5) * 25)}
			if len(tx.overlapSweepNodes) > 0 && rng.IntN(9) == 0 {
				n = tx.overlapSweepNodes[rng.IntN(len(tx.overlapSweepNodes))].node
			}
			x, y = n.TopLeft.X, n.TopLeft.Y
			maxLeft = max(maxLeft, x)
			tx.overlapBoxes[i] = transactionBox{x, y, x + n.Width, y + n.Height}
			tx.dirtyNodeMarks[i] = rng.IntN(3) == 0
			tx.overlapSweepNodes = append(tx.overlapSweepNodes, transactionSweepNode{node: n, index: i})
		}
		dirtyOnly := trial%2 == 0
		sweep := slices.Clone(tx.overlapSweepNodes)
		slices.SortStableFunc(sweep, func(a, b transactionSweepNode) int {
			if a.node.TopLeft.X < b.node.TopLeft.X {
				return -1
			}
			if a.node.TopLeft.X > b.node.TopLeft.X {
				return 1
			}
			return 0
		})
		wantRows := make([][]int, count)
		var active []transactionSweepNode
		var wantUnits int64
		for _, current := range sweep {
			wantUnits++
			kept := active[:0]
			for _, other := range active {
				wantUnits++
				if other.node.TopLeft.X+other.node.Width+padding < current.node.TopLeft.X {
					continue
				}
				kept = append(kept, other)
				if dirtyOnly && !tx.dirtyNodeMarks[other.index] && !tx.dirtyNodeMarks[current.index] {
					continue
				}
				if !transactionBoxesMayInteract(other.node, current.node, padding) {
					continue
				}
				wantRows[other.index] = append(wantRows[other.index], current.index)
				wantRows[current.index] = append(wantRows[current.index], other.index)
			}
			active = append(kept, current)
		}
		gotUnits := tx.collectSmallOverlapPairs(dirtyOnly, padding, maxLeft)
		if gotUnits != wantUnits {
			t.Fatalf("trial %d: work units %d, want %d", trial, gotUnits, wantUnits)
		}
		var wantLists []int32
		for i, row := range wantRows {
			slices.Sort(row)
			if !slices.Equal(row, tx.overlapCandidates[i]) {
				t.Fatalf("trial %d row %d: %v, want %v", trial, i, tx.overlapCandidates[i], row)
			}
			if len(row) > 0 {
				wantLists = append(wantLists, int32(i))
			}
		}
		if !slices.Equal(tx.candidateLists, wantLists) {
			t.Fatalf("trial %d list order %v, want %v", trial, tx.candidateLists, wantLists)
		}
	}
}

func TestSmallOverlapScanDispatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		gap  float64
		want bool
	}{
		{"compact columns", 2, true},
		{"overlapping horizontal neighbors", 80, true},
		{"separated horizontal boxes", 1600, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := &Transaction{commitScratch: &commitScratch{}}
			for i := range 100 {
				n := &Node{TopLeft: &geo.Point{X: float64(i) * tc.gap}, Width: 32}
				tx.overlapSweepNodes = append(tx.overlapSweepNodes, transactionSweepNode{node: n, index: i})
			}
			if maxLeft, got := tx.smallOverlapScan(500); got != tc.want || maxLeft != 99*tc.gap {
				t.Fatalf("dispatch = (%v, %t), want (%v, %t)", maxLeft, got, 99*tc.gap, tc.want)
			}
		})
	}
}
