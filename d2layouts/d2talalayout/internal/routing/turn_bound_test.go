package routing

import (
	"errors"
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
		g := turnTestGraph(tc.seed, tc.jitter)
		ovg, err := buildOVGFromGraph(t.Context(), g, nil)
		if err != nil {
			t.Fatal(err)
		}
		sg := ovg.getSearchGraph()
		ends := sg.ends
		if len(ends) == 0 {
			t.Fatalf("seed %d: expected a turn graph", tc.seed)
		}
		router, err := newOVGEdgeRouter(t.Context(), Default, ovg, g, nil, g.Edges)
		if err != nil {
			t.Fatal(err)
		}
		var guided, ordinary uint64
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
				t.Fatalf("seed %d edge %d: different path (cost %g vs %g)", tc.seed, i, cost, reference)
			}
			if tc.occupied {
				if err := router.addRoute(&Route{GEdge: e, OVGNodes: got, FromPort: *got[1].Point, ToPort: *got[len(got)-2].Point}); err != nil {
					t.Fatal(err)
				}
			}
		}
		if guided >= ordinary {
			t.Errorf("seed %d: guided search used %d units, ordinary search used %d", tc.seed, guided, ordinary)
		}
		router.releaseSearchScratch()
		ovg.releaseSearchGraph()
		ovg.recycle()
	}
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
	_, err = ovg.getSearchGraph().turnsTo(int32(ovg.Centers[g.Nodes[0]].Index), &turnScratch{}, guard)
	if !errors.Is(err, errRouteSearchWorkLimit) {
		t.Fatalf("want work limit error, got %v", err)
	}
}
