package placementcost

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func crossingFixture(n int) *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	for i := range 48 {
		v := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 41, 39)
		v.TopLeft = geo.NewPoint(float64(i%8)*110, float64(i/8)*90)
		g.AddNewNodeToContainer(nil, v)
	}
	for i := range n {
		a := i % len(g.Nodes)
		b := (a + 1 + (i/len(g.Nodes)*13+a*7)%(len(g.Nodes)-1)) % len(g.Nodes)
		g.Connect(g.Nodes[a], g.Nodes[b])
	}
	g.ComputeCellSize()
	return g
}

func TestEdgeLengthPass(t *testing.T) {
	g := crossingFixture(192)
	ctx := t.Context()
	pass := EdgeLengthPass{Options: EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}}
	rng := rand.New(rand.NewSource(42))
	check := func() {
		t.Helper()
		got, err := graphEdgeCrossings(ctx, g, &pass)
		if err != nil {
			t.Fatal(err)
		}
		want, err := GraphEdgeCrossings(ctx, g)
		if err != nil || got != want {
			t.Fatalf("crossings = %d, want %d, err %v", got, want, err)
		}
	}
	check()
	if len(pass.previous) != 192 {
		t.Fatal("did not record crossings")
	}
	for trial := range 60 {
		dx, dy := float64(rng.Intn(11)-5)/4, float64(rng.Intn(9)-4)/2
		for _, v := range g.Nodes {
			v.TopLeft.X += dx
			v.TopLeft.Y += dy
		}
		v := g.Nodes[rng.Intn(len(g.Nodes))]
		saved := *v.TopLeft
		if trial%3 != 0 {
			v.TopLeft.X += float64(30 + rng.Intn(500))
		}
		if trial%5 == 0 {
			v.TopLeft.Y += 0.1
		}
		got, err := pass.Score(ctx, g)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := plainEdgeLength(t, g, pass.Options)
		if math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("trial %d: score = %g, want %g", trial, got, want)
		}
		check()
		*v.TopLeft = saved
		check()
	}
	g.Edges[0], g.Edges[97] = g.Edges[97], g.Edges[0]
	check()
	g.Edges[1].FromAnchor = layoutgraph.NestedAnchor{Valid: true, X: 19, Y: 172}
	check()
	g.Edges[3].IsInvisible = true
	check()
	g.Edges[3].IsInvisible = false
	check()
}

func TestCrossingPassRoundedDisplacement(t *testing.T) {
	// A vertical segment starts just beyond the end of a horizontal one.
	// Adding the shift loses that gap, even though all measured deltas match.
	g := crossingFixture(128)
	scopes := make([]*layoutgraph.Node, len(g.Edges))
	points := make([]edgeCenters, len(g.Edges))
	for i := range points {
		y := float64(10 + i)
		points[i] = edgeCenters{from: geo.Point{X: 0, Y: y}, to: geo.Point{X: 1, Y: y}, minX: 0, maxX: 1, minY: y, maxY: y}
	}
	points[0] = edgeCenters{from: geo.Point{}, to: geo.Point{X: 1}, maxX: 1}
	x := 1 + math.Ldexp(1, -40)
	points[2] = edgeCenters{from: geo.Point{X: x, Y: -1}, to: geo.Point{X: x, Y: 1}, minX: x, maxX: x, minY: -1, maxY: 1}
	var pass EdgeLengthPass
	p := newScoringPoll(t.Context())
	if got, err := pass.count(&p, g.Edges, scopes, points); err != nil || got != 0 {
		t.Fatalf("before: got %d, err %v", got, err)
	}
	for i := range points {
		s := &points[i]
		s.from.X += 1 << 27
		s.to.X += 1 << 27
		s.minX, s.maxX = s.from.X, s.to.X
	}
	if got, err := pass.count(&p, g.Edges, scopes, points); err != nil || got != 1 {
		t.Fatalf("after: got %d, err %v", got, err)
	}
}

func TestCrossingPassCancellation(t *testing.T) {
	g := crossingFixture(160)
	scopes := make([]*layoutgraph.Node, len(g.Edges))
	points := make([]edgeCenters, len(g.Edges))
	for i, e := range g.Edges {
		points[i] = edgeEndpointCenters(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := newScoringPoll(ctx)
	p.pending = scoringSampleInterval - 2
	var pass EdgeLengthPass
	if _, err := pass.count(&p, g.Edges, scopes, points); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if pass.previous != nil {
		t.Fatal("retained a partial count")
	}
	got, err := graphEdgeCrossings(t.Context(), g, &pass)
	if err != nil {
		t.Fatal(err)
	}
	want, err := GraphEdgeCrossings(t.Context(), g)
	if err != nil || got != want {
		t.Fatalf("retry: got %d, want %d, err %v", got, want, err)
	}
}

func BenchmarkCrossingPass(b *testing.B) {
	for _, mode := range []string{"full", "pass"} {
		b.Run(mode, func(b *testing.B) {
			g := crossingFixture(220)
			var pass *EdgeLengthPass
			if mode == "pass" {
				pass = &EdgeLengthPass{}
			}
			ctx := b.Context()
			shift := 20.0
			b.ReportAllocs()
			for b.Loop() {
				for _, v := range g.Nodes[1:] {
					v.TopLeft.X += shift
				}
				if _, err := graphEdgeCrossings(ctx, g, pass); err != nil {
					b.Fatal(err)
				}
				shift = -shift
			}
		})
	}
}
