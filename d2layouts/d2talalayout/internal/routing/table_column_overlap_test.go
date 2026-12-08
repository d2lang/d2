package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestEdgeCanOverlapEdgesTableColumnDistinctRows(t *testing.T) {
	newTable := func(g *layoutgraph.Graph, id layoutgraph.EntityID) *layoutgraph.Node {
		n := g.AddNode(layoutgraph.NewNode(id, 180, 160))
		n.SetShape(shape.TABLE_TYPE)
		n.SetNumColumns(4)
		return n
	}

	g := layoutgraph.NewGraph()
	hub := newTable(g, 1)
	carrier := newTable(g, 2)
	warehouse := newTable(g, 3)

	col0, col1, col2 := 0, 1, 2
	// Bidirectional edges from different columns of hub.
	eCarrier := g.Connect(hub, carrier)
	eCarrier.SourceArrowhead = layoutgraph.TriangleArrowhead
	eCarrier.TargetArrowhead = layoutgraph.TriangleArrowhead
	eCarrier.FromTableColumnIndex = &col1
	eCarrier.ToTableColumnIndex = &col0

	eWarehouse := g.Connect(hub, warehouse)
	eWarehouse.SourceArrowhead = layoutgraph.TriangleArrowhead
	eWarehouse.TargetArrowhead = layoutgraph.TriangleArrowhead
	eWarehouse.FromTableColumnIndex = &col2
	eWarehouse.ToTableColumnIndex = &col0

	// Even when peers appear in source/target cluster maps, distinct columns
	// on the same table must never overlap for free.
	cluster := map[*layoutgraph.Node]bool{hub: true, carrier: true, warehouse: true}

	if edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eWarehouse}, cluster, cluster) {
		t.Fatal("bidirectional edges on different columns of the same table must not overlap for free")
	}

	// Undirected edges on different columns must also not overlap.
	eUndir1 := g.Connect(hub, carrier)
	eUndir1.FromTableColumnIndex = &col1
	eUndir1.ToTableColumnIndex = &col0
	eUndir2 := g.Connect(hub, warehouse)
	eUndir2.FromTableColumnIndex = &col2
	eUndir2.ToTableColumnIndex = &col0
	if edgeCanOverlapEdges(eUndir1, []*layoutgraph.Edge{eUndir2}, cluster, cluster) {
		t.Fatal("undirected edges on different columns of the same table must not overlap for free")
	}

	// Bidirectional edges sharing the exact same (node, column) endpoint CAN share a stem.
	eSameCol := g.Connect(hub, warehouse)
	eSameCol.SourceArrowhead = layoutgraph.TriangleArrowhead
	eSameCol.TargetArrowhead = layoutgraph.TriangleArrowhead
	eSameCol.FromTableColumnIndex = &col1
	eSameCol.ToTableColumnIndex = &col0
	if !edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eSameCol}, nil, nil) {
		t.Fatal("bidirectional edges sharing the exact same (table, column) endpoint should be allowed to share a stem")
	}

	// Parallel duplicate on the exact same pair of endpoints must NOT overlap.
	eParallel := g.Connect(hub, carrier)
	eParallel.SourceArrowhead = layoutgraph.TriangleArrowhead
	eParallel.TargetArrowhead = layoutgraph.TriangleArrowhead
	eParallel.FromTableColumnIndex = &col1
	eParallel.ToTableColumnIndex = &col0
	if edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eParallel}, cluster, cluster) {
		t.Fatal("parallel edges between the same two tables must not overlap")
	}

	// Mixed column edge + whole-table edge on the same table must NOT overlap.
	eWholeTable := g.Connect(hub, warehouse)
	eWholeTable.SourceArrowhead = layoutgraph.TriangleArrowhead
	eWholeTable.TargetArrowhead = layoutgraph.TriangleArrowhead
	if edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eWholeTable}, cluster, cluster) {
		t.Fatal("column-bound edge and whole-table edge on the same table must not overlap")
	}

	// Swapped From/To orientation on the exact same (hub, col1) endpoint CAN share.
	eSwappedSameCol := g.Connect(warehouse, hub)
	eSwappedSameCol.SourceArrowhead = layoutgraph.TriangleArrowhead
	eSwappedSameCol.TargetArrowhead = layoutgraph.TriangleArrowhead
	eSwappedSameCol.FromTableColumnIndex = &col0
	eSwappedSameCol.ToTableColumnIndex = &col1
	if !edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eSwappedSameCol}, nil, nil) {
		t.Fatal("swapped-endpoint bidirectional edges sharing (hub, col1) should be allowed to share a stem")
	}

	// Non-star 3-edge triangle (A-B, A-C, B-C) has no single common endpoint -> must NOT overlap.
	eBC := g.Connect(carrier, warehouse)
	eBC.SourceArrowhead = layoutgraph.TriangleArrowhead
	eBC.TargetArrowhead = layoutgraph.TriangleArrowhead
	eBC.FromTableColumnIndex = &col0
	eBC.ToTableColumnIndex = &col0
	if edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eSameCol, eBC}, cluster, cluster) {
		t.Fatal("non-star triangle of table-column edges must not overlap")
	}

	// Same-table self-loop on different rows must NOT overlap an external edge on row 1.
	eLoop := g.Connect(hub, hub)
	eLoop.SourceArrowhead = layoutgraph.TriangleArrowhead
	eLoop.TargetArrowhead = layoutgraph.TriangleArrowhead
	eLoop.FromTableColumnIndex = &col0
	eLoop.ToTableColumnIndex = &col2
	if edgeCanOverlapEdges(eCarrier, []*layoutgraph.Edge{eLoop}, cluster, cluster) {
		t.Fatal("self-loop on different rows must not overlap edge on row 1")
	}
}

func TestRouteTableBidirectionalColumnsAvoidCrossing(t *testing.T) {
	g := layoutgraph.NewGraph()
	hub := g.AddNode(layoutgraph.NewNode(1, 210, 180))
	hub.SetShape(shape.TABLE_TYPE)
	hub.SetNumColumns(4)
	hub.TopLeft = geo.NewPoint(320, 60)

	warehouse := g.AddNode(layoutgraph.NewNode(2, 160, 110))
	warehouse.SetShape(shape.TABLE_TYPE)
	warehouse.SetNumColumns(2)
	warehouse.TopLeft = geo.NewPoint(40, 100)

	carrier := g.AddNode(layoutgraph.NewNode(3, 150, 110))
	carrier.SetShape(shape.TABLE_TYPE)
	carrier.SetNumColumns(2)
	carrier.TopLeft = geo.NewPoint(350, 320)

	col0, col1, col2 := 0, 1, 2
	eWarehouse := g.Connect(hub, warehouse)
	eWarehouse.SourceArrowhead = layoutgraph.TriangleArrowhead
	eWarehouse.TargetArrowhead = layoutgraph.TriangleArrowhead
	eWarehouse.FromTableColumnIndex = &col2
	eWarehouse.ToTableColumnIndex = &col0

	eCarrier := g.Connect(hub, carrier)
	eCarrier.SourceArrowhead = layoutgraph.TriangleArrowhead
	eCarrier.TargetArrowhead = layoutgraph.TriangleArrowhead
	eCarrier.FromTableColumnIndex = &col1
	eCarrier.ToTableColumnIndex = &col0

	g.ComputeCellSize()
	if _, err := RouteGraph(context.Background(), g, GraphRouteOptions{}); err != nil {
		t.Fatalf("RouteGraph failed: %v", err)
	}
	if len(eWarehouse.Points) < 2 || len(eCarrier.Points) < 2 {
		t.Fatalf("expected routed edges, got len=%d and len=%d", len(eWarehouse.Points), len(eCarrier.Points))
	}

	// Verify eCarrier does not cross eWarehouse (it should exit hub's right side
	// rather than crossing eWarehouse on hub's left side).
	for i := 0; i+1 < len(eWarehouse.Points); i++ {
		s1 := geo.NewSegment(eWarehouse.Points[i], eWarehouse.Points[i+1])
		for j := 0; j+1 < len(eCarrier.Points); j++ {
			s2 := geo.NewSegment(eCarrier.Points[j], eCarrier.Points[j+1])
			if s1.Intersects(*s2) {
				t.Fatalf("bidirectional table-column edges crossed: warehouse=%v carrier=%v", eWarehouse.Points, eCarrier.Points)
			}
		}
	}
}
