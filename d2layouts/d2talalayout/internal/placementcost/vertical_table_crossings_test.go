package placementcost

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func newTestSQLTable(g *layoutgraph.Graph, id layoutgraph.EntityID, x, y, w, h float64, cols int) *layoutgraph.Node {
	n := g.AddNode(layoutgraph.NewNode(id, w, h))
	n.SetShape(shape.TABLE_TYPE)
	n.SetNumColumns(cols)
	n.TopLeft = geo.NewPoint(x, y)
	return n
}

func connectTableCols(g *layoutgraph.Graph, from *layoutgraph.Node, fromCol int, to *layoutgraph.Node, toCol int) *layoutgraph.Edge {
	e := g.Connect(from, to)
	fc, tc := fromCol, toCol
	e.FromTableColumnIndex = &fc
	e.ToTableColumnIndex = &tc
	e.SourceArrowhead = layoutgraph.TriangleArrowhead
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	return e
}

func TestVerticalTableColumnCrossingsPenalty(t *testing.T) {
	ctx := context.Background()

	t.Run("trapped_above_charges_crossing_cost", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		orders := newTestSQLTable(g, 1, 300, 300, 180, 160, 3)
		shipments := newTestSQLTable(g, 2, 0, 300, 160, 140, 3)
		users := newTestSQLTable(g, 3, 600, 300, 160, 140, 3)
		products := newTestSQLTable(g, 4, 300, 40, 160, 140, 3)

		connectTableCols(g, shipments, 1, orders, 0) // left, col 0
		connectTableCols(g, users, 0, orders, 1)     // right, col 1
		eProd := connectTableCols(g, products, 0, orders, 2)
		g.ComputeCellSize()

		cost, err := ColumnCrossingCost(ctx, orders, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantCost := layoutgraph.CrossingCostWeight * 1 * g.CellSize
		if math.Abs(cost-wantCost) > 1e-6 {
			t.Fatalf("ColumnCrossingCost(orders) = %v, want %v", cost, wantCost)
		}

		trappedLen, err := NodeEdgeLength(ctx, products, EdgeLengthOptions{IncludeNodeSizes: true})
		if err != nil {
			t.Fatal(err)
		}
		// Moving products to connect to col 0 (top row) removes the unavoidable crossing.
		col0 := 0
		eProd.ToTableColumnIndex = &col0
		clearLen, err := NodeEdgeLength(ctx, products, EdgeLengthOptions{IncludeNodeSizes: true})
		if err != nil {
			t.Fatal(err)
		}
		if diff := trappedLen - clearLen; diff < g.CrossingCost()*0.5 {
			t.Fatalf("expected vertical crossing penalty in NodeEdgeLength: trapped=%v clear=%v crossingCost=%v", trappedLen, clearLen, g.CrossingCost())
		}
	})

	t.Run("trapped_below_charges_crossing_cost", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		orders := newTestSQLTable(g, 1, 300, 40, 180, 160, 3)
		shipments := newTestSQLTable(g, 2, 0, 40, 160, 140, 3)
		users := newTestSQLTable(g, 3, 600, 40, 160, 140, 3)
		products := newTestSQLTable(g, 4, 300, 320, 160, 140, 3)

		connectTableCols(g, shipments, 0, orders, 1) // left, col 1 > 0
		connectTableCols(g, users, 0, orders, 2)     // right, col 2 > 0
		connectTableCols(g, products, 0, orders, 0)  // below, col 0
		g.ComputeCellSize()

		cost, err := ColumnCrossingCost(ctx, orders, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantCost := layoutgraph.CrossingCostWeight * 1 * g.CellSize
		if math.Abs(cost-wantCost) > 1e-6 {
			t.Fatalf("ColumnCrossingCost(orders) = %v, want %v", cost, wantCost)
		}
	})

	t.Run("open_side_charges_zero", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		orders := newTestSQLTable(g, 1, 300, 300, 180, 160, 3)
		shipments := newTestSQLTable(g, 2, 0, 220, 160, 120, 3)
		users := newTestSQLTable(g, 3, 0, 420, 160, 120, 3)
		products := newTestSQLTable(g, 4, 300, 40, 160, 120, 3)

		// Both blocking edges are on the left; right side is completely open.
		connectTableCols(g, shipments, 0, orders, 0)
		connectTableCols(g, users, 0, orders, 1)
		connectTableCols(g, products, 0, orders, 2)
		g.ComputeCellSize()

		cost, err := ColumnCrossingCost(ctx, orders, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cost != 0 {
			t.Fatalf("ColumnCrossingCost(orders) = %v, want 0 when right side is open", cost)
		}
	})

	t.Run("distinct_column_fanin_counts_once_per_row", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		hub := newTestSQLTable(g, 1, 300, 300, 180, 160, 3)
		// 3 tables on the left all on col 0, 3 tables on the right all on col 0.
		for i := 0; i < 3; i++ {
			l := newTestSQLTable(g, layoutgraph.EntityID(10+i), 0, float64(180+i*140), 140, 100, 2)
			r := newTestSQLTable(g, layoutgraph.EntityID(20+i), 620, float64(180+i*140), 140, 100, 2)
			connectTableCols(g, l, 0, hub, 0)
			connectTableCols(g, r, 0, hub, 0)
		}
		top := newTestSQLTable(g, 30, 300, 20, 160, 100, 2)
		connectTableCols(g, top, 0, hub, 1)
		g.ComputeCellSize()

		p := newScoringPoll(ctx)
		got, err := countVerticalTableColumnCrossings(&p, hub, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got != 1 {
			t.Fatalf("countVerticalTableColumnCrossings = %d, want 1 distinct column crossing", got)
		}
	})

	t.Run("session_matches_reference_after_moving_vertical_neighbor", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		orders := newTestSQLTable(g, 1, 300, 300, 180, 160, 3)
		shipments := newTestSQLTable(g, 2, 0, 300, 160, 140, 3)
		users := newTestSQLTable(g, 3, 600, 220, 160, 140, 3)
		products := newTestSQLTable(g, 4, 300, 40, 160, 140, 3)
		connectTableCols(g, shipments, 1, orders, 0)
		connectTableCols(g, users, 0, orders, 1)
		connectTableCols(g, products, 0, orders, 2)
		g.ComputeCellSize()
		_ = g.TurnCost()
		_ = g.CrossingCost()

		cancelCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		opts := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
		sess := NewEdgeLengthSession(g, opts)
		defer sess.Close()

		gotBase, err := sess.EdgeLengthBase(cancelCtx)
		if err != nil {
			t.Fatal(err)
		}
		wantBase, err := EdgeLength(cancelCtx, g, opts)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(gotBase-wantBase) > 1e-6 {
			t.Fatalf("initial session EdgeLength = %v, want %v", gotBase, wantBase)
		}

		// Move products from above orders to the right of orders below users
		// (aligned with orders col 2, eliminating the vertical crossing).
		products.TopLeft = geo.NewPoint(600, 390)
		gotMoved, err := sess.EdgeLength(cancelCtx)
		if err != nil {
			t.Fatal(err)
		}
		wantMoved, err := EdgeLength(cancelCtx, g, opts)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(gotMoved-wantMoved) > 1e-6 {
			t.Fatalf("moved session EdgeLength = %v, want %v", gotMoved, wantMoved)
		}
		if !(gotMoved < gotBase) {
			t.Fatalf("expected moving trapped vertical table to right to lower EdgeLength: before=%v after=%v", gotBase, gotMoved)
		}

		// Also verify EdgeLengthSession tracks moving a left/right blocking table.
		products.TopLeft = geo.NewPoint(300, 40)
		_, err = sess.EdgeLengthBase(cancelCtx)
		if err != nil {
			t.Fatal(err)
		}
		users.TopLeft = geo.NewPoint(0, 500) // moves right blocker to left, opening right side
		gotUnblocked, err := sess.EdgeLength(cancelCtx)
		if err != nil {
			t.Fatal(err)
		}
		wantUnblocked, err := EdgeLength(cancelCtx, g, opts)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(gotUnblocked-wantUnblocked) > 1e-6 {
			t.Fatalf("moved blocker session EdgeLength = %v, want %v", gotUnblocked, wantUnblocked)
		}
	})

	t.Run("partial_edge_abduction_preserves_non_abducted_endpoint", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		orders := newTestSQLTable(g, 1, 300, 300, 180, 160, 3)
		shipments := newTestSQLTable(g, 2, 0, 300, 160, 140, 3)
		users := newTestSQLTable(g, 3, 600, 300, 160, 140, 3)
		products := newTestSQLTable(g, 4, 300, 40, 160, 140, 3)

		cont := g.AddNode(layoutgraph.NewNode(5, 220, 200))
		cont.SetContainer(true)
		cont.TopLeft = geo.NewPoint(270, 10)

		connectTableCols(g, shipments, 1, orders, 0)
		connectTableCols(g, users, 0, orders, 1)
		// Edge abducted ONLY at From (OriginallyFrom=products, OriginallyTo=nil).
		eProd := connectTableCols(g, cont, 0, orders, 2)
		abductions := []*layoutgraph.EdgeAbduction{{
			Edge:           eProd,
			OriginallyFrom: products,
			OriginallyTo:   nil,
			CurrentFrom:    cont,
			CurrentTo:      orders,
		}}
		g.ComputeCellSize()

		cost, err := ColumnCrossingCost(ctx, orders, abductions)
		if err != nil {
			t.Fatal(err)
		}
		wantCost := layoutgraph.CrossingCostWeight * 1 * g.CellSize
		if math.Abs(cost-wantCost) > 1e-6 {
			t.Fatalf("partial-abduction ColumnCrossingCost = %v, want %v", cost, wantCost)
		}
	})

	t.Run("columns_beyond_64_use_overflow_map", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		hub := newTestSQLTable(g, 1, 300, 300, 180, 800, 80)
		l1 := newTestSQLTable(g, 2, 0, 200, 140, 100, 2)
		l2 := newTestSQLTable(g, 3, 0, 420, 140, 100, 2)
		r1 := newTestSQLTable(g, 4, 620, 200, 140, 100, 2)
		r2 := newTestSQLTable(g, 5, 620, 420, 140, 100, 2)
		top := newTestSQLTable(g, 6, 300, 20, 160, 100, 2)

		// Duplicate blocking col 65 on left + distinct blocking cols 65 and 66 on right.
		connectTableCols(g, l1, 0, hub, 65)
		connectTableCols(g, l2, 0, hub, 65)
		connectTableCols(g, r1, 0, hub, 65)
		connectTableCols(g, r2, 0, hub, 66)
		connectTableCols(g, top, 0, hub, 70)
		g.ComputeCellSize()

		p := newScoringPoll(ctx)
		got, err := countVerticalTableColumnCrossings(&p, hub, nil)
		if err != nil {
			t.Fatal(err)
		}
		// min(1 distinct col on left, 2 distinct cols on right) == 1.
		if got != 1 {
			t.Fatalf("countVerticalTableColumnCrossings(col>=64) = %d, want 1", got)
		}
	})

	t.Run("scorer_and_reference_parity", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		orders := newTestSQLTable(g, 1, 300, 300, 180, 160, 3)
		shipments := newTestSQLTable(g, 2, 0, 300, 160, 140, 3)
		users := newTestSQLTable(g, 3, 600, 300, 160, 140, 3)
		products := newTestSQLTable(g, 4, 300, 40, 160, 140, 3)
		connectTableCols(g, shipments, 1, orders, 0)
		connectTableCols(g, users, 0, orders, 1)
		connectTableCols(g, products, 0, orders, 2)
		g.ComputeCellSize()

		cancelCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		opts := EdgeLengthOptions{IncludeNodeSizes: true, EnforceMinimumGap: true, PenalizeDirection: true}
		scorer := NewNodeEdgeLengthScorer(products, opts)
		defer scorer.Close()

		full, err := scorer.Score(cancelCtx)
		if err != nil {
			t.Fatal(err)
		}
		poll := newScoringPoll(cancelCtx)
		ref, err := referenceEvaluateNodeEdgeLength(&poll, products, opts, scorer.scratch, scorer.setup)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(full-ref) > 1e-6 {
			t.Fatalf("scorer (%v) != reference (%v)", full, ref)
		}
		above, err := scorer.ScoreUnlessAbove(cancelCtx, 0, full-1)
		if err != nil {
			t.Fatal(err)
		}
		if geo.PrecisionCompare(above, full-1, geo.PRECISION) != 1 {
			t.Fatalf("ScoreUnlessAbove(%v) = %v, want > bound", full-1, above)
		}
		exact, err := scorer.ScoreUnlessAbove(cancelCtx, 0, full+1)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(exact-full) > 1e-6 {
			t.Fatalf("ScoreUnlessAbove(%v) = %v, want exact %v", full+1, exact, full)
		}
	})
}
