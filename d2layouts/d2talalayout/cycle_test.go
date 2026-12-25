package d2talalayout

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

func cycleFixture(t testing.TB, src string) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("cycle.d2", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCycleCancelAtCommit(t *testing.T) {
	const src = `layout: cycle {center: Leader}
A; B; C; D; E; F
A -> B -> C -> D -> E -> F -> A: replicate
Leader -> *
Leader.in: "" {shape: port {side: left}}
(A -> B)[0] -> Leader.in: observe`
	probe := &cancelAfterContext{Context: t.Context()}
	if err := DefaultLayout(probe, cycleFixture(t, src)); err != nil {
		t.Fatal(err)
	}
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &cancelAfterContext{Context: base, cancel: cancel, after: probe.checks}
	g := cycleFixture(t, src)
	snapshot := snapshotD2Graph(t, g)
	if err := DefaultLayout(ctx, g); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected late cancellation, got %v", err)
	}
	snapshot.assertUnchanged(t, g)
	if err := DefaultLayout(t.Context(), g); err != nil {
		t.Fatal(err)
	}
}

func TestCycleValidation(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*d2graph.Graph)
	}{
		{"option", "invalid cycle start", func(g *d2graph.Graph) { g.Root.Cycle.Start = "north" }},
		{"hub", "direct child", func(g *d2graph.Graph) { g.Root.Cycle.Center = "ghost" }},
		{"size", "on the board exceeds TALA's maximum layout size", func(g *d2graph.Graph) { g.Objects[0].Width = 30000 }},
		{"grid", "also be a grid", func(g *d2graph.Graph) { g.Root.GridRows = &d2graph.Scalar{Value: "1"} }},
		{"foreign", "outside the object tree", func(g *d2graph.Graph) { g.Edges[0].Dst = &d2graph.Object{ID: "foreign"} }},
		{"unknown wire", "invalid indexed endpoint", func(g *d2graph.Graph) { g.Edges[0].DstEdge = g.Edges[0] }},
		{"bad dimension", "supported range", func(g *d2graph.Graph) { g.Objects[2].Height = math.Inf(1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := cycleFixture(t, "layout: cycle\nA -> B -> C -> A")
			tc.change(g)
			if err := DefaultLayout(t.Context(), g); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestCycleNestedLimit(t *testing.T) {
	g := cycleFixture(t, "cluster: {layout: cycle; A -> B -> C -> A}")
	g.Root.Children["cluster"].Children["a"].Width = 30000
	err := DefaultLayout(t.Context(), g)
	if err == nil || !strings.Contains(err.Error(), `cycle layout in "cluster"`) || !strings.Contains(err.Error(), "needs ") {
		t.Fatalf("expected the oversized scope and its dimensions, got %v", err)
	}
}

func TestCycleArcGeometry(t *testing.T) {
	// Verify both directions, including a reverse wrap across 12 o'clock,
	// a half circle, and a clockwise self-loop. The far end is reached
	// exactly, with no line approximating the last portion of the sweep.
	for _, sweep := range []float64{-math.Pi / 3, math.Pi / 2, -math.Pi, math.Pi, 2 * math.Pi} {
		center := geo.Point{X: 103, Y: 201}
		p := cycleArc(center, 130, -math.Pi/2, sweep)
		pt, tangent := p.at(p.length * .7)
		if d := p.distance(pt); d > 1e-9 {
			t.Errorf("on-arc distance %v for sweep %v", d, sweep)
		}
		x, y := pt.X-center.X, pt.Y-center.Y
		if math.Abs(x*tangent.X+y*tangent.Y) > 1e-8 || (x*tangent.Y-y*tangent.X)*sweep <= 0 {
			t.Fatalf("incorrect tangent for sweep %g", sweep)
		}
	}
}

func TestCycleMarkerClearance(t *testing.T) {
	// A shoulder can enter a rounded corner even when the tip clears it.
	// Test the shaft and the painted polygon independently of the solver.
	for _, oval := range []bool{true, false} {
		for _, sw := range []float64{1, 3, 10, 15} {
			for degree := 0; degree < 360; degree += 7 {
				sn, cs := math.Sincos(float64(degree) * math.Pi / 180)
				p := cycleArc(geo.Point{X: 249 * cs, Y: 249 * sn}, 249, math.Atan2(-sn, -cs), math.Pi/2)
				b := cycleOutline{rx: 99, ry: 27, corner: 14, oval: oval}
				trim, ok := p.trim(&b, false, d2target.TriangleArrowhead, sw, 5)
				if !ok {
					t.Fatal("missing arc")
				}
				pt, axis := p.at(trim)
				w, h := d2target.TriangleArrowhead.Dimensions(sw)
				for i := 0; i <= 32; i++ {
					f := float64(i) / 32
					for _, side := range []float64{-1, 1} {
						x := pt.X + axis.X*(f*w-1.5*sw) - axis.Y*side*f*h/2
						y := pt.Y + axis.Y*(f*w-1.5*sw) + axis.X*side*f*h/2
						inside := math.Hypot(max(0, math.Abs(x)-85), max(0, math.Abs(y)-13)) < 16.5
						if oval {
							inside = math.Hypot(x/101.5, y/29.5) < 1
						}
						if inside {
							t.Fatalf("stroke %g at %d degrees enters shape at %.3f,%.3f (oval %t)", sw, degree, x, y, oval)
						}
					}
				}
			}
		}
	}
}

// A chord whose tip is moved to the long face of a wide shape must not turn
// back across that shape on its way to the other side.
func TestCycleChordsStayOutOfTheirShapes(t *testing.T) {
	for _, src := range []string{
		`Orders; Customer notifications service; Shipping; Billing; Payment reconciliation service
Customer notifications service -> Payment reconciliation service: replay`,
		`Orders; Customer notifications; Shipping; Billing; Payment reconciliation
Payment reconciliation -> Customer notifications: receipt`,
	} {
		shapes, conns := scopeDrawing(t, "layout: cycle {center: Hub}\nHub -> *\n"+src)
		c := conns[len(conns)-1]
		if c.Label == "" {
			t.Fatal("the last connection is not the chord")
		}
		for _, id := range []string{c.Src, c.Dst} {
			s := shapes[id]
			for _, p := range lineOf(c) {
				x, y := p.X-float64(s.Pos.X), p.Y-float64(s.Pos.Y)
				if min(x, y, float64(s.Width)-x, float64(s.Height)-y) > 1 {
					t.Errorf("%s runs over %s at (%.0f, %.0f)", c.ID, id, p.X, p.Y)
					break
				}
			}
		}
	}
}

// Connections between the same two shapes stay apart where they bend around
// the hub, on one side of it or on both.
func TestCycleParallelChordsStayApart(t *testing.T) {
	const ring = "layout: cycle {center: Web}\nWeb; API; Payments; Search; Worker; Orders\n"
	for _, src := range []string{
		ring + "Worker -> API: request\nAPI -> Worker: reply",
		ring + "Worker -> API: request\nAPI -> Worker: reply\nWorker -> API: retry",
		ring + "Stock\nWorker -> API: request\nAPI -> Worker: reply\nWorker -> API: retry\nWorker -> API",
	} {
		_, conns := scopeDrawing(t, src)
		for i, c := range conns {
			for _, other := range conns[:i] {
				near := math.Inf(1)
				a, b := lineOf(c), lineOf(other)
				for range 2 {
					for _, p := range a {
						for j := range b[1:] {
							near = min(near, math.Sqrt(cycleDistance2(b[j], p, b[j+1])))
						}
					}
					a, b = b, a
				}
				if near < 8 {
					t.Errorf("%d connections: %s and %s are %.1f px apart", len(conns), c.ID, other.ID, near)
				}
			}
		}
	}
}

// A callout's tail can be in the way of a wire that has already left the body.
func TestCycleWireStartsBeyondCalloutTail(t *testing.T) {
	shapes, conns := scopeDrawing(t, `layout: cycle
Reconciliation: Payment reconciliation service
Event log
Shipping.shape: callout
Reconciliation -> Event log -> Shipping -> Reconciliation
Shipping -- Event log: writes to`)
	s := shapes["Shipping"]
	box := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
	var outline cycleOutline
	outline.trace(shape.GetPathCommands(shape.NewShape(shape.CALLOUT_TYPE, box))[0])
	for _, c := range conns {
		for _, p := range lineOf(c) {
			if d, _ := outline.separation(p); d < 0 {
				t.Errorf("%s runs over the callout at (%.0f, %.0f)", c.ID, p.X, p.Y)
				break
			}
		}
	}
}

func BenchmarkCycleLayout(b *testing.B) {
	for _, n := range []int{6, 32, 128} {
		for _, hub := range []bool{false, true} {
			b.Run(fmt.Sprintf("peers=%d/hub=%t", n, hub), func(b *testing.B) {
				ids := make([]string, n+1)
				for i := range n {
					ids[i] = fmt.Sprintf("p%d", i)
				}
				ids[n] = ids[0]
				src := "layout: cycle\n" + strings.Join(ids, " -> ")
				if hub {
					src += "\nlayout.center: H\nH -> *"
				}
				g := cycleFixture(b, src)
				b.ReportAllocs()
				for b.Loop() {
					if err := DefaultLayout(b.Context(), g); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
