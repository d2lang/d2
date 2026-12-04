package d2talalayout

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

// twoPartsInARow is a part whose label reaches over its right-hand neighbour,
// 20 away, and that neighbour.
func twoPartsInARow() []*diagramPart {
	return []*diagramPart{
		{
			items:  []partItem{{span: partSpan{0, 0, 50, 50}}, {span: partSpan{40, 20, 140, 40}, text: true}},
			shapes: partSpan{0, 0, 50, 50},
		},
		{
			items:  []partItem{{span: partSpan{70, 0, 120, 50}}},
			shapes: partSpan{70, 0, 120, 50},
		},
	}
}

// The neighbour moves right exactly far enough to keep the label 20 away, in
// either candidate: in a column of its own it moves with that column.
func TestSeparatePartsMovesTheLeastDistance(t *testing.T) {
	for _, rows := range []bool{true, false} {
		parts := twoPartsInARow()
		guard, err := limits.NewWorkGuard(t.Context(), "test", 100)
		if err != nil {
			t.Fatal(err)
		}
		moved, err := separateParts(parts, rows, guard)
		if err != nil || !moved {
			t.Fatalf("rows %v: moved %v, error %v", rows, moved, err)
		}
		if parts[0].dx != 0 || parts[0].dy != 0 || parts[1].dx != 90 || parts[1].dy != 0 {
			t.Fatalf("rows %v: moves (%v, %v) and (%v, %v), want only the neighbour 90 right",
				rows, parts[0].dx, parts[0].dy, parts[1].dx, parts[1].dy)
		}
	}
}

// A part wider than the two below it overlaps both horizontally, so the three
// make one column. Moving down within that column, the right-hand part must
// not step below the label of the part beside it, out of their row: it only
// keeps its distance from that part. Moving right within their row clears the
// label as before.
func TestSeparatePartsMoveOnlyPastPartsInTheirWay(t *testing.T) {
	for _, rows := range []bool{true, false} {
		parts := append(twoPartsInARow(), &diagramPart{
			items:  []partItem{{span: partSpan{0, -70, 200, -20}}},
			shapes: partSpan{0, -70, 200, -20},
		})
		guard, err := limits.NewWorkGuard(t.Context(), "test", 100)
		if err != nil {
			t.Fatal(err)
		}
		moved, err := separateParts(parts, rows, guard)
		if err != nil {
			t.Fatal(err)
		}
		want := 0.
		if rows {
			want = 90
		}
		if moved != rows || parts[1].dx != want || parts[1].dy != 0 || parts[0].dx != 0 || parts[0].dy != 0 || parts[2].dx != 0 || parts[2].dy != 0 {
			t.Fatalf("rows %v: moved %v, moves (%v, %v), (%v, %v) and (%v, %v); want the right-hand part %v right and nothing else",
				rows, moved, parts[0].dx, parts[0].dy, parts[1].dx, parts[1].dy, parts[2].dx, parts[2].dy, want)
		}
	}
}

// Past its work limit the separation gives up and reports it, so the trial
// keeps the selection.
func TestSeparatePartsStopsAtItsWorkLimit(t *testing.T) {
	guard, err := limits.NewWorkGuard(t.Context(), "test", 1)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := separateParts(twoPartsInARow(), true, guard)
	if err == nil || moved {
		t.Fatalf("moved %v, error %v; want no move and the work limit's error", moved, err)
	}
}

// The trial changes the drawing only when it finishes within its work limit.
// Below the smallest limit at which it changes the selection, the selection
// stands, even where the first candidate finished and beat it; at that limit
// the drawing is the one the trial gives without a limit. Here the second
// candidate wins, so a trial that kept a finished first candidate would end
// the search on a different drawing.
func TestPartLabelTrialKeepsTheSelectionPastItsWorkLimit(t *testing.T) {
	var source strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&source, "a%d -> b%d: label number %d is fairly long\n", i, i, i)
	}
	input, err := newSeedInput(t.Context(), handoffGraph(t, source.String()))
	if err != nil {
		t.Fatal(err)
	}
	graph, err := runSeed(t.Context(), input, DefaultOptions().Seeds[0])
	if err != nil {
		t.Fatal(err)
	}
	selected, err := evaluateSeedResult(t.Context(), input, graph)
	if err != nil {
		t.Fatal(err)
	}
	trial := func(workLimit int64) seedResult {
		t.Helper()
		result, err := clearPartLabels(t.Context(), input, selected, workLimit)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	unlimited := trial(maxPartLabelWork)
	if unlimited.graph == selected.graph {
		t.Fatal("the labels of this drawing must make the trial move its parts")
	}
	low, high := int64(0), int64(maxPartLabelWork)
	for low < high {
		if mid := low + (high-low)/2; trial(mid).graph == selected.graph {
			low = mid + 1
		} else {
			high = mid
		}
	}
	t.Logf("the trial needs %d comparisons", high)
	smallest := trial(high)
	for i, n := range smallest.graph.Nodes {
		if want := unlimited.graph.Nodes[i].TopLeft; *n.TopLeft != *want {
			t.Fatalf("at %d comparisons, the smallest limit that changes the selection, shape %v is at %v; without a limit it is at %v",
				high, n.ID, *n.TopLeft, *want)
		}
	}
}
