package layoutgraph

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestSyncNestedGeometryIsIdempotentForContainersInClusters(t *testing.T) {
	g := NewGraph()
	g.CellSize = 40

	cn := NewNode(1, 200, 180)
	cn.isContainer = true
	cn.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, cn)

	leaf := NewNode(2, 60, 40)
	leaf.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(cn, leaf)

	sibling := NewNode(3, 80, 60)
	sibling.TopLeft = geo.NewPoint(240, 0)
	g.AddNewNodeToContainer(nil, sibling)

	vessel := NewNode(4, 320, 180)
	vessel.isClusterVessel = true
	vessel.TopLeft = geo.NewPoint(100, 50)
	g.AddNewNodeToContainer(nil, vessel)

	cluster := &Cluster{
		Vessel:      vessel,
		Nodes:       []*Node{cn, sibling},
		Arrangement: Row,
		Padding:     40,
		Graph:       g,
	}
	cn.Cluster = cluster
	sibling.Cluster = cluster
	g.Clusters[vessel] = cluster

	g.SyncNestedGeometry()
	firstX, firstY := leaf.TopLeft.X, leaf.TopLeft.Y
	if firstX < cn.TopLeft.X || firstY < cn.TopLeft.Y ||
		firstX+leaf.Width > cn.TopLeft.X+cn.Width ||
		firstY+leaf.Height > cn.TopLeft.Y+cn.Height {
		t.Fatalf("leaf (%v) outside container (%v, %.0fx%.0f) after first sync",
			*leaf.TopLeft, *cn.TopLeft, cn.Width, cn.Height)
	}

	g.SyncNestedGeometry()
	g.SyncNestedGeometry()
	if leaf.TopLeft.X != firstX || leaf.TopLeft.Y != firstY {
		t.Fatalf("repeated SyncNestedGeometry drifted cluster container child from (%.1f, %.1f) to (%.1f, %.1f)",
			firstX, firstY, leaf.TopLeft.X, leaf.TopLeft.Y)
	}
}
