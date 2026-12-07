package layoutgraph

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsDescendantOfClusterVessel(t *testing.T) {
	graph := NewGraph()
	vessel := NewNode(1, 100, 100)
	clusterNode := NewNode(2, 100, 100)
	clusterNodeChild := NewNode(3, 100, 100)
	graph.AddNodeToContainer(clusterNode, clusterNodeChild)
	addClusterFixture(graph, &Cluster{
		Vessel: vessel,
		Nodes:  []*Node{clusterNode},
	})
	assert.True(t, clusterNode.isDescendantOf(vessel))
	assert.True(t, clusterNodeChild.isDescendantOf(vessel))
}

func TestRestoreSubgraphEdgeAbductions(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	// ┌──────────────────────────┐         ┌───────────────────────────────┐
	// │                          │         │  4                            │
	// │  0                       │         │ ┌───────────────────────────┐ │
	// │    ┌───────────────┐     │         │ │  6                        │ │
	// │    │               │     │         │ │   ┌───────────────────┐   │ │
	// │    │      1        │     │         │ │   │                   │   │ │
	// │    │               │     │         │ │   │      7            │   │ │
	// │    └┬───┬──────────┘     │         │ │   │                   │   │ │
	// │     │   │                │         │ │   └────────┬──────────┘   │ │
	// │     │   │                │         │ │            │              │ │
	// └─┬───┼───┼───┬────────────┘         │ └───────┬────┼──────────────┘ │
	//   │   │   │   │                      │         │    │                │
	//   │   │   │   │                      └────┬────┼────┼────────────────┘
	//   │   │   │   │                           │    │    │
	//   │   │   │   │                           │    │    │
	// ┌─▼───▼───┼───┼────────────┐              │    │    │
	// │         │   │            │              │    │    │
	// │ 2       │   │            │              │    │    │
	// │     ┌───▼───▼──────┐     │              │    │    │
	// │     │              │     │            ┌─▼────▼────▼──────────────┐
	// │     │      3       │     │            │                          │
	// │     └──────────────┘     │            │         5                │
	// │                          │            │                          │
	// └──────────────────────────┘            │                          │
	//                                         └──────────────────────────┘
	g1 := NewGraph()
	for i := 0; i < 8; i++ {
		g1.AddNode(NewNode(EntityID(i), 50, 50))
	}

	g1.AddNodeToContainer(nil, g1.Nodes[0])
	g1.AddNodeToContainer(g1.Nodes[0], g1.Nodes[1])
	g1.AddNodeToContainer(nil, g1.Nodes[2])
	g1.AddNodeToContainer(g1.Nodes[2], g1.Nodes[3])
	g1.AddNodeToContainer(nil, g1.Nodes[4])
	g1.AddNodeToContainer(g1.Nodes[4], g1.Nodes[6])
	g1.AddNodeToContainer(g1.Nodes[6], g1.Nodes[7])
	g1.AddNodeToContainer(nil, g1.Nodes[5])

	connect := func(i, j int) {
		e := g1.Connect(g1.Nodes[i], g1.Nodes[j])
		e.SourceArrowhead = NoArrowhead
		e.TargetArrowhead = TriangleArrowhead
	}

	connect(0, 2)
	connect(0, 3)
	connect(1, 2)
	connect(1, 3)
	connect(4, 5)
	connect(6, 5)
	connect(7, 5)

	g2 := NewGraph()
	g2.CopyEntitiesFrom(g1)
	for _, child := range g1.Containers[nil] {
		g2.AddNodeUnchecked(child)
	}

	abductions := g1.abductEdges(nil, g2)
	assert.Equal(t, 5, len(abductions))

	subgraphs := mustSplitSubgraphs(t, ctx, g2, SplitOptions{})
	assert.Equal(t, 2, len(subgraphs))

	// check left subgraph nodes
	assert.Equal(t, 0, len(g1.Nodes[1].Edges))
	assert.Equal(t, 0, len(g1.Nodes[3].Edges))
	assert.Equal(t, 4, len(g1.Nodes[0].Edges))
	assert.Equal(t, 4, len(g1.Nodes[2].Edges))

	// check right subgraph nodes
	assert.Equal(t, 0, len(g1.Nodes[7].Edges))
	assert.Equal(t, 0, len(g1.Nodes[6].Edges))
	assert.Equal(t, 3, len(g1.Nodes[4].Edges))
	assert.Equal(t, 3, len(g1.Nodes[5].Edges))

	// restore left subgraph abductions
	abductions = subgraphs[0].restoreEdgeAbductions(abductions)
	assert.Equal(t, 2, len(abductions))

	// check left subgraph nodes
	assert.Equal(t, 2, len(g1.Nodes[1].Edges))
	assert.Equal(t, 2, len(g1.Nodes[3].Edges))
	assert.Equal(t, 2, len(g1.Nodes[0].Edges))
	assert.Equal(t, 2, len(g1.Nodes[2].Edges))

	// check right subgraph nodes (keep the abductions, only restored the left subgraph)
	assert.Equal(t, 0, len(g1.Nodes[7].Edges))
	assert.Equal(t, 0, len(g1.Nodes[6].Edges))
	assert.Equal(t, 3, len(g1.Nodes[4].Edges))
	assert.Equal(t, 3, len(g1.Nodes[5].Edges))

	// restore left subgraph abductions (again)
	abductions = subgraphs[0].restoreEdgeAbductions(abductions)
	assert.Equal(t, 2, len(abductions))

	// check left subgraph nodes
	assert.Equal(t, 2, len(g1.Nodes[1].Edges))
	assert.Equal(t, 2, len(g1.Nodes[3].Edges))
	assert.Equal(t, 2, len(g1.Nodes[0].Edges))
	assert.Equal(t, 2, len(g1.Nodes[2].Edges))

	// check right subgraph nodes (keep the abductions, only restored the left subgraph)
	assert.Equal(t, 0, len(g1.Nodes[7].Edges))
	assert.Equal(t, 0, len(g1.Nodes[6].Edges))
	assert.Equal(t, 3, len(g1.Nodes[4].Edges))
	assert.Equal(t, 3, len(g1.Nodes[5].Edges))

	// restore right subgraph abductions
	abductions = subgraphs[1].restoreEdgeAbductions(abductions)
	assert.Equal(t, 0, len(abductions))

	// check left subgraph nodes
	assert.Equal(t, 2, len(g1.Nodes[1].Edges))
	assert.Equal(t, 2, len(g1.Nodes[3].Edges))
	assert.Equal(t, 2, len(g1.Nodes[0].Edges))
	assert.Equal(t, 2, len(g1.Nodes[2].Edges))

	// check right subgraph nodes (keep the abductions, only restored the left subgraph)
	assert.Equal(t, 1, len(g1.Nodes[7].Edges))
	assert.Equal(t, 1, len(g1.Nodes[6].Edges))
	assert.Equal(t, 1, len(g1.Nodes[4].Edges))
	assert.Equal(t, 3, len(g1.Nodes[5].Edges))
}

func TestAbductEdgesResolvesBothPeerClusterEndpointsDeterministically(t *testing.T) {
	runCase := func(t *testing.T, outerVesselID, innerVesselID EntityID, insideContainer bool) {
		t.Helper()
		g := NewGraph()
		var container *Node
		if insideContainer {
			container = NewNode(1, 0, 0)
			g.AddNewNodeToContainer(nil, container)
		}
		outerLeaf := NewNode(2, 50, 50)
		innerLeaf := NewNode(3, 50, 50)
		outerVessel := NewNode(outerVesselID, 150, 50)
		outerVessel.SetClusterVessel(true)
		innerVessel := NewNode(innerVesselID, 150, 50)
		innerVessel.SetClusterVessel(true)

		g.AddNewNodeToContainer(nil, outerVessel)
		g.AddNewNodeToContainer(container, innerVessel)

		edge := g.Connect(outerVessel, innerVessel)
		outerCluster := &Cluster{
			Vessel: outerVessel,
			Nodes:  []*Node{outerLeaf},
			EdgeAbductions: []*EdgeAbduction{{
				Edge:           edge,
				OriginallyFrom: outerLeaf,
				CurrentFrom:    outerVessel,
				CurrentTo:      innerVessel,
			}},
			Graph: g,
		}
		innerCluster := &Cluster{
			Vessel:    innerVessel,
			Container: container,
			Nodes:     []*Node{innerLeaf},
			EdgeAbductions: []*EdgeAbduction{{
				Edge:         edge,
				OriginallyTo: innerLeaf,
				CurrentFrom:  outerVessel,
				CurrentTo:    innerVessel,
			}},
			Graph: g,
		}
		outerLeaf.Cluster = outerCluster
		innerLeaf.Cluster = innerCluster
		g.Clusters[outerVessel] = outerCluster
		g.Clusters[innerVessel] = innerCluster

		g2 := NewGraph()
		g2.CopyEntitiesFrom(g)
		for _, child := range g.Containers[nil] {
			g2.AddNodeUnchecked(child)
		}

		abductions := g.abductEdges(nil, g2)
		if assert.Len(t, abductions, 1) {
			abd := abductions[0]
			assert.Equal(t, outerLeaf, abd.OriginallyFrom)
			assert.Equal(t, innerLeaf, abd.OriginallyTo)
			assert.Equal(t, outerVessel, abd.CurrentFrom)
			if insideContainer {
				assert.Equal(t, container, abd.CurrentTo)
				assert.Equal(t, container, edge.To)
			} else {
				assert.Equal(t, innerVessel, abd.CurrentTo)
				assert.Equal(t, innerVessel, edge.To)
			}
		}

		remaining := g.restoreEdgeAbductions(abductions)
		assert.Empty(t, remaining)
		assert.Equal(t, outerVessel, edge.From)
		assert.Equal(t, innerVessel, edge.To)

		// Round-trip apply -> restore (as performed around direct() in placement).
		g.applyEdgeAbductions(abductions)
		if insideContainer {
			assert.Equal(t, container, edge.To)
		}
		remaining = g.restoreEdgeAbductions(abductions)
		assert.Empty(t, remaining)
		assert.Equal(t, outerVessel, edge.From)
		assert.Equal(t, innerVessel, edge.To)
	}

	t.Run("container child vessel id < outer vessel id", func(t *testing.T) {
		runCase(t, 200, 100, true)
	})
	t.Run("outer vessel id < container child vessel id", func(t *testing.T) {
		runCase(t, 100, 200, true)
	})
	t.Run("sibling peer vessels id order A", func(t *testing.T) {
		runCase(t, 200, 100, false)
	})
	t.Run("sibling peer vessels id order B", func(t *testing.T) {
		runCase(t, 100, 200, false)
	})

	t.Run("two distinct containers holding peer clusters with parallel edges do not cross-wire", func(t *testing.T) {
		g := NewGraph()
		c1 := NewNode(1, 0, 0)
		c2 := NewNode(2, 0, 0)
		g.AddNewNodeToContainer(nil, c1)
		g.AddNewNodeToContainer(nil, c2)

		l1, l2 := NewNode(10, 40, 40), NewNode(11, 40, 40)
		r1, r2 := NewNode(20, 40, 40), NewNode(21, 40, 40)
		v1 := NewNode(100, 100, 40)
		v1.SetClusterVessel(true)
		v2 := NewNode(200, 100, 40)
		v2.SetClusterVessel(true)
		g.AddNewNodeToContainer(c1, v1)
		g.AddNewNodeToContainer(c2, v2)

		e1 := g.Connect(v1, v2)
		e2 := g.Connect(v1, v2)
		cl1 := &Cluster{
			Vessel: v1, Container: c1, Nodes: []*Node{l1, l2}, Graph: g,
			EdgeAbductions: []*EdgeAbduction{
				{Edge: e1, OriginallyFrom: l1, CurrentFrom: v1, CurrentTo: v2},
				{Edge: e2, OriginallyFrom: l2, CurrentFrom: v1, CurrentTo: v2},
			},
		}
		cl2 := &Cluster{
			Vessel: v2, Container: c2, Nodes: []*Node{r1, r2}, Graph: g,
			EdgeAbductions: []*EdgeAbduction{
				{Edge: e2, OriginallyTo: r2, CurrentFrom: v1, CurrentTo: v2},
				{Edge: e1, OriginallyTo: r1, CurrentFrom: v1, CurrentTo: v2},
			},
		}
		l1.Cluster, l2.Cluster = cl1, cl1
		r1.Cluster, r2.Cluster = cl2, cl2
		g.Clusters[v1] = cl1
		g.Clusters[v2] = cl2

		g2 := NewGraph()
		g2.CopyEntitiesFrom(g)
		for _, child := range g.Containers[nil] {
			g2.AddNodeUnchecked(child)
		}
		abductions := g.abductEdges(nil, g2)
		assert.Len(t, abductions, 2)
		byEdge := map[*Edge]*EdgeAbduction{}
		for _, abd := range abductions {
			byEdge[abd.Edge] = abd
		}
		assert.Equal(t, l1, byEdge[e1].OriginallyFrom)
		assert.Equal(t, r1, byEdge[e1].OriginallyTo)
		assert.Equal(t, l2, byEdge[e2].OriginallyFrom)
		assert.Equal(t, r2, byEdge[e2].OriginallyTo)
	})

	t.Run("cluster connected to sequence inside container resolves both endpoints by edge identity", func(t *testing.T) {
		g := NewGraph()
		box := NewNode(1, 0, 0)
		g.AddNewNodeToContainer(nil, box)
		cLeaf := NewNode(2, 40, 40)
		sLeaf := NewNode(3, 40, 40)
		cVessel := NewNode(10, 80, 40)
		cVessel.SetClusterVessel(true)
		sVessel := NewNode(20, 80, 40)
		g.AddNewNodeToContainer(nil, cVessel)
		g.AddNewNodeToContainer(box, sVessel)

		edge := g.Connect(cVessel, sVessel)
		cl := &Cluster{
			Vessel: cVessel, Nodes: []*Node{cLeaf}, Graph: g,
			EdgeAbductions: []*EdgeAbduction{{
				Edge: edge, OriginallyFrom: cLeaf, CurrentFrom: cVessel, CurrentTo: sVessel,
			}},
		}
		// Sequence abductions retain original cLeaf in CurrentFrom (AddSequences ran before AddClusters).
		seq := &Sequence{
			Vessel: sVessel, Container: box, Nodes: []*Node{sLeaf}, Graph: g,
			EdgeAbductions: []*EdgeAbduction{{
				Edge: edge, OriginallyTo: sLeaf, CurrentFrom: cLeaf, CurrentTo: sVessel,
			}},
		}
		cLeaf.Cluster = cl
		sLeaf.Sequence = seq
		g.Clusters[cVessel] = cl
		g.Sequences[sVessel] = seq

		g2 := NewGraph()
		g2.CopyEntitiesFrom(g)
		for _, child := range g.Containers[nil] {
			g2.AddNodeUnchecked(child)
		}
		abductions := g.abductEdges(nil, g2)
		if assert.Len(t, abductions, 1) {
			assert.Equal(t, cLeaf, abductions[0].OriginallyFrom)
			assert.Equal(t, sLeaf, abductions[0].OriginallyTo)
		}
	})

	t.Run("DetachClusterVesselReferences scrubs deleted peer vessels without mutating original abduction struct", func(t *testing.T) {
		g := NewGraph()
		a := NewNode(1, 40, 40)
		b := NewNode(2, 40, 40)
		vA := NewNode(10, 80, 40)
		vB := NewNode(20, 80, 40)
		g.AddNewNodeToContainer(nil, a)
		g.AddNewNodeToContainer(nil, b)
		edge := g.Connect(a, b)
		origAbd := &EdgeAbduction{Edge: edge, OriginallyTo: b, CurrentFrom: vA, CurrentTo: vB}
		g.Clusters[vB] = &Cluster{
			Vessel: vB, Nodes: []*Node{b}, Graph: g,
			EdgeAbductions: []*EdgeAbduction{origAbd},
		}
		g.DetachClusterVesselReferences(vA)
		got := g.Clusters[vB].EdgeAbductions[0]
		assert.Equal(t, a, got.CurrentFrom)
		assert.Equal(t, vB, got.CurrentTo)
		assert.Equal(t, vA, origAbd.CurrentFrom, "original abduction struct must remain untouched for transaction snapshots")
	})
}
