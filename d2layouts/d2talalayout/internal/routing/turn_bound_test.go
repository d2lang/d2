package routing

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Offset several rows and columns of a rectilinear grid. Keeping the
// endpoint spacing integral also exercises ties between distinct ports.
func turnTestGraph(seed int64, jitter int) *layoutgraph.Graph {
	r := rand.New(rand.NewSource(seed))
	g := layoutgraph.NewGraph()
	n := 8 + r.Intn(28)
	cells := r.Perm(36)
	for i := range n {
		v := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(i+1), float64(30+20*r.Intn(4)), float64(30+20*r.Intn(4))))
		col, row := cells[i]%6, cells[i]/6
		v.TopLeft = geo.NewPoint(float64(200*col+r.Intn(jitter)), float64(160*row+r.Intn(jitter)))
	}
	for i := range n {
		g.Connect(g.Nodes[i], g.Nodes[(i+1)%n])
		g.Connect(g.Nodes[i], g.Nodes[(i+3)%n])
	}
	g.ComputeCellSize()
	return g
}

func TestTurnBoundMatchesDistanceOrder(t *testing.T) {
	// In the first fixture edge 9 has equal-cost arrivals at different
	// ports. Seed 1443 edge 53 crosses the traceback penalty threshold
	// when the preceding edges already occupy the grid.
	for _, tc := range []struct {
		seed     int64
		jitter   int
		occupied bool
	}{{22, 5, false}, {85, 1, false}, {17, 49, false}, {31, 21, false}, {1443, 21, true}} {
		t.Run(fmt.Sprint(tc.seed), func(t *testing.T) {
			guided, ordinary := checkTurnOrder(t, turnTestGraph(tc.seed, tc.jitter), tc.occupied)
			if guided >= ordinary {
				t.Errorf("guided search used %d units, ordinary search used %d", guided, ordinary)
			}
		})
	}
}

// Connection 31 (node IDs 20 to 17) has two equal-cost ways to reach a bend
// from opposite sides. Both paths end at the same target port.
func TestTurnBoundInteriorTie(t *testing.T) {
	g := layoutgraph.NewGraph()
	for i, box := range [][4]float64{
		{586, 1042, 18, 19.5}, {-74, 1042, 13.5, 7.5}, {586, 602, 7.5, 15},
		{1026, 162, 28.5, 16.5}, {-74, 382, 24, 21}, {586, 822, 7.5, 30},
		{1026, 382, 13.5, 16.5}, {586, 382, 21, 28.5}, {146, 162, 15, 25.5},
		{806, 1042, 24, 13.5}, {586, 162, 27, 12}, {146, 822, 24, 9},
		{-74, 822, 19.5, 10.5}, {366, 822, 31.5, 18}, {806, 162, 18, 28.5},
		{366, 162, 10.5, 9}, {-74, -58, 22.5, 9}, {146, -58, 28.5, 22.5},
		{1026, 822, 15, 10.5}, {146, 382, 6, 21}, {806, 602, 31.5, 15},
	} {
		n := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(i+1), box[2], box[3]))
		n.TopLeft = geo.NewPoint(box[0], box[1])
	}
	for _, e := range [][2]int{
		{0, 1}, {1, 2}, {2, 3}, {2, 1}, {3, 4}, {3, 9}, {4, 5},
		{4, 15}, {5, 0}, {6, 7}, {6, 11}, {7, 8}, {7, 5}, {8, 9},
		{8, 20}, {9, 10}, {9, 5}, {10, 11}, {10, 13}, {11, 12}, {11, 12},
		{12, 13}, {12, 8}, {13, 14}, {13, 3}, {14, 15}, {14, 3}, {15, 16},
		{15, 14}, {17, 13}, {18, 4}, {19, 16}, {20, 11},
	} {
		g.Connect(g.Nodes[e[0]], g.Nodes[e[1]])
	}
	g.ComputeCellSize()
	checkTurnOrder(t, g, true)
}

// A tie away from the final path can still affect its cost. At an
// intersection the search forbids stepping back to the previous node.
// A different arrival can open a return along a previously unused axis.
func TestTurnBoundOppositeArrivals(t *testing.T) {
	g := layoutgraph.NewGraph()
	for i, box := range [][4]float64{
		{198.5, 232, 6, 16.5}, {199.5, 680, 21, 7.5}, {420, 452.5, 22.5, 15},
		{636, 245, 12, 31.5}, {1075, 668, 6, 30}, {199.5, 16.5, 10.5, 25.5}, {206.5, 462, 7.5, 28.5},
	} {
		n := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(i+1), box[2], box[3]))
		n.TopLeft = geo.NewPoint(box[0], box[1])
	}
	g.Connect(g.Nodes[0], g.Nodes[6])
	g.Connect(g.Nodes[1], g.Nodes[2])
	g.Connect(g.Nodes[4], g.Nodes[5])
	g.ComputeCellSize()
	checkTurnOrder(t, g, true)
}

// The cost of a bend dominates the entire remaining wire. Discounting
// the bend in the forward search can leave the other arrival unexplored,
// even though traceback at the intersection would prefer that arrival.
func TestTurnBoundHighTurnCost(t *testing.T) {
	g := layoutgraph.NewGraph()
	for i, xy := range [][2]float64{
		{763, 1228}, {1047, 89}, {762, 659}, {1331, 942}, {1048, 372},
		{476, 1229}, {1332, 1228}, {1046, 1512}, {1047, 1227}, {1048, 943},
	} {
		n := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(i+1), 45, 45))
		n.TopLeft = geo.NewPoint(xy[0], xy[1])
	}
	for _, pair := range [][2]int{{1, 2}, {1, 0}, {2, 3}, {4, 0}, {5, 6}, {7, 0}} {
		g.Connect(g.Nodes[pair[0]], g.Nodes[pair[1]])
	}
	g.ComputeCellSize()
	g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Turn: 100000, Crossing: 500, NonCenterPort: 30})
	checkTurnOrder(t, g, true)
}

// Compare routes and costs even for fixtures designed to trigger a replay.
// Those pay for both passes and need not save work.
func checkTurnOrder(t *testing.T, g *layoutgraph.Graph, occupied bool) (guided, ordinary uint64) {
	t.Helper()
	ovg, err := buildOVGFromGraph(t.Context(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ovg.recycle()
	defer ovg.releaseSearchGraph()
	sg := ovg.getSearchGraph()
	ends := sg.ends
	if len(ends) == 0 {
		t.Fatalf("expected a turn graph")
	}
	router, err := newOVGEdgeRouter(t.Context(), Default, ovg, g, nil, g.Edges)
	if err != nil {
		t.Fatal(err)
	}
	defer router.releaseSearchScratch()
	for i, e := range g.Edges {
		before := router.work.used
		got, cost, err := router.search(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		guided += router.work.used - before
		// Disable the bound for the reference search on this same OVG.
		sg.ends = nil
		before = router.work.used
		want, reference, err := router.search(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		ordinary += router.work.used - before
		sg.ends = ends
		if cost != reference || !slices.EqualFunc(got, want, func(a, b *OVGNode) bool { return *a.Point == *b.Point }) {
			t.Fatalf("edge %d: different path (cost %g vs %g)", i, cost, reference)
		}
		if occupied {
			if err := router.addRoute(&Route{GEdge: e, OVGNodes: got, FromPort: *got[1].Point, ToPort: *got[len(got)-2].Point}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return guided, ordinary
}

func TestTurnBoundRespectsWorkLimit(t *testing.T) {
	g := turnTestGraph(22, 5)
	ovg, err := buildOVGFromGraph(t.Context(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ovg.recycle()
	defer ovg.releaseSearchGraph()
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ovg.getSearchGraph().turnsTo(int32(ovg.Centers[g.Nodes[0]].Index), &turnScratch{}, guard, func(uint32) uint8 { return 0 })
	if !errors.Is(err, errRouteSearchWorkLimit) {
		t.Fatalf("want work limit error, got %v", err)
	}
}

func TestTargetPortBound(t *testing.T) {
	// The closest port in turns can be more expensive. The second port
	// offers a cheaper way to reach run 1 via run 4.
	// The improvement also propagates to run 2 on the next step.
	sg := ovgSearchGraph{
		turnGraph: turnGraph{ends: []int32{0, 2, 3, 4, 6}, turns: []uint16{2, 4, 1, 4, 3, 1}},
		nodes:     []ovgSearchNode{{adjEnd: 2}, {run: [2]uint16{1, 2}}, {run: [2]uint16{3, 4}}},
		adjEdges:  []ovgSearchAdj{{toIdxFlags: 1}, {toIdxFlags: 2}},
	}
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, 100)
	if err != nil {
		t.Fatal(err)
	}
	var scratch turnScratch
	for i := range 2 {
		marks, err := sg.turnsTo(0, &scratch, guard, func(j uint32) uint8 {
			if j == 1 {
				return turnUnits(23, 8)
			}
			if i == 1 {
				return turnHorizon
			}
			return turnUnits(2.25, 8)
		})
		if err != nil {
			t.Fatal(err)
		}
		want, next := uint8(10), uint8(18)
		if i == 1 {
			want, next = 23, 23
		}
		if got := uint8(turnHorizon) - marks[1]; got != want || turnHorizon-marks[2] != next {
			t.Fatalf("pass %d, got marks %v", i, marks)
		}
	}
	b := portBounds{limit: 100}
	b.include(&ovgSearchNode{x: 15, y: -10})
	b.include(&ovgSearchNode{x: -20, y: 25})
	for _, tc := range []struct{ x, y, want float64 }{{0, 0, 0}, {-20, 25, 0}, {15, -10, 0}, {-25, 32, 12}, {20, -11, 6}, {200, 0, 100}} {
		got := b.distance(&ovgSearchNode{x: tc.x, y: tc.y})
		if got > tc.want || got < tc.want*0.99999 {
			t.Fatalf("distance from %+v = %g", tc, got)
		}
	}
}

// Repeated rows and columns on an integral grid produce tied arrivals
// from opposite directions. Earlier edges can also make one of the two
// continuations expensive. Check the selected path and the recorded
// cost independently, as traceback can prefer another arrival axis.
func TestTurnBoundReversals(t *testing.T) {
	for _, seed := range []int64{3, 9, 12, 20, 31, 56, 80, 117} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			for _, turn := range []float64{25, 50000} {
				g := turnTestGraph(seed, 1)
				g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Turn: turn, Crossing: 500, NonCenterPort: 30})
				checkTurnOrder(t, g, true)
			}
		})
	}
}

func TestTurnBoundSharingThreshold(t *testing.T) {
	// The path continues straight on the horizontal axis. The other
	// arrival has to pay a turn. Below the threshold traceback compares
	// the cost with the turn included. Above it the raw cost can win.
	at := &OVGNode{Point: geo.NewPoint(0, 0)}
	toward := &OVGNode{Point: geo.NewPoint(10, 0)}
	f := turnFrontier{
		nodes:     []ovgSearchNode{{run: [2]uint16{1, 2}}},
		marks:     []uint8{0, turnHorizon - turnUnit, turnHorizon},
		positions: []int32{-1}, floor: 10, goal: basicallyInfinity + 100,
	}
	for _, tc := range []struct {
		cost, minimum float64
		want          bool
	}{
		{basicallyInfinity - 1, basicallyInfinity + 4, false},
		{basicallyInfinity, basicallyInfinity + 4, true},
		{basicallyInfinity + 1, basicallyInfinity + 12, false},
		{basicallyInfinity + 100, basicallyInfinity + 120, true},
	} {
		f.minimum = tc.minimum
		state := searchNodeState{horizontalDistance: tc.cost, horizontalEntry: 0, verticalEntry: -1}
		if got := f.uncertain(at, toward, &state, true, false, 10); got != tc.want {
			t.Errorf("at %g with minimum %g, uncertain = %t, want %t", tc.cost, tc.minimum, got, tc.want)
		}
	}
}

func TestTurnBoundExpensiveArrivals(t *testing.T) {
	for _, seed := range []int64{7, 17, 22, 85} {
		g := turnTestGraph(seed, 21)
		g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Turn: 2_000_000, Crossing: 10_000_000, NonCenterPort: 30})
		checkTurnOrder(t, g, true)
	}
}
