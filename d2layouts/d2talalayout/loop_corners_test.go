package d2talalayout_test

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
)

// compileDefaultMode lays source out the way `d2 --layout=tala` does when the
// diagram asks for nothing more: default seeds, and no direction or hierarchy
// beyond what the source declares.
func compileDefaultMode(t *testing.T, source string) *d2target.Diagram {
	t.Helper()
	layout := func(ctx context.Context, g *d2graph.Graph) error {
		return d2talalayout.Layout(ctx, g, nil)
	}
	diagram, _, err := d2lib.Compile(t.Context(), source, &d2lib.CompileOptions{
		Layout:         new("tala"),
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return diagram
}

// routeBends counts the corners of every route in the diagram.
func routeBends(diagram *d2target.Diagram) int {
	bends := 0
	for _, connection := range diagram.Connections {
		bends += len(connection.Route) - 2
	}
	return bends
}

// The opposite corners of a four-step loop were clustered as twins and stacked
// 20 apart. That left the other two steps on one row beside the pair and bent
// every connection. Each step now takes its own corner of a ring.
func TestLoopStepsAreNotStackedAsTwins(t *testing.T) {
	for name, source := range map[string]string{
		"ring":           "draft -> review -> approve -> publish -> draft",
		"labelled close": "Stage One -> Stage Two -> Stage Three -> Stage Four\nStage Four -> Stage One: repeat",
	} {
		t.Run(name, func(t *testing.T) {
			diagram := compileDefaultMode(t, source)
			if bends := routeBends(diagram); bends != 0 {
				t.Fatalf("a four-step loop has %d bends, want every connection straight", bends)
			}
		})
	}
}
