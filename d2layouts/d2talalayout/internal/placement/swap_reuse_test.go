package placement

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestSwapReverseAfterLocalVeto(t *testing.T) {
	// Both anchors favor the left slot. Moving A right costs less than
	// moving B left saves, so A vetoes the globally improving exchange.
	// When B considers the same exchange its own veto must be evaluated.
	g := newSwapTestGraph()
	add := func(id layoutgraph.EntityID, x, y float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, 40, 40)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	a, b := add(1, 0, 200), add(2, 300, 200)
	top, bottom := add(3, 80, 0), add(4, 0, 450)
	top.FixedTopLeft, bottom.FixedTopLeft = top.TopLeft.Copy(), bottom.TopLeft.Copy()
	g.Connect(a, top)
	g.Connect(b, bottom)
	if moved, err := swapOptimize(t.Context(), layoutgraph.Nodes{a}, g); err != nil || moved {
		t.Fatalf("first endpoint alone moved=%t err=%v", moved, err)
	}
	if moved, err := swapOptimize(t.Context(), layoutgraph.Nodes{a, b}, g); err != nil || !moved || a.TopLeft.X != 300 || b.TopLeft.X != 0 {
		t.Fatalf("both endpoints moved=%t A=%v B=%v err=%v", moved, a.TopLeft, b.TopLeft, err)
	}
}

func swapChain(mixed bool) *layoutgraph.Graph {
	g := newSwapTestGraph()
	var prev *layoutgraph.Node
	for i := range 20 {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 40, 40)
		n.TopLeft = geo.NewPoint(float64(i)*160, 0)
		if mixed {
			n.Width += float64(i%4) * 10
			n.TopLeft.Y = float64(i%3) * 10
		}
		g.AddNewNodeToContainer(nil, n)
		if prev != nil {
			g.Connect(prev, n)
		}
		prev = n
	}
	return g
}

func TestSwapRepeatedTrialsMatchFullSearch(t *testing.T) {
	for seed := range 14 {
		type outcome struct {
			positions [20]geo.Point
			moved     bool
			work      int64
		}
		run := func(ctx context.Context) outcome {
			g := swapChain(seed != 0)
			if seed >= 2 {
				// Include crossing and non-crossing exchanges, tied
				// endpoint scores and changes to the winning variant.
				r := rand.New(rand.NewSource(int64(seed)))
				for i, slot := range r.Perm(len(g.Nodes)) {
					n := g.Nodes[i]
					n.TopLeft = geo.NewPoint(float64(slot%5)*160, float64(slot/5)*160)
					if i%7 == 0 {
						n.FixedTopLeft = n.TopLeft.Copy()
					}
					if j := r.Intn(len(g.Nodes)); i+1 < j {
						g.Connect(n, g.Nodes[j])
					}
				}
			}
			ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "swap test")
			if err != nil {
				t.Fatal(err)
			}
			moved, err := swapOptimize(ctx, g.Nodes, g)
			if err != nil {
				t.Fatal(err)
			}
			out := outcome{moved: moved, work: guard.Used()}
			for i, n := range g.Nodes {
				out.positions[i] = *n.TopLeft
			}
			return out
		}
		// A context with no Done channel takes every cancellation poll
		// and therefore runs both variants of every ordered pair.
		if got, want := run(t.Context()), run(context.Background()); got != want {
			t.Fatalf("seed=%d: repeated trials differ, got %+v, want %+v", seed, got, want)
		}
	}
}

func BenchmarkSwapChain(b *testing.B) {
	for _, mixed := range []bool{false, true} {
		name := "equal"
		if mixed {
			name = "mixed"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			ctx := b.Context()
			for b.Loop() {
				b.StopTimer()
				g := swapChain(mixed)
				b.StartTimer()
				if _, err := swapOptimize(ctx, g.Nodes, g); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
