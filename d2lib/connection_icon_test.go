package d2lib

import (
	"context"
	"testing"

	d2log "github.com/d2lang/d2/internal/log"
)

func TestMovingIconSurvivesParallelEdgeRenumbering(t *testing.T) {
	const source = `a -> b: first {icon.style.animated: 1/s}
a -> b: second {icon.style.animated: 2/s}
steps: {
  remove: {(a -> b)[0]: null}
  replace: {
    (a -> b)[1]: null
    a -> b: third {icon.style.animated: 3/s}
  }
}`
	calls := 0
	board, graph, err := Compile(d2log.WithDefault(context.Background()), source, dagreCompileOptions(&calls))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"(a -> b)[1]", ""} {
		e := board.Steps[i].Connections[0]
		sourceID := []string{"(a -> b)[1]", "(a -> b)[0]"}[i]
		if got := graph.Steps[i].Edges[0].SourceID(); got != sourceID {
			t.Fatalf("step %d: selector %q, want %q", i, got, sourceID)
		}
		if e.ID != "(a -> b)[0]" || e.IconAnimation.PreviousID == nil || *e.IconAnimation.PreviousID != want {
			t.Fatalf("step %d: edge %q label %q has icon predecessor %+v, want %q", i, e.ID, e.Label, e.IconAnimation, want)
		}
	}
}
