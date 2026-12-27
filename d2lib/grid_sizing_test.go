package d2lib

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2grid"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
)

func gridCompileOptions() *CompileOptions {
	return &CompileOptions{
		Layout:         new("tala"),
		Ruler:          layoutReuseTestRuler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	}
}

func compileSizedGrid(t *testing.T, source string) (*d2target.Diagram, *d2graph.Graph) {
	t.Helper()
	d, g, err := Compile(log.WithDefault(t.Context()), source, gridCompileOptions())
	if err != nil {
		t.Fatal(err)
	}
	return d, g
}

func TestGridFrameAllocation(t *testing.T) {
	const src = `layout: grid {columns: 1}
p: "" {
  layout: grid {columns: 3; padding: 20; gap: 10; %s}
  width: 600
  height: 140
  a: "" {width: 60; height: 30}
  b: "" {width: 100; height: 50}
  c: C
}
`
	for _, tc := range []struct {
		options string
		widths  [3]int
	}{
		{"", [3]int{60, 100, 380}},
		{"widths: auto", [3]int{60, 100, 380}},
		{"widths: equal", [3]int{180, 180, 180}},
		{"widths: fit 2 1", [3]int{60, 320, 160}},
		{"widths: 1 2 3", [3]int{90, 180, 270}},
		{"widths: 2 4 6", [3]int{90, 180, 270}},
	} {
		t.Run(tc.options, func(t *testing.T) {
			d, _ := compileSizedGrid(t, fmt.Sprintf(src, tc.options))
			p := shapeByID(t, d, "p")
			if p.Width != 600 || p.Height != 140 {
				t.Fatalf("unexpected frame %dx%d", p.Width, p.Height)
			}
			left := p.Pos.X + 20
			for i, id := range []string{"p.a", "p.b", "p.c"} {
				cell := shapeByID(t, d, id)
				if cell.Width != tc.widths[i] || cell.Height != 100 || cell.Pos.X != left || cell.Pos.Y != p.Pos.Y+20 {
					t.Errorf("%s = %dx%d at %+v, want %dx100 at %d, %d", id, cell.Width, cell.Height, cell.Pos, tc.widths[i], left, p.Pos.Y+20)
				}
				left += cell.Width + 10
			}
		})
	}
}

func TestGridFillBothAxes(t *testing.T) {
	for _, size := range []string{"width: 413; height: 317", "width: 20; height: 30"} {
		d, _ := compileSizedGrid(t, fmt.Sprintf(`
layout: grid {columns: 1}
p: "" {
  %s
  layout: grid {widths: 1 2; heights: 2 1; padding: 0; horizontal-gap: 5; vertical-gap: 9}
  a: "" {width: 100; height: 40}
  b: "" {width: 80; height: 30}
  c: "" {width: 50; height: 50}
  d: "" {width: 70; height: 60}
}`, size))
		p, a, b, c, last := shapeByID(t, d, "p"), shapeByID(t, d, "p.a"), shapeByID(t, d, "p.b"), shapeByID(t, d, "p.c"), shapeByID(t, d, "p.d")
		if p.Width < 305 || p.Height < 189 || a.Pos != p.Pos || a.Width < 100 || last.Height < 60 ||
			math.Abs(float64(b.Width-2*a.Width)) > 1 || math.Abs(float64(a.Height-2*c.Height)) > 1 ||
			b.Pos.X-a.Pos.X-a.Width != 5 || c.Pos.Y-a.Pos.Y-a.Height != 9 ||
			last.Pos.X+last.Width != p.Pos.X+p.Width || last.Pos.Y+last.Height != p.Pos.Y+p.Height {
			t.Fatalf("%s: lost bounds, minimum, ratio or gap", size)
		}
	}
}

func TestGridFitPolicies(t *testing.T) {
	const source = `layout: grid {columns: 1}
p: "" {
  layout: grid {columns: 2; gap: 12; %s}
  a: Service
  b: OK
}
peer: "" {width: 800; height: 50}`
	d, _ := compileSizedGrid(t, fmt.Sprintf(source, "widths: fit"))
	p, a, b := shapeByID(t, d, "p"), shapeByID(t, d, "p.a"), shapeByID(t, d, "p.b")
	left, right := a.Pos.X-p.Pos.X, p.Pos.X+p.Width-b.Pos.X-b.Width
	if left < 100 || absGrid(left-right) > 1 || b.Pos.X-a.Pos.X-a.Width != 12 {
		t.Fatalf("fitted strip did not center: left %d right %d", left, right)
	}
	auto, _ := compileSizedGrid(t, fmt.Sprintf(source, ""))
	aa, ab := shapeByID(t, auto, "p.a"), shapeByID(t, auto, "p.b")
	if aa.Pos.X-p.Pos.X != 12 || p.Pos.X+p.Width-ab.Pos.X-ab.Width != 12 || absGrid((aa.Width-a.Width)-(ab.Width-b.Width)) > 1 {
		t.Fatal("auto must divide just the surplus evenly")
	}
	singleRow, _ := compileSizedGrid(t, `layout: grid {columns: 1; flow: column}
p: "" {layout: grid {rows: 1; gap: 12}; a: Service; b: OK}
peer: "" {width: 800; height: 50}`)
	la, lb := shapeByID(t, singleRow, "p.a"), shapeByID(t, singleRow, "p.b")
	if la.Pos.X != aa.Pos.X || la.Width != aa.Width || lb.Width != ab.Width {
		t.Fatal("a single row must size its two cells like a two-column grid")
	}
}

func absGrid(v int) int { return max(v, -v) }

func TestGridCellFitAndBoards(t *testing.T) {
	d, _ := compileSizedGrid(t, `
layout: grid {columns: 2; widths: equal; heights: equal; gap: 0}
head: "" {width: 250; height: 140}
badge: OK {width: fit; height: fit}
wide: OK {height: fit}
tall: OK {width: fit}
scenarios: {
  plain: {layout.widths: auto; layout.heights: auto}
  shares: {layout.widths: 1 2; layout.heights: 2 1}
}
`)
	badge, w, h := shapeByID(t, d, "badge"), shapeByID(t, d, "wide"), shapeByID(t, d, "tall")
	if w.Width != 250 || h.Height != 140 || badge.Width != h.Width || badge.Height != w.Height ||
		badge.Width >= 100 || badge.Height >= 75 || absGrid(2*badge.Pos.X+badge.Width-750) > 1 || absGrid(2*badge.Pos.Y+badge.Height-140) > 1 {
		t.Fatalf("fitted cells must keep their measured size centered on just the requested axes")
	}
	plain, shares := d.Scenarios[0], d.Scenarios[1]
	if shapeByID(t, plain, "tall").Pos.X >= 375 || shapeByID(t, shares, "tall").Height != 70 ||
		shapeByID(t, shares, "head").Height != 140 || shapeByID(t, shares, "badge").Pos.X <= badge.Pos.X {
		t.Fatal("board inherited stale sizing")
	}
}

const nestedSizedGrid = `
layout: grid {columns: 1; gap: 16}
rack: "" {
  layout: grid {columns: 1; gap: 8; padding: 16}
  stage: "" {
    layout: grid {widths: 1 2; padding: 10; gap: 14}
    foo -> bar: authenticated request
  }
  store: "" {
    layout: grid {columns: 2; widths: equal; gap: 42; padding: 12}
    db -> cache
  }
  stage.bar -> store.cache
}
peer: "" {width: 960}
rack.store.db -> peer
`

func TestGridNestedRoutesAfterFill(t *testing.T) {
	d, g := compileSizedGrid(t, nestedSizedGrid)
	rack, stage, bar := shapeByID(t, d, "rack"), shapeByID(t, d, "rack.stage"), shapeByID(t, d, "rack.stage.bar")
	if rack.Width != 960 || stage.Width != 928 || stage.Pos.X+stage.Width-bar.Pos.X-bar.Width != 10 {
		t.Fatalf("lost nested fill: rack %d, stage %d, right inset %d", rack.Width, stage.Width, stage.Pos.X+stage.Width-bar.Pos.X-bar.Width)
	}
	if len(g.Edges) != 4 {
		t.Fatalf("got %d edges", len(g.Edges))
	}
	checkGridRoutes(t, g)
}

func checkGridRoutes(t *testing.T, g *d2graph.Graph) {
	t.Helper()
	for _, e := range g.Edges {
		if len(e.Route) < 2 {
			t.Fatalf("missing route %s", e.AbsID())
		}
		check := func(o *d2graph.Object, p *geo.Point) {
			dx := math.Abs(p.X-o.Center().X) - o.Width/2
			dy := math.Abs(p.Y-o.Center().Y) - o.Height/2
			if math.Abs(max(dx, dy)) > 1.01 {
				t.Errorf("route %s endpoint %v detached from %s at %v (%gx%g)", e.AbsID(), p, o.AbsID(), o.TopLeft, o.Width, o.Height)
			}
		}
		check(e.Src, e.Route[0])
		check(e.Dst, e.Route[len(e.Route)-1])
	}
}

func TestGridStraightLinksMoveWithGap(t *testing.T) {
	for _, axis := range []struct{ tracks, dimension string }{
		{"widths: 1 2 1", "width"},
		{"heights: 1 2 1", "height"},
	} {
		opts := gridCompileOptions()
		calls := 0
		opts.RouterResolver = func(string) (d2graph.RouteEdges, error) {
			return func(ctx context.Context, g *d2graph.Graph, edges []*d2graph.Edge) error {
				calls++
				return d2talalayout.RouteEdges(ctx, g, edges)
			}, nil
		}
		_, g, err := Compile(log.WithDefault(t.Context()), fmt.Sprintf(`layout: grid {columns: 1}
p: "" {
  layout: grid {%s; gap: 84; padding: 10}
  %s: 1200
  a; b; c
  a -> b: push
  c -> b
}`, axis.tracks, axis.dimension), opts)
		if err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatalf("%s: routed a translated strip %d times", axis.tracks, calls)
		}
		checkGridRoutes(t, g)
	}
}

func TestGridFinalRoutingFailure(t *testing.T) {
	opts := gridCompileOptions()
	failure := errors.New("final router error")
	opts.RouterResolver = func(string) (d2graph.RouteEdges, error) {
		return func(ctx context.Context, g *d2graph.Graph, edges []*d2graph.Edge) error {
			// A local link may keep its measured route. Fail when the
			// cross-panel link is routed again after the cells move.
			for _, e := range edges {
				if e.Src.ID == "bar" && e.Dst.ID == "cache" && len(e.Route) != 0 {
					return failure
				}
			}
			return d2grid.RouteEdges(ctx, g, edges)
		}, nil
	}
	if _, _, err := Compile(log.WithDefault(t.Context()), nestedSizedGrid+"rack.stage.foo.width: fit", opts); !errors.Is(err, failure) {
		t.Fatalf("expected resize routing error, got %v", err)
	}
}

func TestGridHeadingDoesNotConsumeFill(t *testing.T) {
	for _, extra := range []string{"p.width: 600", "peer.width: 600"} {
		d, _ := compileSizedGrid(t, `layout: grid {columns: 1}
p: A long title above a pair of small cells {
  layout: grid {columns: 2; padding: 8; gap: 8}
  A; B
}
`+extra)
		frame, a, b := shapeByID(t, d, "p"), shapeByID(t, d, "p.A"), shapeByID(t, d, "p.B")
		if frame.Width != 600 || a.Pos.X-frame.Pos.X != 8 || frame.Pos.X+frame.Width-b.Pos.X-b.Width != 8 ||
			b.Pos.X-a.Pos.X-a.Width != 8 || a.Pos.Y-frame.Pos.Y < frame.LabelHeight {
			t.Fatalf("%s: lost the requested inset or title clearance", extra)
		}
	}
}

func TestGridFittedCellCaptionClearance(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 2; gap: 4}
a: Header
b: Other
x: OK {width: fit; height: fit}
y: Reconcile\npayment
x -> y: waits for asynchronous payment confirmation
`)
	x, y := shapeByID(t, d, "x"), shapeByID(t, d, "y")
	e := g.Edges[0]
	if y.Pos.X-x.Pos.X-x.Width < e.LabelDimensions.Width || absGrid(x.Pos.Y*2+x.Height-y.Pos.Y*2-y.Height) > 1 {
		t.Fatal("a smaller centered shape must still get caption clearance")
	}
	checkGridRoutes(t, g)
}

func TestGridFittedSharedRows(t *testing.T) {
	d, g := compileSizedGrid(t, `
layout: grid {widths: 1 2; gap: 40}
*.layout: grid {columns: 1; padding: 12; gap: 8}
inputs: "" {
  a: Start {height: fit}
  b: Confirm
}
jobs: "" {
  a: Reserve\nValidate\nDispatch
  b: Ship
}
inputs.a -> jobs.a
inputs.b -> jobs.b
`)
	a, b := shapeByID(t, d, "inputs.a"), shapeByID(t, d, "jobs.a")
	if a.Height >= b.Height || absGrid(2*a.Pos.Y+a.Height-2*b.Pos.Y-b.Height) > 1 {
		t.Fatalf("a fitted job must center in the shared row: %dx%d at %d and %dx%d at %d", a.Width, a.Height, a.Pos.Y, b.Width, b.Height, b.Pos.Y)
	}
	for _, e := range g.Edges {
		if e.Route[0].Y != e.Route[len(e.Route)-1].Y {
			t.Fatalf("link %s lost its shared row", e.AbsID())
		}
	}
}

func TestGridFittedCellBypass(t *testing.T) {
	for _, tc := range []struct {
		count, axis string
	}{
		{"columns", "height"},
		{"rows", "width"},
	} {
		for _, size := range []string{"", tc.axis + ": 410"} {
			source := fmt.Sprintf(`
layout: grid {columns: 1}
p: "" {
  layout: grid {%[1]s: 3; gap: 8; padding: 12}
  %[3]s
  a: A {%[2]s: fit}
  b: B {%[2]s: 160}
  c: C {%[2]s: fit}
  c -> a: skip
}`, tc.count, tc.axis, size)
			for _, router := range []d2graph.RouteEdges{d2talalayout.RouteEdges, d2grid.RouteEdges} {
				opts := gridCompileOptions()
				opts.RouterResolver = func(string) (d2graph.RouteEdges, error) { return router, nil }
				_, g, err := Compile(log.WithDefault(t.Context()), source, opts)
				if err != nil {
					t.Fatal(err)
				}
				e := g.Edges[0]
				b := e.Src.Parent.Children["b"]
				if len(e.Route) != 4 || tc.axis == "height" && e.Route[1].Y >= b.TopLeft.Y || tc.axis == "width" && e.Route[1].X >= b.TopLeft.X {
					t.Fatalf("%s %s: detour must clear the whole track: %v", tc.count, size, e.Route)
				}
				checkGridRoutes(t, g)
			}
		}
	}
}

func TestGridWeightedSpansBothAxes(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {
  widths: fit 2 4 3
  heights: fit 1 2 1 2
  gap: 0
  map: |
    _      a      b   c
    one    small  _   _
    two    tall   big big
    three  tall   _   _
    four   tall   _   _
  |
}`)
	small := shapeByID(t, d, "small")
	if absGrid(2*shapeByID(t, d, "big").Width-7*small.Width) > 7 {
		t.Fatal("spanning columns with weights 4 and 3 should take seven shares")
	}
	if absGrid(shapeByID(t, d, "tall").Height-5*small.Height) > 5 {
		t.Fatal("spanning rows with weights 2, 1 and 2 should take five shares")
	}
}

func TestGridSharedCaptionGaps(t *testing.T) {
	for _, tc := range []struct {
		name, outer, layout, wide, caption string
		vertical                           bool
	}{
		{"rows", "layout: grid", "columns: 1", `Gateway\nWAF\nTLS\nRate limits`, "persist", true},
		{"columns", "layout: grid {flow: column}", "rows: 1", "Gateway and rate limits", "confirm payment", false},
		{"map", "layout: grid {columns: 2}", "map: |\n    gateway\n    orders\n    db\n    |", `Gateway\nWAF\nTLS`, "confirm payment", true},
		{"narrow gap", "layout: grid", "columns: 1", `Gateway\nWAF\nTLS`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cells := "gateway: %s; orders; db"
			if tc.name == "map" {
				cells = "db; gateway: %s; orders"
			}
			panel := func(id, title string) string {
				return fmt.Sprintf("%s: {layout: grid {%s; gap: 8; padding: 16}; %s}\n", id, tc.layout, fmt.Sprintf(cells, title))
			}
			source := tc.outer + "\n" + panel("east", tc.wide) + panel("west", "Edge") + `east.gateway -> west.gateway
east.orders -> west.orders
east.db -> west.db
east.db -> east.orders`
			if tc.caption != "" {
				source += ": " + tc.caption
			}
			d, _ := compileSizedGrid(t, source)
			if len(d.Connections) != 4 {
				t.Fatal("lost a connection")
			}
			for _, e := range d.Connections[:3] {
				if len(e.Route) != 2 || tc.vertical && e.Route[0].Y != e.Route[1].Y || !tc.vertical && e.Route[0].X != e.Route[1].X {
					t.Fatalf("local connection shifted %s off its shared track", e.ID)
				}
			}
			for _, panel := range []string{"east.", "west."} {
				a, b, c := shapeByID(t, d, panel+"gateway"), shapeByID(t, d, panel+"orders"), shapeByID(t, d, panel+"db")
				gap, used := b.Pos.X-a.Pos.X-a.Width, c.Pos.X-b.Pos.X-b.Width
				if tc.vertical {
					gap, used = b.Pos.Y-a.Pos.Y-a.Height, c.Pos.Y-b.Pos.Y-b.Height
				}
				if gap != 8 || used <= 8 {
					t.Fatalf("%s gaps: %d, %d", panel, gap, used)
				}
			}
		})
	}
}

func TestGridSharedRowsAcrossFourStages(t *testing.T) {
	d, _ := compileSizedGrid(t, `layout: grid {widths: 2 3 2 2; gap: 32}
*.layout: grid {columns: 1; gap: 10; padding: 14}
sources.traces -> collect.traces -> storage.traces -> use.traces
sources.metrics -> collect.metrics -> storage.metrics -> use.metrics
sources.logs -> collect.logs -> storage.logs -> use.logs
sources.events -> collect.events -> storage.events -> use.events
collect.traces: Keep errors\nKeep slow traces\nSample the rest
storage.logs: Seven days\nof logs
`)
	if len(d.Connections) != 12 {
		t.Fatal("missing signal paths")
	}
	for _, e := range d.Connections {
		if len(e.Route) != 2 || e.Route[0].Y != e.Route[1].Y {
			t.Fatalf("misaligned signal %s", e.ID)
		}
	}
}

// Exercise the published sources and check the quantities encoded in their
// geometry. These diagrams should remain accurate as text metrics change.
func TestGridSizingExamples(t *testing.T) {
	for _, name := range []string{"platform", "retrieval", "envelope", "rollout"} {
		t.Run(name, func(t *testing.T) {
			source, err := os.ReadFile(filepath.Join("..", "docs", "examples", "grid-sizing", name+".d2"))
			if err != nil {
				t.Fatal(err)
			}
			d, _ := compileSizedGrid(t, string(source))
			if err := d2target.ValidateRenderTarget(d); err != nil {
				t.Fatal(err)
			}
			box := func(id string) d2target.Shape { return shapeByID(t, d, id) }
			switch name {
			case "platform":
				logs, api, db := box("Logs"), box("API"), box("DB")
				if logs.Pos.Y != api.Pos.Y || logs.Pos.Y+logs.Height != db.Pos.Y+db.Height {
					t.Fatal("the shared service must span the API through the database")
				}
				if len(d.Connections) != 9 {
					t.Fatal("missing connections to the shared service or its clients")
				}
				for _, e := range d.Connections {
					if len(e.Route) != 2 {
						t.Fatalf("unexpected bend in %s", e.ID)
					}
				}
			case "retrieval":
				frame := box("index")
				for _, id := range []string{"index.Store", "query.search", "answer.Generate"} {
					s := box(id)
					if s.Pos.X+s.Width != frame.Pos.X+frame.Width-12 {
						t.Fatalf("%s did not reach the end of its row", id)
					}
				}
			case "envelope":
				row := box("header.id").Width
				for _, field := range []struct {
					id   string
					bits int
				}{{"ver", 4}, {"kind", 4}, {"flags", 8}, {"len", 16}} {
					if absGrid(box("header."+field.id).Width*32-row*field.bits) > 32 {
						t.Errorf("%s should occupy %d of 32 bits", field.id, field.bits)
					}
				}
			case "rollout":
				status, service, badge := box("release.Status"), box("release.Service"), box("release.tag1")
				if absGrid(service.Width-2*status.Width) > 1 {
					t.Fatal("service should get twice as much space as status")
				}
				if badge.Width >= status.Width || badge.Height >= status.Height ||
					absGrid(2*badge.Pos.X+badge.Width-2*status.Pos.X-status.Width) > 1 {
					t.Fatal("the live badge must fit its label and stay centered in the status column")
				}
			}
		})
	}
}

func TestGridFarTracks(t *testing.T) {
	// Moving a local pair past a wide or tall first track must translate
	// the entire connection, including the label and both clipped ends.
	for _, tc := range []struct{ name, tracks, axis, shape, edge string }{
		{"horizontal", "columns: 3", "width", "rectangle", "Replica -> Search: replicate"},
		{"vertical", "columns: 1", "height", "rectangle", "Replica -> Search: replicate"},
		{"outline", "columns: 3", "width", "hexagon", "Replica -> Search"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			compile := func(size int) d2target.Connection {
				src := fmt.Sprintf(`layout: grid {%s; gap: 16}
Bulk: {%s: %d}
Replica.shape: %s
Search.shape: %s
%s`, tc.tracks, tc.axis, size, tc.shape, tc.shape, tc.edge)
				d, _ := compileSizedGrid(t, src)
				return d.Connections[0]
			}
			const near, far = 224, 410000133
			a, b := compile(near), compile(far)
			check := func(p, q *geo.Point) {
				t.Helper()
				want := *p
				if tc.axis == "width" {
					want.X += far - near
				} else {
					want.Y += far - near
				}
				if *q != want {
					t.Errorf("moved %v to %v, want %v", *p, *q, want)
				}
			}
			if len(a.Route) != 2 || len(b.Route) != 2 {
				t.Fatalf("unexpected routes %v and %v", a.Route, b.Route)
			}
			for i, p := range a.Route {
				check(p, b.Route[i])
			}
			if a.Label != "" {
				check(a.GetLabelTopLeft(), b.GetLabelTopLeft())
			}
		})
	}
}
