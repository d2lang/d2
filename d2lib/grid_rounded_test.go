package d2lib

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func checkPillPort(t *testing.T, shape d2target.Shape, p, q *geo.Point, arrow d2target.Arrowhead, stroke float64) {
	t.Helper()
	// Measure the arrow tip or the round end of the line against the
	// stroked outline. SVG clamps both radii to half the shorter side.
	pos := shape.RenderedPosition()
	w, h := float64(shape.Width)/2, float64(shape.Height)/2
	r := min(w, h, float64(shape.BorderRadius))
	inset := shape.StrokeWidth / 2
	if arrow == d2target.NoArrowhead {
		inset += stroke / 2
	}
	dx, dy := q.X-p.X, q.Y-p.Y
	scale := inset / math.Hypot(dx, dy)
	x := math.Abs(p.X + scale*dx - pos.X - w)
	y := math.Abs(p.Y + scale*dy - pos.Y - h)
	d := math.Hypot(max(0, x-w+r), max(0, y-h+r)) - r - inset
	if !(math.Abs(d) < .25) {
		t.Fatalf("port %v at %s leaves %.2fpx of clearance", p, shape.ID, d)
	}
}

func TestGridPillPorts(t *testing.T) {
	for _, layout := range []string{"columns: 1", "columns: 2"} {
		t.Run(layout, func(t *testing.T) {
			d, g := compileSizedGrid(t, "layout: grid {"+layout+"}\n"+`A: Start {style.border-radius: 999}
B: End {style.border-radius: 999}
A -> B
B -> A
A <-> B
B <-> A`)
			lanes := map[float64]bool{}
			for i, c := range d.Connections {
				if len(c.Route) != 2 {
					t.Fatal("unexpected bend")
				}
				p, q := c.Route[0], c.Route[1]
				axis := func(v *geo.Point) float64 {
					if layout == "columns: 1" {
						return v.X
					}
					return v.Y
				}
				if axis(p) != axis(q) || lanes[axis(p)] || axis(p) != axis(g.Edges[i].Route[0]) {
					t.Fatalf("lost a parallel lane at %v", c.Route)
				}
				lanes[axis(p)] = true
				checkPillPort(t, shapeByID(t, d, c.Src), p, q, c.SrcArrow, c.StrokeWidth)
				checkPillPort(t, shapeByID(t, d, c.Dst), q, p, c.DstArrow, c.StrokeWidth)
			}
			if len(lanes) != 4 {
				t.Fatal("missing connections")
			}
		})
	}
}

func TestGridPillCaptionStaysOnItsRun(t *testing.T) {
	const input = `layout: grid {columns: 2}
a: A {width: 92; height: 40}
c: C {width: 92; height: 40}
b: B {width: 92; height: 40}
d: D {width: 92; height: 40}
*.style.border-radius: %d
a <- b: read stream
c <- a: log
a <-> d: HTTP
b <-> a: push event
a -- c: read stream
d -- a: log`
	before, _ := compileSizedGrid(t, fmt.Sprintf(input, 0))
	after, _ := compileSizedGrid(t, fmt.Sprintf(input, 999))
	moved := false
	for i, c := range after.Connections {
		orig := before.Connections[i]
		moved = moved || !orig.Route[0].Equals(c.Route[0])
		p, q := orig.GetLabelTopLeft(), c.GetLabelTopLeft()
		if math.Hypot(p.X-q.X, p.Y-q.Y) > .01 {
			t.Fatalf("%s moved from %v to %v", c.Label, p, q)
		}
	}
	if !moved {
		t.Fatal("fixture must extend a wire")
	}
}

func TestGridPillMotion(t *testing.T) {
	for _, step := range []string{"A.height: 104\nB.height: 104", "layout: grid {map: |\nB\nA\n|}", "layout: grid {map: |\nA B\n|}"} {
		d, _ := compileSizedGrid(t, `vars: {d2-config: {animate-interval: 1s; animate-duration: 800ms}}
layout: grid {map: |
A
B
|}
A: Start {width: 76; height: 48; style.border-radius: 999}
B: End {width: 76; height: 48; style.border-radius: 999}
A <-> B
A <-> B
A <-> B
A <-> B
steps: {change: {
`+step+"\n}}")
		f := d.Steps[0].TweenFrames
		seen := 0
		for _, frame := range f {
			shapes := gridEdgeShapeMap(frame.Shapes)
			a, b := shapes["A"], shapes["B"]
			if a != nil && b != nil && a.Pos.Y+a.Height+20 < b.Pos.Y && len(frame.Connections) != 4 {
				t.Fatal("lost a visible lane")
			}
			for _, c := range frame.Connections {
				p, q := c.Route[0], c.Route[1]
				checkPillPort(t, *shapes[c.Src], p, q, c.SrcArrow, c.StrokeWidth)
				checkPillPort(t, *shapes[c.Dst], q, p, c.DstArrow, c.StrokeWidth)
				seen++
			}
		}
		if len(f) == 0 || seen < len(f) {
			t.Fatal("missing transition links")
		}
	}
}
