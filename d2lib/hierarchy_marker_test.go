package d2lib

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestHierarchyArrowheadContact(t *testing.T) {
	const pipeline = `layout: hierarchical {orthogonal: false}
Build -> Tests -> Publish
Build -> Scan -> Publish
Build -> Lint -> Publish
Build -> Publish: preview
`
	for _, dir := range []string{"down", "right", "up", "left"} {
		for _, style := range []string{"", "*.style.border-radius: 0", "*.style.border-radius: 9\n(* -> *)[*].style.stroke-width: 2"} {
			src := pipeline + "direction: " + dir + "\n" + style
			checkHierarchyMarkers(t, src)
			checkHierarchyMarkers(t, strings.ReplaceAll(src, "->", "<->"))
		}
	}
	// Both the local and the cross-container splines need fitting.
	checkHierarchyMarkers(t, `layout: hierarchical {orthogonal: false}
 Push -> Build.A -> Checks.A -> Release
 Push -> Build.B -> Checks.B -> Release
 Push -> Build.C -> Checks.C -> Release
 Build.A <-> Checks.B: {style.stroke-width: 10}
 Build.B -> Checks.C: {style.stroke-width: 6}`)
	// An inset wider than the last handle used to point a thick marker
	// backwards. Extending that handle along the shaft also hit SQL.
	checkHierarchyMarkers(t, `Backend: {
layout: hierarchical {orthogonal: false}
Gateway: {width: 135; height: 61; style.border-radius: 0}
SQL: {width: 163; height: 87; style.border-radius: 2}
Jobs: {width: 152; height: 80; style.border-radius: 100}
Client -> Server: {style.stroke-width: 4}
Client -> Proxy: {style.stroke-width: 1}
Client -> SQL: {style.stroke-width: 4}
Server -> Proxy: {style.stroke-width: 2}
Server -> Cache: {style.stroke-width: 4}
Proxy <-> Gateway: {style.stroke-width: 10}
Gateway <-> Kafka: {style.stroke-width: 6}
Gateway -> Jobs: {style.stroke-width: 10}
Cache -> Kafka: {style.stroke-width: 6}
}`)
	// The opposite corner of a large marker can reach a taller neighbor.
	checkHierarchyMarkers(t, `layout: hierarchical {orthogonal: false}
Server: {width: 83; height: 40; style.border-radius: 23}
Proxy: {width: 157; height: 75; style.border-radius: 23}
Kafka: {width: 95; height: 83; style.border-radius: 9}
Index: {width: 88; height: 86; style.border-radius: 2}
Client <-> Server: {style.stroke-width: 10}
Server -> SQL: {style.stroke-width: 10}
Server -> Kafka: {style.stroke-width: 4}
Server -> Jobs: {style.stroke-width: 2}
Server <-> Auth: {style.stroke-width: 4}
Proxy -> Gateway: {style.stroke-width: 4}
Proxy -> Cache: {style.stroke-width: 10}
Gateway <-> Billing: {style.stroke-width: 1}
Cache <-> Jobs: {style.stroke-width: 1}
Kafka -> Billing: {style.stroke-width: 6}
Jobs -> CDN: {style.stroke-width: 6}
Auth -> Index: {style.stroke-width: 2}`)
}

func checkHierarchyMarkers(t *testing.T, src string) {
	t.Helper()
	d, _ := compileContinuity(t, src, nil)
	shapes := make(map[string]d2target.Shape, len(d.Shapes))
	for _, s := range d.Shapes {
		shapes[s.ID] = s
	}
	for _, c := range d.Connections {
		a, b := c.ArrowheadAdjustments(shapes)
		path := slices.Collect(c.PathCommands(a, b))
		last := path[len(path)-1]
		if path[1].Kind != 'C' || last.Kind != 'C' {
			t.Fatalf("%s: expected a spline in %s", c.ID, src)
		}
		if c.SrcArrow == d2target.TriangleArrowhead {
			checkSplineTriangle(t, c, shapes, c.Src, path[0].End, path[1].Control1)
		}
		if c.DstArrow == d2target.TriangleArrowhead {
			checkSplineTriangle(t, c, shapes, c.Dst, last.End, last.Control2)
		}
	}
}

// Use the final path tangent and marker reference, including stroke
// insets. A layout port on the outline does not guarantee contact.
func checkSplineTriangle(t *testing.T, c d2target.Connection, shapes map[string]d2target.Shape, id string, end, handle geo.Point) {
	t.Helper()
	u, v := handle.X-end.X, handle.Y-end.Y
	length := math.Hypot(u, v)
	if length < 1 {
		t.Fatalf("%s at %s: only %.3f px of handle left after trimming", c.ID, id, length)
	}
	u, v = u/length, v/length
	w, h := d2target.TriangleArrowhead.Dimensions(c.StrokeWidth)
	closest := math.Inf(1)
	for _, side := range []float64{-1, 1} {
		for i := 0; i <= 32; i++ {
			f := float64(i) / 32
			x := end.X + u*(w*f-1.5*c.StrokeWidth) - v*side*h/2*f
			y := end.Y + v*(w*f-1.5*c.StrokeWidth) + u*side*h/2*f
			for key, s := range shapes {
				if strings.HasPrefix(id, key+".") {
					continue
				}
				// Signed distance from a point on either flank to a stroked box.
				r := min(float64(s.BorderRadius), float64(s.Width)/2, float64(s.Height)/2)
				dx := max(float64(s.Pos.X)-x, x-float64(s.Pos.X+s.Width)) + r
				dy := max(float64(s.Pos.Y)-y, y-float64(s.Pos.Y+s.Height)) + r
				dist := math.Hypot(max(0, dx), max(0, dy)) + min(0, max(dx, dy)) - r - s.StrokeWidth/2
				if !(dist >= -1e-5) {
					t.Fatalf("%s at %s: marker enters %s by %.3f px", c.ID, id, key, -dist)
				}
				if key == id {
					closest = min(closest, dist)
				}
			}
		}
	}
	if closest > .01 {
		t.Fatalf("%s at %s: marker misses border by %.3f px", c.ID, id, closest)
	}
}

func TestHierarchyOppositeArrowsBowApart(t *testing.T) {
	for _, dir := range []string{"up", "left", "down", "right"} {
		d, _ := compileContinuity(t, "layout: hierarchical {orthogonal: false}\ndirection: "+dir+"\nGateway <-> Kafka\nKafka -> Gateway", nil)
		cross := func(p *geo.Point) float64 {
			if dir == "left" || dir == "right" {
				return p.Y
			}
			return p.X
		}
		a, b := d.Connections[0].Route, d.Connections[1].Route
		if len(a) != 4 || len(b) != 4 {
			t.Fatalf("%s: expected two cubics", dir)
		}
		for _, i := range []int{0, 3} {
			j := 1
			if i == 3 {
				j = 2
			}
			gap := math.Abs(cross(a[i]) - cross(b[3-i]))
			if math.Abs(cross(a[j])-cross(b[3-j])) <= gap {
				t.Fatalf("%s: handles pull opposing edges together at port %d", dir, i)
			}
		}
	}
}
