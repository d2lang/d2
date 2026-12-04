package d2talalayout_test

import (
	"context"
	"math"
	"sort"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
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

// The layout enlarges shapes to make room for their connections, then trims
// the axes that did not need it and closes the gaps. That must not move a
// container away from its children, nor leave a self-loop routed for the old
// sizes through a neighbor. The comparison with the untrimmed layout counts
// obstructions only between rectangles. The generated sources are kept as
// reduced, empty containers included, because their names seed the layout.
func TestPrescaleTrimKeepsChildrenInsideAndLoopsClear(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"children", `direction: right
ribi: {
  zure: {shape: diamond}
  nedu: {shape: person}
}
sudi: {shape: cylinder}
pofer -> saves
saves -> pofer
ribi.zure -> sudi: gozu
ribi.zure -> ribi.kuful
pofer -> ribi.pisir
`},
		{"loop", `fore: {
  lika: {
  }
  kades: {
    livor: {shape: diamond}
  }
}
vani: {
  puko: {
  }
  tenor: {
  }
}
vani.puko.pofan -> vani.puko.niba
vani.puko.pofan -> vani.puko.niba
fore.kades.pubo -> fore.kades.pubo
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diagram := compileWithDefaults(t, tc.source)
			assertInsideContainers(t, diagram)
			assertLoopsClear(t, diagram)
		})
	}
}

// When a trimmed shape sits in a container, as zibi does in betur, closing the
// gaps of the trimmed layout fits every container to its contents again. The
// nested placement fits a container around the boxes of its shapes, so the
// label under the person at the bottom of zodu gets less than the usual room.
// Fitting zodu again makes it taller, over the hexagon under it, and quality
// inspection counts overlaps only between rectangles. The generated source is
// kept as reduced, because its names seed the layout.
func TestPrescaleTrimKeepsContainersClearOfNeighbors(t *testing.T) {
	diagram := compileWithDefaults(t, `direction: right
kuve: {
  betur: {
    riri
    rakin: Pisin Bemil
  }
  rebes: Desi {shape: hexagon}
  zodu: {
    ranu
    faril
    vorer: {shape: person}
  }
}
koru -> kuve.betur.riri
kuve.fodas -> bone: gagos putar
kuve -> bone: sadu mofa
kuve.betur.nome -> kuve.zoti
kuve.betur.nome -> kuve.zodu.ranu
kuve.betur.zibi -> kuve.loza
kuve.betur.nome -> kuve.rebes
kuve.betur.riri -> kuve.betur.nome
kuve.betur.zibi <-> kuve.betur.rakin: mili modo
kuve.betur.rakin -> kuve.betur.zibi
kuve.zodu.faril -> kuve.zodu.ranu
kuve.zodu.ranu -> kuve.zodu.vorer
kuve.zodu.faril <-> kuve.zodu.vorer
`)
	assertNoOverlaps(t, diagram)
}

// compileWithDefaults lays source out with TALA's default options, every seed
// included, as the CLI does.
func compileWithDefaults(t *testing.T, source string) *d2target.Diagram {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	layout := func(ctx context.Context, g *d2graph.Graph) error {
		opts := d2talalayout.DefaultOptions()
		return d2talalayout.Layout(ctx, g, &opts)
	}
	diagram, _, err := d2lib.Compile(t.Context(), source, &d2lib.CompileOptions{
		Ruler:          ruler,
		Layout:         new("tala"),
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return diagram
}

// assertInsideContainers fails for each shape that is not drawn wholly inside
// its container.
func assertInsideContainers(t *testing.T, diagram *d2target.Diagram) {
	t.Helper()
	shapes := make(map[string]d2target.Shape, len(diagram.Shapes))
	for _, s := range diagram.Shapes {
		shapes[s.ID] = s
	}
	for _, s := range diagram.Shapes {
		i := strings.LastIndex(s.ID, ".")
		if i < 0 {
			continue
		}
		c := shapes[s.ID[:i]]
		if s.Pos.X < c.Pos.X-1 || s.Pos.Y < c.Pos.Y-1 ||
			s.Pos.X+s.Width > c.Pos.X+c.Width+1 || s.Pos.Y+s.Height > c.Pos.Y+c.Height+1 {
			t.Errorf("%s at %v, %dx%d, crosses the border of %s at %v, %dx%d", s.ID, s.Pos, s.Width, s.Height, c.ID, c.Pos, c.Width, c.Height)
		}
	}
}

// assertNoOverlaps fails for each pair of shapes, neither inside the other,
// whose boxes overlap.
func assertNoOverlaps(t *testing.T, diagram *d2target.Diagram) {
	t.Helper()
	for i, a := range diagram.Shapes {
		for _, b := range diagram.Shapes[i+1:] {
			if strings.HasPrefix(a.ID, b.ID+".") || strings.HasPrefix(b.ID, a.ID+".") {
				continue
			}
			if a.Pos.X+a.Width > b.Pos.X+1 && b.Pos.X+b.Width > a.Pos.X+1 &&
				a.Pos.Y+a.Height > b.Pos.Y+1 && b.Pos.Y+b.Height > a.Pos.Y+1 {
				t.Errorf("%s at %v, %dx%d, overlaps %s at %v, %dx%d", a.ID, a.Pos, a.Width, a.Height, b.ID, b.Pos, b.Width, b.Height)
			}
		}
	}
}

// assertLoopsClear fails for each self-loop that enters the box of a shape
// other than its own shape and that shape's containers.
func assertLoopsClear(t *testing.T, diagram *d2target.Diagram) {
	t.Helper()
	for _, e := range diagram.Connections {
		if e.Src != e.Dst {
			continue
		}
		for _, s := range diagram.Shapes {
			if s.ID == e.Src || strings.HasPrefix(e.Src, s.ID+".") {
				continue
			}
			// The box inset by 2, so that a loop along the border passes.
			x0, y0 := float64(s.Pos.X)+2, float64(s.Pos.Y)+2
			x1, y1 := float64(s.Pos.X+s.Width)-2, float64(s.Pos.Y+s.Height)-2
			for i := 1; i < len(e.Route); i++ {
				a, b := e.Route[i-1], e.Route[i]
				// Exact for the vertical and horizontal segments of a loop.
				if min(a.X, b.X) < x1 && max(a.X, b.X) > x0 && min(a.Y, b.Y) < y1 && max(a.Y, b.Y) > y0 {
					t.Errorf("the self-loop of %s enters %s from (%v, %v) to (%v, %v)", e.Src, s.ID, a.X, a.Y, b.X, b.Y)
					break
				}
			}
		}
	}
}
