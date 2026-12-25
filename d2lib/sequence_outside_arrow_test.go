package d2lib

import (
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/util-go/go2"
)

// TALA routes an arrow into a nested sequence around its finished timeline.
func TestSequenceOutsideArrow(t *testing.T) {
	const table = "App -> orders: Insert\norders: {shape: sql_table; id: int}\n"
	files := fstest.MapFS{"attempt.d2": {Data: []byte("shape: edge-group\nApp -> API: Upload\nAPI.log: Save attempt {shape: page}")}}
	for _, tc := range []struct{ name, input string }{
		{"mirrored table", "layout: sequence {mirrored: true}\n" + table},
		{"table after a checkpoint", "layout: sequence\n" + table + "later: {shape: sequence-diagram-checkpoint}"},
		{"repeated table", "layout: sequence\n" + table + "orders.again: {shape: actor}"},
		{"note in an imported frame", "layout: sequence\nFirst: @attempt\nApp -> API: Check\nSecond: @attempt\nSecond.API.log.label: Save retry"},
		{"wait", "layout: sequence\nApp -> API: Order\nApp -- App: Retry in 5s"},
		{"wait in the legacy layout", "shape: sequence_diagram\nApp -> API: Order\nApp -- App: Retry in 5s"},
	} {
		for from, src := range map[string]string{"shape": "Queue", "port": "Queue.out: {shape: port}\nQueue.out"} {
			t.Run(tc.name+" from a "+from, func(t *testing.T) {
				_, _, err := Compile(t.Context(), "Shop: {\n"+tc.input+"\n}\n"+src+" -> Shop.App", &CompileOptions{
					Layout:         go2.Pointer("tala"),
					LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
					RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
					FS:             files,
				})
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
