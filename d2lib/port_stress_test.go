package d2lib

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/lib/geo"
)

// A 6 x 8 mesh with 82 neighbor links and two independent permutations
// of 48 long links. Every wire has dedicated sockets. Keep placement fixed
// to exercise the router, including the heavily congested last few links.
func densePortMesh() string {
	var src strings.Builder
	src.WriteString(`direction: right
classes: {
  tile: {width: 148; height: 184; label.near: center-center; style.font-size: 23}
  west.shape: port {side: left; marker: square}
  east.shape: port {side: right; marker: square}
}
`)
	var names []string
	for i := range 48 {
		x, y := i%8, i/8
		name := fmt.Sprintf("%c%d", 'A'+y, x+1)
		fmt.Fprintf(&src, `%s: {
  class: tile
  left: %d
  top: %d
  iX: "" {class: west}
  W: "" {class: west}
  iY: "" {class: west}
  oX: "" {class: east}
  E: "" {class: east}
  oY: "" {class: east}
  N: "" {shape: port {side: top; marker: square}}
  S: "" {shape: port {side: bottom; marker: square}}
}
`, name, x*282, y*294)
		names = append(names, name)
	}
	for i, name := range names {
		if i%8 > 0 {
			fmt.Fprintf(&src, "%s.E -- %s.W\n", names[i-1], name)
		}
		if i >= 8 {
			fmt.Fprintf(&src, "%s.S -- %s.N\n", names[i-8], name)
		}
	}
	for i, targets := range []string{
		"C5 B1 E3 B8 E5 D7 B2 B7 B3 F5 D4 C3 F6 A1 E1 A3 F8 A6 E2 A5 F1 C4 A8 F4 C6 E6 F3 B6 D8 C8 F2 E4 B4 C1 C2 C7 D3 A2 D2 D6 F7 A4 E7 B5 D1 E8 A7 D5",
		"B4 E3 D3 D5 E6 C7 F1 C3 A8 A5 F8 D8 B1 A1 F3 D2 F7 B8 F6 D1 E8 A6 E2 C6 D7 B5 A2 A3 B2 C8 E4 B3 D6 C2 E7 C5 E1 C4 C1 F5 F4 B6 E5 A7 A4 D4 B7 F2",
	} {
		for j, dst := range strings.Fields(targets) {
			fmt.Fprintf(&src, "%s.o%c -> %s.i%c\n", names[j], 'X'+i, dst, 'X'+i)
		}
	}
	return src.String()
}

func BenchmarkPortDenseMesh(b *testing.B) {
	input := densePortMesh()
	b.ReportAllocs()
	for b.Loop() {
		_, _, err := Compile(b.Context(), input, &CompileOptions{
			Layout: new("tala"), LayoutFunc: d2talalayout.DefaultLayout,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestPortDenseMesh(t *testing.T) {
	if testing.Short() {
		t.Skip("dense routing stress test")
	}
	d, _ := compileContinuity(t, densePortMesh(), nil)
	if len(d.Connections) != 178 || len(d.Shapes) != 48*9 {
		t.Fatalf("got %d links and %d shapes", len(d.Connections), len(d.Shapes))
	}
	checkExamplePorts(t, d)

	// A perpendicular crossing is fine. Sharing a segment would make
	// it impossible to follow the two wires to their separate sockets.
	type track struct {
		vertical bool
		offset   float64
	}
	type span struct {
		lo, hi float64
		id     string
	}
	tracks := make(map[track][]span)
	for _, c := range d.Connections {
		for i, b := range c.Route[1:] {
			a := c.Route[i]
			segment := geo.Segment{Start: a, End: b}
			for _, o := range d.Shapes {
				if o.ID == c.Src || o.ID == c.Dst {
					continue
				}
				box := geo.NewBox(geo.NewPoint(float64(o.Pos.X), float64(o.Pos.Y)), float64(o.Width), float64(o.Height))
				if box.Intersects(segment, -.01) {
					t.Fatalf("%s crosses %s", c.ID, o.ID)
				}
			}
			key := track{false, a.Y}
			lo, hi := math.Min(a.X, b.X), math.Max(a.X, b.X)
			if a.X == b.X {
				key = track{true, a.X}
				lo, hi = math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
			}
			for _, prev := range tracks[key] {
				if prev.id != c.ID && prev.hi > lo && hi > prev.lo {
					t.Fatalf("%s and %s share a segment on %+v", prev.id, c.ID, key)
				}
			}
			tracks[key] = append(tracks[key], span{lo, hi, c.ID})
		}
	}
}
