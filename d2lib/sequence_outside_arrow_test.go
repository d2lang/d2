package d2lib

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/util-go/go2"
)

// TALA routes an arrow into a nested sequence around its finished timeline.
func TestSequenceOutsideArrow(t *testing.T) {
	const table = "App -> orders: Insert\norders: {shape: sql_table; id: int}\n"
	for _, tc := range []struct{ name, input string }{
		{"mirrored table", "layout: sequence {mirrored: true}\n" + table},
		{"table after a checkpoint", "layout: sequence\n" + table + "later: {shape: sequence-diagram-checkpoint}"},
		{"repeated table", "layout: sequence\n" + table + "orders.again: {shape: actor}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Compile(t.Context(), "Shop: {\n"+tc.input+"\n}\nQueue -> Shop.App", &CompileOptions{
				Layout:         go2.Pointer("tala"),
				LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
				RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
