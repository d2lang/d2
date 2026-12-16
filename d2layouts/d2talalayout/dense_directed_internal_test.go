package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func buildFlatDirectedLayoutGraph(n int, pairs [][2]int) (*d2graph.Graph, *layoutgraph.Graph) {
	src := d2graph.NewGraph()
	src.Root = &d2graph.Object{Graph: src}
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	nodes := make([]*layoutgraph.Node, n)
	for i := 0; i < n; i++ {
		nodes[i] = layoutgraph.NewNode(layoutgraph.EntityID(i+1), 80, 50)
		g.AddNewNodeToContainer(nil, nodes[i])
	}
	for _, p := range pairs {
		e := g.Connect(nodes[p[0]], nodes[p[1]])
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	return src, g
}

func TestDenseFallbackSelectsOrthoForSparseAndSplineForDense(t *testing.T) {
	// Giant sparse chain with 100 nodes, 110 edges (Cyc=11, E/N=1.10):
	// must NOT trigger proactively, and on OVG fallback must choose DenseRouteOrtho.
	var sparsePairs [][2]int
	for i := 0; i < 99; i++ {
		sparsePairs = append(sparsePairs, [2]int{i, i + 1})
	}
	for i := 0; i < 11; i++ {
		sparsePairs = append(sparsePairs, [2]int{i * 8, i*8 + 2})
	}
	srcSparse, gSparse := buildFlatDirectedLayoutGraph(100, sparsePairs)
	if _, ok := eligibleForDenseDirected(srcSparse, gSparse, false); ok {
		t.Fatal("sparse 100n/110e graph should not trigger proactive dense spline")
	}
	style, ok := eligibleForDenseDirected(srcSparse, gSparse, true)
	if !ok || style != hierarchy.DenseRouteOrtho {
		t.Fatalf("sparse fallback = (%v, %v), want (DenseRouteOrtho, true)", style, ok)
	}

	// Dense 60-node, 110-edge component (Cyc=51, E/N=1.83):
	// triggers proactively with DenseRouteSpline AND selects DenseRouteSpline on fallback.
	var densePairs [][2]int
	for r := 0; r < 9; r++ {
		for c := 0; c < 6; c++ {
			u := r*6 + c
			densePairs = append(densePairs, [2]int{u, (r+1)*6 + c}, [2]int{u, (r+1)*6 + (c+1)%6})
		}
	}
	srcDense, gDense := buildFlatDirectedLayoutGraph(60, densePairs)
	if style, ok := eligibleForDenseDirected(srcDense, gDense, false); !ok || style != hierarchy.DenseRouteSpline {
		t.Fatalf("dense proactive = (%v, %v), want (DenseRouteSpline, true)", style, ok)
	}
	if style, ok := eligibleForDenseDirected(srcDense, gDense, true); !ok || style != hierarchy.DenseRouteSpline {
		t.Fatalf("dense fallback = (%v, %v), want (DenseRouteSpline, true)", style, ok)
	}

	// Dense placement ranks every scope, including its orthogonal-route
	// fallback. Neither path may override explicit ordinary placement.
	frame := &d2graph.Object{Graph: srcDense, Parent: srcDense.Root}
	srcDense.Objects = []*d2graph.Object{frame}
	for _, scope := range []*d2graph.Object{srcDense.Root, frame} {
		scope.Layout = &d2graph.Scalar{Value: d2target.LayoutOrthogonal}
		for _, fallback := range []bool{false, true} {
			if _, ok := eligibleForDenseDirected(srcDense, gDense, fallback); ok {
				t.Fatalf("dense layout overrode layout: orthogonal (fallback %v)", fallback)
			}
		}
		scope.Layout = nil
	}

	// Planar 1 -> 68 -> 1 diamond fan (70 nodes, 136 edges, Cyc=67, E/N=1.94,
	// but only 2 nodes have degree >= 3): must NOT trigger proactive dense spline!
	var diamondPairs [][2]int
	for i := 1; i <= 68; i++ {
		diamondPairs = append(diamondPairs, [2]int{0, i}, [2]int{i, 69})
	}
	srcDiamond, gDiamond := buildFlatDirectedLayoutGraph(70, diamondPairs)
	if _, ok := eligibleForDenseDirected(srcDiamond, gDiamond, false); ok {
		t.Fatal("planar 1->68->1 diamond fan should not trigger proactive dense spline")
	}
}
