package d2lib

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	d2log "github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestCompileReusesStyleOnlyScenarioAndStepGeometry(t *testing.T) {
	// TALA lays out styled and unstyled shapes differently, so the base
	// board sets every style that a scenario or step changes.
	input := `direction: right
a: Alpha {style: {fill: white; stroke: black}}
b: Beta {style.opacity: 0.9}
c: Gamma {style.fill: white}
a -> b: one {style.stroke: gray}
b -> c: two

scenarios: {
  recolor: {
    a.style.fill: red
    (a -> b)[0].style.stroke: blue
  }
  faded: {
    b.style.opacity: 0.4
  }
}

steps: {
  first: {
    c.style.fill: green
  }
  second: {
    a.style.stroke: purple
  }
}
`

	optimized, optimizedCalls := compileForLayoutReuseTest(t, input, true)
	baseline, baselineCalls := compileForLayoutReuseTest(t, input, false)
	if optimizedCalls != 1 {
		t.Fatalf("optimized layout calls = %d, want 1", optimizedCalls)
	}
	if baselineCalls != 5 {
		t.Fatalf("baseline layout calls = %d, want 5", baselineCalls)
	}
	assertExactDiagramAndSVG(t, optimized, baseline)

	baseGeometry := diagramGeometryOf(optimized)
	for _, scenario := range optimized.Scenarios {
		if got := diagramGeometryOf(scenario); !reflect.DeepEqual(got, baseGeometry) {
			t.Fatalf("scenario %q geometry differs from base:\ngot  %#v\nwant %#v", scenario.Name, got, baseGeometry)
		}
	}
	for _, step := range optimized.Steps {
		if got := diagramGeometryOf(step); !reflect.DeepEqual(got, baseGeometry) {
			t.Fatalf("step %q geometry differs from base:\ngot  %#v\nwant %#v", step.Name, got, baseGeometry)
		}
	}
	if got := shapeByID(t, optimized.Scenarios[0], "a").Fill; got != "red" {
		t.Fatalf("scenario style output was not preserved: fill = %q, want red", got)
	}
	if got := shapeByID(t, optimized.Steps[1], "a").Stroke; got != "purple" {
		t.Fatalf("step style output was not preserved: stroke = %q, want purple", got)
	}
}

// A few TALA passes only adjust shapes and wires that have their default paint.
// The first color given to one can therefore move something on some boards.
func TestTALALayoutReuseFirstRecolor(t *testing.T) {
	for _, tc := range []struct {
		name, source, recolor string
		layouts               int
	}{
		{"wired board", "Shop: {Cart -> Orders: places}\nShop.Orders -> Bank: charges\n", "Shop.Cart.style.fill: honeydew\nBank.style: {stroke: green; font-color: green}\n(Shop.Orders -> Bank)[0].style.font-color: green\n", 1},
		{"endpoint labels", "Orders -> Bank: {source-arrowhead: 1; target-arrowhead: n}\nOrders -> Stock: {source-arrowhead: 1; target-arrowhead: n}\n", "Bank.style.fill: honeydew\n", 2},
		{"class", "classes.late.style.fill: honeydew\nShop: {Cart -> Orders: places}\nShop.Orders -> Bank: charges\n", "Shop.Cart.class: late\n", 1},
		{"class with endpoint labels", "classes.late.style.fill: honeydew\nOrders -> Bank: {source-arrowhead: 1; target-arrowhead: n}\nOrders -> Stock: {source-arrowhead: 1; target-arrowhead: n}\n", "Bank.class: late\n", 2},
		// The port projection hides the only wire from the outer scope.
		{"ports inside a frame", "Pool: Expansion {shape: oval; label.near: top-center; Worker: {width: 120; height: 65; in.shape: port; out.shape: port; in -> out}}\n", "Pool.style.fill: honeydew\n", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.source + "steps: {\nrecolor: {\n" + tc.recolor + "}\n}\n"
			got, calls := compilePortReplay(t, source, "tala", true)
			want, _ := compilePortReplay(t, source, "tala", false)
			assertExactDiagramAndSVG(t, got, want)
			if calls != tc.layouts {
				t.Errorf("got %d layout calls, want %d", calls, tc.layouts)
			}
		})
	}
}

// Every board places its detached title again, over a layout it can share.
func TestTALALayoutReuseUnderTitle(t *testing.T) {
	for _, tc := range []struct {
		name, children string
		boards, shared int
	}{
		{"steps", "steps: {recolor: {Cart.style.fill: honeydew}; retitle: {title: Later orders by region}; wider: {Cart.width: 300}}", 4, 2},
		{"scenarios", "scenarios: {recolor: {Cart.style.fill: honeydew}; retitle: {title: Later orders by region}}", 3, 2},
		{"layers", "layers: {copy: {title: Orders {near: top-center}; Cart -> Orders -> Bank}}", 2, 0},
		// TALA skips some passes on samples, so only another sample may share theirs.
		{"samples", "Cart.style.opacity: ${alpha}\nvars: {alpha: 1; d2-config: {animate-interval: 200ms; animate-duration: 64ms}}\nsteps: {fade: {vars.alpha: 0.5}}", 6, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "title: Orders {near: top-center}\nCart -> Orders -> Bank\n" + tc.children
			got, calls := compilePortReplay(t, source, "tala", true)
			want, all := compilePortReplay(t, source, "tala", false)
			assertExactDiagramAndSVG(t, got, want)
			// TALA also places each title.
			if all != 2*tc.boards || calls != all-tc.shared {
				t.Errorf("got %d layout calls with reuse and %d without, want %d and %d", calls, all, 2*tc.boards-tc.shared, 2*tc.boards)
			}
		})
	}
}

func TestCompileLayoutReuseRejectsGeometryChangesAndLayers(t *testing.T) {
	input := `a.style.fill: white
a -> b

layers: {
  independent: {
    a -> b
  }
}

scenarios: {
  wider: {
    a.width: 240
  }
}

steps: {
  step-wider: {
    a.width: 240
  }
  recolor: {
    a.style.fill: red
  }
}
`

	optimized, optimizedCalls := compileForLayoutReuseTest(t, input, true)
	baseline, baselineCalls := compileForLayoutReuseTest(t, input, false)
	// Root, layer, geometry-changing scenario, and first step lay out. The
	// style-only cumulative second step reuses the first step.
	if optimizedCalls != 4 {
		t.Fatalf("optimized layout calls = %d, want 4", optimizedCalls)
	}
	if baselineCalls != 5 {
		t.Fatalf("baseline layout calls = %d, want 5", baselineCalls)
	}
	assertExactDiagramAndSVG(t, optimized, baseline)

	if reflect.DeepEqual(diagramGeometryOf(optimized), diagramGeometryOf(optimized.Scenarios[0])) {
		t.Fatal("geometry-changing scenario unexpectedly matched base geometry")
	}
	if got, want := diagramGeometryOf(optimized.Steps[1]), diagramGeometryOf(optimized.Steps[0]); !reflect.DeepEqual(got, want) {
		t.Fatalf("style-only cumulative step did not reuse prior-step geometry:\ngot  %#v\nwant %#v", got, want)
	}
}

func TestLayoutInputSignatureIgnoresOnlyGeometryNeutralStyles(t *testing.T) {
	styleOnly := `a: {style: {fill: white; opacity: 0.9; font-color: black}}
a -> b: {style.stroke: gray}
scenarios: {
  changed: {
    a.style.fill: red
    a.style.opacity: 0.5
    a.style.font-color: green
    (a -> b)[0].style.stroke: blue
  }
}`
	_, calls := compileForLayoutReuseTest(t, styleOnly, true)
	if calls != 1 {
		t.Fatalf("style-only layout calls = %d, want 1", calls)
	}

	hierarchyToggle := `layout: hierarchical
a -> b
a.style.fill: white
scenarios: {
  explicit_default: {
    layout.orthogonal: true
  }
}
steps: {
  non_ortho: {
    layout.orthogonal: false
  }
  non_ortho_recolor: {
    a.style.fill: red
  }
}`
	_, hierarchyCalls := compileForLayoutReuseTest(t, hierarchyToggle, true)
	// Base + explicit_default share one layout; non_ortho forces a fresh layout
	// that the style-only non_ortho_recolor step then reuses.
	if hierarchyCalls != 2 {
		t.Fatalf("hierarchy orthogonal toggle layout calls = %d, want 2", hierarchyCalls)
	}

	modifier := `a -> b
scenarios: {
  changed: {
    a.style.3d: true
  }
}`
	_, calls = compileForLayoutReuseTest(t, modifier, true)
	if calls != 2 {
		t.Fatalf("geometry-modifier layout calls = %d, want 2", calls)
	}

	_, calls = compileForLayoutReuseTestEngine(t, styleOnly, true, "custom")
	if calls != 2 {
		t.Fatalf("custom-layout calls = %d, want 2", calls)
	}
}

func TestCompileLayoutReuseRequiresExplicitStableResolver(t *testing.T) {
	input := `a
scenarios: {
  recolor: { a.style.fill: red }
}`

	engine := "tala"
	layoutCalls := 0
	opts := &CompileOptions{
		Layout: &engine,
		Ruler:  layoutReuseTestRuler,
		// Deliberately use the built-in engine name with a resolver whose
		// behavior changes between boards. LayoutReuse defaults to false, so
		// arbitrary public resolvers retain their historical per-board calls.
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(_ context.Context, g *d2graph.Graph) error {
				layoutCalls++
				for i, obj := range g.Objects {
					obj.TopLeft = geo.NewPoint(float64(layoutCalls*100+i), 0)
				}
				return nil
			}, nil
		},
	}
	ctx := d2log.WithDefault(context.Background())
	diagram, _, err := Compile(ctx, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	if layoutCalls != 2 {
		t.Fatalf("layout calls = %d, want 2", layoutCalls)
	}
	if got, want := shapeByID(t, diagram, "a").Pos.X, 100; got != want {
		t.Fatalf("base x = %d, want %d", got, want)
	}
	if got, want := shapeByID(t, diagram.Scenarios[0], "a").Pos.X, 200; got != want {
		t.Fatalf("scenario x = %d, want %d", got, want)
	}
}

func TestCompileLayoutReusePreservesPerBoardCancellation(t *testing.T) {
	input := `a -> b
scenarios: {
  recolor: { a.style.fill: red }
}`

	run := func(reuse bool) (int, error) {
		ctx, cancel := context.WithCancel(d2log.WithDefault(context.Background()))
		calls := 0
		engine := "tala"
		opts := &CompileOptions{
			Layout:      &engine,
			LayoutReuse: reuse,
			Ruler:       layoutReuseTestRuler,
			LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
				return func(ctx context.Context, g *d2graph.Graph) error {
					calls++
					err := d2talalayout.DefaultLayout(ctx, g)
					if calls == 1 && err == nil {
						cancel()
					}
					return err
				}, nil
			},
		}
		_, _, err := Compile(ctx, input, opts)
		return calls, err
	}

	baselineCalls, baselineErr := run(false)
	reuseCalls, reuseErr := run(true)
	if baselineCalls != 2 || reuseCalls != 2 {
		t.Fatalf("layout calls without/with reuse = %d/%d, want 2/2", baselineCalls, reuseCalls)
	}
	if !errors.Is(baselineErr, context.Canceled) || !errors.Is(reuseErr, context.Canceled) {
		t.Fatalf("errors without/with reuse = %v/%v, want context cancellation", baselineErr, reuseErr)
	}
	if baselineErr.Error() != reuseErr.Error() {
		t.Fatalf("error with reuse = %q, want %q", reuseErr, baselineErr)
	}
}

func BenchmarkCompileStyleOnlyBoards(b *testing.B) {
	input := benchmarkStyleOnlyBoards(32, 8, 8)
	for _, tc := range []struct {
		name  string
		reuse bool
	}{
		{name: "reuse", reuse: true},
		{name: "full-layout", reuse: false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			ctx := d2log.WithDefault(context.Background())
			for i := 0; i < b.N; i++ {
				calls := 0
				opts := talaCompileOptions(&calls)
				opts.LayoutReuse = tc.reuse
				if _, _, err := compileInput(ctx, input, opts); err != nil {
					b.Fatal(err)
				}
				wantCalls := 17
				if tc.reuse {
					wantCalls = 1
				}
				if calls != wantCalls {
					b.Fatalf("layout calls = %d, want %d", calls, wantCalls)
				}
			}
		})
	}
}

func compileForLayoutReuseTest(t *testing.T, input string, allowLayoutReuse bool) (*d2target.Diagram, int) {
	return compileForLayoutReuseTestEngine(t, input, allowLayoutReuse, "tala")
}

func compileForLayoutReuseTestEngine(t *testing.T, input string, allowLayoutReuse bool, engine string) (*d2target.Diagram, int) {
	t.Helper()
	calls := 0
	opts := talaCompileOptions(&calls)
	opts.Layout = &engine
	opts.LayoutReuse = allowLayoutReuse
	ctx := d2log.WithDefault(context.Background())
	diagram, _, err := compileInput(ctx, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	return diagram, calls
}

// talaCompileOptions counts calls to the core TALA layout. It leaves out
// the continuations and tweens, so tests see plain geometry replay.
func talaCompileOptions(calls *int) *CompileOptions {
	engine := "tala"
	return &CompileOptions{
		Layout: &engine,
		Ruler:  layoutReuseTestRuler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				*calls++
				return d2talalayout.DefaultLayout(ctx, g)
			}, nil
		},
	}
}

var layoutReuseTestRuler = func() *textmeasure.Ruler {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		panic(err)
	}
	return ruler
}()

func assertExactDiagramAndSVG(t *testing.T, got, want *d2target.Diagram) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatal("diagram output with layout reuse differs from full-layout output")
	}
	gotSVG, err := d2svg.RenderMultiboard(got, &d2svg.RenderOpts{})
	if err != nil {
		t.Fatal(err)
	}
	wantSVG, err := d2svg.RenderMultiboard(want, &d2svg.RenderOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(gotSVG) != len(wantSVG) {
		t.Fatalf("rendered board count = %d, want %d", len(gotSVG), len(wantSVG))
	}
	for i := range gotSVG {
		if !bytes.Equal(gotSVG[i], wantSVG[i]) {
			t.Fatalf("rendered SVG board %d differs from full-layout output", i)
		}
	}
}

type diagramGeometry struct {
	shapes      []shapeGeometry
	connections []connectionGeometry
}

type shapeGeometry struct {
	id                          string
	pos                         d2target.Point
	width, height               int
	labelPosition, iconPosition string
}

type connectionGeometry struct {
	id              string
	route           []geo.Point
	isCurve         bool
	labelPosition   string
	labelPercentage float64
}

func diagramGeometryOf(diagram *d2target.Diagram) diagramGeometry {
	result := diagramGeometry{
		shapes:      make([]shapeGeometry, len(diagram.Shapes)),
		connections: make([]connectionGeometry, len(diagram.Connections)),
	}
	for i, shape := range diagram.Shapes {
		result.shapes[i] = shapeGeometry{
			id: shape.ID, pos: shape.Pos, width: shape.Width, height: shape.Height,
			labelPosition: shape.LabelPosition, iconPosition: shape.IconPosition,
		}
	}
	for i, connection := range diagram.Connections {
		route := make([]geo.Point, len(connection.Route))
		for j, point := range connection.Route {
			route[j] = *point
		}
		result.connections[i] = connectionGeometry{
			id: connection.ID, route: route, isCurve: connection.IsCurve,
			labelPosition: connection.LabelPosition, labelPercentage: connection.LabelPercentage,
		}
	}
	return result
}

func shapeByID(t *testing.T, diagram *d2target.Diagram, id string) d2target.Shape {
	t.Helper()
	for _, shape := range diagram.Shapes {
		if shape.ID == id {
			return shape
		}
	}
	t.Fatalf("shape %q not found", id)
	return d2target.Shape{}
}

func benchmarkStyleOnlyBoards(nodes, scenarios, steps int) string {
	var b strings.Builder
	b.WriteString("direction: right\n")
	for i := 0; i < nodes; i++ {
		fmt.Fprintf(&b, "n%d: node %d\n", i, i)
		if i > 0 {
			fmt.Fprintf(&b, "n%d -> n%d\n", i-1, i)
		}
	}
	b.WriteString("scenarios: {\n")
	for i := 0; i < scenarios; i++ {
		fmt.Fprintf(&b, "s%d: { n%d.style.fill: red }\n", i, i%nodes)
	}
	b.WriteString("}\nsteps: {\n")
	for i := 0; i < steps; i++ {
		fmt.Fprintf(&b, "t%d: { n%d.style.opacity: 0.%d }\n", i, i%nodes, i+1)
	}
	b.WriteString("}\n")
	return b.String()
}

func TestLayoutReuseIncludesConnectionIconFootprint(t *testing.T) {
	input := `a -> b: caption { icon.style.animated: 1/s }
scenarios: {
  packets: {
    (a -> b)[0].icon.shape: square
    steps: {
      change: { (a -> b)[0].icon.shape: triangle }
      change-again: { (a -> b)[0].icon.shape: diamond }
    }
  }
}
steps: {
  resize: { (a -> b)[0].icon: art.svg }
  faster: { (a -> b)[0].icon.style.animated: 10/s }
  drain: { (a -> b)[0].icon.style.animated: 0/s }
  stationary: { (a -> b)[0].icon.style.animated: false }
}`
	optimized, calls := compileForLayoutReuseTest(t, input, true)
	baseline, _ := compileForLayoutReuseTest(t, input, false)
	if calls != 5 {
		t.Fatalf("got %d layouts for dot, square, tall polygons, moving image and stationary image, want 5", calls)
	}
	assertExactDiagramAndSVG(t, optimized, baseline)
}
