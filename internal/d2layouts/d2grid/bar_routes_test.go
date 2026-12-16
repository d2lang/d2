package d2grid

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2graph"
)

func TestBarRouteSelection(t *testing.T) {
	const source = `grid-map: |
  bar bar bar bar bar bar
  a   b   c   d   e   f
  u   v   w   x   y   z
|
a -> bar
b -> bar
bar -> b: reply
bar -> c: labeled
d.shape: circle
d -> bar
bar -> y
e -> bar
e -> bar
bar -> f
`
	for _, gap := range []string{"40", "0"} {
		t.Run("gap "+gap, func(t *testing.T) {
			g := mapGraph(t, source+"vertical-gap: "+gap)
			_, err := PlaceCells(t.Context(), g, nil, CrossLinks{}, func(ctx context.Context, g *d2graph.Graph, edges []*d2graph.Edge) error {
				if len(edges) != len(g.Edges) {
					t.Fatalf("custom router received %d of %d edges", len(edges), len(g.Edges))
				}
				for _, e := range edges {
					if len(e.Route) != 0 {
						t.Errorf("%s was routed before the custom router ran", e.AbsID())
					}
					// Only a and f face the bar with an unobstructed, unshared connection.
					want := gap != "0" && (e.Src.ID == "a" || e.Dst.ID == "f")
					if got := BarRoute(ctx, e) != nil; got != want {
						t.Errorf("%s has direct route %t, want %t", e.AbsID(), got, want)
					}
				}
				return RouteEdges(ctx, g, edges)
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAutomaticBarColumn(t *testing.T) {
	g := mapGraph(t, `grid-columns: 3
a; b; c; bar; x; y; z
a -> bar -> x
b -> bar -> y
c -> bar -> z`)
	g.Root.Children["bar"].Height = 200 // three 40px rows and two 40px gaps
	if err := Layout(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	for _, e := range g.Edges {
		cell := e.Src
		if cell.ID == "bar" {
			cell = e.Dst
		}
		if r := e.Route; len(r) != 2 || r[0].Y != cell.Center().Y || r[1].Y != r[0].Y {
			t.Errorf("%s: want horizontal route through y=%g, got %v", e.AbsID(), cell.Center().Y, r)
		}
	}
}
