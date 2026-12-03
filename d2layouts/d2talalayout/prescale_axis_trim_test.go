package d2talalayout_test

import (
	"math"
	"sort"
	"strings"
	"testing"
)

func TestAxisAwarePrescaleTrimsUnloadedAxis(t *testing.T) {
	t.Run("down_parallel_bundle", func(t *testing.T) {
		source := "direction: down\n" + strings.Repeat("a -> b\n", 5)
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		for _, id := range []string{"a", "b"} {
			s := shapes[id]
			if s.Width < 200 || s.Width > 260 {
				t.Fatalf("%s: expected loaded width ~240px for 5 vertical edges, got %dx%d", id, s.Width, s.Height)
			}
			if s.Height > 80 {
				t.Fatalf("%s: expected unloaded height trimmed back to natural size <= 80px, got %dx%d", id, s.Width, s.Height)
			}
			if s.FontSize != 16 {
				t.Fatalf("%s: expected automatic font to remain 16px on single-axis growth, got %d", id, s.FontSize)
			}
		}
		var xs []float64
		for _, c := range d.Connections {
			if len(c.Route) >= 2 {
				xs = append(xs, c.Route[0].X)
			}
		}
		sort.Float64s(xs)
		if len(xs) != 5 {
			t.Fatalf("got %d connections, want 5", len(xs))
		}
		for i := 1; i < len(xs); i++ {
			if gap := xs[i] - xs[i-1]; gap < 36 {
				t.Fatalf("parallel vertical ports squeezed too close: %.1fpx (xs=%v)", gap, xs)
			}
		}
	})

	t.Run("right_parallel_bundle", func(t *testing.T) {
		source := "direction: right\n" + strings.Repeat("client -> server\n", 5)
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		for _, id := range []string{"client", "server"} {
			s := shapes[id]
			if s.Height < 200 || s.Height > 260 {
				t.Fatalf("%s: expected loaded height ~240px for 5 horizontal edges, got %dx%d", id, s.Width, s.Height)
			}
			if s.Width > 140 {
				t.Fatalf("%s: expected unloaded width trimmed back to natural size <= 140px, got %dx%d", id, s.Width, s.Height)
			}
			if s.FontSize != 16 {
				t.Fatalf("%s: expected automatic font to remain 16px on single-axis growth, got %d", id, s.FontSize)
			}
		}
	})

	t.Run("undirected_pair_preserves_orientation", func(t *testing.T) {
		source := strings.Repeat("a -> b\n", 5)
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		for _, id := range []string{"a", "b"} {
			s := shapes[id]
			longAxis := max(s.Width, s.Height)
			shortAxis := min(s.Width, s.Height)
			if longAxis < 200 || shortAxis > 90 {
				t.Fatalf("%s: expected single-axis trim (long>=200, short<=90) without orientation flip, got %dx%d", id, s.Width, s.Height)
			}
		}
		// Ports on the facing axis must remain evenly separated (no 90° flip onto the narrow side).
		var ys []float64
		var xs []float64
		for _, c := range d.Connections {
			if len(c.Route) >= 2 {
				xs = append(xs, c.Route[0].X)
				ys = append(ys, c.Route[0].Y)
			}
		}
		sort.Float64s(xs)
		sort.Float64s(ys)
		span := math.Max(xs[len(xs)-1]-xs[0], ys[len(ys)-1]-ys[0])
		if span < 140 {
			t.Fatalf("parallel ports collapsed onto narrow axis: span=%.1fpx", span)
		}
	})

	t.Run("merged_tree_trunk_trims_bloated_root", func(t *testing.T) {
		source := "a -> b\na -> c\na -> d\na -> e\na -> f\n"
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		root := shapes["a"]
		if root.Width > 80 || root.Height > 80 {
			t.Fatalf("merged tree root with 1 distinct port should trim back to natural size, got %dx%d", root.Width, root.Height)
		}
		if root.FontSize != 16 {
			t.Fatalf("merged tree root font should stay 16px, got %d", root.FontSize)
		}
	})

	t.Run("aspect_ratio_1_shapes_preserved", func(t *testing.T) {
		source := "direction: down\na: {shape: circle}\nb: {shape: square}\n" + strings.Repeat("a -> b\n", 4)
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		for _, id := range []string{"a", "b"} {
			s := shapes[id]
			if s.Width != s.Height {
				t.Fatalf("%s: 1:1 shape must keep equal width and height, got %dx%d", id, s.Width, s.Height)
			}
		}
	})

	t.Run("multi_axis_hub_preserves_both_axes", func(t *testing.T) {
		source := `
hub -> n1; hub -> n1; hub -> n1
hub -> s1; hub -> s1; hub -> s1
hub -> w1; hub -> w1; hub -> w1
hub -> e1; hub -> e1; hub -> e1
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		hub := shapes["hub"]
		if hub.Width < 120 || hub.Height < 120 {
			t.Fatalf("multi-axis hub with >=2 ports on both axes must keep both dimensions prescaled, got %dx%d", hub.Width, hub.Height)
		}
	})

	t.Run("container_refits_after_trim", func(t *testing.T) {
		source := `
direction: down
box: {
  a -> b
  a -> b
  a -> b
  a -> b
}
`
		d := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
		shapes := shapeMap(d)
		a, b, box := shapes["box.a"], shapes["box.b"], shapes["box"]
		if a.Height > 80 || b.Height > 80 {
			t.Fatalf("expected trimmed nodes inside container, got a=%dx%d b=%dx%d", a.Width, a.Height, b.Width, b.Height)
		}
		if box.Height > 420 {
			t.Fatalf("expected enclosing container to refit tightly after trimming children, got box=%dx%d", box.Width, box.Height)
		}
	})
}
