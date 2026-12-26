package d2lib

import (
	"image"
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2layouts/d2elklayout"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func testPortLayouts(t *testing.T, source string, check func(*testing.T, *d2target.Diagram)) {
	t.Helper()
	for _, engine := range []struct {
		name   string
		layout d2graph.LayoutGraph
	}{
		{"tala", d2talalayout.DefaultLayout},
		{"dagre", d2dagrelayout.DefaultLayout},
		{"elk", d2elklayout.DefaultLayout},
	} {
		t.Run(engine.name, func(t *testing.T) {
			d, _, err := Compile(t.Context(), source, &CompileOptions{Layout: &engine.name, LayoutFunc: engine.layout, LayoutReuse: true})
			if err != nil {
				t.Fatal(err)
			}
			check(t, d)
		})
	}
}

// The exported shape coordinates are integer pixels. Half-pixel marker
// centers can therefore round to either side of their parent's border.
func portOnSide(t *testing.T, d *d2target.Diagram, parent, name, side string) d2target.Shape {
	t.Helper()
	host := continuityRect(t, d, parent)
	pin := shapeByID(t, d, parent+"."+name)
	x, y := float64(pin.Pos.X)+float64(pin.Width)/2, float64(pin.Pos.Y)+float64(pin.Height)/2
	var ok bool
	switch side {
	case "left":
		ok = math.Abs(x-float64(host.Min.X)) <= 1 && y > float64(host.Min.Y) && y < float64(host.Max.Y)
	case "right":
		ok = math.Abs(x-float64(host.Max.X)) <= 1 && y > float64(host.Min.Y) && y < float64(host.Max.Y)
	case "top":
		ok = math.Abs(y-float64(host.Min.Y)) <= 1 && x > float64(host.Min.X) && x < float64(host.Max.X)
	case "bottom":
		ok = math.Abs(y-float64(host.Max.Y)) <= 1 && x > float64(host.Min.X) && x < float64(host.Max.X)
	}
	if !ok {
		t.Errorf("%s center (%g, %g) not on %s of %v", pin.ID, x, y, side, host)
	}
	return pin
}

func portWire(t *testing.T, d *d2target.Diagram, src, dst string) []*geo.Point {
	t.Helper()
	c := continuityWire(t, d, src, dst)
	if len(c.Route) < 2 {
		t.Fatalf("%s -> %s has no route", src, dst)
	}
	a, b := c.Route[0], c.Route[len(c.Route)-1]
	if !onRectEdge(shapeByID(t, d, src), a.X, a.Y) || !onRectEdge(shapeByID(t, d, dst), b.X, b.Y) {
		t.Fatalf("%s -> %s detached endpoint: %s", src, dst, geo.Points(c.Route).ToString())
	}
	return c.Route
}

func TestPortInterfaces(t *testing.T) {
	testPortLayouts(t, `direction: right
payments: {
  charge.shape: port
  refund.shape: port
  settled.shape: port {icon: tab}
  charge -> verify -> write -> settled
}
support -> payments.refund
web -> payments.charge
mobile -> payments.charge
payments.settled -> ledger
ledger -> archive
`, func(t *testing.T, d *d2target.Diagram) {
		if len(d.Connections) != 8 {
			t.Fatalf("expected all 8 connections, got %d", len(d.Connections))
		}
		charge := portOnSide(t, d, "payments", "charge", "left")
		refund := portOnSide(t, d, "payments", "refund", "left")
		settled := portOnSide(t, d, "payments", "settled", "right")
		// Declaration order wins over the order of the external clients.
		if charge.Pos.Y+charge.Height >= refund.Pos.Y {
			t.Error("charge and refund swapped or overlapped")
		}
		for _, client := range []string{"mobile", "web"} {
			in := portWire(t, d, client, "payments.charge")
			if in[len(in)-1].X != float64(charge.Pos.X) {
				t.Errorf("%s did not reach the outer face of charge", client)
			}
		}
		start := portWire(t, d, "payments.charge", "payments.verify")
		if start[0].X != float64(charge.Pos.X+charge.Width) {
			t.Error("inside wire missed the inner face of charge")
		}
		stop := portWire(t, d, "payments.write", "payments.settled")
		out := portWire(t, d, "payments.settled", "ledger")
		if stop[len(stop)-1].X != float64(settled.Pos.X) || out[0].X != float64(settled.Pos.X+settled.Width) {
			t.Error("settled wires did not attach to opposite faces")
		}
		portWire(t, d, "support", "payments.refund")
		portWire(t, d, "payments.verify", "payments.write")
		portWire(t, d, "ledger", "archive")
	})
}

func TestPortNestedOwners(t *testing.T) {
	testPortLayouts(t, `direction: right
region: {
  input.shape: port {side: left}
  api: {
    request.shape: port {side: left}
    response.shape: port {side: right}
    request -> worker -> response
  }
  output.shape: port {side: right}
  input -> api.request
  api.response -> output
}
client -> region.input
region.output -> queue
`, func(t *testing.T, d *d2target.Diagram) {
		portOnSide(t, d, "region", "input", "left")
		portOnSide(t, d, "region", "output", "right")
		portOnSide(t, d, "region.api", "request", "left")
		portOnSide(t, d, "region.api", "response", "right")
		for _, pair := range [][2]string{{"region", "region.api"}, {"region.api", "region.api.worker"}} {
			if !continuityRect(t, d, pair[1]).In(continuityRect(t, d, pair[0])) {
				t.Errorf("%s escaped %s", pair[1], pair[0])
			}
		}
		chain := []string{"client", "region.input", "region.api.request", "region.api.worker", "region.api.response", "region.output", "queue"}
		for i := 1; i < len(chain); i++ {
			portWire(t, d, chain[i-1], chain[i])
		}
	})
}

func TestPortScenarioSide(t *testing.T) {
	testPortLayouts(t, `service: {
  input.shape: port
  output.shape: port
}
client -> service.input
service.output -> queue
scenarios.move: {
  service.input.shape.side: right
  service.output.shape.side: left
}
`, func(t *testing.T, d *d2target.Diagram) {
		if len(d.Scenarios) != 1 {
			t.Fatalf("expected a scenario, got %d", len(d.Scenarios))
		}
		portOnSide(t, d, "service", "input", "top")
		portOnSide(t, d, "service", "output", "bottom")
		moved := d.Scenarios[0]
		portOnSide(t, moved, "service", "input", "right")
		portOnSide(t, moved, "service", "output", "left")
		for _, board := range []*d2target.Diagram{d, moved} {
			portWire(t, board, "client", "service.input")
			portWire(t, board, "service.output", "queue")
		}
	})
}

func TestPortDiamondAnchors(t *testing.T) {
	testPortLayouts(t, `gate: Ready? {
  shape: diamond
  yes: "" {shape: port {side: right}}
  no: "" {shape: port {side: bottom}}
}
gate.yes -> accept: yes
gate.no -> retry: no
`, func(t *testing.T, d *d2target.Diagram) {
		gate := shapeByID(t, d, "gate")
		yes := portOnSide(t, d, "gate", "yes", "right")
		no := portOnSide(t, d, "gate", "no", "bottom")
		if yes.Width != 0 || yes.Height != 0 || no.Width != 0 || no.Height != 0 {
			t.Fatal("unlabeled anchors rendered visible markers")
		}
		if math.Abs(float64(yes.Pos.Y-gate.Pos.Y)-float64(gate.Height)/2) > 1 || math.Abs(float64(no.Pos.X-gate.Pos.X)-float64(gate.Width)/2) > 1 {
			t.Fatal("anchor missed a diamond tip")
		}
		portWire(t, d, "gate.yes", "accept")
		portWire(t, d, "gate.no", "retry")
	})
}

// Different wires between the same owners coalesce for placement only.
func TestPortMixedConnections(t *testing.T) {
	testPortLayouts(t, `direction: left
producer: {
  output.shape: port
  worker -> output
}
consumer: {
  input.shape: port
  reset.shape: port
  input -> handler
}
producer.output -> consumer.input: public
producer -> consumer: owner
producer.worker -> consumer.handler: internal
consumer.reset <- console
`, func(t *testing.T, d *d2target.Diagram) {
		if len(d.Connections) != 6 {
			t.Fatalf("expected 6 connections, got %d", len(d.Connections))
		}
		portOnSide(t, d, "producer", "output", "left")
		portOnSide(t, d, "consumer", "input", "right")
		for _, tc := range []struct{ src, dst, label string }{
			{"producer.output", "consumer.input", "public"},
			{"producer", "consumer", "owner"},
			{"producer.worker", "consumer.handler", "internal"},
		} {
			portWire(t, d, tc.src, tc.dst)
			if c := continuityWire(t, d, tc.src, tc.dst); c.Label != tc.label {
				t.Errorf("%s -> %s label = %q, want %q", tc.src, tc.dst, c.Label, tc.label)
			}
		}
		portOnSide(t, d, "consumer", "reset", "right")
		portWire(t, d, "consumer.reset", "console")
	})
}

func TestPortNeighborAlignment(t *testing.T) {
	testPortLayouts(t, `direction: right
Payments: {
  refund.shape: port
  charge.shape: port
  settled.shape: port
}
Checkout -> Payments.charge
Support -> Payments.refund
Payments.settled -> Ledger
Payments.settled -> Email
`, func(t *testing.T, d *d2target.Diagram) {
		for _, pair := range [][2]string{{"Support", "Payments.refund"}, {"Checkout", "Payments.charge"}} {
			route := portWire(t, d, pair[0], pair[1])
			if len(route) != 2 || route[0].Y != route[1].Y {
				t.Errorf("%s should align with %s, got %v", pair[0], pair[1], geo.Points(route).ToString())
			}
		}
		a := portWire(t, d, "Payments.settled", "Ledger")
		b := portWire(t, d, "Payments.settled", "Email")
		if !a[0].Equals(b[0]) || !a[1].Equals(b[1]) {
			t.Error("both wires should share the same exit and trunk")
		}
	})
}

// A layout engine attaches a connection of the box itself without regard to its
// ports. It should not look like a connection of one of them.
func TestPortBesideOrdinaryConnections(t *testing.T) {
	testPortLayouts(t, `Shop: {
  in: {shape: port}
  orders: {shape: port}
}
Worker -> Shop
Worker -> Shop.in
Shop.orders -> Bank
Shop -> Mail
Shop -> Logs
`, func(t *testing.T, d *d2target.Diagram) {
		for _, c := range d.Connections {
			if c.Src != "Shop" && c.Dst != "Shop" {
				continue
			}
			end := c.Route[0]
			if c.Dst == "Shop" {
				end = c.Route[len(c.Route)-1]
			}
			for _, name := range []string{"Shop.in", "Shop.orders"} {
				pin := shapeByID(t, d, name)
				x, y := float64(pin.Pos.X)+float64(pin.Width)/2, float64(pin.Pos.Y)+float64(pin.Height)/2
				if math.Hypot(end.X-x, end.Y-y) < float64(pin.Width)/2+3 {
					t.Errorf("%s ends on %s at %s", c.ID, name, end.ToString())
				}
			}
			if c.Dst != "Logs" && len(c.Route) != 2 {
				t.Errorf("%s should take its other end along, got %s", c.ID, geo.Points(c.Route).ToString())
			}
		}
	})
}

// In a grid without gaps a connection goes around the cells. It should still do
// so when it makes way for a port.
func TestPortBesideGridConnection(t *testing.T) {
	testPortLayouts(t, `layout: grid {columns: 3; gap: 0}
Web
Cache
Orders: {
  api: {shape: port {side: top}}
}
Orders -> Web
`, func(t *testing.T, d *d2target.Diagram) {
		pin := portOnSide(t, d, "Orders", "api", "top")
		route := portWire(t, d, "Orders", "Web")
		if math.Abs(route[0].X-float64(pin.Pos.X)-float64(pin.Width)/2) < float64(pin.Width)/2+3 {
			t.Errorf("the connection starts on the port: %s", geo.Points(route).ToString())
		}
		for _, pt := range route[1 : len(route)-1] {
			if pt.Y > float64(pin.Pos.Y)-10 {
				t.Errorf("the connection runs through a cell: %s", geo.Points(route).ToString())
			}
		}
	})
}

// A straight line that makes way for a port stays straight if the other
// connections leave it a little less room than the router would.
func TestPortBesideCrowdedShape(t *testing.T) {
	testPortLayouts(t, `Shop: {
  out: {shape: port}
}
Q -> Search
Q -> Delivery
Delivery -> Q
Shop -> Search
`, func(t *testing.T, d *d2target.Diagram) {
		if c := continuityWire(t, d, "Shop", "Search"); !c.IsCurve && len(c.Route) != 2 {
			t.Errorf("not straight: %s", geo.Points(c.Route).ToString())
		}
	})
}

// A connection that makes way for a port should not end up on its reply.
func TestPortBesideReply(t *testing.T) {
	for name, src := range map[string]string{
		"row": `direction: left
Shop: {
  events: {shape: port {side: right}}
}
Auth -> Shop
Auth -> DB
DB -> Shop.events
Shop -> Auth
Auth -> Queue
`,
		"column": `direction: up
Shop: {
  in: {shape: port}
  orders: {shape: port {side: top}}
}
Cache -> Shop
Shop.in -> Auth
Shop -> Logs
Logs -> Shop
Logs -> Shop.orders
Admin -> Shop
`,
		"no straight line left": `direction: left
Shop: {
  jobs: {shape: port {side: bottom}}
  admin: {shape: port}
}
Shop -> Fraud check
Orders -> Shop.jobs
Fraud check -> Shop
`,
	} {
		t.Run(name, func(t *testing.T) {
			testPortLayouts(t, src, func(t *testing.T, d *d2target.Diagram) {
				var ends []*geo.Point
				for _, c := range d.Connections {
					end := c.Route[0]
					if c.Dst == "Shop" {
						end = c.Route[len(c.Route)-1]
					} else if c.Src != "Shop" {
						continue
					}
					for _, other := range ends {
						if math.Hypot(end.X-other.X, end.Y-other.Y) < 8 {
							t.Errorf("%s shares its end %s with another connection", c.ID, end.ToString())
						}
					}
					ends = append(ends, end)
				}
			})
		})
	}
}

// The outline of a diamond is not its box. An end that makes way for a port on
// a tip should still touch it, also if it belongs to a curve or to a line that
// is a pixel off its axis.
func TestPortBesideDiamondTip(t *testing.T) {
	check := func(t *testing.T, d *d2target.Diagram) {
		o := shapeByID(t, d, "Valid?")
		w, h := float64(o.Width)/2, float64(o.Height)/2
		for _, c := range d.Connections {
			for i, id := range []string{c.Src, c.Dst} {
				if id != o.ID {
					continue
				}
				end := c.Route[i*(len(c.Route)-1)]
				gap := math.Abs(end.X-float64(o.Pos.X)-w)/w + math.Abs(end.Y-float64(o.Pos.Y)-h)/h - 1
				if gap = math.Abs(gap) / math.Hypot(1/w, 1/h); gap > 4 {
					t.Errorf("%s ends %.1f from the diamond at %s", c.ID, gap, end.ToString())
				}
			}
			for i := 1; i < len(c.Route) && !c.IsCurve; i++ {
				if a, b := c.Route[i-1], c.Route[i]; min(math.Abs(a.X-b.X), math.Abs(a.Y-b.Y)) > 1 {
					t.Errorf("%s has a slanted run: %s", c.ID, geo.Points(c.Route).ToString())
				}
			}
		}
	}
	const diamond = `Valid?: {
  shape: diamond
  yes: {shape: port {side: right}}
  no: {shape: port {side: bottom}}
}
`
	testPortLayouts(t, diamond+`Valid?.yes -> Bank
Valid? -> Mail
Orders -> Valid?
Valid? -> Support
`, check)
	t.Run("loop", func(t *testing.T) {
		testPortLayouts(t, diamond+`Orders -> Valid?
Valid?.yes -> Bank
Valid? -> Valid?: retry
`, check)
	})
	t.Run("not orthogonal", func(t *testing.T) {
		check(t, compileTALAPorts(t, "layout: hierarchical {orthogonal: false}\n"+diamond+`Ledger -> Valid?.yes
Valid? -> Stock
Queue -> Valid?.yes
Valid? -> Support
Search -> Valid?
Valid? -> Warehouse
`))
	})
}

// A connection between a shape and its own port is a loop beside the port, not
// a stroke hidden under its marker or one that folds back.
func TestPortToOwnShape(t *testing.T) {
	for _, ends := range [][2]string{{"Shop", "Shop.api"}, {"Shop.api", "Shop"}} {
		for _, side := range []string{"top", "right", "bottom", "left"} {
			t.Run(ends[0]+" on the "+side, func(t *testing.T) {
				testPortLayouts(t, "Shop: {api: {shape: port {side: "+side+"}}}\n"+ends[0]+" -> "+ends[1]+"\nShop.api -> Bank\nMail -> Shop\n", func(t *testing.T, d *d2target.Diagram) {
					route := portWire(t, d, ends[0], ends[1])
					if n := geo.Route(route).Length(); n < 40 {
						t.Errorf("the connection is %g px long: %s", n, geo.Points(route).ToString())
					}
					for i := 2; i < len(route)-1; i++ {
						if math.Hypot(route[i].X-route[i-1].X, route[i].Y-route[i-1].Y) < 4 {
							t.Errorf("the connection has a kink: %s", geo.Points(route).ToString())
						}
					}
				})
			})
		}
	}
}

// The loop of a shape should look like it does without ports, clear of them.
func TestPortSelfLoop(t *testing.T) {
	for name, src := range map[string]string{
		"port": `Worker.out.shape: port
Queue.in.shape: port
Queue.dead.shape: port
Worker.out -> Queue.in
Worker.out -> Queue.dead
Worker -> Worker
`,
		"port under the loop": `Worker: {
  jobs: "" {shape: port {side: top}}
  retries: "" {shape: port {side: top}}
}
Mail -> Worker.jobs
Clock -> Worker.retries
Worker -> Worker
`,
		"port at an end": `Worker: {
  jobs: {shape: port {side: left}}
}
Worker -> Worker: retry
`,
		"tab": `Worker.out: {
  shape: port {icon: tab}
}
Worker.out -> Queue
Worker -> Worker: retry
`,
	} {
		t.Run(name, func(t *testing.T) {
			testPortLayouts(t, src, func(t *testing.T, d *d2target.Diagram) {
				route := portWire(t, d, "Worker", "Worker")
				a, b := route[0], route[len(route)-1]
				if math.Hypot(a.X-b.X, a.Y-b.Y) < 16 {
					t.Errorf("the loop collapsed: %s", geo.Points(route).ToString())
				}
				for _, o := range d.Shapes {
					if o.PortMarker == "" {
						continue
					}
					pin := continuityRect(t, d, o.ID).Inset(-4)
					if image.Pt(int(a.X), int(a.Y)).In(pin) || image.Pt(int(b.X), int(b.Y)).In(pin) {
						t.Errorf("the loop ends on %s at %v: %s", o.ID, pin, geo.Points(route).ToString())
					}
				}
			})
		})
	}
}

// The label of an arrowhead sits to the right of a line that runs down, like
// the name of a port on that line. It should take the other side, unless
// something else is there.
func TestPortNameBesideEndLabel(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		flipped   bool
	}{
		{"both faces", `direction: down
Orders: {
  place: POST /orders {shape: port; shape.side: top}
  done: order.created {shape: port; shape.side: bottom}
  place -> Validate: {source-arrowhead: 1}
  Validate -> done: {target-arrowhead: "0..*"}
}
`, true},
		{"title in the way", `Orders: A very long title for this service {
  place: orders {shape: port; shape.side: top}
  place -> Validate: {source-arrowhead: from zero to many}
}
`, false},
		{"wire in the way", `Orders: {
  done: accepted {shape: port; shape.side: bottom}
  Check -> done: {source-arrowhead: 1; target-arrowhead: "0..*"}
  done -> Check: {source-arrowhead: 1; target-arrowhead: "0..*"}
}
`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(t *testing.T, d *d2target.Diagram) {
				for _, c := range d.Connections {
					if c.SrcLabel == nil && c.DstLabel == nil {
						continue
					}
					if c.FlipEndpointLabels != tc.flipped {
						t.Errorf("%s: flipped its labels: %t, want %t", c.ID, c.FlipEndpointLabels, tc.flipped)
					}
					for i, text := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
						if text == nil || !tc.flipped {
							continue
						}
						box := geo.NewBox(c.GetArrowheadLabelPosition(i == 1), float64(text.LabelWidth), float64(text.LabelHeight))
						for _, o := range d.Shapes {
							if o.PortMarker != "" && box.Overlaps(*captionBox(o)) {
								t.Errorf("%q at %s covers the name of %s", text.Label, box.ToString(), o.ID)
							}
						}
					}
				}
			}
			testPortLayouts(t, tc.src, check)
			t.Run("beside a cycle", func(t *testing.T) {
				check(t, compileTALAPorts(t, tc.src+"Loop: {layout: cycle; A -> B -> C -> A}"))
			})
		})
	}
}

func TestPortSQLColumn(t *testing.T) {
	testPortLayouts(t, `direction: right
svc.db.shape: port
users: {shape: sql-table; id: int; email: text; balance: int}
svc.db -> users.balance
`, func(t *testing.T, d *d2target.Diagram) {
		table := shapeByID(t, d, "users")
		r := portWire(t, d, "svc.db", "users")
		want := float64(table.Pos.Y) + 3.5*table.SQLRowHeight()
		if y := r[len(r)-1].Y; math.Abs(y-want) > 1 {
			t.Errorf("attached to y=%v, want balance row y=%v", y, want)
		}
	})
}

func TestPortsAlongsideSequence(t *testing.T) {
	testPortLayouts(t, `svc: {
  in.shape: port
  in -> timeline
  timeline: {
    shape: sequence-diagram {numbered: true; mirrored: true}
    client -> api: authorize
    api -> client: status
  }
}
app -> svc.in
`, func(t *testing.T, d *d2target.Diagram) {
		var repeats, lines, messages int
		for _, s := range d.Shapes {
			if s.SequenceRole == "repeat" {
				repeats++
				if !continuityRect(t, d, s.ID).In(continuityRect(t, d, "svc.timeline")) {
					t.Errorf("%q escaped its sequence diagram", s.ID)
				}
			}
		}
		for _, c := range d.Connections {
			switch c.SequenceRole {
			case "lifeline":
				lines++
				actor := shapeByID(t, d, c.Src)
				if len(c.Route) != 2 || math.Abs(c.Route[0].X-float64(actor.Pos.X)-float64(actor.Width)/2) > 1 {
					t.Errorf("lifeline detached from %s", c.Src)
				}
			case "message":
				messages++
				if c.SequenceNumber != messages || c.ZIndex == 0 {
					t.Errorf("%s lost message numbering or stacking order", c.ID)
				}
			}
		}
		if repeats != 2 || lines != 2 || messages != 2 {
			t.Errorf("got %d repeats, %d lifelines and %d messages", repeats, lines, messages)
		}
		portWire(t, d, "app", "svc.in")
		portWire(t, d, "svc.in", "svc.timeline")
	})
}

func TestPortProtrudingTabs(t *testing.T) {
	for _, kind := range []string{"rectangle", "square"} {
		t.Run(kind, func(t *testing.T) {
			testPortLayouts(t, `direction: right
source: {shape: `+kind+`; out: "internal.project.v1/export/users" {shape: port {icon: tab}}}
sink: {shape: `+kind+`; in: "customer.shard.v2/apply/transactions" {shape: port {icon: tab}}}
source.out -> sink.in
source -> sink
`, func(t *testing.T, d *d2target.Diagram) {
				out := portOnSide(t, d, "source", "out", "right")
				in := portOnSide(t, d, "sink", "in", "left")
				if out.Pos.X+out.Width >= in.Pos.X {
					t.Fatalf("facing tabs overlap at x=%d and x=%d", out.Pos.X+out.Width, in.Pos.X)
				}
				portWire(t, d, "source.out", "sink.in")
				link := portWire(t, d, "source", "sink")
				for _, pin := range []d2target.Shape{out, in} {
					b := geo.NewBox(geo.NewPoint(float64(pin.Pos.X), float64(pin.Pos.Y)), float64(pin.Width), float64(pin.Height))
					for i, end := range link[1:] {
						if b.Intersects(geo.Segment{Start: link[i], End: end}, 0) {
							t.Errorf("ordinary edge %s crosses tab %q", geo.Points(link).ToString(), pin.ID)
						}
					}
				}
			})
		})
	}
}

func TestPortNonRectangularPeer(t *testing.T) {
	testPortLayouts(t, `direction: right
user.shape: person
api.request.shape: port
user -> api.request
`, func(t *testing.T, d *d2target.Diagram) {
		user := shapeByID(t, d, "user")
		r := continuityWire(t, d, "user", "api.request").Route
		if len(r) < 2 || r[0].X >= float64(user.Pos.X+user.Width)-1 || r[0].Y != r[1].Y {
			t.Errorf("route missed person outline: %s", geo.Points(r).ToString())
		}
	})
}

func TestPortSampledTransition(t *testing.T) {
	const src = `vars: {w: 200; d2-config: {animate-interval: 200ms; animate-duration: 64ms}}
direction: right
svc: {width: ${w}; out.shape: port {icon: tab}}
svc.out -> queue
steps.grow.vars.w: 400
`
	board, _ := compileContinuityTween(t, src, d2talalayout.ContinueBoard, d2talalayout.TweenResize)
	step := board.Steps[0]
	if len(step.TweenFrames) == 0 {
		t.Fatal("expected a sampled transition")
	}
	for _, frame := range append([]*d2target.Diagram{board, step}, step.TweenFrames...) {
		portOnSide(t, frame, "svc", "out", "right")
		portWire(t, frame, "svc.out", "queue")
	}
}
