package placementcost

import (
	"context"
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func obstacleFixture(count int) *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	for i := range count {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 40+float64(i%3), 30+float64(i%5))
		n.TopLeft = geo.NewPoint(float64(i%10-5)*70.5, float64(i/10-6)*65.75)
		g.AddNewNodeToContainer(nil, n)
	}
	for i, n := range g.Nodes {
		g.Connect(n, g.Nodes[(i+7)%count])
		g.Connect(n, g.Nodes[(i+23)%count])
	}
	g.ComputeCellSize()
	return g
}

func TestObstacleIndexDoesNotSkipContact(t *testing.T) {
	g := obstacleFixture(128)
	// Include a point, a reversed box, and a very small gap.
	g.Nodes[1].Width, g.Nodes[1].Height = 0, 0
	g.Nodes[62].Height = -10
	g.Nodes[64].TopLeft.X = math.Nextafter(g.Nodes[63].TopLeft.X+g.Nodes[63].Width, math.Inf(1))
	index := indexObstacles(g)
	if index == nil {
		t.Fatal("missing root index")
	}
	defer index.release()
	for _, n := range g.Nodes {
		b := scoringNodeBounds(n)
		for _, bounds := range []obstructionBounds{
			b, {left: b.right, right: b.right, top: b.bottom, bottom: b.bottom, usable: true},
			b.including(scoringNodeBounds(g.Nodes[63])),
		} {
			candidates := index.query(bounds)
			last := -1
			for i, other := range g.Nodes {
				if bounds.excludes(other) {
					continue
				}
				for last < i {
					last = candidates.next()
					if last < 0 {
						t.Fatalf("missed %d for %+v", i, bounds)
					}
				}
				if last != i {
					t.Fatalf("skipped %d for %+v", i, bounds)
				}
			}
		}
	}
}

func TestIndexedEdgeLengthMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewSource(190))
	opts := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true, EnforceMinimumGap: true}
	for _, size := range []int{31, 32, 63, 64, 65, 127, 128, 129} {
		g := obstacleFixture(size)
		g.Edges[0].ToAnchor = layoutgraph.NestedAnchor{Valid: true, X: 4, Y: 2, Width: 12, Height: 8}
		for range 5 {
			n := g.Nodes[rng.Intn(size)]
			n.TopLeft = geo.NewPoint(rng.Float64()*900-450, rng.Float64()*750-375)
			g.ResetPlacementCosts()
			got, err := EdgeLength(t.Context(), g, opts)
			if err != nil {
				t.Fatal(err)
			}
			want, _ := plainEdgeLength(t, g, opts)
			if math.Float64bits(got) != math.Float64bits(want) {
				t.Fatalf("%d nodes: got %.17g, want %.17g", size, got, want)
			}
		}
	}
}

func TestSweepProjectionMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewSource(17))
	opts := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
	for _, size := range []int{16, 64, 65} {
		g := obstacleFixture(size)
		m := g.Nodes[0]
		for _, n := range g.Nodes[1:] {
			g.Connect(m, n)
		}
		g.Edges[0].ToAnchor = layoutgraph.NestedAnchor{Valid: true, X: 5, Y: 6, Width: 10, Height: 11}
		g.ComputeCellSize()
		scorer := NewNodeEdgeLengthSweepScorer(m, opts)
		for i := range 80 {
			x, y := rng.Float64()*1300-650, rng.Float64()*1300-650
			if i%3 == 0 {
				n := g.Nodes[1+i%(size-1)]
				x = n.TopLeft.X - m.Width/2
				y = n.TopLeft.Y + n.Height - m.Height/2
			}
			m.TopLeft = geo.NewPoint(x, y)
			got, err := scorer.Score(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			want, err := NodeEdgeLength(context.Background(), m, opts)
			if err != nil || math.Float64bits(got) != math.Float64bits(want) {
				t.Fatalf("%d nodes, step %d: got %.17g, want %.17g (%v)", size, i, got, want, err)
			}
		}
		if used := scorer.scratch.projection.ready != 0; used != (size <= 64) {
			t.Fatalf("%d nodes: used projection = %v", size, used)
		}
		scorer.Close()
	}
}

func BenchmarkObstacleIndex(b *testing.B) {
	g := obstacleFixture(120)
	opts := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
	for _, name := range []string{"scan", "indexed"} {
		b.Run(name, func(b *testing.B) {
			ctx := b.Context()
			p := newScoringPoll(ctx)
			b.ReportAllocs()
			for b.Loop() {
				if name == "indexed" {
					p.roots = indexObstacles(g)
				}
				_, err := sumNodeEdgeLengthsInline(ctx, &p, g, opts, false)
				if p.roots != nil {
					p.roots.release()
					p.roots = nil
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
