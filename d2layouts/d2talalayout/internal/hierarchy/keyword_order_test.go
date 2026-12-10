package hierarchy

import (
	"cmp"
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// Each scope links neighbouring ranks only.
var (
	// One top-down sweep with sifting often leaves 4 crossings here.
	// Exchanging a pair on each of two neighbouring ranks together reaches 2.
	untangledRanks = [][2]int{{0, 3}, {0, 4}, {0, 5}, {1, 4}, {2, 3}, {2, 5}, {3, 6}, {4, 7}, {4, 8}, {5, 7}, {5, 8}}
	// Here a sweep from the bottom finds the order with 1 crossing that the
	// top-down sweep and untangling miss.
	bottomUpRanks = [][2]int{{0, 4}, {0, 6}, {1, 4}, {1, 6}, {2, 6}, {3, 5}, {4, 7}, {4, 8}, {5, 9}, {6, 8}, {6, 9}}
	// Here the bottom-up sweep sometimes ends with more crossings than the
	// top-down one.
	unevenRanks = [][2]int{{0, 3}, {0, 4}, {1, 2}, {2, 6}, {2, 8}, {3, 7}, {4, 8}, {4, 9}, {5, 6}, {5, 7}, {5, 9}}
	// A tree both sweeps draw without crossings, often in different orders.
	tiedRanks = [][2]int{{0, 3}, {1, 2}, {1, 3}, {2, 5}, {3, 4}}
)

// rankedScope builds links on the diagram or, with inContainer, inside a
// container. The scope is ranked either because the author wrote the keyword
// on it or, without keyword, the way a scored trial ranks a scope. names gives
// shape i the ID names[i]+1, and shapes and links are added in names order.
func rankedScope(links [][2]int, names []int, inContainer, keyword bool) *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	var scope *layoutgraph.Node
	if inContainer {
		scope = g.AddNode(layoutgraph.NewNode(100, 400, 300))
		scope.ForceHierarchy = true
		scope.HierarchyKeyword = keyword
		g.AddNodeToContainer(nil, scope)
	} else {
		g.IsRootHierarchy = true
		g.RootHierarchyKeyword = keyword
	}
	shapes := make([]*layoutgraph.Node, len(names))
	for _, i := range names {
		shapes[i] = g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(names[i]+1), 60, 40))
		g.AddNodeToContainer(scope, shapes[i])
	}
	for _, i := range names {
		for _, link := range links {
			if link[0] == i {
				g.Connect(shapes[link[0]], shapes[link[1]]).TargetArrowhead = layoutgraph.TriangleArrowhead
			}
		}
	}
	g.ComputeCellSize()
	return g
}

// placedScope ranks and places g in ctx, then returns the crossings between
// its straight links, counted from where the shapes were placed, the fewest any
// order of the same ranks allows, and the placed order of each rank.
func placedScope(t *testing.T, ctx context.Context, g *layoutgraph.Graph, seed int64) (crossings, fewest int, order string) {
	t.Helper()
	if err := Assign(ctx, g, nil, Candidates(g)); err != nil {
		t.Fatal(err)
	}
	if err := (Placement{Random: rand.New(rand.NewSource(seed))}).Place(ctx, g, nil); err != nil {
		t.Fatal(err)
	}
	var ranks [][]*layoutgraph.Node
	for _, e := range g.Edges {
		if e.To.HierarchyLevel()-e.From.HierarchyLevel() != 1 {
			t.Fatalf("link %v -> %v spans ranks %d to %d", e.From.ID, e.To.ID, e.From.HierarchyLevel(), e.To.HierarchyLevel())
		}
		for _, n := range []*layoutgraph.Node{e.From, e.To} {
			for len(ranks) <= n.HierarchyLevel() {
				ranks = append(ranks, nil)
			}
			if !slices.Contains(ranks[n.HierarchyLevel()], n) {
				ranks[n.HierarchyLevel()] = append(ranks[n.HierarchyLevel()], n)
			}
		}
	}
	position := make(map[*layoutgraph.Node]float64)
	var placed strings.Builder
	for _, rank := range ranks {
		slices.SortFunc(rank, func(a, b *layoutgraph.Node) int { return cmp.Compare(a.Center().X, b.Center().X) })
		placed.WriteString("[")
		for i, n := range rank {
			position[n] = float64(i)
			fmt.Fprintf(&placed, " %d", n.ID)
		}
		placed.WriteString(" ]")
	}
	crossings = countLinkCrossings(g.Edges, position)
	fewest = crossings
	// Try every order of every rank.
	var permute func(rank int)
	permute = func(rank int) {
		if rank == len(ranks) {
			fewest = min(fewest, countLinkCrossings(g.Edges, position))
			return
		}
		nodes := slices.Clone(ranks[rank])
		var arrange func(k int)
		arrange = func(k int) {
			if k == len(nodes) {
				for i, n := range nodes {
					position[n] = float64(i)
				}
				permute(rank + 1)
				return
			}
			for i := k; i < len(nodes); i++ {
				nodes[k], nodes[i] = nodes[i], nodes[k]
				arrange(k + 1)
				nodes[k], nodes[i] = nodes[i], nodes[k]
			}
		}
		arrange(0)
	}
	permute(0)
	return crossings, fewest, placed.String()
}

func countLinkCrossings(edges []*layoutgraph.Edge, position map[*layoutgraph.Node]float64) int {
	crossings := 0
	for i, a := range edges {
		for _, b := range edges[i+1:] {
			if a.From.HierarchyLevel() == b.From.HierarchyLevel() && a.From != b.From && a.To != b.To &&
				(position[a.From] < position[b.From]) != (position[a.To] < position[b.To]) {
				crossings++
			}
		}
	}
	return crossings
}

var scopeNamings = [][]int{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
	{9, 8, 7, 6, 5, 4, 3, 2, 1, 0},
	{2, 0, 1, 5, 3, 4, 8, 6, 9, 7},
	{4, 8, 0, 6, 2, 9, 7, 1, 5, 3},
}

// names restricts a naming of ten shapes to the first n, keeping its order.
func names(naming []int, n int) []int {
	var kept []int
	for _, i := range naming {
		if i < n {
			kept = append(kept, i)
		}
	}
	return kept
}

// In a keyword-order trial, a scope the author ranked with the keyword gets
// the fewest crossings its ranks allow, whether untangling neighbouring ranks
// or a sweep from the bottom finds them, on the diagram and inside a container.
func TestKeywordOrderTrialOrdersRanksFully(t *testing.T) {
	trial := WithKeywordOrder(context.Background())
	for _, tc := range []struct {
		name   string
		links  [][2]int
		shapes int
	}{
		{"untangling", untangledRanks, 9},
		{"bottom-up sweep", bottomUpRanks, 10},
	} {
		for _, naming := range scopeNamings {
			for _, inContainer := range []bool{false, true} {
				for seed := int64(1); seed <= 3; seed++ {
					crossings, fewest, order := placedScope(t, trial, rankedScope(tc.links, names(naming, tc.shapes), inContainer, true), seed)
					if crossings != fewest {
						t.Errorf("%s, names %v, in container %v, seed %d: %d crossings, want %d; ranks %s",
							tc.name, naming, inContainer, seed, crossings, fewest, order)
					}
				}
			}
		}
	}
}

// A keyword-order trial never gives a keyworded scope more crossings than the
// single sweep of an ordinary placement, even where the bottom-up sweep alone
// would, and it gives fewer where untangling or the bottom-up sweep finds them.
// A scope ranked without the keyword, the way a scored trial ranks one, keeps
// its ordinary order in the trial.
func TestKeywordOrderTrialNeverAddsCrossings(t *testing.T) {
	ordinary, trial := context.Background(), WithKeywordOrder(context.Background())
	fewer := 0
	for _, tc := range []struct {
		name   string
		links  [][2]int
		shapes int
	}{
		{"untangling", untangledRanks, 9},
		{"bottom-up sweep", bottomUpRanks, 10},
		{"uneven sweeps", unevenRanks, 10},
	} {
		for _, naming := range scopeNamings {
			for _, inContainer := range []bool{false, true} {
				for seed := int64(1); seed <= 3; seed++ {
					scope := func(keyword bool) *layoutgraph.Graph {
						return rankedScope(tc.links, names(naming, tc.shapes), inContainer, keyword)
					}
					ordered, _, orderedRanks := placedScope(t, trial, scope(true), seed)
					single, _, singleRanks := placedScope(t, ordinary, scope(true), seed)
					if ordered > single {
						t.Errorf("%s, names %v, in container %v, seed %d: %d crossings in the trial, %d in an ordinary placement; ranks %s and %s",
							tc.name, naming, inContainer, seed, ordered, single, orderedRanks, singleRanks)
					}
					if ordered < single {
						fewer++
					}
					_, _, unmarked := placedScope(t, trial, scope(false), seed)
					_, _, unmarkedOrdinary := placedScope(t, ordinary, scope(false), seed)
					if unmarked != unmarkedOrdinary {
						t.Errorf("%s, names %v, in container %v, seed %d: a scope without the keyword has ranks %s in the trial, %s in an ordinary placement",
							tc.name, naming, inContainer, seed, unmarked, unmarkedOrdinary)
					}
				}
			}
		}
	}
	if fewer == 0 {
		t.Error("the trial never found fewer crossings than an ordinary placement")
	}
}

// Where neither untangling nor a sweep from the bottom finds fewer crossings,
// a keyword-order trial keeps the ordinary order, even when the bottom-up sweep
// finds a different order that is as good.
func TestKeywordOrderTrialKeepsOrderWithoutFewerCrossings(t *testing.T) {
	ordinary, trial := context.Background(), WithKeywordOrder(context.Background())
	for _, naming := range scopeNamings {
		for _, inContainer := range []bool{false, true} {
			for seed := int64(1); seed <= 3; seed++ {
				_, _, ordered := placedScope(t, trial, rankedScope(tiedRanks, names(naming, 6), inContainer, true), seed)
				_, _, single := placedScope(t, ordinary, rankedScope(tiedRanks, names(naming, 6), inContainer, true), seed)
				if ordered != single {
					t.Errorf("names %v, in container %v, seed %d: ranks %s in the trial, %s in an ordinary placement",
						naming, inContainer, seed, ordered, single)
				}
			}
		}
	}
}

// The probe of an ordinary placement leaves its order alone and reports a
// possible difference exactly where a keyword-order trial orders the scope
// differently, which it does only with fewer crossings. A scope without the
// keyword never reports one.
func TestKeywordOrderProbeFindsEveryDifference(t *testing.T) {
	ordinary, trial := context.Background(), WithKeywordOrder(context.Background())
	differ, same := 0, 0
	for _, tc := range []struct {
		name   string
		links  [][2]int
		shapes int
	}{
		{"untangling", untangledRanks, 9},
		{"bottom-up sweep", bottomUpRanks, 10},
		{"uneven sweeps", unevenRanks, 10},
		{"tree", tiedRanks, 6},
	} {
		for _, naming := range scopeNamings {
			for _, inContainer := range []bool{false, true} {
				for _, keyword := range []bool{true, false} {
					for seed := int64(1); seed <= 3; seed++ {
						scope := func() *layoutgraph.Graph {
							return rankedScope(tc.links, names(naming, tc.shapes), inContainer, keyword)
						}
						var probe KeywordOrderProbe
						_, _, probed := placedScope(t, WithKeywordOrderProbe(ordinary, &probe), scope(), seed)
						single, _, singleRanks := placedScope(t, ordinary, scope(), seed)
						ordered, _, orderedRanks := placedScope(t, trial, scope(), seed)
						where := fmt.Sprintf("%s, names %v, in container %v, keyword %v, seed %d", tc.name, naming, inContainer, keyword, seed)
						if probed != singleRanks {
							t.Errorf("%s: ranks %s with the probe, %s without", where, probed, singleRanks)
						}
						if probe.CanDiffer != (orderedRanks != singleRanks) {
							t.Errorf("%s: probe reports a difference %v, but the trial has ranks %s and an ordinary placement %s",
								where, probe.CanDiffer, orderedRanks, singleRanks)
						}
						if orderedRanks != singleRanks && ordered >= single {
							t.Errorf("%s: the trial has ranks %s with %d crossings, an ordinary placement %s with %d",
								where, orderedRanks, ordered, singleRanks, single)
						}
						if probe.CanDiffer {
							differ++
						} else {
							same++
						}
					}
				}
			}
		}
	}
	if differ == 0 || same == 0 {
		t.Errorf("the probe reported %d differences and %d orders without one; want some of each", differ, same)
	}
}
