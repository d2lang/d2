package nestedhints

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2graph"
)

func TestLayoutHintsContextScoping(t *testing.T) {
	g1 := d2graph.NewGraph()
	g2 := d2graph.NewGraph()
	hints := &LayoutHints{
		Graph:      g1,
		RigidHosts: map[string]struct{}{"browser": {}},
	}

	ctx := WithLayoutHints(context.Background(), hints)
	if got := LayoutHintsFromContext(ctx, g1); got != hints {
		t.Fatalf("LayoutHintsFromContext(ctx, g1) = %v, want %v", got, hints)
	}
	if got := LayoutHintsFromContext(ctx, g2); got != nil {
		t.Fatalf("LayoutHintsFromContext(ctx, g2) = %v, want nil (must not leak to nested graph)", got)
	}
	if got := LayoutHintsFromContext(ctx, nil); got != nil {
		t.Fatalf("LayoutHintsFromContext(ctx, nil) = %v, want nil", got)
	}
	if got := LayoutHintsFromContext(nil, g1); got != nil {
		t.Fatalf("LayoutHintsFromContext(nil, g1) = %v, want nil", got)
	}
	if got := WithLayoutHints(context.Background(), nil); LayoutHintsFromContext(got, g1) != nil {
		t.Fatalf("expected nil hints from nil WithLayoutHints")
	}
}
