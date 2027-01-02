package channels

import (
	"context"
	"errors"
	"math/bits"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// A small graph can still have a quadratic number of through lanes.
// Decline it before allocating the expanded graph.
func TestChannelExpansionLimit(t *testing.T) {
	const n = 340
	var edges [][2]int
	for i := 1; i < n; i++ {
		edges = append(edges, [2]int{i - 1, i})
		if i > 1 {
			edges = append(edges, [2]int{0, i})
		}
	}
	g := testGraph(n, edges)
	if ok, err := Layout(t.Context(), g); ok || err != nil {
		t.Fatalf("expansion handled = %t, error = %v", ok, err)
	}
	for _, e := range g.Edges {
		if len(e.Points) > 0 {
			t.Fatal("routed a graph beyond the lane limit")
		}
	}
}

func TestChannelWorkBudget(t *testing.T) {
	g := testGraph(5, [][2]int{{0, 2}, {0, 3}, {1, 2}, {1, 4}, {2, 4}, {4, 1}})
	scope := scope{nodes: g.Nodes, edges: g.Edges, dir: geo.Bottom}
	var guard limits.WorkGuard
	if err := guard.Init(t.Context(), "channels", 40); err != nil {
		t.Fatal(err)
	}
	if ok, err := scope.draw(g, &guard); ok || err == nil || guard.Used() != 41 {
		t.Fatalf("low budget handled = %t, error = %v, used = %d", ok, err, guard.Used())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Layout(ctx, g); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled layout returned %v", err)
	}
	if _, err := Connect(ctx, g, g.Edges); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled connector returned %v", err)
	}
}

// Exhaust all nonempty 3-by-3 bipartite layers without isolated nodes.
// Comparing against all 36 order pairs catches local minima, opposing
// pair cancellations and mistakes in transitive ordering.
func TestChannelPairOrder(t *testing.T) {
	perms := [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	for mask := 1; mask < 1<<9; mask++ {
		var pairs [][2]int
		seen := 0
		for i := range 9 {
			if mask&(1<<i) != 0 {
				a, b := i/3, i%3+3
				pairs = append(pairs, [2]int{a, b})
				seen |= 1<<a | 1<<b
			}
		}
		if seen != 63 {
			continue
		}
		crossings := func(a, b [3]int) int {
			x := 0
			for i, e := range pairs {
				for _, f := range pairs[:i] {
					if (a[e[0]]-a[f[0]])*(b[e[1]-3]-b[f[1]-3]) < 0 {
						x++
					}
				}
			}
			return x
		}
		best := len(pairs) * len(pairs)
		for _, a := range perms {
			for _, b := range perms {
				best = min(best, crossings(a, b))
			}
		}
		g := testGraph(6, pairs)
		guard, err := limits.NewWorkGuard(t.Context(), "channels", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		p := plan{guard: guard}
		if ok, err := p.build(nil, g.Nodes, g.Edges, nil, false); err != nil || !ok {
			t.Fatalf("failed to rank %v, error = %v", pairs, err)
		}
		var a, b [3]int
		for i := range 3 {
			a[i], b[i] = p.cells[i+1].order, p.cells[i+4].order
		}
		if got := crossings(a, b); got != best || got != p.crossings {
			t.Fatalf("for %v got %d crossings (reported %d), minimum %d", pairs, got, p.crossings, best)
		}
	}
}

func TestPairOrderAcrossWordBoundary(t *testing.T) {
	// The middle row has 64 positions, straddling bit 63. The
	// other two rows reuse its bits with a different order.
	var order precedes
	middle := pairOrder{32, 96}
	order.add(32, 63, middle)
	order.add(64, 95, middle)
	order.add(63, 64, middle)
	order.add(31, 0, pairOrder{0, 32})
	order.add(127, 96, pairOrder{96, 128})
	for _, pair := range []pairOrder{{32, 95}, {32, 64}, {63, 95}, {31, 0}, {127, 96}} {
		if order.get(pair) != 1 || order.get(pairOrder{pair.b, pair.a}) != -1 {
			t.Fatalf("missing or contradictory order for %v", pair)
		}
	}
	for _, pair := range []pairOrder{{1, 31}, {32, 33}, {64, 65}, {96, 97}} {
		if order.get(pair) != 0 {
			t.Fatalf("unexpected order for %v", pair)
		}
	}
}

// Cross-check the linear-time transition against the full gap search,
// including duplicate gaps, ties, saturated costs and bit 63. A lane
// order need not have any relationship to the numerical bit order.
func TestOrderedFanCosts(t *testing.T) {
	var gaps []uint64
	var mask uint64
	for i := range fanWidth + 1 {
		gaps = append(gaps, mask)
		mask |= 1 << ((i * 27) % fanWidth)
	}
	for step := 1; step <= 11; step++ {
		var face []uint64
		for i := 0; i < len(gaps); i += step {
			face = append(face, gaps[i])
			if step > 2 && i%3 == 0 {
				face = append(face, gaps[i])
			}
		}
		for _, reverse := range []bool{true, false} {
			a, b := face, gaps
			if reverse {
				a, b = b, a
			}
			for _, limit := range []int{1, 7, 32, 65} {
				costs := make([]int, len(a))
				for i := range costs {
					costs[i] = (i*7 + step) % (limit + 1)
				}
				out := make([]int, len(b))
				prev := orderedCosts(costs, a, b, out, limit)
				for j, mask := range b {
					best, index := limit, 0
					for i, from := range a {
						if d := costs[i] + bits.OnesCount64(mask^from); d < best {
							best, index = d, i
						}
					}
					if out[j] != best || int(prev[j]) != index {
						t.Fatalf("step %d reverse %t limit %d gap %d got cost %d via %d, want %d via %d", step, reverse, limit, j, out[j], prev[j], best, index)
					}
				}
			}
		}
	}
}

// A cycle with two parallel arrows per side has no vertex with a
// single input. The cheaper chain declared first is not a candidate
// for a reversal, even a few edges upstream from its leaf.
func TestFeedbackKeepsDownstreamOrder(t *testing.T) {
	g := testGraph(6, [][2]int{
		{1, 0}, {2, 1}, {3, 2},
		{3, 4}, {3, 4}, {4, 5}, {4, 5}, {5, 3}, {5, 3},
	})
	if ok, err := Layout(t.Context(), g); !ok || err != nil {
		t.Fatalf("cycle handled = %t, error = %v", ok, err)
	}
	for _, e := range g.Edges[:3] {
		if e.From.TopLeft.Y+e.From.Height >= e.To.TopLeft.Y {
			t.Fatalf("reversed downstream edge from %v to %v", e.From.ID, e.To.ID)
		}
	}
}

func TestMarkerGap(t *testing.T) {
	g := testGraph(2, [][2]int{{0, 1}})
	e := g.Edges[0]
	e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "8"}
	e.SourceArrowhead, e.TargetArrowhead = "diamond", "diamond"
	if ok, err := Layout(t.Context(), g); !ok || err != nil {
		t.Fatalf("marker pair handled = %t, error = %v", ok, err)
	}
	a, b, _ := e.GridLinkSize()
	if gap := e.To.TopLeft.Y - (e.From.TopLeft.Y + e.From.Height); gap < a+b+layoutgraph.MinArrowheadClearance {
		t.Errorf("markers leave %g of visible shaft", gap-a-b)
	}
}

func TestParallelAtClippedPort(t *testing.T) {
	a := rect{244.5, 557, 245, 641}
	b := rect{244.5, 289, 244.5, 581}
	if !a.parallelOverlap(b) || !b.parallelOverlap(a) {
		t.Fatal("shortcut obscures a parallel shaft on a rounded port")
	}
	if a.parallelOverlap(rect{244.5, 560, 285, 560}) {
		t.Fatal("perpendicular segments reported as parallel")
	}
}

// Both endpoints have only side ports. A tall obstruction cuts every
// direct channel between them. A route can leave the frame just below
// the first endpoint, turn before the obstruction, and enter the
// other endpoint from its far side.
func TestEscapeFrame(t *testing.T) {
	boxes := []rect{
		{240, 100, 320, 160}, {80, 460, 160, 520}, {200, 0, 400, 200},
		{237, 50, 323, 96}, {237, 164, 323, 195},
		{70, 425, 170, 456}, {70, 524, 170, 550}, {170, 305, 425, 400},
		{190, 70, 210, 195}, {210, 425, 220, 550},
	}
	for _, endpoints := range [][2]int{{0, 1}, {1, 0}} {
		g := testGraph(len(boxes), [][2]int{endpoints})
		for i, b := range boxes {
			n := g.Nodes[i]
			n.TopLeft = geo.NewPoint(b.x, b.y)
			n.Width, n.Height = b.r-b.x, b.b-b.y
		}
		g.Nodes[2].SetContainer(true)
		for _, i := range []int{0, 3, 4} {
			g.Nodes[i].Container = g.Nodes[2]
		}
		pending, err := Connect(t.Context(), g, g.Edges)
		if err != nil || len(pending) > 0 {
			t.Fatalf("from %d: %d pending, err %v", endpoints[0], len(pending), err)
		}
		points := g.Edges[0].Points
		if len(points) < 2 || len(points) > 6 {
			t.Fatalf("unexpected route %v", points)
		}
		for j, p := range points[1:] {
			for _, b := range boxes[3:] {
				if b.hits(segmentBox(*points[j], *p), 1) {
					t.Fatalf("segment %v to %v hits %v", points[j], p, b)
				}
			}
		}
	}
}

func testGraph(count int, edges [][2]int) *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	for i := range count {
		g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(i+1), 100, 60))
	}
	for i, endpoints := range edges {
		e := g.Connect(g.Nodes[endpoints[0]], g.Nodes[endpoints[1]])
		e.ID = layoutgraph.EntityID(count + i + 1)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	return g
}
