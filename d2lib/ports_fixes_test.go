package d2lib

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func compileTALAPorts(t *testing.T, source string) *d2target.Diagram {
	t.Helper()
	engine := "tala"
	d, _, err := Compile(t.Context(), source, &CompileOptions{
		Layout:     &engine,
		LayoutFunc: d2talalayout.DefaultLayout,
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if _, err := d2svg.Render(d, nil); err != nil {
		t.Fatalf("svg render failed: %v", err)
	}
	return d
}

// TALA fuses adjacent shape: step chains and removes their connecting edges.
// scope.restore must prune those deleted edges from the real graph instead of
// leaving zero-point routes behind.
func TestPortStepFusionPrunesDeletedEdges(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
pipeline: {
  in.shape: port {side: left}
  s1: Fetch {shape: step}
  s2: Parse {shape: step}
  s3: Store {shape: step}
  in -> s1
  s1 -> s2 -> s3
}
client -> pipeline.in
`)
	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			t.Fatalf("connection %s has empty/degenerate route: %v", c.ID, c.Route)
		}
	}
	portWire(t, d, "client", "pipeline.in")
	inToStep := continuityWire(t, d, "pipeline.in", "pipeline.s1")
	if len(inToStep.Route) < 2 {
		t.Fatalf("pipeline.in -> pipeline.s1 has no route")
	}
	inShape := shapeByID(t, d, "pipeline.in")
	if !onRectEdge(inShape, inToStep.Route[0].X, inToStep.Route[0].Y) {
		t.Fatalf("pipeline.in -> pipeline.s1 detached from port: %s", geo.Points(inToStep.Route).ToString())
	}
}

// Near keys referencing objects inside a port container or across container
// boundaries must be sanitized on projected proxies so TALA does not reject them.
func TestPortCrossBoundaryNearKeys(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
svc: Service {
  in.shape: port {side: left}
  out.shape: port {side: right}
  worker
  inner_note: "Inner near worker" {shape: text; near: svc.worker}
  cross_note: "Inner near outer" {shape: text; near: client}
  in -> worker -> out
}
client -> svc.in
svc.out -> db
outer_note: "Outer near inner" {shape: text; near: svc.worker}
`)
	portWire(t, d, "client", "svc.in")
	portWire(t, d, "svc.out", "db")
	for _, id := range []string{"svc.inner_note", "svc.cross_note", "outer_note"} {
		shapeByID(t, d, id)
	}
}

// Parallel and bidirectional port pairs must split onto distinct channels while
// respecting obstacles, and non-port fan-outs or mismatched port wire styles
// must not collapse onto identical paths.
func TestPortParallelAndFanoutRoutes(t *testing.T) {
	t.Run("parallel_bidirectional", func(t *testing.T) {
		d := compileTALAPorts(t, `direction: right
a: {left: 0; top: 0; tx.shape: port {side: right}}
b: {left: 360; top: 0; rx.shape: port {side: left}}
a.tx -> b.rx: req
b.rx -> a.tx: ack
a.tx -> b.rx: retry
`)
		if len(d.Connections) != 3 {
			t.Fatalf("expected 3 connections, got %d", len(d.Connections))
		}
		for i := range d.Connections {
			for j := i + 1; j < len(d.Connections); j++ {
				if slices.EqualFunc(d.Connections[i].Route, d.Connections[j].Route, (*geo.Point).Equals) {
					t.Fatalf("parallel connections %d and %d share identical route %s", i, j, geo.Points(d.Connections[i].Route).ToString())
				}
			}
		}
	})

	t.Run("parallel_clears_obstacle", func(t *testing.T) {
		d := compileTALAPorts(t, `direction: right
a: {left: 0; top: 0; width: 140; height: 100; tx.shape: port {side: right}}
blocker: {left: 220; top: 0; width: 100; height: 100}
b: {left: 420; top: 0; width: 140; height: 100; rx.shape: port {side: left}}
a.tx -> b.rx: req
b.rx -> a.tx: ack
`)
		blk := shapeByID(t, d, "blocker")
		box := geo.NewBox(geo.NewPoint(float64(blk.Pos.X), float64(blk.Pos.Y)), float64(blk.Width), float64(blk.Height))
		for _, c := range d.Connections {
			for i := 1; i < len(c.Route); i++ {
				if box.Intersects(geo.Segment{Start: c.Route[i-1], End: c.Route[i]}, -0.01) {
					t.Fatalf("connection %s intersects blocker: %s", c.ID, geo.Points(c.Route).ToString())
				}
			}
		}
	})

	t.Run("non_port_fanout_and_distinct_styles", func(t *testing.T) {
		d := compileTALAPorts(t, `direction: right
client: Client
svc: Service {
  a.shape: port {side: left}
  b.shape: port {side: left}
  out.shape: port {side: right}
}
client -> svc.a
client -> svc.b
svc.out -> x: {style.stroke: red}
svc.out -> y: {style.stroke: blue; style.stroke-dash: 4}
`)
		ra := portWire(t, d, "client", "svc.a")
		rb := portWire(t, d, "client", "svc.b")
		if ra[0].Equals(rb[0]) {
			t.Errorf("non-port fan-out should use distinct exit anchors, both started at %v", ra[0])
		}
		rx := portWire(t, d, "svc.out", "x")
		ry := portWire(t, d, "svc.out", "y")
		if len(rx) >= 2 && len(ry) >= 2 && rx[1].Equals(ry[1]) {
			t.Errorf("differently styled wires from svc.out should not share a trunk: %v vs %v", geo.Points(rx).ToString(), geo.Points(ry).ToString())
		}
	})
}

// Port containers must keep their container title font size (e.g. 28px at level 1)
// instead of shrinking to leaf font size (16px) across leaf-proxy projection.
func TestPortContainerTitleFontSizePreserved(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
payments: Payments {
  charge.shape: port
  settled.shape: port
  charge -> worker -> settled
}
plain: Plain {
  worker
}
web -> payments.charge
payments.settled -> ledger
`)
	payments := shapeByID(t, d, "payments")
	plain := shapeByID(t, d, "plain")
	if payments.FontSize != plain.FontSize {
		t.Errorf("port container font size = %d, want %d (matching non-port container)", payments.FontSize, plain.FontSize)
	}
	if payments.FontSize < 24 {
		t.Errorf("port container font size = %d, expected container heading size >= 24", payments.FontSize)
	}
}

// A leaf with both lateral and bottom ports must reserve bottom inset when
// placing lateral ports so their captions do not overlap.
func TestPortLeafLateralAndBottomClearance(t *testing.T) {
	d := compileTALAPorts(t, `svc: Gateway {
  in1: auth_token {shape: port {side: left}}
  in2: request_body {shape: port {side: left}}
  err: audit_events {shape: port {side: bottom}}
}
a -> svc.in1
b -> svc.in2
svc.err -> log
`)
	in2 := shapeByID(t, d, "svc.in2")
	errPort := shapeByID(t, d, "svc.err")
	in2Bottom := float64(in2.Pos.Y) + float64(in2.Height)/2 + float64(in2.LabelHeight)/2
	errTop := float64(errPort.Pos.Y) - float64(errPort.LabelHeight)
	if in2Bottom > errTop {
		t.Errorf("lateral port caption bottom (%.1f) overlaps bottom port caption top (%.1f)", in2Bottom, errTop)
	}
}

// Port containers keep default OUTSIDE_TOP_LEFT icon placement across projection,
// and leaves with icons reserve space for the centered icon alongside port labels.
func TestPortIconPlacementAndClearance(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
container: Container {
  icon: https://icons.terrastruct.com/essentials%2F005-programmer.svg
  in.shape: port {side: left}
  out.shape: port {side: right}
  in -> worker -> out
}
leaf: Leaf {
  icon: https://icons.terrastruct.com/essentials%2F005-programmer.svg
  in: inbound_request {shape: port {side: left}}
  out: outbound_reply {shape: port {side: right}}
}
a -> container.in
container.out -> leaf.in
leaf.out -> b
`)
	cont := shapeByID(t, d, "container")
	if cont.IconPosition != label.OutsideTopLeft.String() {
		t.Errorf("container IconPosition = %q, want %q", cont.IconPosition, label.OutsideTopLeft.String())
	}
	leaf := shapeByID(t, d, "leaf")
	in := shapeByID(t, d, "leaf.in")
	out := shapeByID(t, d, "leaf.out")
	minNeeded := in.LabelWidth + out.LabelWidth + d2target.MAX_ICON_SIZE
	if leaf.Width < minNeeded {
		t.Errorf("leaf width %d too narrow for left/right captions + icon (need >= %d)", leaf.Width, minNeeded)
	}
}

func TestPortTitleClearsIcon(t *testing.T) {
	for _, declaration := range []string{"shape: rectangle", "shape: square", "layout: hierarchical"} {
		for _, side := range []string{"top", "bottom", "left"} {
			t.Run(declaration+"/"+side, func(t *testing.T) {
				testPortLayouts(t, fmt.Sprintf(`api: Orders {
  %s
  icon: https://icons.terrastruct.com/essentials%%2F005-programmer.svg
  in: requests {shape: port {side: %s}}
}
web -> api.in
`, declaration, side), func(t *testing.T, d *d2target.Diagram) {
					api := shapeByID(t, d, "api")
					if captionBox(api).Overlaps(*api.IconBounds(api.Geometry())) {
						t.Error("the title covers the icon")
					}
					checkPortCaptions(t, d)
				})
			})
		}
	}
}

// A title moved with label.near has its own room, clear of the content and
// the ports of its box.
func TestPortMovedTitle(t *testing.T) {
	for _, tc := range []struct{ near, side string }{
		{"top-left", "top"},
		{"bottom-left", "left"},
		{"bottom-center", "left"},
		{"bottom-right", "top"},
		{"center-left", "right"},
		{"center-right", "left"},
	} {
		t.Run(tc.near, func(t *testing.T) {
			testPortLayouts(t, fmt.Sprintf(`direction: right
shop: Order service {
  label.near: %s
  a: place order {shape: port {side: %[2]s}}
  b: cancel order {shape: port {side: %[2]s}}
  c: list orders {shape: port {side: %[2]s}}
  cart -> stock
  a -> cart
}
web -> shop.a
web -> shop.b
web -> shop.c
`, tc.near, tc.side), checkMovedTitle)
		})
	}
	// The content of a box that is a cycle, or on one, stays in the middle.
	for _, near := range []string{"center-left", "center-right"} {
		for name, src := range map[string]string{
			"cycle":    "shop: Order service {\n label.near: %s\n layout: cycle\n cart -> stock -> bill -> cart\n}\nshop -> web",
			"on cycle": "layout: cycle\nshop: Order service {\n label.near: %s\n cart -> stock\n}\nshop -> web -> mail -> shop",
		} {
			t.Run(near+"/"+name, func(t *testing.T) {
				checkMovedTitle(t, compileTALAPorts(t, fmt.Sprintf(src, near)))
			})
		}
	}
}

func checkMovedTitle(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	title := captionBox(shapeByID(t, d, "shop"))
	for _, s := range d.Shapes {
		if strings.HasPrefix(s.ID, "shop.") && title.Overlaps(*geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))) {
			t.Errorf("the title covers %s", s.ID)
		}
	}
	for _, c := range d.Connections {
		for i, end := range c.Route[1:] {
			if title.Intersects(geo.Segment{Start: c.Route[i], End: end}, 0) {
				t.Errorf("%s runs through the title", c.ID)
			}
		}
	}
	checkPortCaptions(t, d)
}

// Grid cells with protruding tabs must stay column-aligned (no asymmetric
// per-cell reserve shrinkage) and widen unset grid gaps so facing tabs clear.
func TestPortGridAlignmentAndTabGap(t *testing.T) {
	d := compileTALAPorts(t, `layout: grid {rows: 2; columns: 2}
a: Alpha {
  out: "export.v1/records" {shape: port {side: right; icon: tab}}
}
b: Beta {
  in: "ingest.v2/records" {shape: port {side: left; icon: tab}}
}
c: Gamma
d: Delta
a.out -> b.in
`)
	a := shapeByID(t, d, "a")
	b := shapeByID(t, d, "b")
	c := shapeByID(t, d, "c")
	dShape := shapeByID(t, d, "d")
	if math.Abs(float64(a.Pos.X-c.Pos.X)) > 2 {
		t.Errorf("left grid column misaligned: a.X=%d vs c.X=%d", a.Pos.X, c.Pos.X)
	}
	if math.Abs(float64(b.Pos.X-dShape.Pos.X)) > 2 {
		t.Errorf("right grid column misaligned: b.X=%d vs d.X=%d", b.Pos.X, dShape.Pos.X)
	}
	aOut := shapeByID(t, d, "a.out")
	bIn := shapeByID(t, d, "b.in")
	if aOut.Pos.X+aOut.Width >= bIn.Pos.X {
		t.Errorf("facing grid tabs overlap: a.out right=%d >= b.in left=%d", aOut.Pos.X+aOut.Width, bIn.Pos.X)
	}

	nested := compileTALAPorts(t, `panel: {
  layout: grid {rows: 2; columns: 2}
  a: Alpha {out: "export.v1/records" {shape: port {side: right; icon: tab}}}
  b: Beta {in: "ingest.v2/records" {shape: port {side: left; icon: tab}}}
  c: Gamma
  d: Delta
  a.out -> b.in
}
`)
	naOut := shapeByID(t, nested, "panel.a.out")
	nbIn := shapeByID(t, nested, "panel.b.in")
	if naOut.Pos.X+naOut.Width >= nbIn.Pos.X {
		t.Errorf("nested facing grid tabs overlap: panel.a.out right=%d >= panel.b.in left=%d", naOut.Pos.X+naOut.Width, nbIn.Pos.X)
	}
}

// Realigning a freely movable peer with its port must co-translate an attached
// unpinned near-note so the note stays adjacent to its target.
func TestPortAlignCoTranslatesNearNote(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
hub: Hub {
  p1.shape: port {side: right}
  p2.shape: port {side: right}
  p3.shape: port {side: right}
}
hub.p1 -> n1
hub.p2 -> n2
hub.p3 -> n3
note: "About n3" {shape: text; near: n3}
`)
	n3 := shapeByID(t, d, "n3")
	note := shapeByID(t, d, "note")
	n3CenterY := float64(n3.Pos.Y) + float64(n3.Height)/2
	noteCenterY := float64(note.Pos.Y) + float64(note.Height)/2
	if math.Abs(noteCenterY-n3CenterY) > float64(n3.Height)+80 {
		t.Errorf("near note drifted from n3: noteY=%.1f vs n3Y=%.1f", noteCenterY, n3CenterY)
	}
}

// A shape that lines up with a port must not end up on the line of another
// connection.
func TestPortAlignAvoidsRoutedLines(t *testing.T) {
	d := compileTALAPorts(t, `layout: hierarchical
Shop: {
  api: {
    shape: port {side: left}
  }
}
Shop.api -> Stock
Shop -> Payment service provider
Payment service provider -> Ledger
Shop -> Mail
`)
	box := continuityRect(t, d, "Stock").Inset(-8)
	c := continuityWire(t, d, "Shop", "Payment service provider")
	for i := 1; i < len(c.Route); i++ {
		a, b := c.Route[i-1], c.Route[i]
		if min(a.X, b.X) < float64(box.Max.X) && max(a.X, b.X) > float64(box.Min.X) && min(a.Y, b.Y) < float64(box.Max.Y) && max(a.Y, b.Y) > float64(box.Min.Y) {
			t.Errorf("%s runs into Stock at %v: %s", c.ID, box, geo.Points(c.Route).ToString())
		}
	}
}

// A line that merely passes by is no reason to leave the shapes of a port where
// the engine put them.
func TestPortAlignBesideRoutedLine(t *testing.T) {
	d := compileTALAPorts(t, `direction: down
Valid?: {
  shape: diamond
  yes: {shape: port {side: right}}
  no: {shape: port {side: left}}
  in: {shape: port {side: bottom}}
}
Valid? -> Delivery
Valid?.yes -> Orders
DB -> Valid?.yes
Valid? -> Reports
Support -> Valid?.yes
Valid? -> Search
`)
	pin := continuityRect(t, d, "Valid?.yes")
	for _, id := range []string{"Orders", "DB", "Support"} {
		if box := continuityRect(t, d, id); box.Min.X < pin.Max.X {
			t.Errorf("%s at %v is not beside the port at %v", id, box, pin)
		}
	}
}

// Single-port diamonds must account for top/bottom port label & tab widths and
// place non-tab diamond tip captions clear of slanted walls.
func TestPortDiamondSingleTopBottomWidthAndCaption(t *testing.T) {
	d := compileTALAPorts(t, `a -> check.in
check: Check {
  shape: diamond
  in: authentication_gateway {shape: port {side: top}}
  out: rejection_handler {shape: port {side: bottom; icon: tab}}
}
check.out -> b
`)
	check := shapeByID(t, d, "check")
	in := shapeByID(t, d, "check.in")
	out := shapeByID(t, d, "check.out")
	if check.Width < out.Width {
		t.Errorf("diamond width %d smaller than bottom tab width %d", check.Width, out.Width)
	}
	if in.LabelPosition != label.OutsideCornerNE.String() {
		t.Errorf("diamond top tip caption position = %q, want %q", in.LabelPosition, label.OutsideCornerNE.String())
	}
	if out.LabelPosition != label.InsideMiddleCenter.String() {
		t.Errorf("diamond tab caption position = %q, want %q", out.LabelPosition, label.InsideMiddleCenter.String())
	}
}

// Auto-port side inference must honor the owner's own direction (e.g. local
// direction: right inside a container) without recursively forcing parent
// direction onto port container interiors.
func TestPortLocalDirectionAutoSides(t *testing.T) {
	d := compileTALAPorts(t, `svc: Horizontal Service {
  direction: right
  in: in {shape: port}
  out: out {shape: port}
  step1 -> step2
  in -> step1
  step2 -> out
}
`)
	portOnSide(t, d, "svc", "in", "left")
	portOnSide(t, d, "svc", "out", "right")
	s1 := shapeByID(t, d, "svc.step1")
	s2 := shapeByID(t, d, "svc.step2")
	if s1.Pos.X >= s2.Pos.X {
		t.Errorf("expected step1 left of step2 under local direction: right, got %d vs %d", s1.Pos.X, s2.Pos.X)
	}
}

// PAVA slot projection prevents downstream internal peers pulling upward from
// bunching earlier ports into the bottom corner.
func TestPortPAVABalancedSlots(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
svc: Service {
  p1.shape: port {side: left}
  p2.shape: port {side: left}
  p3.shape: port {side: left}
  top_box: Top {left: 0; top: 0; width: 120; height: 60}
  mid_box: Mid {left: 0; top: 140; width: 120; height: 60}
  bot_box: Bot {left: 0; top: 280; width: 120; height: 60}
  p1 -> bot_box
  p2 -> mid_box
  p3 -> top_box
}
a -> svc.p1
b -> svc.p2
c -> svc.p3
`)
	svc := shapeByID(t, d, "svc")
	p1 := shapeByID(t, d, "svc.p1")
	p3 := shapeByID(t, d, "svc.p3")
	svcMidY := float64(svc.Pos.Y) + float64(svc.Height)/2
	groupMidY := (float64(p1.Pos.Y) + float64(p3.Pos.Y+p3.Height)) / 2
	if math.Abs(groupMidY-svcMidY) > 60 {
		t.Errorf("PAVA slots drifted off center: groupMidY=%.1f vs svcMidY=%.1f (p1.Y=%d, p3.Y=%d)", groupMidY, svcMidY, p1.Pos.Y, p3.Pos.Y)
	}
}

// A container-to-descendant edge inside a port container must exit inward from
// the nearest wall instead of exiting outward and U-turning around the container.
func TestPortContainerToChildInwardRoute(t *testing.T) {
	d := compileTALAPorts(t, `direction: right
svc: Service {
  in.shape: port {side: left}
  worker: Worker
  in -> worker
}
svc -> svc.worker
client -> svc.in
`)
	svc := continuityRect(t, d, "svc")
	c := continuityWire(t, d, "svc", "svc.worker")
	if len(c.Route) < 2 {
		t.Fatalf("expected routed container-to-child edge, got %v", c.Route)
	}
	const eps = 2.0
	for _, pt := range c.Route {
		if pt.X < float64(svc.Min.X)-eps || pt.X > float64(svc.Max.X)+eps || pt.Y < float64(svc.Min.Y)-eps || pt.Y > float64(svc.Max.Y)+eps {
			t.Errorf("container-to-child route escaped container %v at point %v (full route: %s)", svc, pt, geo.Points(c.Route).ToString())
		}
	}
}

// The port on the far wall is no reason to move a straight line off the middle
// of the inner shape.
func TestPortContainerToChildStraight(t *testing.T) {
	d := compileTALAPorts(t, `A: {
  in: {shape: port {side: top}}
  out: {shape: port {side: bottom}}
  Validate orders
}
A -> A.Validate orders
Web -> A.in
A.out -> Bank
`)
	inner := continuityRect(t, d, "A.Validate orders")
	route := portWire(t, d, "A", "A.Validate orders")
	if len(route) != 2 || math.Abs(route[0].X-float64(inner.Min.X+inner.Max.X)/2) > 1 {
		t.Errorf("not straight to the middle of %v: %s", inner, geo.Points(route).ToString())
	}
}

// A cycle elsewhere on the board is no reason to give a line that makes way for
// a port a kink.
func TestPortBesideCycleStraight(t *testing.T) {
	d := compileTALAPorts(t, `Loop: {layout: cycle; A -> B -> C -> A}
Stock: {
  api: {shape: port}
  web: {shape: port {side: top}}
}
Queue -> Reports
Stock -> Reports
`)
	if route := portWire(t, d, "Stock", "Reports"); len(route) != 2 {
		t.Errorf("not straight: %s", geo.Points(route).ToString())
	}
}

// The first run of a route moves along with an end that makes way for a port.
// It must not go through a shape then.
func TestPortBesideRunClearOfShapes(t *testing.T) {
	d := compileTALAPorts(t, `direction: down
Valid?: {
  shape: diamond
  yes: {shape: port {side: right}}
  no: {shape: port {side: top}}
}
Stock -> Fraud check
DB -> Valid?.yes
Fraud check -> Valid?
Stock -> Valid?
Valid? -> Mail
`)
	box := continuityRect(t, d, "Stock").Inset(3)
	route := continuityWire(t, d, "Stock", "Valid?").Route
	for i := 2; i < len(route); i++ {
		a, b := route[i-1], route[i]
		if min(a.X, b.X) < float64(box.Max.X) && max(a.X, b.X) > float64(box.Min.X) && min(a.Y, b.Y) < float64(box.Max.Y) && max(a.Y, b.Y) > float64(box.Min.Y) {
			t.Errorf("the connection runs through Stock at %v: %s", box, geo.Points(route).ToString())
		}
	}
}
