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
		name, src     string
		straightHosts bool
	}{
		{"balanced", junctionLedger, true},
		{"reversed_host", strings.ReplaceAll(junctionLedger, "packed -> transit", "transit <- packed"), true},
		{"reversed_branches", reversed, true},
		{"check_before_capture", checked, true},
		{"clear_before_release", junctionClearance, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileContinuity(t, tc.src, nil)
			branches := 0
			for _, c := range d.Connections {
				if c.SrcIsConnection && c.DstIsConnection {
					branches++
					checkJunctionAxis(t, c, false)
				} else if tc.straightHosts {
					checkJunctionAxis(t, c, true)
				}
			}
			if branches != 3 {
				t.Fatalf("got %d junction-to-junction connections, want 3", branches)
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
