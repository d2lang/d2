package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestHierarchyFlexibleRanksKeepForwardRoutesMonotone(t *testing.T) {
	for _, axis := range []struct {
		direction string
		project   func(*geo.Point) float64
	}{
		{"down", func(p *geo.Point) float64 { return p.Y }},
		{"up", func(p *geo.Point) float64 { return -p.Y }},
		{"right", func(p *geo.Point) float64 { return p.X }},
		{"left", func(p *geo.Point) float64 { return -p.X }},
	} {
		t.Run(axis.direction, func(t *testing.T) {
			const input = `
Commit -> Build -> Package -> Deploy
Commit -> Lint -> Audit
Rules -> Verify -> Audit
Build -> Verify`
			diagram := compileRoutingDiagram(t, t.Context(), "layout: hierarchical\ndirection: "+axis.direction+input, 1, nil)
			if crossings := fanRouteCrossings(diagram.Connections); crossings != 0 {
				t.Errorf("got %d interior crossings on a planar workflow", crossings)
			}
			for _, e := range diagram.Connections {
				for i := 1; i < len(e.Route); i++ {
					if axis.project(e.Route[i]) < axis.project(e.Route[i-1]) {
						t.Errorf("%s -> %s runs against %s between %v and %v", e.Src, e.Dst, axis.direction, e.Route[i-1], e.Route[i])
					}
				}
			}
		})
	}
}

func TestHierarchyReordersTwoRowsWithoutCrossingTheirFanEdges(t *testing.T) {
	const edges = `
Build -> Release
Change -> Code
Review -> Release
Change -> Policy
Code -> Build
Code -> Test
Test -> Release
Change -> Schema
Code -> Review
Schema -> Review
Policy -> Review`
	for _, direction := range []string{"down", "right"} {
		diagram := compileRoutingDiagram(t, t.Context(), "layout: hierarchical\ndirection: "+direction+edges, 1, nil)
		if got := fanRouteCrossings(diagram.Connections); got != 0 {
			t.Errorf("%s: got %d crossings", direction, got)
		}
	}
}
