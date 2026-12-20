package placement

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
)

// Inside a tight-gap trial a plain pair lands on the smallest gap instead of
// the fixed target.
func TestGapNormalizationTightGapTrial(t *testing.T) {
	ctx := WithTightGaps(withTestLogger(context.Background(), t))
	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 10, 10)
	a.TopLeft = geo.NewPoint(0, 0)

	b := layoutgraph.NewNode(2, 10, 10)
	b.TopLeft = geo.NewPoint(1000, 0)

	graph.AddNode(a)
	graph.AddNode(b)
	graph.Connect(a, b)

	txn := mustNewTransaction(t, graph, layoutgraph.TransactionOptions{AffectContainers: true})
	_, _ = gapNormalization(ctx, layoutgraph.Nodes(graph.Nodes), txn, graph, gapNormalizationOptions{
		axis:      horizontalAxis,
		direction: forwardDirection,
	})

	assert.Equal(t, a.TopLeft.X+a.Width+smallestIdealGap, b.TopLeft.X)
}

func TestGapTargets(t *testing.T) {
	fixed := []float64{placementcost.IdealGapSize}
	ladder := []float64{60, 80, 100, 120, 140, placementcost.IdealGapSize}
	trial := WithTightGaps(context.Background())
	text := &layoutgraph.Label{Text: "reads", Width: 40, Height: 20}

	// a and b are 10 wide, joined by one connection and separated along x.
	// setup may change the graph and returns the nodes the move would translate
	// when they are more than b alone.
	tests := []struct {
		name  string
		ctx   context.Context
		gap   float64
		setup func(g *layoutgraph.Graph, a, b *layoutgraph.Node, edge *layoutgraph.Edge) []*layoutgraph.Node
		want  []float64
	}{
		{name: "outside a trial", ctx: context.Background(), gap: 290, want: fixed},
		{name: "plain pair", ctx: trial, gap: 290, want: ladder},
		{name: "pair inside the fixed target", ctx: trial, gap: 100, want: []float64{60, 80, placementcost.IdealGapSize}},
		{name: "pair at the smallest gap", ctx: trial, gap: 60, want: fixed},
		{name: "labelled connection", ctx: trial, gap: 290, want: fixed,
			setup: func(_ *layoutgraph.Graph, _, _ *layoutgraph.Node, edge *layoutgraph.Edge) []*layoutgraph.Node {
				edge.Label = text
				return nil
			}},
		{name: "arrowhead label", ctx: trial, gap: 290, want: fixed,
			setup: func(_ *layoutgraph.Graph, _, _ *layoutgraph.Node, edge *layoutgraph.Edge) []*layoutgraph.Node {
				edge.TargetArrowheadLabel = text
				return nil
			}},
		{name: "connection that needs room", ctx: trial, gap: 290, want: []float64{100, 120, 140, placementcost.IdealGapSize},
			setup: func(_ *layoutgraph.Graph, _, _ *layoutgraph.Node, edge *layoutgraph.Edge) []*layoutgraph.Node {
				edge.MinWidth = 90
				return nil
			}},
		{name: "declared direction, pair inside the fixed target", ctx: trial, gap: 100, want: fixed,
			setup: func(g *layoutgraph.Graph, _, _ *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				g.Directions = map[*layoutgraph.Node]geo.Orientation{nil: geo.Bottom}
				return nil
			}},
		{name: "declared direction, pair beyond the fixed target", ctx: trial, gap: 290, want: ladder,
			setup: func(g *layoutgraph.Graph, _, _ *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				g.Directions = map[*layoutgraph.Node]geo.Orientation{nil: geo.Bottom}
				return nil
			}},
		{name: "near", ctx: trial, gap: 290, want: fixed,
			setup: func(_ *layoutgraph.Graph, a, b *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				a.Nears = map[*layoutgraph.Node]struct{}{b: {}}
				return nil
			}},
		{name: "outside label wider than its node", ctx: trial, gap: 290, want: fixed,
			setup: func(_ *layoutgraph.Graph, _, b *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				b.Label = &layoutgraph.Label{Text: "wide", Position: label.OutsideTopCenter, Width: 40, Height: 10}
				return nil
			}},
		{name: "outside label within its node", ctx: trial, gap: 290, want: ladder,
			setup: func(_ *layoutgraph.Graph, _, b *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				b.Label = &layoutgraph.Label{Text: "w", Position: label.OutsideTopCenter, Width: 6, Height: 10}
				return nil
			}},
		{name: "move that splits a row", ctx: trial, gap: 290, want: fixed,
			setup: func(g *layoutgraph.Graph, a, b *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				addRowSibling(g, a, b)
				return nil
			}},
		{name: "move that takes the row along", ctx: trial, gap: 290, want: ladder,
			setup: func(g *layoutgraph.Graph, a, b *layoutgraph.Node, _ *layoutgraph.Edge) []*layoutgraph.Node {
				return []*layoutgraph.Node{b, addRowSibling(g, a, b)}
			}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := layoutgraph.NewNode(1, 10, 10)
			a.TopLeft = geo.NewPoint(0, 0)
			b := layoutgraph.NewNode(2, 10, 10)
			b.TopLeft = geo.NewPoint(10+test.gap, 0)
			g.AddNode(a)
			g.AddNode(b)
			edge := g.Connect(a, b)
			moved := []*layoutgraph.Node{b}
			if test.setup != nil {
				if more := test.setup(g, a, b, edge); more != nil {
					moved = more
				}
			}
			assert.Equal(t, test.want, gapTargets(test.ctx, g, a, b, moved, test.gap, true))

			// The unmodified placement keeps its fixed target while predicting
			// exactly whether the real tight-gap trial would offer another.
			probe := TightGapProbe{}
			watched := WithTightGapProbe(context.Background(), &probe)
			actual := gapTargets(trial, g, a, b, moved, test.gap, true)
			assert.Equal(t, fixed, gapTargets(watched, g, a, b, moved, test.gap, true))
			assert.Equal(t, len(actual) > 1, probe.CanDiffer)
			if probe.CanDiffer {
				gapTargets(watched, g, a, b, moved, 0, true)
				assert.True(t, probe.CanDiffer)
			}
			nested := TightGapProbe{}
			assert.Equal(t, actual, gapTargets(WithTightGapProbe(trial, &nested), g, a, b, moved, test.gap, true))
			assert.True(t, nested.CanDiffer)
		})
	}
}

// addRowSibling gives hub a second neighbor lined up with first across the
// axis the gap is measured on.
func addRowSibling(g *layoutgraph.Graph, hub, first *layoutgraph.Node) *layoutgraph.Node {
	sibling := layoutgraph.NewNode(3, 10, 10)
	sibling.TopLeft = geo.NewPoint(first.TopLeft.X, first.TopLeft.Y+100)
	g.AddNode(sibling)
	g.Connect(hub, sibling)
	return sibling
}
