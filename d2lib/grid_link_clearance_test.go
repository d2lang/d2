package d2lib

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridShortLinks(t *testing.T) {
	for _, cols := range []int{1, 2} {
		for _, link := range []string{
			"a -> b", "b -> a", "a <-> b: {style.stroke-width: 4}",
			"a <-> b: {source-arrowhead.shape: diamond; target-arrowhead.shape: diamond}",
		} {
			t.Run(fmt.Sprintf("%d columns/%s", cols, link), func(t *testing.T) {
				d, g := compileSizedGrid(t, fmt.Sprintf("layout: grid {columns: %d; gap: 4}\na; b\n%s", cols, link))
				checkGridRoutes(t, g)
				c := d.Connections[0]
				if len(c.Route) != 2 {
					t.Fatalf("expected a straight arrow, got %v", c.Route)
				}
				a, b := c.Route[0], c.Route[1]
				s, dst := g.Edges[0].EndpointStrokeWidths()
				srcWidth, _ := c.SrcArrow.Dimensions(c.StrokeWidth)
				dstWidth, _ := c.DstArrow.Dimensions(c.StrokeWidth)
				if free := math.Hypot(b.X-a.X, b.Y-a.Y) - (s+dst)/2 - srcWidth - dstWidth; free < c.StrokeWidth {
					t.Fatalf("only %g pixels of shaft between the markers", free)
				}
			})
		}
	}
	// A short link grows only the crossed gutter. Touching cells with no
	// link stay flush even when a caption needs room in the next gutter.
	d, _ := compileSizedGrid(t, "layout: grid {columns: 3; gap: 0}\na; b; c\nb -> c: fetch records")
	a, b, c := shapeByID(t, d, "a"), shapeByID(t, d, "b"), shapeByID(t, d, "c")
	if b.Pos.X != a.Pos.X+a.Width || c.Pos.X-b.Pos.X-b.Width < d.Connections[0].LabelWidth {
		t.Fatalf("unexpected gaps at %v, %v, %v", a.Pos, b.Pos, c.Pos)
	}
}

// The side of a 3D cell and the copies behind a stacked one take up part of
// the gap to the right and above.
func TestGridShortLinksBesideDepth(t *testing.T) {
	const span = "layout: grid {gap: 0; map: |\n  a b\n  a c\n|}\na; b; c\na.style.3d: true\na -> c"
	for _, src := range []string{
		"layout: grid {columns: 2; gap: 0}\na.style.3d: true; b\na -- b",
		"layout: grid {columns: 2; gap: 10}\na.style.multiple: true; b\nb -> a",
		"layout: grid {columns: 1; gap: 0}\na; b.style.3d: true\na -- b",
		"layout: grid {columns: 1; gap: 10}\na; b.style.multiple: true\na -> b",
		"layout: grid {columns: 1; gap: 0}\na; b: {shape: hexagon; style.3d: true}\na <-> b",
		"p: {layout: grid {columns: 2; gap: 0}; a.style.multiple: true; b; a -- b}",
		"layout: grid {columns: 2; gap: 0}\np: {layout: grid {columns: 1; gap: 0}; a.style.multiple: true}\nb\np.a -> b",
		"layout: grid {columns: 1; gap: 0}\nb\np: \"\" {layout: grid {columns: 1; gap: 0}; a.style.3d: true}\nb -- p.a",
		span,
	} {
		t.Run(src, func(t *testing.T) {
			d, g := compileSizedGrid(t, src)
			c, e := d.Connections[0], g.Edges[0]
			left, _ := c.SrcArrow.Dimensions(c.StrokeWidth)
			right, _ := c.DstArrow.Dimensions(c.StrokeWidth)
			start, end := c.Route[0], c.Route[len(c.Route)-1]
			if free := geo.EuclideanDistance(start.X, start.Y, end.X, end.Y) - left - right; len(c.Route) != 2 || free < c.StrokeWidth+1 {
				t.Errorf("%g pixels of shaft from %v to %v", free, *start, *end)
			}
			for _, o := range []*d2graph.Object{e.Src, e.Dst} {
				dx, dy := o.GetModifierElementAdjustments()
				depth := geo.NewBox(geo.NewPoint(o.TopLeft.X+dx, o.TopLeft.Y-dy), o.Width, o.Height)
				tip := start
				if o == e.Src {
					tip = end
				}
				if depth.Contains(tip) {
					t.Errorf("%s covers the far end %v", o.AbsID(), *tip)
				}
			}
		})
	}
}

func TestGridFacingCaptions(t *testing.T) {
	const pair = "layout: grid {columns: 2}\napi -> db: fetch records\n"
	const span = `logs; db; api
layout: grid {
  gap: 4
  map: |
    api db
    logs logs
  |
}
api -> db: fetch customer records
`
	for _, tc := range []struct{ name, source string }{
		{"shared face with turns", `layout: grid {rows: 3; flow: column; gap: 8}
a; b; c; d; e; f; g; h; i
e -> b: acknowledge payment
b <- e: expire entries
e -> c: sync
c -> e: acknowledge payment
b -> a: poll for changes
a <-> b: retry`},
		{"wrapped pipeline", `layout: grid {columns: 4; gap: 8}
s0 -> s1: store
s1 -> s2: encode
s2 -> s3: save input
s3 -> s4: user events
s4 -> s5: send
s5 -> s6: confirm
s6 -> s7: route
s7 -> s8: load
s8 -> s9: logs
s9 -> s10: store`},
		{"competing turns", `layout: grid {columns: 5; gap: 16}
a; b; c; d; e; f; g; h; i
e -> i: logs
d -> a: load
c -> f: send
i -> a: encode
c -> e: store
a -> h: logs
b -> d: logs
a -> g: logs
h -> d: save input
c -> h: user events`},
		{"competing columns", `layout: grid {rows: 3; flow: column; gap: 8}
a; b; c; d; e; f; g; h; i
a -> f: reserve inventory
d -> c: status
a -> d: order
b -> e: cart
h -> f: retry`},
		{"column flow with shared gutter", `layout: grid {flow: column; columns: 2; gap: 32}
a: Edge
b: Search
c: WMS
d: Reserve inventory
e: Queue
f: API
g: Users
h: Ledger
i: Gateway
j: Broker
j -> h: hold
j -> b: commit
h -> b: item IDs
d -> g: cart
h -> d: ack
h -> e: cart
a -> f: products
i -> h: products
i -> d: products
j -> d: hold
a -> j: ack`},
		{"span", span},
		{"cylinder", pair + "db.shape: cylinder"},
		{"self loop", pair + "db -> db: retry"},
		{"reciprocal", pair + "db -> api: return records"},
		{"parallel", pair + "api -> db: save records"},
		{"combined", span + "db.shape: cylinder\ndb -> db: retry\ndb -> api: return records"},
		{"shared service", `layout: grid {
  gap: 4
  map: |
    api db
    api worker
  |
}
api -> db: fetch customer records
api -> worker: enqueue work`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			var captions []*geo.Box
			for _, c := range d.Connections {
				p := c.GetLabelTopLeft()
				x, y, w, h := c.LabelFillBounds(p.X, p.Y)
				bounds := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, cell := range g.Objects {
					if cell.Box.Overlaps(*bounds) {
						t.Errorf("caption %q overlaps %s", c.Label, cell.ID)
					}
				}
				for _, caption := range captions {
					if caption.Overlaps(*bounds) {
						t.Errorf("caption %q overlaps another label", c.Label)
					}
				}
				captions = append(captions, bounds)
			}
			if logs := g.Root.Children["logs"]; logs != nil {
				api, db := g.Root.Children["api"], g.Root.Children["db"]
				if logs.TopLeft.X != api.TopLeft.X || logs.TopLeft.X+logs.Width != db.TopLeft.X+db.Width {
					t.Fatal("spanning bar no longer covers the widened tracks")
				}
			}
		})
	}
}

func TestGridEndLabels(t *testing.T) {
	const cells = "Customer; Order\nCustomer -> Order: "
	for _, src := range []string{
		"layout: grid {columns: 2}\n" + cells + "{source-arrowhead: one; target-arrowhead: many}",
		"layout: grid {columns: 2; gap: 20}\n" + cells + "{source-arrowhead: 1; target-arrowhead: *}",
		"layout: grid {rows: 2; gap: 10}\n" + cells + "{source-arrowhead: one; target-arrowhead: many}",
		"layout: grid {columns: 2; gap: 10}\n" + cells + "{target-arrowhead: zero or more}",
		"Shop: {layout: grid {rows: 2; gap: 10}; " + cells + "{source-arrowhead: one; target-arrowhead: many}}",
	} {
		t.Run(src, func(t *testing.T) {
			d, g := compileSizedGrid(t, src)
			var labels []geo.Box
			c := d.Connections[0]
			for _, end := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
				if end == nil {
					continue
				}
				b := geo.Box{TopLeft: c.GetArrowheadLabelPosition(end == c.DstLabel), Width: float64(end.LabelWidth), Height: float64(end.LabelHeight)}
				for _, o := range []*d2graph.Object{g.Edges[0].Src, g.Edges[0].Dst} {
					if b.Overlaps(*o.Box) {
						t.Errorf("%q covers %s", end.Label, o.ID)
					}
				}
				if len(labels) > 0 && b.Overlaps(labels[0]) {
					t.Errorf("%q covers the other label", end.Label)
				}
				labels = append(labels, b)
			}
		})
	}
}

func TestGridRoundedTurnsKeepBothEndsForward(t *testing.T) {
	for _, edge := range []string{"a -> f", "f -> a", "a <-> f"} {
		source := fmt.Sprintf("layout: grid {columns: 3; gap: 8}\na; b; c; d; e; f\n%s: {style.stroke-width: 4; style.border-radius: 64}", edge)
		d, g := compileSizedGrid(t, source)
		c := d.Connections[0]
		last := len(c.Route) - 1
		if last < 2 {
			t.Fatal("expected a turn around the intervening cells")
		}
		from, to := c.ArrowheadAdjustmentsForWidths(g.Edges[0].EndpointStrokeWidths())
		direction := func(a, b *geo.Point, u, v geo.Point) float64 {
			return (b.X-a.X)*(v.X-u.X) + (b.Y-a.Y)*(v.Y-u.Y)
		}
		var prev, end geo.Point
		i := 0
		for cmd := range c.PathCommands(from, to) {
			prev, end = end, cmd.End
			if i == 1 && direction(c.Route[0], c.Route[1], prev, end) <= 0 {
				t.Fatalf("%s: reversed source tangent from %v to %v", edge, prev, end)
			}
			i++
		}
		if direction(c.Route[last-1], c.Route[last], prev, end) <= 0 {
			t.Fatalf("%s: reversed destination tangent from %v to %v", edge, prev, end)
		}
	}
}

func TestGridTurnGutters(t *testing.T) {
	const grows = -1
	for _, tc := range []struct {
		name, layout, link string
		right, below       string
		xGap, yGap         int
	}{
		{"wrap row", "columns: 3; gap: 1", "c -> d", "b", "d", 1, grows},
		{"wrap column", "rows: 3; flow: column; gap: 1", "c -> d", "d", "b", grows, 1},
		{"flush", "columns: 3; gap: 0", "a <-> f", "b", "d", 0, 0},
		{"joined rows", "columns: 3; vertical-gap: 0; horizontal-gap: 1", "a -> e: load", "b", "d", grows, 0},
		{"joined columns", "columns: 3; horizontal-gap: 0; vertical-gap: 1", "a -> e: load", "b", "d", 0, grows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, "layout: grid {"+tc.layout+"}\na; b; c; d; e; f\n"+tc.link)
			checkGridRoutes(t, g)
			a, right, below := shapeByID(t, d, "a"), shapeByID(t, d, tc.right), shapeByID(t, d, tc.below)
			check := func(axis string, gap, want int) {
				t.Helper()
				if want == grows {
					if gap < 20 {
						t.Fatalf("%s gap %d too narrow for a turn", axis, gap)
					}
				} else if gap != want {
					t.Fatalf("unrelated %s gap changed from %d to %d", axis, want, gap)
				}
			}
			check("horizontal", right.Pos.X-a.Pos.X-a.Width, tc.xGap)
			check("vertical", below.Pos.Y-a.Pos.Y-a.Height, tc.yGap)
		})
	}
}

func TestGridTurnsRefitSpans(t *testing.T) {
	const source = `layout: grid {
  gap: 0
  map: |
    api    api   cache
    ingest sql   cache
    ingest audit bus
  |
}
api -> audit: write transaction log
cache -> audit: trace hit
`
	d, g := compileSizedGrid(t, source)
	checkGridRoutes(t, g)
	api, sql, cache := g.Root.Children["api"], g.Root.Children["sql"], g.Root.Children["cache"]
	ingest, audit, bus := g.Root.Children["ingest"], g.Root.Children["audit"], g.Root.Children["bus"]
	if api.TopLeft.X+api.Width != sql.TopLeft.X+sql.Width || cache.TopLeft.Y+cache.Height != sql.TopLeft.Y+sql.Height ||
		ingest.TopLeft.Y+ingest.Height != bus.TopLeft.Y+bus.Height {
		t.Fatal("spans no longer cover the widened tracks")
	}
	if audit.TopLeft.Y-sql.TopLeft.Y-sql.Height < float64(d.Connections[1].LabelHeight) {
		t.Fatal("missing clearance below cache")
	}
}

func TestGridEnclosedLinks(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"outside bar", `layout: grid {gap: 0; map: |
trace ingress edge
trace api     queue
trace store   queue
logs  logs    logs
|}
trace: Metrics
ingress: Web
edge: CDN
api: Checkout
queue: Events
store: Orders
logs: Logging
ingress <- trace
edge <- store`},
		{"blocked by span", `layout: grid {gap: 0; map: |
auth auth auth auth
edge api  api   telemetry
edge jobs cache telemetry
logs logs logs  logs
|}
cache -> auth: validate`},
		{"interior", `layout: grid {gap: 0; columns: 5}
a;b;c;d;e;f;g;h;i;j;k;l;m;n;o;p;q;r;s;t;u;v;w;x;y
g -> s`},
		{"caption beside hole", `layout: grid {gap: 0; map: |
Q0 Q1 Q2
Q3 Q4 Q5
Q6 Q7 Q8
_ Q10 Q11
Q12 Q13 Q14
Q15 Q16 Q17
Q18 Q19 Q20
|}
Q16 -> Q20
Q10 -> Q16: auth`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			if tc.name == "outside bar" {
				// Both wires fit in vertical lanes. No horizontal
				// seam in the stack needs to open.
				for _, pair := range [][2]string{{"ingress", "api"}, {"api", "store"}, {"store", "logs"}} {
					a, b := shapeByID(t, d, pair[0]), shapeByID(t, d, pair[1])
					if a.Pos.Y+a.Height != b.Pos.Y {
						t.Errorf("unnecessary gap between %s and %s", a.ID, b.ID)
					}
				}
			}
			for _, c := range d.Connections {
				points := c.Route
				if len(points) < 2 {
					t.Fatal("missing route")
				}
				if len(points) == 2 {
					src, _ := c.SrcArrow.Dimensions(c.StrokeWidth)
					dst, _ := c.DstArrow.Dimensions(c.StrokeWidth)
					if math.Hypot(points[0].X-points[1].X, points[0].Y-points[1].Y) <= src+dst {
						t.Errorf("%s has no room for its markers", c.ID)
					}
				}
				var paint *geo.Box
				if c.Label != "" {
					p := c.GetLabelTopLeft()
					x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
					paint = geo.NewBox(geo.NewPoint(x, y), w, h)
				}
				for _, o := range g.Objects {
					if paint != nil && o.Box.Overlaps(*paint) {
						t.Errorf("caption of %s covers %s", c.ID, o.ID)
					}
					if o.ID == c.Src || o.ID == c.Dst {
						continue
					}
					for i, b := range points[1:] {
						if o.Box.Intersects(geo.Segment{Start: points[i], End: b}, -1) || o.Box.Contains(points[i]) {
							t.Errorf("%s crosses %s", c.ID, o.ID)
						}
					}
				}
			}
		})
	}
}

func TestGridTouchingShapedCells(t *testing.T) {
	const layout = `Region: {
  layout: grid {gap: 0; map: |
    Web    Mobile  _
    API    API     Logs
    Orders Billing Logs
    DB     DB      Logs
  |}
  DB.shape: hexagon
  %s
}
`
	for _, test := range []string{
		"Web.shape: oval; Mobile -> Web",
		"Mobile.shape: package; Web -- Mobile",
		"Web.shape: hexagon; Mobile <-> Web: {target-arrowhead.shape: diamond}",
	} {
		t.Run(test, func(t *testing.T) {
			d, g := compileSizedGrid(t, fmt.Sprintf(layout, test))
			checkGridRoutes(t, g)
			c := d.Connections[0]
			start, end := c.Route[0], c.Route[len(c.Route)-1]
			left, _ := c.SrcArrow.Dimensions(c.StrokeWidth)
			right, _ := c.DstArrow.Dimensions(c.StrokeWidth)
			if math.Abs(start.X-end.X) < left+right+c.StrokeWidth {
				t.Fatalf("missing shaft between %v and %v", start, end)
			}
			api, logs := shapeByID(t, d, "Region.API"), shapeByID(t, d, "Region.Logs")
			if api.Pos.X+api.Width != logs.Pos.X {
				t.Fatal("opened an unrelated gap")
			}
		})
	}
}

func TestGridStraightLinkAtHalfPixel(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 1; gap: 1}
API.shape: package
Storage.shape: oval
API.width: 264
Storage -> API`)
	checkGridRoutes(t, g)
	path := d.Connections[0].Route
	if len(path) != 2 {
		t.Fatalf("expected a straight link, got %d points", len(path))
	}
	if path[0].X != path[1].X {
		t.Fatalf("vertical link tilted at package border from %v to %v", path[0], path[1])
	}
}
