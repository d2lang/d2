package d2lib

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func cycleCenter(s d2target.Shape) geo.Point {
	return geo.Point{X: float64(s.Pos.X) + float64(s.Width)/2, Y: float64(s.Pos.Y) + float64(s.Height)/2}
}

func checkCycle(t *testing.T, d *d2target.Diagram, start float64, hub string, ids ...string) geo.Point {
	t.Helper()
	if err := d2target.ValidateRenderTarget(d); err != nil {
		t.Fatal(err)
	}
	var center geo.Point
	ps := make([]geo.Point, len(ids))
	for i, id := range ids {
		ps[i] = cycleCenter(shapeByID(t, d, id))
		center.X += ps[i].X / float64(len(ids))
		center.Y += ps[i].Y / float64(len(ids))
	}
	if hub != "" {
		h := cycleCenter(shapeByID(t, d, hub))
		if math.Hypot(h.X-center.X, h.Y-center.Y) > 1.5 {
			t.Fatalf("hub %s at %v, expected %v", hub, h, center)
		}
	}
	r := math.Hypot(ps[0].X-center.X, ps[0].Y-center.Y)
	for i, p := range ps {
		sn, cs := math.Sincos(start + 2*math.Pi*float64(i)/float64(len(ids)))
		if math.Hypot(center.X+cs*r-p.X, center.Y+sn*r-p.Y) > 2 {
			t.Errorf("expected %s at angle %.3f on clockwise ring centered at %v, got %v", ids[i], math.Atan2(sn, cs), center, p)
		}
		for _, other := range ids[:i] {
			if continuityRect(t, d, ids[i]).Overlaps(continuityRect(t, d, other)) {
				t.Fatalf("overlapping members: %s and %s", ids[i], other)
			}
		}
	}
	return center
}

func TestCyclePlacement(t *testing.T) {
	for _, tc := range []struct {
		side  string
		angle float64
	}{
		{"auto", -math.Pi / 2}, {"top", -math.Pi / 2}, {"right", 0}, {"bottom", math.Pi / 2}, {"left", math.Pi},
	} {
		t.Run(tc.side, func(t *testing.T) {
			src := fmt.Sprintf("layout: cycle {start: %s}\nA; B.shape: circle; C.width: 260; D.shape: cylinder; E.shape: diamond", tc.side)
			d, _ := compileContinuity(t, src, nil)
			checkCycle(t, d, tc.angle, "", "A", "B", "C", "D", "E")
			if len(d.Shapes) != 5 || len(d.Connections) != 0 {
				t.Fatal("placement synthesized nodes or edges")
			}
		})
	}
}

func TestCycleCallers(t *testing.T) {
	for _, tc := range []struct {
		left, right, opt string
		rotation         float64
	}{
		{"A", "D", "", math.Pi},
		{"B", "E", "", math.Pi * 2 / 3},
		{"B", "E", "{start: left}", math.Pi},
	} {
		src := fmt.Sprintf(`Orders.out: "" {shape: port {side: right}}
Reports.out: "" {shape: port {side: left}}
Orders.out -> db.%s: writes
Reports.out -> db.%s: reads
db: {layout: cycle %s; A -> B -> C -> D -> E -> F -> A}`, tc.left, tc.right, tc.opt)
		d, _ := compileContinuity(t, src, nil)
		checkCycle(t, d, tc.rotation, "", "db.A", "db.B", "db.C", "db.D", "db.E", "db.F")
		portOnSide(t, d, "Orders", "out", "right")
		portOnSide(t, d, "Reports", "out", "left")
		if len(d.Connections) != 8 {
			t.Fatal("lost projected edge")
		}
	}
}

// Inspect the final cubics after export and stroke/arrowhead adjustment.
// Recover the circle independently from the two terminal tangents.
func paintedCircle(t *testing.T, c d2target.Connection, shapes map[string]d2target.Shape) (geo.Point, float64) {
	t.Helper()
	from, to := c.ArrowheadAdjustments(shapes)
	commands := slices.Collect(c.PathCommands(from, to))
	if !c.IsCurve || len(commands) < 2 {
		t.Fatalf("%s is not an arc", c.ID)
	}
	a, b := commands[0].End, commands[len(commands)-1].End
	v, w := commands[1].Control1, commands[len(commands)-1].Control2
	dx, dy := v.X-a.X, v.Y-a.Y
	ex, ey := w.X-b.X, w.Y-b.Y
	f := ((b.X-a.X)*ex + (b.Y-a.Y)*ey) / (dx*ey - dy*ex)
	center := geo.Point{X: a.X - dy*f, Y: a.Y + dx*f}
	radius := math.Hypot(a.X-center.X, a.Y-center.Y)
	if !(radius > 1 && radius < 30000) {
		t.Fatalf("%s: radius %g", c.ID, radius)
	}
	prev := a
	for _, cmd := range commands[1:] {
		if cmd.Kind != 'C' {
			t.Fatal("non-cubic segment on rim")
		}
		for i := 0; i <= 40; i++ {
			u := float64(i) / 40
			v := 1 - u
			bez := func(a, b, c, d float64) float64 { return v*v*v*a + 3*v*v*u*b + 3*v*u*u*c + u*u*u*d }
			x := bez(prev.X, cmd.Control1.X, cmd.Control2.X, cmd.End.X)
			y := bez(prev.Y, cmd.Control1.Y, cmd.Control2.Y, cmd.End.Y)
			if delta := math.Abs(math.Hypot(x-center.X, y-center.Y) - radius); !(delta < .015) {
				t.Fatalf("%s at %g: radial drift %gpx", c.ID, u, delta)
			}
		}
		prev = cmd.End
	}
	return center, radius
}

// Test tips, shoulders and the sides between them against the painted
// border. Contact along the centerline alone misses tangent collisions.
func checkTriangle(t *testing.T, node d2target.Shape, end, control geo.Point, sw float64) {
	t.Helper()
	center := cycleCenter(node)
	w, h := d2target.TriangleArrowhead.Dimensions(sw)
	dx, dy := control.X-end.X, control.Y-end.Y
	n := math.Hypot(dx, dy)
	dx, dy = dx/n, dy/n
	minimum := math.Inf(1)
	for i := 0; i <= 50; i++ {
		f := float64(i) / 50
		for _, side := range []float64{-1, 1} {
			x := end.X - center.X + dx*(f*w-1.5*sw) - dy*f*side*h/2
			y := end.Y - center.Y + dy*(f*w-1.5*sw) + dx*f*side*h/2
			rx, ry := float64(node.Width)/2, float64(node.Height)/2
			r := float64(node.BorderRadius)
			if node.Type == d2target.ShapeOval {
				r = rx
			}
			d := math.Hypot(max(0, math.Abs(x)-rx+r), max(0, math.Abs(y)-ry+r)) - r - node.StrokeWidth/2
			minimum = min(minimum, d)
		}
	}
	if !(minimum >= 0 && minimum < 1) {
		t.Errorf("%s: arrowhead has %gpx of clearance at %v,ctrl %v, center %v, %dx%d, radius %d", node.ID, minimum, end, control, center, node.Width, node.Height, node.BorderRadius)
	}
}

func TestCyclePaintedGeometry(t *testing.T) {
	const src = `layout: cycle
A: {width: 107; height: 54; style.stroke-width: 7}
B: {shape: circle; width: 139; style.stroke-width: 3}
C: {width: 267; height: 58; style.border-radius: 17}
D: {shape: circle; width: 80}
E: {width: 68; height: 115}
A <-> B <-> C
D <-> C
D <-> E
A <-> E
(* <-> *)[*].style.stroke-width: 10`
	d, _ := compileContinuity(t, src, nil)
	nominal := checkCycle(t, d, -math.Pi/2, "", "A", "B", "C", "D", "E")
	shapes := map[string]d2target.Shape{}
	for _, s := range d.Shapes {
		shapes[s.ID] = s
	}
	if len(d.Connections) != 5 {
		t.Fatal("lost edges")
	}
	var origin geo.Point
	var r float64
	for i, c := range d.Connections {
		center, radius := paintedCircle(t, c, shapes)
		if i == 0 {
			origin, r = center, radius
		}
		if math.Hypot(center.X-nominal.X, center.Y-nominal.Y) > 1 ||
			math.Hypot(center.X-origin.X, center.Y-origin.Y) > .05 || math.Abs(radius-r) > .05 {
			t.Fatalf("%s: different ring %v r=%g, expected %v r=%g", c.ID, center, radius, origin, r)
		}
		from, to := c.ArrowheadAdjustments(shapes)
		cmds := slices.Collect(c.PathCommands(from, to))
		last := cmds[len(cmds)-1]
		checkTriangle(t, shapes[c.Src], cmds[0].End, cmds[1].Control1, c.StrokeWidth)
		checkTriangle(t, shapes[c.Dst], last.End, last.Control2, c.StrokeWidth)
	}
	for _, gaps := range d2target.ConnectionCrossings(d.Connections, shapes, false, nil) {
		if len(gaps) > 0 {
			t.Fatalf("unexpected crossing in simple ring: %v", gaps)
		}
	}
	checkBranchSVG(t, d, 0)
}

func TestCycleCaptionOnPaintedArc(t *testing.T) {
	for _, op := range []string{"->", "<-", "<->", "--"} {
		d, _ := compileContinuity(t, `layout: cycle
A: {width: 360; height: 75}
B: {shape: circle; width: 140}
A `+op+` B: replicate {style.stroke-width: 7}
B `+op+` A: refresh`, nil)
		shapes := map[string]d2target.Shape{}
		for _, s := range d.Shapes {
			shapes[s.ID] = s
		}
		for _, c := range d.Connections {
			from, to := c.ArrowheadAdjustments(shapes)
			cmds := slices.Collect(c.PathCommands(from, to))
			if !c.IsCurve || len(cmds) < 3 || len(cmds)%2 != 1 {
				t.Fatalf("%s: no join at the middle of the arc", c.ID)
			}
			mid := cmds[len(cmds)/2].End
			if c.LabelPosition != label.UnlockedMiddle.String() {
				t.Fatalf("unexpected caption position: %s", c.LabelPosition)
			}
			caption := c.GetLabelTopLeft()
			x, y := caption.X+float64(c.LabelWidth)/2, caption.Y+float64(c.LabelHeight)/2
			// The exporter rounds each caption coordinate to the nearest pixel.
			if err := math.Hypot(x-mid.X, y-mid.Y); !(err < .72) {
				t.Errorf("%s: caption misses the arc by %.2fpx", c.ID, err)
			}
		}
	}
}

func TestCycleParallelEndpointLabels(t *testing.T) {
	for _, src := range []string{
		`layout: cycle {center: API}
API -> DB: {target-arrowhead: insert}
API -> DB: {target-arrowhead: update}`,
		`layout: cycle
West -> Central -> East -> West
West <- Central <- East <- West
(* -> *)[*].target-arrowhead: replica`,
		`layout: cycle
A -> B -> C -> D -> E -> F -> A
A <- B <- C <- D <- E <- F <- A
(* -> *)[*].target-arrowhead: replica`,
		`layout: cycle {center: Bus}
A; B; C; D; E; F
A -> B -> C -> D -> E -> F -> A
Bus -> *
Bus <- *
(* -> *)[*]: copy {source-arrowhead: from; target-arrowhead: to}`,
	} {
		d, _ := compileContinuity(t, src, nil)
		var boxes []*geo.Box
		for _, c := range d.Connections {
			if c.DstLabel == nil {
				t.Fatalf("%s: missing endpoint label", c.ID)
			}
			for i, text := range [2]*d2target.Text{c.SrcLabel, c.DstLabel} {
				if text == nil {
					continue
				}
				pos := c.GetArrowheadLabelPosition(i == 1)
				box := geo.NewBox(pos, float64(text.LabelWidth), float64(text.LabelHeight))
				for _, other := range boxes {
					if box.Overlaps(*other) {
						t.Fatalf("%s: endpoint labels overlap at %v and %v", c.ID, pos, other.TopLeft)
					}
				}
				boxes = append(boxes, box)
			}
		}
	}
}

func TestCycleEndpointLabelReuse(t *testing.T) {
	const src = `layout: cycle {center: API}
API -> DB: {target-arrowhead: insert}
API -> DB: {target-arrowhead: update}
DB.style.fill: blue
scenarios: {
  highlight: {DB.style.fill: green}
}`
	d, calls := compilePortReplay(t, src, "tala", true)
	fresh, all := compilePortReplay(t, src, "tala", false)
	assertExactDiagramAndSVG(t, d, fresh)
	if calls >= all {
		t.Errorf("paint-only change did not reuse layout: %d/%d", calls, all)
	}
}

func TestCycleHubAndBranch(t *testing.T) {
	const src = `edge: {
  layout: cycle {center: Origin}
  SFO; ORD; IAD; FRA; SIN; SYD
  Origin.release: "" {shape: port {side: left; icon: square}}
  Origin -> *
  SFO -> ORD -> IAD -> FRA -> SIN -> SYD
}
Deploy -> edge.Origin.release
(edge.IAD -> edge.FRA)[0] -> Audit: copy`
	d, _ := compileContinuity(t, src, nil)
	checkCycle(t, d, math.Pi*7/6, "edge.Origin", "edge.SFO", "edge.ORD", "edge.IAD", "edge.FRA", "edge.SIN", "edge.SYD")
	portOnSide(t, d, "edge.Origin", "release", "left")
	for _, id := range strings.Fields("SFO ORD IAD FRA SIN SYD") {
		c := continuityWire(t, d, "edge.Origin", "edge."+id)
		if c.IsCurve || len(c.Route) != 2 {
			t.Errorf("unobstructed spoke to %s is not straight", id)
		}
	}
	host := continuityWire(t, d, "edge.IAD", "edge.FRA")
	if !host.IsCurve {
		t.Fatal("branch flattened the host")
	}
	tap := continuityWire(t, d, host.ID, "Audit")
	verifyBranchContact(t, d, host.ID, tap.Route[0], 0, .1)
	checkBranchSVG(t, d, 1)
}

func TestCycleBranchContacts(t *testing.T) {
	const ring = `direction: right
X: {layout: cycle; A -> B -> C -> D -> E -> F -> A}
`
	t.Run("bridge", func(t *testing.T) {
		d, _ := compileContinuity(t, ring+`Y: {layout: cycle; A -> B -> C -> D -> E -> F -> A}
(X.B -> X.C)[0] -> (Y.E -> Y.F)[0]: sync`, nil)
		a := continuityWire(t, d, "X.B", "X.C")
		b := continuityWire(t, d, "Y.E", "Y.F")
		bridge := continuityWire(t, d, a.ID, b.ID)
		if len(bridge.Route) != 2 || bridge.Route[0].Y != bridge.Route[1].Y {
			t.Fatalf("expected a straight bridge between arcs, got %s", geo.Points(bridge.Route).ToString())
		}
		verifyBranchContact(t, d, a.ID, bridge.Route[0], 0, .1)
		verifyBranchContact(t, d, b.ID, bridge.Route[1], 1, 10)
	})
	t.Run("row", func(t *testing.T) {
		d, _ := compileContinuity(t, ring+`Audit: {shape: sql-table; id: int; actor: text}
(X.B -> X.C)[0] -> Audit.actor: sync`, nil)
		a := continuityWire(t, d, "X.B", "X.C")
		tap := continuityWire(t, d, a.ID, "Audit")
		table := shapeByID(t, d, "Audit")
		y := float64(table.Pos.Y) + float64(table.Height)*2.5/3
		if len(tap.Route) != 2 || tap.Route[0].Y != tap.Route[1].Y || math.Abs(tap.Route[1].Y-y) > .5 {
			t.Fatalf("expected a straight tap to the actor row at y=%g, got %s", y, geo.Points(tap.Route).ToString())
		}
		verifyBranchContact(t, d, a.ID, tap.Route[0], 0, .1)
	})
	t.Run("occupied face", func(t *testing.T) {
		d, _ := compileContinuity(t, ring+`Audit.trace: "" {shape: port {side: left; icon: square}}
(X.B -> X.C)[0] -> Audit: sync`, nil)
		a := continuityWire(t, d, "X.B", "X.C")
		tap := continuityWire(t, d, a.ID, "Audit")
		pin := portOnSide(t, d, "Audit", "trace", "left")
		center := cycleCenter(pin)
		end := tap.Route[len(tap.Route)-1]
		if math.Hypot(end.X-center.X, end.Y-center.Y) < float64(pin.Width)/2+tap.StrokeWidth {
			t.Fatalf("branch to Audit incorrectly terminates at its trace port: %v", end)
		}
	})
}

func TestCycleReuse(t *testing.T) {
	const src = `layout: cycle {center: H}
A; B; C; D; H.style.fill: blue
A -> B -> C -> D -> A
H -> *
scenarios: {
  restyle: {H.style.fill: green}
  rotate: {layout.start: right}
  promote: {layout.center: A}
  clear: {layout.center: null}
}`
	d, calls := compilePortReplay(t, src, "tala", true)
	fresh, all := compilePortReplay(t, src, "tala", false)
	assertExactDiagramAndSVG(t, d, fresh)
	if calls >= all {
		t.Errorf("paint-only change did not reuse layout: %d/%d", calls, all)
	}
	checkCycle(t, d, -math.Pi/2, "H", "A", "B", "C", "D")
	checkCycle(t, d.Scenarios[1], 0, "H", "A", "B", "C", "D")
	checkCycle(t, d.Scenarios[2], -math.Pi/2, "A", "B", "C", "D", "H")
	checkCycle(t, d.Scenarios[3], -math.Pi/2, "", "A", "B", "C", "D", "H")

	// The layout refits a cloud, whose label is placed by the refitted ratio.
	const cloud = `layout: cycle
AWS: {shape: cloud; api -> db -> cache}
users -> AWS
users.style.fill: red
steps: {x: {users.style.fill: blue}}`
	d, calls = compilePortReplay(t, cloud, "tala", true)
	fresh, all = compilePortReplay(t, cloud, "tala", false)
	assertExactDiagramAndSVG(t, d, fresh)
	if calls >= all {
		t.Errorf("paint-only step did not reuse layout: %d/%d", calls, all)
	}
}

func TestCycleSmallAndParallel(t *testing.T) {
	for _, src := range []string{"layout: cycle", "layout: cycle; Solo", "layout: cycle {center: H}; H", "layout: cycle; Solo -> Solo: retry"} {
		d, _ := compileContinuity(t, src, nil)
		if err := d2target.ValidateRenderTarget(d); err != nil {
			t.Fatal(src, err)
		}
		if strings.Contains(src, "retry") && !d.Connections[0].IsCurve {
			t.Fatal("lost self-loop")
		}
	}
	d, _ := compileContinuity(t, "layout: cycle; primary -> standby -> primary", nil)
	center := checkCycle(t, d, -math.Pi/2, "", "primary", "standby")
	for i, c := range d.Connections {
		if !c.IsCurve {
			t.Fatalf("%s should follow a half circle", c.ID)
		}
		x := c.Route[len(c.Route)/2].X - center.X
		if (i == 0 && x <= 0) || (i == 1 && x >= 0) {
			t.Fatal("reciprocal arrows share a half-circle")
		}
	}
	d, _ = compileContinuity(t, `layout: cycle {center: H; start: left}
A; B; C; D
H -> *: send
H <- *: reply
A -> B -> C -> D -> A
A <- B <- C <- D <- A`, nil)
	checkCycle(t, d, math.Pi, "H", "A", "B", "C", "D")
	if len(d.Connections) != 16 {
		t.Fatal("lost a parallel lane")
	}
	for _, pair := range [][2]int{{0, 4}, {8, 12}} {
		a, b := d.Connections[pair[0]], d.Connections[pair[1]]
		if math.Hypot(a.Route[0].X-b.Route[0].X, a.Route[0].Y-b.Route[0].Y) < 8 {
			t.Fatalf("coincident attachments for %s and %s", a.ID, b.ID)
		}
	}
}

func TestCycleNestedScopes(t *testing.T) {
	const src = `system: {
  layout: cycle {center: queue}
  East: {layout: cycle; a -> b -> c -> a}
  West: {layout: grid {columns: 2; flow: column}; x; y; z}
  Core: {ingress -> processor}
  queue: {broker -> log}
  East -> West -> Core -> East
  queue -> *
}`
	d, _ := compileContinuity(t, src, nil)
	again, _ := compileContinuity(t, src, nil)
	assertExactDiagramAndSVG(t, d, again)
	checkCycle(t, d, -math.Pi/2, "system.queue", "system.East", "system.West", "system.Core")
	checkCycle(t, d, -math.Pi/2, "", "system.East.a", "system.East.b", "system.East.c")
	for _, s := range d.Shapes {
		if i := strings.LastIndex(s.ID, "."); i > 0 && !continuityRect(t, d, s.ID).In(continuityRect(t, d, s.ID[:i])) {
			t.Errorf("%s escaped parent", s.ID)
		}
	}
	if !continuityWire(t, d, "system.East.c", "system.East.a").IsCurve || len(d.Connections) != 11 {
		t.Fatal("lost nested geometry")
	}
}

func TestCycleContainerInteriors(t *testing.T) {
	for _, kind := range []string{"rectangle", "diamond", "package", "cylinder", "oval", "circle", "cloud", "hexagon", "page", "person", "c4-person"} {
		t.Run(kind, func(t *testing.T) {
			src := fmt.Sprintf(`cluster: {
              shape: %s
              layout: cycle {center: Hub}
              A -> B -> C -> D -> E -> F -> A
              Hub -> *
            }`, kind)
			d, g := compileContinuity(t, src, nil)
			owner := g.Root.Children["cluster"]
			checkCycle(t, d, -math.Pi/2, "cluster.Hub", "cluster.A", "cluster.B", "cluster.C", "cluster.D", "cluster.E", "cluster.F")
			inner := owner.LayoutInnerBox()
			for _, member := range owner.ChildrenArray {
				if member.TopLeft.X < inner.TopLeft.X || member.TopLeft.Y < inner.TopLeft.Y ||
					member.TopLeft.X+member.Width > inner.TopLeft.X+inner.Width || member.TopLeft.Y+member.Height > inner.TopLeft.Y+inner.Height {
					t.Errorf("%s escaped %s interior", member.ID, kind)
				}
			}
		})
	}
}

func TestCycleObstructions(t *testing.T) {
	d, _ := compileContinuity(t, `layout: cycle {center: Hub; start: top}
A; B; C; D; E; F
Hub -> *
A -> B -> C -> D -> E -> F -> A
A -> D: failover`, nil)
	h := shapeByID(t, d, "Hub")
	c := continuityWire(t, d, "A", "D")
	for _, p := range c.EndpointMotionPath(1.5, 1.5).Points {
		if p.X >= float64(h.Pos.X)-4 && p.X <= float64(h.Pos.X+h.Width)+4 && p.Y >= float64(h.Pos.Y)-4 && p.Y <= float64(h.Pos.Y+h.Height)+4 {
			t.Fatal("chord intersects the hub")
		}
	}
	d, _ = compileContinuity(t, `layout: cycle {center: Hub; start: top}
A; B; C; D
Hub.tx: "" {shape: port {side: right; icon: square}}
Hub -> *
Hub.tx -> C`, nil)
	pin := portOnSide(t, d, "Hub", "tx", "right")
	p := continuityWire(t, d, "Hub", "B").Route[0]
	if cycleCenter(pin).Y-p.Y < float64(pin.Height)/2+1 {
		t.Fatal("ordinary spoke blocks the port's downward turn")
	}
	straight := continuityWire(t, d, "Hub", "C")
	port := continuityWire(t, d, "Hub.tx", "C")
	_, height := straight.DstArrow.Dimensions(straight.StrokeWidth)
	if port.Route[len(port.Route)-1].X-straight.Route[len(straight.Route)-1].X < height {
		t.Fatal("the port and the spoke must approach C in separate lanes")
	}
}

// A forced caption can cover a whole side of a small node. Keep that
// caption in place and measure the marker relative to its actual box.
func TestCyclePinnedCaption(t *testing.T) {
	d, g := compileContinuity(t, `layout: cycle {center: H}
A -> B -> C -> D -> A
H -> *
A.label.near: outside-bottom-center
B.label.near: outside-left-center
C.label.near: outside-top-center
D.label.near: outside-right-center`, nil)
	for _, id := range []string{"A", "B", "C", "D"} {
		o := g.Root.Children[strings.ToLower(id)]
		box := geo.NewBox(o.GetLabelTopLeft(), float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height))
		c := continuityWire(t, d, "H", id)
		n := len(c.Route)
		lo, hi, ok := c.DstArrow.ProjectedBounds(c.Route[n-2], c.Route[n-1], c.StrokeWidth)
		if !ok || box.Overlaps(*geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)) {
			t.Errorf("arrow overlaps the caption on %s", id)
		}
	}
}

func TestCycleProjectedContact(t *testing.T) {
	// The outer graph uses a leaf proxy. Test the tip in final,
	// integer SVG coordinates against the raised top of that proxy.
	d, _ := compileContinuity(t, `ring: {layout: cycle; style.3d: true; A -> B -> C -> D -> A}
app -> ring
ring -> Observer`, nil)
	c := continuityWire(t, d, "app", "ring")
	o := shapeByID(t, d, "ring")
	src, dst := c.ArrowheadAdjustmentsForWidths(shapeByID(t, d, "app").StrokeWidth, o.StrokeWidth)
	cmds := slices.Collect(c.PathCommands(src, dst))
	tip := cmds[len(cmds)-1].End.Y + 1.5*c.StrokeWidth
	if gap := float64(o.Pos.Y-d2target.THREE_DEE_OFFSET) - o.StrokeWidth/2 - tip; gap <= 0 || gap > 1 {
		t.Errorf("expected the arrow just outside the raised face, got %.3fpx of clearance", gap)
	}
}

func TestCycleSharedDestinations(t *testing.T) {
	for _, tc := range []struct {
		name, src, dst string
		want           int
	}{
		{"pinned ring", `direction: right
ring: {layout: cycle {start: top}; A -> B -> C -> D -> A}
Orders -> ring.A
Reports -> ring.A`, "ring.A", 3},
		{"shared entry", `direction: right
ring: {layout: cycle; A -> B -> C -> D -> A}
Orders -> ring.A
Reports -> ring.A
Worker -> ring.A`, "ring.A", 4},
		{"crowded diamond", `ring: {layout: cycle {start: right}; A -> B -> C -> D -> A; A.shape: diamond}
Client0 -> ring.A
Client1 -> ring.A
Client2 -> ring.A
Client3 -> ring.A
Client4 -> ring.A
Client5 -> ring.A
Client6 -> ring.A
Client7 -> ring.A`, "ring.A", 9},
		{"tapered face", `direction: down
ring: {layout: cycle {start: right}; A -> B -> C -> D -> A; A.shape: diamond}
Client0 -> ring.A
Client1 -> ring.A
Client2 -> ring.A
Client3 -> ring.A
Client4 -> ring.A`, "ring.A", 6},
		{"thick callers", `ring: {layout: cycle; A -> B -> C -> D -> A}
Orders -> ring.A: {style.stroke-width: 5}
Reports -> ring.A: {style.stroke-width: 5}
Worker -> ring.A: {style.stroke-width: 5}`, "ring.A", 4},
		{"nested callers", `ring: {layout: cycle {center: H}; A; B; C; D; H -> *; A -> B -> C -> D -> A}
ring -> store
ring.H -> store
ring.H -> store: again`, "store", 3},
		{"parallel loops", `layout: cycle
A -> B -> C -> D -> A
A -> A: retry
A -> A`, "A", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.src, nil)
			var points []*geo.Point
			for _, c := range d.Connections {
				if c.Dst != tc.dst {
					continue
				}
				tip := c.Route[len(c.Route)-1]
				_, width := c.DstArrow.Dimensions(c.StrokeWidth)
				for _, other := range points {
					if math.Hypot(tip.X-other.X, tip.Y-other.Y) < width {
						t.Errorf("%s: overlapping arrowheads at %v and %v", c.ID, tip, other)
					}
				}
				points = append(points, tip)
			}
			if len(points) != tc.want {
				t.Fatalf("expected %d destinations, got %d", tc.want, len(points))
			}
		})
	}
}

func TestCycleFixedHubDensity(t *testing.T) {
	src := "layout: cycle {center: hub}\n"
	for i := 0; i < 16; i++ {
		src += fmt.Sprintf("n%d\n", i)
	}
	src += `hub: {width: 58; height: 61}
* -> hub: {style.stroke-width: 8; target-arrowhead: {shape: triangle; style.filled: false}}`
	d, _ := compileContinuity(t, src, nil)
	h := shapeByID(t, d, "hub")
	if h.Width != 58 || h.Height != 61 || len(d.Connections) != 16 {
		t.Fatal("changed explicit size or dropped spokes")
	}
	var shoulders []geo.Point
	for _, c := range d.Connections {
		adj1, adj2 := c.ArrowheadAdjustmentsForWidths(shapeByID(t, d, c.Src).StrokeWidth, h.StrokeWidth)
		cmds := slices.Collect(c.PathCommands(adj1, adj2))
		first, last := cmds[0].End, cmds[len(cmds)-1].End
		dx, dy := first.X-last.X, first.Y-last.Y
		n := math.Hypot(dx, dy)
		w, height := c.DstArrow.Dimensions(c.StrokeWidth)
		pt := geo.Point{X: last.X + (w-2*c.StrokeWidth)*dx/n, Y: last.Y + (w-2*c.StrokeWidth)*dy/n}
		for _, other := range shoulders {
			if math.Hypot(pt.X-other.X, pt.Y-other.Y) < height {
				t.Fatal("crowded arrowheads share a shoulder")
			}
		}
		shoulders = append(shoulders, pt)
	}
}

func TestCycleEntryAvoidsPort(t *testing.T) {
	d, _ := compileContinuity(t, `ring: {layout: cycle; A -> B -> C -> D -> A}
ring.A.rx: "" {shape: port {side: top; icon: square}}
Client -> ring.A`, nil)
	pin := portOnSide(t, d, "ring.A", "rx", "top")
	c := continuityWire(t, d, "Client", "ring.A")
	end := c.Route[len(c.Route)-1]
	_, width := c.DstArrow.Dimensions(c.StrokeWidth)
	if math.Abs(end.X-cycleCenter(pin).X) < (float64(pin.Width)+width)/2 {
		t.Fatalf("ordinary caller lands on top of rx at %v", end)
	}
}

func TestCycleBoundaryPorts(t *testing.T) {
	d, _ := compileContinuity(t, `ring: {
  layout: cycle
  A -> B -> C -> D -> A
  in.shape: port {side: left}
  out.shape: port {side: right}
  in -> A
  C -> out
}
Producer -> ring.in
ring.out -> Consumer`, nil)
	checkCycle(t, d, math.Pi, "", "ring.A", "ring.B", "ring.C", "ring.D")
	portOnSide(t, d, "ring", "in", "left")
	portOnSide(t, d, "ring", "out", "right")
}

func TestCycleRaisedFaces(t *testing.T) {
	for _, tc := range []struct {
		style  string
		offset int
	}{
		{"3d", d2target.THREE_DEE_OFFSET},
		{"multiple", d2target.MULTIPLE_OFFSET},
	} {
		d, _ := compileContinuity(t, "layout: cycle {center: H}\nA; B; C; D\nH <-> *\n*.style."+tc.style+": true", nil)
		h := shapeByID(t, d, "H")
		up := continuityWire(t, d, "H", "A")
		right := continuityWire(t, d, "H", "B")
		if up.Route[0].Y > float64(h.Pos.Y-tc.offset) || right.Route[0].X < float64(h.Pos.X+h.Width+tc.offset) {
			t.Errorf("%s: arrow points into the raised face", tc.style)
		}
	}
}

func TestCycleEntryGap(t *testing.T) {
	for _, closed := range []bool{false, true} {
		src := `edge: {layout: cycle {center: H}; A; B; C; D; E; F; H -> *; A -> B -> C -> D -> E -> F}
Deploy -> edge.H`
		if closed {
			src += "\nedge.F -> edge.A"
		}
		d, _ := compileContinuity(t, src, nil)
		shapes := make(map[string]d2target.Shape)
		for _, s := range d.Shapes {
			shapes[s.ID] = s
		}
		count := 0
		for _, gaps := range d2target.ConnectionCrossings(d.Connections, shapes, false, nil) {
			count += len(gaps)
		}
		if !closed && count != 0 || closed && count != 1 {
			t.Fatalf("closed=%t: got %d crossings", closed, count)
		}
	}
}

func TestCycleImageCaller(t *testing.T) {
	// A caller is positioned by the surrounding layout, and each peer by
	// the cycle. Neither image uses a separate icon position.
	const source = `classes.client: {shape: image; icon: https://example.org/node.svg; width: 90; height: 90}
Users.class: client
cluster: {
  layout: cycle
  A.class: client
  B.class: client
  C.class: client
  A <-> B <-> C <-> A: replicate
}
Users -> cluster.A: writes`
	d, _ := compileContinuity(t, source, nil)
	if len(d.Connections) != 4 {
		t.Fatal("lost a query or peer connection")
	}
	for _, id := range strings.Fields("Users cluster.A cluster.B cluster.C") {
		if s := shapeByID(t, d, id); s.Type != d2target.ShapeImage || s.Icon == nil {
			t.Fatalf("lost image %s", id)
		}
	}
}

func TestCycleExamples(t *testing.T) {
	for _, name := range []string{"token-ring", "ensemble", "fanout", "distribution"} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("../docs/examples/cycle", name+".d2"))
			if err != nil {
				t.Fatal(err)
			}
			d, _, err := Compile(t.Context(), string(src), &CompileOptions{
				Ruler: layoutReuseTestRuler,
				LayoutResolver: func(engine string) (d2graph.LayoutGraph, error) {
					if engine != "tala" {
						t.Fatalf("example selected %q", engine)
					}
					return d2talalayout.DefaultLayout, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := d2target.ValidateRenderTarget(d); err != nil {
				t.Fatal(err)
			}
			if name == "ensemble" {
				checkCycle(t, d, math.Pi, "", "ensemble.A", "ensemble.B", "ensemble.C", "ensemble.D", "ensemble.E")
				if len(d.Connections) != 11 {
					t.Fatal("five voting peers need ten links and a client connection")
				}
				if wire := continuityWire(t, d, "Client", "ensemble.A"); len(wire.Route) != 2 || wire.Route[0].Y != wire.Route[1].Y {
					t.Fatal("unexpected dogleg at the client entry point")
				}
			}
			junctions := 0
			if name == "distribution" {
				junctions = 1
				host := continuityWire(t, d, "edge.IAD", "edge.FRA")
				tap := continuityWire(t, d, host.ID, "Audit")
				audit := shapeByID(t, d, tap.Dst)
				from, to := tap.ArrowheadAdjustmentsForWidths(0, audit.StrokeWidth)
				cmds := slices.Collect(tap.PathCommands(from, to))
				if len(cmds) != 2 || cmds[1].Kind != 'L' || cmds[0].End.Y != cmds[1].End.Y {
					t.Fatalf("expected one horizontal segment to Audit, got %s", geo.Points(tap.Route).ToString())
				}
				verifyBranchContact(t, d, host.ID, &cmds[0].End, 0, .1)
				checkTriangle(t, audit, cmds[1].End, cmds[0].End, tap.StrokeWidth)
			}
			checkBranchSVG(t, d, junctions)
		})
	}
}

func TestCycleOtherEngines(t *testing.T) {
	for engine, want := range map[string]string{
		"DaGrE": "dagre is deprecated, use tala instead",
		"elk":   "elk is deprecated, use tala instead",
	} {
		_, _, err := Compile(t.Context(), "layout: cycle\nA -> B", &CompileOptions{
			Ruler: layoutReuseTestRuler, Layout: &engine,
			LayoutFunc: func(context.Context, *d2graph.Graph) error { t.Fatal("unsupported layout invoked"); return nil },
		})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("layout %q got %v", engine, err)
		}
	}
}

// Check both ends of every link. A mesh can give a vertex a rim arc,
// several chords and a spoke, all with independent marker directions.
func TestCycleCrowdedContacts(t *testing.T) {
	for _, tc := range []struct {
		n      int
		style  string
		spokes bool
	}{
		{6, "", false},
		{7, "*.shape: circle\n*.width: 70", true},
		{8, "", true},
		{12, "", true},
	} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			src := "layout: cycle {center: Bus}\nBus: PubSub\n"
			for i := 0; i < tc.n; i++ {
				src += fmt.Sprintf("%c\n", 'A'+i)
			}
			want := tc.n * (tc.n - 1) / 2
			if tc.spokes {
				src += "Bus <-> *\n"
				want += tc.n
			}
			for i := 0; i < tc.n; i++ {
				for j := i + 1; j < tc.n; j++ {
					src += fmt.Sprintf("%c <-> %c\n", 'A'+i, 'A'+j)
				}
			}
			d, _ := compileContinuity(t, src+tc.style, nil)
			if len(d.Connections) != want {
				t.Fatal("missing link in complete mesh")
			}
			shapes := map[string]d2target.Shape{}
			for _, s := range d.Shapes {
				shapes[s.ID] = s
			}
			markers := make(map[string][]geo.Segment)
			for _, c := range d.Connections {
				from, to := c.ArrowheadAdjustments(shapes)
				cmds := slices.Collect(c.PathCommands(from, to))
				for i, id := range [2]string{c.Src, c.Dst} {
					tip, control := cmds[0].End, *c.Route[1]
					if i == 1 {
						tip, control = cmds[len(cmds)-1].End, *c.Route[len(c.Route)-2]
					}
					checkTriangle(t, shapes[id], tip, control, c.StrokeWidth)
					w, h := d2target.TriangleArrowhead.Dimensions(c.StrokeWidth)
					dx, dy := control.X-tip.X, control.Y-tip.Y
					length := math.Hypot(dx, dy)
					dx, dy = dx/length, dy/length
					tip.X -= 1.5 * c.StrokeWidth * dx
					tip.Y -= 1.5 * c.StrokeWidth * dy
					triangle := [3]geo.Point{tip,
						{X: tip.X + dx*w - dy*h/2, Y: tip.Y + dy*w + dx*h/2},
						{X: tip.X + dx*w + dy*h/2, Y: tip.Y + dy*w - dx*h/2}}
					var sides [3]geo.Segment
					for j := range triangle {
						sides[j] = geo.Segment{Start: &triangle[j], End: &triangle[(j+1)%3]}
						for _, other := range markers[id] {
							if sides[j].Intersects(other) {
								t.Fatalf("overlapping arrowheads at %s on %s", id, c.ID)
							}
						}
					}
					markers[id] = append(markers[id], sides[:]...)
				}
				// A diagonal that bends away from a crowded contact
				// must still clear every intermediate peer and the hub.
				line := c.EndpointMotionPath(shapes[c.Src].StrokeWidth, shapes[c.Dst].StrokeWidth).Points
				for id, s := range shapes {
					if id == c.Src || id == c.Dst {
						continue
					}
					box := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
					for k := 1; k < len(line); k++ {
						if box.Intersects(geo.Segment{Start: &line[k-1], End: &line[k]}, 0) {
							t.Fatalf("%s intersects %s", c.ID, id)
						}
					}
				}
			}
		})
	}
}

func TestCycleParallelCaller(t *testing.T) {
	d, _ := compileContinuity(t, `dc: {
  layout: cycle {center: bus}
  A -> B -> C -> D -> E -> F -> A
  bus -> *
}
Client -> dc.A: read
Client -> dc.A: write
dc.A -> Client: ack`, nil)
	a := shapeByID(t, d, "dc.A")
	wire := continuityWire(t, d, "dc.A", "Client")
	line := wire.EndpointMotionPath(a.StrokeWidth, shapeByID(t, d, "Client").StrokeWidth).Points
	for _, q := range line {
		if q.Y >= float64(a.Pos.Y) {
			t.Fatalf("the first rounded bend turns back into A at %v", q)
		}
	}
	for _, c := range d.Connections {
		if c.Src != "Client" {
			continue
		}
		q := c.GetLabelTopLeft()
		box := geo.NewBox(q, float64(c.LabelWidth), float64(c.LabelHeight))
		for i := 1; i < len(line); i++ {
			if box.Intersects(geo.Segment{Start: &line[i-1], End: &line[i]}, 0) {
				t.Fatalf("the return path runs through %q", c.Label)
			}
		}
	}
}

// Neither a label at an arc's midpoint nor the full width of its
// backdrop may cover a spoke that crosses there.
func TestCycleCrossingCaption(t *testing.T) {
	d, _ := compileContinuity(t, `layout: cycle {center: Hub}
a -> b -> c -> d -> a
Hub -> *
a -> c -> a
b -> d: peer`, nil)
	caption := continuityWire(t, d, "b", "d")
	tl := caption.GetLabelTopLeft()
	x, y, w, h := caption.LabelFillBounds(math.Round(tl.X), math.Round(tl.Y))
	box := geo.NewBox(geo.NewPoint(x, y), w, h)
	for _, c := range d.Connections {
		if c.ID == caption.ID {
			continue
		}
		line := c.EndpointMotionPath(shapeByID(t, d, c.Src).StrokeWidth, shapeByID(t, d, c.Dst).StrokeWidth).Points
		for i := 1; i < len(line); i++ {
			if box.Intersects(geo.Segment{Start: &line[i-1], End: &line[i]}, c.StrokeWidth/2) {
				t.Fatalf("peer caption intersects %s", c.ID)
			}
		}
	}
}

func TestCycleInboundFan(t *testing.T) {
	d, _ := compileContinuity(t, `dc: {
  layout: cycle {center: bus}
  A -> B -> C -> D -> E -> F -> A
  bus <-> *
}
gateway -> dc.bus: publish
dc.bus -> stats: metrics
store -> dc.bus: import
dc.bus -> agg: aggregate`, nil)
	var ends []geo.Point
	for _, c := range d.Connections {
		if c.Dst == "dc.bus" {
			ends = append(ends, *c.Route[len(c.Route)-1])
		} else if c.Src == "dc.bus" && c.SrcArrow != d2target.NoArrowhead {
			ends = append(ends, *c.Route[0])
		}
	}
	if len(ends) != 8 {
		t.Fatal("missing hub connections")
	}
	_, w := d2target.TriangleArrowhead.Dimensions(d.Connections[0].StrokeWidth)
	for i, a := range ends {
		for _, b := range ends[:i] {
			if math.Hypot(a.X-b.X, a.Y-b.Y) < w {
				t.Fatalf("callers and spokes collide at %v and %v", a, b)
			}
		}
	}
}

func TestCycleTextRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		tips         int
	}{
		{"ring", `layout: cycle
A -> B -> C -> D -> E -> F -> A
*.shape: circle`, 6},
		{"spokes", `layout: cycle {center: Bus}
Billing; Search; Warehouse; Shipping; Analytics; Backup
Bus -> *`, 6},
		{"opposite arcs", `layout: cycle {start: left}
Primary -> Standby: replicate
Standby -> Primary: confirm`, 2},
		{"parallel", `layout: cycle
West -> Central -> East -> West: copy
West <- Central <- East <- West: reply`, 6},
		{"mesh", `layout: cycle {center: Core}
SFO; ORD; IAD; FRA; SIN; SYD; GRU
Core <-> *
SFO <-> ORD <-> IAD <-> FRA <-> SIN <-> SYD <-> GRU <-> SFO
SFO <-> IAD <-> SIN <-> GRU <-> ORD <-> FRA <-> SYD <-> SFO
SFO <-> FRA <-> GRU <-> IAD <-> SYD <-> ORD <-> SIN <-> SFO
*.shape: circle
*.width: 78`, 56},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.source, nil)
			for _, charset := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
				output, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: charset})
				if err != nil {
					t.Fatal(err)
				}
				text := string(output)
				arrows := "▲▶▼◀"
				if charset == d2ascii.ASCII {
					arrows = "^>v<"
				}
				got := 0
				for _, r := range arrows {
					got += strings.Count(text, string(r))
				}
				if got != tc.tips {
					t.Errorf("got %d tips, want %d\n%s", got, tc.tips, text)
				}
				for _, s := range d.Shapes {
					if !strings.Contains(text, s.Label) {
						t.Errorf("lost node label %q\n%s", s.Label, text)
					}
				}
				if tc.name == "parallel" && (strings.Count(text, "reply") != 3 || strings.Count(text, "copy") != 3) {
					t.Errorf("overlapping captions\n%s", text)
				}
				if tc.name == "opposite arcs" {
					for _, label := range []string{"replicate", "confirm"} {
						if !strings.Contains(text, label) {
							t.Errorf("lost %q on semicircle\n%s", label, text)
						}
					}
				}
			}
		})
	}
}

// A text cell on the fitted wire can be several rows away from its
// position on the original Bézier. Test the connection, not just the dot.
func TestCycleTextBranches(t *testing.T) {
	for _, start := range []string{"left", "right", "top", "bottom"} {
		for _, tc := range []struct {
			branch string
			tips   int
			dot    bool
		}{
			{"(mesh.A -> mesh.B)[0] -> Audit", 9, true},
			{"Audit -- (mesh.A -> mesh.B)[0]", 8, true},
			{"Audit -> (mesh.A -> mesh.B)[0]", 9, false},
		} {
			t.Run(start+"/"+tc.branch, func(t *testing.T) {
				src := fmt.Sprintf("mesh: {shape: package; layout: cycle {center: H; start: %s}; A -> B -> C -> D -> A; H -> *}\n%s", start, tc.branch)
				d, _ := compileContinuity(t, src, nil)
				output, err := d2ascii.Render(t.Context(), d, nil)
				if err != nil {
					t.Fatal(err)
				}
				text := string(output)
				got := 0
				var grid [][]rune
				for _, row := range strings.Split(text, "\n") {
					grid = append(grid, []rune(row))
					for _, r := range row {
						if strings.ContainsRune("▲▶▼◀", r) {
							got++
						}
					}
				}
				if got != tc.tips {
					t.Errorf("got %d tips, want %d\n%s", got, tc.tips, text)
				}
				if !tc.dot {
					return
				}
				if strings.Count(text, "●") != 1 {
					t.Fatalf("want a single junction\n%s", text)
				}
				for y, row := range grid {
					x := slices.Index(row, '●')
					if x < 0 {
						continue
					}
					joined := 0
					for _, step := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
						u, v := x+step[0], y+step[1]
						if v >= 0 && v < len(grid) && u >= 0 && u < len(grid[v]) && grid[v][u] != ' ' {
							joined++
						}
					}
					if joined < 3 {
						t.Errorf("only %d segments reach the junction\n%s", joined, text)
					}
				}
			})
		}
	}
}

func TestCycleInkBounds(t *testing.T) {
	// Without any diagram padding, neither the SVG viewport nor the
	// mask cutting holes under labels may crop a wide terminal.
	d, _ := compileContinuity(t, `layout: cycle {start: right}
v0 <-> v1 <-> v2 <-> v3 <-> v4 <-> v5 <-> v6 <-> v7 <-> v8 <-> v9 <-> v0
(* <-> *)[*]: {
  style.stroke-width: 15
  target-arrowhead: {shape: triangle; style.filled: false}
  source-arrowhead: {shape: triangle; style.filled: false}
}`, nil)
	tl, br := d.InkBoundingBox()
	inside := func(name string, x, y float64) {
		t.Helper()
		if x < float64(tl.X) || x > float64(br.X) || y < float64(tl.Y) || y > float64(br.Y) {
			t.Fatalf("%s at (%.3f, %.3f) outside %v to %v", name, x, y, tl, br)
		}
	}
	shapes := make(map[string]d2target.Shape)
	for _, s := range d.Shapes {
		shapes[s.ID] = s
	}
	for _, c := range d.Connections {
		from, to := c.ArrowheadAdjustments(shapes)
		cmds := slices.Collect(c.PathCommands(from, to))
		last := cmds[len(cmds)-1]
		w, h := d2target.UnfilledTriangleArrowhead.Dimensions(c.StrokeWidth)
		// Measure the two far corners from the painted terminal and
		// its tangent, independently of the raw route endpoints.
		check := func(p, q geo.Point) {
			u, v := q.X-p.X, q.Y-p.Y
			scale := math.Hypot(u, v)
			u, v = u/scale, v/scale
			for _, side := range []float64{-h / 2, h / 2} {
				inside(c.ID, p.X+u*(w-1.5*c.StrokeWidth)-v*side, p.Y+v*(w-1.5*c.StrokeWidth)+u*side)
			}
		}
		check(cmds[0].End, cmds[1].Control1)
		check(last.End, last.Control2)
	}

	d, _ = compileContinuity(t, `layout: cycle {start: left}
primary -> standby: replicate
standby -> primary: confirm`, nil)
	tl, br = d.InkBoundingBox()
	for _, c := range d.Connections {
		p := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		inside(c.Label, x, y)
		inside(c.Label, x+w, y+h)
	}

	d, _ = compileContinuity(t, `layout: cycle
actor: "" {shape: c4-person; width: 183; height: 49; style.stroke-width: 3}`, nil)
	tl, br = d.InkBoundingBox()
	person := d.Shapes[0]
	// A C4 head scales with width even on an explicitly short body.
	inside("C4 head", cycleCenter(person).X, float64(person.Pos.Y)+math.Round(.44*float64(person.Width))+person.StrokeWidth/2)
}
