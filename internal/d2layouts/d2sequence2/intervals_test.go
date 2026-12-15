package sequencediagram

import (
	"math"
	"testing"
)

func TestVerticalIndexKeepsEveryOverlap(t *testing.T) {
	// A long first delivery, an unrelated non-span child, a nested
	// interval, and later items whose arrival order differs from source.
	rows := [][2]float64{{10, 80}, {math.Inf(1), math.Inf(-1)}, {20, 40}, {5, 30}, {40, 60}, {75, 90}, {100, 110}}
	index := indexIntervals(len(rows), func(i int) (float64, float64) { return rows[i][0], rows[i][1] })
	for top := -5.; top < 120; top++ {
		for _, height := range []float64{0.5, 5, 60} {
			start, end := index.window(top, top+height)
			for i, row := range rows {
				if row[0] < top+height && row[1] > top && (i < start || i >= end) {
					t.Fatalf("window [%d,%d) lost row %d for [%g,%g)", start, end, i, top, top+height)
				}
			}
		}
	}
	if start, end := index.window(90, 100); start != end {
		t.Fatalf("touching endpoints are disjoint, got [%d,%d)", start, end)
	}
}

func TestVerticalIndexRetainsMovedLabels(t *testing.T) {
	rows := [][2]float64{{1, 3}, {4, 9}, {8, 12}, {18, 22}, {23, 27}}
	index := indexIntervals(len(rows), func(i int) (float64, float64) { return rows[i][0], rows[i][1] })
	for _, i := range []int{1, 4, 2, 0} {
		rows[i] = [2]float64{float64(22 - i*5), float64(32 - i*5)}
		index.include(i, rows[i][0], rows[i][1])
		for top := 0.; top < 35; top++ {
			start, end := index.window(top, top+1)
			for j, row := range rows {
				if row[0] < top+1 && row[1] > top && (j < start || j >= end) {
					t.Fatalf("after moving %d, [%d,%d) missed row %d at %g", i, start, end, j, top)
				}
			}
		}
	}
}
