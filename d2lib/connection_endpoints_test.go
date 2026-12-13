package d2lib

import (
	"bytes"
	"encoding/xml"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"io"
	"math"
	"strings"
	"testing"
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
				requireHost(t, e.SrcEdge, d, e.Route[0])
				requireHost(t, e.DstEdge, d, e.Route[len(e.Route)-1])
				calls++
			}
		}
	}
	if calls != 2 {
		t.Fatal("missing branch")
	}
}

func requireHost(t *testing.T, e *d2graph.Edge, d *d2target.Diagram, pt *geo.Point) {
	t.Helper()
	verifyBranchContact(t, d, e.AbsID(), pt, 0, .6)
}
