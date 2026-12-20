package d2dagrelayout

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

func TestDagreSpacingData(t *testing.T) {
	for _, raw := range []any{0, "0", int64(0), float64(0)} {
		got, err := diagramSpacing(map[string]any{"dagre-edgesep": raw}, "dagre-edgesep", 20)
		if err != nil || got != 0 {
			t.Errorf("diagramSpacing(%#v) = %d, %v; want zero", raw, got, err)
		}
	}
	for _, raw := range []any{"-1", 1.5, "many", nil, "18446744073709551616", []any{"40"}} {
		g := d2graph.NewGraph()
		g.Data = map[string]any{"dagre-nodesep": raw}
		if err := DefaultLayout(context.Background(), g); err == nil || !strings.Contains(err.Error(), "dagre-nodesep") {
			t.Errorf("DefaultLayout with %#v: got %v, want a dagre-nodesep error", raw, err)
		}
	}
}

func TestLayoutRejectsDenseGraphBeforeDagre(t *testing.T) {
	t.Parallel()
	g := d2graph.NewGraph()
	for i := 0; i < 20; i++ {
		g.Objects = append(g.Objects, &d2graph.Object{Graph: g, Parent: g.Root})
	}
	for src := range g.Objects {
		for dst := range g.Objects {
			if src != dst {
				g.Edges = append(g.Edges, &d2graph.Edge{Src: g.Objects[src], Dst: g.Objects[dst]})
			}
		}
	}
	err := DefaultLayout(context.Background(), g)
	if err == nil || !strings.Contains(err.Error(), "layout graph is too interconnected") {
		t.Fatalf("DefaultLayout error = %v, want interaction-work limit", err)
	}
}

func TestLayoutChecksCancellationBeforeDagre(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := DefaultLayout(ctx, &d2graph.Graph{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("DefaultLayout error = %v, want context.Canceled", err)
	}
}

func TestDeduplicateRoutePoints(t *testing.T) {
	t.Parallel()
	points := []*geo.Point{
		geo.NewPoint(1, 2),
		geo.NewPoint(1, 2),
		geo.NewPoint(3, 4),
		geo.NewPoint(3, 4),
		geo.NewPoint(1, 2),
	}
	got := deduplicateRoutePoints(points)
	want := []*geo.Point{geo.NewPoint(1, 2), geo.NewPoint(3, 4), geo.NewPoint(1, 2)}
	if len(got) != len(want) {
		t.Fatalf("deduplicated route length = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if !got[i].Equals(want[i]) {
			t.Fatalf("deduplicated route[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestModernSelfLoopRoutesRemainFiniteAndConnected(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("index.d2", strings.NewReader("x -> x\nx -> x"), nil)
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
	for _, edge := range g.Edges {
		if len(edge.Route) < 2 {
			t.Fatalf("%s route has %d points", edge.AbsID(), len(edge.Route))
		}
		for i, point := range edge.Route {
			if math.IsNaN(point.X) || math.IsNaN(point.Y) || math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) {
				t.Fatalf("%s route[%d] is not finite: %v", edge.AbsID(), i, point)
			}
		}
		if !pointOnBoxBorder(edge.Route[0], edge.Src.Box) {
			t.Fatalf("%s route does not start on its source: %v, box %v", edge.AbsID(), edge.Route[0], edge.Src.Box)
		}
		if !pointOnBoxBorder(edge.Route[len(edge.Route)-1], edge.Dst.Box) {
			t.Fatalf("%s route does not end on its destination: %v, box %v", edge.AbsID(), edge.Route[len(edge.Route)-1], edge.Dst.Box)
		}
	}
}

func TestCompoundParallelCycleRemainsFinite(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("index.d2", strings.NewReader("a.b -> c -> a.b <- c"), nil)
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
	if got, want := len(g.Edges), 3; got != want {
		t.Fatalf("edges = %d, want %d", got, want)
	}
	for _, obj := range g.Objects {
		for name, value := range map[string]float64{
			"x": obj.TopLeft.X, "y": obj.TopLeft.Y, "width": obj.Width, "height": obj.Height,
		} {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				t.Fatalf("%s %s is not finite: %v", obj.AbsID(), name, value)
			}
		}
	}
	for _, edge := range g.Edges {
		if len(edge.Route) < 2 {
			t.Fatalf("%s route has %d points", edge.AbsID(), len(edge.Route))
		}
		for i, point := range edge.Route {
			if math.IsNaN(point.X) || math.IsNaN(point.Y) || math.IsInf(point.X, 0) || math.IsInf(point.Y, 0) {
				t.Fatalf("%s route[%d] is not finite: %v", edge.AbsID(), i, point)
			}
		}
		if !pointOnBoxBorder(edge.Route[0], edge.Src.Box) {
			t.Fatalf("%s route does not start on its source: %v, box %v", edge.AbsID(), edge.Route[0], edge.Src.Box)
		}
		if !pointOnBoxBorder(edge.Route[len(edge.Route)-1], edge.Dst.Box) {
			t.Fatalf("%s route does not end on its destination: %v, box %v", edge.AbsID(), edge.Route[len(edge.Route)-1], edge.Dst.Box)
		}
	}
}

func pointOnBoxBorder(point *geo.Point, box *geo.Box) bool {
	const epsilon = 1
	left, right := box.TopLeft.X, box.TopLeft.X+box.Width
	top, bottom := box.TopLeft.Y, box.TopLeft.Y+box.Height
	near := func(a, b float64) bool { return math.Abs(a-b) <= epsilon }
	return ((near(point.X, left) || near(point.X, right)) && point.Y >= top-epsilon && point.Y <= bottom+epsilon) ||
		((near(point.Y, top) || near(point.Y, bottom)) && point.X >= left-epsilon && point.X <= right+epsilon)
}

func TestContainerTopologyMatchesLegacyTraversal(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"chains": `
x: {
  a -> b -> c
  d -> e
}
x -> outside
outside -> x
`,
		"nested": `
x: {
  a: {
    a1 -> a2
  }
  b: {
    b1 -> b2
  }
  c
  a -> b
  b -> c
}
y -> x.a.a1
x.b.b2 -> z
`,
		"cycles-and-parallel": `
x: {
  a -> b
  b -> a
  a -> b
  c -> c
  d
}
x -> y
y -> x
`,
		"container-endpoints": `
x: {
  a: {
    a1 -> a2
  }
  b
  a -> x
  x -> b
}
x -> z
z -> x
`,
	}

	for name, input := range tests {
		name, input := name, input
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("index.d2", strings.NewReader(input), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, container := range g.Objects {
				if len(container.ChildrenArray) == 0 {
					continue
				}
				gotHead, gotTail := getLongestEdgeChainEndpoints(g, container)
				wantHead := legacyLongestEdgeChainHead(g, container)
				wantTail := legacyLongestEdgeChainTail(g, container)
				if gotHead != wantHead || gotTail != wantTail {
					t.Fatalf("%s: endpoints got (%s, %s), want (%s, %s)", container.AbsID(), gotHead.AbsID(), gotTail.AbsID(), wantHead.AbsID(), wantTail.AbsID())
				}
			}
		})
	}
}

func TestCrossRankIndexPreservesIncidentEdgeOrder(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("index.d2", strings.NewReader(`
a: {
  b: {
    c -> d
  }
  e
}
f -> a.b.c
a.e -> f
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	ix := newObjectIndex(g)
	ix.closeOver()
	index := newCrossRankIndex(ix)
	objects := append([]*d2graph.Object{g.Root}, g.Objects...)
	for _, obj := range objects {
		var wantEdges []*d2graph.Edge
		for _, edge := range g.Edges {
			if edge.Src == obj || edge.Dst == obj {
				wantEdges = append(wantEdges, edge)
			}
		}
		k, ok := ix.lookup(obj)
		if !ok {
			t.Fatalf("%s has no index", obj.AbsID())
		}
		gotEdges := index.incident(k)
		if len(gotEdges) != len(wantEdges) {
			t.Fatalf("incident edge count for %s = %d, want %d", obj.AbsID(), len(gotEdges), len(wantEdges))
		}
		for edgeIndex := range wantEdges {
			if g.Edges[gotEdges[edgeIndex]] != wantEdges[edgeIndex] {
				t.Fatalf("incident edge %d for %s is out of order", edgeIndex, obj.AbsID())
			}
		}
	}
}

func legacyLongestEdgeChainHead(g *d2graph.Graph, container *d2graph.Object) *d2graph.Object {
	rank := make(map[*d2graph.Object]int)
	chainLength := make(map[*d2graph.Object]int)

	for _, obj := range container.ChildrenArray {
		isHead := true
		for _, edge := range g.Edges {
			if inContainer(edge.Src, container) != nil && inContainer(edge.Dst, obj) != nil {
				isHead = false
				break
			}
		}
		if !isHead {
			continue
		}
		rank[obj] = 1
		chainLength[obj] = 1
		queue := []*d2graph.Object{obj}
		visited := make(map[*d2graph.Object]struct{})
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			if _, ok := visited[curr]; ok {
				continue
			}
			visited[curr] = struct{}{}
			for _, edge := range g.Edges {
				child := inContainer(edge.Dst, container)
				if child == curr {
					continue
				}
				if child != nil && inContainer(edge.Src, curr) != nil {
					if rank[curr]+1 > rank[child] {
						rank[child] = rank[curr] + 1
						chainLength[obj] = go2.Max(chainLength[obj], rank[child])
					}
					queue = append(queue, child)
				}
			}
		}
	}
	max := int(math.MinInt32)
	for _, obj := range container.ChildrenArray {
		max = go2.Max(max, chainLength[obj])
	}
	var heads []*d2graph.Object
	for _, obj := range container.ChildrenArray {
		if rank[obj] == 1 && chainLength[obj] == max {
			heads = append(heads, obj)
		}
	}
	if len(heads) > 0 {
		return heads[len(heads)/2]
	}
	return container.ChildrenArray[0]
}

func legacyLongestEdgeChainTail(g *d2graph.Graph, container *d2graph.Object) *d2graph.Object {
	rank := make(map[*d2graph.Object]int)
	for _, obj := range container.ChildrenArray {
		isHead := true
		for _, edge := range g.Edges {
			if inContainer(edge.Src, container) != nil && inContainer(edge.Dst, obj) != nil {
				isHead = false
				break
			}
		}
		if !isHead {
			continue
		}
		rank[obj] = 1
		queue := []*d2graph.Object{obj}
		visited := make(map[*d2graph.Object]struct{})
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			if _, ok := visited[curr]; ok {
				continue
			}
			visited[curr] = struct{}{}
			for _, edge := range g.Edges {
				child := inContainer(edge.Dst, container)
				if child == curr {
					continue
				}
				if child != nil && inContainer(edge.Src, curr) != nil {
					rank[child] = go2.Max(rank[child], rank[curr]+1)
					queue = append(queue, child)
				}
			}
		}
	}
	max := int(math.MinInt32)
	for _, obj := range container.ChildrenArray {
		max = go2.Max(max, rank[obj])
	}
	var tails []*d2graph.Object
	for _, obj := range container.ChildrenArray {
		if rank[obj] == max {
			tails = append(tails, obj)
		}
	}
	return tails[len(tails)/2]
}

func TestContainerIsAtLeastAsWideAsItsInsideLabel(t *testing.T) {
	t.Parallel()
	positions := []string{
		"top-left", "top-center", "top-right",
		"bottom-left", "bottom-center", "bottom-right",
	}
	for _, direction := range []string{"down", "right"} {
		for _, position := range positions {
			direction, position := direction, position
			t.Run(direction+"/"+position, func(t *testing.T) {
				t.Parallel()
				script := `direction: ` + direction + `
*.label.near: ` + position + `
a: "Internal Corporate Network" { x }
b: "External Partner Network" { y }
c: "Third Network" { z }
a -> b
a -> c
`
				g, _, err := d2compiler.Compile("index.d2", strings.NewReader(script), nil)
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

				var containers []*d2graph.Object
				for _, obj := range g.Objects {
					if !obj.IsContainer() {
						continue
					}
					containers = append(containers, obj)
					labelWidth := float64(obj.LabelDimensions.Width)
					if min := labelWidth + 2*label.PADDING; obj.Width < min {
						t.Errorf("%s is %v wide, want at least %v for its label", obj.AbsID(), obj.Width, min)
					}
					labelBox := geo.NewBox(obj.GetLabelTopLeft(), labelWidth, float64(obj.LabelDimensions.Height))
					if labelBox.TopLeft.X < obj.TopLeft.X || obj.TopLeft.X+obj.Width < labelBox.TopLeft.X+labelBox.Width ||
						labelBox.TopLeft.Y < obj.TopLeft.Y || obj.TopLeft.Y+obj.Height < labelBox.TopLeft.Y+labelBox.Height {
						t.Errorf("%s label box %v is not inside the container %v", obj.AbsID(), labelBox, obj.Box)
					}
					for _, child := range obj.ChildrenArray {
						if child.TopLeft.X < obj.TopLeft.X || obj.TopLeft.X+obj.Width < child.TopLeft.X+child.Width {
							t.Errorf("%s child %s sticks out of it", obj.AbsID(), child.AbsID())
						}
					}
				}
				for i, a := range containers {
					for _, b := range containers[i+1:] {
						if a.Box.Overlaps(*b.Box) {
							t.Errorf("%s and %s overlap: %v, %v", a.AbsID(), b.AbsID(), a.Box, b.Box)
						}
					}
				}
				for _, edge := range g.Edges {
					if !pointOnBoxBorder(edge.Route[0], edge.Src.Box) {
						t.Errorf("%s route does not start on its source: %v, box %v", edge.AbsID(), edge.Route[0], edge.Src.Box)
					}
					if !pointOnBoxBorder(edge.Route[len(edge.Route)-1], edge.Dst.Box) {
						t.Errorf("%s route does not end on its destination: %v, box %v", edge.AbsID(), edge.Route[len(edge.Route)-1], edge.Dst.Box)
					}
				}
			})
		}
	}
}
