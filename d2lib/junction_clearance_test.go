package d2lib

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// The "Inside a container" example has an internal and an external
// reader of the same payment. Neither should sit on the arrow to Bank.
const junctionCheckout = `checkout: {
  Shop -> Bank: Pay
  (Shop -> Bank)[0] -> here
}
checkout.(Shop -> Bank)[0] -> Audit: Record payment
`

func TestTALAJunctionContainer(t *testing.T) {
	for _, tc := range []struct {
		name, src  string
		horizontal bool
	}{
		{"guide", junctionCheckout, false},
		{"local_direction", strings.Replace(junctionCheckout, "checkout: {", "checkout: {direction: left", 1), true},
		{"reversed", "direction: right\n" + strings.ReplaceAll(junctionCheckout, "Shop -> Bank", "Bank <- Shop"), true},
		{"thick", strings.Replace(junctionCheckout, ": Pay", ": Pay {style.stroke-width: 8}", 1), false},
		{"two_walls", "outer: {\n" + junctionCheckout + "}\nouter.checkout.(Shop -> Bank)[0] -> Log: Watch", false},
		{"different_widths", `direction: up
system: Checkout {
  A.shape: cylinder
  B.shape: oval
  A -> B: Billing {style.stroke-width: 8}
}
system.(A -> B)[0] -- Audit: Observe`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.src, nil)
			var host d2target.Connection
			for _, c := range d.Connections {
				if !c.SrcIsConnection && !c.DstIsConnection {
					host = c
				}
			}
			checkJunctionAxis(t, host, tc.horizontal)
			n := 0
			for _, c := range d.Connections {
				if c.ID == host.ID {
					continue
				}
				n++
				if !c.SrcIsConnection || c.Src != host.ID {
					t.Fatalf("lost reference from %s to %s", c.ID, host.ID)
				}
				checkJunctionAxis(t, c, !tc.horizontal)
				verifyBranchContact(t, d, host.ID, c.Route[0], 0, .01)
			}
			checkJunctionInk(t, d)
			if tc.name == "guide" {
				if n != 2 || len(d.Shapes) != 5 {
					t.Fatalf("got %d branches and %d shapes", n, len(d.Shapes))
				}
				checkBranchSVG(t, d, 2)
				frame := shapeByID(t, d, "checkout")
				inside := shapeByID(t, d, "checkout.here")
				outside := shapeByID(t, d, "Audit")
				if inside.Pos.X <= frame.Pos.X || inside.Pos.X+inside.Width >= frame.Pos.X+frame.Width ||
					outside.Pos.X < frame.Pos.X+frame.Width {
					t.Fatal("observers on the wrong side of checkout")
				}
				branch := continuityWire(t, d, host.ID, "Audit")
				p := branch.GetLabelTopLeft()
				x, _, width, _ := branch.LabelFillBounds(p.X, p.Y)
				if x <= float64(frame.Pos.X+frame.Width) || x+width >= float64(outside.Pos.X) {
					t.Fatal("Record payment must clear the wall and Audit")
				}
			}
		})
	}
}

func TestTALAJunctionExposedLanes(t *testing.T) {
	const src = `checkout: {
  A -> B: Pay
  A -> B: cancel
  (A -> B)[1] -> Internal
}
checkout.(A -> B)[0] -> Audit: Record payment`
	for _, dir := range []string{"down", "left", "right", "up"} {
		t.Run(dir, func(t *testing.T) {
			d, _ := compileContinuity(t, "direction: "+dir+"\n"+src, nil)
			horizontal := dir == "left" || dir == "right"
			if len(d.Connections) != 4 {
				t.Fatal("expected two hosts and two branches")
			}
			a, b := d.Connections[0], d.Connections[1]
			if a.Label != "Pay" || b.Label != "cancel" {
				t.Fatal("connection order changed")
			}
			checkJunctionAxis(t, a, horizontal)
			checkJunctionAxis(t, b, horizontal)
			outer := continuityWire(t, d, a.ID, "Audit")
			inner := continuityWire(t, d, b.ID, "checkout.Internal")
			if checkJunctionAxis(t, outer, !horizontal)*checkJunctionAxis(t, inner, !horizontal) >= 0 {
				t.Fatal("branches must leave on opposite sides")
			}
			verifyBranchContact(t, d, a.ID, outer.Route[0], 0, .01)
			verifyBranchContact(t, d, b.ID, inner.Route[0], 0, .01)
			checkJunctionInk(t, d)
		})
	}
}

func TestTALAJunctionObserverPath(t *testing.T) {
	const path = junctionCheckout + "Audit -> Cache: store\nCache -> Archive: retain"
	for _, dir := range []string{"down", "right", "up", "left"} {
		t.Run(dir, func(t *testing.T) {
			src := "direction: " + dir + "\n" + path
			d, _ := compileContinuity(t, src, nil)
			horizontal := dir == "right" || dir == "left"
			h := continuityWire(t, d, "checkout.Shop", "checkout.Bank")
			checkJunctionAxis(t, h, horizontal)
			for _, to := range []string{"checkout.here", "Audit"} {
				c := continuityWire(t, d, h.ID, to)
				checkJunctionAxis(t, c, !horizontal)
				verifyBranchContact(t, d, h.ID, c.Route[0], 0, .01)
			}
			for _, ends := range [][2]string{{"Audit", "Cache"}, {"Cache", "Archive"}} {
				c := continuityWire(t, d, ends[0], ends[1])
				if (checkJunctionAxis(t, c, horizontal) < 0) != (dir == "left" || dir == "up") {
					t.Fatal("observer path lost its flow direction")
				}
			}
			checkJunctionInk(t, d)
			repeated, _ := compileContinuity(t, src, nil)
			if !reflect.DeepEqual(d.Shapes, repeated.Shapes) || !reflect.DeepEqual(d.Connections, repeated.Connections) {
				t.Fatal("repeated compilation changed the drawing")
			}
		})
	}
}

func TestTALAJunctionEnclosedBridge(t *testing.T) {
	const src = `outer: {
  checkout: {
    A -> B: Pay
    Start -> Finish: Hold
    (A -> B)[0] -> (Start -> Finish)[0]: release
  }
}`
	for _, dir := range []string{"down", "right", "left", "up"} {
		t.Run(dir, func(t *testing.T) {
			d, _ := compileContinuity(t, "direction: "+dir+"\n"+src, nil)
			horizontal := dir == "right" || dir == "left"
			a := continuityWire(t, d, "outer.checkout.A", "outer.checkout.B")
			b := continuityWire(t, d, "outer.checkout.Start", "outer.checkout.Finish")
			c := continuityWire(t, d, a.ID, b.ID)
			checkJunctionAxis(t, a, horizontal)
			checkJunctionAxis(t, b, horizontal)
			checkJunctionAxis(t, c, !horizontal)
			verifyBranchContact(t, d, a.ID, c.Route[0], 0, .01)
			gap := 5 + b.StrokeWidth/2
			verifyBranchContact(t, d, b.ID, c.Route[len(c.Route)-1], gap-.01, gap+.01)
			checkJunctionInk(t, d)
		})
	}
}

func TestTALAJunctionThroughTitleWall(t *testing.T) {
	const src = `direction: right
checkout: Payment processing and cancellation {
  A -> B: Pay
  A -> B: Void
}
checkout.(A -> B)[0] -> Audit
checkout.(A -> B)[1] -> Log`
	d, _ := compileContinuity(t, src, nil)
	frame := shapeByID(t, d, "checkout")
	position := label.FromString(frame.LabelPosition)
	title := frame.LabelTopLeft(position, frame.LabelBox(position, frame.Geometry()))
	var sides [2]float64
	for i, observer := range []string{"Audit", "Log"} {
		h := d.Connections[i]
		checkJunctionAxis(t, h, true)
		c := continuityWire(t, d, h.ID, observer)
		sides[i] = checkJunctionAxis(t, c, false)
		verifyBranchContact(t, d, h.ID, c.Route[0], 0, .01)
		if sides[i] < 0 && c.Route[0].X <= title.X+float64(frame.LabelWidth)+c.StrokeWidth/2 {
			t.Fatal("top branch crosses the frame title")
		}
	}
	if sides[0]*sides[1] >= 0 {
		t.Fatal("both branches left by the same wall")
	}
	checkJunctionInk(t, d)
}

func TestTALAJunctionReturnLane(t *testing.T) {
	const src = `system: {
  A -> B: Charge {style.stroke-width: 8}
  B -> A: Restart
  (A -> B)[0] <-> Copy: Record payment
}`
	for _, dir := range []string{"down", "right", "up", "left"} {
		t.Run(dir, func(t *testing.T) {
			d, _ := compileContinuity(t, "direction: "+dir+"\n"+src, nil)
			horizontal := dir == "right" || dir == "left"
			request := continuityWire(t, d, "system.A", "system.B")
			reply := continuityWire(t, d, "system.B", "system.A")
			if checkJunctionAxis(t, request, horizontal)*checkJunctionAxis(t, reply, horizontal) >= 0 {
				t.Fatal("request and reply lost their original directions")
			}
			branch := continuityWire(t, d, request.ID, "system.Copy")
			checkJunctionAxis(t, branch, !horizontal)
			if (geo.Segment{Start: branch.Route[0], End: branch.Route[1]}).Intersects(geo.Segment{Start: reply.Route[0], End: reply.Route[1]}) {
				t.Fatal("observer crosses the reply")
			}
			checkJunctionInk(t, d)
		})
	}
}

func TestTALAJunctionReturnAcrossRanks(t *testing.T) {
	const src = `direction: right
system: {
  checkout: {
    A <-> B: Billing {style.stroke-width: 8}
    B -> C: Next
    C -> A: Retry
    (A <-> B)[0] <-> Analytics {style.stroke-width: 5}
  }
  checkout.(A <-> B)[0] -- Audit: Record payment
  checkout.(A <-> B)[0] <-> Metrics: Store
}`
	d, _ := compileContinuity(t, src, nil)
	h := continuityWire(t, d, "system.checkout.A", "system.checkout.B")
	checkJunctionAxis(t, h, true)
	for _, id := range []string{"system.checkout.Analytics", "system.Audit", "system.Metrics"} {
		c := continuityWire(t, d, h.ID, id)
		checkJunctionAxis(t, c, false)
	}
	checkJunctionInk(t, d)
}

func TestTALAJunctionMarkerClearance(t *testing.T) {
	// Check both ends of a branch, its host, an adjacent link on the
	// same path and an outward branch crossing an ordinary container.
	for _, head := range []string{"circle", "diamond", "cf-many", "arrow", "triangle"} {
		t.Run(head, func(t *testing.T) {
			tips := " {style.stroke-width: 15; source-arrowhead.shape: " + head + "; target-arrowhead.shape: " + head + "}"
			for _, dir := range []string{"down", "right", "up", "left"} {
				const pair = "A <-> B"
				const branch = "(A <-> B)[0] <-> Sink"
				for _, src := range []string{
					pair + "\n" + branch + tips,
					pair + ": Ship" + tips + "\n" + branch,
					"Start <-> A: Receive" + tips + "\n" + pair + "\n" + branch,
					"checkout: {" + pair + "}\ncheckout." + branch + ": Observe" + tips,
				} {
					d, _ := compileContinuity(t, "direction: "+dir+"\n"+src, nil)
					for _, c := range d.Connections {
						if len(c.Route) != 2 {
							t.Fatalf("detour in %s %s: %s", dir, src, geo.Points(c.Route).ToString())
						}
					}
					checkJunctionInk(t, d)
				}
			}
		})
	}
}

func TestTALAJunctionShortTurns(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"incoming", `direction: down
A.shape: oval
B.shape: diamond
A -> B: Charge {style.stroke-width: 3}
X -> B: Write
(A -> B)[0] -- Audit: Observe`},
		{"bidirectional", `direction: down
A.shape: hexagon
B.shape: cloud
A -- B {style.stroke-width: 5}
B -> C: Next
C -> A: Retry
(A -- B)[0] <-> Analytics {style.stroke-width: 10}
(A -- B)[0] -- Copy {style.stroke-width: 10}
(A -- B)[0] <-> Trace: Observe {source-arrowhead.shape: circle}`},
		{"folded", `direction: left
A -- B {style.stroke-width: 8}
(A -- B)[0] <-> Metrics: Store {target-arrowhead.shape: circle}
Store -> (A -- B)[0]: Observe {style.stroke-width: 5}
Copy -> (A -- B)[0]
(A -- B)[0] -> Analytics
(A -- B)[0] <-> Report: Observe {target-arrowhead.shape: diamond}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.src, nil)
			checkJunctionInk(t, d)
		})
	}
}

func TestTALAJunctionFixedEndpoints(t *testing.T) {
	const start = `A: {left: 0; top: 0; width: 100; height: 60}
B: {left: 260; top: 0; width: 100; height: 60}
A -> B: Pay
C0: {left: 0; top: 200; width: 80; height: 60}
(A -> B)[0] -> C0: copy
C1: {left: 90; top: 200; width: 80; height: 60}
(A -> B)[0] -> C1: copy
`
	for _, tc := range []struct{ name, src string }{
		{"adjacent", start + `C2: {left: 180; top: 200; width: 80; height: 60}
(A -> B)[0] -> C2: copy`},
		{"tight", strings.NewReplacer("260", "160", "Pay", "Pay {style.stroke-width: 6}").Replace(start)},
		{"diamonds", strings.NewReplacer("260", "180", "Pay", "Pay {target-arrowhead.shape: diamond}").Replace(start)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.src, nil)
			a, b := shapeByID(t, d, "C0"), shapeByID(t, d, "C1")
			if b.Pos.X-a.Pos.X != 90 || b.Pos.Y != a.Pos.Y {
				t.Fatal("fixed nodes moved")
			}
			checkJunctionInk(t, d)
		})
	}
}

// The two ends of a branch are often almost level. It should not bend for a
// pixel or two, or fold back on itself so that its arrow points nowhere. It
// should also leave its host on the side that needs no hook.
func TestTALABranchWithoutKinks(t *testing.T) {
	for name, src := range map[string]string{
		"bridge": `direction: right
Packed -> In transit: Carrier pickup
Authorized -> Funds held: Capture
(Packed -> In transit)[0] -> (Authorized -> Funds held)[0]: Charge buyer
Hold -> (Packed -> In transit)[0]
`,
		"detour": `direction: left
layout: hierarchical
Admin -> Bank: HTTPS
Bank -> Admin
(Bank -> Admin)[0] -> Web
`,
		"other side of the line": `Web -> Auth
Worker -> Auth
(Worker -> Auth)[0] -> Admin
Admin -> Web
Admin -> Auth
Web -> Worker
`,
		"to own container": `Shop: {
  Web; Mail
  Team: {Queue; Logs}
  Team.Queue -> Mail
}
Shop.(Team.Queue -> Mail)[0] -> Shop
`,
	} {
		t.Run(name, func(t *testing.T) {
			d := compileTALAPorts(t, src)
			for _, c := range d.Connections {
				for i := 2; i < len(c.Route)-1; i++ {
					a, b, before, after := c.Route[i-1], c.Route[i], c.Route[i-2], c.Route[i+1]
					run := math.Hypot(b.X-a.X, b.Y-a.Y)
					if run < 4 {
						t.Errorf("%s has a kink: %s", c.ID, geo.Points(c.Route).ToString())
					}
					if run < 40 && (a.X-before.X)*(after.X-b.X)+(a.Y-before.Y)*(after.Y-b.Y) < 0 {
						t.Errorf("%s turns back in a hook: %s", c.ID, geo.Points(c.Route).ToString())
					}
				}
			}
		})
	}
}

// Without a clear place, a label should rather touch a line than hide text.
func TestTALABranchLabelsApart(t *testing.T) {
	for name, src := range map[string]string{
		"onto a line": `layout: hierarchical
Search -> Queue
DB -> Search: every night
Bank -> Queue
Admin -> Search
DB -> Admin: writes
Queue -> (DB -> Admin)[0]: HTTPS
`,
		"off a line": `Team.Bank -> Team.Logs: HTTPS
Web -> Team.Logs
(Web -> Team.Logs)[0] -> Team.Bank: retries
Team.Logs -> Web
`,
	} {
		t.Run(name, func(t *testing.T) {
			d := compileTALAPorts(t, src)
			var labels []geo.Box
			for _, c := range d.Connections {
				if c.Label == "" {
					continue
				}
				box := geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))
				for _, other := range labels {
					if box.Overlaps(other) {
						t.Errorf("the label of %s at %s covers one at %s", c.ID, box.ToString(), other.ToString())
					}
				}
				labels = append(labels, *box)
			}
		})
	}
}

// Check the exported marker and label geometry, including the fill behind
// the text. Centerline intersection checks alone miss these collisions.
func checkJunctionInk(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	var ink []geo.Box
	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			t.Fatalf("missing route for %s", c.ID)
		}
		if c.HasLabel() {
			pt := c.GetLabelTopLeft()
			x, y, w, h := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
			ink = append(ink, geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h})
		}
		for i, head := range [2]d2target.Arrowhead{c.SrcArrow, c.DstArrow} {
			k := i * (len(c.Route) - 1)
			tip, prev := c.Route[k], c.Route[k+1-2*i]
			if c.CenteredJunction(i == 1) {
				r := head.JunctionRadius(c.StrokeWidth)
				ink = append(ink, geo.Box{TopLeft: geo.NewPoint(tip.X-r, tip.Y-r), Width: 2 * r, Height: 2 * r})
				continue
			}
			if head == d2target.NoArrowhead {
				continue
			}
			border := 0.
			if i == 0 && !c.SrcIsConnection || i == 1 && !c.DstIsConnection {
				border = shapeByID(t, d, [2]string{c.Src, c.Dst}[i]).StrokeWidth
			}
			lo, hi, ok := head.MarkerBounds(prev, tip, c.StrokeWidth, border)
			width, _ := head.InkDimensions(c.StrokeWidth)
			if !ok || math.Hypot(prev.X-tip.X, prev.Y-tip.Y) < width+border/2 {
				t.Fatalf("short arrow run on %s: %s", c.ID, geo.Points(c.Route).ToString())
			}
			ink = append(ink, geo.Box{TopLeft: &lo, Width: hi.X - lo.X, Height: hi.Y - lo.Y})
		}
	}
	for i, b := range ink {
		for _, frame := range d.Shapes {
			if frame.ID != "checkout" {
				continue
			}
			box := geo.Box{TopLeft: geo.NewPoint(float64(frame.Pos.X), float64(frame.Pos.Y)), Width: float64(frame.Width), Height: float64(frame.Height)}
			if box.Overlaps(b) && (!box.Contains(b.TopLeft) || !box.Contains(geo.NewPoint(b.TopLeft.X+b.Width, b.TopLeft.Y+b.Height))) {
				t.Errorf("caption or marker at %v straddles checkout", b.TopLeft)
			}
		}
		for _, other := range ink[:i] {
			if b.Overlaps(other) {
				t.Errorf("overlapping caption or marker at %v and %v", b.TopLeft, other.TopLeft)
			}
		}
	}
}

func BenchmarkTALAJunctionContainer(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := Compile(b.Context(), junctionCheckout, &CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout}); err != nil {
			b.Fatal(err)
		}
	}
}
