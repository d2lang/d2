package packing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

type cancelAfterErrChecks struct {
	context.Context
	remaining int
}

func (ctx *cancelAfterErrChecks) Err() error {
	if ctx.remaining == 0 {
		return context.Canceled
	}
	ctx.remaining--
	return ctx.Context.Err()
}

func blocksRoutes(ctx context.Context, g *layoutgraph.Graph, packing layoutgraph.Nodes, packed []layoutgraph.Nodes, packedSegments []*geo.Segment) (bool, error) {
	guard, err := limits.NewWorkGuard(ctx, "BinPackRoutes", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, err
	}
	return blocksRoutesWithModeGuarded(g, packing, packed, packedSegments, false, nil, guard)
}

func TestBlocksRoutesMidLoopCancellation(t *testing.T) {
	graph := layoutgraph.NewGraph()
	packing := make(layoutgraph.Nodes, 0, 130)
	for index := 0; index < 130; index++ {
		node := layoutgraph.NewNode(layoutgraph.EntityID(index+1), 10, 10)
		node.TopLeft = geo.NewPoint(float64(index*20), 0)
		graph.AddNodeUnchecked(node)
		packing = append(packing, node)
	}
	packedNode := layoutgraph.NewNode(1_000, 10, 10)
	packedNode.TopLeft = geo.NewPoint(0, 100)

	_, err := blocksRoutes(
		&cancelAfterErrChecks{Context: context.Background(), remaining: 1},
		graph,
		packing,
		[]layoutgraph.Nodes{{packedNode}},
		nil,
	)
	requirePackingCanceledAt(t, err, "BinPackRoutes")
}

// On a large board most parts are far from any one position. Checking each of
// their boxes and wires against the whole moving part used up the work budget.
func TestBlocksRoutesPassesOverFarParts(t *testing.T) {
	g := layoutgraph.NewGraph()
	column := func(x float64) layoutgraph.Nodes {
		var nodes layoutgraph.Nodes
		for i := range 10 {
			n := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 40, 40))
			n.TopLeft = geo.NewPoint(x, float64(i*100))
			if i > 0 {
				g.Connect(nodes[i-1], n)
			}
			nodes = append(nodes, n)
		}
		return nodes
	}
	moving := column(0)
	var packed []layoutgraph.Nodes
	for i := range 20 {
		packed = append(packed, column(float64(1000+i*100)))
	}
	var wires []*geo.Segment
	for _, e := range g.Edges[len(moving)-1:] {
		wires = append(wires, geo.NewSegment(e.From.Center(), e.To.Center()))
	}
	for _, tc := range []struct {
		wireX   float64
		blocked bool
	}{{40 + layoutgraph.NodeGap, true}, {41 + layoutgraph.NodeGap, false}} {
		guard, err := limits.NewWorkGuard(t.Context(), "BinPackRoutes", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		wire := geo.NewSegment(geo.NewPoint(tc.wireX, 0), geo.NewPoint(tc.wireX, 40))
		blocked, err := blocksRoutesWithModeGuarded(g, moving, packed, append(wires, wire), false, nil, guard)
		if err != nil || blocked != tc.blocked {
			t.Errorf("wire at %v: blocked %v, %v", tc.wireX, blocked, err)
		}
		if used, most := guard.Used(), int64(1000); used > most {
			t.Errorf("wire at %v: %d work units, want at most %d", tc.wireX, used, most)
		}
	}
}
