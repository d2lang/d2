package grouping

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func buildPeerClusterGraph(peerCount int) (
	*layoutgraph.Graph,
	*layoutgraph.Node,
	[]*layoutgraph.Node,
	[]*layoutgraph.Node,
	[]*layoutgraph.Edge,
) {
	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 0, 0)
	g.AddNewNodeToContainer(nil, container)

	inner := make([]*layoutgraph.Node, 3)
	for i := range inner {
		n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 60, 60)
		g.AddNewNodeToContainer(container, n)
		inner[i] = n
	}

	outer := make([]*layoutgraph.Node, peerCount)
	for i := range outer {
		n := layoutgraph.NewNode(layoutgraph.EntityID(20+i), 60, 60)
		g.AddNewNodeToContainer(nil, n)
		outer[i] = n
	}

	var edges []*layoutgraph.Edge
	for _, o := range outer {
		for _, in := range inner {
			e := g.Connect(o, in)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			edges = append(edges, e)
		}
	}
	return g, container, outer, inner, edges
}

func TestAddClustersGroupsThreePeersFacingClusterAndMaintainsAbductions(t *testing.T) {
	t.Run("three outer peers facing an inner cluster form a second cluster", func(t *testing.T) {
		g, container, outer, inner, edges := buildPeerClusterGraph(3)
		addTestClusters(t, g)

		if len(g.Clusters) != 2 {
			t.Fatalf("got %d clusters, want 2 (inner {b,c,d} and outer {x,y,z})", len(g.Clusters))
		}
		innerCluster := inner[0].Cluster
		outerCluster := outer[0].Cluster
		if innerCluster == nil || outerCluster == nil {
			t.Fatalf("expected both peer groups clustered: inner=%v outer=%v", innerCluster, outerCluster)
		}
		if innerCluster == outerCluster {
			t.Fatalf("expected two distinct clusters")
		}
		if innerCluster.Container != container || outerCluster.Container != nil {
			t.Fatalf("unexpected cluster containers: inner=%v outer=%v", innerCluster.Container, outerCluster.Container)
		}
		if len(innerCluster.Nodes) != 3 || len(outerCluster.Nodes) != 3 {
			t.Fatalf("unexpected cluster sizes: inner=%d outer=%d", len(innerCluster.Nodes), len(outerCluster.Nodes))
		}

		// Peer cluster abductions must stay synchronized to the second cluster's vessel.
		for _, abd := range innerCluster.EdgeAbductions {
			if abd.CurrentFrom != outerCluster.Vessel || abd.CurrentTo != innerCluster.Vessel {
				t.Fatalf("inner abduction not updated to outer vessel: got %v -> %v, want %v -> %v",
					abd.CurrentFrom, abd.CurrentTo, outerCluster.Vessel, innerCluster.Vessel)
			}
		}
		for _, abd := range outerCluster.EdgeAbductions {
			if abd.CurrentFrom != outerCluster.Vessel || abd.CurrentTo != innerCluster.Vessel {
				t.Fatalf("outer abduction mismatch: got %v -> %v, want %v -> %v",
					abd.CurrentFrom, abd.CurrentTo, outerCluster.Vessel, innerCluster.Vessel)
			}
		}
		for _, e := range edges {
			if e.From != outerCluster.Vessel || e.To != innerCluster.Vessel {
				t.Fatalf("abducted edge %v has endpoints %v -> %v, want %v -> %v",
					e, e.From, e.To, outerCluster.Vessel, innerCluster.Vessel)
			}
		}

		// Cleanup restores every edge back to original outer -> inner leaves and
		// rewrites peer-cluster vessel refs back to live endpoints while keeping
		// each cluster's own vessel ref intact.
		innerCluster.Vessel.TopLeft = geo.NewPoint(0, 100)
		outerCluster.Vessel.TopLeft = geo.NewPoint(0, 0)
		Cleanup(g)
		for i, e := range edges {
			wantFrom := outer[i/3]
			wantTo := inner[i%3]
			if e.From != wantFrom || e.To != wantTo {
				t.Fatalf("after Cleanup edge %d has %v -> %v, want %v -> %v", i, e.From, e.To, wantFrom, wantTo)
			}
		}
		for _, abd := range innerCluster.EdgeAbductions {
			if abd.CurrentTo != innerCluster.Vessel {
				t.Fatalf("expected inner cluster own vessel ref preserved, got %v", abd.CurrentTo)
			}
			if abd.CurrentFrom != abd.Edge.From {
				t.Fatalf("expected inner cluster peer CurrentFrom rewritten to live leaf %v, got %v", abd.Edge.From, abd.CurrentFrom)
			}
		}
		for _, abd := range outerCluster.EdgeAbductions {
			if abd.CurrentFrom != outerCluster.Vessel {
				t.Fatalf("expected outer cluster own vessel ref preserved, got %v", abd.CurrentFrom)
			}
			if abd.CurrentTo != abd.Edge.To {
				t.Fatalf("expected outer cluster peer CurrentTo rewritten to live leaf %v, got %v", abd.Edge.To, abd.CurrentTo)
			}
		}

		// Selectively deleting one cluster after Cleanup must leave the surviving
		// cluster cleanly cloneable (no dangling pointer to the deleted vessel).
		delete(g.Clusters, outerCluster.Vessel)
		outerCluster.Vessel.UnmarkClusterVessel()
		if _, err := layoutgraph.Clone(context.Background(), g); err != nil {
			t.Fatalf("layoutgraph.Clone failed after selective cluster removal: %v", err)
		}
	})

	t.Run("reversed direction inner -> outer updates CurrentTo via peer abduction sync", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		container := layoutgraph.NewNode(1, 0, 0)
		g.AddNewNodeToContainer(nil, container)
		inner := []*layoutgraph.Node{
			layoutgraph.NewNode(10, 60, 60),
			layoutgraph.NewNode(11, 60, 60),
			layoutgraph.NewNode(12, 60, 60),
		}
		for _, n := range inner {
			g.AddNewNodeToContainer(container, n)
		}
		outer := []*layoutgraph.Node{
			layoutgraph.NewNode(20, 60, 60),
			layoutgraph.NewNode(21, 60, 60),
			layoutgraph.NewNode(22, 60, 60),
		}
		for _, n := range outer {
			g.AddNewNodeToContainer(nil, n)
		}
		for _, in := range inner {
			for _, o := range outer {
				e := g.Connect(in, o)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
			}
		}
		addTestClusters(t, g)
		if len(g.Clusters) != 2 {
			t.Fatalf("got %d clusters, want 2", len(g.Clusters))
		}
		innerCluster := inner[0].Cluster
		outerCluster := outer[0].Cluster
		for _, abd := range innerCluster.EdgeAbductions {
			if abd.CurrentFrom != innerCluster.Vessel || abd.CurrentTo != outerCluster.Vessel {
				t.Fatalf("reversed inner abduction CurrentTo not updated: got %v -> %v, want %v -> %v",
					abd.CurrentFrom, abd.CurrentTo, innerCluster.Vessel, outerCluster.Vessel)
			}
		}
	})

	t.Run("same-container peer clusters both form and clean up cleanly", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		left := []*layoutgraph.Node{
			layoutgraph.NewNode(1, 60, 60),
			layoutgraph.NewNode(2, 60, 60),
			layoutgraph.NewNode(3, 60, 60),
		}
		right := []*layoutgraph.Node{
			layoutgraph.NewNode(4, 60, 60),
			layoutgraph.NewNode(5, 60, 60),
			layoutgraph.NewNode(6, 60, 60),
		}
		for _, n := range append(left, right...) {
			g.AddNewNodeToContainer(nil, n)
		}
		var edges []*layoutgraph.Edge
		for _, l := range left {
			for _, r := range right {
				e := g.Connect(l, r)
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				edges = append(edges, e)
			}
		}
		addTestClusters(t, g)
		if len(g.Clusters) != 2 {
			t.Fatalf("got %d clusters for same-container K3,3, want 2", len(g.Clusters))
		}
		left[0].Cluster.Vessel.TopLeft = geo.NewPoint(0, 0)
		right[0].Cluster.Vessel.TopLeft = geo.NewPoint(0, 120)
		Cleanup(g)
		for i, e := range edges {
			wantFrom := left[i/3]
			wantTo := right[i%3]
			if e.From != wantFrom || e.To != wantTo {
				t.Fatalf("after Cleanup edge %d has %v -> %v, want %v -> %v", i, e.From, e.To, wantFrom, wantTo)
			}
		}
		if _, err := layoutgraph.Clone(context.Background(), g); err != nil {
			t.Fatalf("layoutgraph.Clone failed after same-container peer Cleanup: %v", err)
		}
	})

	t.Run("ResetClusters cleanly restores peer-cluster edges and clears vessels", func(t *testing.T) {
		g, _, outer, inner, edges := buildPeerClusterGraph(3)
		addTestClusters(t, g)
		if len(g.Clusters) != 2 {
			t.Fatalf("got %d clusters, want 2", len(g.Clusters))
		}
		ResetClusters(g)
		if len(g.Clusters) != 0 {
			t.Fatalf("expected 0 clusters after ResetClusters, got %d", len(g.Clusters))
		}
		for i, e := range edges {
			wantFrom := outer[i/3]
			wantTo := inner[i%3]
			if e.From != wantFrom || e.To != wantTo {
				t.Fatalf("after ResetClusters edge %d has %v -> %v, want %v -> %v", i, e.From, e.To, wantFrom, wantTo)
			}
		}
	})

	t.Run("two outer peers facing an inner cluster stay unclustered even with a second shared neighbor", func(t *testing.T) {
		// Adding a second shared neighbor (hub) ensures len(info.neighbors) == 2
		// so the preexisting single-hub multiply-connected pair rule does not fire,
		// non-vacuously exercising the connectedToCluster && len(clusterNodes) < 3 guard.
		g, _, outer, inner, _ := buildPeerClusterGraph(2)
		hub := layoutgraph.NewNode(99, 60, 60)
		g.AddNewNodeToContainer(nil, hub)
		for _, o := range outer {
			e := g.Connect(o, hub)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
		}
		addTestClusters(t, g)

		if len(g.Clusters) != 1 {
			t.Fatalf("got %d clusters for 2-peer pair facing cluster + hub, want 1", len(g.Clusters))
		}
		if inner[0].Cluster == nil {
			t.Fatalf("expected inner 3-node group to cluster")
		}
		if outer[0].Cluster != nil || outer[1].Cluster != nil {
			t.Fatalf("expected 2-node outer pair facing cluster to stay unclustered")
		}
	})
}

func TestAddClustersPeerClusterWorkLimitRollback(t *testing.T) {
	// Binary-search the exact aggregate work budget for peer clustering, then
	// verify that failing just below that budget (mid-way through peer-cluster
	// abduction synchronization) rolls back to the exact initial graph state.
	minimum := int64(1)
	for {
		g, _, _, _, _ := buildPeerClusterGraph(3)
		guard, err := limits.NewWorkGuard(context.Background(), "AddClustersTransactions", minimum)
		if err != nil {
			t.Fatal(err)
		}
		ctx := layoutgraph.ContextWithTransactionWorkGuard(context.Background(), guard)
		if err := AddClusters(ctx, g, 1, rand.New(rand.NewSource(1))); err == nil {
			break
		}
		minimum *= 2
		if minimum > limits.MaxTransactionWorkUnits {
			t.Fatal("could not bound AddClusters peer-cluster work")
		}
	}
	low, high := minimum/2, minimum
	for low+1 < high {
		mid := low + (high-low)/2
		g, _, _, _, _ := buildPeerClusterGraph(3)
		guard, err := limits.NewWorkGuard(context.Background(), "AddClustersTransactions", mid)
		if err != nil {
			t.Fatal(err)
		}
		ctx := layoutgraph.ContextWithTransactionWorkGuard(context.Background(), guard)
		if err := AddClusters(ctx, g, 1, rand.New(rand.NewSource(1))); err == nil {
			high = mid
		} else {
			low = mid
		}
	}

	for _, budget := range []int64{high / 2, (high * 3) / 4, high - 1} {
		g, _, _, _, _ := buildPeerClusterGraph(3)
		before := captureAddClustersAtomicState(g)
		guard, err := limits.NewWorkGuard(context.Background(), "AddClustersTransactions", budget)
		if err != nil {
			t.Fatal(err)
		}
		ctx := layoutgraph.ContextWithTransactionWorkGuard(context.Background(), guard)
		if err := AddClusters(ctx, g, 1, rand.New(rand.NewSource(1))); err == nil {
			t.Fatalf("budget=%d/%d: expected work-limit error, got nil", budget, high)
		}
		before.assertRestored(t, g)
	}
}
