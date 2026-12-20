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
			retry := func(branches []*d2graph.Edge, route d2ports.BranchRouter) error {
				err := routeJunctions(ctx, g, branches, func(order []*d2graph.Edge, guide d2ports.BranchGuide) error {
					if len(attempts) >= 2 || order[0] != original[len(attempts)+1] {
						t.Fatal("expected authored order followed by a single retry starting with d")
					}
					if err := route(order, guide); err != nil {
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

func TestJunctionLaneRetry(t *testing.T) {
	for _, name := range []string{"blocked", "canceled", "column", "arrowhead", "explicit_label", "clear"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			g, _, err := d2compiler.Compile("", strings.NewReader("a -> b: one\na -> b: two\n(a -> b)[0] -> c\nblocker"), nil)
			if err != nil {
				t.Fatal(err)
			}
			for i, p := range []geo.Point{{X: -40, Y: -10}, {X: 200, Y: -10}, {X: 120, Y: 140}, {X: 160, Y: 80}} {
				g.Objects[i].Box = geo.NewBox(&p, 40, 60)
			}
			host, peer, branch := g.Edges[0], g.Edges[1], g.Edges[2]
			for i, e := range g.Edges[:2] {
				y := float64(i * 40)
				e.Route = []*geo.Point{{Y: y}, {X: 200, Y: y}}
				e.LabelDimensions = d2target.TextDimensions{Width: 22, Height: 14}
				e.LabelPosition = new("OUTSIDE_TOP_CENTER")
			}
			switch name {
			case "column":
				peer.DstTableColumnIndex = new(1)
			case "arrowhead":
				peer.DstArrow = false
			case "explicit_label":
				peer.Attributes.LabelPosition = &d2graph.Scalar{Value: "top-center"}
			case "clear":
				host.Route, peer.Route = peer.Route, host.Route
			}

			// The first run crosses the sibling but clears the blocker.
			// The trial removes that crossing by going through the blocker.
			branch.Route = []*geo.Point{{X: 140, Y: host.Route[0].Y}, {X: 140, Y: 140}}
			branch.SrcEdgePosition = .7
			before := []d2graph.Edge{*host, *peer, *branch}
			calls := 0
			err = routeJunctions(ctx, g, g.Edges[2:], func(_ []*d2graph.Edge, _ d2ports.BranchGuide) error {
				calls++
				if calls == 2 {
					branch.Route = []*geo.Point{{X: 170, Y: 40}, {X: 170, Y: 140}}
					branch.SrcEdgePosition = .85
					if name == "canceled" {
						cancel()
					}
				}
				return nil
			})
			want := 1
			if name == "blocked" || name == "canceled" {
				want = 2
			}
			if calls != want || !errors.Is(err, ctx.Err()) {
				t.Fatalf("got %d routing passes and %v, want %d and %v", calls, err, want, ctx.Err())
			}
			for i, e := range g.Edges {
				if !reflect.DeepEqual(before[i], *e) {
					t.Fatalf("changed route, label or tap on %s", e.AbsID())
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
	row := junctionRow{host: h, leaves: []junctionLeaf{{node: tool, host: h, pitch: 150, stem: 124}}}
	g.Objects = g.Objects[:4]
	if placeAlongHost(g, row, true, 1) || !placeAlongHost(g, row, true, -1) || tool.Center().Y >= 30 {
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

func TestJunctionTrackEligibility(t *testing.T) {
	const parallel = "a -> b -> c\nx -> y -> z\n"
	const start = "(a -> b)[0] -> (x -> y)[0]\n"
	const end = "(b -> c)[0] -> (y -> z)[0]\n"
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"ordered", parallel + start + end, true},
		{"reverse_order", parallel + end + start, true},
		{"inconsistent", parallel + "(a -> b)[0] -> (y -> z)[0]\n(b -> c)[0] -> (x -> y)[0]", false},
		{"repeated", parallel + start + start, false},
		{"same_path", parallel + start + "(a -> b)[0] -> (b -> c)[0]", false},
		{"fork", parallel + start + "b -> d", false},
		{"cycle", parallel + start + "c -> a", false},
		{"disconnected", parallel + start + "p -> q", false},
		{"ring", parallel + start + "p -> q\n(a -> b)[0] -> (p -> q)[0]\n(x -> y)[0] -> (p -> q)[0]", false},
		{"shape_branch", parallel + start + "(a -> b)[0] -> audit", false},
		{"nonrectangular", parallel + start + "b.shape: circle", false},
		{"custom_arrowhead", parallel + start + "(a -> b)[0].target-arrowhead.shape: diamond", false},
		{"undirected", "a -- b\nx -> y\n(a -- b)[0] -> (x -> y)[0]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("", strings.NewReader(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range g.Objects {
				o.Box = geo.NewBox(&geo.Point{}, 110, 60)
			}
			if got := planJunctionTracks(g, nil) != nil; got != tc.want {
				t.Fatalf("track placement eligibility = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestJunctionBridgeFallback(t *testing.T) {
	g, _, err := d2compiler.Compile("", strings.NewReader("a -> b\nx -> y\n(a -> b)[0] -> (x -> y)[0]"), nil)
	if err != nil {
		t.Fatal(err)
	}
	edge := g.Edges[2]
	view := d2ports.BranchGeometry{
		Edge:   edge,
		Source: d2target.IconMotionPath{Points: []geo.Point{{}, {X: 400}}},
		Target: d2target.IconMotionPath{Points: []geo.Point{{Y: 300}, {X: 400, Y: 300}}},
		From:   geo.Point{X: 200}, To: geo.Point{X: 200, Y: 300},
	}
	calls := 0
	err = routeJunctions(t.Context(), g, g.Edges[2:], func(order []*d2graph.Edge, guide d2ports.BranchGuide) error {
		calls++
		switch calls {
		case 1:
			if guide == nil || guide(view) == nil {
				t.Fatal("expected a common interval")
			}
			// A suggested tap left a detour after routing.
			edge.Route = []*geo.Point{{X: 200}, {X: 200, Y: 60}, {X: 150, Y: 60}, {X: 150, Y: 300}}
		case 2:
			if guide != nil {
				t.Fatal("retry should restore all tap candidates")
			}
			edge.Route = []*geo.Point{{X: 120}, {X: 120, Y: 300}}
		default:
			t.Fatal("unexpected third attempt")
		}
		return nil
	})
	if err != nil || calls != 2 || edge.Route[0].X != 120 {
		t.Fatalf("failed to fall back to ordinary routing, attempts %d, error %v", calls, err)
	}
}

func TestJunctionScopeEligibility(t *testing.T) {
	const src = "checkout: {A -> B: Pay}\ncheckout.(A -> B)[0] -> Audit\n"
	for _, tc := range []struct {
		name, extra string
		want        bool
	}{
		{"ordinary", "", true},
		{"pinned", "Audit: {top: 0; left: 200}", false},
		{"sized", "checkout.width: 800", false},
		{"positioned", "Audit.near: checkout", false},
		{"port", "checkout.A.socket.shape: port", false},
		{"title", "checkout.label.near: top-left", false},
		{"arrow_caption", "checkout.(A -> B)[0].target-arrowhead.label: one", false},
		{"neighbor", "Other", false},
		{"layout", "checkout.layout: hierarchical", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("", strings.NewReader(src+tc.extra), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range g.Objects {
				o.Box = geo.NewBox(&geo.Point{}, 110, 60)
			}
			leaves := freeJunctionLeaves(g)
			if got := len(leaves) > 0 && canPlaceJunctionRows(g, leaves); got != tc.want {
				t.Fatalf("scope placement eligibility = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestJunctionScopeCanceled(t *testing.T) {
	const src = "direction: right\nouter: {checkout: {A -> B: Pay}}\nouter.checkout.(A -> B)[0] -> Audit"
	g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range g.Objects {
		o.Box = geo.NewBox(&geo.Point{}, 110, 60)
	}
	rows := junctionRows(freeJunctionLeaves(g), junctionDirect)
	g.Edges = g.Edges[:1] // as in the port placement projection
	root, objects, edges := g.Root, slices.Clone(g.Objects), slices.Clone(g.Edges)
	scope := edges[0].Src.Parent
	before := *scope
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := placeJunctionLeaves(ctx, g, rows, junctionDirect); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
	if g.Root != root || !slices.Equal(objects, g.Objects) || !slices.Equal(edges, g.Edges) ||
		!reflect.DeepEqual(before, *scope) || edges[0].Src.AbsID() != "outer.checkout.A" {
		t.Fatal("cancellation left a local scope in the placement graph")
	}
}
