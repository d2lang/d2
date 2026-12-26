package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Both placements initially share an arrival in their tighter channels. The
// complete routed alternatives separate those arrows without a crossing.
func TestCompactSpacingComparesFinishedRoutes(t *testing.T) {
	for name, links := range map[string]string{
		"long bypass": `Parse -> Ship
Scan -> Test
Parse -> Test
Check -> Scan
Check -> Test
Fetch -> Build
Fetch -> Check
Fetch -> Test
Scan -> Build
Test -> Ship
Build -> Test`,
		"merge": `Parse -> Scan
Parse -> Ship
Fetch -> Parse
Build -> Test
Scan -> Ship
Fetch -> Check
Scan -> Build
Build -> Ship`,
	} {
		t.Run(name, func(t *testing.T) {
			source := "layout: hierarchical\ndirection: down\nvars: {d2-config: {data: {tala-seeds: [1;2;3]}}}\n" + links
			diagram := compileRoutingDiagram(t, t.Context(), source, 1, nil)
			shapes := make(map[string]d2target.Shape, len(diagram.Shapes))
			for _, n := range diagram.Shapes {
				shapes[n.ID] = n
			}
			tips := make(map[geo.Point]string)
			for _, edge := range diagram.Connections {
				tip := *edge.Route[len(edge.Route)-1]
				if previous, ok := tips[tip]; ok {
					t.Fatalf("%s and %s share an arrival at %v", previous, edge.ID, tip)
				}
				tips[tip] = edge.ID
			}
			for id, hits := range d2target.ConnectionCrossings(diagram.Connections, shapes, false, nil) {
				if len(hits) != 0 {
					t.Fatalf("finished edge %v has %d crossings", id, len(hits))
				}
			}
		})
	}
}

// Compacting a dense skip-layer hierarchy must not be accepted directly when it
// merges previously separate shafts without reducing hidden terminals; deferring
// to finished-route comparison keeps all arrivals distinct.
func TestCompactHierarchyDefersSharedShaftRegression(t *testing.T) {
	const source = `direction: right
L0_0: L0.0
L0_1: L0.1
L0_2: L0.2
L1_0: L1.0
L1_1: L1.1
L1_2: L1.2
L2_0: L2.0
L2_1: L2.1
L2_2: L2.2
L3_0: L3.0
L3_1: L3.1
L3_2: L3.2
L4_0: L4.0
L4_1: L4.1
L4_2: L4.2
L0_0 -> L1_0
L0_0 -> L1_1
L0_0 -> L2_2
L0_1 -> L1_1
L0_1 -> L1_2
L0_2 -> L1_2
L0_2 -> L1_0
L0_2 -> L2_1
L1_0 -> L2_0
L1_0 -> L2_1
L1_1 -> L2_1
L1_1 -> L2_2
L1_1 -> L3_0
L1_2 -> L2_2
L1_2 -> L2_0
L2_0 -> L3_0
L2_0 -> L3_1
L2_0 -> L4_2
L2_1 -> L3_1
L2_1 -> L3_2
L2_2 -> L3_2
L2_2 -> L3_0
L2_2 -> L4_1
L3_0 -> L4_0
L3_0 -> L4_1
L3_1 -> L4_1
L3_1 -> L4_2
L3_2 -> L4_2
L3_2 -> L4_0`
	diagram := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	tips := make(map[geo.Point]string)
	for _, edge := range diagram.Connections {
		tip := *edge.Route[len(edge.Route)-1]
		if previous, ok := tips[tip]; ok {
			t.Fatalf("%s and %s share a hidden arrival at %v", previous, edge.ID, tip)
		}
		tips[tip] = edge.ID
	}
}
