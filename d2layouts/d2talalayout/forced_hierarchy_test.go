package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
)

// The fast path belongs to the board that requested ranks. A local
// direction or a hierarchy on one child cannot opt in its siblings.
func TestForcedHierarchyScope(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"automatic", "a -> b"},
		{"direction only", "direction: right\na -> b"},
		{"orthogonal", "layout: orthogonal\na -> b"},
		{"one child", "box: {layout: hierarchical; a -> b}\nbox.b -> c"},
		{"own curve solver", "layout: hierarchical {orthogonal: false}\na -> b"},
		{"incompatible child", "layout: hierarchical\nbox: {layout: orthogonal; a -> b}\nbox.b -> c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileAuditD2Graph(t, tc.source)
			before := snapshotD2Graph(t, g)
			if ok, err := layoutForcedHierarchy(t.Context(), g, 1, nil); err != nil || ok {
				t.Fatalf("handled = %t, error = %v", ok, err)
			}
			before.assertUnchanged(t, g)
		})
	}
}

func TestForcedHierarchyIndependentBoards(t *testing.T) {
	const source = `layout: hierarchical
West <-> East
layers: {
  West: {
    Gateway -> API
    layers: {API: {Client -> Worker}}
  }
  East: {
    Gateway -> Worker
    steps: {Scaling: {Worker -> Cache}}
  }
}
layers.*.layout: hierarchical
`
	for _, deep := range []bool{false, true} {
		src := source
		if deep {
			src += "layers.*.layers.*.layout: hierarchical\nlayers.*.steps.*.layout: hierarchical\n"
		}
		g := compileAuditD2Graph(t, src)
		west, east := g.Layers[0], g.Layers[1]
		for _, board := range []*d2graph.Graph{g, west, east, west.Layers[0], east.Steps[0]} {
			want := deep || board == g || board == west || board == east
			if nestedhints.WantsHierarchy(t.Context(), board.Root) != want {
				t.Fatalf("deep = %t, board %q should have forced hierarchy = %t", deep, board.Name, want)
			}
		}
	}
}

func TestForcedHierarchyInNestedLayout(t *testing.T) {
	for _, tc := range []struct {
		name, prefix   string
		parent, forced bool
	}{
		{"automatic", "", false, false},
		{"ranked", "layout: hierarchical\n", false, true},
		{"inherited", "", true, true},
		{"orthogonal override", "layout: orthogonal\n", true, false},
		{"auto override", "layout: auto\n", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.parent {
				ctx = nestedhints.WithHierarchy(ctx, true)
			}
			g := compileAuditD2Graph(t, tc.prefix+"panel: {layout: grid {columns: 2}; one: {a -> b}; two: {c -> d}}\npanel -> end\nlegend: {layout: sequence; near: bottom-center; p -> q: Legend}")
			var panel, legend bool
			layout := func(ctx context.Context, part *d2graph.Graph) error {
				if part != g {
					if part.Root.IsSequenceDiagram() {
						legend = true
					} else {
						panel = true
					}
				}
				if nestedhints.InHierarchy(ctx) != tc.forced || nestedhints.WantsHierarchy(ctx, part.Root) != tc.forced {
					t.Fatalf("unexpected rank hint on %d objects", len(part.Objects))
				}
				return DefaultLayout(ctx, part)
			}
			if err := d2layouts.LayoutNested(ctx, g, d2layouts.NestedGraphInfo(g.Root), layout, RouteEdges); err != nil {
				t.Fatal(err)
			}
			if !panel || !legend {
				t.Fatalf("nested calls for grid = %v, detached sequence = %v", panel, legend)
			}
			if nestedhints.InHierarchy(ctx) != tc.parent {
				t.Fatal("nested scope changed its caller")
			}
		})
	}
}

func TestForcedHierarchyCancelBeforeCommit(t *testing.T) {
	const source = "layout: hierarchical\nrouter -> west.a -> west.b -> sink\nwest.direction: right\nrouter -> east.a -> east.b -> sink\nwest.b -> east.a: replication"
	probe := &cancelAfterContext{Context: t.Context()}
	g := compileAuditD2Graph(t, source)
	if ok, err := layoutForcedHierarchy(probe, g, 1, nil); err != nil || !ok {
		t.Fatalf("ranked drawing was declined, error = %v", err)
	}
	for _, at := range []int{1, probe.checks / 2, probe.checks} {
		ctx, cancel := context.WithCancel(t.Context())
		g := compileAuditD2Graph(t, source)
		before := snapshotD2Graph(t, g)
		_, err := layoutForcedHierarchy(&cancelAfterContext{Context: ctx, cancel: cancel, after: at}, g, 1, nil)
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("check %d of %d returned %v", at, probe.checks, err)
		}
		before.assertUnchanged(t, g)
	}
}
