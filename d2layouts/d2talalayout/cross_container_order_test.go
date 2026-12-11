package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
)

// compileAndLayoutBoundTALA lays out dsl as compileAndLayoutNestedTALA does,
// but keeps the bound drawing where the nested trial's would win
// (boundDrawingKey). The tests of the bound placement check its drawing: on
// some of their diagrams, the nested trial's drawing wins with the change at
// issue or without it.
func compileAndLayoutBoundTALA(t *testing.T, dsl string) *d2graph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("bound.d2", strings.NewReader(dsl), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(log.WithDefault(t.Context()), boundDrawingKey{}, true)
	if err := d2layouts.LayoutNested(ctx, g, d2layouts.NestedGraphInfo(g.Root), DefaultLayout, RouteEdges); err != nil {
		t.Fatal(err)
	}
	return g
}
