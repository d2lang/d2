package routing

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// The narrower top face cannot keep its original two arrivals at the leaf
// centers with a full corner setback. A paired move can preserve both axes.
// With safe, unmodified ports the display's existing alignment is preserved.
func TestSiblingThroughLanes(t *testing.T) {
	for _, scenario := range []string{"clear", "blocked", "already roomy"} {
		t.Run(scenario, func(t *testing.T) {
			g, box := corridorFixture()
			root, end := box(10, 0, 100, 64), box(5, 280, 120, 64)
			var before, after []*layoutgraph.Edge
			input, output := []float64{23, 100}, []float64{23, 100}
			if scenario == "already roomy" {
				input, output = []float64{27, 91}, []float64{29, 100}
			}
			for i, leaf := range []struct{ x, width float64 }{{0, 46}, {66, 68}} {
				mid := box(leaf.x, 120, leaf.width, 96)
				a, b := g.Connect(root, mid), g.Connect(end, mid)
				a.TargetArrowhead, b.SourceArrowhead = layoutgraph.TriangleArrowhead, layoutgraph.TriangleArrowhead
				a.Points = shortcutTestPoints(input[i], 64, input[i], 120)
				b.Points = shortcutTestPoints(output[i], 280, output[i], 216)
				before, after = append(before, a), append(after, b)
			}
			if scenario == "blocked" {
				box(26, 242, 4, 6)
			}
			if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			for i := range before {
				lane := []float64{26, 94}[i]
				wantIn, wantOut := lane, lane
				if scenario == "already roomy" {
					wantIn, wantOut = input[i], output[i]
				} else if scenario == "blocked" && i == 0 {
					// The interior fan moved the upper half. An obstruction
					// on the lower half must decline the paired change.
					wantIn, wantOut = 28, 23
				}
				if before[i].Points[1].X != wantIn || after[i].Points[1].X != wantOut {
					t.Errorf("branch %d enters and leaves at %v and %v, want %v and %v", i, before[i].Points[1].X, after[i].Points[1].X, wantIn, wantOut)
				}
			}
		})
	}
}
