package layoutgraph

import (
	"context"
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestLeafSweepMatchesPlacementRejected(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := rand.New(rand.NewSource(391))
	var checked, blocked int
	for range 150 {
		g, _ := prefilterGraph(r)
		if len(g.Clusters) > 0 || len(g.Sequences) > 0 {
			continue
		}
		txn, err := g.NewRequestTransaction(ctx, TransactionOptions{IgnoreContainerEscape: true})
		if err != nil {
			continue
		}
		for _, n := range g.Nodes {
			sweep, ok := txn.PrepareLeafSweep(n)
			if !ok {
				continue
			}
			points := []geo.Point{*n.TopLeft, {X: math.NaN()}, {Y: math.Inf(1)}}
			for range 10 {
				other := g.Nodes[r.Intn(len(g.Nodes))]
				if other.TopLeft != nil {
					points = append(points, geo.Point{X: other.TopLeft.X + float64(r.Intn(200)-100), Y: other.TopLeft.Y + .25})
				}
			}
			got := make([]bool, len(points))
			for i, at := range points {
				got[i] = sweep.Rejects(at)
			}
			for i, at := range points {
				want := txn.PlacementRejected([]*Node{n}, []geo.Point{at})
				if got[i] != want {
					t.Fatalf("node %d at %v, sweep rejected %v, reference %v", n.ID, at, got[i], want)
				}
				checked++
				if want {
					blocked++
				}
			}
		}
		txn.Release()
	}
	if checked < 5000 || blocked < 100 {
		t.Fatalf("checked %d positions, only %d rejections", checked, blocked)
	}
}

func TestLeafSweepSynchronizesIndependentVessel(t *testing.T) {
	ctx := context.Background()
	g := NewGraph()
	leaf := NewNode(1, 20, 20)
	leaf.TopLeft = geo.NewPoint(-500, 0)
	vessel := NewNode(2, 20, 20)
	vessel.TopLeft = geo.NewPoint(0, 0)
	vessel.isClusterVessel = true
	g.AddNewNodeToContainer(nil, leaf)
	g.AddNewNodeToContainer(nil, vessel)
	c := &Cluster{Graph: g, Vessel: vessel, Nodes: []*Node{NewNode(3, 150, 40), NewNode(4, 150, 40)}, Arrangement: Row, DesiredArrangement: Row, Padding: 10}
	g.Clusters[vessel] = c
	for _, m := range c.Nodes {
		m.Cluster = c
		m.Graph = g
		m.TopLeft = geo.NewPoint(0, 0)
	}
	txn, err := g.NewRequestTransaction(ctx, TransactionOptions{IgnoreContainerEscape: true})
	if err != nil {
		t.Fatal(err)
	}
	defer txn.Release()
	if _, ok := txn.PrepareLeafSweep(vessel); ok {
		t.Fatal("accepted a vessel as an independent mover")
	}
	sweep, ok := txn.PrepareLeafSweep(leaf)
	if !ok || vessel.Width != 310 {
		t.Fatalf("sweep available %v, synchronized width %v", ok, vessel.Width)
	}
	if !sweep.Rejects(geo.Point{X: 200}) || sweep.Rejects(geo.Point{X: 800}) {
		t.Fatal("expected rejection inside the resized vessel only")
	}
	txn.Rollback()
	if vessel.Width != 20 || c.Nodes[1].TopLeft.X != 0 {
		t.Fatal("failed to restore pre-sweep geometry")
	}
	txn.AddOp(func() error { leaf.Translate(700, 0); return nil })
	if err := txn.Commit(ctx); !IsCandidateRejection(err) {
		t.Fatalf("commit inside the resized vessel returned %v", err)
	}
}
