package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestHierarchyConditionalBranchesKeepDistinctPorts(t *testing.T) {
	for _, direction := range []string{"down", "up", "right", "left"} {
		t.Run(direction, func(t *testing.T) {
			source := "layout: hierarchical\ndirection: " + direction + `
vars: {d2-config: {data: {tala-seeds: [1;2;3]}}}
Request -> Check: plain
Request -> Check: signed
Check -> Store: accepted
Check -> Store: skipped
Request -> Store: cached`
			d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
			from, to := map[geo.Point]bool{}, map[geo.Point]bool{}
			straight := 0
			for _, edge := range d.Connections {
				p := edge.Route
				if from[*p[0]] || to[*p[len(p)-1]] {
					t.Fatalf("%s shares a terminal with another labeled branch", edge.ID)
				}
				from[*p[0]], to[*p[len(p)-1]] = true, true
				if len(p) == 2 {
					straight++
				}
			}
			if (direction == "down" || direction == "up") && straight < 3 {
				t.Errorf("found %d clear straight lanes, want at least three", straight)
			}
		})
	}
}
