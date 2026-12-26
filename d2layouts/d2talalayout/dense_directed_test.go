package d2talalayout_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

func buildDenseMeshD2(dir string, ranks, cols int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "direction: %s\n", dir)
	for r := 0; r < ranks-1; r++ {
		for c := 0; c < cols; c++ {
			fmt.Fprintf(&b, "L%d_%d -> L%d_%d\n", r, c, r+1, c)
			fmt.Fprintf(&b, "L%d_%d -> L%d_%d\n", r, c, r+1, (c+1)%cols)
		}
	}
	return b.String()
}

func TestDenseDirectedTriggersOnlyAboveDensityThreshold(t *testing.T) {
	t.Run("sparse_tree_63n_stays_orthogonal", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("direction: down\n")
		for i := 1; i < 63; i++ {
			fmt.Fprintf(&b, "n%d -> n%d\n", (i-1)/2, i)
		}
		d := compileRoutingDiagram(t, t.Context(), b.String(), 1, nil)
		for _, c := range d.Connections {
			if c.IsCurve {
				t.Fatalf("63-node sparse tree unexpectedly switched to spline curve on %s->%s", c.Src, c.Dst)
			}
		}
	})

	t.Run("medium_dag_30n_stays_orthogonal", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("direction: down\n")
		for r := 0; r < 5; r++ {
			for c := 0; c < 6; c++ {
				fmt.Fprintf(&b, "L%d_%d -> L%d_%d\n", r, c, r+1, c)
				if c%2 == 0 {
					fmt.Fprintf(&b, "L%d_%d -> L%d_%d\n", r, c, r+1, (c+1)%6)
				}
			}
		}
		d := compileRoutingDiagram(t, t.Context(), b.String(), 1, nil)
		for _, c := range d.Connections {
			if c.IsCurve {
				t.Fatalf("medium sparse DAG unexpectedly switched to spline curve on %s->%s", c.Src, c.Dst)
			}
		}
	})

	t.Run("disconnected_small_clusters_stay_orthogonal", func(t *testing.T) {
		// 10 disconnected small 6-node components (60 nodes, 90 edges total,
		// but each component is only 6n/9e -> must not trigger dense fast path).
		var b strings.Builder
		b.WriteString("direction: down\n")
		for k := 0; k < 10; k++ {
			for i := 0; i < 3; i++ {
				for j := 0; j < 3; j++ {
					fmt.Fprintf(&b, "c%d_a%d -> c%d_b%d\n", k, i, k, j)
				}
			}
		}
		d := compileRoutingDiagram(t, t.Context(), b.String(), 1, nil)
		for _, c := range d.Connections {
			if c.IsCurve {
				t.Fatalf("small disconnected components unexpectedly triggered dense spline on %s->%s", c.Src, c.Dst)
			}
		}
	})

	t.Run("dense_200n_uses_spline_and_succeeds", func(t *testing.T) {
		src := buildDenseMeshD2("down", 20, 10) + "L0_0 -> L2_2\n"
		d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
		if len(d.Shapes) != 200 || len(d.Connections) != 381 {
			t.Fatalf("got %d shapes and %d connections, want 200 and 381", len(d.Shapes), len(d.Connections))
		}
		curved := 0
		for _, c := range d.Connections {
			if c.IsCurve {
				curved++
				if (len(c.Route)-1)%3 != 0 {
					t.Fatalf("edge %s->%s has invalid cubic route length %d", c.Src, c.Dst, len(c.Route))
				}
			}
		}
		if curved != len(d.Connections) {
			t.Fatalf("expected all %d connections to use dense spline curves, got %d", len(d.Connections), curved)
		}
	})

	t.Run("dense_260n_right_succeeds_deterministically", func(t *testing.T) {
		src := buildDenseMeshD2("right", 26, 10) + "L0_0 -> L2_2\n"
		d1 := compileRoutingDiagram(t, t.Context(), src, 1, nil)
		d2 := compileRoutingDiagram(t, t.Context(), src, 2, nil)
		if len(d1.Shapes) != 260 || len(d1.Connections) != 501 {
			t.Fatalf("got %d shapes and %d connections, want 260 and 501", len(d1.Shapes), len(d1.Connections))
		}
		pos1 := make(map[string]d2target.Point, len(d1.Shapes))
		for _, s := range d1.Shapes {
			pos1[s.ID] = s.Pos
		}
		for _, s := range d2.Shapes {
			if pos1[s.ID] != s.Pos {
				t.Fatalf("non-deterministic placement for %s: %v vs %v", s.ID, pos1[s.ID], s.Pos)
			}
		}
	})

	t.Run("dense_with_self_loop_labels_and_shapes", func(t *testing.T) {
		src := buildDenseMeshD2("down", 10, 6) + `
L0_0.shape: cylinder
L3_2.shape: queue
L5_5 -> L5_5: retry
L9_0 -> L2_0: feedback
`
		d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
		if len(d.Shapes) != 60 || len(d.Connections) != 110 {
			t.Fatalf("got %d shapes and %d connections, want 60 and 110", len(d.Shapes), len(d.Connections))
		}
		var sawLoop bool
		for _, c := range d.Connections {
			if c.Src == "L5_5" && c.Dst == "L5_5" {
				sawLoop = true
				if len(c.Route) < 2 {
					t.Fatalf("self-loop has degenerate route")
				}
			}
		}
		if !sawLoop {
			t.Fatal("self-loop connection missing")
		}
	})

	t.Run("below_threshold_tangled_44n_rescued_by_quality_gate", func(t *testing.T) {
		// 44 nodes, 82 edges (Cyc = 39): deliberately below Layer 1 proactive thresholds
		// (N < 45, E < 85, Cyc < 40), yet regular orthogonal TALA blows up to >6M px^2
		// with ~59 crossings. Layer 3 quality gate must detect and rescue it cleanly.
		rowSizes := []int{6, 6, 6, 6, 5, 5, 5, 5}
		var b strings.Builder
		b.WriteString("direction: down\n")
		for r, sz := range rowSizes {
			for c := 0; c < sz; c++ {
				fmt.Fprintf(&b, "B%d_%d\n", r, c)
			}
		}
		seen := make(map[string]bool)
		addEdge := func(u, v string) {
			k := u + "->" + v
			if !seen[k] {
				seen[k] = true
				fmt.Fprintf(&b, "%s -> %s\n", u, v)
			}
		}
		for r := 0; r < len(rowSizes)-1; r++ {
			sz1, sz2 := rowSizes[r], rowSizes[r+1]
			for c := 0; c < sz1; c++ {
				addEdge(fmt.Sprintf("B%d_%d", r, c), fmt.Sprintf("B%d_%d", r+1, c%sz2))
				addEdge(fmt.Sprintf("B%d_%d", r, c), fmt.Sprintf("B%d_%d", r+1, (c+1)%sz2))
			}
		}
		addEdge("B0_0", "B2_2")
		addEdge("B1_1", "B3_3")
		addEdge("B2_2", "B4_0")
		addEdge("B3_3", "B5_1")

		d := compileRoutingDiagram(t, t.Context(), b.String(), 1, nil)
		curved := 0
		for _, c := range d.Connections {
			if c.IsCurve {
				curved++
			}
		}
		if curved != len(d.Connections) {
			t.Fatalf("expected Layer 3 quality gate to rescue tangled 44n layout with spline curves, got %d/%d curved", curved, len(d.Connections))
		}
		tl, br := d.BoundingBox()
		w, h := float64(br.X-tl.X), float64(br.Y-tl.Y)
		if w > 1400 || h > 1500 {
			t.Fatalf("rescued 44n layout unexpectedly bloated: %.0fx%.0f", w, h)
		}
	})

	t.Run("dense_nested_containers_60n_uses_compound_spline", func(t *testing.T) {
		zones := []string{"ingress", "compute", "streaming", "storage"}
		var b strings.Builder
		b.WriteString("direction: down\n")
		for _, z := range zones {
			fmt.Fprintf(&b, "%s: %q {\n", z, z+" zone")
			for r := 0; r < 3; r++ {
				for c := 0; c < 5; c++ {
					if z == "storage" {
						fmt.Fprintf(&b, "  n%d_%d { shape: cylinder }\n", r, c)
					} else {
						fmt.Fprintf(&b, "  n%d_%d\n", r, c)
					}
				}
			}
			for r := 0; r < 2; r++ {
				for c := 0; c < 5; c++ {
					fmt.Fprintf(&b, "  n%d_%d -> n%d_%d\n", r, c, r+1, c)
					fmt.Fprintf(&b, "  n%d_%d -> n%d_%d\n", r, c, r+1, (c+1)%5)
				}
			}
			b.WriteString("}\n")
		}
		for zi := 0; zi < len(zones)-1; zi++ {
			z1, z2 := zones[zi], zones[zi+1]
			for c := 0; c < 5; c++ {
				fmt.Fprintf(&b, "%s.n2_%d -> %s.n0_%d\n", z1, c, z2, c)
				fmt.Fprintf(&b, "%s.n2_%d -> %s.n0_%d\n", z1, c, z2, (c+1)%5)
				fmt.Fprintf(&b, "%s.n1_%d -> %s.n0_%d\n", z1, c, z2, (c+2)%5)
			}
		}
		for _, c := range []int{0, 2, 4} {
			fmt.Fprintf(&b, "ingress.n2_%d -> streaming.n0_%d\n", c, (c+1)%5)
			fmt.Fprintf(&b, "compute.n2_%d -> storage.n0_%d\n", c, (c+2)%5)
		}

		d := compileRoutingDiagram(t, t.Context(), b.String(), 1, nil)
		if len(d.Shapes) != 64 || len(d.Connections) != 131 {
			t.Fatalf("got %d shapes and %d connections, want 64 and 131", len(d.Shapes), len(d.Connections))
		}
		curved := 0
		for _, c := range d.Connections {
			if c.IsCurve {
				curved++
				if (len(c.Route)-1)%3 != 0 {
					t.Fatalf("edge %s->%s has invalid cubic route length %d", c.Src, c.Dst, len(c.Route))
				}
			}
		}
		if curved != len(d.Connections) {
			t.Fatalf("expected all %d container connections to use compound dense splines, got %d", len(d.Connections), curved)
		}
		tl, br := d.BoundingBox()
		w, h := float64(br.X-tl.X), float64(br.Y-tl.Y)
		if w > 1400 || h > 2800 {
			t.Fatalf("compound dense container layout unexpectedly bloated: %.0fx%.0f", w, h)
		}
	})

	t.Run("normal_small_containers_stay_orthogonal", func(t *testing.T) {
		src := `direction: down
a: "Zone A" {
  x -> y
  x -> z
}
b: "Zone B" {
  p -> q
}
a.y -> b.p
a.z -> b.q
`
		d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
		for _, c := range d.Connections {
			if c.IsCurve {
				t.Fatalf("small normal container diagram unexpectedly switched to spline on %s->%s", c.Src, c.Dst)
			}
		}
	})

	t.Run("hierarchy_orthogonal_false_forces_direct_curved_on_regular_tree", func(t *testing.T) {
		// No direction specified: should default to down just like layout: hierarchical.
		tree := `
a -> b
a -> c
b -> d
b -> e
c -> f
c -> g
`
		dDirect := compileRoutingDiagram(t, t.Context(), "layout: hierarchical {orthogonal: false}\n"+tree, 1, nil)
		for _, c := range dDirect.Connections {
			if !c.IsCurve || (len(c.Route)-1)%3 != 0 {
				t.Fatalf("expected non-orthogonal hierarchy route on %s->%s, got isCurve=%v pts=%d", c.Src, c.Dst, c.IsCurve, len(c.Route))
			}
		}
		// Plain layout: hierarchical and explicit orthogonal: true must stay strictly orthogonal.
		for _, prefix := range []string{"layout: hierarchical\n", "layout: hierarchical {orthogonal: true}\n"} {
			dOrtho := compileRoutingDiagram(t, t.Context(), prefix+tree, 1, nil)
			for _, c := range dOrtho.Connections {
				if c.IsCurve {
					t.Fatalf("prefix %q unexpectedly emitted curved edge on %s->%s", prefix, c.Src, c.Dst)
				}
			}
		}
	})

	t.Run("hierarchy_orthogonal_false_supports_persons_containers_and_right_dir", func(t *testing.T) {
		src := `layout: hierarchical {orthogonal: false}
direction: right
u: User {shape: person}
svc: Service {
  layout: hierarchical {orthogonal: false}
  direction: right
  api -> worker: Enqueue
  worker -> db: Write
  db: DB {shape: cylinder}
}
u -> svc.api: Request
`
		d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
		if len(d.Connections) != 3 {
			t.Fatalf("got %d connections, want 3", len(d.Connections))
		}
		for _, c := range d.Connections {
			if !c.IsCurve {
				t.Fatalf("expected non-orthogonal route on %s->%s", c.Src, c.Dst)
			}
		}
	})

	t.Run("nested_container_hierarchy_orthogonal_false_keeps_outer_wires_orthogonal", func(t *testing.T) {
		src := `direction: down
client -> sub
sub: {
  layout: hierarchical {orthogonal: false}
  a -> b
  a -> c
  b -> d
  c -> d
}
sub -> sink
`
		d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
		innerCurved, outerOrtho := 0, 0
		for _, c := range d.Connections {
			inSub := strings.HasPrefix(c.Src, "sub.") && strings.HasPrefix(c.Dst, "sub.")
			if inSub {
				if !c.IsCurve {
					t.Fatalf("expected inner edge %s->%s to use non-orthogonal routing", c.Src, c.Dst)
				}
				innerCurved++
			} else {
				if c.IsCurve {
					t.Fatalf("expected outer edge %s->%s to remain orthogonal", c.Src, c.Dst)
				}
				outerOrtho++
			}
		}
		if innerCurved != 4 || outerOrtho != 2 {
			t.Fatalf("got innerCurved=%d outerOrtho=%d, want 4 and 2", innerCurved, outerOrtho)
		}
	})
}
