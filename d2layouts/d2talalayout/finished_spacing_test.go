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
			source := "shape: hierarchy\ndirection: down\nvars: {d2-config: {data: {tala-seeds: [1;2;3]}}}\n" + links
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
