package d2lib

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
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
			src := fmt.Sprintf("shape: cycle {start: %s}\nA; B.shape: circle; C.width: 260; D.shape: cylinder; E.shape: diamond", tc.side)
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
db: {shape: cycle %s; A -> B -> C -> D -> E -> F -> A}`, tc.left, tc.right, tc.opt)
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
	const src = `shape: cycle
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

func TestCycleHubAndBranch(t *testing.T) {
	const src = `edge: {
  shape: cycle {center: Origin}
  SFO; ORD; IAD; FRA; SIN; SYD
  Origin.release: "" {shape: port {side: left; marker: square}}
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

func TestCycleReuse(t *testing.T) {
	const src = `shape: cycle {center: H}
A; B; C; D; H.style.fill: blue
A -> B -> C -> D -> A
H -> *
scenarios: {
  restyle: {H.style.fill: green}
  rotate: {shape.start: right}
  promote: {shape.center: A}
  clear: {shape.center: null}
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
}
