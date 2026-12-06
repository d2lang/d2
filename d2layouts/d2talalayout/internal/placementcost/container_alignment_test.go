package placementcost

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestContainerAlignmentUsesTrueMidpoints(t *testing.T) {
	t.Parallel()

	newPair := func(wA, hA, xA, yA, wB, hB, xB, yB float64) (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		g.CellSize = 20
		a := layoutgraph.NewNode(1, wA, hA)
		a.SetContainer(true)
		a.TopLeft = geo.NewPoint(xA, yA)
		b := layoutgraph.NewNode(2, wB, hB)
		b.SetContainer(true)
		b.TopLeft = geo.NewPoint(xB, yB)
		g.AddNode(a)
		g.AddNode(b)
		g.AddNodeToContainer(nil, a)
		g.AddNodeToContainer(nil, b)
		g.AddEdge(layoutgraph.NewEdge(a, b))
		return g, a, b
	}

	opts := EdgeLengthOptions{IncludeNodeSizes: true}

	t.Run("horizontal center alignment uses X+W/2", func(t *testing.T) {
		// Different heights (>25% diff) so only width alignment applies.
		// Center X of A: 100 + 100/2 = 150. Center X of B: 110 + 80/2 = 150.
		// Previously (X+W)/2 computed (100+100)/2 = 100 != (110+80)/2 = 95 and added TurnCost.
		gCentered, aCentered, _ := newPair(100, 120, 100, 0, 80, 60, 110, 200)
		centeredScore, err := NodeEdgeLength(t.Context(), aCentered, opts)
		if err != nil {
			t.Fatal(err)
		}

		// Misaligned by 20px horizontally (center X = 170, neither left/right/center aligns).
		_, aShifted, _ := newPair(100, 120, 100, 0, 80, 60, 130, 200)
		shiftedScore, err := NodeEdgeLength(t.Context(), aShifted, opts)
		if err != nil {
			t.Fatal(err)
		}

		// Left-aligned (X = 100) and right-aligned (X = 120) baselines.
		_, aLeft, _ := newPair(100, 120, 100, 0, 80, 60, 100, 200)
		leftScore, err := NodeEdgeLength(t.Context(), aLeft, opts)
		if err != nil {
			t.Fatal(err)
		}
		_, aRight, _ := newPair(100, 120, 100, 0, 80, 60, 120, 200)
		rightScore, err := NodeEdgeLength(t.Context(), aRight, opts)
		if err != nil {
			t.Fatal(err)
		}
		// Sub-PRECISION floating-point drift should still count as center-aligned.
		_, aDrift, _ := newPair(100, 120, 100, 0, 80, 60, 110+geo.PRECISION/4, 200)
		driftScore, err := NodeEdgeLength(t.Context(), aDrift, opts)
		if err != nil {
			t.Fatal(err)
		}

		if math.Abs(centeredScore-leftScore) > geo.PRECISION || math.Abs(centeredScore-rightScore) > geo.PRECISION {
			t.Fatalf("centered score = %.2f, want equal to left %.2f and right %.2f", centeredScore, leftScore, rightScore)
		}
		if math.Abs(driftScore-centeredScore) > geo.PRECISION {
			t.Fatalf("sub-PRECISION drift score = %.2f, want equal to centered %.2f", driftScore, centeredScore)
		}
		wantDelta := gCentered.TurnCost()
		if math.Abs((shiftedScore-centeredScore)-wantDelta) > geo.PRECISION {
			t.Fatalf("misaligned penalty delta = %.2f, want TurnCost %.2f", shiftedScore-centeredScore, wantDelta)
		}
	})

	t.Run("vertical center alignment uses Y+H/2", func(t *testing.T) {
		// Different widths (>25% diff) so only height alignment applies.
		// Center Y of A: 100 + 100/2 = 150. Center Y of B: 110 + 80/2 = 150.
		gCentered, aCentered, _ := newPair(120, 100, 0, 100, 60, 80, 200, 110)
		centeredScore, err := NodeEdgeLength(t.Context(), aCentered, opts)
		if err != nil {
			t.Fatal(err)
		}

		_, aShifted, _ := newPair(120, 100, 0, 100, 60, 80, 200, 130)
		shiftedScore, err := NodeEdgeLength(t.Context(), aShifted, opts)
		if err != nil {
			t.Fatal(err)
		}

		_, aTop, _ := newPair(120, 100, 0, 100, 60, 80, 200, 100)
		topScore, err := NodeEdgeLength(t.Context(), aTop, opts)
		if err != nil {
			t.Fatal(err)
		}
		_, aBottom, _ := newPair(120, 100, 0, 100, 60, 80, 200, 120)
		bottomScore, err := NodeEdgeLength(t.Context(), aBottom, opts)
		if err != nil {
			t.Fatal(err)
		}

		if math.Abs(centeredScore-topScore) > geo.PRECISION || math.Abs(centeredScore-bottomScore) > geo.PRECISION {
			t.Fatalf("vertically centered score = %.2f, want equal to top %.2f and bottom %.2f", centeredScore, topScore, bottomScore)
		}
		wantDelta := gCentered.TurnCost()
		if math.Abs((shiftedScore-centeredScore)-wantDelta) > geo.PRECISION {
			t.Fatalf("vertical misaligned penalty delta = %.2f, want TurnCost %.2f", shiftedScore-centeredScore, wantDelta)
		}
	})
}
