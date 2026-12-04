package d2talalayout

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

// A direction or shape: hierarchy written on the diagram or on a container
// declares a direction: the keyword asks for layers that run one way. On a
// shape with nothing inside, neither orders any connection, and a hierarchy
// that TALA picks on its own is not asked for, so none of those declares one.
func TestDeclaresDirection(t *testing.T) {
	const body = "a -> b\nc: {\n  d -> e\n}\nb -> c.d\n"
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"nothing", body, false},
		{"direction on the diagram", "direction: right\n" + body, true},
		{"direction on a container", strings.Replace(body, "c: {\n", "c: {\n  direction: right\n", 1), true},
		{"direction on a shape", "a.direction: right\n" + body, false},
		{"keyword on the diagram", "shape: hierarchy\n" + body, true},
		{"keyword on a container", strings.Replace(body, "c: {\n", "c: {\n  shape: hierarchy\n", 1), true},
		{"keyword on a shape", "a.shape: hierarchy\n" + body, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, input := directionTestInput(t, tc.source)
			if got := declaresDirection(input.graph); got != tc.want {
				t.Fatalf("declaresDirection is %v, want %v", got, tc.want)
			}
		})
	}
	// TALA marks a container it lays out in layers on its own with a
	// Hierarchy.
	t.Run("hierarchy picked by TALA", func(t *testing.T) {
		_, input := directionTestInput(t, body)
		g := input.graph
		for _, n := range g.Nodes {
			if n.IsContainer() {
				n.Hierarchy = layoutgraph.NewHierarchy()
			}
		}
		if declaresDirection(g) {
			t.Fatal("a hierarchy that TALA picked declares a direction")
		}
	})
}

// judgeScoreSource is nestedScoreSource of nested_hierarchy_score_test.go,
// which the external test package keeps to itself.
const judgeScoreSource = `clouds: {
  aws: AWS {
    load_balancer -> api
    api -> db
  }
  gcloud: Google Cloud {
    auth -> db
  }

  gcloud -> aws
}

users -> clouds.aws.load_balancer
users -> clouds.gcloud.auth

ci.deploys -> clouds
`

// Under shape: hierarchy, seed 3 draws judgeScoreSource with a better score
// than its nested candidate, which is not smaller without more wire either.
// The candidate runs more connections forward and separates the ends of more
// of them along the flow in a smaller drawing, and only those two gains can
// admit it. A candidate that scores worse may win by them only when the
// source declares a direction, so the judge takes this one under the keyword
// and keeps the ordinary drawing once nothing is declared. Of the end-to-end
// tests, only the shape: hierarchy one fails when the keyword no longer
// declares a direction, and only while seed 3 wins the seed choice: drawn
// from seed 1 or 2, its candidate is smaller without more wire as well.
func TestNestedJudgeTradesScoreOnlyForDeclaredDirection(t *testing.T) {
	source, input := directionTestInput(t, "shape: hierarchy\n"+judgeScoreSource)
	incumbent, err := runLocalSeeds(t.Context(), input, []int64{3}, 1)
	if err != nil {
		t.Fatal(err)
	}
	budget := hierarchyPlacementBudget(input.graph)
	candidate, _, err := buildNestedPlacement(t.Context(), source, input, incumbent, &budget, false)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.graph == nil {
		t.Fatal("no nested candidate")
	}
	from, separatedFrom := nestedForwardEdges(incumbent.graph)
	to, separatedTo := nestedForwardEdges(candidate.graph)
	if candidate.score.penalty <= incumbent.score.penalty || to <= from {
		t.Fatalf("want a candidate that scores worse and runs more connections forward: penalty %v to %v, forward %d to %d", incumbent.score.penalty, candidate.score.penalty, from, to)
	}
	if separatedTo <= separatedFrom || candidate.score.area >= incumbent.score.area {
		t.Fatalf("want a smaller candidate that separates the ends of more forward connections: separated %d to %d, area %v to %v", separatedFrom, separatedTo, incumbent.score.area, candidate.score.area)
	}
	if candidate.score.area < incumbent.score.area && routing.NestedWireCost(candidate.graph) <= routing.NestedWireCost(incumbent.graph) {
		t.Fatal("the candidate is smaller without more wire, so it wins with or without a direction")
	}
	judge := func(declared string, want bool) {
		t.Helper()
		kept, err := judgeNestedPlacement(t.Context(), incumbent, candidate)
		if err != nil {
			t.Fatal(err)
		}
		if took := kept.graph == candidate.graph; took != want {
			t.Errorf("with %s the judge takes the candidate: %v, want %v", declared, took, want)
		}
	}
	// The candidate is a clone of the incumbent, so both carry what the source
	// declares. Change it on both.
	judge("shape: hierarchy", true)
	for _, g := range []*layoutgraph.Graph{incumbent.graph, candidate.graph} {
		g.IsRootHierarchy = false
	}
	judge("nothing declared", false)
	for _, g := range []*layoutgraph.Graph{incumbent.graph, candidate.graph} {
		g.Directions[nil] = geo.Bottom
	}
	judge("direction: down", true)
}

func directionTestInput(t *testing.T, source string) (*d2graph.Graph, seedInput) {
	t.Helper()
	g, _, err := d2compiler.Compile("direction.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	input, err := newSeedInput(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	return g, input
}
