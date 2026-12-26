package d2lib

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Compile the actual sources shown in the documentation. The four larger
// boards exercise a mix of ordinary, nested and port-to-port connections.
func TestPortExamples(t *testing.T) {
	files, err := filepath.Glob("../docs/examples/ports/*.d2")
	if err != nil || len(files) == 0 {
		t.Fatalf("missing port examples: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			d, _ := compileContinuity(t, string(source), nil)
			if err := d2target.ValidateRenderTarget(d); err != nil {
				t.Fatal(err)
			}
			for _, board := range append([]*d2target.Diagram{d}, d.Steps...) {
				checkExamplePorts(t, board)
			}
		})
	}
}

func checkExamplePorts(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	var ends int
	for _, c := range d.Connections {
		src, dst := shapeByID(t, d, c.Src), shapeByID(t, d, c.Dst)
		if src.PortMarker == "" && dst.PortMarker == "" {
			continue
		}
		if len(c.Route) < 2 || c.IsCurve {
			t.Fatalf("%s: missing or curved route for %q", d.Name, c.ID)
		}
		for i, b := range c.Route[1:] {
			a := c.Route[i]
			if a.X != b.X && a.Y != b.Y {
				t.Errorf("%s: diagonal segment on %q", d.Name, c.ID)
			}
		}
		for i, shape := range []d2target.Shape{src, dst} {
			if shape.PortMarker == "" {
				continue
			}
			pt := c.Route[i*(len(c.Route)-1)]
			if !onRectEdge(shape, pt.X, pt.Y) {
				t.Errorf("%s: %q detached from %q", d.Name, c.ID, shape.ID)
			}
			ends++
		}
	}
	if ends == 0 {
		t.Errorf("%s: no connections attached to ports", d.Name)
	}
}

func TestPortDiamondCaptions(t *testing.T) {
	testPortLayouts(t, `direction: right
gate: Check order {
  shape: diamond
  accept: sufficient {shape: port {side: right}}
  decline: insufficient {shape: port {side: right}}
  older: existing account {shape: port {side: left}}
  expired: expired account {shape: port {side: left}}
}
gate.accept -> create
gate.decline -> alert
user -> gate.older
admin -> gate.expired
`, func(t *testing.T, d *d2target.Diagram) {
		gate := shapeByID(t, d, "gate")
		for _, s := range d.Shapes {
			if s.PortMarker != "" {
				// In a diamond, the distances to the center along both
				// axes, normalized by their half-spans, add up to one.
				dx := math.Abs(float64(2*(s.Pos.X-gate.Pos.X)+s.Width-gate.Width)) / float64(gate.Width)
				dy := math.Abs(float64(2*(s.Pos.Y-gate.Pos.Y)+s.Height-gate.Height)) / float64(gate.Height)
				if math.Abs(dx+dy-1) > .02 {
					t.Errorf("%s missed the diamond outline", s.ID)
				}
			}
		}
		checkPortCaptions(t, d)
	})
}

// The name of a port stays on one side of the slope that the port is on:
// outside of a plain diamond, inside if the wire goes on to a child.
func TestPortDiamondCaptionsClearSlope(t *testing.T) {
	const inner = "a -> stock -> y; b -> price -> n"
	for _, tc := range []struct{ name, from, to, direction, inner string }{
		{"plain", "top", "bottom", "down", ""},
		{"vertical", "top", "bottom", "down", inner},
		{"horizontal", "left", "right", "right", inner},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testPortLayouts(t, fmt.Sprintf(`direction: %[3]s
gate: Choose {
  shape: diamond
  a: Delta {shape: port {side: %[1]s}}
  b: Omega {shape: port {side: %[1]s}}
  y: Yes {shape: port {side: %[2]s}}
  n: Never {shape: port {side: %[2]s}}
  %[4]s
}
u -> gate.a
v -> gate.b
gate.y -> w
gate.n -> x
`, tc.from, tc.to, tc.direction, tc.inner), func(t *testing.T, d *d2target.Diagram) {
				gate := shapeByID(t, d, "gate")
				w, h := float64(gate.Width)/2, float64(gate.Height)/2
				x, y := float64(gate.Pos.X)+w, float64(gate.Pos.Y)+h
				for _, s := range d.Shapes {
					if s.PortMarker == "" {
						continue
					}
					dx := math.Copysign(1/w, float64(s.Pos.X)+float64(s.Width)/2-x)
					dy := math.Copysign(1/h, float64(s.Pos.Y)+float64(s.Height)/2-y)
					box := captionBox(s)
					inside := 0
					for _, corner := range [][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
						if (box.TopLeft.X+corner[0]*box.Width-x)*dx+(box.TopLeft.Y+corner[1]*box.Height-y)*dy < 1 {
							inside++
						}
					}
					if tc.inner == "" && inside != 0 || tc.inner != "" && inside != 4 {
						t.Errorf("the outline runs through the name of %s", s.ID)
					}
				}
			})
		})
	}
}

func TestPortAsymmetricCaptions(t *testing.T) {
	testPortLayouts(t, `api: Session {
  in: "Shipping\nimports\nlegacy order\nalerts and warnings\nrequests" {shape: port {side: top}}
  back.shape: port {side: bottom}
  out: enabled for external requests {shape: port {side: right}}
}
`, checkPortCaptions)
}

func checkPortCaptions(t *testing.T, d *d2target.Diagram) {
	t.Helper()
	var labels []*geo.Box
	for _, s := range d.Shapes {
		if s.Label == "" {
			continue
		}
		box := captionBox(s)
		for _, other := range labels {
			if box.Overlaps(*other) {
				t.Errorf("label %q overlaps another caption", s.ID)
			}
		}
		labels = append(labels, box)
	}
}

func captionBox(s d2target.Shape) *geo.Box {
	pos := label.FromString(s.LabelPosition)
	return geo.NewBox(s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
}
