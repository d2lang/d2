package d2lib

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestConnectionEndpoints(t *testing.T) {
	testPortLayouts(t, `direction: right
Packed -> Shipped: dispatch
Authorized -> Paid: capture
Hold -> (Packed -> Shipped)[0]: blocks
(Packed -> Shipped)[0] -> Tracking
(Packed -> Shipped)[0] -> (Authorized -> Paid)[0]: triggers
`, func(t *testing.T, d *d2target.Diagram) {
		if len(d.Shapes) != 6 || len(d.Connections) != 5 {
			t.Fatal("a wire or its tap materialized a shape or split a connection")
		}
		dispatch := continuityWire(t, d, "Packed", "Shipped")
		capture := continuityWire(t, d, "Authorized", "Paid")
		if dispatch.Label != "dispatch" || capture.Label != "capture" {
			t.Fatal("lost host labels")
		}
		trigger := continuityWire(t, d, dispatch.ID, capture.ID)
		if !trigger.SrcIsConnection || !trigger.DstIsConnection || trigger.Label != "triggers" {
			t.Fatal("lost connection references")
		}
		verifyBranchContact(t, d, dispatch.ID, trigger.Route[0], 0, .6)
		verifyBranchContact(t, d, capture.ID, trigger.Route[len(trigger.Route)-1], 1, 10)
		hold := continuityWire(t, d, "Hold", dispatch.ID)
		trace := continuityWire(t, d, dispatch.ID, "Tracking")
		verifyBranchContact(t, d, dispatch.ID, hold.Route[len(hold.Route)-1], 1, 10)
		verifyBranchContact(t, d, dispatch.ID, trace.Route[0], 0, .6)
		if math.Hypot(trace.Route[0].X-trigger.Route[0].X, trace.Route[0].Y-trigger.Route[0].Y) < 8 {
			t.Fatal("two uses of dispatch overlap")
		}
		checkBranchSVG(t, d, 2)
	})
}

func verifyBranchContact(t *testing.T, d *d2target.Diagram, host string, pt *geo.Point, lo, hi float64) {
	t.Helper()
	for _, c := range d.Connections {
		if c.ID != host {
			continue
		}
		path := c.EndpointMotionPath(shapeByID(t, d, c.Src).StrokeWidth, shapeByID(t, d, c.Dst).StrokeWidth)
		dist := math.Inf(1)
		for i := 1; i < len(path.Points); i++ {
			a, b := path.Points[i-1], path.Points[i]
			dx, dy := b.X-a.X, b.Y-a.Y
			u := max(0, min(1, ((pt.X-a.X)*dx+(pt.Y-a.Y)*dy)/(dx*dx+dy*dy)))
			dist = min(dist, math.Hypot(pt.X-a.X-u*dx, pt.Y-a.Y-u*dy))
		}
		if !(dist >= lo && dist <= hi) {
			t.Errorf("branch at %v is %.2f from painted %s, want %.1f to %.1f", pt, dist, host, lo, hi)
		}
		return
	}
	t.Fatalf("no host %q", host)
}

func checkBranchSVG(t *testing.T, d *d2target.Diagram, want int) {
	t.Helper()
	for _, sketch := range []bool{false, true} {
		svg, err := d2svg.Render(d, &d2svg.RenderOpts{Sketch: &sketch})
		if err != nil {
			t.Fatal(err)
		}
		dec := xml.NewDecoder(bytes.NewReader(svg))
		count := 0
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if start, ok := tok.(xml.StartElement); ok && start.Name.Local == "circle" {
				for _, attr := range start.Attr {
					if attr.Name.Local == "class" && strings.Contains(attr.Value, "connection-junction") {
						count++
					}
				}
			}
		}
		if count != want {
			t.Fatalf("sketch %t drew %d junctions, want %d", sketch, count, want)
		}
	}
}

func TestConnectionPortEndpoints(t *testing.T) {
	testPortLayouts(t, `direction: right
Encoder.out.shape: port
Origin.in.shape: port
Backup.in.shape: port
Encoder.out -> Origin.in
Encoder.out -> Backup.in
(Encoder.out -> Origin.in)[0] -> Monitor
Probe -> (Encoder.out -> Backup.in)[0]: {target-arrowhead.shape: circle}
`, func(t *testing.T, d *d2target.Diagram) {
		main := continuityWire(t, d, "Encoder.out", "Origin.in")
		backup := continuityWire(t, d, "Encoder.out", "Backup.in")
		m := continuityWire(t, d, main.ID, "Monitor")
		p := continuityWire(t, d, "Probe", backup.ID)
		verifyBranchContact(t, d, main.ID, m.Route[0], 0, .6)
		verifyBranchContact(t, d, backup.ID, p.Route[len(p.Route)-1], 0, .6)
		checkBranchSVG(t, d, 2)
	})
}

// TALA can draw connected steps as one row, without connections in between.
// All others have to keep their own ends, and one with a branch stays visible.
func TestTALABranchesBesideSteps(t *testing.T) {
	for name, tc := range map[string]struct {
		src   string
		wires [][2]string
	}{
		"beside a row":     {"Plan -> Build\nClient -> Server\nAudit -> (Client -> Server)[0]\nServer -> Database", [][2]string{{"Client", "Server"}, {"Audit", "(Client -> Server)[0]"}, {"Server", "Database"}}},
		"to a transition":  {"Plan -> Build\nNotes\nAudit -> (Plan -> Build)[0]", [][2]string{{"Plan", "Build"}, {"Audit", "(Plan -> Build)[0]"}}},
		"off a transition": {"Ship.shape: step\nPlan -> Build -> Ship\n(Build -> Ship)[0] -> Review\nOps -> Alerts", [][2]string{{"Build", "Ship"}, {"(Build -> Ship)[0]", "Review"}, {"Ops", "Alerts"}}},
		"no transition":    {"Client -> Build\nPlan -> (Client -> Build)[0]\nPlan -> (Client -> Build)[0]", [][2]string{{"Client", "Build"}, {"Plan", "(Client -> Build)[0]"}}},
	} {
		t.Run(name, func(t *testing.T) {
			d := compileTALAPorts(t, "Plan.shape: step\nBuild.shape: step\n"+tc.src)
			for _, ends := range tc.wires {
				c := continuityWire(t, d, ends[0], ends[1])
				if c.SrcIsConnection {
					verifyBranchContact(t, d, c.Src, c.Route[0], 0, .6)
				} else if c.DstIsConnection {
					verifyBranchContact(t, d, c.Dst, c.Route[len(c.Route)-1], 1, 10)
				}
			}
			if name == "no transition" && continuityRect(t, d, "Plan").Overlaps(continuityRect(t, d, "Build")) {
				t.Error("steps without a connection are drawn as one row")
			}
		})
	}
}

func TestConnectionEndpointLayoutCache(t *testing.T) {
	const src = `a -> b
a -> b
(a -> b)[1] -- (a -> b)[0]`
	var calls int
	opts := &CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout, LayoutReuse: true, LayoutCache: &LayoutCache{}}
	for range 2 {
		d, g, err := Compile(t.Context(), src, opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range g.Edges {
			if e.IsBranch() {
				if e.SrcEdge != g.Edges[1] || e.DstEdge != g.Edges[0] || e.SrcEdgePosition <= 0 || e.DstEdgePosition <= 0 {
					t.Fatal("lost attachment metadata")
				}
				if e.Src.Graph != g || e.Dst.Graph != g {
					t.Fatal("reused endpoints from another compilation")
				}
				verifyBranchContact(t, d, e.SrcEdge.AbsID(), e.Route[0], 0, .6)
				verifyBranchContact(t, d, e.DstEdge.AbsID(), e.Route[len(e.Route)-1], 0, .6)
				calls++
			}
		}
	}
	if calls != 2 {
		t.Fatal("missing branch")
	}
}

func TestBranchExamples(t *testing.T) {
	for file, want := range map[string]int{"audio": 8, "escrow": 10, "localization": 6, "migration": 8, "downlink": 9, "shadow": 5} {
		t.Run(file, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("..", "docs", "examples", "connection-endpoints", file+".d2"))
			if err != nil {
				t.Fatal(err)
			}
			d, _ := compileContinuity(t, string(src), nil)
			hosts := make(map[string]*d2target.Connection)
			for i := range d.Connections {
				hosts[d.Connections[i].ID] = &d.Connections[i]
			}
			n, marks := 0, 0
			for _, c := range d.Connections {
				if !c.SrcIsConnection && !c.DstIsConnection {
					continue
				}
				n++
				if file == "shadow" && len(c.Route) != 2 {
					t.Errorf("expected a straight branch on %s, got %d points", c.ID, len(c.Route))
				}
				if len(c.Route) < 2 {
					t.Fatal("missing branch route", c.ID)
				}
				for end, id := range []string{c.Src, c.Dst} {
					if end == 0 && !c.SrcIsConnection || end == 1 && !c.DstIsConnection {
						continue
					}
					if hosts[id] == nil || hosts[id].ZIndex >= c.ZIndex {
						t.Fatalf("branch must be painted above %q", id)
					}
					pt := c.Route[end*(len(c.Route)-1)]
					if c.CenteredJunction(end == 1) {
						verifyBranchContact(t, d, id, pt, 0, .6)
						marks++
					} else {
						verifyBranchContact(t, d, id, pt, 1, 11)
					}
				}
			}
			if n != want {
				t.Fatalf("got %d branches, want %d", n, want)
			}
			svg, err := d2svg.Render(d, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := bytes.Count(svg, []byte("connection-junction")); got != marks {
				t.Fatalf("got %d junctions, want %d", got, marks)
			}
		})
	}
}

func TestConnectionEndpointText(t *testing.T) {
	d, _ := compileContinuity(t, "direction: right\na -> b\n(a -> b)[0] -> c", nil)
	for _, tc := range []struct {
		charset d2ascii.Charset
		glyph   string
	}{{d2ascii.ASCII, "o"}, {d2ascii.Unicode, "●"}} {
		txt, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{Charset: tc.charset})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(txt), tc.glyph) {
			t.Errorf("missing %q junction in %s", tc.glyph, txt)
		}
	}
}

func TestMovingBranch(t *testing.T) {
	const src = `vars: {x: 600; d2-config: {animate-interval: 200ms; animate-duration: 64ms}}
direction: right
a: {left: 0; top: 0}
b: {left: ${x}; top: 0}
probe: {left: 330; top: 260}
a -> b
(a -> b)[0] -> probe
steps.move.vars.x: 831
`
	board, _ := compileContinuityTween(t, src, d2talalayout.ContinueBoard, d2talalayout.TweenResize)
	step := board.Steps[0]
	if len(step.TweenFrames) == 0 {
		t.Fatal("missing tween frames")
	}
	for _, d := range append([]*d2target.Diagram{board, step}, step.TweenFrames...) {
		host := continuityWire(t, d, "a", "b")
		branch := continuityWire(t, d, host.ID, "probe")
		verifyBranchContact(t, d, host.ID, branch.Route[0], 0, .6)
	}
}

// The route smoother must not move a wire away from the wires that join it.
func TestResizedBranch(t *testing.T) {
	for _, link := range []string{"b -> (a -> c)[0]", "(a -> c)[0] -> b; direction: left"} {
		t.Run(link, func(t *testing.T) {
			src := "vars.d2-config: {animate-interval: 1s; animate-duration: 600ms}\na.height: 60\na -> b\na -> c\n" + link + "\nsteps.shrink.a.height: 40"
			board, _ := compileContinuityTween(t, src, d2talalayout.ContinueBoard, d2talalayout.TweenResize)
			if len(board.Steps[0].TweenFrames) == 0 {
				t.Fatal("missing tween frames")
			}
			for _, d := range board.Steps[0].TweenFrames {
				branch := &d.Connections[2]
				if branch.DstIsConnection {
					verifyBranchContact(t, d, branch.Dst, branch.Route[len(branch.Route)-1], 1, 10)
				} else {
					verifyBranchContact(t, d, branch.Src, branch.Route[0], 0, .6)
				}
			}
		})
	}
}

func BenchmarkConnectionEndpoints(b *testing.B) {
	for _, n := range []int{8, 32, 128} {
		b.Run(fmt.Sprintf("%d", n), func(b *testing.B) {
			var s strings.Builder
			s.WriteString("direction: right\npublisher -> archive\n")
			for i := range n {
				fmt.Fprintf(&s, "(publisher -> archive)[0] -> consumer%d\n", i)
			}
			input := s.String()
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := Compile(b.Context(), input, &CompileOptions{Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
