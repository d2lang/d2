package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestMeasureScopedDirectionLeafBackwardAndCandidateTieBreak(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	topCont := g.AddNode(layoutgraph.NewNode(1, 200, 100))
	topCont.SetContainer(true)
	topCont.TopLeft = geo.NewPoint(0, 0)

	botCont := g.AddNode(layoutgraph.NewNode(2, 200, 100))
	botCont.SetContainer(true)
	botCont.TopLeft = geo.NewPoint(0, 220)

	g.AddNodeToContainer(nil, topCont)
	g.AddNodeToContainer(nil, botCont)

	var topLeaves, botLeaves []*layoutgraph.Node
	for i := 0; i < 6; i++ {
		tl := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(10+i), 20, 20))
		tl.TopLeft = geo.NewPoint(float64(10+i*25), 40)
		g.AddNodeToContainer(topCont, tl)
		topLeaves = append(topLeaves, tl)

		bl := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(30+i), 20, 20))
		bl.TopLeft = geo.NewPoint(float64(10+i*25), 260)
		g.AddNodeToContainer(botCont, bl)
		botLeaves = append(botLeaves, bl)
	}

	addFwd := func(from, to *layoutgraph.Node) *layoutgraph.Edge {
		e := g.Connect(from, to)
		e.SourceArrowhead = layoutgraph.NoArrowhead
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		return e
	}
	addRev := func(to, from *layoutgraph.Node) *layoutgraph.Edge {
		e := g.Connect(to, from)
		e.SourceArrowhead = layoutgraph.TriangleArrowhead
		e.TargetArrowhead = layoutgraph.NoArrowhead
		return e
	}

	// Forward edge: contributes 0 to directedLeafBackward.
	addFwd(topLeaves[0], botLeaves[0])

	// Duplicate backward arrows between the exact same leaf pair (including reversed
	// arrow syntax topLeaves[0] <- botLeaves[0]): must count once.
	addFwd(botLeaves[0], topLeaves[0])
	addFwd(botLeaves[0], topLeaves[0])
	addRev(topLeaves[0], botLeaves[0])

	// Invisible backward edge: must count 0.
	inv := addFwd(botLeaves[5], topLeaves[5])
	inv.IsInvisible = true

	// 4 additional distinct backward leaf pairs (total 5 distinct): must cap at 4.
	for i := 1; i <= 4; i++ {
		addFwd(botLeaves[i], topLeaves[i])
	}

	m, err := measureScopedDirection(t.Context(), g)
	if err != nil {
		t.Fatalf("measureScopedDirection error: %v", err)
	}
	if m.directedBackward != 1 {
		t.Fatalf("directedBackward = %d, want 1 unique backward block pair", m.directedBackward)
	}
	if m.directedLeafBackward != 4 {
		t.Fatalf("directedLeafBackward = %d, want 4 (deduped duplicates and capped at 4)", m.directedLeafBackward)
	}

	// Verify directedCandidateBetter breaks equal-badness ties on directedLeafBackward.
	a := evaluatedDirectedCandidate{
		dir: scopedDirectionMetrics{badness: 8.0, directedBackward: 2, directedLeafBackward: 3},
	}
	b := evaluatedDirectedCandidate{
		dir: scopedDirectionMetrics{badness: 8.0, directedBackward: 2, directedLeafBackward: 4},
	}
	if !directedCandidateBetter(a, b) || directedCandidateBetter(b, a) {
		t.Fatalf("expected directedCandidateBetter to strictly prefer lower directedLeafBackward on equal badness")
	}
}
