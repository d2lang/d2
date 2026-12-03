package d2talalayout_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func collinearOverlapLength(a, b []*geo.Point) float64 {
	const eps = 1e-3
	total := 0.0
	for i := 0; i+1 < len(a); i++ {
		a1, a2 := a[i], a[i+1]
		aHoriz := math.Abs(a1.Y-a2.Y) < eps
		aVert := math.Abs(a1.X-a2.X) < eps
		if !aHoriz && !aVert {
			continue
		}
		for j := 0; j+1 < len(b); j++ {
			b1, b2 := b[j], b[j+1]
			if aHoriz && math.Abs(b1.Y-b2.Y) < eps && math.Abs(a1.Y-b1.Y) < eps {
				lo := max(min(a1.X, a2.X), min(b1.X, b2.X))
				hi := min(max(a1.X, a2.X), max(b1.X, b2.X))
				if hi-lo > eps {
					total += hi - lo
				}
			} else if aVert && math.Abs(b1.X-b2.X) < eps && math.Abs(a1.X-b1.X) < eps {
				lo := max(min(a1.Y, a2.Y), min(b1.Y, b2.Y))
				hi := min(max(a1.Y, a2.Y), max(b1.Y, b2.Y))
				if hi-lo > eps {
					total += hi - lo
				}
			}
		}
	}
	return total
}

func properOrthoCrossings(a, b []*geo.Point) int {
	const eps = 1e-3
	crossings := 0
	for i := 0; i+1 < len(a); i++ {
		a1, a2 := a[i], a[i+1]
		aHoriz := math.Abs(a1.Y-a2.Y) < eps
		aVert := math.Abs(a1.X-a2.X) < eps
		for j := 0; j+1 < len(b); j++ {
			b1, b2 := b[j], b[j+1]
			bHoriz := math.Abs(b1.Y-b2.Y) < eps
			bVert := math.Abs(b1.X-b2.X) < eps
			if aHoriz && bVert {
				ax1, ax2 := min(a1.X, a2.X), max(a1.X, a2.X)
				by1, by2 := min(b1.Y, b2.Y), max(b1.Y, b2.Y)
				if b1.X > ax1+eps && b1.X < ax2-eps && a1.Y > by1+eps && a1.Y < by2-eps {
					crossings++
				}
			} else if aVert && bHoriz {
				ay1, ay2 := min(a1.Y, a2.Y), max(a1.Y, a2.Y)
				bx1, bx2 := min(b1.X, b2.X), max(b1.X, b2.X)
				if a1.X > bx1+eps && a1.X < bx2-eps && b1.Y > ay1+eps && b1.Y < ay2-eps {
					crossings++
				}
			}
		}
	}
	return crossings
}

func connByEndpoints(t *testing.T, d *d2target.Diagram, src, dst string) d2target.Connection {
	t.Helper()
	for _, c := range d.Connections {
		if c.Src == src && c.Dst == dst {
			return c
		}
	}
	t.Fatalf("connection %s -> %s not found", src, dst)
	return d2target.Connection{}
}

func shapeByID(t *testing.T, d *d2target.Diagram, id string) d2target.Shape {
	t.Helper()
	for _, s := range d.Shapes {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("shape %s not found", id)
	return d2target.Shape{}
}

func TestStyledTreeBranchesDoNotMergeStems(t *testing.T) {
	t.Run("stroke_colors_rectangle", func(t *testing.T) {
		d := compileRoutingDiagram(t, t.Context(), `
direction: right
gateway: Production gateway
stable: Stable
canary: Canary
gateway -> stable: {style.stroke: "#3b82f6"}
gateway -> canary: {style.stroke: "#d97706"}
`, 1, nil)

		c1 := connByEndpoints(t, d, "gateway", "stable")
		c2 := connByEndpoints(t, d, "gateway", "canary")
		if ov := collinearOverlapLength(c1.Route, c2.Route); ov > 0 {
			t.Fatalf("differently-colored tree branches overlapped by %.1fpx", ov)
		}
		gw := shapeByID(t, d, "gateway")
		rightEdge := float64(gw.Pos.X + gw.Width)
		if math.Abs(c1.Route[0].X-rightEdge) > 2 || math.Abs(c2.Route[0].X-rightEdge) > 2 {
			t.Fatalf("expected both branches to exit right face (x=%.1f), got %.1f and %.1f", rightEdge, c1.Route[0].X, c2.Route[0].X)
		}
		if math.Abs(c1.Route[0].Y-c2.Route[0].Y) < 4 {
			t.Fatalf("expected distinct vertical ports on right face, got y=%.1f and y=%.1f", c1.Route[0].Y, c2.Route[0].Y)
		}
	})

	t.Run("stroke_colors_person", func(t *testing.T) {
		d := compileRoutingDiagram(t, t.Context(), `
direction: right
a: {shape: person}
a -> b
a -> c: {style.stroke: yellow}
`, 1, nil)

		c1 := connByEndpoints(t, d, "a", "b")
		c2 := connByEndpoints(t, d, "a", "c")
		if ov := collinearOverlapLength(c1.Route, c2.Route); ov > 0 {
			t.Fatalf("person tree branches overlapped by %.1fpx", ov)
		}
		// Both edges must depart horizontally to the right (not out of the top/bottom of the person shape).
		for _, c := range []d2target.Connection{c1, c2} {
			if len(c.Route) < 2 || c.Route[1].X <= c.Route[0].X {
				t.Fatalf("expected %s -> %s to exit rightward, got %v -> %v", c.Src, c.Dst, c.Route[0], c.Route[1])
			}
		}
	})

	t.Run("stroke_width_and_animated", func(t *testing.T) {
		d := compileRoutingDiagram(t, t.Context(), `
Insomnia -> Wake: {style.animated: true}
Insomnia -> Dream: {
  style.animated: true
  style.stroke-width: 10
}
`, 1, nil)

		c1 := connByEndpoints(t, d, "Insomnia", "Wake")
		c2 := connByEndpoints(t, d, "Insomnia", "Dream")
		if ov := collinearOverlapLength(c1.Route, c2.Route); ov > 0 {
			t.Fatalf("stroke-width-mismatched branches overlapped by %.1fpx", ov)
		}
	})

	t.Run("unlabeled_moving_icon", func(t *testing.T) {
		d := compileRoutingDiagram(t, t.Context(), `
direction: right
api: Pricing API
db: Catalog DB
cache: Price cache
api -> db: {
  icon: https://icons.terrastruct.com/essentials%2F112-server.svg
  icon.style.animated: true
}
api -> cache: {
  icon: https://icons.terrastruct.com/essentials%2F112-server.svg
  icon.style.animated: true
}
`, 1, nil)

		c1 := connByEndpoints(t, d, "api", "db")
		c2 := connByEndpoints(t, d, "api", "cache")
		if ov := collinearOverlapLength(c1.Route, c2.Route); ov > 0 {
			t.Fatalf("moving-icon branches overlapped by %.1fpx", ov)
		}
	})

	t.Run("asymmetric_mixed_groups_no_overlap_or_crossing", func(t *testing.T) {
		for _, dir := range []string{"right", "left", "down", "up"} {
			t.Run(dir, func(t *testing.T) {
				d := compileRoutingDiagram(t, t.Context(), fmt.Sprintf(`
direction: %s
p -> c1
p -> c2
p -> c3
p -> c4: {style.stroke: "#dc2626"}
`, dir), 1, nil)

				red := connByEndpoints(t, d, "p", "c4")
				for _, name := range []string{"c1", "c2", "c3"} {
					blue := connByEndpoints(t, d, "p", name)
					if ov := collinearOverlapLength(red.Route, blue.Route); ov > 0 {
						t.Fatalf("%s: red branch overlapped blue %s by %.1fpx", dir, name, ov)
					}
					if cr := properOrthoCrossings(red.Route, blue.Route); cr > 0 {
						t.Fatalf("%s: red branch crossed blue %s (%d crossings)", dir, name, cr)
					}
				}
			})
		}
	})

	t.Run("overflow_four_distinct_styles", func(t *testing.T) {
		d := compileRoutingDiagram(t, t.Context(), `
direction: right
p -> c1: {style.stroke: "#dc2626"}
p -> c2: {style.stroke: "#2563eb"}
p -> c3: {style.stroke: "#16a34a"}
p -> c4: {style.stroke: "#d97706"}
`, 1, nil)

		for i := 0; i < len(d.Connections); i++ {
			for j := i + 1; j < len(d.Connections); j++ {
				if ov := collinearOverlapLength(d.Connections[i].Route, d.Connections[j].Route); ov > 0 {
					t.Fatalf("overflow distinct branches %s->%s and %s->%s overlapped by %.1fpx",
						d.Connections[i].Src, d.Connections[i].Dst,
						d.Connections[j].Src, d.Connections[j].Dst, ov)
				}
			}
		}
	})
}

func TestIdenticalTreeBranchesStillMergeStems(t *testing.T) {
	d := compileRoutingDiagram(t, t.Context(), `
direction: right
root -> a
root -> b
`, 1, nil)

	c1 := connByEndpoints(t, d, "root", "a")
	c2 := connByEndpoints(t, d, "root", "b")
	if math.Abs(c1.Route[0].X-c2.Route[0].X) > 1 || math.Abs(c1.Route[0].Y-c2.Route[0].Y) > 1 {
		t.Fatalf("expected identically-styled tree branches to share parent port, got %v and %v", c1.Route[0], c2.Route[0])
	}
	if ov := collinearOverlapLength(c1.Route, c2.Route); ov < 10 {
		t.Fatalf("expected identically-styled tree branches to share trunk stem, got overlap %.1fpx", ov)
	}
}

func TestClusterFanDifferentlyStyledEdgesDoNotMergeStems(t *testing.T) {
	d := compileRoutingDiagram(t, t.Context(), `
direction: right
src -> m1: {style.stroke: "#dc2626"}
src -> m2: {style.stroke: "#2563eb"}
m1 -> dst: {style.stroke: "#dc2626"}
m2 -> dst: {style.stroke: "#2563eb"}
`, 1, nil)

	s1 := connByEndpoints(t, d, "src", "m1")
	s2 := connByEndpoints(t, d, "src", "m2")
	if ov := collinearOverlapLength(s1.Route, s2.Route); ov > 0 {
		t.Fatalf("differently-styled fan-out edges overlapped by %.1fpx", ov)
	}
	t1 := connByEndpoints(t, d, "m1", "dst")
	t2 := connByEndpoints(t, d, "m2", "dst")
	if ov := collinearOverlapLength(t1.Route, t2.Route); ov > 0 {
		t.Fatalf("differently-styled fan-in edges overlapped by %.1fpx", ov)
	}
}
