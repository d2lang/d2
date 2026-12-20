package d2talalayout_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestRankedBranchesUseFewestMirroredBends(t *testing.T) {
	for _, tc := range []struct {
		name, source, hub string
		peers             [2]string
		top               bool
	}{
		{
			"join", `direction: down
orders <- customers: {source-arrowhead.shape: cf-one-required}
orders <- items: {source-arrowhead.shape: cf-many}
orders <- payments: {source-arrowhead.shape: cf-one}
orders <- shipments: {source-arrowhead.shape: cf-many-required}
orders <- coupons: {source-arrowhead.shape: diamond}
orders <- notes: {source-arrowhead.shape: circle}
items <- products
items <- taxes
shipments <- carriers
payments <- refunds`, "items", [2]string{"products", "taxes"}, true,
		},
		{
			"fork across frames", `main <-> a.a12
main -> b.b12
a.a11 -> c.c11
a.a12 -> c.c13
b.b12 -> c.c14
b.b12 -> r.r
c.c11 -> d.d11
c.c12 -> d.d11
c.c13 -> d.d12`, "main", [2]string{"a.a12", "b.b12"}, false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileDefaultMode(t, tc.source)
			hub := shapeByID(t, d, tc.hub)
			var routes [2][]*geo.Point
			for i, peer := range tc.peers {
				edge := connByEndpoints(t, d, tc.hub, peer)
				routes[i] = edge.Route
				r := routes[i]
				srcArrow, dstArrow := d2target.TriangleArrowhead, d2target.NoArrowhead
				if tc.top {
					if len(r) != 2 || r[0].Y != float64(hub.Pos.Y) || r[0].X != r[1].X {
						t.Fatalf("want a straight line into the top of %s, got %s", tc.hub, geo.Points(r).ToString())
					}
				} else {
					leaf := shapeByID(t, d, peer)
					if len(r) != 3 || r[0].Y != r[1].Y || r[1].X != r[2].X || r[2].Y != float64(leaf.Pos.Y) {
						t.Fatalf("want one bend into the top of %s, got %s", peer, geo.Points(r).ToString())
					}
					dstArrow = d2target.TriangleArrowhead
					if peer == "b.b12" {
						srcArrow = d2target.NoArrowhead
					}
				}
				if edge.SrcArrow != srcArrow || edge.DstArrow != dstArrow {
					t.Fatalf("%s: got arrowheads %s/%s, want %s/%s", peer, edge.SrcArrow, edge.DstArrow, srcArrow, dstArrow)
				}
			}
			a, b := routes[0], routes[1]
			center := float64(hub.Pos.X) + float64(hub.Width)/2
			if len(a) != len(b) || a[0].X == b[0].X {
				t.Fatalf("want matching branches with distinct ports, got %s and %s", geo.Points(a).ToString(), geo.Points(b).ToString())
			}
			for i := range a {
				if math.Abs(a[i].X+b[i].X-2*center) > 1 || math.Abs(a[i].Y-b[i].Y) > 1 {
					t.Fatalf("vertices %s and %s do not reflect about x=%g", a[i].ToString(), b[i].ToString(), center)
				}
			}
			if crossings := fanRouteCrossings(d.Connections); crossings != 0 {
				t.Fatalf("got %d crossings, want none", crossings)
			}
		})
	}
}

// Regression test for https://github.com/d2lang/d2/issues/3289: an unrelated
// orthogonal self-loop elsewhere in the diagram must not disable fan route
// refinement on a container's outgoing branches.
func TestContainerFanWithUnrelatedSelfLoop(t *testing.T) {
	t.Run("three straight branches", func(t *testing.T) {
		for _, tc := range []struct {
			name, source string
			wantTop      bool
		}{
			{
				name: "without loop",
				source: `a -> b
a -> c
a -> d
a.a
z -> a.a`,
			},
			{
				name: "with self-loop",
				source: `a -> b
a -> c
a -> d
a.a
z -> a.a
z -> z`,
			},
			{
				name: "with labeled self-loop",
				source: `a -> b
a -> c
a -> d
a.a
z -> a.a
z -> z: retry`,
			},
			{
				name: "with stationary loop marker",
				source: `a -> b
a -> c
a -> d
a.a
z -> a.a
z -> z: {target-arrowhead.shape: diamond}`,
			},
			{
				name: "direction down without loop",
				source: `direction: down
a -> b
a -> c
a -> d
a.a
z -> a.a`,
			},
			{
				name: "direction down with self-loop",
				source: `direction: down
a -> b
a -> c
a -> d
a.a
z -> a.a
z -> z`,
			},
			{
				name: "direction up without loop",
				source: `direction: up
a -> b
a -> c
a -> d
a.a
z -> a.a`,
				wantTop: true,
			},
			{
				name: "direction up with self-loop",
				source: `direction: up
a -> b
a -> c
a -> d
a.a
z -> a.a
z -> z`,
				wantTop: true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				d := compileDefaultMode(t, tc.source)
				hub := shapeByID(t, d, "a")
				center := float64(hub.Pos.X) + float64(hub.Width)/2
				wantY := float64(hub.Pos.Y + hub.Height)
				if tc.wantTop {
					wantY = float64(hub.Pos.Y)
				}
				var routes [3][]*geo.Point
				for i, peer := range []string{"b", "c", "d"} {
					edge := connByEndpoints(t, d, "a", peer)
					routes[i] = edge.Route
					if len(edge.Route) != 2 || edge.Route[0].X != edge.Route[1].X {
						t.Fatalf("a -> %s: want straight vertical route, got %s", peer, geo.Points(edge.Route).ToString())
					}
					if edge.Route[0].Y != wantY {
						t.Fatalf("a -> %s: want departure at y=%g, got %s", peer, wantY, edge.Route[0].ToString())
					}
				}
				if math.Abs(routes[0][0].X+routes[2][0].X-2*center) > 1 || math.Abs(routes[1][0].X-center) > 1 {
					t.Fatalf("branches %v, %v, %v do not reflect about hub center x=%g", routes[0][0], routes[1][0], routes[2][0], center)
				}
				if crossings := fanRouteCrossings(d.Connections); crossings != 0 {
					t.Fatalf("got %d crossings, want none", crossings)
				}
			})
		}
	})

	t.Run("four branches keep distinct ports", func(t *testing.T) {
		d := compileDefaultMode(t, `a -> b
a -> c
a -> d
a -> e
a.a
z -> a.a
z -> z`)
		ports := map[geo.Point]bool{}
		straight := 0
		for _, peer := range []string{"b", "c", "d", "e"} {
			edge := connByEndpoints(t, d, "a", peer)
			ports[*edge.Route[0]] = true
			if len(edge.Route) == 2 && edge.Route[0].X == edge.Route[1].X {
				straight++
			}
		}
		if len(ports) != 4 {
			t.Fatalf("want 4 distinct departure ports on a, got %d", len(ports))
		}
		if straight != 2 {
			t.Fatalf("want 2 straight inner branches, got %d", straight)
		}
		if crossings := fanRouteCrossings(d.Connections); crossings != 0 {
			t.Fatalf("got %d crossings, want none", crossings)
		}
	})
}
