package d2lib

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridParallelCaptions(t *testing.T) {
	const exchange = `orders: Orders
bank: Payments
orders -> bank: authorize
bank -> orders: reference ID
orders -> bank: capture funds
bank -> orders: receipt`
	for _, tc := range []struct{ name, src string }{
		{"requests and responses", "layout: grid {columns: 2; gap: 8}\n" + exchange},
		{"vertical", "layout: grid {columns: 1; gap: 8}\n" + exchange},
		{"between spans", `layout: grid {gap: 0; map: |
ingress orders queues audit
ingress bank   jobs   audit
|}
` + exchange},
		{"shared service", `layout: grid {gap: 0; map: |
trace trace trace
auth  logs  cache
auth  user  events
audit audit audit
|}
auth -> user: get profile
user -> auth: signed claim
auth <-> user: renew session
auth <- user: revoke tokens`},
		{"mixed", `layout: grid {gap: 0; columns: 2}
api -> db
api <- db
api -> db: update order
api -> db: query history
db -> api
db -> api: return records`},
		{"unlabeled", `layout: grid {gap: 0; rows: 2; flow: column}
a <-> b
a <-> b
a <-> b
a <-> b`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkParallelGrid(t, tc.src, 2)
		})
	}
}

func TestGridParallelLocality(t *testing.T) {
	const pair = `layout: grid {columns: 3; gap: 16}
a; b; c; d; e; f; g; h; i
a -> b: submit order
b -> a: status`
	d, _ := compileSizedGrid(t, pair)
	more, _ := compileSizedGrid(t, pair+"\nh -> i: event")
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		before, after := shapeByID(t, d, id), shapeByID(t, more, id)
		if before.Width != after.Width || before.Height != after.Height {
			t.Errorf("unrelated link resized %q", id)
		}
	}
}

func TestGridParallelTurns(t *testing.T) {
	for _, tc := range []struct{ name, grid string }{
		{"around cache", "orders cache bank"},
		{"vertical", "orders\ncache\nbank"},
		{"interior", "web jobs api\norders cache bank\ncli agent db"},
		{"diagonal", "web jobs cache\nui orders api\ncli agent bank"},
		{"long diagonal", "web orders cli\njobs ui agent\ncache api bank"},
		{"reverse", "bank jobs web\ncache orders ui\ncli agent db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkParallelGrid(t, `layout: grid {gap: 8; map: |
`+tc.grid+`
|}
orders: Orders
bank: Payments
orders -> bank: authorize
bank -> orders: order ID
orders -> bank: capture
bank -> orders: receipt`, 4)
		})
	}
}

// Moving a call and its reply apart must not put either one on the line of
// another connection. A loop needs a line of its own from the start.
func TestGridSeparateRuns(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"straight reply", `layout: grid {gap: 10; rows: 2; columns: 3; flow: column}
A; B; C; D
A -> E
E -> A
A -> D`},
		{"captioned call", `layout: grid {gap: 0; columns: 4}
A; B; C; D; E; F
B <-> D
D <- B
E -- C: publish`},
		{"turning reply", `layout: grid {gap: 4; columns: 2}
A
B <-> C
B <-> C: sync
A -- D`},
		{"retry", `layout: grid {columns: 2}
A; B
A -> B
B -> A
B -> B`},
		{"retry after two calls", `layout: grid {columns: 2}
A; B
B -> A
B -> A
B -> B`},
		{"retry in a chain", `layout: grid {columns: 3}
A; B; C
A -> B
B -> C
C -> B
B -> A
B -> B`},
		{"retry at the far end", `layout: grid {map: |
  _ A A B
  _ _ _ _
|}
B -- A: sync
B <- B
B -> A`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileSizedGrid(t, tc.source)
			for i, c := range d.Connections {
				for _, o := range d.Connections[:i] {
					for j, b := range c.Route[1:] {
						for k, v := range o.Route[1:] {
							a, u := c.Route[j], o.Route[k]
							x := min(max(a.X, b.X), max(u.X, v.X)) - max(min(a.X, b.X), min(u.X, v.X))
							y := min(max(a.Y, b.Y), max(u.Y, v.Y)) - max(min(a.Y, b.Y), min(u.Y, v.Y))
							if min(x, y) == 0 && max(x, y) > 1 {
								t.Errorf("%s and %s share %g pixels", c.ID, o.ID, max(x, y))
							}
						}
					}
				}
			}
		})
	}
}

func checkParallelGrid(t *testing.T, src string, points int) {
	t.Helper()
	d, g := compileSizedGrid(t, src)
	checkGridRoutes(t, g)
	var ports []*geo.Point
	checkTurnClearance(t, d, g)
	for i, c := range d.Connections {
		if len(c.Route) != points {
			t.Fatalf("connection %d expected %d points: %v", i, points, c.Route)
		}
		for k, q := range c.Route[1:] {
			p := c.Route[k]
			if p.X != q.X && p.Y != q.Y {
				t.Errorf("connection %d has a diagonal segment %v to %v", i, p, q)
			}
			s := geo.Segment{Start: p, End: q}
			for _, other := range d.Connections[:i] {
				for j, z := range other.Route[1:] {
					if s.Intersects(geo.Segment{Start: other.Route[j], End: z}) {
						t.Errorf("connection %d crosses %s", i, other.ID)
					}
				}
			}
		}
		for _, p := range []*geo.Point{c.Route[0], c.Route[len(c.Route)-1]} {
			for _, q := range ports {
				if math.Hypot(p.X-q.X, p.Y-q.Y) < 14 {
					t.Errorf("crowded attachment points %v and %v", p, q)
				}
			}
			ports = append(ports, p)
		}
		if c.Label == "" {
			continue
		}
		p := c.GetLabelTopLeft()
		text := geo.NewBox(p, float64(c.LabelWidth), float64(c.LabelHeight))
		for j, other := range d.Connections {
			if j == i {
				continue
			}
			for k, q := range other.Route[1:] {
				if text.Intersects(geo.Segment{Start: other.Route[k], End: q}, 0) {
					t.Errorf("%q covers connection %d", c.Label, j)
				}
			}
		}
	}
}

func TestGridBranchTurns(t *testing.T) {
	const cells = "Cart; Orders; Search; Catalog; Pricing; Ledger\n"
	for _, tc := range []struct{ name, src string }{
		{"into shared service", `layout: grid {columns: 2; gap: 0}
Cart; Orders; Search; Catalog
Catalog -> Cart: events
Orders -> Cart`},
		{"out of shared service", "layout: grid {columns: 3; gap: 8}\n" + cells + `Search -> Cart: update
Search -> Pricing: lookup`},
		{"inside turn", "layout: grid {columns: 3; gap: 20}\n" + cells + `Pricing -> Cart: events
Search -> Cart: publish`},
		{"two forward turns", "layout: grid {columns: 3; gap: 8}\n" + cells + `Queue; Audit; Events
Events -> Catalog
Events -> Pricing`},
	} {
		t.Run(tc.name, func(t *testing.T) { checkParallelGrid(t, tc.src, 4) })
	}
}

func TestGridCrowdedTurns(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"two sets on one face", `layout: grid {gap: 0; map: |
a a a a a
f e d c b
f i h g b
f l k j b
m m m m m
|}
m <- d: check order
d -> m: poll for changes
m <- d
d -> m: deliver invoices
d <- e: deliver invoices
e -> d: check order
d <- e: payment status
e -> d: payment status`},
		{"caption between columns", `layout: grid {gap: 0; map: |
a a a a
b c d e
b f g h
b i j k
|}
a: Queue {shape: queue}
b: Inbox
c: API {shape: cylinder}
d: API
e: Store
f: Store
g: Accounts
h: API {shape: cylinder}
i: Oregon
j: Accounts {shape: queue}
k: Inbox
j -> d: poll for changes
d -> i`},
		{"narrow bars", `layout: grid {gap: 4; map: |
j j j j j
f i h g b
f e d c b
a a a a a
|}
c -> e: request new access token`},
		{"loop beside a bar", `layout: grid {gap: 8; map: |
k j i b
h g f b
e d c b
a a a a
|}
i -> f: acknowledge payment
f -> f: retry`},
		{"crossing messages", `layout: grid {gap: 4; map: |
k h e a
j g d a
i f c a
b b b a
|}
a: Store
b: Action handler
c: API
d: Logs
e: Queue
f: SQL
g: Inbox
h: Oregon
i: Logs
j: Reports
k: Logs
b <-> d: sync
d -> b: sync
f -> g: retry
g <-> d: record account activity
e <- f: fetch slots
f -> e: acknowledge payment`},
		{"side entrance", `layout: grid {gap: 4; map: |
a a a a a
b c d e f
b g h i f
b j k l f
m m m m m
|}
g <- i: retry
i -> g: sync
j -> f: request new access token`},
		{"two closed sides", `layout: grid {gap: 0; map: |
a b c d
e b f d
g g g d
|}
a: API
b: Inbox
c: Action handler
d: Store
e: Store
f: Action handler
g: Logs
e -> f: return results`},
		{"competing turn", `layout: grid {gap: 0; map: |
a a a a a
f e d c b
f i h g b
j j j j j
|}
g <-> f: deliver invoices
c <-> i: poll for changes
i -> c: sync`},
		{"three directions", `layout: grid {gap: 0; map: |
a a a a
b c d e
b f g e
b h i e
|}
f <- b: request
i <-> d: acknowledge payment
a <-> f: acknowledge payment`},
		{"enclosed", `layout: grid {gap: 0; map: |
a a a a
b c d e
b f g e
b h i e
|}
f -> e: acknowledge payment
e -> f: request`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
		})
	}
}

func checkTurnClearance(t *testing.T, d *d2target.Diagram, g *d2graph.Graph) {
	t.Helper()
	var boxes []*geo.Box
	for _, c := range d.Connections {
		for j, q := range c.Route[1:] {
			s := geo.Segment{Start: c.Route[j], End: q}
			for _, o := range g.Objects {
				if o.AbsID() != c.Src && o.AbsID() != c.Dst && o.Intersects(s, -1) {
					t.Errorf("%q crosses %s", c.Label, o.ID)
				}
			}
		}
		if c.Label == "" {
			continue
		}
		p := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		box := geo.NewBox(geo.NewPoint(x, y), w, h)
		for _, o := range g.Objects {
			// A label belongs inside the frame enclosing both endpoints.
			if o.IsContainer() && strings.HasPrefix(c.Src, o.AbsID()+".") && strings.HasPrefix(c.Dst, o.AbsID()+".") {
				continue
			}
			if box.Overlaps(*o.Box) {
				t.Errorf("%q covers %s", c.Label, o.ID)
			}
		}
		for _, b := range boxes {
			if box.Overlaps(*b) {
				t.Errorf("%q covers another caption", c.Label)
			}
		}
		boxes = append(boxes, box)
	}
}

func TestGridOpeningFlushCells(t *testing.T) {
	const pair = `layout: grid {map: |
a b c
d e f
|;gap: 0}
a -> b
d -> f: `
	const rest = "\nf -> d: ok\nd -> f: ack"
	for _, tc := range []struct {
		caption string
		flush   bool
	}{{"ok", true}, {"order ID", false}} {
		t.Run(tc.caption, func(t *testing.T) {
			d, g := compileSizedGrid(t, pair+tc.caption+rest)
			a, b := shapeByID(t, d, "a"), shapeByID(t, d, "b")
			gap := float64(b.Pos.X - a.Pos.X - a.Width)
			if tc.flush {
				if gap != 0 {
					t.Errorf("unexpected gap of %g", gap)
				}
				return
			}
			c := d.Connections[0]
			marker, _ := c.DstArrow.Dimensions(c.StrokeWidth)
			start, end := g.Edges[0].EndpointStrokeWidths()
			if gap < marker+(start+end)/2+c.StrokeWidth {
				t.Errorf("gap of %g cuts off arrow to b", gap)
			}
		})
	}
}

func TestGridCaptionMarkers(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"one way", `layout: grid {columns: 2; gap: 0}
web -> api: submit order`},
		{"two ways", `layout: grid {columns: 2; gap: 4}
web; api
api <-> web: submit order`},
		{"wider stroke", `layout: grid {columns: 2; gap: 0}
api -> web: submit order {style.stroke-width: 6}`},
		{"beside a loop", `layout: grid {columns: 3; gap: 0}
Client; Orders; Payouts
Search; Shipping; Users
Payouts -> Search
Search <- Search: retry the payment
Search -> Client
Users -> Search
Search <-> Shipping: read`},
		{"loop in a crowded row", `layout: grid {columns: 3; gap: 0}
Tax; Store; Cache
Bus; API; Payments
Billing; DB; Shipping
Bus -> Bus: retry the payment
Store -> Bus
DB -> Bus
Billing -> Bus: publish
Cache -> Bus
Payments -> Bus
Shipping <-> Bus: publish
Tax <-> Bus`},
		{"loop under a turn", `layout: grid {columns: 2; gap: 0}
Cart; Users
DB; Payments
Payments -> DB
Users -> DB
Cart -> Users
Payments -> Cart
Users -> Payments
DB -> DB: retry the payment`},
		{"loop in a map", `layout: grid {gap: 0; map: |
 Cart Users
 DB Payments
|}
Cart; Users
DB; Payments
Payments -> DB
Users -> DB
Cart -> Users
Payments -> Cart
Users -> Payments
DB -> DB: retry the payment`},
		{"busy face", `layout: grid {gap: 8; map: |
a b c
d e f
g h i
|}
a: Web
b: Checkout
c: Mobile
d: Read API
e: Orders
f: Ledger
g: SQL
h: Events
i: Reports
b -> e: authorize
e -> b: capture funds
b -> e: payment status
b -> i: batch
a -> e: push
d -> g: replicate`},
		{"sealed lane", `layout: grid {gap: 0; map: |
c g g l
c f j l
b b i i
a e h k
a d d k
|}
a: Reports {shape: queue}
b: Logs
c: Oregon {shape: cylinder}
d: SQL {shape: cylinder}
e: Logs
f: Action handler {shape: cylinder}
g: SQL
h: Accounts
i: Reports
j: Inbox {shape: cylinder}
k: Logs
l: Accounts
h -> j: check order
j -> h
j -> c: request new access token`},
		{"trapped caption", `layout: grid {gap: 16; map: |
i a a a
i g e b
i h f c
i d d d
|}
a <- i: poll for changes
f -> a: acknowledge payment
f <-> c: fetch slots
c -> f: return results`},
		{"different route", `layout: grid {gap: 16; map: |
q q q q q
j p o n f
j m l k f
j i h g f
e d c b a
|}
g <-> m
j -> k: payment status`},
		{"retry loop", `layout: grid {gap: 0; map: |
a a a a
b c d e
b f g h
b i j k
|}
a: API
b: API
c: API
d: API
e: API
f: API
g: API
h: API
i: API
j: API
k: API
d <-> b
d -> i: deliver invoices
a -> f: acknowledge payment
f -> f: retry`},
		{"unbalanced bypass", `layout: grid {gap: 0; map: |
a f f f q
b g k n q
c h l o q
d i m p q
e j j j q
|}
i <- p: record account activity
p -> i
l <- a`},
		{"turn past a bar", `layout: grid {gap: 4; map: |
a b b b
a c f h
a d g i
a e e e
|}
a: API
b: API
c: API
d: API
e: API
f: API
g: API
h: API
i: API
b <- g: acknowledge payment
g -> b`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
			if tc.name == "beside a loop" {
				// The straight call can slide over without widening the
				// gap for the whole row or sending Users outside the grid.
				client, search := g.Root.Children["client"], g.Root.Children["search"]
				if gap := search.TopLeft.Y - client.TopLeft.Y - client.Height; gap > 60 {
					t.Errorf("unneeded extra clearance, gap %g", gap)
				}
				for _, c := range d.Connections {
					if c.Src == "Users" {
						for _, q := range c.Route {
							if q.Y > search.TopLeft.Y+search.Height {
								t.Errorf("unexpected outside detour at %v", q)
							}
						}
					}
				}
			}
			if len(d.Connections) == 1 && len(d.Connections[0].Route) != 2 {
				t.Fatal("facing cells should stay on a straight line")
			}
			for _, c := range d.Connections {
				if c.Label == "" {
					continue
				}
				p := c.GetLabelTopLeft()
				x, y, w, h := c.LabelFillBounds(p.X, p.Y)
				box := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, other := range d.Connections {
					// These grids use rectangular turns. Check the full width
					// of each marker against the painted caption background.
					check := func(head d2target.Arrowhead, tip, next *geo.Point) {
						length, width := head.Dimensions(other.StrokeWidth)
						if length == 0 {
							return
						}
						var marker *geo.Box
						switch {
						case tip.X == next.X:
							marker = geo.NewBox(geo.NewPoint(tip.X-width/2, tip.Y+min(0, math.Copysign(length, next.Y-tip.Y))), width, length)
						case tip.Y == next.Y:
							marker = geo.NewBox(geo.NewPoint(tip.X+min(0, math.Copysign(length, next.X-tip.X)), tip.Y-width/2), length, width)
						default:
							t.Fatalf("unexpected diagonal on %s", other.ID)
						}
						if box.Overlaps(*marker) {
							t.Errorf("caption %q covers the arrow on %s", c.Label, other.ID)
						}
					}
					r := other.Route
					check(other.SrcArrow, r[0], r[1])
					check(other.DstArrow, r[len(r)-1], r[len(r)-2])
				}
			}
		})
	}
}

// Class and marker styling should not turn two lanes into one.
// Exercise both direct routing and a grid with an unrelated turn.
func TestGridStyledLinks(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		lanes     int
	}{
		{"border", `layout: grid {columns: 2; gap: 0}
a: Edge {style.stroke-width: 15}
b: API {style.stroke-width: 1.5}
a <- b: ID {style.stroke-width: 1; source-arrowhead.shape: triangle}`, 1},
		{"payment", `layout: grid {columns: 2; gap: 16}
shop: Checkout {style.stroke-width: 3}
gateway: Payments {style.stroke-width: 3}
shop -> gateway: authorize {style.stroke-width: 3; target-arrowhead.shape: diamond}
gateway -> shop: approved {style.stroke-width: 4; target-arrowhead.shape: triangle}
shop -> gateway: capture {style.stroke-width: 2; target-arrowhead.shape: box}
gateway -> shop: receipt {style.stroke-width: 3; target-arrowhead.shape: circle}`, 4},
		{"class", `classes.exchange: {style.stroke-dash: 3}
layout: grid {columns: 2; gap: 12}
a: Edge
b: API
a <-> b: events {class: exchange; style.stroke-width: 4; source-arrowhead.shape: diamond; target-arrowhead.shape: circle}
b <-> a: traces {class: exchange; style.stroke-width: 4; source-arrowhead.shape: diamond; target-arrowhead.shape: circle}`, 2},
		{"unrelated", `layout: grid {columns: 2; gap: 24}
a: Edge
b: API
c; d; e; f
a <-> b: events {style.stroke-width: 5; source-arrowhead.shape: diamond; target-arrowhead.shape: circle}
b <-> a: traces {style.stroke-width: 5; source-arrowhead.shape: diamond; target-arrowhead.shape: circle}
c -> f: write audit log`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileSizedGrid(t, tc.src)
			checkStyledLanes(t, d, tc.lanes)
		})
	}
}

func checkStyledLanes(t *testing.T, d *d2target.Diagram, n int) {
	t.Helper()
	if len(d.Connections) < n {
		t.Fatalf("missing links: %d of %d", len(d.Connections), n)
	}
	shapes := gridEdgeShapeMap(d.Shapes)
	var last, radius float64
	for i, c := range d.Connections[:n] {
		if len(c.Route) != 2 || c.Route[0].Y != c.Route[1].Y {
			t.Fatalf("%s did not stay on its own horizontal lane: %v", c.ID, c.Route)
		}
		r := c.StrokeWidth / 2
		p := c.GetLabelTopLeft()
		x, _, w, _ := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		for j, head := range []d2target.Arrowhead{c.SrcArrow, c.DstArrow} {
			size, h := head.Dimensions(c.StrokeWidth)
			if size == 0 {
				continue
			}
			if head == d2target.DiamondArrowhead {
				size += .9 * c.StrokeWidth
			}
			r = max(r, h/2)
			at := c.Route[j].X
			id := c.Src
			if j == 1 {
				id = c.Dst
			}
			size += shapes[id].StrokeWidth / 2
			if at < c.Route[1-j].X && at+size > x || at > c.Route[1-j].X && at-size < x+w {
				t.Fatalf("%q covers its %s marker at %v (reach %v, label %v..%v)", c.Label, id, at, size, x, x+w)
			}
		}
		y := c.Route[0].Y
		if i > 0 && math.Abs(y-last) < radius+r {
			t.Fatalf("%q shares a port or marker with the preceding link at y=%v..%v", c.Label, last, y)
		}
		if i > 0 && y < last {
			t.Fatalf("%q changed the declaration order of the lanes", c.Label)
		}
		last, radius = y, r
	}
}

func TestGridStyledTransition(t *testing.T) {
	const links = `
edge: Edge {style.stroke-width: 1}
api: API {style.stroke-width: 1}
edge <-> api: events {style.stroke-width: 1; source-arrowhead.shape: diamond; target-arrowhead.shape: diamond}
edge <-> api: traces {style.stroke-width: 1; source-arrowhead.shape: diamond; target-arrowhead.shape: diamond}
steps: {expand: {
  edge.style.stroke-width: 15
  api.style.stroke-width: 15
  (edge <-> api)[0].style.stroke-width: 15
  (edge <-> api)[1].style.stroke-width: 15
`
	const start = `vars: {d2-config: {animate-interval: 1s; animate-duration: 800ms}}
layout: grid {
  gap: 6
  map: |
    edge api
  |
}
`
	d, _ := compileSizedGrid(t, start+links+"}}")
	if !d.Steps[0].GridMotion {
		t.Fatal("lost the common playback viewport")
	}
	frames := d.Steps[0].TweenFrames
	fractional := false
	for _, frame := range frames {
		checkStyledLanes(t, frame, 2)
		sw := frame.Connections[0].StrokeWidth
		fractional = fractional || sw != math.Round(sw)
	}
	if !fractional {
		t.Fatal("missing intermediate stroke widths")
	}

	// A simultaneous slot swap must still carry both cells through the gap.
	d, _ = compileSizedGrid(t, start+links+`  layout.map: |
    api edge
  |
}}`)
	step := d.Steps[0]
	a, b := shapeByID(t, d, "edge").Pos.X, shapeByID(t, step, "edge").Pos.X
	if a >= b || len(step.TweenFrames) < 2 {
		t.Fatal("missing swap")
	}
	x := shapeByID(t, step.TweenFrames[len(step.TweenFrames)/2], "edge").Pos.X
	if x <= a || x >= b {
		t.Fatalf("cell jumped from %v to %v, midpoint %v", a, b, x)
	}
}

func TestGridSharedServiceArrows(t *testing.T) {
	const calls = `
Client; Payments
Payouts; Cache
Catalog; Logs
Logs -> Cache
Payouts -> Cache: cache
Payments -> Cache
Catalog -> Cache
Client -> Cache`
	for _, tc := range []struct{ name, src, prefix string }{
		{"count", "layout: grid {columns: 2; gap: 0}" + calls, ""},
		{"map", `layout: grid {gap: 0; map: |
Client Payments
Payouts Cache
Catalog Logs
|}` + calls, ""},
		{"nested", "app: {\nlayout: grid {columns: 2; gap: 0}" + calls + "\n}", "app."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			cell := func(id string) d2target.Shape { return shapeByID(t, d, tc.prefix+id) }
			hub, peer, above, below := cell("Cache"), cell("Payouts"), cell("Payments"), cell("Logs")
			if hub.Height != 80 || peer.Height != hub.Height || peer.Pos.Y != hub.Pos.Y ||
				above.Height != 44 || below.Height != 44 || above.Pos.Y+above.Height != hub.Pos.Y || below.Pos.Y != hub.Pos.Y+hub.Height {
				t.Errorf("row heights %d, %d (peer %d), %d", above.Height, hub.Height, peer.Height, below.Height)
			}
			checkGridArrowSpacing(t, d, tc.prefix+"Cache", 5)
		})
	}
	for _, tc := range []struct {
		name, src string
		height    int
	}{
		{"weighted", "layout: grid {columns: 2; heights: 1 1 1; gap: 0}" + calls, 44},
		{"sized", "layout: grid {columns: 2; gap: 0}" + calls + "\nCache.height: 52", 52},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			if h := shapeByID(t, d, "Cache").Height; h != tc.height {
				t.Errorf("height %d, want %d", h, tc.height)
			}
		})
	}
}

func TestGridOccupiedPorts(t *testing.T) {
	for _, tc := range []struct {
		name, cell string
		arrows     int
		src        string
	}{
		{"diagonals", "Bus", 4, `layout: grid {columns: 2; gap: 0}
Invoices; Cart
Auth; Bus
DB; Billing
Cart -> Bus
Invoices -> Bus
DB -> Bus
Auth <-> Bus`},
		{"pair beside two callers", "Logs", 5, `layout: grid {columns: 3; gap: 0}
Client; Billing; Logs
Pricing; Invoices; Auth
Client -> Logs: log
Logs -> Billing
Auth -> Logs
Logs -> Pricing
Invoices -> Logs
Logs <-> Client
Billing -> Logs`},
		{"loops in another cell", "Tax", 2, `layout: grid {columns: 3; gap: 0}
Orders; Bus; Shipping
API; Logs; Store
Cart; Tax; Client
Logs -> Logs: renew
Logs -> Logs: retry
Tax <-> Store: save
Store <-> Tax
API -> Store`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			checkGridArrowSpacing(t, d, tc.cell, tc.arrows)
			if tc.cell == "Bus" {
				for _, c := range d.Connections {
					if (c.Src == "Invoices" || c.Src == "DB") && len(c.Route) != 2 {
						t.Errorf("expected a straight approach, got %v", c.Route)
					}
				}
			}
		})
	}
}

func checkGridArrowSpacing(t *testing.T, d *d2target.Diagram, id string, want int) {
	t.Helper()
	var tips []*geo.Point
	for _, c := range d.Connections {
		if c.Src == id && c.SrcArrow != d2target.NoArrowhead {
			tips = append(tips, c.Route[0])
		}
		if c.Dst == id && c.DstArrow != d2target.NoArrowhead {
			tips = append(tips, c.Route[len(c.Route)-1])
		}
	}
	if len(tips) != want {
		t.Fatalf("got %d arrows at %s, want %d", len(tips), id, want)
	}
	for i, p := range tips {
		for _, q := range tips[:i] {
			if math.Hypot(p.X-q.X, p.Y-q.Y) < 14 {
				t.Errorf("arrows at %v and %v are too close on %s", p, q, id)
			}
		}
	}
}

// A third call may need a separate side for its caption, even when
// the provisional ports of a pair would be clear.
func TestGridThreeCallsBetweenSpans(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {gap: 0; map: |
a e e e
a d g i
a c f h
a b b b
|}
a: Reports
b: API
c: Queue
d: API
e: Queue
f: Store
g: Logs
h: Inbox
i: Queue
d -> i: poll for changes
i -> d: record account activity
i <- g: poll for changes
i <- d
e <-> b: poll for changes
b -> e: return results
f <- d: sync
d -> f: acknowledge payment
d -> h: payment status
h -> d: request new access token`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	for i, a := range d.Connections {
		for _, b := range d.Connections[:i] {
			if a.Src == b.Src || a.Src == b.Dst || a.Dst == b.Src || a.Dst == b.Dst {
				continue
			}
			for j, q := range a.Route[1:] {
				span := geo.Segment{Start: a.Route[j], End: q}
				for k, w := range b.Route[1:] {
					if span.Intersects(geo.Segment{Start: b.Route[k], End: w}) {
						t.Errorf("independent connections %s and %s cross", a.ID, b.ID)
					}
				}
			}
		}
	}
}

func TestGridShapedParallelLinks(t *testing.T) {
	for _, tc := range []struct {
		name, src              string
		api, storage, straight int
	}{
		{"round to a common lane", `layout: grid {columns: 3; gap: 16}
Bulk.width: 224
API.shape: cylinder
Storage.shape: cylinder
API <-> Storage: ping
Storage -> API: pong`, 2, 1, 2},
		{"sloping sides", `layout: grid {columns: 2; gap: 10}
API.shape: queue
Storage.shape: hexagon
API <-> Storage: load
Storage -> API: save
API <-> Storage: read
Storage -> API: commit`, 4, 2, 4},
		{"keep the diameter", `layout: grid {columns: 2}
Storage.shape: circle
API <-> Storage: load
Storage -> API: save
API <-> Storage: read
Storage -> API: commit
API <-> Storage: write
Storage -> API: sync`, 6, 3, 6},
		{"short branch", `layout: grid {gap: 25; columns: 2; widths: equal; heights: equal}
API.shape: diamond
Storage.shape: square
Queue; Archive
Storage <-> API
API -> Storage
API <-> Storage
Storage <-> API
API -> Storage
Storage -> Queue`, 3, 5, 5},
		{"beside a fixed bar", `layout: grid {gap: 25; map: |
API     Queue
Storage Queue
Archive Archive
|}
Storage.shape: diamond
API <-> Storage: load
API <-> Storage: save
Storage <-> API
API -> Queue`, 3, 3, 3},
		{"package and callout", `layout: grid {columns: 2}
API: Jobs {shape: package; height: fit}
Storage: Storage {shape: callout; height: fit}
API <-> Storage
Storage <-> API: request ID
Storage <-> API
Storage -> API: commit
Storage <-> API: load`, 5, 4, 2},
		{"small fitted squares", `layout: grid {columns: 1}
API: A {shape: square; width: fit}
Storage: DB {shape: square; width: fit}
API -> Storage: send events
API <-> Storage: event log
Storage -> API: send events`, 2, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkTurnClearance(t, d, g)
			checkGridArrowSpacing(t, d, "API", tc.api)
			checkGridArrowSpacing(t, d, "Storage", tc.storage)
			straight := 0
			for _, c := range d.Connections {
				if c.Label != "" {
					p := c.GetLabelTopLeft()
					x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
					box := geo.NewBox(geo.NewPoint(x+4, y+2), w-8, h-4)
					for _, other := range d.Connections {
						if c.ID == other.ID {
							continue
						}
						for j, z := range other.Route[1:] {
							if box.Intersects(geo.Segment{Start: other.Route[j], End: z}, 0) {
								t.Errorf("%q covers %s", c.Label, other.ID)
							}
						}
					}
				}
				if c.Dst == "Queue" {
					continue
				}
				if len(c.Route) == 2 {
					straight++
				} else if len(c.Route) != 4 {
					t.Errorf("unexpected route for %s: %v", c.ID, c.Route)
				}
				for i, q := range c.Route[1:] {
					p := c.Route[i]
					if p.X != q.X && p.Y != q.Y {
						t.Errorf("sloped segment on %s: %v to %v", c.ID, p, q)
					}
				}
			}
			if straight != tc.straight {
				t.Errorf("got %d straight links, want %d", straight, tc.straight)
			}
		})
	}
}

func TestGridParallelCaptionAfterStretch(t *testing.T) {
	d, g := compileSizedGrid(t, `Active: {
  width: 2300
  height: 325
  layout: grid {gap: 4; map: |
    Logs  DB     _        Clients
    Logs  DB     Gateway  Clients
    Logs  Cache  Cache    _
  |}
  Cache.shape: diamond
  Cache -> Logs: reply
  Logs <-> Cache
}`)
	checkTurnClearance(t, d, g)
}

// The refresh and pagination calls can take separate lanes to Gateway.
// A fused multiply-add in the turn cost used to break an equal-cost tie
// on arm64, sending refresh across both legs of the other call.
func TestGridParallelTurnCostTie(t *testing.T) {
	d, _ := compileSizedGrid(t, `Region: {
  width: 1213
  layout: grid {
    gap: 32
    padding: 48
    map: |
      SDK      SDK      SDK
      Limiter  Auth     Auth
      Limiter  _        Keys
      Limiter  _        Keys
      Gateway  Gateway  Gateway
    |
  }
  SDK.width: fit
  Gateway.shape: circle
  Limiter.shape: cylinder
  Auth.height: fit
  Keys.height: fit
  Gateway <- SDK: next page
  SDK <-> Gateway: refresh
  Keys <-> Auth
  Limiter <-> Keys: write
  Keys -- Limiter: write
  Keys <-> SDK: sync
  SDK <-> Gateway
}`)
	page, refresh := d.Connections[0].Route, d.Connections[1].Route
	for i, p := range page[1:] {
		segment := geo.Segment{Start: page[i], End: p}
		for j, q := range refresh[1:] {
			if segment.Intersects(geo.Segment{Start: refresh[j], End: q}) {
				t.Fatalf("next page and refresh cross: %s and %s", geo.Points(page).ToString(), geo.Points(refresh).ToString())
			}
		}
	}
}
