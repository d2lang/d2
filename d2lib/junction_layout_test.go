package d2lib

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// These two flows have no fixed positions. The three junctions are the only
// indication that the corresponding shipment and payment steps belong together.
const junctionShipment = `direction: right
*.width: 168
*.height: 68
classes.trigger.style: {stroke-width: 3; font-size: 17}
order -> packed
packed -> transit
transit -> delivered
`

const junctionLedger = junctionShipment + `pending -> auth -> held -> paid
(order -> packed)[0] -> (pending -> auth)[0]: reserve {class: trigger}
(packed -> transit)[0] -> (auth -> held)[0]: capture {class: trigger}
(transit -> delivered)[0] -> (held -> paid)[0]: release {class: trigger}
`

const junctionClearance = junctionShipment + `pending -> auth -> held -> cleared -> paid
(order -> packed)[0] -> (pending -> auth)[0]: reserve {class: trigger}
(packed -> transit)[0] -> (auth -> held)[0]: capture {class: trigger}
(transit -> delivered)[0] -> (cleared -> paid)[0]: release {class: trigger}
`

func TestTALAParallelJunctions(t *testing.T) {
	const checked = junctionShipment + `pending -> auth -> checked -> held -> paid
(order -> packed)[0] -> (pending -> auth)[0]: reserve {class: trigger}
(packed -> transit)[0] -> (checked -> held)[0]: capture {class: trigger}
(transit -> delivered)[0] -> (held -> paid)[0]: release {class: trigger}
`
	const reversed = junctionShipment + `pending -> auth -> held -> paid
(pending -> auth)[0] <- (order -> packed)[0]: reserve {class: trigger}
(auth -> held)[0] <- (packed -> transit)[0]: capture {class: trigger}
(held -> paid)[0] <- (transit -> delivered)[0]: release {class: trigger}
`
	for _, tc := range []struct {
		name, src string
	}{
		{"balanced", junctionLedger},
		{"reversed_host", strings.ReplaceAll(junctionLedger, "packed -> transit", "transit <- packed")},
		{"reversed_branches", reversed},
		{"check_before_capture", checked},
		{"clear_before_release", junctionClearance},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.src, nil)
			branches := 0
			for _, c := range d.Connections {
				if c.SrcIsConnection && c.DstIsConnection {
					branches++
					checkJunctionAxis(t, c, false)
				} else {
					checkJunctionAxis(t, c, true)
				}
			}
			if branches != 3 {
				t.Fatalf("got %d junction-to-junction connections, want 3", branches)
			}
		})
	}
}

// The Frame counter in the connections guide should reach the indexed stream
// without crossing another stream. Swapping routes must preserve identities.
func TestTALAJunctionParallelHosts(t *testing.T) {
	const streams = `
Satellite -> Station: Telemetry
Satellite -> Station: Images
`
	const images = "(Satellite -> Station)[1]"
	const telemetry = "(Satellite -> Station)[0]"
	const styled = images + ".style.stroke: purple\n"
	const third = "Satellite -> Station: Control\n"
	for _, tc := range []struct {
		name, direction, host, extra string
		incoming                     bool
	}{
		{"docs", "right", images, "", false},
		{"incoming", "left", images, styled, true},
		{"down", "down", images, "", false},
		{"up", "up", images, "", false},
		{"already_clear", "right", telemetry, "", false},
		{"three", "right", telemetry, third, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, dst := tc.host, "Frame counter"
			if tc.incoming {
				src, dst = dst, src
			}
			d, _ := compileContinuity(t, "direction: "+tc.direction+streams+tc.extra+src+" -> "+dst, nil)
			branch := continuityWire(t, d, src, dst)
			if branch.SrcIsConnection == tc.incoming || branch.DstIsConnection != tc.incoming || len(branch.Route) < 2 {
				t.Fatalf("missing branch or junction on %s", branch.ID)
			}
			if tc.incoming {
				verifyBranchContact(t, d, tc.host, branch.Route[len(branch.Route)-1], 1, 10)
			} else {
				verifyBranchContact(t, d, tc.host, branch.Route[0], 0, .6)
			}
			labels := map[string]string{telemetry: "Telemetry", images: "Images"}
			if tc.extra == third {
				labels["(Satellite -> Station)[2]"] = "Control"
			}
			if len(d.Connections) != len(labels)+1 {
				t.Fatalf("got %d connections, want %d", len(d.Connections), len(labels)+1)
			}
			for _, c := range d.Connections {
				if c.ID == branch.ID {
					continue
				}
				if c.Label != labels[c.ID] || len(c.Route) < 2 {
					t.Fatalf("missing route or wrong label %q on %s", c.Label, c.ID)
				}
				if c.ID == tc.host {
					if tc.extra == styled && c.Stroke != "purple" {
						t.Errorf("%s lost its stroke", c.ID)
					}
					continue
				}
				for i, p := range branch.Route[1:] {
					segment := geo.Segment{Start: branch.Route[i], End: p}
					for j, q := range c.Route[1:] {
						if segment.Intersects(geo.Segment{Start: c.Route[j], End: q}) {
							t.Errorf("%s crosses %s", branch.ID, c.ID)
						}
					}
				}
			}
		})
	}
}

// Measure the full detour, allowing subpixel rounding at the taps.
func checkJunctionAxis(t *testing.T, c d2target.Connection, horizontal bool) float64 {
	t.Helper()
	if len(c.Route) < 2 {
		t.Fatalf("missing route for %s", c.ID)
	}
	start, end := c.Route[0], c.Route[len(c.Route)-1]
	span := end.Y - start.Y
	if horizontal {
		span = end.X - start.X
	}
	if extra := geo.Route(c.Route).Length() - math.Abs(span); span == 0 || extra > 1 {
		t.Errorf("%s travels %.1f beyond its direct span: %s", c.ID, extra, geo.Points(c.Route).ToString())
	}
	return span
}

func TestTALAJunctionTools(t *testing.T) {
	const tools = `
*.width: 168
*.height: 84
ide.width: 224
preview.height: 110
main -> release: Translation catalog
cli -> (main -> release)[0]: add keys {target-arrowhead.shape: circle}
ide -> (main -> release)[0]: refactor {target-arrowhead.shape: circle}
web -> (main -> release)[0]: localize {target-arrowhead.shape: circle}
(main -> release)[0] -> checks: lint
(main -> release)[0] -> preview: render
(main -> release)[0] -> cdn: package
`
	for _, direction := range []string{"right", "left", "down", "up"} {
		for _, tc := range []struct {
			name, extra string
			chain       []string
		}{
			{"standalone", "", []string{"main", "release"}},
			{"through", "source -> main\nrelease -> deploy\n", []string{"source", "main", "release", "deploy"}},
		} {
			t.Run(direction+"/"+tc.name, func(t *testing.T) {
				d, _ := compileContinuity(t, "direction: "+direction+tools+tc.extra, nil)
				horizontal := direction == "right" || direction == "left"
				for i := 1; i < len(tc.chain); i++ {
					wire := continuityWire(t, d, tc.chain[i-1], tc.chain[i])
					span := checkJunctionAxis(t, wire, horizontal)
					if (span < 0) != (direction == "left" || direction == "up") {
						t.Errorf("%s goes against direction %s", wire.ID, direction)
					}
				}
				checkJunctionTools(t, d, tc.chain, horizontal)
			})
		}
	}
}

func checkJunctionTools(t *testing.T, d *d2target.Diagram, chain []string, horizontal bool) {
	t.Helper()
	host := continuityWire(t, d, "main", "release")
	label := host.GetLabelTopLeft()
	if host.Label != "Translation catalog" || label == nil {
		t.Fatal("lost the host caption")
	}
	x, y, w, h := host.LabelFillBounds(label.X, label.Y)
	caption := geo.NewBox(geo.NewPoint(x, y), w, h)
	names := []string{"cli", "ide", "web", "checks", "preview", "cdn"}
	var taps []*geo.Point
	for i, id := range names {
		src, dst := host.ID, id
		if i < 3 {
			src, dst = id, host.ID
		}
		c := continuityWire(t, d, src, dst)
		checkJunctionAxis(t, c, !horizontal)
		if c.SrcIsConnection != (src == host.ID) || c.DstIsConnection != (dst == host.ID) {
			t.Fatalf("lost the host reference on %s", c.ID)
		}
		tap := c.Route[0]
		if c.DstIsConnection {
			tap = c.Route[len(c.Route)-1]
		}
		verifyBranchContact(t, d, host.ID, tap, 0, .6)
		for j, end := range c.Route[1:] {
			if caption.Intersects(geo.Segment{Start: c.Route[j], End: end}, 0) {
				t.Errorf("%s crosses the host caption", c.ID)
			}
		}
		for _, other := range taps {
			if math.Hypot(tap.X-other.X, tap.Y-other.Y) < 12 {
				t.Errorf("%s shares a tap with another tool", c.ID)
			}
		}
		taps = append(taps, tap)
	}
	ids := append(names, chain...)
	if len(d.Shapes) != len(ids) || len(d.Connections) != len(ids)-1 {
		t.Fatalf("got %d shapes and %d connections, want %d and %d", len(d.Shapes), len(d.Connections), len(ids), len(ids)-1)
	}
	for i, id := range ids {
		box := continuityRect(t, d, id)
		for _, other := range ids[:i] {
			if box.Inset(-4).Overlaps(continuityRect(t, d, other)) {
				t.Errorf("%s crowds %s", id, other)
			}
		}
	}
}

// Every path has a different number of states. Two bridges share the
// middle transition. The reverse spelling of a host must not reverse
// the path or move its label onto either junction.
func TestTALAJunctionTransitionRanks(t *testing.T) {
	const src = `
ingest -> indexed -> served
hold -> auth
captured <- auth: committed release
captured -> clear -> paid
ready -> sent -> acknowledged
(ingest -> indexed)[0] -> (captured <- auth)[0]: capture
(captured <- auth)[0] -> (ready -> sent)[0]: dispatch
(indexed -> served)[0] -> (clear -> paid)[0]: release
(sent -> acknowledged)[0] <- (clear -> paid)[0]: confirm
`
	for _, direction := range []string{"", "right", "left", "up", "down"} {
		t.Run("direction_"+direction, func(t *testing.T) {
			code := src
			if direction != "" {
				code = "direction: " + direction + src
			}
			d, _ := compileContinuity(t, code, nil)
			horizontal := direction == "left" || direction == "right"
			var labels []*geo.Box
			var taps []*geo.Point
			for _, c := range d.Connections {
				bridge := c.SrcIsConnection && c.DstIsConnection
				span := checkJunctionAxis(t, c, horizontal != bridge)
				if !bridge {
					reverse := direction == "left" || direction == "up"
					if (span < 0) != (reverse != (c.Src == "captured" && c.Dst == "auth")) {
						t.Errorf("wrong direction for %s", c.ID)
					}
				} else {
					from, to := c.Route[0], c.Route[len(c.Route)-1]
					// Each junction marker is centered on one host or
					// set back from it by the arrow's normal clearance.
					for i, p := range []*geo.Point{from, to} {
						host, arrow := c.Src, c.SrcArrow
						if i == 1 {
							host, arrow = c.Dst, c.DstArrow
						}
						if arrow == d2target.NoArrowhead {
							verifyBranchContact(t, d, host, p, 0, .001)
						} else {
							verifyBranchContact(t, d, host, p, 5, 7)
						}
						for _, q := range taps {
							if math.Hypot(q.X-p.X, q.Y-p.Y) < 24 {
								t.Errorf("crowded junctions %v, %v", q, p)
							}
						}
						taps = append(taps, p)
					}
				}
				if c.HasLabel() {
					p := c.GetLabelTopLeft()
					x, y, w, h := c.LabelFillBounds(p.X, p.Y)
					box := geo.NewBox(geo.NewPoint(x, y), w, h)
					for _, prev := range labels {
						if box.Overlaps(*prev) {
							t.Errorf("overlapping label on %s", c.ID)
						}
					}
					labels = append(labels, box)
				}
			}
			if len(taps) != 8 || len(labels) != 5 {
				t.Fatalf("got %d taps and %d labels", len(taps), len(labels))
			}
		})
	}
}

func TestTALAJunctionLateStart(t *testing.T) {
	// A late release is the first event of interest to the notifier.
	// It should wait near delivery instead of crossing the entire pipeline.
	const code = `direction: right
*.width: 150
*.height: 72
draft -> paid -> packed -> shipped -> delivered
idle -> ready -> sent
(shipped -> delivered)[0] -> (ready -> sent)[0]: notify
`
	d, _ := compileContinuity(t, code, nil)
	for _, pair := range [][2]string{{"idle", "packed"}, {"ready", "shipped"}, {"sent", "delivered"}} {
		a, b := continuityRect(t, d, pair[0]), continuityRect(t, d, pair[1])
		if a.Min.X != b.Min.X {
			t.Errorf("expected %s and %s to align at the late handoff, got %d and %d", pair[0], pair[1], a.Min.X, b.Min.X)
		}
	}
}

func TestTALAJunctionThickWires(t *testing.T) {
	const code = `
*.width: 210
*.height: 78
picture -> locked: "sync takes\nby slate" {style.stroke-width: 5}
audio -> mixed: "clean up\nrecordings" {style.stroke-width: 5}
script -> timed: "align to\nspeech" {style.stroke-width: 4}
(picture -> locked)[0] -> (audio -> mixed)[0]: "sync\npoints"
(audio -> mixed)[0] -> (script -> timed)[0]: "word\ntimes"
`
	for _, dir := range []string{"down", "up", "left", "right"} {
		t.Run(dir, func(t *testing.T) {
			d, g := compileContinuity(t, "direction: "+dir+code, nil)
			for _, c := range d.Connections {
				checkJunctionAxis(t, c, (dir == "right" || dir == "left") != c.SrcIsConnection)
			}
			for _, e := range g.Edges {
				if !e.IsBranch() {
					continue
				}
				for _, src := range []bool{true, false} {
					h, f := e.DstEdge, e.DstEdgePosition
					if src {
						h, f = e.SrcEdge, e.SrcEdgePosition
					}
					c := continuityWire(t, d, h.Src.AbsID(), h.Dst.AbsID())
					path := c.EndpointMotionPath(h.EndpointStrokeWidths())
					arrow, _ := c.DstArrow.Dimensions(c.StrokeWidth)
					if left := (1-f)*path.Length() - arrow; left < 10 {
						t.Errorf("%s leaves only %.1f px before the arrow", c.ID, left)
					}
					tap := path.PointAt(f * path.Length())
					pt := c.GetLabelTopLeft()
					x, y, w, hgt := c.LabelFillBounds(pt.X, pt.Y)
					if x-8 < tap.X && tap.X < x+w+8 && y-8 < tap.Y && tap.Y < y+hgt+8 {
						t.Errorf("tap on %s crowds its caption", c.ID)
					}
				}
			}
		})
	}
}

func TestTALAJunctionOpenInterval(t *testing.T) {
	// The preferred tap is obstructed. Moving both ends together
	// keeps the bridge straight without moving the fixed boxes.
	const src = `direction: right
a: {left: 0; top: 0; width: 120; height: 72}
b: {left: 800; top: 0; width: 120; height: 72}
c: {left: 12; top: 360; width: 120; height: 72}
d: {left: 760; top: 360; width: 120; height: 72}
control: {left: 350; top: 156; width: 220; height: 100}
a -> b
d <- c
(a -> b)[0] -> (d <- c)[0]: mirror
`
	d, _ := compileContinuity(t, src, nil)
	obstacle := continuityRect(t, d, "control")
	if obstacle.Min.X != 350 || obstacle.Min.Y != 156 {
		t.Fatalf("moved pinned control %v", obstacle)
	}
	a, b := continuityWire(t, d, "a", "b"), continuityWire(t, d, "d", "c")
	c := continuityWire(t, d, a.ID, b.ID)
	checkJunctionAxis(t, c, false)
	tap := c.Route[0]
	verifyBranchContact(t, d, a.ID, tap, 0, .001)
	verifyBranchContact(t, d, b.ID, c.Route[len(c.Route)-1], 5, 7)
	if tap.X > float64(obstacle.Min.X-12) && tap.X < float64(obstacle.Max.X+12) {
		t.Fatalf("bridge too close to control %v at %v", obstacle, tap)
	}
	p := c.GetLabelTopLeft()
	x, y, w, h := c.LabelFillBounds(p.X, p.Y)
	if x+w > float64(obstacle.Min.X) && x < float64(obstacle.Max.X) && y+h > float64(obstacle.Min.Y) && y < float64(obstacle.Max.Y) {
		t.Fatal("caption covers control")
	}
}

func TestTALAJunctionTurnedPorts(t *testing.T) {
	const code = `direction: right
classes.socket: {shape: port {icon: square}; style.font-size: 15}
mix: {left: 20; top: 0; width: 192; height: 120}
tx: {left: 1170; top: 0; width: 192; height: 120}
aux: {left: 20; top: 556; width: 192; height: 120}
alt: {left: 1170; top: 556; width: 192; height: 120}
mix.out: PGM {class: socket; shape.side: right}
tx.video: IN {class: socket; shape.side: top}
aux.out: AUX {class: socket; shape.side: bottom}
alt.video: IN {class: socket; shape.side: bottom}
tx.video <- mix.out: {style.stroke-width: 3}
aux.out -> alt.video: {style.stroke-width: 3}
probe: {width: 168; height: 78; left: 380; top: 156}
alarm: {width: 168; height: 78; left: 686; top: 276}
desk: {width: 168; height: 78; left: 554; top: 406}
probe -> alarm -> desk
(tx.video <- mix.out)[0] -> probe: sample
(tx.video <- mix.out)[0] -> (aux.out -> alt.video)[0]: on loss
(aux.out -> alt.video)[0] -> (tx.video <- mix.out)[0]: on recovery
`
	d, _ := compileContinuity(t, code, nil)
	portOnSide(t, d, "mix", "out", "right")
	portOnSide(t, d, "tx", "video", "top")
	portOnSide(t, d, "aux", "out", "bottom")
	portOnSide(t, d, "alt", "video", "bottom")
	for _, pair := range [][2]string{{"tx.video", "mix.out"}, {"aux.out", "alt.video"}} {
		if len(portWire(t, d, pair[0], pair[1])) <= 2 {
			t.Fatal("expected the host to turn out of a port")
		}
	}
	var taps []float64
	for _, e := range d.Connections {
		if !e.SrcIsConnection {
			continue
		}
		checkJunctionAxis(t, e, false)
		verifyBranchContact(t, d, e.Src, e.Route[0], 0, .001)
		if e.DstIsConnection {
			verifyBranchContact(t, d, e.Dst, e.Route[len(e.Route)-1], 5, 7)
		}
		for _, x := range taps {
			if math.Abs(e.Route[0].X-x) < 24 {
				t.Errorf("crowded taps near %g", x)
			}
		}
		taps = append(taps, e.Route[0].X)
	}
	if len(taps) != 3 {
		t.Fatalf("got %d branches, want 3", len(taps))
	}
}

func TestTALAJunctionFoldedFan(t *testing.T) {
	const code = `
*.width: 200
*.height: 84
src -> dst: events
a -> (src -> dst)[0]: add
(src -> dst)[0] <- b: edit
c -> (src -> dst)[0]: sync
(src -> dst)[0] -> d: lint
e <- (src -> dst)[0]: test
`
	for _, src := range []string{code, code + "(src -> dst)[0] -> f: bundle\n"} {
		d, _ := compileContinuity(t, "direction: right"+src, nil)
		host := continuityWire(t, d, "src", "dst")
		if span := checkJunctionAxis(t, host, true); span > float64(len(d.Connections)-1)*180 {
			t.Fatalf("did not shorten the host: %g", span)
		}
		y := host.Route[0].Y
		for _, s := range d.Shapes {
			switch s.ID {
			case "a", "b", "c":
				if float64(s.Pos.Y+s.Height) >= y {
					t.Errorf("writer %s should be above the wire", s.ID)
				}
			case "d", "e", "f":
				if float64(s.Pos.Y) <= y {
					t.Errorf("reader %s should be below the wire", s.ID)
				}
			}
		}
		checkHorizontalJunctionCaption(t, d, host)
	}
}

func TestTALAJunctionSingleRowCaption(t *testing.T) {
	// The middle tap in an odd row would sit right under the label.
	// Reversing the host changes the sign of the percentage adjustment.
	const src = `*.width: 176
*.height: 70
feed -> archive: carrier feed
(feed -> archive)[0] -> audit
(feed -> archive)[0] -> sample
(feed -> archive)[0] -> alerts
`
	for _, dir := range []string{"left", "right"} {
		for _, reversed := range []bool{false, true} {
			code := "direction: " + dir + "\n" + src
			a, b := "feed", "archive"
			if reversed {
				code = strings.ReplaceAll(code, "feed -> archive", "archive <- feed")
				a, b = b, a
			}
			d, _ := compileContinuity(t, code, nil)
			host := continuityWire(t, d, a, b)
			checkJunctionAxis(t, host, true)
			checkHorizontalJunctionCaption(t, d, host)
		}
	}
}

// The inner gaps fit the bare text but leave the painted label on
// top of both adjacent taps. A wider gap exists toward either end.
func TestTALAJunctionCaptionPadding(t *testing.T) {
	const src = `direction: right
*.width: 124
*.height: 70
capture.width: 210
notify.width: 210
feed -> archive: correlation IDs {style.font-size: 21}
(feed -> archive)[0] -> capture
(feed -> archive)[0] -> audit
(feed -> archive)[0] -> sample
(feed -> archive)[0] -> alerts
(feed -> archive)[0] -> notify
`
	d, _ := compileContinuity(t, src, nil)
	checkHorizontalJunctionCaption(t, d, continuityWire(t, d, "feed", "archive"))
}

func checkHorizontalJunctionCaption(t *testing.T, d *d2target.Diagram, host d2target.Connection) {
	t.Helper()
	p := host.GetLabelTopLeft()
	if p == nil {
		t.Fatal("missing host caption")
	}
	left, _, width, _ := host.LabelFillBounds(p.X, p.Y)
	for _, e := range d.Connections {
		if e.ID == host.ID {
			continue
		}
		checkJunctionAxis(t, e, false)
		if x := e.Route[0].X; x > left-8 && x < left+width+8 {
			t.Errorf("%s crowds host label", e.ID)
		}
	}
}

func TestTALAJunctionWithIndependentPorts(t *testing.T) {
	// The two idle interfaces are unrelated to the feed. Project them
	// onto their owners without disabling spacing for the three tools.
	const src = `direction: up
console.events.shape: port
server.health.shape: port
publisher -> archive: feed
(publisher -> archive)[0] -> audit
monitor -> (publisher -> archive)[0]: poll
(publisher -> archive)[0] -> sample: 10%
`
	d, _ := compileContinuity(t, src, nil)
	host := continuityWire(t, d, "publisher", "archive")
	checkJunctionAxis(t, host, false)
	for _, tc := range [][2]string{{host.ID, "audit"}, {"monitor", host.ID}, {host.ID, "sample"}} {
		wire := continuityWire(t, d, tc[0], tc[1])
		checkJunctionAxis(t, wire, true)
	}
}

func TestTALAConflictingJunctions(t *testing.T) {
	// Aligning both pairs would put z before b and c before y, creating a
	// cycle in the rank constraints. The actual diagram is still valid.
	const src = `direction: right
a -> b -> c -> d
x -> y -> z -> w
(a -> b)[0] -> (z -> w)[0]
(c -> d)[0] -> (x -> y)[0]
`
	d, _ := compileContinuity(t, src, nil)
	if len(d.Connections) != 8 {
		t.Fatalf("got %d connections, want six hosts and two branches", len(d.Connections))
	}
	again, _ := compileContinuity(t, src, nil)
	if !reflect.DeepEqual(d.Connections, again.Connections) {
		t.Fatal("conflicting junctions produced inconsistent connections")
	}
}

func BenchmarkTALAParallelJunctions(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := Compile(b.Context(), junctionClearance, &CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout}); err != nil {
			b.Fatal(err)
		}
	}
}

// ELK-only hints must not disqualify a TALA branch, host or track from
// its normal placement, even when the hint explicitly says "none".
func TestTALAJunctionIgnoresELKConstraints(t *testing.T) {
	for _, tc := range []struct{ source, node string }{
		{"a -> b\n(a -> b)[0] -> c", "c"},
		{"a -> b\n(a -> b)[0] -> c", "a"},
		{"a -> b\nx -> y\n(a -> b)[0] -> (x -> y)[0]", "a"},
		{"checkout: {A -> B: Pay}\ncheckout.(A -> B)[0] -> Audit", "Audit"},
	} {
		base, _, err := Compile(t.Context(), tc.source, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{"first", "last", "none"} {
			source := tc.source + "\n" + tc.node + ".elk-layer-constraint: " + value
			got, _, err := Compile(t.Context(), source, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Shapes, base.Shapes) || !reflect.DeepEqual(got.Connections, base.Connections) {
				t.Errorf("ELK hint changed TALA layout:\n%s", source)
			}
		}
	}
}
