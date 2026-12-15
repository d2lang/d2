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
