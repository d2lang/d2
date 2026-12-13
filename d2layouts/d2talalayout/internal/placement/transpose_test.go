package placement

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestTransposeRejectsDiagonalSecondNeighbor(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 10
	center := layoutgraph.NewNode(1, 10, 10)
	center.TopLeft = geo.NewPoint(0, 0)
	orthogonal := layoutgraph.NewNode(2, 10, 10)
	orthogonal.TopLeft = geo.NewPoint(30, 0)
	diagonal := layoutgraph.NewNode(3, 10, 10)
	diagonal.TopLeft = geo.NewPoint(30, 30)
	other := layoutgraph.NewNode(4, 10, 10)
	other.TopLeft = geo.NewPoint(0, 30)
	for _, n := range []*layoutgraph.Node{center, orthogonal, diagonal, other} {
		g.AddNewNodeToContainer(nil, n)
	}
	// Edge order matters for the regression: the typo checked orthogonal twice
	// and never checked the second, diagonal neighbor.
	g.Connect(center, orthogonal)
	g.Connect(center, diagonal)
	g.Connect(orthogonal, other)

	if !center.Orientation(diagonal).IsDiagonal() {
		t.Fatal("test setup requires a diagonal second neighbor")
	}
	changed, err := transpose(context.Background(), g, center, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("transpose accepted a diagonal neighbor")
	}
	if center.TopLeft.X != 0 || center.TopLeft.Y != 0 {
		t.Fatalf("center moved to %v, want (0, 0)", center.TopLeft)
	}
}

// Repeat the same topology at different positions and sizes. Compare with
// recomputing both walks and trying all rotations under a transaction.
func TestTransposeBranchMatchesFullSearch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := rand.New(rand.NewSource(17))
	abductions := []*layoutgraph.EdgeAbduction{}
	var accepted, blocked, reused int
	for trial := range 160 {
		count := 4 + r.Intn(9)
		build := func() *layoutgraph.Graph {
			g := layoutgraph.NewGraph()
			g.CellSize = 10
			for i := range count {
				n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 50, 30)
				n.TopLeft = geo.NewPoint(float64(i*200), 0)
				g.AddNewNodeToContainer(nil, n)
				if i > 0 && i < 5 {
					g.Connect(g.Nodes[i-1], n)
				}
			}
			if trial%4 == 0 {
				g.Connect(g.Nodes[0], g.Nodes[3])
			}
			return g
		}
		g, reference := build(), build()
		optim := &sizedOptimizer{g: g}
		index := 1
		if trial%4 == 1 {
			index = 0
		}
		n := g.Nodes[index]
		for pass := range 6 {
			for i, m := range g.Nodes {
				// Both directions, diagonal neighbors, dimensional ties, blocked
				// destinations, unrelated boxes and existing overlaps.
				p := geo.Point{X: float64(r.Intn(7)-3) * 170, Y: float64(r.Intn(7)-3) * 170}
				if pass != 1 && i <= 2 {
					p.X, p.Y = float64(i-1)*200, 0
					if i == 2 && pass%2 == 0 {
						p.X, p.Y = 0, 200
					}
				}
				m.Width = float64(30 + r.Intn(8)*10)
				m.Height = float64(20 + r.Intn(4)*10)
				*m.TopLeft = p
				other := reference.Nodes[i]
				other.Width, other.Height = m.Width, m.Height
				*other.TopLeft = p
			}
			g.ResetTurnCost()
			reference.ResetTurnCost()
			if pass != 1 {
				g.TurnCost()
				reference.TurnCost()
			}
			branch := optim.transposeBranch(ctx, n)
			if branch == nil {
				t.Fatal("missing branch")
			}
			if branch.blocked {
				blocked++
			}
			if branch.pivot != nil {
				reused++
			}
			want, err := transpose(ctx, reference, reference.Nodes[index], abductions)
			if err != nil {
				t.Fatal(err)
			}
			got, err := transposeWithBranch(ctx, g, n, abductions, branch)
			if err != nil || got != want || g.RoutingCosts() != reference.RoutingCosts() {
				t.Fatalf("trial %d pass %d changed %v (want %v), costs %+v (want %+v), err %v", trial, pass, got, want, g.RoutingCosts(), reference.RoutingCosts(), err)
			}
			if got {
				accepted++
			}
			for i, m := range g.Nodes {
				if *m.TopLeft != *reference.Nodes[i].TopLeft {
					t.Fatalf("trial %d pass %d node %d moved to %v, want %v", trial, pass, i, m.TopLeft, reference.Nodes[i].TopLeft)
				}
			}
		}
	}
	if accepted == 0 || blocked == 0 || reused == 0 {
		t.Fatalf("accepted %d, blocked %d, reused %d", accepted, blocked, reused)
	}
}

func TestTransposeProjection(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 10
	add := func(x, y float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 40, 40)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	pivot, moved, stationary := add(0, 0), add(200, 0), add(0, 200)
	g.Connect(pivot, moved)
	b := &transposeBranch{pivot: pivot, nodes: []*layoutgraph.Node{moved}, gap: g.MaxSafeDelta()}
	var p rotationProjection
	if p.prepare(g, moved, b) {
		t.Fatal("projection must not initialize a lazy turn cost")
	}
	g.TurnCost()
	if !p.prepare(g, moved, b) || !p.flat {
		t.Fatal("expected a local projection")
	}
	first := *moved.TopLeft
	if mask := p.unblocked(g, b); mask != 0b110 {
		t.Fatalf("collision mask %03b, want 110", mask)
	}
	// A collision between two moving leaves is left to the transaction.
	b.nodes = append(b.nodes, stationary)
	if mask := p.unblocked(g, b); mask != allRotations {
		t.Fatalf("rejected a moving sibling: %03b", mask)
	}
	b.nodes = b.nodes[:1]
	if mask := p.improving(b.nodes, allRotations, func() (float64, error) { return moved.TopLeft.Y, nil }, 0); mask != 0b100 {
		t.Fatalf("improvement mask %03b, want 100", mask)
	}
	if *moved.TopLeft != first {
		t.Fatalf("projected coordinates leaked: %v", moved.TopLeft)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected score panic")
			}
		}()
		p.improving(b.nodes, allRotations, func() (float64, error) { panic("score") }, 0)
	}()
	if *moved.TopLeft != first {
		t.Fatal("failed score changed the graph")
	}
}
