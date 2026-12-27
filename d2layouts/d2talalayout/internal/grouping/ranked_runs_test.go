package grouping

import (
	"maps"
	"math/rand"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// newWrittenScope builds a diagram root that writes `layout: hierarchical` from
// links written "a>b" (one-way) or "a-b" (undirected). Shapes whose names
// start with "s" are steps; shapes join the root in the order they appear.
func newWrittenScope(direction geo.Orientation, links ...string) (*layoutgraph.Graph, map[string]*layoutgraph.Node) {
	g := layoutgraph.NewGraph()
	nodes := map[string]*layoutgraph.Node{}
	node := func(name string) *layoutgraph.Node {
		if n := nodes[name]; n != nil {
			return n
		}
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(nodes)+1), 60, 40)
		if strings.HasPrefix(name, "s") {
			n.SetShape(shape.STEP_TYPE)
		}
		g.AddNewNodeToContainer(nil, n)
		nodes[name] = n
		return n
	}
	for _, link := range links {
		i := strings.IndexAny(link, ">-")
		e := g.Connect(node(link[:i]), node(link[i+1:]))
		if link[i] == '>' {
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
		}
	}
	if direction != geo.NONE {
		g.Directions[nil] = direction
	}
	g.IsRootHierarchy = true
	g.RootHierarchyKeyword = true
	return g, nodes
}

// fusedRuns names the steps of each fused run in flow order, as "s1>s2".
func fusedRuns(g *layoutgraph.Graph, nodes map[string]*layoutgraph.Node) map[string]bool {
	names := make(map[*layoutgraph.Node]string, len(nodes))
	for name, n := range nodes {
		names[n] = name
	}
	runs := map[string]bool{}
	for _, sequence := range g.Sequences {
		var run []string
		for _, n := range sequence.Nodes {
			run = append(run, names[n])
		}
		runs[strings.Join(run, ">")] = true
	}
	return runs
}

func assertFusedRuns(t *testing.T, g *layoutgraph.Graph, nodes map[string]*layoutgraph.Node, want ...string) {
	t.Helper()
	wanted := map[string]bool{}
	for _, run := range want {
		wanted[run] = true
	}
	if got := fusedRuns(g, nodes); !maps.Equal(got, wanted) {
		t.Fatalf("fused runs %v, want %v", got, wanted)
	}
}

// A fused row runs right. Where the keyword is written, it keeps its
// transitions forward only if the ranks run right too, down being the
// default. A trial that ranks a scope without the keyword fuses as before.
func TestHierarchyKeywordFusesStepsOnlyAlongRightwardRanks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		direction geo.Orientation
		keyword   bool
		want      []string
	}{
		{"right", geo.Right, true, []string{"s1>s2>s3"}},
		{"none", geo.NONE, true, nil},
		{"down", geo.Bottom, true, nil},
		{"left", geo.Left, true, nil},
		{"up", geo.Top, true, nil},
		{"ranked by a trial", geo.NONE, false, []string{"s1>s2>s3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, nodes := newWrittenScope(tc.direction, "x>s1", "s1>s2", "s2>s3", "s3>y")
			g.RootHierarchyKeyword = tc.keyword
			mustAddSequences(t, t.Context(), g, rand.New(rand.NewSource(1)))
			assertFusedRuns(t, g, nodes, tc.want...)
		})
	}
}

// A fused run takes one rank. It stays fused only if no path between shapes
// outside it would then have to run backward.
func TestHierarchyKeywordFusesRunsThatTakeOneRank(t *testing.T) {
	for _, tc := range []struct {
		name  string
		links []string
		want  []string
	}{
		{"path leaving and entering the run", []string{"s1>s2", "s2>s3", "s1>x", "x>s3"}, nil},
		{"run on a cycle", []string{"s1>s2", "s2>s3", "s3>x", "x>s1"}, []string{"s1>s2>s3"}},
		{"undirected run", []string{"s1-s2", "s2-s3", "s1>x", "x>y", "s3>y"}, []string{"s1-s2-s3"}},
		{"runs one after the other", []string{"s1>s2", "s2>x", "x>s3", "s3>s4"}, []string{"s1>s2", "s3>s4"}},
		// Each run could take one rank alone, but not both: the first stays.
		{"runs feeding each other", []string{"s1>s2", "s3>s4", "s1>m", "m>s4", "s3>n", "n>s2"}, []string{"s1>s2"}},
		{"runs feeding each other, declared the other way", []string{"s3>s4", "s1>s2", "s1>m", "m>s4", "s3>n", "n>s2"}, []string{"s3>s4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, nodes := newWrittenScope(geo.Right, tc.links...)
			mustAddSequences(t, t.Context(), g, rand.New(rand.NewSource(1)))
			want := make([]string, len(tc.want))
			for i, run := range tc.want {
				want[i] = strings.ReplaceAll(run, "-", ">")
			}
			assertFusedRuns(t, g, nodes, want...)
		})
	}
}

// A laid-out run no longer has its transitions. Laid out again, it closes the
// same cycle and stays fused.
func TestHierarchyKeywordKeepsRankedRunAfterCleanup(t *testing.T) {
	g, nodes := newWrittenScope(geo.Right, "s1>s2", "s2>s3", "s3>x", "x>s1")
	mustAddSequences(t, t.Context(), g, rand.New(rand.NewSource(1)))
	assertFusedRuns(t, g, nodes, "s1>s2>s3")
	Cleanup(g)
	mustAddSequences(t, t.Context(), g, rand.New(rand.NewSource(1)))
	assertFusedRuns(t, g, nodes, "s1>s2>s3")
}
