package d2talalayout

import (
	"sort"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// A layout trial can rank the root of a diagram that does not write
// layout: hierarchical. Keeping unconnected container contents in a row is for
// diagrams that write it, so the trial leaves the contents of such a
// container where alignment puts them: spread over the span its connections
// give it. The same trial with the keyword marked keeps them in a row, which
// shows that these diagrams reach the compaction.
func TestRankTrialLeavesUnconnectedContentsAsAligned(t *testing.T) {
	type diagram struct {
		containers []string
		edges      []string
		free       string
	}
	block := func(name string, children ...string) string {
		return name + ": {\n  " + strings.Join(children, "\n  ") + "\n}"
	}
	nested := func(name string, inner ...string) string {
		return name + ": {\n" + strings.Join(inner, "\n") + "\n}"
	}
	diagrams := map[string]diagram{
		"mill": {
			containers: []string{
				nested("mill",
					block("hopper", "h1", "h2"),
					block("stones", "s1", "s2", "s3"),
					block("chute", "c1")),
				block("sacks", "k1"),
				block("cart", "t1", "t2"),
				block("barn", "b1", "b2", "b3", "b4", "b5"),
			},
			edges: []string{
				"mill -> sacks", "mill -> cart", "mill -> barn",
				"sacks -> cart", "sacks -> barn", "cart -> barn",
			},
			free: "mill",
		},
		"letters": {
			containers: []string{
				nested("p",
					block("q", "q1", "q2", "q3", "q4"),
					block("r", "r1"),
					block("s", "s1", "s2")),
				block("u", "u1"),
				block("v", "v1", "v2"),
				block("w", "w1", "w2", "w3", "w4", "w5", "w6", "w7"),
			},
			edges: []string{
				"p -> u", "p -> v", "p -> w",
				"u -> v", "v -> w", "u -> w",
			},
			free: "p",
		},
		"long_connections": {
			containers: []string{
				nested("hull",
					block("bow", "b1", "b2"),
					block("keel", "k1", "k2", "k3"),
					block("stern", "s1", "s2", "s3", "s4")),
				block("mast", "m1"),
				nested("deck",
					block("cabin", "c1", "c2"),
					block("galley", "g1", "g2", "g3")),
				block("rail", "r1", "r2"),
				block("quay", "q1", "q2", "q3", "q4", "q5", "q6"),
			},
			edges: []string{
				"hull -> mast", "mast -> deck", "mast -> rail", "hull -> deck",
				"hull -> rail", "hull -> quay", "deck -> quay", "rail -> quay",
			},
			free: "hull",
		},
	}
	for name, d := range diagrams {
		for _, direction := range []string{"down", "right"} {
			for _, order := range []string{"containers_first", "edges_first", "reversed"} {
				t.Run(name+"/"+direction+"/"+order, func(t *testing.T) {
					t.Parallel()
					var lines []string
					switch order {
					case "containers_first":
						lines = append(append(lines, d.containers...), d.edges...)
					case "edges_first":
						lines = append(append(lines, d.edges...), d.containers...)
					case "reversed":
						for i := len(d.containers) - 1; i >= 0; i-- {
							lines = append(lines, d.containers[i])
						}
						for i := len(d.edges) - 1; i >= 0; i-- {
							lines = append(lines, d.edges[i])
						}
					}
					source := "direction: " + direction + "\n" + strings.Join(lines, "\n") + "\n"
					horizontal := direction == "right"
					aligned := widestContentGap(placeRootRankTrial(t, source, false), d.free, horizontal)
					kept := widestContentGap(placeRootRankTrial(t, source, true), d.free, horizontal)
					if aligned <= 61 {
						t.Errorf("trial: %s contents at most %vpx apart, want the span alignment gives them", d.free, aligned)
					}
					if kept > 61 {
						t.Errorf("trial with the keyword marked: %s contents %vpx apart, want at most the 60px sibling gap", d.free, kept)
					}
					if t.Failed() {
						t.Logf("source:\n%s", source)
					}
				})
			}
		}
	}
}

// placeRootRankTrial lays out the trial that ranks the root of source, which
// does not write the keyword. A detour in the ordinary layout makes the trial
// worth trying. keyword marks the keyword on the trial's root.
func placeRootRankTrial(t *testing.T, source string, keyword bool) *layoutgraph.Graph {
	t.Helper()
	_, input := directionTestInput(t, source)
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range base.graph.Edges {
		if e.From.Container == nil && e.To.Container == nil {
			detourScopeTestEdge(e)
			break
		}
	}
	trial, ok, err := rankedScopeTrial(t.Context(), input, base)
	if err != nil || !ok {
		t.Fatalf("no rank trial: %v", err)
	}
	if !trial.graph.IsRootHierarchy || trial.graph.HasHierarchyKeyword(nil) {
		t.Fatal("the trial should rank the root without marking the keyword")
	}
	trial.graph.RootHierarchyKeyword = keyword
	placed, err := runLocalSeeds(t.Context(), trial, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	return placed.graph
}

// widestContentGap is the widest gap across the flow between neighboring
// children of container id.
func widestContentGap(g *layoutgraph.Graph, id string, horizontal bool) float64 {
	var kids []*layoutgraph.Node
	for _, n := range g.Nodes {
		if n.Container != nil && n.Container.D2ID != nil && *n.Container.D2ID == id {
			kids = append(kids, n)
		}
	}
	start := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.TopLeft.Y
		}
		return n.TopLeft.X
	}
	size := func(n *layoutgraph.Node) float64 {
		if horizontal {
			return n.Height
		}
		return n.Width
	}
	sort.Slice(kids, func(i, j int) bool { return start(kids[i]) < start(kids[j]) })
	widest := 0.0
	for i := 1; i < len(kids); i++ {
		widest = max(widest, start(kids[i])-start(kids[i-1])-size(kids[i-1]))
	}
	return widest
}
