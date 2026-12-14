package d2lib

import (
	"context"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
)

func TestPortPlacementConstraints(t *testing.T) {
	const fixed = `direction: right
a: {left: 0; top: 0; send.shape: port}
b: {left: 500; top: 0; recv.shape: port}
a.send -> b.recv
`
	for _, tc := range []struct {
		name, input string
		want        []int
	}{
		{"fixed", fixed, []int{0}},
		{"legend", fixed + "key: {shape: text; left: 10; top: 230}", []int{0}},
		{"floating", fixed + "c.in.shape: port", []int{1}},
		{"auto icon", fixed + "b.icon: https://example.org/b.svg", []int{1}},
		{"auto label", fixed + "c: {shape: person; left: 200; top: 0}", []int{1}},
		{"ordinary edge", fixed + "a -> b", []int{1}},
		{"nested", "outer: {left: 0; top: 0; p.shape: port\n" + fixed +
			"blocker: {left: 250; top: 0; height: 100; in.shape: port}\n}\n" +
			"peer: {left: 900; top: 0; q.shape: port}\nouter.p -> peer.q", []int{1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Run TALA both times. A custom engine name keeps the full
			// set of projected edges, giving us the reference output.
			compile := func(engine string) (*d2target.Diagram, []int) {
				t.Helper()
				var counts []int
				d, _, err := Compile(t.Context(), tc.input, &CompileOptions{
					Layout: &engine, Ruler: layoutReuseTestRuler,
					LayoutFunc: func(ctx context.Context, g *d2graph.Graph) error {
						counts = append(counts, len(g.Edges))
						return d2talalayout.DefaultLayout(ctx, g)
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				return d, counts
			}
			got, counts := compile("tala")
			ref, full := compile("custom")
			if !slices.Equal(counts, tc.want) || full[len(full)-1] == 0 {
				t.Fatalf("projected edges = %v, want %v (full %v)", counts, tc.want, full)
			}
			// Config records the engine name each run asked for.
			ref.Config.LayoutEngine = got.Config.LayoutEngine
			assertExactDiagramAndSVG(t, got, ref)
		})
	}
}
