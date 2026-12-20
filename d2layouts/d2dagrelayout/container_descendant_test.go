package d2dagrelayout

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func layoutSource(t *testing.T, source string) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("index.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := DefaultLayout(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	return g
}

func routeString(edge *d2graph.Edge) string {
	var b strings.Builder
	for i, p := range edge.Route {
		if i > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "(%.1f,%.1f)", p.X, p.Y)
	}
	return b.String()
}

// segmentCrossesBoxInterior reports whether the segment passes through the
// inside of box, shrunk by margin on every side.
func segmentCrossesBoxInterior(a, b *geo.Point, box *geo.Box, margin float64) bool {
	left, right := box.TopLeft.X+margin, box.TopLeft.X+box.Width-margin
	top, bottom := box.TopLeft.Y+margin, box.TopLeft.Y+box.Height-margin
	if left >= right || top >= bottom {
		return false
	}
	// Liang-Barsky clipping of the segment against the box.
	t0, t1 := 0.0, 1.0
	dx, dy := b.X-a.X, b.Y-a.Y
	for _, c := range [4][2]float64{{-dx, a.X - left}, {dx, right - a.X}, {-dy, a.Y - top}, {dy, bottom - a.Y}} {
		p, q := c[0], c[1]
		if p == 0 {
			if q < 0 {
				return false
			}
			continue
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r < t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
	}
	return t0 < t1
}

// routeEndsAt reports whether an end of a route is on the border of obj. An
// edge to a container whose label is outside it stops at the label instead,
// so a point on the label's border counts too.
func routeEndsAt(point *geo.Point, obj *d2graph.Object) bool {
	if pointOnBoxBorder(point, obj.Box) {
		return true
	}
	if !obj.HasLabel() || obj.LabelPosition == nil {
		return false
	}
	position := label.FromString(*obj.LabelPosition)
	if !position.IsOutside() {
		return false
	}
	width, height := float64(obj.LabelDimensions.Width), float64(obj.LabelDimensions.Height)
	topLeft := position.GetPointOnBox(obj.Box, label.PADDING, width, height)
	labelBox := geo.NewBox(topLeft, width, height)
	labelBox.TopLeft.X -= label.PADDING
	labelBox.Width += 2 * label.PADDING
	return pointOnBoxBorder(point, labelBox)
}

// assertContainerDescendantRoute checks the edge between a container and one of
// its descendants: its route starts and ends on the borders of its two
// endpoints and does not pass through the inside of any object that is not an
// endpoint or an ancestor of one.
func assertContainerDescendantRoute(t *testing.T, g *d2graph.Graph, edge *d2graph.Edge) {
	t.Helper()
	route := edge.Route
	if len(route) < 2 {
		t.Errorf("%s has a route of %d points", edge.AbsID(), len(route))
		return
	}
	if !routeEndsAt(route[0], edge.Src) {
		t.Errorf("%s does not start on the border of %s: %s, box %v w=%v h=%v", edge.AbsID(), edge.Src.AbsID(), routeString(edge), edge.Src.TopLeft, edge.Src.Width, edge.Src.Height)
	}
	if !routeEndsAt(route[len(route)-1], edge.Dst) {
		t.Errorf("%s does not end on the border of %s: %s, box %v w=%v h=%v", edge.AbsID(), edge.Dst.AbsID(), routeString(edge), edge.Dst.TopLeft, edge.Dst.Width, edge.Dst.Height)
	}
	for _, obj := range g.Objects {
		if obj == edge.Src || obj == edge.Dst || edge.Src.IsDescendantOf(obj) || edge.Dst.IsDescendantOf(obj) {
			continue
		}
		for i := 1; i < len(route); i++ {
			if segmentCrossesBoxInterior(route[i-1], route[i], obj.Box, 1) {
				t.Errorf("%s passes through %s: %s, box %v w=%v h=%v", edge.AbsID(), obj.AbsID(), routeString(edge), obj.TopLeft, obj.Width, obj.Height)
				break
			}
		}
	}
}

func isContainerDescendantEdge(edge *d2graph.Edge) bool {
	isContainer := func(obj *d2graph.Object) bool {
		return len(obj.Children) > 0 && obj.Class == nil && obj.SQLTable == nil
	}
	return edge.Src != edge.Dst && (isContainer(edge.Src) && edge.Dst.IsDescendantOf(edge.Src) ||
		isContainer(edge.Dst) && edge.Src.IsDescendantOf(edge.Dst))
}

// TestContainerDescendantEdgeRoutes is d2lang/d2#71: an edge between a
// container and one of its descendants was routed between two descendants
// and left the container's border and the endpoint's border by several pixels
// or more. It must run between the borders of its endpoints, whichever end is
// the container, the direction of the diagram and the depth of the descendant.
func TestContainerDescendantEdgeRoutes(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"issue 71":                    "container.first -> container.second: 1->2\ncontainer -> container.second: container->2\n",
		"container is destination":    "container.first -> container.second\ncontainer.second -> container\n",
		"container is destination up": "container.first -> container.second\ncontainer.first -> container\n",
		"reversed arrow to container": "container.first -> container.second\ncontainer <- container.second\n",
		"reversed arrow from":         "container.first -> container.second\ncontainer.second <- container\n",
		"to the first child":          "container.first -> container.second\ncontainer -> container.first\n",
		"from the last child":         "container.first -> container.second\ncontainer.second -> container\n",
		"both directions":             "container.first -> container.second\ncontainer -> container.second\ncontainer.first -> container\n",
		"bidirectional":               "container.first -> container.second\ncontainer <-> container.second\n",
		"labels":                      "container.first -> container.second: first to second\ncontainer -> container.second: out\ncontainer.first -> container: back in\n",
		"three in a chain":            "c.a -> c.b -> c.d\nc -> c.d\nc.a -> c\n",
		"wide":                        "c.a -> c.b\nc.a -> c.d\nc.a -> c.e\nc.b -> c.f\nc -> c.f\nc.e -> c\n",
		"deep descendant":             "a.b.c.d -> a.b.e\na -> a.b.c.d\na.b.e -> a\n",
		"container to container":      "a.b.c -> a.b.d\na.b -> a.b.c\na -> a.b\na.b.d -> a\n",
		"descendant container":        "a.x -> a.b.c\na -> a.b\na.b.c -> a\n",
		"with outside edges":          "a.x -> a.y\nz -> a\na -> a.y\na.x -> a\nq -> a.x\na -> w\n",
		"nested in a container":       "p.a.x -> p.a.y\np.a -> p.a.y\np.a.x -> p.a\np.o -> p.a\n",
		"parallel":                    "c.a -> c.b\nc -> c.b\nc -> c.b\nc.b -> c\nc.b -> c\n",
		"left to right":               "direction: right\nc.a -> c.b\nc -> c.b\nc.b -> c\n",
		"right to left":               "direction: left\nc.a -> c.b\nc -> c.b\nc.b -> c\n",
		"bottom to top":               "direction: up\nc.a -> c.b\nc -> c.b\nc.b -> c\n",
	}
	for name, source := range tests {
		source := source
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := layoutSource(t, source)
			found := 0
			for _, edge := range g.Edges {
				if !isContainerDescendantEdge(edge) {
					continue
				}
				found++
				assertContainerDescendantRoute(t, g, edge)
			}
			if found == 0 {
				t.Fatalf("%q has no edge between a container and a descendant", source)
			}
		})
	}
}

// TestContainerDescendantEdgesUseDummyNodes checks what dagre is given for
// edges between a container and its descendants: the container end is a
// small node of its own in the container's parent, shared by the edges that
// leave (or enter) the same container, and a diagram without such edges is
// given no node besides its objects.
func TestContainerDescendantEdgesUseDummyNodes(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	index := func(g *d2graph.Graph, id string) int {
		for i, obj := range g.Objects {
			if obj.AbsID() == id {
				return i
			}
		}
		t.Fatalf("no object %q", id)
		return -1
	}

	t.Run("none", func(t *testing.T) {
		g, ok := compileForDagre(t, ruler, "c.a -> c.b\nz -> c\nc -> c.b.d\n")
		if !ok {
			t.Fatal("does not compile")
		}
		// c -> c.b.d is an edge to a descendant; leave it out.
		g.Edges = g.Edges[:2]
		in := dagroCallInput(g)
		if got, want := len(in.Nodes), len(g.Objects); got != want {
			t.Fatalf("%d nodes for %d objects", got, want)
		}
	})

	t.Run("shared and nested", func(t *testing.T) {
		g, ok := compileForDagre(t, ruler, "p.c.a -> p.c.b\np.c -> p.c.a\np.c -> p.c.b\np.c.b -> p.c\np.c.a -> p.c\n")
		if !ok {
			t.Fatal("does not compile")
		}
		in := dagroCallInput(g)
		// One dummy for the edges that leave p.c and one for those that enter it.
		if got, want := len(in.Nodes), len(g.Objects)+2; got != want {
			t.Fatalf("%d nodes for %d objects, want %d", got, len(g.Objects), want)
		}
		parent, container := index(g, "p"), index(g, "p.c")
		source, sink := in.Nodes[len(g.Objects)], in.Nodes[len(g.Objects)+1]
		for _, dummy := range []string{source.ID, sink.ID} {
			if !strings.HasPrefix(dummy, "d2-dummy-") {
				t.Errorf("dummy node id %q", dummy)
			}
		}
		for _, node := range []struct {
			name  string
			dummy int
		}{{"source", len(g.Objects)}, {"sink", len(g.Objects) + 1}} {
			if got := in.Nodes[node.dummy].Parent; got != parent {
				t.Errorf("%s dummy parent = %d, want p (%d), not the container p.c (%d)", node.name, got, parent, container)
			}
		}
		a, b := index(g, "p.c.a"), index(g, "p.c.b")
		type pair struct{ v, w int }
		var got []pair
		for _, e := range in.Edges {
			got = append(got, pair{e.V, e.W})
		}
		src, dst := len(g.Objects), len(g.Objects)+1
		want := []pair{
			{a, b},   // p.c.a -> p.c.b
			{src, a}, // p.c -> p.c.a
			{src, b}, // p.c -> p.c.b
			{b, dst}, // p.c.b -> p.c
			{a, dst}, // p.c.a -> p.c
		}
		if len(got) != len(want) {
			t.Fatalf("edges = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("edge %d = %v, want %v", i, got[i], want[i])
			}
		}
	})

	t.Run("reversed arrow", func(t *testing.T) {
		g, ok := compileForDagre(t, ruler, "c.a -> c.b\nc <- c.b\nc.a <- c\n")
		if !ok {
			t.Fatal("does not compile")
		}
		in := dagroCallInput(g)
		a, b := index(g, "c.a"), index(g, "c.b")
		// The dummy nodes are numbered in the order the edges first need them:
		// c <- c.b is drawn from c.b to c, which enters c, and c.a <- c from c
		// to c.a, which leaves it.
		sink, source := len(g.Objects), len(g.Objects)+1
		for i, want := range []struct{ v, w int }{{a, b}, {b, sink}, {source, a}} {
			if e := in.Edges[i]; e.V != want.v || e.W != want.w {
				t.Errorf("edge %d = %d -> %d, want %d -> %d", i, e.V, e.W, want.v, want.w)
			}
		}
	})
}
