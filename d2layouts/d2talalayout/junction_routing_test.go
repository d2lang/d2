package d2talalayout

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
	"github.com/d2lang/d2/lib/geo"
)

func TestJunctionRoutingRetry(t *testing.T) {
	// Two leaves on opposite sides of a short host compete for a tap
	// near its left end. Only the leaf at x=20 can use a straight route.
	for _, tc := range []struct {
		name                string
		cx, dx              float64
		retryBetter, cancel bool
	}{
		{"improves", -40, 20, true, false},
		{"worsens", 20, -40, false, false},
		{"canceled", -40, 20, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			const src = "a -> b\n(a -> b)[0] -> c: one\n(a -> b)[0] -> d: two"
			g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
			if err != nil {
				t.Fatal(err)
			}
			original := slices.Clone(g.Edges)
			for _, o := range g.Objects {
				o.Box = geo.NewBox(&geo.Point{}, 40, 30)
			}
			for _, e := range g.Edges[1:] {
				e.LabelDimensions = d2target.TextDimensions{Width: 30, Height: 16}
			}

			// Fix just the shape positions and the host. The port router
			// chooses the taps and routes and positions both captions.
			layout := func(_ context.Context, part *d2graph.Graph) error {
				for i, p := range []geo.Point{{X: -20}, {X: 120}, {X: tc.cx, Y: 90}, {X: tc.dx, Y: -120}} {
					part.Objects[i].TopLeft = geo.NewPoint(p.X-20, p.Y-15)
				}
				part.Edges[0].Route = []*geo.Point{{X: 0}, {X: 100}}
				return nil
			}
			var attempts [][2]d2graph.Edge
			retry := func(branches []*d2graph.Edge, route func([]*d2graph.Edge) error) error {
				err := routeJunctions(ctx, g, branches, func(order []*d2graph.Edge) error {
					if len(attempts) >= 2 || order[0] != original[len(attempts)+1] {
						t.Fatal("expected authored order followed by a single retry starting with d")
					}
					if err := route(order); err != nil {
						return err
					}
					attempts = append(attempts, [2]d2graph.Edge{*original[1], *original[2]})
					if len(attempts) == 2 && tc.cancel {
						cancel()
					}
					return nil
				})
				if !slices.Equal(branches, original[1:]) {
					t.Fatal("retry reordered the branch inventory")
				}
				return err
			}
			err = d2ports.LayoutWithBranches(ctx, g, "tala", layout, retry)
			if !errors.Is(err, ctx.Err()) {
				t.Fatalf("routing returned %v, want %v", err, ctx.Err())
			}
			if !slices.Equal(g.Edges, original) || len(attempts) != 2 {
				t.Fatalf("changed edge identity/order or missing retry (%d attempts)", len(attempts))
			}
			bends := func(pair [2]d2graph.Edge) int {
				return len(pair[0].Route) + len(pair[1].Route) - 4
			}
			before, after := bends(attempts[0]), bends(attempts[1])
			if before == after || (after < before) != tc.retryBetter {
				t.Fatalf("got %d -> %d bends, expected retry improvement = %t", before, after, tc.retryBetter)
			}
			want := attempts[0]
			if tc.retryBetter && !tc.cancel {
				want = attempts[1]
			}
			for i, edge := range g.Edges[1:] {
				if edge.SrcEdge != original[0] || !reflect.DeepEqual(*edge, want[i]) {
					t.Fatalf("branch %d did not retain the selected tap, route and caption", i)
				}
			}
		})
	}
}

func TestJunctionLeafClearance(t *testing.T) {
	g, _, err := d2compiler.Compile("", strings.NewReader("a -> b\nx -> y\n(a -> b)[0] -> tool"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range g.Objects {
		o.Box = geo.NewBox(geo.NewPoint(float64(i%2)*500, float64(i/2)*124), 100, 60)
	}
	h := g.Edges[0]
	h.Route = []*geo.Point{{X: 100, Y: 30}, {X: 500, Y: 30}}
	g.Edges[1].Route = []*geo.Point{{X: 100, Y: 154}, {X: 500, Y: 154}}
	tool := g.Edges[2].Dst
	row := []junctionLeaf{{node: tool, host: h, pitch: 150, stem: 124}}
	g.Objects = g.Objects[:4]
	if placeAlongHost(g, h, row, true, 1) || !placeAlongHost(g, h, row, true, -1) || tool.Center().Y >= 30 {
		t.Fatal("the tool should use the opposite side to clear the adjacent wire")
	}
}

func TestJunctionChainEligibility(t *testing.T) {
	for _, tail := range []string{"a -> b", "a -> other", "b -> a", "tool -> other", "x -> y\ny -> x"} {
		g, _, err := d2compiler.Compile("", strings.NewReader("a -> b\n(a -> b)[0] -> tool\n"+tail), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range g.Objects {
			o.Box = geo.NewBox(&geo.Point{}, 60, 40)
		}
		leaves := freeJunctionLeaves(g)
		if len(leaves) > 0 && isJunctionChain(g, leaves) {
			t.Fatalf("accepted %q as a simple chain", tail)
		}
	}
}
