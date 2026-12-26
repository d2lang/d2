package d2cli

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileGridRoutes(t *testing.T, engine, source string) *d2graph.Graph {
	t.Helper()
	ctx := log.WithDefault(t.Context())
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	_, g, err := d2lib.Compile(ctx, source, &d2lib.CompileOptions{
		Ruler: ruler, Layout: &engine, LayoutResolver: LayoutResolver(ctx, nil), RouterResolver: RouterResolver(ctx, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGridEdgeRouting(t *testing.T) {
	for _, engine := range builtinLayoutNames() {
		t.Run(engine, func(t *testing.T) {
			t.Run("obstacle", func(t *testing.T) {
				g := compileGridRoutes(t, engine, "layout: grid {rows: 1}\na; b; c\na -> c")
				route, middle := g.Edges[0].Route, g.Root.Children["b"].Box
				crosses := false
				for i, p := range route[1:] {
					if middle.Intersects(geo.Segment{Start: route[i], End: p}, -1) {
						crosses = true
					}
				}
				if crosses || len(route) < 3 {
					t.Fatalf("route %v crosses middle cell: %v", route, crosses)
				}
			})
			t.Run("SQL row ports", func(t *testing.T) {
				const users = "users: {shape: sql-table; id: int; email: text; name: text}"
				const orders = "orders: {shape: sql-table; id: int; total: int; user_id: int}"
				for _, source := range []string{
					"layout: grid {rows: 1}\n" + users + "\n" + orders + "\nusers.id -> orders.user_id",
					"layout: grid {rows: 1}\na: {layout: grid {rows: 1; gap: 0}; " + users + "}\nb: {layout: grid {rows: 1; gap: 0}; " + orders + "}\na.users.id -> b.orders.user_id",
				} {
					e := compileGridRoutes(t, engine, source).Edges[0]
					start, end := e.Route[0], e.Route[len(e.Route)-1]
					fromY, toY := e.Src.TopLeft.Y+1.5*e.Src.Height/4, e.Dst.TopLeft.Y+3.5*e.Dst.Height/4
					if math.Abs(start.Y-fromY) > 1 || math.Abs(end.Y-toY) > 1 {
						t.Fatalf("ports %v and %v, want row centers %.1f and %.1f", start, end, fromY, toY)
					}
				}
			})
			t.Run("SQL row to circle", func(t *testing.T) {
				const source = "layout: grid {rows: 1}\na: {shape: sql-table; id: int; email: text; name: text}\nb: {shape: circle; width: 144; height: 144}\na.id -> b"
				e := compileGridRoutes(t, engine, source).Edges[0]
				first, last := e.Route[0], e.Route[len(e.Route)-1]
				if want := e.Src.TopLeft.Y + 1.5*e.Src.Height/4; math.Abs(first.Y-want) > 1 {
					t.Fatalf("SQL endpoint %v left row at %.1f", first, want)
				}
				center := e.Dst.Center()
				if math.Abs(math.Hypot(last.X-center.X, last.Y-center.Y)-e.Dst.Width/2) > 1.5 {
					t.Fatalf("endpoint %v is off circle %v", last, e.Dst.Box)
				}
			})
			t.Run("reciprocal SQL ports", func(t *testing.T) {
				const source = "layout: grid {rows: 1}\na: {shape: sql-table; id: int; more: int}\nb: {shape: sql-table; more: int; fk: int}\na.id -> b.fk\nb.fk -> a.id"
				g := compileGridRoutes(t, engine, source)
				a, b := g.Edges[0], g.Edges[1]
				wantA, wantB := a.Src.TopLeft.Y+a.Src.Height/2, a.Dst.TopLeft.Y+2.5*a.Dst.Height/3
				for _, e := range g.Edges {
					first, last := e.Route[0], e.Route[len(e.Route)-1]
					if e == b {
						first, last = last, first
					}
					if math.Abs(first.Y-wantA) > 1 || math.Abs(last.Y-wantB) > 1 {
						t.Fatalf("endpoints %v and %v left their rows", first, last)
					}
				}
				if len(a.Route) == len(b.Route) {
					for i := range a.Route {
						if !a.Route[i].Equals(b.Route[len(b.Route)-1-i]) {
							return
						}
					}
					t.Fatal("reciprocal SQL connections follow the same route")
				}
			})

			t.Run("touching cells", func(t *testing.T) {
				for _, axis := range []string{"rows", "columns"} {
					g := compileGridRoutes(t, engine, "layout: grid {"+axis+": 1}\nlayout.gap: 0\na -> b: start\nb -> a: done")
					for _, e := range g.Edges {
						if len(e.Route) < 2 || geo.Route(e.Route).Length() < 10 {
							t.Fatalf("%s touching cells collapse connection %v", axis, e.Route)
						}
					}
				}
			})

			t.Run("reciprocal", func(t *testing.T) {
				g := compileGridRoutes(t, engine, "layout: grid {rows: 1}\na -> b: start\nb -> a: done")
				forward, back := g.Edges[0].Route, g.Edges[1].Route
				if forward[0].Equals(back[len(back)-1]) && forward[len(forward)-1].Equals(back[0]) {
					t.Fatalf("reciprocal edges share attachments: %v and %v", forward, back)
				}
			})
			t.Run("container loops", func(t *testing.T) {
				for _, source := range []string{
					"worker: {layout: grid {rows: 1}; job}\nworker -> worker",
					"layout: grid {rows: 1}\nworker: {job}\nworker -> worker",
				} {
					e := compileGridRoutes(t, engine, source).Edges[0]
					if len(e.Route) < 3 || e.Route[0].Equals(e.Route[len(e.Route)-1]) {
						t.Fatalf("invalid loop on %s: %v", e.Src.AbsID(), e.Route)
					}
				}
			})
			t.Run("loop", func(t *testing.T) {
				g := compileGridRoutes(t, engine, "layout: grid {rows: 1}\na -> a: retry")
				e := g.Edges[0]
				if len(e.Route) < 3 || e.Route[0].Equals(e.Route[len(e.Route)-1]) {
					t.Fatalf("loop did not leave and return to a distinct port: %v", e.Route)
				}
				for _, p := range e.Route {
					if !e.Src.Box.Contains(p) {
						return
					}
				}
				t.Fatal("loop remained inside its owner")
			})
		})
	}
}

func TestNestedGridContainsRoutedDetour(t *testing.T) {
	g := compileGridRoutes(t, "tala", `layout: grid {columns: 1; gap: 0}
inner: "" {layout: grid {gap: 0; rows: 1}; a; b; c; a -> c}
next`)
	inner := g.Root.Children["inner"]
	for _, p := range g.Edges[0].Route {
		if !inner.Box.Contains(p) {
			t.Fatalf("route %v left grid %v", g.Edges[0].Route, inner.Box)
		}
	}
}

func TestGridRoutesAroundFrozenLoop(t *testing.T) {
	const source = "layout: grid {rows: 1}\na -> a: an existing long caption"
	original := compileGridRoutes(t, "tala", source).Edges[0].Route
	g := compileGridRoutes(t, "tala", source+"\na -> a: x")
	frozen, added := g.Edges[0], g.Edges[1]
	frozen.Route, added.Route = original, nil
	snapshot := make([]geo.Point, len(original))
	for i, point := range original {
		snapshot[i] = *point
	}
	if err := d2talalayout.RouteEdges(log.WithDefault(t.Context()), g, []*d2graph.Edge{added}); err != nil {
		t.Fatal(err)
	}
	if len(frozen.Route) != len(snapshot) {
		t.Fatalf("retained route changed: %v", frozen.Route)
	}
	for i, p := range snapshot {
		if !p.Equals(frozen.Route[i]) {
			t.Fatalf("retained route moved: %v", frozen.Route)
		}
	}
	if len(added.Route) < 3 || added.Route[0].Equals(added.Route[len(added.Route)-1]) || geo.Route(added.Route).Length() < 10 {
		t.Fatalf("new loop has no visible route: %v", added.Route)
	}
	if len(snapshot) == len(added.Route) {
		for i, p := range snapshot {
			if !p.Equals(added.Route[i]) {
				return
			}
		}
		t.Fatalf("new loop reused retained loop's route: %v", added.Route)
	}
}

func TestNestedGridContainsCrossCellRoute(t *testing.T) {
	const source = `layout: grid {columns: 1; gap: 0}
inner: "" {
  layout: grid {rows: 1; gap: 0}
  alpha: "" {layout: grid {rows: 1; gap: 0}; a}
  middle: M
  omega: "" {layout: grid {rows: 1; gap: 0}; b}
  alpha.a -> omega.b: data flow
}
next`
	g := compileGridRoutes(t, "tala", source)
	box := g.Root.Children["inner"].Box
	e := d2exporter.ToConnection(g.Edges[0], g.Theme)
	for _, p := range e.Route {
		if !box.Contains(p) {
			t.Fatalf("cross-cell route leaves its grid at %v", p)
		}
	}
	p := e.GetLabelTopLeft()
	if !box.Contains(p) || !box.Contains(geo.NewPoint(p.X+float64(e.LabelWidth), p.Y+float64(e.LabelHeight))) {
		t.Fatalf("cross-cell label at %v leaves %s", p, box.ToString())
	}
}

func TestGridContainsEdgeDecorations(t *testing.T) {
	for _, engine := range builtinLayoutNames() {
		t.Run(engine, func(t *testing.T) {
			const source = `layout: grid {columns: 1; gap: 0}
inner: "" {
  layout: grid {rows: 1; gap: 0}
  a: "" {width: 25; height: 20}
  b: "" {width: 25; height: 20}
  a -> b: note {
    icon: https://example.com/icon.svg
    source-arrowhead.label: many records in a region
    target-arrowhead.label: only one record is accepted
  }
}
next`
			g := compileGridRoutes(t, engine, source)
			box := g.Root.Children["inner"].Box
			e := d2exporter.ToConnection(g.Edges[0], g.Theme)
			check := func(p *geo.Point, w, h int) {
				t.Helper()
				if !box.Contains(p) || !box.Contains(geo.NewPoint(p.X+float64(w), p.Y+float64(h))) {
					t.Fatalf("decoration at %v (%d×%d) leaves %s", p, w, h, box.ToString())
				}
			}
			check(e.GetLabelTopLeft(), e.LabelWidth, e.LabelHeight)
			check(e.GetIconPosition(), d2target.DEFAULT_ICON_SIZE, d2target.DEFAULT_ICON_SIZE)
			check(e.GetArrowheadLabelPosition(false), e.SrcLabel.LabelWidth, e.SrcLabel.LabelHeight)
			check(e.GetArrowheadLabelPosition(true), e.DstLabel.LabelWidth, e.DstLabel.LabelHeight)
		})
	}
}

func TestGridLoopsClearOtherCells(t *testing.T) {
	for _, engine := range builtinLayoutNames() {
		for _, axes := range []string{"layout: grid {rows: 3; columns: 3}", "layout: grid {rows: 3}", "layout: grid {columns: 3; flow: column}"} {
			t.Run(engine+"/"+axes, func(t *testing.T) {
				g := compileGridRoutes(t, engine, axes+"\nlayout.gap: 0\na; b; c; d; e; f; g; h; i\ne -> e: retry\nd -> f")
				loop := d2exporter.ToConnection(g.Edges[0], g.Theme)
				lb := geo.NewBox(loop.GetLabelTopLeft(), float64(loop.LabelWidth), float64(loop.LabelHeight))
				for _, o := range g.Objects {
					if o == g.Edges[0].Src {
						continue
					}
					if o.Box.Overlaps(*lb) {
						t.Fatalf("loop label overlaps %s", o.ID)
					}
					for i, p := range loop.Route[1:] {
						if o.Box.Intersects(geo.Segment{Start: loop.Route[i], End: p}, -1) {
							t.Fatalf("loop crosses %s at %v–%v", o.ID, loop.Route[i], p)
						}
					}
				}
				// The ordinary edge sees the shifted endpoints and the existing loop.
				link := g.Edges[1]
				for _, port := range []struct {
					p   *geo.Point
					box *geo.Box
				}{{link.Route[0], link.Src.Box}, {link.Route[len(link.Route)-1], link.Dst.Box}} {
					b := port.box
					outline := geo.NewBox(geo.NewPoint(b.TopLeft.X-1, b.TopLeft.Y-1), b.Width+2, b.Height+2)
					if !outline.Contains(port.p) {
						t.Fatalf("link detached from %s at %v", port.box.ToString(), port.p)
					}
				}
			})
		}
	}
}

func TestGridConnectionIconFitsCanvas(t *testing.T) {
	const source = `layout: grid {rows: 1; gap: 0}
a: "" {width: 25; height: 20}
b: "" {width: 25; height: 20}
a -> b: note {icon: https://example.com/icon.svg}`
	for _, engine := range builtinLayoutNames() {
		t.Run(engine, func(t *testing.T) {
			g := compileGridRoutes(t, engine, source)
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			tl, br := d.BoundingBox()
			icon := d.Connections[0].GetIconPosition()
			if float64(tl.X) > icon.X || float64(tl.Y) > icon.Y || float64(br.X) < icon.X+d2target.DEFAULT_ICON_SIZE || float64(br.Y) < icon.Y+d2target.DEFAULT_ICON_SIZE {
				t.Fatalf("icon at %v falls outside canvas %v–%v", icon, tl, br)
			}
		})
	}
}

func TestGridParallelCaptionsRemainDistinct(t *testing.T) {
	for _, engine := range builtinLayoutNames() {
		for _, src := range []string{
			"layout: grid {columns: 1; flow: column}\na -> b: start request\nb -> a: receive response",
			"layout: grid {columns: 1; gap: 0}\na -> b: start request\nb -> a: receive response",
			"layout: grid {rows: 1}\na -> b: start\nb -> a: done\na -> b: again\nb -> a: stops",
			`layout: grid {rows: 1}
a: {shape: sql-table; id: int; more: int}
b: {shape: sql-table; more: int; fk: int}
a.id -> b.fk: start
b.fk -> a.id: done
a.id -> b.fk: retry
b.fk -> a.id: stop`,
		} {
			g := compileGridRoutes(t, engine, src)
			var seen []*geo.Box
			for _, edge := range g.Edges {
				c := d2exporter.ToConnection(edge, g.Theme)
				if col := edge.SrcTableColumnIndex; col != nil && math.Abs(edge.Route[0].Y-(edge.Src.TopLeft.Y+(1.5+float64(*col))*edge.Src.Height/3)) > 1 {
					t.Fatalf("%s left its named source row", edge.AbsID())
				}
				if col := edge.DstTableColumnIndex; col != nil && math.Abs(edge.Route[len(edge.Route)-1].Y-(edge.Dst.TopLeft.Y+(1.5+float64(*col))*edge.Dst.Height/3)) > 1 {
					t.Fatalf("%s left its named destination row", edge.AbsID())
				}
				box := geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))
				for _, prior := range seen {
					if prior.Overlaps(*box) {
						t.Fatalf("%s: caption %q in %s overlaps %s", engine, c.Label, box.ToString(), prior.ToString())
					}
				}
				seen = append(seen, box)
			}
		}
	}
}

func TestGridSharedBarRoutes(t *testing.T) {
	const three = `
web -> api -> orders -> stream -> metrics
app <- api <- inventory <- stream <- audit
pos -> api -> billing -> stream -> alerts`
	const four = three + "\nsdk -> api -> tax -> stream -> reports"
	for _, engine := range builtinLayoutNames() {
		for _, tc := range []struct {
			name, source string
			horizontal   bool
			links        int
		}{
			{"mapped rows", `layout: grid; layout.map: |
  web     app       pos     sdk
  api     api       api     api
  orders  inventory billing tax
  stream  stream    stream  stream
  metrics audit     alerts  reports
|` + four, false, 16},
			{"mapped columns", `layout: grid; layout.map: |
  web api orders    stream metrics
  app api inventory stream audit
  pos api billing   stream alerts
  sdk api tax       stream reports
|` + four, true, 16},
			{"three-way rows", `layout: grid {
  horizontal-gap: 16
  map: |
    web     app       pos
    api     api       api
    orders  inventory billing
    stream  stream    stream
    metrics audit     alerts
  |
}
*.width: 116
web; app; pos
api.width: 380
orders; inventory; billing
stream.width: 380
metrics; audit; alerts` + three, false, 12},
		} {
			t.Run(engine+"/"+tc.name, func(t *testing.T) {
				g := compileGridRoutes(t, engine, tc.source)
				if len(g.Edges) != tc.links {
					t.Fatalf("got %d links, want %d", len(g.Edges), tc.links)
				}
				for _, e := range g.Edges {
					src, dst := e.Src, e.Dst
					cell := src
					if src.ID == "api" || src.ID == "stream" {
						cell = dst
					}
					r := e.Route
					if e.IsCurve || len(r) != 2 {
						t.Fatalf("%s: expected a single straight segment", e.AbsID())
					}
					p, q := r[0], r[1]
					center, a, b := cell.Center().X, p.X, q.X
					start, end := p.Y-(src.TopLeft.Y+src.Height), q.Y-dst.TopLeft.Y
					if tc.horizontal {
						center, a, b = cell.Center().Y, p.Y, q.Y
						start, end = p.X-(src.TopLeft.X+src.Width), q.X-dst.TopLeft.X
					}
					// Odd dimensions can round by half a pixel along a route when clipped.
					if a != center || b != center || math.Abs(start) > .5 || math.Abs(end) > .5 {
						t.Errorf("%s: route %v to %v should meet the facing edges on axis %g", e.AbsID(), *p, *q, center)
					}
				}
			})
		}
	}
}

func TestGridSharedBarReciprocalLinks(t *testing.T) {
	const source = "layout: grid; layout.map: |\n a b c\n hub hub hub\n|\na -> hub\nb -> hub\nhub -> b: ack\nc -> hub"
	for _, engine := range builtinLayoutNames() {
		t.Run(engine, func(t *testing.T) {
			g := compileGridRoutes(t, engine, source)
			for _, e := range []*d2graph.Edge{g.Edges[0], g.Edges[3]} {
				if r := e.Route; len(r) != 2 || r[0].X != e.Src.Center().X || r[1].X != r[0].X {
					t.Fatalf("%s: lost fixed route", e.AbsID())
				}
			}
			fwd, back := g.Edges[1].Route, g.Edges[2].Route
			if fwd[0].Equals(back[len(back)-1]) && fwd[len(fwd)-1].Equals(back[0]) {
				t.Fatalf("reciprocal connections share ports %v and %v", fwd, back)
			}
		})
	}
}
